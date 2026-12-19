package charts

import (
	"go/parser"
	"go/token"
	"image"
	"math"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func makeTestCarpetSpec(onSelect func(row, col int)) CarpetPlotSpec {
	const rows, cols = 5, 5
	grid := make([]CarpetCell, rows*cols)
	for r := 0; r < rows; r++ {
		va := 1.0 + float64(r)*0.5
		for c := 0; c < cols; c++ {
			vb := 10.0 + float64(c)*5.0
			// Sheared parametric mapping (VarA, VarB) -> (X, Y).
			x := va*20.0 + vb*0.8
			y := va*5.0 + vb*2.5
			s0 := va*2.0 + vb*0.1
			s1 := vb - va*4.0
			grid[r*cols+c] = CarpetCell{
				VarA:     va,
				VarB:     vb,
				X:        x,
				Y:        y,
				Scalars:  []float64{s0, s1},
				Feasible: r >= 1 && c >= 1 && r <= 3,
			}
		}
	}
	return CarpetPlotSpec{
		Title:       "Parametric Design Space",
		XLabel:      "Metric X",
		XUnit:       "mm",
		YLabel:      "Metric Y",
		YUnit:       "N",
		VarALabel:   "Param A",
		VarAUnit:    "u",
		VarBLabel:   "Param B",
		VarBUnit:    "v",
		ScalarNames: []string{"Efficiency", "Margin"},
		ScalarUnits: []string{"-", "%"},
		Rows:        rows,
		Cols:        cols,
		Grid:        grid,
		IsoCurves: []CarpetIsoCurve{
			{ScalarIdx: 0, Level: 5.5, Label: "Eff=5.5"},
			{ScalarIdx: 1, Level: 12.0, Label: "Margin=12"},
		},
		OnSelect: onSelect,
	}
}

func TestCarpetPlot_MaterialFreeAST(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	for _, file := range []string{"carpet.go", "carpet_render.go"} {
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"github.com/NullPunktsystems/santokki/widget/material"` {
				t.Fatalf("%s must not import gioui.org/widget/material", file)
			}
		}
	}
}

func TestCarpetPlot_MarchingSquaresIsoContours(t *testing.T) {
	t.Parallel()
	spec := makeTestCarpetSpec(nil)
	var st CarpetPlotState
	vr, ok := carpetDataBounds(spec)
	if !ok {
		t.Fatalf("expected valid carpetDataBounds")
	}
	st.ensureCache(spec, vr, image.Rect(54, 32, 580, 360))
	if len(st.isoRanges) != 2 {
		t.Fatalf("expected 2 iso ranges, got %d", len(st.isoRanges))
	}
	for i, rng := range st.isoRanges {
		if rng.end <= rng.start {
			t.Fatalf("iso curve %d produced 0 segments", i)
		}
		for k := rng.start; k < rng.end; k++ {
			seg := st.isoSegs[k]
			if !isFinite(seg.x0) || !isFinite(seg.y0) || !isFinite(seg.x1) || !isFinite(seg.y1) {
				t.Fatalf("iso curve %d segment %d non-finite: %+v", i, k, seg)
			}
		}
	}
}

func TestCarpetPlot_HoverSnapSelectAndPanZoom(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var (
			router   input.Router
			state    CarpetPlotState
			ops      op.Ops
			gotRow   = -1
			gotCol   = -1
			selCalls = 0
		)
		spec := makeTestCarpetSpec(func(r, c int) {
			gotRow, gotCol = r, c
			selCalls++
		})
		const w, h = 640, 420
		step := func(evs ...event.Event) {
			if len(evs) > 0 {
				router.Queue(evs...)
			}
			ops.Reset()
			gtx := layout.Context{
				Ops:         &ops,
				Source:      router.Source(),
				Constraints: layout.Constraints{Max: image.Pt(w, h)},
				Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			}
			LayoutCarpetPlot(gtx, th, &state, spec)
			router.Frame(&ops)
		}

		// Initial layout to register pointer area.
		step()

		vr, _ := carpetDataBounds(spec)
		plotBox := image.Rect(54, 32, w-18, h-36)
		target := spec.Grid[2*spec.Cols+3]
		targetPt := f32.Pt(carpetMapX(target.X, vr, plotBox), carpetMapY(target.Y, vr, plotBox))

		// Hover near (2,3).
		step(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: targetPt})
		hRow, hCol, hOK := state.Hovered()
		if !hOK || hRow != 2 || hCol != 3 {
			t.Fatalf("dark=%v hover snap = (%d,%d,%v), want (2,3,true)", dark, hRow, hCol, hOK)
		}

		// Primary click selects (2,3) and fires OnSelect.
		step(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: targetPt, Time: 100 * time.Millisecond},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: targetPt, Time: 120 * time.Millisecond},
		)
		sRow, sCol, sOK := state.Selected()
		if !sOK || sRow != 2 || sCol != 3 || selCalls != 1 || gotRow != 2 || gotCol != 3 {
			t.Fatalf("dark=%v select = (%d,%d,%v) calls=%d cb=(%d,%d)", dark, sRow, sCol, sOK, selCalls, gotRow, gotCol)
		}

		// Ctrl+scroll zooms in.
		step(pointer.Event{
			Kind:      pointer.Scroll,
			Source:    pointer.Mouse,
			Modifiers: key.ModCtrl,
			Position:  targetPt,
			Scroll:    f32.Pt(0, -120),
		})
		zoomVR, zoomed := state.View()
		if !zoomed || (zoomVR.XMax-zoomVR.XMin) >= (vr.XMax-vr.XMin) {
			t.Fatalf("dark=%v expected zoomed view narrower than base: zoomed=%v view=%+v base=%+v", dark, zoomed, zoomVR, vr)
		}

		// Middle drag pans, Cancel stops panning.
		step(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonTertiary, Position: targetPt},
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonTertiary, Position: targetPt.Add(f32.Pt(30, -20))},
			pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse},
		)
		panVR, panned := state.View()
		if !panned || panVR.XMin == zoomVR.XMin {
			t.Fatalf("dark=%v expected panned view to shift XMin", dark)
		}

		// ResetView restores auto bounds.
		state.ResetView()
		if _, active := state.View(); active {
			t.Fatalf("dark=%v ResetView did not clear active view", dark)
		}

		// Right-click clears selection.
		step(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: targetPt})
		if _, _, ok := state.Selected(); ok {
			t.Fatalf("dark=%v right-click should clear selection", dark)
		}
	}
}

func TestCarpetPlot_NonPanicEdgeCases(t *testing.T) {
	t.Parallel()
	th := theme.New()
	var st CarpetPlotState

	// Nil theme, tiny constraints, empty spec, NaN cells.
	LayoutCarpetPlot(testContext(600, 400), nil, &st, CarpetPlotSpec{})
	LayoutCarpetPlot(testContext(40, 40), th, &st, makeTestCarpetSpec(nil))
	LayoutCarpetPlot(testContext(600, 400), th, nil, CarpetPlotSpec{Title: "Empty"})

	nanSpec := makeTestCarpetSpec(nil)
	nanSpec.Grid[0].X = math.NaN()
	nanSpec.Grid[1].Scalars[0] = math.Inf(1)
	dims := LayoutCarpetPlot(testContext(600, 400), th, &st, nanSpec)
	if dims.Size != image.Pt(600, 400) {
		t.Fatalf("unexpected dims: %v", dims.Size)
	}
}

func TestCarpetPlot_ZeroAllocIdle(t *testing.T) {
	th := theme.New()
	spec := makeTestCarpetSpec(nil)
	var (
		state  CarpetPlotState
		router input.Router
		ops    op.Ops
	)
	// Use a theme with nil shaper? First test with full theme to measure real allocs!
	thNoShaper := *th
	matCopy := *th.Mat
	matCopy.Shaper = nil
	thNoShaper.Mat = &matCopy

	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Constraints: layout.Constraints{Max: image.Pt(640, 420)},
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}

	// Warm up cache and ops buffer.
	LayoutCarpetPlot(gtx, &thNoShaper, &state, spec)
	router.Frame(&ops)
	ops.Reset()
	LayoutCarpetPlot(gtx, &thNoShaper, &state, spec)

	allocs := testing.AllocsPerRun(50, func() {
		ops.Reset()
		gtx.Ops = &ops
		LayoutCarpetPlot(gtx, &thNoShaper, &state, spec)
	})
	if !raceDetectorEnabled && allocs != 0 {
		t.Fatalf("CarpetPlot idle render allocs = %.1f, want 0", allocs)
	}
}

func BenchmarkCarpetPlot_Idle(b *testing.B) {
	th := theme.New()
	thNoShaper := *th
	matCopy := *th.Mat
	matCopy.Shaper = nil
	thNoShaper.Mat = &matCopy

	spec := makeTestCarpetSpec(nil)
	var (
		state  CarpetPlotState
		router input.Router
		ops    op.Ops
	)
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Constraints: layout.Constraints{Max: image.Pt(640, 420)},
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
	LayoutCarpetPlot(gtx, &thNoShaper, &state, spec)
	router.Frame(&ops)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ops.Reset()
		gtx.Ops = &ops
		LayoutCarpetPlot(gtx, &thNoShaper, &state, spec)
	}
}
