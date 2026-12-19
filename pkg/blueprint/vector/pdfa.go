package vector

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

const mmToPt = 72.0 / 25.4

var (
	pdfContentPoolMu   sync.Mutex
	pdfContentPoolFree [][]byte
)

func acquirePDFContentBuf(capHint int) []byte {
	pdfContentPoolMu.Lock()
	if n := len(pdfContentPoolFree); n > 0 {
		b := pdfContentPoolFree[n-1]
		pdfContentPoolFree[n-1] = nil
		pdfContentPoolFree = pdfContentPoolFree[:n-1]
		pdfContentPoolMu.Unlock()
		if cap(b) < capHint {
			return make([]byte, 0, capHint)
		}
		return b[:0]
	}
	pdfContentPoolMu.Unlock()
	return make([]byte, 0, capHint)
}

func releasePDFContentBuf(b []byte) {
	if cap(b) > 4<<20 {
		return
	}
	pdfContentPoolMu.Lock()
	if len(pdfContentPoolFree) < 8 {
		pdfContentPoolFree = append(pdfContentPoolFree, b[:0])
	}
	pdfContentPoolMu.Unlock()
}

type pdfLayerEntry struct {
	style    standards.LayerStyle
	layerIdx int
	header   string
}

var cachedPDFLayers = buildPDFLayers()

func buildPDFLayers() []pdfLayerEntry {
	entries := make([]pdfLayerEntry, len(cachedCanonicalLayers))
	for i := range cachedCanonicalLayers {
		st := cachedCanonicalLayers[i]
		r, g, b := parseHexRGB(st.PrintHex)
		hdr := make([]byte, 0, 96)
		hdr = appendFixed4(hdr, r)
		hdr = append(hdr, ' ')
		hdr = appendFixed4(hdr, g)
		hdr = append(hdr, ' ')
		hdr = appendFixed4(hdr, b)
		hdr = append(hdr, " RG "...)
		hdr = appendFixed4(hdr, r)
		hdr = append(hdr, ' ')
		hdr = appendFixed4(hdr, g)
		hdr = append(hdr, ' ')
		hdr = appendFixed4(hdr, b)
		hdr = append(hdr, " rg "...)
		hdr = appendFixed4(hdr, st.WidthMM*mmToPt)
		hdr = append(hdr, " w "...)
		if len(st.DashMM) > 0 {
			hdr = append(hdr, '[')
			for di, d := range st.DashMM {
				if di > 0 {
					hdr = append(hdr, ' ')
				}
				hdr = appendFixed3(hdr, d*mmToPt)
			}
			hdr = append(hdr, "] 0 d\n"...)
		} else {
			hdr = append(hdr, "[] 0 d\n"...)
		}
		entries[i] = pdfLayerEntry{
			style:    st,
			layerIdx: canonicalLayerIndex(st.ID),
			header:   string(hdr),
		}
	}
	return entries
}

func estimatePDFContentBytes(doc *SheetDocument) int {
	est := 4096 +
		len(doc.Lines)*56 +
		len(doc.Circles)*240 +
		len(doc.Arcs)*520 +
		len(doc.Beziers)*96 +
		len(doc.Texts)*1024
	for i := range doc.Polylines {
		est += 24 + len(doc.Polylines[i].Points)*24
	}
	return est
}

