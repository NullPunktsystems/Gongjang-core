package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unsafe"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

// ErrInvalidFormat is returned when a Format definition is malformed.
var ErrInvalidFormat = errors.New("vault: invalid format definition")

// Format parameterizes the vault wire format so applications can keep their
// own magic bytes and HKDF domain separation (e.g. Aperture's "APTVLT01")
// while sharing one audited implementation. The layout is identical for all
// formats: a 64-byte AAD header followed by an AES-256-GCM sealed,
// power-of-two bucket-padded payload.
type Format struct {
	// Magic is the 8-byte file signature.
	Magic string
	// HKDFInfo binds derived keys to this application.
	HKDFInfo string
	// MinIterations is the PBKDF2 floor enforced on seal and open. Zero
	// means MinIterations (600,000) on seal and any non-zero count on open,
	// which matches the historical SealBytes/OpenBytes behavior.
	MinIterations uint32
	// Iterations is the work factor used by Seal and the *JSON/*File helpers.
	// Zero selects DefaultIterations.
	Iterations uint32
	// MinArgon2MemoryKiB is the minimum Argon2id memory floor enforced on v2 seal/open.
	// Zero selects pqc.MinArgon2MemoryKiB on seal and 1 KiB on open.
	MinArgon2MemoryKiB uint32
	// Argon2Params configures Argon2id work factors for v2-pq-hybrid SealV2/MigrateToV2.
	// Zero selects pqc.DefaultArgon2idParams().
	Argon2Params pqc.Argon2idParams
}

// DefaultFormat is the Gongjang Core vault format used by SealBytes/OpenBytes.
var DefaultFormat = Format{Magic: Magic, HKDFInfo: hkdfInfo}

// NewFormat returns a validated Format.
func NewFormat(magic, hkdfInfo string, minIterations uint32) (Format, error) {
	f := Format{Magic: magic, HKDFInfo: hkdfInfo, MinIterations: minIterations}
	return f, f.validate()
}

func (f Format) validate() error {
	switch {
	case len(f.Magic) != 8:
		return fmt.Errorf("%w: magic must be exactly 8 bytes, got %d", ErrInvalidFormat, len(f.Magic))
	case f.HKDFInfo == "":
		return fmt.Errorf("%w: empty HKDF info", ErrInvalidFormat)
	case f.MinIterations > MaxIterations:
		return fmt.Errorf("%w: min iterations %d above %d", ErrInvalidFormat, f.MinIterations, MaxIterations)
	}
	return nil
}

func (f Format) sealMin() uint32 {
	if f.MinIterations == 0 {
		return MinIterations
	}
	return f.MinIterations
}

func (f Format) openMin() uint32 {
	if f.MinIterations == 0 {
		return 1
	}
	return f.MinIterations
}

// Header is the unencrypted but AAD-authenticated metadata prefix of a vault blob.
type Header struct {
	Version         uint16
	KDFID           uint16
	Iterations      uint32
	Argon2Time      uint32
	Argon2MemoryKiB uint32
	Argon2Threads   uint8
	BucketSize      uint32
	Salt            [SaltSize]byte
	Nonce           [NonceSize]byte
}

// ValidatePassword rejects empty and whitespace-only passwords.
func ValidatePassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return ErrEmptyPassword
	}
	return nil
}

// IsEncrypted reports whether data begins with f's magic bytes.
func (f Format) IsEncrypted(data []byte) bool {
	if len(f.Magic) == 0 || len(data) < len(f.Magic) {
		return false
	}
	return subtle.ConstantTimeCompare(data[:len(f.Magic)], []byte(f.Magic)) == 1
}

