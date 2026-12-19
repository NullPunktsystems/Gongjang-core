package cse

import (
	"image"
	"image/color"
	"math"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type tangentHandleHit struct {
	vertIdx int
	isOut   bool
	pos     f32.Point
}

func collectVisibleTangentHandles(
	sec Section,
	selected map[int]bool,
	activeVert int,
	dragVert int,
	toScreen func(yM, zM float64) f32.Point,
) []tangentHandleHit {
	n := len(sec.ContourYZ)
	if !sec.SmoothContour || n < 3 {
		return nil
	}
	shown := make(map[int]bool, len(selected)+2)
	for idx := range selected {
		if idx >= 0 && idx < n {
			shown[idx] = true
		}
	}
	if activeVert >= 0 && activeVert < n {
		shown[activeVert] = true
	}
	if dragVert >= 0 && dragVert < n {
		shown[dragVert] = true
	}
	if len(shown) == 0 {
		return nil
	}

	out := make([]tangentHandleHit, 0, len(shown)*2)
	for i := 0; i < n; i++ {
		if !shown[i] {
			continue
		}
		pt := sanitizePoint(sec.ContourYZ[i])
		inOff, outOff := EffectiveTangents(sec, i)
		if !sec.OpenLoop || i > 0 {
			hy, hz := applyTransformYZ(sec, pt[0]+inOff[0], pt[1]+inOff[1])
			out = append(out, tangentHandleHit{
				vertIdx: i,
				isOut:   false,
				pos:     toScreen(hy, hz),
			})
		}
		if !sec.OpenLoop || i < n-1 {
			hy, hz := applyTransformYZ(sec, pt[0]+outOff[0], pt[1]+outOff[1])
			out = append(out, tangentHandleHit{
				vertIdx: i,
				isOut:   true,
				pos:     toScreen(hy, hz),
			})
		}
	}
	return out
}

func nearestTangentHandle(handles []tangentHandleHit, pos f32.Point, maxDistPx float64) (vertIdx int, isOut bool, ok bool) {
	bestD := maxDistPx
	vertIdx = -1
	for _, h := range handles {
		d := math.Hypot(float64(h.pos.X-pos.X), float64(h.pos.Y-pos.Y))
		if d <= bestD {
			bestD = d
			vertIdx = h.vertIdx
			isOut = h.isOut
			ok = true
		}
	}
	return vertIdx, isOut, ok
}

func drawContourCurve(
	ops *op.Ops,
	sec Section,
	verts []f32.Point,
	open bool,
	startDeg, endDeg float64,
	toScreen func(yM, zM float64) f32.Point,
	contourCol color.NRGBA,
) {
	var ring clip.Path
	ring.Begin(ops)
	if len(sec.ContourYZ) >= 3 && sec.SmoothContour {
		n := len(sec.ContourYZ)
		nSegs := n
		if open {
			nSegs = n - 1
		}
		for i := 0; i < nSegs; i++ {
			p0, c1, c2, p1, ok := SegmentBezier(sec, i)
			if !ok {
				continue
			}
			sp0 := toScreen(p0[0], p0[1])
			if i == 0 {
				ring.MoveTo(sp0)
			}
			ring.CubeTo(toScreen(c1[0], c1[1]), toScreen(c2[0], c2[1]), toScreen(p1[0], p1[1]))
		}
		if !open {
			ring.Close()
		}
	} else if len(sec.ContourYZ) >= 3 {
		for i, pt := range verts {
			if i == 0 {
				ring.MoveTo(pt)
			} else {
				ring.LineTo(pt)
			}
		}
		if !open {
			ring.Close()
		}
	} else {
		const smoothN = 64
		startRad := startDeg * math.Pi / 180.0
		endRad := endDeg * math.Pi / 180.0
		for i := 0; i <= smoothN; i++ {
			var thAng float64
			if open {
				thAng = startRad + (endRad-startRad)*float64(i)/smoothN
			} else {
				thAng = 2.0 * math.Pi * float64(i) / smoothN
			}
			y, z := EvaluatePoint(sec, thAng)
			pt := toScreen(y, z)
			if i == 0 {
				ring.MoveTo(pt)
			} else {
				ring.LineTo(pt)
			}
		}
		if !open {
			ring.Close()
		}
	}
	paint.FillShape(ops, contourCol, clip.Stroke{Path: ring.End(), Width: 1.8}.Op())
}

func drawTangentHandles(
	ops *op.Ops,
	th *theme.Theme,
	handles []tangentHandleHit,
	verts []f32.Point,
	dragVert int,
	dragOut bool,
	hoverVert int,
	hoverOut bool,
) {
	for _, h := range handles {
		if h.vertIdx < 0 || h.vertIdx >= len(verts) {
			continue
		}
		anchor := verts[h.vertIdx]
		active := (dragVert == h.vertIdx && dragOut == h.isOut) ||
			(hoverVert == h.vertIdx && hoverOut == h.isOut)

		stalkCol := th.Pal.TextMuted
		gripCol := th.Pal.TextSecondary
		r := 3
		if active {
			stalkCol = th.Pal.AccentPrimary
			gripCol = th.Pal.AccentPrimary
			r = 4
		}

		var stalk clip.Path
		stalk.Begin(ops)
		stalk.MoveTo(anchor)
		stalk.LineTo(h.pos)
		paint.FillShape(ops, stalkCol, clip.Stroke{Path: stalk.End(), Width: 1.1}.Op())

		gripRect := image.Rect(int(h.pos.X)-r, int(h.pos.Y)-r, int(h.pos.X)+r, int(h.pos.Y)+r)
		paint.FillShape(ops, gripCol, clip.Ellipse(gripRect).Op(ops))
	}
}

func drawHardCornerDiamond(ops *op.Ops, pt f32.Point, r float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(pt.X, pt.Y-r))
	p.LineTo(f32.Pt(pt.X+r, pt.Y))
	p.LineTo(f32.Pt(pt.X, pt.Y+r))
	p.LineTo(f32.Pt(pt.X-r, pt.Y))
	p.Close()
	paint.FillShape(ops, col, clip.Outline{Path: p.End()}.Op())
}
