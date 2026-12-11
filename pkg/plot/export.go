package plot

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
)

// Export renders spec deterministically to PNG or SVG bytes.
func Export(ctx context.Context, spec PlotSpec) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if spec.Width <= 0 {
		spec.Width = 800
	}
	if spec.Height <= 0 {
		spec.Height = 480
	}
	if spec.Format == "" {
		spec.Format = FormatPNG
	}
	lay := ComputeLayout(spec)
	if spec.Format == FormatSVG {
		return exportSVG(spec, lay), nil
	}
	return exportPNG(spec, lay)
}

var defaultPalette = []color.RGBA{
	{R: 59, G: 130, B: 246, A: 255},  // Blue
	{R: 245, G: 158, B: 11, A: 255},  // Amber
	{R: 34, G: 197, B: 94, A: 255},   // Green
	{R: 168, G: 85, B: 247, A: 255},  // Violet (AI Ghost / Compare)
	{R: 239, G: 68, B: 68, A: 255},   // Red
	{R: 56, G: 189, B: 248, A: 255},  // Cyan
}

func seriesColor(idx int, c color.RGBA) color.RGBA {
	if c.A != 0 {
		return c
	}
	return defaultPalette[idx%len(defaultPalette)]
}

func themeColors(dark bool) (bg, panel, grid, axis, text color.RGBA) {
	if dark {
		return color.RGBA{15, 18, 22, 255},
			color.RGBA{22, 26, 32, 255},
			color.RGBA{38, 45, 56, 255},
			color.RGBA{100, 116, 139, 255},
			color.RGBA{230, 237, 243, 255}
	}
	return color.RGBA{255, 255, 255, 255},
		color.RGBA{244, 246, 249, 255},
		color.RGBA{205, 213, 224, 255},
		color.RGBA{71, 85, 105, 255},
		color.RGBA{15, 23, 42, 255}
}

