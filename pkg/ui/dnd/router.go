package dnd

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
)

// DropHandler processes a validated drop on the background worker.
type DropHandler func(ctx context.Context, drop ValidatedDrop) error

// DropHandlers binds validated background drop jobs to application actions.
type DropHandlers struct {
	// ByAction dispatches by DropActionKind.
	ByAction map[DropActionKind]DropHandler
	// OnDrop is invoked as a fallback if ByAction has no entry for drop.Action.
	OnDrop       DropHandler
	OnInvalidate func()
	OnDropDone   func(drop ValidatedDrop, err error)
}

// RouterConfig configures the bounded non-blocking OS drag-and-drop router.
type RouterConfig struct {
	QueueCapacity int
	Validation    DropValidationOptions
	Handlers      DropHandlers
}

// RouterSnapshot exposes thread-safe router telemetry for UI feedback and -race tests.
type RouterSnapshot struct {
	Queued     int
	InFlight   int
	Completed  uint64
	Rejected   uint64
	Canceled   uint64
	LastAction DropActionKind
	LastPath   string
	LastError  string
}

type dropJob struct {
	gen     uint64
	rawPath string
	opts    DropValidationOptions
}

// Router validates and dispatches native OS file drops on a bounded background
// worker queue with cancellation so the Gio UI event loop never blocks.
type Router struct {
	queue     chan dropJob
	baseOpts  DropValidationOptions
	handlers  DropHandlers
	closeMu   sync.RWMutex
	closed    bool
	activeGen atomic.Uint64
	inFlight  atomic.Int32
	completed atomic.Uint64
	rejected  atomic.Uint64
	canceled  atomic.Uint64

	mu         sync.Mutex
	jobCancel  context.CancelFunc
	rootCtx    context.Context
	rootCancel context.CancelFunc
	lastAction DropActionKind
	lastPath   string
	lastErr    string
	wg         sync.WaitGroup
}

