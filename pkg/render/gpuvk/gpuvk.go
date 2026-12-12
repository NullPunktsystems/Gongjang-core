// Package gpuvk provides Aperture's pure Hardware Vulkan (1.2/1.3/1.4 + 4x MSAA)
// offscreen 3D CAD/CAE viewport renderer with embedded SPIR-V shaders and zero
// external Go dependencies.
package gpuvk

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

// ErrUnavailable is returned when hardware Vulkan rendering is not available on
// the current platform, build configuration (e.g. CGO_ENABLED=0), or headless
// environment without a Vulkan ICD.
var ErrUnavailable = errors.New("gpuvk: hardware Vulkan renderer unavailable")

// gpuVertex matches VkMeshVertex in vk_engine.h byte-for-byte (76 bytes).
type gpuVertex struct {
	px, py, pz          float32
	nx, ny, nz          float32
	r, g, b, a          float32
	met, rough, sp, scl float32
	rr, rg, rb, rStr    float32
	pickID              uint32
}

// lineVertex matches VkLineVertex in vk_engine.h byte-for-byte (32 bytes).
type lineVertex struct {
	px, py, pz float32
	r, g, b, a float32
	fadeRadius float32
}

const (
	maxGPUDecals  = 4
	decalTileSize = 512
)

// gpuDecalProj matches VkDecalProj in vk_engine.h byte-for-byte (64 bytes).
type gpuDecalProj struct {
	anchorAndOp [4]float32
	sizeAndRot  [4]float32
	uvRect      [4]float32
	flags       [4]int32
}

// gpuDecalUBO matches VkDecalUBO in vk_engine.h byte-for-byte (304 bytes).
type gpuDecalUBO struct {
	count   int32
	pad     [3]int32
	bboxMin [4]float32
	bboxMax [4]float32
	decals  [maxGPUDecals]gpuDecalProj
}

type meshCacheKey struct {
	sceneVersion    uint64
	shading         swrast.ShadingMode
	viewportShading ViewportShadingMode
	selectedComp    uint32
	focusCompID     uint32
	focusSymCompID  uint32
	focusDimQuant   uint16
	darkTheme       bool
	hasLivery       bool
	hasAero         bool
	colormapName    string
}

func isFocusActive(s *scene.Scene) bool {
	return s != nil && (s.FocusCompID != 0 || s.FocusHardwareID != "") && s.FocusDimAlpha > 0 && s.FocusDimAlpha < 0.99
}

func isFocusedComp(s *scene.Scene, compID uint32) bool {
	if s == nil || compID == 0 {
		return false
	}
	return compID == s.FocusCompID || (s.FocusSymCompID != 0 && compID == s.FocusSymCompID)
}

func meshFirstCompID(m *scene.MeshBuffer) uint32 {
	if m != nil && len(m.ComponentID) > 0 {
		return m.ComponentID[0]
	}
	return 0
}

type builtSceneGeometry struct {
	opaqueVerts      []gpuVertex
	wireVerts        []gpuVertex
	translucentVerts []gpuVertex
	gridLines        []lineVertex
	overlayLines     []lineVertex
	gridCenter       [3]float32
	wireColor        [4]float32
	decalUBO         gpuDecalUBO
	decalAtlasRGBA   []byte
	decalAtlasW      int
	decalAtlasH      int
}

func colormapID(name string) int32 {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "turbo":
		return 2
	case "coolwarm", "cp":
		return 3
	case "inferno", "cf", "heat":
		return 4
	default:
		return 1 // viridis
	}
}

func isBlankLivery(liv *livery.LiverySpec) bool {
	if liv == nil {
		return true
	}
	id := strings.ToLower(strings.TrimSpace(liv.ID))
	scheme := strings.ToLower(strings.TrimSpace(liv.BaseScheme))
	hasOverrides := len(liv.Decals) > 0 || len(liv.ComponentMaterials) > 0
	if id == "blank" || id == "primer" || id == "bare" || id == "cad_primer" || id == "cad_primer_gray" {
		return !hasOverrides
	}
	if scheme == "cad_primer" || scheme == "blank" {
		return !hasOverrides
	}
	return id == "" && !hasOverrides
}

func isCADPrimerScheme(liv *livery.LiverySpec) bool {
	if liv == nil {
		return true
	}
	id := strings.ToLower(strings.TrimSpace(liv.ID))
	scheme := strings.ToLower(strings.TrimSpace(liv.BaseScheme))
	return id == "blank" || id == "primer" || id == "bare" || id == "cad_primer" || id == "cad_primer_gray" ||
		scheme == "cad_primer" || scheme == "blank"
}

func hasExplicitComponentMaterial(liv *livery.LiverySpec, compName, role string) bool {
	if liv == nil || len(liv.ComponentMaterials) == 0 {
		return false
	}
	if _, ok := liv.ComponentMaterials[compName]; ok {
		return true
	}
	if _, ok := liv.ComponentMaterials[role]; ok {
		return true
	}
	if _, ok := liv.ComponentMaterials["fuselage"]; ok {
		return true
	}
	return false
}

func defaultEmptyGridBBox() math3d.BBox3 {
	return math3d.BBox3{
		Min: math3d.Vec3{X: -40, Y: -40, Z: 0},
		Max: math3d.Vec3{X: 40, Y: 40, Z: 0},
	}
}

func effectiveViewportShadingMode(shading swrast.ShadingMode, mode ViewportShadingMode) ViewportShadingMode {
	if shading == swrast.ShadingWireframeHLR {
		return ShadingWireframe
	}
	if shading != swrast.ShadingMatte {
		return ShadingPBR
	}
	return mode
}

func buildSceneGeometry(s *scene.Scene, opts swrast.Options) builtSceneGeometry {
	return buildSceneGeometryWithMode(s, opts, ShadingPBR)
}

func buildSceneGeometryWithMode(s *scene.Scene, opts swrast.Options, viewMode ViewportShadingMode) builtSceneGeometry {
	var out builtSceneGeometry
	if s == nil {
		return out
	}

	effMode := effectiveViewportShadingMode(opts.Shading, viewMode)
	if effMode == ShadingWireframe {
		if opts.DarkTheme {
			out.wireColor = [4]float32{30.0 / 255.0, 35.0 / 255.0, 43.0 / 255.0, 1.0}
		} else {
			out.wireColor = [4]float32{232.0 / 255.0, 237.0 / 255.0, 243.0 / 255.0, 1.0}
		}
	} else if opts.DarkTheme {
		out.wireColor = [4]float32{165.0 / 255.0, 185.0 / 255.0, 210.0 / 255.0, 0.85}
	} else {
		out.wireColor = [4]float32{35.0 / 255.0, 44.0 / 255.0, 56.0 / 255.0, 0.85}
	}

	failingComps := s.ResolvedFailingComps()
	focusOn := isFocusActive(s)
	focusDim := s.FocusDimAlpha
	if opts.Shading == swrast.ShadingXRay {
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			if strings.EqualFold(hp.Role, "hw_exhaust_plume") {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s.SelectedComp, nil, math3d.BBox3{}, opts, false, 0)
				continue
			}
			out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, hp, s.SelectedComp, nil, math3d.BBox3{}, opts, true, 0)
		}
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			_, out.translucentVerts = appendPrimaryVerts(out.translucentVerts, out.translucentVerts, s.Primary, s.Aero, s.SelectedComp, failingComps, nil, nil, opts, false, s, false)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s.SelectedComp, nil, math3d.BBox3{}, opts, false, 0)
		}
	} else {
		var liv *livery.LiverySpec
		if opts.Shading == swrast.ShadingMatte && !isBlankLivery(s.Livery) {
			liv = s.Livery
		}
		var primaryBBox math3d.BBox3
		emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
		if !emptyPrimary {
			primaryBBox = s.Primary.BBox
		}
		cpuLiv := liv
		if liv != nil && len(liv.Decals) > 0 {
			out.decalUBO, out.decalAtlasRGBA, out.decalAtlasW, out.decalAtlasH, cpuLiv = buildGPUDecals(liv, primaryBBox)
		}
		if !emptyPrimary {
			start := len(out.opaqueVerts)
			out.opaqueVerts, out.translucentVerts = appendPrimaryVerts(out.opaqueVerts, out.translucentVerts, s.Primary, s.Aero, s.SelectedComp, failingComps, cpuLiv, s.CompNames, opts, false, s, focusOn)
			if opts.Shading == swrast.ShadingWireframeHLR {
				out.wireVerts = append(out.wireVerts, out.opaqueVerts[start:]...)
			}
		}

		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			hwComp := meshFirstCompID(hp.Mesh)
			isFocusedHW := focusOn && isFocusedComp(s, hwComp)
			if !emptyPrimary && !isFocusedHW && !hp.External && !isAlwaysVisibleHardwareRole(hp.Role) {
				continue
			}
			if focusOn && !isFocusedHW {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s.SelectedComp, nil, primaryBBox, opts, false, focusDim)
				continue
			}
			_, _, _, alpha, _, _, _, _, _ := movingPartStyle(hp.Role, hp.Color, hp.Deflected)
			if !isFocusedHW && alpha < 0.999 {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s.SelectedComp, nil, primaryBBox, opts, false, 0)
				continue
			}
			start := len(out.opaqueVerts)
			out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, hp, s.SelectedComp, nil, primaryBBox, opts, isFocusedHW, 0)
			if opts.Shading == swrast.ShadingWireframeHLR {
				out.wireVerts = append(out.wireVerts, out.opaqueVerts[start:]...)
			}
		}

		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			mpComp := meshFirstCompID(mp.Mesh)
			if focusOn && !isFocusedComp(s, mpComp) {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s.SelectedComp, nil, primaryBBox, opts, false, focusDim)
				continue
			}
			_, _, _, alpha, _, _, _, _, _ := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
			if alpha < 0.999 {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s.SelectedComp, nil, primaryBBox, opts, false, 0)
			} else {
				start := len(out.opaqueVerts)
				out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, mp, s.SelectedComp, cpuLiv, primaryBBox, opts, false, 0)
				if opts.Shading == swrast.ShadingWireframeHLR {
					out.wireVerts = append(out.wireVerts, out.opaqueVerts[start:]...)
				}
			}
		}
	}

	if s.VortexSheet != nil && len(s.VortexSheet.Quads) >= 4 {
		lut := colormap.Lookup(opts.ColormapName)
		out.translucentVerts = appendVortexSheetVerts(out.translucentVerts, s.VortexSheet, lut)
	}

	var maxConeLen float32
	if s.Primary != nil && !s.Primary.BBox.IsEmpty() {
		if acLen := float32(s.Primary.BBox.Max.X - s.Primary.BBox.Min.X); acLen > 0.1 {
			maxConeLen = 1.3 * acLen
		}
	}
	for _, mc := range s.MachCones {
		out.translucentVerts = appendMachConeVerts(out.translucentVerts, mc, maxConeLen)
		out.overlayLines = appendMachConeLines(out.overlayLines, mc, maxConeLen)
	}

	if s.Ghost != nil && s.Ghost.TriangleCount() > 0 {
		_, out.translucentVerts = appendPrimaryVerts(out.translucentVerts, out.translucentVerts, s.Ghost, nil, 0, nil, nil, nil, opts, true, nil, false)
	}

	if s.Primary != nil && !s.Primary.BBox.IsEmpty() {
		out.gridLines, out.gridCenter = buildGroundGridLines(s.Primary.BBox, opts.DarkTheme)
		out.translucentVerts = appendGroundShadowQuad(out.translucentVerts, s.Primary.BBox, opts.DarkTheme)
	} else {
		out.gridLines, out.gridCenter = buildGroundGridLines(defaultEmptyGridBBox(), opts.DarkTheme)
	}

	if s.Streamlines != nil && len(s.Streamlines.Offsets) >= 2 {
		lut := colormap.Lookup(opts.ColormapName)
		out.overlayLines = appendStreamlineLines(out.overlayLines, s.Streamlines, lut)
	}

	if effMode == ShadingPBRWithEdges || effMode == ShadingWireframe {
		edgeCol := cadHardEdgeColor(effMode, opts.DarkTheme)
		emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
		if !emptyPrimary {
			out.overlayLines = appendCADHardEdgeLines(out.overlayLines, s.Primary, DefaultCADCreaseAngleDeg, edgeCol, cadEdgeOffsetM)
		}
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			hwComp := meshFirstCompID(hp.Mesh)
			isFocusedHW := focusOn && isFocusedComp(s, hwComp)
			if !emptyPrimary && !isFocusedHW && !hp.External && !isAlwaysVisibleHardwareRole(hp.Role) {
				continue
			}
			out.overlayLines = appendCADHardEdgeLines(out.overlayLines, hp.Mesh, DefaultCADCreaseAngleDeg, edgeCol, cadEdgeOffsetM)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			out.overlayLines = appendCADHardEdgeLines(out.overlayLines, mp.Mesh, DefaultCADCreaseAngleDeg, edgeCol, cadEdgeOffsetM)
		}
	}

	if s.SelectedComp != 0 {
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			out.overlayLines = appendSelectedCreaseLines(out.overlayLines, s.Primary, s.SelectedComp)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh != nil && mp.Mesh.TriangleCount() > 0 {
				out.overlayLines = appendSelectedCreaseLines(out.overlayLines, mp.Mesh, s.SelectedComp)
			}
		}
	}

	for _, loop := range s.StationLoops {
		if len(loop) >= 2 {
			out.overlayLines = appendStationLoopLines(out.overlayLines, loop)
		}
	}
	if len(s.ActiveLoop) >= 2 {
		out.overlayLines = appendActiveLoopLines(out.overlayLines, s.ActiveLoop)
	}

	return out
}

