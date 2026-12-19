package components_test

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

func TestEvalNumericExprAndUnits(t *testing.T) {
	t.Parallel()

	exprCases := []struct {
		expr string
		want float64
	}{
		{"1.2/2", 0.6},
		{"0.35*2", 0.7},
		{"25.4*3", 76.2},
		{"(10 + 5) / 3", 5.0},
		{"-3.5 + 1.5", -2.0},
		{"+4.25", 4.25},
		{"2 * (3 + (4 - 1))", 12.0},
		{"1.5e-2", 0.015},
		{".5 * 4", 2.0},
	}
	for _, tc := range exprCases {
		got, err := components.EvalNumericExpr(tc.expr)
		if err != nil {
			t.Errorf("EvalNumericExpr(%q) unexpected err: %v", tc.expr, err)
			continue
		}
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("EvalNumericExpr(%q) = %g, want %g", tc.expr, got, tc.want)
		}
	}

	errCases := []string{
		"",
		"   ",
		"1/0",
		"5/(2-2)",
		"1e308*1e308",
		"(1+2",
		"1+2)",
		"1+",
		"abc",
		"1 2",
		strings.Repeat("(", 70) + "1" + strings.Repeat(")", 70),
	}
	for _, bad := range errCases {
		if got, err := components.EvalNumericExpr(bad); err == nil {
			t.Errorf("EvalNumericExpr(%q) = %g, want error", bad, got)
		}
	}

	unitCases := []struct {
		raw  string
		hint string
		sys  units.UnitSystem
		want float64
	}{
		{"35mm", "m", units.SystemSI, 0.035},
		{"35 mm", "length", units.SystemSI, 0.035},
		{"25.4*3 mm", "m", units.SystemSI, 0.0762},
		{"450g", "kg", units.SystemSI, 0.45},
		{"450 g", "mass", units.SystemSI, 0.45},
		{"12deg", "deg", units.SystemSI, 12.0},
		{"12°", "deg", units.SystemSI, 12.0},
		{"10 ft", "length", units.SystemSI, 3.048},
		{"10", "length", units.SystemAviation, 3.048},
		{"10", "mass", units.SystemImperial, units.LbmToKg(10)},
		{"450", "g", units.SystemSI, 0.45},
		{"1.2/2", "m", units.SystemSI, 0.6},
	}
	for _, tc := range unitCases {
		got, err := components.ParseNumericInput(tc.raw, tc.hint, tc.sys)
		if err != nil {
			t.Errorf("ParseNumericInput(%q, %q, %v) err: %v", tc.raw, tc.hint, tc.sys, err)
			continue
		}
		if math.Abs(got-tc.want) > 1e-6 {
			t.Errorf("ParseNumericInput(%q, %q, %v) = %g, want %g", tc.raw, tc.hint, tc.sys, got, tc.want)
		}
	}
}

func TestFormatMassSubKgAndUnitSystems(t *testing.T) {
	t.Parallel()

	th := theme.New()
	if got := components.FormatMassDisplay(th, 0.45); got != "450 g" {
		t.Fatalf("SI 0.45 kg = %q, want %q", got, "450 g")
	}
	if got := components.FormatMassDisplay(th, 2.5); got != "2.500 kg" {
		t.Fatalf("SI 2.5 kg = %q, want %q", got, "2.500 kg")
	}
	if got := components.FormatMassDisplay(th, 15.25); got != "15.25 kg" {
		t.Fatalf("SI 15.25 kg = %q, want %q", got, "15.25 kg")
	}
	if got := components.FormatLengthSignedDisplay(th, 1.5); got != "+1.50 m" {
		t.Fatalf("SI +1.5m = %q, want %q", got, "+1.50 m")
	}

	th.Units = units.SystemAviation
	if got := components.FormatMassDisplay(th, 1.0); !strings.HasSuffix(got, " lbm") {
		t.Fatalf("Aviation mass = %q, want lbm suffix", got)
	}
	if got := components.FormatLengthSignedDisplay(th, 1.0); !strings.HasSuffix(got, " ft") {
		t.Fatalf("Aviation length = %q, want ft suffix", got)
	}

	th.Units = units.SystemImperial
	if got := components.FormatMassDisplay(th, 10.0); !strings.HasSuffix(got, " lbm") {
		t.Fatalf("Imperial mass = %q, want lbm suffix", got)
	}
	if got := components.FormatLengthSignedDisplay(th, 1.0); !strings.HasSuffix(got, " ft") {
		t.Fatalf("Imperial length = %q, want ft suffix", got)
	}
}

