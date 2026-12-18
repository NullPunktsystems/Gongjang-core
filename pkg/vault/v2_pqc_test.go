package vault

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func TestVaultV2Argon2idRoundTripAndMigration(t *testing.T) {
	f := Format{
		Magic:              "APTVLT01",
		HKDFInfo:           "aperture-vault-v1-aead",
		MinIterations:      1000,
		Iterations:         1000,
		MinArgon2MemoryKiB: 1024,
		Argon2Params:       pqc.Argon2idParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	}

	plaintext := []byte(`{"aircraft":"nara-x1","encrypted":true}`)

	// 1. Legacy v1 PBKDF2 vault seals and opens transparently.
	v1Blob, err := f.Seal(plaintext, "legacy-passphrase-123")
	if err != nil {
		t.Fatalf("v1 Seal: %v", err)
	}
	if !f.NeedsMigration(v1Blob) {
		t.Fatal("v1 blob must report NeedsMigration == true")
	}
	gotV1, err := f.Open(v1Blob, "legacy-passphrase-123")
	if err != nil || !bytes.Equal(gotV1, plaintext) {
		t.Fatalf("v1 Open failed: %v", err)
	}

	// 2. Clean one-way migration v1 -> v2-pq-hybrid.
	v2Blob, err := f.MigrateToV2(v1Blob, "legacy-passphrase-123")
	if err != nil {
		t.Fatalf("MigrateToV2: %v", err)
	}
	if f.NeedsMigration(v2Blob) {
		t.Fatal("migrated v2 blob must report NeedsMigration == false")
	}
	h, err := f.ParseHeader(v2Blob)
	if err != nil {
		t.Fatalf("ParseHeader(v2): %v", err)
	}
	if h.Version != VersionV2 || h.KDFID != KDFArgon2idHKDFSHA3 {
		t.Fatalf("unexpected v2 header: %+v", h)
	}
	if h.Argon2Time != 1 || h.Argon2MemoryKiB != 1024 || h.Argon2Threads != 1 {
		t.Fatalf("unexpected Argon2id params in header: %+v", h)
	}

	// Transparent open of migrated v2 blob.
	gotV2, err := f.Open(v2Blob, "legacy-passphrase-123")
	if err != nil || !bytes.Equal(gotV2, plaintext) {
		t.Fatalf("v2 Open failed: %v", err)
	}
	// Wrong password fails.
	if _, err := f.Open(v2Blob, "wrong-passphrase"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong password: got %v, want ErrAuthFailed", err)
	}

	// Re-migrating v2 is idempotent.
	v2Again, err := f.MigrateToV2(v2Blob, "legacy-passphrase-123")
	if err != nil || !bytes.Equal(v2Again, v2Blob) {
		t.Fatalf("idempotent MigrateToV2 failed: err=%v", err)
	}

	// Tamper rejection on v2 header and ciphertext.
	tamper := func(name string, mutate func([]byte) []byte) {
		t.Helper()
		b := mutate(append([]byte(nil), v2Blob...))
		if _, err := f.Open(b, "legacy-passphrase-123"); !errors.Is(err, ErrAuthFailed) {
			t.Errorf("%s: got %v, want ErrAuthFailed", name, err)
		}
	}
	tamper("time param", func(b []byte) []byte { binary.BigEndian.PutUint32(b[12:16], 2); return b })
	tamper("mem param", func(b []byte) []byte { binary.BigEndian.PutUint32(b[16:20], 2048); return b })
	tamper("threads", func(b []byte) []byte { b[20] = 2; return b })
	tamper("reserved1", func(b []byte) []byte { b[21] = 1; return b })
	tamper("reserved2", func(b []byte) []byte { b[75] = 1; return b })
	tamper("salt", func(b []byte) []byte { b[35] ^= 0x01; return b })
	tamper("nonce", func(b []byte) []byte { b[65] ^= 0x01; return b })
	tamper("tag", func(b []byte) []byte { b[len(b)-1] ^= 0x80; return b })

	// File-based one-way migration.
	p := filepath.Join(t.TempDir(), "project.aperture")
	if err := f.SealFile(p, plaintext, "legacy-passphrase-123"); err != nil {
		t.Fatalf("SealFile: %v", err)
	}
	migrated, err := f.MigrateFileToV2(p, "legacy-passphrase-123")
	if err != nil || !migrated {
		t.Fatalf("MigrateFileToV2: migrated=%v err=%v", migrated, err)
	}
	migratedAgain, err := f.MigrateFileToV2(p, "legacy-passphrase-123")
	if err != nil || migratedAgain {
		t.Fatalf("second MigrateFileToV2: migrated=%v err=%v", migratedAgain, err)
	}
	gotFile, err := f.OpenFile(p, "legacy-passphrase-123")
	if err != nil || !bytes.Equal(gotFile, plaintext) {
		t.Fatalf("OpenFile after migration: %v", err)
	}
}
