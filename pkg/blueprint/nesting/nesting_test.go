package nesting

import (
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func makeRectLoop(w, h float64) []math3d.Vec2 {
	return []math3d.Vec2{
		{X: 0, Y: 0},
		{X: w, Y: 0},
		{X: w, Y: h},
		{X: 0, Y: h},
	}
}

func makeTaperedProfile(length, maxH float64, nPerSide int) []math3d.Vec2 {
	pts := make([]math3d.Vec2, 0, 2*nPerSide)
	for i := 0; i < nPerSide; i++ {
		t := float64(i) / float64(nPerSide)
		x := t * length
		y := -0.5 * maxH * math.Sin(math.Pi*math.Sqrt(t))
		pts = append(pts, math3d.Vec2{X: x, Y: y})
	}
	for i := nPerSide; i >= 1; i-- {
		t := float64(i) / float64(nPerSide)
		x := t * length
		y := 0.5 * maxH * math.Sin(math.Pi*math.Sqrt(t))
		pts = append(pts, math3d.Vec2{X: x, Y: y})
	}
	return pts
}

func TestNestKitPartsDeterminismAndOverlapEquivalence(t *testing.T) {
	t.Parallel()

	parts := []KitPart2D{
		{ID: "RIB_A", Label: "RIB_A", Kind: PartRib, Quantity: 6, OuterLoop: makeTaperedProfile(180, 28, 16), GrainLock: GrainLock0Or180},
		{ID: "RIB_B", Label: "RIB_B", Kind: PartRib, Quantity: 6, OuterLoop: makeTaperedProfile(140, 22, 16), GrainLock: GrainLock0Or180},
		{ID: "BLK_1", Label: "BLK_1", Kind: PartBulkhead, Quantity: 4, OuterLoop: makeRectLoop(90, 70), GrainLock: GrainFree},
		{ID: "PLT_1", Label: "PLT_1", Kind: PartFormer, Quantity: 4, OuterLoop: makeRectLoop(120, 45), GrainLock: GrainLock0},
	}
	stock := StandardStockBirchPly600x300(0.20)

	plan1, err := NestKitParts(parts, stock)
	if err != nil {
		t.Fatalf("NestKitParts run 1: %v", err)
	}
	plan2, err := NestKitParts(parts, stock)
	if err != nil {
		t.Fatalf("NestKitParts run 2: %v", err)
	}
	if len(plan1.Placements) != 20 || len(plan2.Placements) != 20 {
		t.Fatalf("expected 20 placements, got %d and %d", len(plan1.Placements), len(plan2.Placements))
	}
	if len(plan1.Sheets) != len(plan2.Sheets) {
		t.Fatalf("sheet count non-deterministic: %d vs %d", len(plan1.Sheets), len(plan2.Sheets))
	}
	for i := range plan1.Placements {
		a, b := plan1.Placements[i], plan2.Placements[i]
		if a.InstanceID != b.InstanceID || a.SheetIndex != b.SheetIndex ||
			a.TranslationMM != b.TranslationMM || a.RotationDeg != b.RotationDeg {
			t.Fatalf("placement %d non-deterministic: %+v vs %+v", i, a, b)
		}
	}

	// Differential equivalence: polygonsOverlapOrTooCloseOffset must match PolygonsOverlapOrTooClose.
	polyA := makeTaperedProfile(120, 24, 12)
	polyB := makeTaperedProfile(120, 24, 12)
	edgesA := buildEdgeBoxes(polyA)
	edgesB := buildEdgeBoxes(polyB)
	minB, maxB := polygonAABB(polyB)
	for _, off := range []math3d.Vec2{
		{X: 0, Y: 0},
		{X: 121.0, Y: 0},
		{X: 123.0, Y: 0},
		{X: 0, Y: 25.5},
		{X: 0, Y: 27.5},
		{X: 60, Y: 10},
	} {
		transA := translateSlice2D(polyA, off)
		minA, maxA := polygonAABB(transA)
		want := PolygonsOverlapOrTooClose(transA, polyB, 2.0)
		got := polygonsOverlapOrTooCloseOffset(polyA, edgesA, off, minA, maxA, polyB, edgesB, minB, maxB, 2.0)
		if got != want {
			t.Fatalf("offset %v: fast=%v want=%v", off, got, want)
		}
	}
}

func TestNestKitPartsGuardsAndConcurrentRace(t *testing.T) {
	t.Parallel()

	stock := StandardStockBirchPly600x300(0.20)
	if plan, err := NestKitParts(nil, stock); err != nil || len(plan.Placements) != 0 {
		t.Fatalf("expected empty plan for nil parts, got plan=%+v err=%v", plan, err)
	}
	badStock := stock
	badStock.WidthMM = math.NaN()
	if _, err := NestKitParts([]KitPart2D{{ID: "P1", Quantity: 1, OuterLoop: makeRectLoop(50, 50)}}, badStock); err == nil {
		t.Fatal("expected error for NaN stock width")
	}

	parts := []KitPart2D{
		{ID: "P1", Label: "P1", Kind: PartRib, Quantity: 4, OuterLoop: makeTaperedProfile(150, 24, 12), GrainLock: GrainLock0Or180},
		{ID: "P2", Label: "P2", Kind: PartBulkhead, Quantity: 4, OuterLoop: makeRectLoop(80, 60), GrainLock: GrainFree},
	}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := NestKitParts(parts, stock); err != nil {
				t.Errorf("NestKitParts: %v", err)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkNestKitParts_24Parts(b *testing.B) {
	parts := []KitPart2D{
		{ID: "RIB_1", Label: "RIB_1", Kind: PartRib, Quantity: 8, OuterLoop: makeTaperedProfile(220, 32, 20), GrainLock: GrainLock0Or180},
		{ID: "RIB_2", Label: "RIB_2", Kind: PartRib, Quantity: 8, OuterLoop: makeTaperedProfile(160, 24, 20), GrainLock: GrainLock0Or180},
		{ID: "BLK_1", Label: "BLK_1", Kind: PartBulkhead, Quantity: 4, OuterLoop: makeRectLoop(110, 80), GrainLock: GrainFree},
		{ID: "FRM_1", Label: "FRM_1", Kind: PartFormer, Quantity: 4, OuterLoop: makeRectLoop(130, 50), GrainLock: GrainLock0},
	}
	stock := StandardStockBirchPly600x300(0.25)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NestKitParts(parts, stock); err != nil {
			b.Fatal(err)
		}
	}
}
