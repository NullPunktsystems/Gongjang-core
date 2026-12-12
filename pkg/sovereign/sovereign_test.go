package sovereign

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestEnvVarName(t *testing.T) {
	cases := map[string]string{
		"Aperture":       "APERTURE_SOVEREIGN",
		"Trace":          "TRACE_SOVEREIGN",
		"  aperture cad": "APERTURE_CAD_SOVEREIGN",
		"gong-jang!!":    "GONG_JANG_SOVEREIGN",
		"":               "APP_SOVEREIGN",
	}
	for in, want := range cases {
		if got := EnvVarName(in); got != want {
			t.Errorf("EnvVarName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuardEnvPrecedence(t *testing.T) {
	t.Setenv(GlobalEnvVar, "")
	t.Setenv("TRACE_SOVEREIGN", "")

	g := NewGuard(Config{AppName: "Trace"})
	if g.Enabled() || g.Source() != SourceDefault || !g.TelemetryAllowed() {
		t.Fatal("expected online default")
	}
	if g := NewGuard(Config{AppName: "Trace", DefaultOn: true}); !g.Enabled() {
		t.Fatal("DefaultOn ignored")
	}

	t.Setenv(GlobalEnvVar, "on")
	if g := NewGuard(Config{AppName: "Trace"}); !g.Enabled() || g.Source() != SourceEnv {
		t.Fatal("global env override ignored")
	}

	// App-specific variable beats the global one.
	t.Setenv("TRACE_SOVEREIGN", "false")
	g = NewGuard(Config{AppName: "Trace"})
	if g.Enabled() || g.Source() != SourceEnv || g.EnvVar() != "TRACE_SOVEREIGN" {
		t.Fatalf("app env must win: enabled=%v source=%s", g.Enabled(), g.Source())
	}
	if err := g.SetEnabled(true); !errors.Is(err, ErrPinnedByEnv) {
		t.Fatalf("expected ErrPinnedByEnv, got %v", err)
	}
	if err := g.SetEnabled(false); err != nil {
		t.Fatalf("agreeing with env must be a no-op: %v", err)
	}

	t.Setenv("TRACE_SOVEREIGN", "garbage")
	t.Setenv(GlobalEnvVar, "")
	g = NewGuard(Config{AppName: "Trace"})
	if g.Source() != SourceDefault {
		t.Fatal("unrecognized env values must be ignored")
	}
	if err := g.SetEnabled(true); err != nil || !g.Enabled() || g.Source() != SourceRuntime || g.TelemetryAllowed() {
		t.Fatalf("runtime toggle failed: %v", err)
	}

	custom := NewGuard(Config{AppName: "Trace", EnvVar: "MY_AIRGAP"})
	if custom.EnvVar() != "MY_AIRGAP" {
		t.Fatal("custom env var ignored")
	}
}

func TestGuardNetworkChecks(t *testing.T) {
	t.Setenv(GlobalEnvVar, "")
	t.Setenv("APERTURE_SOVEREIGN", "1")
	g := NewGuard(Config{AppName: "Aperture", AllowHosts: []string{"License.Corp.Internal."}})

	allowed := []string{"localhost", "localhost:8080", "127.0.0.1:443", "[::1]:80", "::1", "app.localhost", "license.corp.internal:7000", ":9000"}
	for _, h := range allowed {
		if err := g.CheckHost(h); err != nil {
			t.Errorf("CheckHost(%q) = %v, want allowed", h, err)
		}
	}
	blocked := []string{"example.com", "api.openai.com:443", "8.8.8.8:53", "[2001:db8::1]:443", "localhost.evil.com"}
	for _, h := range blocked {
		if err := g.CheckHost(h); !errors.Is(err, ErrNetworkBlocked) {
			t.Errorf("CheckHost(%q) = %v, want ErrNetworkBlocked", h, err)
		}
	}
	if err := g.CheckHost("example.com"); err == nil || !strings.Contains(err.Error(), "Aperture") {
		t.Fatalf("error should name the app: %v", err)
	}

	for raw, wantBlocked := range map[string]bool{
		"https://telemetry.example.com/v1": true,
		"http://127.0.0.1:3000/health":     false,
		"file:///tmp/model.step":           false,
		"relative/path.json":               false,
		"http://[::1]:8080/":               false,
	} {
		err := g.CheckURL(raw)
		if wantBlocked != errors.Is(err, ErrNetworkBlocked) {
			t.Errorf("CheckURL(%q) = %v, wantBlocked=%v", raw, err, wantBlocked)
		}
	}

	called := false
	dial := g.DialContext(func(ctx context.Context, network, addr string) (net.Conn, error) {
		called = true
		return nil, errors.New("stub")
	})
	if _, err := dial(context.Background(), "tcp", "example.com:443"); !errors.Is(err, ErrNetworkBlocked) || called {
		t.Fatalf("blocked dial must not reach the dialer: %v called=%v", err, called)
	}
	if _, err := dial(context.Background(), "unix", "/run/app.sock"); err == nil || !called {
		t.Fatal("unix sockets must pass through to the dialer")
	}

	g2 := NewGuard(Config{AppName: "Off", EnvVar: "OFF_TEST_SOVEREIGN"})
	if err := g2.CheckHost("example.com"); err != nil {
		t.Fatalf("online mode must allow all hosts: %v", err)
	}
}

func TestWrapTransport(t *testing.T) {
	t.Setenv(GlobalEnvVar, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	g := NewGuard(Config{AppName: "Trace", EnvVar: "TRACE_WRAP_TEST"})
	if err := g.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: g.WrapTransport(nil)}

	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("loopback request must pass: %v", err)
	}
	resp.Body.Close()

	if _, err := client.Get("http://blocked.invalid/"); !errors.Is(err, ErrNetworkBlocked) {
		t.Fatalf("expected ErrNetworkBlocked, got %v", err)
	}

	proxyURL, err := url.Parse("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	wrapped := g.WrapTransport(&http.Transport{Proxy: http.ProxyURL(proxyURL)})
	req, _ := http.NewRequest(http.MethodGet, "http://example.com", nil)
	if u, err := wrapped.Proxy(req); err != nil || u != nil {
		t.Fatalf("proxy must be bypassed in sovereign mode: %v %v", u, err)
	}
	if err := g.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if u, err := wrapped.Proxy(req); err != nil || u == nil {
		t.Fatalf("proxy must be restored when online: %v %v", u, err)
	}
}

func TestBanner(t *testing.T) {
	t.Setenv(GlobalEnvVar, "")
	t.Setenv("TRACE_SOVEREIGN", "yes")
	b := NewGuard(Config{AppName: "Trace"}).Banner()
	if !b.Active || b.AppName != "Trace" || b.Title == "" || !strings.Contains(b.Detail, "Trace is air-gapped") ||
		!strings.Contains(b.Detail, "TRACE_SOVEREIGN") || b.Source != SourceEnv {
		t.Fatalf("unexpected banner %+v", b)
	}
	raw, err := json.Marshal(b)
	if err != nil || !strings.Contains(string(raw), `"active":true`) {
		t.Fatalf("banner json: %s %v", raw, err)
	}

	t.Setenv("TRACE_SOVEREIGN", "no")
	if b := NewGuard(Config{AppName: "Trace"}).Banner(); b.Active || b.Title != "" || b.Detail != "" {
		t.Fatalf("inactive banner must be empty: %+v", b)
	}
}

func TestGuardConcurrentToggle(t *testing.T) {
	t.Setenv(GlobalEnvVar, "")
	g := NewGuard(Config{AppName: "Race", EnvVar: "RACE_TEST_SOVEREIGN_UNSET"})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				_ = g.SetEnabled((i+j)%2 == 0)
				_ = g.CheckHost("example.com")
				_ = g.Banner()
				_ = g.TelemetryAllowed()
			}
		}()
	}
	wg.Wait()
}