func rgbaHex(c color.RGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func exportSVG(spec PlotSpec, lay ComputedLayout) []byte {
	dark := spec.Theme != "light"
	bg, panel, grid, axisCol, textCol := themeColors(dark)
	r := lay.PlotRect

	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>`+"\n")
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`+"\n",
		spec.Width, spec.Height, spec.Width, spec.Height)
	fmt.Fprintf(&b, `<rect width="100%%" height="100%%" fill="%s"/>`+"\n", rgbaHex(bg))
	fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" stroke="%s" stroke-width="1"/>`+"\n",
		r.X0, r.Y0, r.X1-r.X0, r.Y1-r.Y0, rgbaHex(panel), rgbaHex(axisCol))

	// Gridlines & ticks
	for _, xt := range lay.XTicks {
		px := lay.MapX(xt, spec.XAxis)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1"/>`+"\n",
			px, r.Y0, px, r.Y1, rgbaHex(grid))
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="%s" font-family="monospace" font-size="10" text-anchor="middle">%s</text>`+"\n",
			px, r.Y1+14, rgbaHex(textCol), FormatTick(xt))
	}
	for _, yt := range lay.YTicks {
		py := lay.MapY(yt, spec.YAxis)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1"/>`+"\n",
			r.X0, py, r.X1, py, rgbaHex(grid))
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="%s" font-family="monospace" font-size="10" text-anchor="end">%s</text>`+"\n",
			r.X0-6, py+3, rgbaHex(textCol), FormatTick(yt))
	}

	// Specialized s-plane constant damping rays
	if spec.Kind == KindSPlane {
		ox := lay.MapX(0, spec.XAxis)
		oy := lay.MapY(0, spec.YAxis)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-dasharray="4,3"/>`+"\n",
			ox, r.Y0, ox, r.Y1, rgbaHex(axisCol))
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-dasharray="4,3"/>`+"\n",
			r.X0, oy, r.X1, oy, rgbaHex(axisCol))
	}

	// Annotations
	for _, an := range spec.Annotations {
		x0, y0 := lay.MapX(an.X0, spec.XAxis), lay.MapY(an.Y0, spec.YAxis)
		x1, y1 := lay.MapX(an.X1, spec.XAxis), lay.MapY(an.Y1, spec.YAxis)
		col := seriesColor(0, an.Color)
		if an.IsBox {
			rx, ry := math.Min(x0, x1), math.Min(y0, y1)
			rw, rh := math.Abs(x1-x0), math.Abs(y1-y0)
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" fill-opacity="0.16" stroke="%s" stroke-width="1"/>`+"\n",
				rx, ry, rw, rh, rgbaHex(col), rgbaHex(col))
		} else {
			fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.2" stroke-dasharray="5,3"/>`+"\n",
				x0, y0, x1, y1, rgbaHex(col))
		}
	}

	// Contours (marching squares)
	for ci, cl := range lay.Contours {
		col := defaultPalette[ci%len(defaultPalette)]
		for _, seg := range cl.Segments {
			x0, y0 := lay.MapX(seg[0].X, spec.XAxis), lay.MapY(seg[0].Y, spec.YAxis)
			x1, y1 := lay.MapX(seg[1].X, spec.XAxis), lay.MapY(seg[1].Y, spec.YAxis)
			fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.3"/>`+"\n",
				x0, y0, x1, y1, rgbaHex(col))
		}
	}

	// Data series
	for si, s := range spec.Series {
		col := seriesColor(si, s.Color)
		n := min(len(s.X), len(s.Y))
		if n == 0 {
			continue
		}
		if !s.Points && n >= 2 {
			var pts strings.Builder
			for i := 0; i < n; i++ {
				if i > 0 {
					pts.WriteByte(' ')
				}
				fmt.Fprintf(&pts, "%.1f,%.1f", lay.MapX(s.X[i], spec.XAxis), lay.MapY(s.Y[i], spec.YAxis))
			}
			dash := ""
			if s.Dashed {
				dash = ` stroke-dasharray="6,4"`
			}
			fmt.Fprintf(&b, `<polyline fill="none" stroke="%s" stroke-width="1.8"%s points="%s"/>`+"\n",
				rgbaHex(col), dash, pts.String())
		} else {
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.5" fill="%s"/>`+"\n",
					lay.MapX(s.X[i], spec.XAxis), lay.MapY(s.Y[i], spec.YAxis), rgbaHex(col))
			}
		}
	}

	// Title & axis labels
	if spec.Title != "" {
		fmt.Fprintf(&b, `<text x="%.1f" y="20" fill="%s" font-family="sans-serif" font-size="13" font-weight="600" text-anchor="middle">%s</text>`+"\n",
			float64(spec.Width)*0.5, rgbaHex(textCol), escapeXML(spec.Title))
	}
	xLabel := spec.XAxis.Label
	if spec.XAxis.Unit != "" {
		xLabel += " [" + spec.XAxis.Unit + "]"
	}
	if xLabel != "" {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="%s" font-family="sans-serif" font-size="11" text-anchor="middle">%s</text>`+"\n",
			0.5*(r.X0+r.X1), float64(spec.Height)-10, rgbaHex(textCol), escapeXML(xLabel))
	}
	if spec.ProvenanceNote != "" {
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" fill="%s" font-family="monospace" font-size="9" text-anchor="end">%s</text>`+"\n",
			float64(spec.Width)-8, float64(spec.Height)-6, rgbaHex(axisCol), escapeXML(spec.ProvenanceNote))
	}
	b.WriteString("</svg>\n")
	return []byte(b.String())
}

