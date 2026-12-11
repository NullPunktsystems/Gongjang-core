package discordrpc

import (
	"context"
	"sync"
	"time"
)

const (
	defaultIOTimeout      = 2 * time.Second
	defaultUpdateInterval = 3 * time.Second
	defaultInitialBackoff = 5 * time.Second
	defaultMaxBackoff     = 30 * time.Second
	defaultPingInterval   = 15 * time.Second
	backoffMultiplier     = 3
)

// Status is a thread-safe snapshot of the Manager connection state.
type Status struct {
	Connected      bool
	Enabled        bool
	SocketPath     string
	LastError      string
	ActiveClientID string
	SuiteMode      bool
}

// Option configures a Manager created by NewManager.
type Option func(*config)

type config struct {
	socketPath     string
	presenceDir    string
	suite          *SuiteConfig
	enabled        bool
	ioTimeout      time.Duration
	updateInterval time.Duration
	initialBackoff time.Duration
	maxBackoff     time.Duration
	pingInterval   time.Duration
}

// WithSocketPath overrides automatic Discord IPC socket discovery with an explicit path.
func WithSocketPath(path string) Option {
	return func(c *config) {
		c.socketPath = path
	}
}

// WithSuiteCoordination enables automatic multi-app Nullpunkt suite presence coordination.
func WithSuiteCoordination(cfg SuiteConfig) Option {
	return func(c *config) {
		cp := cfg
		c.suite = &cp
	}
}

// WithPresenceDir overrides the directory used for multi-app suite peer records.
func WithPresenceDir(dir string) Option {
	return func(c *config) {
		c.presenceDir = dir
	}
}

// WithEnabled sets the initial enabled state of the Manager (defaults to true).
func WithEnabled(enabled bool) Option {
	return func(c *config) {
		c.enabled = enabled
	}
}

// WithIOTimeout sets the per-operation dial, read, and write deadline (defaults to 2s).
func WithIOTimeout(d time.Duration) Option {
	return func(c *config) {
		if d > 0 {
			c.ioTimeout = d
		}
	}
}

// WithUpdateInterval sets the minimum interval between consecutive SET_ACTIVITY updates (defaults to 3s).
func WithUpdateInterval(d time.Duration) Option {
	return func(c *config) {
		if d > 0 {
			c.updateInterval = d
		}
	}
}

// WithBackoff configures the initial and maximum reconnect backoff durations (defaults to 5s and 30s).
func WithBackoff(initial, maxDur time.Duration) Option {
	return func(c *config) {
		if initial > 0 {
			c.initialBackoff = initial
		}
		if maxDur >= c.initialBackoff {
			c.maxBackoff = maxDur
		}
	}
}

// WithPingInterval configures the idle health-check ping interval (defaults to 15s).
func WithPingInterval(d time.Duration) Option {
	return func(c *config) {
		if d > 0 {
			c.pingInterval = d
		}
	}
}

// Manager maintains a resilient, non-blocking Discord Rich Presence Local IPC session.
type Manager struct {
	clientID string
	cfg      config
	suite    *suiteState

	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once

	wake chan struct{}

	mu             sync.Mutex
	enabled        bool
	connected      bool
	socketPath     string
	lastError      string
	activeClientID string
	suiteMode      bool
	desired        Activity
	hasDesired     bool
	clearPending   bool
}

// NewManager starts a Manager with a single background goroutine.
// Call Close to clear presence and stop the goroutine cleanly.
func NewManager(clientID string, opts ...Option) *Manager {
	cfg := config{
		enabled:        true,
		ioTimeout:      defaultIOTimeout,
		updateInterval: defaultUpdateInterval,
		initialBackoff: defaultInitialBackoff,
		maxBackoff:     defaultMaxBackoff,
		pingInterval:   defaultPingInterval,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		clientID: clientID,
		cfg:      cfg,
		suite:    newSuiteState(cfg.suite, cfg.presenceDir),
		ctx:      ctx,
		cancel:   cancel,
		wake:     make(chan struct{}, 1),
		enabled:  cfg.enabled,
	}

	if clientID == "" {
		m.lastError = ErrEmptyClientID.Error()
	}

	m.wg.Add(1)
	go m.run()
	return m
}

// SetActivity queues a Rich Presence update without blocking.
// Identical activities are deduplicated and rapid updates are coalesced.
func (m *Manager) SetActivity(act Activity) {
	normalized := normalizeActivity(act)

	m.mu.Lock()
	m.desired = normalized
	m.hasDesired = true
	m.clearPending = false
	m.mu.Unlock()

	m.notify()
}

