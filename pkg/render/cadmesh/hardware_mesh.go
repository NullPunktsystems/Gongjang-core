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
	case appendResearchHardwareMesh(mb, catID, cat, center, L, W, H, compID, &panelID):
	case strings.Contains(catID, "drop_tank") || strings.Contains(catID, "370gal") || strings.Contains(catID, "600gal") ||
		strings.Contains(catID, "payload_pod") || strings.Contains(catID, "aux_fuel_battery_pod"):
		appendDropTank(mb, center, L, W, H, compID, &panelID)
	case isEjectionSeatID(catID) || cat == "cockpit":
		appendEjectionSeat(mb, center, L, W, H, compID, &panelID)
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

func isEjectionSeatID(id string) bool {
	return strings.Contains(id, "martin_baker") || strings.Contains(id, "us16e") ||
		strings.Contains(id, "aces_") || strings.Contains(id, "k36d")
}
