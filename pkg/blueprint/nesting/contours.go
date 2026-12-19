package nesting

import (
	"fmt"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// inward kerf-compensated internal holes.
func PreparePartContours(p KitPart2D, kerfMM float64) (nomOuter, cutOuter []math3d.Vec2, nomHoles, cutHoles [][]math3d.Vec2, err error) {
	if len(p.OuterLoop) < 3 {
		return nil, nil, nil, nil, fmt.Errorf("%w: %q outer loop has < 3 vertices", ErrInvalidPart, p.ID)
	}
	for _, pt := range p.OuterLoop {
		if !isFiniteVec2(pt) {
			return nil, nil, nil, nil, fmt.Errorf("%w: %q contains non-finite vertex", ErrInvalidPart, p.ID)
		}
	}
	baseOuter := ensureCCW(cleanLoop2D(p.OuterLoop))
	if math.Abs(SignedPolygonArea2D(baseOuter)) < 1e-3 {
		return nil, nil, nil, nil, fmt.Errorf("%w: %q has zero polygon area", ErrInvalidPart, p.ID)
	}

	baseHoles := make([][]math3d.Vec2, 0, len(p.Cutouts))
	for _, h := range p.Cutouts {
		ch := ensureCCW(cleanLoop2D(h))
		if len(ch) >= 3 && SignedPolygonArea2D(ch) > 1e-3 {
			baseHoles = append(baseHoles, ch)
		}
	}

	nomOuter, nomHoles = ApplyTabSlots(baseOuter, baseHoles, p.TabSlots)
	halfKerf := 0.0
	if isFinite(kerfMM) && kerfMM > 0 {
		halfKerf = 0.5 * kerfMM
	}
	if halfKerf > 1e-6 {
		cutOuter = OffsetPolygonCCW(nomOuter, halfKerf)
		cutHoles = make([][]math3d.Vec2, 0, len(nomHoles))
		for _, h := range nomHoles {
			shrunk := OffsetPolygonCCW(h, -halfKerf)
			if len(shrunk) >= 3 && SignedPolygonArea2D(shrunk) > 1e-3 {
				cutHoles = append(cutHoles, shrunk)
			} else {
				cutHoles = append(cutHoles, h)
			}
		}
	} else {
		cutOuter = cloneVec2Slice(nomOuter)
		cutHoles = make([][]math3d.Vec2, len(nomHoles))
		for i := range nomHoles {
			cutHoles[i] = cloneVec2Slice(nomHoles[i])
		}
	}
	return nomOuter, cutOuter, nomHoles, cutHoles, nil
}

// ApplyTabSlots splices perimeter slots or mating tabs into outer
// and inserts interior cutouts when they fit cleanly inside the part envelope.
func ApplyTabSlots(outer []math3d.Vec2, cutouts [][]math3d.Vec2, specs []TabSlotSpec) ([]math3d.Vec2, [][]math3d.Vec2) {
	curOuter := ensureCCW(cloneVec2Slice(outer))
	outHoles := make([][]math3d.Vec2, len(cutouts))
	for i := range cutouts {
		outHoles[i] = ensureCCW(cloneVec2Slice(cutouts[i]))
	}
	if len(specs) == 0 {
		return curOuter, outHoles
	}

	minV, maxV := polygonAABB(curOuter)
	spanX := maxV.X - minV.X
	if spanX < 5.0 {
		return curOuter, outHoles
	}

	// Sort perimeter features so splicing does not collide on adjacent segments.
	ordered := make([]TabSlotSpec, len(specs))
	copy(ordered, specs)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].PosFrac < ordered[j].PosFrac
	})

	for _, sp := range ordered {
		if !isFinite(sp.WidthMM) || !isFinite(sp.DepthMM) || sp.WidthMM <= 0.2 || sp.DepthMM <= 0.2 {
			continue
		}
		frac := clampFloat(sp.PosFrac, 0.08, 0.92)
		xTarget := minV.X + frac*spanX

		if sp.Kind == InteriorCutout {
			yLo, yHi, ok := verticalSliceSpan(curOuter, xTarget)
			if !ok || (yHi-yLo) < sp.DepthMM+2.4 {
				continue
			}
			yc := 0.5 * (yLo + yHi)
			hw, hd := 0.5*sp.WidthMM, 0.5*sp.DepthMM
			rect := []math3d.Vec2{
				{X: xTarget - hw, Y: yc - hd},
				{X: xTarget + hw, Y: yc - hd},
				{X: xTarget + hw, Y: yc + hd},
				{X: xTarget - hw, Y: yc + hd},
			}
			if allPointsStrictlyInside(rect, curOuter) {
				outHoles = append(outHoles, rect)
			}
			continue
		}

		curOuter = spliceEdgeFeature(curOuter, xTarget, sp)
	}
	return ensureCCW(cleanLoop2D(curOuter)), outHoles
}

