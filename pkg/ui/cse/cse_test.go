package cse

import (
	"image"
	"math"
	"sync"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestEvaluatePointShapes(t *testing.T) {
	cases := []struct {
		name  string
		sec   Section
		theta float64
		wantY float64
		wantZ float64
	}{
		{
			name:  "ellipse right",
			sec:   Section{Width: 2.0, Height: 1.6, Shape: "ellipse"},
			theta: 0,
			wantY: 1.0,
			wantZ: 0,
		},
		{
			name:  "ellipse top",
			sec:   Section{Width: 2.0, Height: 1.6, Shape: "ellipse"},
			theta: math.Pi * 0.5,
			wantY: 0,
			wantZ: 0.8,
		},
		{
			name:  "chine top",
			sec:   Section{Width: 2.4, Height: 1.2, Shape: "chine", ExpTop: 2.2, ExpBot: 1.6},
			theta: math.Pi * 0.5,
			wantY: 0,
			wantZ: 0.6,
		},
		{
			name:  "superellipse offset",
			sec:   Section{Width: 2.0, Height: 2.0, OffsetY: 0.25, Shape: "superellipse", ExpTop: 4.0, ExpBot: 4.0},
			theta: 0,
			wantY: 1.25,
			wantZ: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y, z := EvaluatePoint(tc.sec, tc.theta)
			if math.Abs(y-tc.wantY) > 1e-6 || math.Abs(z-tc.wantZ) > 1e-6 {
				t.Fatalf("got (%.6f, %.6f), want (%.6f, %.6f)", y, z, tc.wantY, tc.wantZ)
			}
		})
	}
}

func TestVertexDragMirroring(t *testing.T) {
	sec := Section{Width: 2.0, Height: 1.6, Shape: "ellipse"}
	pts := ContourPoints(sec, DefaultVertexCount)
	if len(pts) != DefaultVertexCount {
		t.Fatalf("got %d contour points, want %d", len(pts), DefaultVertexCount)
	}

	// Vertex 2 is at 45 deg (+Y, +Z); its X-mirror is at 135 deg (-Y, +Z),
	// Y-mirror at 315 deg (+Y, -Z), and XY-mirror at 225 deg (-Y, -Z).
	partners := CaptureMirrorPartners(pts, 2)
	if partners.XIdx < 0 || partners.YIdx < 0 || partners.XYIdx < 0 {
		t.Fatalf("expected all mirror partners for quadrant vertex, got %+v", partners)
	}

	updated := ApplyVertexDrag(sec, 2, 1.35, 0.95, true, true, &partners)
	got := updated.ContourYZ
	if math.Abs(got[2][0]-1.35) > 1e-6 || math.Abs(got[2][1]-0.95) > 1e-6 {
		t.Fatalf("dragged vertex mismatch: %+v", got[2])
	}
	if math.Abs(got[partners.XIdx][0]+1.35) > 1e-6 || math.Abs(got[partners.XIdx][1]-0.95) > 1e-6 {
		t.Fatalf("X-mirror mismatch: %+v", got[partners.XIdx])
	}
	if math.Abs(got[partners.YIdx][0]-1.35) > 1e-6 || math.Abs(got[partners.YIdx][1]+0.95) > 1e-6 {
		t.Fatalf("Y-mirror mismatch: %+v", got[partners.YIdx])
	}
	if math.Abs(got[partners.XYIdx][0]+1.35) > 1e-6 || math.Abs(got[partners.XYIdx][1]+0.95) > 1e-6 {
		t.Fatalf("XY-mirror mismatch: %+v", got[partners.XYIdx])
	}

	// Top centerline vertex (index 4, theta=pi/2) must stay locked to Y=0 when X-mirror is active.
	topPartners := CaptureMirrorPartners(pts, 4)
	if !topPartners.IsCenterY {
		t.Fatalf("expected vertex 4 to be on Y=0 centerline")
	}
	locked := ApplyVertexDrag(sec, 4, 0.42, 1.10, true, false, &topPartners)
	if math.Abs(locked.ContourYZ[4][0]) > 1e-9 || math.Abs(locked.ContourYZ[4][1]-1.10) > 1e-6 {
		t.Fatalf("centerline lock failed: %+v", locked.ContourYZ[4])
	}

	// Alt-bypass (xMirror=false) frees both single vertex and centerline.
	free := ApplyVertexDrag(sec, 2, 1.35, 0.95, false, false, &partners)
	if math.Abs(free.ContourYZ[partners.XIdx][0]-pts[partners.XIdx][0]) > 1e-6 {
		t.Fatalf("expected X-mirror partner unchanged when xMirror=false, got %v vs %v", free.ContourYZ[partners.XIdx], pts[partners.XIdx])
	}
}

