// Package gpuvk provides Aperture's pure Hardware Vulkan (1.2/1.3/1.4 + 4x MSAA)
// offscreen 3D CAD/CAE viewport renderer with embedded SPIR-V shaders and zero
// external Go dependencies.
package gpuvk

import (
	"errors"
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
	"image"
	"math"
	"strings"
	"sync"
)

// ErrUnavailable is returned when hardware Vulkan rendering is not available on
// the current platform, build configuration (e.g. CGO_ENABLED=0), or headless
// environment without a Vulkan ICD.
var ErrUnavailable = errors.New("gpuvk: hardware Vulkan renderer unavailable")

// MemoryStats reports exact active Vulkan device memory allocations tracked by
// the renderer (sum of live vkAllocateMemory req.size allocations).
type MemoryStats struct {
	TotalAllocatedBytes uint64
	DeviceLocalBytes    uint64
	HostVisibleBytes    uint64
	RenderTargetBytes   uint64
	VBOBytes            uint64
	DecalBytes          uint64
	ReadbackBytes       uint64
	PathTraceBytes      uint64
	ActiveAllocations   uint32
}

// BlurredBackdropImage downsamples src (1/4 res) and runs a fast 2-pass Kawase blur
// suitable for compositing real frosted Liquid Glass behind floating viewport overlays.
func BlurredBackdropImage(src *image.RGBA) *image.RGBA {
	return swrast.BlurredBackdropImage(src)
}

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
	selectedHash    uint64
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
	selLineStart     int
	gridCenter       [3]float32
	wireColor        [4]float32
	decalUBO          gpuDecalUBO
	decalAtlasRGBA    []byte
	decalAtlasW       int
	decalAtlasH       int
	groundShadowStart int
	groundShadowBBox  math3d.BBox3
	hasGroundShadow   bool
	hardEdgeStart     int
	hardEdgeEnd       int
}

func meshKeyMatchesExceptTheme(a, b meshCacheKey) bool {
	a.darkTheme = b.darkTheme
	return a == b
}

func wireColorForTheme(effMode ViewportShadingMode, darkTheme bool) [4]float32 {
	if effMode == ShadingWireframe {
		if darkTheme {
			return [4]float32{30.0 / 255.0, 35.0 / 255.0, 43.0 / 255.0, 1.0}
		}
		return [4]float32{232.0 / 255.0, 237.0 / 255.0, 243.0 / 255.0, 1.0}
	}
	if darkTheme {
		return [4]float32{165.0 / 255.0, 185.0 / 255.0, 210.0 / 255.0, 0.85}
	}
	return [4]float32{35.0 / 255.0, 44.0 / 255.0, 56.0 / 255.0, 0.85}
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
		return ShadingStudioPBR
	}
	return mode
}

func isCADViewportMode(mode ViewportShadingMode) bool {
	return mode == ShadingCADWithEdges || mode == ShadingCAD
}

func buildSceneGeometry(s *scene.Scene, opts swrast.Options) builtSceneGeometry {
	return buildSceneGeometryWithMode(s, opts, ShadingCADWithEdges)
}

func buildSceneGeometryWithMode(s *scene.Scene, opts swrast.Options, viewMode ViewportShadingMode) builtSceneGeometry {
	geom, _ := buildSceneGeometryWithEdges(s, opts, viewMode, nil)
	return geom
}

type geomBuildScratch struct {
	opaqueVerts      []gpuVertex
	wireVerts        []gpuVertex
	translucentVerts []gpuVertex
	overlayLines     []lineVertex
	crease           selectedCreaseScratch
	normals          smoothNormalsScratch
}

func estimateSceneVertCounts(s *scene.Scene) (opaqueVerts, translucentVerts int) {
	if s == nil {
		return 0, 0
	}
	if s.Primary != nil {
		opaqueVerts += s.Primary.TriangleCount() * 3
	}
	for _, hp := range s.HardwareParts {
		if hp.Mesh != nil {
			n := hp.Mesh.TriangleCount() * 3
			opaqueVerts += n
			translucentVerts += n / 4
		}
	}
	for _, mp := range s.MovingParts {
		if mp.Mesh != nil {
			n := mp.Mesh.TriangleCount() * 3
			opaqueVerts += n
			translucentVerts += n / 4
		}
	}
	return opaqueVerts, translucentVerts
}

