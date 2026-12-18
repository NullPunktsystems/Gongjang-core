package sandbox

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultTimeout         = 5 * time.Second
	defaultMaxCalls        = 32
	defaultMaxOutputBytes  = 64 * 1024
	defaultMaxLogBytes     = 16 * 1024
	defaultMaxLogLines     = 128
	defaultMaxScriptBytes  = 64 * 1024
	defaultMaxCallArgBytes = 64 * 1024
	maxCallStackSize       = 1024
)

var (
	ErrTimeout         = errors.New("sandbox: execution timeout")
	ErrCallLimit       = errors.New("sandbox: call limit exceeded")
	ErrOutputTooLarge  = errors.New("sandbox: output payload exceeds limit")
	ErrScriptTooLarge  = errors.New("sandbox: script exceeds maximum size")
	ErrCallArgTooLarge = errors.New("sandbox: app.call argument exceeds maximum size")
	ErrScriptError     = errors.New("sandbox: script execution failed")
)

// Limits bounds JS sandbox execution time, tool calls, script size, call arg size, output size, and logs.
type Limits struct {
	Timeout         time.Duration // default 5s
	MaxCalls        int           // default 32
	MaxOutputBytes  int           // default 64 * 1024
	MaxLogBytes     int           // default 16 * 1024
	MaxLogLines     int           // default 128
	MaxScriptBytes  int           // default 64 * 1024
	MaxCallArgBytes int           // default 64 * 1024
}

// DefaultLimits returns the default resource bounds for sandbox execution.
func DefaultLimits() Limits {
	return Limits{
		Timeout:         defaultTimeout,
		MaxCalls:        defaultMaxCalls,
		MaxOutputBytes:  defaultMaxOutputBytes,
		MaxLogBytes:     defaultMaxLogBytes,
		MaxLogLines:     defaultMaxLogLines,
		MaxScriptBytes:  defaultMaxScriptBytes,
		MaxCallArgBytes: defaultMaxCallArgBytes,
	}
}

func resolveLimits(overrides ...Limits) Limits {
	lim := DefaultLimits()
	if len(overrides) == 0 {
		return lim
	}
	ov := overrides[0]
	if ov.Timeout > 0 {
		lim.Timeout = ov.Timeout
	}
	if ov.MaxCalls > 0 {
		lim.MaxCalls = ov.MaxCalls
	}
	if ov.MaxOutputBytes > 0 {
		lim.MaxOutputBytes = ov.MaxOutputBytes
	}
	if ov.MaxLogBytes > 0 {
		lim.MaxLogBytes = ov.MaxLogBytes
	}
	if ov.MaxLogLines > 0 {
		lim.MaxLogLines = ov.MaxLogLines
	}
	if ov.MaxScriptBytes > 0 {
		lim.MaxScriptBytes = ov.MaxScriptBytes
	}
	if ov.MaxCallArgBytes > 0 {
		lim.MaxCallArgBytes = ov.MaxCallArgBytes
	}
	return lim
}

type logBuffer struct {
	lines     []string
	usedBytes int
	maxBytes  int
	maxLines  int
}

func newLogBuffer(maxBytes, maxLines int) *logBuffer {
	return &logBuffer{
		maxBytes: maxBytes,
		maxLines: maxLines,
	}
}

func (b *logBuffer) append(line string) {
	if len(b.lines) >= b.maxLines || b.usedBytes >= b.maxBytes {
		return
	}
	rem := b.maxBytes - b.usedBytes
	if len(line) > rem {
		line = truncateUTF8(line, rem)
	}
	b.lines = append(b.lines, line)
	b.usedBytes += len(line)
}

func (b *logBuffer) snapshot() []string {
	if len(b.lines) == 0 {
		return nil
	}
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	// Walk back from maxBytes to avoid splitting a multi-byte UTF-8 rune.
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return strings.Clone(s[:maxBytes])
}
