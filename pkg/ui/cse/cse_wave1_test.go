package cse

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func newTestCanvasFrame(t *testing.T, r *input.Router, now time.Time, sz image.Point) (layout.Context, *op.Ops) {
	t.Helper()
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Now:         now,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(sz),
		Source:      r.Source(),
	}
	return gtx, ops
}

func TestEscDragCancelRestoresExactCoords(t *testing.T) {
	th := theme.New()
	sec := Section{StationX: 1.0, Width: 2.0, Height: 1.6, Shape: "ellipse"}
	origPts := ContourPoints(sec, DefaultVertexCount)

	cancelCalls := 0
	commitCalls := 0
	ed := NewEditor(Config{}, Callbacks{
		OnCancelPreview: func() { cancelCalls++ },
		OnCommit: func(stationIdx int, s Section, desc string) {
			commitCalls++
		},
	})
	ed.SetSections([]Section{sec}, 0)

	var r input.Router
	sz := image.Pt(360, 286)
	now := time.Now()

	// Frame 1: initialize canvas hit area and view scale.
	gtx, ops := newTestCanvasFrame(t, &r, now, sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	cx := float32(sz.X) * 0.5
	cy := float32(sz.Y) * 0.48
	v2Pos := f32.Pt(
		cx+float32((origPts[2][0]-ed.viewPanY)*ed.viewPxPerM),
		cy-float32((origPts[2][1]-ed.viewPanZ)*ed.viewPxPerM),
	)

	// Frame 2: press vertex 2 (acquires focus + starts drag).
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: v2Pos})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(16*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	// Frame 3: drag vertex 2 outward.
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(v2Pos.X+40, v2Pos.Y-30)})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(32*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	if ed.dragVert != 2 {
		t.Fatalf("expected active drag on vertex 2, got %d", ed.dragVert)
	}
	movedPts := ContourPoints(ed.currentSection(0), DefaultVertexCount)
	if math.Hypot(movedPts[2][0]-origPts[2][0], movedPts[2][1]-origPts[2][1]) < 0.05 {
		t.Fatalf("expected vertex 2 to move during drag: orig=%v moved=%v", origPts[2], movedPts[2])
	}

	// Frame 4: press Escape to cancel drag, followed by trailing Move and Release.
	r.Queue(
		key.Event{Name: key.NameEscape, State: key.Press},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(v2Pos.X+60, v2Pos.Y-40)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(v2Pos.X+60, v2Pos.Y-40)},
	)
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(48*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	if ed.dragVert != -1 {
		t.Fatalf("expected dragVert=-1 after Esc cancel, got %d", ed.dragVert)
	}
	if cancelCalls == 0 {
		t.Fatalf("expected OnCancelPreview to be invoked on Esc cancel")
	}
	if commitCalls != 0 {
		t.Fatalf("expected 0 commits after Esc cancel, got %d", commitCalls)
	}
	restoredPts := ContourPoints(ed.Sections()[0], DefaultVertexCount)
	for i := range origPts {
		if math.Abs(restoredPts[i][0]-origPts[i][0]) > 1e-9 || math.Abs(restoredPts[i][1]-origPts[i][1]) > 1e-9 {
			t.Fatalf("vertex %d not restored exactly: got %v, want %v", i, restoredPts[i], origPts[i])
		}
	}
}

