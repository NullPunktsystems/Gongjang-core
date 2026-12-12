package cadmesh

import (
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// HardwareSpec is a domain-agnostic descriptor for procedural industrial,
// vehicle, aerospace, marine, or bay cutaway hardware 3D mesh generation.
type HardwareSpec struct {
	ID          string
	CatalogID   string
	Category    string // e.g. "engine", "cockpit", "gear", "inlet_nozzle", "weapons", "avionics", "fuel"
	Role        string // Optional rendering role override
	PositionCAD math3d.Vec3
	RotationDeg math3d.Vec3
	LengthM     float64
	WidthM      float64
	HeightM     float64
	Symmetric   bool
	External    bool
	NozzleStyle NozzleStyle
	PropBlades  int
	PropDiamM   float64
}

// BuildHardwareMesh constructs a millimeter-accurate, outward-CCW-wound 3D
// MeshBuffer for a single HardwareSpec centered at center (CAD meters).
func BuildHardwareMesh(spec HardwareSpec, center math3d.Vec3, compID uint32) *scene.MeshBuffer {
	L := math.Max(spec.LengthM, 0.05)
	W := math.Max(spec.WidthM, 0.05)
	H := math.Max(spec.HeightM, 0.05)

	if op, ok := mechatronics.LookupOpenPart(spec.CatalogID); ok {
		opL, opW, opH := spec.LengthM, spec.WidthM, spec.HeightM
		if opL <= 0 {
			opL = op.LengthM
		}
		if opW <= 0 {
			opW = op.WidthM
		}
		if opH <= 0 {
			opH = op.HeightM
		}
		openMB := BuildOpenPartMesh(op, center, opL, opW, opH, compID)
		rotateMeshBufferAbout(openMB, center, spec.RotationDeg)
		return openMB
	}

	mb := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	panelID := uint32(1)

	catID := strings.ToLower(strings.TrimSpace(spec.CatalogID))
	cat := strings.ToLower(strings.TrimSpace(spec.Category))

	switch {
	case strings.Contains(catID, "intake_duct_cheek"):
		appendCheekIntakeDuct(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "intake_duct_pitot") || strings.Contains(catID, "pitot_inlet"):
		appendPitotIntakeDuct(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "s_duct_dsi_inlet") || strings.Contains(catID, "dsi_s_duct") || strings.Contains(catID, "caret_inlet"):
		appendSDuctDSIInlet(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "exhaust_tailpipe_shroud") || strings.Contains(catID, "tailpipe"):
		appendExhaustTailpipeShroud(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "fuel_pipe_manifold") || strings.Contains(catID, "fuel_manifold"):
		appendFuelPipeManifold(mb, center, L, W, H, compID, &panelID)
	case isStealthCruiseID(catID):
		appendStealthCruiseMissile(mb, center, L, W, H, compID, &panelID)
	case isAAMOrTacticalMissileID(catID):
		hasRamjet := strings.Contains(catID, "meteor")
		hasPylon := strings.Contains(catID, "pylon")
		appendTacticalMissile(mb, center, L, W, H, hasRamjet, hasPylon, compID, &panelID)
	case strings.Contains(catID, "gbu39") || strings.Contains(catID, "sdb"):
		appendSDBBomb(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "bru61") || strings.Contains(catID, "rack"):
		appendBRU61Rack(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "jdam") || strings.Contains(catID, "gbu31") || strings.Contains(catID, "gbu32") || strings.Contains(catID, "gbu38"):
		appendJDAMBomb(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "drop_tank") || strings.Contains(catID, "370gal") || strings.Contains(catID, "600gal"):
		appendDropTank(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "wing_pylon_launcher") || strings.Contains(catID, "pylon"):
		appendUnderwingPylonRail(mb, center, L, W, H, compID, &panelID)
	case strings.Contains(catID, "lau128") || strings.Contains(catID, "lau129") || strings.Contains(catID, "rail"):
		appendLaunchRail(mb, center, L, W, H, compID, &panelID)
	case isTargetingPodID(catID):
		appendTargetingPod(mb, center, L, W, H, compID, &panelID)
	case isEjectionSeatID(catID) || cat == "cockpit":
		appendEjectionSeat(mb, center, L, W, H, compID, &panelID)
	case isAESARadarID(catID):
		appendAESARadar(mb, center, L, W, H, compID, &panelID)
	case cat == "gear" || strings.Contains(catID, "gear"):
		twinWheel := strings.Contains(catID, "nose")
		appendLandingGear(mb, center, L, W, H, twinWheel, compID, &panelID)
	case cat == "engine":
		engSpec := EngineSpec{
			ID:          spec.ID,
			Style:       spec.NozzleStyle,
			PositionCAD: center,
			RotationDeg: spec.RotationDeg,
			LengthM:     L,
			WidthM:      W,
			HeightM:     H,
			Symmetric:   false,
			External:    spec.External,
			PropBlades:  spec.PropBlades,
			PropDiamM:   spec.PropDiamM,
		}
		if engMB := BuildEngineMesh(engSpec, compID); engMB != nil && engMB.TriangleCount() > 0 {
			return engMB
		}
		appendTurbofanFallback(mb, center, L, W, H, compID, &panelID)
	case cat == "inlet_nozzle":
		appendInletOrNozzle(mb, center, L, W, H, strings.Contains(catID, "nozzle"), strings.Contains(catID, "2d"), compID, &panelID)
	case cat == "weapons":
		appendWeaponsBay(mb, center, L, W, H, compID, &panelID)
	default:
		appendChamferedModule(mb, center, L, W, H, compID, &panelID)
	}

	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
	rotateMeshBufferAbout(mb, center, spec.RotationDeg)
	return mb
}

// BuildHardwareParts builds renderable MovingPartMesh slices for a slice of
// HardwareSpec items (accounting for symmetric twins and clash highlighting).
func BuildHardwareParts(items []HardwareSpec, clashIDs map[string]bool) []scene.MovingPartMesh {
	if len(items) == 0 {
		return nil
	}
	parts := make([]scene.MovingPartMesh, 0, len(items)*2)
	compID := uint32(1000)

	for _, it := range items {
		isClash := clashIDs != nil && clashIDs[it.ID]
		role := resolveHardwareRole(it, isClash)
		centers, rots := instanceCentersAndRots(it.PositionCAD, it.RotationDeg, it.Symmetric)
		cat := strings.ToLower(strings.TrimSpace(it.Category))

		if cat == "engine" {
			for idx, c := range centers {
				engParts := BuildEngineParts(EngineSpec{
					ID:          it.ID,
					Style:       it.NozzleStyle,
					PositionCAD: c,
					RotationDeg: rots[idx],
					LengthM:     it.LengthM,
					WidthM:      it.WidthM,
					HeightM:     it.HeightM,
					Symmetric:   false,
					External:    it.External,
					PropBlades:  it.PropBlades,
					PropDiamM:   it.PropDiamM,
				}, compID)
				for i := range engParts {
					if isClash {
						engParts[i].Role = role
						engParts[i].Color = color.RGBA{}
					}
				}
				parts = append(parts, engParts...)
				compID++
			}
			continue
		}

		if op, ok := mechatronics.LookupOpenPart(it.CatalogID); ok {
			opRole := role
			var opCol color.RGBA
			if !isClash {
				opRole = OpenPartRole(op)
				opCol = OpenPartColor(op)
			}
			for idx, c := range centers {
				single := it
				single.PositionCAD = c
				single.RotationDeg = rots[idx]
				single.Symmetric = false
				mb := BuildHardwareMesh(single, c, compID)
				if mb != nil && mb.TriangleCount() > 0 {
					parts = append(parts, scene.MovingPartMesh{
						Mesh:     mb,
						Role:     opRole,
						Color:    opCol,
						External: it.External,
					})
				}
				compID++
			}
			continue
		}

		for idx, c := range centers {
			single := it
			single.PositionCAD = c
			single.RotationDeg = rots[idx]
			single.Symmetric = false
			mb := BuildHardwareMesh(single, c, compID)
			if mb == nil || mb.TriangleCount() == 0 {
				continue
			}
			parts = append(parts, scene.MovingPartMesh{
				Mesh:     mb,
				Role:     role,
				External: it.External,
			})
			compID++
		}
	}
	return parts
}

func resolveHardwareRole(it HardwareSpec, isClash bool) string {
	if isClash {
		return "hw_clash"
	}
	if strings.TrimSpace(it.Role) != "" {
		return it.Role
	}
	catID := strings.ToLower(strings.TrimSpace(it.CatalogID))
	switch {
	case strings.Contains(catID, "exhaust_tailpipe_shroud") || strings.Contains(catID, "tailpipe"):
		return "hw_exhaust_shroud"
	case strings.Contains(catID, "intake_duct") || strings.Contains(catID, "s_duct_dsi"):
		return "hw_inlet_duct"
	case strings.Contains(catID, "fuel_pipe_manifold") || strings.Contains(catID, "fuel_manifold"):
		return "hw_fuel_pipe"
	}
	cat := strings.ToLower(strings.TrimSpace(it.Category))
	if cat == "" {
		return "hw_module"
	}
	return "hw_" + cat
}

func isStealthCruiseID(id string) bool {
	return strings.Contains(id, "jassm") || strings.Contains(id, "lrasm") ||
		strings.Contains(id, "storm_shadow") || strings.Contains(id, "jsow")
}

func isAAMOrTacticalMissileID(id string) bool {
	return strings.Contains(id, "aim120") || strings.Contains(id, "amraam") ||
		strings.Contains(id, "aim9") || strings.Contains(id, "sidewinder") ||
		strings.Contains(id, "meteor") || strings.Contains(id, "iris_t") ||
		strings.Contains(id, "hellfire") || strings.Contains(id, "brimstone")
}

func isTargetingPodID(id string) bool {
	return strings.Contains(id, "sniper") || strings.Contains(id, "legion") ||
		strings.Contains(id, "eots") || strings.Contains(id, "irst") ||
		strings.Contains(id, "litening")
}

func isEjectionSeatID(id string) bool {
	return strings.Contains(id, "martin_baker") || strings.Contains(id, "us16e") ||
		strings.Contains(id, "aces_") || strings.Contains(id, "k36d")
}

func isAESARadarID(id string) bool {
	return strings.Contains(id, "apg77") || strings.Contains(id, "apg_77") ||
		strings.Contains(id, "apg81") || strings.Contains(id, "apg83") ||
		strings.Contains(id, "captor_e") || strings.Contains(id, "rbe2") ||
		strings.Contains(id, "aesa") || strings.Contains(id, "radar")
}

func appendStealthCruiseMissile(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	ry, rz := 0.5*W, 0.5*H
	stations := []struct {
		frac, sy, sz float64
	}{
		{0.00, 0.06, 0.06},
		{0.10, 0.62, 0.58},
		{0.22, 0.96, 0.94},
		{0.35, 1.00, 1.00},
		{0.78, 0.98, 0.95},
		{0.92, 0.68, 0.64},
		{1.00, 0.32, 0.30},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwChinedRing(x0+st.frac*L, c.Y, c.Z, ry*st.sy, rz*st.sz)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)

	wingSpan := math.Max(W*1.85, L*0.28)
	for _, side := range [2]float64{-1, 1} {
		rootLE := math3d.Vec3{X: x0 + 0.36*L, Y: c.Y + side*ry*0.85, Z: c.Z - rz*0.45}
		rootTE := math3d.Vec3{X: x0 + 0.58*L, Y: c.Y + side*ry*0.85, Z: c.Z - rz*0.45}
		tipLE := math3d.Vec3{X: x0 + 0.56*L, Y: c.Y + side*(ry*0.85+wingSpan), Z: c.Z - rz*0.45}
		tipTE := math3d.Vec3{X: x0 + 0.68*L, Y: c.Y + side*(ry*0.85+wingSpan), Z: c.Z - rz*0.45}
		appendAerodynamicFin(mb, rootLE, rootTE, tipLE, tipTE, math.Max(0.012, H*0.04), compID, panelID)
	}
	appendAerodynamicFin(
		mb,
		math3d.Vec3{X: x0 + 0.80*L, Y: c.Y, Z: c.Z + rz*0.80},
		math3d.Vec3{X: x0 + 0.96*L, Y: c.Y, Z: c.Z + rz*0.65},
		math3d.Vec3{X: x0 + 0.91*L, Y: c.Y, Z: c.Z + rz*0.80 + H*0.95},
		math3d.Vec3{X: x0 + 0.99*L, Y: c.Y, Z: c.Z + rz*0.80 + H*0.95},
		math.Max(0.008, W*0.03),
		compID,
		panelID,
	)
	for _, side := range [2]float64{-1, 1} {
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.82*L, Y: c.Y + side*ry*0.65, Z: c.Z},
			math3d.Vec3{X: x0 + 0.96*L, Y: c.Y + side*ry*0.50, Z: c.Z},
			math3d.Vec3{X: x0 + 0.91*L, Y: c.Y + side*(ry*0.65+W*0.65), Z: c.Z - H*0.18},
			math3d.Vec3{X: x0 + 0.98*L, Y: c.Y + side*(ry*0.65+W*0.65), Z: c.Z - H*0.18},
			math.Max(0.007, H*0.03),
			compID,
			panelID,
		)
	}
}

