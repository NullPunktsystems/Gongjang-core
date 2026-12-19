package cadimport

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/cadexport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func buildBoxBinarySTLMM(minMM, maxMM math3d.Vec3) []byte {
	tris := boxTrianglesM(minMM, maxMM)
	var buf bytes.Buffer
	var hdr [80]byte
	copy(hdr[:], "KiCad PCB Keep-Out Reference")
	buf.Write(hdr[:])
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(tris)))
	for _, tr := range tris {
		var rec [50]byte
		put := func(off int, v math3d.Vec3) {
			binary.LittleEndian.PutUint32(rec[off+0:off+4], math.Float32bits(float32(v.X)))
			binary.LittleEndian.PutUint32(rec[off+4:off+8], math.Float32bits(float32(v.Y)))
			binary.LittleEndian.PutUint32(rec[off+8:off+12], math.Float32bits(float32(v.Z)))
		}
		put(0, tr.Normal)
		put(12, tr.A)
		put(24, tr.B)
		put(36, tr.C)
		buf.Write(rec[:])
	}
	return buf.Bytes()
}

func TestImportSTL_BinaryKeepOutAndASCIIKeepIn(t *testing.T) {
	t.Parallel()

	// 1. Binary STL Keep-Out (100x80x20 mm KiCad PCB + 0.5m X offset).
	binSTL := buildBoxBinarySTLMM(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 100, Y: 80, Z: 20})
	env, err := ImportSTLReferenceBytes(binSTL, ImportOptions{
		Name:      "KiCad FC PCB",
		Kind:      EnvelopeKeepOut,
		OffsetCAD: math3d.Vec3{X: 0.5, Y: -0.04, Z: 0.02},
	})
	if err != nil {
		t.Fatalf("ImportSTLReferenceBytes(binary): %v", err)
	}
	if env.Kind != EnvelopeKeepOut || env.SourceFormat != "stl_binary" || env.TriangleCnt != 12 {
		t.Fatalf("unexpected binary envelope metadata: %+v", env)
	}
	dims := env.Bounds.Dimensions()
	if math.Abs(dims.X-0.10) > 1e-5 || math.Abs(dims.Y-0.08) > 1e-5 || math.Abs(dims.Z-0.02) > 1e-5 {
		t.Fatalf("unexpected PCB dims in meters: %+v", dims)
	}
	if math.Abs(env.Bounds.Min.X-0.5) > 1e-5 {
		t.Fatalf("expected X offset 0.5m, got min.X=%.5f", env.Bounds.Min.X)
	}
	if !env.Bounds.ContainsPoint(math3d.Vec3{X: 0.55, Y: 0.0, Z: 0.03}) {
		t.Fatal("expected center point inside PCB keep-out bounds")
	}

	// 2. ASCII STL Keep-In payload bay (meters via UnitScaleM: 1.0).
	asciiSTL := []byte(`solid gimbal_bay
  facet normal 0 0 1
    outer loop
      vertex 0.0 0.0 0.0
      vertex 0.3 0.0 0.0
      vertex 0.3 0.2 0.15
    endloop
  endfacet
endsolid gimbal_bay
`)
	env2, err := ImportSTLReferenceBytes(asciiSTL, ImportOptions{
		Kind:       EnvelopeKeepIn,
		UnitScaleM: 1.0,
	})
	if err != nil {
		t.Fatalf("ImportSTLReferenceBytes(ascii): %v", err)
	}
	if env2.Kind != EnvelopeKeepIn || env2.SourceFormat != "stl_ascii" || env2.Name != "gimbal_bay" {
		t.Fatalf("unexpected ASCII envelope: %+v", env2)
	}
	if !env2.Bounds.IsFinite() || math.Abs(env2.Bounds.Max.X-0.3) > 1e-6 {
		t.Fatalf("unexpected ASCII bounds: %+v", env2.Bounds)
	}
}