func TestMirroredVertexInsertion(t *testing.T) {
	sec := Section{Width: 2.0, Height: 1.6, Shape: "ellipse"}

	t.Run("SYM Y inserts mirrored pair", func(t *testing.T) {
		updated, inserted := InsertVertexOnEdge(sec, 1, 0.5, true, false)
		if len(updated.ContourYZ) != DefaultVertexCount+2 {
			t.Fatalf("got %d vertices, want %d", len(updated.ContourYZ), DefaultVertexCount+2)
		}
		if len(inserted) != 2 {
			t.Fatalf("got %d inserted indices, want 2", len(inserted))
		}
		pA := updated.ContourYZ[inserted[0]]
		pB := updated.ContourYZ[inserted[1]]
		if math.Abs(pA[0]+pB[0]) > 1e-6 || math.Abs(pA[1]-pB[1]) > 1e-6 {
			t.Fatalf("inserted pair not Y-symmetric: %v vs %v", pA, pB)
		}
	})

	t.Run("SYM Y and SYM Z inserts 4 quadrant vertices", func(t *testing.T) {
		updated, inserted := InsertVertexOnEdge(sec, 1, 0.5, true, true)
		if len(updated.ContourYZ) != DefaultVertexCount+4 {
			t.Fatalf("got %d vertices, want %d", len(updated.ContourYZ), DefaultVertexCount+4)
		}
		if len(inserted) != 4 {
			t.Fatalf("got %d inserted indices, want 4", len(inserted))
		}
	})

	t.Run("SubdivideSelectedEdges subdivides edge between adjacent selected vertices", func(t *testing.T) {
		updated, inserted := SubdivideSelectedEdges(sec, []int{1, 2}, true, false)
		if len(updated.ContourYZ) != DefaultVertexCount+2 {
			t.Fatalf("got %d vertices, want %d", len(updated.ContourYZ), DefaultVertexCount+2)
		}
		if len(inserted) != 2 {
			t.Fatalf("expected 2 inserted vertices, got %v", inserted)
		}
	})

	t.Run("Double-click edge on canvas inserts mirrored vertices", func(t *testing.T) {
		th := theme.New()
		ed := NewEditor(Config{}, Callbacks{})
		ed.SetSections([]Section{sec}, 0)
		var r input.Router
		sz := image.Pt(360, 286)
		now := time.Now()

		gtx, ops := newTestCanvasFrame(t, &r, now, sz)
		ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
		r.Frame(ops)

		pts := ContourPoints(sec, DefaultVertexCount)
		cx := float32(sz.X) * 0.5
		cy := float32(sz.Y) * 0.48
		midY := 0.5 * (pts[1][0] + pts[2][0])
		midZ := 0.5 * (pts[1][1] + pts[2][1])
		midPos := f32.Pt(
			cx+float32((midY-ed.viewPanY)*ed.viewPxPerM),
			cy-float32((midZ-ed.viewPanZ)*ed.viewPxPerM),
		)

		// Click 1
		r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: midPos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: midPos},
		)
		gtx, ops = newTestCanvasFrame(t, &r, now.Add(20*time.Millisecond), sz)
		ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
		r.Frame(ops)

		// Click 2 within 400ms
		r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: midPos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: midPos},
		)
		gtx, ops = newTestCanvasFrame(t, &r, now.Add(140*time.Millisecond), sz)
		ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
		r.Frame(ops)

		gotCount := len(ed.Sections()[0].ContourYZ)
		if gotCount != DefaultVertexCount+2 {
			t.Fatalf("expected %d vertices after double-click edge with SYM Y, got %d", DefaultVertexCount+2, gotCount)
		}
	})
}

func TestWheelZoomToCursorPanFitAndBounds(t *testing.T) {
	th := theme.New()
	sec := Section{StationX: 0, Width: 2.0, Height: 1.6, Shape: "ellipse"}
	ed := NewEditor(Config{}, Callbacks{})
	ed.SetSections([]Section{sec}, 0)

	var r input.Router
	sz := image.Pt(400, 300)
	now := time.Now()

	gtx, ops := newTestCanvasFrame(t, &r, now, sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	initScale := ed.viewPxPerM
	if initScale <= 0 {
		t.Fatalf("expected positive initial viewPxPerM, got %v", initScale)
	}

	cx := float32(sz.X) * 0.5
	cy := float32(sz.Y) * 0.48
	cursorPos := f32.Pt(cx+65, cy-42)
	beforeY := ed.viewPanY + float64(cursorPos.X-cx)/ed.viewPxPerM
	beforeZ := ed.viewPanZ + float64(cy-cursorPos.Y)/ed.viewPxPerM

	// Zoom in with mouse wheel at off-center cursorPos.
	r.Queue(pointer.Event{
		Kind:     pointer.Scroll,
		Source:   pointer.Mouse,
		Position: cursorPos,
		Scroll:   f32.Pt(0, -120),
	})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(16*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	if ed.viewPxPerM <= initScale {
		t.Fatalf("expected zoom-in to increase viewPxPerM: before=%v after=%v", initScale, ed.viewPxPerM)
	}
	afterY := ed.viewPanY + float64(cursorPos.X-cx)/ed.viewPxPerM
	afterZ := ed.viewPanZ + float64(cy-cursorPos.Y)/ed.viewPxPerM
	if math.Abs(afterY-beforeY) > 1e-6 || math.Abs(afterZ-beforeZ) > 1e-6 {
		t.Fatalf("zoom-to-cursor drifted model point: before=(%.6f,%.6f) after=(%.6f,%.6f)", beforeY, beforeZ, afterY, afterZ)
	}

	// RMB pan shifts viewPanY/viewPanZ (press -> frame -> move -> frame -> release).
	panBeforeY, panBeforeZ := ed.viewPanY, ed.viewPanZ
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(200, 150)})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(32*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	r.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(240, 180)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: f32.Pt(240, 180)},
	)
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(48*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	if math.Abs(ed.viewPanY-panBeforeY) < 1e-4 || math.Abs(ed.viewPanZ-panBeforeZ) < 1e-4 {
		t.Fatalf("expected RMB drag to pan view: before=(%v,%v) after=(%v,%v)", panBeforeY, panBeforeZ, ed.viewPanY, ed.viewPanZ)
	}

	// Stable release scale: mutating section outward must not snap viewPxPerM.
	lockedScale := ed.viewPxPerM
	expanded := ApplyVertexDrag(ed.Sections()[0], 0, 12.0, 0.0, true, false, nil)
	ed.sections[0] = expanded
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(64*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)
	if math.Abs(ed.viewPxPerM-lockedScale) > 1e-9 {
		t.Fatalf("expected stable scale after release: got %v, want %v", ed.viewPxPerM, lockedScale)
	}

	// FitView resets pan and refits scale.
	ed.FitView()
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(80*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)
	if ed.viewPanY != 0 || ed.viewPanZ != 0 {
		t.Fatalf("expected FitView to zero pan, got (%v, %v)", ed.viewPanY, ed.viewPanZ)
	}
	if ed.viewPxPerM == lockedScale {
		t.Fatalf("expected FitView to refit scale to expanded contour")
	}

	// +-250 m bounds check.
	big := ApplyVertexDrag(sec, 0, 210.0, 195.0, false, false, nil)
	if math.Abs(big.ContourYZ[0][0]-210.0) > 1e-6 || math.Abs(big.ContourYZ[0][1]-195.0) > 1e-6 {
		t.Fatalf("expected 210m/195m within +-250m bounds, got %v", big.ContourYZ[0])
	}
	clamped := ApplyVertexDrag(sec, 0, 400.0, -350.0, false, false, nil)
	if clamped.ContourYZ[0][0] != MaxCoordM || clamped.ContourYZ[0][1] != -MaxCoordM {
		t.Fatalf("expected clamp to +-%.0fm, got %v", MaxCoordM, clamped.ContourYZ[0])
	}
}