func appendTacticalMissile(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, hasRamjet, hasPylon bool, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	bodyR := math.Min(W, H) * 0.44
	bodyZ := c.Z
	if hasPylon {
		bodyR = math.Min(W, H) * 0.28
		bodyZ = c.Z - H*0.20
		appendHWBox(mb, math3d.Vec3{X: c.X - 0.04*L, Y: c.Y, Z: c.Z + H*0.24}, math3d.Vec3{X: L * 0.72, Y: W * 0.26, Z: H * 0.32}, compID, panelID)
	}
	const nSeg = 14
	stations := []struct {
		frac, s float64
	}{
		{0.00, 0.04}, {0.05, 0.46}, {0.11, 0.82},
		{0.17, 1.00}, {0.93, 1.00}, {1.00, 0.78},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwEllipseRing(x0+st.frac*L, c.Y, bodyZ, bodyR*st.s, bodyR*st.s, nSeg)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)

	finSpan := bodyR * 2.15
	finThick := math.Max(0.004, bodyR*0.07)
	for _, deg := range [4]float64{45, 135, 225, 315} {
		rad := deg * math.Pi / 180.0
		dy, dz := math.Cos(rad), math.Sin(rad)
		rootLE := math3d.Vec3{X: x0 + 0.44*L, Y: c.Y + dy*bodyR*0.92, Z: bodyZ + dz*bodyR*0.92}
		rootTE := math3d.Vec3{X: x0 + 0.56*L, Y: c.Y + dy*bodyR*0.92, Z: bodyZ + dz*bodyR*0.92}
		tipLE := math3d.Vec3{X: x0 + 0.50*L, Y: c.Y + dy*(bodyR+finSpan), Z: bodyZ + dz*(bodyR+finSpan)}
		tipTE := math3d.Vec3{X: x0 + 0.57*L, Y: c.Y + dy*(bodyR+finSpan), Z: bodyZ + dz*(bodyR+finSpan)}
		appendAerodynamicFin(mb, rootLE, rootTE, tipLE, tipTE, finThick, compID, panelID)

		tRootLE := math3d.Vec3{X: x0 + 0.87*L, Y: c.Y + dy*bodyR*0.92, Z: bodyZ + dz*bodyR*0.92}
		tRootTE := math3d.Vec3{X: x0 + 0.97*L, Y: c.Y + dy*bodyR*0.92, Z: bodyZ + dz*bodyR*0.92}
		tTipLE := math3d.Vec3{X: x0 + 0.92*L, Y: c.Y + dy*(bodyR+finSpan*0.95), Z: bodyZ + dz*(bodyR+finSpan*0.95)}
		tTipTE := math3d.Vec3{X: x0 + 0.98*L, Y: c.Y + dy*(bodyR+finSpan*0.95), Z: bodyZ + dz*(bodyR+finSpan*0.95)}
		appendAerodynamicFin(mb, tRootLE, tRootTE, tTipLE, tTipTE, finThick, compID, panelID)
	}

	if hasRamjet {
		for _, side := range [2]float64{-1, 1} {
			appendHWBox(
				mb,
				math3d.Vec3{X: x0 + 0.62*L, Y: c.Y + side*bodyR*0.72, Z: bodyZ - bodyR*0.78},
				math3d.Vec3{X: L * 0.44, Y: bodyR * 0.62, Z: bodyR * 0.54},
				compID,
				panelID,
			)
		}
	}
}

