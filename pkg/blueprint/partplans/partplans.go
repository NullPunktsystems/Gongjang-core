// Package partplans generates multi-sheet ASME Y14.5 / ISO 128 fabrication
// part-plan & cutting-sheet drawings from domain-agnostic FabricationPart
// specifications, with validated SVG, 1:1 CNC DXF, multi-page vector PDF, and
// deterministic ASME Y14.5 / ISO 128 Engineering TDP ZIP exporters.
package partplans

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/layout"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// TitleBlockMeta configures title-block and drawing-standard metadata for a part-plan set.
type TitleBlockMeta struct {
	Organization     string
	CageCode         string
	PartNumberPrefix string
	Revision         string
	RevisionID       string
	MaterialSpec     string
	FinishSpec       string
	ReleaseStatus    standards.ReleaseStatus
	DFMSummary       string
	ProvenanceHash   string
	Format           standards.SheetFormat
	Units            standards.UnitDisplayMode
	Projection       standards.ProjectionAngle
}

// CuttingContour is a 2D fabrication profile or cutout loop in millimeters.
type CuttingContour struct {
	Label  string        `json:"label,omitempty"`
	Layer  string        `json:"layer,omitempty"` // "OML" | "CUTOUT" | "BEND"
	Closed bool          `json:"closed"`
	Points []math3d.Vec2 `json:"points"`
}

// DimensionCallout records a key shop-floor inspection dimension in millimeters.
type DimensionCallout struct {
	Label      string  `json:"label"`
	ValueMM    float64 `json:"value_mm"`
	TolPlusMM  float64 `json:"tol_plus_mm"`
	TolMinusMM float64 `json:"tol_minus_mm"`
}

// FabricationPart describes one manufacturable part rendered onto its own drawing sheet.
type FabricationPart struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Category       string             `json:"category,omitempty"`
	PartNumber     string             `json:"part_number,omitempty"`
	Quantity       int                `json:"quantity,omitempty"`
	MaterialSpec   string             `json:"material_spec,omitempty"`
	FinishSpec     string             `json:"finish_spec,omitempty"`
	ThicknessMM    float64            `json:"thickness_mm,omitempty"`
	MassKg         float64            `json:"mass_kg,omitempty"`
	WidthMM        float64            `json:"width_mm,omitempty"`
	HeightMM       float64            `json:"height_mm,omitempty"`
	DepthMM        float64            `json:"depth_mm,omitempty"`
	Contours       []CuttingContour   `json:"contours,omitempty"`
	Dimensions     []DimensionCallout `json:"dimensions,omitempty"`
	Notes          []string           `json:"notes,omitempty"`
	ProcessRouting []string           `json:"process_routing,omitempty"`
}

// Generate builds one ISO/ASME fabrication sheet per FabricationPart concurrently
// while preserving exact input ordering and deterministic SHEET K OF N numbering.
func Generate(parts []FabricationPart, meta TitleBlockMeta) ([]*vector.SheetDocument, error) {
	if len(parts) == 0 {
		return nil, errors.New("partplans: at least one FabricationPart is required")
	}
	if meta.Format == "" {
		meta.Format = standards.FormatISOA1
	}
	if meta.Units == "" {
		meta.Units = standards.UnitsMM
	}
	if meta.Projection == "" {
		meta.Projection = standards.ProjectionThirdAngle
	}
	if meta.ReleaseStatus == "" {
		meta.ReleaseStatus = standards.ReleaseProduction
	}
	if meta.DFMSummary == "" {
		meta.DFMSummary = "PASS (0 BLOCKS)"
	}
	if meta.Organization == "" {
		meta.Organization = "NULLPUNKT SYSTEMS"
	}
	if meta.CageCode == "" {
		meta.CageCode = "0GJ00"
	}
	if meta.PartNumberPrefix == "" {
		meta.PartNumberPrefix = "GJ-PART"
	}
	if meta.Revision == "" {
		meta.Revision = "A"
	}
	if meta.MaterialSpec == "" {
		meta.MaterialSpec = "AL 7075-T651 AMS 4078"
	}
	if meta.FinishSpec == "" {
		meta.FinishSpec = "MIL-A-8625 TYPE II"
	}

	total := len(parts)
	docs := make([]*vector.SheetDocument, total)

	buildOne := func(i int) {
		p := parts[i]
		sn := i + 1
		partNum := p.PartNumber
		if partNum == "" {
			partNum = fmt.Sprintf("%s-%03d", meta.PartNumberPrefix, sn)
		}
		matl := nonEmpty(p.MaterialSpec, meta.MaterialSpec)
		fin := nonEmpty(p.FinishSpec, meta.FinishSpec)
		sheetID := fmt.Sprintf("PART-%03d-%s", sn, sanitizeSlug(nonEmpty(p.ID, p.Name), "part"))
		tb := standards.TitleBlockData{
			Organization:   meta.Organization,
			CageCode:       meta.CageCode,
			DrawingTitle:   fmt.Sprintf("FABRICATION PART PLAN - %s", strings.ToUpper(nonEmpty(p.Name, p.ID))),
			DrawingNumber:  fmt.Sprintf("%s-DWG-%03d", meta.PartNumberPrefix, sn),
			PartNumber:     partNum,
			Revision:       meta.Revision,
			ReleaseStatus:  meta.ReleaseStatus,
			ScaleLabel:     "AUTO",
			Units:          meta.Units,
			Projection:     meta.Projection,
			MassKg:         p.MassKg,
			MaterialSpec:   matl,
			FinishSpec:     fin,
			SheetNumber:    sn,
			TotalSheets:    total,
			RevisionID:     meta.RevisionID,
			ProvenanceHash: meta.ProvenanceHash,
			DFMSummary:     meta.DFMSummary,
		}
		docs[i] = buildPartSheet(p, sheetID, sn, meta.Format, tb)
	}

	workers := min(runtime.GOMAXPROCS(0), total)
	if workers <= 1 {
		for i := range total {
			buildOne(i)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					idx := int(next.Add(1) - 1)
					if idx >= total {
						return
					}
					buildOne(idx)
				}
			}()
		}
		wg.Wait()
	}

	for i, doc := range docs {
		if doc != nil {
			doc.StampSheetNumber(i+1, total)
		}
	}
	return docs, nil
}

