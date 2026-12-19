package appkit

import (
	"errors"
	"sync"
	"time"
)

// DebouncedAutosave schedules background saves when marked dirty, coalescing
// bursts of edits into a single save after debounceInterval without leaking
// goroutines on Stop.
type DebouncedAutosave struct {
	mu       sync.Mutex
	saveMu   sync.Mutex
	debounce time.Duration
	saveFn   func() error
	dirty    bool
	running  bool
	stopCh   chan struct{}
	wakeCh   chan struct{}
	doneCh   chan struct{}
	lastErr  error
	saves    int
}

// NewDebouncedAutosave constructs a DebouncedAutosave controller.
func NewDebouncedAutosave(debounce time.Duration, saveFn func() error) *DebouncedAutosave {
	if debounce <= 0 {
		debounce = 2 * time.Second
	}
	return &DebouncedAutosave{
		debounce: debounce,
		saveFn:   saveFn,
	}
}

// Start launches the background autosave loop. Calling Start when already
// running is a no-op.
func (a *DebouncedAutosave) Start() {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return
	}
	a.running = true
	a.stopCh = make(chan struct{})
	a.wakeCh = make(chan struct{}, 1)
	a.doneCh = make(chan struct{})
	stopCh, wakeCh, doneCh := a.stopCh, a.wakeCh, a.doneCh
	a.mu.Unlock()

	go a.loop(stopCh, wakeCh, doneCh)
}

func (a *DebouncedAutosave) loop(stopCh, wakeCh, doneCh chan struct{}) {
	defer close(doneCh)
	var timer *time.Timer
	var timerCh <-chan time.Time

	stopTimer := func() {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timerCh = nil
		}
	}
	defer stopTimer()

	for {
		select {
		case <-stopCh:
			return
		case <-wakeCh:
			a.mu.Lock()
			d := a.debounce
			a.mu.Unlock()
			stopTimer()
			if timer == nil {
				timer = time.NewTimer(d)
			} else {
				timer.Reset(d)
			}
			timerCh = timer.C
		case <-timerCh:
			timerCh = nil
			_ = a.FlushNow()
		}
	}
}

// MarkDirty flags pending unsaved state and resets the debounce window.
func (a *DebouncedAutosave) MarkDirty() {
	a.mu.Lock()
	a.dirty = true
	wakeCh := a.wakeCh
	running := a.running
	a.mu.Unlock()
	if running && wakeCh != nil {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}
}

// FlushNow synchronously invokes saveFn if dirty and clears the dirty flag.
// Concurrent flushes are serialized via saveMu while MarkDirty stays non-blocking.
func (a *DebouncedAutosave) FlushNow() error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()

	a.mu.Lock()
	if !a.dirty {
		a.mu.Unlock()
		return nil
	}
	fn := a.saveFn
	a.dirty = false
	a.mu.Unlock()

	if fn == nil {
		return errors.New("appkit: nil autosave callback")
	}
	err := fn()
	a.mu.Lock()
	a.lastErr = err
	if err == nil {
		a.saves++
	} else {
		a.dirty = true
	}
	a.mu.Unlock()
	return err
}

// Stop halts the background goroutine and waits for it to exit. If flushFinal
// is true, any remaining dirty state is flushed before returning.
func (a *DebouncedAutosave) Stop(flushFinal bool) error {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		if flushFinal {
			return a.FlushNow()
		}
		return nil
	}
	a.running = false
	stopCh := a.stopCh
	doneCh := a.doneCh
	a.mu.Unlock()

	close(stopCh)
	<-doneCh
	if flushFinal {
		return a.FlushNow()
	}
	return nil
}

// Stats returns (successfulSaveCount, isDirty, lastErr).
func (a *DebouncedAutosave) Stats() (int, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saves, a.dirty, a.lastErr
}
