package vault

import (
	"errors"
	"fmt"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
)

// ErrSchemaMismatch is returned when a bundle declares an unexpected schema.
var ErrSchemaMismatch = errors.New("vault: unsupported bundle schema")

// Validator is implemented by bundle types that normalize or validate
// themselves after decoding (e.g. recomputing a content revision).
type Validator interface {
	Validate() error
}

// Envelope is a generic, schema-tagged project bundle: one JSON document that
// carries an application payload plus save metadata, sealed as a single vault.
type Envelope[T any] struct {
	Schema   string            `json:"schema"`
	SavedAt  time.Time         `json:"saved_at,omitempty"`
	Settings map[string]string `json:"settings,omitempty"`
	Payload  T                 `json:"payload"`
}

// NewEnvelope wraps payload with schema and the current UTC time.
func NewEnvelope[T any](schema string, payload T) Envelope[T] {
	return Envelope[T]{Schema: schema, SavedAt: time.Now().UTC(), Payload: payload}
}

// CheckSchema accepts an empty (legacy) schema or one equal to want.
func (e Envelope[T]) CheckSchema(want string) error {
	if e.Schema != "" && e.Schema != want {
		return fmt.Errorf("%w: got %q, want %q", ErrSchemaMismatch, e.Schema, want)
	}
	return nil
}

// UnmarshalBundle decodes raw into a new T and runs Validate when *T
// implements Validator.
func UnmarshalBundle[T any](raw []byte) (*T, error) {
	var out T
	if err := fastjson.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("vault: parse bundle: %w", err)
	}
	if v, ok := any(&out).(Validator); ok {
		if err := v.Validate(); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// SealJSON marshals v and seals it as a single vault blob.
func (f Format) SealJSON(v any, password string) ([]byte, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("vault: marshal bundle: %w", err)
	}
	defer clear(raw)
	return f.Seal(raw, password)
}

// SealJSONWithSecret is SealJSON with a guarded SecretBuf password.
func (f Format) SealJSONWithSecret(v any, secret *SecretBuf) ([]byte, error) {
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("vault: marshal bundle: %w", err)
	}
	defer clear(raw)
	return f.SealWithSecret(raw, secret)
}

// SaveJSON seals v and atomically writes it to path (0600).
func (f Format) SaveJSON(path string, v any, password string) error {
	blob, err := f.SealJSON(v, password)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, blob, 0o600)
}

// SaveJSONWithSecret seals v with a SecretBuf password and writes it to path (0600).
func (f Format) SaveJSONWithSecret(path string, v any, secret *SecretBuf) error {
	blob, err := f.SealJSONWithSecret(v, secret)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, blob, 0o600)
}

// OpenJSON decrypts blob and decodes it into a new T.
func OpenJSON[T any](f Format, blob []byte, password string) (*T, error) {
	plain, err := f.Open(blob, password)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return UnmarshalBundle[T](plain)
}

// OpenJSONWithSecret is OpenJSON with a guarded SecretBuf password.
func OpenJSONWithSecret[T any](f Format, blob []byte, secret *SecretBuf) (*T, error) {
	plain, err := f.OpenWithSecret(blob, secret)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return UnmarshalBundle[T](plain)
}

// LoadJSON reads an encrypted bundle file (bounded by MaxFileSize) and decodes it.
func LoadJSON[T any](f Format, path, password string) (*T, error) {
	plain, err := f.OpenFile(path, password)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return UnmarshalBundle[T](plain)
}

// LoadJSONWithSecret is LoadJSON with a guarded SecretBuf password.
func LoadJSONWithSecret[T any](f Format, path string, secret *SecretBuf) (*T, error) {
	plain, err := f.OpenFileWithSecret(path, secret)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return UnmarshalBundle[T](plain)
}

// SavePlainJSON writes v as an unencrypted, newline-terminated JSON file (0644).
func SavePlainJSON(path string, v any) error {
	raw, err := fastjson.Marshal(v)
	if err != nil {
		return fmt.Errorf("vault: marshal bundle: %w", err)
	}
	return WriteFileAtomic(path, append(raw, '\n'), 0o644)
}

// LoadPlainJSON reads an unencrypted bundle file, returning ErrLocked when
// the file is actually a vault of format f.
func LoadPlainJSON[T any](f Format, path string) (*T, error) {
	raw, err := f.ReadPlainFile(path, MaxFileSize)
	if err != nil {
		return nil, err
	}
	return UnmarshalBundle[T](raw)
}

// OpenEnvelope decrypts an Envelope and checks its schema.
func OpenEnvelope[T any](f Format, blob []byte, password, schema string) (*Envelope[T], error) {
	env, err := OpenJSON[Envelope[T]](f, blob, password)
	if err != nil {
		return nil, err
	}
	if err := env.CheckSchema(schema); err != nil {
		return nil, err
	}
	return env, nil
}