// NewRouter starts a bounded asynchronous drag-and-drop router.
func NewRouter(cfg RouterConfig) *Router {
	qCap := cfg.QueueCapacity
	if qCap <= 0 {
		qCap = DefaultDropQueueCap
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	handlers := cfg.Handlers
	if len(cfg.Handlers.ByAction) > 0 {
		copied := make(map[DropActionKind]DropHandler, len(cfg.Handlers.ByAction))
		for k, v := range cfg.Handlers.ByAction {
			copied[k] = v
		}
		handlers.ByAction = copied
	}
	r := &Router{
		queue:      make(chan dropJob, qCap),
		baseOpts:   cfg.Validation,
		handlers:   handlers,
		rootCtx:    rootCtx,
		rootCancel: rootCancel,
	}
	r.activeGen.Store(1)
	r.wg.Add(1)
	go r.workerLoop()
	return r
}

// EnqueueFileDrop routes a single native OS dropped path, file:// URI, or
// multiline text/uri-list payload asynchronously onto the bounded drop worker.
func (r *Router) EnqueueFileDrop(uriOrPath string) error {
	if r == nil {
		return ErrDropRouterClosed
	}
	trimmed := strings.TrimSpace(uriOrPath)
	if trimmed == "" {
		err := errors.New("dnd: empty drop payload")
		r.recordFailure("", uriOrPath, err)
		return err
	}
	if strings.ContainsAny(trimmed, "\r\n") {
		_, err := r.EnqueuePayload(trimmed)
		return err
	}
	return r.EnqueuePath(trimmed)
}

// EnqueuePayload parses a raw OS drop payload (text/uri-list or path list) and enqueues
// all paths onto the bounded background worker without blocking the UI goroutine.
func (r *Router) EnqueuePayload(rawPayload string) (int, error) {
	if r == nil {
		return 0, ErrDropRouterClosed
	}
	r.closeMu.RLock()
	isClosed := r.closed
	r.closeMu.RUnlock()
	if isClosed {
		return 0, ErrDropRouterClosed
	}

	paths, err := ParseDropPayload(rawPayload)
	if err != nil {
		r.recordFailure("", rawPayload, err)
		return 0, err
	}
	accepted := 0
	for _, p := range paths {
		if err := r.EnqueuePath(p); err != nil {
			if accepted > 0 {
				return accepted, err
			}
			return 0, err
		}
		accepted++
	}
	return accepted, nil
}

// EnqueuePath performs O(1) non-blocking syntax/extension screening and submits rawPath
// to the bounded background import worker.
func (r *Router) EnqueuePath(rawPath string) error {
	if r == nil {
		return ErrDropRouterClosed
	}
	return r.EnqueuePathWithOptions(rawPath, r.baseOpts)
}

// EnqueuePathWithOptions enqueues a single dropped path with per-drop validation overrides.
func (r *Router) EnqueuePathWithOptions(rawPath string, opts DropValidationOptions) error {
	if r == nil {
		return ErrDropRouterClosed
	}
	if len(opts.Extensions) == 0 {
		opts.Extensions = r.baseOpts.Extensions
	}
	decoded := strings.TrimSpace(rawPath)
	if strings.HasPrefix(strings.ToLower(decoded), "file://") {
		var err error
		decoded, err = DecodeDropEntry(decoded)
		if err != nil {
			r.recordFailure("", rawPath, err)
			return err
		}
	} else if err := RejectControlAndTraversal(decoded); err != nil {
		r.recordFailure("", rawPath, err)
		return err
	}
	if _, _, err := opts.Extensions.Lookup(decoded); err != nil {
		r.recordFailure("", decoded, err)
		return err
	}

	r.closeMu.RLock()
	if r.closed {
		r.closeMu.RUnlock()
		return ErrDropRouterClosed
	}
	job := dropJob{
		gen:     r.activeGen.Load(),
		rawPath: decoded,
		opts:    opts,
	}
	select {
	case r.queue <- job:
		r.closeMu.RUnlock()
		return nil
	default:
		r.closeMu.RUnlock()
		r.recordFailure("", decoded, ErrDropQueueFull)
		return ErrDropQueueFull
	}
}

// CancelActive aborts any active import and invalidates queued drops from the prior generation.
func (r *Router) CancelActive() {
	if r == nil {
		return
	}
	r.activeGen.Add(1)
	r.mu.Lock()
	cancel := r.jobCancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Close cancels active work and waits for the background worker goroutine to exit cleanly.
func (r *Router) Close() {
	if r == nil {
		return
	}
	r.closeMu.Lock()
	if r.closed {
		r.closeMu.Unlock()
		return
	}
	r.closed = true
	close(r.queue)
	r.closeMu.Unlock()

	r.CancelActive()
	r.rootCancel()
	r.wg.Wait()
}

// Snapshot returns a race-free view of queue depth and import counters.
func (r *Router) Snapshot() RouterSnapshot {
	if r == nil {
		return RouterSnapshot{}
	}
	r.mu.Lock()
	lastAction := r.lastAction
	lastPath := r.lastPath
	lastErr := r.lastErr
	r.mu.Unlock()
	return RouterSnapshot{
		Queued:     len(r.queue),
		InFlight:   int(r.inFlight.Load()),
		Completed:  r.completed.Load(),
		Rejected:   r.rejected.Load(),
		Canceled:   r.canceled.Load(),
		LastAction: lastAction,
		LastPath:   lastPath,
		LastError:  lastErr,
	}
}

func (r *Router) workerLoop() {
	defer r.wg.Done()
	for job := range r.queue {
		if r.rootCtx.Err() != nil {
			r.canceled.Add(1)
			continue
		}
		if job.gen != r.activeGen.Load() {
			r.canceled.Add(1)
			continue
		}

		ctx, cancel := context.WithCancel(r.rootCtx)
		r.mu.Lock()
		r.jobCancel = cancel
		r.mu.Unlock()

		r.inFlight.Add(1)
		drop, err := r.executeJob(ctx, job)
		r.inFlight.Add(-1)
		cancel()

		r.mu.Lock()
		r.jobCancel = nil
		if drop.Action != "" {
			r.lastAction = drop.Action
		}
		if drop.CleanPath != "" {
			r.lastPath = drop.CleanPath
		} else {
			r.lastPath = job.rawPath
		}
		if err != nil {
			r.lastErr = err.Error()
		} else {
			r.lastErr = ""
		}
		r.mu.Unlock()

		switch {
		case errors.Is(err, context.Canceled):
			r.canceled.Add(1)
		case err != nil:
			r.rejected.Add(1)
		default:
			r.completed.Add(1)
		}

		if r.handlers.OnDropDone != nil {
			r.handlers.OnDropDone(drop, err)
		}
		if r.handlers.OnInvalidate != nil {
			r.handlers.OnInvalidate()
		}
	}
}

func (r *Router) executeJob(ctx context.Context, job dropJob) (ValidatedDrop, error) {
	if err := ctx.Err(); err != nil {
		return ValidatedDrop{}, err
	}
	if job.gen != r.activeGen.Load() {
		return ValidatedDrop{}, context.Canceled
	}

	drop, err := ValidateAndClassifyDrop(job.rawPath, job.opts)
	if err != nil {
		return drop, err
	}
	if err := ctx.Err(); err != nil {
		return drop, err
	}
	if job.gen != r.activeGen.Load() {
		return drop, context.Canceled
	}

	if fn, ok := r.handlers.ByAction[drop.Action]; ok && fn != nil {
		err = fn(ctx, drop)
	} else if r.handlers.OnDrop != nil {
		err = r.handlers.OnDrop(ctx, drop)
	}
	return drop, err
}

func (r *Router) recordFailure(action DropActionKind, path string, err error) {
	r.rejected.Add(1)
	r.mu.Lock()
	if action != "" {
		r.lastAction = action
	}
	r.lastPath = path
	if err != nil {
		r.lastErr = err.Error()
	}
	r.mu.Unlock()
}