// IsEncryptedFile reports whether path is a regular file starting with f's
// magic. Directories and short files report false with a nil error.
func (f Format) IsEncryptedFile(path string) (bool, error) {
	if len(f.Magic) == 0 {
		return false, nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	hdr := make([]byte, len(f.Magic))
	if _, err := io.ReadFull(file, hdr); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return f.IsEncrypted(hdr), nil
}

// ParseHeader validates and decodes the v1 (64-byte) or v2-pq-hybrid (76-byte) header
// without decrypting, e.g. for server-side opaque validation. Every failure returns ErrAuthFailed.
func (f Format) ParseHeader(blob []byte) (Header, error) {
	if f.validate() != nil || len(blob) < HeaderSize+GCMTagSize || len(blob) > MaxFileSize || !f.IsEncrypted(blob) {
		return Header{}, ErrAuthFailed
	}
	ver := binary.BigEndian.Uint16(blob[8:10])
	kdfID := binary.BigEndian.Uint16(blob[10:12])
	if ver == VersionV2 && kdfID == KDFArgon2idHKDFSHA3 {
		return f.parseHeaderV2(blob)
	}
	h := Header{
		Version:    ver,
		KDFID:      kdfID,
		Iterations: binary.BigEndian.Uint32(blob[12:16]),
		BucketSize: binary.BigEndian.Uint32(blob[16:20]),
	}
	if h.Version != Version || h.KDFID != KDFPBKDF2SHA512HKDF {
		return Header{}, ErrAuthFailed
	}
	if h.Iterations < f.openMin() || h.Iterations > MaxIterations {
		return Header{}, ErrAuthFailed
	}
	if !validBucket(h.BucketSize) || len(blob) != HeaderSize+int(h.BucketSize)+GCMTagSize {
		return Header{}, ErrAuthFailed
	}
	copy(h.Salt[:], blob[20:52])
	copy(h.Nonce[:], blob[52:64])
	return h, nil
}

// Seal encrypts plaintext with f.Iterations (default DefaultIterations).
func (f Format) Seal(plaintext []byte, password string) ([]byte, error) {
	return f.SealWithIterations(plaintext, password, f.Iterations)
}

// SealWithIterations encrypts plaintext with an explicit PBKDF2 work factor
// (0 selects DefaultIterations).
func (f Format) SealWithIterations(plaintext []byte, password string, iterations uint32) ([]byte, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	if iterations == 0 {
		iterations = DefaultIterations
	}
	if iterations < f.sealMin() || iterations > MaxIterations {
		return nil, fmt.Errorf("vault: iterations %d out of allowed range [%d, %d]", iterations, f.sealMin(), MaxIterations)
	}
	return f.seal(plaintext, password, iterations)
}

// Open authenticates and decrypts a blob sealed with f. Wrong passwords and
// any tampering return the generic ErrAuthFailed.
func (f Format) Open(blob []byte, password string) ([]byte, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	return f.open(blob, password)
}

// SealWithSecret seals using a guarded SecretBuf password without creating a
// heap copy of it.
func (f Format) SealWithSecret(plaintext []byte, secret *SecretBuf) ([]byte, error) {
	var out []byte
	err := withSecretString(secret, func(pw string) error {
		var err error
		out, err = f.Seal(plaintext, pw)
		return err
	})
	return out, err
}

// OpenWithSecret opens using a guarded SecretBuf password.
func (f Format) OpenWithSecret(blob []byte, secret *SecretBuf) ([]byte, error) {
	var out []byte
	err := withSecretString(secret, func(pw string) error {
		var err error
		out, err = f.Open(blob, pw)
		return err
	})
	return out, err
}

// ChangePassword re-encrypts blob under newPassword with a fresh salt and
// nonce, keeping the blob's work factor (raised to f's floor if needed).
func (f Format) ChangePassword(blob []byte, oldPassword, newPassword string) ([]byte, error) {
	h, err := f.ParseHeader(blob)
	if err != nil {
		return nil, err
	}
	return f.Rekey(blob, oldPassword, newPassword, max(h.Iterations, f.sealMin()))
}

// Rekey re-encrypts blob under newPassword with the given work factor
// (0 selects DefaultIterations). oldPassword and newPassword may be equal,
// which rotates salt, nonce, and padding only.
func (f Format) Rekey(blob []byte, oldPassword, newPassword string, iterations uint32) ([]byte, error) {
	if err := ValidatePassword(newPassword); err != nil {
		return nil, err
	}
	plain, err := f.Open(blob, oldPassword)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return f.SealWithIterations(plain, newPassword, iterations)
}

// SealFile seals plaintext and atomically writes it to path with 0600 permissions.
func (f Format) SealFile(path string, plaintext []byte, password string) error {
	blob, err := f.Seal(plaintext, password)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, blob, 0o600)
}

