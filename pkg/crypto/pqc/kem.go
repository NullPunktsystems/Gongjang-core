// Package pqc implements pure-Go post-quantum and hybrid cryptographic
// primitives for Gongjang Core:
//   - Hybrid KEM envelopes (v2-pq-hybrid): ML-KEM-768 (FIPS 203) + X25519
//     combined via domain-separated HKDF-SHA3-256 into AES-256-GCM.
//   - Passphrase vault KDF hardening: Argon2id + HKDF-SHA3-256 with explicit
//     header parameters, constant-time checks, and key buffer zeroization.
//   - Dual hybrid signatures: Ed25519 + ML-DSA-65 (FIPS 204, Go stdlib
//     crypto/mldsa), fail-closed requiring both signatures to verify.
//   - PQ TLS 1.3 helpers enforcing TLS 1.3 with X25519MLKEM768 preference.
package pqc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// EnvelopeMagic identifies a v2-pq-hybrid ML-KEM-768 + X25519 envelope.
	EnvelopeMagic = "NPPQEV02"

	// EnvelopeVersion is the binary wire version for v2-pq-hybrid KEM envelopes.
	EnvelopeVersion uint16 = 2

	// AlgCodeHybridKEM identifies ML-KEM-768 + X25519 -> HKDF-SHA3-256 -> AES-256-GCM.
	AlgCodeHybridKEM uint16 = 0x0201

	// AlgIDHybridKEM is the canonical algorithm label for v2-pq-hybrid KEM envelopes.
	AlgIDHybridKEM = "v2-pq-hybrid"

	// MLKEM768EncapKeySize is the byte length of an ML-KEM-768 encapsulation key.
	MLKEM768EncapKeySize = mlkem.EncapsulationKeySize768
	// MLKEM768SeedSize is the byte length of an ML-KEM-768 decapsulation seed.
	MLKEM768SeedSize = mlkem.SeedSize
	// MLKEM768CiphertextSize is the byte length of an ML-KEM-768 ciphertext.
	MLKEM768CiphertextSize = mlkem.CiphertextSize768
	// X25519KeySize is the byte length of an X25519 public or private key.
	X25519KeySize = 32

	// EnvelopeSaltSize is the HKDF salt length in bytes.
	EnvelopeSaltSize = 32
	// EnvelopeNonceSize is the AES-256-GCM nonce length in bytes.
	EnvelopeNonceSize = 12
	// GCMTagSize is the AES-256-GCM authentication tag length in bytes.
	GCMTagSize = 16

	// EnvelopeFixedHeaderSize is the fixed prefix before variable metadata:
	// magic(8) + version(2) + alg(2) + metaLen(2) + salt(32) + nonce(12) + ephX25519(32) + mlkemCT(1088).
	EnvelopeFixedHeaderSize = 8 + 2 + 2 + 2 + EnvelopeSaltSize + EnvelopeNonceSize + X25519KeySize + MLKEM768CiphertextSize

	// MaxMetadataLen caps authenticated envelope metadata to 4 KiB.
	MaxMetadataLen = 4096

	// MaxEnvelopeSize caps well-formed envelope blobs to 64 MiB + header overhead.
	MaxEnvelopeSize = 64<<20 + EnvelopeFixedHeaderSize + MaxMetadataLen + GCMTagSize

	// HybridKEMPublicKeySize is the serialized length of HybridKEMPublicKey (ML-KEM-768 + X25519).
	HybridKEMPublicKeySize = MLKEM768EncapKeySize + X25519KeySize
	// HybridKEMPrivateKeySize is the serialized length of HybridKEMPrivateKey (ML-KEM-768 seed + X25519 priv).
	HybridKEMPrivateKeySize = MLKEM768SeedSize + X25519KeySize

	kemHKDFPrefix = "nullpunkt-pqc-v2-pq-hybrid-kem|"
)

