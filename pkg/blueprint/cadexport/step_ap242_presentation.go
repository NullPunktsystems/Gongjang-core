package cadexport

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func clampUnitFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func partMaterialLabel(part AssemblyPart) string {
	if m := strings.TrimSpace(part.Material); m != "" {
		return m
	}
	return strings.TrimSpace(part.MaterialSpec)
}

// emitPartColorStyle writes the ISO 10303-242 surface presentation chain for a
// geometric representation item and returns the resulting STYLED_ITEM entity ID.
func (w *stepWriter) emitPartColorStyle(itemID int, rgb [3]float64) int {
	r := clampUnitFloat(rgb[0])
	g := clampUnitFloat(rgb[1])
	b := clampUnitFloat(rgb[2])

	colID := w.alloc()
	w.appendRef(colID)
	w.buf = append(w.buf, "=COLOUR_RGB('',"...)
	w.appendFloat(r, 6)
	w.buf = append(w.buf, ',')
	w.appendFloat(g, 6)
	w.buf = append(w.buf, ',')
	w.appendFloat(b, 6)
	w.buf = append(w.buf, ");\n"...)

	fillColID := w.alloc()
	w.appendRef(fillColID)
	w.buf = append(w.buf, "=FILL_AREA_STYLE_COLOUR('',"...)
	w.appendRef(colID)
	w.buf = append(w.buf, ");\n"...)

	fillStyleID := w.alloc()
	w.appendRef(fillStyleID)
	w.buf = append(w.buf, "=FILL_AREA_STYLE('',("...)
	w.appendRef(fillColID)
	w.buf = append(w.buf, "));\n"...)

	surfFillID := w.alloc()
	w.appendRef(surfFillID)
	w.buf = append(w.buf, "=SURFACE_STYLE_FILL_AREA("...)
	w.appendRef(fillStyleID)
	w.buf = append(w.buf, ");\n"...)

	surfSideID := w.alloc()
	w.appendRef(surfSideID)
	w.buf = append(w.buf, "=SURFACE_SIDE_STYLE('',("...)
	w.appendRef(surfFillID)
	w.buf = append(w.buf, "));\n"...)

	surfUsageID := w.alloc()
	w.appendRef(surfUsageID)
	w.buf = append(w.buf, "=SURFACE_STYLE_USAGE(.BOTH.,"...)
	w.appendRef(surfSideID)
	w.buf = append(w.buf, ");\n"...)

	psaID := w.alloc()
	w.appendRef(psaID)
	w.buf = append(w.buf, "=PRESENTATION_STYLE_ASSIGNMENT(("...)
	w.appendRef(surfUsageID)
	w.buf = append(w.buf, "));\n"...)

	styledID := w.alloc()
	w.appendRef(styledID)
	w.buf = append(w.buf, "=STYLED_ITEM('',("...)
	w.appendRef(psaID)
	w.buf = append(w.buf, "),#"...)
	w.buf = strconv.AppendInt(w.buf, int64(itemID), 10)
	w.buf = append(w.buf, ");\n"...)
	return styledID
}

// emitPresentationRepresentation binds all STYLED_ITEM entities into the AP242
// geometric presentation representation so downstream CAD kernels resolve colors.
func (w *stepWriter) emitPresentationRepresentation(styledItems []int, geomCtx int) {
	if len(styledItems) == 0 {
		return
	}
	presID := w.alloc()
	w.appendRef(presID)
	w.buf = append(w.buf, "=MECHANICAL_DESIGN_GEOMETRIC_PRESENTATION_REPRESENTATION('',("...)
	for i, id := range styledItems {
		if i > 0 {
			w.buf = append(w.buf, ',')
		}
		w.appendRef(id)
	}
	w.buf = append(w.buf, "),#"...)
	w.buf = strconv.AppendInt(w.buf, int64(geomCtx), 10)
	w.buf = append(w.buf, ");\n"...)
}

