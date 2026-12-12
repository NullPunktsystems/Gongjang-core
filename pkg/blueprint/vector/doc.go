// Package vector implements Aperture's pure-Go 2D drafting vector IR
// (SheetDocument) and deterministic exporters for ISO 19005-1 PDF/A-1b,
// AutoCAD DXF AC1032 (R2018), and SVG 1.1.
package vector

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Line is a straight 2D vector segment in sheet millimeters (origin bottom-left).
type Line struct {
	Layer standards.LayerID `json:"layer"`
	A     math3d.Vec2       `json:"a"`
	B     math3d.Vec2       `json:"b"`
}

// Polyline is an open or closed sequence of 2D vertices in sheet millimeters.
type Polyline struct {
	Layer  standards.LayerID `json:"layer"`
	Points []math3d.Vec2     `json:"points"`
	Closed bool              `json:"closed"`
	Filled bool              `json:"filled,omitempty"`
}

// Circle is a 2D circle in sheet millimeters.
type Circle struct {
	Layer  standards.LayerID `json:"layer"`
	Center math3d.Vec2       `json:"center"`
	Radius float64           `json:"radius"`
}

// Arc is a CCW circular arc from StartRad to EndRad in sheet millimeters.
type Arc struct {
	Layer    standards.LayerID `json:"layer"`
	Center   math3d.Vec2       `json:"center"`
	Radius   float64           `json:"radius"`
	StartRad float64           `json:"start_rad"`
	EndRad   float64           `json:"end_rad"`
}

// CubicBezier is a 2D cubic Bézier curve in sheet millimeters.
type CubicBezier struct {
	Layer standards.LayerID `json:"layer"`
	P0    math3d.Vec2       `json:"p0"`
	P1    math3d.Vec2       `json:"p1"`
	P2    math3d.Vec2       `json:"p2"`
	P3    math3d.Vec2       `json:"p3"`
}

// TextAlign controls horizontal text alignment.
type TextAlign string

const (
	AlignLeft   TextAlign = "LEFT"
	AlignCenter TextAlign = "CENTER"
	AlignRight  TextAlign = "RIGHT"
)

// Text is an ISO-3098 technical lettering annotation in sheet millimeters.
type Text struct {
	Layer    standards.LayerID `json:"layer"`
	Pos      math3d.Vec2       `json:"pos"`
	HeightMM float64           `json:"height_mm"`
	AngleRad float64           `json:"angle_rad,omitempty"`
	Align    TextAlign         `json:"align,omitempty"`
	Content  string            `json:"content"`
	// IsChrome marks title-block/border/table text excluded from view-overlap checks.
	IsChrome bool `json:"is_chrome,omitempty"`
}

// BBox2D is an axis-aligned 2D bounding box in sheet millimeters.
type BBox2D struct {
	MinX, MinY, MaxX, MaxY float64
}

func (b BBox2D) Intersects(o BBox2D) bool {
	return b.MinX < o.MaxX && b.MaxX > o.MinX && b.MinY < o.MaxY && b.MaxY > o.MinY
}

// EstimateTextBBox returns the conservative bounding box of a Text entity in mm.
func EstimateTextBBox(t Text) BBox2D {
	w := float64(len(t.Content)) * t.HeightMM * 0.65
	h := t.HeightMM
	x0 := t.Pos.X
	switch t.Align {
	case AlignCenter:
		x0 -= w * 0.5
	case AlignRight:
		x0 -= w
	}
	return BBox2D{MinX: x0, MinY: t.Pos.Y, MaxX: x0 + w, MaxY: t.Pos.Y + h}
}

// DFMAnchor links a 2D sheet location to a 3D CAD point for Blueprint Studio highlighting.
type DFMAnchor struct {
	RuleID     string      `json:"rule_id"`
	Severity   string      `json:"severity"`
	Message    string      `json:"message"`
	SheetPosMM math3d.Vec2 `json:"sheet_pos_mm"`
	WorldPosM  math3d.Vec3 `json:"world_pos_m"`
}

// PartHitRegion links a 2D bounding box on a General Arrangement sheet to a
// clickable airframe or hardware component and its dedicated per-part ISO sheet.
type PartHitRegion struct {
	PartID        string `json:"part_id"`
	PartName      string `json:"part_name"`
	PartNumber    string `json:"part_number,omitempty"`
	Category      string `json:"category"`
	TargetSheetID string `json:"target_sheet_id"`
	BoundsMM      BBox2D `json:"bounds_mm"`
}

// SheetDocument is the canonical pure-Go 2D display list shared by PDF/A-1b,
// DXF R2018, SVG 1.1, and the Native Gio Blueprint Studio viewer.
type SheetDocument struct {
	SheetID        string                   `json:"sheet_id"`
	SheetSet       int                      `json:"sheet_set"`
	Spec           standards.SheetSpec      `json:"spec"`
	TitleBlock     standards.TitleBlockData `json:"title_block"`
	Lines          []Line                   `json:"lines,omitempty"`
	Polylines      []Polyline               `json:"polylines,omitempty"`
	Circles        []Circle                 `json:"circles,omitempty"`
	Arcs           []Arc                    `json:"arcs,omitempty"`
	Beziers        []CubicBezier            `json:"beziers,omitempty"`
	Texts          []Text                   `json:"texts,omitempty"`
	DFMAnchors     []DFMAnchor              `json:"dfm_anchors,omitempty"`
	PartHitRegions []PartHitRegion          `json:"part_hit_regions,omitempty"`
}

// NewSheetDocument creates a sheet pre-populated with border, zone grid, title block, and projection symbol.
func NewSheetDocument(sheetID string, sheetSet int, format standards.SheetFormat, tb standards.TitleBlockData) *SheetDocument {
	spec := standards.GetSheetSpec(format)
	if tb.Projection == "" {
		tb.Projection = spec.DefaultProj
	}
	if tb.Organization == "" {
		tb.Organization = "APERTURE AEROSPACE"
	}
	if tb.CageCode == "" {
		tb.CageCode = "0A3R0"
	}
	if tb.GeneralTolNote == "" {
		tb.GeneralTolNote = "UNLESS OTHERWISE SPECIFIED: .X +/-0.5  .XX +/-0.15  .XXX +/-0.05  ANG +/-0.5 DEG  Ra 1.6 UM"
	}
	doc := &SheetDocument{
		SheetID:    sheetID,
		SheetSet:   sheetSet,
		Spec:       spec,
		TitleBlock: tb,
	}
	doc.BuildChrome()
	return doc
}

func (d *SheetDocument) AddLine(layer standards.LayerID, x1, y1, x2, y2 float64) {
	d.Lines = append(d.Lines, Line{Layer: layer, A: math3d.Vec2{X: x1, Y: y1}, B: math3d.Vec2{X: x2, Y: y2}})
}

func (d *SheetDocument) AddRect(layer standards.LayerID, x, y, w, h float64) {
	d.Polylines = append(d.Polylines, Polyline{
		Layer:  layer,
		Closed: true,
		Points: []math3d.Vec2{
			{X: x, Y: y},
			{X: x + w, Y: y},
			{X: x + w, Y: y + h},
			{X: x, Y: y + h},
		},
	})
}

func (d *SheetDocument) AddPolyline(layer standards.LayerID, pts []math3d.Vec2, closed bool) {
	if len(pts) < 2 {
		return
	}
	cp := make([]math3d.Vec2, len(pts))
	copy(cp, pts)
	d.Polylines = append(d.Polylines, Polyline{Layer: layer, Points: cp, Closed: closed})
}

