// Package async provides a race-free, domain-agnostic background task runner
// with debounced scheduling, per-task cancellation, progress reporting, and
// UI-thread dirty notification callbacks.
package async

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// TaskStatus describes the lifecycle state of a managed background task.
type TaskStatus string

const (
	StatusPending   TaskStatus = "pending"
	StatusRunning   TaskStatus = "running"
	StatusCompleted TaskStatus = "completed"
	StatusCancelled TaskStatus = "cancelled"
	StatusFailed    TaskStatus = "failed"
)

// TaskProgress is a race-free snapshot of a task's progress and status.
type TaskProgress struct {
	TaskID    string        `json:"task_id"`
	Label     string        `json:"label,omitempty"`
	Stage     string        `json:"stage,omitempty"`
	Completed int           `json:"completed"`
	Total     int           `json:"total"`
	Fraction  float64       `json:"fraction"`
	Status    TaskStatus    `json:"status"`
	Err       string        `json:"err,omitempty"`
	StartedAt time.Time     `json:"started_at"`
	Elapsed   time.Duration `json:"elapsed"`
}

// ProgressReporter is passed to TaskSpec.Run to emit structured progress updates.
type ProgressReporter func(stage string, completed, total int)

// TaskSpec configures one cancellable background task.
type TaskSpec struct {
	ID         string
	Label      string
	Debounce   time.Duration
	Run        func(ctx context.Context, report ProgressReporter) error
	OnProgress func(TaskProgress)
	OnDone     func(TaskProgress, error)
}

type taskSlot struct {
	seq      uint64
	timer    *time.Timer
	cancel   context.CancelFunc
	doneCh   chan struct{}
	doneOnce sync.Once
	progress TaskProgress
}

func (s *taskSlot) markDone() {
	s.doneOnce.Do(func() { close(s.doneCh) })
}

// Runner manages keyed cancellable background tasks with optional debouncing
// and dirty-notification hooks for UI integration.
type Runner struct {
	mu      sync.Mutex
	onDirty func()
	nextID  atomic.Uint64
	tasks   map[string]*taskSlot
	wg      sync.WaitGroup
}

// NewRunner creates a Runner with an optional onDirty callback invoked whenever
// task state or progress changes.
func NewRunner(onDirty func()) *Runner {
	return &Runner{
		onDirty: onDirty,
		tasks:   make(map[string]*taskSlot),
	}
}

// Submit schedules spec for background execution. If another task with the same
// ID is pending or running, its timer/context is cancelled and superseded.
func (r *Runner) Submit(spec TaskSpec) string {
	id := spec.ID
	if id == "" {
		id = fmt.Sprintf("task-%d", r.nextID.Add(1))
	}
	if spec.Run == nil {
		return id
	}

	now := time.Now()
	r.mu.Lock()
	if prev, ok := r.tasks[id]; ok {
		if prev.timer != nil {
			if prev.timer.Stop() {
				prev.markDone()
			}
			prev.timer = nil
		}
		if prev.cancel != nil {
			prev.cancel()
			prev.cancel = nil
		}
	}
	seq := r.nextID.Add(1)
	slot := &taskSlot{
		seq:    seq,
		doneCh: make(chan struct{}),
		progress: TaskProgress{
			TaskID:    id,
			Label:     spec.Label,
			Status:    StatusPending,
			StartedAt: now,
		},
	}
	r.tasks[id] = slot

	start := func() {
		r.execSlot(id, seq, spec, slot)
	}
	if spec.Debounce > 0 {
		slot.timer = time.AfterFunc(spec.Debounce, start)
	} else {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			start()
		}()
	}
	r.mu.Unlock()
	r.notifyDirty()
	return id
}