func TestMultiVertexDragRigidBilateralAndUnilateralMirror(t *testing.T) {
	sec := Section{Width: 2.0, Height: 1.6, Shape: "ellipse"}
	pts := ContourPoints(sec, 32)
	partners := make(map[int]MirrorPartners, len(pts))
	for i := range pts {
		partners[i] = CaptureMirrorPartners(pts, i)
	}

	t.Run("rigid translation without mirror moves all selected identically", func(t *testing.T) {
		sel := []int{1, 2, 3, 5}
		anchor := 2
		dy, dz := 0.22, -0.31
		got := ApplyMultiVertexDrag(sec, anchor, sel, pts, pts[anchor][0]+dy, pts[anchor][1]+dz, false, false, partners)
		selSet := map[int]bool{1: true, 2: true, 3: true, 5: true}
		for i := range pts {
			if selSet[i] {
				if math.Abs(got.ContourYZ[i][0]-(pts[i][0]+dy)) > 1e-6 || math.Abs(got.ContourYZ[i][1]-(pts[i][1]+dz)) > 1e-6 {
					t.Fatalf("selected vert %d got %v, want (%v,%v)", i, got.ContourYZ[i], pts[i][0]+dy, pts[i][1]+dz)
				}
			} else if got.ContourYZ[i] != pts[i] {
				t.Fatalf("unselected vert %d moved unexpectedly: got %v want %v", i, got.ContourYZ[i], pts[i])
			}
		}
	})

	t.Run("bilateral selection translates downward cleanly with zero mirror fight", func(t *testing.T) {
		// Top centerline (8 in 32-vert circle is theta=pi/2) + symmetric left/right neighbors (6,7,9,10)
		// plus lower bilateral vertices (0, 16).
		sel := []int{6, 7, 8, 9, 10}
		anchor := 8
		dz := -0.35
		// Dragging centerline vertex with xMirror=true: Y stays 0 on anchor & centerline,
		// so dy=0 and all bilateral vertices translate cleanly by (0, dz) without overwriting each other.
		got := ApplyMultiVertexDrag(sec, anchor, sel, pts, 0.40, pts[anchor][1]+dz, true, false, partners)
		for _, idx := range sel {
			wantY := pts[idx][0]
			wantZ := pts[idx][1] + dz
			if math.Abs(got.ContourYZ[idx][0]-wantY) > 1e-6 || math.Abs(got.ContourYZ[idx][1]-wantZ) > 1e-6 {
				t.Fatalf("bilateral vert %d got %v, want (%.6f, %.6f)", idx, got.ContourYZ[idx], wantY, wantZ)
			}
		}
	})

	t.Run("unilateral selection mirrors unselected opposite partners cleanly", func(t *testing.T) {
		// Right-upper quadrant only: indices 2, 3, 4
		sel := []int{2, 3, 4}
		anchor := 3
		dy, dz := 0.18, -0.24
		got := ApplyMultiVertexDrag(sec, anchor, sel, pts, pts[anchor][0]+dy, pts[anchor][1]+dz, true, false, partners)
		for _, idx := range sel {
			wantY := pts[idx][0] + dy
			wantZ := pts[idx][1] + dz
			if math.Abs(got.ContourYZ[idx][0]-wantY) > 1e-6 || math.Abs(got.ContourYZ[idx][1]-wantZ) > 1e-6 {
				t.Fatalf("selected vert %d got %v, want (%.6f, %.6f)", idx, got.ContourYZ[idx], wantY, wantZ)
			}
			xPartner := partners[idx].XIdx
			if xPartner < 0 {
				t.Fatalf("expected X partner for vert %d", idx)
			}
			if math.Abs(got.ContourYZ[xPartner][0]+wantY) > 1e-6 || math.Abs(got.ContourYZ[xPartner][1]-wantZ) > 1e-6 {
				t.Fatalf("mirrored partner %d of %d got %v, want (%.6f, %.6f)", xPartner, idx, got.ContourYZ[xPartner], -wantY, wantZ)
			}
		}
	})
}

