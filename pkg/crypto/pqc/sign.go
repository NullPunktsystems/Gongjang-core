package pqc

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"errors"
	"fmt"
)

const (
	// AlgHybridSig identifies dual Ed25519 + ML-DSA-65 (FIPS 204) signatures.
	AlgHybridSig = "ed25519+ml-dsa-65"

	// MLDSA65SeedSize is the byte length of an ML-DSA-65 private seed.
	MLDSA65SeedSize = mldsa.PrivateKeySize
	// MLDSA65PublicKeySize is the byte length of an ML-DSA-65 public key (FIPS 204).
	MLDSA65PublicKeySize = 1952
	// MLDSA65SignatureSize is the byte length of an ML-DSA-65 signature (FIPS 204).
	MLDSA65SignatureSize = 3309
)

var (
	// ErrInvalidSignKey is returned when an Ed25519 or ML-DSA-65 key is missing or malformed.
	ErrInvalidSignKey = errors.New("pqc: invalid hybrid signing key")
	// ErrInvalidHybridSignature is returned when either Ed25519 or ML-DSA-65 verification fails.
	ErrInvalidHybridSignature = errors.New("pqc: hybrid signature verification failed")
)

// HybridSignKey pairs an Ed25519 private key with an ML-DSA-65 private key.
type HybridSignKey struct {
	Ed25519 ed25519.PrivateKey
	MLDSA65 *mldsa.PrivateKey
}

// HybridVerifyKey pairs an Ed25519 public key with an ML-DSA-65 public key.
type HybridVerifyKey struct {
	Ed25519 ed25519.PublicKey
	MLDSA65 *mldsa.PublicKey
}

// HybridSignature holds both the classical Ed25519 signature and the FIPS 204 ML-DSA-65 signature.
type HybridSignature struct {
	Ed25519 []byte
	MLDSA65 []byte
}

// GenerateHybridSignKey generates a fresh dual Ed25519 + ML-DSA-65 signing keypair.
func GenerateHybridSignKey() (*HybridSignKey, error) {
	_, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("pqc: generate ed25519 key: %w", err)
	}
	pqPriv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, fmt.Errorf("pqc: generate ml-dsa-65 key: %w", err)
	}
	return &HybridSignKey{Ed25519: edPriv, MLDSA65: pqPriv}, nil
}

// NewHybridSignKey constructs a HybridSignKey from an Ed25519 private key and 32-byte ML-DSA-65 seed.
func NewHybridSignKey(edPriv ed25519.PrivateKey, mldsaSeed []byte) (*HybridSignKey, error) {
	if len(edPriv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%w: ed25519 private key length %d", ErrInvalidSignKey, len(edPriv))
	}
	pqPriv, err := ParseMLDSA65PrivateKey(mldsaSeed)
	if err != nil {
		return nil, err
	}
	cpEd := make(ed25519.PrivateKey, ed25519.PrivateKeySize)
	copy(cpEd, edPriv)
	return &HybridSignKey{Ed25519: cpEd, MLDSA65: pqPriv}, nil
}

// ParseMLDSA65PrivateKey constructs an ML-DSA-65 private key from its 32-byte seed.
func ParseMLDSA65PrivateKey(seed []byte) (*mldsa.PrivateKey, error) {
	if len(seed) != MLDSA65SeedSize {
		return nil, fmt.Errorf("%w: ml-dsa-65 seed length %d, want %d", ErrInvalidSignKey, len(seed), MLDSA65SeedSize)
	}
	sk, err := mldsa.NewPrivateKey(mldsa.MLDSA65(), seed)
	if err != nil {
		return nil, fmt.Errorf("%w: ml-dsa-65 private key: %v", ErrInvalidSignKey, err)
	}
	return sk, nil
}

// ParseMLDSA65PublicKey parses a 1952-byte FIPS 204 ML-DSA-65 public key.
func ParseMLDSA65PublicKey(raw []byte) (*mldsa.PublicKey, error) {
	if len(raw) != MLDSA65PublicKeySize {
		return nil, fmt.Errorf("%w: ml-dsa-65 public key length %d, want %d", ErrInvalidSignKey, len(raw), MLDSA65PublicKeySize)
	}
	pk, err := mldsa.NewPublicKey(mldsa.MLDSA65(), raw)
	if err != nil {
		return nil, fmt.Errorf("%w: ml-dsa-65 public key: %v", ErrInvalidSignKey, err)
	}
	return pk, nil
}

// VerifyKey returns the corresponding dual Ed25519 + ML-DSA-65 public key.
func (k *HybridSignKey) VerifyKey() (*HybridVerifyKey, error) {
	if k == nil || len(k.Ed25519) != ed25519.PrivateKeySize || k.MLDSA65 == nil {
		return nil, ErrInvalidSignKey
	}
	edPub, ok := k.Ed25519.Public().(ed25519.PublicKey)
	if !ok {
		return nil, ErrInvalidSignKey
	}
	return &HybridVerifyKey{
		Ed25519: edPub,
		MLDSA65: k.MLDSA65.PublicKey(),
	}, nil
}

// Sign produces both an Ed25519 signature and an ML-DSA-65 signature over message.
// context is passed as the FIPS 204 ML-DSA domain-separation context (max 255 bytes).
func (k *HybridSignKey) Sign(message []byte, context string) (HybridSignature, error) {
	if k == nil || len(k.Ed25519) != ed25519.PrivateKeySize || k.MLDSA65 == nil {
		return HybridSignature{}, ErrInvalidSignKey
	}
	if len(context) > 255 {
		return HybridSignature{}, errors.New("pqc: mldsa context exceeds 255 bytes")
	}
	edSig := ed25519.Sign(k.Ed25519, message)
	pqSig, err := k.MLDSA65.Sign(rand.Reader, message, &mldsa.Options{Context: context})
	if err != nil {
		return HybridSignature{}, fmt.Errorf("pqc: ml-dsa-65 sign: %w", err)
	}
	return HybridSignature{Ed25519: edSig, MLDSA65: pqSig}, nil
}

// Verify requires BOTH Ed25519 AND ML-DSA-65 signatures to verify (fail-closed).
func (vk *HybridVerifyKey) Verify(message []byte, sig HybridSignature, context string) error {
	if vk == nil || len(vk.Ed25519) != ed25519.PublicKeySize || vk.MLDSA65 == nil {
		return ErrInvalidSignKey
	}
	if len(sig.Ed25519) != ed25519.SignatureSize || len(sig.MLDSA65) != MLDSA65SignatureSize {
		return ErrInvalidHybridSignature
	}
	if !ed25519.Verify(vk.Ed25519, message, sig.Ed25519) {
		return fmt.Errorf("%w: ed25519 failed", ErrInvalidHybridSignature)
	}
	if err := mldsa.Verify(vk.MLDSA65, message, sig.MLDSA65, &mldsa.Options{Context: context}); err != nil {
		return fmt.Errorf("%w: ml-dsa-65 failed", ErrInvalidHybridSignature)
	}
	return nil
}

// VerifyHybridBytes verifies raw Ed25519 + ML-DSA-65 keys and signatures, requiring BOTH to pass.
func VerifyHybridBytes(edPub ed25519.PublicKey, mldsaPubRaw, message, edSig, mldsaSig []byte, context string) error {
	pqPub, err := ParseMLDSA65PublicKey(mldsaPubRaw)
	if err != nil {
		return ErrInvalidHybridSignature
	}
	vk := &HybridVerifyKey{Ed25519: edPub, MLDSA65: pqPub}
	return vk.Verify(message, HybridSignature{Ed25519: edSig, MLDSA65: mldsaSig}, context)
}