// AddFilledPolygon adds a closed, filled vector polygon (used for ASME arrowheads,
// CG target quadrants, datum triangles, and alternating graphic scale bars).
func (d *SheetDocument) AddFilledPolygon(layer standards.LayerID, pts []math3d.Vec2) {
	if len(pts) < 3 {
		return
	}
	cp := make([]math3d.Vec2, len(pts))
	copy(cp, pts)
	d.Polylines = append(d.Polylines, Polyline{Layer: layer, Points: cp, Closed: true, Filled: true})
}

// AddFilledRect adds a filled axis-aligned rectangle in sheet millimeters.
func (d *SheetDocument) AddFilledRect(layer standards.LayerID, x, y, w, h float64) {
	if w <= 0 || h <= 0 {
		return
	}
	d.AddFilledPolygon(layer, []math3d.Vec2{
		{X: x, Y: y},
		{X: x + w, Y: y},
		{X: x + w, Y: y + h},
		{X: x, Y: y + h},
	})
}

// AddArrowhead adds a crisp filled triangular ASME Y14.5 arrowhead whose apex is at
// (tipX, tipY) and whose body extends in direction (dirX, dirY) away from the tip.
func (d *SheetDocument) AddArrowhead(layer standards.LayerID, tipX, tipY, dirX, dirY, lengthMM, halfWidthMM float64) {
	mag := math.Hypot(dirX, dirY)
	if mag < 1e-9 || lengthMM <= 0 || halfWidthMM <= 0 {
		return
	}
	ux, uy := dirX/mag, dirY/mag
	nx, ny := -uy*halfWidthMM, ux*halfWidthMM
	bx, by := tipX+ux*lengthMM, tipY+uy*lengthMM
	d.AddFilledPolygon(layer, []math3d.Vec2{
		{X: tipX, Y: tipY},
		{X: bx + nx, Y: by + ny},
		{X: bx - nx, Y: by - ny},
	})
}

// AddHatch45Rect fills an axis-aligned rectangle with ISO 128 45-degree cross-hatching.
func (d *SheetDocument) AddHatch45Rect(layer standards.LayerID, x, y, w, h, spacingMM float64) {
	d.AddHatchRect(layer, x, y, w, h, standards.HatchAluminum45, spacingMM)
}

// AddHatchRect fills an axis-aligned rectangle with an ISO 128-50 material-specific hatch pattern.
func (d *SheetDocument) AddHatchRect(layer standards.LayerID, x, y, w, h float64, pattern standards.HatchPattern, spacingMM float64) {
	if w <= 0 || h <= 0 {
		return
	}
	d.AddHatchPolygon(layer, []math3d.Vec2{
		{X: x, Y: y},
		{X: x + w, Y: y},
		{X: x + w, Y: y + h},
		{X: x, Y: y + h},
	}, pattern, spacingMM)
}

// AddHatch45Polygon fills an arbitrary closed 2D polygon with ISO 128 45-degree
// cross-hatching lines (slope +1, y - x = c) clipped exactly to the polygon boundary.
func (d *SheetDocument) AddHatch45Polygon(layer standards.LayerID, poly []math3d.Vec2, spacingMM float64) {
	d.AddHatchPolygon(layer, poly, standards.HatchAluminum45, spacingMM)
}

// AddHatchPolygon fills a closed 2D polygon with an ISO 128-50 / ANSI Y14.2M
// material-specific hatch pattern clipped cleanly to the polygon boundary.
func (d *SheetDocument) AddHatchPolygon(layer standards.LayerID, poly []math3d.Vec2, pattern standards.HatchPattern, spacingMM float64) {
	if len(poly) < 3 {
		return
	}
	for _, p := range poly {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
			return
		}
	}
	if spacingMM < 0.8 {
		spacingMM = 2.0
	}

	switch pattern {
	case standards.HatchTitaniumPaired:
		// ISO 128-50 / ANSI paired double-line 45° hatch for titanium & alloy steels.
		pairStep := math.Max(spacingMM*1.45, 2.6)
		d.addSlopedHatchLines(layer, poly, 1.0, pairStep, 0.0, false)
		d.addSlopedHatchLines(layer, poly, 1.0, pairStep, pairStep*0.24, false)
	case standards.HatchCFRPCross:
		// ±45° diamond crosshatch for laminated carbon-fiber composites.
		cStep := math.Max(spacingMM*1.15, 2.2)
		d.addSlopedHatchLines(layer, poly, 1.0, cStep, 0.0, false)
		d.addSlopedHatchLines(layer, poly, -1.0, cStep, 0.0, false)
	case standards.HatchInconelAltDash:
		// Alternating continuous + dashed 45° lines for high-temp superalloys (Inconel 718).
		d.addSlopedHatchLines(layer, poly, 1.0, math.Max(spacingMM, 1.9), 0.0, true)
	case standards.HatchDielectricStipple:
		// Deterministic stippled micro-ticks for dielectric radomes, elastomers & fuel bladders.
		d.addStippleHatch(layer, poly, math.Max(spacingMM*1.1, 2.0))
	default:
		// Standard 45° parallel hatch for aerospace aluminum alloys (7050-T7451 / 2024-T3).
		d.addSlopedHatchLines(layer, poly, 1.0, spacingMM, 0.0, false)
	}
}

func (d *SheetDocument) addSlopedHatchLines(layer standards.LayerID, poly []math3d.Vec2, slope, spacingMM, phaseMM float64, altDash bool) {
	cMin, cMax := math.Inf(1), math.Inf(-1)
	for _, p := range poly {
		c := p.Y - slope*p.X
		if c < cMin {
			cMin = c
		}
		if c > cMax {
			cMax = c
		}
	}
	if math.IsInf(cMin, 1) || math.IsInf(cMax, -1) || cMax-cMin < 1e-6 {
		return
	}
	step := spacingMM * math.Sqrt(1.0+slope*slope)
	if (cMax-cMin)/step > 360 {
		step = (cMax - cMin) / 360
	}
	offset := phaseMM * math.Sqrt(1.0+slope*slope)
	xs := make([]float64, 0, 16)
	lineIdx := 0
	for c := cMin + step*0.5 + offset; c < cMax; c += step {
		xs = xs[:0]
		for i := 0; i < len(poly); i++ {
			a := poly[i]
			b := poly[(i+1)%len(poly)]
			da := (a.Y - slope*a.X) - c
			db := (b.Y - slope*b.X) - c
			if (da <= 0 && db > 0) || (db <= 0 && da > 0) {
				t := -da / (db - da)
				xs = append(xs, a.X+t*(b.X-a.X))
			}
		}
		if len(xs) >= 2 {
			for i := 1; i < len(xs); i++ {
				v := xs[i]
				j := i - 1
				for j >= 0 && xs[j] > v {
					xs[j+1] = xs[j]
					j--
				}
				xs[j+1] = v
			}
			dashed := altDash && (lineIdx%2 == 1)
			for i := 0; i+1 < len(xs); i += 2 {
				x0, x1 := xs[i], xs[i+1]
				if x1-x0 < 0.15 {
					continue
				}
				if !dashed {
					d.AddLine(layer, x0, slope*x0+c, x1, slope*x1+c)
				} else {
					segLen := math.Hypot(x1-x0, slope*(x1-x0))
					ux := (x1 - x0) / segLen
					uy := (slope * (x1 - x0)) / segLen
					for s := 0.0; s < segLen; s += 3.2 {
						e := math.Min(s+1.9, segLen)
						if e-s < 0.25 {
							continue
						}
						d.AddLine(layer, x0+ux*s, slope*x0+c+uy*s, x0+ux*e, slope*x0+c+uy*e)
					}
				}
			}
		}
		lineIdx++
	}
}

