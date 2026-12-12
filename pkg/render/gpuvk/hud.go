package gpuvk

import (
	"fmt"
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func drawHUD(img *image.RGBA, s *scene.Scene, opts swrast.Options) {
	if img == nil || s == nil {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 8 || h < 8 {
		return
	}
	aspect := float64(w) / float64(h)
	vp := opts.Camera.ViewProj(aspect)

	if opts.Shading == swrast.ShadingPathTrace {
		drawPathTraceCADOverlays2D(img, s, opts.Camera, vp)
	}
	if len(s.ControlPoints) > 0 && len(s.ActiveLoop) > 0 {
		drawControlPoints2D(img, s.ControlPoints, vp)
	}
	if opts.ShowMarkers && len(s.Markers) > 0 {
		drawMarkers2D(img, s.Markers, vp)
	}
	if opts.ShowTriad {
		drawTriad2D(img, opts.Camera)
	}
	if opts.ShowColorbar && s.Aero != nil && opts.Shading == swrast.ShadingColormap {
		drawColorbar2D(img, colormap.Lookup(opts.ColormapName), s.Aero.MinVal, s.Aero.MaxVal, opts.DarkTheme)
	}
}

func drawMarkers2D(img *image.RGBA, markers []scene.Marker, vp camera.Mat4) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	pix := img.Pix
	stride := img.Stride
	for _, mk := range markers {
		cx, cy, _, cw := vp.TransformPoint(float32(mk.Position.X), float32(mk.Position.Y), float32(mk.Position.Z))
		if cw <= 1e-4 {
			continue
		}
		px := int((cx/cw + 1) * halfW)
		py := int((1 - cy/cw) * halfH)
		col := mk.Color
		if col.A == 0 {
			col = color.RGBA{R: 234, G: 179, B: 8, A: 255}
		}
		if mk.Kind == scene.MarkerCG {
			const r = float32(9.0)
			const ir = 10
			blackQ := color.RGBA{R: 24, G: 27, B: 32, A: 255}
			yellowQ := color.RGBA{R: 234, G: 179, B: 8, A: 255}
			outline := color.RGBA{R: 17, G: 20, B: 24, A: 255}
			for dy := -ir; dy <= ir; dy++ {
				y := py + dy
				if y < 0 || y >= h {
					continue
				}
				for dx := -ir; dx <= ir; dx++ {
					x := px + dx
					if x < 0 || x >= w {
						continue
					}
					dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
					if dist > r+0.75 {
						continue
					}
					var c color.RGBA
					if dist >= r-1.05 {
						c = outline
					} else if (dx >= 0 && dy < 0) || (dx < 0 && dy >= 0) {
						c = blackQ
					} else {
						c = yellowQ
					}
					cov := clamp01(r + 0.5 - dist)
					off := y*stride + x*4
					if cov >= 0.999 {
						pix[off] = c.R
						pix[off+1] = c.G
						pix[off+2] = c.B
						pix[off+3] = 255
					} else if cov > 0.001 {
						inv := 1.0 - cov
						pix[off] = clampU8f(float32(c.R)*cov + float32(pix[off])*inv)
						pix[off+1] = clampU8f(float32(c.G)*cov + float32(pix[off+1])*inv)
						pix[off+2] = clampU8f(float32(c.B)*cov + float32(pix[off+2])*inv)
					}
				}
			}
			continue
		}
		const r = float32(5.5)
		const ir = 6
		for dy := -ir; dy <= ir; dy++ {
			y := py + dy
			if y < 0 || y >= h {
				continue
			}
			for dx := -ir; dx <= ir; dx++ {
				x := px + dx
				if x < 0 || x >= w {
					continue
				}
				dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
				if dist > r+0.5 {
					continue
				}
				cov := clamp01(r + 0.5 - dist)
				off := y*stride + x*4
				inv := 1.0 - cov
				pix[off] = clampU8f(float32(col.R)*cov + float32(pix[off])*inv)
				pix[off+1] = clampU8f(float32(col.G)*cov + float32(pix[off+1])*inv)
				pix[off+2] = clampU8f(float32(col.B)*cov + float32(pix[off+2])*inv)
				pix[off+3] = 255
			}
		}
	}
}

func drawControlPoints2D(img *image.RGBA, pts []math3d.Vec3, vp camera.Mat4) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	pix := img.Pix
	stride := img.Stride
	fillCol := color.RGBA{R: 226, G: 238, B: 252, A: 255}
	ringCol := color.RGBA{R: 59, G: 130, B: 246, A: 255}
	const r = float32(1.5)
	const ir = 2
	for _, pt := range pts {
		cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
		if cw <= 1e-4 {
			continue
		}
		fpx := (cx/cw + 1) * halfW
		fpy := (1 - cy/cw) * halfH
		px := int(math.Round(float64(fpx)))
		py := int(math.Round(float64(fpy)))
		for dy := -ir; dy <= ir; dy++ {
			y := py + dy
			if y < 0 || y >= h {
				continue
			}
			for dx := -ir; dx <= ir; dx++ {
				x := px + dx
				if x < 0 || x >= w {
					continue
				}
				ddx := float32(x) - fpx
				ddy := float32(y) - fpy
				dist := float32(math.Sqrt(float64(ddx*ddx + ddy*ddy)))
				if dist > r+0.6 {
					continue
				}
				col := fillCol
				if dist > r-0.55 {
					col = ringCol
				}
				cov := clamp01(r + 0.5 - dist)
				off := y*stride + x*4
				inv := 1.0 - cov
				pix[off] = clampU8f(float32(col.R)*cov + float32(pix[off])*inv)
				pix[off+1] = clampU8f(float32(col.G)*cov + float32(pix[off+1])*inv)
				pix[off+2] = clampU8f(float32(col.B)*cov + float32(pix[off+2])*inv)
				pix[off+3] = 255
			}
		}
	}
}

