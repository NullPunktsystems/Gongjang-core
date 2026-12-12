package partplans

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/cadexport"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/tdp"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ValidateSheetFinite verifies that every geometric primitive on doc has finite coordinates.
func ValidateSheetFinite(doc *vector.SheetDocument) error {
	if doc == nil {
		return errors.New("partplans: nil SheetDocument")
	}
	bad := func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }
	for i, ln := range doc.Lines {
		if bad(ln.A.X) || bad(ln.A.Y) || bad(ln.B.X) || bad(ln.B.Y) {
			return fmt.Errorf("partplans: non-finite line[%d]", i)
		}
	}
	for i, pl := range doc.Polylines {
		for j, pt := range pl.Points {
			if bad(pt.X) || bad(pt.Y) {
				return fmt.Errorf("partplans: non-finite polyline[%d].point[%d]", i, j)
			}
		}
	}
	for i, c := range doc.Circles {
		if bad(c.Center.X) || bad(c.Center.Y) || bad(c.Radius) {
			return fmt.Errorf("partplans: non-finite circle[%d]", i)
		}
	}
	return nil
}

// ExportSVGs validates and writes each SheetDocument as a layered SVG 1.1 file into dir.
func ExportSVGs(dir string, docs []*vector.SheetDocument, slugs []string) ([]string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("partplans: empty export directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("partplans: create dir %q: %w", dir, err)
	}
	written := make([]string, 0, len(docs))
	for i, doc := range docs {
		if err := ValidateSheetFinite(doc); err != nil {
			return nil, err
		}
		svgBytes, err := vector.ExportSVG(doc)
		if err != nil {
			return nil, fmt.Errorf("partplans: export svg %d: %w", i, err)
		}
		if bytes.Contains(svgBytes, []byte("NaN")) || bytes.Contains(svgBytes, []byte("+Inf")) || bytes.Contains(svgBytes, []byte("-Inf")) {
			return nil, fmt.Errorf("partplans: svg %d contains non-finite token", i)
		}
		slug := ""
		if i < len(slugs) {
			slug = sanitizeSlug(slugs[i], "")
		}
		if slug == "" {
			slug = sanitizeSlug(doc.SheetID, fmt.Sprintf("sheet_%02d", i+1))
		}
		outPath := filepath.Join(dir, fmt.Sprintf("%02d_%s.svg", i+1, slug))
		if err := os.WriteFile(outPath, svgBytes, 0o644); err != nil {
			return nil, fmt.Errorf("partplans: write svg %q: %w", outPath, err)
		}
		written = append(written, outPath)
	}
	return written, nil
}

// ExportDXFs writes one 1:1 CNC cutting DXF file per FabricationPart into dir.
func ExportDXFs(dir string, parts []FabricationPart) ([]string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("partplans: empty export directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("partplans: create dir %q: %w", dir, err)
	}
	written := make([]string, 0, len(parts))
	for i, p := range parts {
		loops := make([][]math3d.Vec2, 0, len(p.Contours))
		for _, c := range p.Contours {
			if len(c.Points) >= 2 {
				loops = append(loops, c.Points)
			}
		}
		dxfBytes, err := cadexport.ExportDXF("CUT_PROFILE", loops)
		if err != nil {
			return nil, fmt.Errorf("partplans: export dxf %s: %w", p.ID, err)
		}
		slug := sanitizeSlug(nonEmpty(p.ID, p.Name), fmt.Sprintf("part_%02d", i+1))
		outPath := filepath.Join(dir, fmt.Sprintf("%02d_%s.dxf", i+1, slug))
		if err := os.WriteFile(outPath, dxfBytes, 0o644); err != nil {
			return nil, fmt.Errorf("partplans: write dxf %q: %w", outPath, err)
		}
		written = append(written, outPath)
	}
	return written, nil
}