func TestSliderDoubleClickReset(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var fl widget.Float
	components.SetSliderDefault(&fl, 25.0)

	cur := 80.0
	now := time.Now()
	frame := func(dt time.Duration) components.SliderEvent {
		now = now.Add(dt)
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 52)),
		}
		_, ev := components.SliderRow(gtx, th, "Span", fmt.Sprintf("%.1f m", cur), &fl, cur, 0, 100)
		router.Frame(&ops)
		if ev.Changed {
			cur = ev.Value
		}
		return ev
	}

	// Frame 1: register hit area.
	frame(0)

	// Track sits in bottom half of 52dp row (y ~ 36, x ~ 120).
	pos := f32.Pt(120, 36)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: pos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: pos},
	)
	frame(16 * time.Millisecond)

	// Second click within 100ms -> double-click resets to 25.0.
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: pos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: pos},
	)
	ev := frame(100 * time.Millisecond)
	if !ev.Changed || !ev.DragEnd {
		t.Fatalf("double-click reset event = %+v, want Changed=true DragEnd=true", ev)
	}
	if math.Abs(ev.Value-25.0) > 1e-3 {
		t.Fatalf("double-click reset value = %g, want 25.0", ev.Value)
	}
}

func TestSliderShiftDragFineScrubbing(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var fl widget.Float

	cur := 50.0
	now := time.Now()
	frame := func() components.SliderEvent {
		now = now.Add(16 * time.Millisecond)
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Now:         now,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 52)),
		}
		_, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Sweep", fmt.Sprintf("%.2f deg", cur), &fl, cur, 0, 100)
		router.Frame(&ops)
		if ev.Changed {
			cur = ev.Value
		}
		return ev
	}

	// Frame 1: mount track.
	frame()

	// Press at center of track (x=140, y=36).
	startPos := f32.Pt(140, 36)
	router.Queue(pointer.Event{
		Kind:      pointer.Press,
		Buttons:   pointer.ButtonPrimary,
		Source:    pointer.Mouse,
		Position:  startPos,
		Modifiers: key.ModShift,
	})
	frame()
	valAfterPress := cur

	// Shift-drag +100px right. Without Shift on a ~262px usable track, +100px is ~38 units;
	// with 0.1x Shift fine scrubbing, delta must be ~3.8 units (< 6 units, > 1 unit).
	dragPos := f32.Pt(240, 36)
	router.Queue(pointer.Event{
		Kind:      pointer.Move,
		Buttons:   pointer.ButtonPrimary,
		Source:    pointer.Mouse,
		Position:  dragPos,
		Modifiers: key.ModShift,
	})
	frame()
	fineDelta := cur - valAfterPress
	if fineDelta <= 1.0 || fineDelta >= 8.0 {
		t.Fatalf("Shift-drag +100px delta = %g (from %g to %g), want ~3.8 (0.1x sensitivity)", fineDelta, valAfterPress, cur)
	}

	// Release must not snap back to raw unscaled pointer X.
	valBeforeRelease := cur
	router.Queue(pointer.Event{
		Kind:      pointer.Release,
		Buttons:   pointer.ButtonPrimary,
		Source:    pointer.Mouse,
		Position:  dragPos,
		Modifiers: key.ModShift,
	})
	frame()
	if math.Abs(cur-valBeforeRelease) > 1e-2 {
		t.Fatalf("Shift-drag release snapped value from %g to %g", valBeforeRelease, cur)
	}
}