func drawTriad2D(img *image.RGBA, cam camera.State) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 80 || h < 80 {
		return
	}
	r, u, _ := cam.Basis()
	ox, oy := 36, h-36
	const L = 24.0
	axes := [3]struct {
		v   [3]float64
		col color.RGBA
	}{
		{[3]float64{1, 0, 0}, color.RGBA{R: 224, G: 82, B: 82, A: 255}},
		{[3]float64{0, 1, 0}, color.RGBA{R: 76, G: 185, B: 99, A: 255}},
		{[3]float64{0, 0, 1}, color.RGBA{R: 74, G: 144, B: 226, A: 255}},
	}
	for _, ax := range axes {
		dx := r.X*ax.v[0] + r.Y*ax.v[1] + r.Z*ax.v[2]
		dy := u.X*ax.v[0] + u.Y*ax.v[1] + u.Z*ax.v[2]
		drawAALine2D(img, float32(ox), float32(oy), float32(ox)+float32(dx*L), float32(oy)-float32(dy*L), ax.col)
	}
}

func drawAALine2D(img *image.RGBA, x0, y0, x1, y1 float32, col color.RGBA) {
	drawAALineAlpha2D(img, x0, y0, x1, y1, col, 1.0)
}

func drawAALineAlpha2D(img *image.RGBA, x0, y0, x1, y1 float32, col color.RGBA, alpha float32) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pix := img.Pix
	stride := img.Stride
	dx := x1 - x0
	dy := y1 - y0
	dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
	steps := int(math.Ceil(float64(dist) * 2.0))
	if steps < 1 {
		return
	}
	blend := func(x, y int, a float32) {
		a *= alpha
		if x < 0 || y < 0 || x >= w || y >= h || a <= 0 {
			return
		}
		if a > 1 {
			a = 1
		}
		off := y*stride + x*4
		inv := 1.0 - a
		pix[off] = clampU8f(float32(col.R)*a + float32(pix[off])*inv)
		pix[off+1] = clampU8f(float32(col.G)*a + float32(pix[off+1])*inv)
		pix[off+2] = clampU8f(float32(col.B)*a + float32(pix[off+2])*inv)
		pix[off+3] = 255
	}
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		fx := x0 + dx*t
		fy := y0 + dy*t
		ix := int(math.Floor(float64(fx)))
		iy := int(math.Floor(float64(fy)))
		rx := fx - float32(ix)
		ry := fy - float32(iy)
		blend(ix, iy, (1-rx)*(1-ry))
		blend(ix+1, iy, rx*(1-ry))
		blend(ix, iy+1, (1-rx)*ry)
		blend(ix+1, iy+1, rx*ry)
	}
}

func projectPoint2D(pt math3d.Vec3, vp camera.Mat4, halfW, halfH float32) (float32, float32, bool) {
	cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
	if cw <= 1e-4 {
		return 0, 0, false
	}
	return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, true
}

func drawPolyline3D(img *image.RGBA, pts []math3d.Vec3, vp camera.Mat4, col color.RGBA, alpha float32, bold bool) {
	if len(pts) < 2 {
		return
	}
	halfW := float32(img.Bounds().Dx()) * 0.5
	halfH := float32(img.Bounds().Dy()) * 0.5
	for i := 0; i < len(pts); i++ {
		j := (i + 1) % len(pts)
		if j == 0 && len(pts) < 3 {
			break
		}
		x0, y0, ok0 := projectPoint2D(pts[i], vp, halfW, halfH)
		x1, y1, ok1 := projectPoint2D(pts[j], vp, halfW, halfH)
		if !ok0 || !ok1 {
			continue
		}
		drawAALineAlpha2D(img, x0, y0, x1, y1, col, alpha)
		if bold {
			drawAALineAlpha2D(img, x0+0.8, y0, x1+0.8, y1, col, alpha*0.85)
			drawAALineAlpha2D(img, x0, y0+0.8, x1, y1+0.8, col, alpha*0.85)
		}
	}
}