func appendSDBBomb(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	r := math.Min(W, H) * 0.48
	stations := []struct{ frac, s float64 }{
		{0.00, 0.08}, {0.10, 0.72}, {0.22, 1.00}, {0.82, 1.00}, {0.95, 0.72}, {1.00, 0.45},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwEllipseRing(x0+st.frac*L, c.Y, c.Z, r*st.s, r*st.s, 14)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
	appendHWBox(mb, math3d.Vec3{X: x0 + 0.48*L, Y: c.Y, Z: c.Z + r*0.92}, math3d.Vec3{X: L * 0.56, Y: r * 0.9, Z: r * 0.45}, compID, panelID)
	for _, side := range [2]float64{-1, 1} {
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.34*L, Y: c.Y + side*r*0.5, Z: c.Z + r*0.95},
			math3d.Vec3{X: x0 + 0.50*L, Y: c.Y + side*r*0.5, Z: c.Z + r*0.95},
			math3d.Vec3{X: x0 + 0.56*L, Y: c.Y + side*(r*0.5+L*0.36), Z: c.Z + r*0.95},
			math3d.Vec3{X: x0 + 0.65*L, Y: c.Y + side*(r*0.5+L*0.36), Z: c.Z + r*0.95},
			math.Max(0.005, r*0.08),
			compID,
			panelID,
		)
	}
	for _, deg := range [4]float64{45, 135, 225, 315} {
		rad := deg * math.Pi / 180.0
		dy, dz := math.Cos(rad), math.Sin(rad)
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.84*L, Y: c.Y + dy*r*0.85, Z: c.Z + dz*r*0.85},
			math3d.Vec3{X: x0 + 0.98*L, Y: c.Y + dy*r*0.60, Z: c.Z + dz*r*0.60},
			math3d.Vec3{X: x0 + 0.91*L, Y: c.Y + dy*r*2.2, Z: c.Z + dz*r*2.2},
			math3d.Vec3{X: x0 + 0.99*L, Y: c.Y + dy*r*2.2, Z: c.Z + dz*r*2.2},
			math.Max(0.004, r*0.06),
			compID,
			panelID,
		)
	}
}

