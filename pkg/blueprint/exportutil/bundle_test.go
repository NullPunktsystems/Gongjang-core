package exportutil

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestWriteBundleDir_WritesSortedManifestAndFiles(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "bundle")
	artifacts := []Artifact{
		{RelPath: "z/last.txt", Data: []byte("last payload\n")},
		{RelPath: "a/first.gerber", Data: []byte("G04 first*\n"), SHA256: strings.ToUpper(digest([]byte("G04 first*\n")))},
		{RelPath: "mid.step", Data: []byte("ISO-10303-21;\n")},
	}

	summary, err := WriteBundleDir(outDir, artifacts, "SHA256SUMS")
	if err != nil {
		t.Fatalf("WriteBundleDir: %v", err)
	}

	if summary.ManifestName != "SHA256SUMS" {
		t.Fatalf("ManifestName = %q, want SHA256SUMS", summary.ManifestName)
	}
	if len(summary.Artifacts) != 3 {
		t.Fatalf("len(Artifacts) = %d, want 3", len(summary.Artifacts))
	}
	wantOrder := []string{"a/first.gerber", "mid.step", "z/last.txt"}
	for i, want := range wantOrder {
		if summary.Artifacts[i].RelPath != want {
			t.Fatalf("Artifacts[%d].RelPath = %q, want %q", i, summary.Artifacts[i].RelPath, want)
		}
		gotBytes, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(want)))
		if err != nil {
			t.Fatalf("read %q: %v", want, err)
		}
		if !bytes.Equal(gotBytes, summary.Artifacts[i].Data) {
			t.Fatalf("content mismatch for %q", want)
		}
		if gotHash := digest(gotBytes); gotHash != summary.Artifacts[i].SHA256 {
			t.Fatalf("hash mismatch for %q: got %s, want %s", want, gotHash, summary.Artifacts[i].SHA256)
		}
	}

	manifestBytes, err := os.ReadFile(summary.ManifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if got := digest(manifestBytes); got != summary.ManifestHash || got != summary.BundleHash {
		t.Fatalf("manifest hash mismatch: file=%s summary=%s bundle=%s", got, summary.ManifestHash, summary.BundleHash)
	}

	var wantManifest strings.Builder
	for _, a := range summary.Artifacts {
		wantManifest.WriteString(a.SHA256)
		wantManifest.WriteString("  ")
		wantManifest.WriteString(a.RelPath)
		wantManifest.WriteByte('\n')
	}
	if string(manifestBytes) != wantManifest.String() {
		t.Fatalf("manifest text:\ngot:\n%s\nwant:\n%s", manifestBytes, wantManifest.String())
	}

	var wantTotal int64
	for _, a := range artifacts {
		wantTotal += int64(len(a.Data))
	}
	if summary.TotalBytes != wantTotal {
		t.Fatalf("TotalBytes = %d, want %d", summary.TotalBytes, wantTotal)
	}
}

func TestWriteBundleDir_OmitsManifestWhenNameEmpty(t *testing.T) {
	outDir := filepath.Join(t.TempDir(), "nomanifest")
	summary, err := WriteBundleDir(outDir, []Artifact{{RelPath: "part.stl", Data: []byte("solid p\n")}}, "")
	if err != nil {
		t.Fatalf("WriteBundleDir: %v", err)
	}
	if summary.ManifestName != "" || summary.ManifestPath != "" {
		t.Fatalf("expected empty manifest name/path, got %q / %q", summary.ManifestName, summary.ManifestPath)
	}
	if summary.BundleHash == "" {
		t.Fatal("expected non-empty BundleHash even when manifest file is omitted")
	}
}

func TestWriteBundleZip_DeterministicAcrossRunsAndOrder(t *testing.T) {
	dir := t.TempDir()
	zipA := filepath.Join(dir, "a.zip")
	zipB := filepath.Join(dir, "b.zip")

	inA := []Artifact{
		{RelPath: "bom.csv", Data: []byte("ref,val\nR1,10k\n")},
		{RelPath: "gerber/top.gtl", Data: []byte("G04 top*\n")},
		{RelPath: "gerber/bot.gbl", Data: []byte("G04 bot*\n")},
	}
	inB := []Artifact{inA[2], inA[0], inA[1]}

	sumA, err := WriteBundleZip(zipA, inA, "MANIFEST.sha256")
	if err != nil {
		t.Fatalf("WriteBundleZip A: %v", err)
	}
	sumB, err := WriteBundleZip(zipB, inB, "MANIFEST.sha256")
	if err != nil {
		t.Fatalf("WriteBundleZip B: %v", err)
	}

	if sumA.BundleHash != sumB.BundleHash {
		t.Fatalf("BundleHash differs: %s vs %s", sumA.BundleHash, sumB.BundleHash)
	}

	bytesA, err := os.ReadFile(zipA)
	if err != nil {
		t.Fatalf("read zipA: %v", err)
	}
	bytesB, err := os.ReadFile(zipB)
	if err != nil {
		t.Fatalf("read zipB: %v", err)
	}
	if !bytes.Equal(bytesA, bytesB) {
		t.Fatalf("ZIP outputs differ across input orderings (len %d vs %d)", len(bytesA), len(bytesB))
	}

	zr, err := zip.OpenReader(zipA)
	if err != nil {
		t.Fatalf("open zipA: %v", err)
	}
	defer zr.Close()

	wantEntries := []string{"MANIFEST.sha256", "bom.csv", "gerber/bot.gbl", "gerber/top.gtl"}
	if len(zr.File) != len(wantEntries) {
		t.Fatalf("entry count = %d, want %d", len(zr.File), len(wantEntries))
	}
	for i, f := range zr.File {
		if f.Name != wantEntries[i] {
			t.Fatalf("entry[%d].Name = %q, want %q", i, f.Name, wantEntries[i])
		}
		if f.Method != zip.Deflate {
			t.Fatalf("entry %q method = %d, want Deflate (%d)", f.Name, f.Method, zip.Deflate)
		}
		if !f.Modified.Equal(FixedEpoch) {
			t.Fatalf("entry %q Modified = %v, want %v", f.Name, f.Modified, FixedEpoch)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %q: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read entry %q: %v", f.Name, err)
		}
		if f.Name == "MANIFEST.sha256" && digest(data) != sumA.ManifestHash {
			t.Fatalf("manifest entry hash mismatch")
		}
	}
}