func decalSurfaceCode(surface string) int32 {
	switch strings.ToLower(strings.TrimSpace(surface)) {
	case livery.SurfaceFuselageSide:
		return 1
	case livery.SurfaceTailFin:
		return 2
	case livery.SurfaceWingUpper:
		return 3
	case livery.SurfaceWingLower:
		return 4
	default:
		return 0
	}
}

func isCanopyComponent(compName string) bool {
	if strings.TrimSpace(compName) == "" {
		return false
	}
	if livery.NormalizeComponentRole(compName) == "canopy" {
		return true
	}
	r := strings.ToLower(compName)
	return strings.Contains(r, "canopy") || strings.Contains(r, "windscreen")
}

func decalRoleClass(compName string) float32 {
	if strings.TrimSpace(compName) == "" {
		return 0.0
	}
	if isCanopyComponent(compName) {
		return 4.0
	}
	switch livery.NormalizeComponentRole(compName) {
	case "fuselage", "radome", "aft_deck":
		return 1.0
	case "main_wing", "lerx", "hstab":
		return 2.0
	case "vstab", "vtail":
		return 3.0
	default:
		r := strings.ToLower(compName)
		if strings.Contains(r, "rudder") {
			return 3.0
		}
		if strings.Contains(r, "flap") || strings.Contains(r, "aileron") || strings.Contains(r, "elev") || strings.Contains(r, "slat") || strings.Contains(r, "spoiler") {
			return 2.0
		}
		return 0.0
	}
}

// buildGPUDecals packs up to maxGPUDecals (4) active livery decals into a 512px-per-tile
// RGBA8 texture atlas (prioritizing custom PNG emblems) and returns the projection UBO plus
// a filtered LiverySpec containing only any overflow decals not handled on the GPU.
func buildGPUDecals(liv *livery.LiverySpec, bbox math3d.BBox3) (gpuDecalUBO, []byte, int, int, *livery.LiverySpec) {
	var ubo gpuDecalUBO
	if !bbox.IsEmpty() {
		ubo.bboxMin = [4]float32{float32(bbox.Min.X), float32(bbox.Min.Y), float32(bbox.Min.Z), 0}
		ubo.bboxMax = [4]float32{float32(bbox.Max.X), float32(bbox.Max.Y), float32(bbox.Max.Z), 0}
	}
	if liv == nil || len(liv.Decals) == 0 {
		return ubo, nil, 0, 0, liv
	}

	// Prioritize custom PNG emblems first so high-resolution logos always get GPU slots.
	order := make([]int, 0, len(liv.Decals))
	for i, d := range liv.Decals {
		if strings.EqualFold(strings.TrimSpace(d.Kind), livery.DecalCustomPNGLogo) {
			order = append(order, i)
		}
	}
	for i, d := range liv.Decals {
		if !strings.EqualFold(strings.TrimSpace(d.Kind), livery.DecalCustomPNGLogo) {
			order = append(order, i)
		}
	}

	type rasterizedSlot struct {
		idx  int
		spec livery.DecalSpec
		surf int32
		img  *image.RGBA
	}
	slots := make([]rasterizedSlot, 0, maxGPUDecals)
	handled := make(map[int]bool, maxGPUDecals)
	for _, idx := range order {
		if len(slots) >= maxGPUDecals {
			break
		}
		d := liv.Decals[idx]
		surf := decalSurfaceCode(d.Surface)
		if surf == 0 || d.SizeM[0] <= 1e-4 || d.SizeM[1] <= 1e-4 {
			continue
		}
		bmp, err := livery.RasterizeDecal(d, decalTileSize)
		if err != nil || bmp == nil {
			continue
		}
		slots = append(slots, rasterizedSlot{idx: idx, spec: d, surf: surf, img: bmp})
		handled[idx] = true
	}
	if len(slots) == 0 {
		return ubo, nil, 0, 0, liv
	}

	cols := 1
	rows := 1
	if len(slots) >= 2 {
		cols = 2
	}
	if len(slots) >= 3 {
		rows = 2
	}
	atlasW := cols * decalTileSize
	atlasH := rows * decalTileSize
	atlas := make([]byte, atlasW*atlasH*4)

	for sIdx, sl := range slots {
		col := sIdx % cols
		row := sIdx / cols
		dstX0 := col * decalTileSize
		dstY0 := row * decalTileSize
		for y := 0; y < decalTileSize; y++ {
			srcOff := y * sl.img.Stride
			dstOff := ((dstY0+y)*atlasW + dstX0) * 4
			copy(atlas[dstOff:dstOff+decalTileSize*4], sl.img.Pix[srcOff:srcOff+decalTileSize*4])
		}

		op := sl.spec.Opacity
		if op <= 0 {
			op = 1.0
		}
		rad := sl.spec.RotationDeg * math.Pi / 180.0
		halfU := 0.5 / float32(atlasW)
		halfV := 0.5 / float32(atlasH)
		u0 := float32(dstX0)/float32(atlasW) + halfU
		v0 := float32(dstY0)/float32(atlasH) + halfV
		uScale := float32(decalTileSize)/float32(atlasW) - 2*halfU
		vScale := float32(decalTileSize)/float32(atlasH) - 2*halfV

		var mirrorFlag int32
		if sl.spec.MirrorLR {
			mirrorFlag = 1
		}
		ubo.decals[sIdx] = gpuDecalProj{
			anchorAndOp: [4]float32{
				float32(sl.spec.AnchorCAD.X),
				float32(sl.spec.AnchorCAD.Y),
				float32(sl.spec.AnchorCAD.Z),
				op,
			},
			sizeAndRot: [4]float32{
				float32(sl.spec.SizeM[0]),
				float32(sl.spec.SizeM[1]),
				float32(math.Cos(rad)),
				float32(math.Sin(rad)),
			},
			uvRect: [4]float32{u0, v0, uScale, vScale},
			flags:  [4]int32{sl.surf, mirrorFlag, 1, 0},
		}
	}
	ubo.count = int32(len(slots))

	// Build a shallow copy of liv without GPU-handled decals so CPU per-vertex coloring
	// does not smear coarse wing/tail triangles underneath the crisp GPU texture pass.
	cpuLiv := *liv
	if len(handled) == len(liv.Decals) {
		cpuLiv.Decals = nil
	} else {
		rem := make([]livery.DecalSpec, 0, len(liv.Decals)-len(handled))
		for i, d := range liv.Decals {
			if !handled[i] {
				rem = append(rem, d)
			}
		}
		cpuLiv.Decals = rem
	}
	return ubo, atlas, atlasW, atlasH, &cpuLiv
}

