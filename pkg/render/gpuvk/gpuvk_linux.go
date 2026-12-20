//go:build linux && cgo

package gpuvk

/*
#cgo pkg-config: vulkan
#include "vk_engine.h"
#include <stdlib.h>
*/
import "C"

import (
	_ "embed"
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

//go:embed shaders/bg.vert.spv
var spvBgVert []byte

//go:embed shaders/bg.frag.spv
var spvBgFrag []byte

//go:embed shaders/mesh.vert.spv
var spvMeshVert []byte

//go:embed shaders/mesh.frag.spv
var spvMeshFrag []byte

//go:embed shaders/line.vert.spv
var spvLineVert []byte

//go:embed shaders/line.frag.spv
var spvLineFrag []byte

//go:embed shaders/pick.vert.spv
var spvPickVert []byte

//go:embed shaders/pick.frag.spv
var spvPickFrag []byte

//go:embed shaders/pathtrace.comp.spv
var spvPTComp []byte

type ptBVHCacheKey struct {
	sceneVersion   uint64
	hasLivery      bool
	failingHash    uint64
	focusCompID    uint32
	focusSymCompID uint32
	focusGhostRT   bool
}

func focusCacheFields(s *scene.Scene) (compID, symCompID uint32, dimQuant uint16) {
	if !isFocusActive(s) {
		return 0, 0, 1000
	}
	q := int(math.Round(float64(s.FocusDimAlpha) * 1000.0))
	if q < 0 {
		q = 0
	} else if q > 1000 {
		q = 1000
	}
	return s.FocusCompID, s.FocusSymCompID, uint16(q)
}

func hashFailingComps(failing map[uint32]bool) uint64 {
	var h, count uint64
	for id, active := range failing {
		if !active {
			continue
		}
		count++
		x := uint64(id) + 0x9e3779b97f4a7c15
		x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
		x = (x ^ (x >> 27)) * 0x94d049bb133111eb
		h ^= x ^ (x >> 31)
	}
	return h ^ (count * 0x9e3779b97f4a7c15)
}

type ptAccumKey struct {
	width        int
	height       int
	cam          camera.State
	darkTheme    bool
	sliceEnabled bool
	slicePlane   [4]float32
}

// Renderer manages a hardware Vulkan offscreen 4x MSAA rendering pipeline and
// real-time Vulkan Compute progressive BVH path tracer.
// All methods are safe for concurrent use (serialized under mu).
type Renderer struct {
	mu         sync.Mutex
	eng        *C.VkEngine
	deviceName string
	driverInfo string
	samples    int

	meshCacheValid    bool
	meshKey           meshCacheKey
	viewportShading   ViewportShadingMode
	gridCenter        [3]float32
	wireColor         [4]float32
	selLineStart      int
	cachedTranslucent []gpuVertex
	cachedOverlay     []lineVertex
	cachedGridDark    []lineVertex
	cachedGridLight   []lineVertex
	gridCenterDark    [3]float32
	gridCenterLight   [3]float32
	groundShadowStart int
	groundShadowBBox  math3d.BBox3
	hasGroundShadow   bool
	hardEdgeStart     int
	hardEdgeEnd       int
	geomScratch       geomBuildScratch

	edgeCacheValid     bool
	edgeCacheVersion   uint64
	edgeCacheFocusComp uint32
	edgeCacheFocusSym  uint32
	edgeCacheFocusOn   bool
	edgeCache          []CADEdge

	ptBVHValid    bool
	ptBVHKey      ptBVHCacheKey
	ptSceneBBox   math3d.BBox3
	ptNodeCount   uint32
	ptTriCount    uint32
	ptAccumValid  bool
	ptAccumKey    ptAccumKey
	ptSampleCount int

	lastFrameValid bool
	resolveGen     uint64
	lastParams     C.VkFrameParams
	mappedPtr      *C.uint8_t
	mappedBytes    C.size_t
	usedDirect     C.int
	hostImportPin  []byte
}

var (
	availOnce sync.Once
	availOK   bool
)

// Available reports whether a hardware Vulkan 1.2+ device can be initialized on this host.
func Available() bool {
	availOnce.Do(func() {
		r, err := New()
		if err == nil && r != nil {
			availOK = true
			_ = r.Close()
		}
	})
	return availOK
}

// New initializes a pure Hardware Vulkan renderer, preferring discrete GPUs
// (e.g. AMD Radeon RX 9060 XT / RADV) over integrated or software devices.
func New() (*Renderer, error) {
	if unsafe.Sizeof(gpuVertex{}) != unsafe.Sizeof(C.VkMeshVertex{}) {
		return nil, fmt.Errorf("gpuvk: vertex struct size mismatch (%d vs %d)",
			unsafe.Sizeof(gpuVertex{}), unsafe.Sizeof(C.VkMeshVertex{}))
	}
	if unsafe.Sizeof(lineVertex{}) != unsafe.Sizeof(C.VkLineVertex{}) {
		return nil, fmt.Errorf("gpuvk: line vertex struct size mismatch (%d vs %d)",
			unsafe.Sizeof(lineVertex{}), unsafe.Sizeof(C.VkLineVertex{}))
	}
	if unsafe.Sizeof(BVHNode{}) != unsafe.Sizeof(C.VkBVHNode{}) {
		return nil, fmt.Errorf("gpuvk: BVHNode struct size mismatch (%d vs %d)",
			unsafe.Sizeof(BVHNode{}), unsafe.Sizeof(C.VkBVHNode{}))
	}
	if unsafe.Sizeof(PTTri{}) != unsafe.Sizeof(C.VkPTTri{}) {
		return nil, fmt.Errorf("gpuvk: PTTri struct size mismatch (%d vs %d)",
			unsafe.Sizeof(PTTri{}), unsafe.Sizeof(C.VkPTTri{}))
	}
	if unsafe.Sizeof(gpuDecalUBO{}) != unsafe.Sizeof(C.VkDecalUBO{}) {
		return nil, fmt.Errorf("gpuvk: decal UBO struct size mismatch (%d vs %d)",
			unsafe.Sizeof(gpuDecalUBO{}), unsafe.Sizeof(C.VkDecalUBO{}))
	}

	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinBytes := func(b []byte) (*C.uint32_t, C.size_t) {
		pinner.Pin(&b[0])
		return (*C.uint32_t)(unsafe.Pointer(&b[0])), C.size_t(len(b))
	}

	var blobs C.VkShaderBlobs
	blobs.bgVert, blobs.bgVertSize = pinBytes(spvBgVert)
	blobs.bgFrag, blobs.bgFragSize = pinBytes(spvBgFrag)
	blobs.meshVert, blobs.meshVertSize = pinBytes(spvMeshVert)
	blobs.meshFrag, blobs.meshFragSize = pinBytes(spvMeshFrag)
	blobs.lineVert, blobs.lineVertSize = pinBytes(spvLineVert)
	blobs.lineFrag, blobs.lineFragSize = pinBytes(spvLineFrag)
	blobs.pickVert, blobs.pickVertSize = pinBytes(spvPickVert)
	blobs.pickFrag, blobs.pickFragSize = pinBytes(spvPickFrag)
	blobs.ptComp, blobs.ptCompSize = pinBytes(spvPTComp)

	var errBuf [256]C.char
	eng := C.vk_engine_create(&blobs, &errBuf[0], C.size_t(len(errBuf)))
	if eng == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, C.GoString(&errBuf[0]))
	}

	return &Renderer{
		eng:        eng,
		deviceName: C.GoString(C.vk_engine_device_name(eng)),
		driverInfo: C.GoString(C.vk_engine_driver_info(eng)),
		samples:    int(C.vk_engine_sample_count(eng)),
	}, nil
}

