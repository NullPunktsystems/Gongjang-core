package workbench

import (
	"image"
	"math"
	"strings"
	"sync"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	DockSplitterHitDp    = 6
	MinSplitPaneWidthDp  = 220
	MinSplitPaneHeightDp = 140
)

// DockSplitterPool caches per-node DragSplitter widget states across frames.
type DockSplitterPool struct {
	splitters sync.Map // map[*dock.Node]*components.DragSplitter
}

// Get returns the retained DragSplitter for n, allocating one lazily if needed.
func (p *DockSplitterPool) Get(n *dock.Node) *components.DragSplitter {
	if v, ok := p.splitters.Load(n); ok {
		return v.(*components.DragSplitter)
	}
	sp := &components.DragSplitter{}
	actual, _ := p.splitters.LoadOrStore(n, sp)
	return actual.(*components.DragSplitter)
}

// ClampDockSplitRatio clamps a split ratio into [0.15, 0.85] while respecting
// minimum pixel sizes for both child panes.
func ClampDockSplitRatio(ratio float32, totalPx, minFirstPx, minSecondPx int) float32 {
	if math.IsNaN(float64(ratio)) || math.IsInf(float64(ratio), 0) {
		ratio = 0.5
	}
	if ratio < 0.15 {
		ratio = 0.15
	}
	if ratio > 0.85 {
		ratio = 0.85
	}
	if totalPx <= 0 {
		return ratio
	}
	lo := float32(0.15)
	hi := float32(0.85)
	if minFirstPx > 0 && minSecondPx > 0 && totalPx > minFirstPx+minSecondPx {
		lo = max(lo, float32(minFirstPx)/float32(totalPx))
		hi = min(hi, 1.0-float32(minSecondPx)/float32(totalPx))
	}
	if lo > hi {
		return 0.5
	}
	if ratio < lo {
		return lo
	}
	if ratio > hi {
		return hi
	}
	return ratio
}

// TruncateMenuLabel truncates s to maxRunes runes with a trailing ellipsis.
func TruncateMenuLabel(s string, maxRunes int) string {
	if maxRunes <= 1 {
		return s
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes-1]) + "…"
}

// LayoutDockNodeSplit recursively renders a dock.Node split tree with draggable
// 6dp resize splitters and clamped min/max pane sizes.
func LayoutDockNodeSplit(
	gtx layout.Context,
	th *theme.Theme,
	n *dock.Node,
	registry map[dock.PanelID]dock.Panel,
	pool *DockSplitterPool,
) layout.Dimensions {
	if n == nil {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if !n.IsSplit || n.First == nil || n.Second == nil || n.FixedFirstDp > 0 || n.FixedSecondDp > 0 {
		return n.Layout(gtx, th, registry)
	}
	if pool == nil {
		pool = &defaultDockSplitterPool
	}
	sp := pool.Get(n)
	if n.Axis == dock.AxisVertical {
		totalH := gtx.Constraints.Max.Y
		splitH := max(DockSplitterHitDp, gtx.Dp(unit.Dp(DockSplitterHitDp)))
		avail := max(2, totalH-splitH)
		minPane := gtx.Dp(unit.Dp(MinSplitPaneHeightDp))
		n.Ratio = ClampDockSplitRatio(n.Ratio, avail, minPane, minPane)
		firstH := int(math.Round(float64(avail) * float64(n.Ratio)))
		secondH := max(1, avail-firstH)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				fgtx := gtx
				fgtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, firstH))
				return LayoutDockNodeSplit(fgtx, th, n.First, registry, pool)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var dy int
				dims := sp.LayoutHorizontal(gtx, th, &dy)
				if dy != 0 && avail > 0 {
					n.Ratio = ClampDockSplitRatio(n.Ratio+float32(dy)/float32(avail), avail, minPane, minPane)
				}
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				sgtx := gtx
				sgtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, secondH))
				return LayoutDockNodeSplit(sgtx, th, n.Second, registry, pool)
			}),
		)
	}
	totalW := gtx.Constraints.Max.X
	splitW := max(DockSplitterHitDp, gtx.Dp(unit.Dp(DockSplitterHitDp)))
	avail := max(2, totalW-splitW)
	minPane := gtx.Dp(unit.Dp(MinSplitPaneWidthDp))
	n.Ratio = ClampDockSplitRatio(n.Ratio, avail, minPane, minPane)
	firstW := int(math.Round(float64(avail) * float64(n.Ratio)))
	secondW := max(1, avail-firstW)
	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			fgtx := gtx
			fgtx.Constraints = layout.Exact(image.Pt(firstW, gtx.Constraints.Max.Y))
			return LayoutDockNodeSplit(fgtx, th, n.First, registry, pool)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var dx int
			dims := sp.LayoutVertical(gtx, th, &dx)
			if dx != 0 && avail > 0 {
				n.Ratio = ClampDockSplitRatio(n.Ratio+float32(dx)/float32(avail), avail, minPane, minPane)
			}
			return dims
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sgtx := gtx
			sgtx.Constraints = layout.Exact(image.Pt(secondW, gtx.Constraints.Max.Y))
			return LayoutDockNodeSplit(sgtx, th, n.Second, registry, pool)
		}),
	)
}

var defaultDockSplitterPool DockSplitterPool
