//go:build windows

package discordrpc

import (
	"context"
	"net"
	"time"
)

func dialSocket(_ context.Context, _ string, _ time.Duration) (net.Conn, string, error) {
	return nil, "", ErrDiscordUnavailable
}
