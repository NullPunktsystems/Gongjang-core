package server

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	defaultSeatTTL = 15 * time.Minute

	// ErrCodeSeatLimitExceeded is the JSON error code returned with HTTP 403
	// when all licensed concurrent seats are occupied.
	ErrCodeSeatLimitExceeded = "license_seat_limit_exceeded"

	// ErrCodeLocalPeerLimitExceeded is the JSON error code returned with HTTP 403
	// when all licensed concurrent local-peer slots (e.g. 3 on Pro) are occupied.
	ErrCodeLocalPeerLimitExceeded = "license_local_peer_limit_exceeded"

	// ErrCodeEnterpriseRequired is the JSON error code returned with HTTP 403
	// when an Enterprise-only endpoint is called in local-peer mode.
	ErrCodeEnterpriseRequired = "enterprise_license_required"
)

// validateLocalPeerListenAddr enforces that LocalPeerMode binds strictly to a
// loopback, RFC1918/ULA private LAN, or link-local unicast address (never a
// wildcard or public routable interface).
func validateLocalPeerListenAddr(addr string) error {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("server: local-peer mode invalid listen address %q: %w", addr, err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return fmt.Errorf("server: local-peer mode requires an explicit loopback or private LAN listen address, got %q", addr)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if idx := strings.IndexByte(host, '%'); idx >= 0 {
		host = host[:idx]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("server: local-peer mode requires a loopback or private LAN IP/localhost, got %q", addr)
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return nil
	}
	return fmt.Errorf("server: local-peer mode cannot bind to non-local address %q", addr)
}

// SeatLimitError is returned with HTTP 403 Forbidden when an authenticated
// request attempts to claim a new seat beyond the license's seat limit.
type SeatLimitError struct {
	Error       string `json:"error"`
	MaxSeats    int    `json:"max_seats"`
	ActiveSeats int    `json:"active_seats"`
}

func resolveAndVerifyLicense(cfg Config) (*license.Status, error) {
	if !cfg.RequireLicense {
		if cfg.LicenseStatus != nil {
			st := *cfg.LicenseStatus
			return &st, nil
		}
		return nil, nil
	}

	var st license.Status
	if cfg.LicenseStatus != nil {
		st = *cfg.LicenseStatus
	} else {
		st = license.Discover(cfg.LicensePath, cfg.LicenseVerifyOpts)
	}
	if cfg.LocalPeerMode {
		if err := verifyLocalPeerLicenseStatus(st); err != nil {
			return nil, err
		}
		return &st, nil
	}
	if err := verifyServerLicenseStatus(st); err != nil {
		return nil, err
	}
	return &st, nil
}

func verifyLocalPeerLicenseStatus(st license.Status) error {
	if !st.Valid || !st.Unlocked || st.Code != license.CodeOK || st.Payload == nil {
		code := st.Code
		if code == "" {
			code = license.CodeNoLicense
		}
		if st.Message != "" {
			return fmt.Errorf("%w: local-peer license verification failed (%s: %s)", license.ErrLocked, code, st.Message)
		}
		return fmt.Errorf("%w: local-peer license verification failed (%s)", license.ErrLocked, code)
	}
	if !st.LocalPeerCollabAllowed() || st.MaxLocalPeers() < 1 {
		return fmt.Errorf("%w: license tier %q does not permit local-peer collaboration", license.ErrLocked, st.Payload.Tier)
	}
	return nil
}

func verifyServerLicenseStatus(st license.Status) error {
	if !st.Valid || st.Payload == nil {
		code := st.Code
		if code == "" {
			code = license.CodeNoLicense
		}
		if st.Message != "" {
			return fmt.Errorf("%w: server license verification failed (%s: %s)", license.ErrLocked, code, st.Message)
		}
		return fmt.Errorf("%w: server license verification failed (%s)", license.ErrLocked, code)
	}
	if !st.Payload.ServerEnabled {
		return fmt.Errorf("%w: license tier %q is missing server_enabled=true", license.ErrLocked, st.Payload.Tier)
	}
	if st.Payload.Seats < 1 {
		return fmt.Errorf("%w: license seat count %d must be >= 1", license.ErrLocked, st.Payload.Seats)
	}
	return nil
}

type seatEntry struct {
	lastSeen time.Time
	sseConns int
}

type seatTracker struct {
	mu       sync.Mutex
	maxSeats int
	ttl      time.Duration
	nowFn    func() time.Time
	active   map[string]*seatEntry
}

func newSeatTracker(maxSeats int, ttl time.Duration) *seatTracker {
	if ttl <= 0 {
		ttl = defaultSeatTTL
	}
	return &seatTracker{
		maxSeats: maxSeats,
		ttl:      ttl,
		nowFn:    func() time.Time { return time.Now().UTC() },
		active:   make(map[string]*seatEntry),
	}
}

func (t *seatTracker) now() time.Time {
	if t.nowFn != nil {
		return t.nowFn()
	}
	return time.Now().UTC()
}

func (t *seatTracker) pruneLocked(now time.Time) {
	for id, entry := range t.active {
		if entry.sseConns <= 0 && now.Sub(entry.lastSeen) > t.ttl {
			delete(t.active, id)
		}
	}
}

func (t *seatTracker) acquire(seatID string) (allowed bool, activeCount int, maxSeats int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	t.pruneLocked(now)

	if entry, ok := t.active[seatID]; ok {
		entry.lastSeen = now
		return true, len(t.active), t.maxSeats
	}
	if len(t.active) >= t.maxSeats {
		return false, len(t.active), t.maxSeats
	}
	t.active[seatID] = &seatEntry{lastSeen: now}
	return true, len(t.active), t.maxSeats
}

func (t *seatTracker) connectSSE(seatID string) (allowed bool, activeCount int, maxSeats int) {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	t.pruneLocked(now)
	if entry, ok := t.active[seatID]; ok {
		entry.lastSeen = now
		entry.sseConns++
		return true, len(t.active), t.maxSeats
	}
	if len(t.active) >= t.maxSeats {
		return false, len(t.active), t.maxSeats
	}
	t.active[seatID] = &seatEntry{lastSeen: now, sseConns: 1}
	return true, len(t.active), t.maxSeats
}

func (t *seatTracker) disconnectSSE(seatID string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry, ok := t.active[seatID]
	if !ok {
		return
	}
	if entry.sseConns > 0 {
		entry.sseConns--
	}
	if entry.sseConns == 0 {
		delete(t.active, seatID)
	}
}

func (t *seatTracker) release(seatID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.active, seatID)
}

