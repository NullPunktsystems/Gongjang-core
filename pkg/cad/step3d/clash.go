package step3d

import (
	"fmt"
	"math"
	"strings"
)

// EnclosureBox defines an axis-aligned 3D mechanical bay or chassis interior
// in assembly-world millimeters.
type EnclosureBox struct {
	Name  string     `json:"name,omitempty"`
	MinMM [3]float64 `json:"min_mm"`
	MaxMM [3]float64 `json:"max_mm"`
}

// Body3D describes a placed 3D assembly body (PCB component, avionics LRU,
// battery module, pump, etc.) in assembly-world millimeters.
type Body3D struct {
	ID          string  `json:"id"`
	XMM         float64 `json:"x_mm"`
	YMM         float64 `json:"y_mm"`
	ZMM         float64 `json:"z_mm,omitempty"`
	WidthMM     float64 `json:"width_mm"`
	LengthMM    float64 `json:"length_mm"`
	HeightZMM   float64 `json:"height_z_mm"`
	RotationDeg float64 `json:"rotation_deg,omitempty"`
	Side        string  `json:"side,omitempty"` // "", "top"/"front"/"F.Cu", or "bottom"/"back"/"B.Cu"
	Mesh        *Mesh3D `json:"mesh,omitempty"` // Optional STEP Mesh3D in body-local coordinates (Z=0 seating plane)
}

// Obstacle3D describes a 3D keepout or height-restricted spatial zone in
// assembly-world millimeters.
type Obstacle3D struct {
	ID             string  `json:"id"`
	XMM            float64 `json:"x_mm"`
	YMM            float64 `json:"y_mm"`
	WidthMM        float64 `json:"width_mm,omitempty"`
	LengthMM       float64 `json:"length_mm,omitempty"`
	RadiusMM       float64 `json:"radius_mm,omitempty"`
	Side           string  `json:"side,omitempty"` // "", "all", "*", "top"/"front"/"F.Cu", "bottom"/"back"/"B.Cu"
	RestrictBodies bool    `json:"restrict_bodies,omitempty"`
	MaxHeightZMM   float64 `json:"max_height_z_mm,omitempty"`
}

// AssemblySpec describes a domain-agnostic 3D mechanical assembly for clash,
// enclosure clearance, and keepout obstacle verification.
type AssemblySpec struct {
	Name            string       `json:"name,omitempty"`
	BaseThicknessMM float64      `json:"base_thickness_mm,omitempty"`
	Bodies          []Body3D     `json:"bodies"`
	Obstacles       []Obstacle3D `json:"obstacles,omitempty"`
	Enclosure       EnclosureBox `json:"enclosure,omitempty"`
}

// ClashKind categorizes a 3D mechanical interference or clearance violation.
type ClashKind string

const (
	ClashComponentInterference ClashKind = "component_interference"
	ClashEnclosureLid          ClashKind = "enclosure_lid"
	ClashEnclosureFloor        ClashKind = "enclosure_floor"
	ClashEnclosureWall         ClashKind = "enclosure_wall"
	ClashKeepoutHeight         ClashKind = "keepout_height"
	ClashKeepoutZone           ClashKind = "keepout_zone"
)

// ClashViolation describes a single 3D interference or clearance failure.
type ClashViolation struct {
	Kind          ClashKind  `json:"kind"`
	Severity      string     `json:"severity"` // "error" (overlap/breach) or "warning" (clearance margin)
	ItemA         string     `json:"item_a"`
	ItemB         string     `json:"item_b"`
	ClearanceMM   float64    `json:"clearance_mm"`
	RequiredMM    float64    `json:"required_mm"`
	PenetrationMM float64    `json:"penetration_mm"`
	LocationMM    [3]float64 `json:"location_mm"`
	Message       string     `json:"message"`
}

// ClashReport summarizes all 3D mechanical checks for an assembly.
type ClashReport struct {
	Passed            bool             `json:"passed"`
	MinClearanceMM    float64          `json:"min_clearance_mm"`
	CheckedComponents int              `json:"checked_components"`
	Violations        []ClashViolation `json:"violations"`
}

type resolvedBody3D struct {
	id       string
	isBack   bool
	heightZ  float64
	obb      obb2D
	zMin     float64
	zMax     float64
	bboxMin  [3]float64
	bboxMax  [3]float64
	hasMesh  bool
	meshVert [][3]float64
}

