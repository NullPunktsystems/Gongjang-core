package cse

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/f32"
)

func TestPlaceVertexLabelRectNoAxisOrTagOverlaps(t *testing.T) {
	sec := Section{
		StationX: 0,
		Width:    1.2,
		Height:   1.2,
		Shape:    "ellipse",
		ExpTop:   2.0,
		ExpBot:   2.0,
	}
	pts := ContourPoints(sec, DefaultVertexCount)

	for _, sz := range []image.Point{
		image.Pt(280, 248),
		image.Pt(304, 248),
		image.Pt(320, 286),
	} {
		pxPerM := autoFitPxPerM(sz, sec)
		cx := float32(sz.X) * 0.5
		cy := float32(sz.Y) * 0.48
		originPt := f32.Pt(cx, cy)

		tagH := 18
		reserved := []image.Rectangle{
			image.Rect(max(4, sz.X-56), 4, sz.X-4, 32),                                           // Fit
			image.Rect(4, sz.Y-28, min(sz.X-4, 156), sz.Y-4),                                     // Coord pill
			image.Rect(int(originPt.X)+6, 4, int(originPt.X)+66, 4+tagH),                         // TOP (+Z)
			image.Rect(int(originPt.X)+6, sz.Y-tagH-4, int(originPt.X)+66, sz.Y-4),               // BTM (-Z)
			image.Rect(4, int(originPt.Y)-tagH-6, 4+46, int(originPt.Y)-6),                       // L (-Y)
			image.Rect(sz.X-50, int(originPt.Y)-tagH-6, sz.X-4, int(originPt.Y)-6),               // R (+Y)
		}

		labelSz := image.Pt(18, 16)
		for i, p := range pts {
			if i%2 != 0 {
				continue
			}
			screenPt := f32.Pt(cx+float32(p[0]*pxPerM), cy-float32(p[1]*pxPerM))
			r := placeVertexLabelRect(screenPt, originPt, labelSz, sz, 18, 26, reserved)

			for j, res := range reserved {
				if r.Overlaps(res) {
					t.Errorf("sz=%v vert=%d rect=%v overlaps reserved[%d]=%v", sz, i, r, j, res)
				}
			}

			// Vertices 0 (top) and 16 (bottom) must stay strictly clear of the vertical Z axis.
			if i == 0 || i == 16 {
				axisX := int(originPt.X)
				if r.Min.X <= axisX && r.Max.X >= axisX {
					t.Errorf("sz=%v vert=%d rect=%v crosses vertical Z axis x=%d", sz, i, r, axisX)
				}
			}

			// Vertices 8 (left) and 24 (right) must stay strictly below the horizontal Y axis.
			if i == 8 || i == 24 {
				axisY := int(originPt.Y)
				if r.Min.Y <= axisY {
					t.Errorf("sz=%v vert=%d rect=%v should sit below horizontal Y axis y=%d", sz, i, r, axisY)
				}
			}
		}
	}
}
