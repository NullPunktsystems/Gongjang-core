package authclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func newTestKeypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, license.Keyring) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	kr := license.Keyring{
		license.DefaultOnlineProKID: {
			KID:      license.DefaultOnlineProKID,
			PubKey:   pub,
			KeyClass: license.KeyClassOnlinePro,
		},
	}
	return pub, priv, kr
}

func TestLoopbackLoginRefreshAndSignOut(t *testing.T) {
	_, priv, kr := newTestKeypair(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	verifyOpts := license.VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr}

	trialNplic, err := license.Sign(priv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_trial_1",
		Tier:          license.TierTrialPro,
		Seats:         1,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
		AccountID:     "usr_alpha",
	})
	if err != nil {
		t.Fatalf("sign trial: %v", err)
	}
	proNplic, err := license.Sign(priv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_pro_1",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      now.Format(time.RFC3339),
		ValidUntil:    now.Add(35 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
		AccountID:     "usr_alpha",
	})
	if err != nil {
		t.Fatalf("sign pro: %v", err)
	}

	var expectedChallenge string
	var expectedRedirect string
	const issuedCode = "dcode_test_12345"
	const refreshTok = "dref_test_secret_token" // gitleaks:allow synthetic test token

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/desktop/exchange":
			var req desktopExchangeRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			if req.Code != issuedCode || req.RedirectURI != expectedRedirect {
				http.Error(w, "code/redirect mismatch", http.StatusUnauthorized)
				return
			}
			if pkceS256(req.CodeVerifier) != expectedChallenge {
				http.Error(w, "pkce mismatch", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(desktopLicenseResponse{
				LicenseNplic: string(trialNplic),
				RefreshToken: refreshTok,
				AccountID:    "usr_alpha",
				Email:        "alice@example.com",
				Tier:         license.TierTrialPro,
				ValidUntil:   now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
			})
		case "/api/v1/desktop/refresh":
			if r.Header.Get("Authorization") != "Bearer "+refreshTok {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(desktopLicenseResponse{
				LicenseNplic: string(proNplic),
				AccountID:    "usr_alpha",
				Email:        "alice@example.com",
				Tier:         license.TierPro,
				ValidUntil:   now.Add(35 * 24 * time.Hour).Format(time.RFC3339),
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	dir := t.TempDir()
	destPath := filepath.Join(dir, "license.nplic")

	client := New(Config{
		PortalBaseURL: "https://nullpunkt.xenoo.dev/account.html",
		APIBaseURL:    apiSrv.URL,
		DestPath:      destPath,
		VerifyOpts:    verifyOpts,
		OpenBrowser: func(portalURL string) error {
			u, err := url.Parse(portalURL)
			if err != nil {
				return err
			}
			q := u.Query()
			cb := q.Get("desktop_callback")
			st := q.Get("state")
			expectedChallenge = q.Get("code_challenge")
			expectedRedirect = cb
			if q.Get("code_challenge_method") != "S256" || expectedChallenge == "" || st == "" {
				return errors.New("missing pkce params")
			}
			go func() {
				resp, err := http.Get(cb + "?code=" + issuedCode + "&state=" + url.QueryEscape(st))
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})

	if client.HasDesktopSession() {
		t.Fatal("expected HasDesktopSession=false before login")
	}

	res, err := client.Login(context.Background())
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if res.Status.Code != license.CodeOK || res.Status.Payload.Tier != license.TierTrialPro || res.Session.AccountID != "usr_alpha" {
		t.Fatalf("unexpected LoginResult: %+v", res)
	}
	if !client.HasDesktopSession() {
		t.Fatal("expected HasDesktopSession=true after login")
	}
	if info, err := os.Stat(filepath.Join(dir, "session.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("session.json perm = %v err = %v, want 0600", info, err)
	}

	refRes, err := client.RefreshSilent(context.Background())
	if err != nil {
		t.Fatalf("RefreshSilent failed: %v", err)
	}
	if refRes.Status.Payload.Tier != license.TierPro {
		t.Fatalf("expected upgraded tier pro after refresh, got %s", refRes.Status.Payload.Tier)
	}

	if err := client.SignOut(); err != nil {
		t.Fatalf("SignOut failed: %v", err)
	}
	if client.HasDesktopSession() {
		t.Fatal("expected HasDesktopSession=false after SignOut")
	}
	if _, err := os.Stat(destPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected account-backed license removed on SignOut, stat err=%v", err)
	}
}

func TestLoopbackRejectsBadState(t *testing.T) {
	_, _, kr := newTestKeypair(t)
	client := New(Config{
		PortalBaseURL: "https://nullpunkt.xenoo.dev/account.html",
		APIBaseURL:    "http://127.0.0.1:1",
		DestPath:      filepath.Join(t.TempDir(), "license.nplic"),
		VerifyOpts:    license.VerifyOptions{Keyring: kr},
		OpenBrowser: func(portalURL string) error {
			u, _ := url.Parse(portalURL)
			cb := u.Query().Get("desktop_callback")
			go func() {
				resp, err := http.Get(cb + "?code=abc&state=tampered_state")
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})
	_, err := client.Login(context.Background())
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState, got %v", err)
	}
}

func TestLoopbackRejectsBadSignatureWithoutTouchingDisk(t *testing.T) {
	_, _, kr := newTestKeypair(t)
	_, roguePriv, _ := newTestKeypair(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	badNplic, _ := license.Sign(roguePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_rogue",
		Tier:       license.TierTrialPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(14 * 24 * time.Hour).Format(time.RFC3339),
		AccountID:  "usr_rogue",
	})

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(desktopLicenseResponse{
			LicenseNplic: string(badNplic),
			RefreshToken: "ref_rogue",
			AccountID:    "usr_rogue",
		})
	}))
	defer apiSrv.Close()

	dir := t.TempDir()
	destPath := filepath.Join(dir, "license.nplic")
	client := New(Config{
		PortalBaseURL: "https://nullpunkt.xenoo.dev/account.html",
		APIBaseURL:    apiSrv.URL,
		DestPath:      destPath,
		VerifyOpts:    license.VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr},
		OpenBrowser: func(portalURL string) error {
			u, _ := url.Parse(portalURL)
			q := u.Query()
			go func() {
				resp, err := http.Get(q.Get("desktop_callback") + "?code=c1&state=" + url.QueryEscape(q.Get("state")))
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
			return nil
		},
	})

	_, err := client.Login(context.Background())
	if !errors.Is(err, ErrInvalidLicense) {
		t.Fatalf("expected ErrInvalidLicense, got %v", err)
	}
	if _, statErr := os.Stat(destPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("bad signature must not write license file: %v", statErr)
	}
	if client.HasDesktopSession() {
		t.Fatal("bad signature must not write session.json")
	}
}

func TestAirGappedZeroNetworkAndSignOutPreservesStaticLicense(t *testing.T) {
	_, priv, kr := newTestKeypair(t)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	verifyOpts := license.VerifyOptions{Now: now, BuildTime: now.Add(-24 * time.Hour), Keyring: kr}

	var hits atomic.Int32
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer apiSrv.Close()

	dir := t.TempDir()
	destPath := filepath.Join(dir, "license.nplic")

	// Install static air-gapped .nplic (empty AccountID/OrgID).
	staticNplic, err := license.Sign(priv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:  "lic_static_1",
		Tier:       license.TierPro,
		Seats:      1,
		IssuedAt:   now.Format(time.RFC3339),
		ValidUntil: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatalf("sign static: %v", err)
	}
	if err := os.WriteFile(destPath, staticNplic, 0o600); err != nil {
		t.Fatalf("write static: %v", err)
	}

	client := New(Config{
		APIBaseURL: apiSrv.URL,
		DestPath:   destPath,
		VerifyOpts: verifyOpts,
	})

	// No session.json -> ErrAirGapped, 0 hits.
	if _, err := client.RefreshSilent(context.Background()); !errors.Is(err, ErrAirGapped) {
		t.Fatalf("expected ErrAirGapped without session, got %v", err)
	}

	// Even if a stale session.json exists, static non-account .nplic prevents network traffic.
	_ = writeAtomic0600(filepath.Join(dir, "session.json"), []byte(`{"refresh_token":"stale"}`))
	if _, err := client.RefreshSilent(context.Background()); !errors.Is(err, ErrAirGapped) {
		t.Fatalf("expected ErrAirGapped for static .nplic, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("air-gapped RefreshSilent made %d HTTP calls, want 0", hits.Load())
	}

	// SignOut removes session.json but preserves the static air-gapped .nplic!
	if err := client.SignOut(); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, err := os.Stat(destPath); err != nil {
		t.Fatalf("SignOut must not delete air-gapped static .nplic: %v", err)
	}
}