// OpenFile reads path (bounded by MaxFileSize) and decrypts it.
func (f Format) OpenFile(path, password string) ([]byte, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	blob, err := ReadFileBounded(path, MaxFileSize)
	if err != nil {
		return nil, err
	}
	return f.open(blob, password)
}

// SealFileWithSecret is SealFile with a guarded SecretBuf password.
func (f Format) SealFileWithSecret(path string, plaintext []byte, secret *SecretBuf) error {
	blob, err := f.SealWithSecret(plaintext, secret)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, blob, 0o600)
}

// OpenFileWithSecret is OpenFile with a guarded SecretBuf password.
func (f Format) OpenFileWithSecret(path string, secret *SecretBuf) ([]byte, error) {
	if secret == nil || secret.Destroyed() || secret.Len() == 0 {
		return nil, ErrEmptyPassword
	}
	blob, err := ReadFileBounded(path, MaxFileSize)
	if err != nil {
		return nil, err
	}
	return f.OpenWithSecret(blob, secret)
}

// ChangeFilePassword atomically re-encrypts the vault file at path.
func (f Format) ChangeFilePassword(path, oldPassword, newPassword string) error {
	blob, err := ReadFileBounded(path, MaxFileSize)
	if err != nil {
		return err
	}
	out, err := f.ChangePassword(blob, oldPassword, newPassword)
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, out, 0o600)
}

// ReadPlainFile reads an unencrypted file bounded by maxBytes, returning
// ErrLocked if it is a vault of format f.
func (f Format) ReadPlainFile(path string, maxBytes int) ([]byte, error) {
	data, err := ReadFileBounded(path, maxBytes)
	if err != nil {
		return nil, err
	}
	if f.IsEncrypted(data) {
		return nil, ErrLocked
	}
	return data, nil
}

// ParseHeader parses a DefaultFormat header.
func ParseHeader(blob []byte) (Header, error) { return DefaultFormat.ParseHeader(blob) }

// IsEncryptedFile reports whether path is a DefaultFormat vault file.
func IsEncryptedFile(path string) (bool, error) { return DefaultFormat.IsEncryptedFile(path) }

// ChangePassword re-encrypts a DefaultFormat blob under newPassword.
func ChangePassword(blob []byte, oldPassword, newPassword string) ([]byte, error) {
	return DefaultFormat.ChangePassword(blob, oldPassword, newPassword)
}

// Rekey re-encrypts a DefaultFormat blob under newPassword and work factor.
func Rekey(blob []byte, oldPassword, newPassword string, iterations uint32) ([]byte, error) {
	return DefaultFormat.Rekey(blob, oldPassword, newPassword, iterations)
}

// SealWithSecret seals with DefaultFormat using a guarded SecretBuf password.
func SealWithSecret(plaintext []byte, secret *SecretBuf) ([]byte, error) {
	return DefaultFormat.SealWithSecret(plaintext, secret)
}

// OpenWithSecret opens a DefaultFormat blob using a guarded SecretBuf password.
func OpenWithSecret(blob []byte, secret *SecretBuf) ([]byte, error) {
	return DefaultFormat.OpenWithSecret(blob, secret)
}

// ChangeFilePassword atomically re-encrypts a DefaultFormat vault file.
func ChangeFilePassword(path, oldPassword, newPassword string) error {
	return DefaultFormat.ChangeFilePassword(path, oldPassword, newPassword)
}

