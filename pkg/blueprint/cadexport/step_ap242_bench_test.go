package cadexport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"runtime"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// makeUVSphereTriangles builds a closed watertight UV-sphere triangle mesh
// with 2 * stacks * slices triangles (e.g. 40x50 = 4,000 triangles).
func makeUVSphereTriangles(radius float64, stacks, slices int) []Triangle {
	ring := func(i, j int) math3d.Vec3 {
		phi := math.Pi * float64(i) / float64(stacks)
		theta := 2.0 * math.Pi * float64(j%slices) / float64(slices)
		sp := math.Sin(phi)
		return math3d.Vec3{
			X: radius * sp * math.Cos(theta),
			Y: radius * sp * math.Sin(theta),
			Z: radius * math.Cos(phi),
		}
	}
	tris := make([]Triangle, 0, 2*stacks*slices)
	north := math3d.Vec3{Z: radius}
	south := math3d.Vec3{Z: -radius}
	for i := 0; i < stacks; i++ {
		for j := 0; j < slices; j++ {
			if i == 0 {
				tris = append(tris, Triangle{A: north, B: ring(1, j), C: ring(1, j+1)})
			} else if i == stacks-1 {
				tris = append(tris, Triangle{A: south, B: ring(stacks-1, j+1), C: ring(stacks-1, j)})
			} else {
				p00 := ring(i, j)
				p10 := ring(i+1, j)
				p11 := ring(i+1, j+1)
				p01 := ring(i, j+1)
				tris = append(tris, Triangle{A: p00, B: p10, C: p11})
				tris = append(tris, Triangle{A: p00, B: p11, C: p01})
			}
		}
	}
	return tris
}

func makeSTEPParityAssembly() (Assembly, STEPPMIOptions) {
	boxInverted := makeBoxTriangles(123.456789, 54.321098, 19.876543, true)
	boxInverted = append(boxInverted, Triangle{
		A: math3d.Vec3{X: 1, Y: 1, Z: 1},
		B: math3d.Vec3{X: 1, Y: 1, Z: 1},
		C: math3d.Vec3{X: 2, Y: 1, Z: 1},
	})
	openPatch := []Triangle{
		{
			A: math3d.Vec3{X: -1e-16, Y: 0.1234567890123, Z: 10.5},
			B: math3d.Vec3{X: 42.25, Y: -3.5, Z: 10.5},
			C: math3d.Vec3{X: 0, Y: 25.0, Z: 11.25},
		},
		{
			A: math3d.Vec3{X: 42.25, Y: -3.5, Z: 10.5},
			B: math3d.Vec3{X: 42.25, Y: 25.0, Z: 11.25},
			C: math3d.Vec3{X: 0, Y: 25.0, Z: 11.25},
		},
	}
	nurbsNet := [2][4]math3d.Vec3{
		{{X: 0, Y: 0, Z: 0}, {X: 100, Y: 0, Z: 20}, {X: 250, Y: 0, Z: 10}, {X: 400, Y: 0, Z: 0}},
		{{X: 50, Y: 500, Z: 0}, {X: 150, Y: 500, Z: 15}, {X: 260, Y: 500, Z: 8}, {X: 380, Y: 500, Z: 0}},
	}
	sphere := makeUVSphereTriangles(250.0, 10, 12)
	assy := Assembly{
		ID:           "PARITY'ASSY\\01",
		Name:         "Bit-Identical Parity Test",
		Revision:     "B",
		MaterialSpec: "TI-6AL-4V AMS 4911",
		ProfileTolMM: 0.125,
		Parts: []AssemblyPart{
			{ID: "BOX_INV", Name: "Inverted Box", Triangles: boxInverted},
			{ID: "OPEN_SKIN", Name: "Open Skin", Triangles: openPatch},
			{ID: "NURBS_PANEL", Name: "NURBS Panel", HasNURBS: true, ControlNet: nurbsNet},
			{ID: "SPHERE_SOLID", Name: "Closed Sphere", Triangles: sphere},
		},
	}
	opts := STEPPMIOptions{
		IncludePMI:               true,
		IncludeInternalStructure: true,
		ProvenanceHash:           "sha256:deadbeef01234567",
	}
	return assy, opts
}

func TestExportSTEPAP242_BitIdenticalGoldenSHA256(t *testing.T) {
	t.Parallel()
	const (
		wantBytes  = 195332
		wantSHA256 = "d676cd24de49dde19ea1d8ef047a503c69cdcd90e149ab5bdce0cc5aadad9e0d"
	)
	assy, opts := makeSTEPParityAssembly()
	got, err := ExportSTEPAP242(assy, opts)
	if err != nil {
		t.Fatalf("ExportSTEPAP242 failed: %v", err)
	}
	sum := sha256.Sum256(got)
	gotHex := hex.EncodeToString(sum[:])
	if len(got) != wantBytes || gotHex != wantSHA256 {
		t.Fatalf("bit-identical STEP AP242 mismatch: got (%d bytes, %s), want (%d bytes, %s)",
			len(got), gotHex, wantBytes, wantSHA256)
	}
}

func TestExportSTEPAP242_ParallelMatchesSerialBitIdentical(t *testing.T) {
	tris := makeUVSphereTriangles(300.0, 24, 28) // > 512 tris to engage parallel emitter
	assy := Assembly{
		ID:           "PAR_SER_CHECK",
		Name:         "Parallel vs Serial Parity",
		Revision:     "A",
		MaterialSpec: "AL 7075-T651",
		ProfileTolMM: 0.25,
		Parts: []AssemblyPart{
			{ID: "SPHERE_1K", Name: "Sphere", Triangles: tris},
		},
	}
	opts := STEPPMIOptions{IncludePMI: true, ProvenanceHash: "sha256:parity"}

	prev := runtime.GOMAXPROCS(1)
	serialOut, err := ExportSTEPAP242(assy, opts)
	runtime.GOMAXPROCS(prev)
	if err != nil {
		t.Fatalf("serial ExportSTEPAP242 failed: %v", err)
	}

	if runtime.GOMAXPROCS(0) < 2 {
		runtime.GOMAXPROCS(4)
		defer runtime.GOMAXPROCS(prev)
	}
	parOut, err := ExportSTEPAP242(assy, opts)
	if err != nil {
		t.Fatalf("parallel ExportSTEPAP242 failed: %v", err)
	}
	if !bytes.Equal(serialOut, parOut) {
		t.Fatalf("parallel STEP AP242 output differs from serial (serial=%d bytes, parallel=%d bytes)",
			len(serialOut), len(parOut))
	}
}

func BenchmarkExportSTEPAP242_4000Tris(b *testing.B) {
	tris := makeUVSphereTriangles(500.0, 40, 50)
	assy := Assembly{
		ID:           "BENCH_ASSY",
		Name:         "Benchmark 4k Mesh",
		Revision:     "A",
		MaterialSpec: "AL 7075-T651",
		ProfileTolMM: 0.25,
		Parts: []AssemblyPart{
			{ID: "FUSE_MESH", Name: "Fuselage", Triangles: tris},
		},
	}
	opts := STEPPMIOptions{IncludePMI: true, ProvenanceHash: "sha256:bench"}
	b.ReportAllocs()
	b.ResetTimer()
	var totalBytes int
	for i := 0; i < b.N; i++ {
		out, err := ExportSTEPAP242(assy, opts)
		if err != nil {
			b.Fatal(err)
		}
		totalBytes = len(out)
	}
	b.ReportMetric(float64(totalBytes)/float64(len(tris)), "bytes/tri")
}
