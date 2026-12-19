//go:build (amd64 || arm64) && (linux || darwin || windows)

package fastjson

import (
	"io"

	"github.com/bytedance/sonic"
)

var (
	stdAPI  = sonic.ConfigStd
	fastAPI = sonic.ConfigFastest
)

// BackendName identifies the active JSON implementation.
const BackendName = "sonic"

// Marshal returns the encoding/json-compatible JSON encoding of v.
func Marshal(v any) ([]byte, error) {
	return stdAPI.Marshal(v)
}

// MarshalIndent is like Marshal but applies Indent to format the output.
func MarshalIndent(v any, prefix, indent string) ([]byte, error) {
	return stdAPI.MarshalIndent(v, prefix, indent)
}

// Unmarshal parses the JSON-encoded data and stores the result in v.
func Unmarshal(data []byte, v any) error {
	return stdAPI.Unmarshal(data, v)
}

// UnmarshalString parses the JSON-encoded string without copying to []byte.
func UnmarshalString(data string, v any) error {
	return stdAPI.UnmarshalFromString(data, v)
}

// Valid reports whether data is a valid JSON encoding.
func Valid(data []byte) bool {
	return stdAPI.Valid(data)
}

// NewEncoder returns a new standard-compatible JSON Encoder that writes to w.
func NewEncoder(w io.Writer) Encoder {
	return stdAPI.NewEncoder(w)
}

// NewDecoder returns a new standard-compatible JSON Decoder that reads from r.
func NewDecoder(r io.Reader) Decoder {
	return stdAPI.NewDecoder(r)
}

// MarshalFast encodes v using sonic.ConfigFastest (no HTML escaping, unsorted map keys).
func MarshalFast(v any) ([]byte, error) {
	return fastAPI.Marshal(v)
}

// UnmarshalFast decodes data using sonic.ConfigFastest for trusted internal hot paths.
func UnmarshalFast(data []byte, v any) error {
	return fastAPI.Unmarshal(data, v)
}
