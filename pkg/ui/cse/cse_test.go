package cse

import (
	"image"
	"math"
	"sync"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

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