func buildSceneGeometryWithEdges(s *scene.Scene, opts swrast.Options, viewMode ViewportShadingMode, cachedEdges []CADEdge) (builtSceneGeometry, []CADEdge) {
	return buildSceneGeometryWithEdgesReuse(s, opts, viewMode, cachedEdges, nil)
}

func buildSceneGeometryWithEdgesReuse(s *scene.Scene, opts swrast.Options, viewMode ViewportShadingMode, cachedEdges []CADEdge, scratch *geomBuildScratch) (builtSceneGeometry, []CADEdge) {
	var out builtSceneGeometry
	if s == nil {
		return out, cachedEdges
	}
	var creaseScratch *selectedCreaseScratch
	var normScratch *smoothNormalsScratch
	if scratch != nil {
		out.opaqueVerts = scratch.opaqueVerts[:0]
		out.wireVerts = scratch.wireVerts[:0]
		out.translucentVerts = scratch.translucentVerts[:0]
		out.overlayLines = scratch.overlayLines[:0]
		creaseScratch = &scratch.crease
		normScratch = &scratch.normals
	}
	estOpaque, estTrans := estimateSceneVertCounts(s)
	if cap(out.opaqueVerts) < estOpaque {
		out.opaqueVerts = make([]gpuVertex, 0, estOpaque)
	}
	if cap(out.translucentVerts) < estTrans {
		out.translucentVerts = make([]gpuVertex, 0, estTrans)
	}

	effMode := effectiveViewportShadingMode(opts.Shading, viewMode)
	out.wireColor = wireColorForTheme(effMode, opts.DarkTheme)

	failingComps := s.ResolvedFailingComps()
	focusOn := isFocusActive(s)
	focusDim := s.FocusDimAlpha

	// Overlap CAD hard-edge extraction of the primary mesh with parallel
	// vertex buffer construction when both are needed for large meshes.
	var primaryEdgesWG sync.WaitGroup
	var primaryEdges []CADEdge
	primaryEdgesStarted := false
	if cachedEdges == nil && (effMode == ShadingCADWithEdges || effMode == ShadingWireframe) &&
		s.Primary != nil && s.Primary.TriangleCount() >= 2048 {
		primaryEdgesStarted = true
		primaryMesh := s.Primary
		primaryEdgesWG.Add(1)
		go func() {
			defer primaryEdgesWG.Done()
			primaryEdges = extractMeshCADHardEdgesWorkers(primaryMesh, DefaultCADCreaseAngleDeg, 4)
		}()
	}
	if opts.Shading == swrast.ShadingXRay {
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			if strings.EqualFold(hp.Role, "hw_exhaust_plume") {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s, nil, math3d.BBox3{}, opts, false, 0, normScratch)
				continue
			}
			out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, hp, s, nil, math3d.BBox3{}, opts, true, 0, normScratch)
		}
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			_, out.translucentVerts = appendPrimaryVerts(out.translucentVerts, out.translucentVerts, s.Primary, s.Aero, s.SelectedComp, failingComps, nil, nil, opts, false, s, false, effMode, normScratch)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s, nil, math3d.BBox3{}, opts, false, 0, normScratch)
		}
	} else {
		cadMode := isCADViewportMode(effMode)
		var liv *livery.LiverySpec
		if !cadMode && opts.Shading == swrast.ShadingMatte && !isBlankLivery(s.Livery) {
			liv = s.Livery
		}
		var primaryBBox math3d.BBox3
		emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
		if !emptyPrimary {
			primaryBBox = s.Primary.BBox
		}
		cpuLiv := liv
		if !cadMode && liv != nil && len(liv.Decals) > 0 {
			out.decalUBO, out.decalAtlasRGBA, out.decalAtlasW, out.decalAtlasH, cpuLiv = buildGPUDecals(liv, primaryBBox)
		}
		if !emptyPrimary {
			start := len(out.opaqueVerts)
			out.opaqueVerts, out.translucentVerts = appendPrimaryVerts(out.opaqueVerts, out.translucentVerts, s.Primary, s.Aero, s.SelectedComp, failingComps, cpuLiv, s.CompNames, opts, false, s, focusOn, effMode, normScratch)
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
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s, nil, primaryBBox, opts, false, focusDim, normScratch)
				continue
			}
			_, _, _, alpha, _, _, _, _, _ := movingPartStyle(hp.Role, hp.Color, hp.Deflected)
			if !isFocusedHW && alpha < 0.999 {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, hp, s, nil, primaryBBox, opts, false, 0, normScratch)
				continue
			}
			start := len(out.opaqueVerts)
			out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, hp, s, nil, primaryBBox, opts, isFocusedHW, 0, normScratch)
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
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s, nil, primaryBBox, opts, false, focusDim, normScratch)
				continue
			}
			_, _, _, alpha, _, _, _, _, _ := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
			if alpha < 0.999 {
				out.translucentVerts = appendMovingPartVerts(out.translucentVerts, mp, s, nil, primaryBBox, opts, false, 0, normScratch)
			} else {
				start := len(out.opaqueVerts)
				out.opaqueVerts = appendMovingPartVerts(out.opaqueVerts, mp, s, cpuLiv, primaryBBox, opts, false, 0, normScratch)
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
		_, out.translucentVerts = appendPrimaryVerts(out.translucentVerts, out.translucentVerts, s.Ghost, nil, 0, nil, nil, nil, opts, true, nil, false, effMode, normScratch)
	}

	if s.Primary != nil && !s.Primary.BBox.IsEmpty() {
		out.gridLines, out.gridCenter = buildGroundGridLines(s.Primary.BBox, opts.DarkTheme)
		out.groundShadowStart = len(out.translucentVerts)
		out.groundShadowBBox = s.Primary.BBox
		out.hasGroundShadow = true
		out.translucentVerts = appendGroundShadowQuad(out.translucentVerts, s.Primary.BBox, opts.DarkTheme)
	} else {
		out.gridLines, out.gridCenter = buildGroundGridLines(defaultEmptyGridBBox(), opts.DarkTheme)
	}

	if s.Streamlines != nil && len(s.Streamlines.Offsets) >= 2 {
		lut := colormap.Lookup(opts.ColormapName)
		out.overlayLines = appendStreamlineLines(out.overlayLines, s.Streamlines, lut)
	}

	outEdges := cachedEdges
	if effMode == ShadingCADWithEdges || effMode == ShadingWireframe {
		edgeCol := cadHardEdgeColor(effMode, opts.DarkTheme)
		if outEdges == nil {
			emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
			if !emptyPrimary {
				if primaryEdgesStarted {
					primaryEdgesWG.Wait()
					outEdges = primaryEdges
				} else {
					outEdges = append(outEdges, ExtractMeshCADHardEdges(s.Primary, DefaultCADCreaseAngleDeg)...)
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
				outEdges = append(outEdges, ExtractMeshCADHardEdges(hp.Mesh, DefaultCADCreaseAngleDeg)...)
			}
			for _, mp := range s.MovingParts {
				if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
					continue
				}
				outEdges = append(outEdges, ExtractMeshCADHardEdges(mp.Mesh, DefaultCADCreaseAngleDeg)...)
			}
		}
		out.hardEdgeStart = len(out.overlayLines)
		out.overlayLines = appendCADEdgeVerts(out.overlayLines, outEdges, edgeCol, cadEdgeOffsetM)
		out.hardEdgeEnd = len(out.overlayLines)
	}

	for _, loop := range s.StationLoops {
		if len(loop) >= 2 {
			out.overlayLines = appendStationLoopLines(out.overlayLines, loop)
		}
	}
	if len(s.ActiveLoop) >= 2 {
		out.overlayLines = appendActiveLoopLines(out.overlayLines, s.ActiveLoop)
	}

	out.selLineStart = len(out.overlayLines)
	if s.SelectedCompsFingerprint() != 0 {
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			out.overlayLines = appendSelectedCreaseLinesScratch(out.overlayLines, s.Primary, s, creaseScratch)
		}
		for _, hp := range s.HardwareParts {
			if hp.Mesh != nil && hp.Mesh.TriangleCount() > 0 {
				out.overlayLines = appendSelectedCreaseLinesScratch(out.overlayLines, hp.Mesh, s, creaseScratch)
			}
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh != nil && mp.Mesh.TriangleCount() > 0 {
				out.overlayLines = appendSelectedCreaseLinesScratch(out.overlayLines, mp.Mesh, s, creaseScratch)
			}
		}
	}

	if scratch != nil {
		scratch.opaqueVerts = out.opaqueVerts[:0]
		scratch.wireVerts = out.wireVerts[:0]
		scratch.translucentVerts = out.translucentVerts[:0]
		scratch.overlayLines = out.overlayLines[:0]
	}

	return out, outEdges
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

