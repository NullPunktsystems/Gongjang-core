package scene

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeUnitBoxPart(id string, shift math3d.Vec3) GhostPartInput {
	verts := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: 0, Y: 1, Z: 1},
	}
	for i := range verts {
		verts[i] = verts[i].Add(shift)
	}
	tris := [][3]uint32{
		{0, 1, 2}, {0, 2, 3}, {4, 5, 6}, {4, 6, 7},
		{0, 1, 5}, {0, 5, 4}, {2, 3, 7}, {2, 7, 6},
	}
	return GhostPartInput{ID: id, Category: "part", Verts: verts, Tris: tris}
}

func TestBuildGhostOverlayAddedRemovedModified(t *testing.T) {
	partsA := []GhostPartInput{
		makeUnitBoxPart("frame", math3d.Vec3{}),
		makeUnitBoxPart("removed_bracket", math3d.Vec3{X: 2}),
	}
	partsB := []GhostPartInput{
		makeUnitBoxPart("frame", math3d.Vec3{X: 0.25}),
		makeUnitBoxPart("added_sensor", math3d.Vec3{Y: 2}),
	}

	ov := BuildGhostOverlay(partsA, partsB, nil, 1e-6)
	if ov.BaselineGhostMesh.VertexCount() != 16 || ov.CandidateMesh.VertexCount() != 16 {
		t.Fatalf("unexpected vertex counts: base=%d cand=%d", ov.BaselineGhostMesh.VertexCount(), ov.CandidateMesh.VertexCount())
	}
	if len(ov.ChangedPartIDs) != 3 {
		t.Fatalf("expected 3 changed parts, got %v", ov.ChangedPartIDs)
	}
	for _, d := range ov.Parts {
		if d.ID == "frame" && (d.Kind != GhostChangeModified || math.Abs(d.MaxVertexDispM-0.25) > 1e-9) {
			t.Fatalf("unexpected frame delta: %+v", d)
		}
	}
}

func BenchmarkBuildGhostOverlay_16Parts(b *testing.B) {
	partsA := make([]GhostPartInput, 16)
	partsB := make([]GhostPartInput, 16)
	for i := range 16 {
		id := "p" + string(rune('a'+i))
		partsA[i] = makeUnitBoxPart(id, math3d.Vec3{X: float64(i)})
		partsB[i] = makeUnitBoxPart(id, math3d.Vec3{X: float64(i) + 0.05})
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ov := BuildGhostOverlay(partsA, partsB, nil, 1e-6)
		if len(ov.ChangedPartIDs) != 16 {
			b.Fatal("expected 16 changed parts")
		}
	}
}
