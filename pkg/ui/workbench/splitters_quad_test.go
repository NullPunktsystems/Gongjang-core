package workbench

import (
	"image"
	"math"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestClampDockSplitRatioAndTruncate(t *testing.T) {
	if r := ClampDockSplitRatio(float32(math.NaN()), 1000, 200, 200); r != 0.5 {
		t.Fatalf("NaN ratio = %v, want 0.5", r)
	}
	if r := ClampDockSplitRatio(0.05, 1000, 220, 220); r < 0.219 || r > 0.221 {
		t.Fatalf("clamped low ratio = %v, want ~0.22", r)
	}
	if r := ClampDockSplitRatio(0.95, 1000, 220, 220); r < 0.779 || r > 0.781 {
		t.Fatalf("clamped high ratio = %v, want ~0.78", r)
	}
	if got := TruncateMenuLabel("  Very Long Menu Label  ", 8); got != "Very Lo…" {
		t.Fatalf("TruncateMenuLabel = %q, want %q", got, "Very Lo…")
	}
}

func TestLayoutQuadWorkspaceAndMaximize(t *testing.T) {
	var st QuadWorkspaceState
	th := theme.New()
	var ops op.Ops
	var router input.Router
	gtx := layout.Context{
		Ops:         &ops,
		Source:      router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(800, 600)),
	}

	seen := [4]bool{}
	dims := LayoutQuadWorkspace(gtx, th, &st, func(gtx layout.Context, idx int) layout.Dimensions {
		seen[idx] = true
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	if dims.Size != image.Pt(800, 600) {
		t.Fatalf("quad dims = %v, want 800x600", dims.Size)
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("pane %d was not rendered", i)
		}
	}

	st.ToggleMaximize(QuadPaneTop)
	ops.Reset()
	count := 0
	LayoutQuadWorkspace(gtx, th, &st, func(gtx layout.Context, idx int) layout.Dimensions {
		count++
		if idx != QuadPaneTop || gtx.Constraints.Max != image.Pt(800, 600) {
			t.Fatalf("maximized pane mismatch: idx=%d size=%v", idx, gtx.Constraints.Max)
		}
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	if count != 1 {
		t.Fatalf("maximized rendered %d panes, want 1", count)
	}
}