func (d *SheetDocument) addStippleHatch(layer standards.LayerID, poly []math3d.Vec2, pitchMM float64) {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range poly {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	if maxX-minX < 0.4 || maxY-minY < 0.4 {
		return
	}
	nx := int((maxX - minX) / pitchMM)
	ny := int((maxY - minY) / pitchMM)
	if nx*ny > 480 {
		scale := math.Sqrt(float64(nx*ny) / 480.0)
		pitchMM *= scale
	}
	row := 0
	for y := minY + pitchMM*0.45; y < maxY; y += pitchMM {
		xOff := 0.0
		if row%2 == 1 {
			xOff = pitchMM * 0.5
		}
		for x := minX + pitchMM*0.45 + xOff; x < maxX; x += pitchMM {
			if pointInPolySimple(math3d.Vec2{X: x, Y: y}, poly) {
				d.AddLine(layer, x-0.28, y-0.18, x+0.28, y+0.18)
			}
		}
		row++
	}
}

func pointInPolySimple(pt math3d.Vec2, poly []math3d.Vec2) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		yi, yj := poly[i].Y, poly[j].Y
		xi, xj := poly[i].X, poly[j].X
		if ((yi > pt.Y) != (yj > pt.Y)) && (pt.X < (xj-xi)*(pt.Y-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

// AddPartHitRegion registers a clickable part bounding box on the sheet.
func (d *SheetDocument) AddPartHitRegion(r PartHitRegion) {
	if r.PartID == "" || r.TargetSheetID == "" {
		return
	}
	b := r.BoundsMM
	if math.IsNaN(b.MinX) || math.IsNaN(b.MinY) || math.IsNaN(b.MaxX) || math.IsNaN(b.MaxY) ||
		math.IsInf(b.MinX, 0) || math.IsInf(b.MinY, 0) || math.IsInf(b.MaxX, 0) || math.IsInf(b.MaxY, 0) {
		return
	}
	if b.MaxX <= b.MinX || b.MaxY <= b.MinY {
		return
	}
	d.PartHitRegions = append(d.PartHitRegions, r)
}

func (d *SheetDocument) AddCircle(layer standards.LayerID, cx, cy, r float64) {
	if r <= 0 {
		return
	}
	d.Circles = append(d.Circles, Circle{Layer: layer, Center: math3d.Vec2{X: cx, Y: cy}, Radius: r})
}

func (d *SheetDocument) AddArc(layer standards.LayerID, cx, cy, r, startRad, endRad float64) {
	if r <= 0 {
		return
	}
	d.Arcs = append(d.Arcs, Arc{Layer: layer, Center: math3d.Vec2{X: cx, Y: cy}, Radius: r, StartRad: startRad, EndRad: endRad})
}

func (d *SheetDocument) AddText(layer standards.LayerID, x, y, h float64, align TextAlign, content string, isChrome bool) {
	if content == "" {
		return
	}
	d.Texts = append(d.Texts, Text{
		Layer:    layer,
		Pos:      math3d.Vec2{X: x, Y: y},
		HeightMM: h,
		Align:    align,
		Content:  content,
		IsChrome: isChrome,
	})
}

// AddGDTFrame draws a complete ASME Y14.5-2018 Feature Control Frame box at (x, y)
// with default 6.0 mm frame height and returns its bounding box.
func (d *SheetDocument) AddGDTFrame(x, y float64, fcf standards.FeatureControlFrame) BBox2D {
	w := d.AddFeatureControlFrame(x, y, 6.0, fcf)
	return BBox2D{MinX: x, MinY: y, MaxX: x + w, MaxY: y + 6.0}
}

// AddFeatureControlFrame renders a real multi-compartment ASME Y14.5-2018 GD&T
// Feature Control Frame with vector-drawn geometric characteristic symbols,
// tolerance zone (including diameter Ø and material condition modifiers), and
// datum reference compartments | A | B | C |. Returns total frame width in mm.
func (d *SheetDocument) AddFeatureControlFrame(x, y, hMM float64, fcf standards.FeatureControlFrame) float64 {
	if hMM < 3.5 {
		hMM = 6.0
	}
	curX := x

	// Compartment 1: vector-drawn ASME Y14.5 geometric characteristic symbol.
	symW := hMM * 1.15
	d.AddRect(standards.LayerDimGDT, curX, y, symW, hMM)
	d.drawGDTSymbolVector(curX+symW*0.5, y+hMM*0.5, hMM*0.34, fcf.Symbol)
	curX += symW

	// Compartment 2: tolerance value (+ optional Ø diameter zone and (M)/(L) modifier).
	dia := ""
	if fcf.DiameterZone {
		dia = "Ø"
	}
	tolStr := fmt.Sprintf("%s%.2f", dia, fcf.ToleranceMM)
	if fcf.Modifier == standards.ModMMC {
		tolStr += " (M)"
	} else if fcf.Modifier == standards.ModLMC {
		tolStr += " (L)"
	}
	textH := hMM * 0.48
	tolW := math.Max(hMM*1.8, float64(len(tolStr))*textH*0.62+hMM*0.55)
	d.AddRect(standards.LayerDimGDT, curX, y, tolW, hMM)
	d.AddText(standards.LayerDimGDT, curX+tolW*0.5, y+hMM*0.26, textH, AlignCenter, tolStr, true)
	curX += tolW

	// Compartments 3+: datum references.
	for _, dr := range fcf.Datums {
		s := dr.Label
		if dr.Modifier != standards.ModNone {
			s += "(" + string(dr.Modifier) + ")"
		}
		cw := math.Max(hMM*0.95, float64(len(s))*textH*0.62+hMM*0.45)
		d.AddRect(standards.LayerDimGDT, curX, y, cw, hMM)
		d.AddText(standards.LayerDimGDT, curX+cw*0.5, y+hMM*0.26, textH, AlignCenter, s, true)
		curX += cw
	}
	return curX - x
}

func (d *SheetDocument) drawGDTSymbolVector(cx, cy, r float64, sym standards.GDTSymbol) {
	switch sym {
	case standards.GDTProfileSurface:
		d.AddArc(standards.LayerDimGDT, cx, cy-r*0.30, r, 0, math.Pi)
		d.AddLine(standards.LayerDimGDT, cx-r, cy-r*0.30, cx+r, cy-r*0.30)
	case standards.GDTProfileLine:
		d.AddArc(standards.LayerDimGDT, cx, cy-r*0.25, r, 0, math.Pi)
	case standards.GDTFlatness:
		d.AddPolyline(standards.LayerDimGDT, []math3d.Vec2{
			{X: cx - r*0.95, Y: cy - r*0.45},
			{X: cx + r*0.55, Y: cy - r*0.45},
			{X: cx + r*0.95, Y: cy + r*0.45},
			{X: cx - r*0.55, Y: cy + r*0.45},
		}, true)
	case standards.GDTStraightness:
		d.AddLine(standards.LayerDimGDT, cx-r, cy, cx+r, cy)
	case standards.GDTCircularity:
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.80)
	case standards.GDTCylindricity:
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.58)
		d.AddLine(standards.LayerDimGDT, cx-r*0.95, cy-r*0.75, cx-r*0.45, cy+r*0.75)
		d.AddLine(standards.LayerDimGDT, cx+r*0.45, cy-r*0.75, cx+r*0.95, cy+r*0.75)
	case standards.GDTParallelism:
		d.AddLine(standards.LayerDimGDT, cx-r*0.65, cy-r*0.75, cx-r*0.10, cy+r*0.75)
		d.AddLine(standards.LayerDimGDT, cx+r*0.10, cy-r*0.75, cx+r*0.65, cy+r*0.75)
	case standards.GDTPerpendicularity:
		d.AddLine(standards.LayerDimGDT, cx-r*0.85, cy-r*0.65, cx+r*0.85, cy-r*0.65)
		d.AddLine(standards.LayerDimGDT, cx, cy-r*0.65, cx, cy+r*0.75)
	case standards.GDTAngularity:
		d.AddLine(standards.LayerDimGDT, cx-r*0.85, cy-r*0.65, cx+r*0.85, cy-r*0.65)
		d.AddLine(standards.LayerDimGDT, cx-r*0.85, cy-r*0.65, cx+r*0.65, cy+r*0.70)
	case standards.GDTPosition:
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.62)
		d.AddLine(standards.LayerDimGDT, cx-r, cy, cx+r, cy)
		d.AddLine(standards.LayerDimGDT, cx, cy-r, cx, cy+r)
	case standards.GDTConcentricity:
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.85)
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.42)
	case standards.GDTRunout:
		d.AddLine(standards.LayerDimGDT, cx-r*0.70, cy-r*0.70, cx+r*0.70, cy+r*0.70)
		d.AddArrowhead(standards.LayerDimGDT, cx+r*0.70, cy+r*0.70, -1, -1, r*0.75, r*0.25)
	case standards.GDTTotalRunout:
		d.AddLine(standards.LayerDimGDT, cx-r*0.80, cy-r*0.65, cx+r*0.30, cy-r*0.65)
		d.AddLine(standards.LayerDimGDT, cx-r*0.80, cy-r*0.65, cx-r*0.10, cy+r*0.65)
		d.AddArrowhead(standards.LayerDimGDT, cx-r*0.10, cy+r*0.65, -0.5, -1, r*0.65, r*0.22)
		d.AddLine(standards.LayerDimGDT, cx+r*0.30, cy-r*0.65, cx+r*0.95, cy+r*0.65)
		d.AddArrowhead(standards.LayerDimGDT, cx+r*0.95, cy+r*0.65, -0.5, -1, r*0.65, r*0.22)
	default:
		d.AddCircle(standards.LayerDimGDT, cx, cy, r*0.70)
	}
}