func TestSliderInlineNumericEntryAndEscCancel(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var fl widget.Float

	cur := 1.0
	frame := func() components.SliderEvent {
		components.ResetTextInputFocus()
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 52)),
		}
		_, ev := components.FlyoutSliderRowCoalesced(gtx, th, "Chord", fmt.Sprintf("%.3f m", cur), &fl, cur, 0, 10)
		router.Frame(&ops)
		if ev.Changed {
			cur = ev.Value
		}
		return ev
	}

	// Frame 1: mount slider.
	frame()

	// Click on the right-aligned [1.000 m] readout (x=268, y=14).
	readoutPos := f32.Pt(268, 14)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
	)
	frame() // enters edit mode and requests focus
	frame() // focus settles on inline widget.Editor

	if !components.AnyTextInputFocused() {
		t.Fatalf("inline slider editor did not register with TrackEditorFocus")
	}

	// Replace "1.000 m" with "35mm" and press Return -> 0.035 m.
	router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 100}, Text: "35mm"},
		key.Event{Name: key.NameReturn, State: key.Press},
	)
	ev := frame()
	if !ev.Changed || !ev.DragEnd {
		t.Fatalf("inline commit event = %+v, want Changed=true DragEnd=true", ev)
	}
	if math.Abs(cur-0.035) > 1e-5 {
		t.Fatalf("inline '35mm' committed %g m, want 0.035 m", cur)
	}

	// Re-open inline editor, type "9.5", press Escape -> must cancel and preserve 0.035.
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: readoutPos},
	)
	frame()
	frame()
	router.Queue(
		key.EditEvent{Range: key.Range{Start: 0, End: 100}, Text: "9.5"},
		key.Event{Name: key.NameEscape, State: key.Press},
	)
	evCancel := frame()
	if evCancel.Changed {
		t.Fatalf("Escape cancel unexpectedly emitted Changed=true")
	}
	if math.Abs(cur-0.035) > 1e-5 {
		t.Fatalf("after Escape cancel, cur = %g, want 0.035", cur)
	}
}

func TestPropRowEnumDropdown(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var st components.PropEnumState

	opts := []string{"NACA 0012", "NACA 2412", "NACA 4415"}
	selected := opts[0]
	frame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(300, 160)),
		}
		components.PropEnum(gtx, th, &st, "Airfoil", selected, opts, false, func(v string) {
			selected = v
		})
		router.Frame(&ops)
	}

	frame()
	if st.Open {
		t.Fatalf("PropEnum initially open")
	}

	// Click trigger in right half of 26dp row (x=200, y=12).
	trigPos := f32.Pt(200, 12)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: trigPos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: trigPos},
	)
	frame()
	if !st.Open {
		t.Fatalf("clicking PropEnum trigger did not open dropdown")
	}

	// Click second option ("NACA 2412") below trigger (fieldH=20, +2 gap, +2 padV, row 1 -> y ~ 24 + 36 = 60).
	opt2Pos := f32.Pt(200, 60)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: opt2Pos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: opt2Pos},
	)
	frame()
	if st.Open {
		t.Fatalf("selecting option did not close PropEnum dropdown")
	}
	if selected != "NACA 2412" {
		t.Fatalf("selected = %q, want %q", selected, "NACA 2412")
	}
}

