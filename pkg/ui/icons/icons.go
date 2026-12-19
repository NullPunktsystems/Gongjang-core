// Package icons provides a shared registry of crisp 24x24 geometric CAD/EDA
// vector icons rendered directly via Gio clip/paint paths (zero raster blur,
// zero domain imports).
package icons

import (
	"image/color"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/santokki/f32"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
)

type drawFunc func(ops *op.Ops, s, sw float32, col color.NRGBA)

var registry = map[string]drawFunc{
	"select":   drawSelect,
	"move":     drawMove,
	"scale":    drawScale,
	"rotate":   drawRotate,
	"measure":  drawMeasure,
	"ruler":    drawRuler,
	"section":  drawSection,
	"comment":  drawComment,
	"checks":   drawChecks,
	"fly":      drawFly,
	"search":   drawSearch,
	"route":    drawRoute,
	"part":     drawPart,
	"via":      drawVia,
	"pour":     drawPour,
	"keepout":  drawKeepout,
	"bug":      drawBug,
	"split":    drawSplit,
	"export":   drawExport,
	"layers":   drawLayers,
	"settings": drawSettings,
}

// Draw renders the named 24x24 vector icon scaled to sizePx in col.
// Returns false if id is not registered or ops is nil or sizePx <= 0.
func Draw(ops *op.Ops, id string, sizePx float32, col color.NRGBA) bool {
	if ops == nil || sizePx <= 0 {
		return false
	}
	fn, ok := registry[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return false
	}
	s := sizePx / 24.0
	sw := max(1.35, 1.75*s)
	fn(ops, s, sw, col)
	return true
}

// Has reports whether an icon id is registered.
func Has(id string) bool {
	_, ok := registry[strings.ToLower(strings.TrimSpace(id))]
	return ok
}

// Names returns all registered icon IDs in sorted order.
func Names() []string {
	names := make([]string, 0, len(registry))
	for k := range registry {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func strokeLines(ops *op.Ops, sw float32, col color.NRGBA, pts ...f32.Point) {
	if len(pts) < 2 {
		return
	}
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(pts[0])
	for _, pt := range pts[1:] {
		p.LineTo(pt)
	}
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: sw}.Op())
}

func strokePoly(ops *op.Ops, sw float32, col color.NRGBA, pts ...f32.Point) {
	if len(pts) < 3 {
		return
	}
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(pts[0])
	for _, pt := range pts[1:] {
		p.LineTo(pt)
	}
	p.Close()
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: sw}.Op())
}

func fillPoly(ops *op.Ops, col color.NRGBA, pts ...f32.Point) {
	if len(pts) < 3 {
		return
	}
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(pts[0])
	for _, pt := range pts[1:] {
		p.LineTo(pt)
	}
	p.Close()
	paint.FillShape(ops, col, clip.Outline{Path: p.End()}.Op())
}

func strokeCircle(ops *op.Ops, cx, cy, r, sw float32, col color.NRGBA) {
	strokeArc(ops, cx, cy, r, 0, 2*math.Pi, 24, true, sw, col)
}

func strokeArc(ops *op.Ops, cx, cy, r, startRad, endRad float32, segs int, closed bool, sw float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	for i := 0; i <= segs; i++ {
		t := float64(startRad) + (float64(endRad)-float64(startRad))*float64(i)/float64(segs)
		pt := f32.Pt(cx+r*float32(math.Cos(t)), cy+r*float32(math.Sin(t)))
		if i == 0 {
			p.MoveTo(pt)
		} else {
			p.LineTo(pt)
		}
	}
	if closed {
		p.Close()
	}
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: sw}.Op())
}

func pt(s, x, y float32) f32.Point {
	return f32.Pt(x*s, y*s)
}