func TestStraightenMergeNudgeAndBlend(t *testing.T) {
	sec := Section{Width: 2.0, Height: 2.0, Shape: "ellipse"}

	straight := StraightenVertices(sec, []int{0, 1, 2, 3, 4})
	p0 := straight.ContourYZ[0]
	p4 := straight.ContourYZ[4]
	p2 := straight.ContourYZ[2]
	midY := 0.5 * (p0[0] + p4[0])
	midZ := 0.5 * (p0[1] + p4[1])
	if math.Abs(p2[0]-midY) > 1e-6 || math.Abs(p2[1]-midZ) > 1e-6 {
		t.Fatalf("straightened midpoint (%.4f, %.4f) != expected (%.4f, %.4f)", p2[0], p2[1], midY, midZ)
	}

	merged := MergeVertices(sec, []int{1, 2, 3})
	if merged.ContourYZ[2] != merged.ContourYZ[1] || merged.ContourYZ[3] != merged.ContourYZ[1] {
		t.Fatalf("merge did not collapse vertices to anchor: %v %v %v", merged.ContourYZ[1], merged.ContourYZ[2], merged.ContourYZ[3])
	}

	nudged := NudgeVertices(sec, []int{0}, 0.1, -0.2)
	origPts := ContourPoints(sec, DefaultVertexCount)
	if math.Abs(nudged.ContourYZ[0][0]-(origPts[0][0]+0.1)) > 1e-6 ||
		math.Abs(nudged.ContourYZ[0][1]-(origPts[0][1]-0.2)) > 1e-6 {
		t.Fatalf("nudge delta mismatch: got %v, orig %v", nudged.ContourYZ[0], origPts[0])
	}

	target := PresetSection(sec, PresetSquare, nil)
	blended := BlendSection(sec, target, 1.0)
	if len(blended.ContourYZ) != DefaultVertexCount {
		t.Fatalf("blended contour len = %d, want %d", len(blended.ContourYZ), DefaultVertexCount)
	}
	if blended.Width < 1.5 || blended.Height < 1.5 {
		t.Fatalf("unexpected blended bounds: W=%.2f H=%.2f", blended.Width, blended.Height)
	}
}

func TestSortSectionsTracksActive(t *testing.T) {
	secs := []Section{
		{StationX: 5.0, Width: 1.0, Height: 1.0},
		{StationX: 1.0, Width: 0.5, Height: 0.5},
		{StationX: 3.0, Width: 1.2, Height: 1.2},
	}
	nextActive := SortSections(secs, 0)
	if nextActive != 2 {
		t.Fatalf("got active=%d, want 2", nextActive)
	}
	if secs[0].StationX != 1.0 || secs[1].StationX != 3.0 || secs[2].StationX != 5.0 {
		t.Fatalf("sections not sorted monotonically: %+v", secs)
	}
}

func TestEditorHeadlessLayoutDarkAndLight(t *testing.T) {
	var commitCount int
	ed := NewEditor(Config{
		Title:               "Hull Frame Editor",
		StationEndLabels:    [3]string{"BOW", "MID", "STERN"},
		ShowClose:           true,
		ShowTopologyActions: true,
	}, Callbacks{
		OnCommit: func(_ int, _ Section, _ string) {
			commitCount++
		},
	})

	if ed.ID() != "cross_section_editor" || ed.Title() != "Hull Frame Editor" {
		t.Fatalf("unexpected panel metadata: id=%q title=%q", ed.ID(), ed.Title())
	}

	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:    &ops,
		Source: router.Source(),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{
			Min: image.Pt(320, 640),
			Max: image.Pt(360, 800),
		},
	}

	// Render empty state.
	dims := ed.Layout(gtx, th)
	if dims.Size.X <= 0 || dims.Size.Y <= 0 {
		t.Fatalf("empty editor layout returned zero dimensions: %v", dims.Size)
	}

	// Load multi-station body (closed + open half-shell) and render in dark and light themes.
	ed.SetSections([]Section{
		{StationX: 0.0, Width: 0.6, Height: 0.5, Shape: "ellipse", PanelMaterial: "default"},
		{StationX: 2.5, Width: 1.8, Height: 1.4, Shape: "chine", ExpTop: 2.2, ExpBot: 1.6, PanelMaterial: "glass"},
		{StationX: 5.0, Width: 1.5, Height: 1.1, Shape: "superellipse", OpenLoop: true, OpenArcStartDeg: 180, OpenArcEndDeg: 360, PanelMaterial: "hole"},
	}, 1)

	for _, dark := range []bool{true, false} {
		if th.Dark != dark {
			th.ToggleTheme()
		}
		ops.Reset()
		dims = ed.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("dark=%v layout returned zero dimensions: %v", dark, dims.Size)
		}
	}

	ed.SetActiveStation(2)
	if ed.ActiveStation() != 2 {
		t.Fatalf("active station = %d, want 2", ed.ActiveStation())
	}
	ops.Reset()
	ed.Layout(gtx, th)
	_ = commitCount
}