var (
	// ErrInvalidEnvelope is returned when an envelope header or structure is malformed.
	ErrInvalidEnvelope = errors.New("pqc: invalid hybrid KEM envelope")
	// ErrEnvelopeAuthFailed is returned when AEAD authentication or decapsulation fails.
	ErrEnvelopeAuthFailed = errors.New("pqc: envelope authentication failed")
	// ErrInvalidKEMKey is returned when an ML-KEM-768 or X25519 key is malformed or nil.
	ErrInvalidKEMKey = errors.New("pqc: invalid hybrid KEM key")
)

// HybridKEMPublicKey holds an ML-KEM-768 encapsulation key and an X25519 public key.
type HybridKEMPublicKey struct {
	MLKEM  *mlkem.EncapsulationKey768
	X25519 *ecdh.PublicKey
}

// HybridKEMPrivateKey holds an ML-KEM-768 decapsulation key and an X25519 private key.
type HybridKEMPrivateKey struct {
	MLKEM  *mlkem.DecapsulationKey768
	X25519 *ecdh.PrivateKey
}

// EnvelopeHeader holds the authenticated (AAD-bound) header fields of a v2-pq-hybrid envelope.
type EnvelopeHeader struct {
	Version         uint16
	AlgCode         uint16
	AlgID           string
	Salt            [EnvelopeSaltSize]byte
	Nonce           [EnvelopeNonceSize]byte
	EphemeralX25519 [X25519KeySize]byte
	MLKEMCiphertext [MLKEM768CiphertextSize]byte
	Metadata        []byte
}

// GenerateHybridKEMKey generates a fresh ML-KEM-768 + X25519 recipient keypair.
func GenerateHybridKEMKey() (*HybridKEMPrivateKey, error) {
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, fmt.Errorf("pqc: generate ml-kem-768 key: %w", err)
	}
	xk, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("pqc: generate x25519 key: %w", err)
	}
	return &HybridKEMPrivateKey{MLKEM: dk, X25519: xk}, nil
}

// PublicKey derives the public encapsulation key pair.
func (k *HybridKEMPrivateKey) PublicKey() (*HybridKEMPublicKey, error) {
	if k == nil || k.MLKEM == nil || k.X25519 == nil {
		return nil, ErrInvalidKEMKey
	}
	return &HybridKEMPublicKey{
		MLKEM:  k.MLKEM.EncapsulationKey(),
		X25519: k.X25519.PublicKey(),
	}, nil
}

// MarshalBinary encodes the public key as mlkem768_ek(1184) || x25519_pub(32).
func (pk *HybridKEMPublicKey) MarshalBinary() ([]byte, error) {
	if pk == nil || pk.MLKEM == nil || pk.X25519 == nil {
		return nil, ErrInvalidKEMKey
	}
	out := make([]byte, 0, HybridKEMPublicKeySize)
	out = append(out, pk.MLKEM.Bytes()...)
	out = append(out, pk.X25519.Bytes()...)
	return out, nil
}

// ParseHybridKEMPublicKey decodes mlkem768_ek(1184) || x25519_pub(32).
func ParseHybridKEMPublicKey(raw []byte) (*HybridKEMPublicKey, error) {
	if len(raw) != HybridKEMPublicKeySize {
		return nil, fmt.Errorf("%w: public key length %d, want %d", ErrInvalidKEMKey, len(raw), HybridKEMPublicKeySize)
	}
	ek, err := mlkem.NewEncapsulationKey768(raw[:MLKEM768EncapKeySize])
	if err != nil {
		return nil, fmt.Errorf("%w: ml-kem-768: %v", ErrInvalidKEMKey, err)
	}
	xpub, err := ecdh.X25519().NewPublicKey(raw[MLKEM768EncapKeySize:])
	if err != nil {
		return nil, fmt.Errorf("%w: x25519: %v", ErrInvalidKEMKey, err)
	}
	return &HybridKEMPublicKey{MLKEM: ek, X25519: xpub}, nil
}

