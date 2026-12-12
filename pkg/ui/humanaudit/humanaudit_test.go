package humanaudit_test

import (
	"image"
	"image/color"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/humanaudit"
)

func TestEvaluateChecksAndReportRoundtrip(t *testing.T) {
	if pass, p, total := humanaudit.EvaluateChecks(nil); pass || p != 0 || total != 0 {
		t.Fatalf("empty checks = (%v,%d,%d), want (false,0,0)", pass, p, total)
	}

	checks := []humanaudit.UsabilityCheck{
		{Name: "zoom_scroll", Status: humanaudit.PassFail(true), Summary: "monotonic zoom", Measured: map[string]any{"d": 10.0}},
		{Name: "orbit_pan", Status: "pass", Summary: "smooth drag"},
	}
	rep := humanaudit.BuildAuditReport("Aperture", "ref-01", "Vulkan 4x MSAA", 4.2, 128.5, checks, map[string]any{"mass_kg": 1200.0}, []humanaudit.ScreenshotInfo{
		{Step: "initial", Path: "/tmp/01.png", Width: 960, Height: 540, NonBlank: true, PixelStdDev: 24.5, DistinctColors: 120},
	})
	if !rep.OverallPass || rep.PassedChecks != 2 || rep.TotalChecks != 2 {
		t.Fatalf("all-pass report mismatch: %+v", rep)
	}

	raw, err := humanaudit.FormatJSON(rep)
	if err != nil {
		t.Fatalf("FormatJSON failed: %v", err)
	}
	back, err := humanaudit.ParseAuditReportJSON(raw)
	if err != nil {
		t.Fatalf("ParseAuditReportJSON failed: %v", err)
	}
	if !back.OverallPass || back.AppName != "Aperture" || len(back.Checks) != 2 || len(back.Screenshots) != 1 {
		t.Fatalf("roundtrip mismatch: %+v", back)
	}

	md := humanaudit.FormatMarkdown(back)
	if !strings.Contains(md, "Aperture Usability Audit — PASS") || !strings.Contains(md, "`zoom_scroll`") {
		t.Fatalf("unexpected markdown:\n%s", md)
	}

	// Partial failure must set OverallPass=false.
	checks = append(checks, humanaudit.UsabilityCheck{Name: "marquee", Status: humanaudit.StatusFail, Summary: "missed target"})
	failRep := humanaudit.BuildAuditReport("Trace", "fc-h7", "gio-headless", math.NaN(), 50.0, checks, nil, nil)
	if failRep.OverallPass || failRep.PassedChecks != 2 || failRep.TotalChecks != 3 {
		t.Fatalf("partial-fail report mismatch: %+v", failRep)
	}
	if failRep.FrameTimeMs != 0 {
		t.Fatalf("NaN FrameTimeMs not sanitized: %v", failRep.FrameTimeMs)
	}
}

func TestSaveAndAnalyzePNG(t *testing.T) {
	// Blank solid image -> NonBlank == false.
	blank := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			blank.SetRGBA(x, y, color.RGBA{R: 20, G: 20, B: 20, A: 255})
		}
	}
	stdBlank, colorsBlank := humanaudit.AnalyzeImageVariance(blank)
	if stdBlank > 0.01 || colorsBlank != 1 {
		t.Fatalf("blank variance = (%.3f, %d), want (0, 1)", stdBlank, colorsBlank)
	}

	// Gradient image -> NonBlank == true, valid PNG + SHA-256.
	grad := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			grad.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 120, A: 255})
		}
	}
	outPath := filepath.Join(t.TempDir(), "shot.png")
	info, err := humanaudit.SaveAndAnalyzePNG(grad, outPath, "grad")
	if err != nil {
		t.Fatalf("SaveAndAnalyzePNG failed: %v", err)
	}
	if !info.NonBlank || info.Width != 64 || info.Height != 64 || info.PNGBytes == 0 || len(info.PNGSHA256) != 64 {
		t.Fatalf("unexpected ScreenshotInfo: %+v", info)
	}
}