// ExportPDF renders a multi-page vector PDF 1.4 document from SheetDocuments.
func ExportPDF(docs []*vector.SheetDocument) ([]byte, error) {
	if len(docs) == 0 {
		return nil, errors.New("partplans: no sheets to export to PDF")
	}
	const mmToPt = 72.0 / 25.4
	var objects []string
	// Object 1: Catalog, Object 2: Pages, Object 3: Helvetica font
	objects = append(objects, "<< /Type /Catalog /Pages 2 0 R >>")
	objects = append(objects, "") // placeholder for Pages
	objects = append(objects, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	pageObjIDs := make([]int, 0, len(docs))
	for _, doc := range docs {
		if err := ValidateSheetFinite(doc); err != nil {
			return nil, err
		}
		var stream bytes.Buffer
		stream.WriteString("0.5 w\n")
		for _, ln := range doc.Lines {
			fmt.Fprintf(&stream, "%.2f %.2f m %.2f %.2f l S\n",
				ln.A.X*mmToPt, ln.A.Y*mmToPt, ln.B.X*mmToPt, ln.B.Y*mmToPt)
		}
		for _, pl := range doc.Polylines {
			if len(pl.Points) < 2 {
				continue
			}
			fmt.Fprintf(&stream, "%.2f %.2f m\n", pl.Points[0].X*mmToPt, pl.Points[0].Y*mmToPt)
			for _, pt := range pl.Points[1:] {
				fmt.Fprintf(&stream, "%.2f %.2f l\n", pt.X*mmToPt, pt.Y*mmToPt)
			}
			if pl.Closed {
				stream.WriteString("s\n")
			} else {
				stream.WriteString("S\n")
			}
		}
		for _, t := range doc.Texts {
			txt := pdfEscape(t.Content)
			fs := math.Max(4.0, t.HeightMM*mmToPt)
			fmt.Fprintf(&stream, "BT /F1 %.2f Tf %.2f %.2f Td (%s) Tj ET\n",
				fs, t.Pos.X*mmToPt, t.Pos.Y*mmToPt, txt)
		}
		contentID := len(objects) + 1
		objects = append(objects, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", stream.Len(), stream.String()))

		pageID := len(objects) + 1
		wPt := doc.Spec.WidthMM * mmToPt
		hPt := doc.Spec.HeightMM * mmToPt
		objects = append(objects, fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>",
			wPt, hPt, contentID,
		))
		pageObjIDs = append(pageObjIDs, pageID)
	}

	var kids strings.Builder
	for i, id := range pageObjIDs {
		if i > 0 {
			kids.WriteByte(' ')
		}
		fmt.Fprintf(&kids, "%d 0 R", id)
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", len(pageObjIDs), kids.String())

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, obj := range objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOff := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xrefOff)
	return out.Bytes(), nil
}

// ExportTDP generates all part-plan sheets, SVGs, 1:1 DXFs, multi-page PDF, and
// part catalogs, and bundles them into a deterministic MIL-DTL-31000B TDP ZIP.
func ExportTDP(assemblyID string, parts []FabricationPart, meta TitleBlockMeta) (*tdp.BundleResult, error) {
	docs, err := Generate(parts, meta)
	if err != nil {
		return nil, err
	}
	payload := make(map[string][]byte, len(parts)*2+3)

	for i, doc := range docs {
		if err := ValidateSheetFinite(doc); err != nil {
			return nil, err
		}
		svgBytes, err := vector.ExportSVG(doc)
		if err != nil {
			return nil, fmt.Errorf("partplans: svg %d: %w", i, err)
		}
		slug := sanitizeSlug(nonEmpty(parts[i].ID, parts[i].Name), fmt.Sprintf("part_%02d", i+1))
		payload[fmt.Sprintf("01_DRAWINGS/%02d_%s.svg", i+1, slug)] = svgBytes

		loops := make([][]math3d.Vec2, 0, len(parts[i].Contours))
		for _, c := range parts[i].Contours {
			if len(c.Points) >= 2 {
				loops = append(loops, c.Points)
			}
		}
		if len(loops) > 0 {
			dxfBytes, err := cadexport.ExportDXF("CUT_PROFILE", loops)
			if err != nil {
				return nil, fmt.Errorf("partplans: dxf %d: %w", i, err)
			}
			payload[fmt.Sprintf("02_CNC_DXF/%02d_%s.dxf", i+1, slug)] = dxfBytes
		}
	}

	pdfBytes, err := ExportPDF(docs)
	if err != nil {
		return nil, err
	}
	payload["01_DRAWINGS/part_plans_complete.pdf"] = pdfBytes

	idxJSON, err := json.MarshalIndent(parts, "", "  ")
	if err != nil {
		return nil, err
	}
	payload["03_CATALOG/parts_index.json"] = idxJSON

	var csvBuf bytes.Buffer
	cw := csv.NewWriter(&csvBuf)
	_ = cw.Write([]string{"ID", "Name", "PartNumber", "Category", "Qty", "Material", "ThicknessMM", "MassKg"})
	for _, p := range parts {
		qty := p.Quantity
		if qty < 1 {
			qty = 1
		}
		_ = cw.Write([]string{
			p.ID, p.Name, p.PartNumber, p.Category,
			fmt.Sprintf("%d", qty), p.MaterialSpec,
			fmt.Sprintf("%.2f", p.ThicknessMM), fmt.Sprintf("%.3f", p.MassKg),
		})
	}
	cw.Flush()
	payload["03_CATALOG/parts_list.csv"] = csvBuf.Bytes()

	return tdp.BuildDeterministicZIP(
		assemblyID,
		nonEmpty(meta.Revision, "A"),
		meta.ProvenanceHash,
		meta.ReleaseStatus,
		0, 0,
		payload,
		nil,
	)
}

func pdfEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c > 0x7e {
			continue
		}
		if c == '(' || c == ')' || c == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}
