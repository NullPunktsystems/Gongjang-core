// Package vault implements zero-knowledge authenticated encryption for project
// bundles and files (AES-256-GCM, 600,000-iteration PBKDF2-HMAC-SHA512,
// HKDF-SHA512, power-of-two CSPRNG bucket padding) plus Linux off-heap mlock RAM guards.
package vault

import (
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/sha512"
	"errors"
	"fmt"
)

const (
	// Magic identifies a Gongjang Core v1 zero-knowledge encrypted vault blob.
	Magic = "GJVLT01\x00"

	Version uint16 = 1
	// VersionV2 identifies a v2-pq-hybrid Argon2id + HKDF-SHA3-256 vault blob.
	VersionV2 uint16 = 2

	DefaultIterations uint32 = 600_000
	MinIterations     uint32 = 600_000
	MaxIterations     uint32 = 10_000_000

	HeaderSize   = 64 // magic(8) + version(2) + kdf(2) + iter(4) + bucket(4) + salt(32) + nonce(12)
	HeaderV2Size = 76 // magic(8) + version(2) + kdf(2) + time(4) + memKiB(4) + threads(1) + reserved(3) + bucket(4) + salt(32) + nonce(12)
	SaltSize     = 32
	NonceSize    = 12
	GCMTagSize   = 16

	MinBucketSize uint32 = 64 * 1024
	MaxBucketSize uint32 = 64 * 1024 * 1024

	// KDFPBKDF2SHA512HKDF identifies PBKDF2-HMAC-SHA512 -> HKDF-SHA512 key derivation (v1).
	KDFPBKDF2SHA512HKDF uint16 = 1
	// KDFArgon2idHKDFSHA3 identifies Argon2id -> HKDF-SHA3-256 key derivation (v2-pq-hybrid).
	KDFArgon2idHKDFSHA3 uint16 = 2

	// MaxFileSize is the largest well-formed vault blob (v2 header + max bucket + tag).
	MaxFileSize = HeaderV2Size + int(MaxBucketSize) + GCMTagSize

	hkdfInfo = "gongjang-core-vault-v1-aead"
)

var (
	ErrLocked          = errors.New("vault: file is encrypted and requires a password")
	ErrAuthFailed      = errors.New("vault: authentication failed")
	ErrEmptyPassword   = errors.New("vault: password must not be empty")
	ErrPayloadTooLarge = errors.New("vault: payload exceeds maximum bucket size")
)

// IsEncrypted reports whether data begins with the Gongjang Core vault magic header.
func IsEncrypted(data []byte) bool {
	return DefaultFormat.IsEncrypted(data)
}

// SealBytes encrypts plaintext into a fixed power-of-two padded AEAD vault blob.
// No pre-encryption compression is applied to eliminate CRIME/BREACH length side channels.
func SealBytes(plaintext []byte, password string, iterations uint32) ([]byte, error) {
	if password == "" {
		return nil, ErrEmptyPassword
	}
	if iterations == 0 {
		iterations = DefaultIterations
	}
	if iterations < MinIterations || iterations > MaxIterations {
		return nil, fmt.Errorf("vault: iterations %d out of allowed range [%d, %d]", iterations, MinIterations, MaxIterations)
	}
	return sealBytesInternal(plaintext, password, iterations)
}

func sealBytesInternal(plaintext []byte, password string, iterations uint32) ([]byte, error) {
	return DefaultFormat.seal(plaintext, password, iterations)
}

// OpenBytes authenticates and decrypts a vault blob sealed by SealBytes.
func OpenBytes(blob []byte, password string) ([]byte, error) {
	if password == "" {
		return nil, ErrEmptyPassword
	}
	return DefaultFormat.open(blob, password)
}

// SealFile atomically writes an encrypted vault file with 0600 permissions.
func SealFile(path string, plaintext []byte, password string) error {
	blob, err := SealBytes(plaintext, password, DefaultIterations)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, blob, 0o600)
}

// OpenFile reads (bounded by MaxFileSize) and decrypts a vault file created by SealFile.
func OpenFile(path, password string) ([]byte, error) {
	blob, err := ReadFileBounded(path, MaxFileSize)
	if err != nil {
		return nil, err
	}
	return OpenBytes(blob, password)
}

func deriveKey(password string, salt []byte, iterations uint32) ([]byte, error) {
	return deriveKeyInfo(password, salt, iterations, hkdfInfo)
}

// deriveKeyInfo runs PBKDF2-HMAC-SHA512 then HKDF-SHA512 bound to info.
func deriveKeyInfo(password string, salt []byte, iterations uint32, info string) ([]byte, error) {
	master, err := pbkdf2.Key(sha512.New, password, salt, int(iterations), 32)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(master)
	return hkdf.Key(sha512.New, master, salt, info, 32)
}

func zeroBytes(b []byte) {
	clear(b)
}
