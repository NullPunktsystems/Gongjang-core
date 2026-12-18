package main

import (
	"bytes"
	"crypto/mldsa"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func writePQCompanionKeys(outPriv, outPub, outPQPriv, outPQPub, kid, resolvedClass string, stdout io.Writer) error {
	pqPrivPath := strings.TrimSpace(outPQPriv)
	if pqPrivPath == "" {
		pqPrivPath = outPriv + ".mldsa65"
	}
	pqPubPath := strings.TrimSpace(outPQPub)
	if pqPubPath == "" {
		pqPubPath = outPub + ".mldsa65"
	}

	pqPriv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return fmt.Errorf("generate ml-dsa-65 keypair: %w", err)
	}
	seed := pqPriv.Bytes()
	defer clear(seed)
	pub := pqPriv.PublicKey().Bytes()

	seedB64 := base64.RawURLEncoding.EncodeToString(seed)
	seedHex := hex.EncodeToString(seed)
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)

	privContent := fmt.Sprintf(
		"# Nullpunkt ML-DSA-65 (FIPS 204) Private Seed (KEEP AIR-GAPPED / 0600)\n# kid: %s\n# key_class: %s\n# base64url: %s\n%s\n",
		kid, resolvedClass, seedB64, seedHex,
	)
	if err := writeAtomicFile(pqPrivPath, []byte(privContent), 0o600); err != nil {
		return fmt.Errorf("write ml-dsa-65 private seed: %w", err)
	}

	pubContent := fmt.Sprintf(
		"# Nullpunkt ML-DSA-65 (FIPS 204) Public Key\n# kid: %s\n# key_class: %s\n%s\n",
		kid, resolvedClass, pubB64,
	)
	if err := writeAtomicFile(pqPubPath, []byte(pubContent), 0o644); err != nil {
		return fmt.Errorf("write ml-dsa-65 public key: %w", err)
	}

	fmt.Fprintf(stdout, "ML-DSA-65 seed (0600): %s\n", pqPrivPath)
	fmt.Fprintf(stdout, "ML-DSA-65 pub  (0644): %s\n", pqPubPath)
	return nil
}

func loadMLDSA65PrivateKey(path string) (*mldsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ml-dsa-65 private seed %s: %w", path, err)
	}
	if len(raw) == pqc.MLDSA65SeedSize {
		return pqc.ParseMLDSA65PrivateKey(bytes.Clone(raw))
	}
	token := extractKeyToken(raw)
	if token == "" {
		return nil, fmt.Errorf("ml-dsa-65 private seed file %s is empty", path)
	}
	if b, err := hex.DecodeString(token); err == nil && len(b) == pqc.MLDSA65SeedSize {
		return pqc.ParseMLDSA65PrivateKey(b)
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(token); err == nil && len(b) == pqc.MLDSA65SeedSize {
			return pqc.ParseMLDSA65PrivateKey(b)
		}
	}
	return nil, fmt.Errorf("invalid ML-DSA-65 private seed in %s (expected 32-byte seed in hex/base64)", path)
}

func loadMLDSA65PublicKey(path string) (*mldsa.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ml-dsa-65 public key %s: %w", path, err)
	}
	if len(raw) == pqc.MLDSA65PublicKeySize {
		return pqc.ParseMLDSA65PublicKey(bytes.Clone(raw))
	}
	token := extractKeyToken(raw)
	if token == "" {
		return nil, fmt.Errorf("ml-dsa-65 public key file %s is empty", path)
	}
	if b, err := hex.DecodeString(token); err == nil && len(b) == pqc.MLDSA65PublicKeySize {
		return pqc.ParseMLDSA65PublicKey(b)
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(token); err == nil && len(b) == pqc.MLDSA65PublicKeySize {
			return pqc.ParseMLDSA65PublicKey(b)
		}
	}
	return nil, fmt.Errorf("invalid ML-DSA-65 public key in %s (expected %d-byte key in hex/base64)", path, pqc.MLDSA65PublicKeySize)
}