func TestImportSTEP_KeepOutFileRoundTrip(t *testing.T) {
	t.Parallel()

	// Build a valid STEP AP242 box (200x150x120 mm camera gimbal keep-out).
	boxTris := cadexport.BoxTrianglesMM(math3d.Vec3{X: 0.1, Y: -0.075, Z: -0.06}, math3d.Vec3{X: 0.3, Y: 0.075, Z: 0.06})
	stpBytes, err := cadexport.ExportSTEPAP242(cadexport.Assembly{
		ID:   "GIMBAL_REF",
		Name: "Camera Gimbal",
		Parts: []cadexport.AssemblyPart{
			{ID: "gimbal_body", Name: "Gimbal Body", Triangles: boxTris},
		},
	}, cadexport.STEPPMIOptions{})
	if err != nil {
		t.Fatalf("ExportSTEPAP242: %v", err)
	}

	tmpPath := filepath.Join(t.TempDir(), "camera_gimbal.step")
	if err := os.WriteFile(tmpPath, stpBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	env, err := ImportReferenceFile(tmpPath, ImportOptions{Kind: EnvelopeKeepOut})
	if err != nil {
		t.Fatalf("ImportReferenceFile(.step): %v", err)
	}
	if env.SourceFormat != "step" || env.Kind != EnvelopeKeepOut || env.TriangleCnt < 12 {
		t.Fatalf("unexpected STEP envelope: %+v", env)
	}
	dims := env.Bounds.Dimensions()
	if math.Abs(dims.X-0.20) > 1e-3 || math.Abs(dims.Y-0.15) > 1e-3 || math.Abs(dims.Z-0.12) > 1e-3 {
		t.Fatalf("unexpected STEP gimbal dims: %+v", dims)
	}
}

func TestImportReference_MalformedAndSecurityGuards(t *testing.T) {
	t.Parallel()

	// Empty inputs
	if _, err := ImportSTLReferenceBytes(nil, ImportOptions{}); err == nil {
		t.Fatal("expected error on empty STL")
	}
	if _, err := ImportSTEPReferenceBytes(nil, ImportOptions{}); err == nil {
		t.Fatal("expected error on empty STEP")
	}

	// Truncated binary STL
	trunc := make([]byte, 100)
	binary.LittleEndian.PutUint32(trunc[80:84], 5)
	if _, err := ImportSTLReferenceBytes(trunc, ImportOptions{}); err == nil {
		t.Fatal("expected error on truncated binary STL")
	}

	// Binary STL with NaN vertex
	nanSTL := buildBoxBinarySTLMM(math3d.Vec3{}, math3d.Vec3{X: 10, Y: 10, Z: 10})
	binary.LittleEndian.PutUint32(nanSTL[84+12:84+16], math.Float32bits(float32(math.NaN())))
	if _, err := ImportSTLReferenceBytes(nanSTL, ImportOptions{}); err == nil {
		t.Fatal("expected error on NaN vertex in binary STL")
	}

	// ASCII STL with NaN vertex
	nanASCII := []byte("solid bad\nfacet normal 0 0 1\nouter loop\nvertex NaN 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid bad\n")
	if _, err := ImportSTLReferenceBytes(nanASCII, ImportOptions{}); err == nil {
		t.Fatal("expected error on NaN vertex in ASCII STL")
	}

	// Malformed STEP payload
	if _, err := ImportSTEPReferenceBytes([]byte("NOT-A-STEP-FILE"), ImportOptions{}); err == nil {
		t.Fatal("expected error on malformed STEP")
	}

	// Invalid EnvelopeKind
	validSTL := buildBoxBinarySTLMM(math3d.Vec3{}, math3d.Vec3{X: 10, Y: 10, Z: 10})
	if _, err := ImportSTLReferenceBytes(validSTL, ImportOptions{Kind: "invalid_kind"}); err == nil {
		t.Fatal("expected error on invalid EnvelopeKind")
	}

	// Oversized payload rejection
	oversized := make([]byte, MaxImportBytes+1)
	if _, err := ImportSTLReferenceBytes(oversized, ImportOptions{}); err == nil {
		t.Fatal("expected error on oversized STL payload")
	}

	// Path traversal & unsupported extension rejection
	if _, err := ImportReferenceFile("../escape.stl", ImportOptions{}); err == nil {
		t.Fatal("expected error on path traversal")
	}
	badExt := filepath.Join(t.TempDir(), "payload.exe")
	_ = os.WriteFile(badExt, validSTL, 0o600)
	if _, err := ImportReferenceFile(badExt, ImportOptions{}); err == nil {
		t.Fatal("expected error on unsupported file extension")
	}
}