func isCockpitInteriorVertex(compName string, posCAD, normalCAD math3d.Vec3, bbox math3d.BBox3, hasFuseZ bool, fuseMidZ float64) bool {
	if livery.NormalizeComponentRole(compName) != "fuselage" {
		return false
	}
	// Inward-facing side walls of an OpenLoop cockpit tub (exterior fuselage walls always have Y*Ny >= 0).
	if posCAD.Y*normalCAD.Y < -0.04 {
		return true
	}
	// Recessed cockpit tub floor: upward-facing surface strictly below the fuselage vertical midpoint.
	if hasFuseZ && normalCAD.Z > 0.70 && posCAD.Z < fuseMidZ {
		return true
	}
	// Recessed forward/aft cockpit bulkheads (interior vertical walls, excluding nose/tail end caps).
	if !bbox.IsEmpty() && math.Abs(normalCAD.X) > 0.75 {
		acLen := bbox.Max.X - bbox.Min.X
		if acLen > 1e-3 {
			xFrac := (posCAD.X - bbox.Min.X) / acLen
			if xFrac > 0.08 && xFrac < 0.58 && (!hasFuseZ || posCAD.Z < fuseMidZ+0.35) {
				return true
			}
		}
	}
	return false
}

func sampleCrispSurfaceMaterial(
	liv *livery.LiverySpec,
	compName string,
	posCAD, normalCAD math3d.Vec3,
	bbox math3d.BBox3,
	coarseTri bool,
) (r, g, b, met, rough float32) {
	const (
		cadPrimerR     = float32(184.0 / 255.0)
		cadPrimerG     = float32(192.0 / 255.0)
		cadPrimerB     = float32(202.0 / 255.0)
		cadPrimerMet   = float32(0.05)
		cadPrimerRough = float32(0.62)
	)
	role := livery.NormalizeComponentRole(compName)
	if liv == nil || (isCADPrimerScheme(liv) && !hasExplicitComponentMaterial(liv, compName, role)) {
		if role == "canopy" {
			return 0.82, 0.65, 0.24, 0.06, 0.08
		}
		return cadPrimerR, cadPrimerG, cadPrimerB, cadPrimerMet, cadPrimerRough
	}

	mat := livery.ResolveMaterial(liv, compName, posCAD, normalCAD, bbox)
	br := float32(mat.Albedo.R) / 255.0
	bg := float32(mat.Albedo.G) / 255.0
	bb := float32(mat.Albedo.B) / 255.0
	bMet, bRough := mat.Metallic, mat.Roughness

	// Clean per-component PBR skin when no explicit decals are present:
	// skip per-vertex pattern noise so mesh.frag's per-pixel fwidth() seams stay razor-sharp.
	if len(liv.Decals) == 0 {
		return br, bg, bb, bMet, bRough
	}

	albedo, mVal, rVal, decalHit := livery.SampleLiveryAt(liv, compName, posCAD, normalCAD, bbox)
	if !decalHit {
		return br, bg, bb, bMet, bRough
	}
	dr := float32(albedo.R) / 255.0
	dg := float32(albedo.G) / 255.0
	db := float32(albedo.B) / 255.0
	if coarseTri {
		// Soften decal contrast on sparse wing/tail quads to prevent blocky vertex bleeding.
		const w = float32(0.45)
		inv := 1.0 - w
		return br*inv + dr*w, bg*inv + dg*w, bb*inv + db*w, bMet*inv + mVal*w, bRough*inv + rVal*w
	}
	return dr, dg, db, mVal, rVal
}

func isCoarseTriangle(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z float32) bool {
	d01 := (p1x-p0x)*(p1x-p0x) + (p1y-p0y)*(p1y-p0y) + (p1z-p0z)*(p1z-p0z)
	d12 := (p2x-p1x)*(p2x-p1x) + (p2y-p1y)*(p2y-p1y) + (p2z-p1z)*(p2z-p1z)
	d20 := (p0x-p2x)*(p0x-p2x) + (p0y-p2y)*(p0y-p2y) + (p0z-p2z)*(p0z-p2z)
	const thresh2 = 0.65 * 0.65
	return d01 > thresh2 || d12 > thresh2 || d20 > thresh2
}

