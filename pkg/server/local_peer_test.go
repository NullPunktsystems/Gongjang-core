package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func TestLocalPeerModeLicenseAndAddressPolicy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv(license.EnvLicenseVar, "")

	keys := newSeatTestKeys(t)
	issuedAt := keys.issuedAt.Format(time.RFC3339)
	validUntil := keys.issuedAt.Add(30 * 24 * time.Hour).Format(time.RFC3339)

	// (a) Free / unlicensed evaluation mode rejected in local-peer mode.
	if _, err := New(Config{
		LocalPeerMode:     true,
		RequireLicense:    true,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), string(license.CodeNoLicense)) {
		t.Fatalf("expected ERR_NO_LICENSE for Free/Eval in local-peer mode, got %v", err)
	}

	// Expired Pro license rejected in local-peer mode.
	expiredPath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_lp_pro_exp",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      issuedAt,
		ValidUntil:    keys.issuedAt.Add(1 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
	})
	if _, err := New(Config{
		LocalPeerMode:     true,
		RequireLicense:    true,
		LicensePath:       expiredPath,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), string(license.CodeExpired)) {
		t.Fatalf("expected ERR_EXPIRED for expired Pro in local-peer mode, got %v", err)
	}

	// Valid Pro license (ServerEnabled=false, Seats=1).
	proPath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_lp_pro",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      issuedAt,
		ValidUntil:    validUntil,
		ServerEnabled: false,
	})

	// (d) Full hosted server mode (LocalPeerMode=false) STILL rejects TierPro.
	if _, err := New(Config{
		LocalPeerMode:     false,
		RequireLicense:    true,
		LicensePath:       proPath,
		LicenseVerifyOpts: keys.verifyOpts,
	}); err == nil || !errors.Is(err, license.ErrLocked) || !strings.Contains(err.Error(), "server_enabled") {
		t.Fatalf("expected hosted mode to still reject Pro (server_enabled=false), got %v", err)
	}

	// Listen address validation: reject wildcard and public IPs; allow loopback and private LAN.
	for _, badAddr := range []string{":8443", "0.0.0.0:8443", "[::]:8443", "203.0.113.10:8443", "example.com:8443"} {
		if _, err := New(Config{
			ListenAddr:        badAddr,
			LocalPeerMode:     true,
			RequireLicense:    true,
			LicensePath:       proPath,
			LicenseVerifyOpts: keys.verifyOpts,
		}); err == nil {
			t.Fatalf("expected local-peer mode to reject non-local listen addr %q", badAddr)
		}
	}
	for _, goodAddr := range []string{"127.0.0.1:0", "[::1]:0", "localhost:0", "192.168.1.25:8443", "10.0.0.5:8443"} {
		if err := validateLocalPeerListenAddr(goodAddr); err != nil {
			t.Fatalf("expected local-peer mode to accept %q, got %v", goodAddr, err)
		}
	}
}