func trailingInstanceIndex(name string) int {
	n := len(name)
	i := n
	for i > 0 && name[i-1] >= '0' && name[i-1] <= '9' {
		i--
	}
	if i == n {
		return 1
	}
	val := 0
	for _, ch := range name[i:] {
		val = val*10 + int(ch-'0')
		if val > 10000 {
			return 1
		}
	}
	if val <= 0 {
		return 1
	}
	return val
}

var (
	cadSolidPalette = [8][3]float32{
		{207.0 / 255.0, 213.0 / 255.0, 222.0 / 255.0}, // 0: #CFD5DE light machined aluminum
		{91.0 / 255.0, 142.0 / 255.0, 201.0 / 255.0},  // 1: #5B8EC9 steel blue
		{74.0 / 255.0, 158.0 / 255.0, 82.0 / 255.0},   // 2: #4A9E52 engineering green
		{217.0 / 255.0, 167.0 / 255.0, 90.0 / 255.0},  // 3: #D9A75A machined gold/ochre
		{200.0 / 255.0, 109.0 / 255.0, 74.0 / 255.0},  // 4: #C86D4A terracotta
		{75.0 / 255.0, 150.0 / 255.0, 158.0 / 255.0},  // 5: #4B969E slate teal
		{179.0 / 255.0, 139.0 / 255.0, 89.0 / 255.0},  // 6: #B38B59 warm bronze
		{123.0 / 255.0, 122.0 / 255.0, 168.0 / 255.0}, // 7: #7B7AA8 muted violet-slate
	}
	cadSolidGraphite  = [3]float32{92.0 / 255.0, 100.0 / 255.0, 112.0 / 255.0} // #5C6470 dark graphite
	cadOrderCanard    = [8]int{6, 3, 5, 7, 1, 2, 4, 0}
	cadOrderNacelle   = [8]int{3, 5, 4, 6, 7, 1, 2, 0}
	cadOrderFuselage  = [8]int{0, 3, 5, 7, 1, 2, 4, 6}
	cadOrderMainWing  = [8]int{1, 2, 5, 3, 4, 6, 7, 0}
	cadOrderHStab     = [8]int{2, 5, 1, 3, 4, 6, 7, 0}
	cadOrderVStab     = [8]int{4, 3, 6, 7, 5, 1, 2, 0}
	cadOrderLERX      = [8]int{5, 1, 7, 2, 3, 4, 6, 0}
	cadOrderRadome    = [8]int{7, 5, 3, 1, 2, 4, 6, 0}
)

