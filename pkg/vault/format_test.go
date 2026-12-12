package vault

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// testFormat mimics an application format (like Aperture's APTVLT01) with a
// low work factor so tests stay fast.
var testFormat = Format{Magic: "TSTVLT01", HKDFInfo: "test-vault-v1-aead", MinIterations: 1000, Iterations: 1000}

func TestNewFormatValidation(t *testing.T) {
	if _, err := NewFormat("short", "info", 0); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("expected ErrInvalidFormat for short magic, got %v", err)
	}
	if _, err := NewFormat("APTVLT01", "", 0); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("expected ErrInvalidFormat for empty info, got %v", err)
	}
	if _, err := NewFormat("APTVLT01", "x", MaxIterations+1); !errors.Is(err, ErrInvalidFormat) {
		t.Fatalf("expected ErrInvalidFormat for excessive floor, got %v", err)
	}
	f, err := NewFormat("APTVLT01", "aperture-vault-v1-aead", MinIterations)
	if err != nil || f.Magic != "APTVLT01" {
		t.Fatalf("NewFormat: %+v %v", f, err)
	}
	if _, err := (Format{Magic: "bad"}).Seal([]byte("x"), "pw"); err == nil {
		t.Fatal("sealing with an invalid format must fail")
	}
}

func TestFormatSealOpenAndParseHeader(t *testing.T) {
	pt := []byte(`{"aircraft":"nara-x1"}`)
	blob, err := testFormat.Seal(pt, "correct horse")
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if !testFormat.IsEncrypted(blob) || DefaultFormat.IsEncrypted(blob) || IsEncrypted(blob) {
		t.Fatal("magic detection must be per-format")
	}
	if len(blob) != HeaderSize+int(MinBucketSize)+GCMTagSize {
		t.Fatalf("unexpected blob length %d", len(blob))
	}
	h, err := testFormat.ParseHeader(blob)
	if err != nil {
		t.Fatalf("ParseHeader: %v", err)
	}
	if h.Version != Version || h.KDFID != KDFPBKDF2SHA512HKDF || h.Iterations != 1000 || h.BucketSize != MinBucketSize {
		t.Fatalf("unexpected header %+v", h)
	}
	if bytes.Equal(h.Salt[:], make([]byte, SaltSize)) {
		t.Fatal("salt must be random")
	}

	got, err := testFormat.Open(blob, "correct horse")
	if err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("Open: %q %v", got, err)
	}
	if _, err := testFormat.Open(blob, "wrong"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := testFormat.Open(blob, "   "); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("blank password: %v", err)
	}
	if _, err := DefaultFormat.Open(blob, "correct horse"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("cross-format open must fail: %v", err)
	}
	otherInfo := testFormat
	otherInfo.HKDFInfo = "different-app"
	if _, err := otherInfo.Open(blob, "correct horse"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("HKDF domain separation broken: %v", err)
	}
	strict := testFormat
	strict.MinIterations = 2000
	if _, err := strict.ParseHeader(blob); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("iteration floor not enforced on open: %v", err)
	}

	tamper := func(name string, mutate func([]byte) []byte) {
		t.Helper()
		b := mutate(append([]byte(nil), blob...))
		if _, err := testFormat.Open(b, "correct horse"); !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("%s: expected ErrAuthFailed, got %v", name, err)
		}
	}
	tamper("salt flip", func(b []byte) []byte { b[30] ^= 1; return b })
	tamper("iterations", func(b []byte) []byte { binary.BigEndian.PutUint32(b[12:16], 1001); return b })
	tamper("bucket", func(b []byte) []byte { binary.BigEndian.PutUint32(b[16:20], MinBucketSize*2); return b })
	tamper("truncate", func(b []byte) []byte { return b[:len(b)-1] })
	tamper("tag flip", func(b []byte) []byte { b[len(b)-1] ^= 0x80; return b })
	tamper("tiny", func(b []byte) []byte { return b[:HeaderSize] })

	if _, err := testFormat.SealWithIterations(pt, "pw", 999); err == nil {
		t.Fatal("expected error below iteration floor")
	}
	if _, err := testFormat.SealWithIterations(pt, "pw", MaxIterations+1); err == nil {
		t.Fatal("expected error above iteration cap")
	}
	if _, err := testFormat.Seal(pt, " \t"); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("blank seal password: %v", err)
	}
}

func TestBucketPaddingHidesLength(t *testing.T) {
	sizeOf := func(n int) int {
		t.Helper()
		b, err := testFormat.Seal(make([]byte, n), "pw")
		if err != nil {
			t.Fatalf("seal %d: %v", n, err)
		}
		return len(b)
	}
	small := sizeOf(0)
	if sizeOf(100) != small || sizeOf(int(MinBucketSize)-4) != small {
		t.Fatal("payloads within one bucket must produce identical sizes")
	}
	if sizeOf(int(MinBucketSize)-3) != HeaderSize+2*int(MinBucketSize)+GCMTagSize {
		t.Fatal("payload past bucket boundary must double the bucket")
	}
	if _, err := testFormat.Seal(make([]byte, int(MaxBucketSize)), "pw"); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
}

