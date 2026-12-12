package ga

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/hlr"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/layout"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Generate constructs a complete ASME Y14.5 / ISO 128 Multi-View General Arrangement
// SheetDocument from a generic GASpec (3-view + isometric + optional exploded view +
// dimension chains + callout balloons + BOM/spec table + GD&T frames + hit regions).
func Generate(spec GASpec) (*LayoutResult, error) {
	if len(spec.Parts) == 0 {
		return nil, fmt.Errorf("ga: at least one ViewMesh part is required")
	}

	// Normalize defaults.
	if spec.Format == "" {
		spec.Format = standards.FormatISOA1
	}
	if spec.Units == "" {
		spec.Units = standards.UnitsDualMM
	}
	if spec.Projection == "" {
		spec.Projection = standards.ProjectionThirdAngle
	}
	if spec.ReleaseStatus == "" {
		spec.ReleaseStatus = standards.ReleaseProduction
	}
	if spec.SheetID == "" {
		spec.SheetID = "GA-001"
	}
	if spec.SheetNumber <= 0 {
		spec.SheetNumber = 1
	}
	if spec.HLRSubSamples <= 0 {
		spec.HLRSubSamples = 4
	}
	if spec.ExplodeFactor <= 0 {
		spec.ExplodeFactor = 1.0
	}

	// Combine scenes and compute overall 3D bounding box.
	combined, overallBB := combineScenes(spec.Parts)
	if overallBB.IsEmpty() {
		return nil, fmt.Errorf("ga: parts contain no geometry")
	}
	size := overallBB.Size()
	lengthM := math.Max(0.1, size.X)
	spanM := math.Max(0.1, size.Y)
	heightM := math.Max(0.1, size.Z)

	sheetSpec := standards.GetSheetSpec(spec.Format)
	x0, y0, x1, y1 := sheetSpec.PrintableRect()
	drawW := x1 - x0
	drawH := y1 - y0
	tScale := clampF(sheetSpec.WidthMM/841.0, 0.55, 1.35)
	titleH := 4.4 * tScale

	// Partition sheet into non-overlapping zones:
	// Left column (0..58% width): Top Planform + Side Elevation (X-aligned), Scale Bar at bottom.
	// Right column (60..100% width): Front View (upper-left), Iso/Exploded (upper-right), BOM/Specs (lower, above Title Block).
	leftX0 := x0 + 18.0*tScale
	leftX1 := x0 + drawW*0.58
	rightX0 := x0 + drawW*0.60
	rightX1 := x1 - 6.0*tScale
	rightW := rightX1 - rightX0

	var topY0, topY1, sideY0, sideY1 float64
	if spec.Projection == standards.ProjectionFirstAngle {
		// First-angle: Side elevation above Top planform.
		sideY0 = y0 + drawH*0.46
		sideY1 = y1 - 20.0*tScale
		topY0 = y0 + 38.0*tScale
		topY1 = y0 + drawH*0.43
	} else {
		// Third-angle (ASME Y14.5 default): Top planform above Side elevation.
		topY0 = y0 + drawH*0.46
		topY1 = y1 - 20.0*tScale
		sideY0 = y0 + 38.0*tScale
		sideY1 = y0 + drawH*0.43
	}

	availLeftW := (leftX1 - leftX0) - 36.0*tScale
	availTopH := (topY1 - topY0) - 28.0*tScale
	availSideH := (sideY1 - sideY0) - 28.0*tScale

	mainScale := spec.ScaleOverride
	if mainScale <= 0 {
		sTop := layout.SelectPreferredScale(lengthM, spanM, availLeftW, availTopH)
		sSide := layout.SelectPreferredScale(lengthM, heightM, availLeftW, availSideH)
		mainScale = math.Min(sTop, sSide)
	}

	tb := spec.TitleBlock
	tb.DrawingTitle = nonEmptyStr(tb.DrawingTitle, nonEmptyStr(spec.Title, "GENERAL ARRANGEMENT"))
	tb.Units = spec.Units
	tb.Projection = spec.Projection
	tb.ReleaseStatus = spec.ReleaseStatus
	tb.ScaleLabel = standards.FormatScale(mainScale)
	if tb.SheetNumber <= 0 {
		tb.SheetNumber = spec.SheetNumber
	}
	if tb.TotalSheets <= 0 {
		tb.TotalSheets = 1
	}

	doc := vector.NewSheetDocument(spec.SheetID, spec.SheetNumber, spec.Format, tb)
	occ := &layout.OccupancyIndex{}

	// Zone separator hairline between left orthographic column and right pictorial/tables column.
	doc.AddLine(standards.LayerHatch, x0+drawW*0.59, y0+68.0*tScale, x0+drawW*0.59, y1-14.0*tScale)

	// Project & place Top and Side views (shared X-axis alignment).
	camTop := hlr.StandardCamera(hlr.ViewTop)
	camSide := hlr.StandardCamera(hlr.ViewSide)
	topSegs := hlr.ProjectWithHLR(combined, camTop, spec.HLRSubSamples)
	sideSegs := hlr.ProjectWithHLR(combined, camSide, spec.HLRSubSamples)
	bbTop := hlr.BBoxOfSegments(topSegs)
	bbSide := hlr.BBoxOfSegments(sideSegs)

	mmPerM := 1000.0 * mainScale
	viewLeftX := leftX0 + 18.0*tScale + 0.5*(availLeftW-lengthM*mmPerM)
	sharedOrigX := viewLeftX - bbTop.MinX*mmPerM

	topMidY := 0.5 * (bbTop.MinY + bbTop.MaxY)
	sideMidY := 0.5 * (bbSide.MinY + bbSide.MaxY)
	topVP := ViewportRect{
		View:     hlr.ViewTop,
		Camera:   camTop,
		X0:       leftX0,
		Y0:       topY0,
		X1:       leftX1,
		Y1:       topY1,
		OriginMM: math3d.Vec2{X: sharedOrigX, Y: 0.5*(topY0+topY1) - topMidY*mmPerM},
		Scale:    mainScale,
	}
	sideVP := ViewportRect{
		View:     hlr.ViewSide,
		Camera:   camSide,
		X0:       leftX0,
		Y0:       sideY0,
		X1:       leftX1,
		Y1:       sideY1,
		OriginMM: math3d.Vec2{X: sharedOrigX, Y: 0.5*(sideY0+sideY1) - sideMidY*mmPerM},
		Scale:    mainScale,
	}

	hlr.RenderSegmentsToSheet(doc, topSegs, topVP.OriginMM, topVP.Scale)
	hlr.RenderSegmentsToSheet(doc, sideSegs, sideVP.OriginMM, sideVP.Scale)
	drawViewCenterlines(doc, topVP, overallBB)
	drawViewCenterlines(doc, sideVP, overallBB)

	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: leftX0 + 4*tScale, Y: topY1 - 4*tScale}, titleH, vector.AlignLeft,
		fmt.Sprintf("TOP PLANFORM VIEW — SCALE %s", standards.FormatScale(mainScale)))
	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: leftX0 + 4*tScale, Y: sideY1 - 4*tScale}, titleH, vector.AlignLeft,
		fmt.Sprintf("SIDE ELEVATION VIEW — SCALE %s", standards.FormatScale(mainScale)))

	// Right-upper zone: Front View + Isometric / Exploded pictorial views.
	upperY0 := y0 + drawH*0.56
	upperY1 := y1 - 20.0*tScale
	hasPictorial := spec.IncludeIso || spec.IncludeExploded

	frontX0 := rightX0 + 4.0*tScale
	frontX1 := rightX1 - 4.0*tScale
	if hasPictorial {
		frontX1 = rightX0 + rightW*0.48
	}
	camFront := hlr.StandardCamera(hlr.ViewFront)
	frontSegs := hlr.ProjectWithHLR(combined, camFront, spec.HLRSubSamples)
	bbFront := hlr.BBoxOfSegments(frontSegs)
	frontScale := layout.SelectPreferredScale(
		math.Max(0.1, bbFront.MaxX-bbFront.MinX),
		math.Max(0.1, bbFront.MaxY-bbFront.MinY),
		(frontX1-frontX0)-16.0*tScale,
		(upperY1-upperY0)-24.0*tScale,
	)
	frontMM := 1000.0 * frontScale
	frontVP := ViewportRect{
		View:   hlr.ViewFront,
		Camera: camFront,
		X0:     frontX0,
		Y0:     upperY0,
		X1:     frontX1,
		Y1:     upperY1,
		OriginMM: math3d.Vec2{
			X: 0.5*(frontX0+frontX1) - 0.5*(bbFront.MinX+bbFront.MaxX)*frontMM,
			Y: 0.5*(upperY0+upperY1) - 0.5*(bbFront.MinY+bbFront.MaxY)*frontMM,
		},
		Scale: frontScale,
	}
	hlr.RenderSegmentsToSheet(doc, frontSegs, frontVP.OriginMM, frontVP.Scale)
	drawViewCenterlines(doc, frontVP, overallBB)
	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: frontX0 + 2*tScale, Y: upperY1 - 4*tScale}, titleH*0.88, vector.AlignLeft,
		fmt.Sprintf("FRONT VIEW — %s", standards.FormatScale(frontScale)))

	viewports := map[hlr.ViewType]ViewportRect{
		hlr.ViewTop:   topVP,
		hlr.ViewSide:  sideVP,
		hlr.ViewFront: frontVP,
	}

	// Isometric and/or Exploded pictorial view in right-upper-right zone.
	var isoScale float64
	var explodedVP *ViewportRect
	if hasPictorial {
		picX0 := rightX0 + rightW*0.51
		picX1 := rightX1 - 4.0*tScale
		doc.AddLine(standards.LayerHatch, rightX0+rightW*0.495, upperY0+4*tScale, rightX0+rightW*0.495, upperY1-4*tScale)

		camIso := hlr.StandardCamera(hlr.ViewIso)
		if spec.IncludeIso && spec.IncludeExploded {
			// Split pictorial column vertically: Iso on top, Exploded below.
			midY := 0.5 * (upperY0 + upperY1)
			isoVP := renderPictorialView(doc, occ, combined, camIso, spec.HLRSubSamples, picX0, midY+2*tScale, picX1, upperY1, titleH*0.82, tScale, "ISOMETRIC VIEW")
			viewports[hlr.ViewIso] = isoVP
			isoScale = isoVP.Scale

			expScene := BuildExplodedScene(spec.Parts, spec.ExplodeFactor)
			expVP := renderPictorialView(doc, occ, expScene, camIso, spec.HLRSubSamples, picX0, upperY0, picX1, midY-2*tScale, titleH*0.82, tScale, "EXPLODED ASSEMBLY")
			explodedVP = &expVP
		} else if spec.IncludeExploded {
			expScene := BuildExplodedScene(spec.Parts, spec.ExplodeFactor)
			expVP := renderPictorialView(doc, occ, expScene, camIso, spec.HLRSubSamples, picX0, upperY0, picX1, upperY1, titleH*0.88, tScale, "EXPLODED ASSEMBLY")
			viewports[hlr.ViewIso] = expVP
			explodedVP = &expVP
			isoScale = expVP.Scale
		} else {
			isoVP := renderPictorialView(doc, occ, combined, camIso, spec.HLRSubSamples, picX0, upperY0, picX1, upperY1, titleH*0.88, tScale, "ISOMETRIC VIEW")
			viewports[hlr.ViewIso] = isoVP
			isoScale = isoVP.Scale
		}
	}

	// Register clickable part hit regions across primary views.
	for _, vp := range []ViewportRect{topVP, sideVP, frontVP} {
		registerPartHitRegions(doc, spec.Parts, vp, tScale)
	}

	// Render ASME Y14.5 dimensions (auto-envelope if none explicitly provided).
	dims := spec.Dimensions
	if len(dims) == 0 {
		dims = buildDefaultEnvelopeDims(overallBB)
	}
	dimCount := renderDimensionChains(doc, occ, viewports, dims, spec.Units, tScale)

	// Render numbered callout balloons.
	balloonCount := renderCalloutBalloons(doc, occ, viewports, spec.Balloons, tScale)

	// Render BOM & Specification Table in right-lower zone above Title Block.
	tableY0 := y0 + 72.0*tScale
	tableY1 := upperY0 - 6.0*tScale
	if tableY1-tableY0 > 24.0*tScale {
		drawBOMAndSpecTable(doc, occ, spec.Parts, spec.Specs, rightX0+4*tScale, tableY0, rightW-8*tScale, tableY1-tableY0, tScale)
	}

	// Render optional GD&T Feature Control Frames in bottom-left margin.
	gdtY := y0 + 24.0*tScale
	for i, fcf := range spec.GDTFrames {
		if i >= 4 {
			break
		}
		doc.AddGDTFrame(leftX0+float64(i)*68.0*tScale, gdtY, fcf)
	}

	// Render graphic scale bar & projection symbol at bottom-left.
	drawGraphicScaleBar(doc, occ, leftX0, y0+10.0*tScale, mainScale, tScale)
	drawProjectionSymbol(doc, leftX1-32.0*tScale, y0+14.0*tScale, spec.Projection, tScale)

	return &LayoutResult{
		Doc:              doc,
		Viewports:        viewports,
		ExplodedViewport: explodedVP,
		MainScale:        mainScale,
		FrontScale:       frontScale,
		IsoScale:         isoScale,
		PartCount:        len(spec.Parts),
		DimensionCount:   dimCount,
		BalloonCount:     balloonCount,
	}, nil
}

