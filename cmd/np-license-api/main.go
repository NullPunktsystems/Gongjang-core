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

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	TokenPrefix = "NP-PRO-"

	DefaultPriceProMonthlyID        = "pri_01m9p41smdn97fjscap0mat90e"
	DefaultPriceProAnnualID         = "pri_01m9p41sra0npmaccy2ett0d3v"
	DefaultLoyalty18MonthlyPriceID  = "pri_01m9p41sw3dr2syxd0mtv36sac"
	DefaultPriceEnterpriseMonthlyID = "pri_01m9p41t3w8tf76m8tf5phphds"
	DefaultDiscountStudentMonthlyID = "dsc_01m9v1hxnrpbks7ctk3q8qw70g"
	DefaultDiscountStudentAnnualID  = "dsc_01m9v1hy2p18cgf4f8bfxnh0fv"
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
	ListenAddr               string
	DatabaseDSN              string
	SigningKey               ed25519.PrivateKey
	SigningKID               string
	PaddleWebhookSecret      string
	PaddleClient             PaddleClient
	PaddleAPIBaseURL         string
	PaddleAPIKey             string
	PriceProMonthlyID        string
	PriceProAnnualID         string
	Loyalty18MonthlyPriceID  string
	PriceEnterpriseMonthlyID string
	DiscountStudentMonthlyID string
	DiscountStudentAnnualID  string
	AnnualPriceIDs           []string
	PriceAppIDs              map[string]string // server-side Paddle price_id -> app_id mapping (default bundle:standard)
	PortalBaseURL            string
	PublicAPIBaseURL         string
	GitHubClientID           string
	GitHubClientSecret       string
	GitHubOAuthBaseURL       string
	GitHubAPIBaseURL         string
	GoogleClientID           string
	GoogleClientSecret       string
	GoogleOAuthBaseURL       string
	GoogleTokenURL           string
	GoogleUserInfoURL        string
	OAuthHTTPClient          *http.Client
	Mailer                   Mailer
	BrevoAPIKey              string
	MailFrom                 string
	MailFromName             string
	DevMailLog               bool
	AdminEmails              []string // fail-closed: empty => zero admins
	CORSAllowedOrigins       []string
	AllowLocalhostDev        bool
	TrustProxy               bool
	RefreshRatePerSec        float64
	RefreshBurst             int
	RecoverRatePerSec        float64
	RecoverBurst             int
	LTSPolicy                LTSPolicy
	OIDCProvider             OIDCProvider
	SSOAssertionVerifier     SSOAssertionVerifier
	SSOExpectedAudience      string
	Now                      func() time.Time
	Logger                   *slog.Logger
}