func drawFilledCircle2D(img *image.RGBA, cx, cy, radius float32, col color.RGBA) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	pix := img.Pix
	stride := img.Stride
	ir := int(math.Ceil(float64(radius))) + 1
	icx := int(math.Round(float64(cx)))
	icy := int(math.Round(float64(cy)))
	for dy := -ir; dy <= ir; dy++ {
		y := icy + dy
		if y < 0 || y >= h {
			continue
		}
		for dx := -ir; dx <= ir; dx++ {
			x := icx + dx
			if x < 0 || x >= w {
				continue
			}
			ddx := float32(x) - cx
			ddy := float32(y) - cy
			dist := float32(math.Sqrt(float64(ddx*ddx + ddy*ddy)))
			if dist > radius+0.6 {
				continue
			}
			cov := clamp01(radius + 0.5 - dist)
			off := y*stride + x*4
			inv := 1.0 - cov
			pix[off] = clampU8f(float32(col.R)*cov + float32(pix[off])*inv)
			pix[off+1] = clampU8f(float32(col.G)*cov + float32(pix[off+1])*inv)
			pix[off+2] = clampU8f(float32(col.B)*cov + float32(pix[off+2])*inv)
			pix[off+3] = 255
		}
	}
}

func drawPathTraceCADOverlays2D(img *image.RGBA, s *scene.Scene, cam camera.State, vp camera.Mat4) {
	stationCol := color.RGBA{R: 168, G: 85, B: 247, A: 255}
	for _, loop := range s.StationLoops {
		drawPolyline3D(img, loop, vp, stationCol, 0.42, false)
	}
	if len(s.ActiveLoop) >= 2 {
		activeCol := color.RGBA{R: 232, G: 121, B: 249, A: 255}
		drawPolyline3D(img, s.ActiveLoop, vp, activeCol, 0.95, true)
	}
	if s.Gizmo == nil || !s.Gizmo.Visible {
		return
	}
	halfW := float32(img.Bounds().Dx()) * 0.5
	halfH := float32(img.Bounds().Dy()) * 0.5
	ox, oy, ok := projectPoint2D(s.Gizmo.Origin, vp, halfW, halfH)
	if !ok {
		return
	}
	axisLen := float64(gizmoScaleForCamera(s.Gizmo, cam))
	axes := [3]struct {
		dir math3d.Vec3
		col color.RGBA
	}{
		{math3d.Vec3{X: 1, Y: 0, Z: 0}, color.RGBA{R: 217, G: 74, B: 74, A: 255}},
		{math3d.Vec3{X: 0, Y: 1, Z: 0}, color.RGBA{R: 60, G: 168, B: 92, A: 255}},
		{math3d.Vec3{X: 0, Y: 0, Z: 1}, color.RGBA{R: 59, G: 130, B: 246, A: 255}},
	}
	highlight := color.RGBA{R: 250, G: 204, B: 21, A: 255}
	for i, ax := range axes {
		tip := s.Gizmo.Origin.Add(ax.dir.Scale(axisLen))
		tx, ty, tok := projectPoint2D(tip, vp, halfW, halfH)
		if !tok {
			continue
		}
		col := ax.col
		if s.Gizmo.ActiveAxis == i {
			col = highlight
		}
		// Thick anti-aliased axis shaft.
		dx, dy := tx-ox, ty-oy
		l := float32(math.Hypot(float64(dx), float64(dy)))
		if l < 2.0 {
			continue
		}
		nx, ny := -dy/l, dx/l
		drawAALineAlpha2D(img, ox, oy, tx, ty, col, 1.0)
		drawAALineAlpha2D(img, ox+nx, oy+ny, tx+nx, ty+ny, col, 0.85)
		drawAALineAlpha2D(img, ox-nx, oy-ny, tx-nx, ty-ny, col, 0.85)
		if s.Gizmo.Mode == scene.GizmoScale {
			// Square handle cap for Scale mode.
			drawFilledCircle2D(img, tx, ty, 5.0, col)
		} else {
			// Crisp arrowhead for Translate mode.
			ux, uy := dx/l, dy/l
			headLen := float32(10.0)
			headW := float32(4.5)
			bx, by := tx-ux*headLen, ty-uy*headLen
			drawAALineAlpha2D(img, tx, ty, bx+nx*headW, by+ny*headW, col, 1.0)
			drawAALineAlpha2D(img, tx, ty, bx-nx*headW, by-ny*headW, col, 1.0)
			drawAALineAlpha2D(img, bx+nx*headW, by+ny*headW, bx-nx*headW, by-ny*headW, col, 0.9)
		}
	}
	drawFilledCircle2D(img, ox, oy, 3.8, color.RGBA{R: 241, G: 245, B: 249, A: 255})
}

