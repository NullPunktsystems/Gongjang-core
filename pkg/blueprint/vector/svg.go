package vector

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

type svgLayerEntry struct {
	style      standards.LayerStyle
	layerIdx   int
	openTag    string
	emptyGroup string
}

type svgSemanticGroup struct {
	id     string
	layers []svgLayerEntry
}

var (
	cachedCanonicalLayers = standards.CanonicalLayers()
	cachedSVGGroups       = buildSVGSemanticGroups()
)

func canonicalLayerIndex(id standards.LayerID) int {
	switch id {
	case standards.LayerOMLVisible:
		return 0
	case standards.LayerIMLVisible:
		return 1
	case standards.LayerHidden:
		return 2
	case standards.LayerCenterline:
		return 3
	case standards.LayerDatumGrid:
		return 4
	case standards.LayerSectionCut:
		return 5
	case standards.LayerDimGDT:
		return 6
	case standards.LayerHatch:
		return 7
	case standards.LayerCutProfile1To1:
		return 8
	case standards.LayerBendLine:
		return 9
	case standards.LayerBendRelief:
		return 10
	case standards.LayerToolingHole:
		return 11
	case standards.LayerPlyBoundary:
		return 12
	case standards.LayerCoreChamfer:
		return 13
	case standards.LayerFastenerCallout:
		return 14
	case standards.LayerTitleBlock:
		return 15
	case standards.LayerDFMFlag:
		return 16
	case standards.LayerSignatureInk:
		return 17
	case standards.LayerApprovalStamp:
		return 18
	default:
		return -1
	}
}

