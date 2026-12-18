package pqc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha3"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
)

const (
	// VaultV2Magic identifies a standalone v2-pq-hybrid Argon2id passphrase vault blob.
	VaultV2Magic = "NPPQVLT2"

	// VaultV2Version is the binary version for Argon2id passphrase vaults.
	VaultV2Version uint16 = 2

	// KDFArgon2idHKDFSHA3 identifies Argon2id -> HKDF-SHA3-256 key derivation.
	KDFArgon2idHKDFSHA3 uint16 = 2

	// VaultV2HeaderSize is magic(8)+ver(2)+kdf(2)+time(4)+memKiB(4)+threads(1)+reserved(3)+salt(32)+nonce(12) = 68 bytes.
	VaultV2HeaderSize = 68

	// DefaultArgon2Time is the OWASP/RFC 9106 recommended time cost for interactive vaults.
	DefaultArgon2Time uint32 = 3
	// DefaultArgon2MemoryKiB is 64 MiB (65,536 KiB) per Argon2id derivation.
	DefaultArgon2MemoryKiB uint32 = 64 * 1024
	// DefaultArgon2Threads is the default parallelism lane count.
	DefaultArgon2Threads uint8 = 4

	// MinArgon2Time is the minimum allowed Argon2id time cost.
	MinArgon2Time uint32 = 1
	// MaxArgon2Time caps Argon2id time cost to prevent DoS on untrusted headers.
	MaxArgon2Time uint32 = 32
	// MinArgon2MemoryKiB is the minimum allowed Argon2id memory floor (8 MiB)
	// for production vaults; tests may configure a smaller floor explicitly.
	MinArgon2MemoryKiB uint32 = 8 * 1024
	// MaxArgon2MemoryKiB caps Argon2id memory to 1 GiB to prevent OOM DoS.
	MaxArgon2MemoryKiB uint32 = 1024 * 1024
	// MinArgon2Threads is the minimum parallelism lane count.
	MinArgon2Threads uint8 = 1
	// MaxArgon2Threads caps parallelism lane count.
	MaxArgon2Threads uint8 = 32

	vaultV2HKDFPrefix = "nullpunkt-pqc-v2-pq-hybrid-vault|"
)

var (
	// ErrInvalidArgon2Params is returned when Argon2id parameters fall outside safe bounds.
	ErrInvalidArgon2Params = errors.New("pqc: invalid Argon2id parameters")
	// ErrInvalidVault is returned when a passphrase vault header or payload is malformed.
	ErrInvalidVault = errors.New("pqc: invalid passphrase vault")
	// ErrVaultAuthFailed is returned when passphrase vault decryption or authentication fails.
	ErrVaultAuthFailed = errors.New("pqc: vault authentication failed")
)