// BuildExplodedScene offsets each ViewMesh outward from the assembly centroid by
// ExplodeOffset * factor (or auto-computed radial vector when ExplodeOffset is zero)
// and adds dashed assembly trace lines on LayerCenterline.
func BuildExplodedScene(parts []ViewMesh, factor float64) hlr.Scene3D {
	var out hlr.Scene3D
	if len(parts) == 0 {
		return out
	}
	if factor <= 0 {
		factor = 1.0
	}
	_, overall := combineScenes(parts)
	asmCenter := overall.Center()
	diag := math.Max(0.2, overall.Size().Norm())

	for i, p := range parts {
		bb := p.ComputeBounds()
		if bb.IsEmpty() {
			continue
		}
		pc := bb.Center()
		off := p.ExplodeOffset
		if off.NormSq() < 1e-12 {
			radial := pc.Sub(asmCenter)
			if radial.NormSq() < 1e-10 {
				// Fallback vertical stagger for concentric parts.
				off = math3d.Vec3{X: 0, Y: 0, Z: float64(i) * 0.25 * diag}
			} else {
				off = radial.Normalized().Scale(0.35 * diag)
			}
		}
		disp := off.Scale(factor)
		for _, e := range p.Scene.Edges {
			out.Edges = append(out.Edges, hlr.Edge3D{
				A:     e.A.Add(disp),
				B:     e.B.Add(disp),
				Layer: e.Layer,
			})
		}
		for _, tr := range p.Scene.Tris {
			out.Tris = append(out.Tris, hlr.Tri3D{
				A: tr.A.Add(disp),
				B: tr.B.Add(disp),
				C: tr.C.Add(disp),
			})
		}
		if disp.Norm() > 1e-4 {
			out.Edges = append(out.Edges, hlr.Edge3D{
				A:     pc,
				B:     pc.Add(disp),
				Layer: standards.LayerCenterline,
			})
		}
	}
	return out
}

