// Package authclient implements Nullpunkt's zero-telemetry desktop browser PKCE
// loopback login, silent account-backed .nplic refresh, and local session sign-out.
//
// Air-gapped static .nplic files never trigger network traffic: RefreshSilent
// immediately returns ErrAirGapped without opening a socket when no local
// desktop session exists or when the installed .nplic is not account-backed.
package authclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

const (
	defaultPortalBaseURL = "https://nullpunkt.xenoo.dev/account.html"
	defaultAPIBaseURL    = "https://api-sandbox.nullpunkt.xenoo.dev"
	defaultLoginTimeout  = 5 * time.Minute
	maxAPIResponseBytes  = 128 << 10
)

var (
	// ErrAirGapped is returned by RefreshSilent when no desktop session exists or
	// the active license is a static air-gapped .nplic file.
	ErrAirGapped = errors.New("authclient: air-gapped license or no desktop session")
	// ErrInvalidState is returned when the loopback callback state does not match.
	ErrInvalidState = errors.New("authclient: oauth state mismatch")
	// ErrInvalidLicense is returned when the server returns an .nplic that fails Ed25519 verification.
	ErrInvalidLicense = errors.New("authclient: server returned invalid license")
	// ErrRevokedOrExpired is returned when the server denies refresh (HTTP 401/403).
	ErrRevokedOrExpired = errors.New("authclient: session revoked or entitlement expired")
)

// Config configures a desktop authclient.Client.
type Config struct {
	PortalBaseURL    string       // e.g. "https://nullpunkt.xenoo.dev/account.html"
	APIBaseURL       string       // e.g. "https://api-sandbox.nullpunkt.xenoo.dev"
	DestPath         string       // defaults to license.DefaultLicensePathForApp(AppID, InStandardBundle)
	AppID            string       // optional application identifier for multi-app entitlement scoping
	InStandardBundle bool         // true if this application is part of bundle:standard
	VerifyOpts       license.VerifyOptions
	HTTPClient       *http.Client
	OpenBrowser      func(url string) error // defaults to xdg-open / open / cmd start
}

// SessionMeta holds non-sensitive display metadata for an active desktop account session.
type SessionMeta struct {
	AccountID  string `json:"account_id"`
	Email      string `json:"email,omitempty"`
	OrgID      string `json:"org_id,omitempty"`
	Tier       string `json:"tier"`
	ValidUntil string `json:"valid_until"`
}

// LoginResult is returned by Login and RefreshSilent after Ed25519 verification and atomic write.
type LoginResult struct {
	Status       license.Status
	DestPath     string
	Session      SessionMeta
	RefreshToken string
}

type storedSession struct {
	RefreshToken string      `json:"refresh_token"`
	Session      SessionMeta `json:"session"`
	UpdatedAt    string      `json:"updated_at"`
}

// Client manages desktop PKCE loopback login and silent refresh for account-backed licenses.
type Client struct {
	cfg Config
}

// New constructs a Client with safe defaults.
func New(cfg Config) *Client {
	cfg.PortalBaseURL = strings.TrimSpace(cfg.PortalBaseURL)
	if cfg.PortalBaseURL == "" {
		cfg.PortalBaseURL = defaultPortalBaseURL
	}
	cfg.APIBaseURL = strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = defaultAPIBaseURL
	}
	if cfg.HTTPClient == nil {
		tr := &http.Transport{TLSClientConfig: pqc.NewPQTLSClientConfig()}
		if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
			tr = dt.Clone()
			tr.TLSClientConfig = pqc.NewPQTLSClientConfig()
		}
		cfg.HTTPClient = &http.Client{
			Timeout:   20 * time.Second,
			Transport: tr,
		}
	}
	if cfg.OpenBrowser == nil {
		cfg.OpenBrowser = defaultOpenBrowser
	}
	return &Client{cfg: cfg}
}

func (c *Client) resolvePaths() (destPath, sessionPath string, err error) {
	dest := strings.TrimSpace(c.cfg.DestPath)
	if dest == "" {
		dest, err = license.DefaultLicensePathForApp(c.cfg.AppID, c.cfg.InStandardBundle)
		if err != nil {
			return "", "", fmt.Errorf("authclient: resolve license path: %w", err)
		}
		sessDir := filepath.Dir(dest)
		if strings.TrimSpace(c.cfg.AppID) != "" && !c.cfg.InStandardBundle {
			sessDir = filepath.Dir(sessDir)
		}
		return dest, filepath.Join(sessDir, "session.json"), nil
	}
	return dest, filepath.Join(filepath.Dir(dest), "session.json"), nil
}