// ClearActivity clears the current Rich Presence activity without disabling the Manager.
func (m *Manager) ClearActivity() {
	m.mu.Lock()
	m.desired = Activity{}
	m.hasDesired = false
	m.clearPending = true
	m.mu.Unlock()

	m.notify()
}

// SetEnabled toggles Discord Rich Presence at runtime.
// Disabling clears the active presence and disconnects; enabling reconnects.
func (m *Manager) SetEnabled(enabled bool) {
	m.mu.Lock()
	changed := m.enabled != enabled
	m.enabled = enabled
	m.mu.Unlock()

	if changed {
		m.notify()
	}
}

// Enabled reports whether Discord Rich Presence is currently enabled.
func (m *Manager) Enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabled
}

// Status returns a thread-safe snapshot of the Manager's current state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{
		Connected:      m.connected,
		Enabled:        m.enabled,
		SocketPath:     m.socketPath,
		LastError:      m.lastError,
		ActiveClientID: m.activeClientID,
		SuiteMode:      m.suiteMode,
	}
}

// Close clears any active presence if connected and stops the background goroutine.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.cancel()
		m.wg.Wait()
	})
	return nil
}

func (m *Manager) notify() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) setStatus(connected bool, socketPath, activeClientID string, suiteMode bool, err error) {
	m.mu.Lock()
	m.connected = connected
	m.socketPath = socketPath
	m.activeClientID = activeClientID
	m.suiteMode = suiteMode
	if err != nil {
		m.lastError = err.Error()
	} else {
		m.lastError = ""
	}
	m.mu.Unlock()
}

func (m *Manager) snapshotDesired() (enabled bool, desired Activity, hasDesired bool, clearPending bool) {
	m.mu.Lock()
	enabled = m.enabled
	desired = m.desired
	hasDesired = m.hasDesired
	clearPending = m.clearPending
	m.mu.Unlock()
	return enabled, desired, hasDesired, clearPending
}