// Argon2idParams holds explicit Argon2id work factors stored in v2-pq-hybrid vault headers.
type Argon2idParams struct {
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// VaultV2Header holds the AAD-authenticated header of a standalone v2-pq-hybrid passphrase vault.
type VaultV2Header struct {
	Version uint16
	KDFID   uint16
	Params  Argon2idParams
	Salt    [EnvelopeSaltSize]byte
	Nonce   [EnvelopeNonceSize]byte
}

// DefaultArgon2idParams returns the default production Argon2id work factors.
func DefaultArgon2idParams() Argon2idParams {
	return Argon2idParams{
		Time:      DefaultArgon2Time,
		MemoryKiB: DefaultArgon2MemoryKiB,
		Threads:   DefaultArgon2Threads,
	}
}

// Validate checks Argon2id parameters against [minMemKiB, MaxArgon2MemoryKiB] and safe bounds.
// Passing minMemKiB == 0 uses MinArgon2MemoryKiB.
func (p Argon2idParams) Validate(minMemKiB uint32) error {
	if minMemKiB == 0 {
		minMemKiB = MinArgon2MemoryKiB
	}
	if p.Time < MinArgon2Time || p.Time > MaxArgon2Time {
		return fmt.Errorf("%w: time %d outside [%d, %d]", ErrInvalidArgon2Params, p.Time, MinArgon2Time, MaxArgon2Time)
	}
	if p.MemoryKiB < minMemKiB || p.MemoryKiB > MaxArgon2MemoryKiB {
		return fmt.Errorf("%w: memory %d KiB outside [%d, %d]", ErrInvalidArgon2Params, p.MemoryKiB, minMemKiB, MaxArgon2MemoryKiB)
	}
	if p.Threads < MinArgon2Threads || p.Threads > MaxArgon2Threads {
		return fmt.Errorf("%w: threads %d outside [%d, %d]", ErrInvalidArgon2Params, p.Threads, MinArgon2Threads, MaxArgon2Threads)
	}
	return nil
}

// DeriveArgon2idKey derives a 32-byte AES-256 key from password and salt using
// Argon2id followed by domain-separated HKDF-SHA3-256, zeroizing intermediate buffers.
func DeriveArgon2idKey(password string, salt []byte, params Argon2idParams, domain string) ([]byte, error) {
	if password == "" {
		return nil, errors.New("pqc: empty password")
	}
	if len(salt) < 16 {
		return nil, errors.New("pqc: salt must be at least 16 bytes")
	}
	if domain == "" {
		return nil, errors.New("pqc: domain must not be empty")
	}
	if err := params.Validate(1); err != nil {
		return nil, err
	}
	pwBuf := []byte(password)
	defer clear(pwBuf)

	raw := argon2.IDKey(pwBuf, salt, params.Time, params.MemoryKiB, params.Threads, 32)
	defer clear(raw)

	return hkdf.Key(sha3.New256, raw, salt, domain, 32)
}

// SealPassphraseVault encrypts plaintext with Argon2id + HKDF-SHA3-256 + AES-256-GCM
// storing explicit Argon2id parameters in the AAD-authenticated 68-byte header.
func SealPassphraseVault(plaintext []byte, password string, params Argon2idParams, domain string) ([]byte, error) {
	if password == "" {
		return nil, errors.New("pqc: empty password")
	}
	if params == (Argon2idParams{}) {
		params = DefaultArgon2idParams()
	}
	if err := params.Validate(1); err != nil {
		return nil, err
	}
	if len(plaintext) > MaxEnvelopeSize-VaultV2HeaderSize-GCMTagSize {
		return nil, fmt.Errorf("%w: plaintext exceeds maximum vault size", ErrInvalidVault)
	}

	header := make([]byte, VaultV2HeaderSize)
	copy(header[0:8], VaultV2Magic)
	binary.BigEndian.PutUint16(header[8:10], VaultV2Version)
	binary.BigEndian.PutUint16(header[10:12], KDFArgon2idHKDFSHA3)
	binary.BigEndian.PutUint32(header[12:16], params.Time)
	binary.BigEndian.PutUint32(header[16:20], params.MemoryKiB)
	header[20] = params.Threads
	// header[21:24] reserved zero bytes
	salt := header[24:56]
	nonce := header[56:68]
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("pqc: vault salt rng: %w", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("pqc: vault nonce rng: %w", err)
	}

	key, err := DeriveArgon2idKey(password, salt, params, vaultV2HKDFPrefix+domain)
	if err != nil {
		return nil, err
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("pqc: aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("pqc: aes-gcm: %w", err)
	}
	out := make([]byte, VaultV2HeaderSize, VaultV2HeaderSize+len(plaintext)+GCMTagSize)
	copy(out, header)
	return gcm.Seal(out, nonce, plaintext, header), nil
}

// DecodeVaultHeader parses and validates the 68-byte v2-pq-hybrid passphrase vault header.
func DecodeVaultHeader(blob []byte, minMemKiB uint32) (VaultV2Header, error) {
	if len(blob) < VaultV2HeaderSize+GCMTagSize || len(blob) > MaxEnvelopeSize {
		return VaultV2Header{}, ErrInvalidVault
	}
	if subtle.ConstantTimeCompare(blob[0:8], []byte(VaultV2Magic)) != 1 {
		return VaultV2Header{}, ErrInvalidVault
	}
	var h VaultV2Header
	h.Version = binary.BigEndian.Uint16(blob[8:10])
	h.KDFID = binary.BigEndian.Uint16(blob[10:12])
	h.Params = Argon2idParams{
		Time:      binary.BigEndian.Uint32(blob[12:16]),
		MemoryKiB: binary.BigEndian.Uint32(blob[16:20]),
		Threads:   blob[20],
	}
	if h.Version != VaultV2Version || h.KDFID != KDFArgon2idHKDFSHA3 {
		return VaultV2Header{}, ErrInvalidVault
	}
	if blob[21] != 0 || blob[22] != 0 || blob[23] != 0 {
		return VaultV2Header{}, ErrInvalidVault
	}
	if err := h.Params.Validate(minMemKiB); err != nil {
		return VaultV2Header{}, ErrInvalidVault
	}
	copy(h.Salt[:], blob[24:56])
	copy(h.Nonce[:], blob[56:68])
	return h, nil
}

// OpenPassphraseVault authenticates and decrypts a standalone v2-pq-hybrid passphrase vault.
func OpenPassphraseVault(blob []byte, password, domain string, minMemKiB uint32) ([]byte, VaultV2Header, error) {
	if password == "" {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	h, err := DecodeVaultHeader(blob, minMemKiB)
	if err != nil {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	key, err := DeriveArgon2idKey(password, h.Salt[:], h.Params, vaultV2HKDFPrefix+domain)
	if err != nil {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	pt, err := gcm.Open(nil, h.Nonce[:], blob[VaultV2HeaderSize:], blob[:VaultV2HeaderSize])
	if err != nil {
		return nil, VaultV2Header{}, ErrVaultAuthFailed
	}
	return pt, h, nil
}

// ConstantTimeEqual reports whether a and b have equal length and contents in constant time.
func ConstantTimeEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare(a, b) == 1
}

// Zeroize overwrites all bytes of b with zero.
func Zeroize(b []byte) {
	clear(b)
}