func TestTreeRowChevronVsRowClick(t *testing.T) {
	th := theme.New()
	var router input.Router
	var ops op.Ops
	var rowClk, chevronClk widget.Clickable

	selectCount := 0
	toggleCount := 0
	expanded := false

	frame := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(280, 24)),
		}
		d := components.TreeRowWithDisclosure(
			gtx, th, &rowClk, &chevronClk,
			1, true, expanded, false,
			"WNG", "Main Wing", "12.4 m",
			func() { selectCount++ },
			func() {
				toggleCount++
				expanded = !expanded
			},
		)
		if d.Size.Y != 24 {
			t.Fatalf("TreeRowWithDisclosure height = %d, want 24", d.Size.Y)
		}
		router.Frame(&ops)
	}

	// Frame 1: register hit targets.
	frame()

	// Depth=1 => caretX = 8 + 14 = 22, caretW = 16 => click at x=30, y=12 hits ONLY chevron.
	chevronPos := f32.Pt(30, 12)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: chevronPos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: chevronPos},
	)
	frame()
	if toggleCount != 1 || selectCount != 0 || !expanded {
		t.Fatalf("chevron click: toggle=%d select=%d expanded=%v, want toggle=1 select=0 expanded=true", toggleCount, selectCount, expanded)
	}

	// Click on the label area (x=140, y=12) hits ONLY row selection.
	labelPos := f32.Pt(140, 12)
	router.Queue(
		pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: labelPos},
		pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Source: pointer.Mouse, Position: labelPos},
	)
	frame()
	if selectCount != 1 || toggleCount != 1 {
		t.Fatalf("row click: select=%d toggle=%d, want select=1 toggle=1", selectCount, toggleCount)
	}
}

func TestVirtualizedTablesLargeRowCount(t *testing.T) {
	t.Parallel()

	th := theme.New()
	headers := []string{"Station", "Value", "Status"}
	weights := []float32{1.0, 1.0, 0.8}
	const totalRows = 5000
	rows := make([][]components.TableCell, totalRows)
	for i := range rows {
		rows[i] = []components.TableCell{
			{Text: fmt.Sprintf("STA-%04d", i)},
			{Text: fmt.Sprintf("%.2f m", float64(i)*0.1)},
			{Text: "OK", IsBadge: true, Tone: components.ToneNominal},
		}
	}

	var dataList widget.List
	var gridList widget.List

	gtx := newTestGtx(400, 300)
	d1 := components.DataTableVirtual(gtx, th, &dataList, headers, weights, rows)
	if d1.Size.Y <= 0 || d1.Size.Y > 300 {
		t.Fatalf("DataTableVirtual height = %d, want in (0, 300]", d1.Size.Y)
	}
	if dataList.Position.Count == 0 || dataList.Position.Count > 30 {
		t.Fatalf("DataTableVirtual laid out %d rows for 5000-row table, want O(visible) <= 30", dataList.Position.Count)
	}

	// Scroll to row 2500 and verify O(visible) stays bounded.
	dataList.Position.First = 2500
	gtx2 := newTestGtx(400, 300)
	components.DataTableVirtual(gtx2, th, &dataList, headers, weights, rows)
	if dataList.Position.First != 2500 || dataList.Position.Count > 30 {
		t.Fatalf("DataTableVirtual scrolled pos = %+v, want First=2500 Count<=30", dataList.Position)
	}

	gtx3 := newTestGtx(400, 300)
	d2 := components.DenseGridTableVirtual(gtx3, th, &gridList, headers, weights, rows)
	if d2.Size.Y <= 0 || d2.Size.Y > 300 {
		t.Fatalf("DenseGridTableVirtual height = %d, want in (0, 300]", d2.Size.Y)
	}
	if gridList.Position.Count == 0 || gridList.Position.Count > 20 {
		t.Fatalf("DenseGridTableVirtual laid out %d rows for 5000-row table, want O(visible) <= 20", gridList.Position.Count)
	}

	gridList.Position.First = 3000
	gtx4 := newTestGtx(400, 300)
	components.DenseGridTableVirtual(gtx4, th, &gridList, headers, weights, rows)
	if gridList.Position.First != 3000 || gridList.Position.Count > 20 {
		t.Fatalf("DenseGridTableVirtual scrolled pos = %+v, want First=3000 Count<=20", gridList.Position)
	}
}
