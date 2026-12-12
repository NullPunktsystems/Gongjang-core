// Package vector implements Aperture's pure-Go 2D drafting vector IR
// (SheetDocument) and deterministic exporters for ISO 19005-1 PDF/A-1b,
// AutoCAD DXF AC1032 (R2018), and SVG 1.1.
package vector

import (
	"fmt"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"math"
	"strings"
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
