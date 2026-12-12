package vector

import (
	"fmt"
	"math"
	"strconv"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

func appendSanitizedDXFText(dst []byte, s string) []byte {
	last := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c == 0 {
			dst = append(dst, s[last:i]...)
			dst = append(dst, ' ')
			last = i + 1
		}
	}
	return append(dst, s[last:]...)
}

func estimateDXFBytes(doc *SheetDocument) int {
	est := 4096 +
		len(doc.Lines)*96 +
		len(doc.Circles)*80 +
		len(doc.Arcs)*104 +
		len(doc.Beziers)*240 +
		len(doc.Texts)*128
	for i := range doc.Polylines {
		est += 64 + len(doc.Polylines[i].Points)*36
	}
	return est
}

// ExportDXF renders a SheetDocument to deterministic AutoCAD R2018 (AC1032)
// ASCII DXF with the full canonical aerospace layer taxonomy.
func ExportDXF(doc *SheetDocument) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("vector: nil SheetDocument")
	}

	out := make([]byte, 0, estimateDXFBytes(doc))

	// HEADER section (AC1032 = AutoCAD 2018, $INSUNITS = 4 = mm).
	out = append(out, "0\nSECTION\n2\nHEADER\n9\n$ACADVER\n1\nAC1032\n9\n$INSUNITS\n70\n4\n9\n$MEASUREMENT\n70\n1\n9\n$EXTMIN\n10\n0.0\n20\n0.0\n30\n0.0\n9\n$EXTMAX\n10\n"...)
	w, h := doc.Spec.WidthMM, doc.Spec.HeightMM
	if !isFinite(w) {
		w = 0
	}
	if !isFinite(h) {
		h = 0
	}
	out = strconv.AppendFloat(out, w, 'f', 6, 64)
	out = append(out, "\n20\n"...)
	out = strconv.AppendFloat(out, h, 'f', 6, 64)
	out = append(out, "\n30\n0.0\n0\nENDSEC\n"...)

	// TABLES section: LTYPE and LAYER.
	out = append(out, "0\nSECTION\n2\nTABLES\n0\nTABLE\n2\nLTYPE\n70\n4\n"...)
	out = appendDXFLType(out, "CONTINUOUS", "Solid line", nil)
	out = appendDXFLType(out, "DASHED", "Hidden dashed", []float64{3.0, -1.5})
	out = appendDXFLType(out, "CENTER", "Centerline", []float64{10.0, -1.5, 2.0, -1.5})
	out = appendDXFLType(out, "PHANTOM", "Section cutting plane", []float64{12.0, -2.0, 2.0, -2.0, 2.0, -2.0})
	out = append(out, "0\nENDTAB\n"...)

	// LAYER table.
	layers := standards.CanonicalLayers()
	out = append(out, "0\nTABLE\n2\nLAYER\n70\n"...)
	out = strconv.AppendInt(out, int64(len(layers)), 10)
	out = append(out, '\n')
	for i := range layers {
		l := &layers[i]
		lw := int64(math.Round(l.WidthMM * 100)) // 1/100 mm
		out = append(out, "0\nLAYER\n2\n"...)
		out = append(out, string(l.ID)...)
		out = append(out, "\n70\n0\n62\n"...)
		out = strconv.AppendInt(out, int64(l.DXFACI), 10)
		out = append(out, "\n6\n"...)
		out = append(out, l.DXFLineType...)
		out = append(out, "\n370\n"...)
		out = strconv.AppendInt(out, lw, 10)
		out = append(out, '\n')
	}
	out = append(out, "0\nENDTAB\n0\nENDSEC\n"...)

	// ENTITIES section.
	out = append(out, "0\nSECTION\n2\nENTITIES\n"...)

	for i := range doc.Lines {
		ln := &doc.Lines[i]
		if !isFinite2(ln.A.X, ln.A.Y) || !isFinite2(ln.B.X, ln.B.Y) {
			continue
		}
		out = append(out, "0\nLINE\n8\n"...)
		out = append(out, string(ln.Layer)...)
		out = append(out, "\n10\n"...)
		out = strconv.AppendFloat(out, ln.A.X, 'f', 6, 64)
		out = append(out, "\n20\n"...)
		out = strconv.AppendFloat(out, ln.A.Y, 'f', 6, 64)
		out = append(out, "\n30\n0.0\n11\n"...)
		out = strconv.AppendFloat(out, ln.B.X, 'f', 6, 64)
		out = append(out, "\n21\n"...)
		out = strconv.AppendFloat(out, ln.B.Y, 'f', 6, 64)
		out = append(out, "\n31\n0.0\n"...)
	}

	for i := range doc.Polylines {
		pl := &doc.Polylines[i]
		if len(pl.Points) < 2 {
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
		out = append(out, "0\nLWPOLYLINE\n8\n"...)
		out = append(out, string(pl.Layer)...)
		out = append(out, "\n90\n"...)
		out = strconv.AppendInt(out, int64(len(pl.Points)), 10)
		if pl.Closed {
			out = append(out, "\n70\n1\n"...)
		} else {
			out = append(out, "\n70\n0\n"...)
		}
		for _, p := range pl.Points {
			out = append(out, "10\n"...)
			out = strconv.AppendFloat(out, p.X, 'f', 6, 64)
			out = append(out, "\n20\n"...)
			out = strconv.AppendFloat(out, p.Y, 'f', 6, 64)
			out = append(out, '\n')
		}
	}

	for i := range doc.Circles {
		c := &doc.Circles[i]
		if !isFinite2(c.Center.X, c.Center.Y) || !(c.Radius > 0) || !isFinite(c.Radius) {
			continue
		}
		out = append(out, "0\nCIRCLE\n8\n"...)
		out = append(out, string(c.Layer)...)
		out = append(out, "\n10\n"...)
		out = strconv.AppendFloat(out, c.Center.X, 'f', 6, 64)
		out = append(out, "\n20\n"...)
		out = strconv.AppendFloat(out, c.Center.Y, 'f', 6, 64)
		out = append(out, "\n30\n0.0\n40\n"...)
		out = strconv.AppendFloat(out, c.Radius, 'f', 6, 64)
		out = append(out, '\n')
	}

	const radToDeg = 180.0 / math.Pi
	for i := range doc.Arcs {
		a := &doc.Arcs[i]
		if !isFinite2(a.Center.X, a.Center.Y) || !(a.Radius > 0) || !isFinite(a.Radius) ||
			!isFinite(a.StartRad) || !isFinite(a.EndRad) {
			continue
		}
		out = append(out, "0\nARC\n8\n"...)
		out = append(out, string(a.Layer)...)
		out = append(out, "\n10\n"...)
		out = strconv.AppendFloat(out, a.Center.X, 'f', 6, 64)
		out = append(out, "\n20\n"...)
		out = strconv.AppendFloat(out, a.Center.Y, 'f', 6, 64)
		out = append(out, "\n30\n0.0\n40\n"...)
		out = strconv.AppendFloat(out, a.Radius, 'f', 6, 64)
		out = append(out, "\n50\n"...)
		out = strconv.AppendFloat(out, a.StartRad*radToDeg, 'f', 6, 64)
		out = append(out, "\n51\n"...)
		out = strconv.AppendFloat(out, a.EndRad*radToDeg, 'f', 6, 64)
		out = append(out, '\n')
	}

	const splineKnots = "40\n0.000000\n40\n0.000000\n40\n0.000000\n40\n0.000000\n40\n1.000000\n40\n1.000000\n40\n1.000000\n40\n1.000000\n"
	for i := range doc.Beziers {
		bz := &doc.Beziers[i]
		if !isFinite2(bz.P0.X, bz.P0.Y) || !isFinite2(bz.P1.X, bz.P1.Y) ||
			!isFinite2(bz.P2.X, bz.P2.Y) || !isFinite2(bz.P3.X, bz.P3.Y) {
			continue
		}
		// Exact degree-3 clamped B-spline (SPLINE entity).
		out = append(out, "0\nSPLINE\n8\n"...)
		out = append(out, string(bz.Layer)...)
		out = append(out, "\n70\n8\n71\n3\n72\n8\n73\n4\n74\n0\n"...)
		out = append(out, splineKnots...)
		pts := [4][2]float64{{bz.P0.X, bz.P0.Y}, {bz.P1.X, bz.P1.Y}, {bz.P2.X, bz.P2.Y}, {bz.P3.X, bz.P3.Y}}
		for _, p := range pts {
			out = append(out, "10\n"...)
			out = strconv.AppendFloat(out, p[0], 'f', 6, 64)
			out = append(out, "\n20\n"...)
			out = strconv.AppendFloat(out, p[1], 'f', 6, 64)
			out = append(out, "\n30\n0.0\n"...)
		}
	}

	for i := range doc.Texts {
		t := &doc.Texts[i]
		if !isFinite2(t.Pos.X, t.Pos.Y) || !(t.HeightMM > 0) || !isFinite(t.HeightMM) || !isFinite(t.AngleRad) {
			continue
		}
		out = append(out, "0\nTEXT\n8\n"...)
		out = append(out, string(t.Layer)...)
		out = append(out, "\n10\n"...)
		out = strconv.AppendFloat(out, t.Pos.X, 'f', 6, 64)
		out = append(out, "\n20\n"...)
		out = strconv.AppendFloat(out, t.Pos.Y, 'f', 6, 64)
		out = append(out, "\n30\n0.0\n40\n"...)
		out = strconv.AppendFloat(out, t.HeightMM, 'f', 6, 64)
		out = append(out, "\n50\n"...)
		out = strconv.AppendFloat(out, t.AngleRad*radToDeg, 'f', 6, 64)
		out = append(out, "\n1\n"...)
		out = appendSanitizedDXFText(out, t.Content)
		out = append(out, '\n')
	}

	out = append(out, "0\nENDSEC\n0\nEOF\n"...)
	return out, nil
}

func appendDXFLType(dst []byte, name, desc string, pattern []float64) []byte {
	total := 0.0
	for _, v := range pattern {
		total += math.Abs(v)
	}
	dst = append(dst, "0\nLTYPE\n2\n"...)
	dst = append(dst, name...)
	dst = append(dst, "\n70\n0\n3\n"...)
	dst = append(dst, desc...)
	dst = append(dst, "\n72\n65\n73\n"...)
	dst = strconv.AppendInt(dst, int64(len(pattern)), 10)
	dst = append(dst, "\n40\n"...)
	dst = strconv.AppendFloat(dst, total, 'f', 4, 64)
	dst = append(dst, '\n')
	for _, v := range pattern {
		dst = append(dst, "49\n"...)
		dst = strconv.AppendFloat(dst, v, 'f', 4, 64)
		dst = append(dst, '\n')
	}
	return dst
}