func (r *Runner) execSlot(id string, seq uint64, spec TaskSpec, slot *taskSlot) {
	ctx, cancel := context.WithCancel(context.Background())

	r.mu.Lock()
	cur := r.tasks[id]
	if cur != slot || cur.seq != seq {
		r.mu.Unlock()
		cancel()
		slot.markDone()
		return
	}
	slot.timer = nil
	slot.cancel = cancel
	slot.progress.Status = StatusRunning
	slot.progress.StartedAt = time.Now()
	startSnap := slot.progress
	r.mu.Unlock()

	if spec.OnProgress != nil {
		spec.OnProgress(startSnap)
	}
	r.notifyDirty()

	report := func(stage string, completed, total int) {
		r.mu.Lock()
		cur := r.tasks[id]
		if cur != slot || cur.seq != seq {
			r.mu.Unlock()
			return
		}
		frac := 0.0
		if total > 0 {
			frac = float64(completed) / float64(total)
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
		}
		slot.progress.Stage = stage
		slot.progress.Completed = completed
		slot.progress.Total = total
		slot.progress.Fraction = frac
		slot.progress.Elapsed = time.Since(slot.progress.StartedAt)
		snap := slot.progress
		r.mu.Unlock()

		if spec.OnProgress != nil {
			spec.OnProgress(snap)
		}
		r.notifyDirty()
	}

	err := spec.Run(ctx, report)
	ctxErr := ctx.Err()
	cancel()

	r.mu.Lock()
	slot.cancel = nil
	slot.progress.Elapsed = time.Since(slot.progress.StartedAt)
	switch {
	case err == nil && ctxErr == nil:
		slot.progress.Status = StatusCompleted
		slot.progress.Fraction = 1.0
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctxErr != nil:
		slot.progress.Status = StatusCancelled
		if err != nil {
			slot.progress.Err = err.Error()
		} else {
			slot.progress.Err = ctxErr.Error()
		}
	default:
		slot.progress.Status = StatusFailed
		slot.progress.Err = err.Error()
	}
	finalSnap := slot.progress
	isCurrent := r.tasks[id] == slot && slot.seq == seq
	r.mu.Unlock()

	slot.markDone()
	if isCurrent && spec.OnDone != nil {
		spec.OnDone(finalSnap, err)
	}
	r.notifyDirty()
}

// Cancel cancels a pending or running task by ID. Returns true if a task was found.
func (r *Runner) Cancel(id string) bool {
	r.mu.Lock()
	slot, ok := r.tasks[id]
	if !ok {
		r.mu.Unlock()
		return false
	}
	wasPending := false
	if slot.timer != nil {
		if slot.timer.Stop() {
			wasPending = true
		}
		slot.timer = nil
	}
	if slot.cancel != nil {
		slot.cancel()
		slot.cancel = nil
	}
	slot.seq = r.nextID.Add(1)
	if slot.progress.Status == StatusPending || slot.progress.Status == StatusRunning {
		slot.progress.Status = StatusCancelled
		slot.progress.Elapsed = time.Since(slot.progress.StartedAt)
	}
	r.mu.Unlock()

	if wasPending {
		slot.markDone()
	}
	r.notifyDirty()
	return true
}

// CancelAll cancels all pending and running tasks.
func (r *Runner) CancelAll() {
	r.mu.Lock()
	ids := make([]string, 0, len(r.tasks))
	for id := range r.tasks {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.Cancel(id)
	}
}

// Wait blocks until the latest submission for id finishes (or returns immediately if unknown).
func (r *Runner) Wait(id string) {
	r.mu.Lock()
	slot, ok := r.tasks[id]
	r.mu.Unlock()
	if !ok || slot == nil {
		return
	}
	<-slot.doneCh
}

// WaitAll blocks until all currently tracked tasks have completed or been cancelled.
func (r *Runner) WaitAll() {
	r.mu.Lock()
	chs := make([]chan struct{}, 0, len(r.tasks))
	for _, slot := range r.tasks {
		chs = append(chs, slot.doneCh)
	}
	r.mu.Unlock()
	for _, ch := range chs {
		<-ch
	}
	r.wg.Wait()
}

// IsRunning reports whether task id is currently pending or running.
func (r *Runner) IsRunning(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot, ok := r.tasks[id]
	if !ok {
		return false
	}
	return slot.progress.Status == StatusPending || slot.progress.Status == StatusRunning
}

// AnyRunning reports whether any task is currently pending or running.
func (r *Runner) AnyRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, slot := range r.tasks {
		if slot.progress.Status == StatusPending || slot.progress.Status == StatusRunning {
			return true
		}
	}
	return false
}

// Snapshot returns the current progress snapshot for id.
func (r *Runner) Snapshot(id string) (TaskProgress, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot, ok := r.tasks[id]
	if !ok {
		return TaskProgress{}, false
	}
	return slot.progress, true
}

// Snapshots returns all tracked task snapshots sorted by TaskID.
func (r *Runner) Snapshots() []TaskProgress {
	r.mu.Lock()
	out := make([]TaskProgress, 0, len(r.tasks))
	for _, slot := range r.tasks {
		out = append(out, slot.progress)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].TaskID < out[j].TaskID })
	return out
}

func (r *Runner) notifyDirty() {
	if r.onDirty != nil {
		r.onDirty()
	}
}