func TestContourMathConcurrentRace(t *testing.T) {
	base := Section{Width: 2.2, Height: 1.6, Shape: "chine", ExpTop: 2.2, ExpBot: 1.6}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				sec := base.Clone()
				pts := ContourPoints(sec, DefaultVertexCount)
				mp := CaptureMirrorPartners(pts, (id+i)%len(pts))
				sec = ApplyVertexDrag(sec, (id+i)%len(pts), 0.7+0.01*float64(i), 0.4, true, false, &mp)
				sec = StraightenVertices(sec, []int{0, 1, 2})
				sec = MergeVertices(sec, []int{3, 4})
				target := PresetSection(sec, PresetSuperellipse, nil)
				sec = BlendSection(sec, target, 0.35)
				_, _ = EvaluatePoint(sec, 0.75)
			}
		}(g)
	}
	wg.Wait()
}

func TestBlendSectionPreservesZeroDegAlignmentAndNoDoubleRotate(t *testing.T) {
	// An anisotropic ellipse (W=4.0, H=1.0) blended toward its own PresetCircle
	// target must preserve theta=0 at (+2.0, 0.0) without a 90-degree twist.
	sec := Section{Width: 4.0, Height: 1.0, Shape: "ellipse"}
	target := PresetSection(sec, PresetCircle, nil)
	blended := BlendSection(sec, target, 0.5)
	if len(blended.ContourYZ) != DefaultVertexCount {
		t.Fatalf("blended len = %d, want %d", len(blended.ContourYZ), DefaultVertexCount)
	}
	if math.Abs(blended.ContourYZ[0][0]-2.0) > 1e-6 || math.Abs(blended.ContourYZ[0][1]) > 1e-6 {
		t.Fatalf("BlendSection twisted vertex 0: got (%.6f, %.6f), want (2.0, 0.0)",
			blended.ContourYZ[0][0], blended.ContourYZ[0][1])
	}
	topIdx := DefaultVertexCount / 4
	if math.Abs(blended.ContourYZ[topIdx][0]) > 1e-6 || math.Abs(blended.ContourYZ[topIdx][1]-0.5) > 1e-6 {
		t.Fatalf("BlendSection twisted top vertex %d: got (%.6f, %.6f), want (0.0, 0.5)",
			topIdx, blended.ContourYZ[topIdx][0], blended.ContourYZ[topIdx][1])
	}

	// Baking a rotated + offset parametric section into ContourYZ via vertex drag
	// or blend must zero RotateDeg and OffsetY so downstream 3D lofting does not
	// double-rotate or double-offset the baked points.
	rotSec := Section{Width: 2.0, Height: 1.0, Shape: "ellipse", RotateDeg: 45.0, OffsetY: 0.75}
	origPts := ContourPoints(rotSec, DefaultVertexCount)
	dragged := ApplyVertexDrag(rotSec, 0, origPts[0][0], origPts[0][1], false, false, nil)
	if dragged.RotateDeg != 0 || dragged.OffsetY != 0 {
		t.Fatalf("expected RotateDeg=0 and OffsetY=0 after baking ContourYZ, got rot=%.2f offY=%.2f",
			dragged.RotateDeg, dragged.OffsetY)
	}
	// Applying downstream 3D transform (applyTransformYZ, matching scene.go:681) to
	// the baked contour must match the original rotated+offset point with zero
	// double-rotation or double-offset.
	wantY, wantZ := EvaluatePoint(rotSec, 0)
	gotY, gotZ := applyTransformYZ(dragged, dragged.ContourYZ[0][0], dragged.ContourYZ[0][1])
	if math.Abs(gotY-wantY) > 1e-6 || math.Abs(gotZ-wantZ) > 1e-6 {
		t.Fatalf("baked rotated section double-transformed: got (%.6f, %.6f), want (%.6f, %.6f)",
			gotY, gotZ, wantY, wantZ)
	}

	// Blending a rotated + offset section must also zero RotateDeg/OffsetY so
	// downstream 3D lofting does not double-apply them.
	rotTarget := PresetSection(rotSec, PresetCircle, nil)
	rotBlended := BlendSection(rotSec, rotTarget, 0.5)
	if rotBlended.RotateDeg != 0 || rotBlended.OffsetY != 0 {
		t.Fatalf("expected BlendSection to zero RotateDeg/OffsetY, got rot=%.2f offY=%.2f",
			rotBlended.RotateDeg, rotBlended.OffsetY)
	}
	bY, bZ := applyTransformYZ(rotBlended, rotBlended.ContourYZ[0][0], rotBlended.ContourYZ[0][1])
	if math.Abs(bY-wantY) > 1e-6 || math.Abs(bZ-wantZ) > 1e-6 {
		t.Fatalf("blended rotated section double-transformed: got (%.6f, %.6f), want (%.6f, %.6f)",
			bY, bZ, wantY, wantZ)
	}

	// Custom vertex density (32v / 64v) must survive preset resampling.
	dense := Section{Width: 2.0, Height: 1.4, Shape: "ellipse"}
	dense.ContourYZ = ContourPoints(dense, 32)
	prevN := len(dense.ContourYZ)
	dense.Shape = "chine"
	resampleContourPreservingCount(&dense, prevN, DefaultVertexCount)
	if len(dense.ContourYZ) != 32 {
		t.Fatalf("expected 32 vertices preserved on preset switch, got %d", len(dense.ContourYZ))
	}
}

