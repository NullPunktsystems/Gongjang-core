package cse

import (
	"encoding/json"
	"image"
	"math"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestSectionJSONBackwardCompatibilityAndSplineRoundTrip(t *testing.T) {
	legacyJSON := `{
		"station_x": 2.5,
		"width": 1.8,
		"height": 1.2,
		"contour_yz": [[0, 0.6], [-0.9, 0], [0, -0.6], [0.9, 0]]
	}`
	var legacy Section
	if err := json.Unmarshal([]byte(legacyJSON), &legacy); err != nil {
		t.Fatalf("unmarshal legacy section: %v", err)
	}
	if legacy.SmoothContour {
		t.Fatalf("expected legacy JSON to default SmoothContour=false")
	}
	if len(legacy.VertexMeta) != 0 {
		t.Fatalf("expected legacy JSON to have empty VertexMeta, got %d", len(legacy.VertexMeta))
	}
	pts := legacy.SampleContour(4)
	if len(pts) != 4 {
		t.Fatalf("expected 4 polyline points, got %d", len(pts))
	}
	for i, want := range legacy.ContourYZ {
		if math.Abs(pts[i][0]-want[0]) > 1e-9 || math.Abs(pts[i][1]-want[1]) > 1e-9 {
			t.Fatalf("vertex %d mismatch: got %v want %v", i, pts[i], want)
		}
	}

	// Round-trip smooth section with hard corner and explicit C1 tangents.
	sec := legacy.Clone()
	sec.SmoothContour = true
	sec = SetVertexHardCorner(sec, 1, true, true, false)
	sec = SetVertexTangent(sec, 0, true, -0.35, 0.0, false, true, false)

	raw, err := json.Marshal(sec)
	if err != nil {
		t.Fatalf("marshal spline section: %v", err)
	}
	var decoded Section
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal spline section: %v", err)
	}
	if !decoded.SmoothContour {
		t.Fatalf("expected SmoothContour=true after round-trip")
	}
	if len(decoded.VertexMeta) != len(sec.ContourYZ) {
		t.Fatalf("expected %d VertexMeta entries, got %d", len(sec.ContourYZ), len(decoded.VertexMeta))
	}
	if !decoded.VertexMeta[1].HardCorner || !decoded.VertexMeta[3].HardCorner {
		t.Fatalf("expected mirrored HardCorner on vertices 1 and 3, got %+v", decoded.VertexMeta)
	}
	if !decoded.VertexMeta[0].HasOutTangent || math.Abs(decoded.VertexMeta[0].TangentOut[0]+0.35) > 1e-9 {
		t.Fatalf("expected explicit TangentOut on vertex 0, got %+v", decoded.VertexMeta[0])
	}
}

