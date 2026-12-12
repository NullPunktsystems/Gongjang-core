// Package sovereign provides sovereignty and export-control building blocks
// shared by Nullpunkt apps: an air-gap guard that blocks network egress and
// telemetry, attribute-based access control for CUI / ITAR / EU dual-use
// markings, and a SHA-256 hash-chained tamper-evident audit ledger
// (CMMC 2.0 / NIST SP 800-171 style).
package sovereign

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
)

// GlobalEnvVar switches sovereign mode for every Nullpunkt app at once. An
// app-specific variable (see EnvVarName) takes precedence.
const GlobalEnvVar = "NULLPUNKT_SOVEREIGN"

var (
	// ErrNetworkBlocked is returned for any non-local destination while sovereign mode is on.
	ErrNetworkBlocked = errors.New("sovereign: network egress blocked")
	// ErrPinnedByEnv is returned when a runtime toggle contradicts an environment override.
	ErrPinnedByEnv = errors.New("sovereign: mode is pinned by environment variable")
)

// Source records what decided the current mode.
type Source string

const (
	SourceDefault Source = "default"
	SourceEnv     Source = "env"
	SourceRuntime Source = "runtime"
)

// Config configures a Guard.
type Config struct {
	// AppName is shown in banners and derives the env var name (required).
	AppName string
	// EnvVar overrides the derived <APPNAME>_SOVEREIGN variable name.
	EnvVar string
	// DefaultOn starts in sovereign mode when no env override is set.
	DefaultOn bool
	// AllowHosts lists extra hosts reachable in sovereign mode, such as an
	// on-premises license server. Loopback is always allowed.
	AllowHosts []string
}

// Banner is the metadata a UI needs to render the offline status banner.
type Banner struct {
	Active  bool   `json:"active"`
	AppName string `json:"app_name"`
	Title   string `json:"title,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Source  Source `json:"source"`
	EnvVar  string `json:"env_var"`
}

// DialFunc matches net.Dialer.DialContext.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Guard enforces sovereign (air-gapped) mode. It is safe for concurrent use.
type Guard struct {
	appName string
	envVar  string
	allow   map[string]bool

	mu      sync.RWMutex
	enabled bool
	source  Source
}

// EnvVarName derives the per-app override variable, e.g. "Aperture CAD" ->
// "APERTURE_CAD_SOVEREIGN".
func EnvVarName(appName string) string {
	var b strings.Builder
	lastUnderscore := true
	for _, r := range strings.ToUpper(strings.TrimSpace(appName)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	name := strings.TrimSuffix(b.String(), "_")
	if name == "" {
		name = "APP"
	}
	return name + "_SOVEREIGN"
}

// NewGuard builds a Guard, applying the app env var, then GlobalEnvVar, then
// cfg.DefaultOn. Env values: 1/true/yes/on/enabled or 0/false/no/off/disabled.
func NewGuard(cfg Config) *Guard {
	appName := strings.TrimSpace(cfg.AppName)
	if appName == "" {
		appName = "App"
	}
	g := &Guard{
		appName: appName,
		envVar:  cfg.EnvVar,
		allow:   map[string]bool{},
		enabled: cfg.DefaultOn,
		source:  SourceDefault,
	}
	if g.envVar == "" {
		g.envVar = EnvVarName(appName)
	}
	for _, h := range cfg.AllowHosts {
		if h = normalizeHost(h); h != "" {
			g.allow[h] = true
		}
	}
	for _, name := range []string{g.envVar, GlobalEnvVar} {
		if on, ok := parseSwitch(os.Getenv(name)); ok {
			g.enabled, g.source = on, SourceEnv
			break
		}
	}
	return g
}

// AppName returns the configured application name.
func (g *Guard) AppName() string { return g.appName }

// EnvVar returns the per-app override variable name.
func (g *Guard) EnvVar() string { return g.envVar }

// Enabled reports whether sovereign mode is on.
func (g *Guard) Enabled() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.enabled
}

// Source reports what decided the current mode.
func (g *Guard) Source() Source {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.source
}

// SetEnabled toggles sovereign mode at runtime. An environment override
// cannot be contradicted; doing so returns ErrPinnedByEnv.
func (g *Guard) SetEnabled(on bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.source == SourceEnv {
		if on != g.enabled {
			return fmt.Errorf("%w %s", ErrPinnedByEnv, g.envVar)
		}
		return nil
	}
	g.enabled, g.source = on, SourceRuntime
	return nil
}

// TelemetryAllowed reports whether analytics, crash reporting, and update
// checks may run.
func (g *Guard) TelemetryAllowed() bool { return !g.Enabled() }

// CheckHost returns ErrNetworkBlocked if sovereign mode is on and hostport
// ("host", "host:port", "[::1]:443") is neither loopback nor allowlisted.
func (g *Guard) CheckHost(hostport string) error {
	if !g.Enabled() {
		return nil
	}
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = normalizeHost(host)
	if host == "" || isLoopback(host) || g.allow[host] {
		return nil
	}
	return fmt.Errorf("%w: %s refused connection to %q", ErrNetworkBlocked, g.appName, host)
}

// CheckURL applies CheckHost to a URL's host. file: and relative URLs pass.
func (g *Guard) CheckURL(raw string) error {
	if !g.Enabled() {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: unparseable URL: %v", ErrNetworkBlocked, err)
	}
	if u.Scheme == "" || strings.EqualFold(u.Scheme, "file") {
		return nil
	}
	return g.CheckHost(u.Host)
}

// DialContext wraps next (nil uses a default net.Dialer) so blocked
// destinations fail before any packet leaves the machine. Unix sockets pass.
func (g *Guard) DialContext(next DialFunc) DialFunc {
	if next == nil {
		next = (&net.Dialer{}).DialContext
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if !strings.HasPrefix(network, "unix") {
			if err := g.CheckHost(addr); err != nil {
				return nil, err
			}
		}
		return next(ctx, network, addr)
	}
}

// WrapTransport returns a clone of base (nil uses http.DefaultTransport)
// whose dials are guarded and whose proxy is bypassed while sovereign mode is
// on, so a local proxy cannot tunnel traffic out.
func (g *Guard) WrapTransport(base *http.Transport) *http.Transport {
	if base == nil {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			base = dt
		} else {
			base = &http.Transport{}
		}
	}
	t := base.Clone()
	t.DialContext = g.DialContext(t.DialContext)
	if t.DialTLSContext != nil {
		t.DialTLSContext = g.DialContext(t.DialTLSContext)
	}
	proxy := t.Proxy
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		if g.Enabled() || proxy == nil {
			return nil, nil
		}
		return proxy(req)
	}
	return t
}

// Banner returns offline status banner metadata for the current mode.
func (g *Guard) Banner() Banner {
	g.mu.RLock()
	defer g.mu.RUnlock()
	b := Banner{Active: g.enabled, AppName: g.appName, Source: g.source, EnvVar: g.envVar}
	if g.enabled {
		b.Title = "Sovereign mode"
		b.Detail = g.appName + " is air-gapped. Network access and telemetry are off."
		if g.source == SourceEnv {
			b.Detail += " Set by " + g.envVar + "."
		}
	}
	return b
}

func parseSwitch(v string) (on, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "enabled":
		return true, true
	case "0", "false", "no", "off", "disabled":
		return false, true
	default:
		return false, false
	}
}

func normalizeHost(h string) string {
	h = strings.TrimSpace(h)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	if i := strings.IndexByte(h, '%'); i >= 0 {
		h = h[:i]
	}
	return strings.TrimSuffix(strings.ToLower(h), ".")
}

func isLoopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