func (t *seatTracker) stats() (activeCount int, maxSeats int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLocked(t.now())
	return len(t.active), t.maxSeats
}

func seatIDForRequest(r *http.Request, sess *Session) string {
	if sess != nil {
		if id := strings.TrimSpace(sess.User.ID); id != "" {
			return id
		}
		if uname := strings.TrimSpace(sess.User.Username); uname != "" {
			return uname
		}
	}
	if r != nil {
		if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
			return host
		}
		if addr := strings.TrimSpace(r.RemoteAddr); addr != "" {
			return addr
		}
	}
	return "anonymous"
}

func (s *Server) verifyStartupLicense() error {
	if !s.cfg.RequireLicense {
		return nil
	}
	if s.licenseStatus == nil {
		return fmt.Errorf("%w: server license verification failed (%s)", license.ErrLocked, license.CodeNoLicense)
	}
	if s.cfg.LocalPeerMode {
		return verifyLocalPeerLicenseStatus(*s.licenseStatus)
	}
	return verifyServerLicenseStatus(*s.licenseStatus)
}

func (s *Server) checkSeat(w http.ResponseWriter, r *http.Request, sess *Session) bool {
	if s.seats == nil {
		return true
	}
	allowed, active, maxSeats := s.seats.acquire(seatIDForRequest(r, sess))
	if !allowed {
		errCode := ErrCodeSeatLimitExceeded
		if s.cfg.LocalPeerMode {
			errCode = ErrCodeLocalPeerLimitExceeded
		}
		writeJSON(w, http.StatusForbidden, SeatLimitError{
			Error:       errCode,
			MaxSeats:    maxSeats,
			ActiveSeats: active,
		})
		return false
	}
	return true
}

func (s *Server) connectSSESeat(w http.ResponseWriter, r *http.Request, sess *Session) (func(), bool) {
	if s.seats == nil {
		return func() {}, true
	}
	seatID := seatIDForRequest(r, sess)
	allowed, active, maxSeats := s.seats.connectSSE(seatID)
	if !allowed {
		errCode := ErrCodeSeatLimitExceeded
		if s.cfg.LocalPeerMode {
			errCode = ErrCodeLocalPeerLimitExceeded
		}
		writeJSON(w, http.StatusForbidden, SeatLimitError{
			Error:       errCode,
			MaxSeats:    maxSeats,
			ActiveSeats: active,
		})
		return nil, false
	}
	return func() {
		s.seats.disconnectSSE(seatID)
	}, true
}

func (s *Server) releaseSeat(r *http.Request, sess *Session) {
	if s.seats == nil {
		return
	}
	s.seats.release(seatIDForRequest(r, sess))
}

func (s *Server) licenseHealthMeta() (tier string, activeSeats int, maxSeats int) {
	if s.licenseStatus != nil && s.licenseStatus.Payload != nil {
		tier = s.licenseStatus.Payload.Tier
	}
	if s.seats != nil {
		activeSeats, maxSeats = s.seats.stats()
		return tier, activeSeats, maxSeats
	}
	if s.licenseStatus != nil && s.licenseStatus.Payload != nil {
		maxSeats = s.licenseStatus.Payload.Seats
	}
	return tier, 0, maxSeats
}
