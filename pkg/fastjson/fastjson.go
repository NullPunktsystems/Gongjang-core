// Package fastjson provides a drop-in, pure-Go (CGO_ENABLED=0) SIMD-accelerated
// JSON codec backed by github.com/bytedance/sonic on amd64/arm64 (Linux, macOS,
// Windows) with a transparent encoding/json fallback on all other targets.
//
// Standard functions (Marshal, MarshalIndent, Unmarshal, UnmarshalString,
// NewEncoder, NewDecoder, Valid) preserve encoding/json compatibility (HTML
// escaping, sorted map keys, strict validation). Fast functions (MarshalFast,
// UnmarshalFast) use sonic.ConfigFastest for trusted internal hot paths
// (IPC, undo snapshots, caches) where key sorting and HTML escaping are not
// required.
package fastjson

import (
	"bytes"
	"encoding/json"
	"io"
	"sync"
)

// RawMessage is an alias for encoding/json.RawMessage for drop-in compatibility.
type RawMessage = json.RawMessage

// Encoder writes JSON values to an output stream.
type Encoder interface {
	Encode(v any) error
	SetEscapeHTML(on bool)
	SetIndent(prefix, indent string)
}

// Decoder reads and decodes JSON values from an input stream.
type Decoder interface {
	Decode(v any) error
	UseNumber()
	DisallowUnknownFields()
	Buffered() io.Reader
	More() bool
}

const maxPooledBufCap = 1 << 20 // 1 MiB cap to avoid retaining huge buffers in pool

var bufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 4096))
	},
}

// GetBuffer borrows a reset bytes.Buffer from the package pool.
func GetBuffer() *bytes.Buffer {
	b := bufPool.Get().(*bytes.Buffer)
	b.Reset()
	return b
}

// PutBuffer returns a bytes.Buffer to the package pool if its capacity is bounded.
func PutBuffer(b *bytes.Buffer) {
	if b == nil || b.Cap() > maxPooledBufCap {
		return
	}
	b.Reset()
	bufPool.Put(b)
}

// MarshalToBuffer encodes v using standard-compatible Marshal into a pooled
// buffer and returns it. Callers should return the buffer via PutBuffer.
func MarshalToBuffer(v any) (*bytes.Buffer, error) {
	data, err := Marshal(v)
	if err != nil {
		return nil, err
	}
	b := GetBuffer()
	_, _ = b.Write(data)
	return b, nil
}

// MarshalFastToBuffer encodes v using MarshalFast into a pooled buffer and
// returns it. Callers should return the buffer via PutBuffer.
func MarshalFastToBuffer(v any) (*bytes.Buffer, error) {
	data, err := MarshalFast(v)
	if err != nil {
		return nil, err
	}
	b := GetBuffer()
	_, _ = b.Write(data)
	return b, nil
}