// emitPartMaterial attaches per-part AP242 material metadata to a part's PRODUCT_DEFINITION.
func (w *stepWriter) emitPartMaterial(subDefID int, material string) {
	safeMat := stepString(material)
	if safeMat == "" {
		return
	}
	partShapeID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION_SHAPE('','',#%d);\n", partShapeID, subDefID)
	matDesID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=MATERIAL_DESIGNATION('%s',(#%d));\n", matDesID, safeMat, partShapeID)
	propID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PROPERTY_DEFINITION('material','%s',#%d);\n", propID, safeMat, subDefID)
}

func stepKnotMultiplicities(rawKnots []float64, nCtrl, deg int) ([]int, []float64) {
	wantLen := nCtrl + deg + 1
	knots := rawKnots
	valid := len(knots) == wantLen
	if valid {
		for i, kv := range knots {
			if math.IsNaN(kv) || math.IsInf(kv, 0) {
				valid = false
				break
			}
			if i > 0 && kv < knots[i-1]-1e-12 {
				valid = false
				break
			}
		}
	}
	if !valid {
		knots = clampedUniformKnots(nCtrl-1, deg)
	}
	mults := make([]int, 0, len(knots))
	vals := make([]float64, 0, len(knots))
	for _, kv := range knots {
		if len(vals) > 0 && math.Abs(kv-vals[len(vals)-1]) <= 1e-12 {
			mults[len(mults)-1]++
		} else {
			vals = append(vals, kv)
			mults = append(mults, 1)
		}
	}
	return mults, vals
}

func appendIntList(buf []byte, vals []int) []byte {
	buf = append(buf, '(')
	for i, v := range vals {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendInt(buf, int64(v), 10)
	}
	return append(buf, ')')
}

func (w *stepWriter) appendFloatList(vals []float64, prec int) {
	w.buf = append(w.buf, '(')
	for i, v := range vals {
		if i > 0 {
			w.buf = append(w.buf, ',')
		}
		w.appendFloat(v, prec)
	}
	w.buf = append(w.buf, ')')
}

func (w *stepWriter) emitBSplineCurveEdge(vStart, vEnd int, ctrlIDs []int, deg int, mults []int, vals []float64) int {
	cID := w.alloc()
	w.appendRef(cID)
	w.buf = append(w.buf, "=B_SPLINE_CURVE_WITH_KNOTS('',"...)
	w.buf = strconv.AppendInt(w.buf, int64(deg), 10)
	w.buf = append(w.buf, ",("...)
	for i, pid := range ctrlIDs {
		if i > 0 {
			w.buf = append(w.buf, ',')
		}
		w.appendRef(pid)
	}
	w.buf = append(w.buf, "),.UNSPECIFIED.,.F.,.F.,"...)
	w.buf = appendIntList(w.buf, mults)
	w.buf = append(w.buf, ',')
	w.appendFloatList(vals, 10)
	w.buf = append(w.buf, ",.UNSPECIFIED.);\n"...)

	eID := w.alloc()
	w.appendRef(eID)
	w.buf = append(w.buf, "=EDGE_CURVE('',"...)
	w.appendRef(vStart)
	w.buf = append(w.buf, ',')
	w.appendRef(vEnd)
	w.buf = append(w.buf, ',')
	w.appendRef(cID)
	w.buf = append(w.buf, ",.T.);\n"...)
	return eID
}

// emitGeneralNURBSSurfaceModel emits all valid general NURBSSurface patches on
// part as bounded B_SPLINE_SURFACE_WITH_KNOTS faces inside an OPEN_SHELL ->
// SHELL_BASED_SURFACE_MODEL.
func (w *stepWriter) emitGeneralNURBSSurfaceModel(part AssemblyPart) int {
	safeID := stepString(part.ID)
	faceIDs := make([]int, 0, len(part.NURBSSurfaces))

	for si, ns := range part.NURBSSurfaces {
		nu := len(ns.ControlPoints)
		if nu < 2 {
			continue
		}
		nv := len(ns.ControlPoints[0])
		if nv < 2 {
			continue
		}
		degU := ns.DegreeU
		if degU < 1 {
			degU = 1
		}
		if degU >= nu {
			degU = nu - 1
		}
		degV := ns.DegreeV
		if degV < 1 {
			degV = 1
		}
		if degV >= nv {
			degV = nv - 1
		}

		valid := true
		for u := 0; u < nu && valid; u++ {
			if len(ns.ControlPoints[u]) != nv {
				valid = false
				break
			}
			for v := 0; v < nv; v++ {
				if !ns.ControlPoints[u][v].IsFinite() {
					valid = false
					break
				}
			}
		}
		if !valid {
			continue
		}

		ctrlIDs := make([][]int, nu)
		for u := 0; u < nu; u++ {
			ctrlIDs[u] = make([]int, nv)
			for v := 0; v < nv; v++ {
				ctrlIDs[u][v] = w.emitPoint("", ns.ControlPoints[u][v])
			}
		}

		uMults, uVals := stepKnotMultiplicities(ns.KnotsU, nu, degU)
		vMults, vVals := stepKnotMultiplicities(ns.KnotsV, nv, degV)

		surfLabel := safeID + "_SURF"
		if len(part.NURBSSurfaces) > 1 {
			surfLabel = fmt.Sprintf("%s_SURF_%d", safeID, si+1)
		}
		surfID := w.alloc()
		w.appendRef(surfID)
		w.buf = append(w.buf, "=B_SPLINE_SURFACE_WITH_KNOTS('"...)
		w.buf = append(w.buf, surfLabel...)
		w.buf = append(w.buf, "',"...)
		w.buf = strconv.AppendInt(w.buf, int64(degU), 10)
		w.buf = append(w.buf, ',')
		w.buf = strconv.AppendInt(w.buf, int64(degV), 10)
		w.buf = append(w.buf, ",("...)
		for u := 0; u < nu; u++ {
			if u > 0 {
				w.buf = append(w.buf, ',')
			}
			w.buf = append(w.buf, '(')
			for v := 0; v < nv; v++ {
				if v > 0 {
					w.buf = append(w.buf, ',')
				}
				w.appendRef(ctrlIDs[u][v])
			}
			w.buf = append(w.buf, ')')
		}
		w.buf = append(w.buf, "),.UNSPECIFIED.,.F.,.F.,.F.,"...)
		w.buf = appendIntList(w.buf, uMults)
		w.buf = append(w.buf, ',')
		w.buf = appendIntList(w.buf, vMults)
		w.buf = append(w.buf, ',')
		w.appendFloatList(uVals, 10)
		w.buf = append(w.buf, ',')
		w.appendFloatList(vVals, 10)
		w.buf = append(w.buf, ",.UNSPECIFIED.);\n"...)

		v0, v1, v2, v3 := w.alloc(), w.alloc(), w.alloc(), w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v0, ctrlIDs[0][0])
		w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v1, ctrlIDs[0][nv-1])
		w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v2, ctrlIDs[nu-1][nv-1])
		w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v3, ctrlIDs[nu-1][0])

		// 4 boundary curves in forward parametric direction (preserving non-symmetric knot vectors);
		// oe2 and oe3 traverse e2 (v1->v2) and e3 (v0->v1) in reverse (.F.) to form CCW loop
		// (0,0)->(nu-1,0)->(nu-1,nv-1)->(0,nv-1)->(0,0).
		edgeU0 := make([]int, nu)
		edgeU1 := make([]int, nu)
		for u := 0; u < nu; u++ {
			edgeU0[u] = ctrlIDs[u][0]
			edgeU1[u] = ctrlIDs[u][nv-1]
		}
		edgeV0 := make([]int, nv)
		edgeV1 := make([]int, nv)
		for v := 0; v < nv; v++ {
			edgeV0[v] = ctrlIDs[nu-1][v]
			edgeV1[v] = ctrlIDs[0][v]
		}

		e0 := w.emitBSplineCurveEdge(v0, v3, edgeU0, degU, uMults, uVals)
		e1 := w.emitBSplineCurveEdge(v3, v2, edgeV0, degV, vMults, vVals)
		e2 := w.emitBSplineCurveEdge(v1, v2, edgeU1, degU, uMults, uVals)
		e3 := w.emitBSplineCurveEdge(v0, v1, edgeV1, degV, vMults, vVals)

		oe0, oe1, oe2, oe3 := w.alloc(), w.alloc(), w.alloc(), w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe0, e0)
		w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe1, e1)
		w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.F.);\n", oe2, e2)
		w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.F.);\n", oe3, e3)

		loopID := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=EDGE_LOOP('',(#%d,#%d,#%d,#%d));\n", loopID, oe0, oe1, oe2, oe3)
		boundID := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=FACE_OUTER_BOUND('',#%d,.T.);\n", boundID, loopID)
		faceID := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=ADVANCED_FACE('%s_FACE_%d',(#%d),#%d,.T.);\n", faceID, safeID, si+1, boundID, surfID)
		faceIDs = append(faceIDs, faceID)
	}

	if len(faceIDs) == 0 {
		return 0
	}

	shellID := w.alloc()
	w.appendRef(shellID)
	w.buf = append(w.buf, "=OPEN_SHELL('"...)
	w.buf = append(w.buf, safeID...)
	w.buf = append(w.buf, "_SHELL',("...)
	for i, fid := range faceIDs {
		if i > 0 {
			w.buf = append(w.buf, ',')
		}
		w.appendRef(fid)
	}
	w.buf = append(w.buf, "));\n"...)

	surfModelID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=SHELL_BASED_SURFACE_MODEL('%s_SURF_MODEL',(#%d));\n", surfModelID, safeID, shellID)
	return surfModelID
}