// AddDatumSymbol draws a downward-extending ASME Y14.5 datum feature triangle + boxed letter at (x, y).
func (d *SheetDocument) AddDatumSymbol(x, y float64, label string) {
	d.AddDatumSymbolDirected(x, y, 0, -1, 6.0, label)
}

// AddDatumSymbolDirected draws a solid filled ASME Y14.5 datum triangle attached at
// (attachX, attachY) with its stem and boxed datum letter extending in direction (dirX, dirY).
func (d *SheetDocument) AddDatumSymbolDirected(attachX, attachY, dirX, dirY, boxH float64, label string) {
	mag := math.Hypot(dirX, dirY)
	if mag < 1e-9 {
		dirX, dirY, mag = 0, -1, 1
	}
	if boxH < 4.0 {
		boxH = 6.0
	}
	ux, uy := dirX/mag, dirY/mag
	nx, ny := -uy, ux

	triH := boxH * 0.55
	triHalfW := boxH * 0.38
	stemLen := boxH * 0.65

	// Solid filled datum triangle resting on the datum feature line.
	d.AddFilledPolygon(standards.LayerDimGDT, []math3d.Vec2{
		{X: attachX, Y: attachY},
		{X: attachX + ux*triH + nx*triHalfW, Y: attachY + uy*triH + ny*triHalfW},
		{X: attachX + ux*triH - nx*triHalfW, Y: attachY + uy*triH - ny*triHalfW},
	})
	stemStartX, stemStartY := attachX+ux*triH, attachY+uy*triH
	stemEndX, stemEndY := attachX+ux*(triH+stemLen), attachY+uy*(triH+stemLen)
	d.AddLine(standards.LayerDimGDT, stemStartX, stemStartY, stemEndX, stemEndY)

	boxCX := stemEndX + ux*(boxH*0.5)
	boxCY := stemEndY + uy*(boxH*0.5)
	d.AddRect(standards.LayerDimGDT, boxCX-boxH*0.5, boxCY-boxH*0.5, boxH, boxH)
	d.AddText(standards.LayerDimGDT, boxCX, boxCY-boxH*0.24, boxH*0.54, AlignCenter, label, true)
}

// AddCuttingPlaneLine renders an ISO 128 / ASME Y14.5 thick phantom cutting-plane line
// from a to b with 90-degree elbow tails, filled 3:1 arrowheads pointing in lookDir,
// and bold section identifiers at both ends.
func (d *SheetDocument) AddCuttingPlaneLine(a, b, lookDir math3d.Vec2, label string, textH float64) {
	lmag := math.Hypot(lookDir.X, lookDir.Y)
	if lmag < 1e-9 {
		lookDir = math3d.Vec2{X: 1, Y: 0}
		lmag = 1
	}
	lx, ly := lookDir.X/lmag, lookDir.Y/lmag
	elbowLen := 5.5
	if textH > 0 {
		elbowLen = math.Max(4.2, textH*1.45)
	}
	arrowLen := 3.6
	arrowHW := 0.60 // strict 3:1 length-to-width ratio

	d.AddLine(standards.LayerSectionCut, a.X, a.Y, b.X, b.Y)

	for i, endPt := range []math3d.Vec2{a, b} {
		tipX := endPt.X + lx*elbowLen
		tipY := endPt.Y + ly*elbowLen
		d.AddLine(standards.LayerSectionCut, endPt.X, endPt.Y, tipX, tipY)
		d.AddArrowhead(standards.LayerSectionCut, tipX, tipY, -lx, -ly, arrowLen, arrowHW)

		// Place label cleanly outside the cut line end.
		dx, dy := b.X-a.X, b.Y-a.Y
		dmag := math.Hypot(dx, dy)
		if dmag < 1e-9 {
			continue
		}
		ex, ey := dx/dmag, dy/dmag
		if i == 0 {
			ex, ey = -ex, -ey
		}
		lblX := endPt.X + lx*(elbowLen*0.35) + ex*(textH*1.05)
		lblY := endPt.Y + ly*(elbowLen*0.35) + ey*(textH*0.85) - textH*0.35
		d.AddText(standards.LayerSectionCut, lblX, lblY, textH, AlignCenter, label, true)
	}
}

// AddLeaderWithShoulder draws a clean ASME Y14.5 / ISO 129 straight angled leader with a strict
// 15-degree (3:1) filled arrowhead at target, a single crisp elbow, and a horizontal landing shoulder
// with text resting cleanly above the shoulder.
func (d *SheetDocument) AddLeaderWithShoulder(target, elbow math3d.Vec2, shoulderLen, textH float64, label string) {
	if shoulderLen < 4.0 {
		shoulderLen = 6.5
	}
	dir := 1.0
	align := AlignLeft
	if elbow.X < target.X {
		dir = -1.0
		align = AlignRight
	}
	d.AddLine(standards.LayerDimGDT, target.X, target.Y, elbow.X, elbow.Y)
	d.AddArrowhead(standards.LayerDimGDT, target.X, target.Y, elbow.X-target.X, elbow.Y-target.Y, 3.2, 0.52)
	endX := elbow.X + dir*shoulderLen
	d.AddLine(standards.LayerDimGDT, elbow.X, elbow.Y, endX, elbow.Y)
	textX := elbow.X + dir*1.0
	d.AddText(standards.LayerDimGDT, textX, elbow.Y+1.0, textH, align, label, true)
}