func TestDeleteSelectedVerticesEnforcesMinimumAndCommitsUndo(t *testing.T) {
	var commits []string
	var committedSecs []Section
	ed := NewEditor(Config{VertexCount: 6}, Callbacks{
		OnCommit: func(_ int, sec Section, desc string) {
			commits = append(commits, desc)
			committedSecs = append(committedSecs, sec.Clone())
		},
	})
	ed.xMirror = false

	// 6-vertex closed hexagon loop.
	hex := Section{
		StationX: 1.0,
		Width:    2.0,
		Height:   2.0,
		Shape:    "ellipse",
		ContourYZ: [][2]float64{
			{1, 0}, {0.5, 0.866}, {-0.5, 0.866},
			{-1, 0}, {-0.5, -0.866}, {0.5, -0.866},
		},
	}
	ed.SetSections([]Section{hex}, 0)

	// Deleting 2 vertices leaves 4 (>= 4 minimum) and must succeed + commit Undo.
	ed.SetSelectedVertices([]int{1, 4})
	if !ed.DeleteSelectedVertices() {
		t.Fatalf("expected deleting 2 of 6 closed vertices to succeed")
	}
	if len(ed.Sections()[0].ContourYZ) != 4 {
		t.Fatalf("got %d vertices after deletion, want 4", len(ed.Sections()[0].ContourYZ))
	}
	if len(commits) != 1 || commits[0] != "Delete Vertices" {
		t.Fatalf("expected 1 Undo commit 'Delete Vertices', got %v", commits)
	}
	if len(committedSecs[0].ContourYZ) != 4 {
		t.Fatalf("committed section has %d vertices, want 4", len(committedSecs[0].ContourYZ))
	}
	if len(ed.SelectedVertices()) != 0 {
		t.Fatalf("expected selection cleared after vertex deletion")
	}

	// Deleting 1 more from a 4-vertex closed loop must be refused (enforces >= 4) with zero Undo commit.
	ed.SetSelectedVertices([]int{0})
	if ed.DeleteSelectedVertices() {
		t.Fatalf("expected DeleteSelectedVertices to refuse dropping closed loop below 4 vertices")
	}
	if len(ed.Sections()[0].ContourYZ) != 4 {
		t.Fatalf("closed loop dropped below 4 vertices: got %d", len(ed.Sections()[0].ContourYZ))
	}
	if len(commits) != 1 {
		t.Fatalf("refused deletion must not emit Undo commit; got %d commits", len(commits))
	}

	// Open arc enforces >= 3 vertices.
	openSec := Section{
		StationX: 2.0,
		Width:    2.0,
		Height:   1.0,
		OpenLoop: true,
		ContourYZ: [][2]float64{
			{-1, 0}, {-0.5, -0.8}, {0.5, -0.8}, {1, 0},
		},
	}
	ed.SetSections([]Section{openSec}, 0)
	ed.SetSelectedVertices([]int{1})
	if !ed.DeleteSelectedVertices() {
		t.Fatalf("expected deleting 1 of 4 open-arc vertices to succeed")
	}
	if len(ed.Sections()[0].ContourYZ) != 3 {
		t.Fatalf("got %d open-arc vertices, want 3", len(ed.Sections()[0].ContourYZ))
	}
	ed.SetSelectedVertices([]int{0})
	if ed.DeleteSelectedVertices() {
		t.Fatalf("expected DeleteSelectedVertices to refuse dropping open arc below 3 vertices")
	}
	if len(ed.Sections()[0].ContourYZ) != 3 {
		t.Fatalf("open arc dropped below 3 vertices: got %d", len(ed.Sections()[0].ContourYZ))
	}
}

