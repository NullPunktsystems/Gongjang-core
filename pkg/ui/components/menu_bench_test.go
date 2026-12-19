package components

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func buildBenchMenuItems() ([]MenuItem, []widget.Clickable) {
	clicks := make([]widget.Clickable, 20)
	subClicks := make([]widget.Clickable, 4)
	subItems := []MenuItem{
		{Label: "Export STEP AP242", Shortcut: "Ctrl+Shift+S", Click: &subClicks[0]},
		{Label: "Export IGES", Click: &subClicks[1]},
		{Label: "Export MIL-DTL-31000B TDP", Click: &subClicks[2]},
		{Label: "Export STL Mesh", Click: &subClicks[3]},
	}
	items := []MenuItem{
		{Label: "PROJECT", IsHeader: true},
		{Label: "New Aircraft Project...", Shortcut: "Ctrl+N", Click: &clicks[0]},
		{Label: "Open Project...", Shortcut: "Ctrl+O", Click: &clicks[1]},
		{Label: "Save", Shortcut: "Ctrl+S", Click: &clicks[2]},
		{Label: "Save As...", Shortcut: "Ctrl+Shift+S", Click: &clicks[3]},
		{Divider: true},
		{Label: "WORKSPACE", IsHeader: true},
		{Label: "Show Explorer", Shortcut: "Ctrl+B", Checked: true, Click: &clicks[4]},
		{Label: "Show Inspector", Shortcut: "Ctrl+I", Checked: true, Click: &clicks[5]},
		{Label: "Show Bottom Drawer", Shortcut: "Ctrl+J", Click: &clicks[6]},
		{Label: "Snap to Grid", Shortcut: "G", Checked: true, Click: &clicks[7]},
		{Divider: true},
		{Label: "Export", Submenu: subItems, Click: &clicks[8]},
		{Label: "Import STEP / IGES...", Click: &clicks[9]},
		{Label: "Project Settings...", Shortcut: "Ctrl+,", Click: &clicks[10]},
		{Label: "Disabled Action", Disabled: true, Click: &clicks[11]},
		{Divider: true},
		{Label: "Close Project", Shortcut: "Ctrl+W", Click: &clicks[12]},
	}
	return items, clicks
}

func BenchmarkContextMenu_Open(b *testing.B) {
	th := theme.New()
	items, _ := buildBenchMenuItems()
	var st MenuDropdownState
	var router input.Router
	var ops op.Ops
	fullSz := image.Pt(1440, 900)

	runOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(fullSz),
		}
		MenuDropdownWithState(gtx, th, 240, items, &st)
		router.Frame(&ops)
	}

	// Warm font shaper & glass lens cache (1 frame).
	runOnce()

	durs := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		runOnce()
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
}

func BenchmarkFloatingContextMenu_Open(b *testing.B) {
	th := theme.New()
	clicks := make([]widget.Clickable, 8)
	items := []ContextMenuItem{
		{Label: "Focus Selected", Click: &clicks[0]},
		{Label: "Isolate Component", Click: &clicks[1]},
		{Label: "Duplicate", Click: &clicks[2]},
		{Label: "Mirror Across Y", Click: &clicks[3]},
		{Label: "Hide Component", Click: &clicks[4]},
		{Label: "Inspect Mass Properties", Click: &clicks[5]},
		{Label: "Lock Transform", Disabled: true, Click: &clicks[6]},
		{Label: "Delete Component", Danger: true, Click: &clicks[7]},
	}
	var router input.Router
	var ops op.Ops
	fullSz := image.Pt(1440, 900)

	runOnce := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(fullSz),
		}
		FloatingContextMenu(gtx, th, items)
		router.Frame(&ops)
	}

	runOnce()

	durs := make([]int64, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t0 := time.Now()
		runOnce()
		durs[i] = time.Since(t0).Nanoseconds()
	}
	reportFrameMetrics(b, durs)
}
