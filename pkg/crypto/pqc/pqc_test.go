package pqc

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
)

func TestHybridKEMEnvelopeRoundTripAndTamper(t *testing.T) {
	priv, err := GenerateHybridKEMKey()
	if err != nil {
		t.Fatalf("GenerateHybridKEMKey: %v", err)
	}
	pub, err := priv.PublicKey()
	if err != nil {
		t.Fatalf("PublicKey: %v", err)
	}

	// Key serialization round-trip.
	pubBytes, err := pub.MarshalBinary()
	if err != nil {
		t.Fatalf("pub.MarshalBinary: %v", err)
	}
	pub2, err := ParseHybridKEMPublicKey(pubBytes)
	if err != nil {
		t.Fatalf("ParseHybridKEMPublicKey: %v", err)
	}
	privBytes, err := priv.MarshalBinary()
	if err != nil {
		t.Fatalf("priv.MarshalBinary: %v", err)
	}
	priv2, err := ParseHybridKEMPrivateKey(privBytes)
	if err != nil {
		t.Fatalf("ParseHybridKEMPrivateKey: %v", err)
	}

	plaintext := []byte(`{"project":"nara-x1","rev":42}`)
	meta := []byte(`{"app":"aperture","kind":"vault"}`)
	blob, err := SealEnvelope(pub2, plaintext, meta, "test-domain")
	if err != nil {
		t.Fatalf("SealEnvelope: %v", err)
	}

	got, hdr, err := OpenEnvelope(priv2, blob, "test-domain")
	if err != nil {
		t.Fatalf("OpenEnvelope: %v", err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("plaintext mismatch: got %q want %q", got, plaintext)
	}
	if hdr.Version != EnvelopeVersion || hdr.AlgCode != AlgCodeHybridKEM || hdr.AlgID != AlgIDHybridKEM {
		t.Fatalf("unexpected header: %+v", hdr)
	}
	if !bytes.Equal(hdr.Metadata, meta) {
		t.Fatalf("metadata mismatch: got %q want %q", hdr.Metadata, meta)
	}

	// Wrong domain must fail.
	if _, _, err := OpenEnvelope(priv2, blob, "other-domain"); !errors.Is(err, ErrEnvelopeAuthFailed) {
		t.Fatalf("wrong domain: got %v, want ErrEnvelopeAuthFailed", err)
	}

	// Wrong recipient key must fail.
	otherPriv, err := GenerateHybridKEMKey()
	if err != nil {
		t.Fatalf("GenerateHybridKEMKey(other): %v", err)
	}
	if _, _, err := OpenEnvelope(otherPriv, blob, "test-domain"); !errors.Is(err, ErrEnvelopeAuthFailed) {
		t.Fatalf("wrong recipient: got %v, want ErrEnvelopeAuthFailed", err)
	}

	// Tamper checks across header, salt, nonce, X25519 pub, ML-KEM capsule, metadata, ciphertext, tag.
	tamperCases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"magic flip", func(b []byte) []byte { b[0] ^= 0x01; return b }},
		{"version flip", func(b []byte) []byte { b[9] ^= 0x01; return b }},
		{"alg flip", func(b []byte) []byte { b[11] ^= 0x01; return b }},
		{"salt flip", func(b []byte) []byte { b[20] ^= 0x80; return b }},
		{"nonce flip", func(b []byte) []byte { b[50] ^= 0x40; return b }},
		{"x25519 eph flip", func(b []byte) []byte { b[70] ^= 0x04; return b }},
		{"mlkem capsule flip", func(b []byte) []byte { b[120] ^= 0x02; return b }},
		{"metadata AAD flip", func(b []byte) []byte { b[EnvelopeFixedHeaderSize] ^= 0x01; return b }},
		{"ciphertext flip", func(b []byte) []byte { b[EnvelopeFixedHeaderSize+len(meta)+2] ^= 0x01; return b }},
		{"tag flip", func(b []byte) []byte { b[len(b)-1] ^= 0x80; return b }},
		{"truncated", func(b []byte) []byte { return b[:len(b)-1] }},
	}
	for _, tc := range tamperCases {
		mut := tc.mutate(append([]byte(nil), blob...))
		if _, _, err := OpenEnvelope(priv2, mut, "test-domain"); !errors.Is(err, ErrEnvelopeAuthFailed) {
			t.Errorf("%s: got %v, want ErrEnvelopeAuthFailed", tc.name, err)
		}
	}
}