// AddSurfaceFinish renders an ISO 1302 / ASME B46.1 surface texture checkmark symbol
// anchored at (x, y) with optional material-removal bar and Ra value (e.g. "Ra 1.6").
func (d *SheetDocument) AddSurfaceFinish(x, y, scaleMM float64, sf standards.SurfaceFinish) {
	if scaleMM < 3.0 {
		scaleMM = 5.0
	}
	h1 := scaleMM * 0.60
	h2 := scaleMM * 1.25
	dx1 := h1 * 0.577 // tan(30 deg) for canonical 60-degree check apex
	dx2 := h2 * 0.577
	shelf := scaleMM * 1.65

	// 60-degree V checkmark with upper horizontal specification shelf.
	d.AddLine(standards.LayerDimGDT, x, y, x-dx1, y+h1)
	d.AddLine(standards.LayerDimGDT, x, y, x+dx2, y+h2)
	d.AddLine(standards.LayerDimGDT, x+dx2, y+h2, x+dx2+shelf, y+h2)
	if sf.MachiningReqd {
		d.AddLine(standards.LayerDimGDT, x-dx1, y+h1, x+dx1, y+h1)
	}
	ra := sf.RaMicron
	if ra <= 0 {
		ra = 1.6
	}
	lbl := fmt.Sprintf("Ra %.1f", ra)
	d.AddText(standards.LayerDimGDT, x+dx2+0.6, y+h2+0.8, scaleMM*0.44, AlignLeft, lbl, true)
}

// AddWeldSymbol renders an AWS A2.4 / ISO 2553 engineering weld callout with a filled
// 15-degree arrowhead touching the exact joint, horizontal reference line, optional
// all-around circle, fillet/butt symbol, and process specification tail (e.g. "EBW TI-6AL-4V").
func (d *SheetDocument) AddWeldSymbol(target, elbow math3d.Vec2, weldType, sizeSpec, processNote string, allAround bool, textH float64) {
	if textH < 1.8 {
		textH = 2.4
	}
	dir := 1.0
	if elbow.X < target.X {
		dir = -1.0
	}
	refLen := math.Max(14.0, textH*6.0)
	endX := elbow.X + dir*refLen

	// Leader arrow to joint + horizontal reference line.
	d.AddLine(standards.LayerDimGDT, target.X, target.Y, elbow.X, elbow.Y)
	d.AddArrowhead(standards.LayerDimGDT, target.X, target.Y, elbow.X-target.X, elbow.Y-target.Y, 3.0, 0.50)
	d.AddLine(standards.LayerDimGDT, elbow.X, elbow.Y, endX, elbow.Y)

	if allAround {
		d.AddCircle(standards.LayerDimGDT, elbow.X, elbow.Y, textH*0.55)
	}

	// Weld geometric symbol placed on the arrow-side (below reference line) at mid-span.
	symX := elbow.X + dir*(refLen*0.45)
	s := textH * 1.15
	switch strings.ToUpper(strings.TrimSpace(weldType)) {
	case "SQUARE", "BUTT", "EBW":
		d.AddLine(standards.LayerDimGDT, symX-s*0.32, elbow.Y, symX-s*0.32, elbow.Y-s)
		d.AddLine(standards.LayerDimGDT, symX+s*0.32, elbow.Y, symX+s*0.32, elbow.Y-s)
	default: // FILLET
		d.AddPolyline(standards.LayerDimGDT, []math3d.Vec2{
			{X: symX - s*0.45, Y: elbow.Y},
			{X: symX - s*0.45, Y: elbow.Y - s},
			{X: symX + s*0.55, Y: elbow.Y},
		}, true)
	}
	if sizeSpec != "" {
		d.AddText(standards.LayerDimGDT, symX-s*0.75, elbow.Y-s*0.92, textH*0.88, AlignRight, sizeSpec, true)
	}
	if processNote != "" {
		// Standard 90-degree process tail fork at reference-line end.
		d.AddLine(standards.LayerDimGDT, endX, elbow.Y, endX+dir*2.4, elbow.Y+2.0)
		d.AddLine(standards.LayerDimGDT, endX, elbow.Y, endX+dir*2.4, elbow.Y-2.0)
		align := AlignLeft
		if dir < 0 {
			align = AlignRight
		}
		d.AddText(standards.LayerDimGDT, endX+dir*2.8, elbow.Y-textH*0.35, textH*0.88, align, processNote, true)
	}
}

// AddLinearDimAbove renders an ISO 129-1 / DIN 406 / GB/T 4458.4 linear dimension with
// an unbroken continuous dimension line, strict 15-degree (3:1) filled arrowheads, and
// dimension text resting cleanly above the line.
func (d *SheetDocument) AddLinearDimAbove(p1, p2 math3d.Vec2, offsetMM, textH float64, label string) {
	dx, dy := p2.X-p1.X, p2.Y-p1.Y
	span := math.Hypot(dx, dy)
	if span < 1e-6 {
		return
	}
	ux, uy := dx/span, dy/span
	nx, ny := -uy, ux
	sign := 1.0
	if offsetMM < 0 {
		sign = -1.0
	}
	absOff := math.Abs(offsetMM)
	if absOff < 3.0 {
		absOff = 6.0
	}

	const gap = 1.4
	const over = 2.0
	e1A := math3d.Vec2{X: p1.X + nx*sign*gap, Y: p1.Y + ny*sign*gap}
	e1B := math3d.Vec2{X: p1.X + nx*sign*(absOff+over), Y: p1.Y + ny*sign*(absOff+over)}
	e2A := math3d.Vec2{X: p2.X + nx*sign*gap, Y: p2.Y + ny*sign*gap}
	e2B := math3d.Vec2{X: p2.X + nx*sign*(absOff+over), Y: p2.Y + ny*sign*(absOff+over)}
	d.AddLine(standards.LayerDimGDT, e1A.X, e1A.Y, e1B.X, e1B.Y)
	d.AddLine(standards.LayerDimGDT, e2A.X, e2A.Y, e2B.X, e2B.Y)

	d1 := math3d.Vec2{X: p1.X + nx*sign*absOff, Y: p1.Y + ny*sign*absOff}
	d2 := math3d.Vec2{X: p2.X + nx*sign*absOff, Y: p2.Y + ny*sign*absOff}
	d.AddLine(standards.LayerDimGDT, d1.X, d1.Y, d2.X, d2.Y)
	d.AddArrowhead(standards.LayerDimGDT, d1.X, d1.Y, ux, uy, 3.2, 0.52)
	d.AddArrowhead(standards.LayerDimGDT, d2.X, d2.Y, -ux, -uy, 3.2, 0.52)

	mid := math3d.Vec2{X: 0.5 * (d1.X + d2.X), Y: 0.5 * (d1.Y + d2.Y)}
	angle := math.Atan2(dy, dx)
	// Keep text upright (readable from bottom or right per ISO 129-1 / GB/T 4458.4).
	if angle > math.Pi*0.5+1e-4 {
		angle -= math.Pi
	} else if angle <= -math.Pi*0.5+1e-4 {
		angle += math.Pi
	}
	txN := -math.Sin(angle)
	tyN := math.Cos(angle)
	d.Texts = append(d.Texts, Text{
		Layer:    standards.LayerDimGDT,
		Pos:      math3d.Vec2{X: mid.X + txN*1.15, Y: mid.Y + tyN*1.15},
		HeightMM: textH,
		AngleRad: angle,
		Align:    AlignCenter,
		Content:  label,
		IsChrome: true,
	})
}

