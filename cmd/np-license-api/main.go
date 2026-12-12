// Command np-license-api runs Nullpunkt's zero-email ("Mullvad-style")
// accountless Paddle Billing v2 webhook & offline Ed25519 .nplic minting daemon.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	TokenPrefix = "NP-PRO-"

	DefaultLoyalty18MonthlyPriceID = "pri_loyalty_18m_15eur_mo"
	DefaultLoyalty36AnnualPriceID  = "pri_loyalty_36m_120eur_yr"
)

// GenerateMullvadToken mints a 128-bit CSPRNG accountless token formatted as
// NP-PRO-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX-XXXX (16 random bytes = 32 hex chars,
// 128 bits of entropy), returning plaintext, lowercase hex SHA-256 hash, and
// non-sensitive 4-char trailing suffix.
func GenerateMullvadToken() (plaintext, sha256Hex, suffix string, err error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", fmt.Errorf("csprng token read: %w", err)
	}
	upperHex := strings.ToUpper(hex.EncodeToString(raw[:]))
	var b strings.Builder
	b.Grow(len(TokenPrefix) + 32 + 7)
	b.WriteString(TokenPrefix)
	for i := 0; i < 32; i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(upperHex[i : i+4])
	}
	plaintext = b.String()
	return plaintext, HashTokenSHA256(plaintext), upperHex[28:32], nil
}

// CanonicalizeToken normalizes whitespace and ASCII case prior to SHA-256 hashing.
func CanonicalizeToken(raw string) string { return strings.ToUpper(strings.TrimSpace(raw)) }

// HashTokenSHA256 computes the lowercase 64-char SHA-256 hex digest of a canonical token.
func HashTokenSHA256(raw string) string {
	sum := sha256.Sum256([]byte(CanonicalizeToken(raw)))
	return hex.EncodeToString(sum[:])
}

// GenerateLicenseID returns a unique 96-bit CSPRNG identifier ("lic_<24hex>").
func GenerateLicenseID() (string, error) {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("csprng license id: %w", err)
	}
	return "lic_" + hex.EncodeToString(raw[:]), nil
}

// Config configures an np-license-api Server instance.
type Config struct {
	ListenAddr              string
	DatabaseDSN             string
	SigningKey              ed25519.PrivateKey
	SigningKID              string
	PaddleWebhookSecret     string
	PaddleClient            PaddleClient
	PaddleAPIBaseURL        string
	PaddleAPIKey            string
	Loyalty18MonthlyPriceID string
	Loyalty36AnnualPriceID  string
	AnnualPriceIDs          []string
	CORSAllowedOrigins      []string
	AllowLocalhostDev       bool
	TrustProxy              bool
	RefreshRatePerSec       float64
	RefreshBurst            int
	RecoverRatePerSec       float64
	RecoverBurst            int
	BugReportRatePerSec     float64
	BugReportBurst          int
	GitHubIssuesToken       string
	GitHubAPIBaseURL        string
	GitHubHTTPClient        *http.Client
	Now                     func() time.Time
	Logger                  *slog.Logger
}

// Server hosts the HTTP routes, SQLite WAL store, rate limiters, and async loyalty dispatcher.
type Server struct {
	cfg              Config
	store            *Store
	paddle           PaddleClient
	refreshLimiter   *IPRateLimiter
	recoverLimiter   *IPRateLimiter
	bugReportLimiter *IPRateLimiter
	allowedOrigins   map[string]struct{}
	allowLocalhost bool
	mux            *http.ServeMux
	handler        http.Handler
	bgCtx          context.Context
	bgCancel       context.CancelFunc
	bgWG           sync.WaitGroup
}

