package server

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxConcurrentCompute = 4
	defaultComputeTimeout       = 120 * time.Second
	defaultMaxComputeJobHistory = 256
)

// ComputeJobContext carries the immutable document snapshot, caller identity,
// request parameters, and progress reporting callback for a compute execution.
type ComputeJobContext struct {
	JobID          string
	ProjectID      string
	RevisionID     RevisionID
	Domain         ComputeDomain
	Author         string
	Role           Role
	Document       []byte
	Params         map[string]any
	ReportProgress func(stage string, progress float64)
}

// ComputeRunner executes a remote compute job for a registered domain.
type ComputeRunner interface {
	Run(ctx context.Context, job ComputeJobContext) (map[string]any, error)
}

// ComputeRunnerFunc adapts an ordinary function to the ComputeRunner interface.
type ComputeRunnerFunc func(ctx context.Context, job ComputeJobContext) (map[string]any, error)

// Run invokes f(ctx, job).
func (f ComputeRunnerFunc) Run(ctx context.Context, job ComputeJobContext) (map[string]any, error) {
	return f(ctx, job)
}

// ComputeJobRecord tracks the lifecycle and status of a compute job.
type ComputeJobRecord struct {
	JobID      string        `json:"job_id"`
	ProjectID  string        `json:"project_id"`
	RevisionID RevisionID    `json:"revision_id"`
	Domain     ComputeDomain `json:"domain"`
	Author     string        `json:"author"`
	Status     string        `json:"status"` // "running", "completed", "failed"
	Stage      string        `json:"stage,omitempty"`
	Progress   float64       `json:"progress"`
	StartedAt  time.Time     `json:"started_at"`
	FinishedAt *time.Time    `json:"finished_at,omitempty"`
	ElapsedMS  int64         `json:"elapsed_ms"`
	Error      string        `json:"error,omitempty"`
}

type registeredRunner struct {
	runner        ComputeRunner
	requireMutate bool
}

// ComputeScheduler manages pluggable ComputeRunners, bounded worker concurrency,
// timeouts, SSE progress broadcasts, and bounded job status history.
type ComputeScheduler struct {
	sem        chan struct{}
	timeout    time.Duration
	maxHistory int
	jobCounter atomic.Int64

	mu      sync.RWMutex
	runners map[ComputeDomain]registeredRunner

	jobsMu   sync.RWMutex
	jobs     map[string]*ComputeJobRecord
	jobOrder []string
}

// NewComputeScheduler creates a ComputeScheduler with bounded concurrency and timeout.
func NewComputeScheduler(maxConcurrent int, timeout time.Duration) *ComputeScheduler {
	if maxConcurrent <= 0 {
		maxConcurrent = defaultMaxConcurrentCompute
	}
	if timeout <= 0 {
		timeout = defaultComputeTimeout
	}
	return &ComputeScheduler{
		sem:        make(chan struct{}, maxConcurrent),
		timeout:    timeout,
		maxHistory: defaultMaxComputeJobHistory,
		runners:    make(map[ComputeDomain]registeredRunner),
		jobs:       make(map[string]*ComputeJobRecord),
	}
}

// Register binds a ComputeRunner to domain. If requireMutate is true, callers
// without Role.CanMutate() are rejected with HTTP 403 Forbidden.
func (cs *ComputeScheduler) Register(domain ComputeDomain, runner ComputeRunner, requireMutate bool) error {
	d := ComputeDomain(strings.ToLower(strings.TrimSpace(string(domain))))
	if !d.IsValid() {
		return fmt.Errorf("compute: invalid domain %q", domain)
	}
	if runner == nil {
		return fmt.Errorf("compute: nil runner for domain %q", d)
	}
	cs.mu.Lock()
	cs.runners[d] = registeredRunner{runner: runner, requireMutate: requireMutate}
	cs.mu.Unlock()
	return nil
}