func TestNormalizeMarqueeBoundsAndCoords(t *testing.T) {
	b, ok := humanaudit.NormalizeMarqueeBounds(300.6, 250.4, 50.2, 40.8, 640, 480)
	if !ok || b.X0 != 50 || b.Y0 != 40 || b.X1 != 301 || b.Y1 != 251 {
		t.Fatalf("reversed marquee bounds = (%+v, %v)", b, ok)
	}
	if _, ok := humanaudit.NormalizeMarqueeBounds(10, 10, 10, 10, 640, 480); ok {
		t.Fatal("degenerate marquee should return ok=false")
	}
	clamped, ok := humanaudit.NormalizeMarqueeBounds(-50, -10, 9999, 9999, 320, 200)
	if !ok || clamped.X0 != 0 || clamped.Y0 != 0 || clamped.X1 != 319 || clamped.Y1 != 199 {
		t.Fatalf("clamped marquee = (%+v, %v)", clamped, ok)
	}

	px, py := humanaudit.ResolvePixelCoord(0.5, 0.25, nil, 1000, 800)
	if px != 500 || py != 200 {
		t.Fatalf("normalized coord = (%d,%d), want (500,200)", px, py)
	}
	px2, py2 := humanaudit.ResolvePixelCoord(120, 340, nil, 1000, 800)
	if px2 != 120 || py2 != 340 {
		t.Fatalf("pixel coord = (%d,%d), want (120,340)", px2, py2)
	}
	if got := humanaudit.ClampDragSteps(0, 200); got != 10 {
		t.Fatalf("ClampDragSteps(0) = %d, want 10", got)
	}
	if got := humanaudit.ClampDragSteps(500, 200); got != 200 {
		t.Fatalf("ClampDragSteps(500) = %d, want 200", got)
	}
}

func TestMarqueePickAndFindPickablePixel(t *testing.T) {
	const w, h = 100, 80
	buf := &humanaudit.SlicePickBuffer{
		Width:  w,
		Height: h,
		IDs:    make([]uint32, w*h),
	}
	fill := func(x0, y0, x1, y1 int, compID uint32) {
		raw := pick.EncodePickID(compID, 1)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				buf.IDs[y*w+x] = raw
			}
		}
	}
	// Comp 1: 10x10 block (100 px), Comp 2: 20x20 block (400 px), Gizmo X: 10x10 block (must be ignored).
	fill(10, 10, 19, 19, 1)
	fill(40, 20, 59, 39, 2)
	fill(70, 10, 79, 19, pick.CompGizmoX)

	bounds, ok := humanaudit.NormalizeMarqueeBounds(0, 0, 99, 79, w, h)
	if !ok {
		t.Fatal("expected valid full-viewport marquee")
	}
	bboxes := []humanaudit.ScreenBBox{
		{CompID: 0, ID: "sensor-imu", Kind: "hardware", MinX: 30, MinY: 30, MaxX: 32, MaxY: 32, CenterX: 31, CenterY: 31, Visible: true},
	}
	comps, items := humanaudit.MarqueePick(buf, bounds, bboxes)
	if len(comps) != 2 || comps[0] != 2 || comps[1] != 1 {
		t.Fatalf("MarqueePick comps = %v, want [2 1] (sorted by hit count, gizmo excluded)", comps)
	}
	if len(items) != 1 || items[0] != "sensor-imu" {
		t.Fatalf("MarqueePick items = %v, want [sensor-imu]", items)
	}

	// FindPickablePixel prefers comp 1 when listed in preferredIDs.
	cam := camera.DefaultIso()
	px, py, cid := humanaudit.FindPickablePixel(buf, w, h, []uint32{1}, cam, nil)
	if cid != 1 || px < 10 || px > 19 || py < 10 || py > 19 {
		t.Fatalf("FindPickablePixel preferred = (%d,%d,comp=%d), want inside [10..19,10..19] comp=1", px, py, cid)
	}

	// Empty buffer falls back to center with compID=0.
	empty := &humanaudit.SlicePickBuffer{Width: w, Height: h, IDs: make([]uint32, w*h)}
	cx, cy, ccid := humanaudit.FindPickablePixel(empty, w, h, []uint32{1}, cam, nil)
	if cx != w/2 || cy != h/2 || ccid != 0 {
		t.Fatalf("empty FindPickablePixel = (%d,%d,%d), want (%d,%d,0)", cx, cy, ccid, w/2, h/2)
	}
}

func TestProjectScreenBBoxes(t *testing.T) {
	mesh := &scene.MeshBuffer{
		Positions: []float32{
			-1, -1, 0,
			1, -1, 0,
			0, 1, 0,
		},
		Indices:     []uint32{0, 1, 2},
		ComponentID: []uint32{1},
	}
	cam := camera.DefaultIso()
	entities := []humanaudit.EntityMeta{
		{CompID: 1, ID: "body-1", Kind: "solid", Origin: math3d.Vec3{}},
		{CompID: 0, ID: "sensor-1", Kind: "hardware", Origin: math3d.Vec3{X: 0.5, Y: 0, Z: 0.5}},
	}
	bboxes := humanaudit.ProjectScreenBBoxes(mesh, entities, 960, 540, cam)
	if len(bboxes) != 2 {
		t.Fatalf("ProjectScreenBBoxes len = %d, want 2", len(bboxes))
	}
	if !bboxes[0].Visible || bboxes[0].ID != "body-1" || bboxes[0].MaxX <= bboxes[0].MinX {
		t.Fatalf("unexpected mesh bbox: %+v", bboxes[0])
	}
	if !bboxes[1].Visible || bboxes[1].ID != "sensor-1" {
		t.Fatalf("unexpected point bbox: %+v", bboxes[1])
	}
}