func TestABACExportControl(t *testing.T) {
	t.Parallel()
	eu := Subject{UserID: "cinder", Nationality: "DE", EUPerson: true, Clearance: 2, Programs: []string{"NARA-X1"}}
	us := Subject{UserID: "sam", Nationality: "US", USPerson: true, Clearance: 1}
	none := Subject{UserID: "guest"}

	cases := []struct {
		name string
		sub  Subject
		res  Resource
		want bool
	}{
		{"public", none, Resource{ID: "a"}, true},
		{"cui denied", none, Resource{Marking: MarkingCUI}, false},
		{"cui allowed", us, Resource{Marking: MarkingCUI}, true},
		{"itar non-us", eu, Resource{Marking: MarkingITAR}, false},
		{"itar us", us, Resource{Marking: MarkingITAR}, true},
		{"eu dual-use eu", eu, Resource{Marking: MarkingEUExport}, true},
		{"eu dual-use us", us, Resource{Marking: MarkingEUExport}, false},
		{"secret low clearance", us, Resource{Marking: MarkingClassified}, false},
		{"secret compartment ok", eu, Resource{Marking: MarkingClassified, Program: "NARA-X1"}, true},
		{"secret wrong compartment", eu, Resource{Marking: MarkingClassified, Program: "OTHER"}, false},
		{"secret no compartment", eu, Resource{Marking: MarkingClassified}, true},
		{"unknown marking", eu, Resource{Marking: "WHAT"}, false},
	}
	for _, tc := range cases {
		if d := EvaluateABAC(tc.sub, tc.res); d.Allowed != tc.want || d.Reason == "" {
			t.Errorf("%s: got %+v, want allowed=%v", tc.name, d, tc.want)
		}
	}
}