func TestPassphraseVaultV2RoundTripAndTamper(t *testing.T) {
	params := Argon2idParams{Time: 1, MemoryKiB: 1024, Threads: 1}
	pt := []byte("classified airfoil telemetry")
	blob, err := SealPassphraseVault(pt, "correct horse battery staple", params, "unit-test")
	if err != nil {
		t.Fatalf("SealPassphraseVault: %v", err)
	}
	got, hdr, err := OpenPassphraseVault(blob, "correct horse battery staple", "unit-test", 1024)
	if err != nil {
		t.Fatalf("OpenPassphraseVault: %v", err)
	}
	if !bytes.Equal(got, pt) {
		t.Fatalf("plaintext mismatch")
	}
	if hdr.Version != VaultV2Version || hdr.KDFID != KDFArgon2idHKDFSHA3 || hdr.Params != params {
		t.Fatalf("unexpected header: %+v", hdr)
	}

	// Wrong password fails.
	if _, _, err := OpenPassphraseVault(blob, "wrong password", "unit-test", 1024); !errors.Is(err, ErrVaultAuthFailed) {
		t.Fatalf("wrong password: got %v, want ErrVaultAuthFailed", err)
	}
	// Memory floor enforcement rejects weaker headers.
	if _, _, err := OpenPassphraseVault(blob, "correct horse battery staple", "unit-test", 8192); !errors.Is(err, ErrVaultAuthFailed) {
		t.Fatalf("memory floor: got %v, want ErrVaultAuthFailed", err)
	}

	// Tamper salt, params, reserved byte, ciphertext.
	tamperCases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"time param flip", func(b []byte) []byte { binary.BigEndian.PutUint32(b[12:16], 2); return b }},
		{"mem param flip", func(b []byte) []byte { binary.BigEndian.PutUint32(b[16:20], 2048); return b }},
		{"threads flip", func(b []byte) []byte { b[20] = 2; return b }},
		{"reserved byte flip", func(b []byte) []byte { b[21] = 1; return b }},
		{"salt flip", func(b []byte) []byte { b[30] ^= 0x01; return b }},
		{"nonce flip", func(b []byte) []byte { b[60] ^= 0x01; return b }},
		{"ciphertext flip", func(b []byte) []byte { b[len(b)-1] ^= 0x01; return b }},
	}
	for _, tc := range tamperCases {
		mut := tc.mutate(append([]byte(nil), blob...))
		if _, _, err := OpenPassphraseVault(mut, "correct horse battery staple", "unit-test", 1024); !errors.Is(err, ErrVaultAuthFailed) {
			t.Errorf("%s: got %v, want ErrVaultAuthFailed", tc.name, err)
		}
	}

	// Zeroize and ConstantTimeEqual helpers.
	buf := []byte("secret-key-material")
	if !ConstantTimeEqual(buf, []byte("secret-key-material")) {
		t.Fatal("ConstantTimeEqual failed on identical slices")
	}
	Zeroize(buf)
	for i, v := range buf {
		if v != 0 {
			t.Fatalf("Zeroize left non-zero byte at %d", i)
		}
	}
}

func TestHybridSignaturesFailClosed(t *testing.T) {
	sk, err := GenerateHybridSignKey()
	if err != nil {
		t.Fatalf("GenerateHybridSignKey: %v", err)
	}
	vk, err := sk.VerifyKey()
	if err != nil {
		t.Fatalf("VerifyKey: %v", err)
	}
	msg := []byte("nullpunkt-hybrid-sig-payload")
	sig, err := sk.Sign(msg, "test.ctx")
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if err := vk.Verify(msg, sig, "test.ctx"); err != nil {
		t.Fatalf("valid hybrid verify failed: %v", err)
	}

	// Corrupted Ed25519 must fail.
	badEd := HybridSignature{Ed25519: append([]byte(nil), sig.Ed25519...), MLDSA65: sig.MLDSA65}
	badEd.Ed25519[0] ^= 0x01
	if err := vk.Verify(msg, badEd, "test.ctx"); !errors.Is(err, ErrInvalidHybridSignature) {
		t.Fatalf("corrupted ed25519: got %v, want ErrInvalidHybridSignature", err)
	}

	// Corrupted ML-DSA-65 must fail.
	badPQ := HybridSignature{Ed25519: sig.Ed25519, MLDSA65: append([]byte(nil), sig.MLDSA65...)}
	badPQ.MLDSA65[0] ^= 0x01
	if err := vk.Verify(msg, badPQ, "test.ctx"); !errors.Is(err, ErrInvalidHybridSignature) {
		t.Fatalf("corrupted ml-dsa-65: got %v, want ErrInvalidHybridSignature", err)
	}

	// Stripped ML-DSA-65 must fail.
	stripped := HybridSignature{Ed25519: sig.Ed25519, MLDSA65: nil}
	if err := vk.Verify(msg, stripped, "test.ctx"); !errors.Is(err, ErrInvalidHybridSignature) {
		t.Fatalf("stripped ml-dsa-65: got %v, want ErrInvalidHybridSignature", err)
	}

	// Wrong domain context must fail.
	if err := vk.Verify(msg, sig, "wrong.ctx"); !errors.Is(err, ErrInvalidHybridSignature) {
		t.Fatalf("wrong context: got %v, want ErrInvalidHybridSignature", err)
	}
}

func TestPQTLSConfig(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  *tls.Config
	}{
		{"server", NewPQTLSConfig()},
		{"client", NewPQTLSClientConfig()},
	} {
		if tc.cfg.MinVersion != tls.VersionTLS13 {
			t.Errorf("%s: MinVersion = %#x, want TLS 1.3 (%#x)", tc.name, tc.cfg.MinVersion, tls.VersionTLS13)
		}
		if !slices.Contains(tc.cfg.CurvePreferences, tls.X25519MLKEM768) {
			t.Errorf("%s: CurvePreferences %v missing X25519MLKEM768", tc.name, tc.cfg.CurvePreferences)
		}
		if len(tc.cfg.CurvePreferences) == 0 || tc.cfg.CurvePreferences[0] != tls.X25519MLKEM768 {
			t.Errorf("%s: X25519MLKEM768 must be first curve preference, got %v", tc.name, tc.cfg.CurvePreferences)
		}
	}
}
