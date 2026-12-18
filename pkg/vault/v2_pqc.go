package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func (f Format) argon2SealMin() uint32 {
	if f.MinArgon2MemoryKiB == 0 {
		return pqc.MinArgon2MemoryKiB
	}
	return f.MinArgon2MemoryKiB
}

func (f Format) argon2OpenMin() uint32 {
	if f.MinArgon2MemoryKiB == 0 {
		return pqc.MinArgon2MemoryKiB
	}
	return f.MinArgon2MemoryKiB
}

func (f Format) parseHeaderV2(blob []byte) (Header, error) {
	if len(blob) < HeaderV2Size+GCMTagSize {
		return Header{}, ErrAuthFailed
	}
	if blob[21] != 0 || blob[22] != 0 || blob[23] != 0 {
		return Header{}, ErrAuthFailed
	}
	h := Header{
		Version:         VersionV2,
		KDFID:           KDFArgon2idHKDFSHA3,
		Argon2Time:      binary.BigEndian.Uint32(blob[12:16]),
		Argon2MemoryKiB: binary.BigEndian.Uint32(blob[16:20]),
		Argon2Threads:   blob[20],
		BucketSize:      binary.BigEndian.Uint32(blob[24:28]),
	}
	params := pqc.Argon2idParams{
		Time:      h.Argon2Time,
		MemoryKiB: h.Argon2MemoryKiB,
		Threads:   h.Argon2Threads,
	}
	if err := params.Validate(f.argon2OpenMin()); err != nil {
		return Header{}, ErrAuthFailed
	}
	if !validBucket(h.BucketSize) || len(blob) != HeaderV2Size+int(h.BucketSize)+GCMTagSize {
		return Header{}, ErrAuthFailed
	}
	copy(h.Salt[:], blob[28:60])
	copy(h.Nonce[:], blob[60:72])
	// Note: bytes 72..76 are reserved zero bytes authenticated by AAD.
	if blob[72] != 0 || blob[73] != 0 || blob[74] != 0 || blob[75] != 0 {
		return Header{}, ErrAuthFailed
	}
	return h, nil
}

// SealV2 encrypts plaintext into a v2-pq-hybrid Argon2id + HKDF-SHA3-256 + AES-256-GCM
// power-of-two padded vault blob using f.Argon2Params (or pqc.DefaultArgon2idParams).
func (f Format) SealV2(plaintext []byte, password string) ([]byte, error) {
	return f.SealV2WithParams(plaintext, password, f.Argon2Params)
}

// SealV2WithParams encrypts plaintext into a v2-pq-hybrid vault blob with explicit Argon2id params.
func (f Format) SealV2WithParams(plaintext []byte, password string, params pqc.Argon2idParams) ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	if params == (pqc.Argon2idParams{}) {
		params = pqc.DefaultArgon2idParams()
	}
	if err := params.Validate(f.argon2SealMin()); err != nil {
		return nil, fmt.Errorf("vault: %w", err)
	}
	bucket, err := bucketFor(len(plaintext))
	if err != nil {
		return nil, err
	}

	header := make([]byte, HeaderV2Size)
	copy(header[0:8], f.Magic)
	binary.BigEndian.PutUint16(header[8:10], VersionV2)
	binary.BigEndian.PutUint16(header[10:12], KDFArgon2idHKDFSHA3)
	binary.BigEndian.PutUint32(header[12:16], params.Time)
	binary.BigEndian.PutUint32(header[16:20], params.MemoryKiB)
	header[20] = params.Threads
	binary.BigEndian.PutUint32(header[24:28], bucket)
	salt := header[28:60]
	nonce := header[60:72]
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("vault: salt rng: %w", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("vault: nonce rng: %w", err)
	}

	gcm, err := f.aeadV2(password, salt, params)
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

	out := make([]byte, HeaderV2Size, HeaderV2Size+int(bucket)+GCMTagSize)
	copy(out, header)
	return gcm.Seal(out, nonce, padded, header), nil
}

func (f Format) openV2(blob []byte, h Header, password string) ([]byte, error) {
	params := pqc.Argon2idParams{
		Time:      h.Argon2Time,
		MemoryKiB: h.Argon2MemoryKiB,
		Threads:   h.Argon2Threads,
	}
	gcm, err := f.aeadV2(password, h.Salt[:], params)
	if err != nil {
		return nil, ErrAuthFailed
	}
	padded, err := gcm.Open(nil, h.Nonce[:], blob[HeaderV2Size:], blob[:HeaderV2Size])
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

func (f Format) aeadV2(password string, salt []byte, params pqc.Argon2idParams) (cipher.AEAD, error) {
	key, err := pqc.DeriveArgon2idKey(password, salt, params, f.HKDFInfo+":v2-pq-hybrid")
	if err != nil {
		return nil, fmt.Errorf("vault: derive v2 key: %w", err)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("vault: aes cipher: %w", err)
	}
	return cipher.NewGCM(block)
}

// NeedsMigration reports whether blob is a valid legacy v1 PBKDF2 vault that
// should be migrated one-way to v2-pq-hybrid Argon2id.
func (f Format) NeedsMigration(blob []byte) bool {
	h, err := f.ParseHeader(blob)
	return err == nil && h.Version == Version
}

// MigrateToV2 performs a clean one-way migration from a legacy v1 PBKDF2 vault
// to a v2-pq-hybrid Argon2id vault. If blob is already v2, it verifies the
// password and returns a copy unchanged.
func (f Format) MigrateToV2(blob []byte, password string) ([]byte, error) {
	h, err := f.ParseHeader(blob)
	if err != nil {
		return nil, ErrAuthFailed
	}
	plain, err := f.Open(blob, password)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	if h.Version == VersionV2 {
		return append([]byte(nil), blob...), nil
	}
	return f.SealV2(plain, password)
}

// MigrateFileToV2 atomically upgrades a v1 vault file on disk to v2-pq-hybrid
// Argon2id with 0600 permissions. Returns migrated=true if the file was upgraded.
func (f Format) MigrateFileToV2(path, password string) (bool, error) {
	blob, err := ReadFileBounded(path, MaxFileSize)
	if err != nil {
		return false, err
	}
	if !f.NeedsMigration(blob) {
		plain, err := f.Open(blob, password)
		if err != nil {
			return false, err
		}
		clear(plain)
		return false, nil
	}
	migrated, err := f.MigrateToV2(blob, password)
	if err != nil {
		return false, err
	}
	if err := WriteFileAtomic(path, migrated, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// SealBytesV2 seals plaintext with DefaultFormat into a v2-pq-hybrid Argon2id vault.
func SealBytesV2(plaintext []byte, password string) ([]byte, error) {
	return DefaultFormat.SealV2(plaintext, password)
}

// NeedsMigration reports whether a DefaultFormat vault blob is legacy v1.
func NeedsMigration(blob []byte) bool {
	return DefaultFormat.NeedsMigration(blob)
}

// MigrateToV2 migrates a DefaultFormat v1 vault blob to v2-pq-hybrid Argon2id.
func MigrateToV2(blob []byte, password string) ([]byte, error) {
	return DefaultFormat.MigrateToV2(blob, password)
}

// MigrateFileToV2 atomically migrates a DefaultFormat v1 vault file to v2-pq-hybrid.
func MigrateFileToV2(path, password string) (bool, error) {
	return DefaultFormat.MigrateFileToV2(path, password)
}