func appendBRU61Rack(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	appendHWBox(mb, math3d.Vec3{X: c.X, Y: c.Y, Z: c.Z + H*0.18}, math3d.Vec3{X: L * 0.92, Y: W * 0.42, Z: H * 0.42}, compID, panelID)
	appendOrientedCylinder(mb, math3d.Vec3{X: c.X - 0.5*L, Y: c.Y, Z: c.Z + H*0.18}, math3d.Vec3{X: c.X - 0.44*L, Y: c.Y, Z: c.Z + H*0.18}, W*0.08, W*0.21, 10, compID, panelID)
	appendOrientedCylinder(mb, math3d.Vec3{X: c.X + 0.44*L, Y: c.Y, Z: c.Z + H*0.18}, math3d.Vec3{X: c.X + 0.5*L, Y: c.Y, Z: c.Z + H*0.18}, W*0.21, W*0.08, 10, compID, panelID)
	for _, xf := range [2]float64{-0.22, 0.22} {
		for _, side := range [2]float64{-1, 1} {
			appendHWBox(
				mb,
				math3d.Vec3{X: c.X + xf*L, Y: c.Y + side*W*0.30, Z: c.Z - H*0.18},
				math3d.Vec3{X: L * 0.36, Y: W * 0.26, Z: H * 0.32},
				compID,
				panelID,
			)
		}
	}
}