// Domains returns the sorted list of registered compute domains.
func (cs *ComputeScheduler) Domains() []ComputeDomain {
	cs.mu.RLock()
	out := make([]ComputeDomain, 0, len(cs.runners))
	for d := range cs.runners {
		out = append(out, d)
	}
	cs.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func (cs *ComputeScheduler) lookup(domain ComputeDomain) (registeredRunner, bool) {
	cs.mu.RLock()
	r, ok := cs.runners[domain]
	cs.mu.RUnlock()
	return r, ok
}

func (cs *ComputeScheduler) recordStart(rec *ComputeJobRecord) {
	cs.jobsMu.Lock()
	defer cs.jobsMu.Unlock()
	cs.jobs[rec.JobID] = rec
	cs.jobOrder = append(cs.jobOrder, rec.JobID)
	for len(cs.jobOrder) > cs.maxHistory {
		oldest := cs.jobOrder[0]
		cs.jobOrder = cs.jobOrder[1:]
		delete(cs.jobs, oldest)
	}
}

func (cs *ComputeScheduler) updateProgress(jobID, stage string, progress float64) {
	cs.jobsMu.Lock()
	if rec, ok := cs.jobs[jobID]; ok && rec.Status == "running" {
		rec.Stage = stage
		rec.Progress = progress
	}
	cs.jobsMu.Unlock()
}

func (cs *ComputeScheduler) recordFinish(jobID, status string, elapsedMS int64, errMsg string) {
	now := time.Now().UTC()
	cs.jobsMu.Lock()
	if rec, ok := cs.jobs[jobID]; ok {
		rec.Status = status
		rec.ElapsedMS = elapsedMS
		rec.Error = errMsg
		rec.FinishedAt = &now
		if status == "completed" {
			rec.Progress = 1.0
		}
	}
	cs.jobsMu.Unlock()
}

// ListJobs returns recent compute job records for projectID, newest first.
func (cs *ComputeScheduler) ListJobs(projectID string) []ComputeJobRecord {
	cs.jobsMu.RLock()
	out := make([]ComputeJobRecord, 0)
	for i := len(cs.jobOrder) - 1; i >= 0; i-- {
		rec, ok := cs.jobs[cs.jobOrder[i]]
		if !ok || (projectID != "" && rec.ProjectID != projectID) {
			continue
		}
		cp := *rec
		out = append(out, cp)
	}
	cs.jobsMu.RUnlock()
	return out
}

// GetJob returns a copy of the ComputeJobRecord for jobID.
func (cs *ComputeScheduler) GetJob(jobID string) (ComputeJobRecord, bool) {
	cs.jobsMu.RLock()
	rec, ok := cs.jobs[jobID]
	if !ok {
		cs.jobsMu.RUnlock()
		return ComputeJobRecord{}, false
	}
	cp := *rec
	cs.jobsMu.RUnlock()
	return cp, true
}

func (s *Server) handleCompute(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	domain := ComputeDomain(strings.ToLower(strings.TrimSpace(r.PathValue("domain"))))
	if !domain.IsValid() {
		writeAPIError(w, http.StatusBadRequest, "invalid_domain", fmt.Sprintf("invalid compute domain %q", domain))
		return
	}

	reg, exists := s.compute.lookup(domain)
	if !exists {
		writeAPIError(w, http.StatusNotFound, "unsupported_domain", fmt.Sprintf("compute domain %q is not registered", domain))
		return
	}
	if reg.requireMutate && !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q is not permitted to invoke %q compute", sess.User.Role, domain))
		return
	}

	var req ComputeRequest
	if r.Body != nil {
		if err := decodeJSONOptional(r, &req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}

	select {
	case s.compute.sem <- struct{}{}:
		defer func() { <-s.compute.sem }()
	case <-r.Context().Done():
		writeAPIError(w, http.StatusServiceUnavailable, "compute_cancelled", "compute request cancelled while waiting for worker slot")
		return
	case <-s.shutdownCtx.Done():
		writeAPIError(w, http.StatusServiceUnavailable, "server_shutting_down", "server shutting down")
		return
	}

	computeCtx, computeCancel := context.WithTimeout(r.Context(), s.compute.timeout)
	defer computeCancel()

	rm.mu.RLock()
	cur := rm.history.current()
	docCopy := bytes.Clone(cur.raw)
	revID := cur.revision
	rm.mu.RUnlock()

	jobID := fmt.Sprintf("job_%s_%d", domain, s.compute.jobCounter.Add(1))
	start := time.Now().UTC()

	s.compute.recordStart(&ComputeJobRecord{
		JobID:      jobID,
		ProjectID:  rm.id,
		RevisionID: revID,
		Domain:     domain,
		Author:     sess.User.Username,
		Status:     "running",
		Stage:      "running",
		Progress:   0.1,
		StartedAt:  start,
	})

	reportProgress := func(stage string, progress float64) {
		s.compute.updateProgress(jobID, stage, progress)
		rm.broadcast(EventJobProgress, JobProgressEvent{
			JobID:      jobID,
			Domain:     domain,
			RevisionID: revID,
			Author:     sess.User.Username,
			Stage:      stage,
			Progress:   progress,
		})
	}
	reportProgress("running", 0.1)

	data, err := reg.runner.Run(computeCtx, ComputeJobContext{
		JobID:          jobID,
		ProjectID:      rm.id,
		RevisionID:     revID,
		Domain:         domain,
		Author:         sess.User.Username,
		Role:           sess.User.Role,
		Document:       docCopy,
		Params:         req.Params,
		ReportProgress: reportProgress,
	})
	elapsed := time.Since(start).Milliseconds()

	if err != nil {
		s.compute.recordFinish(jobID, "failed", elapsed, err.Error())
		rm.broadcast(EventJobCompleted, JobCompletedEvent{
			JobID:      jobID,
			Domain:     domain,
			RevisionID: revID,
			Author:     sess.User.Username,
			Status:     "failed",
			ElapsedMS:  elapsed,
			Error:      err.Error(),
		})
		writeJSON(w, http.StatusUnprocessableEntity, ComputeResult{
			JobID:      jobID,
			ProjectID:  rm.id,
			RevisionID: revID,
			Domain:     domain,
			Status:     "failed",
			ElapsedMS:  elapsed,
			Error:      err.Error(),
		})
		return
	}

	s.compute.recordFinish(jobID, "completed", elapsed, "")
	rm.broadcast(EventJobCompleted, JobCompletedEvent{
		JobID:      jobID,
		Domain:     domain,
		RevisionID: revID,
		Author:     sess.User.Username,
		Status:     "completed",
		ElapsedMS:  elapsed,
	})

	writeJSON(w, http.StatusOK, ComputeResult{
		JobID:      jobID,
		ProjectID:  rm.id,
		RevisionID: revID,
		Domain:     domain,
		Status:     "completed",
		ElapsedMS:  elapsed,
		Data:       data,
	})
}

func (s *Server) handleListComputeJobs(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	if _, ok := s.getRoom(id); !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"project_id": id,
		"domains":    s.compute.Domains(),
		"jobs":       s.compute.ListJobs(id),
	})
}

func (s *Server) handleGetComputeJob(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	if _, ok := s.getRoom(id); !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	jobID := r.PathValue("job_id")
	rec, ok := s.compute.GetJob(jobID)
	if !ok || rec.ProjectID != id {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("compute job %q not found", jobID))
		return
	}
	writeJSON(w, http.StatusOK, rec)
}
