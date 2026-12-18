package authclient

import (
	"crypto/tls"
	"net/http"
	"slices"
	"testing"
)

func TestAuthClientDefaultPQTLS13Config(t *testing.T) {
	c := New(Config{})
	tr, ok := c.cfg.HTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil || tr.TLSClientConfig == nil {
		t.Fatal("default authclient HTTPClient must configure PQ TLS transport")
	}
	if tr.TLSClientConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("MinVersion = %#x, want TLS 1.3 (%#x)", tr.TLSClientConfig.MinVersion, tls.VersionTLS13)
	}
	if !slices.Contains(tr.TLSClientConfig.CurvePreferences, tls.X25519MLKEM768) {
		t.Fatalf("CurvePreferences %v missing X25519MLKEM768", tr.TLSClientConfig.CurvePreferences)
	}
}

func TestBuildOpenBrowserCommandHardening(t *testing.T) {
	// Windows must use rundll32, never cmd /c start.
	bin, args, err := buildOpenBrowserCommand("windows", "https://nullpunkt.xenoo.dev/account.html?a=1&b=2")
	if err != nil {
		t.Fatalf("valid https url failed: %v", err)
	}
	if bin != "rundll32" || len(args) != 2 || args[0] != "url.dll,FileProtocolHandler" {
		t.Fatalf("unexpected windows command: %s %v", bin, args)
	}

	// Reject non-http/https schemes and control characters.
	for _, bad := range []string{
		"",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"https://example.com/\ncalc.exe",
		"http://",
	} {
		if _, _, err := buildOpenBrowserCommand("windows", bad); err == nil {
			t.Errorf("expected error for unsafe URL %q", bad)
		}
	}
}