func TestAuditLedgerTamperEvidence(t *testing.T) {
	t.Parallel()
	l := NewAuditLedger()
	eu := Subject{UserID: "cinder", EUPerson: true, Clearance: 2}
	if d := l.Record(eu, "read_engine", Resource{ID: "f119", Marking: MarkingITAR}); d.Allowed {
		t.Fatal("ITAR must be denied for non-US person")
	}
	l.Append("cinder", "export_tdp", "nara_x1_oml", true, "EU Dual-Use authorized")
	l.Append("cinder", "export_c99", "nara_x1_fw", true, "CUI authorized")
	if l.Len() != 3 || l.Verify() != nil {
		t.Fatalf("valid chain failed: len=%d err=%v", l.Len(), l.Verify())
	}

	snap := l.Entries()
	snap[1].Allowed = false
	if VerifyChain(snap) == nil {
		t.Fatal("field tamper not detected")
	}
	if VerifyChain(append(l.Entries()[:1], l.Entries()[2:]...)) == nil {
		t.Fatal("deletion not detected")
	}
	if l.Verify() != nil {
		t.Fatal("Entries must return a copy")
	}

	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	loaded := NewAuditLedger()
	if err := json.Unmarshal(raw, loaded); err != nil || loaded.Len() != 3 {
		t.Fatalf("round trip: %v", err)
	}
	loaded.Append("cinder", "after_load", "x", true, "ok")
	if loaded.Verify() != nil {
		t.Fatal("appending after load must keep the chain valid")
	}
	tampered := strings.Replace(string(raw), "export_tdp", "export_TDP", 1)
	if err := json.Unmarshal([]byte(tampered), NewAuditLedger()); err == nil {
		t.Fatal("tampered ledger must be rejected on load")
	}
}

func TestAuditLedgerConcurrentAppend(t *testing.T) {
	t.Parallel()
	l := NewAuditLedger()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				l.Append("u", "a", "r", true, "ok")
				_ = l.Entries()
			}
		}()
	}
	wg.Wait()
	if l.Len() != 400 || l.Verify() != nil {
		t.Fatalf("concurrent appends broke chain: len=%d err=%v", l.Len(), l.Verify())
	}
}