func combineScenes(parts []ViewMesh) (hlr.Scene3D, math3d.BBox3) {
	var sc hlr.Scene3D
	bb := math3d.EmptyBBox3()
	for _, p := range parts {
		sc.Edges = append(sc.Edges, p.Scene.Edges...)
		sc.Tris = append(sc.Tris, p.Scene.Tris...)
		pbb := p.ComputeBounds()
		if !pbb.IsEmpty() {
			bb = bb.Union(pbb)
		}
	}
	return sc, bb
}

func renderPictorialView(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	sc hlr.Scene3D,
	cam hlr.Camera,
	subSamples int,
	x0, y0, x1, y1, titleH, tScale float64,
	label string,
) ViewportRect {
	segs := hlr.ProjectWithHLR(sc, cam, subSamples)
	bb := hlr.BBoxOfSegments(segs)
	scale := layout.SelectPreferredScale(
		math.Max(0.1, bb.MaxX-bb.MinX),
		math.Max(0.1, bb.MaxY-bb.MinY),
		(x1-x0)-12.0*tScale,
		(y1-y0)-18.0*tScale,
	)
	mmPerM := 1000.0 * scale
	vp := ViewportRect{
		View:   cam.Type,
		Camera: cam,
		X0:     x0,
		Y0:     y0,
		X1:     x1,
		Y1:     y1,
		OriginMM: math3d.Vec2{
			X: 0.5*(x0+x1) - 0.5*(bb.MinX+bb.MaxX)*mmPerM,
			Y: 0.5*(y0+y1) - 0.5*(bb.MinY+bb.MaxY)*mmPerM,
		},
		Scale: scale,
	}
	hlr.RenderSegmentsToSheet(doc, segs, vp.OriginMM, vp.Scale)
	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: x0 + 2*tScale, Y: y1 - 4*tScale}, titleH, vector.AlignLeft,
		fmt.Sprintf("%s — %s", label, standards.FormatScale(scale)))
	return vp
}