func drawColorbar2D(img *image.RGBA, lut *colormap.LUT, minVal, maxVal float32, dark bool) {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w < 100 || h < 140 {
		return
	}
	barW := 14
	barH := min(220, h-60)
	x0 := w - barW - 18
	y0 := (h - barH) / 2
	border := color.RGBA{R: 60, G: 72, B: 88, A: 255}
	textCol := color.RGBA{R: 214, G: 224, B: 236, A: 255}
	if !dark {
		border = color.RGBA{R: 120, G: 132, B: 148, A: 255}
		textCol = color.RGBA{R: 32, G: 42, B: 56, A: 255}
	}
	for y := 0; y < barH; y++ {
		t := 1.0 - float32(y)/float32(max(barH-1, 1))
		c := lut.Sample(t)
		for x := 0; x < barW; x++ {
			col := c
			if x == 0 || x == barW-1 || y == 0 || y == barH-1 {
				col = border
			}
			img.SetRGBA(x0+x, y0+y, col)
		}
	}
	midVal := 0.5 * (minVal + maxVal)
	bgCol := color.RGBA{R: 18, G: 22, B: 28, A: 210}
	if !dark {
		bgCol = color.RGBA{R: 244, G: 246, B: 250, A: 225}
	}
	labels := [3]struct {
		text string
		y    int
	}{
		{formatScaleVal(maxVal), y0},
		{formatScaleVal(midVal), y0 + barH/2 - 5},
		{formatScaleVal(minVal), y0 + barH - 10},
	}
	for _, lb := range labels {
		drawBitmapTextRightScaled2D(img, x0-6, lb.y, lb.text, textCol, bgCol, 2)
	}
}

func formatScaleVal(v float32) string {
	av := v
	if av < 0 {
		av = -av
	}
	switch {
	case av >= 100:
		return fmt.Sprintf("%.0f", v)
	case av >= 10:
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

var miniFont3x5 = map[byte][5]uint8{
	'0': {0b111, 0b101, 0b101, 0b101, 0b111},
	'1': {0b010, 0b110, 0b010, 0b010, 0b111},
	'2': {0b111, 0b001, 0b111, 0b100, 0b111},
	'3': {0b111, 0b001, 0b111, 0b001, 0b111},
	'4': {0b101, 0b101, 0b111, 0b001, 0b001},
	'5': {0b111, 0b100, 0b111, 0b001, 0b111},
	'6': {0b111, 0b100, 0b111, 0b101, 0b111},
	'7': {0b111, 0b001, 0b010, 0b010, 0b010},
	'8': {0b111, 0b101, 0b111, 0b101, 0b111},
	'9': {0b111, 0b101, 0b111, 0b001, 0b111},
	'-': {0b000, 0b000, 0b111, 0b000, 0b000},
	'+': {0b000, 0b010, 0b111, 0b010, 0b000},
	'.': {0b000, 0b000, 0b000, 0b000, 0b010},
}

func drawBitmapTextRightScaled2D(img *image.RGBA, rightX, topY int, text string, col, bg color.RGBA, scale int) {
	if len(text) == 0 || scale < 1 {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	charAdv := 4 * scale
	totalW := len(text)*charAdv - scale
	totalH := 5 * scale
	startX := rightX - totalW

	padX, padY := 3, 2
	alpha := float32(bg.A) / 255.0
	inv := 1.0 - alpha
	pix := img.Pix
	stride := img.Stride
	for py := topY - padY; py < topY+totalH+padY; py++ {
		if py < 0 || py >= h {
			continue
		}
		for px := startX - padX; px < startX+totalW+padX; px++ {
			if px < 0 || px >= w {
				continue
			}
			off := py*stride + px*4
			pix[off] = clampU8f(float32(bg.R)*alpha + float32(pix[off])*inv)
			pix[off+1] = clampU8f(float32(bg.G)*alpha + float32(pix[off+1])*inv)
			pix[off+2] = clampU8f(float32(bg.B)*alpha + float32(pix[off+2])*inv)
		}
	}

	for i := 0; i < len(text); i++ {
		glyph, ok := miniFont3x5[text[i]]
		if !ok {
			continue
		}
		gx := startX + i*charAdv
		for row := 0; row < 5; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 3; colIdx++ {
				if (bits>>(2-colIdx))&1 == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					py := topY + row*scale + dy
					if py < 0 || py >= h {
						continue
					}
					for dx := 0; dx < scale; dx++ {
						px := gx + colIdx*scale + dx
						if px >= 0 && px < w {
							img.SetRGBA(px, py, col)
						}
					}
				}
			}
		}
	}
}