func TestArrowKeyNudge10mmAnd1mm(t *testing.T) {
	th := theme.New()
	sec := Section{StationX: 0, Width: 2.0, Height: 1.6, Shape: "ellipse"}
	ed := NewEditor(Config{}, Callbacks{})
	ed.SetSections([]Section{sec}, 0)
	origPts := ContourPoints(sec, DefaultVertexCount)

	var r input.Router
	sz := image.Pt(360, 286)
	now := time.Now()

	// Frame 1: initialize canvas hit area.
	gtx, ops := newTestCanvasFrame(t, &r, now, sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	// Click empty area to give canvas real Gio keyboard focus with NO vertices selected.
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(10, 10)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(10, 10)},
	)
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(16*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	// Frame 3: receive FocusEvent; send RightArrow with NO vertices selected -> must NOT mutate.
	r.Queue(key.Event{Name: key.NameRightArrow, State: key.Press})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(32*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	if !ed.Focused() {
		t.Fatalf("expected canvas to hold keyboard focus after click")
	}
	if len(ed.Sections()[0].ContourYZ) != 0 {
		t.Fatalf("expected arrow key with no selected vertices not to mutate section")
	}

	// Select vertex 2 and render once so arrow-key filters are registered.
	ed.SetSelectedVertices([]int{2})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(48*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	// Unmodified RightArrow -> +10 mm (+0.010 m) on vertex 2, -10 mm on SYM Y partner.
	mp := CaptureMirrorPartners(origPts, 2)
	r.Queue(key.Event{Name: key.NameRightArrow, State: key.Press})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(64*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	pts1 := ed.Sections()[0].ContourYZ
	if len(pts1) != DefaultVertexCount {
		t.Fatalf("expected ContourYZ to be materialized after arrow nudge, got len=%d", len(pts1))
	}
	if math.Abs(pts1[2][0]-(origPts[2][0]+0.010)) > 1e-6 {
		t.Fatalf("10mm nudge Y mismatch: got %.6f, want %.6f", pts1[2][0], origPts[2][0]+0.010)
	}
	if math.Abs(pts1[mp.XIdx][0]-(origPts[mp.XIdx][0]-0.010)) > 1e-6 {
		t.Fatalf("10mm nudge mirror Y mismatch: got %.6f, want %.6f", pts1[mp.XIdx][0], origPts[mp.XIdx][0]-0.010)
	}

	// Shift+UpArrow -> +1 mm (+0.001 m) on Z.
	r.Queue(key.Event{Name: key.NameUpArrow, Modifiers: key.ModShift, State: key.Press})
	gtx, ops = newTestCanvasFrame(t, &r, now.Add(80*time.Millisecond), sz)
	ed.layoutInteractiveCanvas(gtx, th, 0, ed.currentSection(0))
	r.Frame(ops)

	pts2 := ed.Sections()[0].ContourYZ
	if math.Abs(pts2[2][1]-(origPts[2][1]+0.001)) > 1e-6 {
		t.Fatalf("1mm Shift nudge Z mismatch: got %.6f, want %.6f", pts2[2][1], origPts[2][1]+0.001)
	}
}

func TestMaterialTagsAndNeighborStationBlend(t *testing.T) {
	tags := DefaultMaterialTags()
	if len(tags) != 3 || tags[0].Label != "Hull" || tags[1].Label != "Glass" || tags[2].Label != "Hole" {
		t.Fatalf("unexpected DefaultMaterialTags: %+v", tags)
	}
	if tags[0].ID != "default" || tags[1].ID != "glass" || tags[2].ID != "hole" {
		t.Fatalf("unexpected DefaultMaterialTags IDs: %+v", tags)
	}

	prev := Section{StationX: 0.0, Width: 1.0, Height: 1.0, CenterZ: 0.0, Shape: "ellipse"}
	mid := Section{StationX: 2.0, Width: 4.0, Height: 0.5, CenterZ: 1.0, Shape: "square", PanelMaterial: "glass"}
	next := Section{StationX: 4.0, Width: 3.0, Height: 3.0, CenterZ: 0.4, Shape: "ellipse"}

	blended := BlendBetweenNeighbors(mid, prev, next)
	if math.Abs(blended.Width-2.0) > 1e-3 || math.Abs(blended.Height-2.0) > 1e-3 {
		t.Fatalf("blended dims mismatch: got W=%.4f H=%.4f, want 2.0 x 2.0", blended.Width, blended.Height)
	}
	if math.Abs(blended.CenterZ-0.2) > 1e-6 {
		t.Fatalf("blended CenterZ mismatch: got %.4f, want 0.2", blended.CenterZ)
	}

	ed := NewEditor(Config{}, Callbacks{})
	ed.SetSections([]Section{prev, mid, next}, 0)
	if ed.BlendActiveWithNeighbors() {
		t.Fatalf("expected BlendActiveWithNeighbors to return false on station 0")
	}
	ed.SetActiveStation(1)
	if !ed.BlendActiveWithNeighbors() {
		t.Fatalf("expected BlendActiveWithNeighbors to succeed on middle station")
	}
	gotMid := ed.Sections()[1]
	if math.Abs(gotMid.Width-2.0) > 1e-3 || math.Abs(gotMid.Height-2.0) > 1e-3 {
		t.Fatalf("editor blended middle station mismatch: W=%.4f H=%.4f", gotMid.Width, gotMid.Height)
	}
}

func TestNumericVertexInputsAndThemeLayoutSmoke(t *testing.T) {
	if v, ok := parseCoordMeters("1500mm"); !ok || math.Abs(v-1.5) > 1e-9 {
		t.Fatalf("parseCoordMeters(1500mm) = (%v, %v), want (1.5, true)", v, ok)
	}
	if v, ok := parseCoordMeters("-25cm"); !ok || math.Abs(v+0.25) > 1e-9 {
		t.Fatalf("parseCoordMeters(-25cm) = (%v, %v), want (-0.25, true)", v, ok)
	}
	if _, ok := parseCoordMeters("notanumber"); ok {
		t.Fatalf("expected parseCoordMeters to reject invalid input")
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		th.Dark = dark
		if dark {
			th.Pal = theme.PrecisionDark()
		} else {
			th.Pal = theme.TechnicalDaylight()
		}
		ed := NewEditor(Config{ShowClose: true, ShowTopologyActions: true}, Callbacks{})
		ed.SetSections([]Section{
			{StationX: 0, Width: 1.2, Height: 1.0, Shape: "ellipse"},
			{StationX: 2, Width: 2.0, Height: 1.6, Shape: "superellipse", ExpTop: 3.0, ExpBot: 2.5, OpenLoop: true, PanelMaterial: "glass"},
			{StationX: 4, Width: 1.4, Height: 1.2, Shape: "chine"},
		}, 1)
		ed.SetSelectedVertices([]int{2})

		var r input.Router
		components.ResetTextInputFocus()
		gtx, ops := newTestCanvasFrame(t, &r, time.Now(), image.Pt(380, 900))
		dims := ed.Layout(gtx, th)
		r.Frame(ops)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("dark=%v: invalid layout dimensions %v", dark, dims.Size)
		}
		if ed.edVertY.Text() == "" || ed.edVertZ.Text() == "" {
			t.Fatalf("dark=%v: expected active vertex numeric inputs to be synced", dark)
		}
	}
}
