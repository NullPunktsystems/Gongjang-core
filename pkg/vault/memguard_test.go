//go:build linux

package vault

import (
	"bytes"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestHardenProcessMemoryLinux(t *testing.T) {
	st := HardenProcessMemory()
	if st.Err != nil {
		t.Fatalf("HardenProcessMemory returned error: %v", st.Err)
	}
	if !st.DumpableDisabled || !st.CoreDumpDisabled {
		t.Fatalf("expected both DumpableDisabled and CoreDumpDisabled true, got %+v", st)
	}

	dumpable, err := ProcessDumpable()
	if err != nil {
		t.Fatalf("ProcessDumpable: %v", err)
	}
	if dumpable != 0 {
		t.Fatalf("expected PR_GET_DUMPABLE == 0, got %d", dumpable)
	}

	cur, maxLim, err := CoreDumpLimit()
	if err != nil {
		t.Fatalf("CoreDumpLimit: %v", err)
	}
	if cur != 0 || maxLim != 0 {
		t.Fatalf("expected RLIMIT_CORE == (0, 0), got (%d, %d)", cur, maxLim)
	}
}

func TestSecretBufLifecycleAndMprotect(t *testing.T) {
	raw := []byte("top-secret-vault-passphrase-2026")
	sb, err := NewSecretBuf(raw)
	if err != nil {
		t.Fatalf("NewSecretBuf: %v", err)
	}
	defer sb.Destroy()

	// Must start locked PROT_NONE.
	if !sb.IsLockedNoAccess() {
		t.Fatal("expected SecretBuf to start in PROT_NONE state")
	}
	if sb.Len() != len(raw) {
		t.Fatalf("expected Len=%d, got %d", len(raw), sb.Len())
	}

	// WithBytes unlocks PROT_READ for the callback and restores PROT_NONE after.
	var observed []byte
	if err := sb.WithBytes(func(secret []byte) error {
		if sb.IsLockedNoAccess() {
			t.Error("expected buffer unlocked inside WithBytes")
		}
		observed = append([]byte(nil), secret...)
		return nil
	}); err != nil {
		t.Fatalf("WithBytes: %v", err)
	}
	if !bytes.Equal(observed, raw) {
		t.Fatalf("secret mismatch: got %q want %q", observed, raw)
	}
	if !sb.IsLockedNoAccess() {
		t.Fatal("expected SecretBuf re-locked to PROT_NONE after WithBytes")
	}

	// Nil callback must return an error cleanly instead of panicking.
	if err := sb.WithBytes(nil); err == nil {
		t.Fatal("expected WithBytes(nil) to return error")
	}

	// Explicit UnlockRead / LockNoAccess transitions.
	if err := sb.UnlockRead(); err != nil {
		t.Fatalf("UnlockRead: %v", err)
	}
	if sb.IsLockedNoAccess() {
		t.Fatal("expected unlocked after UnlockRead")
	}
	if err := sb.LockNoAccess(); err != nil {
		t.Fatalf("LockNoAccess: %v", err)
	}
	if !sb.IsLockedNoAccess() {
		t.Fatal("expected locked after LockNoAccess")
	}

	// Destroy wipes and unmaps cleanly; subsequent calls fail safely.
	sb.Destroy()
	if !sb.Destroyed() || sb.Len() != 0 {
		t.Fatalf("expected Destroyed=true and Len=0 after Destroy")
	}
	if err := sb.WithBytes(func([]byte) error { return nil }); err == nil {
		t.Fatal("expected WithBytes on destroyed SecretBuf to fail")
	}
	// Idempotent second Destroy must not panic.
	sb.Destroy()
}

func TestIsEncryptedFileRejectsFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe.vault")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unsupported: %v", err)
	}
	got, err := testFormat.IsEncryptedFile(fifo)
	if err != nil || got {
		t.Fatalf("IsEncryptedFile on FIFO = (%v, %v), want (false, nil)", got, err)
	}
	if got, err := (Format{}).IsEncryptedFile(fifo); err != nil || got {
		t.Fatalf("zero Format IsEncryptedFile = (%v, %v), want (false, nil)", got, err)
	}
}