// NewServer validates cfg, opens the SQLite WAL database, and wires all HTTP routes.
func NewServer(cfg Config) (*Server, error) {
	if len(cfg.SigningKey) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid online ed25519 signing key length %d", len(cfg.SigningKey))
	}
	if strings.TrimSpace(cfg.PaddleWebhookSecret) == "" {
		return nil, errors.New("paddle webhook secret is required")
	}
	if strings.TrimSpace(cfg.SigningKID) == "" {
		cfg.SigningKID = license.DefaultOnlineProKID
	}
	if strings.TrimSpace(cfg.DatabaseDSN) == "" {
		cfg.DatabaseDSN = "np-license.db"
	}
	if strings.TrimSpace(cfg.Loyalty18MonthlyPriceID) == "" {
		cfg.Loyalty18MonthlyPriceID = DefaultLoyalty18MonthlyPriceID
	}
	if strings.TrimSpace(cfg.Loyalty36AnnualPriceID) == "" {
		cfg.Loyalty36AnnualPriceID = DefaultLoyalty36AnnualPriceID
	}
	if cfg.RefreshRatePerSec <= 0 {
		cfg.RefreshRatePerSec = 1.0
	}
	if cfg.RefreshBurst < 1 {
		cfg.RefreshBurst = 12
	}
	if cfg.RecoverRatePerSec <= 0 {
		cfg.RecoverRatePerSec = 0.05
	}
	if cfg.RecoverBurst < 1 {
		cfg.RecoverBurst = 3
	}
	if cfg.BugReportRatePerSec <= 0 {
		cfg.BugReportRatePerSec = 3.0 / 600.0 // 3 requests per 10 minutes
	}
	if cfg.BugReportBurst < 1 {
		cfg.BugReportBurst = 3
	}
	if strings.TrimSpace(cfg.GitHubAPIBaseURL) == "" {
		cfg.GitHubAPIBaseURL = "https://api.github.com"
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	store, err := OpenStore(cfg.DatabaseDSN)
	if err != nil {
		return nil, err
	}

	pc := cfg.PaddleClient
	if pc == nil && strings.TrimSpace(cfg.PaddleAPIKey) != "" {
		pc = NewHTTPPaddleClient(cfg.PaddleAPIBaseURL, cfg.PaddleAPIKey)
	}

	origins := make(map[string]struct{})
	if len(cfg.CORSAllowedOrigins) == 0 {
		origins["https://nullpunkt.xenoo.dev"] = struct{}{}
	} else {
		for _, o := range cfg.CORSAllowedOrigins {
			if t := strings.TrimSpace(o); t != "" {
				origins[t] = struct{}{}
			}
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:              cfg,
		store:            store,
		paddle:           pc,
		refreshLimiter:   NewIPRateLimiter(cfg.RefreshRatePerSec, cfg.RefreshBurst, cfg.Now),
		recoverLimiter:   NewIPRateLimiter(cfg.RecoverRatePerSec, cfg.RecoverBurst, cfg.Now),
		bugReportLimiter: NewIPRateLimiter(cfg.BugReportRatePerSec, cfg.BugReportBurst, cfg.Now),
		allowedOrigins:   origins,
		allowLocalhost: cfg.AllowLocalhostDev || len(cfg.CORSAllowedOrigins) == 0,
		mux:            http.NewServeMux(),
		bgCtx:          bgCtx,
		bgCancel:       bgCancel,
	}
	s.registerRoutes()
	s.handler = s.corsAndSecurityHeaders(s.mux)
	return s, nil
}

// ServeHTTP dispatches HTTP requests through CORS, security headers, and route handlers.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// WaitAsync blocks until all in-flight asynchronous loyalty PATCH tasks finish.
func (s *Server) WaitAsync() {
	s.bgWG.Wait()
}

// Close cancels background tasks, drains async goroutines, and closes SQLite cleanly.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgWG.Wait()
	return s.store.Close()
}

func (s *Server) now() time.Time    { return s.cfg.Now() }
func (s *Server) logger() *slog.Logger { return s.cfg.Logger }