func TestSampleContourSmoothVsSharpChines(t *testing.T) {
	// Diamond cross-section: top (0, 1), left (-1, 0), bottom (0, -1), right (1, 0).
	base := Section{
		StationX:      1.0,
		Width:         2.0,
		Height:        2.0,
		SmoothContour: true,
		ContourYZ: [][2]float64{
			{0, 1},
			{-1, 0},
			{0, -1},
			{1, 0},
		},
	}

	// All-smooth diamond should bulge outward beyond the linear chord (midpoint of
	// (0,1)->(-1,0) is (-0.5, 0.5), radius sqrt(0.5) ~ 0.707; smooth curve radius > 0.75).
	smoothPts, smoothFlags := base.SampleContourWithFlags(64)
	if len(smoothPts) != 64 || len(smoothFlags) != 64 {
		t.Fatalf("expected 64 sampled points, got %d/%d", len(smoothPts), len(smoothFlags))
	}
	maxMidR := 0.0
	for i, pt := range smoothPts {
		if math.IsNaN(pt[0]) || math.IsInf(pt[0], 0) || math.IsNaN(pt[1]) || math.IsInf(pt[1], 0) {
			t.Fatalf("non-finite sample at %d: %v", i, pt)
		}
		if smoothFlags[i] {
			t.Fatalf("unexpected hard corner flag at %d on all-smooth contour", i)
		}
		if pt[0] < -0.2 && pt[1] > 0.2 {
			r := math.Hypot(pt[0], pt[1])
			if r > maxMidR {
				maxMidR = r
			}
		}
	}
	if maxMidR <= 0.75 {
		t.Fatalf("expected smooth Bezier arc to bulge outward (r > 0.75), got %.4f", maxMidR)
	}

	// Make bottom chine segment (left -> bottom -> right) sharp corners (1, 2, 3).
	chined := base.Clone()
	chined = SetVertexHardCorner(chined, 1, true, true, false) // sets 1 and 3
	chined = SetVertexHardCorner(chined, 2, true, false, false)

	pts, flags := chined.SampleContourWithFlags(64)
	if len(pts) != 64 {
		t.Fatalf("expected 64 sampled points, got %d", len(pts))
	}

	// Verify every HardCorner control vertex appears verbatim with flag=true.
	hardCount := 0
	foundLeftChine := false
	foundRightChine := false
	foundBottomChine := false
	for i, pt := range pts {
		if flags[i] {
			hardCount++
			if math.Abs(pt[0]+1) < 1e-12 && math.Abs(pt[1]) < 1e-12 {
				foundLeftChine = true
			}
			if math.Abs(pt[0]-1) < 1e-12 && math.Abs(pt[1]) < 1e-12 {
				foundRightChine = true
			}
			if math.Abs(pt[0]) < 1e-12 && math.Abs(pt[1]+1) < 1e-12 {
				foundBottomChine = true
			}
		}
		// Any sample in the lower-left quadrant (between hard corners (-1,0) and (0,-1))
		// must lie strictly on the straight line y + z = -1.
		if pt[0] < -1e-6 && pt[1] < -1e-6 {
			errLine := math.Abs((pt[0] + pt[1]) + 1.0)
			if errLine > 1e-9 {
				t.Fatalf("hard-to-hard chine segment deviated from straight line at %v (err=%.3e)", pt, errLine)
			}
		}
	}
	if hardCount != 3 || !foundLeftChine || !foundRightChine || !foundBottomChine {
		t.Fatalf("expected exact 3 sharp chine vertices preserved, got count=%d left=%v right=%v bottom=%v",
			hardCount, foundLeftChine, foundRightChine, foundBottomChine)
	}
}

func TestSetVertexTangentC1AndMirrorSymmetry(t *testing.T) {
	// Symmetric 4-vertex closed loop.
	sec := Section{
		StationX:      0,
		Width:         2,
		Height:        2,
		SmoothContour: true,
		ContourYZ: [][2]float64{
			{0, 1},
			{-1, 0},
			{0, -1},
			{1, 0},
		},
	}

	// Pull outgoing tangent of vertex 3 (right, +Y) upward (+0.1, +0.4) with C1 + X-mirror.
	updated := SetVertexTangent(sec, 3, true, 0.1, 0.4, false, true, false)
	m3 := updated.VertexMeta[3]
	if !m3.HasOutTangent || !m3.HasInTangent {
		t.Fatalf("expected C1 tangent edit to set both out and in handles on v3: %+v", m3)
	}
	if math.Abs(m3.TangentIn[0]+0.1) > 1e-9 || math.Abs(m3.TangentIn[1]+0.4) > 1e-9 {
		t.Fatalf("expected C1 opposite handle (-0.1, -0.4), got %v", m3.TangentIn)
	}

	// X-mirror partner is vertex 1 (left, -Y). Because reflection reverses loop winding,
	// v3's outgoing (+0.1, +0.4) must map to v1's INCOMING (-0.1, +0.4).
	m1 := updated.VertexMeta[1]
	if !m1.HasInTangent || math.Abs(m1.TangentIn[0]+0.1) > 1e-9 || math.Abs(m1.TangentIn[1]-0.4) > 1e-9 {
		t.Fatalf("expected mirrored incoming tangent (-0.1, +0.4) on v1, got %+v", m1)
	}

	// Broken C1 (Alt drag) only updates the pulled side.
	broken := SetVertexTangent(sec, 3, true, 0.2, 0.5, true, false, false)
	if !broken.VertexMeta[3].HasOutTangent || broken.VertexMeta[3].HasInTangent {
		t.Fatalf("expected breakC1 to only set outgoing handle, got %+v", broken.VertexMeta[3])
	}

	// Reset reverts back to automatic Catmull-Rom.
	reset := ResetVertexTangents(updated, []int{3}, true, false)
	if reset.VertexMeta[3].HasOutTangent || reset.VertexMeta[3].HasInTangent ||
		reset.VertexMeta[1].HasOutTangent || reset.VertexMeta[1].HasInTangent {
		t.Fatalf("expected ResetVertexTangents to clear v3 and mirrored v1: %+v", reset.VertexMeta)
	}
}