func appendPrimaryVerts(
	dstOpaque []gpuVertex,
	dstTranslucent []gpuVertex,
	m *scene.MeshBuffer,
	aero *scene.AeroOverlay,
	selectedComp uint32,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	opts swrast.Options,
	isGhost bool,
	sc *scene.Scene,
	focusOn bool,
) ([]gpuVertex, []gpuVertex) {
	nTris := m.TriangleCount()
	if nTris == 0 {
		return dstOpaque, dstTranslucent
	}

	valSpan := float32(1.0)
	if aero != nil && aero.MaxVal > aero.MinVal {
		valSpan = aero.MaxVal - aero.MinVal
	}

	type posKey [3]int32
	quantPos := func(x, y, z float32) posKey {
		return posKey{
			int32(math.Round(float64(x) * 1000.0)),
			int32(math.Round(float64(y) * 1000.0)),
			int32(math.Round(float64(z) * 1000.0)),
		}
	}

	nVerts := len(m.Positions) / 3
	var smoothVertScalar map[posKey]float32
	if !isGhost && opts.Shading == swrast.ShadingColormap && aero != nil && aero.PerPanel && len(aero.Values) > 0 {
		sums := make(map[posKey]float64, nTris)
		cnts := make(map[posKey]int32, nTris)
		for t := 0; t < nTris && t < len(aero.Values); t++ {
			v := float64(aero.Values[t])
			for k := 0; k < 3; k++ {
				vi := int(m.Indices[t*3+k])
				if vi < 0 || vi >= nVerts {
					continue
				}
				pk := quantPos(m.Positions[vi*3], m.Positions[vi*3+1], m.Positions[vi*3+2])
				sums[pk] += v
				cnts[pk]++
			}
		}
		smoothVertScalar = make(map[posKey]float32, len(sums))
		for pk, sum := range sums {
			smoothVertScalar[pk] = float32(sum / float64(cnts[pk]))
		}
	}

	usePrecomputedN := len(m.SmoothNormals) == nTris*3
	var smoothN [][3][3]float32
	if !usePrecomputedN {
		smoothN = computeAutoSplitSmoothNormals(m, defaultCreaseAngleDeg)
	}

	// Compute fuselage vertical midpoint once so recessed cockpit tub floors are identified
	// cleanly even on aircraft with tall vertical tails.
	hasFuseZ := false
	fuseMinZ, fuseMaxZ := math.MaxFloat64, -math.MaxFloat64
	if !isGhost && opts.Shading == swrast.ShadingMatte && compNames != nil {
		for t := 0; t < nTris && t < len(m.ComponentID); t++ {
			if livery.NormalizeComponentRole(compNames[m.ComponentID[t]]) != "fuselage" {
				continue
			}
			for k := 0; k < 3; k++ {
				vi := int(m.Indices[t*3+k])
				if vi < 0 || vi >= nVerts {
					continue
				}
				z := float64(m.Positions[vi*3+2])
				if z < fuseMinZ {
					fuseMinZ = z
				}
				if z > fuseMaxZ {
					fuseMaxZ = z
				}
				hasFuseZ = true
			}
		}
	}
	fuseMidZ := 0.5 * (fuseMinZ + fuseMaxZ)

	for t := 0; t < nTris; t++ {
		vi0 := m.Indices[t*3]
		vi1 := m.Indices[t*3+1]
		vi2 := m.Indices[t*3+2]
		if int(vi0) >= nVerts || int(vi1) >= nVerts || int(vi2) >= nVerts {
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]

		var n0x, n0y, n0z, n1x, n1y, n1z, n2x, n2y, n2z float32
		if usePrecomputedN {
			base := t * 3
			n0x, n0y, n0z = m.SmoothNormals[base][0], m.SmoothNormals[base][1], m.SmoothNormals[base][2]
			n1x, n1y, n1z = m.SmoothNormals[base+1][0], m.SmoothNormals[base+1][1], m.SmoothNormals[base+1][2]
			n2x, n2y, n2z = m.SmoothNormals[base+2][0], m.SmoothNormals[base+2][1], m.SmoothNormals[base+2][2]
		} else {
			n0x, n0y, n0z = smoothN[t][0][0], smoothN[t][0][1], smoothN[t][0][2]
			n1x, n1y, n1z = smoothN[t][1][0], smoothN[t][1][1], smoothN[t][1][2]
			n2x, n2y, n2z = smoothN[t][2][0], smoothN[t][2][1], smoothN[t][2][2]
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		var pid uint32
		if !isGhost {
			pid = pick.EncodePickID(compID, panelID)
		}

		rBase, gBase, bBase := float32(188.0/255.0), float32(198.0/255.0), float32(212.0/255.0)
		alpha := float32(1.0)
		rimR, rimG, rimB, rimStr := float32(42.0/255.0), float32(46.0/255.0), float32(54.0/255.0), float32(1.0)
		met, rough, sp := float32(-1.0), float32(0.42), float32(1.0)

		var s0, s1, s2 float32
		if isGhost {
			rBase, gBase, bBase = 168.0/255.0, 85.0/255.0, 247.0/255.0
			rimR, rimG, rimB, rimStr = 56.0/255.0, 189.0/255.0, 248.0/255.0, 0.90
			alpha = 0.28
		} else if opts.Shading == swrast.ShadingColormap && aero != nil && len(aero.Values) > 0 {
			if aero.PerPanel && smoothVertScalar != nil {
				s0 = (smoothVertScalar[quantPos(p0x, p0y, p0z)] - aero.MinVal) / valSpan
				s1 = (smoothVertScalar[quantPos(p1x, p1y, p1z)] - aero.MinVal) / valSpan
				s2 = (smoothVertScalar[quantPos(p2x, p2y, p2z)] - aero.MinVal) / valSpan
			} else {
				var v0, v1, v2 float32
				if int(vi0) < len(aero.Values) {
					v0 = aero.Values[vi0]
				}
				if int(vi1) < len(aero.Values) {
					v1 = aero.Values[vi1]
				}
				if int(vi2) < len(aero.Values) {
					v2 = aero.Values[vi2]
				}
				s0 = (v0 - aero.MinVal) / valSpan
				s1 = (v1 - aero.MinVal) / valSpan
				s2 = (v2 - aero.MinVal) / valSpan
			}
		} else if opts.Shading == swrast.ShadingXRay {
			rBase, gBase, bBase = 168.0/255.0, 178.0/255.0, 192.0/255.0
			rimR, rimG, rimB, rimStr = 195.0/255.0, 212.0/255.0, 232.0/255.0, 0.85
			alpha = 0.22
		}

		isSelected := !isGhost && selectedComp != 0 && compID == selectedComp
		isFailing := !isGhost && len(failingComps) > 0 && failingComps[compID]
		dimNonFocused := !isGhost && focusOn && !isFocusedComp(sc, compID)
		usePBR := !isGhost && opts.Shading == swrast.ShadingMatte
		if (usePBR || opts.Shading == swrast.ShadingColormap) && !isSelected && !isFailing {
			rimStr = 0.0
		}
		if dimNonFocused {
			alpha = sc.FocusDimAlpha
			rimStr = 0.0
		} else if isSelected {
			// Crisp Flyout-style warm amber-gold Fresnel silhouette rim (#FACC15 / #F59E0B)
			// while keeping interior material detail cleanly visible.
			rimR, rimG, rimB, rimStr = 250.0/255.0, 204.0/255.0, 21.0/255.0, 1.05
		}
		if isFailing && !dimNonFocused {
			// Unmistakable crimson warning rim (#DC2626) for detached or unbuildable parts
			rimR, rimG, rimB, rimStr = 220.0/255.0, 38.0/255.0, 38.0/255.0, 0.92
		}
		var compName string
		if !isGhost && compNames != nil {
			compName = compNames[compID]
		}
		isCanopyGlass := usePBR && !dimNonFocused && isCanopyComponent(compName)
		isControlSurf := usePBR && !isCanopyGlass && (panelID&scene.PanelFlagControlSurface) != 0
		coarseTri := usePBR && !isCanopyGlass && liv != nil && len(liv.Decals) > 0 && isCoarseTriangle(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z)

		verts := [3]struct {
			px, py, pz float32
			nx, ny, nz float32
			sc         float32
		}{
			{p0x, p0y, p0z, n0x, n0y, n0z, s0},
			{p1x, p1y, p1z, n1x, n1y, n1z, s1},
			{p2x, p2y, p2z, n2x, n2y, n2z, s2},
		}

		toTranslucent := isGhost || opts.Shading == swrast.ShadingXRay || dimNonFocused || isCanopyGlass
		roleClass := decalRoleClass(compName)
		for _, v := range verts {
			cr, cg, cb := rBase, gBase, bBase
			vAlpha := alpha
			vMet, vRough := met, rough
			vSp := sp
			vScl := v.sc
			if isCanopyGlass {
				// Smooth optical Fresnel gold-ITO canopy glass: routed to translucent pass,
				// bypassing Case 2 PBR so zero panel seams, zero rivets, and zero decals appear.
				cr, cg, cb = 190.0/255.0, 150.0/255.0, 88.0/255.0
				vAlpha = 0.30
				vMet, vRough = -1.0, 0.04
				vSp = 1.90
				vScl = 0.0
			} else if usePBR {
				posV := math3d.Vec3{X: float64(v.px), Y: float64(v.py), Z: float64(v.pz)}
				nrmV := math3d.Vec3{X: float64(v.nx), Y: float64(v.ny), Z: float64(v.nz)}
				if isCockpitInteriorVertex(compName, posV, nrmV, m.BBox, hasFuseZ, fuseMidZ) {
					// Matte anti-glare fighter cockpit tub charcoal instead of bright exterior aluminum.
					cr, cg, cb = 34.0/255.0, 38.0/255.0, 44.0/255.0
					vMet, vRough = 0.08, 0.80
					vSp = 4.0
				} else {
					cr, cg, cb, vMet, vRough = sampleCrispSurfaceMaterial(
						liv,
						compName,
						posV,
						nrmV,
						m.BBox,
						coarseTri,
					)
					vSp = roleClass
				}
				if isControlSurf {
					vScl = 1.0
				}
			}
			if isSelected && !dimNonFocused {
				// Keep interior material readable; only apply a whisper of warm highlight
				// so the amber-gold silhouette rim carries the selection cue.
				cr = min32(1.0, cr*1.03)
				cg = min32(1.0, cg*1.02)
			}
			if isFailing && !dimNonFocused {
				// Strong 72% crimson buildability warning tint (#DC2626)
				const failR, failG, failB = float32(220.0 / 255.0), float32(38.0 / 255.0), float32(38.0 / 255.0)
				cr = cr*0.28 + failR*0.72
				cg = cg*0.28 + failG*0.72
				cb = cb*0.28 + failB*0.72
			}
			gv := gpuVertex{
				px: v.px, py: v.py, pz: v.pz,
				nx: v.nx, ny: v.ny, nz: v.nz,
				r: cr, g: cg, b: cb, a: vAlpha,
				met: vMet, rough: vRough, sp: vSp, scl: vScl,
				rr: rimR, rg: rimG, rb: rimB, rStr: rimStr,
				pickID: pid,
			}
			if toTranslucent {
				dstTranslucent = append(dstTranslucent, gv)
			} else {
				dstOpaque = append(dstOpaque, gv)
			}
		}
	}
	return dstOpaque, dstTranslucent
}

func isLiveryControlSurfaceRole(role string) bool {
	r := strings.ToLower(role)
	return strings.Contains(r, "control_surface") || strings.Contains(r, "flap") ||
		strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") ||
		strings.Contains(r, "canard") || strings.Contains(r, "slat") ||
		strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") ||
		strings.Contains(r, "bay") || strings.Contains(r, "door")
}

func appendMovingPartVerts(
	dst []gpuVertex,
	mp scene.MovingPartMesh,
	selectedComp uint32,
	liv *livery.LiverySpec,
	aircraftBBox math3d.BBox3,
	opts swrast.Options,
	forceOpaque bool,
	focusAlphaOverride float32,
) []gpuVertex {
	m := mp.Mesh
	if m == nil || m.TriangleCount() == 0 {
		return dst
	}
	rStyle, gStyle, bStyle, alpha, specBoost, rimR, rimG, rimB, rimStr := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
	if opts.Shading == swrast.ShadingMatte {
		if strings.EqualFold(mp.Role, "hw_cockpit") && mp.Color.A == 0 {
			// Realistic matte tactical charcoal-slate for ACES II ejection seat & cockpit console
			// when viewed through translucent canopy glass (keep X-Ray green for ShadingXRay).
			rStyle, gStyle, bStyle = 62, 68, 76
			specBoost = 0.75
			rimStr = 0.0
		} else if mp.Color.A > 0 && !mp.Deflected && !strings.EqualFold(mp.Role, "hw_clash") {
			// Preserve authentic per-submesh PBR albedo from Blender embedded assets without X-Ray neon rims.
			rStyle, gStyle, bStyle = float32(mp.Color.R), float32(mp.Color.G), float32(mp.Color.B)
			if mp.Color.A == 255 {
				alpha = 1.0
			} else {
				alpha = float32(mp.Color.A) / 255.0
			}
			if rimStr > 0.20 {
				rimStr = 0.0
			}
		}
	}
	if focusAlphaOverride > 0 && focusAlphaOverride < 0.99 {
		alpha = focusAlphaOverride
		rimStr = 0.0
	} else if forceOpaque {
		alpha = 1.0
	} else if opts.Shading == swrast.ShadingXRay && !strings.EqualFold(mp.Role, "hw_exhaust_plume") {
		if alpha > 0.22 {
			alpha = 0.22
		}
	}
	if rimStr <= 0 && !(focusAlphaOverride > 0 && focusAlphaOverride < 0.99) {
		rimR, rimG, rimB, rimStr = 42, 46, 54, 1.0
	}
	useLiveryMat := !forceOpaque && !(focusAlphaOverride > 0 && focusAlphaOverride < 0.99) && liv != nil && mp.Color.A == 0 && opts.Shading == swrast.ShadingMatte && isLiveryControlSurfaceRole(mp.Role)

	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3
	usePrecomputedN := len(m.SmoothNormals) == nTris*3
	var smoothN [][3][3]float32
	if !usePrecomputedN {
		smoothN = computeAutoSplitSmoothNormals(m, defaultCreaseAngleDeg)
	}
	for t := 0; t < nTris; t++ {
		vi0 := m.Indices[t*3]
		vi1 := m.Indices[t*3+1]
		vi2 := m.Indices[t*3+2]
		if int(vi0) >= nVerts || int(vi1) >= nVerts || int(vi2) >= nVerts {
			continue
		}

		p0x, p0y, p0z := m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]
		p1x, p1y, p1z := m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]
		p2x, p2y, p2z := m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]

		var n0x, n0y, n0z, n1x, n1y, n1z, n2x, n2y, n2z float32
		if usePrecomputedN {
			base := t * 3
			n0x, n0y, n0z = m.SmoothNormals[base][0], m.SmoothNormals[base][1], m.SmoothNormals[base][2]
			n1x, n1y, n1z = m.SmoothNormals[base+1][0], m.SmoothNormals[base+1][1], m.SmoothNormals[base+1][2]
			n2x, n2y, n2z = m.SmoothNormals[base+2][0], m.SmoothNormals[base+2][1], m.SmoothNormals[base+2][2]
		} else {
			n0x, n0y, n0z = smoothN[t][0][0], smoothN[t][0][1], smoothN[t][0][2]
			n1x, n1y, n1z = smoothN[t][1][0], smoothN[t][1][1], smoothN[t][1][2]
			n2x, n2y, n2z = smoothN[t][2][0], smoothN[t][2][1], smoothN[t][2][2]
		}
		fnx := n0x + n1x + n2x
		fny := n0y + n1y + n2y
		fnz := n0z + n1z + n2z
		if fl := float32(math.Sqrt(float64(fnx*fnx + fny*fny + fnz*fnz))); fl > 1e-6 {
			fnx, fny, fnz = fnx/fl, fny/fl, fnz/fl
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		rB, gB, bB := rStyle/255.0, gStyle/255.0, bStyle/255.0
		rr, rg, rb, rs := rimR/255.0, rimG/255.0, rimB/255.0, rimStr
		metVal, roughVal := float32(-1.0), float32(0.42)
		vSpec := specBoost
		if useLiveryMat {
			cx := (p0x + p1x + p2x) * (1.0 / 3.0)
			cy := (p0y + p1y + p2y) * (1.0 / 3.0)
			cz := (p0z + p1z + p2z) * (1.0 / 3.0)
			sr, sg, sb, mVal, rVal := sampleCrispSurfaceMaterial(
				liv,
				mp.Role,
				math3d.Vec3{X: float64(cx), Y: float64(cy), Z: float64(cz)},
				math3d.Vec3{X: float64(fnx), Y: float64(fny), Z: float64(fnz)},
				aircraftBBox,
				isCoarseTriangle(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z),
			)
			// Slightly darker tone (-6%) so hinged control surfaces read distinctly against the wing
			rB = sr * 0.94
			gB = sg * 0.94
			bB = sb * 0.94
			metVal = mVal
			roughVal = rVal
			vSpec = decalRoleClass(mp.Role)
			if !mp.Deflected {
				rs = 0.0
			}
		}
		if focusAlphaOverride > 0 && focusAlphaOverride < 0.99 {
			rs = 0.0
		} else if selectedComp != 0 && compID == selectedComp {
			rr, rg, rb, rs = 250.0/255.0, 204.0/255.0, 21.0/255.0, 1.05
		}
		var pid uint32
		if compID != 0 || panelID != 0 {
			pid = pick.EncodePickID(compID, panelID)
		}

		dst = append(dst,
			gpuVertex{p0x, p0y, p0z, n0x, n0y, n0z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
			gpuVertex{p1x, p1y, p1z, n1x, n1y, n1z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
			gpuVertex{p2x, p2y, p2z, n2x, n2y, n2z, rB, gB, bB, alpha, metVal, roughVal, vSpec, 0, rr, rg, rb, rs, pid},
		)
	}
	return dst
}

func appendVortexSheetVerts(dst []gpuVertex, vs *scene.VortexSheet, lut *colormap.LUT) []gpuVertex {
	nQuads := len(vs.Quads) / 4
	for q := 0; q < nQuads; q++ {
		idx := [4]uint32{vs.Quads[q*4], vs.Quads[q*4+1], vs.Quads[q*4+2], vs.Quads[q*4+3]}
		col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
		if int(idx[0]) < len(vs.Gamma) {
			col = lut.Sample(clamp01(0.5 + vs.Gamma[idx[0]]*0.25))
		}
		r, g, b := float32(col.R)/255.0, float32(col.G)/255.0, float32(col.B)/255.0
		for _, tri := range [2][3]int{{0, 1, 2}, {0, 2, 3}} {
			for _, k := range tri {
				vi := idx[k] * 3
				dst = append(dst, gpuVertex{
					px: vs.Positions[vi], py: vs.Positions[vi+1], pz: vs.Positions[vi+2],
					nx: 0, ny: 0, nz: 1,
					r: r, g: g, b: b, a: 0.35,
					met: -2.0,
				})
			}
		}
	}
	return dst
}

func machConeBasis(mc scene.MachCone, maxLen float32) (ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH float32, ok bool) {
	length = mc.Length
	if maxLen > 0 && length > maxLen {
		length = maxLen
	}
	if length <= 1e-4 || mc.HalfAngle <= 1e-4 || mc.HalfAngle >= math.Pi*0.49 {
		return
	}
	ax, ay, az = mc.Axis[0], mc.Axis[1], mc.Axis[2]
	aLen := float32(math.Sqrt(float64(ax*ax + ay*ay + az*az)))
	if aLen < 1e-6 {
		ax, ay, az = 1, 0, 0
	} else {
		ax, ay, az = ax/aLen, ay/aLen, az/aLen
	}
	rx, ry, rz := float32(0), float32(0), float32(1)
	if math.Abs(float64(az)) > 0.9 {
		rx, ry, rz = 0, 1, 0
	}
	ux = ry*az - rz*ay
	uy = rz*ax - rx*az
	uz = rx*ay - ry*ax
	uLen := float32(math.Sqrt(float64(ux*ux + uy*uy + uz*uz)))
	ux, uy, uz = ux/uLen, uy/uLen, uz/uLen
	vx = ay*uz - az*uy
	vy = az*ux - ax*uz
	vz = ax*uy - ay*ux
	tanH = float32(math.Tan(float64(mc.HalfAngle)))
	ok = true
	return
}

func appendMachConeVerts(dst []gpuVertex, mc scene.MachCone, maxLen float32) []gpuVertex {
	ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH, ok := machConeBasis(mc, maxLen)
	if !ok {
		return dst
	}
	const segs = 32
	baseR := length * tanH
	for i := 0; i < segs; i++ {
		th0 := 2.0 * math.Pi * float64(i) / float64(segs)
		th1 := 2.0 * math.Pi * float64(i+1) / float64(segs)
		c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
		c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))
		p0x, p0y, p0z := mc.Apex[0], mc.Apex[1], mc.Apex[2]
		p1x := mc.Apex[0] + ax*length + baseR*(c0*ux+s0*vx)
		p1y := mc.Apex[1] + ay*length + baseR*(c0*uy+s0*vy)
		p1z := mc.Apex[2] + az*length + baseR*(c0*uz+s0*vz)
		p2x := mc.Apex[0] + ax*length + baseR*(c1*ux+s1*vx)
		p2y := mc.Apex[1] + ay*length + baseR*(c1*uy+s1*vy)
		p2z := mc.Apex[2] + az*length + baseR*(c1*uz+s1*vz)
		const r, g, b, a = float32(56.0 / 255.0), float32(189.0 / 255.0), float32(248.0 / 255.0), float32(0.11)
		dst = append(dst,
			gpuVertex{px: p0x, py: p0y, pz: p0z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
			gpuVertex{px: p1x, py: p1y, pz: p1z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
			gpuVertex{px: p2x, py: p2y, pz: p2z, nx: 0, ny: 0, nz: 1, r: r, g: g, b: b, a: a, met: -2.0},
		)
	}
	return dst
}

func appendMachConeLines(dst []lineVertex, mc scene.MachCone, maxLen float32) []lineVertex {
	ax, ay, az, ux, uy, uz, vx, vy, vz, length, tanH, ok := machConeBasis(mc, maxLen)
	if !ok {
		return dst
	}
	const r, g, b, a = float32(56.0 / 255.0), float32(189.0 / 255.0), float32(248.0 / 255.0), float32(0.50)
	baseR := length * tanH
	for i := 0; i < 8; i++ {
		th := 2.0 * math.Pi * float64(i) / 8.0
		c, s := float32(math.Cos(th)), float32(math.Sin(th))
		bx := mc.Apex[0] + ax*length + baseR*(c*ux+s*vx)
		by := mc.Apex[1] + ay*length + baseR*(c*uy+s*vy)
		bz := mc.Apex[2] + az*length + baseR*(c*uz+s*vz)
		dst = append(dst,
			lineVertex{mc.Apex[0], mc.Apex[1], mc.Apex[2], r, g, b, a, 0},
			lineVertex{bx, by, bz, r, g, b, a, 0},
		)
	}
	for _, frac := range [2]float32{0.55, 1.0} {
		l := length * frac
		rad := l * tanH
		const ringSegs = 32
		for i := 0; i < ringSegs; i++ {
			th0 := 2.0 * math.Pi * float64(i) / float64(ringSegs)
			th1 := 2.0 * math.Pi * float64(i+1) / float64(ringSegs)
			c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))
			p0x := mc.Apex[0] + ax*l + rad*(c0*ux+s0*vx)
			p0y := mc.Apex[1] + ay*l + rad*(c0*uy+s0*vy)
			p0z := mc.Apex[2] + az*l + rad*(c0*uz+s0*vz)
			p1x := mc.Apex[0] + ax*l + rad*(c1*ux+s1*vx)
			p1y := mc.Apex[1] + ay*l + rad*(c1*uy+s1*vy)
			p1z := mc.Apex[2] + az*l + rad*(c1*uz+s1*vz)
			dst = append(dst,
				lineVertex{p0x, p0y, p0z, r, g, b, a, 0},
				lineVertex{p1x, p1y, p1z, r, g, b, a, 0},
			)
		}
	}
	return dst
}