func appendJDAMBomb(mb *scene.MeshBuffer, c math3d.Vec3, L, W, H float64, compID uint32, panelID *uint32) {
	x0 := c.X - 0.5*L
	r := math.Min(W, H) * 0.48
	stations := []struct{ frac, s float64 }{
		{0.00, 0.10}, {0.08, 0.58}, {0.20, 0.94}, {0.34, 1.00},
		{0.62, 0.96}, {0.74, 0.72}, {0.94, 0.64}, {1.00, 0.48},
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = hwEllipseRing(x0+st.frac*L, c.Y, c.Z, r*st.s, r*st.s, 16)
	}
	appendLoftedRings(mb, rings, compID, panelID, true, true)
	for _, deg := range [4]float64{45, 135, 225, 315} {
		rad := deg * math.Pi / 180.0
		dy, dz := math.Cos(rad), math.Sin(rad)
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.36*L, Y: c.Y + dy*r*0.92, Z: c.Z + dz*r*0.92},
			math3d.Vec3{X: x0 + 0.64*L, Y: c.Y + dy*r*0.86, Z: c.Z + dz*r*0.86},
			math3d.Vec3{X: x0 + 0.46*L, Y: c.Y + dy*r*1.38, Z: c.Z + dz*r*1.38},
			math3d.Vec3{X: x0 + 0.64*L, Y: c.Y + dy*r*1.38, Z: c.Z + dz*r*1.38},
			math.Max(0.006, r*0.05),
			compID,
			panelID,
		)
		appendAerodynamicFin(
			mb,
			math3d.Vec3{X: x0 + 0.80*L, Y: c.Y + dy*r*0.66, Z: c.Z + dz*r*0.66},
			math3d.Vec3{X: x0 + 0.98*L, Y: c.Y + dy*r*0.52, Z: c.Z + dz*r*0.52},
			math3d.Vec3{X: x0 + 0.89*L, Y: c.Y + dy*r*1.95, Z: c.Z + dz*r*1.95},
			math3d.Vec3{X: x0 + 0.99*L, Y: c.Y + dy*r*1.95, Z: c.Z + dz*r*1.95},
			math.Max(0.006, r*0.05),
			compID,
			panelID,
		)
	}
}
