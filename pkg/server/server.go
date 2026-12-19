package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

const (
	pbkdf2Iterations   = 100_000
	pbkdf2KeyLen       = 32
	maxHistoryDepth    = 256
	maxProjectFileSize = 64 << 20
)

// UserSeed defines a pre-configured user account for enterprise or dev mode.
type UserSeed struct {
	Username    string
	Password    string
	DisplayName string
	Role        Role
	ColorHex    string
}

// ProjectSeed defines an optional initial project seeded on server startup.
type ProjectSeed struct {
	ID          string
	Name        string
	Template    string
	Description string
	Document    json.RawMessage
}

// Config configures a Server instance for either Integrated Singleplayer or Enterprise Hosted mode.
type Config struct {
	ListenAddr           string        // e.g. "127.0.0.1:0" or ":8443"
	DataDir              string        // Optional persistent directory for projects and blind vaults
	Users                []UserSeed    // Pre-seeded user accounts
	InitialProjects      []ProjectSeed // Optional projects to seed if not already persisted
	Adapter              DomainAdapter // Optional domain adapter (defaults to DefaultDomainAdapter)
	VaultFormat          *vault.Format // Optional blind vault format (defaults to vault.DefaultFormat)
	Integrated           bool          // Singleplayer integrated localhost server mode
	LocalPeerMode        bool          // Local LAN/SSH-tunnel peer sync mode (Pro up to 3 peers; Enterprise-only endpoints disabled)
	SessionTTL           time.Duration // Defaults to 24h
	MaxConcurrentCompute int           // Optional compute concurrency limit (defaults to 4)
	ComputeTimeout       time.Duration // Optional per-job compute timeout (defaults to 120s)
	MaxVaultsPerUser     int           // Optional per-user blind vault count cap (defaults to 64)
	MaxTotalVaultBytes   int64         // Optional global blind vault byte cap (defaults to 512 MiB)
	MaxCommitsPerVault   int           // Optional per-vault commit count cap (defaults to 256)
	MaxCommitsPerProject int                   // Optional per-project VCS commit count cap (defaults to 1000)
	MaxProjectVCSBytes   int64                 // Optional per-project VCS snapshot byte cap (defaults to 128 MiB)
	RequireLicense       bool                  // Require a verified server-enabled .nplic license on startup
	LicenseStatus        *license.Status       // Optional pre-verified license status (skips license.Discover when set)
	LicensePath          string                // Optional explicit .nplic path for license.Discover fallback
	LicenseVerifyOpts    license.VerifyOptions // Optional injectable clock/keyring for deterministic verification
	SeatTTL              time.Duration         // Active concurrent seat lease window (defaults to 15m)
	RequireProtectedMain bool                  // Enforce Lead-Reviewer approval on protected main branch & governed library publishing
	TrustedSignOffKeys   map[string]ed25519.PublicKey // Optional trusted signer_id -> Ed25519 pubkey map ("*" wildcard supported)
	CIServiceSigningKey  ed25519.PrivateKey           // Optional Ed25519 signing key for minting npsvc. CI service tokens
	CIServicePublicKeys  []ed25519.PublicKey          // Trusted Ed25519 public keys for verifying npsvc. CI service tokens
	LTSPolicy            LTSPolicy                    // Optional CI LTS / version-pinning metadata & enforcement policy
	OIDCProvider         OIDCProvider                 // Optional zero-cloud-lock-in OIDC provider hook
	SSOAssertionVerifier SSOAssertionVerifier         // Optional zero-cloud-lock-in SSO assertion verifier hook
	SSOExpectedAudience  string                       // Server-configured expected audience for SSO assertions
	DelegatedRootPubKey  ed25519.PublicKey            // Optional Nullpunkt root Ed25519 public key for 3-tier offline seat chains
	DelegatedOrgCert     *DelegatedOrgCert            // Optional air-gapped intermediate org certificate
	DelegatedOrgPrivKey  ed25519.PrivateKey           // Optional air-gapped intermediate org signing key for 24h seat leases
	Now                  func() time.Time             // Optional injectable clock for deterministic tests
}

