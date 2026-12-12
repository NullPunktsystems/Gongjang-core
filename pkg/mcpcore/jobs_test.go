package mcpcore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func waitJob(t *testing.T, jm *JobManager, id string) JobRecord {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec, err := jm.Wait(ctx, id)
	if err != nil {
		t.Fatalf("Wait(%s): %v", id, err)
	}
	return rec
}

func TestJobCompletesWithProgress(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{})
	var mu sync.Mutex
	var seen []string
	parent := WithProgress(context.Background(), func(p, total float64, msg string) {
		mu.Lock()
		seen = append(seen, fmt.Sprintf("%g/%g %s", p, total, msg))
		mu.Unlock()
	})
	rec, err := jm.Submit(parent, "solve", 0, func(ctx context.Context) (*CallToolResult, error) {
		ReportProgress(ctx, 1, 2, "half")
		return TextResult("ok")
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != JobRunning || rec.JobID != "job_000001" || rec.RunID != "run_000001" || rec.ToolName != "solve" {
		t.Fatalf("initial record = %+v", rec)
	}
	done := waitJob(t, jm, rec.JobID)
	if done.Status != JobCompleted || done.Progress != 1 || done.Result == nil || done.EndedAt.IsZero() {
		t.Fatalf("final record = %+v", done)
	}
	if done.Message != "half" {
		t.Fatalf("message = %q", done.Message)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "1/2 half" {
		t.Fatalf("upstream progress = %v", seen)
	}
}

func TestJobOutlivesParentCancel(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{})
	parent, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	rec, err := jm.Submit(parent, "t", 0, func(ctx context.Context) (*CallToolResult, error) {
		select {
		case <-release:
			return TextResult("ok")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	close(release)
	if got := waitJob(t, jm, rec.JobID); got.Status != JobCompleted {
		t.Fatalf("status = %s, want completed", got.Status)
	}
}

func TestJobBudgetExceeded(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{MaxConcurrentJobs: 1})
	block := make(chan struct{})
	rec, err := jm.Submit(context.Background(), "t", 0, func(context.Context) (*CallToolResult, error) {
		<-block
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if jm.Active() != 1 {
		t.Fatalf("Active = %d", jm.Active())
	}
	_, err = jm.Submit(context.Background(), "t", 0, func(context.Context) (*CallToolResult, error) { return nil, nil })
	var de *DomainError
	if !errors.As(err, &de) || de.Code != ErrBudgetExceeded {
		t.Fatalf("err = %v, want budget exceeded", err)
	}
	close(block)
	waitJob(t, jm, rec.JobID)
	if _, err := jm.Submit(context.Background(), "t", 0, func(context.Context) (*CallToolResult, error) { return nil, nil }); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
}

func TestJobCancelTimeoutFailurePanic(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{MaxConcurrentJobs: 8})
	blocking := func(ctx context.Context) (*CallToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	cancelled, _ := jm.Submit(context.Background(), "c", 0, blocking)
	timedOut, _ := jm.Submit(context.Background(), "t", 20*time.Millisecond, blocking)
	failed, _ := jm.Submit(context.Background(), "f", 0, func(context.Context) (*CallToolResult, error) {
		return nil, &DomainError{Code: "CUSTOM", Message: "bad input"}
	})
	plain, _ := jm.Submit(context.Background(), "p", 0, func(context.Context) (*CallToolResult, error) {
		return nil, errors.New("plain")
	})
	panicked, _ := jm.Submit(context.Background(), "x", 0, func(context.Context) (*CallToolResult, error) {
		panic("boom")
	})
	isErr, _ := jm.Submit(context.Background(), "e", 0, func(context.Context) (*CallToolResult, error) {
		return ErrorResult(&DomainError{Code: "X"}), nil
	})

	if !jm.Cancel(cancelled.JobID) {
		t.Fatal("Cancel returned false")
	}
	if jm.Cancel("job_missing") {
		t.Fatal("Cancel of unknown job returned true")
	}

	tests := []struct {
		id     string
		status JobState
		errMsg string
	}{
		{cancelled.JobID, JobCancelled, "cancelled"},
		{timedOut.JobID, JobFailed, "timeout budget exceeded"},
		{failed.JobID, JobFailed, "CUSTOM: bad input"},
		{plain.JobID, JobFailed, "plain"},
		{panicked.JobID, JobFailed, "job panic: boom"},
		{isErr.JobID, JobFailed, ""},
	}
	for _, tt := range tests {
		rec := waitJob(t, jm, tt.id)
		if rec.Status != tt.status || rec.ErrMsg != tt.errMsg || rec.Result == nil || !rec.Result.IsError {
			t.Errorf("%s: got status=%s err=%q result=%+v, want %s %q", tt.id, rec.Status, rec.ErrMsg, rec.Result, tt.status, tt.errMsg)
		}
	}
	if got := len(jm.List()); got != 6 {
		t.Fatalf("List len = %d", got)
	}
}

func TestJobTimeoutClamp(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{MaxTimeout: 30 * time.Millisecond})
	rec, err := jm.Submit(context.Background(), "t", time.Hour, func(ctx context.Context) (*CallToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := waitJob(t, jm, rec.JobID); got.ErrMsg != "timeout budget exceeded" {
		t.Fatalf("clamp not applied: %+v", got)
	}
}

func TestJobPruneAndCancelAll(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{MaxConcurrentJobs: 4, MaxRetainedJobs: 2})
	var last string
	for range 5 {
		rec, err := jm.Submit(context.Background(), "q", 0, func(context.Context) (*CallToolResult, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		waitJob(t, jm, rec.JobID)
		last = rec.JobID
	}
	list := jm.List()
	if len(list) != 2 || list[1].JobID != last {
		t.Fatalf("retained = %+v", list)
	}
	if _, ok := jm.Get("job_000001"); ok {
		t.Fatal("oldest job not pruned")
	}

	r1, _ := jm.Submit(context.Background(), "b", 0, func(ctx context.Context) (*CallToolResult, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	jm.CancelAll()
	if got := waitJob(t, jm, r1.JobID); got.Status != JobCancelled {
		t.Fatalf("CancelAll: %s", got.Status)
	}
}

func TestJobWaitErrors(t *testing.T) {
	t.Parallel()
	jm := NewJobManager(BudgetConfig{})
	if _, err := jm.Wait(context.Background(), "nope"); err == nil {
		t.Fatal("Wait on unknown job succeeded")
	}
	block := make(chan struct{})
	defer close(block)
	rec, _ := jm.Submit(context.Background(), "b", 0, func(context.Context) (*CallToolResult, error) {
		<-block
		return nil, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := jm.Wait(ctx, rec.JobID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait err = %v", err)
	}
}

func TestProgressFromContextNoop(t *testing.T) {
	t.Parallel()
	ReportProgress(context.Background(), 1, 1, "no listener")
	if WithProgress(context.Background(), nil) != context.Background() {
		t.Fatal("nil ProgressFunc should not wrap context")
	}
}