func exportPNG(spec PlotSpec, lay ComputedLayout) ([]byte, error) {
	dark := spec.Theme != "light"
	bg, panel, grid, axisCol, _ := themeColors(dark)
	img := image.NewRGBA(image.Rect(0, 0, spec.Width, spec.Height))

	fillRect(img, 0, 0, spec.Width, spec.Height, bg)
	r := lay.PlotRect
	rx0, ry0, rx1, ry1 := int(r.X0), int(r.Y0), int(r.X1), int(r.Y1)
	fillRect(img, rx0, ry0, rx1, ry1, panel)

	for _, xt := range lay.XTicks {
		px := int(math.Round(lay.MapX(xt, spec.XAxis)))
		drawLine(img, px, ry0, px, ry1, grid, false)
	}
	for _, yt := range lay.YTicks {
		py := int(math.Round(lay.MapY(yt, spec.YAxis)))
		drawLine(img, rx0, py, rx1, py, grid, false)
	}
	drawRectBorder(img, rx0, ry0, rx1, ry1, axisCol)

	for _, an := range spec.Annotations {
		x0, y0 := int(lay.MapX(an.X0, spec.XAxis)), int(lay.MapY(an.Y0, spec.YAxis))
		x1, y1 := int(lay.MapX(an.X1, spec.XAxis)), int(lay.MapY(an.Y1, spec.YAxis))
		col := seriesColor(0, an.Color)
		if an.IsBox {
			blendRect(img, min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1), col, 0.16)
		} else {
			drawLine(img, x0, y0, x1, y1, col, true)
		}
	}

	for ci, cl := range lay.Contours {
		col := defaultPalette[ci%len(defaultPalette)]
		for _, seg := range cl.Segments {
			x0, y0 := int(lay.MapX(seg[0].X, spec.XAxis)), int(lay.MapY(seg[0].Y, spec.YAxis))
			x1, y1 := int(lay.MapX(seg[1].X, spec.XAxis)), int(lay.MapY(seg[1].Y, spec.YAxis))
			drawLine(img, x0, y0, x1, y1, col, false)
		}
	}

	for si, s := range spec.Series {
		col := seriesColor(si, s.Color)
		n := min(len(s.X), len(s.Y))
		if !s.Points {
			for i := 0; i < n-1; i++ {
				x0, y0 := int(lay.MapX(s.X[i], spec.XAxis)), int(lay.MapY(s.Y[i], spec.YAxis))
				x1, y1 := int(lay.MapX(s.X[i+1], spec.XAxis)), int(lay.MapY(s.Y[i+1], spec.YAxis))
				drawLine(img, x0, y0, x1, y1, col, s.Dashed)
			}
		} else {
			for i := 0; i < n; i++ {
				cx, cy := int(lay.MapX(s.X[i], spec.XAxis)), int(lay.MapY(s.Y[i], spec.YAxis))
				fillRect(img, cx-2, cy-2, cx+3, cy+3, col)
			}
		}
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func blendRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA, a float64) {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	inv := 1.0 - a
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			dst := img.RGBAAt(x, y)
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(float64(c.R)*a + float64(dst.R)*inv),
				G: uint8(float64(c.G)*a + float64(dst.G)*inv),
				B: uint8(float64(c.B)*a + float64(dst.B)*inv),
				A: 255,
			})
		}
	}
}

func drawRectBorder(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	drawLine(img, x0, y0, x1, y0, c, false)
	drawLine(img, x0, y1, x1, y1, c, false)
	drawLine(img, x0, y0, x0, y1, c, false)
	drawLine(img, x1, y0, x1, y1, c, false)
}

func drawLine(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA, dashed bool) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	steps := max(dx, dy)
	if steps == 0 {
		return
	}
	b := img.Bounds()
	for i := 0; i <= steps; i++ {
		if dashed && (i/5)%2 == 1 {
			continue
		}
		t := float64(i) / float64(steps)
		x := x0 + int(math.Round(float64(x1-x0)*t))
		y := y0 + int(math.Round(float64(y1-y0)*t))
		if x >= b.Min.X && x < b.Max.X && y >= b.Min.Y && y < b.Max.Y {
			img.SetRGBA(x, y, c)
		}
	}
}

func escapeXML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
