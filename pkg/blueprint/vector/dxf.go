package vector

import (
	"bytes"
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

func sanitizeDXFText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c == 0 {
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// ExportDXF renders a SheetDocument to deterministic AutoCAD R2018 (AC1032)
// ASCII DXF with the full canonical aerospace layer taxonomy.
func ExportDXF(doc *SheetDocument) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("vector: nil SheetDocument")
	}
	var b bytes.Buffer

	// HEADER section (AC1032 = AutoCAD 2018, $INSUNITS = 4 = mm).
	b.WriteString("0\nSECTION\n2\nHEADER\n")
	b.WriteString("9\n$ACADVER\n1\nAC1032\n")
	b.WriteString("9\n$INSUNITS\n70\n4\n")
	b.WriteString("9\n$MEASUREMENT\n70\n1\n")
	fmt.Fprintf(&b, "9\n$EXTMIN\n10\n0.0\n20\n0.0\n30\n0.0\n")
	fmt.Fprintf(&b, "9\n$EXTMAX\n10\n%.6f\n20\n%.6f\n30\n0.0\n", doc.Spec.WidthMM, doc.Spec.HeightMM)
	b.WriteString("0\nENDSEC\n")

	// TABLES section: LTYPE and LAYER.
	b.WriteString("0\nSECTION\n2\nTABLES\n")

	// LTYPE table.
	b.WriteString("0\nTABLE\n2\nLTYPE\n70\n4\n")
	writeDXFLType(&b, "CONTINUOUS", "Solid line", nil)
	writeDXFLType(&b, "DASHED", "Hidden dashed", []float64{3.0, -1.5})
	writeDXFLType(&b, "CENTER", "Centerline", []float64{10.0, -1.5, 2.0, -1.5})
	writeDXFLType(&b, "PHANTOM", "Section cutting plane", []float64{12.0, -2.0, 2.0, -2.0, 2.0, -2.0})
	b.WriteString("0\nENDTAB\n")

	// LAYER table.
	layers := standards.CanonicalLayers()
	fmt.Fprintf(&b, "0\nTABLE\n2\nLAYER\n70\n%d\n", len(layers))
	for _, l := range layers {
		lw := int(math.Round(l.WidthMM * 100)) // 1/100 mm
		fmt.Fprintf(&b, "0\nLAYER\n2\n%s\n70\n0\n62\n%d\n6\n%s\n370\n%d\n",
			string(l.ID), l.DXFACI, l.DXFLineType, lw)
	}
	b.WriteString("0\nENDTAB\n")
	b.WriteString("0\nENDSEC\n")

	// ENTITIES section.
	b.WriteString("0\nSECTION\n2\nENTITIES\n")

	for _, ln := range doc.Lines {
		fmt.Fprintf(&b, "0\nLINE\n8\n%s\n10\n%.6f\n20\n%.6f\n30\n0.0\n11\n%.6f\n21\n%.6f\n31\n0.0\n",
			string(ln.Layer), ln.A.X, ln.A.Y, ln.B.X, ln.B.Y)
	}

	for _, pl := range doc.Polylines {
		if len(pl.Points) < 2 {
			continue
		}
		flag := 0
		if pl.Closed {
			flag = 1
		}
		fmt.Fprintf(&b, "0\nLWPOLYLINE\n8\n%s\n90\n%d\n70\n%d\n", string(pl.Layer), len(pl.Points), flag)
		for _, p := range pl.Points {
			fmt.Fprintf(&b, "10\n%.6f\n20\n%.6f\n", p.X, p.Y)
		}
	}

	for _, c := range doc.Circles {
		if !(c.Radius > 0) || math.IsInf(c.Radius, 0) {
			continue
		}
		fmt.Fprintf(&b, "0\nCIRCLE\n8\n%s\n10\n%.6f\n20\n%.6f\n30\n0.0\n40\n%.6f\n",
			string(c.Layer), c.Center.X, c.Center.Y, c.Radius)
	}

	for _, a := range doc.Arcs {
		if !(a.Radius > 0) || math.IsInf(a.Radius, 0) ||
			math.IsNaN(a.StartRad) || math.IsInf(a.StartRad, 0) ||
			math.IsNaN(a.EndRad) || math.IsInf(a.EndRad, 0) {
			continue
		}
		fmt.Fprintf(&b, "0\nARC\n8\n%s\n10\n%.6f\n20\n%.6f\n30\n0.0\n40\n%.6f\n50\n%.6f\n51\n%.6f\n",
			string(a.Layer), a.Center.X, a.Center.Y, a.Radius, a.StartRad*180/math.Pi, a.EndRad*180/math.Pi)
	}

	for _, bz := range doc.Beziers {
		// Exact degree-3 clamped B-spline (SPLINE entity).
		fmt.Fprintf(&b, "0\nSPLINE\n8\n%s\n70\n8\n71\n3\n72\n8\n73\n4\n74\n0\n", string(bz.Layer))
		for _, k := range []float64{0, 0, 0, 0, 1, 1, 1, 1} {
			fmt.Fprintf(&b, "40\n%.6f\n", k)
		}
		for _, p := range []struct{ x, y float64 }{{bz.P0.X, bz.P0.Y}, {bz.P1.X, bz.P1.Y}, {bz.P2.X, bz.P2.Y}, {bz.P3.X, bz.P3.Y}} {
			fmt.Fprintf(&b, "10\n%.6f\n20\n%.6f\n30\n0.0\n", p.x, p.y)
		}
	}

	for _, t := range doc.Texts {
		rotDeg := t.AngleRad * 180.0 / math.Pi
		fmt.Fprintf(&b, "0\nTEXT\n8\n%s\n10\n%.6f\n20\n%.6f\n30\n0.0\n40\n%.6f\n50\n%.6f\n1\n%s\n",
			string(t.Layer), t.Pos.X, t.Pos.Y, t.HeightMM, rotDeg, sanitizeDXFText(t.Content))
	}

	b.WriteString("0\nENDSEC\n0\nEOF\n")
	return b.Bytes(), nil
}

func writeDXFLType(b *bytes.Buffer, name, desc string, pattern []float64) {
	total := 0.0
	for _, v := range pattern {
		total += math.Abs(v)
	}
	fmt.Fprintf(b, "0\nLTYPE\n2\n%s\n70\n0\n3\n%s\n72\n65\n73\n%d\n40\n%.4f\n",
		name, desc, len(pattern), total)
	for _, v := range pattern {
		fmt.Fprintf(b, "49\n%.4f\n", v)
	}
}