// MarshalBinary encodes the private key as mlkem768_seed(64) || x25519_priv(32).
func (k *HybridKEMPrivateKey) MarshalBinary() ([]byte, error) {
	if k == nil || k.MLKEM == nil || k.X25519 == nil {
		return nil, ErrInvalidKEMKey
	}
	out := make([]byte, 0, HybridKEMPrivateKeySize)
	out = append(out, k.MLKEM.Bytes()...)
	out = append(out, k.X25519.Bytes()...)
	return out, nil
}

// ParseHybridKEMPrivateKey decodes mlkem768_seed(64) || x25519_priv(32).
func ParseHybridKEMPrivateKey(raw []byte) (*HybridKEMPrivateKey, error) {
	if len(raw) != HybridKEMPrivateKeySize {
		return nil, fmt.Errorf("%w: private key length %d, want %d", ErrInvalidKEMKey, len(raw), HybridKEMPrivateKeySize)
	}
	dk, err := mlkem.NewDecapsulationKey768(raw[:MLKEM768SeedSize])
	if err != nil {
		return nil, fmt.Errorf("%w: ml-kem-768 seed: %v", ErrInvalidKEMKey, err)
	}
	xpriv, err := ecdh.X25519().NewPrivateKey(raw[MLKEM768SeedSize:])
	if err != nil {
		return nil, fmt.Errorf("%w: x25519 priv: %v", ErrInvalidKEMKey, err)
	}
	return &HybridKEMPrivateKey{MLKEM: dk, X25519: xpriv}, nil
}

// SealEnvelope encrypts plaintext for recip using ML-KEM-768 + X25519 hybrid
// encapsulation, domain-separated HKDF-SHA3-256, and AES-256-GCM with the full
// binary header (version, algorithm ID, salt, nonce, capsules, metadata) bound as AAD.
func SealEnvelope(recip *HybridKEMPublicKey, plaintext, metadata []byte, domain string) ([]byte, error) {
	if recip == nil || recip.MLKEM == nil || recip.X25519 == nil {
		return nil, ErrInvalidKEMKey
	}
	if len(metadata) > MaxMetadataLen {
		return nil, fmt.Errorf("%w: metadata exceeds %d bytes", ErrInvalidEnvelope, MaxMetadataLen)
	}
	headerLen := EnvelopeFixedHeaderSize + len(metadata)
	if len(plaintext) > MaxEnvelopeSize-headerLen-GCMTagSize {
		return nil, fmt.Errorf("%w: plaintext exceeds maximum envelope size", ErrInvalidEnvelope)
	}

	ssMLKEM, mlkemCT := recip.MLKEM.Encapsulate()
	defer clear(ssMLKEM)

	ephX25519, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("pqc: ephemeral x25519: %w", err)
	}
	ssX25519, err := ephX25519.ECDH(recip.X25519)
	if err != nil {
		return nil, fmt.Errorf("pqc: x25519 ecdh: %w", err)
	}
	defer clear(ssX25519)

	header := make([]byte, headerLen)
	copy(header[0:8], EnvelopeMagic)
	binary.BigEndian.PutUint16(header[8:10], EnvelopeVersion)
	binary.BigEndian.PutUint16(header[10:12], AlgCodeHybridKEM)
	binary.BigEndian.PutUint16(header[12:14], uint16(len(metadata)))
	salt := header[14 : 14+EnvelopeSaltSize]
	nonce := header[46 : 46+EnvelopeNonceSize]
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("pqc: salt rng: %w", err)
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("pqc: nonce rng: %w", err)
	}
	ephPubBytes := ephX25519.PublicKey().Bytes()
	copy(header[58:90], ephPubBytes)
	copy(header[90:90+MLKEM768CiphertextSize], mlkemCT)
	copy(header[EnvelopeFixedHeaderSize:], metadata)

	key, err := deriveHybridKEMKey(ssMLKEM, ssX25519, ephPubBytes, recip.X25519.Bytes(), mlkemCT, salt, domain)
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

	out := make([]byte, headerLen, headerLen+len(plaintext)+GCMTagSize)
	copy(out, header)
	return gcm.Seal(out, nonce, plaintext, header), nil
}