func TestChangePasswordAndRekey(t *testing.T) {
	pt := []byte("airframe secrets")
	blob, err := testFormat.Seal(pt, "old-pass")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := testFormat.ChangePassword(blob, "old-pass", "new-pass")
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if got, err := testFormat.Open(changed, "new-pass"); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("open with new password: %q %v", got, err)
	}
	if _, err := testFormat.Open(changed, "old-pass"); !errors.Is(err, ErrAuthFailed) {
		t.Fatal("old password must stop working")
	}
	h0, _ := testFormat.ParseHeader(blob)
	h1, _ := testFormat.ParseHeader(changed)
	if h1.Iterations != h0.Iterations || h1.Salt == h0.Salt || h1.Nonce == h0.Nonce {
		t.Fatal("ChangePassword must keep work factor and rotate salt/nonce")
	}
	if _, err := testFormat.ChangePassword(blob, "nope", "new-pass"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong old password: %v", err)
	}
	if _, err := testFormat.ChangePassword(blob, "old-pass", ""); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("empty new password: %v", err)
	}

	rekeyed, err := testFormat.Rekey(blob, "old-pass", "old-pass", 2000)
	if err != nil {
		t.Fatalf("Rekey: %v", err)
	}
	if h, _ := testFormat.ParseHeader(rekeyed); h.Iterations != 2000 {
		t.Fatalf("Rekey work factor = %d, want 2000", h.Iterations)
	}
	if got, err := testFormat.Open(rekeyed, "old-pass"); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("open rekeyed: %v", err)
	}
}

func TestDefaultFormatBackwardCompatible(t *testing.T) {
	pt := []byte("legacy gongjang payload")
	legacy, err := sealBytesInternal(pt, "pw", 10_000)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DefaultFormat.Open(legacy, "pw"); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("DefaultFormat must open SealBytes blobs: %v", err)
	}
	if h, err := ParseHeader(legacy); err != nil || h.Iterations != 10_000 {
		t.Fatalf("ParseHeader: %+v %v", h, err)
	}
	// Changing the password upgrades a weak legacy work factor to the floor.
	upgraded, err := ChangePassword(legacy, "pw", "pw2")
	if err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if h, _ := ParseHeader(upgraded); h.Iterations != MinIterations {
		t.Fatalf("expected upgrade to %d iterations, got %d", MinIterations, h.Iterations)
	}
	if got, err := OpenBytes(upgraded, "pw2"); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("OpenBytes after ChangePassword: %v", err)
	}
}

func TestSecretBufVariants(t *testing.T) {
	sb, err := NewSecretBufFromString("guarded-pass")
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Destroy()
	pt := []byte("mlocked")
	blob, err := testFormat.SealWithSecret(pt, sb)
	if err != nil {
		t.Fatalf("SealWithSecret: %v", err)
	}
	if got, err := testFormat.Open(blob, "guarded-pass"); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("string open of secret-sealed blob: %v", err)
	}
	if got, err := testFormat.OpenWithSecret(blob, sb); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("OpenWithSecret: %v", err)
	}
	if !sb.IsLockedNoAccess() {
		t.Fatal("secret must be re-locked after use")
	}
	if _, err := testFormat.SealWithSecret(pt, nil); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("nil secret: %v", err)
	}

	path := filepath.Join(t.TempDir(), "secret.vault")
	if err := testFormat.SealFileWithSecret(path, pt, sb); err != nil {
		t.Fatal(err)
	}
	if got, err := testFormat.OpenFileWithSecret(path, sb); err != nil || !bytes.Equal(got, pt) {
		t.Fatalf("OpenFileWithSecret: %v", err)
	}
	dead, _ := NewSecretBuf([]byte("x"))
	dead.Destroy()
	if _, err := testFormat.OpenFileWithSecret(path, dead); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("destroyed secret: %v", err)
	}
	if _, err := OpenWithSecret(blob, sb); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("default-format OpenWithSecret on foreign blob: %v", err)
	}
}

