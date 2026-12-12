package cadmesh

import (
	"image/color"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// NozzleStyle selects the procedural engine/exhaust architecture.
type NozzleStyle string

const (
	NozzleTurkeyFeather   NozzleStyle = "turkey_feather"
	NozzleStealthSawtooth NozzleStyle = "stealth_sawtooth"
	NozzleStealth2D       NozzleStyle = "stealth_2d"
	NozzleTVC3D           NozzleStyle = "tvc_3d"
	NozzleHighBPRCowl     NozzleStyle = "high_bpr_cowl"
	NozzleVTOL4Nozzle     NozzleStyle = "vtol_4nozzle"
	NozzleTurboprop       NozzleStyle = "turboprop"
	NozzlePistonProp      NozzleStyle = "piston_prop"
)

// ValidNozzleStyle reports whether s is a supported procedural engine architecture.
func ValidNozzleStyle(s NozzleStyle) bool {
	switch s {
	case NozzleTurkeyFeather, NozzleStealthSawtooth, NozzleStealth2D, NozzleTVC3D,
		NozzleHighBPRCowl, NozzleVTOL4Nozzle, NozzleTurboprop, NozzlePistonProp:
		return true
	default:
		return false
	}
}

// EngineSpec is a domain-agnostic descriptor for procedural turbine, turbofan,
// VTOL vectored-thrust, turboprop, or piston-prop engine 3D mesh generation.
type EngineSpec struct {
	ID          string
	Style       NozzleStyle
	PositionCAD math3d.Vec3
	RotationDeg math3d.Vec3
	LengthM     float64
	WidthM      float64
	HeightM     float64
	Symmetric   bool
	External    bool
	PropBlades  int
	PropDiamM   float64
}

var (
	colorEngineCasing   = color.RGBA{R: 84, G: 92, B: 102, A: 255}
	colorEngineFan      = color.RGBA{R: 196, G: 206, B: 218, A: 255}
	colorEngineGearbox  = color.RGBA{R: 52, G: 58, B: 68, A: 255}
	colorEngineHotDuct  = color.RGBA{R: 76, G: 58, B: 48, A: 255}
	colorEngineFuelPipe = color.RGBA{R: 198, G: 158, B: 88, A: 255}
	colorEngineNozzle   = color.RGBA{R: 34, G: 38, B: 44, A: 255}
	colorEngineCowl     = color.RGBA{R: 194, G: 202, B: 212, A: 255}
	colorEngineProp     = color.RGBA{R: 43, G: 48, B: 56, A: 255}
	colorEngineSpinner  = color.RGBA{R: 208, G: 216, B: 224, A: 255}
)

type axialStation struct {
	x   float64
	ry  float64
	rz  float64
	exp float64
}

type annularStation struct {
	x    float64
	outY float64
	outZ float64
	inY  float64
	inZ  float64
	exp  float64
}

func instanceCentersAndRots(pos, rot math3d.Vec3, symmetric bool) ([]math3d.Vec3, []math3d.Vec3) {
	if !symmetric || math.Abs(pos.Y) < 1e-6 {
		return []math3d.Vec3{pos}, []math3d.Vec3{rot}
	}
	mirPos := math3d.Vec3{X: pos.X, Y: -pos.Y, Z: pos.Z}
	mirRot := math3d.Vec3{X: -rot.X, Y: rot.Y, Z: -rot.Z}
	return []math3d.Vec3{pos, mirPos}, []math3d.Vec3{rot, mirRot}
}

// BuildEngineParts constructs multi-part procedural 3D meshes for an EngineSpec.
// Symmetric specs emit mirrored twins across Y=0.
func BuildEngineParts(spec EngineSpec, compID uint32) []scene.MovingPartMesh {
	style := spec.Style
	if !ValidNozzleStyle(style) {
		style = NozzleTurkeyFeather
	}

	L := sanitizeDim(spec.LengthM, 2.0)
	W := sanitizeDim(spec.WidthM, 0.8)
	H := sanitizeDim(spec.HeightM, 0.8)

	centers, rots := instanceCentersAndRots(spec.PositionCAD, spec.RotationDeg, spec.Symmetric)
	parts := make([]scene.MovingPartMesh, 0, len(centers)*6)

	for i, c := range centers {
		rot := rots[i]
		var proc []scene.MovingPartMesh
		switch style {
		case NozzleHighBPRCowl:
			proc = buildHighBPRParts(c, L, W, H, compID, spec.External)
		case NozzleVTOL4Nozzle:
			proc = buildVTOL4NozzleParts(c, L, W, H, compID, spec.External)
		case NozzleTurboprop, NozzlePistonProp:
			proc = buildPropEngineParts(c, L, W, H, spec, style, compID, spec.External)
		default:
			proc = buildFighterTurbofanParts(c, L, W, H, style, compID, spec.External)
		}
		if rot.X != 0 || rot.Y != 0 || rot.Z != 0 {
			for j := range proc {
				rotateMeshBufferAbout(proc[j].Mesh, c, rot)
			}
		}
		parts = append(parts, proc...)
	}
	return parts
}

// BuildEngineMesh constructs a single combined outward-CCW-wound MeshBuffer
// for an EngineSpec, merging all sub-assemblies from BuildEngineParts.
func BuildEngineMesh(spec EngineSpec, compID uint32) *scene.MeshBuffer {
	parts := BuildEngineParts(spec, compID)
	out := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	for _, p := range parts {
		if p.Mesh == nil || len(p.Mesh.Indices) == 0 {
			continue
		}
		base := uint32(len(out.Positions) / 3)
		out.Positions = append(out.Positions, p.Mesh.Positions...)
		out.Normals = append(out.Normals, p.Mesh.Normals...)
		for _, idx := range p.Mesh.Indices {
			out.Indices = append(out.Indices, base+idx)
		}
		out.ComponentID = append(out.ComponentID, p.Mesh.ComponentID...)
		out.PanelID = append(out.PanelID, p.Mesh.PanelID...)
	}
	out.ComputeBBox()
	out.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
	return out
}

func sanitizeDim(val, fallback float64) float64 {
	if !math.IsNaN(val) && !math.IsInf(val, 0) && val > 0.05 {
		return val
	}
	return fallback
}

func makePart(mb *scene.MeshBuffer, role string, col color.RGBA, external bool) scene.MovingPartMesh {
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultSmoothCreaseAngleDeg)
	return scene.MovingPartMesh{
		Mesh:     mb,
		Role:     role,
		Color:    col,
		External: external,
	}
}