// DeviceName returns the active Vulkan physical device name (e.g. "AMD Radeon RX 9060 XT (RADV GFX1200)").
func (r *Renderer) DeviceName() string {
	if r == nil {
		return ""
	}
	return r.deviceName
}

// DriverInfo returns the Vulkan API version, driver version, and MSAA sample count.
func (r *Renderer) DriverInfo() string {
	if r == nil {
		return ""
	}
	return r.driverInfo
}

// StatusLabel returns a concise status-bar label for the IDE chrome.
func (r *Renderer) StatusLabel() string {
	if r == nil || r.deviceName == "" {
		return ""
	}
	return fmt.Sprintf("Vulkan: %s (%dx MSAA)", r.deviceName, r.samples)
}

// PathTraceSampleCount returns the number of progressive path-traced samples
// accumulated for the current static camera & scene view.
func (r *Renderer) PathTraceSampleCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ptSampleCount
}

// ResetPathTraceAccum resets the progressive GPU path-tracer sample counter so
// the next ShadingPathTrace Render starts a fresh accumulation pass.
func (r *Renderer) ResetPathTraceAccum() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ptSampleCount = 0
	r.ptAccumValid = false
}

// SetViewportShadingMode selects EDGES (ShadingCADWithEdges), SHADED (ShadingCAD),
// WIRE (ShadingWireframe), or STUDIO (ShadingStudioPBR) for hardware Vulkan renders.
func (r *Renderer) SetViewportShadingMode(mode ViewportShadingMode) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.viewportShading = mode
}

