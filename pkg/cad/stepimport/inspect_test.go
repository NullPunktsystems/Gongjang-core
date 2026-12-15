package stepimport

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectSTEPFileSecurityAndSummary(t *testing.T) {
	if _, err := InspectSTEPFile("../escape.step"); err == nil {
		t.Fatalf("expected path traversal error")
	}
	if _, err := InspectSTEPFile("bad\x00.step"); err == nil {
		t.Fatalf("expected NUL byte error")
	}
	if _, err := InspectSTEPFile("model.txt"); err == nil {
		t.Fatalf("expected unsupported extension error")
	}

	dir := t.TempDir()
	p := filepath.Join(dir, "box.step")
	stepData := []byte(`ISO-10303-21;
HEADER;
FILE_DESCRIPTION(('test'),'2;1');
FILE_NAME('box.step','2026-01-01T00:00:00',(''),(''),'','','');
FILE_SCHEMA(('AP242_MANAGED_MODEL_BASED_3D_ENGINEERING_MIM_LF'));
ENDSEC;
DATA;
#1 = CARTESIAN_POINT('p0',(0.0,0.0,0.0));
#2 = CARTESIAN_POINT('p1',(1000.0,500.0,250.0));
ENDSEC;
END-ISO-10303-21;
`)
	if err := os.WriteFile(p, stepData, 0o600); err != nil {
		t.Fatalf("write step: %v", err)
	}

	sum, err := InspectSTEPFile(p)
	if err != nil {
		t.Fatalf("InspectSTEPFile failed: %v", err)
	}
	if sum.PointCount != 2 || sum.DimensionsM[0] < 0.99 || sum.DimensionsM[1] < 0.49 || sum.DimensionsM[2] < 0.24 {
		t.Fatalf("unexpected STEP summary: %+v", sum)
	}

	// Leaf symlink must be rejected
	linkFile := filepath.Join(dir, "evil.step")
	if err := os.Symlink(p, linkFile); err == nil {
		if _, err := InspectSTEPFile(linkFile); err == nil {
			t.Fatalf("expected symlink STEP file to be rejected")
		}
	}

	// Symlink ancestor directory must be rejected
	linkDir := filepath.Join(dir, "linkdir")
	if err := os.Symlink(dir, linkDir); err == nil {
		if _, err := InspectSTEPFile(filepath.Join(linkDir, "box.step")); err == nil {
			t.Fatalf("expected symlink ancestor dir to be rejected")
		}
	}
}
