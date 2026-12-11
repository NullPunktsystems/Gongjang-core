//go:build unix

package discordrpc

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const ipcSlotCount = 10

func dialSocket(ctx context.Context, explicitPath string, timeout time.Duration) (net.Conn, string, error) {
	dialer := net.Dialer{Timeout: timeout}

	if explicitPath != "" {
		conn, err := dialer.DialContext(ctx, "unix", explicitPath)
		if err != nil {
			return nil, "", fmt.Errorf("%w: %w", ErrDiscordUnavailable, err)
		}
		return conn, explicitPath, nil
	}

	dirs := candidateSocketDirs()
	for _, dir := range dirs {
		for slot := range ipcSlotCount {
			if ctx.Err() != nil {
				return nil, "", ctx.Err()
			}
			path := filepath.Join(dir, "discord-ipc-"+strconv.Itoa(slot))
			conn, err := dialer.DialContext(ctx, "unix", path)
			if err == nil {
				return conn, path, nil
			}
		}
	}

	return nil, "", ErrDiscordUnavailable
}

func candidateSocketDirs() []string {
	xdgRuntime := os.Getenv("XDG_RUNTIME_DIR")
	runUser := filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	tmpDir := os.Getenv("TMPDIR")

	raw := []string{
		xdgRuntime,
		runUser,
		tmpDir,
		"/tmp",
	}
	if xdgRuntime != "" {
		raw = append(raw,
			filepath.Join(xdgRuntime, "app", "com.discordapp.Discord"),
			filepath.Join(xdgRuntime, "snap.discord"),
		)
	}
	if runUser != xdgRuntime {
		raw = append(raw,
			filepath.Join(runUser, "app", "com.discordapp.Discord"),
			filepath.Join(runUser, "snap.discord"),
		)
	}

	seen := make(map[string]struct{}, len(raw))
	dirs := make([]string, 0, len(raw))
	for _, d := range raw {
		if d == "" {
			continue
		}
		clean := filepath.Clean(d)
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}
	return dirs
}