func buildSVGSemanticGroups() [4]svgSemanticGroup {
	groups := [4]svgSemanticGroup{
		{id: "outline"},
		{id: "stations"},
		{id: "dimensions"},
		{id: "titleblock"},
	}
	const s = svgUnitsPerMM
	for _, st := range cachedCanonicalLayers {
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
		widthMM, dashMM := svgLayerStroke(st)
		hdr := make([]byte, 0, 160)
		hdr = append(hdr, "  <g id=\"layer_"...)
		hdr = append(hdr, string(st.ID)...)
		hdr = append(hdr, "\" fill=\"none\" stroke=\""...)
		hdr = append(hdr, st.PrintHex...)
		hdr = append(hdr, "\" stroke-width=\""...)
		hdr = appendFixed3(hdr, widthMM*s)
		hdr = append(hdr, "\" stroke-linecap=\"round\" stroke-linejoin=\"round\""...)
		if len(dashMM) > 0 {
			hdr = append(hdr, " stroke-dasharray=\""...)
			for i, v := range dashMM {
				if i > 0 {
					hdr = append(hdr, ',')
				}
				hdr = appendFixed2(hdr, v*s)
			}
			hdr = append(hdr, '"')
		}
		openTag := string(hdr) + ">\n"
		emptyGroup := string(hdr) + ">\n  </g>\n"
		groups[idx].layers = append(groups[idx].layers, svgLayerEntry{
			style:      st,
			layerIdx:   canonicalLayerIndex(st.ID),
			openTag:    openTag,
			emptyGroup: emptyGroup,
		})
	}
	return groups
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
	est := 6144 +
		len(doc.Lines)*84 +
		len(doc.Circles)*72 +
		len(doc.Arcs)*112 +
		len(doc.Beziers)*128 +
		len(doc.Texts)*360 +
		len(doc.PartHitRegions)*260
	for i := range doc.Polylines {
		est += 64 + len(doc.Polylines[i].Points)*24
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
	out = appendFixed2(out, w)
	out = append(out, "mm\" height=\""...)
	out = appendFixed2(out, h)
	out = append(out, "mm\" viewBox=\"0 0 "...)
	out = appendFixed3(out, uw)
	out = append(out, ' ')
	out = appendFixed3(out, uh)
	out = append(out, "\" shape-rendering=\"geometricPrecision\" text-rendering=\"geometricPrecision\">\n<metadata><aperture sheet=\""...)
	out = appendXMLEscaped(out, doc.SheetID)
	out = append(out, "\" rev=\""...)
	out = appendXMLEscaped(out, doc.TitleBlock.RevisionID)
	out = append(out, "\" prov=\""...)
	out = appendXMLEscaped(out, doc.TitleBlock.ProvenanceHash)
	out = append(out, "\"/></metadata>\n<rect x=\"0\" y=\"0\" width=\""...)
	out = appendFixed3(out, uw)
	out = append(out, "\" height=\""...)
	out = appendFixed3(out, uh)
	out = append(out, "\" fill=\"#FFFFFF\"/>\n"...)

	// Single-pass presence flags per canonical layer avoid scanning empty entity slices 19x.
	const (
		hasLine uint8 = 1 << iota
		hasPoly
		hasCircle
		hasArc
		hasBezier
		hasText
	)
	var layerFlags [24]uint8
	for i := range doc.Lines {
		if idx := canonicalLayerIndex(doc.Lines[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasLine
		}
	}
	for i := range doc.Polylines {
		if idx := canonicalLayerIndex(doc.Polylines[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasPoly
		}
	}
	for i := range doc.Circles {
		if idx := canonicalLayerIndex(doc.Circles[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasCircle
		}
	}
	for i := range doc.Arcs {
		if idx := canonicalLayerIndex(doc.Arcs[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasArc
		}
	}
	for i := range doc.Beziers {
		if idx := canonicalLayerIndex(doc.Beziers[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasBezier
		}
	}
	for i := range doc.Texts {
		if idx := canonicalLayerIndex(doc.Texts[i].Layer); idx >= 0 {
			layerFlags[idx] |= hasText
		}
	}

	// Flip Y axis so drafting bottom-left origin maps to SVG top-left origin.
	for i := range cachedSVGGroups {
		grp := &cachedSVGGroups[i]
		out = append(out, "<g id=\""...)
		out = append(out, grp.id...)
		out = append(out, "\">\n"...)
		for li := range grp.layers {
			entry := &grp.layers[li]
			var flags uint8
			if entry.layerIdx >= 0 {
				flags = layerFlags[entry.layerIdx]
			}
			out = appendSVGLayer(out, doc, entry, h, flags)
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
			out = appendFixed3(out, hr.BoundsMM.MinX*svgUnitsPerMM)
			out = append(out, "\" y=\""...)
			out = appendFixed3(out, (h-hr.BoundsMM.MaxY)*svgUnitsPerMM)
			out = append(out, "\" width=\""...)
			out = appendFixed3(out, rw*svgUnitsPerMM)
			out = append(out, "\" height=\""...)
			out = appendFixed3(out, rh*svgUnitsPerMM)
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

func appendSVGLayer(out []byte, doc *SheetDocument, entry *svgLayerEntry, h float64, flags uint8) []byte {
	const s = svgUnitsPerMM
	if flags == 0 {
		return append(out, entry.emptyGroup...)
	}
	st := entry.style
	out = append(out, entry.openTag...)

	layerID := st.ID
	if flags&(1<<0) != 0 {
		for i := range doc.Lines {
			ln := &doc.Lines[i]
			if ln.Layer != layerID || !isFinite2(ln.A.X, ln.A.Y) || !isFinite2(ln.B.X, ln.B.Y) {
				continue
			}
			out = append(out, "    <line x1=\""...)
			out = appendFixed3(out, ln.A.X*s)
			out = append(out, "\" y1=\""...)
			out = appendFixed3(out, (h-ln.A.Y)*s)
			out = append(out, "\" x2=\""...)
			out = appendFixed3(out, ln.B.X*s)
			out = append(out, "\" y2=\""...)
			out = appendFixed3(out, (h-ln.B.Y)*s)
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
				out = appendFixed3(out, p.X*s)
				out = append(out, ' ')
				out = appendFixed3(out, (h-p.Y)*s)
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
			out = appendFixed3(out, c.Center.X*s)
			out = append(out, "\" cy=\""...)
			out = appendFixed3(out, (h-c.Center.Y)*s)
			out = append(out, "\" r=\""...)
			out = appendFixed3(out, c.Radius*s)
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
			sinS, cosS := math.Sincos(a.StartRad)
			sinE, cosE := math.Sincos(a.EndRad)
			x1 := (a.Center.X + a.Radius*cosS) * s
			y1 := (h - (a.Center.Y + a.Radius*sinS)) * s
			x2 := (a.Center.X + a.Radius*cosE) * s
			y2 := (h - (a.Center.Y + a.Radius*sinE)) * s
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
			out = appendFixed3(out, x1)
			out = append(out, ' ')
			out = appendFixed3(out, y1)
			out = append(out, " A"...)
			out = appendFixed3(out, rU)
			out = append(out, ' ')
			out = appendFixed3(out, rU)
			out = append(out, " 0 "...)
			out = append(out, largeArc)
			out = append(out, " 0 "...)
			out = appendFixed3(out, x2)
			out = append(out, ' ')
			out = appendFixed3(out, y2)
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
			out = appendFixed3(out, bz.P0.X*s)
			out = append(out, ' ')
			out = appendFixed3(out, (h-bz.P0.Y)*s)
			out = append(out, " C"...)
			out = appendFixed3(out, bz.P1.X*s)
			out = append(out, ' ')
			out = appendFixed3(out, (h-bz.P1.Y)*s)
			out = append(out, ' ')
			out = appendFixed3(out, bz.P2.X*s)
			out = append(out, ' ')
			out = appendFixed3(out, (h-bz.P2.Y)*s)
			out = append(out, ' ')
			out = appendFixed3(out, bz.P3.X*s)
			out = append(out, ' ')
			out = appendFixed3(out, (h-bz.P3.Y)*s)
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
			out = appendFixed3(out, tx)
			out = append(out, "\" y=\""...)
			out = appendFixed3(out, ty)
			out = append(out, '"')
			if math.Abs(rotDeg) > 1e-6 {
				out = append(out, " transform=\"rotate("...)
				out = appendFixed2(out, -rotDeg)
				out = append(out, ' ')
				out = appendFixed3(out, tx)
				out = append(out, ' ')
				out = appendFixed3(out, ty)
				out = append(out, ")\""...)
			}
			out = append(out, svgTextFontAttrs...)
			out = append(out, weight...)
			out = append(out, "\" font-size=\""...)
			out = appendFixed2(out, t.HeightMM*s)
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