func buildPartSheet(
	p FabricationPart,
	sheetID string,
	sheetNum int,
	format standards.SheetFormat,
	tb standards.TitleBlockData,
) *vector.SheetDocument {
	doc := vector.NewSheetDocument(sheetID, sheetNum, format, tb)
	occ := &layout.OccupancyIndex{}

	s := doc.Spec
	minX := s.MarginLeft + 10.0
	maxX := s.WidthMM - s.MarginRight - 10.0
	minY := s.MarginBot + 12.0
	maxY := s.HeightMM - s.MarginTop - 18.0
	tbTopY := s.MarginBot + s.TitleBlockH

	qty := p.Quantity
	if qty < 1 {
		qty = 1
	}

	// Top banner
	placeText(doc, occ, standards.LayerTitleBlock, minX, maxY-5.5, 4.2, vector.AlignLeft,
		fmt.Sprintf("PART PLAN: %s  (%s)", strings.ToUpper(nonEmpty(p.Name, p.ID)), tb.PartNumber))
	placeText(doc, occ, standards.LayerIMLVisible, minX, maxY-11.2, 2.8, vector.AlignLeft,
		fmt.Sprintf("MATL: %s  |  THICK: %.2f MM  |  MASS: %.3f KG  |  QTY: %d  |  CAT: %s",
			tb.MaterialSpec, p.ThicknessMM, p.MassKg, qty, strings.ToUpper(nonEmpty(p.Category, "STRUCTURAL"))))
	doc.AddLine(standards.LayerIMLVisible, minX, maxY-13.5, maxX, maxY-13.5)

	// Split workspace: Left 68% = 2D Cutting/Orthographic View, Right 32% = Notes & Dimensions Table
	workTop := maxY - 17.0
	rightW := (maxX - minX) * 0.30
	gap := 12.0
	viewX0, viewX1 := minX, maxX-rightW-gap
	viewY0, viewY1 := minY, workTop
	sideX0, sideX1 := viewX1+gap, maxX
	sideY0 := math.Max(minY, tbTopY+8.0)
	sideY1 := workTop

	// View frame
	doc.AddRect(standards.LayerOMLVisible, viewX0, viewY0, viewX1-viewX0, viewY1-viewY0)
	doc.AddLine(standards.LayerIMLVisible, viewX0, viewY1-10.0, viewX1, viewY1-10.0)
	placeText(doc, occ, standards.LayerTitleBlock, viewX0+3.5, viewY1-7.0, 2.8, vector.AlignLeft, "1. FLAT CUTTING / FABRICATION VIEW (MM)")

	// Compute contour bounding box (or fallback rectangle from WidthMM x HeightMM)
	contours := p.Contours
	if len(contours) == 0 {
		w := p.WidthMM
		h := p.HeightMM
		if w <= 0 {
			w = 200.0
		}
		if h <= 0 {
			h = 100.0
		}
		contours = []CuttingContour{{
			Label:  "OUTER_PROFILE",
			Layer:  "OML",
			Closed: true,
			Points: []math3d.Vec2{{X: 0, Y: 0}, {X: w, Y: 0}, {X: w, Y: h}, {X: 0, Y: h}},
		}}
	}

	cMinX, cMinY := math.Inf(1), math.Inf(1)
	cMaxX, cMaxY := math.Inf(-1), math.Inf(-1)
	for _, c := range contours {
		for _, pt := range c.Points {
			if pt.X < cMinX {
				cMinX = pt.X
			}
			if pt.X > cMaxX {
				cMaxX = pt.X
			}
			if pt.Y < cMinY {
				cMinY = pt.Y
			}
			if pt.Y > cMaxY {
				cMaxY = pt.Y
			}
		}
	}
	if math.IsInf(cMinX, 1) || cMaxX <= cMinX {
		cMinX, cMaxX = 0, 100
	}
	if math.IsInf(cMinY, 1) || cMaxY <= cMinY {
		cMinY, cMaxY = 0, 100
	}

	partW := cMaxX - cMinX
	partH := cMaxY - cMinY
	pad := 28.0
	availW := (viewX1 - viewX0) - 2*pad
	availH := (viewY1 - 10.0 - viewY0) - 2*pad
	scale := math.Min(availW/math.Max(partW, 1e-6), availH/math.Max(partH, 1e-6))
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1.0
	}
	ox := viewX0 + 0.5*(viewX1-viewX0) - 0.5*partW*scale
	oy := viewY0 + 0.5*(viewY1-10.0-viewY0) - 0.5*partH*scale

	// Centerlines
	doc.AddLine(standards.LayerCenterline, ox-10, oy+0.5*partH*scale, ox+partW*scale+10, oy+0.5*partH*scale)
	doc.AddLine(standards.LayerCenterline, ox+0.5*partW*scale, oy-10, ox+0.5*partW*scale, oy+partH*scale+10)

	// Draw contours
	for _, c := range contours {
		if len(c.Points) < 2 {
			continue
		}
		layer := standards.LayerOMLVisible
		switch strings.ToUpper(c.Layer) {
		case "CUTOUT":
			layer = standards.LayerIMLVisible
		case "BEND":
			layer = standards.LayerHidden
		}
		pts := make([]math3d.Vec2, len(c.Points))
		for i, pt := range c.Points {
			pts[i] = math3d.Vec2{
				X: ox + (pt.X-cMinX)*scale,
				Y: oy + (pt.Y-cMinY)*scale,
			}
		}
		doc.AddPolyline(layer, pts, c.Closed)
	}

	// Overall width & height dimension lines
	dimY := oy - 12.0
	doc.AddLine(standards.LayerDimGDT, ox, dimY, ox+partW*scale, dimY)
	doc.AddArrowhead(standards.LayerDimGDT, ox, dimY, 1, 0, 3.0, 1.0)
	doc.AddArrowhead(standards.LayerDimGDT, ox+partW*scale, dimY, -1, 0, 3.0, 1.0)
	placeText(doc, occ, standards.LayerDimGDT, ox+0.5*partW*scale, dimY-4.2, 2.6, vector.AlignCenter,
		fmt.Sprintf("W = %.2f MM (SCALE %.3f:1)", partW, scale))

	dimX := ox + partW*scale + 12.0
	doc.AddLine(standards.LayerDimGDT, dimX, oy, dimX, oy+partH*scale)
	placeText(doc, occ, standards.LayerDimGDT, dimX+3.0, oy+0.5*partH*scale, 2.6, vector.AlignLeft,
		fmt.Sprintf("H = %.2f MM", partH))

	// Right-hand panel: Inspection Dimensions, Routing, and Fabrication Notes
	if sideY1 > sideY0+30.0 {
		doc.AddRect(standards.LayerIMLVisible, sideX0, sideY0, sideX1-sideX0, sideY1-sideY0)
		doc.AddLine(standards.LayerIMLVisible, sideX0, sideY1-10.0, sideX1, sideY1-10.0)
		placeText(doc, occ, standards.LayerTitleBlock, sideX0+3.5, sideY1-7.0, 2.8, vector.AlignLeft, "2. INSPECTION DIMENSIONS & SHOP NOTES")

		y := sideY1 - 16.0
		for _, d := range p.Dimensions {
			if y < sideY0+10.0 {
				break
			}
			placeText(doc, occ, standards.LayerIMLVisible, sideX0+4.0, y, 2.4, vector.AlignLeft,
				fmt.Sprintf("%s: %.3f (+%.3f / %.3f) MM", strings.ToUpper(d.Label), d.ValueMM, d.TolPlusMM, d.TolMinusMM))
			y -= 6.0
		}
		if len(p.ProcessRouting) > 0 && y > sideY0+16.0 {
			y -= 3.0
			placeText(doc, occ, standards.LayerTitleBlock, sideX0+4.0, y, 2.5, vector.AlignLeft, "PROCESS ROUTING:")
			y -= 5.5
			placeText(doc, occ, standards.LayerIMLVisible, sideX0+4.0, y, 2.3, vector.AlignLeft,
				strings.Join(p.ProcessRouting, " -> "))
			y -= 7.0
		}
		for idx, note := range p.Notes {
			if y < sideY0+6.0 {
				break
			}
			placeText(doc, occ, standards.LayerDimGDT, sideX0+4.0, y, 2.2, vector.AlignLeft,
				fmt.Sprintf("%d. %s", idx+1, note))
			y -= 5.5
		}
	}

	return doc
}

func placeText(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	layer standards.LayerID,
	x, y, h float64,
	align vector.TextAlign,
	content string,
) {
	if content == "" {
		return
	}
	t := vector.Text{Layer: layer, Pos: math3d.Vec2{X: x, Y: y}, HeightMM: h, Align: align, Content: content}
	bb := vector.EstimateTextBBox(t)
	if !occ.Collides(bb) {
		occ.Add(bb)
		doc.AddText(layer, x, y, h, align, content, false)
	}
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func sanitizeSlug(s, fallback string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + 32)
		case c == '-' || c == '_' || c == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return fallback
	}
	return out
}
