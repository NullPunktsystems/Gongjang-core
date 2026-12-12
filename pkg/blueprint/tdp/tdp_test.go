package tdp

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

func TestBuildDeterministicZIPRejectsZipSlipAndManifestInjection(t *testing.T) {
	badKeys := []string{
		"../evil.txt",
		"a/../../evil.txt",
		"/etc/passwd",
		"foo\\bar.txt",
		"01_CAD/part.step\n0000000000000000000000000000000000000000000000000000000000000000  fake.txt",
		"01_CAD/part\r.step",
		"01_CAD/part\x00.step",
		"00_MANIFEST/TDP_MANIFEST.json",
		"00_MANIFEST/SHA256SUMS.txt",
		"00_MANIFEST",
		"",
		".",
	}

	for _, k := range badKeys {
		_, err := BuildDeterministicZIP("ac-1", "rev-1", "prov-1", standards.ReleasePreliminary, 0, 0, map[string][]byte{
			k: []byte("payload"),
		}, nil)
		if err == nil {
			t.Errorf("BuildDeterministicZIP accepted unsafe key %q", k)
		}
	}

	// Valid payload must still succeed.
	res, err := BuildDeterministicZIP("ac-1", "rev-1", "prov-1", standards.ReleasePreliminary, 0, 0, map[string][]byte{
		"01_CAD/wing.step": []byte("ISO-10303-21;"),
	}, nil)
	if err != nil {
		t.Fatalf("valid BuildDeterministicZIP failed: %v", err)
	}
	if len(res.ArchiveBytes) == 0 || res.Manifest.FileCount != 1 {
		t.Fatalf("unexpected bundle result: len=%d count=%d", len(res.ArchiveBytes), res.Manifest.FileCount)
	}
}

func TestAppendToDeterministicZIP(t *testing.T) {
	base, err := BuildDeterministicZIP("ac-1", "rev-1", "prov-1", standards.ReleaseProduction, 0, 0, map[string][]byte{
		"01_DRAWINGS_PDF/SET01.pdf": []byte("%PDF-1.4"),
	}, nil)
	if err != nil {
		t.Fatalf("BuildDeterministicZIP: %v", err)
	}

	extra := map[string][]byte{
		"02_DRAWINGS_DXF/PART-FUS-01.svg": []byte("<svg/>"),
	}
	merged1, err := AppendToDeterministicZIP(base, extra, nil)
	if err != nil {
		t.Fatalf("AppendToDeterministicZIP run 1: %v", err)
	}
	merged2, err := AppendToDeterministicZIP(base, extra, nil)
	if err != nil {
		t.Fatalf("AppendToDeterministicZIP run 2: %v", err)
	}
	if merged1.ArchiveSHA != merged2.ArchiveSHA {
		t.Fatalf("merged archive not deterministic: %s != %s", merged1.ArchiveSHA, merged2.ArchiveSHA)
	}
	if merged1.Manifest.FileCount != 2 {
		t.Fatalf("expected FileCount=2, got %d", merged1.Manifest.FileCount)
	}

	if _, err := AppendToDeterministicZIP(base, map[string][]byte{"../escape.svg": []byte("bad")}, nil); err == nil {
		t.Error("AppendToDeterministicZIP accepted zip-slip path")
	}
}