// HasDesktopSession reports whether a stored desktop refresh credential exists locally.
func (c *Client) HasDesktopSession() bool {
	_, sessPath, err := c.resolvePaths()
	if err != nil {
		return false
	}
	sess, err := readStoredSession(sessPath)
	return err == nil && strings.TrimSpace(sess.RefreshToken) != ""
}

// Login opens an ephemeral 127.0.0.1:0 HTTP callback server, generates PKCE S256
// verifier/challenge + CSPRNG state, launches the system browser to the account portal,
// waits for the loopback callback, exchanges the code for a signed .nplic, verifies
// the Ed25519 signature BEFORE touching disk, writes atomically 0600, and returns LoginResult.
func (c *Client) Login(ctx context.Context) (*LoginResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	loginCtx, cancel := context.WithTimeout(ctx, defaultLoginTimeout)
	defer cancel()

	verifier, err := randomURLToken(32)
	if err != nil {
		return nil, fmt.Errorf("authclient: generate pkce verifier: %w", err)
	}
	challenge := pkceS256(verifier)
	state, err := randomURLToken(24)
	if err != nil {
		return nil, fmt.Errorf("authclient: generate state: %w", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("authclient: bind loopback callback: %w", err)
	}
	callbackURL := fmt.Sprintf("http://%s/callback", ln.Addr().String())

	type cbResult struct {
		code string
		err  error
	}
	resCh := make(chan cbResult, 1)
	var once sync.Once
	deliver := func(r cbResult) {
		once.Do(func() { resCh <- r })
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, callbackErrorHTML)
			deliver(cbResult{err: fmt.Errorf("authclient: authorization denied (%s)", errParam)})
			return
		}
		gotState := q.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, callbackErrorHTML)
			deliver(cbResult{err: ErrInvalidState})
			return
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, callbackErrorHTML)
			deliver(cbResult{err: errors.New("authclient: missing authorization code")})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, callbackSuccessHTML)
		deliver(cbResult{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	portalURL, err := buildPortalAuthURL(c.cfg.PortalBaseURL, callbackURL, state, challenge)
	if err != nil {
		return nil, err
	}
	if err := c.cfg.OpenBrowser(portalURL); err != nil {
		return nil, fmt.Errorf("authclient: open browser: %w", err)
	}

	var code string
	select {
	case <-loginCtx.Done():
		return nil, fmt.Errorf("authclient: login wait canceled: %w", loginCtx.Err())
	case res := <-resCh:
		if res.err != nil {
			return nil, res.err
		}
		code = res.code
	}

	return c.exchangeCode(loginCtx, code, verifier, callbackURL)
}

type desktopExchangeRequest struct {
	Code             string `json:"code"`
	CodeVerifier     string `json:"code_verifier"`
	RedirectURI      string `json:"redirect_uri"`
	AppID            string `json:"app_id,omitempty"`
	InStandardBundle bool   `json:"in_standard_bundle,omitempty"`
}

type desktopRefreshRequest struct {
	AppID            string `json:"app_id,omitempty"`
	InStandardBundle bool   `json:"in_standard_bundle,omitempty"`
}

type desktopLicenseResponse struct {
	LicenseNplic string `json:"license_nplic"`
	RefreshToken string `json:"refresh_token,omitempty"`
	AccountID    string `json:"account_id"`
	Email        string `json:"email,omitempty"`
	OrgID        string `json:"org_id,omitempty"`
	Tier         string `json:"tier"`
	ValidUntil   string `json:"valid_until"`
	Error        string `json:"error,omitempty"`
}

func (c *Client) exchangeCode(ctx context.Context, code, verifier, redirectURI string) (*LoginResult, error) {
	bodyBytes, err := json.Marshal(desktopExchangeRequest{
		Code:             code,
		CodeVerifier:     verifier,
		RedirectURI:      redirectURI,
		AppID:            strings.TrimSpace(c.cfg.AppID),
		InStandardBundle: c.cfg.InStandardBundle,
	})
	if err != nil {
		return nil, fmt.Errorf("authclient: marshal exchange request: %w", err)
	}
	endpoint := c.cfg.APIBaseURL + "/api/v1/desktop/exchange"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("authclient: build exchange request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("authclient: exchange request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("authclient: read exchange response: %w", err)
	}
	var payload desktopLicenseResponse
	_ = json.Unmarshal(rawResp, &payload)

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: %s", ErrRevokedOrExpired, payload.Error)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("authclient: exchange returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}
	return c.verifyAndPersist(payload, payload.RefreshToken)
}

