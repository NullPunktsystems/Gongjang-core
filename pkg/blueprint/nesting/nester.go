package nesting

import (
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/compute"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// StockSheet specifies raw sheet stock dimensions and CAM clearance margins in millimeters.
type StockSheet struct {
	Name          string  `json:"name"`
	WidthMM       float64 `json:"width_mm"`
	HeightMM      float64 `json:"height_mm"`
	EdgeMarginMM  float64 `json:"edge_margin_mm"`
	PartSpacingMM float64 `json:"part_spacing_mm"`
	KerfMM        float64 `json:"kerf_mm"`
}

// StandardStockBalsa1000x100 returns a standard 1000x100 mm balsa sheet preset.
func StandardStockBalsa1000x100(kerfMM float64) StockSheet {
	if !isFinite(kerfMM) || kerfMM < 0 {
		kerfMM = 0.20
	}
	return StockSheet{
		Name:          "Balsa 1000x100 mm",
		WidthMM:       1000.0,
		HeightMM:      100.0,
		EdgeMarginMM:  3.0,
		PartSpacingMM: 2.0,
		KerfMM:        kerfMM,
	}
}

// StandardStockBirchPly600x300 returns a standard 600x300 mm birch plywood preset.
func StandardStockBirchPly600x300(kerfMM float64) StockSheet {
	if !isFinite(kerfMM) || kerfMM < 0 {
		kerfMM = 0.25
	}
	return StockSheet{
		Name:          "Birch Ply 600x300 mm",
		WidthMM:       600.0,
		HeightMM:      300.0,
		EdgeMarginMM:  4.0,
		PartSpacingMM: 2.5,
		KerfMM:        kerfMM,
	}
}

// PlacedPart2D holds the exact 1:1 millimeter placed geometry of one nested part instance.
type PlacedPart2D struct {
	SheetIndex     int             `json:"sheet_index"`
	PartID         string          `json:"part_id"`
	InstanceID     string          `json:"instance_id"`
	Label          string          `json:"label"`
	Kind           PartKind        `json:"kind"`
	GrainLock      GrainLock       `json:"grain_lock"`
	RotationDeg    float64         `json:"rotation_deg"`
	TranslationMM  math3d.Vec2     `json:"translation_mm"`
	CutOuter       []math3d.Vec2   `json:"cut_outer"`
	NominalOuter   []math3d.Vec2   `json:"nominal_outer"`
	Cutouts        [][]math3d.Vec2 `json:"cutouts,omitempty"`
	NominalCutouts [][]math3d.Vec2 `json:"nominal_cutouts,omitempty"`
	AABBMin        math3d.Vec2     `json:"aabb_min"`
	AABBMax        math3d.Vec2     `json:"aabb_max"`
	GrainDir       math3d.Vec2     `json:"grain_dir"`
	LabelPosMM     math3d.Vec2     `json:"label_pos_mm"`
	NetAreaMM2     float64         `json:"net_area_mm2"`
}

// NestedSheet groups all parts placed onto a single raw stock sheet.
type NestedSheet struct {
	Index          int            `json:"index"`
	Placements     []PlacedPart2D `json:"placements"`
	UsedAreaMM2    float64        `json:"used_area_mm2"`
	UtilizationPct float64        `json:"utilization_pct"`
}

// NestPlan summarizes a complete multi-sheet deterministic 2D nesting solution.
type NestPlan struct {
	Stock             StockSheet     `json:"stock"`
	Sheets            []NestedSheet  `json:"sheets"`
	Placements        []PlacedPart2D `json:"placements"`
	TotalPartAreaMM2  float64        `json:"total_part_area_mm2"`
	TotalSheetAreaMM2 float64        `json:"total_sheet_area_mm2"`
	UtilizationPct    float64        `json:"utilization_pct"`
}

type preparedInstance struct {
	part          KitPart2D
	instanceID    string
	nomOuter      []math3d.Vec2
	cutOuter      []math3d.Vec2
	nomHoles      [][]math3d.Vec2
	cutHoles      [][]math3d.Vec2
	netAreaMM2    float64
	bboxDiagMM    float64
	allowedAngles []float64
	variants      []orientedVariant
}

type orientedVariant struct {
	angleDeg   float64
	cutOuter   []math3d.Vec2
	cutEdges   []edge2DBox
	nomOuter   []math3d.Vec2
	cutHoles   [][]math3d.Vec2
	nomHoles   [][]math3d.Vec2
	widthMM    float64
	heightMM   float64
	grainDir   math3d.Vec2
	localLabel math3d.Vec2
}

// NestKitParts deterministically nests 2D kit parts onto standard or custom stock sheets
// respecting kerf offset (kerf_mm / 2), edge margin, part spacing, and grain-axis lock
// while guaranteeing zero part-to-part or sheet-boundary overlap.
func NestKitParts(parts []KitPart2D, stock StockSheet) (*NestPlan, error) {
	if !isFinite(stock.WidthMM) || !isFinite(stock.HeightMM) || stock.WidthMM <= 0 || stock.HeightMM <= 0 {
		return nil, fmt.Errorf("%w: width=%g height=%g", ErrInvalidStock, stock.WidthMM, stock.HeightMM)
	}
	if !isFinite(stock.EdgeMarginMM) || stock.EdgeMarginMM < 0 {
		return nil, fmt.Errorf("%w: invalid edge margin %g", ErrInvalidStock, stock.EdgeMarginMM)
	}
	if !isFinite(stock.PartSpacingMM) || stock.PartSpacingMM < 0 {
		return nil, fmt.Errorf("%w: invalid part spacing %g", ErrInvalidStock, stock.PartSpacingMM)
	}
	if !isFinite(stock.KerfMM) || stock.KerfMM < 0 {
		return nil, fmt.Errorf("%w: invalid kerf %g", ErrInvalidStock, stock.KerfMM)
	}
	usableW := stock.WidthMM - 2.0*stock.EdgeMarginMM
	usableH := stock.HeightMM - 2.0*stock.EdgeMarginMM
	if usableW <= 1.0 || usableH <= 1.0 {
		return nil, fmt.Errorf("%w: usable area (%g x %g mm) too small", ErrInvalidStock, usableW, usableH)
	}

	if len(parts) == 0 {
		return &NestPlan{Stock: stock}, nil
	}

	var instances []preparedInstance
	for pi, p := range parts {
		qty := p.Quantity
		if qty < 1 {
			qty = 1
		}
		nomOuter, cutOuter, nomHoles, cutHoles, err := PreparePartContours(p, stock.KerfMM)
		if err != nil {
			return nil, err
		}
		area := math.Abs(SignedPolygonArea2D(nomOuter))
		for _, h := range nomHoles {
			area -= math.Abs(SignedPolygonArea2D(h))
		}
		if area < 1e-3 {
			area = math.Abs(SignedPolygonArea2D(cutOuter))
		}
		minV, maxV := polygonAABB(cutOuter)
		diag := maxV.Sub(minV).Norm()
		angles := allowedRotations(p)

		id := p.ID
		if id == "" {
			id = fmt.Sprintf("PART_%02d", pi+1)
		}
		p.ID = id
		if p.Label == "" {
			p.Label = id
		}

		proto := preparedInstance{
			part:          p,
			nomOuter:      nomOuter,
			cutOuter:      cutOuter,
			nomHoles:      nomHoles,
			cutHoles:      cutHoles,
			netAreaMM2:    area,
			bboxDiagMM:    diag,
			allowedAngles: angles,
		}
		variants := buildVariants(proto, usableW, usableH)
		if len(variants) == 0 {
			return nil, fmt.Errorf("%w: part %q cannot fit inside %g x %g mm stock (grain_lock=%d)",
				ErrPartExceedsStock, p.ID, usableW, usableH, p.GrainLock)
		}
		proto.variants = variants

		for qi := range qty {
			instID := id
			if qty > 1 {
				instID = fmt.Sprintf("%s#%d", id, qi+1)
			}
			inst := proto
			inst.instanceID = instID
			instances = append(instances, inst)
		}
	}

	// Deterministic largest-first ordering (area descending, diagonal descending, instanceID ascending).
	sort.Slice(instances, func(i, j int) bool {
		if math.Abs(instances[i].netAreaMM2-instances[j].netAreaMM2) > 1e-4 {
			return instances[i].netAreaMM2 > instances[j].netAreaMM2
		}
		if math.Abs(instances[i].bboxDiagMM-instances[j].bboxDiagMM) > 1e-4 {
			return instances[i].bboxDiagMM > instances[j].bboxDiagMM
		}
		return instances[i].instanceID < instances[j].instanceID
	})

	var sheets [][]PlacedPart2D
	var sheetEdges [][][]edge2DBox
	for _, inst := range instances {
		variants := inst.variants

		placed := false
		for sIdx := range sheets {
			pl, plEdges, ok := findBestPlacementOnSheet(inst, variants, sheets[sIdx], sheetEdges[sIdx], sIdx, stock)
			if ok {
				sheets[sIdx] = append(sheets[sIdx], pl)
				sheetEdges[sIdx] = append(sheetEdges[sIdx], plEdges)
				placed = true
				break
			}
		}
		if !placed {
			newIdx := len(sheets)
			v0 := variants[0]
			origin := math3d.Vec2{X: stock.EdgeMarginMM, Y: stock.EdgeMarginMM}
			pl := instantiatePlacement(inst, v0, newIdx, origin)
			sheets = append(sheets, []PlacedPart2D{pl})
			sheetEdges = append(sheetEdges, [][]edge2DBox{buildEdgeBoxes(pl.CutOuter)})
		}
	}

	sheetArea := stock.WidthMM * stock.HeightMM
	plan := &NestPlan{
		Stock:  stock,
		Sheets: make([]NestedSheet, len(sheets)),
	}
	for sIdx, list := range sheets {
		var sUsed float64
		for _, pl := range list {
			sUsed += pl.NetAreaMM2
			plan.Placements = append(plan.Placements, pl)
		}
		plan.TotalPartAreaMM2 += sUsed
		plan.Sheets[sIdx] = NestedSheet{
			Index:          sIdx,
			Placements:     list,
			UsedAreaMM2:    sUsed,
			UtilizationPct: 100.0 * sUsed / sheetArea,
		}
	}
	plan.TotalSheetAreaMM2 = float64(len(sheets)) * sheetArea
	if plan.TotalSheetAreaMM2 > 0 {
		plan.UtilizationPct = 100.0 * plan.TotalPartAreaMM2 / plan.TotalSheetAreaMM2
	}

	if err := VerifyNestPlan(plan); err != nil {
		return nil, err
	}
	return plan, nil
}

func allowedRotations(p KitPart2D) []float64 {
	base := -p.GrainAxisDeg
	switch p.GrainLock {
	case GrainLock0:
		return []float64{base}
	case GrainLock0Or180:
		return []float64{base, base + 180.0}
	default:
		return []float64{base, base + 90.0, base + 180.0, base + 270.0}
	}
}

func buildVariants(inst preparedInstance, usableW, usableH float64) []orientedVariant {
	out := make([]orientedVariant, 0, len(inst.allowedAngles))
	for _, ang := range inst.allowedAngles {
		rad := ang * math.Pi / 180.0
		rotCut := rotateSlice2D(inst.cutOuter, rad)
		minV, maxV := polygonAABB(rotCut)
		w, h := maxV.X-minV.X, maxV.Y-minV.Y
		if w > usableW+1e-7 || h > usableH+1e-7 {
			continue
		}
		shift := math3d.Vec2{X: -minV.X, Y: -minV.Y}
		normCut := translateSlice2D(rotCut, shift)
		normNom := translateSlice2D(rotateSlice2D(inst.nomOuter, rad), shift)

		cHoles := make([][]math3d.Vec2, len(inst.cutHoles))
		for i, hole := range inst.cutHoles {
			cHoles[i] = translateSlice2D(rotateSlice2D(hole, rad), shift)
		}
		nHoles := make([][]math3d.Vec2, len(inst.nomHoles))
		for i, hole := range inst.nomHoles {
			nHoles[i] = translateSlice2D(rotateSlice2D(hole, rad), shift)
		}

		totalGrainRad := (inst.part.GrainAxisDeg + ang) * math.Pi / 180.0
		gDir := math3d.Vec2{X: math.Cos(totalGrainRad), Y: math.Sin(totalGrainRad)}
		out = append(out, orientedVariant{
			angleDeg:   ang,
			cutOuter:   normCut,
			cutEdges:   buildEdgeBoxes(normCut),
			nomOuter:   normNom,
			cutHoles:   cHoles,
			nomHoles:   nHoles,
			widthMM:    w,
			heightMM:   h,
			grainDir:   gDir,
			localLabel: interiorLabelPoint(normNom, nHoles),
		})
	}
	return out
}

func buildEdgeBoxes(poly []math3d.Vec2) []edge2DBox {
	n := len(poly)
	if n < 2 {
		return nil
	}
	edges := make([]edge2DBox, n)
	for i := 0; i < n; i++ {
		a := poly[i]
		b := poly[0]
		if i+1 < n {
			b = poly[i+1]
		}
		minX, maxX := a.X, b.X
		if minX > maxX {
			minX, maxX = maxX, minX
		}
		minY, maxY := a.Y, b.Y
		if minY > maxY {
			minY, maxY = maxY, minY
		}
		edges[i] = edge2DBox{a: a, b: b, minX: minX, maxX: maxX, minY: minY, maxY: maxY}
	}
	return edges
}

func findBestPlacementOnSheet(
	inst preparedInstance,
	variants []orientedVariant,
	existing []PlacedPart2D,
	existingEdges [][]edge2DBox,
	sheetIdx int,
	stock StockSheet,
) (PlacedPart2D, []edge2DBox, bool) {
	xLimit := stock.WidthMM - stock.EdgeMarginMM
	yLimit := stock.HeightMM - stock.EdgeMarginMM
	sp := stock.PartSpacingMM

	xs := make([]float64, 0, 1+3*len(existing))
	ys := make([]float64, 0, 1+3*len(existing))
	xs = append(xs, stock.EdgeMarginMM)
	ys = append(ys, stock.EdgeMarginMM)
	for i := range existing {
		ex := &existing[i]
		xs = append(xs, ex.AABBMin.X, ex.AABBMax.X+sp, ex.AABBMin.X+0.5*(ex.AABBMax.X-ex.AABBMin.X))
		ys = append(ys, ex.AABBMin.Y, ex.AABBMax.Y+sp, ex.AABBMin.Y+0.5*(ex.AABBMax.Y-ex.AABBMin.Y))
	}
	xs = dedupSortedCoords(xs, stock.EdgeMarginMM, xLimit)
	ys = dedupSortedCoords(ys, stock.EdgeMarginMM, yLimit)

	var bestVariantIdx int
	var bestOrigin math3d.Vec2
	bestScore := math.Inf(1)
	found := false

	type variantBest struct {
		found  bool
		score  float64
		origin math3d.Vec2
	}
	var vResultsStack [4]variantBest
	var vResults []variantBest
	if len(variants) <= len(vResultsStack) {
		vResults = vResultsStack[:len(variants)]
	} else {
		vResults = make([]variantBest, len(variants))
	}

	evalVariant := func(vi int) {
		v := &variants[vi]
		maxOriginX := xLimit - v.widthMM
		maxOriginY := yLimit - v.heightMM
		if maxOriginX < stock.EdgeMarginMM-1e-7 || maxOriginY < stock.EdgeMarginMM-1e-7 {
			return
		}

		tightObstacles := make([]int, 0, len(existing))
		candXs := make([]float64, 0, len(xs)+len(existing))

		// Include right-aligned and NFP-tight X probes for tapered profiles and ribs.
		candXs = append(candXs, xs...)
		for i := range existing {
			if rx := existing[i].AABBMax.X - v.widthMM; rx >= stock.EdgeMarginMM && rx <= maxOriginX {
				candXs = append(candXs, rx)
			}
		}
		candXs = dedupSortedCoords(candXs, stock.EdgeMarginMM, maxOriginX+1e-7)

		localBest := math.Inf(1)
		localFound := false
		var localOrigin math3d.Vec2

		for _, ox := range candXs {
			if ox > maxOriginX+1e-7 {
				continue
			}
			clampedX := math.Min(ox, maxOriginX)
			if clampedX+1.35*stock.EdgeMarginMM >= localBest {
				break
			}
			for _, oy := range ys {
				if oy > maxOriginY+1e-7 {
					continue
				}
				clampedY := math.Min(oy, maxOriginY)
				score := clampedX + 1.35*clampedY
				if score >= localBest {
					break
				}

				origin := math3d.Vec2{X: clampedX, Y: clampedY}
				minA := origin
				maxA := math3d.Vec2{X: origin.X + v.widthMM, Y: origin.Y + v.heightMM}

				aabbClear := true
				tightObstacles = tightObstacles[:0]
				for idx := range existing {
					ex := &existing[idx]
					if maxA.X+sp <= ex.AABBMin.X+1e-7 || ex.AABBMax.X+sp <= minA.X+1e-7 ||
						maxA.Y+sp <= ex.AABBMin.Y+1e-7 || ex.AABBMax.Y+sp <= minA.Y+1e-7 {
						continue
					}
					tightObstacles = append(tightObstacles, idx)
					if minA.X < ex.AABBMin.X+0.1 && maxA.X > ex.AABBMax.X-0.1 &&
						minA.Y < ex.AABBMin.Y+0.1 && maxA.Y > ex.AABBMax.Y-0.1 {
						aabbClear = false
						break
					}
				}
				if !aabbClear {
					continue
				}

				collision := false
				for _, idx := range tightObstacles {
					ex := &existing[idx]
					if polygonsOverlapOrTooCloseOffset(
						v.cutOuter, v.cutEdges, origin, minA, maxA,
						ex.CutOuter, existingEdges[idx], ex.AABBMin, ex.AABBMax, sp,
					) {
						collision = true
						break
					}
				}
				if !collision {
					localBest = score
					localOrigin = origin
					localFound = true
					break
				}
			}
		}
		vResults[vi] = variantBest{found: localFound, score: localBest, origin: localOrigin}
	}

	if len(variants) > 1 && len(existing) >= 4 {
		compute.RunIndexedParallel(len(variants), len(variants), evalVariant)
	} else {
		for vi := range variants {
			evalVariant(vi)
		}
	}

	for vi, vr := range vResults {
		if vr.found && vr.score < bestScore {
			bestScore = vr.score
			bestVariantIdx = vi
			bestOrigin = vr.origin
			found = true
		}
	}
	if !found {
		return PlacedPart2D{}, nil, false
	}
	pl := instantiatePlacement(inst, variants[bestVariantIdx], sheetIdx, bestOrigin)
	return pl, buildEdgeBoxes(pl.CutOuter), true
}

// polygonsOverlapOrTooCloseOffset performs zero-allocation exact polygon overlap
// and minimum clearance checking using precomputed edge bounding boxes and an
// on-the-fly translation offset for polygon A.
func polygonsOverlapOrTooCloseOffset(
	polyA []math3d.Vec2, edgesA []edge2DBox, offA, minA, maxA math3d.Vec2,
	polyB []math3d.Vec2, edgesB []edge2DBox, minB, maxB math3d.Vec2,
	minClearanceMM float64,
) bool {
	if maxA.X+minClearanceMM < minB.X || maxB.X+minClearanceMM < minA.X ||
		maxA.Y+minClearanceMM < minB.Y || maxB.Y+minClearanceMM < minA.Y {
		return false
	}

	ixMin := math.Max(minA.X, minB.X) - minClearanceMM
	ixMax := math.Min(maxA.X, maxB.X) + minClearanceMM
	iyMin := math.Max(minA.Y, minB.Y) - minClearanceMM
	iyMax := math.Min(maxA.Y, maxB.Y) + minClearanceMM
	minDistSq := minClearanceMM * minClearanceMM

	ox, oy := offA.X, offA.Y
	for i := range edgesA {
		ea := &edgesA[i]
		aMaxX := ea.maxX + ox
		if aMaxX < ixMin {
			continue
		}
		aMinX := ea.minX + ox
		if aMinX > ixMax {
			continue
		}
		aMaxY := ea.maxY + oy
		if aMaxY < iyMin {
			continue
		}
		aMinY := ea.minY + oy
		if aMinY > iyMax {
			continue
		}
		a0 := math3d.Vec2{X: ea.a.X + ox, Y: ea.a.Y + oy}
		a1 := math3d.Vec2{X: ea.b.X + ox, Y: ea.b.Y + oy}
		for j := range edgesB {
			eb := &edgesB[j]
			if eb.maxX < ixMin || eb.minX > ixMax || eb.maxY < iyMin || eb.minY > iyMax {
				continue
			}
			if aMaxX+minClearanceMM < eb.minX || eb.maxX+minClearanceMM < aMinX ||
				aMaxY+minClearanceMM < eb.minY || eb.maxY+minClearanceMM < aMinY {
				continue
			}
			if segmentsIntersect2D(a0, a1, eb.a, eb.b) {
				return true
			}
			if minDistSq > 0 && segmentDistanceSq2D(a0, a1, eb.a, eb.b) < minDistSq-1e-9 {
				return true
			}
		}
	}

	pA0 := math3d.Vec2{X: polyA[0].X + ox, Y: polyA[0].Y + oy}
	if PointInPolygon2D(pA0, polyB) {
		return true
	}
	pB0Local := math3d.Vec2{X: polyB[0].X - ox, Y: polyB[0].Y - oy}
	if PointInPolygon2D(pB0Local, polyA) {
		return true
	}
	return false
}

func instantiatePlacement(inst preparedInstance, v orientedVariant, sheetIdx int, origin math3d.Vec2) PlacedPart2D {
	cutOuter := translateSlice2D(v.cutOuter, origin)
	nomOuter := translateSlice2D(v.nomOuter, origin)
	cutHoles := make([][]math3d.Vec2, len(v.cutHoles))
	for i, h := range v.cutHoles {
		cutHoles[i] = translateSlice2D(h, origin)
	}
	nomHoles := make([][]math3d.Vec2, len(v.nomHoles))
	for i, h := range v.nomHoles {
		nomHoles[i] = translateSlice2D(h, origin)
	}
	minV, maxV := polygonAABB(cutOuter)
	return PlacedPart2D{
		SheetIndex:     sheetIdx,
		PartID:         inst.part.ID,
		InstanceID:     inst.instanceID,
		Label:          inst.part.Label,
		Kind:           inst.part.Kind,
		GrainLock:      inst.part.GrainLock,
		RotationDeg:    v.angleDeg,
		TranslationMM:  origin,
		CutOuter:       cutOuter,
		NominalOuter:   nomOuter,
		Cutouts:        cutHoles,
		NominalCutouts: nomHoles,
		AABBMin:        minV,
		AABBMax:        maxV,
		GrainDir:       v.grainDir,
		LabelPosMM:     v.localLabel.Add(origin),
		NetAreaMM2:     inst.netAreaMM2,
	}
}

// VerifyNestPlan independently audits a NestPlan for sheet-margin containment,
// grain-axis compliance, finite coordinates, and pairwise polygon non-overlap.
func VerifyNestPlan(plan *NestPlan) error {
	if plan == nil {
		return fmt.Errorf("%w: nil NestPlan", ErrOverlapDetected)
	}
	const eps = 1e-4
	minBoundX := plan.Stock.EdgeMarginMM - eps
	minBoundY := plan.Stock.EdgeMarginMM - eps
	maxBoundX := plan.Stock.WidthMM - plan.Stock.EdgeMarginMM + eps
	maxBoundY := plan.Stock.HeightMM - plan.Stock.EdgeMarginMM + eps

	for _, sheet := range plan.Sheets {
		pls := sheet.Placements
		for i := range pls {
			p := pls[i]
			for _, pt := range p.CutOuter {
				if !isFiniteVec2(pt) {
					return fmt.Errorf("%w: non-finite vertex in %q", ErrOverlapDetected, p.InstanceID)
				}
				if pt.X < minBoundX || pt.X > maxBoundX || pt.Y < minBoundY || pt.Y > maxBoundY {
					return fmt.Errorf("%w: %q vertex (%.3f, %.3f) escapes sheet bounds [%.3f..%.3f, %.3f..%.3f]",
						ErrOverlapDetected, p.InstanceID, pt.X, pt.Y, minBoundX, maxBoundX, minBoundY, maxBoundY)
				}
			}
			switch p.GrainLock {
			case GrainLock0:
				if p.GrainDir.X < 1.0-1e-6 || math.Abs(p.GrainDir.Y) > 1e-6 {
					return fmt.Errorf("%w: %q violated 0-deg grain lock (dir=%v)", ErrOverlapDetected, p.InstanceID, p.GrainDir)
				}
			case GrainLock0Or180:
				if math.Abs(p.GrainDir.Y) > 1e-6 || math.Abs(math.Abs(p.GrainDir.X)-1.0) > 1e-6 {
					return fmt.Errorf("%w: %q violated 0/180-deg grain lock (dir=%v)", ErrOverlapDetected, p.InstanceID, p.GrainDir)
				}
			}
			for j := i + 1; j < len(pls); j++ {
				q := pls[j]
				if PolygonsOverlapOrTooClose(p.CutOuter, q.CutOuter, plan.Stock.PartSpacingMM-1e-4) {
					return fmt.Errorf("%w: parts %q and %q overlap or violate %.3f mm spacing on sheet %d",
						ErrOverlapDetected, p.InstanceID, q.InstanceID, plan.Stock.PartSpacingMM, sheet.Index)
				}
			}
		}
	}
	return nil
}

// PolygonsOverlapOrTooClose reports true if closed 2D polygons polyA and polyB
// intersect, contain one another, or come closer than minClearanceMM.
func PolygonsOverlapOrTooClose(polyA, polyB []math3d.Vec2, minClearanceMM float64) bool {
	if len(polyA) < 3 || len(polyB) < 3 {
		return false
	}
	if minClearanceMM < 0 {
		minClearanceMM = 0
	}
	minA, maxA := polygonAABB(polyA)
	minB, maxB := polygonAABB(polyB)
	var scratch polyOverlapScratch
	return polygonsOverlapOrTooCloseWithAABB(polyA, minA, maxA, polyB, minB, maxB, minClearanceMM, &scratch)
}

type edge2DBox struct {
	a, b                   math3d.Vec2
	minX, maxX, minY, maxY float64
}

type polyOverlapScratch struct {
	activeA []edge2DBox
	activeB []edge2DBox
}

func polygonsOverlapOrTooCloseWithAABB(
	polyA []math3d.Vec2, minA, maxA math3d.Vec2,
	polyB []math3d.Vec2, minB, maxB math3d.Vec2,
	minClearanceMM float64,
	scratch *polyOverlapScratch,
) bool {
	if maxA.X+minClearanceMM < minB.X || maxB.X+minClearanceMM < minA.X ||
		maxA.Y+minClearanceMM < minB.Y || maxB.Y+minClearanceMM < minA.Y {
		return false
	}

	ixMin := math.Max(minA.X, minB.X) - minClearanceMM
	ixMax := math.Min(maxA.X, maxB.X) + minClearanceMM
	iyMin := math.Max(minA.Y, minB.Y) - minClearanceMM
	iyMax := math.Min(maxA.Y, maxB.Y) + minClearanceMM

	na, nb := len(polyA), len(polyB)
	activeA := scratch.activeA[:0]
	for i := range na {
		a0 := polyA[i]
		a1 := polyA[0]
		if i+1 < na {
			a1 = polyA[i+1]
		}
		aMinX, aMaxX := a0.X, a1.X
		if aMinX > aMaxX {
			aMinX, aMaxX = aMaxX, aMinX
		}
		if aMaxX < ixMin || aMinX > ixMax {
			continue
		}
		aMinY, aMaxY := a0.Y, a1.Y
		if aMinY > aMaxY {
			aMinY, aMaxY = aMaxY, aMinY
		}
		if aMaxY < iyMin || aMinY > iyMax {
			continue
		}
		activeA = append(activeA, edge2DBox{a: a0, b: a1, minX: aMinX, maxX: aMaxX, minY: aMinY, maxY: aMaxY})
	}
	scratch.activeA = activeA

	if len(activeA) > 0 {
		activeB := scratch.activeB[:0]
		for j := range nb {
			b0 := polyB[j]
			b1 := polyB[0]
			if j+1 < nb {
				b1 = polyB[j+1]
			}
			bMinX, bMaxX := b0.X, b1.X
			if bMinX > bMaxX {
				bMinX, bMaxX = bMaxX, bMinX
			}
			if bMaxX < ixMin || bMinX > ixMax {
				continue
			}
			bMinY, bMaxY := b0.Y, b1.Y
			if bMinY > bMaxY {
				bMinY, bMaxY = bMaxY, bMinY
			}
			if bMaxY < iyMin || bMinY > iyMax {
				continue
			}
			activeB = append(activeB, edge2DBox{a: b0, b: b1, minX: bMinX, maxX: bMaxX, minY: bMinY, maxY: bMaxY})
		}
		scratch.activeB = activeB

		minDistSq := minClearanceMM * minClearanceMM
		for i := range activeA {
			ea := &activeA[i]
			for j := range activeB {
				eb := &activeB[j]
				if ea.maxX+minClearanceMM < eb.minX || eb.maxX+minClearanceMM < ea.minX ||
					ea.maxY+minClearanceMM < eb.minY || eb.maxY+minClearanceMM < ea.minY {
					continue
				}
				if segmentsIntersect2D(ea.a, ea.b, eb.a, eb.b) {
					return true
				}
				if minDistSq > 0 && segmentDistanceSq2D(ea.a, ea.b, eb.a, eb.b) < minDistSq-1e-9 {
					return true
				}
			}
		}
	}
	if PointInPolygon2D(polyA[0], polyB) || PointInPolygon2D(polyB[0], polyA) {
		return true
	}
	return false
}

// PointInPolygon2D tests whether pt lies inside or on the boundary of poly.
func PointInPolygon2D(pt math3d.Vec2, poly []math3d.Vec2) bool {
	inside := false
	n := len(poly)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		pi, pj := poly[i], poly[j]
		if pointSegmentDistanceSq2D(pt, pi, pj) <= 1e-12 {
			return true
		}
		intersect := ((pi.Y > pt.Y) != (pj.Y > pt.Y)) &&
			(pt.X < (pj.X-pi.X)*(pt.Y-pi.Y)/(pj.Y-pi.Y)+pi.X)
		if intersect {
			inside = !inside
		}
	}
	return inside
}