// Server hosts the HTTP routes, SQLite WAL store, rate limiters, mailer, and async loyalty dispatcher.
type Server struct {
	cfg            Config
	store          *Store
	paddle         PaddleClient
	mailer         Mailer
	refreshLimiter *IPRateLimiter
	recoverLimiter *IPRateLimiter
	allowedOrigins map[string]struct{}
	adminEmails    map[string]struct{}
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
	if strings.TrimSpace(cfg.PriceProMonthlyID) == "" {
		cfg.PriceProMonthlyID = DefaultPriceProMonthlyID
	}
	if strings.TrimSpace(cfg.PriceProAnnualID) == "" {
		cfg.PriceProAnnualID = DefaultPriceProAnnualID
	}
	if strings.TrimSpace(cfg.Loyalty18MonthlyPriceID) == "" {
		cfg.Loyalty18MonthlyPriceID = DefaultLoyalty18MonthlyPriceID
	}
	if strings.TrimSpace(cfg.PriceEnterpriseMonthlyID) == "" {
		cfg.PriceEnterpriseMonthlyID = DefaultPriceEnterpriseMonthlyID
	}
	if strings.TrimSpace(cfg.DiscountStudentMonthlyID) == "" {
		cfg.DiscountStudentMonthlyID = DefaultDiscountStudentMonthlyID
	}
	if strings.TrimSpace(cfg.DiscountStudentAnnualID) == "" {
		cfg.DiscountStudentAnnualID = DefaultDiscountStudentAnnualID
	}
	if strings.TrimSpace(cfg.PortalBaseURL) == "" {
		cfg.PortalBaseURL = "https://nullpunkt.xenoo.dev"
	}
	if strings.TrimSpace(cfg.PublicAPIBaseURL) == "" {
		cfg.PublicAPIBaseURL = "https://api-sandbox.nullpunkt.xenoo.dev"
	}
	if strings.TrimSpace(cfg.GitHubOAuthBaseURL) == "" {
		cfg.GitHubOAuthBaseURL = "https://github.com"
	}
	if strings.TrimSpace(cfg.GitHubAPIBaseURL) == "" {
		cfg.GitHubAPIBaseURL = "https://api.github.com"
	}
	if strings.TrimSpace(cfg.GoogleOAuthBaseURL) == "" {
		cfg.GoogleOAuthBaseURL = "https://accounts.google.com"
	}
	if strings.TrimSpace(cfg.GoogleTokenURL) == "" {
		cfg.GoogleTokenURL = "https://oauth2.googleapis.com/token"
	}
	if strings.TrimSpace(cfg.GoogleUserInfoURL) == "" {
		cfg.GoogleUserInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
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
	if cfg.OAuthHTTPClient == nil {
		tr := &http.Transport{TLSClientConfig: pqc.NewPQTLSClientConfig()}
		if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
			tr = dt.Clone()
			tr.TLSClientConfig = pqc.NewPQTLSClientConfig()
		}
		cfg.OAuthHTTPClient = &http.Client{
			Timeout:   15 * time.Second,
			Transport: tr,
		}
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
			if t := strings.TrimSpace(o); t != "" && t != "*" {
				origins[t] = struct{}{}
			}
		}
	}

	mailer := cfg.Mailer
	if mailer == nil {
		mailer = NewBrevoMailer(cfg.BrevoAPIKey, cfg.MailFrom, cfg.MailFromName, cfg.DevMailLog, cfg.Logger)
	}

	adminSet := make(map[string]struct{})
	for _, em := range cfg.AdminEmails {
		if norm := normalizeEmail(em); norm != "" && strings.Contains(norm, "@") {
			adminSet[norm] = struct{}{}
		}
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:            cfg,
		store:          store,
		paddle:         pc,
		mailer:         mailer,
		refreshLimiter: NewIPRateLimiter(cfg.RefreshRatePerSec, cfg.RefreshBurst, cfg.Now),
		recoverLimiter: NewIPRateLimiter(cfg.RecoverRatePerSec, cfg.RecoverBurst, cfg.Now),
		allowedOrigins: origins,
		adminEmails:    adminSet,
		allowLocalhost: cfg.AllowLocalhostDev,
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

func parsePriceAppMap(raw string) map[string]string {
	out := map[string]string{}
	for _, entry := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), "=")
		if ok {
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func main() {
	os.Exit(runMain())
}

func runMain() int {
	var (
		listenAddr   = flag.String("listen", envOrDefault("NP_LICENSE_LISTEN", "127.0.0.1:8787"), "HTTP listen address")
		dbPath       = flag.String("db", envOrDefault("NP_LICENSE_DB", "np-license.db"), "SQLite WAL database path")
		keySpec      = flag.String("signing-key", os.Getenv("NP_ONLINE_SIGNING_KEY"), "Online Ed25519 private key (hex/base64/file path)")
		kid          = flag.String("kid", envOrDefault("NP_ONLINE_KID", license.DefaultOnlineProKID), "Online Ed25519 key identifier")
		webhookSec   = flag.String("paddle-webhook-secret", os.Getenv("PADDLE_WEBHOOK_SECRET"), "Paddle webhook HMAC secret")
		paddleKey    = flag.String("paddle-api-key", os.Getenv("PADDLE_API_KEY"), "Paddle Billing v2 API key")
		paddleURL    = flag.String("paddle-base-url", envOrDefault("PADDLE_API_BASE_URL", "https://sandbox-api.paddle.com"), "Paddle Billing v2 base URL")
		priceProMo    = flag.String("price-pro-mo", envOrDefault("PADDLE_PRICE_ID_PRO_MONTHLY", DefaultPriceProMonthlyID), "Paddle price ID for Pro monthly")
		priceProYr    = flag.String("price-pro-yr", envOrDefault("PADDLE_PRICE_ID_PRO_ANNUAL", DefaultPriceProAnnualID), "Paddle price ID for Pro annual")
		price18Mo     = flag.String("price-loyalty-18m", envOrDefault("PADDLE_PRICE_ID_LOYALTY_15_MO", DefaultLoyalty18MonthlyPriceID), "Paddle price ID for 18-month permanent 15 EUR/mo loyalty tier")
		priceEntMo    = flag.String("price-enterprise-mo", envOrDefault("PADDLE_PRICE_ID_ENTERPRISE_MONTHLY", DefaultPriceEnterpriseMonthlyID), "Paddle price ID for Enterprise monthly per seat")
		discStuMo     = flag.String("discount-student-mo", envOrDefault("PADDLE_DISCOUNT_ID_STUDENT_MONTHLY", DefaultDiscountStudentMonthlyID), "Paddle discount ID for 50% student monthly")
		discStuYr     = flag.String("discount-student-yr", envOrDefault("PADDLE_DISCOUNT_ID_STUDENT_ANNUAL", DefaultDiscountStudentAnnualID), "Paddle discount ID for 50% student annual")
		portalBaseURL = flag.String("portal-base-url", envOrDefault("NP_PORTAL_BASE_URL", "https://nullpunkt.xenoo.dev"), "Account portal base URL")
		publicAPIURL  = flag.String("public-api-url", envOrDefault("NP_PUBLIC_API_BASE_URL", "https://api-sandbox.nullpunkt.xenoo.dev"), "Public API base URL for OAuth callbacks and email links")
		adminEmails   = flag.String("admin-emails", os.Getenv("NP_ADMIN_EMAILS"), "Comma-separated admin email allowlist (fail-closed when empty)")
		corsList      = flag.String("cors-origins", envOrDefault("NP_CORS_ORIGINS", "https://nullpunkt.xenoo.dev"), "Comma-separated allowed CORS origins")
		allowLocal    = flag.Bool("allow-localhost-cors", os.Getenv("NP_ALLOW_LOCALHOST_CORS") == "true", "Allow localhost/127.0.0.1 dev CORS origins")
		trustProxy    = flag.Bool("trust-proxy", os.Getenv("NP_TRUST_PROXY") == "true", "Trust X-Real-IP / X-Forwarded-For from reverse proxy")
	)
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	privKey, err := ParseEd25519PrivateKey(*keySpec)
	if err != nil {
		logger.Error("failed to load signing key", "err", err)
		os.Exit(1)
	}

	srv, err := NewServer(Config{
		ListenAddr:               *listenAddr,
		DatabaseDSN:              *dbPath,
		SigningKey:               privKey,
		SigningKID:               *kid,
		PaddleWebhookSecret:      *webhookSec,
		PaddleAPIBaseURL:         *paddleURL,
		PaddleAPIKey:             *paddleKey,
		PriceProMonthlyID:        *priceProMo,
		PriceProAnnualID:         *priceProYr,
		Loyalty18MonthlyPriceID:  *price18Mo,
		PriceEnterpriseMonthlyID: *priceEntMo,
		DiscountStudentMonthlyID: *discStuMo,
		DiscountStudentAnnualID:  *discStuYr,
		PriceAppIDs:              parsePriceAppMap(os.Getenv("NP_PRICE_APP_MAP")),
		PortalBaseURL:            *portalBaseURL,
		PublicAPIBaseURL:         *publicAPIURL,
		GitHubClientID:           os.Getenv("GITHUB_CLIENT_ID"),
		GitHubClientSecret:       os.Getenv("GITHUB_CLIENT_SECRET"),
		GoogleClientID:           os.Getenv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret:       os.Getenv("GOOGLE_CLIENT_SECRET"),
		BrevoAPIKey:              os.Getenv("BREVO_API_KEY"),
		MailFrom:                 envOrDefault("NP_MAIL_FROM", defaultMailFrom),
		MailFromName:             envOrDefault("NP_MAIL_FROM_NAME", defaultMailFromName),
		DevMailLog:               os.Getenv("NP_DEV_MAIL_LOG") == "1" || strings.EqualFold(os.Getenv("NP_DEV_MAIL_LOG"), "true"),
		AdminEmails:              strings.Split(*adminEmails, ","),
		CORSAllowedOrigins:       strings.Split(*corsList, ","),
		AllowLocalhostDev:        *allowLocal,
		TrustProxy:               *trustProxy,
		Logger:                   logger,
	})
	if err != nil {
		logger.Error("failed to initialize np-license-api server", "err", err)
		return 1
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
			case <-stopPurge:
				return
			}
		}
	}()

	httpServer := newLicenseAPIHTTPServer(*listenAddr, srv)

	tlsCert := envOrDefault("NP_TLS_CERT", "")
	tlsKey := envOrDefault("NP_TLS_KEY", "")

	errCh := make(chan error, 1)
	go func() {
		logger.Info("np-license-api listening", "addr", *listenAddr, "kid", *kid, "tls", tlsCert != "" && tlsKey != "")
		var serveErr error
		if tlsCert != "" && tlsKey != "" {
			serveErr = httpServer.ListenAndServeTLS(tlsCert, tlsKey)
		} else {
			serveErr = httpServer.ListenAndServe()
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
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
			return 1
		}
	}

	close(stopPurge)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("http server shutdown failed", "err", err)
	}
	return 0
}
