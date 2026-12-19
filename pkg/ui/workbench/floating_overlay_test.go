package workbench_test

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/workbench"
)

func TestFloatingOverlayFullBleedAndBackdropOrder(t *testing.T) {
	t.Parallel()

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		sh := workbench.New(workbench.ShellConfig{
			Left:   workbench.DockSpec{DefaultDp: 240, MinDp: 160, MaxDp: 420, Open: true},
			Right:  workbench.DockSpec{DefaultDp: 320, MinDp: 200, MaxDp: 480, Open: true},
			Bottom: workbench.DockSpec{DefaultDp: 160, MinDp: 100, MaxDp: 320, Open: true},
		})

		var router input.Router
		var ops op.Ops
		var order []string
		topLeftDrawn := false
		topRightDrawn := false
		leftRailDrawn := false
		bottomLeftDrawn := false
		bottomCenterDrawn := false
		appIconDrawn := false

		frame := workbench.Frame{
			FloatingOverlay: true,
			AppIcon: func(gtx layout.Context, sizePx int) layout.Dimensions {
				appIconDrawn = true
				return layout.Dimensions{Size: image.Pt(sizePx, sizePx)}
			},
			Menus: []workbench.MenuSpec{{Label: "File", Items: []workbench.MenuItemSpec{{Label: "New"}}}},
			Tabs: []workbench.TabSpec{
				{ID: "design", Label: "Design"},
				{ID: "studio", Label: "Studio"},
				{ID: "sim", Label: "Simulate"},
			},
			ActiveTab: 0,
			Center: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				order = append(order, "center")
				return layout.Dimensions{Size: gtx.Constraints.Max}
			},
			BackdropSourcesProvider: func() (*image.RGBA, *image.RGBA, uint64, image.Point) {
				order = append(order, "backdrop")
				sharp := image.NewRGBA(image.Rect(0, 0, 1440, 852))
				frosted := image.NewRGBA(image.Rect(0, 0, 720, 426))
				return sharp, frosted, 7, image.Pt(1440, 852)
			},
			Left:   noopSlot,
			Right:  noopSlot,
			Bottom: noopSlot,
			TopLeftSlot: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				topLeftDrawn = true
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(100)), gtx.Dp(unit.Dp(26)))}
			},
			TopRightSlot: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				topRightDrawn = true
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(110)), gtx.Dp(unit.Dp(26)))}
			},
			LeftRailSlot: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				leftRailDrawn = true
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(44)), gtx.Dp(unit.Dp(180)))}
			},
			BottomLeftSlot: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				bottomLeftDrawn = true
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(120)), gtx.Dp(unit.Dp(26)))}
			},
			BottomCenterSlot: func(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
				bottomCenterDrawn = true
				return layout.Dimensions{Size: image.Pt(gtx.Dp(unit.Dp(240)), gtx.Dp(unit.Dp(26)))}
			},
			StatusItems: []workbench.StatusItem{
				{Label: "READY", Priority: 0},
				{Label: "VK 4X", Priority: 0, AlignRight: true},
				{Label: "SI", Priority: 0, AlignRight: true},
			},
		}

		gtx := newTestContext(&ops, &router, 1440, 900)
		dims := sh.Layout(gtx, th, frame)
		router.Frame(&ops)

		if dims.Size != image.Pt(1440, 900) {
			t.Fatalf("dark=%v: dims=%v, want 1440x900", dark, dims.Size)
		}
		if len(order) != 2 || order[0] != "center" || order[1] != "backdrop" {
			t.Fatalf("dark=%v: expected Center before BackdropProvider, got %v", dark, order)
		}
		if !appIconDrawn || !topLeftDrawn || !topRightDrawn || !leftRailDrawn || !bottomLeftDrawn || !bottomCenterDrawn {
			t.Fatalf("dark=%v: missing floating slot draws: icon=%v tl=%v tr=%v rail=%v bl=%v bot=%v",
				dark, appIconDrawn, topLeftDrawn, topRightDrawn, leftRailDrawn, bottomLeftDrawn, bottomCenterDrawn)
		}

		m := sh.LastMetrics()
		if m.MenuBar.Dy() != 26 || m.StatusBar.Dy() != 22 {
			t.Fatalf("dark=%v: chrome heights menu=%d status=%d, want 26/22", dark, m.MenuBar.Dy(), m.StatusBar.Dy())
		}
		if m.Center.Dx() != 1440 || m.Center.Dy() != 900-26-22 {
			t.Fatalf("dark=%v: Center must be full-bleed 1440x852, got %v", dark, m.Center)
		}
		// LeftDock must sit right of LeftRailSlot (12dp margin + 42dp rail + 8dp gap = 62dp).
		if m.LeftDock.Min.X != 62 {
			t.Fatalf("dark=%v: LeftDock.Min.X = %d, want 62 (offset right of LeftRailSlot)", dark, m.LeftDock.Min.X)
		}
		if m.RightDock.Max.X != 1440-12 {
			t.Fatalf("dark=%v: RightDock.Max.X = %d, want %d", dark, m.RightDock.Max.X, 1440-12)
		}
		if m.TabStrip.Min.Y != 26+10 || m.TabStrip.Dy() != 34 {
			t.Fatalf("dark=%v: floating workspace pill Y=%d height=%d, want Y=36 height=34", dark, m.TabStrip.Min.Y, m.TabStrip.Dy())
		}
		if m.TabStrip.Min.X < m.LeftDock.Max.X || m.TabStrip.Max.X > m.RightDock.Min.X {
			t.Fatalf("dark=%v: floating workspace pill %v overlaps docks left=%v right=%v",
				dark, m.TabStrip, m.LeftDock, m.RightDock)
		}
	}
}