func TestDeleteSelectedVerticesMirrored(t *testing.T) {
	ed := NewEditor(Config{VertexCount: 8}, Callbacks{})
	ed.xMirror = true
	ed.yMirror = false

	oct := Section{
		StationX: 1.0,
		Width:    2.0,
		Height:   2.0,
		Shape:    "ellipse",
		ContourYZ: [][2]float64{
			{1, 0}, {0.7, 0.7}, {0, 1}, {-0.7, 0.7},
			{-1, 0}, {-0.7, -0.7}, {0, -1}, {0.7, -0.7},
		},
	}
	ed.SetSections([]Section{oct}, 0)
	ed.SetSelectedVertices([]int{1}) // (0.7, 0.7), X-mirror is idx 3 (-0.7, 0.7)
	if !ed.HasSelectedVertices() {
		t.Fatalf("expected HasSelectedVertices() == true")
	}
	if !ed.DeleteSelectedVertices() {
		t.Fatalf("expected mirrored delete of 1 vertex (+ its X-mirror) on 8-vert loop to succeed")
	}
	got := ed.Sections()[0].ContourYZ
	if len(got) != 6 {
		t.Fatalf("got %d vertices after mirrored deletion, want 6", len(got))
	}
	for _, pt := range got {
		if math.Abs(pt[0]-0.7) < 1e-6 && math.Abs(pt[1]-0.7) < 1e-6 {
			t.Fatalf("selected vertex (0.7, 0.7) was not deleted")
		}
		if math.Abs(pt[0]+0.7) < 1e-6 && math.Abs(pt[1]-0.7) < 1e-6 {
			t.Fatalf("X-mirror partner (-0.7, 0.7) was not deleted symmetrically")
		}
	}
}

func TestCaptureMirrorPartnersGuardsAndOffsetY(t *testing.T) {
	// Asymmetric contour with tight adjacent vertices near centerline:
	// dragging an asymmetric vertex must never pair with an adjacent, same-side, or centerline vertex.
	asym := [][2]float64{
		{0.0, 1.0},    // 0: centerline
		{0.08, 0.99},  // 1: right side, very close to centerline
		{0.50, 0.70},  // 2: right side, no left-side mirror
		{0.90, 0.0},   // 3: right side, Z=0
		{0.40, -0.60}, // 4: right-bottom
		{0.0, -1.0},   // 5: centerline
		{-0.85, -0.1}, // 6: left side, far from vertex 2's mirror (-0.50, 0.70)
	}
	mp1 := captureMirrorPartners(asym, 1, 0)
	if mp1.XIdx >= 0 {
		t.Fatalf("vertex 1 near centerline falsely paired with XIdx=%d (%v)", mp1.XIdx, asym[mp1.XIdx])
	}
	mp2 := captureMirrorPartners(asym, 2, 0)
	if mp2.XIdx >= 0 {
		t.Fatalf("asymmetric vertex 2 falsely paired with XIdx=%d (%v)", mp2.XIdx, asym[mp2.XIdx])
	}
	if mp2.XIdx >= 0 && mp2.XIdx == mp2.YIdx {
		t.Fatalf("XIdx and YIdx must never be equal: %+v", mp2)
	}

	// OffsetY != 0: mirror must match opposite side across Y=OffsetY, not Y=0.
	const offY = 2.0
	offsetSec := Section{Width: 1.6, Height: 1.2, OffsetY: offY, Shape: "ellipse"}
	pts := ContourPoints(offsetSec, 16)
	mpOff := captureMirrorPartners(pts, 2, offY)
	if mpOff.XIdx < 0 {
		t.Fatalf("expected X-mirror across OffsetY=%.2f, got %+v", offY, mpOff)
	}
	if (pts[mpOff.XIdx][0]-offY)*(pts[2][0]-offY) >= 0 {
		t.Fatalf("X-mirror partner %d not on opposite side of OffsetY=%.2f: orig=%.3f partner=%.3f",
			mpOff.XIdx, offY, pts[2][0], pts[mpOff.XIdx][0])
	}
	if mpOff.XIdx == mpOff.YIdx {
		t.Fatalf("XIdx == YIdx (%d) on offset section", mpOff.XIdx)
	}
}

