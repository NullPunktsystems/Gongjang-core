package uiplay

import (
	"context"
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"
)

type benchUIApp struct {
	runBtn    widget.Clickable
	runActive bool
}

func (a *benchUIApp) layout(gtx layout.Context) layout.Dimensions {
	if a.runBtn.Clicked(gtx) {
		a.runActive = !a.runActive
	}
	off := op.Offset(image.Pt(20, 20)).Push(gtx.Ops)
	a.runBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(120, 36)}
	})
	off.Pop()
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

func (a *benchUIApp) widgets() []WidgetInfo {
	return []WidgetInfo{
		{ID: "btn_run", Label: "Run Analysis", Role: "button", Rect: [4]int{20, 20, 120, 36}, Enabled: true, Visible: true, Active: a.runActive},
		{ID: "canvas_main", Label: "3D Viewport", Role: "canvas", Rect: [4]int{20, 80, 400, 300}, Enabled: true, Visible: true},
	}
}

func BenchmarkHeadlessDriverClickAndList(b *testing.B) {
	app := &benchUIApp{}
	drv := NewHeadlessGioDriver(640, 480, app.layout,
		WithWidgetsProvider(app.widgets),
		WithActiveViewProvider(func() string { return "viewport" }),
	)
	ctx := context.Background()
	clickReq := ClickRequest{Widget: "Run Analysis"}

	b.ReportAllocs()
	b.ResetTimer()
	var count int
	for b.Loop() {
		ws, _, err := drv.ListWidgets(ctx)
		if err != nil {
			b.Fatalf("ListWidgets: %v", err)
		}
		res, err := drv.Click(ctx, clickReq)
		if err != nil {
			b.Fatalf("Click: %v", err)
		}
		if !res.OK {
			b.Fatalf("Click not OK: %+v", res)
		}
		count += len(ws)
	}
	if count == 0 {
		b.Fatal("expected non-zero widget count")
	}
}