func buildFighterTurbofanParts(
	c math3d.Vec3,
	L, W, H float64,
	style NozzleStyle,
	compID uint32,
	external bool,
) []scene.MovingPartMesh {
	x0 := c.X - 0.5*L
	ry := 0.5 * W
	rz := 0.5 * H
	rMean := 0.5 * (ry + rz)
	panelID := uint32(1)

	fanMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(fanMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.010*L, ry: 0.014 * ry, rz: 0.014 * rz, exp: 2},
		{x: x0 + 0.036*L, ry: 0.135 * ry, rz: 0.135 * rz, exp: 2},
		{x: x0 + 0.072*L, ry: 0.235 * ry, rz: 0.235 * rz, exp: 2},
		{x: x0 + 0.114*L, ry: 0.295 * ry, rz: 0.295 * rz, exp: 2},
	}, 18, compID, &panelID)
	appendTwistedFanBlades(
		fanMB,
		x0+0.074*L, c.Y, c.Z,
		0.26*rMean, 0.87*rMean, 0.052*L,
		20,
		52.0*math.Pi/180.0, 24.0*math.Pi/180.0,
		compID, &panelID,
	)
	appendFanBlades(
		fanMB,
		x0+0.126*L, c.Y, c.Z,
		0.33*rMean, 0.87*rMean, 0.025*L,
		16,
		-18.0*math.Pi/180.0,
		compID, &panelID,
	)

	caseMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendAnnularLoft(caseMB, c.Y, c.Z, []annularStation{
		{x: x0 + 0.000*L, outY: 0.94 * ry, outZ: 0.94 * rz, inY: 0.90 * ry, inZ: 0.90 * rz},
		{x: x0 + 0.012*L, outY: 0.99 * ry, outZ: 0.99 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
		{x: x0 + 0.032*L, outY: 0.99 * ry, outZ: 0.99 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
		{x: x0 + 0.040*L, outY: 0.94 * ry, outZ: 0.94 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
		{x: x0 + 0.144*L, outY: 0.95 * ry, outZ: 0.95 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
		{x: x0 + 0.150*L, outY: 1.02 * ry, outZ: 1.02 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
		{x: x0 + 0.164*L, outY: 1.02 * ry, outZ: 1.02 * rz, inY: 0.88 * ry, inZ: 0.88 * rz},
	}, 24, compID, &panelID)
	appendLoft(caseMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.156*L, ry: 0.90 * ry, rz: 0.90 * rz, exp: 2},
		{x: x0 + 0.252*L, ry: 0.86 * ry, rz: 0.86 * rz, exp: 2},
		{x: x0 + 0.258*L, ry: 0.95 * ry, rz: 0.95 * rz, exp: 2},
		{x: x0 + 0.272*L, ry: 0.95 * ry, rz: 0.95 * rz, exp: 2},
		{x: x0 + 0.278*L, ry: 0.82 * ry, rz: 0.82 * rz, exp: 2},
		{x: x0 + 0.330*L, ry: 0.85 * ry, rz: 0.85 * rz, exp: 2},
		{x: x0 + 0.340*L, ry: 0.80 * ry, rz: 0.80 * rz, exp: 2},
		{x: x0 + 0.380*L, ry: 0.83 * ry, rz: 0.83 * rz, exp: 2},
		{x: x0 + 0.390*L, ry: 0.78 * ry, rz: 0.78 * rz, exp: 2},
		{x: x0 + 0.428*L, ry: 0.79 * ry, rz: 0.79 * rz, exp: 2},
		{x: x0 + 0.434*L, ry: 0.93 * ry, rz: 0.93 * rz, exp: 2},
		{x: x0 + 0.448*L, ry: 0.93 * ry, rz: 0.93 * rz, exp: 2},
		{x: x0 + 0.456*L, ry: 0.84 * ry, rz: 0.84 * rz, exp: 2},
		{x: x0 + 0.512*L, ry: 0.88 * ry, rz: 0.88 * rz, exp: 2},
		{x: x0 + 0.562*L, ry: 0.85 * ry, rz: 0.85 * rz, exp: 2},
		{x: x0 + 0.568*L, ry: 0.94 * ry, rz: 0.94 * rz, exp: 2},
		{x: x0 + 0.582*L, ry: 0.94 * ry, rz: 0.94 * rz, exp: 2},
		{x: x0 + 0.588*L, ry: 0.86 * ry, rz: 0.86 * rz, exp: 2},
		{x: x0 + 0.642*L, ry: 0.86 * ry, rz: 0.86 * rz, exp: 2},
		{x: x0 + 0.648*L, ry: 0.94 * ry, rz: 0.94 * rz, exp: 2},
		{x: x0 + 0.662*L, ry: 0.94 * ry, rz: 0.94 * rz, exp: 2},
		{x: x0 + 0.668*L, ry: 0.88 * ry, rz: 0.88 * rz, exp: 2},
		{x: x0 + 0.710*L, ry: 0.88 * ry, rz: 0.88 * rz, exp: 2},
		{x: x0 + 0.716*L, ry: 0.95 * ry, rz: 0.95 * rz, exp: 2},
		{x: x0 + 0.728*L, ry: 0.95 * ry, rz: 0.95 * rz, exp: 2},
	}, 24, compID, &panelID)
	appendAnnularLoft(caseMB, c.Y, c.Z, []annularStation{
		{x: x0 + 0.724*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
		{x: x0 + 0.758*L, outY: 0.91 * ry, outZ: 0.91 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
		{x: x0 + 0.768*L, outY: 0.88 * ry, outZ: 0.88 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
		{x: x0 + 0.784*L, outY: 0.95 * ry, outZ: 0.95 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
		{x: x0 + 0.798*L, outY: 0.95 * ry, outZ: 0.95 * rz, inY: 0.80 * ry, inZ: 0.80 * rz},
	}, 24, compID, &panelID)
	appendFlangeBoltBosses(caseMB, x0+0.157*L, c.Y, c.Z, 1.01*ry, 1.01*rz, 0.013*L, 10, compID, &panelID)
	appendFlangeBoltBosses(caseMB, x0+0.265*L, c.Y, c.Z, 0.94*ry, 0.94*rz, 0.012*L, 10, compID, &panelID)
	appendFlangeBoltBosses(caseMB, x0+0.441*L, c.Y, c.Z, 0.92*ry, 0.92*rz, 0.012*L, 10, compID, &panelID)
	appendFlangeBoltBosses(caseMB, x0+0.575*L, c.Y, c.Z, 0.93*ry, 0.93*rz, 0.012*L, 10, compID, &panelID)
	appendFlangeBoltBosses(caseMB, x0+0.722*L, c.Y, c.Z, 0.94*ry, 0.94*rz, 0.012*L, 10, compID, &panelID)
	for _, side := range []float64{-1.0, 1.0} {
		railCenter := math3d.Vec3{X: x0 + 0.34*L, Y: c.Y + side*0.84*ry, Z: c.Z}
		appendBox(caseMB, railCenter, 0.16*L, 0.05*ry, 0.045*rz, compID, &panelID)
	}

	hotMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendAfterburnerInterior(hotMB, x0, L, c.Y, c.Z, 0.88*ry, 0.88*rz, compID, &panelID)

	pipeMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendExternalPlumbingAndVSV(pipeMB, x0, L, c.Y, c.Z, ry, rz, compID, &panelID)

	gbMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendAccessoryGearboxAndFADEC(gbMB, x0, L, c.Y, c.Z, ry, rz, compID, &panelID)

	nozMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	switch style {
	case NozzleStealthSawtooth:
		appendSawtoothNozzle(nozMB, x0+0.785*L, x0+L, c.Y, c.Z, 0.90*ry, 0.90*rz, 16, compID, &panelID)
	case NozzleStealth2D:
		appendStealth2DNozzle(nozMB, x0+0.780*L, x0+L, c.Y, c.Z, 0.92*ry, 0.92*rz, compID, &panelID)
	case NozzleTVC3D:
		appendTVC3DNozzle(nozMB, x0+0.785*L, x0+L, c.Y, c.Z, 0.90*ry, 0.90*rz, 16, compID, &panelID)
	default:
		appendTurkeyFeatherNozzle(nozMB, x0+0.785*L, x0+L, c.Y, c.Z, 0.90*ry, 0.90*rz, 16, compID, &panelID)
	}

	return []scene.MovingPartMesh{
		makePart(fanMB, "hw_engine_fan", colorEngineFan, external),
		makePart(caseMB, "hw_engine_core", colorEngineCasing, external),
		makePart(hotMB, "hw_engine_flameholder", colorEngineHotDuct, external),
		makePart(pipeMB, "hw_engine_pipes", colorEngineFuelPipe, external),
		makePart(gbMB, "hw_engine_gearbox", colorEngineGearbox, external),
		makePart(nozMB, "hw_engine_nozzle", colorEngineNozzle, external),
	}
}

func buildHighBPRParts(
	c math3d.Vec3,
	L, W, H float64,
	compID uint32,
	external bool,
) []scene.MovingPartMesh {
	x0 := c.X - 0.5*L
	ry := 0.5 * W
	rz := 0.5 * H
	rMean := 0.5 * (ry + rz)
	panelID := uint32(1)

	cowlMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(cowlMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.00*L, ry: 0.84 * ry, rz: 0.84 * rz, exp: 2},
		{x: x0 + 0.08*L, ry: 0.96 * ry, rz: 0.96 * rz, exp: 2},
		{x: x0 + 0.28*L, ry: 1.00 * ry, rz: 1.00 * rz, exp: 2},
		{x: x0 + 0.55*L, ry: 0.95 * ry, rz: 0.95 * rz, exp: 2},
		{x: x0 + 0.72*L, ry: 0.82 * ry, rz: 0.82 * rz, exp: 2},
	}, 24, compID, &panelID)

	fanMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(fanMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.03*L, ry: 0.02 * ry, rz: 0.02 * rz, exp: 2},
		{x: x0 + 0.10*L, ry: 0.18 * ry, rz: 0.18 * rz, exp: 2},
		{x: x0 + 0.18*L, ry: 0.26 * ry, rz: 0.26 * rz, exp: 2},
	}, 14, compID, &panelID)
	appendFanBlades(fanMB, x0+0.13*L, c.Y, c.Z, 0.24*rMean, 0.84*rMean, 0.06*L, 14, 0.55, compID, &panelID)

	coreMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(coreMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.58*L, ry: 0.62 * ry, rz: 0.62 * rz, exp: 2},
		{x: x0 + 0.76*L, ry: 0.52 * ry, rz: 0.52 * rz, exp: 2},
		{x: x0 + 0.88*L, ry: 0.40 * ry, rz: 0.40 * rz, exp: 2},
	}, 20, compID, &panelID)

	plugMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(plugMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.82*L, ry: 0.26 * ry, rz: 0.26 * rz, exp: 2},
		{x: x0 + 0.92*L, ry: 0.16 * ry, rz: 0.16 * rz, exp: 2},
		{x: x0 + 1.00*L, ry: 0.03 * ry, rz: 0.03 * rz, exp: 2},
	}, 16, compID, &panelID)

	return []scene.MovingPartMesh{
		makePart(cowlMB, "hw_engine", colorEngineCowl, external),
		makePart(fanMB, "hw_engine_fan", colorEngineFan, external),
		makePart(coreMB, "hw_engine_hot", colorEngineHotDuct, external),
		makePart(plugMB, "hw_engine_nozzle", colorEngineNozzle, external),
	}
}

