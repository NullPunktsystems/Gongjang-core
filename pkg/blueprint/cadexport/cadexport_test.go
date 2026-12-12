package cadexport

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestAllCADExporters(t *testing.T) {
	part := AssemblyPart{
		ID:       "SKIN_01",
		Name:     "Upper Panel",
		HasNURBS: true,
		ControlNet: [2][4]math3d.Vec3{
			{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
			{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
		},
		Triangles: []Triangle{
			{A: math3d.Vec3{X: 0, Y: 0, Z: 0}, B: math3d.Vec3{X: 100, Y: 0, Z: 0}, C: math3d.Vec3{X: 0, Y: 100, Z: 0}},
		},
		Contours2D: [][]math3d.Vec2{
			{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 100, Y: 50}, {X: 0, Y: 50}},
		},
	}
	assy := Assembly{
		ID:           "GJ-ASSY-01",
		Name:         "Demo Structure",
		Revision:     "A",
		MaterialSpec: "AL 7075-T651",
		ProfileTolMM: 0.20,
		Parts:        []AssemblyPart{part},
	}

	stp, err := ExportSTEPAP242(assy, STEPPMIOptions{IncludePMI: true, ProvenanceHash: "sha256:abc"})
	if err != nil || !strings.Contains(string(stp), "B_SPLINE_SURFACE_WITH_KNOTS") || !strings.Contains(string(stp), "SURFACE_PROFILE_TOLERANCE") {
		t.Fatalf("ExportSTEPAP242 failed: err=%v", err)
	}

	igs, err := ExportIGES(assy)
	if err != nil || !strings.Contains(string(igs), "128,1,1,1,1") {
		t.Fatalf("ExportIGES failed: err=%v", err)
	}

	stl, err := ExportSTL("Demo", part.Triangles)
	if err != nil || len(stl) != 84+50 || binary.LittleEndian.Uint32(stl[80:84]) != 1 {
		t.Fatalf("ExportSTL failed: len=%d err=%v", len(stl), err)
	}

	obj, err := ExportOBJ("SKIN_01", part.Triangles)
	if err != nil || !strings.Contains(string(obj), "f 1 2 3") {
		t.Fatalf("ExportOBJ failed: err=%v", err)
	}

	tmf, err := Export3MF("Demo", part.Triangles, map[string]string{"Material": "AL7075"})
	if err != nil {
		t.Fatalf("Export3MF failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(tmf), int64(len(tmf)))
	if err != nil || len(zr.File) != 3 {
		t.Fatalf("invalid 3MF zip: files=%d err=%v", len(zr.File), err)
	}

	dxf, err := ExportDXF("CUT_PROFILE", part.Contours2D)
	if err != nil || !strings.Contains(string(dxf), "POLYLINE") || !strings.Contains(string(dxf), "EOF") {
		t.Fatalf("ExportDXF failed: err=%v", err)
	}
}
