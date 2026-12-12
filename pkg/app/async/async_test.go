package async

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunnerExecuteProgressAndDone(t *testing.T) {
	var dirtyCount atomic.Int32
	var progressSeen atomic.Int32
	var doneStatus atomic.Value

	r := NewRunner(func() { dirtyCount.Add(1) })
	id := r.Submit(TaskSpec{
		ID:    "solver",
		Label: "VLM Refresh",
		Run: func(ctx context.Context, report ProgressReporter) error {
			report("mesh", 1, 2)
			report("solve", 2, 2)
			return nil
		},
		OnProgress: func(p TaskProgress) {
			if p.Stage != "" {
				progressSeen.Add(1)
			}
		},
		OnDone: func(p TaskProgress, err error) {
			doneStatus.Store(p.Status)
		},
	})
	r.Wait(id)

	snap, ok := r.Snapshot(id)
	if !ok || snap.Status != StatusCompleted || snap.Fraction != 1.0 {
		t.Fatalf("unexpected snapshot: ok=%v snap=%+v", ok, snap)
	}
	if progressSeen.Load() < 2 {
		t.Fatalf("expected >=2 progress callbacks, got %d", progressSeen.Load())
	}
	if got := doneStatus.Load(); got != StatusCompleted {
		t.Fatalf("expected OnDone StatusCompleted, got %v", got)
	}
	if dirtyCount.Load() == 0 {
		t.Fatal("expected onDirty to be invoked")
	}
}

func TestRunnerDebounceCoalescesRapidSubmits(t *testing.T) {
	var runs atomic.Int32
	r := NewRunner(nil)
	for i := 0; i < 5; i++ {
		r.Submit(TaskSpec{
			ID:       "refresh",
			Debounce: 30 * time.Millisecond,
			Run: func(ctx context.Context, _ ProgressReporter) error {
				runs.Add(1)
				return nil
			},
		})
	}
	r.Wait("refresh")
	if runs.Load() != 1 {
		t.Fatalf("expected debounced rapid submits to run once, got %d", runs.Load())
	}
}

func TestRunnerCancelPropagatesContext(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	r := NewRunner(nil)

	r.Submit(TaskSpec{
		ID: "long-job",
		Run: func(ctx context.Context, _ ProgressReporter) error {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return ctx.Err()
		},
	})
	<-started
	if !r.Cancel("long-job") {
		t.Fatal("expected Cancel to return true")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for task cancellation")
	}
	r.Wait("long-job")
	snap, _ := r.Snapshot("long-job")
	if snap.Status != StatusCancelled {
		t.Fatalf("expected StatusCancelled, got %s", snap.Status)
	}
}

func TestRunnerFailureStatus(t *testing.T) {
	r := NewRunner(nil)
	r.Submit(TaskSpec{
		ID: "fail-job",
		Run: func(ctx context.Context, _ ProgressReporter) error {
			return errors.New("boom")
		},
	})
	r.Wait("fail-job")
	snap, _ := r.Snapshot("fail-job")
	if snap.Status != StatusFailed || snap.Err != "boom" {
		t.Fatalf("expected failed status with boom, got %+v", snap)
	}
}
