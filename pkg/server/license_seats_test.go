package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

type seatTestKeys struct {
	onlinePriv ed25519.PrivateKey
	masterPriv ed25519.PrivateKey
	verifyOpts license.VerifyOptions
	issuedAt   time.Time
}

func newSeatTestKeys(t *testing.T) seatTestKeys {
	t.Helper()
	onPub, onPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate online key: %v", err)
	}
	maPub, maPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}
	build := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	issued := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	kr := license.Keyring{
		license.DefaultOnlineProKID: {
			KID:      license.DefaultOnlineProKID,
			PubKey:   onPub,
			KeyClass: license.KeyClassOnlinePro,
		},
		license.DefaultOfflineMasterKID: {
			KID:      license.DefaultOfflineMasterKID,
			PubKey:   maPub,
			KeyClass: license.KeyClassOfflineMaster,
		},
	}
	return seatTestKeys{
		onlinePriv: onPriv,
		masterPriv: maPriv,
		verifyOpts: license.VerifyOptions{
			Now:       issued.Add(2 * time.Hour),
			BuildTime: build,
			Keyring:   kr,
		},
		issuedAt: issued,
	}
}

func writeSignedLicense(t *testing.T, priv ed25519.PrivateKey, kid string, payload license.Payload) string {
	t.Helper()
	raw, err := license.Sign(priv, kid, payload)
	if err != nil {
		t.Fatalf("license.Sign: %v", err)
	}
	p := filepath.Join(t.TempDir(), payload.LicenseID+".nplic")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatalf("write license file: %v", err)
	}
	return p
}

func TestLicenseStartupVerification(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(license.EnvLicenseVar, "")

	keys := newSeatTestKeys(t)
	validUntil := keys.issuedAt.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	issuedAt := keys.issuedAt.Format(time.RFC3339)

	// 1. Missing license when RequireLicense=true -> ERR_NO_LICENSE.
	if _, err := New(Config{
		RequireLicense:    true,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), string(license.CodeNoLicense)) {
		t.Fatalf("expected ERR_NO_LICENSE error, got %v", err)
	}

	// 2. Valid Pro license (server_enabled=false) rejected.
	proPath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_srv_pro",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      issuedAt,
		ValidUntil:    validUntil,
		ServerEnabled: false,
	})
	if _, err := New(Config{
		RequireLicense:    true,
		LicensePath:       proPath,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), "server_enabled") {
		t.Fatalf("expected server_enabled rejection for Pro license, got %v", err)
	}

	// 3. online_pro key attempting server_enabled=true -> ERR_KEY_SCOPE_VIOLATION.
	scopePath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_srv_scope_bad",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      issuedAt,
		ValidUntil:    validUntil,
		ServerEnabled: true,
	})
	if _, err := New(Config{
		RequireLicense:    true,
		LicensePath:       scopePath,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), string(license.CodeKeyScopeViolation)) {
		t.Fatalf("expected ERR_KEY_SCOPE_VIOLATION, got %v", err)
	}

	// 4. offline_master-signed enterprise (4 seats) and eval_ent accepted.
	for _, tc := range []struct {
		id    string
		tier  string
		seats int
	}{
		{id: "lic_srv_ent4", tier: license.TierEnterprise, seats: 4},
		{id: "lic_srv_eval_ent2", tier: license.TierEvalEnt, seats: 2},
	} {
		licPath := writeSignedLicense(t, keys.masterPriv, license.DefaultOfflineMasterKID, license.Payload{
			LicenseID:     tc.id,
			Tier:          tc.tier,
			Seats:         tc.seats,
			IssuedAt:      issuedAt,
			ValidUntil:    validUntil,
			ServerEnabled: true,
		})
		srv, err := New(Config{
			RequireLicense:    true,
			LicensePath:       licPath,
			LicenseVerifyOpts: keys.verifyOpts,
		})
		if err != nil {
			t.Fatalf("New(%s): %v", tc.tier, err)
		}
		ts := httptest.NewServer(srv.Handler())
		c := NewClient(ts.URL)
		h, err := c.Health(context.Background())
		c.Close()
		ts.Close()
		_ = srv.Close()
		if err != nil {
			t.Fatalf("Health(%s): %v", tc.tier, err)
		}
		if h.LicenseTier != tc.tier || h.SeatsMax != tc.seats || h.SeatsActive != 0 {
			t.Fatalf("Health(%s) = %+v, want tier=%s active=0 max=%d", tc.tier, h, tc.tier, tc.seats)
		}
	}
}

