// Package vault implements zero-knowledge authenticated encryption for project
// bundles and files (AES-256-GCM, 600,000-iteration PBKDF2-HMAC-SHA512,
// HKDF-SHA512, power-of-two CSPRNG bucket padding) plus Linux off-heap mlock RAM guards.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// Magic identifies a Gongjang Core v1 zero-knowledge encrypted vault blob.
	Magic = "GJVLT01\x00"

	Version uint16 = 1

	DefaultIterations uint32 = 600_000
	MinIterations     uint32 = 600_000
	MaxIterations     uint32 = 10_000_000

	HeaderSize = 64 // magic(8) + version(2) + kdf(2) + iter(4) + bucket(4) + salt(32) + nonce(12)
	SaltSize   = 32
	NonceSize  = 12
	GCMTagSize = 16

	MinBucketSize uint32 = 64 * 1024
	MaxBucketSize uint32 = 64 * 1024 * 1024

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
	if len(data) < len(Magic) {
		return false
	}
	return subtle.ConstantTimeCompare(data[:len(Magic)], []byte(Magic)) == 1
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
	need := uint64(4) + uint64(len(plaintext))
	if need > uint64(MaxBucketSize) {
		return nil, ErrPayloadTooLarge
	}
	bucket := MinBucketSize
	for uint64(bucket) < need {
		bucket <<= 1
	}

	var salt [SaltSize]byte
	var nonce [NonceSize]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, fmt.Errorf("vault: salt rng: %w", err)
	}
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("vault: nonce rng: %w", err)
	}

	header := make([]byte, HeaderSize)
	copy(header[0:8], Magic)
	binary.BigEndian.PutUint16(header[8:10], Version)
	binary.BigEndian.PutUint16(header[10:12], 1)
	binary.BigEndian.PutUint32(header[12:16], iterations)
	binary.BigEndian.PutUint32(header[16:20], bucket)
	copy(header[20:52], salt[:])
	copy(header[52:64], nonce[:])

	key, err := deriveKey(password, salt[:], iterations)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(key)

	padded := make([]byte, bucket)
	binary.BigEndian.PutUint32(padded[0:4], uint32(len(plaintext)))
	copy(padded[4:], plaintext)
	if padLen := int(bucket) - 4 - len(plaintext); padLen > 0 {
		if _, err := rand.Read(padded[4+len(plaintext):]); err != nil {
			zeroBytes(padded)
			return nil, fmt.Errorf("vault: padding rng: %w", err)
		}
	}
	defer zeroBytes(padded)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, HeaderSize, HeaderSize+int(bucket)+GCMTagSize)
	copy(out, header)
	out = gcm.Seal(out, nonce[:], padded, header)
	return out, nil
}

// OpenBytes authenticates and decrypts a vault blob sealed by SealBytes.
func OpenBytes(blob []byte, password string) ([]byte, error) {
	if password == "" {
		return nil, ErrEmptyPassword
	}
	if len(blob) < HeaderSize+GCMTagSize || !IsEncrypted(blob) {
		return nil, ErrAuthFailed
	}
	header := blob[:HeaderSize]
	ver := binary.BigEndian.Uint16(header[8:10])
	kdfID := binary.BigEndian.Uint16(header[10:12])
	iterations := binary.BigEndian.Uint32(header[12:16])
	bucket := binary.BigEndian.Uint32(header[16:20])
	if ver != Version || kdfID != 1 || iterations == 0 || iterations > MaxIterations {
		return nil, ErrAuthFailed
	}
	if bucket < MinBucketSize || bucket > MaxBucketSize || (bucket&(bucket-1)) != 0 {
		return nil, ErrAuthFailed
	}
	if len(blob) != HeaderSize+int(bucket)+GCMTagSize {
		return nil, ErrAuthFailed
	}

	salt := header[20:52]
	nonce := header[52:64]
	key, err := deriveKey(password, salt, iterations)
	if err != nil {
		return nil, ErrAuthFailed
	}
	defer zeroBytes(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrAuthFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrAuthFailed
	}
	padded, err := gcm.Open(nil, nonce, blob[HeaderSize:], header)
	if err != nil {
		return nil, ErrAuthFailed
	}
	defer zeroBytes(padded)
	if len(padded) < 4 {
		return nil, ErrAuthFailed
	}
	ptLen := binary.BigEndian.Uint32(padded[0:4])
	if uint64(ptLen) > uint64(len(padded)-4) {
		return nil, ErrAuthFailed
	}
	out := make([]byte, ptLen)
	copy(out, padded[4:4+ptLen])
	return out, nil
}

// SealFile atomically writes an encrypted vault file with 0600 permissions.
func SealFile(path string, plaintext []byte, password string) error {
	blob, err := SealBytes(plaintext, password, DefaultIterations)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// OpenFile reads and decrypts a vault file created by SealFile.
func OpenFile(path, password string) ([]byte, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(blob, password)
}

func deriveKey(password string, salt []byte, iterations uint32) ([]byte, error) {
	master, err := pbkdf2.Key(sha512.New, password, salt, int(iterations), 32)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(master)
	return hkdf.Key(sha512.New, master, salt, hkdfInfo, 32)
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