func buildGroundGridLines(bb math3d.BBox3, dark bool) ([]lineVertex, [3]float32) {
	z := float32(bb.Min.Z - 0.15)
	cx := 0.5 * (bb.Min.X + bb.Max.X)
	cy := 0.5 * (bb.Min.Y + bb.Max.Y)
	span := math.Max(bb.Max.X-bb.Min.X, bb.Max.Y-bb.Min.Y)
	if span < 2.0 {
		span = 2.0
	}

	// Major (5 m) + minor (1 m) CAD grid lines for standard aerospace & empty studio
	// scenes; scale proportionally for huge spans to cap line count.
	minorStep := 1.0
	majorEvery := 5
	switch {
	case span > 250.0:
		minorStep = 5.0
	case span > 120.0:
		minorStep = 2.0
	}
	majorStep := minorStep * float64(majorEvery)

	// Keep at least a 40m half-extent (80m x 80m floor) so tilting near the
	// horizon renders a grounded CAD studio floor instead of a small oval.
	halfExt := math.Ceil(math.Max(40.0, span*0.55)/majorStep) * majorStep
	ixMin := int(math.Floor((cx - halfExt) / minorStep))
	ixMax := int(math.Ceil((cx + halfExt) / minorStep))
	iyMin := int(math.Floor((cy - halfExt) / minorStep))
	iyMax := int(math.Ceil((cy + halfExt) / minorStep))

	xMin := float32(float64(ixMin) * minorStep)
	xMax := float32(float64(ixMax) * minorStep)
	yMin := float32(float64(iyMin) * minorStep)
	yMax := float32(float64(iyMax) * minorStep)

	minorR, minorG, minorB, minorA := float32(110.0/255.0), float32(122.0/255.0), float32(138.0/255.0), float32(0.16)
	majorR, majorG, majorB, majorA := float32(136.0/255.0), float32(148.0/255.0), float32(166.0/255.0), float32(0.34)
	axisXR, axisXG, axisXB := float32(217.0/255.0), float32(83.0/255.0), float32(88.0/255.0)
	axisYR, axisYG, axisYB := float32(74.0/255.0), float32(143.0/255.0), float32(226.0/255.0)
	axisA := float32(0.62)
	if !dark {
		minorR, minorG, minorB, minorA = 92.0/255.0, 104.0/255.0, 118.0/255.0, 0.13
		majorR, majorG, majorB, majorA = 68.0/255.0, 80.0/255.0, 96.0/255.0, 0.28
		axisA = 0.52
	}
	fadeRadius := float32(halfExt * 1.05)

	lines := make([]lineVertex, 0, 2*((ixMax-ixMin+1)+(iyMax-iyMin+1)))
	for ix := ixMin; ix <= ixMax; ix++ {
		x := float32(float64(ix) * minorStep)
		r, g, b, a := minorR, minorG, minorB, minorA
		switch {
		case ix == 0:
			r, g, b, a = axisYR, axisYG, axisYB, axisA
		case ix%majorEvery == 0:
			r, g, b, a = majorR, majorG, majorB, majorA
		}
		lines = append(lines,
			lineVertex{x, yMin, z, r, g, b, a, fadeRadius},
			lineVertex{x, yMax, z, r, g, b, a, fadeRadius},
		)
	}
	for iy := iyMin; iy <= iyMax; iy++ {
		y := float32(float64(iy) * minorStep)
		r, g, b, a := minorR, minorG, minorB, minorA
		switch {
		case iy == 0:
			r, g, b, a = axisXR, axisXG, axisXB, axisA
		case iy%majorEvery == 0:
			r, g, b, a = majorR, majorG, majorB, majorA
		}
		lines = append(lines,
			lineVertex{xMin, y, z, r, g, b, a, fadeRadius},
			lineVertex{xMax, y, z, r, g, b, a, fadeRadius},
		)
	}
	return lines, [3]float32{float32(cx), float32(cy), z}
}