// RefreshSilent refreshes an existing account-backed license via POST /api/v1/desktop/refresh
// ONLY when a stored desktop refresh credential exists and the active license is account-backed.
// Never opens a network socket for air-gapped static .nplic files.
func (c *Client) RefreshSilent(ctx context.Context) (*LoginResult, error) {
	destPath, sessPath, err := c.resolvePaths()
	if err != nil {
		return nil, err
	}
	sess, err := readStoredSession(sessPath)
	if err != nil || strings.TrimSpace(sess.RefreshToken) == "" {
		return nil, ErrAirGapped
	}
	// If an installed .nplic exists on disk and is explicitly a static non-account file,
	// refuse to touch the network (air-gapped guarantee).
	if raw, readErr := os.ReadFile(destPath); readErr == nil && len(bytes.TrimSpace(raw)) > 0 {
		st := license.VerifyBytes(raw, c.cfg.VerifyOpts)
		if st.Payload != nil && !st.IsAccountBacked() {
			return nil, ErrAirGapped
		}
	}

	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := c.cfg.APIBaseURL + "/api/v1/desktop/refresh"
	var bodyReader io.Reader
	if strings.TrimSpace(c.cfg.AppID) != "" {
		b, mErr := json.Marshal(desktopRefreshRequest{
			AppID:            strings.TrimSpace(c.cfg.AppID),
			InStandardBundle: c.cfg.InStandardBundle,
		})
		if mErr != nil {
			return nil, fmt.Errorf("authclient: marshal refresh request: %w", mErr)
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("authclient: build refresh request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sess.RefreshToken)
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("authclient: refresh request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("authclient: read refresh response: %w", err)
	}
	var payload desktopLicenseResponse
	_ = json.Unmarshal(rawResp, &payload)

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("%w: %s", ErrRevokedOrExpired, payload.Error)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("authclient: refresh returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}

	refreshTok := strings.TrimSpace(payload.RefreshToken)
	if refreshTok == "" {
		refreshTok = sess.RefreshToken
	}
	return c.verifyAndPersist(payload, refreshTok)
}

func (c *Client) verifyAndPersist(resp desktopLicenseResponse, refreshToken string) (*LoginResult, error) {
	if strings.TrimSpace(resp.LicenseNplic) == "" {
		return nil, fmt.Errorf("%w: empty license_nplic", ErrInvalidLicense)
	}
	destPath, sessPath, err := c.resolvePaths()
	if err != nil {
		return nil, err
	}

	// Verify Ed25519 signature and app entitlement scope BEFORE writing anything to disk.
	st := license.VerifyBytes([]byte(resp.LicenseNplic), c.cfg.VerifyOpts)
	if !st.Valid || st.Code != license.CodeOK || st.Payload == nil {
		return nil, fmt.Errorf("%w (%s): %s", ErrInvalidLicense, st.Code, st.Message)
	}
	if appID := strings.TrimSpace(c.cfg.AppID); appID != "" && !st.AllowsApp(appID, c.cfg.InStandardBundle) {
		return nil, fmt.Errorf("%w: license does not authorize app %q", ErrInvalidLicense, appID)
	}

	installedSt, writtenPath, err := license.InstallLicenseBytes([]byte(resp.LicenseNplic), destPath, c.cfg.VerifyOpts)
	if err != nil {
		return nil, fmt.Errorf("authclient: persist license: %w", err)
	}

	meta := SessionMeta{
		AccountID:  firstNonEmpty(resp.AccountID, installedSt.Payload.AccountID),
		Email:      strings.TrimSpace(resp.Email),
		OrgID:      firstNonEmpty(resp.OrgID, installedSt.Payload.OrgID),
		Tier:       firstNonEmpty(resp.Tier, installedSt.Payload.Tier),
		ValidUntil: firstNonEmpty(resp.ValidUntil, installedSt.Payload.ValidUntil),
	}

	if strings.TrimSpace(refreshToken) != "" {
		blob, err := json.MarshalIndent(storedSession{
			RefreshToken: strings.TrimSpace(refreshToken),
			Session:      meta,
			UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
		}, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("authclient: marshal session: %w", err)
		}
		blob = append(blob, '\n')
		if err := writeAtomic0600(sessPath, blob); err != nil {
			return nil, fmt.Errorf("authclient: write session: %w", err)
		}
	}

	return &LoginResult{
		Status:       installedSt,
		DestPath:     writtenPath,
		Session:      meta,
		RefreshToken: strings.TrimSpace(refreshToken),
	}, nil
}

// SignOut deletes the local desktop refresh credential and cached account-backed .nplic.
// It never removes an air-gapped static .nplic that has no AccountID/OrgID.
func (c *Client) SignOut() error {
	destPath, sessPath, err := c.resolvePaths()
	if err != nil {
		return err
	}
	if err := os.Remove(sessPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("authclient: remove session: %w", err)
	}
	if raw, readErr := os.ReadFile(destPath); readErr == nil && len(bytes.TrimSpace(raw)) > 0 {
		st := license.VerifyBytes(raw, c.cfg.VerifyOpts)
		if st.Payload != nil && st.IsAccountBacked() {
			if err := os.Remove(destPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("authclient: remove cached license: %w", err)
			}
		}
	}
	return nil
}

// AckGift notifies the license API that the user acknowledged an in-app gift popup.
// Returns ErrAirGapped without opening any network socket when no desktop session exists.
func (c *Client) AckGift(ctx context.Context, giftID string) error {
	giftID = strings.TrimSpace(giftID)
	if giftID == "" {
		return errors.New("authclient: gift id is required")
	}
	_, sessPath, err := c.resolvePaths()
	if err != nil {
		return err
	}
	sess, err := readStoredSession(sessPath)
	if err != nil || strings.TrimSpace(sess.RefreshToken) == "" {
		return ErrAirGapped
	}
	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := c.cfg.APIBaseURL + "/api/v1/gifts/" + url.PathEscape(giftID) + "/ack"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return fmt.Errorf("authclient: build ack gift request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+sess.RefreshToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("authclient: ack gift request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("authclient: ack gift returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	return nil
}

func buildPortalAuthURL(portalBase, callbackURL, state, challenge string) (string, error) {
	u, err := url.Parse(portalBase)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("authclient: invalid portal url %q", portalBase)
	}
	q := u.Query()
	q.Set("desktop_callback", callbackURL)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randomURLToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func readStoredSession(path string) (*storedSession, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s storedSession
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func writeAtomic0600(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".np-session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func buildOpenBrowserCommand(goos, rawURL string) (string, []string, error) {
	clean := strings.TrimSpace(rawURL)
	if clean == "" {
		return "", nil, errors.New("authclient: empty browser url")
	}
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			return "", nil, errors.New("authclient: control characters in browser url")
		}
	}
	u, err := url.Parse(clean)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.TrimSpace(u.Host) == "" {
		return "", nil, errors.New("authclient: browser url must use http or https with a host")
	}
	switch goos {
	case "darwin":
		return "open", []string{clean}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", clean}, nil
	default:
		return "xdg-open", []string{clean}, nil
	}
}

func defaultOpenBrowser(targetURL string) error {
	bin, args, err := buildOpenBrowserCommand(runtime.GOOS, targetURL)
	if err != nil {
		return err
	}
	return exec.Command(bin, args...).Start()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

const callbackSuccessHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Nullpunkt Sign-In Complete</title></head>
<body style="font-family:system-ui,sans-serif;background:#111;color:#eee;padding:48px;text-align:center;">
<h1>Sign-in complete</h1>
<p>Your Nullpunkt license has been delivered to the desktop application. You may close this browser tab.</p>
</body></html>`

const callbackErrorHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Nullpunkt Sign-In Failed</title></head>
<body style="font-family:system-ui,sans-serif;background:#111;color:#eee;padding:48px;text-align:center;">
<h1>Sign-in failed</h1>
<p>The authorization request could not be completed. Please return to the desktop application and try again.</p>
</body></html>`