// ViewportShadingMode returns the active CAD viewport shading mode.
func (r *Renderer) ViewportShadingMode() ViewportShadingMode {
	if r == nil {
		return ShadingCADWithEdges
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.viewportShading
}

// Render renders s into dst (reusing dst if its dimensions match opts.Width x opts.Height)
// using hardware Vulkan 4x MSAA, then overlays 2D HUD elements (markers, triad, colorbar).
// Passing a monotonic sceneVersion avoids re-uploading vertex buffers on camera-only frames.
func (r *Renderer) Render(dst *image.RGBA, s *scene.Scene, opts swrast.Options, sceneVersion uint64) (*image.RGBA, error) {
	if r == nil {
		return nil, ErrUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil {
		return nil, ErrUnavailable
	}

	w, h := opts.Width, opts.Height
	if w < 1 && dst != nil {
		w = dst.Bounds().Dx()
	}
	if h < 1 && dst != nil {
		h = dst.Bounds().Dy()
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	out := ensureRGBA(dst, w, h)

	if opts.Shading == swrast.ShadingPathTrace {
		return r.renderPathTraceLocked(out, s, opts, sceneVersion, w, h)
	}

	params, err := r.prepareFrameLocked(s, opts, sceneVersion, w, h)
	if err != nil {
		return nil, err
	}

	var hostPtr *C.uint8_t
	var hostCap C.size_t
	prevPin := r.hostImportPin
	if len(out.Pix) > 0 {
		hostPtr = (*C.uint8_t)(unsafe.Pointer(&out.Pix[0]))
		hostCap = C.size_t(len(out.Pix))
		r.hostImportPin = out.Pix
	}
	rc := C.vk_engine_render_direct(r.eng, params, hostPtr, hostCap, &r.mappedPtr, &r.mappedBytes, &r.usedDirect)
	if rc != 0 {
		r.hostImportPin = nil
		return nil, fmt.Errorf("gpuvk: vk_engine_render failed (%d)", int(rc))
	}
	if r.usedDirect == 0 {
		r.hostImportPin = prevPin
		nBytes := int(r.mappedBytes)
		if r.mappedPtr != nil && nBytes > 0 && nBytes <= len(out.Pix) {
			src := unsafe.Slice((*byte)(unsafe.Pointer(r.mappedPtr)), nBytes)
			parallelCopyBytes(out.Pix[:nBytes], src)
		}
	}

	r.lastFrameValid = true
	r.resolveGen++

	// Overlay crisp 2D HUD elements (CG/NP markers, control points, bottom-left triad, Cp/RCS colorbar)
	drawHUD(out, s, opts)
	return out, nil
}

func (r *Renderer) prepareFrameLocked(s *scene.Scene, opts swrast.Options, sceneVersion uint64, w, h int) (*C.VkFrameParams, error) {
	// Upload scene VBOs only when sceneVersion or shading/selection/theme/livery changes.
	var selComp uint32
	var selHash uint64
	var hasLiv, hasAero bool
	if s != nil {
		selComp = s.SelectedComp
		selHash = s.SelectedCompsFingerprint()
		hasLiv = s.Livery != nil
		hasAero = s.Aero != nil && len(s.Aero.Values) > 0
	}
	fComp, fSym, fDimQ := focusCacheFields(s)
	effMode := effectiveViewportShadingMode(opts.Shading, r.viewportShading)
	key := meshCacheKey{
		sceneVersion:    sceneVersion,
		shading:         opts.Shading,
		viewportShading: effMode,
		selectedComp:    selComp,
		selectedHash:    selHash,
		focusCompID:     fComp,
		focusSymCompID:  fSym,
		focusDimQuant:   fDimQ,
		darkTheme:       opts.DarkTheme,
		hasLivery:       hasLiv,
		hasAero:         hasAero,
		colormapName:    opts.ColormapName,
	}
	if !r.meshCacheValid || r.meshKey != key || sceneVersion == 0 {
		if r.meshCacheValid && sceneVersion != 0 && meshKeyMatchesExceptTheme(r.meshKey, key) {
			// Fast theme-only update: re-tint ground shadow, grid, and CAD hard edges without
			// rebuilding or re-uploading opaque mesh VBOs or livery decal atlases.
			r.wireColor = wireColorForTheme(effMode, opts.DarkTheme)
			gridBBox := defaultEmptyGridBBox()
			if r.hasGroundShadow {
				gridBBox = r.groundShadowBBox
				r.cachedTranslucent = appendGroundShadowQuad(r.cachedTranslucent[:r.groundShadowStart], r.groundShadowBBox, opts.DarkTheme)
			}
			var gridLines []lineVertex
			if opts.DarkTheme {
				if r.cachedGridDark == nil {
					r.cachedGridDark, r.gridCenterDark = buildGroundGridLines(gridBBox, true)
				}
				gridLines, r.gridCenter = r.cachedGridDark, r.gridCenterDark
			} else {
				if r.cachedGridLight == nil {
					r.cachedGridLight, r.gridCenterLight = buildGroundGridLines(gridBBox, false)
				}
				gridLines, r.gridCenter = r.cachedGridLight, r.gridCenterLight
			}
			if r.hardEdgeEnd > r.hardEdgeStart && r.hardEdgeEnd <= len(r.cachedOverlay) {
				edgeCol := cadHardEdgeColor(effMode, opts.DarkTheme)
				for i := r.hardEdgeStart; i < r.hardEdgeEnd; i++ {
					r.cachedOverlay[i].r = edgeCol[0]
					r.cachedOverlay[i].g = edgeCol[1]
					r.cachedOverlay[i].b = edgeCol[2]
					r.cachedOverlay[i].a = edgeCol[3]
				}
			}
			if err := r.uploadThemeBuffersLocked(r.cachedTranslucent, gridLines, r.cachedOverlay); err != nil {
				return nil, err
			}
			r.meshKey = key
		} else {
			focusOn := isFocusActive(s)
			var cachedEdges []CADEdge
			if sceneVersion != 0 && r.edgeCacheValid &&
				r.edgeCacheVersion == sceneVersion &&
				r.edgeCacheFocusOn == focusOn &&
				r.edgeCacheFocusComp == fComp &&
				r.edgeCacheFocusSym == fSym {
				cachedEdges = r.edgeCache
			}
			geom, extractedEdges := buildSceneGeometryWithEdgesReuse(s, opts, effMode, cachedEdges, &r.geomScratch)
			if err := r.uploadSceneLocked(&geom); err != nil {
				return nil, err
			}
			if sceneVersion != 0 && extractedEdges != nil {
				r.edgeCache = extractedEdges
				r.edgeCacheVersion = sceneVersion
				r.edgeCacheFocusOn = focusOn
				r.edgeCacheFocusComp = fComp
				r.edgeCacheFocusSym = fSym
				r.edgeCacheValid = true
			} else if sceneVersion == 0 || r.edgeCacheVersion != sceneVersion {
				r.edgeCache = nil
				r.edgeCacheValid = false
			}
			r.gridCenter = geom.gridCenter
			if opts.DarkTheme {
				r.cachedGridDark = geom.gridLines
				r.gridCenterDark = geom.gridCenter
				r.cachedGridLight = nil
			} else {
				r.cachedGridLight = geom.gridLines
				r.gridCenterLight = geom.gridCenter
				r.cachedGridDark = nil
			}
			r.wireColor = geom.wireColor
			r.selLineStart = geom.selLineStart
			r.cachedTranslucent = geom.translucentVerts
			r.cachedOverlay = geom.overlayLines
			r.groundShadowStart = geom.groundShadowStart
			r.groundShadowBBox = geom.groundShadowBBox
			r.hasGroundShadow = geom.hasGroundShadow
			r.hardEdgeStart = geom.hardEdgeStart
			r.hardEdgeEnd = geom.hardEdgeEnd
			r.meshKey = key
			r.meshCacheValid = true
		}
	}

	// 3D pick-gizmo removed: the 2D HUD gizmo handles axis hit-testing directly.

	// Build frame push-constant parameters directly into r.lastParams (0 B/op).
	aspect := float64(w) / float64(h)
	vp := opts.Camera.ViewProj(aspect)
	eye := opts.Camera.Eye()

	r.lastParams = C.VkFrameParams{}
	params := &r.lastParams
	params.width = C.int(w)
	params.height = C.int(h)
	for i := 0; i < 16; i++ {
		params.mvp[i] = C.float(vp[i])
	}
	params.eyePos[0] = C.float(eye.X)
	params.eyePos[1] = C.float(eye.Y)
	params.eyePos[2] = C.float(eye.Z)
	params.eyePos[3] = C.float(r.gridCenter[2])

	if opts.SlicePlane != nil {
		params.sliceEnabled = 1
		params.slicePlane[0] = C.float(opts.SlicePlane[0])
		params.slicePlane[1] = C.float(opts.SlicePlane[1])
		params.slicePlane[2] = C.float(opts.SlicePlane[2])
		params.slicePlane[3] = C.float(opts.SlicePlane[3])
	}

	for i := 0; i < 4; i++ {
		params.wireColor[i] = C.float(r.wireColor[i])
	}

	// Pitch-responsive aesthetic horizon position in normalized screen Y [0..1]
	horizonY := float32(0.42 - 0.32*math.Sin(opts.Camera.PitchRad))
	if math.IsNaN(float64(horizonY)) || horizonY < 0.16 {
		horizonY = 0.16
	} else if horizonY > 0.78 {
		horizonY = 0.78
	}
	if opts.DarkTheme {
		params.darkTheme = 1
		// True 8-bit sRGB neutral deep obsidian-graphite studio backdrop:
		// #0E1014 -> #0A0C0F with full-amplitude 1.0/255 TPDF IGN dithering in bg.frag.
		// Matches mesh.frag sRGB output and DMABUF SRGB:true import with zero green/purple
		// quantization bands and identical color across DMABUF and CPU fallback.
		params.bgTop = [4]C.float{14.0 / 255.0, 16.0 / 255.0, 20.0 / 255.0, C.float(horizonY)}
		params.bgMid = [4]C.float{12.0 / 255.0, 14.0 / 255.0, 18.0 / 255.0, 1.0}
		params.bgBot = [4]C.float{10.0 / 255.0, 12.0 / 255.0, 15.0 / 255.0, C.float(aspect)}
	} else {
		params.darkTheme = 0
		// Crisp warm drafting vellum viewport (#E8E6DF)
		params.bgTop = [4]C.float{232.0 / 255.0, 230.0 / 255.0, 223.0 / 255.0, C.float(horizonY)}
		params.bgMid = [4]C.float{232.0 / 255.0, 230.0 / 255.0, 223.0 / 255.0, 0.0}
		params.bgBot = [4]C.float{232.0 / 255.0, 230.0 / 255.0, 223.0 / 255.0, C.float(aspect)}
	}
	params.gridCenter[0] = C.float(r.gridCenter[0])
	params.gridCenter[1] = C.float(r.gridCenter[1])
	params.gridCenter[2] = C.float(r.gridCenter[2])
	params.gridCenter[3] = 1.0

	if opts.Shading == swrast.ShadingColormap && hasAero {
		params.colormapID = C.int(colormapID(opts.ColormapName))
	}
	switch effMode {
	case ShadingWireframe:
		params.meshModeOverride = 1
	case ShadingCADWithEdges:
		params.meshModeOverride = 2
	case ShadingCAD:
		params.meshModeOverride = 3
	case ShadingStudioPBR:
		params.meshModeOverride = 0
	}
	if opts.Shading == swrast.ShadingXRay || isFocusActive(s) {
		params.skipTranslucentPick = 1
	}
	params.selLineStart = C.uint32_t(r.selLineStart)
	return params, nil
}

// PickAt performs a lazy hardware R32_UINT pick pass for the most recently
// rendered frame and returns (componentID, panelID) at pixel (x, y).
func (r *Renderer) PickAt(x, y int) (uint32, uint32) {
	if r == nil {
		return 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return 0, 0
	}
	var id C.uint32_t
	if C.vk_engine_pick(r.eng, &r.lastParams, C.int(x), C.int(y), &id) != 0 {
		return 0, 0
	}
	return pick.DecodePickID(uint32(id))
}

// PickRect performs a single hardware R32_UINT pick pass for the most recently
// rendered frame and reads back all encoded pick IDs within [x0..x1, y0..y1].
func (r *Renderer) PickRect(x0, y0, x1, y1 int) ([]uint32, int, int) {
	if r == nil {
		return nil, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil || !r.lastFrameValid {
		return nil, 0, 0
	}
	w := int(r.lastParams.width)
	h := int(r.lastParams.height)
	if w < 1 || h < 1 {
		return nil, 0, 0
	}
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= w {
		x1 = w - 1
	}
	if y1 >= h {
		y1 = h - 1
	}
	rw := x1 - x0 + 1
	rh := y1 - y0 + 1
	if rw <= 0 || rh <= 0 {
		return nil, 0, 0
	}
	buf := make([]uint32, rw*rh)
	var pinner runtime.Pinner
	pinner.Pin(&buf[0])
	rc := C.vk_engine_pick_rect(r.eng, &r.lastParams, C.int(x0), C.int(y0), C.int(rw), C.int(rh), (*C.uint32_t)(unsafe.Pointer(&buf[0])))
	pinner.Unpin()
	if rc != 0 {
		return nil, 0, 0
	}
	return buf, rw, rh
}

// Close releases all Vulkan device resources cleanly.
func (r *Renderer) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng != nil {
		C.vk_engine_destroy(r.eng)
		r.eng = nil
	}
	r.lastFrameValid = false
	r.hostImportPin = nil
	return nil
}

func (r *Renderer) uploadSceneLocked(g *builtSceneGeometry) error {
	var pinner runtime.Pinner
	defer pinner.Unpin()

	pinMesh := func(s []gpuVertex) (*C.VkMeshVertex, C.size_t) {
		if len(s) == 0 {
			return nil, 0
		}
		pinner.Pin(&s[0])
		return (*C.VkMeshVertex)(unsafe.Pointer(&s[0])), C.size_t(len(s))
	}
	pinLine := func(s []lineVertex) (*C.VkLineVertex, C.size_t) {
		if len(s) == 0 {
			return nil, 0
		}
		pinner.Pin(&s[0])
		return (*C.VkLineVertex)(unsafe.Pointer(&s[0])), C.size_t(len(s))
	}

	opPtr, opN := pinMesh(g.opaqueVerts)
	wiPtr, wiN := pinMesh(g.wireVerts)
	trPtr, trN := pinMesh(g.translucentVerts)
	grPtr, grN := pinLine(g.gridLines)
	ovPtr, ovN := pinLine(g.overlayLines)

	if rc := C.vk_engine_upload_scene(r.eng, opPtr, opN, wiPtr, wiN, trPtr, trN, grPtr, grN, ovPtr, ovN); rc != 0 {
		return fmt.Errorf("gpuvk: vk_engine_upload_scene failed (%d)", int(rc))
	}

	ubo := g.decalUBO
	pinner.Pin(&ubo)
	var atlasPtr *C.uint8_t
	var atlasW, atlasH C.int
	if len(g.decalAtlasRGBA) > 0 && g.decalAtlasW > 0 && g.decalAtlasH > 0 {
		pinner.Pin(&g.decalAtlasRGBA[0])
		atlasPtr = (*C.uint8_t)(unsafe.Pointer(&g.decalAtlasRGBA[0]))
		atlasW = C.int(g.decalAtlasW)
		atlasH = C.int(g.decalAtlasH)
	}
	if rc := C.vk_engine_upload_decals(r.eng, (*C.VkDecalUBO)(unsafe.Pointer(&ubo)), atlasPtr, atlasW, atlasH); rc != 0 {
		return fmt.Errorf("gpuvk: vk_engine_upload_decals failed (%d)", int(rc))
	}
	return nil
}

func (r *Renderer) uploadThemeBuffersLocked(translucent []gpuVertex, grid, overlay []lineVertex) error {
	var pinner runtime.Pinner
	defer pinner.Unpin()

	var trPtr *C.VkMeshVertex
	var trN C.size_t
	if len(translucent) > 0 {
		pinner.Pin(&translucent[0])
		trPtr = (*C.VkMeshVertex)(unsafe.Pointer(&translucent[0]))
		trN = C.size_t(len(translucent))
	}
	pinLine := func(s []lineVertex) (*C.VkLineVertex, C.size_t) {
		if len(s) == 0 {
			return nil, 0
		}
		pinner.Pin(&s[0])
		return (*C.VkLineVertex)(unsafe.Pointer(&s[0])), C.size_t(len(s))
	}
	grPtr, grN := pinLine(grid)
	ovPtr, ovN := pinLine(overlay)
	if rc := C.vk_engine_upload_theme_buffers(r.eng, trPtr, trN, grPtr, grN, ovPtr, ovN); rc != 0 {
		return fmt.Errorf("gpuvk: vk_engine_upload_theme_buffers failed (%d)", int(rc))
	}
	return nil
}

func (r *Renderer) uploadPTDecalsLocked(ubo gpuDecalUBO, atlas []byte, atlasW, atlasH int) error {
	var pinner runtime.Pinner
	defer pinner.Unpin()

	var atlasPtr *C.uint8_t
	var cw, ch C.int
	if len(atlas) > 0 && atlasW > 0 && atlasH > 0 {
		pinner.Pin(&atlas[0])
		atlasPtr = (*C.uint8_t)(unsafe.Pointer(&atlas[0]))
		cw = C.int(atlasW)
		ch = C.int(atlasH)
	}
	if rc := C.vk_engine_upload_decals(r.eng, (*C.VkDecalUBO)(unsafe.Pointer(&ubo)), atlasPtr, cw, ch); rc != 0 {
		return fmt.Errorf("gpuvk: vk_engine_upload_decals (PT) failed (%d)", int(rc))
	}
	return nil
}

func (r *Renderer) uploadBVHLocked(nodes []BVHNode, tris []PTTri) error {
	var pinner runtime.Pinner
	defer pinner.Unpin()

	var nodePtr *C.VkBVHNode
	var nodeN C.size_t
	if len(nodes) > 0 {
		pinner.Pin(&nodes[0])
		nodePtr = (*C.VkBVHNode)(unsafe.Pointer(&nodes[0]))
		nodeN = C.size_t(len(nodes))
	}
	var triPtr *C.VkPTTri
	var triN C.size_t
	if len(tris) > 0 {
		pinner.Pin(&tris[0])
		triPtr = (*C.VkPTTri)(unsafe.Pointer(&tris[0]))
		triN = C.size_t(len(tris))
	}
	if rc := C.vk_engine_upload_bvh(r.eng, nodePtr, nodeN, triPtr, triN); rc != 0 {
		return fmt.Errorf("gpuvk: vk_engine_upload_bvh failed (%d)", int(rc))
	}
	return nil
}

func (r *Renderer) renderPathTraceLocked(
	out *image.RGBA,
	s *scene.Scene,
	opts swrast.Options,
	sceneVersion uint64,
	w, h int,
) (*image.RGBA, error) {
	hasLiv := s != nil && !isBlankLivery(s.Livery)
	var failHash uint64
	if s != nil {
		failHash = hashFailingComps(s.ResolvedFailingComps())
	}
	fComp, fSym, _ := focusCacheFields(s)
	focusGhostRT := isFocusActive(s) && s.FocusDimAlpha < 0.25
	bvhKey := ptBVHCacheKey{
		sceneVersion:   sceneVersion,
		hasLivery:      hasLiv,
		failingHash:    failHash,
		focusCompID:    fComp,
		focusSymCompID: fSym,
		focusGhostRT:   focusGhostRT,
	}
	if !r.ptBVHValid || r.ptBVHKey != bvhKey || sceneVersion == 0 {
		bvh := BuildSceneBVH(s, opts)
		if err := r.uploadBVHLocked(bvh.Nodes, bvh.Tris); err != nil {
			return nil, err
		}
		if err := r.uploadPTDecalsLocked(bvh.DecalUBO, bvh.DecalAtlasRGBA, bvh.DecalAtlasW, bvh.DecalAtlasH); err != nil {
			return nil, err
		}
		r.ptSceneBBox = bvh.BBox
		r.ptNodeCount = uint32(len(bvh.Nodes))
		r.ptTriCount = uint32(len(bvh.Tris))
		r.ptBVHKey = bvhKey
		r.ptBVHValid = true
		r.ptSampleCount = 0
		r.ptAccumValid = false
	}

	var sp [4]float32
	if opts.SlicePlane != nil {
		sp = *opts.SlicePlane
	}
	accumKey := ptAccumKey{
		width:        w,
		height:       h,
		cam:          opts.Camera,
		darkTheme:    opts.DarkTheme,
		sliceEnabled: opts.SlicePlane != nil,
		slicePlane:   sp,
	}
	if !r.ptAccumValid || r.ptAccumKey != accumKey {
		r.ptSampleCount = 0
		r.ptAccumKey = accumKey
		r.ptAccumValid = true
	}

	aspect := float64(w) / float64(h)
	eye := opts.Camera.Eye()
	right, up, fwd := opts.Camera.Basis()

	fovDeg := opts.Camera.FOVDeg
	if fovDeg <= 1.0 {
		fovDeg = 38.0
	}
	camParamW := float32(math.Tan(fovDeg * math.Pi / 360.0))
	isOrtho := float32(0.0)
	if opts.Camera.Proj == camera.Orthographic {
		isOrtho = 1.0
		orthoH := opts.Camera.OrthoHalfH
		if orthoH <= 0 {
			orthoH = 8.0
		}
		camParamW = float32(orthoH)
	}

	bbox := r.ptSceneBBox
	if bbox.IsEmpty() {
		bbox = defaultEmptyGridBBox()
	}
	cx := float32(0.5 * (bbox.Min.X + bbox.Max.X))
	cy := float32(0.5 * (bbox.Min.Y + bbox.Max.Y))
	cz := float32(0.5 * (bbox.Min.Z + bbox.Max.Z))
	dx := bbox.Max.X - bbox.Min.X
	dy := bbox.Max.Y - bbox.Min.Y
	dz := bbox.Max.Z - bbox.Min.Z
	span := float32(math.Sqrt(dx*dx + dy*dy + dz*dz))
	if span < 1.0 {
		span = 10.0
	}
	floorZ := float32(bbox.Min.Z - 0.02)

	sampleIdx := r.ptSampleCount
	sampleCnt := sampleIdx + 1

	var ptParams C.VkPTParams
	ptParams.eye = [4]C.float{C.float(eye.X), C.float(eye.Y), C.float(eye.Z), C.float(camParamW)}
	ptParams.right = [4]C.float{C.float(right.X), C.float(right.Y), C.float(right.Z), C.float(aspect)}
	ptParams.up = [4]C.float{C.float(up.X), C.float(up.Y), C.float(up.Z), C.float(isOrtho)}
	ptParams.fwd = [4]C.float{C.float(fwd.X), C.float(fwd.Y), C.float(fwd.Z), C.float(floorZ)}
	ptParams.sceneCenter = [4]C.float{C.float(cx), C.float(cy), C.float(cz), C.float(span)}
	ptParams.slicePlane = [4]C.float{C.float(sp[0]), C.float(sp[1]), C.float(sp[2]), C.float(sp[3])}
	ptParams.width = C.int32_t(w)
	ptParams.height = C.int32_t(h)
	ptParams.sampleIndex = C.int32_t(sampleIdx)
	ptParams.sampleCount = C.int32_t(sampleCnt)
	ptParams.nodeCount = C.uint32_t(r.ptNodeCount)
	ptParams.triCount = C.uint32_t(r.ptTriCount)
	if opts.DarkTheme {
		ptParams.darkTheme = 1
	}
	if opts.SlicePlane != nil {
		ptParams.sliceEnabled = 1
	}

	var pinner runtime.Pinner
	pinner.Pin(&out.Pix[0])
	rc := C.vk_engine_pathtrace(r.eng, &ptParams, (*C.uint8_t)(unsafe.Pointer(&out.Pix[0])))
	pinner.Unpin()
	if rc != 0 {
		return nil, fmt.Errorf("gpuvk: vk_engine_pathtrace failed (%d)", int(rc))
	}

	r.ptSampleCount = sampleCnt

	// Keep hardware R32_UINT pick buffers and camera matrices synced on the first
	// sample of each view/scene change so clicking parts & gizmos works in Live RT.
	if sampleIdx == 0 || !r.lastFrameValid {
		r.syncPickStateForPathTraceLocked(s, opts, sceneVersion, w, h)
	}

	drawHUD(out, s, opts)
	return out, nil
}

func (r *Renderer) syncPickStateForPathTraceLocked(
	s *scene.Scene,
	opts swrast.Options,
	sceneVersion uint64,
	w, h int,
) {
	var selComp uint32
	var selHash uint64
	var hasLiv, hasAero bool
	if s != nil {
		selComp = s.SelectedComp
		selHash = s.SelectedCompsFingerprint()
		hasLiv = s.Livery != nil
		hasAero = s.Aero != nil && len(s.Aero.Values) > 0
	}
	pickOpts := opts
	pickOpts.Shading = swrast.ShadingMatte
	fComp, fSym, fDimQ := focusCacheFields(s)
	key := meshCacheKey{
		sceneVersion:   sceneVersion,
		shading:        swrast.ShadingMatte,
		selectedComp:   selComp,
		selectedHash:   selHash,
		focusCompID:    fComp,
		focusSymCompID: fSym,
		focusDimQuant:  fDimQ,
		darkTheme:      opts.DarkTheme,
		hasLivery:      hasLiv,
		hasAero:        hasAero,
		colormapName:   opts.ColormapName,
	}
	if !r.meshCacheValid || r.meshKey != key || sceneVersion == 0 {
		geom, _ := buildSceneGeometryWithEdgesReuse(s, pickOpts, ShadingPBR, nil, &r.geomScratch)
		if err := r.uploadSceneLocked(&geom); err == nil {
			r.gridCenter = geom.gridCenter
			if opts.DarkTheme {
				r.cachedGridDark = geom.gridLines
				r.gridCenterDark = geom.gridCenter
				r.cachedGridLight = nil
			} else {
				r.cachedGridLight = geom.gridLines
				r.gridCenterLight = geom.gridCenter
				r.cachedGridDark = nil
			}
			r.wireColor = geom.wireColor
			r.meshKey = key
			r.meshCacheValid = true
		}
	}
	aspect := float64(w) / float64(h)
	vp := opts.Camera.ViewProj(aspect)
	eye := opts.Camera.Eye()
	var params C.VkFrameParams
	params.width = C.int(w)
	params.height = C.int(h)
	for i := 0; i < 16; i++ {
		params.mvp[i] = C.float(vp[i])
	}
	params.eyePos[0] = C.float(eye.X)
	params.eyePos[1] = C.float(eye.Y)
	params.eyePos[2] = C.float(eye.Z)
	params.eyePos[3] = C.float(r.gridCenter[2])
	if opts.SlicePlane != nil {
		params.sliceEnabled = 1
		params.slicePlane[0] = C.float(opts.SlicePlane[0])
		params.slicePlane[1] = C.float(opts.SlicePlane[1])
		params.slicePlane[2] = C.float(opts.SlicePlane[2])
		params.slicePlane[3] = C.float(opts.SlicePlane[3])
	}
	if opts.Shading == swrast.ShadingXRay || isFocusActive(s) {
		params.skipTranslucentPick = 1
	}
	params.selLineStart = C.uint32_t(r.selLineStart)
	r.lastParams = params
	r.lastFrameValid = true
}

// MemoryStats returns exact active Vulkan memory allocation totals.
func (r *Renderer) MemoryStats() MemoryStats {
	if r == nil {
		return MemoryStats{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eng == nil {
		return MemoryStats{}
	}
	var st C.VkMemoryStats
	C.vk_engine_memory_stats(r.eng, &st)
	return MemoryStats{
		TotalAllocatedBytes: uint64(st.totalAllocatedBytes),
		DeviceLocalBytes:    uint64(st.deviceLocalBytes),
		HostVisibleBytes:    uint64(st.hostVisibleBytes),
		RenderTargetBytes:   uint64(st.renderTargetBytes),
		VBOBytes:            uint64(st.vboBytes),
		DecalBytes:          uint64(st.decalBytes),
		ReadbackBytes:       uint64(st.readbackBytes),
		PathTraceBytes:      uint64(st.pathTraceBytes),
		ActiveAllocations:   uint32(st.activeAllocations),
	}
}