func TestWriteBundle_MatchesDirAndZipHash(t *testing.T) {
	dir := t.TempDir()
	artifacts := []Artifact{
		{RelPath: "nested/a.bin", Data: []byte{0, 1, 2, 3, 4}},
		{RelPath: "b.txt", Data: []byte("hello")},
	}
	dirSum, err := WriteBundleDir(filepath.Join(dir, "out"), artifacts, "SHA256SUMS")
	if err != nil {
		t.Fatalf("WriteBundleDir: %v", err)
	}
	zipSum, err := WriteBundleZip(filepath.Join(dir, "out.zip"), artifacts, "SHA256SUMS")
	if err != nil {
		t.Fatalf("WriteBundleZip: %v", err)
	}
	if dirSum.BundleHash != zipSum.BundleHash {
		t.Fatalf("BundleHash dir=%s zip=%s", dirSum.BundleHash, zipSum.BundleHash)
	}
}

func TestRejectsUnsafePaths(t *testing.T) {
	badPaths := []string{
		"",
		"   ",
		".",
		"..",
		"../escape.txt",
		"a/../../escape.txt",
		"/etc/passwd",
		`a\b.txt`,
		`..\escape.txt`,
		"C:/windows/system32/x",
		"dir/",
		"bad\x00name.txt",
	}

	dir := t.TempDir()
	for _, p := range badPaths {
		t.Run("artifact_"+p, func(t *testing.T) {
			if _, err := WriteBundleDir(filepath.Join(dir, "d"), []Artifact{{RelPath: p, Data: []byte("x")}}, "SHA256SUMS"); !errors.Is(err, safeio.ErrUnsafePath) {
				t.Fatalf("WriteBundleDir(%q) err = %v, want ErrUnsafePath", p, err)
			}
			if _, err := WriteBundleZip(filepath.Join(dir, "z.zip"), []Artifact{{RelPath: p, Data: []byte("x")}}, "SHA256SUMS"); !errors.Is(err, safeio.ErrUnsafePath) {
				t.Fatalf("WriteBundleZip(%q) err = %v, want ErrUnsafePath", p, err)
			}
		})
	}

	t.Run("unsafe_manifest_name", func(t *testing.T) {
		if _, err := WriteBundleDir(filepath.Join(dir, "dm"), []Artifact{{RelPath: "ok.txt", Data: []byte("x")}}, "../evil"); !errors.Is(err, safeio.ErrUnsafePath) {
			t.Fatalf("err = %v, want ErrUnsafePath", err)
		}
	})
	t.Run("unsafe_zip_path", func(t *testing.T) {
		if _, err := WriteBundleZip(dir+"/../evil.zip", []Artifact{{RelPath: "ok.txt", Data: []byte("x")}}, "SHA256SUMS"); !errors.Is(err, safeio.ErrUnsafePath) {
			t.Fatalf("err = %v, want ErrUnsafePath", err)
		}
	})
}

func TestRejectsHashMismatchAndDuplicates(t *testing.T) {
	dir := t.TempDir()
	if _, err := WriteBundleDir(filepath.Join(dir, "hm"), []Artifact{{RelPath: "a.txt", Data: []byte("good"), SHA256: "deadbeef"}}, "SHA256SUMS"); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("err = %v, want ErrHashMismatch", err)
	}
	if _, err := WriteBundleDir(filepath.Join(dir, "dup"), []Artifact{
		{RelPath: "a/b.txt", Data: []byte("1")},
		{RelPath: "a/./b.txt", Data: []byte("2")},
	}, "SHA256SUMS"); !errors.Is(err, ErrDuplicatePath) {
		t.Fatalf("err = %v, want ErrDuplicatePath", err)
	}
	if _, err := WriteBundleZip(filepath.Join(dir, "mdup.zip"), []Artifact{
		{RelPath: "SHA256SUMS", Data: []byte("1")},
	}, "SHA256SUMS"); !errors.Is(err, ErrDuplicatePath) {
		t.Fatalf("err = %v, want ErrDuplicatePath", err)
	}
}

func TestConcurrentWriteBundleZip_RaceClean(t *testing.T) {
	dir := t.TempDir()
	shared := []Artifact{
		{RelPath: "b.txt", Data: []byte("beta")},
		{RelPath: "a.txt", Data: []byte("alpha")},
	}

	const workers = 8
	hashes := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			p := filepath.Join(dir, "bundle-"+string(rune('a'+idx))+".zip")
			sum, err := WriteBundleZip(p, shared, "SHA256SUMS")
			hashes[idx] = sum.BundleHash
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if hashes[i] != hashes[0] {
			t.Fatalf("worker %d hash %s != %s", i, hashes[i], hashes[0])
		}
	}
}
