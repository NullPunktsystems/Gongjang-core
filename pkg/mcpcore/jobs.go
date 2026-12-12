package mcpcore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// BudgetConfig bounds async job concurrency, wall-clock time, and history.
type BudgetConfig struct {
	MaxConcurrentJobs int
	DefaultTimeout    time.Duration
	MaxTimeout        time.Duration
	// MaxRetainedJobs caps finished job records kept for job_status.
	MaxRetainedJobs int
}

// DefaultBudgetConfig returns defaults suitable for local and CI servers.
func DefaultBudgetConfig() BudgetConfig {
	return BudgetConfig{
		MaxConcurrentJobs: 4,
		DefaultTimeout:    30 * time.Second,
		MaxTimeout:        30 * time.Minute,
		MaxRetainedJobs:   1024,
	}
}

func (b BudgetConfig) withDefaults() BudgetConfig {
	d := DefaultBudgetConfig()
	if b.MaxConcurrentJobs <= 0 {
		b.MaxConcurrentJobs = d.MaxConcurrentJobs
	}
	if b.DefaultTimeout <= 0 {
		b.DefaultTimeout = d.DefaultTimeout
	}
	if b.MaxTimeout <= 0 {
		b.MaxTimeout = d.MaxTimeout
	}
	if b.MaxRetainedJobs <= 0 {
		b.MaxRetainedJobs = d.MaxRetainedJobs
	}
	return b
}

// JobState is the lifecycle state of an async job.
type JobState string

// Job lifecycle states.
const (
	JobRunning   JobState = "running"
	JobCompleted JobState = "completed"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// JobRecord is a snapshot of an async tool execution.
type JobRecord struct {
	JobID     string          `json:"job_id"`
	RunID     string          `json:"run_id"`
	ToolName  string          `json:"tool_name"`
	Status    JobState        `json:"status"`
	Progress  float64         `json:"progress"`
	Message   string          `json:"message,omitempty"`
	StartedAt time.Time       `json:"started_at"`
	EndedAt   time.Time       `json:"ended_at,omitzero"`
	Result    *CallToolResult `json:"result,omitempty"`
	ErrMsg    string          `json:"error,omitempty"`

	cancel context.CancelFunc
	done   chan struct{}
}

func (r *JobRecord) snapshot() JobRecord {
	cp := *r
	cp.cancel = nil
	cp.done = nil
	return cp
}

// JobFunc is the body of an async job. Use ReportProgress(ctx, ...) to
// publish progress; it updates the job record and any client listener.
type JobFunc func(ctx context.Context) (*CallToolResult, error)

// JobManager runs jobs under a concurrency semaphore with timeouts,
// cooperative cancellation, and bounded history.
type JobManager struct {
	budget BudgetConfig
	sem    chan struct{}
	seq    atomic.Uint64

	mu    sync.RWMutex
	jobs  map[string]*JobRecord
	order []string
}

// NewJobManager constructs a JobManager; zero budget fields take defaults.
func NewJobManager(budget BudgetConfig) *JobManager {
	budget = budget.withDefaults()
	return &JobManager{
		budget: budget,
		sem:    make(chan struct{}, budget.MaxConcurrentJobs),
		jobs:   make(map[string]*JobRecord),
	}
}

// Budget returns the effective budget.
func (jm *JobManager) Budget() BudgetConfig { return jm.budget }

// Submit starts fn in the background and returns its initial record. The
// job outlives parent's cancellation (it keeps parent's values) and ends on
// timeout, Cancel, or CancelAll. A saturated semaphore yields a
// *DomainError with ErrBudgetExceeded. timeout <= 0 means the default;
// values above MaxTimeout are clamped.
func (jm *JobManager) Submit(parent context.Context, toolName string, timeout time.Duration, fn JobFunc) (JobRecord, error) {
	select {
	case jm.sem <- struct{}{}:
	default:
		return JobRecord{}, &DomainError{
			Code:        ErrBudgetExceeded,
			Message:     fmt.Sprintf("max concurrent jobs (%d) reached", jm.budget.MaxConcurrentJobs),
			Remediation: "Wait for an active job via job_status or cancel one via job_cancel.",
		}
	}
	if timeout <= 0 {
		timeout = jm.budget.DefaultTimeout
	}
	timeout = min(timeout, jm.budget.MaxTimeout)

	n := jm.seq.Add(1)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), timeout)
	rec := &JobRecord{
		JobID:     fmt.Sprintf("job_%06d", n),
		RunID:     fmt.Sprintf("run_%06d", n),
		ToolName:  toolName,
		Status:    JobRunning,
		StartedAt: time.Now().UTC(),
		cancel:    cancel,
		done:      make(chan struct{}),
	}
	upstream := ProgressFromContext(parent)
	ctx = WithProgress(ctx, func(progress, total float64, msg string) {
		jm.mu.Lock()
		if total > 0 {
			rec.Progress = progress / total
		}
		rec.Message = msg
		jm.mu.Unlock()
		upstream(progress, total, msg)
	})

	jm.mu.Lock()
	jm.jobs[rec.JobID] = rec
	jm.order = append(jm.order, rec.JobID)
	snap := rec.snapshot()
	jm.mu.Unlock()

	go jm.run(ctx, cancel, rec, fn)
	return snap, nil
}