func TestStraightenAndMergeMirrored(t *testing.T) {
	sec := Section{Width: 2.0, Height: 2.0, Shape: "ellipse"}
	pts := ContourPoints(sec, 16)

	// Straighten right-upper vertices 1,2,3 with xMirror=true -> left-upper mirrors 7,6,5 must mirror symmetrically.
	straight := straightenVerticesMirrored(sec, []int{1, 2, 3}, true, false, 16)
	mp2 := CaptureMirrorPartners(pts, 2)
	if mp2.XIdx < 0 {
		t.Fatalf("expected X-mirror for vertex 2")
	}
	if math.Abs(straight.ContourYZ[mp2.XIdx][0]+straight.ContourYZ[2][0]) > 1e-6 ||
		math.Abs(straight.ContourYZ[mp2.XIdx][1]-straight.ContourYZ[2][1]) > 1e-6 {
		t.Fatalf("mirrored straighten mismatch: vert 2=%v, partner %d=%v",
			straight.ContourYZ[2], mp2.XIdx, straight.ContourYZ[mp2.XIdx])
	}

	// Merge right-upper vertices 1,2 with xMirror=true -> left-upper mirrors must collapse to mirrored anchor.
	merged := mergeVerticesMirrored(sec, []int{1, 2}, true, false, 16)
	mp1 := CaptureMirrorPartners(pts, 1)
	if math.Abs(merged.ContourYZ[mp1.XIdx][0]+merged.ContourYZ[1][0]) > 1e-6 ||
		math.Abs(merged.ContourYZ[mp2.XIdx][0]+merged.ContourYZ[1][0]) > 1e-6 ||
		math.Abs(merged.ContourYZ[mp2.XIdx][1]-merged.ContourYZ[1][1]) > 1e-6 {
		t.Fatalf("mirrored merge mismatch: anchor=%v, partners=%v, %v",
			merged.ContourYZ[1], merged.ContourYZ[mp1.XIdx], merged.ContourYZ[mp2.XIdx])
	}
}

