// Package launcher manages discovery, startup, and lifecycle supervision of
// Nullpunkt domain app binaries (e.g. aperture, trace) connected through the
// gongjang core instant IPC bus.
package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
)

// AppDescriptor describes an installed app binary discoverable by the launcher.
type AppDescriptor struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"display_name"`
	BinaryPath  string   `json:"binary_path"`
	DefaultArgs []string `json:"default_args,omitempty"`
}

// RunningApp tracks a supervised child process launched by the core.
type RunningApp struct {
	Descriptor AppDescriptor
	PID        int
	StartedAt  time.Time
	cmd        *exec.Cmd
	done       chan error
}

// Wait blocks until the child app process exits.
func (r *RunningApp) Wait() error {
	return <-r.done
}

// Launcher owns the core IPC broker and supervises launched domain app binaries.
type Launcher struct {
	broker *bus.Broker

	mu       sync.RWMutex
	registry map[string]AppDescriptor
	running  map[int]*RunningApp
}

// New creates a Launcher bound to sockPath (or bus.DefaultSocketPath if empty).
func New(sockPath string) *Launcher {
	l := &Launcher{
		broker:   bus.NewBroker(sockPath),
		registry: map[string]AppDescriptor{},
		running:  map[int]*RunningApp{},
	}
	l.DiscoverDefaultApps()
	return l
}

// SocketPath returns the core bus Unix socket path.
func (l *Launcher) SocketPath() string {
	return l.broker.SocketPath()
}

// StartBroker starts the local Unix IPC bus broker.
func (l *Launcher) StartBroker(ctx context.Context) error {
	return l.broker.Start(ctx)
}

// Close shuts down the broker and terminates any still-running child apps.
func (l *Launcher) Close() error {
	l.mu.RLock()
	procs := make([]*RunningApp, 0, len(l.running))
	for _, r := range l.running {
		procs = append(procs, r)
	}
	l.mu.RUnlock()

	for _, r := range procs {
		if r.cmd != nil && r.cmd.Process != nil {
			_ = r.cmd.Process.Kill()
		}
	}
	return l.broker.Close()
}

// RegisterApp adds or overrides a known app descriptor in the launcher registry.
func (l *Launcher) RegisterApp(desc AppDescriptor) error {
	id := strings.ToLower(strings.TrimSpace(desc.ID))
	if id == "" {
		return errors.New("launcher: app id required")
	}
	desc.ID = id
	if desc.DisplayName == "" {
		desc.DisplayName = id
	}
	l.mu.Lock()
	l.registry[id] = desc
	l.mu.Unlock()
	return nil
}

// DiscoverDefaultApps probes PATH and ~/.config/gongjang/apps.json for installed
// Nullpunkt domain app binaries (aperture, trace, etc.).
func (l *Launcher) DiscoverDefaultApps() {
	candidates := []struct {
		id   string
		name string
		bins []string
	}{
		{id: "aperture", name: "Aperture Aerospace IDE", bins: []string{"aperture"}},
		{id: "aperture-cli", name: "Aperture Headless CLI", bins: []string{"aperture-cli"}},
		{id: "trace", name: "Nullpunkt Trace PCB", bins: []string{"trace", "nullpunkt-trace"}},
	}
	for _, c := range candidates {
		for _, bin := range c.bins {
			if path, err := exec.LookPath(bin); err == nil && path != "" {
				_ = l.RegisterApp(AppDescriptor{
					ID:          c.id,
					DisplayName: c.name,
					BinaryPath:  path,
				})
				break
			}
		}
	}

	var cfgPath string
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		cfgPath = filepath.Join(cfgDir, "gongjang", "apps.json")
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		cfgPath = filepath.Join(home, ".config", "gongjang", "apps.json")
	}
	if cfgPath != "" {
		if raw, err := os.ReadFile(cfgPath); err == nil {
			var extras []AppDescriptor
			if json.Unmarshal(raw, &extras) == nil {
				for _, d := range extras {
					_ = l.RegisterApp(d)
				}
			}
		}
	}
}

// InstalledApps returns all registered/discovered app descriptors sorted by ID.
func (l *Launcher) InstalledApps() []AppDescriptor {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]AppDescriptor, 0, len(l.registry))
	for _, d := range l.registry {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Launch spawns appID (or an explicit binary path) with GONGJANG_BUS_SOCK
// injected so the app automatically connects to the core IPC bus.
func (l *Launcher) Launch(ctx context.Context, appIDOrPath string, extraArgs ...string) (*RunningApp, error) {
	key := strings.ToLower(strings.TrimSpace(appIDOrPath))
	if key == "" {
		return nil, errors.New("launcher: app id or binary path required")
	}

	l.mu.RLock()
	desc, ok := l.registry[key]
	l.mu.RUnlock()

	if !ok {
		// Allow launching an explicit local binary path or executable in PATH.
		resolved := appIDOrPath
		if !filepath.IsAbs(resolved) && !strings.ContainsRune(resolved, filepath.Separator) {
			p, err := exec.LookPath(resolved)
			if err != nil {
				return nil, fmt.Errorf("launcher: app %q not found in registry or PATH", appIDOrPath)
			}
			resolved = p
		}
		desc = AppDescriptor{
			ID:          filepath.Base(resolved),
			DisplayName: filepath.Base(resolved),
			BinaryPath:  resolved,
		}
	}

	args := append([]string{}, desc.DefaultArgs...)
	args = append(args, extraArgs...)

	cmd := exec.CommandContext(ctx, desc.BinaryPath, args...)
	cmd.Env = append(os.Environ(), bus.EnvBusSocket+"="+l.broker.SocketPath())
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("launcher: start %s (%s): %w", desc.ID, desc.BinaryPath, err)
	}

	run := &RunningApp{
		Descriptor: desc,
		PID:        cmd.Process.Pid,
		StartedAt:  time.Now().UTC(),
		cmd:        cmd,
		done:       make(chan error, 1),
	}

	l.mu.Lock()
	l.running[run.PID] = run
	l.mu.Unlock()

	go func() {
		err := cmd.Wait()
		l.mu.Lock()
		delete(l.running, run.PID)
		l.mu.Unlock()
		run.done <- err
		close(run.done)
	}()

	return run, nil
}