func drawViewCenterlines(doc *vector.SheetDocument, vp ViewportRect, bb math3d.BBox3) {
	c := bb.Center()
	s := bb.Size()
	pad := 0.08 * math.Max(0.1, s.Norm())
	p0 := vp.MapPoint(math3d.Vec3{X: bb.Min.X - pad, Y: c.Y, Z: c.Z})
	p1 := vp.MapPoint(math3d.Vec3{X: bb.Max.X + pad, Y: c.Y, Z: c.Z})
	if p0.Dist(p1) > 2.0 {
		doc.AddLine(standards.LayerCenterline, p0.X, p0.Y, p1.X, p1.Y)
	}
	q0 := vp.MapPoint(math3d.Vec3{X: c.X, Y: bb.Min.Y - pad, Z: c.Z})
	q1 := vp.MapPoint(math3d.Vec3{X: c.X, Y: bb.Max.Y + pad, Z: c.Z})
	if q0.Dist(q1) > 2.0 {
		doc.AddLine(standards.LayerCenterline, q0.X, q0.Y, q1.X, q1.Y)
	}
}

func registerPartHitRegions(doc *vector.SheetDocument, parts []ViewMesh, vp ViewportRect, tScale float64) {
	pad := 2.0 * tScale
	for i, p := range parts {
		pbb := p.ComputeBounds()
		if pbb.IsEmpty() {
			continue
		}
		corners := [8]math3d.Vec3{
			{X: pbb.Min.X, Y: pbb.Min.Y, Z: pbb.Min.Z},
			{X: pbb.Max.X, Y: pbb.Min.Y, Z: pbb.Min.Z},
			{X: pbb.Min.X, Y: pbb.Max.Y, Z: pbb.Min.Z},
			{X: pbb.Max.X, Y: pbb.Max.Y, Z: pbb.Min.Z},
			{X: pbb.Min.X, Y: pbb.Min.Y, Z: pbb.Max.Z},
			{X: pbb.Max.X, Y: pbb.Min.Y, Z: pbb.Max.Z},
			{X: pbb.Min.X, Y: pbb.Max.Y, Z: pbb.Max.Z},
			{X: pbb.Max.X, Y: pbb.Max.Y, Z: pbb.Max.Z},
		}
		b2 := vector.BBox2D{MinX: math.Inf(1), MinY: math.Inf(1), MaxX: math.Inf(-1), MaxY: math.Inf(-1)}
		for _, c := range corners {
			q := vp.MapPoint(c)
			b2.MinX = math.Min(b2.MinX, q.X)
			b2.MinY = math.Min(b2.MinY, q.Y)
			b2.MaxX = math.Max(b2.MaxX, q.X)
			b2.MaxY = math.Max(b2.MaxY, q.Y)
		}
		b2.MinX -= pad
		b2.MinY -= pad
		b2.MaxX += pad
		b2.MaxY += pad
		partID := nonEmptyStr(p.PartID, fmt.Sprintf("PART-%02d", i+1))
		doc.AddPartHitRegion(vector.PartHitRegion{
			PartID:        partID,
			PartName:      nonEmptyStr(p.Name, partID),
			PartNumber:    nonEmptyStr(p.PartNumber, fmt.Sprintf("PN-%03d", i+1)),
			Category:      nonEmptyStr(p.Category, "assembly"),
			TargetSheetID: nonEmptyStr(p.TargetSheetID, fmt.Sprintf("PART-%02d-%s", i+1, partID)),
			BoundsMM:      b2,
		})
	}
}

