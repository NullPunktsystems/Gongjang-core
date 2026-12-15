package vector

import (
	"fmt"
	"math"
	"strconv"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

type svgSemanticGroup struct {
	id     string
	layers []standards.LayerStyle
}

func semanticGroupID(id standards.LayerID) string {
	switch id {
	case standards.LayerCenterline, standards.LayerDatumGrid, standards.LayerSectionCut, standards.LayerHatch:
		return "stations"
	case standards.LayerDimGDT, standards.LayerFastenerCallout, standards.LayerDFMFlag:
		return "dimensions"
	case standards.LayerTitleBlock, standards.LayerSignatureInk, standards.LayerApprovalStamp:
		return "titleblock"
	default:
		return "outline"
	}
}

// svgUnitsPerMM scales SVG user-space coordinates by 10x (0.1 mm per user unit)
// while keeping physical width/height in millimeters. This avoids browser
// minimum-font-size clamping (< 6px) and FreeType sub-6px glyph collapse.
const svgUnitsPerMM = 10.0

const svgTextFontAttrs = ` font-family="'osifont', 'ISOCTEUR', 'DIN 1451 Engschrift', 'Liberation Sans Narrow', 'DejaVu Sans Condensed', 'Nimbus Sans Narrow', sans-serif" font-stretch="condensed" font-weight="`

// appendXMLEscaped appends s to dst with XML entity escaping (&, <, >, ", ')
// without allocating a strings.Replacer or intermediate strings.
func appendXMLEscaped(dst []byte, s string) []byte {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&quot;"
		case '\'':
			esc = "&apos;"
		default:
			continue
		}
		dst = append(dst, s[last:i]...)
		dst = append(dst, esc...)
		last = i + 1
	}
	return append(dst, s[last:]...)
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite2(x, y float64) bool {
	return isFinite(x) && isFinite(y)
}

func estimateSVGBytes(doc *SheetDocument) int {
	est := 4096 +
		len(doc.Lines)*68 +
		len(doc.Circles)*56 +
		len(doc.Arcs)*96 +
		len(doc.Beziers)*112 +
		len(doc.Texts)*300 +
		len(doc.PartHitRegions)*240
	for i := range doc.Polylines {
		est += 48 + len(doc.Polylines[i].Points)*20
	}
	return est
}