func TestFileHelpers(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "a", "b", "secret.bin")
	if err := WriteFileAtomic(priv, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(priv); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Dir(priv)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("private dir perm: %v %v", fi, err)
	}
	pub := filepath.Join(dir, "pub", "plain.json")
	if err := WriteFileAtomic(pub, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(pub); fi.Mode().Perm() != 0o644 {
		t.Fatalf("public perm = %v", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(priv))
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %d entries", len(entries))
	}

	if _, err := ReadFileBounded(pub, 1); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("expected ErrPayloadTooLarge, got %v", err)
	}
	if b, err := ReadFileBounded(pub, 0); err != nil || string(b) != "{}" {
		t.Fatalf("ReadFileBounded default limit: %q %v", b, err)
	}

	vaultPath := filepath.Join(dir, "p.vault")
	if err := testFormat.SealFile(vaultPath, []byte("payload"), "pw"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{vaultPath: true, pub: false, dir: false} {
		if got, err := testFormat.IsEncryptedFile(path); err != nil || got != want {
			t.Fatalf("IsEncryptedFile(%s) = %v, %v; want %v", path, got, err, want)
		}
	}
	short := filepath.Join(dir, "short")
	_ = os.WriteFile(short, []byte("TST"), 0o600)
	if got, err := testFormat.IsEncryptedFile(short); err != nil || got {
		t.Fatalf("short file: %v %v", got, err)
	}
	if got, err := IsEncryptedFile(vaultPath); err != nil || got {
		t.Fatalf("default-format detection on foreign vault: %v %v", got, err)
	}
	if _, err := testFormat.ReadPlainFile(vaultPath, 0); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked, got %v", err)
	}

	if err := testFormat.ChangeFilePassword(vaultPath, "pw", "pw2"); err != nil {
		t.Fatal(err)
	}
	if got, err := testFormat.OpenFile(vaultPath, "pw2"); err != nil || string(got) != "payload" {
		t.Fatalf("OpenFile after ChangeFilePassword: %q %v", got, err)
	}
	if fi, _ := os.Stat(vaultPath); fi.Mode().Perm() != 0o600 {
		t.Fatal("re-encrypted file must stay 0600")
	}
}

type testBundle struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
}

func (b *testBundle) Validate() error {
	if b.Name == "" {
		return errors.New("bundle: name required")
	}
	b.Revision = "rev-" + b.Name
	return nil
}

func TestJSONBundlesAndEnvelope(t *testing.T) {
	dir := t.TempDir()
	in := testBundle{Name: "nara"}

	blob, err := testFormat.SealJSON(in, "pw")
	if err != nil {
		t.Fatal(err)
	}
	out, err := OpenJSON[testBundle](testFormat, blob, "pw")
	if err != nil || out.Name != "nara" || out.Revision != "rev-nara" {
		t.Fatalf("OpenJSON (with Validate): %+v %v", out, err)
	}
	bad, _ := testFormat.SealJSON(testBundle{}, "pw")
	if _, err := OpenJSON[testBundle](testFormat, bad, "pw"); err == nil {
		t.Fatal("Validate error must propagate")
	}

	encPath := filepath.Join(dir, "proj.aperture")
	if err := testFormat.SaveJSON(encPath, in, "pw"); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadJSON[testBundle](testFormat, encPath, "pw"); err != nil || got.Name != "nara" {
		t.Fatalf("LoadJSON: %+v %v", got, err)
	}
	if _, err := LoadJSON[testBundle](testFormat, encPath, "nope"); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("LoadJSON wrong password: %v", err)
	}
	if _, err := LoadPlainJSON[testBundle](testFormat, encPath); !errors.Is(err, ErrLocked) {
		t.Fatalf("LoadPlainJSON on vault must return ErrLocked, got %v", err)
	}

	sb, err := NewSecretBuf([]byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Destroy()
	secPath := filepath.Join(dir, "sec.aperture")
	if err := testFormat.SaveJSONWithSecret(secPath, in, sb); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadJSONWithSecret[testBundle](testFormat, secPath, sb); err != nil || got.Revision != "rev-nara" {
		t.Fatalf("LoadJSONWithSecret: %+v %v", got, err)
	}
	secBlob, _ := os.ReadFile(secPath)
	if got, err := OpenJSONWithSecret[testBundle](testFormat, secBlob, sb); err != nil || got.Name != "nara" {
		t.Fatalf("OpenJSONWithSecret: %+v %v", got, err)
	}

	plainPath := filepath.Join(dir, "plain.aperture")
	if err := SavePlainJSON(plainPath, in); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadPlainJSON[testBundle](testFormat, plainPath); err != nil || got.Name != "nara" {
		t.Fatalf("LoadPlainJSON: %+v %v", got, err)
	}

	env := NewEnvelope("app.bundle.v1", in)
	env.Settings = map[string]string{"units": "si"}
	envBlob, err := testFormat.SealJSON(env, "pw")
	if err != nil {
		t.Fatal(err)
	}
	gotEnv, err := OpenEnvelope[testBundle](testFormat, envBlob, "pw", "app.bundle.v1")
	if err != nil || gotEnv.Payload.Name != "nara" || gotEnv.Settings["units"] != "si" || gotEnv.SavedAt.IsZero() {
		t.Fatalf("OpenEnvelope: %+v %v", gotEnv, err)
	}
	if _, err := OpenEnvelope[testBundle](testFormat, envBlob, "pw", "other.v2"); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("expected ErrSchemaMismatch, got %v", err)
	}
	if err := (Envelope[int]{}).CheckSchema("x"); err != nil {
		t.Fatalf("legacy empty schema must be accepted: %v", err)
	}
}