func authedRequest(t *testing.T, client *http.Client, method, url, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestConcurrentSeatEnforcementAndLogoutRelease(t *testing.T) {
	t.Parallel()
	keys := newSeatTestKeys(t)
	entPath := writeSignedLicense(t, keys.masterPriv, license.DefaultOfflineMasterKID, license.Payload{
		LicenseID:     "lic_ent_4seats",
		Tier:          license.TierEnterprise,
		Seats:         4,
		IssuedAt:      keys.issuedAt.Format(time.RFC3339),
		ValidUntil:    keys.issuedAt.Add(365 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: true,
	})

	users := make([]UserSeed, 5)
	for i := range users {
		name := fmt.Sprintf("u%d", i+1)
		users[i] = UserSeed{Username: name, Password: "pw", DisplayName: name, Role: RoleEngineer}
	}

	srv, err := New(Config{
		Users:             users,
		RequireLicense:    true,
		LicensePath:       entPath,
		LicenseVerifyOpts: keys.verifyOpts,
		SeatTTL:           15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close()
	})

	tokens := make([]string, 5)
	for i, u := range users {
		c := loginClient(t, ts.URL, u.Username, u.Password)
		tokens[i] = c.Token()
	}

	// First 4 distinct users succeed concurrently (verifies -race safety).
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := range 4 {
		wg.Add(1)
		go func(tok string) {
			defer wg.Done()
			resp := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tok)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("expected 200, got %d", resp.StatusCode)
			}
		}(tokens[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Health reflects 4/4 active seats.
	hc := NewClient(ts.URL)
	defer hc.Close()
	health, err := hc.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if health.LicenseTier != license.TierEnterprise || health.SeatsActive != 4 || health.SeatsMax != 4 {
		t.Fatalf("Health = %+v, want enterprise 4/4", health)
	}

	// 5th distinct user is rejected with HTTP 403 license_seat_limit_exceeded.
	resp5 := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tokens[4])
	var seatErr SeatLimitError
	decErr := json.NewDecoder(resp5.Body).Decode(&seatErr)
	resp5.Body.Close()
	if resp5.StatusCode != http.StatusForbidden {
		t.Fatalf("5th user status = %d, want 403", resp5.StatusCode)
	}
	if decErr != nil || seatErr.Error != ErrCodeSeatLimitExceeded || seatErr.MaxSeats != 4 || seatErr.ActiveSeats != 4 {
		t.Fatalf("5th user body = %+v (decErr=%v), want license_seat_limit_exceeded 4/4", seatErr, decErr)
	}

	// Existing active user (u1) continues to succeed, then logs out to free a seat.
	resp1 := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tokens[0])
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("active user u1 status = %d, want 200", resp1.StatusCode)
	}
	respOut := authedRequest(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/logout", tokens[0])
	respOut.Body.Close()
	if respOut.StatusCode != http.StatusOK {
		t.Fatalf("logout u1 status = %d, want 200", respOut.StatusCode)
	}

	// 5th user now succeeds and claims the freed seat.
	resp5After := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tokens[4])
	resp5After.Body.Close()
	if resp5After.StatusCode != http.StatusOK {
		t.Fatalf("5th user after logout status = %d, want 200", resp5After.StatusCode)
	}
}
