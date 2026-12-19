//go:build !((amd64 || arm64) && (linux || darwin || windows))

package fastjson

import (
	"encoding/json"
	"io"
)

// BackendName identifies the active JSON implementation.
const BackendName = "stdlib"

// Marshal returns the encoding/json encoding of v.
func Marshal(v any) ([]byte, error) {
	return json.Marshal(v)
}

// MarshalIndent is like Marshal but applies Indent to format the output.
func MarshalIndent(v any, prefix, indent string) ([]byte, error) {
	return json.MarshalIndent(v, prefix, indent)
}

// Unmarshal parses the JSON-encoded data and stores the result in v.
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v)
}

// UnmarshalString parses the JSON-encoded string and stores the result in v.
func UnmarshalString(data string, v any) error {
	return json.Unmarshal([]byte(data), v)
}

// Valid reports whether data is a valid JSON encoding.
func Valid(data []byte) bool {
	return json.Valid(data)
}

// NewEncoder returns a new JSON Encoder that writes to w.
func NewEncoder(w io.Writer) Encoder {
	return json.NewEncoder(w)
}

// NewDecoder returns a new JSON Decoder that reads from r.
func NewDecoder(r io.Reader) Decoder {
	return json.NewDecoder(r)
}

// MarshalFast encodes v (delegates to encoding/json on fallback targets).
func MarshalFast(v any) ([]byte, error) {
	return json.Marshal(v)
}

// UnmarshalFast decodes data (delegates to encoding/json on fallback targets).
func UnmarshalFast(data []byte, v any) error {
	return json.Unmarshal(data, v)
}