func drawBOMAndSpecTable(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	parts []ViewMesh,
	specs []SpecRow,
	x, y, w, h, tScale float64,
) {
	doc.AddRect(standards.LayerTitleBlock, x, y, w, h)
	rowH := 5.8 * tScale
	curY := y + h - rowH
	doc.AddLine(standards.LayerTitleBlock, x, curY, x+w, curY)
	occ.PlaceTextCollisionFree(doc, standards.LayerTitleBlock, math3d.Vec2{X: x + 2*tScale, Y: curY + 1.6*tScale}, 2.6*tScale, vector.AlignLeft,
		"ITEM  PART NO.       DESCRIPTION               MATERIAL          QTY")

	maxRows := int((h - rowH*2) / rowH)
	if maxRows < 1 {
		maxRows = 1
	}
	shown := 0
	for i, p := range parts {
		if shown >= maxRows || curY-rowH < y+2*tScale {
			break
		}
		curY -= rowH
		doc.AddLine(standards.LayerHatch, x, curY, x+w, curY)
		qty := p.Qty
		if qty <= 0 {
			qty = 1
		}
		line := fmt.Sprintf("%02d    %-13s  %-24s  %-16s  %d",
			i+1,
			truncStr(nonEmptyStr(p.PartNumber, p.PartID), 13),
			strings.ToUpper(truncStr(nonEmptyStr(p.Name, p.PartID), 24)),
			strings.ToUpper(truncStr(nonEmptyStr(p.Material, "STD"), 16)),
			qty,
		)
		occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: x + 2*tScale, Y: curY + 1.5*tScale}, 2.1*tScale, vector.AlignLeft, line)
		shown++
	}
	for _, sp := range specs {
		if curY-rowH < y+2*tScale {
			break
		}
		curY -= rowH
		doc.AddLine(standards.LayerHatch, x, curY, x+w, curY)
		line := fmt.Sprintf("%-22s : %s", strings.ToUpper(truncStr(sp.Key, 22)), sp.Value)
		occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: x + 2*tScale, Y: curY + 1.5*tScale}, 2.1*tScale, vector.AlignLeft, line)
	}
}