func appendGroundShadowQuad(dst []gpuVertex, bb math3d.BBox3, dark bool) []gpuVertex {
	z := float32(bb.Min.Z - 0.148)
	cx := float32(0.5 * (bb.Min.X + bb.Max.X))
	cy := float32(0.5 * (bb.Min.Y + bb.Max.Y))
	rx := float32(0.68 * (bb.Max.X - bb.Min.X))
	ry := float32(0.68 * (bb.Max.Y - bb.Min.Y))
	if rx < 1.2 {
		rx = 1.2
	}
	if ry < 1.2 {
		ry = 1.2
	}
	opacity := float32(0.36)
	if !dark {
		opacity = 0.26
	}
	v := func(x, y, u, w float32) gpuVertex {
		return gpuVertex{
			px: x, py: y, pz: z,
			nx: 0, ny: 0, nz: 1,
			r: u, g: w, b: 0, a: opacity,
			met: -3.0,
		}
	}
	p00 := v(cx-rx, cy-ry, -1, -1)
	p10 := v(cx+rx, cy-ry, 1, -1)
	p11 := v(cx+rx, cy+ry, 1, 1)
	p01 := v(cx-rx, cy+ry, -1, 1)
	return append(dst, p00, p10, p11, p00, p11, p01)
}

func appendStreamlineLines(dst []lineVertex, sl *scene.StreamlineSet, lut *colormap.LUT) []lineVertex {
	for li := 0; li < len(sl.Offsets)-1; li++ {
		start := int(sl.Offsets[li])
		end := int(sl.Offsets[li+1])
		for i := start; i < end-1; i++ {
			p0 := i * 3
			p1 := (i + 1) * 3
			col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
			if i < len(sl.Scalars) {
				col = lut.Sample(clamp01(sl.Scalars[i]))
			}
			r, g, b := float32(col.R)/255.0, float32(col.G)/255.0, float32(col.B)/255.0
			dst = append(dst,
				lineVertex{sl.Points[p0], sl.Points[p0+1], sl.Points[p0+2], r, g, b, 0.95, 0},
				lineVertex{sl.Points[p1], sl.Points[p1+1], sl.Points[p1+2], r, g, b, 0.95, 0},
			)
		}
	}
	return dst
}

// appendSelectedCreaseLines extracts boundary and sharp crease edges (> 50 deg dihedral)
// of selectedComp and emits a crisp Flyout-style warm amber-gold (#FACC15) outline.
func appendSelectedCreaseLines(dst []lineVertex, m *scene.MeshBuffer, selectedComp uint32) []lineVertex {
	if m == nil || selectedComp == 0 || m.TriangleCount() == 0 {
		return dst
	}
	type vKey [3]int32
	type edgeKey struct{ a, b vKey }
	type edgeInfo struct {
		p0, p1 [3]float32
		n0, n1 [3]float32
		count  int
		sharp  bool
	}
	quant := func(x, y, z float32) vKey {
		return vKey{
			int32(math.Round(float64(x) * 2000.0)),
			int32(math.Round(float64(y) * 2000.0)),
			int32(math.Round(float64(z) * 2000.0)),
		}
	}
	lessKey := func(a, b vKey) bool {
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		if a[1] != b[1] {
			return a[1] < b[1]
		}
		return a[2] < b[2]
	}

	edges := make(map[edgeKey]*edgeInfo, 256)
	nTris := m.TriangleCount()
	for t := 0; t < nTris; t++ {
		if t >= len(m.ComponentID) || m.ComponentID[t] != selectedComp {
			continue
		}
		vi0, vi1, vi2 := m.Indices[t*3], m.Indices[t*3+1], m.Indices[t*3+2]
		p := [3][3]float32{
			{m.Positions[vi0*3], m.Positions[vi0*3+1], m.Positions[vi0*3+2]},
			{m.Positions[vi1*3], m.Positions[vi1*3+1], m.Positions[vi1*3+2]},
			{m.Positions[vi2*3], m.Positions[vi2*3+1], m.Positions[vi2*3+2]},
		}
		e1x, e1y, e1z := p[1][0]-p[0][0], p[1][1]-p[0][1], p[1][2]-p[0][2]
		e2x, e2y, e2z := p[2][0]-p[0][0], p[2][1]-p[0][1], p[2][2]-p[0][2]
		nx, ny, nz := e1y*e2z-e1z*e2y, e1z*e2x-e1x*e2z, e1x*e2y-e1y*e2x
		nLen := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
		if nLen <= 1e-6 {
			continue
		}
		nx, ny, nz = nx/nLen, ny/nLen, nz/nLen
		k := [3]vKey{
			quant(p[0][0], p[0][1], p[0][2]),
			quant(p[1][0], p[1][1], p[1][2]),
			quant(p[2][0], p[2][1], p[2][2]),
		}
		for e := 0; e < 3; e++ {
			i0, i1 := e, (e+1)%3
			ka, kb := k[i0], k[i1]
			if ka == kb {
				continue
			}
			pa, pb := p[i0], p[i1]
			if lessKey(kb, ka) {
				ka, kb = kb, ka
				pa, pb = pb, pa
			}
			ek := edgeKey{a: ka, b: kb}
			info, ok := edges[ek]
			if !ok {
				edges[ek] = &edgeInfo{p0: pa, p1: pb, n0: [3]float32{nx, ny, nz}, n1: [3]float32{nx, ny, nz}, count: 1}
			} else {
				info.count++
				info.n1 = [3]float32{nx, ny, nz}
				dot := info.n0[0]*nx + info.n0[1]*ny + info.n0[2]*nz
				if dot < 0.643 { // > ~50 degrees dihedral crease
					info.sharp = true
				}
			}
		}
	}

	const r, g, b, a = float32(250.0 / 255.0), float32(204.0 / 255.0), float32(21.0 / 255.0), float32(0.96)
	for _, info := range edges {
		if info.count == 1 || info.sharp {
			// Offset slightly along the bisector normal to prevent Z-fighting against either face.
			bx := info.n0[0] + info.n1[0]
			by := info.n0[1] + info.n1[1]
			bz := info.n0[2] + info.n1[2]
			bLen := float32(math.Sqrt(float64(bx*bx + by*by + bz*bz)))
			if bLen > 1e-4 {
				bx, by, bz = bx/bLen, by/bLen, bz/bLen
			} else {
				bx, by, bz = info.n0[0], info.n0[1], info.n0[2]
			}
			ox, oy, oz := bx*0.005, by*0.005, bz*0.005
			dst = append(dst,
				lineVertex{info.p0[0] + ox, info.p0[1] + oy, info.p0[2] + oz, r, g, b, a, 0},
				lineVertex{info.p1[0] + ox, info.p1[1] + oy, info.p1[2] + oz, r, g, b, a, 0},
			)
		}
	}
	return dst
}