func drawSelect(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokePoly(ops, sw, col,
		pt(s, 5, 3),
		pt(s, 5, 19),
		pt(s, 9.5, 14.8),
		pt(s, 13, 21),
		pt(s, 15.5, 19.6),
		pt(s, 12.2, 13.5),
		pt(s, 18.5, 13.5),
	)
}

func drawMove(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Cross axes.
	strokeLines(ops, sw, col, pt(s, 12, 3), pt(s, 12, 21))
	strokeLines(ops, sw, col, pt(s, 3, 12), pt(s, 21, 12))
	// Four arrowheads.
	strokeLines(ops, sw, col, pt(s, 9, 6), pt(s, 12, 3), pt(s, 15, 6))
	strokeLines(ops, sw, col, pt(s, 9, 18), pt(s, 12, 21), pt(s, 15, 18))
	strokeLines(ops, sw, col, pt(s, 6, 9), pt(s, 3, 12), pt(s, 6, 15))
	strokeLines(ops, sw, col, pt(s, 18, 9), pt(s, 21, 12), pt(s, 18, 15))
}

func drawScale(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Base square in lower-left.
	strokePoly(ops, sw, col, pt(s, 4, 12), pt(s, 12, 12), pt(s, 12, 20), pt(s, 4, 20))
	// Diagonal expand arrow to upper-right.
	strokeLines(ops, sw, col, pt(s, 12, 12), pt(s, 20, 4))
	strokeLines(ops, sw, col, pt(s, 14, 4), pt(s, 20, 4), pt(s, 20, 10))
}

func drawRotate(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokeArc(ops, 12*s, 12*s, 7.5*s, -0.35*math.Pi, 1.35*math.Pi, 22, false, sw, col)
	// Arrowhead at top-right of arc.
	strokeLines(ops, sw, col, pt(s, 15.5, 4), pt(s, 19, 6.2), pt(s, 16.2, 9.5))
}

func drawMeasure(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Witness ticks on left and right.
	strokeLines(ops, sw, col, pt(s, 4, 7), pt(s, 4, 17))
	strokeLines(ops, sw, col, pt(s, 20, 7), pt(s, 20, 17))
	// Dimension line + arrowheads.
	strokeLines(ops, sw, col, pt(s, 4, 12), pt(s, 20, 12))
	strokeLines(ops, sw, col, pt(s, 7.5, 9), pt(s, 4.5, 12), pt(s, 7.5, 15))
	strokeLines(ops, sw, col, pt(s, 16.5, 9), pt(s, 19.5, 12), pt(s, 16.5, 15))
}

func drawRuler(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Diagonal drafting ruler body.
	strokePoly(ops, sw, col, pt(s, 3, 16), pt(s, 16, 3), pt(s, 21, 8), pt(s, 8, 21))
	// Graduation ticks along upper-left edge.
	strokeLines(ops, sw, col, pt(s, 7, 12), pt(s, 9.2, 14.2))
	strokeLines(ops, sw, col, pt(s, 10, 9), pt(s, 12.6, 11.6))
	strokeLines(ops, sw, col, pt(s, 13, 6), pt(s, 15.2, 8.2))
}

func drawSection(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Cut plane horizontal line.
	strokeLines(ops, sw, col, pt(s, 2.5, 12), pt(s, 21.5, 12))
	// Upper half box + diagonal section hatch.
	strokePoly(ops, sw, col, pt(s, 5, 4.5), pt(s, 19, 4.5), pt(s, 19, 12), pt(s, 5, 12))
	strokeLines(ops, sw*0.85, col, pt(s, 7.5, 12), pt(s, 12.5, 4.5))
	strokeLines(ops, sw*0.85, col, pt(s, 12, 12), pt(s, 17, 4.5))
	// Lower section indicator arrows.
	strokeLines(ops, sw, col, pt(s, 7, 15), pt(s, 7, 19.5), pt(s, 9.5, 17))
	strokeLines(ops, sw, col, pt(s, 17, 15), pt(s, 17, 19.5), pt(s, 14.5, 17))
}