func spliceEdgeFeature(loop []math3d.Vec2, xTarget float64, sp TabSlotSpec) []math3d.Vec2 {
	n := len(loop)
	bestIdx := -1
	bestY := 0.0
	var bestHit math3d.Vec2

	for i := range n {
		a := loop[i]
		b := loop[(i+1)%n]
		xMin, xMax := math.Min(a.X, b.X), math.Max(a.X, b.X)
		if xTarget < xMin+1e-6 || xTarget > xMax-1e-6 || math.Abs(b.X-a.X) < 1e-6 {
			continue
		}
		t := (xTarget - a.X) / (b.X - a.X)
		if t <= 0.05 || t >= 0.95 {
			continue
		}
		y := a.Y + t*(b.Y-a.Y)
		segLen := b.Sub(a).Norm()
		if segLen < sp.WidthMM*1.15 {
			// Still allow splicing across a single straight edge or pick best Y extreme;
			// if finely tessellated profile segment is shorter than WidthMM, span multiple vertices below.
		}
		if bestIdx == -1 || (sp.UpperEdge && y > bestY) || (!sp.UpperEdge && y < bestY) {
			bestIdx = i
			bestY = y
			bestHit = math3d.Vec2{X: xTarget, Y: y}
		}
	}
	if bestIdx < 0 {
		return loop
	}

	// Walk backward and forward along the contour from bestHit by WidthMM/2.
	halfW := 0.5 * sp.WidthMM
	xL, xR := xTarget-halfW, xTarget+halfW
	yLo, yHi, ok := verticalSliceSpan(loop, xTarget)
	if ok && sp.Kind == SlotNotch && (yHi-yLo) < sp.DepthMM*2.2 {
		return loop
	}

	// Find contour interval spanning [xL, xR] on the matching upper or lower branch.
	// On a CCW contour:
	// - Lower surface runs left-to-right (increasing X, outward normal -Y).
	// - Upper surface runs right-to-left (decreasing X, outward normal +Y).
	startEdge, startPt, okS := findBranchX(loop, sp.UpperEdge, sp.UpperEdge, xL, xR)
	endEdge, endPt, okE := findBranchX(loop, sp.UpperEdge, !sp.UpperEdge, xL, xR)
	if !okS || !okE {
		_ = bestHit
		return loop
	}

	tangent := endPt.Sub(startPt)
	tLen := tangent.Norm()
	if tLen < 0.2 {
		return loop
	}
	tUnit := tangent.Scale(1.0 / tLen)
	// For a CCW polygon, outward unit normal of directed edge startPt -> endPt is (tUnit.Y, -tUnit.X).
	outNormal := math3d.Vec2{X: tUnit.Y, Y: -tUnit.X}
	dir := outNormal // TabProjection projects outward
	if sp.Kind == SlotNotch {
		dir = outNormal.Scale(-1.0) // SlotNotch cuts inward
	}
	p1 := startPt.Add(dir.Scale(sp.DepthMM))
	p2 := endPt.Add(dir.Scale(sp.DepthMM))

	rebuilt := make([]math3d.Vec2, 0, n+4)
	for i := 0; i <= startEdge; i++ {
		rebuilt = append(rebuilt, loop[i])
	}
	rebuilt = append(rebuilt, startPt, p1, p2, endPt)
	if endEdge >= startEdge {
		for i := endEdge + 1; i < n; i++ {
			rebuilt = append(rebuilt, loop[i])
		}
	}
	return rebuilt
}

// findBranchX locates either the entry or exit intersection along the upper (right-to-left)
// or lower (left-to-right) CCW contour branch at xL / xR.
func findBranchX(loop []math3d.Vec2, upper bool, wantRightX bool, xL, xR float64) (int, math3d.Vec2, bool) {
	targetX := xL
	if wantRightX {
		targetX = xR
	}
	n := len(loop)
	bestIdx := -1
	bestY := 0.0
	var bestPt math3d.Vec2
	for i := range n {
		a := loop[i]
		b := loop[(i+1)%n]
		if upper && b.X >= a.X-1e-9 {
			continue
		}
		if !upper && b.X <= a.X+1e-9 {
			continue
		}
		xMin, xMax := math.Min(a.X, b.X), math.Max(a.X, b.X)
		if targetX < xMin-1e-7 || targetX > xMax+1e-7 {
			continue
		}
		t := clampFloat((targetX-a.X)/(b.X-a.X), 0, 1)
		pt := math3d.Vec2{X: targetX, Y: a.Y + t*(b.Y-a.Y)}
		if bestIdx == -1 || (upper && pt.Y > bestY) || (!upper && pt.Y < bestY) {
			bestIdx = i
			bestY = pt.Y
			bestPt = pt
		}
	}
	return bestIdx, bestPt, bestIdx >= 0
}