func buildVTOL4NozzleParts(
	c math3d.Vec3,
	L, W, H float64,
	compID uint32,
	external bool,
) []scene.MovingPartMesh {
	x0 := c.X - 0.5*L
	ry := 0.5 * W
	rz := 0.5 * H
	rMean := 0.5 * (ry + rz)
	panelID := uint32(1)

	fanMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(fanMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.00*L, ry: 0.02 * ry, rz: 0.02 * rz, exp: 2},
		{x: x0 + 0.10*L, ry: 0.26 * ry, rz: 0.26 * rz, exp: 2},
	}, 14, compID, &panelID)
	appendFanBlades(fanMB, x0+0.08*L, c.Y, c.Z, 0.24*rMean, 0.86*rMean, 0.05*L, 12, 0.60, compID, &panelID)

	coreMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(coreMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.04*L, ry: 0.90 * ry, rz: 0.90 * rz, exp: 2},
		{x: x0 + 0.24*L, ry: 0.98 * ry, rz: 0.98 * rz, exp: 2},
		{x: x0 + 0.50*L, ry: 0.88 * ry, rz: 0.88 * rz, exp: 2},
		{x: x0 + 0.82*L, ry: 0.84 * ry, rz: 0.84 * rz, exp: 2},
		{x: x0 + 1.00*L, ry: 0.24 * ry, rz: 0.24 * rz, exp: 2},
	}, 20, compID, &panelID)

	nozMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	elbowR := 0.24 * rMean
	elbowLen := 0.17 * L
	for _, xFrac := range []float64{0.34, 0.68} {
		for _, side := range []float64{-1.0, 1.0} {
			origin := math3d.Vec3{
				X: x0 + xFrac*L,
				Y: c.Y + side*0.78*ry,
				Z: c.Z - 0.08*rz,
			}
			dirOut := math3d.Vec3{X: 0.35, Y: side * 0.88, Z: -0.32}.Normalized()
			dirExit := math3d.Vec3{X: 0.72, Y: side * 0.22, Z: -0.66}.Normalized()
			mid := origin.Add(dirOut.Scale(0.45 * elbowLen))
			end := mid.Add(dirExit.Scale(0.75 * elbowLen))
			appendTubeSegment(nozMB, origin, mid, elbowR, elbowR*0.92, 10, compID, &panelID)
			appendTubeSegment(nozMB, mid, end, elbowR*0.92, elbowR*0.72, 10, compID, &panelID)
		}
	}

	return []scene.MovingPartMesh{
		makePart(fanMB, "hw_engine_fan", colorEngineFan, external),
		makePart(coreMB, "hw_engine", colorEngineCasing, external),
		makePart(nozMB, "hw_engine_nozzle", colorEngineNozzle, external),
	}
}