type storedUser struct {
	User     User
	SaltHex  string
	PassHash []byte
}

type sseSubscriber struct {
	id   uint64
	user User
	ch   chan SSEEvent
}

type docEntry struct {
	revision RevisionID
	parent   RevisionID
	meta     ProjectMeta
	raw      json.RawMessage
}

type docHistory struct {
	entries []docEntry
	cursor  int
}

func newDocHistory(initial json.RawMessage, meta ProjectMeta) *docHistory {
	entry := docEntry{
		revision: computeRevisionID(initial),
		meta:     meta,
		raw:      bytes.Clone(initial),
	}
	return &docHistory{
		entries: []docEntry{entry},
		cursor:  0,
	}
}

func computeRevisionID(raw []byte) RevisionID {
	sum := sha256.Sum256(raw)
	return RevisionID("rev_" + hex.EncodeToString(sum[:12]))
}

func (h *docHistory) current() docEntry {
	return h.entries[h.cursor]
}

func (h *docHistory) commit(raw json.RawMessage, meta ProjectMeta) docEntry {
	prev := h.entries[h.cursor]
	entry := docEntry{
		revision: computeRevisionID(raw),
		parent:   prev.revision,
		meta:     meta,
		raw:      bytes.Clone(raw),
	}
	h.entries = append(h.entries[:h.cursor+1], entry)
	if len(h.entries) > maxHistoryDepth {
		trim := len(h.entries) - maxHistoryDepth
		h.entries = h.entries[trim:]
	}
	h.cursor = len(h.entries) - 1
	return entry
}

func (h *docHistory) undo() (docEntry, error) {
	if h.cursor <= 0 {
		return docEntry{}, errors.New("nothing to undo")
	}
	h.cursor--
	return h.entries[h.cursor], nil
}

func (h *docHistory) redo() (docEntry, error) {
	if h.cursor+1 >= len(h.entries) {
		return docEntry{}, errors.New("nothing to redo")
	}
	h.cursor++
	return h.entries[h.cursor], nil
}

type projectRoom struct {
	mu            sync.RWMutex
	id            string
	history       *docHistory
	vcs           *projectVCS
	updatedAt     time.Time
	revisionSeq   int64
	presence      map[string]Presence
	protectedMain bool
	reviews       map[string]*ReviewRequest
	reviewOrder   []string
	signoffs      []DesignSignOffEnvelope

	subMu       sync.Mutex
	subscribers map[uint64]*sseSubscriber
	nextSubID   uint64
	nextEventID atomic.Int64
}

func newProjectRoom(id string, canonicalDoc json.RawMessage, meta ProjectMeta, author string) *projectRoom {
	return &projectRoom{
		id:          id,
		history:     newDocHistory(canonicalDoc, meta),
		vcs:         newProjectVCS(canonicalDoc, author),
		updatedAt:   time.Now().UTC(),
		revisionSeq: 1,
		presence:    make(map[string]Presence),
		reviews:     make(map[string]*ReviewRequest),
		subscribers: make(map[uint64]*sseSubscriber),
	}
}

func (r *projectRoom) addSubscriber(u User) *sseSubscriber {
	r.subMu.Lock()
	defer r.subMu.Unlock()
	r.nextSubID++
	sub := &sseSubscriber{
		id:   r.nextSubID,
		user: u,
		ch:   make(chan SSEEvent, 64),
	}
	r.subscribers[sub.id] = sub
	return sub
}

func (r *projectRoom) removeSubscriber(id uint64) {
	r.subMu.Lock()
	defer r.subMu.Unlock()
	delete(r.subscribers, id)
}

func (r *projectRoom) activeSubscriberCount() int {
	r.subMu.Lock()
	defer r.subMu.Unlock()
	return len(r.subscribers)
}