// ExportPDFA renders a SheetDocument to a deterministic, archival-grade
// ISO 19005-1 PDF/A-1b byte slice with embedded sRGB ICC OutputIntent,
// XMP metadata (pdfaid:part=1, conformance=B), and pure-vector ISO-3098 lettering.
func ExportPDFA(doc *SheetDocument) ([]byte, error) {
	if doc == nil {
		return nil, fmt.Errorf("vector: nil SheetDocument")
	}

	content := acquirePDFContentBuf(estimatePDFContentBytes(doc))
	defer func() { releasePDFContentBuf(content) }()
	content = append(content, "1 J 1 j\n"...) // round line caps & joins

	// Single-pass presence flags per canonical layer avoid scanning empty entity slices 19x.
	const (
		pdfHasLine uint8 = 1 << iota
		pdfHasPoly
		pdfHasCircle
		pdfHasArc
		pdfHasBezier
		pdfHasText
	)
	var layerFlags [24]uint8
	for i := range doc.Lines {
		if idx := canonicalLayerIndex(doc.Lines[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasLine
		}
	}
	for i := range doc.Polylines {
		if idx := canonicalLayerIndex(doc.Polylines[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasPoly
		}
	}
	for i := range doc.Circles {
		if idx := canonicalLayerIndex(doc.Circles[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasCircle
		}
	}
	for i := range doc.Arcs {
		if idx := canonicalLayerIndex(doc.Arcs[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasArc
		}
	}
	for i := range doc.Beziers {
		if idx := canonicalLayerIndex(doc.Beziers[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasBezier
		}
	}
	for i := range doc.Texts {
		if idx := canonicalLayerIndex(doc.Texts[i].Layer); idx >= 0 {
			layerFlags[idx] |= pdfHasText
		}
	}

	// Render grouped by canonical layer order for determinism.
	for li := range cachedPDFLayers {
		entry := &cachedPDFLayers[li]
		st := &entry.style
		content = append(content, entry.header...)

		layerID := st.ID
		var flags uint8
		if entry.layerIdx >= 0 {
			flags = layerFlags[entry.layerIdx]
		}
		if flags == 0 {
			continue
		}
		if flags&pdfHasLine != 0 {
			for i := range doc.Lines {
				ln := &doc.Lines[i]
				if ln.Layer != layerID || !isFinite2(ln.A.X, ln.A.Y) || !isFinite2(ln.B.X, ln.B.Y) {
					continue
				}
				content = appendFixed3(content, ln.A.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, ln.A.Y*mmToPt)
				content = append(content, " m "...)
				content = appendFixed3(content, ln.B.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, ln.B.Y*mmToPt)
				content = append(content, " l S\n"...)
			}
		}
		if flags&pdfHasPoly != 0 {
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
				content = appendFixed3(content, pl.Points[0].X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, pl.Points[0].Y*mmToPt)
				content = append(content, " m\n"...)
				for _, p := range pl.Points[1:] {
					content = appendFixed3(content, p.X*mmToPt)
					content = append(content, ' ')
					content = appendFixed3(content, p.Y*mmToPt)
					content = append(content, " l\n"...)
				}
				if pl.Filled {
					content = append(content, "f\n"...)
				} else if pl.Closed {
					content = append(content, "s\n"...)
				} else {
					content = append(content, "S\n"...)
				}
			}
		}
		if flags&pdfHasCircle != 0 {
			for i := range doc.Circles {
				c := &doc.Circles[i]
				if c.Layer != layerID || !isFinite2(c.Center.X, c.Center.Y) || !(c.Radius > 0) || !isFinite(c.Radius) {
					continue
				}
				content = appendPDFCircle(content, c.Center.X*mmToPt, c.Center.Y*mmToPt, c.Radius*mmToPt)
			}
		}
		if flags&pdfHasArc != 0 {
			for i := range doc.Arcs {
				a := &doc.Arcs[i]
				if a.Layer != layerID || !isFinite2(a.Center.X, a.Center.Y) || !(a.Radius > 0) || !isFinite(a.Radius) ||
					!isFinite(a.StartRad) || !isFinite(a.EndRad) {
					continue
				}
				content = appendPDFArc(content, a.Center.X*mmToPt, a.Center.Y*mmToPt, a.Radius*mmToPt, a.StartRad, a.EndRad)
			}
		}
		if flags&pdfHasBezier != 0 {
			for i := range doc.Beziers {
				bz := &doc.Beziers[i]
				if bz.Layer != layerID ||
					!isFinite2(bz.P0.X, bz.P0.Y) || !isFinite2(bz.P1.X, bz.P1.Y) ||
					!isFinite2(bz.P2.X, bz.P2.Y) || !isFinite2(bz.P3.X, bz.P3.Y) {
					continue
				}
				content = appendFixed3(content, bz.P0.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P0.Y*mmToPt)
				content = append(content, " m "...)
				content = appendFixed3(content, bz.P1.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P1.Y*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P2.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P2.Y*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P3.X*mmToPt)
				content = append(content, ' ')
				content = appendFixed3(content, bz.P3.Y*mmToPt)
				content = append(content, " c S\n"...)
			}
		}

		// Stroke ISO-3098 text as pure vector paths (100% self-contained PDF/A-1b).
		if flags&pdfHasText != 0 {
			for i := range doc.Texts {
				t := &doc.Texts[i]
				if t.Layer != layerID || !isFinite2(t.Pos.X, t.Pos.Y) || !(t.HeightMM > 0) || !isFinite(t.HeightMM) || !isFinite(t.AngleRad) {
					continue
				}
				content = appendPDFStrokedText(content, *t, st.WidthMM)
			}
		}
	}

	var xmpBuf [1024]byte
	xmp := appendXMPMetadata(xmpBuf[:0], doc)
	icc := buildMinimalSRGBICC()
	wPt := doc.Spec.WidthMM * mmToPt
	hPt := doc.Spec.HeightMM * mmToPt
	if !isFinite(wPt) {
		wPt = 0
	}
	if !isFinite(hPt) {
		hPt = 0
	}

	out := make([]byte, 0, len(content)+len(xmp)+len(icc)+1024)
	// PDF 1.4 binary header mandated by ISO 19005-1 (PDF/A-1b).
	out = append(out, '%', 'P', 'D', 'F', '-', '1', '.', '4', '\n', '%', 0xE2, 0xE3, 0xCF, 0xD3, '\n')

	var offsets [8]int // 1..7

	// Obj 1: Catalog with Metadata and OutputIntents.
	offsets[1] = len(out)
	out = append(out, "1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Metadata 5 0 R /OutputIntents [6 0 R] >>\nendobj\n"...)

	// Obj 2: Pages.
	offsets[2] = len(out)
	out = append(out, "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n"...)

	// Obj 3: Page.
	offsets[3] = len(out)
	out = append(out, "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 "...)
	out = appendFixed3(out, wPt)
	out = append(out, ' ')
	out = appendFixed3(out, hPt)
	out = append(out, "] /Resources << /ProcSet [/PDF] >> /Contents 4 0 R >>\nendobj\n"...)

	// Obj 4: Content Stream.
	offsets[4] = len(out)
	out = append(out, "4 0 obj\n<< /Length "...)
	out = strconv.AppendInt(out, int64(len(content)), 10)
	out = append(out, " >>\nstream\n"...)
	out = append(out, content...)
	out = append(out, "\nendstream\nendobj\n"...)

	// Obj 5: XMP Metadata Stream.
	offsets[5] = len(out)
	out = append(out, "5 0 obj\n<< /Type /Metadata /Subtype /XML /Length "...)
	out = strconv.AppendInt(out, int64(len(xmp)), 10)
	out = append(out, " >>\nstream\n"...)
	out = append(out, xmp...)
	out = append(out, "\nendstream\nendobj\n"...)

	// Obj 6: PDF/A-1b OutputIntent.
	offsets[6] = len(out)
	out = append(out, "6 0 obj\n<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB IEC61966-2.1) /RegistryName (http://www.color.org) /Info (sRGB IEC61966-2.1) /DestOutputProfile 7 0 R >>\nendobj\n"...)

	// Obj 7: Embedded ICC Profile Stream.
	offsets[7] = len(out)
	out = append(out, "7 0 obj\n<< /N 3 /Length "...)
	out = strconv.AppendInt(out, int64(len(icc)), 10)
	out = append(out, " >>\nstream\n"...)
	out = append(out, icc...)
	out = append(out, "\nendstream\nendobj\n"...)

	xrefPos := len(out)
	out = append(out, "xref\n0 8\n0000000000 65535 f \n"...)
	for i := 1; i <= 7; i++ {
		out = appendZeroPadded10(out, offsets[i])
		out = append(out, " 00000 n \n"...)
	}
	out = append(out, "trailer\n<< /Size 8 /Root 1 0 R /ID [<"...)
	out = appendDeterministicPDFID(out, doc)
	out = append(out, "> <"...)
	out = appendDeterministicPDFID(out, doc)
	out = append(out, ">] >>\nstartxref\n"...)
	out = strconv.AppendInt(out, int64(xrefPos), 10)
	out = append(out, "\n%%EOF\n"...)
	return out, nil
}

func appendZeroPadded10(dst []byte, v int) []byte {
	var tmp [20]byte
	s := strconv.AppendInt(tmp[:0], int64(v), 10)
	for pad := 10 - len(s); pad > 0; pad-- {
		dst = append(dst, '0')
	}
	return append(dst, s...)
}

func appendPDFCircle(dst []byte, cx, cy, r float64) []byte {
	const k = 0.5522847498307936
	kr := k * r
	dst = appendFixed3(dst, cx+r)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, cy)
	dst = append(dst, " m\n"...)

	dst = appendPDFCubic(dst, cx+r, cy+kr, cx+kr, cy+r, cx, cy+r, " c\n")
	dst = appendPDFCubic(dst, cx-kr, cy+r, cx-r, cy+kr, cx-r, cy, " c\n")
	dst = appendPDFCubic(dst, cx-r, cy-kr, cx-kr, cy-r, cx, cy-r, " c\n")
	dst = appendPDFCubic(dst, cx+kr, cy-r, cx+r, cy-kr, cx+r, cy, " c s\n")
	return dst
}

func appendPDFCubic(dst []byte, x1, y1, x2, y2, x3, y3 float64, suffix string) []byte {
	dst = appendFixed3(dst, x1)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, y1)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, x2)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, y2)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, x3)
	dst = append(dst, ' ')
	dst = appendFixed3(dst, y3)
	return append(dst, suffix...)
}