func (m *Manager) run() {
	defer m.wg.Done()

	var client *ipcClient
	var activeClientID string
	var lastSent Activity
	var lastSentValid bool
	var lastSendTime time.Time

	backoff := m.cfg.initialBackoff

	backoffTimer := time.NewTimer(time.Hour)
	stopTimer(backoffTimer)
	defer backoffTimer.Stop()

	coalesceTimer := time.NewTimer(time.Hour)
	stopTimer(coalesceTimer)
	defer coalesceTimer.Stop()

	pingTimer := time.NewTimer(time.Hour)
	stopTimer(pingTimer)
	defer pingTimer.Stop()

	var suiteTimer *time.Timer
	var suiteTick <-chan time.Time
	if m.suite != nil {
		suiteTimer = time.NewTimer(m.suite.pollInterval)
		suiteTick = suiteTimer.C
		defer suiteTimer.Stop()
	}

	disconnect := func(suiteMode bool, err error) {
		if client != nil {
			client.close()
			client = nil
		}
		activeClientID = ""
		lastSentValid = false
		stopTimer(coalesceTimer)
		stopTimer(pingTimer)
		m.setStatus(false, "", "", suiteMode, err)
	}

	defer func() {
		if m.suite != nil {
			m.suite.removeSelf()
		}
		if client != nil {
			client.ioTimeout = min(client.ioTimeout, 500*time.Millisecond)
			_ = client.setActivity(nil)
			client.close()
			client = nil
		}
		m.setStatus(false, "", "", false, nil)
	}()

	for {
		if m.ctx.Err() != nil {
			return
		}

		enabled, desired, hasDesired, clearPending := m.snapshotDesired()

		if !enabled || m.clientID == "" {
			if m.suite != nil {
				m.suite.removeSelf()
			}
			if client != nil {
				_ = client.setActivity(nil)
				disconnect(false, nil)
			}
			backoff = m.cfg.initialBackoff
			select {
			case <-m.ctx.Done():
				return
			case <-m.wake:
			}
			continue
		}

		dec := suiteDecision{
			shouldConnect: true,
			suiteMode:     false,
			clientID:      m.clientID,
			activity:      desired,
			hasActivity:   hasDesired,
		}
		if m.suite != nil {
			dec = m.suite.evaluate(m.clientID, desired, hasDesired, time.Now())
			resetTimer(suiteTimer, m.suite.pollInterval)
		}

		if !dec.shouldConnect {
			if client != nil {
				_ = client.setActivity(nil)
				disconnect(dec.suiteMode, nil)
			} else {
				m.setStatus(false, "", "", dec.suiteMode, nil)
			}
			backoff = m.cfg.initialBackoff
			select {
			case <-m.ctx.Done():
				return
			case <-m.wake:
			case <-suiteTick:
			}
			continue
		}

		// Switch Discord application ID cleanly when transitioning between solo and suite mode.
		if client != nil && activeClientID != dec.clientID {
			_ = client.setActivity(nil)
			disconnect(dec.suiteMode, nil)
			backoff = m.cfg.initialBackoff
		}

		if client == nil {
			conn, path, err := dialSocket(m.ctx, m.cfg.socketPath, m.cfg.ioTimeout)
			if err != nil {
				if m.ctx.Err() != nil {
					return
				}
				m.setStatus(false, "", "", dec.suiteMode, err)
				if !m.waitBackoff(backoffTimer, backoff, suiteTimer) {
					return
				}
				backoff = nextBackoff(backoff, m.cfg.maxBackoff)
				continue
			}

			c := newIPCClient(conn, m.cfg.ioTimeout)
			if err := c.handshake(dec.clientID); err != nil {
				c.close()
				if m.ctx.Err() != nil {
					return
				}
				m.setStatus(false, "", "", dec.suiteMode, err)
				if !m.waitBackoff(backoffTimer, backoff, suiteTimer) {
					return
				}
				backoff = nextBackoff(backoff, m.cfg.maxBackoff)
				continue
			}

			client = c
			activeClientID = dec.clientID
			backoff = m.cfg.initialBackoff
			lastSentValid = false
			m.setStatus(true, path, activeClientID, dec.suiteMode, nil)
			resetTimer(pingTimer, m.cfg.pingInterval)
		}

		if clearPending && !dec.suiteMode {
			if err := client.setActivity(nil); err != nil {
				disconnect(dec.suiteMode, err)
				if !m.waitBackoff(backoffTimer, backoff, suiteTimer) {
					return
				}
				backoff = nextBackoff(backoff, m.cfg.maxBackoff)
				continue
			}
			m.mu.Lock()
			if !m.hasDesired {
				m.clearPending = false
			}
			m.mu.Unlock()
			backoff = m.cfg.initialBackoff
			lastSentValid = false
			lastSendTime = time.Now()
			resetTimer(pingTimer, m.cfg.pingInterval)
			continue
		}

		needsSend := dec.hasActivity && (!lastSentValid || !activitiesEqual(dec.activity, lastSent))
		if needsSend {
			elapsed := time.Since(lastSendTime)
			if !lastSentValid || elapsed >= m.cfg.updateInterval {
				actCopy := dec.activity
				if err := client.setActivity(&actCopy); err != nil {
					disconnect(dec.suiteMode, err)
					if !m.waitBackoff(backoffTimer, backoff, suiteTimer) {
						return
					}
					backoff = nextBackoff(backoff, m.cfg.maxBackoff)
					continue
				}
				backoff = m.cfg.initialBackoff
				lastSent = dec.activity
				lastSentValid = true
				lastSendTime = time.Now()
				stopTimer(coalesceTimer)
				resetTimer(pingTimer, m.cfg.pingInterval)
				continue
			}

			remaining := m.cfg.updateInterval - elapsed
			resetTimer(coalesceTimer, remaining)
			select {
			case <-m.ctx.Done():
				return
			case <-m.wake:
			case <-coalesceTimer.C:
			case <-suiteTick:
			}
			continue
		}

		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-suiteTick:
		case <-pingTimer.C:
			if err := client.ping(); err != nil {
				disconnect(dec.suiteMode, err)
				if !m.waitBackoff(backoffTimer, backoff, suiteTimer) {
					return
				}
				backoff = nextBackoff(backoff, m.cfg.maxBackoff)
				continue
			}
			backoff = m.cfg.initialBackoff
			resetTimer(pingTimer, m.cfg.pingInterval)
		}
	}
}

func (m *Manager) waitBackoff(timer *time.Timer, d time.Duration, suiteTimer *time.Timer) bool {
	resetTimer(timer, d)
	var suiteTick <-chan time.Time
	if suiteTimer != nil {
		suiteTick = suiteTimer.C
	}
	for {
		select {
		case <-m.ctx.Done():
			stopTimer(timer)
			return false
		case <-timer.C:
			return true
		case <-suiteTick:
			if m.suite != nil {
				_, desired, hasDesired, _ := m.snapshotDesired()
				m.suite.writeSelf(desired, hasDesired, time.Now())
				resetTimer(suiteTimer, m.suite.pollInterval)
			}
		case <-m.wake:
			// Only break out of backoff early if the user disabled presence;
			// activity updates while disconnected must not busy-loop dial attempts.
			if !m.Enabled() {
				stopTimer(timer)
				return true
			}
		}
	}
}

func nextBackoff(current, maxDur time.Duration) time.Duration {
	next := current * backoffMultiplier
	if next > maxDur {
		return maxDur
	}
	return next
}

func stopTimer(t *time.Timer) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	stopTimer(t)
	t.Reset(d)
}
