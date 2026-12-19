package cadexport

import (
	"github.com/klauspost/compress/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func igesSanitize(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c <= 0x7E {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func igesHollerith(s string) string {
	clean := igesSanitize(s)
	return fmt.Sprintf("%dH%s", len(clean), clean)
}

func igesLabel8(s string) string {
	clean := igesSanitize(s)
	if len(clean) > 8 {
		clean = clean[:8]
	}
	return clean
}

func writeIGESWrapped(b *bytes.Buffer, section byte, width int, content string, dePtr int, seq *int) int {
	lines := 0
	for len(content) > 0 || lines == 0 {
		chunk := content
		if len(chunk) > width {
			chunk = content[:width]
			content = content[width:]
		} else {
			content = ""
		}
		if section == 'P' {
			fmt.Fprintf(b, "%-*s%8d%c%07d\n", width, chunk, dePtr, section, *seq)
		} else {
			fmt.Fprintf(b, "%-*s%c%07d\n", width, chunk, section, *seq)
		}
		*seq++
		lines++
	}
	return lines
}

func xmlEscapeString(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func igesFloat(v float64) string {
	if math.Abs(v) < 1e-12 {
		v = 0
	}
	s := strconv.FormatFloat(v, 'f', 6, 64)
	s = strings.TrimRight(s, "0")
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	return s
}

func igesBoolInt(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func clampedUniformKnots(k, m int) []float64 {
	n := k + m + 2
	knots := make([]float64, n)
	spans := k - m + 1
	for i := 0; i <= m; i++ {
		knots[i] = 0
		knots[n-1-i] = 1
	}
	for i := 1; i < spans; i++ {
		knots[m+i] = float64(i) / float64(spans)
	}
	return knots
}

func validateIGESKnots(knots []float64, k, m int, axis string) ([]float64, error) {
	expected := k + m + 2
	if len(knots) == 0 {
		return clampedUniformKnots(k, m), nil
	}
	if len(knots) != expected {
		return nil, fmt.Errorf("cadexport: IGES 128 %s knot count=%d, want %d (K=%d, M=%d)", axis, len(knots), expected, k, m)
	}
	for i, kv := range knots {
		if math.IsNaN(kv) || math.IsInf(kv, 0) {
			return nil, fmt.Errorf("cadexport: IGES 128 non-finite %s knot[%d]", axis, i)
		}
		if i > 0 && kv < knots[i-1]-1e-12 {
			return nil, fmt.Errorf("cadexport: IGES 128 decreasing %s knot at [%d]: %v < %v", axis, i, kv, knots[i-1])
		}
	}
	if knots[k+1] <= knots[m] {
		return nil, fmt.Errorf("cadexport: IGES 128 degenerate %s parameter domain [%v, %v]", axis, knots[m], knots[k+1])
	}
	return knots, nil
}

func wrapIGESParamTokens(tokens []string, width int) []string {
	var lines []string
	var cur strings.Builder
	for idx, tok := range tokens {
		sep := ","
		if idx == len(tokens)-1 {
			sep = ";"
		}
		piece := tok + sep
		if cur.Len() > 0 && cur.Len()+len(piece) > width {
			lines = append(lines, cur.String())
			cur.Reset()
		}
		if len(piece) > width {
			for rem := piece; len(rem) > 0; {
				if len(rem) > width {
					lines = append(lines, rem[:width])
					rem = rem[width:]
				} else {
					cur.WriteString(rem)
					rem = ""
				}
			}
			continue
		}
		cur.WriteString(piece)
	}
	if cur.Len() > 0 {
		lines = append(lines, cur.String())
	}
	return lines
}

func encodeIGESEntity128(s NURBSSurface) ([]string, error) {
	nU := len(s.ControlPoints)
	if nU < 2 {
		return nil, fmt.Errorf("cadexport: IGES 128 requires at least 2 U control points, got %d", nU)
	}
	nV := len(s.ControlPoints[0])
	if nV < 2 {
		return nil, fmt.Errorf("cadexport: IGES 128 requires at least 2 V control points, got %d", nV)
	}
	for i := range nU {
		if len(s.ControlPoints[i]) != nV {
			return nil, fmt.Errorf("cadexport: IGES 128 ragged control net row %d has %d pts, want %d", i, len(s.ControlPoints[i]), nV)
		}
		for j := range nV {
			if !s.ControlPoints[i][j].IsFinite() {
				return nil, fmt.Errorf("cadexport: IGES 128 non-finite control point [%d][%d]", i, j)
			}
		}
	}

	k1, k2 := nU-1, nV-1
	m1 := s.DegreeU
	if m1 < 1 {
		m1 = min(3, k1)
	}
	if m1 > k1 {
		m1 = k1
	}
	m2 := s.DegreeV
	if m2 < 1 {
		m2 = min(3, k2)
	}
	if m2 > k2 {
		m2 = k2
	}

	knotsU, err := validateIGESKnots(s.KnotsU, k1, m1, "U")
	if err != nil {
		return nil, err
	}
	knotsV, err := validateIGESKnots(s.KnotsV, k2, m2, "V")
	if err != nil {
		return nil, err
	}

	// Validate weights (IGES 5.3 stores W(i,j) with i=0..K1 varying fastest).
	polynomial := true
	var weights [][]float64
	if len(s.Weights) > 0 {
		if len(s.Weights) != nU {
			return nil, fmt.Errorf("cadexport: IGES 128 weights U rows=%d, want %d", len(s.Weights), nU)
		}
		firstW := 0.0
		for i := range nU {
			if len(s.Weights[i]) != nV {
				return nil, fmt.Errorf("cadexport: IGES 128 weights row %d cols=%d, want %d", i, len(s.Weights[i]), nV)
			}
			for j := range nV {
				w := s.Weights[i][j]
				if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
					return nil, fmt.Errorf("cadexport: IGES 128 invalid weight [%d][%d]=%v", i, j, w)
				}
				if i == 0 && j == 0 {
					firstW = w
				} else if math.Abs(w-firstW) > 1e-12 {
					polynomial = false
				}
			}
		}
		weights = s.Weights
	}

	nCtrl := nU * nV
	tokens := make([]string, 0, 14+len(knotsU)+len(knotsV)+4*nCtrl)
	tokens = append(tokens,
		"128",
		strconv.Itoa(k1),
		strconv.Itoa(k2),
		strconv.Itoa(m1),
		strconv.Itoa(m2),
		igesBoolInt(s.ClosedU),
		igesBoolInt(s.ClosedV),
		igesBoolInt(polynomial),
		igesBoolInt(s.PeriodicU),
		igesBoolInt(s.PeriodicV),
	)
	for _, kv := range knotsU {
		tokens = append(tokens, igesFloat(kv))
	}
	for _, kv := range knotsV {
		tokens = append(tokens, igesFloat(kv))
	}
	// Weights W(i,j): i (U) varies fastest, j (V) outer loop per IGES 5.3 §4.23.
	for j := range nV {
		for i := range nU {
			w := 1.0
			if weights != nil {
				w = weights[i][j]
			}
			tokens = append(tokens, igesFloat(w))
		}
	}
	// Control points X(i,j), Y(i,j), Z(i,j): i (U) varies fastest, j (V) outer loop.
	for j := range nV {
		for i := range nU {
			pt := s.ControlPoints[i][j]
			tokens = append(tokens, igesFloat(pt.X), igesFloat(pt.Y), igesFloat(pt.Z))
		}
	}
	// Parameter domain bounds U(0), U(1), V(0), V(1).
	tokens = append(tokens,
		igesFloat(knotsU[m1]),
		igesFloat(knotsU[k1+1]),
		igesFloat(knotsV[m2]),
		igesFloat(knotsV[k2+1]),
	)
	return wrapIGESParamTokens(tokens, 64), nil
}

func controlNet2x4Surface(id string, net [2][4]math3d.Vec3) (NURBSSurface, bool) {
	pts := make([][]math3d.Vec3, 2)
	for i := range 2 {
		pts[i] = make([]math3d.Vec3, 4)
		for j := range 4 {
			if !net[i][j].IsFinite() {
				return NURBSSurface{}, false
			}
			pts[i][j] = net[i][j]
		}
	}
	return NURBSSurface{
		Label:         id,
		DegreeU:       1,
		DegreeV:       3,
		ControlPoints: pts,
	}, true
}

// ExportIGES writes an IGES 5.3 ASCII file containing Entity 128 Rational
// B-Spline Surfaces for every NURBS surface in the Assembly.
func ExportIGES(a Assembly) ([]byte, error) {
	var b bytes.Buffer
	startSeq := 1
	writeIGESWrapped(&b, 'S', 72, "Gongjang-core IGES 5.3 NURBS Export", 0, &startSeq)

	globalSeq := 1
	fileName := igesSanitize(a.ID)
	if fileName == "" {
		fileName = "assembly"
	}
	globalData := fmt.Sprintf("1H,,1H;,13HGongjang-core,%s,13HGongjang-core,3H1.0,32,38,6,308,15,,1.0,2,2HMM;",
		igesHollerith(fileName+".igs"))
	writeIGESWrapped(&b, 'G', 72, globalData, 0, &globalSeq)

	type emittedPart struct {
		id         string
		deSeq      int
		paramStart int
		paramLines []string
	}
	var emitted []emittedPart
	nextDE := 1
	nextParam := 1
	emitSurface := func(label string, surf NURBSSurface) error {
		chunks, err := encodeIGESEntity128(surf)
		if err != nil {
			return err
		}
		if label == "" {
			label = "SURF"
		}
		emitted = append(emitted, emittedPart{
			id:         label,
			deSeq:      nextDE,
			paramStart: nextParam,
			paramLines: chunks,
		})
		nextDE += 2
		nextParam += len(chunks)
		return nil
	}

	for _, p := range a.Parts {
		if len(p.NURBSSurfaces) > 0 {
			for si, surf := range p.NURBSSurfaces {
				label := surf.Label
				if label == "" {
					if len(p.NURBSSurfaces) == 1 {
						label = p.ID
					} else {
						label = fmt.Sprintf("%s_%d", p.ID, si+1)
					}
				}
				if err := emitSurface(label, surf); err != nil {
					return nil, err
				}
			}
			continue
		}
		if !p.HasNURBS {
			continue
		}
		surf, ok := controlNet2x4Surface(p.ID, p.ControlNet)
		if !ok {
			continue
		}
		if err := emitSurface(p.ID, surf); err != nil {
			return nil, err
		}
	}

	for _, e := range emitted {
		fmt.Fprintf(&b, "%8d%8d%8d%8d%8d%8d%8d%8d%8sD%07d\n", 128, e.paramStart, 0, 1, 0, 0, 0, 0, "00000001", e.deSeq)
		fmt.Fprintf(&b, "%8d%8d%8d%8d%8d%8d%8d%8s%8dD%07d\n", 128, 0, 0, len(e.paramLines), 0, 0, 0, igesLabel8(e.id), 0, e.deSeq+1)
	}
	paramSeq := 1
	for _, e := range emitted {
		for _, chunk := range e.paramLines {
			fmt.Fprintf(&b, "%-64s%8dP%07d\n", chunk, e.deSeq, paramSeq)
			paramSeq++
		}
	}
	fmt.Fprintf(&b, "S%07dG%07dD%07dP%07d%40sT%07d\n", startSeq-1, globalSeq-1, nextDE-1, paramSeq-1, "", 1)
	return b.Bytes(), nil
}

// ExportSTL writes a binary STL file from a slice of Triangles.
func ExportSTL(headerLabel string, tris []Triangle) ([]byte, error) {
	var b bytes.Buffer
	header := make([]byte, 80)
	if headerLabel == "" {
		headerLabel = "Gongjang-core Binary STL"
	}
	copy(header, headerLabel)
	b.Write(header)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(tris)))
	for _, tr := range tris {
		n := tr.N
		if n.Norm() < 1e-12 {
			n = tr.B.Sub(tr.A).Cross(tr.C.Sub(tr.A)).Normalized()
		}
		for _, v := range []math3d.Vec3{n, tr.A, tr.B, tr.C} {
			_ = binary.Write(&b, binary.LittleEndian, float32(v.X))
			_ = binary.Write(&b, binary.LittleEndian, float32(v.Y))
			_ = binary.Write(&b, binary.LittleEndian, float32(v.Z))
		}
		_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	}
	return b.Bytes(), nil
}

