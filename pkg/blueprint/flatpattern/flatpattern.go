// Package flatpattern computes exact 1:1 sheet-metal unfolded CNC flat patterns
// using K-factor / DIN 6935 bend allowance & bend deduction, bend relief notches,
// flanged lightening holes, 3-2-1 datum tooling holes, and 2D sheet nesting.
package flatpattern

import (
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// BendSpec defines a single sheet-metal bend line on a fabricated part.
type BendSpec struct {
	ID            string  `json:"id"`
	Direction     string  `json:"direction"` // "UP" | "DOWN"
	AngleDeg      float64 `json:"angle_deg"`
	InsideRadiusM float64 `json:"inside_radius_m"`
	FlangeLengthM float64 `json:"flange_length_m"`
	KFactor       float64 `json:"k_factor"`
}

// HoleFeature defines a drilled, reamed tooling, or flanged lightening hole.
type HoleFeature struct {
	Kind       string      `json:"kind"` // "TOOLING_321" | "LIGHTENING_FLANGED" | "FASTENER"
	CenterM    math3d.Vec2 `json:"center_m"`
	DiameterM  float64     `json:"diameter_m"`
	FlangeDeg  float64     `json:"flange_deg,omitempty"`
	FitCallout string      `json:"fit_callout,omitempty"` // e.g. "H7"
}

// PartSpec describes a formed sheet-metal aerospace part (rib, bulkhead, spar web, bracket).
type PartSpec struct {
	PartNumber      string        `json:"part_number"`
	Name            string        `json:"name"`
	MaterialSpec    string        `json:"material_spec"`
	ThicknessM      float64       `json:"thickness_m"`
	WebLengthM      float64       `json:"web_length_m"`
	WebHeightM      float64       `json:"web_height_m"`
	Bends           []BendSpec    `json:"bends"`
	Holes           []HoleFeature `json:"holes"`
	GrainAngleDeg   float64       `json:"grain_angle_deg"` // 0 = along X (web length)
	AddReliefs      bool          `json:"add_reliefs"`
	AddToolingHoles bool          `json:"add_tooling_holes"`
}

// BendLine2D is a bend centerline in unfolded 1:1 flat coordinates (meters).
type BendLine2D struct {
	ID        string
	A, B      math3d.Vec2
	Direction string
	AngleDeg  float64
	RadiusM   float64
	KFactor   float64
}

// FlatPattern is the exact 1:1 unfolded CNC cutting profile in meters.
type FlatPattern struct {
	PartNumber    string
	MaterialSpec  string
	ThicknessM    float64
	OuterContour  []math3d.Vec2 // Strictly closed CCW contour (first == last or closed flag)
	BendLines     []BendLine2D
	Holes         []HoleFeature
	ReliefRects   [][4]float64 // [x, y, w, h] in meters
	FlatWidthM    float64
	FlatHeightM   float64
	GrainAngleDeg float64
}

// BendAllowance computes BA = theta_rad * (R_inside + K * t).
func BendAllowance(angleDeg, insideRadiusM, thicknessM, kFactor float64) float64 {
	if math.IsNaN(angleDeg) || math.IsInf(angleDeg, 0) ||
		math.IsNaN(insideRadiusM) || math.IsInf(insideRadiusM, 0) ||
		math.IsNaN(thicknessM) || math.IsInf(thicknessM, 0) ||
		math.IsNaN(kFactor) || math.IsInf(kFactor, 0) {
		return 0
	}
	return (angleDeg * math.Pi / 180.0) * (insideRadiusM + kFactor*thicknessM)
}

// BendDeduction computes BD = 2*(R_inside + t)*tan(theta/2) - BA.
func BendDeduction(angleDeg, insideRadiusM, thicknessM, kFactor float64) float64 {
	if math.IsNaN(angleDeg) || math.IsInf(angleDeg, 0) ||
		math.IsNaN(insideRadiusM) || math.IsInf(insideRadiusM, 0) ||
		math.IsNaN(thicknessM) || math.IsInf(thicknessM, 0) ||
		math.IsNaN(kFactor) || math.IsInf(kFactor, 0) {
		return 0
	}
	if angleDeg > 179.5 {
		angleDeg = 179.5
	} else if angleDeg < -179.5 {
		angleDeg = -179.5
	}
	theta := angleDeg * math.Pi / 180.0
	ossb := (insideRadiusM + thicknessM) * math.Tan(theta*0.5)
	return 2.0*ossb - BendAllowance(angleDeg, insideRadiusM, thicknessM, kFactor)
}

// Unfold generates an exact 1:1 unfolded flat pattern with K-factor bend allowance,
// corner bend relief notches, and 3-2-1 datum tooling pin bores.
func Unfold(p PartSpec) FlatPattern {
	alloy := standards.LookupAlloy(p.MaterialSpec)
	t := p.ThicknessM
	if t <= 0 {
		t = 0.0016
	}

	// Accumulate top/bottom flange unfold allowances (symmetric top & bottom flange ribs/webs).
	topFlat, botFlat := 0.0, 0.0
	var bendLines []BendLine2D
	var reliefs [][4]float64

	yBotFlange := 0.0
	for i, b := range p.Bends {
		k := b.KFactor
		if k <= 0 {
			k = alloy.DefaultK
		}
		r := b.InsideRadiusM
		if r <= 0 {
			r = alloy.MinBendRatio * t
		}
		ba := BendAllowance(b.AngleDeg, r, t, k)
		flatAdd := (b.FlangeLengthM - (r + t)) + ba
		if flatAdd < 0 {
			flatAdd = b.FlangeLengthM
		}
		if i%2 == 0 {
			botFlat += flatAdd
			yBotFlange = botFlat
		} else {
			topFlat += flatAdd
		}
	}

	totalW := p.WebLengthM
	totalH := p.WebHeightM + botFlat + topFlat

	// Place bend lines along horizontal flange creases.
	if botFlat > 0 && len(p.Bends) >= 1 {
		b0 := p.Bends[0]
		bendLines = append(bendLines, BendLine2D{
			ID: b0.ID, A: math3d.Vec2{X: 0, Y: yBotFlange}, B: math3d.Vec2{X: totalW, Y: yBotFlange},
			Direction: b0.Direction, AngleDeg: b0.AngleDeg, RadiusM: b0.InsideRadiusM, KFactor: b0.KFactor,
		})
		if p.AddReliefs {
			rw := math.Max(t, 0.002)
			rd := math.Max(b0.InsideRadiusM+t, 0.005)
			reliefs = append(reliefs, [4]float64{0, yBotFlange - rw*0.5, rd, rw})
			reliefs = append(reliefs, [4]float64{totalW - rd, yBotFlange - rw*0.5, rd, rw})
		}
	}
	if topFlat > 0 && len(p.Bends) >= 2 {
		b1 := p.Bends[1]
		yTop := yBotFlange + p.WebHeightM
		bendLines = append(bendLines, BendLine2D{
			ID: b1.ID, A: math3d.Vec2{X: 0, Y: yTop}, B: math3d.Vec2{X: totalW, Y: yTop},
			Direction: b1.Direction, AngleDeg: b1.AngleDeg, RadiusM: b1.InsideRadiusM, KFactor: b1.KFactor,
		})
		if p.AddReliefs {
			rw := math.Max(t, 0.002)
			rd := math.Max(b1.InsideRadiusM+t, 0.005)
			reliefs = append(reliefs, [4]float64{0, yTop - rw*0.5, rd, rw})
			reliefs = append(reliefs, [4]float64{totalW - rd, yTop - rw*0.5, rd, rw})
		}
	}

	// Build strictly closed CCW outer contour.
	contour := []math3d.Vec2{
		{X: 0, Y: 0},
		{X: totalW, Y: 0},
		{X: totalW, Y: totalH},
		{X: 0, Y: totalH},
	}

	holes := make([]HoleFeature, 0, len(p.Holes)+2)
	for _, h := range p.Holes {
		hc := h
		hc.CenterM.Y += yBotFlange
		holes = append(holes, hc)
	}
	if p.AddToolingHoles && totalW > 0.06 && p.WebHeightM > 0.03 {
		holes = append(holes,
			HoleFeature{Kind: "TOOLING_321", CenterM: math3d.Vec2{X: 0.025, Y: yBotFlange + 0.5*p.WebHeightM}, DiameterM: 0.006, FitCallout: "H7"},
			HoleFeature{Kind: "TOOLING_321", CenterM: math3d.Vec2{X: totalW - 0.025, Y: yBotFlange + 0.5*p.WebHeightM}, DiameterM: 0.006, FitCallout: "H7"},
		)
	}

	return FlatPattern{
		PartNumber:    p.PartNumber,
		MaterialSpec:  p.MaterialSpec,
		ThicknessM:    t,
		OuterContour:  contour,
		BendLines:     bendLines,
		Holes:         holes,
		ReliefRects:   reliefs,
		FlatWidthM:    totalW,
		FlatHeightM:   totalH,
		GrainAngleDeg: p.GrainAngleDeg,
	}
}

// RenderToSheet draws a FlatPattern onto a SheetDocument at originMM and scale (1.0 for 1:1 CNC).
func RenderToSheet(doc *vector.SheetDocument, fp FlatPattern, originMM math3d.Vec2, scale float64) {
	s := 1000.0 * scale
	pts := make([]math3d.Vec2, len(fp.OuterContour))
	for i, p := range fp.OuterContour {
		pts[i] = math3d.Vec2{X: originMM.X + p.X*s, Y: originMM.Y + p.Y*s}
	}
	doc.AddPolyline(standards.LayerCutProfile1To1, pts, true)

	for _, bl := range fp.BendLines {
		doc.AddLine(standards.LayerBendLine, originMM.X+bl.A.X*s, originMM.Y+bl.A.Y*s, originMM.X+bl.B.X*s, originMM.Y+bl.B.Y*s)
	}
	for _, r := range fp.ReliefRects {
		doc.AddRect(standards.LayerBendRelief, originMM.X+r[0]*s, originMM.Y+r[1]*s, r[2]*s, r[3]*s)
	}
	for _, h := range fp.Holes {
		layer := standards.LayerCutProfile1To1
		if h.Kind == "TOOLING_321" {
			layer = standards.LayerToolingHole
		} else if h.Kind == "LIGHTENING_FLANGED" {
			layer = standards.LayerBendRelief
		}
		cx, cy, rad := originMM.X+h.CenterM.X*s, originMM.Y+h.CenterM.Y*s, 0.5*h.DiameterM*s
		doc.AddCircle(layer, cx, cy, rad)
		doc.AddLine(standards.LayerCenterline, cx-rad*1.3, cy, cx+rad*1.3, cy)
		doc.AddLine(standards.LayerCenterline, cx, cy-rad*1.3, cx, cy+rad*1.3)
	}
}

// NestedPlacement records one part's placement on a standard raw stock sheet.
type NestedPlacement struct {
	SheetIndex int         `json:"sheet_index"`
	PartNumber string      `json:"part_number"`
	OriginMM   math3d.Vec2 `json:"origin_mm"`
	WidthMM    float64     `json:"width_mm"`
	HeightMM   float64     `json:"height_mm"`
	Rotated90  bool        `json:"rotated_90"`
}

// NestResult summarizes deterministic 2D sheet nesting with kerf clearance and grain lock.
type NestResult struct {
	StockWidthMM   float64           `json:"stock_width_mm"`
	StockHeightMM  float64           `json:"stock_height_mm"`
	KerfMM         float64           `json:"kerf_mm"`
	SheetCount     int               `json:"sheet_count"`
	UtilizationPct float64           `json:"utilization_pct"`
	Placements     []NestedPlacement `json:"placements"`
}

// NestParts packs flat patterns onto standard aerospace stock sheets (e.g. 1219x2438mm)
// using deterministic shelf packing respecting kerf clearance, border trim, and grain lock.
func NestParts(parts []FlatPattern, stockWMM, stockHMM, kerfMM float64, lockGrain bool) NestResult {
	if stockWMM <= 0 {
		stockWMM = 2438.4
	}
	if stockHMM <= 0 {
		stockHMM = 1219.2
	}
	if kerfMM < 0 {
		kerfMM = 1.5
	}
	const margin = 12.7

	// Deterministic sort by descending height, then PartNumber.
	sorted := make([]FlatPattern, len(parts))
	copy(sorted, parts)
	sort.Slice(sorted, func(i, j int) bool {
		if math.Abs(sorted[i].FlatHeightM-sorted[j].FlatHeightM) > 1e-6 {
			return sorted[i].FlatHeightM > sorted[j].FlatHeightM
		}
		return sorted[i].PartNumber < sorted[j].PartNumber
	})

	sheetIdx := 0
	curX, curY, rowH := margin, margin, 0.0
	var placements []NestedPlacement
	usedArea := 0.0

	for _, p := range sorted {
		w := p.FlatWidthM * 1000.0
		h := p.FlatHeightM * 1000.0
		rot := false
		if !lockGrain && w > stockWMM-2*margin && h <= stockWMM-2*margin {
			w, h = h, w
			rot = true
		}
		if curX+w > stockWMM-margin {
			curX = margin
			curY += rowH + kerfMM
			rowH = 0
		}
		if curY+h > stockHMM-margin {
			sheetIdx++
			curX = margin
			curY = margin
			rowH = 0
		}
		placements = append(placements, NestedPlacement{
			SheetIndex: sheetIdx,
			PartNumber: p.PartNumber,
			OriginMM:   math3d.Vec2{X: curX, Y: curY},
			WidthMM:    w,
			HeightMM:   h,
			Rotated90:  rot,
		})
		usedArea += w * h
		curX += w + kerfMM
		if h > rowH {
			rowH = h
		}
	}

	sheets := sheetIdx + 1
	if len(placements) == 0 {
		sheets = 0
	}
	util := 0.0
	if sheets > 0 {
		util = 100.0 * usedArea / (float64(sheets) * stockWMM * stockHMM)
	}
	return NestResult{
		StockWidthMM:   stockWMM,
		StockHeightMM:  stockHMM,
		KerfMM:         kerfMM,
		SheetCount:     sheets,
		UtilizationPct: util,
		Placements:     placements,
	}
}

// ExportPartCNC1To1DXF returns a standalone 1:1 CNC cutting DXF for a single FlatPattern.
func ExportPartCNC1To1DXF(fp FlatPattern, revID, provHash string) ([]byte, error) {
	tb := standards.TitleBlockData{
		DrawingTitle:   fmt.Sprintf("1:1 CNC FLAT PATTERN - %s", fp.PartNumber),
		DrawingNumber:  "CNC-" + fp.PartNumber,
		PartNumber:     fp.PartNumber,
		Revision:       "A",
		ReleaseStatus:  standards.ReleaseProduction,
		ScaleLabel:     "1:1",
		Units:          standards.UnitsMM,
		MaterialSpec:   fp.MaterialSpec,
		SheetNumber:    1,
		TotalSheets:    1,
		RevisionID:     revID,
		ProvenanceHash: provHash,
		DFMSummary:     "1:1 CAM",
	}
	doc := &vector.SheetDocument{
		SheetID:    "CNC-" + fp.PartNumber,
		SheetSet:   4,
		Spec:       standards.SheetSpec{WidthMM: fp.FlatWidthM*1000.0 + 40, HeightMM: fp.FlatHeightM*1000.0 + 40},
		TitleBlock: tb,
	}
	RenderToSheet(doc, fp, math3d.Vec2{X: 20, Y: 20}, 1.0)
	return vector.ExportDXF(doc)
}