func buildPropEngineParts(
	c math3d.Vec3,
	L, W, H float64,
	spec EngineSpec,
	style NozzleStyle,
	compID uint32,
	external bool,
) []scene.MovingPartMesh {
	x0 := c.X - 0.5*L
	ry := 0.5 * W
	rz := 0.5 * H
	panelID := uint32(1)

	spinMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendLoft(spinMB, c.Y, c.Z, []axialStation{
		{x: x0 + 0.00*L, ry: 0.02 * ry, rz: 0.02 * rz, exp: 2},
		{x: x0 + 0.11*L, ry: 0.36 * ry, rz: 0.36 * rz, exp: 2},
		{x: x0 + 0.22*L, ry: 0.56 * ry, rz: 0.56 * rz, exp: 2},
	}, 16, compID, &panelID)

	caseMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	if style == NozzlePistonProp {
		appendLoft(caseMB, c.Y, c.Z, []axialStation{
			{x: x0 + 0.22*L, ry: 0.65 * ry, rz: 0.65 * rz, exp: 4},
			{x: x0 + 0.40*L, ry: 0.96 * ry, rz: 0.88 * rz, exp: 4},
			{x: x0 + 0.85*L, ry: 0.96 * ry, rz: 0.88 * rz, exp: 4},
			{x: x0 + 1.00*L, ry: 0.72 * ry, rz: 0.70 * rz, exp: 4},
		}, 16, compID, &panelID)
	} else {
		appendLoft(caseMB, c.Y, c.Z, []axialStation{
			{x: x0 + 0.22*L, ry: 0.62 * ry, rz: 0.62 * rz, exp: 2},
			{x: x0 + 0.38*L, ry: 0.88 * ry, rz: 0.88 * rz, exp: 2},
			{x: x0 + 0.62*L, ry: 0.98 * ry, rz: 0.98 * rz, exp: 2},
			{x: x0 + 0.86*L, ry: 0.86 * ry, rz: 0.86 * rz, exp: 2},
			{x: x0 + 1.00*L, ry: 0.66 * ry, rz: 0.66 * rz, exp: 2},
		}, 18, compID, &panelID)
	}

	exhMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	stubR := 0.16 * math.Min(ry, rz)
	for _, side := range []float64{-1.0, 1.0} {
		p0 := math3d.Vec3{X: x0 + 0.42*L, Y: c.Y + side*0.72*ry, Z: c.Z - 0.10*rz}
		p1 := math3d.Vec3{X: x0 + 0.58*L, Y: c.Y + side*1.02*ry, Z: c.Z - 0.16*rz}
		appendTubeSegment(exhMB, p0, p1, stubR, stubR*0.85, 8, compID, &panelID)
	}

	nBlades := spec.PropBlades
	if nBlades < 2 {
		if style == NozzlePistonProp {
			nBlades = 3
		} else {
			nBlades = 4
		}
	}
	if nBlades > 6 {
		nBlades = 6
	}
	propDiam := spec.PropDiamM
	if math.IsNaN(propDiam) || math.IsInf(propDiam, 0) || propDiam <= 0.1 {
		propDiam = 2.2 * math.Max(W, H)
	}
	propRadius := 0.5 * propDiam
	hubRadius := math.Min(0.45*math.Min(ry, rz), 0.22*propRadius)

	propMB := &scene.MeshBuffer{BBox: math3d.EmptyBBox3()}
	appendTwistedPropeller(propMB, x0+0.14*L, c.Y, c.Z, hubRadius, propRadius, nBlades, compID, &panelID)

	return []scene.MovingPartMesh{
		makePart(spinMB, "hw_engine_spinner", colorEngineSpinner, external),
		makePart(caseMB, "hw_engine", colorEngineCasing, external),
		makePart(exhMB, "hw_engine_hot", colorEngineHotDuct, external),
		makePart(propMB, "hw_engine_prop", colorEngineProp, external),
	}
}