func (r *projectRoom) broadcast(evType EventType, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := SSEEvent{
		ID:        r.nextEventID.Add(1),
		Type:      evType,
		ProjectID: r.id,
		Timestamp: time.Now().UTC(),
		Data:      raw,
	}
	r.subMu.Lock()
	defer r.subMu.Unlock()
	for _, sub := range r.subscribers {
		select {
		case sub.ch <- ev:
		default:
			// Drop oldest event if subscriber buffer is full so a slow client never stalls the hub.
			select {
			case <-sub.ch:
			default:
			}
			select {
			case sub.ch <- ev:
			default:
			}
		}
	}
}

// Server is Gongjang Core's authoritative HTTP + SSE collaborative backend.
type Server struct {
	cfg       Config
	adapter   DomainAdapter
	startedAt time.Time

	authMu   sync.RWMutex
	users    map[string]*storedUser
	sessions map[string]*Session

	cmdMu    sync.RWMutex
	commands map[string]CommandHandler

	roomsMu sync.RWMutex
	rooms   map[string]*projectRoom

	vaultsMu sync.RWMutex
	vaults   map[string]*BlindVaultRecord

	compute *ComputeScheduler

	licenseStatus *license.Status
	seats         *seatTracker

	audit          *AuditLog
	library        *orgLibraryStore
	ciAuth         *ciAuthState
	signOffKeysMu  sync.RWMutex
	signOffKeys    map[string]ed25519.PublicKey
	delegatedSeats *DelegatedSeatAllocator

	integratedToken string
	integratedUser  User

	mux        *http.ServeMux
	httpServer *http.Server
	netMu      sync.RWMutex
	listener   net.Listener
	addr       string

	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	closedCh       chan struct{}
	closeOnce      sync.Once
	wg             sync.WaitGroup
}

var defaultUserPalette = []string{
	"#38BDF8", "#34D399", "#FBBF24", "#F472B6", "#A78BFA", "#FB7185", "#2DD4BF", "#F97316",
}

// New constructs a configured Server without binding a network socket yet.
// Call Start(ctx) or ListenAndServeTLS() to begin accepting connections.
func New(cfg Config) (*Server, error) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:0"
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 24 * time.Hour
	}
	if cfg.SeatTTL <= 0 {
		cfg.SeatTTL = defaultSeatTTL
	}
	if cfg.LocalPeerMode {
		if err := validateLocalPeerListenAddr(cfg.ListenAddr); err != nil {
			return nil, err
		}
	}
	licStatus, err := resolveAndVerifyLicense(cfg)
	if err != nil {
		return nil, err
	}
	var seats *seatTracker
	if cfg.LocalPeerMode {
		maxPeers := license.ProMaxLocalPeers
		if licStatus != nil && licStatus.LocalPeerCollabAllowed() {
			maxPeers = licStatus.MaxLocalPeers()
		}
		seats = newSeatTracker(maxPeers, cfg.SeatTTL)
	} else if cfg.RequireLicense && licStatus != nil && licStatus.Payload != nil {
		seats = newSeatTracker(licStatus.Payload.Seats, cfg.SeatTTL)
	}
	adapter := cfg.Adapter
	if adapter == nil {
		adapter = DefaultDomainAdapter{}
	}

	sctx, scancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:            cfg,
		adapter:        adapter,
		startedAt:      time.Now().UTC(),
		users:          make(map[string]*storedUser),
		sessions:       make(map[string]*Session),
		commands:       make(map[string]CommandHandler),
		rooms:          make(map[string]*projectRoom),
		vaults:         make(map[string]*BlindVaultRecord),
		compute:        NewComputeScheduler(cfg.MaxConcurrentCompute, cfg.ComputeTimeout),
		licenseStatus:  licStatus,
		seats:          seats,
		mux:            http.NewServeMux(),
		shutdownCtx:    sctx,
		shutdownCancel: scancel,
		closedCh:       make(chan struct{}),
	}

	for i, u := range cfg.Users {
		if err := s.registerUser(u, i); err != nil {
			scancel()
			return nil, err
		}
	}

	if cfg.Integrated {
		localUser := User{
			ID:          "usr_local",
			Username:    "local",
			DisplayName: "Local Engineer",
			Role:        RoleEngineer,
			ColorHex:    defaultUserPalette[0],
		}
		tok, err := randomHexToken("gj_tok_", 32)
		if err != nil {
			scancel()
			return nil, err
		}
		now := time.Now().UTC()
		s.integratedUser = localUser
		s.integratedToken = tok
		s.sessions[tok] = &Session{
			Token:     tok,
			User:      localUser,
			CreatedAt: now,
			ExpiresAt: now.Add(365 * 24 * time.Hour),
		}
	}

	if cfg.DataDir != "" {
		if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
			scancel()
			return nil, fmt.Errorf("server: create data dir: %w", err)
		}
		if err := s.loadPersistedProjects(); err != nil {
			scancel()
			return nil, err
		}
		if err := s.loadPersistedVaults(); err != nil {
			scancel()
			return nil, err
		}
	}

	if err := s.initEnterpriseGovernance(); err != nil {
		scancel()
		return nil, err
	}

	if err := s.seedInitialProjects(); err != nil {
		scancel()
		return nil, err
	}

	s.registerRoutes()
	s.httpServer = &http.Server{
		Handler:           s.mux,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         NewPQTLSConfig(),
	}
	return s, nil
}