// ParseEd25519PrivateKey decodes a 32-byte seed or 64-byte Ed25519 private key
// from raw hex, standard/URL base64, or a file path containing hex/base64.
func ParseEd25519PrivateKey(spec string) (ed25519.PrivateKey, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("empty signing key specification")
	}
	if data, err := os.ReadFile(spec); err == nil {
		spec = strings.TrimSpace(string(data))
	}

	var raw []byte
	if dec, err := hex.DecodeString(spec); err == nil && (len(dec) == ed25519.SeedSize || len(dec) == ed25519.PrivateKeySize) {
		raw = dec
	} else {
		for _, enc := range []*base64.Encoding{
			base64.StdEncoding,
			base64.RawStdEncoding,
			base64.URLEncoding,
			base64.RawURLEncoding,
		} {
			if b, bErr := enc.DecodeString(spec); bErr == nil && (len(b) == ed25519.SeedSize || len(b) == ed25519.PrivateKeySize) {
				raw = b
				break
			}
		}
	}

	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, errors.New("signing key must be a 32-byte seed or 64-byte Ed25519 private key (hex, base64, or path)")
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	var (
		listenAddr   = flag.String("listen", envOrDefault("NP_LICENSE_LISTEN", "127.0.0.1:8787"), "HTTP listen address")
		dbPath       = flag.String("db", envOrDefault("NP_LICENSE_DB", "np-license.db"), "SQLite WAL database path")
		keySpec      = flag.String("signing-key", os.Getenv("NP_ONLINE_SIGNING_KEY"), "Online Ed25519 private key (hex/base64/file path)")
		kid          = flag.String("kid", envOrDefault("NP_ONLINE_KID", license.DefaultOnlineProKID), "Online Ed25519 key identifier")
		webhookSec   = flag.String("paddle-webhook-secret", os.Getenv("PADDLE_WEBHOOK_SECRET"), "Paddle webhook HMAC secret")
		paddleKey    = flag.String("paddle-api-key", os.Getenv("PADDLE_API_KEY"), "Paddle Billing v2 API key")
		paddleURL    = flag.String("paddle-base-url", envOrDefault("PADDLE_API_BASE_URL", "https://sandbox-api.paddle.com"), "Paddle Billing v2 base URL")
		price18Mo    = flag.String("price-loyalty-18m", envOrDefault("PADDLE_PRICE_ID_LOYALTY_15_MO", DefaultLoyalty18MonthlyPriceID), "Paddle price ID for 18-month €15/mo loyalty tier")
		price36Yr    = flag.String("price-loyalty-36m", envOrDefault("PADDLE_PRICE_ID_LOYALTY_120_YR", DefaultLoyalty36AnnualPriceID), "Paddle price ID for 36-month €120/yr loyalty tier")
		corsList     = flag.String("cors-origins", envOrDefault("NP_CORS_ORIGINS", "https://nullpunkt.xenoo.dev"), "Comma-separated allowed CORS origins")
		allowLocal   = flag.Bool("allow-localhost-cors", os.Getenv("NP_ALLOW_LOCALHOST_CORS") != "false", "Allow localhost/127.0.0.1 dev CORS origins")
		trustProxy   = flag.Bool("trust-proxy", os.Getenv("NP_TRUST_PROXY") == "true", "Trust X-Real-IP / X-Forwarded-For from reverse proxy")
		ghToken      = flag.String("github-issues-token", os.Getenv("GITHUB_ISSUES_TOKEN"), "Optional GitHub fine-grained token for bug report issue creation")
		ghBaseURL    = flag.String("github-api-base-url", envOrDefault("GITHUB_API_BASE_URL", "https://api.github.com"), "GitHub REST API base URL")
	)
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	privKey, err := ParseEd25519PrivateKey(*keySpec)
	if err != nil {
		logger.Error("failed to load signing key", "err", err)
		os.Exit(1)
	}

	srv, err := NewServer(Config{
		ListenAddr:              *listenAddr,
		DatabaseDSN:             *dbPath,
		SigningKey:              privKey,
		SigningKID:              *kid,
		PaddleWebhookSecret:     *webhookSec,
		PaddleAPIBaseURL:        *paddleURL,
		PaddleAPIKey:            *paddleKey,
		Loyalty18MonthlyPriceID: *price18Mo,
		Loyalty36AnnualPriceID:  *price36Yr,
		CORSAllowedOrigins:      strings.Split(*corsList, ","),
		AllowLocalhostDev:       *allowLocal,
		TrustProxy:              *trustProxy,
		GitHubIssuesToken:       *ghToken,
		GitHubAPIBaseURL:        *ghBaseURL,
		Logger:                  logger,
	})
	if err != nil {
		logger.Error("failed to initialize np-license-api server", "err", err)
		os.Exit(1)
	}
	defer func() { _ = srv.Close() }()

	// Background purge ticker for expired 24h checkout claims and idle IP rate-limit buckets.
	stopPurge := make(chan struct{})
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_, _ = srv.store.PurgeExpiredClaims(context.Background(), srv.now())
				srv.refreshLimiter.Sweep()
				srv.recoverLimiter.Sweep()
				srv.bugReportLimiter.Sweep()
			case <-stopPurge:
				return
			}
		}
	}()

	httpServer := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("np-license-api listening", "addr", *listenAddr, "kid", *kid)
		if serveErr := httpServer.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		logger.Info("shutting down np-license-api", "signal", sig.String())
	case serveErr := <-errCh:
		if serveErr != nil {
			logger.Error("http server terminated", "err", serveErr)
			close(stopPurge)
			os.Exit(1)
		}
	}

	close(stopPurge)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}
