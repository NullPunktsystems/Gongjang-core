package plot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/plot"
)

func TestExportPolarPNGAndSVG(t *testing.T) {
	spec := plot.PlotSpec{
		Kind:           plot.KindLine,
		Format:         plot.FormatSVG,
		Width:          640,
		Height:         400,
		Theme:          "dark",
		Title:          "CL vs Alpha (M=0.25)",
		XAxis:          plot.AxisSpec{Label: "Alpha", Unit: "deg"},
		YAxis:          plot.AxisSpec{Label: "CL"},
		ProvenanceNote: "rev:deadbeef",
		Series: []plot.SeriesData{
			{Name: "Baseline", X: []float64{-4, 0, 4, 8, 12}, Y: []float64{-0.3, 0.1, 0.5, 0.9, 1.25}},
			{Name: "Proposed", X: []float64{-4, 0, 4, 8, 12}, Y: []float64{-0.28, 0.14, 0.56, 0.98, 1.35}, Dashed: true},
		},
	}

	svg, err := plot.Export(context.Background(), spec)
	if err != nil {
		t.Fatalf("SVG export failed: %v", err)
	}
	if !strings.Contains(string(svg), "<svg") || !strings.Contains(string(svg), "<polyline") {
		t.Fatalf("invalid SVG output")
	}

	spec.Format = plot.FormatPNG
	p1, err := plot.Export(context.Background(), spec)
	if err != nil {
		t.Fatalf("PNG export 1 failed: %v", err)
	}
	p2, err := plot.Export(context.Background(), spec)
	if err != nil {
		t.Fatalf("PNG export 2 failed: %v", err)
	}
	if sha256.Sum256(p1) != sha256.Sum256(p2) {
		t.Fatalf("PNG export is not deterministic")
	}
	img, err := png.Decode(bytes.NewReader(p1))
	if err != nil || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 400 {
		t.Fatalf("invalid PNG decode: err=%v bounds=%v", err, img.Bounds())
	}
}

func TestMarchingSquaresPsContour(t *testing.T) {
	nx, ny := 20, 20
	xs := make([]float64, nx)
	ys := make([]float64, ny)
	zs := make([]float64, nx*ny)
	for i := 0; i < nx; i++ {
		xs[i] = 0.2 + float64(i)*0.1
	}
	for j := 0; j < ny; j++ {
		ys[j] = float64(j) * 1.0
	}
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			dx := xs[i] - 0.9
			dy := ys[j] - 9.0
			zs[j*nx+i] = 150.0 - 80.0*dx*dx - 1.5*dy*dy
		}
	}
	contours := plot.ExtractContours(&plot.ContourData{
		X: xs, Y: ys, Z: zs,
		Levels: []float64{0, 50, 100},
	})
	if len(contours) != 3 {
		t.Fatalf("expected 3 Ps contour levels, got %d", len(contours))
	}
	for _, cl := range contours {
		if len(cl.Segments) < 4 {
			t.Fatalf("expected closed contour segments for level %.1f, got %d", cl.Level, len(cl.Segments))
		}
	}
}

func TestMinMaxDecimatePreservesSpike(t *testing.T) {
	const n = 10000
	x := make([]float64, n)
	y := make([]float64, n)
	for i := 0; i < n; i++ {
		x[i] = float64(i) * 0.0025
		y[i] = math.Sin(x[i])
	}
	y[4321] = 9.5 // Sharp Nz transient spike
	var scratch []plot.Point2D
	dec := plot.MinMaxDecimate(x, y, 200, scratch)
	found := false
	for _, pt := range dec {
		if pt.Y == 9.5 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("MinMaxDecimate lost transient spike 9.5")
	}
}