func appendLoft(
	mb *scene.MeshBuffer,
	cy, cz float64,
	stations []axialStation,
	nSeg int,
	compID uint32,
	panelID *uint32,
) {
	if len(stations) < 2 || nSeg < 3 {
		return
	}
	rings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		rings[i] = evalStationRing(st.x, cy, cz, st.ry, st.rz, st.exp, nSeg)
	}
	for i := 0; i < len(rings)-1; i++ {
		r0, r1 := rings[i], rings[i+1]
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			appendQuad(mb, r0[k], r0[kn], r1[kn], r1[k], compID, panelID)
		}
	}
	fwdC := math3d.Vec3{X: stations[0].x, Y: cy, Z: cz}
	rFirst := rings[0]
	for k := 0; k < nSeg; k++ {
		kn := (k + 1) % nSeg
		appendTri(mb, fwdC, rFirst[kn], rFirst[k], compID, *panelID)
		*panelID++
	}
	aftC := math3d.Vec3{X: stations[len(stations)-1].x, Y: cy, Z: cz}
	rLast := rings[len(rings)-1]
	for k := 0; k < nSeg; k++ {
		kn := (k + 1) % nSeg
		appendTri(mb, aftC, rLast[k], rLast[kn], compID, *panelID)
		*panelID++
	}
}