func segmentsIntersect2D(a0, a1, b0, b1 math3d.Vec2) bool {
	o1 := orient2D(a0, a1, b0)
	o2 := orient2D(a0, a1, b1)
	o3 := orient2D(b0, b1, a0)
	o4 := orient2D(b0, b1, a1)
	const eps = 1e-9
	if ((o1 > eps && o2 < -eps) || (o1 < -eps && o2 > eps)) &&
		((o3 > eps && o4 < -eps) || (o3 < -eps && o4 > eps)) {
		return true
	}
	if math.Abs(o1) <= eps && onSegment2D(a0, b0, a1) {
		return true
	}
	if math.Abs(o2) <= eps && onSegment2D(a0, b1, a1) {
		return true
	}
	if math.Abs(o3) <= eps && onSegment2D(b0, a0, b1) {
		return true
	}
	if math.Abs(o4) <= eps && onSegment2D(b0, a1, b1) {
		return true
	}
	return false
}

func orient2D(a, b, c math3d.Vec2) float64 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func onSegment2D(a, p, b math3d.Vec2) bool {
	const eps = 1e-7
	return p.X >= math.Min(a.X, b.X)-eps && p.X <= math.Max(a.X, b.X)+eps &&
		p.Y >= math.Min(a.Y, b.Y)-eps && p.Y <= math.Max(a.Y, b.Y)+eps
}