func appendStationLoopLines(dst []lineVertex, loop []math3d.Vec3) []lineVertex {
	n := len(loop)
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	const r, g, b, a = float32(168.0 / 255.0), float32(85.0 / 255.0), float32(247.0 / 255.0), float32(0.35)
	for i := 0; i < segCount; i++ {
		p0 := loop[i]
		p1 := loop[(i+1)%n]
		dst = append(dst,
			lineVertex{float32(p0.X), float32(p0.Y), float32(p0.Z), r, g, b, a, 0},
			lineVertex{float32(p1.X), float32(p1.Y), float32(p1.Z), r, g, b, a, 0},
		)
	}
	return dst
}

func appendActiveLoopLines(dst []lineVertex, loop []math3d.Vec3) []lineVertex {
	n := len(loop)
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	const r, g, b, a = float32(232.0 / 255.0), float32(121.0 / 255.0), float32(249.0 / 255.0), float32(1.0)
	for i := 0; i < segCount; i++ {
		p0 := loop[i]
		p1 := loop[(i+1)%n]
		dst = append(dst,
			lineVertex{float32(p0.X), float32(p0.Y), float32(p0.Z), r, g, b, a, 0},
			lineVertex{float32(p1.X), float32(p1.Y), float32(p1.Z), r, g, b, a, 0},
		)
	}
	return dst
}

func gizmoScaleForCamera(g *scene.GizmoState, cam camera.State) float32 {
	if g != nil && g.Scale > 0 {
		return float32(g.Scale)
	}
	d := cam.Distance * 0.10
	if d < 0.55 {
		d = 0.55
	}
	if d > 2.0 {
		d = 2.0
	}
	return float32(d)
}

func buildGizmoVerts(g *scene.GizmoState, cam camera.State, forPick bool) []gpuVertex {
	if g == nil || !g.Visible {
		return nil
	}
	scale := gizmoScaleForCamera(g, cam)
	ox, oy, oz := float32(g.Origin.X), float32(g.Origin.Y), float32(g.Origin.Z)

	type axisSpec struct {
		ax, ay, az float32
		ux, uy, uz float32
		vx, vy, vz float32
		rB, gB, bB float32
		compID     uint32
	}
	// Desaturated industrial CAD RGB axis palette (X: #D94A4A, Y: #3CA85C, Z: #3B82F6)
	axes := [3]axisSpec{
		{1, 0, 0, 0, 1, 0, 0, 0, 1, 217.0 / 255.0, 74.0 / 255.0, 74.0 / 255.0, pick.CompGizmoX},
		{0, 1, 0, 0, 0, 1, 1, 0, 0, 60.0 / 255.0, 168.0 / 255.0, 92.0 / 255.0, pick.CompGizmoY},
		{0, 0, 1, 1, 0, 0, 0, 1, 0, 59.0 / 255.0, 130.0 / 255.0, 246.0 / 255.0, pick.CompGizmoZ},
	}

	const segs = 16
	shaftR := 0.018 * scale
	headLen := 0.22 * scale
	coneR := 0.055 * scale
	if forPick {
		shaftR *= 2.8
		coneR *= 1.8
	}
	shaftStart := 0.04 * scale
	coneBase := scale - headLen
	shaftEnd := coneBase + 0.02*scale
	coneTip := 1.0 * scale

	verts := make([]gpuVertex, 0, 3*segs*12+8*16*6)
	for ai, a := range axes {
		rB, gB, bB := a.rB, a.gB, a.bB
		if g.ActiveAxis == ai {
			rB = min32(1.0, rB*0.65+0.35)
			gB = min32(1.0, gB*0.65+0.35)
			bB = min32(1.0, bB*0.65+0.35)
		}
		pid := pick.EncodePickID(a.compID, 0)
		tipX, tipY, tipZ := ox+a.ax*coneTip, oy+a.ay*coneTip, oz+a.az*coneTip
		baseCX, baseCY, baseCZ := ox+a.ax*coneBase, oy+a.ay*coneBase, oz+a.az*coneBase

		for k := 0; k < segs; k++ {
			th0 := 2.0 * math.Pi * float64(k) / float64(segs)
			th1 := 2.0 * math.Pi * float64(k+1) / float64(segs)
			c0, s0 := float32(math.Cos(th0)), float32(math.Sin(th0))
			c1, s1 := float32(math.Cos(th1)), float32(math.Sin(th1))

			n0x, n0y, n0z := c0*a.ux+s0*a.vx, c0*a.uy+s0*a.vy, c0*a.uz+s0*a.vz
			n1x, n1y, n1z := c1*a.ux+s1*a.vx, c1*a.uy+s1*a.vy, c1*a.uz+s1*a.vz

			b0x, b0y, b0z := ox+a.ax*shaftStart+n0x*shaftR, oy+a.ay*shaftStart+n0y*shaftR, oz+a.az*shaftStart+n0z*shaftR
			b1x, b1y, b1z := ox+a.ax*shaftStart+n1x*shaftR, oy+a.ay*shaftStart+n1y*shaftR, oz+a.az*shaftStart+n1z*shaftR
			t0x, t0y, t0z := ox+a.ax*shaftEnd+n0x*shaftR, oy+a.ay*shaftEnd+n0y*shaftR, oz+a.az*shaftEnd+n0z*shaftR
			t1x, t1y, t1z := ox+a.ax*shaftEnd+n1x*shaftR, oy+a.ay*shaftEnd+n1y*shaftR, oz+a.az*shaftEnd+n1z*shaftR

			v := func(px, py, pz, nx, ny, nz float32) gpuVertex {
				return gpuVertex{px, py, pz, nx, ny, nz, rB, gB, bB, 1.0, -1.0, 0.35, 1.35, 0, rB, gB, bB, 0.25, pid}
			}
			verts = append(verts,
				v(b0x, b0y, b0z, n0x, n0y, n0z), v(t0x, t0y, t0z, n0x, n0y, n0z), v(t1x, t1y, t1z, n1x, n1y, n1z),
				v(b0x, b0y, b0z, n0x, n0y, n0z), v(t1x, t1y, t1z, n1x, n1y, n1z), v(b1x, b1y, b1z, n1x, n1y, n1z),
			)

			if g.Mode != scene.GizmoScale {
				cb0x, cb0y, cb0z := baseCX+n0x*coneR, baseCY+n0y*coneR, baseCZ+n0z*coneR
				cb1x, cb1y, cb1z := baseCX+n1x*coneR, baseCY+n1y*coneR, baseCZ+n1z*coneR
				cn0x, cn0y, cn0z := n0x*0.92+a.ax*0.39, n0y*0.92+a.ay*0.39, n0z*0.92+a.az*0.39
				cn1x, cn1y, cn1z := n1x*0.92+a.ax*0.39, n1y*0.92+a.ay*0.39, n1z*0.92+a.az*0.39
				verts = append(verts,
					v(cb0x, cb0y, cb0z, cn0x, cn0y, cn0z), v(tipX, tipY, tipZ, a.ax, a.ay, a.az), v(cb1x, cb1y, cb1z, cn1x, cn1y, cn1z),
					v(baseCX, baseCY, baseCZ, -a.ax, -a.ay, -a.az), v(cb1x, cb1y, cb1z, -a.ax, -a.ay, -a.az), v(cb0x, cb0y, cb0z, -a.ax, -a.ay, -a.az),
				)
			}
		}

		if g.Mode == scene.GizmoScale {
			halfC := float32(0.055) * scale
			if forPick {
				halfC *= 1.6
			}
			ccx := baseCX + a.ax*halfC
			ccy := baseCY + a.ay*halfC
			ccz := baseCZ + a.az*halfC
			pt := func(da, du, dv float32) (float32, float32, float32) {
				return ccx + a.ax*da + a.ux*du + a.vx*dv,
					ccy + a.ay*da + a.uy*du + a.vy*dv,
					ccz + a.az*da + a.uz*du + a.vz*dv
			}
			v := func(px, py, pz, nx, ny, nz float32) gpuVertex {
				return gpuVertex{px, py, pz, nx, ny, nz, rB, gB, bB, 1.0, -1.0, 0.35, 1.35, 0, rB, gB, bB, 0.25, pid}
			}
			addCubeQuad := func(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z, p3x, p3y, p3z, nx, ny, nz float32) {
				verts = append(verts,
					v(p0x, p0y, p0z, nx, ny, nz), v(p1x, p1y, p1z, nx, ny, nz), v(p2x, p2y, p2z, nx, ny, nz),
					v(p0x, p0y, p0z, nx, ny, nz), v(p2x, p2y, p2z, nx, ny, nz), v(p3x, p3y, p3z, nx, ny, nz),
				)
			}
			c000x, c000y, c000z := pt(-halfC, -halfC, -halfC)
			c100x, c100y, c100z := pt(halfC, -halfC, -halfC)
			c110x, c110y, c110z := pt(halfC, halfC, -halfC)
			c010x, c010y, c010z := pt(-halfC, halfC, -halfC)
			c001x, c001y, c001z := pt(-halfC, -halfC, halfC)
			c101x, c101y, c101z := pt(halfC, -halfC, halfC)
			c111x, c111y, c111z := pt(halfC, halfC, halfC)
			c011x, c011y, c011z := pt(-halfC, halfC, halfC)

			addCubeQuad(c100x, c100y, c100z, c110x, c110y, c110z, c111x, c111y, c111z, c101x, c101y, c101z, a.ax, a.ay, a.az)
			addCubeQuad(c010x, c010y, c010z, c000x, c000y, c000z, c001x, c001y, c001z, c011x, c011y, c011z, -a.ax, -a.ay, -a.az)
			addCubeQuad(c010x, c010y, c010z, c011x, c011y, c011z, c111x, c111y, c111z, c110x, c110y, c110z, a.ux, a.uy, a.uz)
			addCubeQuad(c000x, c000y, c000z, c100x, c100y, c100z, c101x, c101y, c101z, c001x, c001y, c001z, -a.ux, -a.uy, -a.uz)
			addCubeQuad(c001x, c001y, c001z, c101x, c101y, c101z, c111x, c111y, c111z, c011x, c011y, c011z, a.vx, a.vy, a.vz)
			addCubeQuad(c000x, c000y, c000z, c010x, c010y, c010z, c110x, c110y, c110z, c100x, c100y, c100z, -a.vx, -a.vy, -a.vz)
		}
	}

	if !forPick {
		const stacks, slices = 8, 16
		sphR := 0.038 * scale
		for st := 0; st < stacks; st++ {
			phi0 := -math.Pi*0.5 + math.Pi*float64(st)/float64(stacks)
			phi1 := -math.Pi*0.5 + math.Pi*float64(st+1)/float64(stacks)
			cp0, sp0 := float32(math.Cos(phi0)), float32(math.Sin(phi0))
			cp1, sp1 := float32(math.Cos(phi1)), float32(math.Sin(phi1))
			for sl := 0; sl < slices; sl++ {
				th0 := 2.0 * math.Pi * float64(sl) / float64(slices)
				th1 := 2.0 * math.Pi * float64(sl+1) / float64(slices)
				ct0, st0 := float32(math.Cos(th0)), float32(math.Sin(th0))
				ct1, st1 := float32(math.Cos(th1)), float32(math.Sin(th1))

				n00x, n00y, n00z := cp0*ct0, cp0*st0, sp0
				n01x, n01y, n01z := cp0*ct1, cp0*st1, sp0
				n10x, n10y, n10z := cp1*ct0, cp1*st0, sp1
				n11x, n11y, n11z := cp1*ct1, cp1*st1, sp1

				v := func(nx, ny, nz float32) gpuVertex {
					return gpuVertex{
						ox + nx*sphR, oy + ny*sphR, oz + nz*sphR,
						nx, ny, nz,
						241.0 / 255.0, 245.0 / 255.0, 249.0 / 255.0, 1.0,
						-1.0, 0.35, 1.35, 0,
						1, 1, 1, 0.25, 0,
					}
				}
				verts = append(verts,
					v(n00x, n00y, n00z), v(n10x, n10y, n10z), v(n11x, n11y, n11z),
					v(n00x, n00y, n00z), v(n11x, n11y, n11z), v(n01x, n01y, n01z),
				)
			}
		}
	}
	return verts
}