// ExportOBJ writes a Wavefront OBJ ASCII mesh from Triangles.
func ExportOBJ(objectName string, tris []Triangle) ([]byte, error) {
	if objectName == "" {
		objectName = "part"
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# Gongjang-core OBJ Export\no %s\n", objectName)
	for _, tr := range tris {
		fmt.Fprintf(&b, "v %.6f %.6f %.6f\n", tr.A.X, tr.A.Y, tr.A.Z)
		fmt.Fprintf(&b, "v %.6f %.6f %.6f\n", tr.B.X, tr.B.Y, tr.B.Z)
		fmt.Fprintf(&b, "v %.6f %.6f %.6f\n", tr.C.X, tr.C.Y, tr.C.Z)
	}
	for i := range tris {
		v0 := 3*i + 1
		fmt.Fprintf(&b, "f %d %d %d\n", v0, v0+1, v0+2)
	}
	return b.Bytes(), nil
}

// Export3MF writes a deterministic 3MF ZIP archive from Triangles and optional metadata.
func Export3MF(title string, tris []Triangle, metadata map[string]string) ([]byte, error) {
	var modelXML bytes.Buffer
	modelXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	modelXML.WriteString(`<model unit="millimeter" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">` + "\n")
	fmt.Fprintf(&modelXML, `  <metadata name="Title">%s</metadata>`+"\n", xmlEscapeString(title))
	keys := make([]string, 0, len(metadata))
	for k := range metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&modelXML, `  <metadata name="%s">%s</metadata>`+"\n", xmlEscapeString(k), xmlEscapeString(metadata[k]))
	}
	modelXML.WriteString("  <resources><object id=\"1\" type=\"model\"><mesh><vertices>\n")
	for _, tr := range tris {
		fmt.Fprintf(&modelXML, "    <vertex x=\"%.4f\" y=\"%.4f\" z=\"%.4f\"/>\n", tr.A.X, tr.A.Y, tr.A.Z)
		fmt.Fprintf(&modelXML, "    <vertex x=\"%.4f\" y=\"%.4f\" z=\"%.4f\"/>\n", tr.B.X, tr.B.Y, tr.B.Z)
		fmt.Fprintf(&modelXML, "    <vertex x=\"%.4f\" y=\"%.4f\" z=\"%.4f\"/>\n", tr.C.X, tr.C.Y, tr.C.Z)
	}
	modelXML.WriteString("  </vertices><triangles>\n")
	for i := range tris {
		fmt.Fprintf(&modelXML, "    <triangle v1=\"%d\" v2=\"%d\" v3=\"%d\"/>\n", 3*i, 3*i+1, 3*i+2)
	}
	modelXML.WriteString("  </triangles></mesh></object></resources>\n  <build><item objectid=\"1\"/></build>\n</model>\n")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, data []byte) error {
		fh := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		w, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := writeEntry("[Content_Types].xml", []byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="model" ContentType="application/vnd.ms-package.3dmanufacturing-3dmodel+xml"/></Types>`)); err != nil {
		return nil, err
	}
	if err := writeEntry("_rels/.rels", []byte(`<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Target="/3D/3dmodel.model" Id="rel0" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`)); err != nil {
		return nil, err
	}
	if err := writeEntry("3D/3dmodel.model", modelXML.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportDXF writes a deterministic ASCII R12 DXF file containing 2D cutting contours
// as closed POLYLINE entities on layer "CUT_PROFILE".
func ExportDXF(layer string, contours [][]math3d.Vec2) ([]byte, error) {
	if layer == "" {
		layer = "CUT_PROFILE"
	}
	var b bytes.Buffer
	b.WriteString("0\nSECTION\n2\nHEADER\n9\n$INSUNITS\n70\n4\n0\nENDSEC\n")
	b.WriteString("0\nSECTION\n2\nENTITIES\n")
	for _, loop := range contours {
		if len(loop) < 2 {
			continue
		}
		fmt.Fprintf(&b, "0\nPOLYLINE\n8\n%s\n66\n1\n70\n1\n", layer)
		for _, pt := range loop {
			fmt.Fprintf(&b, "0\nVERTEX\n8\n%s\n10\n%.6f\n20\n%.6f\n30\n0.0\n", layer, pt.X, pt.Y)
		}
		b.WriteString("0\nSEQEND\n")
	}
	b.WriteString("0\nENDSEC\n0\nEOF\n")
	return b.Bytes(), nil
}