func drawComment(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokePoly(ops, sw, col,
		pt(s, 4, 4.5),
		pt(s, 20, 4.5),
		pt(s, 20, 15.5),
		pt(s, 11, 15.5),
		pt(s, 6.5, 20),
		pt(s, 6.5, 15.5),
		pt(s, 4, 15.5),
	)
	strokeLines(ops, sw, col, pt(s, 7.5, 8.5), pt(s, 16.5, 8.5))
	strokeLines(ops, sw, col, pt(s, 7.5, 12), pt(s, 14, 12))
}

func drawChecks(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokePoly(ops, sw, col, pt(s, 4, 4), pt(s, 20, 4), pt(s, 20, 20), pt(s, 4, 20))
	strokeLines(ops, sw*1.1, col, pt(s, 7.5, 12.2), pt(s, 10.8, 15.5), pt(s, 16.8, 8.5))
}

func drawFly(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Swept delta aircraft planform.
	strokePoly(ops, sw, col,
		pt(s, 12, 2.8),
		pt(s, 14.2, 9.5),
		pt(s, 21, 14.5),
		pt(s, 21, 16.5),
		pt(s, 14, 14.8),
		pt(s, 13.8, 18.8),
		pt(s, 16.5, 20.5),
		pt(s, 16.5, 21.6),
		pt(s, 12, 20.4),
		pt(s, 7.5, 21.6),
		pt(s, 7.5, 20.5),
		pt(s, 10.2, 18.8),
		pt(s, 10, 14.8),
		pt(s, 3, 16.5),
		pt(s, 3, 14.5),
		pt(s, 9.8, 9.5),
	)
}

func drawSearch(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokeCircle(ops, 10.5*s, 10.5*s, 6.2*s, sw, col)
	strokeLines(ops, sw*1.15, col, pt(s, 15.2, 15.2), pt(s, 20.5, 20.5))
}

func drawRoute(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Two PCB pad circles + 45-degree routed trace.
	strokeCircle(ops, 5.5*s, 18.5*s, 2.3*s, sw, col)
	strokeCircle(ops, 18.5*s, 5.5*s, 2.3*s, sw, col)
	strokeLines(ops, sw, col, pt(s, 7.5, 16.5), pt(s, 10.5, 13.5), pt(s, 10.5, 9.5), pt(s, 14.5, 5.5), pt(s, 16.2, 5.5))
}

func drawPart(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// IC package body.
	strokePoly(ops, sw, col, pt(s, 7, 5), pt(s, 17, 5), pt(s, 17, 19), pt(s, 7, 19))
	// Pin-1 notch.
	strokeLines(ops, sw*0.9, col, pt(s, 10.5, 5), pt(s, 12, 7), pt(s, 13.5, 5))
	// Left & right leads.
	for _, y := range []float32{8, 12, 16} {
		strokeLines(ops, sw, col, pt(s, 3, y), pt(s, 7, y))
		strokeLines(ops, sw, col, pt(s, 17, y), pt(s, 21, y))
	}
}

func drawVia(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokeCircle(ops, 12*s, 12*s, 7.2*s, sw*1.15, col)
	strokeCircle(ops, 12*s, 12*s, 3.0*s, sw, col)
}

func drawPour(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Chamfered copper pour polygon + hatch fill lines.
	strokePoly(ops, sw, col, pt(s, 4, 4), pt(s, 16, 4), pt(s, 20, 8), pt(s, 20, 20), pt(s, 4, 20))
	strokeLines(ops, sw*0.85, col, pt(s, 4, 11), pt(s, 11, 4))
	strokeLines(ops, sw*0.85, col, pt(s, 4, 17.5), pt(s, 16.5, 5))
	strokeLines(ops, sw*0.85, col, pt(s, 8.5, 20), pt(s, 20, 8.5))
	strokeLines(ops, sw*0.85, col, pt(s, 14.5, 20), pt(s, 20, 14.5))
}