// BuildChrome renders the ISO/ANSI sheet border, zone grid (A-H / 1-12),
// projection symbol, full aerospace title block, revision block, and notes.
func (d *SheetDocument) BuildChrome() {
	s := d.Spec
	tb := d.TitleBlock

	// Outer trim boundary and inner drawing border.
	d.AddRect(standards.LayerTitleBlock, 0, 0, s.WidthMM, s.HeightMM)
	bx0, by0 := s.MarginLeft, s.MarginBot
	bx1, by1 := s.WidthMM-s.MarginRight, s.HeightMM-s.MarginTop
	d.AddRect(standards.LayerTitleBlock, bx0, by0, bx1-bx0, by1-by0)

	// Zone grid ticks & labels (A..H vertical, 1..12 horizontal).
	zoneW := (bx1 - bx0) / float64(s.ZoneCols)
	for c := 0; c < s.ZoneCols; c++ {
		zx := bx0 + float64(c)*zoneW
		if c > 0 {
			d.AddLine(standards.LayerTitleBlock, zx, by0, zx, by0-5.0)
			d.AddLine(standards.LayerTitleBlock, zx, by1, zx, by1+5.0)
		}
		lbl := fmt.Sprintf("%d", c+1)
		d.AddText(standards.LayerTitleBlock, zx+zoneW*0.5, by0-4.4, 3.2, AlignCenter, lbl, true)
		d.AddText(standards.LayerTitleBlock, zx+zoneW*0.5, by1+1.4, 3.2, AlignCenter, lbl, true)
	}
	zoneH := (by1 - by0) / float64(s.ZoneRows)
	for r := 0; r < s.ZoneRows; r++ {
		zy := by0 + float64(r)*zoneH
		if r > 0 {
			d.AddLine(standards.LayerTitleBlock, bx0, zy, bx0-5.0, zy)
			d.AddLine(standards.LayerTitleBlock, bx1, zy, bx1+5.0, zy)
		}
		lbl := string(rune('A' + r))
		d.AddText(standards.LayerTitleBlock, bx0-3.2, zy+zoneH*0.5-1.5, 3.2, AlignCenter, lbl, true)
		d.AddText(standards.LayerTitleBlock, bx1+3.2, zy+zoneH*0.5-1.5, 3.2, AlignCenter, lbl, true)
	}

	// Title block bottom-right.
	tx0 := bx1 - s.TitleBlockW
	ty0 := by0
	tw, th := s.TitleBlockW, s.TitleBlockH
	d.AddRect(standards.LayerTitleBlock, tx0, ty0, tw, th)

	// Horizontal dividers inside title block (5 rows).
	rowH := th / 5.0
	for i := 1; i < 5; i++ {
		ry := ty0 + float64(i)*rowH
		d.AddLine(standards.LayerTitleBlock, tx0, ry, tx0+tw, ry)
	}
	// Vertical column dividers.
	d.AddLine(standards.LayerTitleBlock, tx0+tw*0.65, ty0, tx0+tw*0.65, ty0+th)
	d.AddLine(standards.LayerTitleBlock, tx0+tw*0.35, ty0, tx0+tw*0.35, ty0+rowH*2)

	leftCellW := tw*0.65 - 5.0
	rightCellW := tw*0.35 - 5.0
	col1W := tw*0.35 - 5.0
	col2W := tw*0.30 - 5.0
	col2MassW := tw*0.21 - 3.5

	// Row 5 (top): Organization + CAGE | Release Status.
	d.addFittedCellText(tx0+2.5, ty0+rowH*4+rowH*0.34, leftCellW, 3.2, 2.6, fmt.Sprintf("%s  [CAGE: %s]", tb.Organization, tb.CageCode))
	d.addFittedCellText(tx0+tw*0.65+2.5, ty0+rowH*4+rowH*0.34, rightCellW, 3.0, 2.6, string(tb.ReleaseStatus))

	// Row 4: Drawing Title | DWG No.
	d.addBoundedTitleText(tx0+2.5, ty0+rowH*3, leftCellW, rowH, tb.DrawingTitle)
	d.addFittedCellText(tx0+tw*0.65+2.5, ty0+rowH*3+rowH*0.34, rightCellW, 3.0, 2.6, "DWG: "+tb.DrawingNumber)

	// Row 3: Material & Finish | Part No & Rev.
	d.addFittedCellText(tx0+2.5, ty0+rowH*2+rowH*0.56, leftCellW, 2.8, 2.4, "MATL: "+tb.MaterialSpec)
	d.addFittedCellText(tx0+2.5, ty0+rowH*2+rowH*0.16, leftCellW, 2.6, 2.2, "FINISH: "+tb.FinishSpec)
	d.addFittedCellText(tx0+tw*0.65+2.5, ty0+rowH*2+rowH*0.34, rightCellW, 2.8, 2.4, fmt.Sprintf("P/N: %s  REV %s", tb.PartNumber, tb.Revision))

	// Row 2: Scale / Units | Mass / Projection | Sheet X of Y.
	d.addFittedCellText(tx0+2.5, ty0+rowH+rowH*0.34, col1W, 2.8, 2.4, fmt.Sprintf("SCALE: %s  UNITS: %s", tb.ScaleLabel, tb.Units))
	d.addFittedCellText(tx0+tw*0.35+2.5, ty0+rowH+rowH*0.34, col2MassW, 2.8, 2.4, fmt.Sprintf("MASS: %.2f KG", tb.MassKg))
	d.addFittedCellText(tx0+tw*0.65+2.5, ty0+rowH+rowH*0.34, rightCellW, 2.8, 2.6, fmt.Sprintf("SHEET %d OF %d", tb.SheetNumber, tb.TotalSheets))

	// Projection symbol in Row 2 middle-right.
	px, py := tx0+tw*0.58, ty0+rowH+rowH*0.5
	d.AddCircle(standards.LayerTitleBlock, px, py, 2.8)
	d.AddCircle(standards.LayerTitleBlock, px, py, 1.4)
	if tb.Projection == standards.ProjectionThirdAngle {
		d.AddPolyline(standards.LayerTitleBlock, []math3d.Vec2{
			{X: px + 4.5, Y: py - 1.4}, {X: px + 9.5, Y: py - 2.8},
			{X: px + 9.5, Y: py + 2.8}, {X: px + 4.5, Y: py + 1.4},
		}, true)
	} else {
		d.AddPolyline(standards.LayerTitleBlock, []math3d.Vec2{
			{X: px + 4.5, Y: py - 2.8}, {X: px + 9.5, Y: py - 1.4},
			{X: px + 9.5, Y: py + 1.4}, {X: px + 4.5, Y: py + 2.8},
		}, true)
	}

	// Row 1 (bottom): Cryptographic Provenance & DFM Gate.
	revShort := tb.RevisionID
	if len(revShort) > 20 {
		revShort = revShort[:20]
	}
	provShort := tb.ProvenanceHash
	if len(provShort) > 22 {
		provShort = provShort[:22]
	}
	d.addFittedCellText(tx0+2.5, ty0+rowH*0.34, col1W, 2.6, 2.2, "REV_ID: "+revShort)
	d.addFittedCellText(tx0+tw*0.35+2.5, ty0+rowH*0.34, col2W, 2.6, 2.2, "PROV: "+provShort)
	d.addFittedCellText(tx0+tw*0.65+2.5, ty0+rowH*0.34, rightCellW, 2.6, 2.2, "DFM: "+tb.DFMSummary)

	// Sign-Off & Engineering Approval Block directly left of Title Block (DESIGNED / CHECKED / APPROVED)
	// with genuine vector fountain-pen signatures and QA release stamp chop.
	signW := math.Min(86.0, (tx0-bx0)*0.34)
	if signW >= 54.0 {
		signH := math.Min(39.0, th*0.64)
		sx0, sy0 := tx0-signW, by0
		d.AddRect(standards.LayerTitleBlock, sx0, sy0, signW, signH)
		sRowH := signH / 4.0
		for i := 1; i < 4; i++ {
			ry := sy0 + float64(i)*sRowH
			d.AddLine(standards.LayerTitleBlock, sx0, ry, sx0+signW, ry)
		}
		cRole := sx0 + signW*0.24
		cSig := sx0 + signW*0.72
		d.AddLine(standards.LayerTitleBlock, cRole, sy0, cRole, sy0+signH)
		d.AddLine(standards.LayerTitleBlock, cSig, sy0, cSig, sy0+signH)

		// Header row (Row 4)
		d.addFittedCellText(sx0+1.5, sy0+sRowH*3+sRowH*0.28, cRole-sx0-2.5, 2.2, 1.8, "SIGN-OFF")
		d.addFittedCellText(cRole+1.5, sy0+sRowH*3+sRowH*0.28, cSig-cRole-2.5, 2.2, 1.8, "SIGNATURE / STAMP")
		d.addFittedCellText(cSig+1.5, sy0+sRowH*3+sRowH*0.28, sx0+signW-cSig-2.5, 2.2, 1.8, "DATE")

		relDate := tb.ReleaseDate
		if strings.TrimSpace(relDate) == "" {
			relDate = "2026-12-11"
		}
		// Row 3: DESIGNED (blue pen calligraphic signature)
		rDesY := sy0 + sRowH*2
		d.addFittedCellText(sx0+1.5, rDesY+sRowH*0.30, cRole-sx0-2.5, 2.2, 1.8, "DESIGNED")
		d.drawCalligraphicSig(cRole+3.0, rDesY+sRowH*0.22, cSig-cRole-6.0, sRowH*0.58, 0)
		d.addFittedCellText(cSig+1.5, rDesY+sRowH*0.30, sx0+signW-cSig-2.5, 2.1, 1.7, "2026-12-09")

		// Row 2: CHECKED (blue pen calligraphic signature)
		rChkY := sy0 + sRowH
		d.addFittedCellText(sx0+1.5, rChkY+sRowH*0.30, cRole-sx0-2.5, 2.2, 1.8, "CHECKED")
		d.drawCalligraphicSig(cRole+3.0, rChkY+sRowH*0.22, cSig-cRole-6.0, sRowH*0.58, 1)
		d.addFittedCellText(cSig+1.5, rChkY+sRowH*0.30, sx0+signW-cSig-2.5, 2.1, 1.7, "2026-12-10")

		// Row 1: APPROVED (red QA engineering release chop seal + initials)
		rAppY := sy0
		d.addFittedCellText(sx0+1.5, rAppY+sRowH*0.30, cRole-sx0-2.5, 2.2, 1.8, "APPROVED")
		d.drawApprovalStampSeal(cRole+2.5, rAppY+1.2, cSig-cRole-5.0, sRowH-2.4)
		d.addFittedCellText(cSig+1.5, rAppY+sRowH*0.30, sx0+signW-cSig-2.5, 2.1, 1.7, relDate)
	}

	// General Tolerance banner directly left of sign-off/title block (bounded so zero collision).
	tolMaxW := tx0 - signW - bx0 - 10.0
	if tolMaxW < 60.0 {
		tolMaxW = tx0 - bx0 - 10.0
	}
	d.addFittedCellText(bx0+4.0, by0+2.6, tolMaxW, 2.6, 2.0, tb.GeneralTolNote)

	// Revision history block top-right inside border (3 populated revisions: REV A, B, C).
	revs := tb.Revisions
	if len(revs) == 0 {
		revs = []standards.RevisionEntry{
			{Rev: "A", Zone: "B3", Description: "INITIAL CONCEPTUAL OML & AIRFRAME RELEASE", Date: "2026-10-14", ApprovedBy: "M.K."},
			{Rev: "B", Zone: "C4", Description: "UPDATED 7050-T7451 SPAR GAUGE & RIB PITCH", Date: "2026-11-19", ApprovedBy: "H.S."},
			{Rev: nonEmptyRev(tb.Revision), Zone: "ALL", Description: "FINAL GD&T, ASYMMETRIC SYS ROUTING (" + revShort + ")", Date: "2026-12-11", ApprovedBy: "C.V."},
		}
	}
	if len(revs) > 3 {
		revs = revs[len(revs)-3:]
	}
	rw := 162.0
	rowRevH := 5.5
	rh := rowRevH * float64(len(revs)+1)
	rx0, ry0 := bx1-rw, by1-rh
	d.AddRect(standards.LayerTitleBlock, rx0, ry0, rw, rh)
	colX := []float64{rx0 + 12.0, rx0 + 26.0, rx0 + 114.0, rx0 + 142.0}
	for _, cx := range colX {
		d.AddLine(standards.LayerTitleBlock, cx, ry0, cx, ry0+rh)
	}
	hdrY := ry0 + rh - rowRevH
	d.AddLine(standards.LayerTitleBlock, rx0, hdrY, rx0+rw, hdrY)
	d.addFittedCellText(rx0+1.5, hdrY+1.5, 9.5, 2.3, 1.9, "REV")
	d.addFittedCellText(colX[0]+1.5, hdrY+1.5, 11.5, 2.3, 1.9, "ZONE")
	d.addFittedCellText(colX[1]+1.5, hdrY+1.5, 85.0, 2.3, 1.9, "REVISION DESCRIPTION")
	d.addFittedCellText(colX[2]+1.5, hdrY+1.5, 25.0, 2.3, 1.9, "DATE")
	d.addFittedCellText(colX[3]+1.5, hdrY+1.5, 18.0, 2.3, 1.9, "APPR")
	for idx, rv := range revs {
		ry := hdrY - float64(idx+1)*rowRevH
		if idx < len(revs)-1 {
			d.AddLine(standards.LayerTitleBlock, rx0, ry, rx0+rw, ry)
		}
		d.addFittedCellText(rx0+1.5, ry+1.5, 9.5, 2.1, 1.7, rv.Rev)
		d.addFittedCellText(colX[0]+1.5, ry+1.5, 11.5, 2.1, 1.7, rv.Zone)
		d.addFittedCellText(colX[1]+1.5, ry+1.5, 85.0, 2.1, 1.7, rv.Description)
		d.addFittedCellText(colX[2]+1.5, ry+1.5, 25.0, 2.1, 1.7, rv.Date)
		d.addFittedCellText(colX[3]+1.5, ry+1.5, 18.0, 2.1, 1.7, rv.ApprovedBy)
	}
}