// ExportSVG renders a SheetDocument to a millimeter-scaled layered SVG 1.1 document
// grouped into top-level semantic groups (outline, stations, dimensions, titleblock)
// with canonical engineering layers nested inside each group.
func ExportSVG(doc *SheetDocument) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("vector: nil SheetDocument")
	}
	w, h := doc.Spec.WidthMM, doc.Spec.HeightMM
	uw, uh := w*svgUnitsPerMM, h*svgUnitsPerMM

	// Pre-allocate one contiguous output buffer from entity counts to eliminate
	// repeated multi-100KB buffer reallocations and fmt.Fprintf overhead.
	out := make([]byte, 0, estimateSVGBytes(doc))
	out = append(out, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\" width=\""...)
	out = strconv.AppendFloat(out, w, 'f', 2, 64)
	out = append(out, "mm\" height=\""...)
	out = strconv.AppendFloat(out, h, 'f', 2, 64)
	out = append(out, "mm\" viewBox=\"0 0 "...)
	out = strconv.AppendFloat(out, uw, 'f', 3, 64)
	out = append(out, ' ')
	out = strconv.AppendFloat(out, uh, 'f', 3, 64)
	out = append(out, "\" shape-rendering=\"geometricPrecision\" text-rendering=\"geometricPrecision\">\n<metadata><aperture sheet=\""...)
	out = appendXMLEscaped(out, doc.SheetID)
	out = append(out, "\" rev=\""...)
	out = appendXMLEscaped(out, doc.TitleBlock.RevisionID)
	out = append(out, "\" prov=\""...)
	out = appendXMLEscaped(out, doc.TitleBlock.ProvenanceHash)
	out = append(out, "\"/></metadata>\n<rect x=\"0\" y=\"0\" width=\""...)
	out = strconv.AppendFloat(out, uw, 'f', 3, 64)
	out = append(out, "\" height=\""...)
	out = strconv.AppendFloat(out, uh, 'f', 3, 64)
	out = append(out, "\" fill=\"#FFFFFF\"/>\n"...)

	groups := [4]svgSemanticGroup{
		{id: "outline"},
		{id: "stations"},
		{id: "dimensions"},
		{id: "titleblock"},
	}
	for _, st := range standards.CanonicalLayers() {
		var idx int
		switch semanticGroupID(st.ID) {
		case "outline":
			idx = 0
		case "stations":
			idx = 1
		case "dimensions":
			idx = 2
		default:
			idx = 3
		}
		groups[idx].layers = append(groups[idx].layers, st)
	}

	// Single-pass presence flags per canonical layer avoid scanning empty entity slices 13x.
	const (
		hasLine uint8 = 1 << iota
		hasPoly
		hasCircle
		hasArc
		hasBezier
		hasText
	)
	layerFlags := make(map[standards.LayerID]uint8, 16)
	for i := range doc.Lines {
		layerFlags[doc.Lines[i].Layer] |= hasLine
	}
	for i := range doc.Polylines {
		layerFlags[doc.Polylines[i].Layer] |= hasPoly
	}
	for i := range doc.Circles {
		layerFlags[doc.Circles[i].Layer] |= hasCircle
	}
	for i := range doc.Arcs {
		layerFlags[doc.Arcs[i].Layer] |= hasArc
	}
	for i := range doc.Beziers {
		layerFlags[doc.Beziers[i].Layer] |= hasBezier
	}
	for i := range doc.Texts {
		layerFlags[doc.Texts[i].Layer] |= hasText
	}

	// Flip Y axis so drafting bottom-left origin maps to SVG top-left origin.
	for i := range groups {
		grp := &groups[i]
		out = append(out, "<g id=\""...)
		out = append(out, grp.id...)
		out = append(out, "\">\n"...)
		for _, st := range grp.layers {
			out = appendSVGLayer(out, doc, st, h, layerFlags[st.ID])
		}
		out = append(out, "</g>\n"...)
	}

	if len(doc.PartHitRegions) > 0 {
		out = append(out, "<g id=\"part_hit_regions\">\n"...)
		for i := range doc.PartHitRegions {
			hr := &doc.PartHitRegions[i]
			if !isFinite2(hr.BoundsMM.MinX, hr.BoundsMM.MinY) || !isFinite2(hr.BoundsMM.MaxX, hr.BoundsMM.MaxY) {
				continue
			}
			rw := hr.BoundsMM.MaxX - hr.BoundsMM.MinX
			rh := hr.BoundsMM.MaxY - hr.BoundsMM.MinY
			if rw <= 0 || rh <= 0 {
				continue
			}
			out = append(out, "  <g class=\"part-hit\" data-part-id=\""...)
			out = appendXMLEscaped(out, hr.PartID)
			out = append(out, "\" data-part-name=\""...)
			out = appendXMLEscaped(out, hr.PartName)
			out = append(out, "\" data-part-number=\""...)
			out = appendXMLEscaped(out, hr.PartNumber)
			out = append(out, "\" data-category=\""...)
			out = appendXMLEscaped(out, hr.Category)
			out = append(out, "\" data-target-sheet=\""...)
			out = appendXMLEscaped(out, hr.TargetSheetID)
			out = append(out, "\">\n    <rect x=\""...)
			out = strconv.AppendFloat(out, hr.BoundsMM.MinX*svgUnitsPerMM, 'f', 3, 64)
			out = append(out, "\" y=\""...)
			out = strconv.AppendFloat(out, (h-hr.BoundsMM.MaxY)*svgUnitsPerMM, 'f', 3, 64)
			out = append(out, "\" width=\""...)
			out = strconv.AppendFloat(out, rw*svgUnitsPerMM, 'f', 3, 64)
			out = append(out, "\" height=\""...)
			out = strconv.AppendFloat(out, rh*svgUnitsPerMM, 'f', 3, 64)
			out = append(out, "\" fill=\"transparent\" stroke=\"none\"/>\n  </g>\n"...)
		}
		out = append(out, "</g>\n"...)
	}

	out = append(out, "</svg>\n"...)
	return out, nil
}

// svgLayerStroke returns the strict 4-tier ISO 128-24 / ASME Y14.2M line weight (mm)
// and dash array for lossless SVG output: extra-thick outline (0.70), thick visible
// (0.42), medium hidden (0.24), and thin dimension/centerline/hatch (0.14-0.15).
func svgLayerStroke(st standards.LayerStyle) (float64, []float64) {
	switch st.ID {
	case standards.LayerOMLVisible:
		return 0.70, nil
	case standards.LayerSectionCut:
		return 0.65, []float64{14.0, 2.0, 2.0, 2.0, 2.0, 2.0}
	case standards.LayerIMLVisible:
		return 0.42, nil
	case standards.LayerTitleBlock:
		return 0.35, nil
	case standards.LayerApprovalStamp:
		return 0.28, nil
	case standards.LayerSignatureInk:
		return 0.26, nil
	case standards.LayerHidden:
		return 0.24, []float64{3.0, 1.4}
	case standards.LayerDimGDT, standards.LayerFastenerCallout:
		return 0.15, nil
	case standards.LayerCenterline, standards.LayerDatumGrid:
		return 0.14, []float64{12.0, 1.6, 2.0, 1.6}
	case standards.LayerHatch:
		return 0.14, nil
	default:
		return st.WidthMM, st.DashMM
	}
}