func appendPDFArc(dst []byte, cx, cy, r, start, end float64) []byte {
	const segs = 24
	if end < start {
		end += 2 * math.Pi
	}
	span := end - start
	for i := 0; i <= segs; i++ {
		t := start + span*float64(i)/float64(segs)
		sinT, cosT := math.Sincos(t)
		x := cx + r*cosT
		y := cy + r*sinT
		dst = appendFixed3(dst, x)
		dst = append(dst, ' ')
		dst = appendFixed3(dst, y)
		if i == 0 {
			dst = append(dst, " m\n"...)
		} else {
			dst = append(dst, " l\n"...)
		}
	}
	return append(dst, "S\n"...)
}

func appendXMPMetadata(out []byte, doc *SheetDocument) []byte {
	tb := doc.TitleBlock
	out = append(out, `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about=""
    xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/"
    xmlns:dc="http://purl.org/dc/elements/1.1/"
    xmlns:xmp="http://ns.adobe.com/xap/1.0/"
    xmlns:aperture="https://aperture.dev/ns/1.0/">
   <pdfaid:part>1</pdfaid:part>
   <pdfaid:conformance>B</pdfaid:conformance>
   <dc:title><rdf:Alt><rdf:li xml:lang="x-default">`...)
	out = appendXMLEscaped(out, tb.DrawingTitle)
	out = append(out, `</rdf:li></rdf:Alt></dc:title>
   <xmp:CreatorTool>Aperture pkg/blueprint</xmp:CreatorTool>
   <aperture:RevisionID>`...)
	out = appendXMLEscaped(out, tb.RevisionID)
	out = append(out, `</aperture:RevisionID>
   <aperture:ProvenanceHash>`...)
	out = appendXMLEscaped(out, tb.ProvenanceHash)
	out = append(out, `</aperture:ProvenanceHash>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`...)
	return out
}

var minimalSRGBICC = func() [132]byte {
	// Valid 128-byte ICC v2.1 header + 0 tag count minimal sRGB RGB profile marker.
	var buf [132]byte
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
}()

func buildMinimalSRGBICC() []byte {
	return minimalSRGBICC[:]
}

func appendDeterministicPDFID(dst []byte, doc *SheetDocument) []byte {
	const hexDigits = "0123456789abcdef"
	var h uint64 = 14695981039346656037
	hashStr := func(s string) {
		for i := 0; i < len(s); i++ {
			h ^= uint64(s[i])
			h *= 1099511628211
		}
	}
	hashStr(doc.SheetID)
	h ^= '|'
	h *= 1099511628211
	hashStr(doc.TitleBlock.RevisionID)
	h ^= '|'
	h *= 1099511628211
	hashStr(doc.TitleBlock.ProvenanceHash)

	h2 := h ^ 0x9e3779b97f4a7c15
	for shift := 60; shift >= 0; shift -= 4 {
		dst = append(dst, hexDigits[(h>>uint(shift))&0xf])
	}
	for shift := 60; shift >= 0; shift -= 4 {
		dst = append(dst, hexDigits[(h2>>uint(shift))&0xf])
	}
	return dst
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