func evalStationRing(x, cy, cz, ry, rz, exp float64, nSeg int) []math3d.Vec3 {
	ring := make([]math3d.Vec3, nSeg)
	useSuper := exp > 2.01
	inv := 2.0 / math.Max(exp, 2.0)
	for k := 0; k < nSeg; k++ {
		th := 2.0 * math.Pi * float64(k) / float64(nSeg)
		ct, st := math.Cos(th), math.Sin(th)
		if useSuper {
			ring[k] = math3d.Vec3{
				X: x,
				Y: cy + ry*signPow(ct, inv),
				Z: cz + rz*signPow(st, inv),
			}
		} else {
			ring[k] = math3d.Vec3{
				X: x,
				Y: cy + ry*ct,
				Z: cz + rz*st,
			}
		}
	}
	return ring
}

func appendFanBlades(
	mb *scene.MeshBuffer,
	x, cy, cz, rHub, rTip, chord float64,
	nBlades int,
	pitchRad float64,
	compID uint32,
	panelID *uint32,
) {
	thick := math.Max(chord*0.16, 0.004)
	cp, sp := math.Cos(pitchRad), math.Sin(pitchRad)
	for i := 0; i < nBlades; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nBlades)
		rad := math3d.Vec3{X: 0, Y: math.Cos(th), Z: math.Sin(th)}
		tan := math3d.Vec3{X: 0, Y: -math.Sin(th), Z: math.Cos(th)}
		ax := math3d.Vec3{X: 1, Y: 0, Z: 0}

		chordDir := ax.Scale(cp).Add(tan.Scale(sp))
		thickDir := ax.Scale(sp).Add(tan.Scale(-cp))

		center := math3d.Vec3{X: x, Y: cy, Z: cz}
		root := center.Add(rad.Scale(rHub))
		tip := center.Add(rad.Scale(rTip))

		hc := 0.5 * chord
		ht := 0.5 * thick
		b0 := root.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(-ht))
		b1 := root.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(-ht))
		b2 := root.Add(chordDir.Scale(+hc)).Add(thickDir.Scale(+ht))
		b3 := root.Add(chordDir.Scale(-hc)).Add(thickDir.Scale(+ht))

		hcTip := 0.62 * chord
		htTip := 0.35 * thick
		t0 := tip.Add(chordDir.Scale(-hcTip)).Add(thickDir.Scale(-htTip))
		t1 := tip.Add(chordDir.Scale(+hcTip)).Add(thickDir.Scale(-htTip))
		t2 := tip.Add(chordDir.Scale(+hcTip)).Add(thickDir.Scale(+htTip))
		t3 := tip.Add(chordDir.Scale(-hcTip)).Add(thickDir.Scale(+htTip))

		appendOrientedPrism(mb, b0, b1, b2, b3, t0, t1, t2, t3, compID, panelID)
	}
}

