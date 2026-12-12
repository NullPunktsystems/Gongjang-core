package cadexport

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"sort"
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

// ExportIGES writes an IGES 5.3 ASCII file containing Entity 128 Rational
// B-Spline Surfaces for every NURBS part in the Assembly.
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
	for _, p := range a.Parts {
		if !p.HasNURBS {
			continue
		}
		p0 := p.ControlNet[0][0]
		p1 := p.ControlNet[1][3]
		raw := fmt.Sprintf("128,1,1,1,1,0,0,1,0,0,0.,0.,1.,1.,0.,0.,1.,1.,1.,1.,1.,1.,%.3f,%.3f,%.3f,%.3f,%.3f,%.3f;",
			p0.X, p0.Y, p0.Z, p1.X, p1.Y, p1.Z)
		var chunks []string
		for rem := raw; len(rem) > 0; {
			if len(rem) > 64 {
				chunks = append(chunks, rem[:64])
				rem = rem[64:]
			} else {
				chunks = append(chunks, rem)
				rem = ""
			}
		}
		emitted = append(emitted, emittedPart{
			id:         p.ID,
			deSeq:      nextDE,
			paramStart: nextParam,
			paramLines: chunks,
		})
		nextDE += 2
		nextParam += len(chunks)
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