// StartIntegrated launches an ephemeral localhost singleplayer server on 127.0.0.1:0
// with an auto-provisioned local engineer session token.
func StartIntegrated(ctx context.Context, opts ...func(*Config)) (*Server, error) {
	cfg := Config{
		ListenAddr: "127.0.0.1:0",
		Integrated: true,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&cfg)
		}
	}
	s, err := New(cfg)
	if err != nil {
		return nil, err
	}
	if err := s.Start(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// StartLocalPeer launches a loopback/LAN/SSH-tunnel local-peer collaboration
// server enforcing Pro 3-peer licensing and blocking Enterprise-only endpoints.
func StartLocalPeer(ctx context.Context, opts ...func(*Config)) (*Server, error) {
	cfg := Config{
		ListenAddr:     "127.0.0.1:0",
		LocalPeerMode:  true,
		RequireLicense: true,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&cfg)
		}
	}
	cfg.LocalPeerMode = true
	s, err := New(cfg)
	if err != nil {
		return nil, err
	}
	if err := s.Start(ctx); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}
// Registered handlers take precedence over DomainAdapter.ApplyCommand for the same op.
func (s *Server) RegisterCommand(op string, handler CommandHandler) error {
	op = strings.ToLower(strings.TrimSpace(op))
	if op == "" {
		return errors.New("server: command op must not be empty")
	}
	if handler == nil {
		return fmt.Errorf("server: nil handler for command %q", op)
	}
	s.cmdMu.Lock()
	s.commands[op] = handler
	s.cmdMu.Unlock()
	return nil
}

// RegisterCompute registers a ComputeRunner for domain.
func (s *Server) RegisterCompute(domain ComputeDomain, runner ComputeRunner) error {
	return s.compute.Register(domain, runner, false)
}

// RegisterComputeWithRole registers a ComputeRunner for domain, optionally restricting
// invocation to roles where Role.CanMutate() is true.
func (s *Server) RegisterComputeWithRole(domain ComputeDomain, requireMutate bool, runner ComputeRunner) error {
	return s.compute.Register(domain, runner, requireMutate)
}