func appendAnnularLoft(
	mb *scene.MeshBuffer,
	cy, cz float64,
	stations []annularStation,
	nSeg int,
	compID uint32,
	panelID *uint32,
) {
	if len(stations) < 2 || nSeg < 3 {
		return
	}
	outRings := make([][]math3d.Vec3, len(stations))
	inRings := make([][]math3d.Vec3, len(stations))
	for i, st := range stations {
		exp := st.exp
		if exp < 2.0 {
			exp = 2.0
		}
		outRings[i] = evalStationRing(st.x, cy, cz, st.outY, st.outZ, exp, nSeg)
		inRings[i] = evalStationRing(st.x, cy, cz, st.inY, st.inZ, exp, nSeg)
	}
	for i := 0; i < len(stations)-1; i++ {
		o0, o1 := outRings[i], outRings[i+1]
		n0, n1 := inRings[i], inRings[i+1]
		for k := 0; k < nSeg; k++ {
			kn := (k + 1) % nSeg
			appendQuad(mb, o0[k], o0[kn], o1[kn], o1[k], compID, panelID)
			appendQuad(mb, n0[k], n1[k], n1[kn], n0[kn], compID, panelID)
		}
	}
	oFirst, nFirst := outRings[0], inRings[0]
	for k := 0; k < nSeg; k++ {
		kn := (k + 1) % nSeg
		appendQuad(mb, nFirst[k], nFirst[kn], oFirst[kn], oFirst[k], compID, panelID)
	}
	last := len(stations) - 1
	oLast, nLast := outRings[last], inRings[last]
	for k := 0; k < nSeg; k++ {
		kn := (k + 1) % nSeg
		appendQuad(mb, oLast[k], oLast[kn], nLast[kn], nLast[k], compID, panelID)
	}
}

