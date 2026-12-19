package cadmesh

import (
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	gjscene "github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

const (
	harnessCompIDBase uint32 = 4200
	minWireRadiusM           = 0.0045
	maxWireRadiusM           = 0.035
)

// HarnessBoardSpec describes a mounted PCB footprint inside an electronics bay.
type HarnessBoardSpec struct {
	BoardID    string
	PositionMM math3d.Vec3
}

// HarnessBundleSpec describes a routed 3D wire-harness bundle between boards.
type HarnessBundleSpec struct {
	FromBoardID     string
	ToBoardID       string
	Waypoints3DMM   []math3d.Vec3
	OuterDiameterMM float64
	SignalClass     string
	Protocol        string
	Shielded        bool
}

// HarnessPartMesh is a single rendered electronics board or wire-harness bundle.
type HarnessPartMesh struct {
	Mesh  *gjscene.MeshBuffer
	Role  string
	Color color.RGBA
}

// BuildHarnessParts constructs 3D renderable wire-harness bundles and mounted PCB
// footprints positioned relative to bayOriginCAD (in CAD meters).
func BuildHarnessParts(
	bayOriginCAD math3d.Vec3,
	boards []HarnessBoardSpec,
	bundles []HarnessBundleSpec,
) []HarnessPartMesh {
	if !bayOriginCAD.IsFinite() || (len(boards) == 0 && len(bundles) == 0) {
		return nil
	}

	parts := make([]HarnessPartMesh, 0, len(boards)+len(bundles))
	compID := harnessCompIDBase

	boardPos := make(map[string]math3d.Vec3, len(boards))
	for _, b := range boards {
		if !b.PositionMM.IsFinite() {
			continue
		}
		pos := math3d.Vec3{
			X: bayOriginCAD.X + b.PositionMM.X/1000.0,
			Y: bayOriginCAD.Y + b.PositionMM.Y/1000.0,
			Z: bayOriginCAD.Z + b.PositionMM.Z/1000.0,
		}
		boardPos[b.BoardID] = pos

		mb := BuildHardwareMesh(HardwareSpec{
			Category: "electronics",
			LengthM:  0.072,
			WidthM:   0.052,
			HeightM:  0.004,
		}, pos, compID)
		pid := uint32(1)
		standoffOffsets := [4][2]float64{{-0.028, -0.020}, {0.028, -0.020}, {-0.028, 0.020}, {0.028, 0.020}}
		for _, off := range standoffOffsets {
			stPts := []math3d.Vec3{
				{X: pos.X + off[0], Y: pos.Y + off[1], Z: pos.Z - 0.008},
				{X: pos.X + off[0], Y: pos.Y + off[1], Z: pos.Z - 0.002},
			}
			AppendPipePolyline(mb, stPts, 0.0022, compID, &pid)
		}
		mb.ComputeBBox()
		gjscene.RecalcSmoothNormals(mb, 0)
		parts = append(parts, HarnessPartMesh{
			Mesh:  mb,
			Role:  "electronics_pcb",
			Color: color.RGBA{R: 34, G: 118, B: 66, A: 255},
		})
		compID++
	}

	for _, bun := range bundles {
		pts := make([]math3d.Vec3, 0, len(bun.Waypoints3DMM)+2)
		for _, wp := range bun.Waypoints3DMM {
			if !wp.IsFinite() {
				continue
			}
			pts = append(pts, math3d.Vec3{
				X: bayOriginCAD.X + wp.X/1000.0,
				Y: bayOriginCAD.Y + wp.Y/1000.0,
				Z: bayOriginCAD.Z + wp.Z/1000.0,
			})
		}
		if len(pts) < 2 {
			p0, ok0 := boardPos[bun.FromBoardID]
			p1, ok1 := boardPos[bun.ToBoardID]
			if ok0 && ok1 {
				mid := math3d.Vec3{
					X: 0.5 * (p0.X + p1.X),
					Y: 0.5 * (p0.Y + p1.Y),
					Z: math.Max(p0.Z, p1.Z) + 0.018,
				}
				pts = []math3d.Vec3{p0, mid, p1}
			}
		}
		if len(pts) < 2 {
			continue
		}

		od := bun.OuterDiameterMM
		if math.IsNaN(od) || math.IsInf(od, 0) || od < 0 {
			od = 0
		}
		radiusM := math.Max(od/2000.0, minWireRadiusM)
		if radiusM > maxWireRadiusM {
			radiusM = maxWireRadiusM
		}

		mb := &gjscene.MeshBuffer{BBox: math3d.EmptyBBox3()}
		pid := uint32(1)
		AppendPipePolyline(mb, pts, radiusM, compID, &pid)
		mb.ComputeBBox()
		gjscene.RecalcSmoothNormals(mb, 0)

		parts = append(parts, HarnessPartMesh{
			Mesh:  mb,
			Role:  "electronics_harness",
			Color: HarnessBundleColor(bun),
		})
		compID++
	}

	return parts
}

// HarnessBundleColor selects a deterministic CAD jacket color for a harness bundle.
func HarnessBundleColor(bun HarnessBundleSpec) color.RGBA {
	sig := strings.ToLower(strings.TrimSpace(bun.SignalClass))
	proto := strings.ToLower(strings.TrimSpace(bun.Protocol))
	switch {
	case strings.Contains(sig, "power") || strings.Contains(proto, "28v") || strings.Contains(proto, "power"):
		return color.RGBA{R: 232, G: 93, B: 38, A: 255}
	case strings.Contains(sig, "rf") || bun.Shielded:
		return color.RGBA{R: 214, G: 168, B: 56, A: 255}
	case strings.Contains(proto, "can") || strings.Contains(proto, "arinc") || strings.Contains(proto, "1553"):
		return color.RGBA{R: 48, G: 174, B: 196, A: 255}
	default:
		return color.RGBA{R: 130, G: 146, B: 164, A: 255}
	}
}
