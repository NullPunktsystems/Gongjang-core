package workbench

import (
	"image"
	"slices"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func BenchmarkWorkbenchMenu_Open(b *testing.B) {
	th := theme.New()
	sh := New(ShellConfig{})
	sh.SetOpenMenu(0)

	menus := []MenuSpec{
		{
			Label:   "File",
			WidthDp: 240,
			Items: []MenuItemSpec{
				{Label: "PROJECT", IsHeader: true},
				{Label: "New Project...", Shortcut: "Ctrl+N", OnClick: func() {}},
				{Label: "Open Project...", Shortcut: "Ctrl+O", OnClick: func() {}},
				{Label: "Save", Shortcut: "Ctrl+S", OnClick: func() {}},
				{Separator: true},
				{Label: "Export", Submenu: []MenuItemSpec{
					{Label: "STEP AP242", OnClick: func() {}},
					{Label: "IGES", OnClick: func() {}},
				}},
				{Label: "Settings...", Shortcut: "Ctrl+,", OnClick: func() {}},
				{Separator: true},
				{Label: "Close", Shortcut: "Ctrl+W", OnClick: func() {}},
			},
		},
		{Label: "Edit"},
		{Label: "View"},
		{Label: "Help"},
	}

	frame := Frame{
		Menus: menus,
		Center: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		},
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
		sh.Layout(gtx, th, frame)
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
	b.StopTimer()
	slices.Sort(durs)
	if len(durs) > 0 {
		p50 := float64(durs[(len(durs)-1)/2]) / 1e6
		p99 := float64(durs[int(float64(len(durs)-1)*0.99)]) / 1e6
		b.ReportMetric(p50, "p50_ms")
		b.ReportMetric(p99, "p99_ms")
	}
}
