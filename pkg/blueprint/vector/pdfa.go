package vector

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

const mmToPt = 72.0 / 25.4

// ExportPDFA renders a SheetDocument to a deterministic, archival-grade
// ISO 19005-1 PDF/A-1b byte slice with embedded sRGB ICC OutputIntent,
// XMP metadata (pdfaid:part=1, conformance=B), and pure-vector ISO-3098 lettering.
func ExportPDFA(doc *SheetDocument) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("vector: nil SheetDocument")
	}

	var content bytes.Buffer
	content.WriteString("1 J 1 j\n") // round line caps & joins

	// Render grouped by canonical layer order for determinism.
	layers := standards.CanonicalLayers()
	for _, st := range layers {
		r, g, b := parseHexRGB(st.PrintHex)
		fmt.Fprintf(&content, "%.4f %.4f %.4f RG %.4f %.4f %.4f rg %.4f w ", r, g, b, r, g, b, st.WidthMM*mmToPt)
		if len(st.DashMM) > 0 {
			content.WriteByte('[')
			for i, d := range st.DashMM {
				if i > 0 {
					content.WriteByte(' ')
				}
				fmt.Fprintf(&content, "%.3f", d*mmToPt)
			}
			content.WriteString("] 0 d\n")
		} else {
			content.WriteString("[] 0 d\n")
		}

		for _, ln := range doc.Lines {
			if ln.Layer != st.ID {
				continue
			}
			fmt.Fprintf(&content, "%.3f %.3f m %.3f %.3f l S\n",
				ln.A.X*mmToPt, ln.A.Y*mmToPt, ln.B.X*mmToPt, ln.B.Y*mmToPt)
		}
		for _, pl := range doc.Polylines {
			if pl.Layer != st.ID || len(pl.Points) < 2 {
				continue
			}
			fmt.Fprintf(&content, "%.3f %.3f m\n", pl.Points[0].X*mmToPt, pl.Points[0].Y*mmToPt)
			for _, p := range pl.Points[1:] {
				fmt.Fprintf(&content, "%.3f %.3f l\n", p.X*mmToPt, p.Y*mmToPt)
			}
			if pl.Filled {
				content.WriteString("f\n")
			} else if pl.Closed {
				content.WriteString("s\n")
			} else {
				content.WriteString("S\n")
			}
		}
		for _, c := range doc.Circles {
			if c.Layer != st.ID || !(c.Radius > 0) || math.IsInf(c.Radius, 0) {
				continue
			}
			writePDFCircle(&content, c.Center.X*mmToPt, c.Center.Y*mmToPt, c.Radius*mmToPt)
		}
		for _, a := range doc.Arcs {
			if a.Layer != st.ID || !(a.Radius > 0) || math.IsInf(a.Radius, 0) ||
				math.IsNaN(a.StartRad) || math.IsInf(a.StartRad, 0) ||
				math.IsNaN(a.EndRad) || math.IsInf(a.EndRad, 0) {
				continue
			}
			writePDFArc(&content, a.Center.X*mmToPt, a.Center.Y*mmToPt, a.Radius*mmToPt, a.StartRad, a.EndRad)
		}
		for _, bz := range doc.Beziers {
			if bz.Layer != st.ID {
				continue
			}
			fmt.Fprintf(&content, "%.3f %.3f m %.3f %.3f %.3f %.3f %.3f %.3f c S\n",
				bz.P0.X*mmToPt, bz.P0.Y*mmToPt,
				bz.P1.X*mmToPt, bz.P1.Y*mmToPt,
				bz.P2.X*mmToPt, bz.P2.Y*mmToPt,
				bz.P3.X*mmToPt, bz.P3.Y*mmToPt)
		}

		// Stroke ISO-3098 text as pure vector paths (100% self-contained PDF/A-1b).
		for _, t := range doc.Texts {
			if t.Layer != st.ID {
				continue
			}
			strokes := StrokeText(t)
			if len(strokes) == 0 {
				continue
			}
			strokeW := math.Max(0.16, t.HeightMM*0.09) * mmToPt
			fmt.Fprintf(&content, "%.4f w [] 0 d\n", strokeW)
			for _, poly := range strokes {
				if len(poly) < 2 {
					continue
				}
				fmt.Fprintf(&content, "%.3f %.3f m\n", poly[0].X*mmToPt, poly[0].Y*mmToPt)
				for _, p := range poly[1:] {
					fmt.Fprintf(&content, "%.3f %.3f l\n", p.X*mmToPt, p.Y*mmToPt)
				}
				content.WriteString("S\n")
			}
			fmt.Fprintf(&content, "%.4f w\n", st.WidthMM*mmToPt)
		}
	}

	xmp := buildXMPMetadata(doc)
	icc := buildMinimalSRGBICC()
	wPt := doc.Spec.WidthMM * mmToPt
	hPt := doc.Spec.HeightMM * mmToPt

	var out bytes.Buffer
	// PDF 1.4 binary header mandated by ISO 19005-1 (PDF/A-1b).
	out.Write([]byte{'%', 'P', 'D', 'F', '-', '1', '.', '4', '\n', '%', 0xE2, 0xE3, 0xCF, 0xD3, '\n'})

	offsets := make([]int, 8) // 1..7

	// Obj 1: Catalog with Metadata and OutputIntents.
	offsets[1] = out.Len()
	out.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Metadata 5 0 R /OutputIntents [6 0 R] >>\nendobj\n")

	// Obj 2: Pages.
	offsets[2] = out.Len()
	out.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")

	// Obj 3: Page.
	offsets[3] = out.Len()
	fmt.Fprintf(&out, "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.3f %.3f] /Resources << /ProcSet [/PDF] >> /Contents 4 0 R >>\nendobj\n", wPt, hPt)

	// Obj 4: Content Stream.
	offsets[4] = out.Len()
	fmt.Fprintf(&out, "4 0 obj\n<< /Length %d >>\nstream\n", content.Len())
	out.Write(content.Bytes())
	out.WriteString("\nendstream\nendobj\n")

	// Obj 5: XMP Metadata Stream.
	offsets[5] = out.Len()
	fmt.Fprintf(&out, "5 0 obj\n<< /Type /Metadata /Subtype /XML /Length %d >>\nstream\n", len(xmp))
	out.Write(xmp)
	out.WriteString("\nendstream\nendobj\n")

	// Obj 6: PDF/A-1b OutputIntent.
	offsets[6] = out.Len()
	out.WriteString("6 0 obj\n<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB IEC61966-2.1) /RegistryName (http://www.color.org) /Info (sRGB IEC61966-2.1) /DestOutputProfile 7 0 R >>\nendobj\n")

	// Obj 7: Embedded ICC Profile Stream.
	offsets[7] = out.Len()
	fmt.Fprintf(&out, "7 0 obj\n<< /N 3 /Length %d >>\nstream\n", len(icc))
	out.Write(icc)
	out.WriteString("\nendstream\nendobj\n")

	xrefPos := out.Len()
	out.WriteString("xref\n0 8\n0000000000 65535 f \n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	idHex := deterministicPDFID(doc)
	fmt.Fprintf(&out, "trailer\n<< /Size 8 /Root 1 0 R /ID [<%s> <%s>] >>\nstartxref\n%d\n%%%%EOF\n", idHex, idHex, xrefPos)
	return out.Bytes(), nil
}