func segmentDistanceSq2D(a0, a1, b0, b1 math3d.Vec2) float64 {
	d1 := pointSegmentDistanceSq2D(a0, b0, b1)
	d2 := pointSegmentDistanceSq2D(a1, b0, b1)
	d3 := pointSegmentDistanceSq2D(b0, a0, a1)
	d4 := pointSegmentDistanceSq2D(b1, a0, a1)
	return math.Min(math.Min(d1, d2), math.Min(d3, d4))
}

func pointSegmentDistanceSq2D(p, a, b math3d.Vec2) float64 {
	ab := b.Sub(a)
	lenSq := ab.Dot(ab)
	if lenSq <= 1e-16 {
		d := p.Sub(a)
		return d.Dot(d)
	}
	t := clampFloat(p.Sub(a).Dot(ab)/lenSq, 0, 1)
	proj := a.Add(ab.Scale(t))
	d := p.Sub(proj)
	return d.Dot(d)
}

func polygonAABB(pts []math3d.Vec2) (math3d.Vec2, math3d.Vec2) {
	if len(pts) == 0 {
		return math3d.Vec2{}, math3d.Vec2{}
	}
	minV, maxV := pts[0], pts[0]
	for _, p := range pts[1:] {
		if p.X < minV.X {
			minV.X = p.X
		}
		if p.Y < minV.Y {
			minV.Y = p.Y
		}
		if p.X > maxV.X {
			maxV.X = p.X
		}
		if p.Y > maxV.Y {
			maxV.Y = p.Y
		}
	}
	return minV, maxV
}