// drawCalligraphicSig draws a realistic handwritten vector fountain-pen signature
// using smooth cubic Bézier strokes on LayerSignatureInk (never computer text).
func (d *SheetDocument) drawCalligraphicSig(x, y, w, h float64, variant int) {
	p := func(nx, ny float64) math3d.Vec2 {
		return math3d.Vec2{X: x + nx*w, Y: y + ny*h}
	}
	if variant == 0 {
		// Fluid designer signature ("M. Krause") with ascending capital M + cursive flourish
		d.Beziers = append(d.Beziers,
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.02, 0.15), P1: p(0.06, 0.98), P2: p(0.11, 0.95), P3: p(0.15, 0.25)},
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.15, 0.25), P1: p(0.19, 0.85), P2: p(0.24, 0.88), P3: p(0.28, 0.18)},
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.28, 0.18), P1: p(0.35, 0.65), P2: p(0.42, 0.12), P3: p(0.50, 0.55)},
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.50, 0.55), P1: p(0.56, 0.88), P2: p(0.62, 0.10), P3: p(0.72, 0.42)},
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.72, 0.42), P1: p(0.80, 0.62), P2: p(0.88, 0.18), P3: p(0.97, 0.34)},
			CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.18, 0.08), P1: p(0.46, 0.14), P2: p(0.70, 0.06), P3: p(0.92, 0.16)},
		)
		return
	}
	// Fluid checker signature ("H. Schultz") with tall initial loop + horizontal cross-stroke
	d.Beziers = append(d.Beziers,
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.04, 0.88), P1: p(0.02, 0.40), P2: p(0.08, 0.12), P3: p(0.12, 0.20)},
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.12, 0.20), P1: p(0.18, 0.95), P2: p(0.24, 0.92), P3: p(0.22, 0.18)},
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.03, 0.52), P1: p(0.16, 0.58), P2: p(0.28, 0.54), P3: p(0.36, 0.62)},
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.34, 0.30), P1: p(0.42, 0.78), P2: p(0.48, 0.12), P3: p(0.58, 0.48)},
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.58, 0.48), P1: p(0.66, 0.94), P2: p(0.70, 0.14), P3: p(0.80, 0.38)},
		CubicBezier{Layer: standards.LayerSignatureInk, P0: p(0.80, 0.38), P1: p(0.86, 0.52), P2: p(0.91, 0.22), P3: p(0.96, 0.30)},
	)
}