func TestLocalPeerModePro3PeerCapAndEnterpriseBlocked(t *testing.T) {
	t.Parallel()
	keys := newSeatTestKeys(t)
	proPath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_lp_pro_3peers",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      keys.issuedAt.Format(time.RFC3339),
		ValidUntil:    keys.issuedAt.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
	})

	users := make([]UserSeed, 4)
	for i := range users {
		name := fmt.Sprintf("peer%d", i+1)
		users[i] = UserSeed{Username: name, Password: "pw", DisplayName: name, Role: RoleAdmin}
	}

	srv, err := New(Config{
		ListenAddr:        "127.0.0.1:0",
		LocalPeerMode:     true,
		RequireLicense:    true,
		LicensePath:       proPath,
		LicenseVerifyOpts: keys.verifyOpts,
		Users:             users,
		SeatTTL:           15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("New(LocalPeerMode, Pro): %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close()
	})

	tokens := make([]string, 4)
	for i, u := range users {
		c := loginClient(t, ts.URL, u.Username, u.Password)
		tokens[i] = c.Token()
	}

	// (b) First 3 distinct peers succeed concurrently under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := range 3 {
		wg.Add(1)
		go func(tok string) {
			defer wg.Done()
			resp := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tok)
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("expected 200 for active local peer, got %d", resp.StatusCode)
			}
		}(tokens[i])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Health reports mode="local-peer", tier="pro", 3/3 active peers.
	hc := NewClient(ts.URL)
	defer hc.Close()
	health, err := hc.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if health.Mode != "local-peer" || health.LicenseTier != license.TierPro || health.SeatsActive != 3 || health.SeatsMax != 3 {
		t.Fatalf("Health = %+v, want mode=local-peer tier=pro 3/3", health)
	}

	// 4th distinct peer is deterministically rejected with HTTP 403 license_local_peer_limit_exceeded.
	resp4 := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tokens[3])
	var limitErr SeatLimitError
	decErr := json.NewDecoder(resp4.Body).Decode(&limitErr)
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusForbidden {
		t.Fatalf("4th peer status = %d, want 403", resp4.StatusCode)
	}
	if decErr != nil || limitErr.Error != ErrCodeLocalPeerLimitExceeded || limitErr.MaxSeats != 3 || limitErr.ActiveSeats != 3 {
		t.Fatalf("4th peer body = %+v (decErr=%v), want %s 3/3", limitErr, decErr, ErrCodeLocalPeerLimitExceeded)
	}

	// (c) Enterprise-only endpoints return HTTP 403 enterprise_license_required in local-peer mode.
	enterpriseEndpoints := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/projects/p1/governance"},
		{http.MethodPut, "/api/v1/projects/p1/governance"},
		{http.MethodGet, "/api/v1/projects/p1/reviews"},
		{http.MethodPost, "/api/v1/projects/p1/reviews"},
		{http.MethodGet, "/api/v1/projects/p1/reviews/r1"},
		{http.MethodPost, "/api/v1/projects/p1/reviews/r1/decision"},
		{http.MethodPost, "/api/v1/projects/p1/reviews/r1/merge"},
		{http.MethodGet, "/api/v1/audit/export"},
		{http.MethodGet, "/api/v1/projects/p1/signoffs"},
		{http.MethodPost, "/api/v1/projects/p1/signoffs"},
		{http.MethodPost, "/api/v1/signoff/verify"},
		{http.MethodGet, "/api/v1/library/items"},
		{http.MethodPost, "/api/v1/library/items"},
		{http.MethodGet, "/api/v1/ci/lts"},
		{http.MethodPost, "/api/v1/ci/tokens"},
		{http.MethodPost, "/api/v1/auth/sso"},
		{http.MethodPost, "/api/v1/scim/v2/Users"},
		{http.MethodPost, "/api/v1/seats/delegated/lease"},
		{http.MethodDelete, "/api/v1/seats/delegated/lease/s1"},
		{http.MethodPost, "/api/v1/seats/delegated/verify"},
	}
	for _, ep := range enterpriseEndpoints {
		resp := authedRequest(t, ts.Client(), ep.method, ts.URL+ep.path, tokens[0])
		var apiErr APIError
		err := json.NewDecoder(resp.Body).Decode(&apiErr)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403", ep.method, ep.path, resp.StatusCode)
		}
		if err != nil || apiErr.Code != ErrCodeEnterpriseRequired {
			t.Fatalf("%s %s body = %+v (err=%v), want code=%s", ep.method, ep.path, apiErr, err, ErrCodeEnterpriseRequired)
		}
	}

	// Logging out peer1 frees a slot so peer4 can connect.
	respOut := authedRequest(t, ts.Client(), http.MethodPost, ts.URL+"/api/v1/auth/logout", tokens[0])
	respOut.Body.Close()
	if respOut.StatusCode != http.StatusOK {
		t.Fatalf("logout peer1 status = %d, want 200", respOut.StatusCode)
	}
	resp4After := authedRequest(t, ts.Client(), http.MethodGet, ts.URL+"/api/v1/auth/me", tokens[3])
	resp4After.Body.Close()
	if resp4After.StatusCode != http.StatusOK {
		t.Fatalf("4th peer after logout status = %d, want 200", resp4After.StatusCode)
	}
}

func TestStartLocalPeerHelper(t *testing.T) {
	t.Parallel()
	keys := newSeatTestKeys(t)
	proPath := writeSignedLicense(t, keys.onlinePriv, license.DefaultOnlineProKID, license.Payload{
		LicenseID:     "lic_lp_helper",
		Tier:          license.TierPro,
		Seats:         1,
		IssuedAt:      keys.issuedAt.Format(time.RFC3339),
		ValidUntil:    keys.issuedAt.Add(30 * 24 * time.Hour).Format(time.RFC3339),
		ServerEnabled: false,
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, err := StartLocalPeer(ctx, func(cfg *Config) {
		cfg.LicensePath = proPath
		cfg.LicenseVerifyOpts = keys.verifyOpts
	})
	if err != nil {
		t.Fatalf("StartLocalPeer: %v", err)
	}
	defer srv.Close()

	c := NewClient(srv.URL())
	defer c.Close()
	h, err := c.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if h.Mode != "local-peer" || h.LicenseTier != license.TierPro || h.SeatsMax != license.ProMaxLocalPeers {
		t.Fatalf("StartLocalPeer health = %+v, want mode=local-peer tier=pro max=3", h)
	}
}