func appendTorusRing(
	mb *scene.MeshBuffer,
	x, cy, cz, majorRY, majorRZ, minorR float64,
	nRing, nTube int,
	compID uint32,
	panelID *uint32,
) {
	if nRing < 3 || nTube < 3 || minorR <= 1e-6 {
		return
	}
	pts := make([][]math3d.Vec3, nRing)
	for i := 0; i < nRing; i++ {
		th := 2.0 * math.Pi * float64(i) / float64(nRing)
		ct, st := math.Cos(th), math.Sin(th)
		cx := x
		cyRing := cy + majorRY*ct
		czRing := cz + majorRZ*st

		pts[i] = make([]math3d.Vec3, nTube)
		for j := 0; j < nTube; j++ {
			phi := 2.0 * math.Pi * float64(j) / float64(nTube)
			cp, sp := math.Cos(phi), math.Sin(phi)
			pts[i][j] = math3d.Vec3{
				X: cx + minorR*sp,
				Y: cyRing + minorR*cp*ct,
				Z: czRing + minorR*cp*st,
			}
		}
	}
	for i := 0; i < nRing; i++ {
		in := (i + 1) % nRing
		for j := 0; j < nTube; j++ {
			jn := (j + 1) % nTube
			appendQuad(mb, pts[i][j], pts[in][j], pts[in][jn], pts[i][jn], compID, panelID)
		}
	}
}