func withSecretString(secret *SecretBuf, fn func(pw string) error) error {
	if secret == nil {
		return ErrEmptyPassword
	}
	return secret.WithBytes(func(pw []byte) error {
		if len(pw) == 0 {
			return ErrEmptyPassword
		}
		return fn(unsafe.String(&pw[0], len(pw)))
	})
}

func validBucket(sz uint32) bool {
	return sz >= MinBucketSize && sz <= MaxBucketSize && sz&(sz-1) == 0
}

func bucketFor(payloadLen int) (uint32, error) {
	need := uint64(payloadLen) + 4
	if need > uint64(MaxBucketSize) {
		return 0, ErrPayloadTooLarge
	}
	bucket := MinBucketSize
	for uint64(bucket) < need {
		bucket <<= 1
	}
	return bucket, nil
}

// seal performs the encryption without work-factor policy checks.
func (f Format) seal(plaintext []byte, password string, iterations uint32) ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	if password == "" {
		return nil, ErrEmptyPassword
	}
	if iterations == 0 || iterations > MaxIterations {
		return nil, fmt.Errorf("vault: iterations %d out of range", iterations)
	}
	bucket, err := bucketFor(len(plaintext))
	if err != nil {
		return nil, err
	}

	header := make([]byte, HeaderSize)
	copy(header[0:8], f.Magic)
	binary.BigEndian.PutUint16(header[8:10], Version)
	binary.BigEndian.PutUint16(header[10:12], KDFPBKDF2SHA512HKDF)
	binary.BigEndian.PutUint32(header[12:16], iterations)
	binary.BigEndian.PutUint32(header[16:20], bucket)
	salt, nonce := header[20:52], header[52:64]
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("vault: salt rng: %w", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("vault: nonce rng: %w", err)
	}

	gcm, err := f.aead(password, salt, iterations)
	if err != nil {
		return nil, err
	}

	padded := make([]byte, bucket)
	defer clear(padded)
	binary.BigEndian.PutUint32(padded[0:4], uint32(len(plaintext)))
	copy(padded[4:], plaintext)
	if start := 4 + len(plaintext); start < len(padded) {
		if _, err := rand.Read(padded[start:]); err != nil {
			return nil, fmt.Errorf("vault: padding rng: %w", err)
		}
	}

	out := make([]byte, HeaderSize, HeaderSize+int(bucket)+GCMTagSize)
	copy(out, header)
	return gcm.Seal(out, nonce, padded, header), nil
}

// open performs decryption; callers validate the password beforehand.
func (f Format) open(blob []byte, password string) ([]byte, error) {
	h, err := f.ParseHeader(blob)
	if err != nil {
		return nil, ErrAuthFailed
	}
	if h.Version == VersionV2 {
		return f.openV2(blob, h, password)
	}
	gcm, err := f.aead(password, h.Salt[:], h.Iterations)
	if err != nil {
		return nil, ErrAuthFailed
	}
	padded, err := gcm.Open(nil, h.Nonce[:], blob[HeaderSize:], blob[:HeaderSize])
	if err != nil {
		return nil, ErrAuthFailed
	}
	defer clear(padded)
	if len(padded) != int(h.BucketSize) {
		return nil, ErrAuthFailed
	}
	n := binary.BigEndian.Uint32(padded[0:4])
	if uint64(n) > uint64(len(padded)-4) {
		return nil, ErrAuthFailed
	}
	out := make([]byte, n)
	copy(out, padded[4:4+n])
	return out, nil
}

func (f Format) aead(password string, salt []byte, iterations uint32) (cipher.AEAD, error) {
	key, err := deriveKeyInfo(password, salt, iterations, f.HKDFInfo)
	if err != nil {
		return nil, fmt.Errorf("vault: derive key: %w", err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: aes cipher: %w", err)
	}
	return cipher.NewGCM(block)
}