func drawGraphicScaleBar(doc *vector.SheetDocument, occ *layout.OccupancyIndex, x, y, scale, tScale float64) {
	if scale <= 0 {
		return
	}
	// Choose a clean metric bar length (~40..80 mm on paper).
	barM := 1.0
	for _, cand := range []float64{0.1, 0.25, 0.5, 1.0, 2.0, 5.0, 10.0, 20.0} {
		if cand*1000.0*scale >= 35.0*tScale {
			barM = cand
			break
		}
	}
	barMM := barM * 1000.0 * scale
	h := 3.0 * tScale
	doc.AddRect(standards.LayerDimGDT, x, y, barMM, h)
	doc.AddLine(standards.LayerDimGDT, x+0.5*barMM, y, x+0.5*barMM, y+h)
	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: x, Y: y + h + 1.4*tScale}, 2.2*tScale, vector.AlignLeft, "0")
	occ.PlaceTextCollisionFree(doc, standards.LayerDimGDT, math3d.Vec2{X: x + barMM, Y: y + h + 1.4*tScale}, 2.2*tScale, vector.AlignRight,
		fmt.Sprintf("%.2g M (%s)", barM, standards.FormatScale(scale)))
}

func drawProjectionSymbol(doc *vector.SheetDocument, cx, cy float64, proj standards.ProjectionAngle, tScale float64) {
	rOuter := 4.5 * tScale
	rInner := 2.2 * tScale
	// Concentric circles (end view of frustum cone) + trapezoid side view.
	cX := cx
	tX := cx + 11.0*tScale
	if proj == standards.ProjectionFirstAngle {
		cX, tX = tX, cX
	}
	doc.AddCircle(standards.LayerDimGDT, cX, cy, rOuter)
	doc.AddCircle(standards.LayerDimGDT, cX, cy, rInner)
	doc.AddPolyline(standards.LayerDimGDT, []math3d.Vec2{
		{X: tX - 4.5*tScale, Y: cy - rInner},
		{X: tX + 4.5*tScale, Y: cy - rOuter},
		{X: tX + 4.5*tScale, Y: cy + rOuter},
		{X: tX - 4.5*tScale, Y: cy + rInner},
	}, true)
}

func truncStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return s[:maxLen]
	}
	return s[:maxLen-1] + "."
}