func TestVertexMetaPreservedAcrossInsertAndDelete(t *testing.T) {
	sec := Section{
		StationX:      0,
		Width:         2,
		Height:        2,
		SmoothContour: true,
		ContourYZ: [][2]float64{
			{0, 1},
			{-1, 0},
			{0, -1},
			{1, 0},
		},
	}
	sec = SetVertexHardCorner(sec, 2, true, false, false)

	insertedSec, insertedIdx := InsertVertexOnEdge(sec, 0, 0.5, false, false)
	if len(insertedIdx) != 1 || len(insertedSec.ContourYZ) != 5 || len(insertedSec.VertexMeta) != 5 {
		t.Fatalf("expected 5 vertices and 5 VertexMeta after insert, got %d/%d",
			len(insertedSec.ContourYZ), len(insertedSec.VertexMeta))
	}
	// Original vertex 2 shifted to index 3 and must keep HardCorner=true.
	if !insertedSec.VertexMeta[3].HardCorner {
		t.Fatalf("expected HardCorner to shift to index 3 after insert, got %+v", insertedSec.VertexMeta)
	}

	// Delete the inserted vertex (index 1); vertex 2 must remain HardCorner.
	delSec, ok := DeleteVertices(insertedSec, []int{insertedIdx[0]})
	if !ok || len(delSec.ContourYZ) != 4 || len(delSec.VertexMeta) != 4 {
		t.Fatalf("expected 4 vertices/meta after delete, got ok=%v len=%d/%d",
			ok, len(delSec.ContourYZ), len(delSec.VertexMeta))
	}
	if !delSec.VertexMeta[2].HardCorner {
		t.Fatalf("expected HardCorner preserved at index 2 after delete, got %+v", delSec.VertexMeta)
	}
}

func TestSampleContourAdversarialNaNAndDegenerate(t *testing.T) {
	sec := Section{
		StationX:      0,
		Width:         2,
		Height:        2,
		SmoothContour: true,
		ContourYZ: [][2]float64{
			{0, 0},
			{0, 0},
			{math.NaN(), math.Inf(1)},
			{1, 0},
		},
		VertexMeta: []ContourVertexMeta{
			{HasOutTangent: true, TangentOut: [2]float64{math.NaN(), math.Inf(-1)}},
			{HardCorner: true},
			{},
			{},
		},
	}
	pts := SampleContour(sec, 32)
	if len(pts) != 32 {
		t.Fatalf("expected 32 points, got %d", len(pts))
	}
	for i, pt := range pts {
		if math.IsNaN(pt[0]) || math.IsInf(pt[0], 0) || math.IsNaN(pt[1]) || math.IsInf(pt[1], 0) {
			t.Fatalf("non-finite output at %d: %v", i, pt)
		}
	}
	y, z := EvaluatePoint(sec, math.Pi*0.25)
	if math.IsNaN(y) || math.IsInf(y, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		t.Fatalf("EvaluatePoint produced non-finite value: (%v, %v)", y, z)
	}
}

func TestEditorSplineControlsAndRender(t *testing.T) {
	ed := NewEditor(Config{Title: "Spline Test"}, Callbacks{})
	ed.SetSections([]Section{
		{StationX: 0, Width: 2.0, Height: 1.5, Shape: "ellipse"},
	}, 0)

	if !ed.ToggleSmoothContour() {
		t.Fatalf("expected ToggleSmoothContour to succeed")
	}
	if !ed.Sections()[0].SmoothContour || len(ed.Sections()[0].ContourYZ) < 3 {
		t.Fatalf("expected SmoothContour=true and materialized ContourYZ")
	}

	ed.SetSelectedVertices([]int{0})
	if !ed.ToggleSelectedHardCorner() {
		t.Fatalf("expected ToggleSelectedHardCorner to succeed")
	}
	if !ed.Sections()[0].VertexMeta[0].HardCorner {
		t.Fatalf("expected vertex 0 to be HardCorner")
	}

	// Render a full frame in Precision Dark with smooth contour + hard corner + tangent handles.
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(420, 760)),
	}
	dims := ed.Layout(gtx, th)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("expected non-zero editor dimensions, got %v", dims.Size)
	}
}