func isAlwaysVisibleHardwareRole(role string) bool {
	r := strings.ToLower(role)
	if r == "hw_exhaust_plume" {
		return false
	}
	isExternal := strings.Contains(r, "hw_pylon") || strings.Contains(r, "hw_rail") ||
		strings.Contains(r, "hw_weapon") || strings.Contains(r, "hw_missile") ||
		strings.Contains(r, "hw_eots") || strings.Contains(r, "hw_gun") ||
		strings.Contains(r, "hw_probe") || strings.Contains(r, "hw_tailhook") ||
		strings.Contains(r, "hw_speedbrake") || strings.Contains(r, "external")
	isPropulsion := strings.Contains(r, "hw_engine") || strings.Contains(r, "hw_exhaust") ||
		strings.Contains(r, "hw_nozzle") || strings.Contains(r, "hw_intake") ||
		strings.Contains(r, "hw_inlet_duct") || strings.Contains(r, "hw_duct") ||
		strings.Contains(r, "nozzle")
	isCockpit := strings.Contains(r, "hw_cockpit") || strings.Contains(r, "hw_hud") ||
		strings.Contains(r, "cockpit") || strings.Contains(r, "ejection_seat") ||
		strings.Contains(r, "seat") || strings.Contains(r, "hud")
	return isExternal || isPropulsion || isCockpit
}

func movingPartStyle(role string, col color.RGBA, deflected bool) (rBase, gBase, bBase, alpha, specBoost, rimR, rimG, rimB, rimStrength float32) {
	r := strings.ToLower(role)
	alpha = 1.0
	specBoost = 1.0
	rBase, gBase, bBase = 166, 181, 198

	switch {
	case r == "hw_clash":
		rBase, gBase, bBase = 229, 62, 62
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 110, 110, 1.10
	case r == "hw_fuel_pipe":
		rBase, gBase, bBase = 232, 178, 52
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 255, 224, 120, 0.45
	case r == "hw_inlet_duct":
		rBase, gBase, bBase = 76, 94, 114
		specBoost = 1.40
		rimR, rimG, rimB, rimStrength = 132, 168, 206, 0.38
	case r == "hw_exhaust_plume":
		if deflected {
			// Bright warning red-orange crimson glow for clashing/impinging heatbeam
			rBase, gBase, bBase = 255, 52, 38
			alpha = 165.0 / 255.0
			specBoost = 1.45
			rimR, rimG, rimB, rimStrength = 255, 118, 92, 0.95
		} else {
			// Crisp translucent amber-orange thermal jet glow in X-Ray mode
			rBase, gBase, bBase = 255, 132, 32
			alpha = 115.0 / 255.0
			specBoost = 1.35
			rimR, rimG, rimB, rimStrength = 255, 188, 96, 0.72
		}
	case r == "hw_exhaust_shroud":
		// Dark heat-tinted charred titanium / Inconel 718 afterburner nozzle.
		rBase, gBase, bBase = 62, 58, 64
		specBoost = 1.28
		rimR, rimG, rimB, rimStrength = 78, 74, 82, 0.18
	case r == "hw_engine":
		rBase, gBase, bBase = 224, 122, 47
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 168, 96, 0.45
	case r == "hw_duct":
		rBase, gBase, bBase = 91, 135, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 140, 185, 232, 0.38
	case r == "hw_fuel":
		rBase, gBase, bBase = 212, 167, 44
		specBoost = 1.10
		rimR, rimG, rimB, rimStrength = 248, 212, 104, 0.35
	case r == "hw_avionics":
		rBase, gBase, bBase = 46, 168, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 104, 224, 240, 0.42
	case r == "hw_cockpit":
		rBase, gBase, bBase = 60, 154, 110
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 112, 218, 168, 0.40
	case r == "hw_weapons":
		rBase, gBase, bBase = 139, 108, 232
		specBoost = 1.20
		rimR, rimG, rimB, rimStrength = 188, 164, 255, 0.42
	case r == "hw_gear":
		rBase, gBase, bBase = 184, 194, 204
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 224, 234, 244, 0.35
	case r == "hw_cockpit_hud":
		rBase, gBase, bBase = 64, 218, 148
		alpha = 110.0 / 255.0
		specBoost = 1.85
		rimR, rimG, rimB, rimStrength = 96, 236, 172, 0.35
	case strings.HasPrefix(r, "hw_cockpit_"):
		// Opaque tactical ACES II seat, tub, harness, and yellow ejection handle.
		rBase, gBase, bBase = 70, 78, 84
		alpha = 1.0
		specBoost = 0.72
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case r == "hw_eots_prism":
		rBase, gBase, bBase = 58, 104, 148
		alpha = 185.0 / 255.0
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 120, 180, 230, 0.30
	case strings.HasPrefix(r, "hw_engine_"):
		rBase, gBase, bBase = 132, 142, 154
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case strings.HasPrefix(r, "hw_gun_") || strings.HasPrefix(r, "hw_probe_") ||
		strings.HasPrefix(r, "hw_tailhook_") || strings.HasPrefix(r, "hw_weapon_") ||
		strings.HasPrefix(r, "hw_eots_"):
		rBase, gBase, bBase = 118, 128, 140
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 42, 46, 54, 0.0
	case r == "hw_pylon":
		rBase, gBase, bBase = 122, 134, 150
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 172, 186, 204, 0.32
	case strings.Contains(r, "tire") || strings.Contains(r, "wheel"):
		rBase, gBase, bBase = 30, 36, 43
		specBoost = 0.25
		rimR, rimG, rimB, rimStrength = 55, 65, 78, 0.22
	case strings.Contains(r, "canopy") || strings.Contains(r, "glass") || strings.Contains(r, "cockpit"):
		rBase, gBase, bBase = 218, 178, 78
		alpha = 0.24
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 250, 215, 110, 0.55
	case strings.Contains(r, "nozzle") || strings.Contains(r, "tvc") || strings.Contains(r, "exhaust") || strings.Contains(r, "petal"):
		// Dark heat-tinted charred titanium / Inconel 718 afterburner nozzle.
		rBase, gBase, bBase = 62, 58, 64
		specBoost = 1.28
		rimR, rimG, rimB, rimStrength = 78, 74, 82, 0.18
	case strings.Contains(r, "strut") || strings.Contains(r, "oleo") || strings.Contains(r, "gear"):
		rBase, gBase, bBase = 200, 212, 224
		specBoost = 1.65
		rimR, rimG, rimB, rimStrength = 220, 235, 250, 0.30
	case strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") || strings.Contains(r, "bay") || strings.Contains(r, "door"):
		rBase, gBase, bBase = 150, 168, 188
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 245, 158, 11, 0.65
		}
	case strings.Contains(r, "flap") || strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") || strings.Contains(r, "canard") || strings.Contains(r, "slat"):
		rBase, gBase, bBase = 158, 176, 196
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.65
		}
	default:
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.55
		}
	}

	if col.A > 0 {
		rBase, gBase, bBase = float32(col.R), float32(col.G), float32(col.B)
		if col.A == 255 {
			alpha = 1.0
		} else {
			alpha = float32(col.A) / 255.0
		}
	}
	return
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func clampU8f(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func ensureRGBA(img *image.RGBA, w, h int) *image.RGBA {
	if img != nil && img.Bounds().Dx() == w && img.Bounds().Dy() == h {
		return img
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}