type obb2D struct {
	cx, cy float64
	hx, hy float64
	ux, uy float64 // unit local X axis
	vx, vy float64 // unit local Y axis
}

// Check3DMechanicalClashes performs exact 3D body-to-body interference checks,
// body-to-enclosure lid/floor/wall clearance checks, and obstacle/keepout
// checks. Optional customBodies override a body's parametric box with an
// imported STEP Mesh3D (expressed in body-local coordinates with Z=0 on the
// seating plane).
func Check3DMechanicalClashes(
	spec AssemblySpec,
	customBodies map[string]Mesh3D,
	minClearanceMM float64,
) (ClashReport, error) {
	if math.IsNaN(minClearanceMM) || math.IsInf(minClearanceMM, 0) || minClearanceMM < 0 {
		return ClashReport{}, fmt.Errorf("step3d: invalid min_clearance_mm %.4f", minClearanceMM)
	}

	hasEnclosure := isValidEnclosure(spec.Enclosure)
	baseThick := spec.BaseThicknessMM
	if baseThick < 0 || math.IsNaN(baseThick) || math.IsInf(baseThick, 0) {
		baseThick = 0
	}

	bodies := make([]resolvedBody3D, 0, len(spec.Bodies))
	for _, b := range spec.Bodies {
		if err := validateBody3D(b, customBodies); err != nil {
			return ClashReport{}, err
		}
		bodies = append(bodies, buildResolvedBody3D(b, baseThick, customBodies))
	}
	for _, obs := range spec.Obstacles {
		if !isFinite3D(obs.XMM) || !isFinite3D(obs.YMM) || !isFinite3D(obs.WidthMM) ||
			!isFinite3D(obs.LengthMM) || !isFinite3D(obs.RadiusMM) || !isFinite3D(obs.MaxHeightZMM) {
			return ClashReport{}, fmt.Errorf("step3d: obstacle %q has non-finite geometry", obs.ID)
		}
	}

	report := ClashReport{
		Passed:            true,
		MinClearanceMM:    minClearanceMM,
		CheckedComponents: len(bodies),
		Violations:        []ClashViolation{},
	}

	// 1. Body-to-body 3D interference & clearance checks.
	for i := 0; i < len(bodies); i++ {
		for j := i + 1; j < len(bodies); j++ {
			dist, loc := body3DDistance(bodies[i], bodies[j])
			if dist+1e-6 < minClearanceMM {
				pen := 0.0
				sev := "warning"
				if dist < 0 {
					pen = -dist
					sev = "error"
				}
				report.Passed = false
				report.Violations = append(report.Violations, ClashViolation{
					Kind:          ClashComponentInterference,
					Severity:      sev,
					ItemA:         bodies[i].id,
					ItemB:         bodies[j].id,
					ClearanceMM:   dist,
					RequiredMM:    minClearanceMM,
					PenetrationMM: pen,
					LocationMM:    loc,
					Message: fmt.Sprintf(
						"3D clash between %s and %s: clearance %.3fmm < required %.3fmm",
						bodies[i].id,
						bodies[j].id,
						dist,
						minClearanceMM,
					),
				})
			}
		}
	}

	// 2. Body-to-enclosure lid, floor, and side-wall clearance checks.
	if hasEnclosure {
		encName := strings.TrimSpace(spec.Enclosure.Name)
		if encName == "" {
			encName = "ENCLOSURE"
		}
		for _, b := range bodies {
			report.Violations = append(report.Violations, checkEnclosureBody(b, spec.Enclosure, encName, minClearanceMM)...)
		}
	}

	// 3. Tall-part & restricted keepout obstacle checks.
	for _, b := range bodies {
		for _, obs := range spec.Obstacles {
			if !obstacleMatchesSide(obs.Side, b.isBack) {
				continue
			}
			if !bodyIntersectsObstacleXY(b, obs) {
				continue
			}
			if obs.RestrictBodies {
				report.Violations = append(report.Violations, ClashViolation{
					Kind:          ClashKeepoutZone,
					Severity:      "error",
					ItemA:         b.id,
					ItemB:         obs.ID,
					ClearanceMM:   0,
					RequiredMM:    minClearanceMM,
					PenetrationMM: b.heightZ,
					LocationMM:    [3]float64{b.obb.cx, b.obb.cy, b.zMax},
					Message:       fmt.Sprintf("body %s enters restricted keepout %s", b.id, obs.ID),
				})
				continue
			}
			if obs.MaxHeightZMM > 0 && b.heightZ > obs.MaxHeightZMM+1e-6 {
				excess := b.heightZ - obs.MaxHeightZMM
				report.Violations = append(report.Violations, ClashViolation{
					Kind:          ClashKeepoutHeight,
					Severity:      "error",
					ItemA:         b.id,
					ItemB:         obs.ID,
					ClearanceMM:   -excess,
					RequiredMM:    0,
					PenetrationMM: excess,
					LocationMM:    [3]float64{b.obb.cx, b.obb.cy, b.zMax},
					Message: fmt.Sprintf(
						"body %s height %.3fmm exceeds obstacle %s max_height_z %.3fmm by %.3fmm",
						b.id,
						b.heightZ,
						obs.ID,
						obs.MaxHeightZMM,
						excess,
					),
				})
			}
		}
	}

	if len(report.Violations) > 0 {
		report.Passed = false
	}
	return report, nil
}