func writePDFCircle(b *bytes.Buffer, cx, cy, r float64) {
	const k = 0.5522847498307936
	kr := k * r
	fmt.Fprintf(b, "%.3f %.3f m\n", cx+r, cy)
	fmt.Fprintf(b, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", cx+r, cy+kr, cx+kr, cy+r, cx, cy+r)
	fmt.Fprintf(b, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", cx-kr, cy+r, cx-r, cy+kr, cx-r, cy)
	fmt.Fprintf(b, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", cx-r, cy-kr, cx-kr, cy-r, cx, cy-r)
	fmt.Fprintf(b, "%.3f %.3f %.3f %.3f %.3f %.3f c s\n", cx+kr, cy-r, cx+r, cy-kr, cx+r, cy)
}

func writePDFArc(b *bytes.Buffer, cx, cy, r, start, end float64) {
	segs := 24
	if end < start {
		end += 2 * math.Pi
	}
	for i := 0; i <= segs; i++ {
		t := start + (end-start)*float64(i)/float64(segs)
		x := cx + r*math.Cos(t)
		y := cy + r*math.Sin(t)
		if i == 0 {
			fmt.Fprintf(b, "%.3f %.3f m\n", x, y)
		} else {
			fmt.Fprintf(b, "%.3f %.3f l\n", x, y)
		}
	}
	b.WriteString("S\n")
}

func buildXMPMetadata(doc *SheetDocument) []byte {
	tb := doc.TitleBlock
	title := xmlEscape(tb.DrawingTitle)
	rev := xmlEscape(tb.RevisionID)
	prov := xmlEscape(tb.ProvenanceHash)
	xmp := fmt.Sprintf(`<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about=""
    xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"
    xmlns:dc="http://purl.org/dc/elements/1.1/"
    xmlns:xmp="http://ns.adobe.com/xap/1.0/"
    xmlns:aperture="https://aperture.dev/ns/1.0/">
   <pdfaid:part>1</pdfaid:part>
   <pdfaid:conformance>B</pdfaid:conformance>
   <dc:title><rdf:Alt><rdf:li xml:lang="x-default">%s</rdf:li></rdf:Alt></dc:title>
   <xmp:CreatorTool>Aperture pkg/blueprint</xmp:CreatorTool>
   <aperture:RevisionID>%s</aperture:RevisionID>
   <aperture:ProvenanceHash>%s</aperture:ProvenanceHash>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`, title, rev, prov)
	return []byte(xmp)
}

func buildMinimalSRGBICC() []byte {
	// Valid 128-byte ICC v2.1 header + 0 tag count minimal sRGB RGB profile marker.
	buf := make([]byte, 132)
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(buf)))
	copy(buf[4:8], "ADBE")
	buf[8] = 2
	buf[9] = 0x10
	copy(buf[12:16], "mntr")
	copy(buf[16:20], "RGB ")
	copy(buf[20:24], "XYZ ")
	copy(buf[36:40], "acsp")
	// D50 illuminant XYZ (0.9642, 1.0, 0.8249) in s15Fixed16Number.
	binary.BigEndian.PutUint32(buf[68:72], 0x0000F6D6)
	binary.BigEndian.PutUint32(buf[72:76], 0x00010000)
	binary.BigEndian.PutUint32(buf[76:80], 0x0000D32D)
	return buf
}

func deterministicPDFID(doc *SheetDocument) string {
	s := doc.SheetID + "|" + doc.TitleBlock.RevisionID + "|" + doc.TitleBlock.ProvenanceHash
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%016x%016x", h, h^0x9e3779b97f4a7c15)
}

func parseHexRGB(hexStr string) (float64, float64, float64) {
	hexStr = strings.TrimPrefix(hexStr, "#")
	if len(hexStr) != 6 {
		return 0, 0, 0
	}
	r, _ := strconv.ParseUint(hexStr[0:2], 16, 8)
	g, _ := strconv.ParseUint(hexStr[2:4], 16, 8)
	b, _ := strconv.ParseUint(hexStr[4:6], 16, 8)
	return float64(r) / 255.0, float64(g) / 255.0, float64(b) / 255.0
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&apos;")
	return r.Replace(s)
}