func appendSVGLayer(out []byte, doc *SheetDocument, st standards.LayerStyle, h float64, flags uint8) []byte {
	const s = svgUnitsPerMM
	widthMM, dashMM := svgLayerStroke(st)

	out = append(out, "  <g id=\"layer_"...)
	out = append(out, string(st.ID)...)
	out = append(out, "\" fill=\"none\" stroke=\""...)
	out = append(out, st.PrintHex...)
	out = append(out, "\" stroke-width=\""...)
	out = strconv.AppendFloat(out, widthMM*s, 'f', 3, 64)
	out = append(out, "\" stroke-linecap=\"round\" stroke-linejoin=\"round\""...)
	if len(dashMM) > 0 {
		out = append(out, " stroke-dasharray=\""...)
		for i, v := range dashMM {
			if i > 0 {
				out = append(out, ',')
			}
			out = strconv.AppendFloat(out, v*s, 'f', 2, 64)
		}
		out = append(out, '"')
	}
	if flags == 0 {
		out = append(out, ">\n  </g>\n"...)
		return out
	}
	out = append(out, ">\n"...)

	layerID := st.ID
	if flags&(1<<0) != 0 {
		for i := range doc.Lines {
			ln := &doc.Lines[i]
			if ln.Layer != layerID || !isFinite2(ln.A.X, ln.A.Y) || !isFinite2(ln.B.X, ln.B.Y) {
				continue
			}
			out = append(out, "    <line x1=\""...)
			out = strconv.AppendFloat(out, ln.A.X*s, 'f', 3, 64)
			out = append(out, "\" y1=\""...)
			out = strconv.AppendFloat(out, (h-ln.A.Y)*s, 'f', 3, 64)
			out = append(out, "\" x2=\""...)
			out = strconv.AppendFloat(out, ln.B.X*s, 'f', 3, 64)
			out = append(out, "\" y2=\""...)
			out = strconv.AppendFloat(out, (h-ln.B.Y)*s, 'f', 3, 64)
			out = append(out, "\"/>\n"...)
		}
	}
	if flags&(1<<1) != 0 {
		for i := range doc.Polylines {
			pl := &doc.Polylines[i]
			if pl.Layer != layerID || len(pl.Points) < 2 {
				continue
			}
			valid := true
			for _, p := range pl.Points {
				if !isFinite2(p.X, p.Y) {
					valid = false
					break
				}
			}
			if !valid {
				continue
			}
			out = append(out, "    <path d=\""...)
			for pi, p := range pl.Points {
				if pi == 0 {
					out = append(out, 'M')
				} else {
					out = append(out, " L"...)
				}
				out = strconv.AppendFloat(out, p.X*s, 'f', 3, 64)
				out = append(out, ' ')
				out = strconv.AppendFloat(out, (h-p.Y)*s, 'f', 3, 64)
			}
			if pl.Closed {
				out = append(out, " Z"...)
			}
			if pl.Filled {
				out = append(out, "\" fill=\""...)
				out = append(out, st.PrintHex...)
				out = append(out, "\" stroke=\"none\"/>\n"...)
			} else {
				out = append(out, "\"/>\n"...)
			}
		}
	}
	if flags&(1<<2) != 0 {
		for i := range doc.Circles {
			c := &doc.Circles[i]
			if c.Layer != layerID || !isFinite2(c.Center.X, c.Center.Y) || !(c.Radius > 0) || !isFinite(c.Radius) {
				continue
			}
			out = append(out, "    <circle cx=\""...)
			out = strconv.AppendFloat(out, c.Center.X*s, 'f', 3, 64)
			out = append(out, "\" cy=\""...)
			out = strconv.AppendFloat(out, (h-c.Center.Y)*s, 'f', 3, 64)
			out = append(out, "\" r=\""...)
			out = strconv.AppendFloat(out, c.Radius*s, 'f', 3, 64)
			out = append(out, "\"/>\n"...)
		}
	}
	if flags&(1<<3) != 0 {
		for i := range doc.Arcs {
			a := &doc.Arcs[i]
			if a.Layer != layerID || !(a.Radius > 0) || math.IsInf(a.Radius, 0) ||
				math.IsNaN(a.StartRad) || math.IsInf(a.StartRad, 0) ||
				math.IsNaN(a.EndRad) || math.IsInf(a.EndRad, 0) ||
				math.IsNaN(a.Center.X) || math.IsInf(a.Center.X, 0) ||
				math.IsNaN(a.Center.Y) || math.IsInf(a.Center.Y, 0) {
				continue
			}
			x1 := (a.Center.X + a.Radius*math.Cos(a.StartRad)) * s
			y1 := (h - (a.Center.Y + a.Radius*math.Sin(a.StartRad))) * s
			x2 := (a.Center.X + a.Radius*math.Cos(a.EndRad)) * s
			y2 := (h - (a.Center.Y + a.Radius*math.Sin(a.EndRad))) * s
			delta := math.Mod(a.EndRad-a.StartRad, 2*math.Pi)
			if delta < 0 {
				delta += 2 * math.Pi
			}
			largeArc := byte('0')
			if delta > math.Pi {
				largeArc = '1'
			}
			rU := a.Radius * s
			out = append(out, "    <path d=\"M"...)
			out = strconv.AppendFloat(out, x1, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, y1, 'f', 3, 64)
			out = append(out, " A"...)
			out = strconv.AppendFloat(out, rU, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, rU, 'f', 3, 64)
			out = append(out, " 0 "...)
			out = append(out, largeArc)
			out = append(out, " 0 "...)
			out = strconv.AppendFloat(out, x2, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, y2, 'f', 3, 64)
			out = append(out, "\"/>\n"...)
		}
	}
	if flags&(1<<4) != 0 {
		for i := range doc.Beziers {
			bz := &doc.Beziers[i]
			if bz.Layer != layerID ||
				!isFinite2(bz.P0.X, bz.P0.Y) || !isFinite2(bz.P1.X, bz.P1.Y) ||
				!isFinite2(bz.P2.X, bz.P2.Y) || !isFinite2(bz.P3.X, bz.P3.Y) {
				continue
			}
			out = append(out, "    <path d=\"M"...)
			out = strconv.AppendFloat(out, bz.P0.X*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, (h-bz.P0.Y)*s, 'f', 3, 64)
			out = append(out, " C"...)
			out = strconv.AppendFloat(out, bz.P1.X*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, (h-bz.P1.Y)*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, bz.P2.X*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, (h-bz.P2.Y)*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, bz.P3.X*s, 'f', 3, 64)
			out = append(out, ' ')
			out = strconv.AppendFloat(out, (h-bz.P3.Y)*s, 'f', 3, 64)
			out = append(out, "\"/>\n"...)
		}
	}
	if flags&(1<<5) != 0 {
		for i := range doc.Texts {
			t := &doc.Texts[i]
			if t.Layer != layerID || !isFinite2(t.Pos.X, t.Pos.Y) || !(t.HeightMM > 0) || !isFinite(t.HeightMM) || !isFinite(t.AngleRad) {
				continue
			}
			anchor := "start"
			if t.Align == AlignCenter {
				anchor = "middle"
			} else if t.Align == AlignRight {
				anchor = "end"
			}
			tx, ty := t.Pos.X*s, (h-t.Pos.Y)*s
			rotDeg := t.AngleRad * 180.0 / math.Pi
			weight := "500"
			if t.HeightMM >= 3.6 || layerID == standards.LayerSectionCut {
				weight = "600"
			}
			out = append(out, "    <text x=\""...)
			out = strconv.AppendFloat(out, tx, 'f', 3, 64)
			out = append(out, "\" y=\""...)
			out = strconv.AppendFloat(out, ty, 'f', 3, 64)
			out = append(out, '"')
			if math.Abs(rotDeg) > 1e-6 {
				out = append(out, " transform=\"rotate("...)
				out = strconv.AppendFloat(out, -rotDeg, 'f', 2, 64)
				out = append(out, ' ')
				out = strconv.AppendFloat(out, tx, 'f', 3, 64)
				out = append(out, ' ')
				out = strconv.AppendFloat(out, ty, 'f', 3, 64)
				out = append(out, ")\""...)
			}
			out = append(out, svgTextFontAttrs...)
			out = append(out, weight...)
			out = append(out, "\" font-size=\""...)
			out = strconv.AppendFloat(out, t.HeightMM*s, 'f', 2, 64)
			out = append(out, "\" letter-spacing=\"-0.015em\" fill=\""...)
			out = append(out, st.PrintHex...)
			out = append(out, "\" stroke=\"none\" text-anchor=\""...)
			out = append(out, anchor...)
			out = append(out, "\" text-rendering=\"geometricPrecision\">"...)
			out = appendXMLEscaped(out, t.Content)
			out = append(out, "</text>\n"...)
		}
	}
	out = append(out, "  </g>\n"...)
	return out
}
