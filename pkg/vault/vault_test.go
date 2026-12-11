package vault

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestVaultSealAndOpenRoundTrip(t *testing.T) {
	payload := []byte(`{"project":"cnc-turbine-housing","rev":"A","units":"mm"}`)
	blob, err := sealBytesInternal(payload, "correct-horse-battery", 10_000)
	if err != nil {
		t.Fatalf("sealBytesInternal: %v", err)
	}
	if !IsEncrypted(blob) {
		t.Fatal("expected IsEncrypted=true")
	}
	got, err := OpenBytes(blob, "correct-horse-battery")
	if err != nil {
		t.Fatalf("OpenBytes: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("plaintext mismatch: got %q want %q", got, payload)
	}
	if _, err := OpenBytes(blob, "wrong-password"); err != ErrAuthFailed {
		t.Fatalf("expected ErrAuthFailed on wrong password, got %v", err)
	}
	// Flip 1 bit in ciphertext and verify AEAD rejection.
	blob[HeaderSize+10] ^= 0x01
	if _, err := OpenBytes(blob, "correct-horse-battery"); err != ErrAuthFailed {
		t.Fatalf("expected ErrAuthFailed on tampered blob, got %v", err)
	}
}

func TestVaultEnforcesMinIterations(t *testing.T) {
	if _, err := SealBytes([]byte("test"), "pw", 1000); err == nil {
		t.Fatal("expected error when iterations < MinIterations")
	}
	if _, err := SealBytes([]byte("test"), "", DefaultIterations); err != ErrEmptyPassword {
		t.Fatalf("expected ErrEmptyPassword, got %v", err)
	}
}

func TestVaultFileAtomicRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "part.gjv")
	want := []byte("gongjang-core encrypted payload")
	blob, err := sealBytesInternal(want, "s3cr3t!", 10_000)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := OpenFile(path, "s3cr3t!")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("mismatch: got %q want %q", got, want)
	}
}