func rotateSlice2D(pts []math3d.Vec2, rad float64) []math3d.Vec2 {
	s, c := math.Sincos(rad)
	out := make([]math3d.Vec2, len(pts))
	for i, p := range pts {
		out[i] = math3d.Vec2{X: p.X*c - p.Y*s, Y: p.X*s + p.Y*c}
	}
	return out
}

func translateSlice2D(pts []math3d.Vec2, delta math3d.Vec2) []math3d.Vec2 {
	out := make([]math3d.Vec2, len(pts))
	for i, p := range pts {
		out[i] = p.Add(delta)
	}
	return out
}

func dedupSortedCoords(vals []float64, lo, hi float64) []float64 {
	sort.Float64s(vals)
	out := make([]float64, 0, len(vals))
	for _, v := range vals {
		if v < lo-1e-7 || v > hi+1e-7 {
			continue
		}
		cv := clampFloat(v, lo, hi)
		if len(out) == 0 || math.Abs(cv-out[len(out)-1]) > 0.05 {
			out = append(out, cv)
		}
	}
	return out
}

func interiorLabelPoint(outer []math3d.Vec2, holes [][]math3d.Vec2) math3d.Vec2 {
	minV, maxV := polygonAABB(outer)
	for _, xFrac := range []float64{0.32, 0.50, 0.22, 0.68} {
		x := minV.X + xFrac*(maxV.X-minV.X)
		yLo, yHi, ok := verticalSliceSpan(outer, x)
		if !ok {
			continue
		}
		cand := math3d.Vec2{X: x, Y: 0.5 * (yLo + yHi)}
		inHole := false
		for _, h := range holes {
			if PointInPolygon2D(cand, h) {
				inHole = true
				break
			}
		}
		if !inHole && PointInPolygon2D(cand, outer) {
			return cand
		}
	}
	return math3d.Vec2{X: 0.5 * (minV.X + maxV.X), Y: 0.5 * (minV.Y + maxV.Y)}
}