func isFinite3D(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func validateBody3D(b Body3D, customBodies map[string]Mesh3D) error {
	if !isFinite3D(b.XMM) || !isFinite3D(b.YMM) || !isFinite3D(b.ZMM) ||
		!isFinite3D(b.WidthMM) || !isFinite3D(b.LengthMM) || !isFinite3D(b.HeightZMM) ||
		!isFinite3D(b.RotationDeg) || b.WidthMM < 0 || b.LengthMM < 0 {
		return fmt.Errorf("step3d: body %q has invalid or non-finite geometry", b.ID)
	}
	var verts [][3]float64
	if b.Mesh != nil && len(b.Mesh.Vertices) > 0 {
		verts = b.Mesh.Vertices
	} else if customBodies != nil {
		if m, ok := customBodies[strings.TrimSpace(b.ID)]; ok {
			verts = m.Vertices
		}
	}
	for _, v := range verts {
		if !isFinite3D(v[0]) || !isFinite3D(v[1]) || !isFinite3D(v[2]) {
			return fmt.Errorf("step3d: body %q mesh contains non-finite vertex", b.ID)
		}
	}
	return nil
}

func isValidEnclosure(e EnclosureBox) bool {
	for i := range 3 {
		if math.IsNaN(e.MinMM[i]) || math.IsInf(e.MinMM[i], 0) ||
			math.IsNaN(e.MaxMM[i]) || math.IsInf(e.MaxMM[i], 0) {
			return false
		}
	}
	return e.MaxMM[0] > e.MinMM[0] && e.MaxMM[1] > e.MinMM[1] && e.MaxMM[2] > e.MinMM[2]
}

func isBackSide(side string) bool {
	s := strings.ToUpper(strings.TrimSpace(side))
	return s == "B.CU" || s == "BOTTOM" || s == "BACK"
}

func buildResolvedBody3D(b Body3D, baseThick float64, customBodies map[string]Mesh3D) resolvedBody3D {
	isBack := isBackSide(b.Side)
	rad := b.RotationDeg * math.Pi / 180.0
	cosR := math.Cos(rad)
	sinR := math.Sin(rad)

	var mesh Mesh3D
	hasMesh := false
	if b.Mesh != nil && len(b.Mesh.Vertices) > 0 {
		mesh = *b.Mesh
		hasMesh = true
	} else if customBodies != nil {
		if m, ok := customBodies[strings.TrimSpace(b.ID)]; ok && len(m.Vertices) > 0 {
			mesh = m
			hasMesh = true
		}
	}

	seatZ := b.ZMM + baseThick
	if isBack {
		seatZ = b.ZMM
	}

	if hasMesh {
		transformed := make([][3]float64, len(mesh.Vertices))
		bmin := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
		bmax := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
		for i, v := range mesh.Vertices {
			lx, ly, lz := v[0], v[1], v[2]
			if isBack {
				lx = -lx
				lz = -lz
			}
			wx := b.XMM + lx*cosR - ly*sinR
			wy := b.YMM + lx*sinR + ly*cosR
			wz := seatZ + lz
			pt := [3]float64{wx, wy, wz}
			transformed[i] = pt
			for k := range 3 {
				if pt[k] < bmin[k] {
					bmin[k] = pt[k]
				}
				if pt[k] > bmax[k] {
					bmax[k] = pt[k]
				}
			}
		}
		hZ := bmax[2] - seatZ
		if isBack {
			hZ = seatZ - bmin[2]
		}
		if hZ < 0 {
			hZ = bmax[2] - bmin[2]
		}
		return resolvedBody3D{
			id:      b.ID,
			isBack:  isBack,
			heightZ: hZ,
			obb: obb2D{
				cx: (bmin[0] + bmax[0]) * 0.5,
				cy: (bmin[1] + bmax[1]) * 0.5,
				hx: (bmax[0] - bmin[0]) * 0.5,
				hy: (bmax[1] - bmin[1]) * 0.5,
				ux: 1,
				uy: 0,
				vx: 0,
				vy: 1,
			},
			zMin:     bmin[2],
			zMax:     bmax[2],
			bboxMin:  bmin,
			bboxMax:  bmax,
			hasMesh:  true,
			meshVert: transformed,
		}
	}

	hZ := b.HeightZMM
	if hZ <= 0 {
		hZ = 1.0
	}
	z0 := seatZ
	z1 := seatZ + hZ
	if isBack {
		z0 = seatZ - hZ
		z1 = seatZ
	}
	hx := b.WidthMM * 0.5
	hy := b.LengthMM * 0.5
	obb := obb2D{
		cx: b.XMM,
		cy: b.YMM,
		hx: hx,
		hy: hy,
		ux: cosR,
		uy: sinR,
		vx: -sinR,
		vy: cosR,
	}
	extX := math.Abs(cosR)*hx + math.Abs(sinR)*hy
	extY := math.Abs(sinR)*hx + math.Abs(cosR)*hy
	return resolvedBody3D{
		id:      b.ID,
		isBack:  isBack,
		heightZ: hZ,
		obb:     obb,
		zMin:    z0,
		zMax:    z1,
		bboxMin: [3]float64{b.XMM - extX, b.YMM - extY, z0},
		bboxMax: [3]float64{b.XMM + extX, b.YMM + extY, z1},
	}
}

func checkEnclosureBody(
	b resolvedBody3D,
	enc EnclosureBox,
	encName string,
	minClearanceMM float64,
) []ClashViolation {
	var out []ClashViolation
	cx := (b.bboxMin[0] + b.bboxMax[0]) * 0.5
	cy := (b.bboxMin[1] + b.bboxMax[1]) * 0.5
	cz := (b.bboxMin[2] + b.bboxMax[2]) * 0.5

	checks := []struct {
		kind  ClashKind
		label string
		gap   float64
		loc   [3]float64
	}{
		{ClashEnclosureLid, encName + ":top_lid", enc.MaxMM[2] - b.bboxMax[2], [3]float64{cx, cy, b.bboxMax[2]}},
		{ClashEnclosureFloor, encName + ":bottom_floor", b.bboxMin[2] - enc.MinMM[2], [3]float64{cx, cy, b.bboxMin[2]}},
		{ClashEnclosureWall, encName + ":wall_min_x", b.bboxMin[0] - enc.MinMM[0], [3]float64{b.bboxMin[0], cy, cz}},
		{ClashEnclosureWall, encName + ":wall_max_x", enc.MaxMM[0] - b.bboxMax[0], [3]float64{b.bboxMax[0], cy, cz}},
		{ClashEnclosureWall, encName + ":wall_min_y", b.bboxMin[1] - enc.MinMM[1], [3]float64{cx, b.bboxMin[1], cz}},
		{ClashEnclosureWall, encName + ":wall_max_y", enc.MaxMM[1] - b.bboxMax[1], [3]float64{cx, b.bboxMax[1], cz}},
	}

	for _, chk := range checks {
		if chk.gap+1e-6 < minClearanceMM {
			pen := 0.0
			sev := "warning"
			if chk.gap < 0 {
				pen = -chk.gap
				sev = "error"
			}
			out = append(out, ClashViolation{
				Kind:          chk.kind,
				Severity:      sev,
				ItemA:         b.id,
				ItemB:         chk.label,
				ClearanceMM:   chk.gap,
				RequiredMM:    minClearanceMM,
				PenetrationMM: pen,
				LocationMM:    chk.loc,
				Message: fmt.Sprintf(
					"body %s clearance %.3fmm to %s < required %.3fmm",
					b.id,
					chk.gap,
					chk.label,
					minClearanceMM,
				),
			})
		}
	}
	return out
}

func body3DDistance(a, b resolvedBody3D) (float64, [3]float64) {
	loc := [3]float64{
		(a.obb.cx + b.obb.cx) * 0.5,
		(a.obb.cy + b.obb.cy) * 0.5,
		(math.Max(a.zMin, b.zMin) + math.Min(a.zMax, b.zMax)) * 0.5,
	}

	dz := intervalDistance(a.zMin, a.zMax, b.zMin, b.zMax)
	dxy := obb2DDistance(a.obb, b.obb)

	if dxy < 0 && dz < 0 {
		return math.Max(dxy, dz), loc
	}
	if dxy >= 0 && dz >= 0 {
		return math.Hypot(dxy, dz), loc
	}
	if dxy >= 0 {
		return dxy, loc
	}
	return dz, loc
}

func intervalDistance(aMin, aMax, bMin, bMax float64) float64 {
	if aMax < bMin {
		return bMin - aMax
	}
	if bMax < aMin {
		return aMin - bMax
	}
	return -math.Min(aMax-bMin, bMax-aMin)
}

// obb2DDistance computes the signed separation distance between two 2D oriented
// bounding boxes via the Separating Axis Theorem (positive = separated, negative = overlap).
func obb2DDistance(a, b obb2D) float64 {
	axes := [4][2]float64{
		{a.ux, a.uy},
		{a.vx, a.vy},
		{b.ux, b.uy},
		{b.vx, b.vy},
	}
	dx := b.cx - a.cx
	dy := b.cy - a.cy

	maxGap := math.Inf(-1)
	for _, ax := range axes {
		projDist := math.Abs(dx*ax[0] + dy*ax[1])
		rA := a.hx*math.Abs(a.ux*ax[0]+a.uy*ax[1]) + a.hy*math.Abs(a.vx*ax[0]+a.vy*ax[1])
		rB := b.hx*math.Abs(b.ux*ax[0]+b.uy*ax[1]) + b.hy*math.Abs(b.vx*ax[0]+b.vy*ax[1])
		gap := projDist - (rA + rB)
		if gap > maxGap {
			maxGap = gap
		}
	}
	return maxGap
}

func obstacleMatchesSide(side string, isBack bool) bool {
	l := strings.ToUpper(strings.TrimSpace(side))
	if l == "" || l == "ALL" || l == "*" {
		return true
	}
	if isBack {
		return strings.Contains(l, "B.CU") || strings.Contains(l, "BOTTOM") || strings.Contains(l, "BACK")
	}
	return strings.Contains(l, "F.CU") || strings.Contains(l, "TOP") || strings.Contains(l, "FRONT")
}

func bodyIntersectsObstacleXY(b resolvedBody3D, obs Obstacle3D) bool {
	if obs.RadiusMM > 0 {
		dx := obs.XMM - b.obb.cx
		dy := obs.YMM - b.obb.cy
		lx := dx*b.obb.ux + dy*b.obb.uy
		ly := dx*b.obb.vx + dy*b.obb.vy
		cx := math.Max(-b.obb.hx, math.Min(lx, b.obb.hx))
		cy := math.Max(-b.obb.hy, math.Min(ly, b.obb.hy))
		dxC := lx - cx
		dyC := ly - cy
		return dxC*dxC+dyC*dyC < obs.RadiusMM*obs.RadiusMM
	}
	if obs.WidthMM <= 0 || obs.LengthMM <= 0 {
		return false
	}
	obsOBB := obb2D{
		cx: obs.XMM,
		cy: obs.YMM,
		hx: obs.WidthMM * 0.5,
		hy: obs.LengthMM * 0.5,
		ux: 1,
		uy: 0,
		vx: 0,
		vy: 1,
	}
	return obb2DDistance(b.obb, obsOBB) < 0
}