func drawKeepout(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Octagonal keepout boundary + diagonal prohibition bar.
	strokePoly(ops, sw, col,
		pt(s, 8.5, 3.5), pt(s, 15.5, 3.5),
		pt(s, 20.5, 8.5), pt(s, 20.5, 15.5),
		pt(s, 15.5, 20.5), pt(s, 8.5, 20.5),
		pt(s, 3.5, 15.5), pt(s, 3.5, 8.5),
	)
	strokeLines(ops, sw*1.1, col, pt(s, 6.2, 6.2), pt(s, 17.8, 17.8))
}

func drawBug(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Thorax / body frame.
	strokePoly(ops, sw, col, pt(s, 8, 8.5), pt(s, 16, 8.5), pt(s, 16, 18.5), pt(s, 12, 20.5), pt(s, 8, 18.5))
	// Head & antennae.
	strokeLines(ops, sw, col, pt(s, 9.5, 8.5), pt(s, 9.5, 6), pt(s, 14.5, 6), pt(s, 14.5, 8.5))
	strokeLines(ops, sw*0.9, col, pt(s, 10, 6), pt(s, 7.5, 3.5))
	strokeLines(ops, sw*0.9, col, pt(s, 14, 6), pt(s, 16.5, 3.5))
	// Center spine + 6 legs.
	strokeLines(ops, sw*0.85, col, pt(s, 12, 8.5), pt(s, 12, 20))
	for _, y := range []float32{10.5, 14, 17.5} {
		strokeLines(ops, sw, col, pt(s, 4, y), pt(s, 8, y))
		strokeLines(ops, sw, col, pt(s, 16, y), pt(s, 20, y))
	}
}

func drawSplit(ops *op.Ops, s, sw float32, col color.NRGBA) {
	strokePoly(ops, sw, col, pt(s, 3.5, 4.5), pt(s, 20.5, 4.5), pt(s, 20.5, 19.5), pt(s, 3.5, 19.5))
	strokeLines(ops, sw, col, pt(s, 12, 4.5), pt(s, 12, 19.5))
}

func drawExport(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Output tray bracket.
	strokeLines(ops, sw, col, pt(s, 4, 14), pt(s, 4, 20), pt(s, 20, 20), pt(s, 20, 14))
	// Upward arrow.
	strokeLines(ops, sw, col, pt(s, 12, 15), pt(s, 12, 4))
	strokeLines(ops, sw, col, pt(s, 8, 8), pt(s, 12, 4), pt(s, 16, 8))
}

func drawLayers(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Top diamond plane.
	strokePoly(ops, sw, col, pt(s, 12, 3.5), pt(s, 20.5, 8), pt(s, 12, 12.5), pt(s, 3.5, 8))
	// Middle & bottom chevron edges.
	strokeLines(ops, sw, col, pt(s, 3.5, 12), pt(s, 12, 16.5), pt(s, 20.5, 12))
	strokeLines(ops, sw, col, pt(s, 3.5, 16), pt(s, 12, 20.5), pt(s, 20.5, 16))
}

func drawSettings(ops *op.Ops, s, sw float32, col color.NRGBA) {
	// Precision 6-sided machined hex nut + center bore.
	pts := make([]f32.Point, 6)
	for i := range 6 {
		ang := float64(i)*math.Pi/3.0 - math.Pi/6.0
		pts[i] = f32.Pt((12+8*float32(math.Cos(ang)))*s, (12+8*float32(math.Sin(ang)))*s)
	}
	strokePoly(ops, sw, col, pts...)
	strokeCircle(ops, 12*s, 12*s, 3.4*s, sw, col)
	// Tiny alignment tick at top.
	fillPoly(ops, col, pt(s, 11.4, 3.2), pt(s, 12.6, 3.2), pt(s, 12.6, 4.6), pt(s, 11.4, 4.6))
}