// OffsetPolygonCCW offsets a CCW 2D polygon outward by deltaMM (or inward when deltaMM < 0)
// using mitered edge normals with automatic bevel clamping at acute corners.
func OffsetPolygonCCW(loop []math3d.Vec2, deltaMM float64) []math3d.Vec2 {
	pts := ensureCCW(cleanLoop2D(loop))
	n := len(pts)
	if n < 3 || math.Abs(deltaMM) < 1e-9 {
		return pts
	}
	const miterLimit = 2.4
	absDelta := math.Abs(deltaMM)
	out := make([]math3d.Vec2, 0, n*2)

	for i := range n {
		prev := pts[(i+n-1)%n]
		cur := pts[i]
		next := pts[(i+1)%n]

		e0 := cur.Sub(prev)
		e1 := next.Sub(cur)
		l0, l1 := e0.Norm(), e1.Norm()
		if l0 < 1e-8 || l1 < 1e-8 {
			out = append(out, cur)
			continue
		}
		t0 := e0.Scale(1.0 / l0)
		t1 := e1.Scale(1.0 / l1)
		// Outward normals for CCW polygon: (ty, -tx)
		n0 := math3d.Vec2{X: t0.Y, Y: -t0.X}
		n1 := math3d.Vec2{X: t1.Y, Y: -t1.X}

		bis := n0.Add(n1)
		bLen := bis.Norm()
		cross := t0.X*t1.Y - t0.Y*t1.X
		isConvexOutward := (deltaMM > 0 && cross < -1e-6) || (deltaMM < 0 && cross > 1e-6)

		if bLen < 1e-5 {
			out = append(out, cur.Add(n0.Scale(deltaMM)), cur.Add(n1.Scale(deltaMM)))
			continue
		}
		bUnit := bis.Scale(1.0 / bLen)
		denom := bUnit.Dot(n0)
		if math.Abs(denom) < 1e-4 {
			out = append(out, cur.Add(n0.Scale(deltaMM)), cur.Add(n1.Scale(deltaMM)))
			continue
		}
		miterDist := deltaMM / denom
		if math.Abs(miterDist) > miterLimit*absDelta && isConvexOutward {
			// Bevel acute outer corner so sharp trailing edges never spike.
			out = append(out, cur.Add(n0.Scale(deltaMM)), cur.Add(n1.Scale(deltaMM)))
		} else {
			clamped := clampFloat(miterDist, -miterLimit*absDelta, miterLimit*absDelta)
			out = append(out, cur.Add(bUnit.Scale(clamped)))
		}
	}
	return ensureCCW(cleanLoop2D(out))
}

// SignedPolygonArea2D returns the signed shoelace area (> 0 for CCW, < 0 for CW).
func SignedPolygonArea2D(pts []math3d.Vec2) float64 {
	n := len(pts)
	if n < 3 {
		return 0
	}
	var sum float64
	for i := range n {
		a := pts[i]
		b := pts[(i+1)%n]
		sum += a.X*b.Y - b.X*a.Y
	}
	return 0.5 * sum
}

func ensureCCW(pts []math3d.Vec2) []math3d.Vec2 {
	out := cloneVec2Slice(pts)
	if SignedPolygonArea2D(out) < 0 {
		for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
			out[l], out[r] = out[r], out[l]
		}
	}
	return out
}

func cleanLoop2D(pts []math3d.Vec2) []math3d.Vec2 {
	if len(pts) == 0 {
		return nil
	}
	out := make([]math3d.Vec2, 0, len(pts))
	for _, p := range pts {
		if len(out) == 0 || p.Sub(out[len(out)-1]).Norm() > 1e-5 {
			out = append(out, p)
		}
	}
	if len(out) > 1 && out[0].Sub(out[len(out)-1]).Norm() <= 1e-5 {
		out = out[:len(out)-1]
	}
	return out
}

func cloneVec2Slice(pts []math3d.Vec2) []math3d.Vec2 {
	if len(pts) == 0 {
		return nil
	}
	cp := make([]math3d.Vec2, len(pts))
	copy(cp, pts)
	return cp
}

func verticalSliceSpan(loop []math3d.Vec2, x float64) (yLo, yHi float64, ok bool) {
	yLo, yHi = math.Inf(1), math.Inf(-1)
	hits := 0
	n := len(loop)
	for i := range n {
		a := loop[i]
		b := loop[(i+1)%n]
		if (a.X <= x && b.X >= x) || (b.X <= x && a.X >= x) {
			if math.Abs(b.X-a.X) < 1e-9 {
				continue
			}
			t := (x - a.X) / (b.X - a.X)
			if t >= 0 && t <= 1 {
				y := a.Y + t*(b.Y-a.Y)
				yLo = math.Min(yLo, y)
				yHi = math.Max(yHi, y)
				hits++
			}
		}
	}
	return yLo, yHi, hits >= 2 && yHi > yLo
}

func allPointsStrictlyInside(pts, poly []math3d.Vec2) bool {
	for _, p := range pts {
		if !PointInPolygon2D(p, poly) {
			return false
		}
	}
	return true
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFiniteVec2(v math3d.Vec2) bool {
	return isFinite(v.X) && isFinite(v.Y)
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