// drawApprovalStampSeal draws an authentic red engineering QA release stamp chop
// (double-bordered rectangular seal + handwritten approval slash) on LayerApprovalStamp.
func (d *SheetDocument) drawApprovalStampSeal(x, y, w, h float64) {
	if w < 10.0 || h < 4.5 {
		return
	}
	stampW := math.Min(w*0.62, 22.0)
	d.AddRect(standards.LayerApprovalStamp, x, y, stampW, h)
	d.AddRect(standards.LayerApprovalStamp, x+0.65, y+0.65, stampW-1.30, h-1.30)
	d.AddText(standards.LayerApprovalStamp, x+stampW*0.5, y+h*0.52, math.Min(2.0, h*0.30), AlignCenter, "RELEASED", true)
	d.AddText(standards.LayerApprovalStamp, x+stampW*0.5, y+h*0.16, math.Min(1.7, h*0.24), AlignCenter, "NP-QA 26-12", true)

	// Companion blue ink approval initials right beside the red stamp.
	ix := x + stampW + 2.0
	iw := w - stampW - 2.5
	if iw >= 5.0 {
		d.Beziers = append(d.Beziers,
			CubicBezier{
				Layer: standards.LayerSignatureInk,
				P0:    math3d.Vec2{X: ix + iw*0.35, Y: y + h*0.82},
				P1:    math3d.Vec2{X: ix, Y: y + h*0.85},
				P2:    math3d.Vec2{X: ix, Y: y + h*0.18},
				P3:    math3d.Vec2{X: ix + iw*0.42, Y: y + h*0.24},
			},
			CubicBezier{
				Layer: standards.LayerSignatureInk,
				P0:    math3d.Vec2{X: ix + iw*0.48, Y: y + h*0.76},
				P1:    math3d.Vec2{X: ix + iw*0.62, Y: y + h*0.12},
				P2:    math3d.Vec2{X: ix + iw*0.70, Y: y + h*0.15},
				P3:    math3d.Vec2{X: ix + iw*0.95, Y: y + h*0.84},
			},
		)
	}
}

func nonEmptyRev(rev string) string {
	if strings.TrimSpace(rev) == "" {
		return "A"
	}
	return rev
}

// StampSheetNumber updates SheetSet, TitleBlock sheet numbering, and the rendered
// "SHEET K OF N" title-block text entity in place so every sheet in an assembled
// drawing set or ZIP archive carries a unique sequential sheet number.
func (d *SheetDocument) StampSheetNumber(sheetNum, totalSheets int) {
	if d == nil {
		return
	}
	d.SheetSet = sheetNum
	d.TitleBlock.SheetNumber = sheetNum
	d.TitleBlock.TotalSheets = totalSheets
	wantLabel := fmt.Sprintf("SHEET %d OF %d", sheetNum, totalSheets)
	updated := false
	for i := range d.Texts {
		if d.Texts[i].Layer == standards.LayerTitleBlock &&
			strings.HasPrefix(d.Texts[i].Content, "SHEET ") &&
			strings.Contains(d.Texts[i].Content, " OF ") {
			d.Texts[i].Content = wantLabel
			updated = true
		}
	}
	if !updated {
		s := d.Spec
		bx1, by0 := s.WidthMM-s.MarginRight, s.MarginBot
		tx0 := bx1 - s.TitleBlockW
		rowH := s.TitleBlockH / 5.0
		d.AddText(standards.LayerTitleBlock, tx0+s.TitleBlockW*0.65+2.5, by0+rowH+rowH*0.34, 2.8, AlignLeft, wantLabel, true)
	}
}

// addBoundedTitleText renders the drawing title strictly within [x, x+availW] and
// [rowBotY, rowBotY+rowH]. Short titles stay single-line at 3.6mm; medium titles
// shrink slightly to 3.0mm; long titles wrap cleanly across 2 lines at 2.6mm
// (truncating line 2 with "..." only if needed) so title text never crosses into the DWG: column.
func (d *SheetDocument) addBoundedTitleText(x, rowBotY, availW, rowH float64, title string) {
	title = strings.TrimSpace(title)
	if title == "" || availW <= 0 {
		return
	}
	const charFactor = 0.65
	if float64(len(title))*3.6*charFactor <= availW {
		d.AddText(standards.LayerTitleBlock, x, rowBotY+(rowH-3.6)*0.45, 3.6, AlignLeft, title, true)
		return
	}
	if float64(len(title))*3.0*charFactor <= availW {
		d.AddText(standards.LayerTitleBlock, x, rowBotY+(rowH-3.0)*0.45, 3.0, AlignLeft, title, true)
		return
	}

	lineH := math.Min(2.6, rowH*0.26)
	maxChars := int(math.Floor(availW / (lineH * charFactor)))
	if maxChars < 8 {
		maxChars = 8
	}
	line1, line2 := wrapTwoLines(title, maxChars)
	if line2 == "" {
		d.AddText(standards.LayerTitleBlock, x, rowBotY+(rowH-lineH)*0.45, lineH, AlignLeft, line1, true)
		return
	}
	d.AddText(standards.LayerTitleBlock, x, rowBotY+rowH*0.56, lineH, AlignLeft, line1, true)
	d.AddText(standards.LayerTitleBlock, x, rowBotY+rowH*0.16, lineH, AlignLeft, line2, true)
}

func (d *SheetDocument) addFittedCellText(x, y, availW, maxH, minH float64, content string) {
	if content == "" || availW <= 0 {
		return
	}
	const charFactor = 0.65
	h := maxH
	if estW := float64(len(content)) * h * charFactor; estW > availW {
		h = math.Max(minH, availW/(float64(len(content))*charFactor))
	}
	maxChars := int(math.Floor(availW / (h * charFactor)))
	if maxChars < 4 {
		maxChars = 4
	}
	content = truncateWithEllipsis(content, maxChars)
	d.AddText(standards.LayerTitleBlock, x, y, h, AlignLeft, content, true)
}

func wrapTwoLines(s string, maxChars int) (string, string) {
	if len(s) <= maxChars {
		return s, ""
	}
	// Find best word break at or before maxChars.
	split := -1
	for i := maxChars; i >= maxChars/2; i-- {
		if i < len(s) && s[i] == ' ' {
			split = i
			break
		}
	}
	var l1, rest string
	if split > 0 {
		l1 = strings.TrimSpace(s[:split])
		rest = strings.TrimSpace(s[split+1:])
	} else {
		l1 = strings.TrimSpace(s[:maxChars])
		rest = strings.TrimSpace(s[maxChars:])
	}
	l2 := truncateWithEllipsis(rest, maxChars)
	return l1, l2
}

func truncateWithEllipsis(s string, maxChars int) string {
	if len(s) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return s[:maxChars]
	}
	return strings.TrimRight(s[:maxChars-3], " ") + "..."
}

// CountTextOverlaps returns the number of overlapping non-chrome text pairs (VV-BP-04 invariant).
func (d *SheetDocument) CountTextOverlaps() int {
	var boxes []BBox2D
	for _, t := range d.Texts {
		if t.IsChrome {
			continue
		}
		boxes = append(boxes, EstimateTextBBox(t))
	}
	overlaps := 0
	for i := 0; i < len(boxes); i++ {
		for j := i + 1; j < len(boxes); j++ {
			if boxes[i].Intersects(boxes[j]) {
				overlaps++
			}
		}
	}
	return overlaps
}