func TestCSEPointerCancelClearSelectionContourTransformPasteAndCommitIndex(t *testing.T) {
	// 1. ContourPoints applies applyTransformYZ when ContourYZ is already present.
	rawSec := Section{
		Width:     2.0,
		Height:    1.0,
		OffsetY:   1.5,
		RotateDeg: 90.0,
		ContourYZ: [][2]float64{{1, 0}, {0, 0.5}, {-1, 0}, {0, -0.5}},
	}
	xfPts := ContourPoints(rawSec, 4)
	// (1,0) rotated +90 deg -> (0,1), then +OffsetY 1.5 -> (1.5, 1.0).
	if math.Abs(xfPts[0][0]-1.5) > 1e-6 || math.Abs(xfPts[0][1]-1.0) > 1e-6 {
		t.Fatalf("ContourPoints did not apply applyTransformYZ: got %v, want (1.5, 1.0)", xfPts[0])
	}

	// 2. ClearSelection resets activeVert = -1.
	ed := NewEditor(Config{}, Callbacks{})
	ed.SetSections([]Section{{StationX: 1.0, Width: 2.0, Height: 2.0, Shape: "ellipse"}}, 0)
	ed.SetSelectedVertices([]int{2})
	ed.activeVert = 2
	ed.ClearSelection()
	if ed.activeVert != -1 || ed.HasSelectedVertices() {
		t.Fatalf("ClearSelection did not reset activeVert=%d or selection=%v", ed.activeVert, ed.SelectedVertices())
	}

	// 3. commitStation passes post-sort index to OnCommit.
	var committedIdx int = -1
	edSort := NewEditor(Config{}, Callbacks{
		OnCommit: func(idx int, _ Section, _ string) {
			committedIdx = idx
		},
	})
	edSort.SetSections([]Section{
		{StationX: 1.0, Width: 1.0, Height: 1.0},
		{StationX: 3.0, Width: 1.0, Height: 1.0},
		{StationX: 5.0, Width: 1.0, Height: 1.0},
	}, 0)
	moved := edSort.Sections()[0]
	moved.StationX = 6.0
	edSort.commitStation(0, moved, "Station X")
	if committedIdx != 2 || edSort.ActiveStation() != 2 {
		t.Fatalf("commitStation passed pre-sort idx=%d (active=%d), want 2", committedIdx, edSort.ActiveStation())
	}

	// 4. Paste preserves OffsetY and RotateDeg.
	edPaste := NewEditor(Config{}, Callbacks{})
	edPaste.SetSections([]Section{
		{StationX: 0.0, Width: 2.0, Height: 1.0, OffsetY: 0.75, RotateDeg: 22.5, Shape: "chine"},
		{StationX: 2.0, Width: 1.0, Height: 1.0, OffsetY: 0.0, RotateDeg: 0.0, Shape: "ellipse"},
	}, 0)
	edPaste.copiedSec = edPaste.currentSection(0).Clone()
	edPaste.hasCopied = true
	edPaste.SetActiveStation(1)
	cp := edPaste.copiedSec.Clone()
	edPaste.mutateStation(edPaste.activeStation, "Paste Cross-Section", func(s *Section) {
		s.Width = cp.Width
		s.Height = cp.Height
		s.OffsetY = cp.OffsetY
		s.CenterZ = cp.CenterZ
		s.RotateDeg = cp.RotateDeg
		s.Shape = cp.Shape
	})
	pasted := edPaste.Sections()[1]
	if math.Abs(pasted.OffsetY-0.75) > 1e-6 || math.Abs(pasted.RotateDeg-22.5) > 1e-6 {
		t.Fatalf("Paste lost OffsetY/RotateDeg: got OffsetY=%.3f RotateDeg=%.3f", pasted.OffsetY, pasted.RotateDeg)
	}

	// 5. pointer.Cancel restores dragOrigSec in e.sections.
	var cancelCalled bool
	edCancel := NewEditor(Config{VertexCount: 8}, Callbacks{
		OnCancelPreview: func() { cancelCalled = true },
	})
	orig := Section{StationX: 1.0, Width: 2.0, Height: 2.0, Shape: "ellipse"}
	edCancel.SetSections([]Section{orig}, 0)

	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(300, 286)),
	}
	// First layout registers canvasTag hit area.
	edCancel.layoutInteractiveCanvas(gtx, th, 0, edCancel.currentSection(0))
	router.Frame(&ops)

	// Simulate an in-progress drag that mutated e.sections[0], then deliver pointer.Cancel.
	edCancel.dragVert = 0
	edCancel.dragStaIdx = 0
	edCancel.dragOrigSec = orig.Clone()
	edCancel.dragCurSec = ApplyVertexDrag(orig, 0, 1.8, 0.5, false, false, nil)
	edCancel.dragDirty = true
	edCancel.previewStation(0, edCancel.dragCurSec)
	if len(edCancel.sections[0].ContourYZ) == 0 {
		t.Fatalf("expected previewStation to mutate e.sections[0]")
	}

	router.Queue(pointer.Event{
		Kind:     pointer.Cancel,
		Source:   pointer.Mouse,
		Position: f32.Pt(150, 140),
	})
	ops.Reset()
	edCancel.layoutInteractiveCanvas(gtx, th, 0, edCancel.currentSection(0))
	if !cancelCalled {
		t.Fatalf("expected OnCancelPreview to be called on pointer.Cancel")
	}
	if len(edCancel.sections[0].ContourYZ) != 0 || math.Abs(edCancel.sections[0].Width-2.0) > 1e-6 {
		t.Fatalf("pointer.Cancel did not restore dragOrigSec: got %+v", edCancel.sections[0])
	}
}