// Start binds the configured TCP listener synchronously and serves HTTP/SSE in the background.
// Call Close() to shut down cleanly.
func (s *Server) Start(ctx context.Context) error {
	if err := s.verifyStartupLicense(); err != nil {
		return err
	}
	select {
	case <-s.closedCh:
		return http.ErrServerClosed
	default:
	}
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("server: listen %s: %w", s.cfg.ListenAddr, err)
	}
	s.netMu.Lock()
	select {
	case <-s.closedCh:
		s.netMu.Unlock()
		_ = ln.Close()
		return http.ErrServerClosed
	default:
	}
	s.listener = ln
	s.addr = ln.Addr().String()
	s.netMu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		_ = s.httpServer.Serve(ln)
	}()

	if ctx != nil && ctx.Done() != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			select {
			case <-ctx.Done():
				_ = s.Close()
			case <-s.closedCh:
			}
		}()
	}
	return nil
}

// ListenAndServeTLS starts the server with optional TLS certificates (if both cert and key are provided).
func (s *Server) ListenAndServeTLS(certFile, keyFile string) error {
	if err := s.verifyStartupLicense(); err != nil {
		return err
	}
	select {
	case <-s.closedCh:
		return nil
	default:
	}
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("server: listen %s: %w", s.cfg.ListenAddr, err)
	}
	s.netMu.Lock()
	select {
	case <-s.closedCh:
		s.netMu.Unlock()
		_ = ln.Close()
		return nil
	default:
	}
	s.listener = ln
	s.addr = ln.Addr().String()
	s.netMu.Unlock()
	if certFile != "" && keyFile != "" {
		err = s.httpServer.ServeTLS(ln, certFile, keyFile)
	} else {
		err = s.httpServer.Serve(ln)
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close gracefully terminates all active SSE streams, shuts down the HTTP server,
// and waits for all server goroutines to exit.
func (s *Server) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.shutdownCancel()
		close(s.closedCh)
		if s.httpServer != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				closeErr = err
			}
		}
		s.wg.Wait()
	})
	return closeErr
}

// Addr returns the bound host:port address once started.
func (s *Server) Addr() string {
	s.netMu.RLock()
	defer s.netMu.RUnlock()
	return s.addr
}

// URL returns the base HTTP URL (e.g. "http://127.0.0.1:43210") once started.
func (s *Server) URL() string {
	addr := s.Addr()
	if addr == "" {
		return ""
	}
	return "http://" + addr
}

// Handler returns the server's HTTP handler (useful for httptest or custom embedding).
func (s *Server) Handler() http.Handler { return s.mux }

// IntegratedToken returns the auto-provisioned engineer bearer token in integrated mode.
func (s *Server) IntegratedToken() string { return s.integratedToken }

// NewIntegratedClient returns a pre-authenticated *Client targeting this integrated server.
func (s *Server) NewIntegratedClient() *Client {
	c := NewClient(s.URL())
	c.SetToken(s.integratedToken)
	c.SetVaultFormat(s.vaultFormat())
	return c
}

func (s *Server) canonicalizeDoc(raw json.RawMessage) (json.RawMessage, ProjectMeta, error) {
	return s.adapter.Canonicalize(raw)
}

func (s *Server) applyCommand(ctx context.Context, current json.RawMessage, env CommandEnvelope) (json.RawMessage, DiffSummary, error) {
	op := strings.ToLower(strings.TrimSpace(env.Op))
	s.cmdMu.RLock()
	handler, ok := s.commands[op]
	s.cmdMu.RUnlock()
	if ok {
		return handler(ctx, current, env)
	}
	return s.adapter.ApplyCommand(ctx, current, env)
}

func (s *Server) mergeOptions() MergeOptions {
	return MergeOptions{DerivedMetadataPaths: s.adapter.DerivedMetadataPaths()}
}