// DecodeEnvelopeHeader parses and validates the authenticated header prefix of
// a v2-pq-hybrid KEM envelope without decrypting. Returns the parsed header and
// the raw header slice (AAD).
func DecodeEnvelopeHeader(blob []byte) (EnvelopeHeader, []byte, error) {
	if len(blob) < EnvelopeFixedHeaderSize+GCMTagSize || len(blob) > MaxEnvelopeSize {
		return EnvelopeHeader{}, nil, ErrInvalidEnvelope
	}
	if subtle.ConstantTimeCompare(blob[0:8], []byte(EnvelopeMagic)) != 1 {
		return EnvelopeHeader{}, nil, ErrInvalidEnvelope
	}
	ver := binary.BigEndian.Uint16(blob[8:10])
	alg := binary.BigEndian.Uint16(blob[10:12])
	metaLen := int(binary.BigEndian.Uint16(blob[12:14]))
	if ver != EnvelopeVersion || alg != AlgCodeHybridKEM || metaLen > MaxMetadataLen {
		return EnvelopeHeader{}, nil, ErrInvalidEnvelope
	}
	headerLen := EnvelopeFixedHeaderSize + metaLen
	if len(blob) < headerLen+GCMTagSize {
		return EnvelopeHeader{}, nil, ErrInvalidEnvelope
	}

	var h EnvelopeHeader
	h.Version = ver
	h.AlgCode = alg
	h.AlgID = AlgIDHybridKEM
	copy(h.Salt[:], blob[14:46])
	copy(h.Nonce[:], blob[46:58])
	copy(h.EphemeralX25519[:], blob[58:90])
	copy(h.MLKEMCiphertext[:], blob[90:90+MLKEM768CiphertextSize])
	if metaLen > 0 {
		h.Metadata = append([]byte(nil), blob[EnvelopeFixedHeaderSize:headerLen]...)
	}
	return h, blob[:headerLen], nil
}

// OpenEnvelope decapsulates and authenticates a v2-pq-hybrid KEM envelope.
func OpenEnvelope(priv *HybridKEMPrivateKey, blob []byte, domain string) ([]byte, EnvelopeHeader, error) {
	if priv == nil || priv.MLKEM == nil || priv.X25519 == nil {
		return nil, EnvelopeHeader{}, ErrInvalidKEMKey
	}
	hdr, rawHeader, err := DecodeEnvelopeHeader(blob)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}

	ssMLKEM, err := priv.MLKEM.Decapsulate(hdr.MLKEMCiphertext[:])
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	defer clear(ssMLKEM)

	ephPub, err := ecdh.X25519().NewPublicKey(hdr.EphemeralX25519[:])
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	ssX25519, err := priv.X25519.ECDH(ephPub)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	defer clear(ssX25519)

	key, err := deriveHybridKEMKey(
		ssMLKEM, ssX25519,
		hdr.EphemeralX25519[:], priv.X25519.PublicKey().Bytes(),
		hdr.MLKEMCiphertext[:], hdr.Salt[:], domain,
	)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	defer clear(key)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	pt, err := gcm.Open(nil, hdr.Nonce[:], blob[len(rawHeader):], rawHeader)
	if err != nil {
		return nil, EnvelopeHeader{}, ErrEnvelopeAuthFailed
	}
	return pt, hdr, nil
}

func deriveHybridKEMKey(ssMLKEM, ssX25519, ephX25519Pub, recipX25519Pub, mlkemCT, salt []byte, domain string) ([]byte, error) {
	ikm := make([]byte, 0, len(ssMLKEM)+len(ssX25519)+len(ephX25519Pub)+len(recipX25519Pub)+len(mlkemCT))
	ikm = append(ikm, ssMLKEM...)
	ikm = append(ikm, ssX25519...)
	ikm = append(ikm, ephX25519Pub...)
	ikm = append(ikm, recipX25519Pub...)
	ikm = append(ikm, mlkemCT...)
	defer clear(ikm)

	info := kemHKDFPrefix + domain
	return hkdf.Key(sha3.New256, ikm, salt, info, 32)
}