func (jm *JobManager) run(ctx context.Context, cancel context.CancelFunc, rec *JobRecord, fn JobFunc) {
	res, err := runJob(ctx, fn)

	jm.mu.Lock()
	rec.EndedAt = time.Now().UTC()
	switch {
	case err == nil && (res == nil || !res.IsError):
		rec.Status = JobCompleted
		rec.Progress = 1
		rec.Result = res
	case errors.Is(ctx.Err(), context.Canceled):
		rec.Status = JobCancelled
		rec.ErrMsg = "cancelled"
		rec.Result = ErrorResult(&DomainError{Code: ErrJobCancelled, Message: "job cancelled"})
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		rec.Status = JobFailed
		rec.ErrMsg = "timeout budget exceeded"
		rec.Result = ErrorResult(&DomainError{Code: ErrBudgetExceeded, Message: "job exceeded wall-clock timeout"})
	case err == nil:
		rec.Status = JobFailed
		rec.Result = res
	default:
		rec.Status = JobFailed
		rec.ErrMsg = err.Error()
		var de *DomainError
		if !errors.As(err, &de) {
			de = &DomainError{Code: ErrInternal, Message: err.Error()}
		}
		rec.Result = ErrorResult(de)
	}
	jm.pruneLocked()
	jm.mu.Unlock()

	// Free the slot before waking waiters so a Wait followed by Submit
	// never sees a stale full semaphore.
	cancel()
	<-jm.sem
	close(rec.done)
}

func runJob(ctx context.Context, fn JobFunc) (res *CallToolResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("job panic: %v", r)
		}
	}()
	return fn(ctx)
}

// pruneLocked drops the oldest finished records beyond MaxRetainedJobs.
func (jm *JobManager) pruneLocked() {
	excess := len(jm.jobs) - jm.budget.MaxRetainedJobs
	if excess <= 0 {
		return
	}
	kept := jm.order[:0]
	for _, id := range jm.order {
		rec := jm.jobs[id]
		if excess > 0 && rec.Status != JobRunning {
			delete(jm.jobs, id)
			excess--
			continue
		}
		kept = append(kept, id)
	}
	clear(jm.order[len(kept):])
	jm.order = kept
}

// Get returns a snapshot of the job record.
func (jm *JobManager) Get(jobID string) (JobRecord, bool) {
	jm.mu.RLock()
	defer jm.mu.RUnlock()
	rec, ok := jm.jobs[jobID]
	if !ok {
		return JobRecord{}, false
	}
	return rec.snapshot(), true
}

// Wait blocks until the job finishes or ctx is done.
func (jm *JobManager) Wait(ctx context.Context, jobID string) (JobRecord, error) {
	jm.mu.RLock()
	rec, ok := jm.jobs[jobID]
	var done chan struct{}
	if ok {
		done = rec.done
	}
	jm.mu.RUnlock()
	if !ok {
		return JobRecord{}, &DomainError{Code: ErrJobNotFound, Message: fmt.Sprintf("job %q not found", jobID)}
	}
	select {
	case <-done:
	case <-ctx.Done():
		return JobRecord{}, ctx.Err()
	}
	jm.mu.RLock()
	defer jm.mu.RUnlock()
	return rec.snapshot(), nil
}

// Cancel requests cancellation of a job and reports whether it exists.
// Cancelling a finished job is a no-op.
func (jm *JobManager) Cancel(jobID string) bool {
	jm.mu.RLock()
	rec, ok := jm.jobs[jobID]
	jm.mu.RUnlock()
	if ok {
		rec.cancel()
	}
	return ok
}

// CancelAll cancels every job.
func (jm *JobManager) CancelAll() {
	jm.mu.RLock()
	defer jm.mu.RUnlock()
	for _, rec := range jm.jobs {
		rec.cancel()
	}
}

// List returns snapshots of all retained jobs in submission order.
func (jm *JobManager) List() []JobRecord {
	jm.mu.RLock()
	defer jm.mu.RUnlock()
	out := make([]JobRecord, 0, len(jm.jobs))
	for _, rec := range jm.jobs {
		out = append(out, rec.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].JobID < out[j].JobID })
	return out
}

// Active returns the number of running jobs.
func (jm *JobManager) Active() int { return len(jm.sem) }

type progressKey struct{}

// ProgressFunc receives progress updates; total <= 0 means indeterminate.
type ProgressFunc func(progress, total float64, message string)

// WithProgress returns a context carrying fn for ReportProgress.
func WithProgress(ctx context.Context, fn ProgressFunc) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, progressKey{}, fn)
}

// ProgressFromContext returns the context's ProgressFunc, or a no-op.
func ProgressFromContext(ctx context.Context) ProgressFunc {
	if fn, ok := ctx.Value(progressKey{}).(ProgressFunc); ok {
		return fn
	}
	return func(float64, float64, string) {}
}

// ReportProgress publishes progress through the context's ProgressFunc.
func ReportProgress(ctx context.Context, progress, total float64, message string) {
	ProgressFromContext(ctx)(progress, total, message)
}