func (s *Server) registerUser(seed UserSeed, idx int) error {
	uname := strings.TrimSpace(seed.Username)
	if uname == "" {
		return errors.New("server: user seed missing username")
	}
	role := NormalizeRole(seed.Role)
	if role == "" {
		role = RoleEngineer
	}
	if !role.IsValid() {
		return fmt.Errorf("server: invalid role %q for user %q", role, uname)
	}
	display := seed.DisplayName
	if display == "" {
		display = uname
	}
	color := seed.ColorHex
	if color == "" {
		color = defaultUserPalette[idx%len(defaultUserPalette)]
	}
	saltBytes := make([]byte, 16)
	if _, err := rand.Read(saltBytes); err != nil {
		return err
	}
	saltHex := hex.EncodeToString(saltBytes)
	hash := hashPassword(saltHex, seed.Password)

	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.users[uname] = &storedUser{
		User: User{
			ID:          "usr_" + uname,
			Username:    uname,
			DisplayName: display,
			Role:        role,
			ColorHex:    color,
		},
		SaltHex:  saltHex,
		PassHash: hash,
	}
	return nil
}

func hashPassword(saltHex, password string) []byte {
	key, err := pbkdf2.Key(sha256.New, password, []byte(saltHex), pbkdf2Iterations, pbkdf2KeyLen)
	if err != nil {
		sum := sha256.Sum256([]byte(saltHex + ":" + password))
		return sum[:]
	}
	return key
}

func verifyPassword(saltHex, password string, expected []byte) bool {
	return subtle.ConstantTimeCompare(hashPassword(saltHex, password), expected) == 1
}

func (s *Server) evictExpiredSessionsLocked(now time.Time) {
	for tok, sess := range s.sessions {
		if now.After(sess.ExpiresAt) {
			delete(s.sessions, tok)
		}
	}
}

func randomHexToken(prefix string, nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func (s *Server) projectsDir() string {
	return filepath.Join(s.cfg.DataDir, "projects")
}

func (s *Server) loadPersistedProjects() error {
	dir := s.projectsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("server: read projects dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := sanitizeProjectID(strings.TrimSuffix(entry.Name(), ".json"))
		if id == "" {
			continue
		}
		raw, err := safeio.ReadFileBounded(filepath.Join(dir, entry.Name()), maxProjectFileSize)
		if err != nil {
			continue
		}
		canon, meta, err := s.canonicalizeDoc(raw)
		if err != nil {
			continue
		}
		s.rooms[id] = newProjectRoom(id, canon, meta, "system")
	}
	return nil
}

func (s *Server) persistRoomLocked(id string, canonicalDoc json.RawMessage) {
	if s.cfg.DataDir == "" || len(canonicalDoc) == 0 {
		return
	}
	safeID := sanitizeProjectID(id)
	if safeID == "" {
		return
	}
	path := filepath.Join(s.projectsDir(), safeID+".json")
	_ = safeio.WriteFileAtomic(path, canonicalDoc, 0o600)
}

func (s *Server) seedInitialProjects() error {
	for _, seed := range s.cfg.InitialProjects {
		projID := sanitizeProjectID(seed.ID)
		if projID == "" {
			projID = sanitizeProjectID(seed.Name)
		}
		if projID == "" {
			continue
		}
		if _, exists := s.rooms[projID]; exists {
			continue
		}
		var raw json.RawMessage
		var err error
		if len(bytes.TrimSpace(seed.Document)) > 0 {
			raw = seed.Document
		} else {
			raw, err = s.adapter.NewTemplate(seed.Template, seed.Name, seed.Description)
			if err != nil {
				return fmt.Errorf("server: seed %s: %w", projID, err)
			}
		}
		canon, meta, err := s.canonicalizeDoc(raw)
		if err != nil {
			return fmt.Errorf("server: canonicalize seed %s: %w", projID, err)
		}
		if meta.Name == "" {
			meta.Name = seed.Name
		}
		s.rooms[projID] = newProjectRoom(projID, canon, meta, "system")
		s.persistRoomLocked(projID, canon)
	}
	return nil
}

func (s *Server) getRoom(id string) (*projectRoom, bool) {
	s.roomsMu.RLock()
	defer s.roomsMu.RUnlock()
	rm, ok := s.rooms[id]
	return rm, ok
}