// cadSolidPartColor returns a deterministic CATIA V5-inspired solid CAD color
// per component role, instance index, and compID so assemblies are immediately distinguishable.
func cadSolidPartColor(compID uint32, compName string) (r, g, b float32) {
	low := strings.ToLower(strings.TrimSpace(compName))
	role := livery.NormalizeComponentRole(compName)
	inst := trailingInstanceIndex(low)

	pickFrom := func(order *[8]int, idx int) (float32, float32, float32) {
		c := cadSolidPalette[order[idx%8]]
		return c[0], c[1], c[2]
	}

	switch {
	case strings.Contains(low, "nozzle") || strings.Contains(low, "exhaust") ||
		strings.Contains(low, "tire") || strings.Contains(low, "wheel") ||
		strings.Contains(low, "grip") || role == "aft_deck":
		return cadSolidGraphite[0], cadSolidGraphite[1], cadSolidGraphite[2]
	case strings.Contains(low, "canard"):
		return pickFrom(&cadOrderCanard, inst-1)
	case strings.Contains(low, "nacelle") || strings.Contains(low, "pod") ||
		strings.Contains(low, "boom") || strings.Contains(low, "tank"):
		return pickFrom(&cadOrderNacelle, inst-1)
	case role == "fuselage":
		offset := inst - 1
		if offset == 0 && compID > 1 {
			offset = int(compID - 1)
		}
		return pickFrom(&cadOrderFuselage, offset)
	case role == "main_wing":
		return pickFrom(&cadOrderMainWing, inst-1)
	case role == "hstab":
		return pickFrom(&cadOrderHStab, inst-1)
	case role == "vstab" || role == "vtail":
		return pickFrom(&cadOrderVStab, inst-1)
	case role == "lerx":
		return pickFrom(&cadOrderLERX, inst-1)
	case role == "radome":
		return pickFrom(&cadOrderRadome, inst-1)
	default:
		idx := int(compID % uint32(len(cadSolidPalette)))
		c := cadSolidPalette[idx]
		return c[0], c[1], c[2]
	}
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
