// Package swrast implements Aperture's deterministic, zero-CGO, tile-binned
// parallel pure-Go 3D CAD/CAE software rasterizer.
//
// Each 32x32 pixel tile is rasterized in deterministic triangle index order by
// a worker goroutine owning disjoint pixels, guaranteeing bit-exact identical
// output across Linux, macOS, and Windows CPUs for CI golden-image visual
// regression and headless MCP render_viewport snapshots.
package swrast

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// ShadingMode selects the engineering surface shading pipeline.
type ShadingMode uint8

const (
	ShadingMatte ShadingMode = iota
	ShadingWireframeHLR
	ShadingColormap
	ShadingXRay
	ShadingPathTrace
)

// Options controls a single deterministic software render pass.
type Options struct {
	Width, Height int
	Camera        camera.State
	Shading       ShadingMode
	ColormapName  string
	ShowColorbar  bool
	ShowMarkers   bool
	ShowTriad     bool
	SlicePlane    *[4]float32 // Optional (nx, ny, nz, d): clips dot(n,p)+d < 0
	DarkTheme     bool
	HalfRes       bool // Fast 1/2x1/2 interactive drag/animation mode with 2x2 upscale
	SSAA2x        bool // True 2x2 supersampled anti-aliasing (render at 2W x 2H, box-filter to W x H)
	FXAA          bool // Fast parallel luma-edge FXAA pass for smooth 1:1 interactive frames
}

// Framebuffer holds the rendered RGBA image, IEEE-754 depth buffer, and R32_UINT picking buffer.
type Framebuffer struct {
	Image          *image.RGBA
	Depth          []float32
	PickIDs        []uint32
	Width          int
	Height         int
	DecalHitPixels int

	// Reusable scratch buffers to avoid per-frame allocations in hot interactive loops.
	halfBuf  *Framebuffer
	ssaaBuf  *Framebuffer
	fxaaBuf  []byte
	halfPick bool // When true, PickAt reads from halfBuf (zero-cost PickIDs upscale during HalfRes)
	tileBins [][]int
	triBuf   []projTri
	gizmoBuf []projTri
	depthOne []float32
}

// NewFramebuffer allocates a Framebuffer of exact physical dimensions (w, h).
func NewFramebuffer(w, h int) *Framebuffer {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return &Framebuffer{
		Image:   image.NewRGBA(image.Rect(0, 0, w, h)),
		Depth:   make([]float32, w*h),
		PickIDs: make([]uint32, w*h),
		Width:   w,
		Height:  h,
	}
}

// PickAt returns (componentID, panelID) at physical pixel (x, y).
func (fb *Framebuffer) PickAt(x, y int) (uint32, uint32) {
	if fb == nil || x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
		return 0, 0
	}
	if fb.halfPick && fb.halfBuf != nil {
		hx := x / 2
		hy := y / 2
		if hx >= fb.halfBuf.Width {
			hx = fb.halfBuf.Width - 1
		}
		if hy >= fb.halfBuf.Height {
			hy = fb.halfBuf.Height - 1
		}
		return pick.DecodePickID(fb.halfBuf.PickIDs[hy*fb.halfBuf.Width+hx])
	}
	return pick.DecodePickID(fb.PickIDs[y*fb.Width+x])
}

type projTri struct {
	sx0, sy0, sz0       float32
	sx1, sy1, sz1       float32
	sx2, sy2, sz2       float32
	c0, c1, c2          color.RGBA
	pickID              uint32
	minX, minY          int
	maxX, maxY          int
	wireframe           bool
	alpha               float32
	wireColor           color.RGBA
	p0x, p0y, p0z       float32
	p1x, p1y, p1z       float32
	p2x, p2y, p2z       float32
	n0x, n0y, n0z       float32
	n1x, n1y, n1z       float32
	n2x, n2y, n2z       float32
	invW0, invW1, invW2 float32
	s0, s1, s2          float32
	baseR, baseG, baseB float32
	specBoost           float32
	rimR, rimG, rimB    float32
	rimStrength         float32
	compName            string
	useLivery           bool
	selected            bool
	failing             bool
	smoothScalar        bool
	smoothPhong         bool
	hasClip             bool
	clip0, clip1, clip2 float32
}

type shadeRenderCtx struct {
	liv  *livery.LiverySpec
	lut  *colormap.LUT
	bbox math3d.BBox3
	eyeX float32
	eyeY float32
	eyeZ float32
}

// Render rasterizes s into fb deterministically.
func Render(fb *Framebuffer, s *scene.Scene, opts Options) {
	if fb == nil || fb.Width < 1 || fb.Height < 1 {
		return
	}
	w, h := fb.Width, fb.Height
	if opts.HalfRes && w >= 2 && h >= 2 {
		hw := (w + 1) / 2
		hh := (h + 1) / 2
		if fb.halfBuf == nil || fb.halfBuf.Width != hw || fb.halfBuf.Height != hh {
			fb.halfBuf = NewFramebuffer(hw, hh)
		}
		halfOpts := opts
		halfOpts.HalfRes = false
		halfOpts.Width = hw
		halfOpts.Height = hh
		halfOpts.ShowMarkers = false
		halfOpts.ShowTriad = false
		halfOpts.ShowColorbar = false
		halfOpts.SSAA2x = false
		halfOpts.FXAA = false
		renderCore(fb.halfBuf, s, halfOpts, true, 1.0)
		upscale2x2(fb.halfBuf, fb)
		fb.halfPick = true
		fb.DecalHitPixels = fb.halfBuf.DecalHitPixels * 4

		if s != nil {
			aspect := float64(w) / float64(h)
			vp := opts.Camera.ViewProj(aspect)
			if opts.ShowMarkers {
				drawMarkers(fb, s.Markers, vp)
			}
			if opts.ShowTriad {
				drawTriad(fb, opts.Camera)
			}
			if opts.ShowColorbar && s.Aero != nil && opts.Shading == ShadingColormap {
				drawColorbar(fb, colormap.Lookup(opts.ColormapName), s.Aero.MinVal, s.Aero.MaxVal, opts.DarkTheme)
			}
		}
		return
	}

	if opts.SSAA2x && w >= 2 && h >= 2 {
		sw, sh := w*2, h*2
		if fb.ssaaBuf == nil || fb.ssaaBuf.Width != sw || fb.ssaaBuf.Height != sh {
			fb.ssaaBuf = NewFramebuffer(sw, sh)
		}
		ssaaOpts := opts
		ssaaOpts.SSAA2x = false
		ssaaOpts.FXAA = false
		ssaaOpts.HalfRes = false
		ssaaOpts.Width = sw
		ssaaOpts.Height = sh
		ssaaOpts.ShowMarkers = false
		ssaaOpts.ShowTriad = false
		ssaaOpts.ShowColorbar = false
		renderCore(fb.ssaaBuf, s, ssaaOpts, true, 2.0)
		downsample2x2(fb.ssaaBuf, fb)
		fb.halfPick = false
		fb.DecalHitPixels = (fb.ssaaBuf.DecalHitPixels + 2) / 4

		if s != nil {
			aspect := float64(w) / float64(h)
			vp := opts.Camera.ViewProj(aspect)
			if opts.ShowMarkers {
				drawMarkers(fb, s.Markers, vp)
			}
			if opts.ShowTriad {
				drawTriad(fb, opts.Camera)
			}
			if opts.ShowColorbar && s.Aero != nil && opts.Shading == ShadingColormap {
				drawColorbar(fb, colormap.Lookup(opts.ColormapName), s.Aero.MinVal, s.Aero.MaxVal, opts.DarkTheme)
			}
		}
		return
	}

	fb.halfPick = false
	renderCore(fb, s, opts, true, 1.0)
	if opts.FXAA {
		applyFXAA(fb)
	}
	if s == nil {
		return
	}
	aspect := float64(w) / float64(h)
	vp := opts.Camera.ViewProj(aspect)

	// 7. Overlay engineering reference markers (CG, NP, AC, DFM)
	if opts.ShowMarkers {
		drawMarkers(fb, s.Markers, vp)
	}

	// 8. Overlay CAD coordinate triad in bottom-left corner
	if opts.ShowTriad {
		drawTriad(fb, opts.Camera)
	}

	// 9. Overlay calibrated colorbar legend if colormap active
	if opts.ShowColorbar && s.Aero != nil && opts.Shading == ShadingColormap {
		drawColorbar(fb, colormap.Lookup(opts.ColormapName), s.Aero.MinVal, s.Aero.MaxVal, opts.DarkTheme)
	}
}

func isBlankLivery(liv *livery.LiverySpec) bool {
	if liv == nil {
		return true
	}
	id := strings.ToLower(strings.TrimSpace(liv.ID))
	if id == "blank" || id == "primer" || id == "bare" {
		return true
	}
	return id == "" && len(liv.Decals) == 0
}

func renderCore(fb *Framebuffer, s *scene.Scene, opts Options, renderGizmo bool, hitScale float32) {
	w, h := fb.Width, fb.Height
	clearBackgroundWithPitch(fb, opts.DarkTheme, opts.Camera.PitchRad)
	if s == nil {
		return
	}

	aspect := float64(w) / float64(h)
	vp := opts.Camera.ViewProj(aspect)
	lut := colormap.Lookup(opts.ColormapName)

	// 1. Project & shade primary mesh triangles
	tris := fb.triBuf[:0]
	eye := opts.Camera.Eye()
	sctx := shadeRenderCtx{
		lut:  lut,
		eyeX: float32(eye.X),
		eyeY: float32(eye.Y),
		eyeZ: float32(eye.Z),
	}
	if (opts.Shading == ShadingMatte || opts.Shading == ShadingPathTrace) && !isBlankLivery(s.Livery) {
		sctx.liv = s.Livery
	}
	if s.Primary != nil {
		sctx.bbox = s.Primary.BBox
	}

	failingComps := s.ResolvedFailingComps()
	if opts.Shading == ShadingXRay {
		// 1a. In X-Ray Cutaway mode, render ALL hardware parts OPAQUE FIRST (full depth-write
		// & Phong lighting) so engines, S-ducts, fuel tanks, radar, cockpit, gear & weapons bays
		// are crystal-clear inside the translucent outer aircraft skin.
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			tris = projectMovingPart(tris, hp, s.SelectedComp, vp, w, h, opts, true)
		}
		// 1b. Render translucent outer OML shell AFTER opaque hardware (depth-test ON, depth-write OFF).
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			tris = projectMesh(tris, s.Primary, s.Aero, s.SelectedComp, failingComps, s.Livery, s.CompNames, vp, w, h, opts, lut, false)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			tris = projectMovingPart(tris, mp, s.SelectedComp, vp, w, h, opts, false)
		}
	} else {
		// 1a. Standard opaque outer OML skin
		emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
		if !emptyPrimary {
			tris = projectMesh(tris, s.Primary, s.Aero, s.SelectedComp, failingComps, sctx.liv, s.CompNames, vp, w, h, opts, lut, false)
		}

		// 1b. External-only hardware parts (or all hardware when canvas is empty).
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			if !emptyPrimary && !hp.External && !isExternalHardwareRole(hp.Role) {
				continue
			}
			tris = projectMovingPart(tris, hp, s.SelectedComp, vp, w, h, opts, false)
		}

		// 1c. Project opaque articulated moving parts (landing gear, flaps, ailerons, TVC nozzles)
		var translucentParts []scene.MovingPartMesh
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			_, _, _, alpha, _, _, _, _, _ := movingPartStyle(mp.Role, mp.Color, mp.Deflected)
			if alpha < 0.999 {
				translucentParts = append(translucentParts, mp)
				continue
			}
			tris = projectMovingPart(tris, mp, s.SelectedComp, vp, w, h, opts, false)
		}

		// 1d. Project translucent articulated moving parts (e.g., golden-tinted canopy) after opaque geometry
		for _, mp := range translucentParts {
			tris = projectMovingPart(tris, mp, s.SelectedComp, vp, w, h, opts, false)
		}
	}

	// 2. Project vortex sheet quads (translucent wake)
	if s.VortexSheet != nil && len(s.VortexSheet.Quads) >= 4 {
		tris = projectVortexSheet(tris, s.VortexSheet, vp, w, h, lut)
	}

	// 3. Project translucent Mach cone shells (capped to 1.3 * aircraftLength)
	var maxConeLen float32
	if s.Primary != nil && !s.Primary.BBox.IsEmpty() {
		if acLen := float32(s.Primary.BBox.Max.X - s.Primary.BBox.Min.X); acLen > 0.1 {
			maxConeLen = 1.3 * acLen
		}
	}
	for _, mc := range s.MachCones {
		tris = projectMachCone(tris, mc, maxConeLen, vp, w, h)
	}

	// 4. Project AI-proposed Ghost Diff mesh (translucent violet wireframe)
	if s.Ghost != nil && s.Ghost.TriangleCount() > 0 {
		tris = projectMesh(tris, s.Ghost, nil, 0, nil, nil, nil, vp, w, h, opts, lut, true)
	}

	fb.triBuf = tris

	// 5. Horizontal scanline-band parallel deterministic rasterization
	rasterizeTiles(fb, tris, sctx)

	// 5a. Subtle 3D CAD Ground Reference Grid below aircraft (always rendered, even on empty canvas)
	if s.Primary != nil && !s.Primary.BBox.IsEmpty() {
		drawGroundGrid(fb, s.Primary.BBox, vp, opts.DarkTheme)
	} else {
		drawGroundGrid(fb, math3d.BBox3{
			Min: math3d.Vec3{X: -6, Y: -6, Z: 0},
			Max: math3d.Vec3{X: 6, Y: 6, Z: 0},
		}, vp, opts.DarkTheme)
	}

	// 5b. Overlay crisp thin cyan Mach cone wireframe generators and rings
	for _, mc := range s.MachCones {
		drawMachConeWireframe(fb, mc, maxConeLen, vp)
	}

	// 6. Overlay 3D streamlines (CSR polylines)
	if s.Streamlines != nil && len(s.Streamlines.Offsets) >= 2 {
		drawStreamlines(fb, s.Streamlines, vp, lut)
	}

	// 6a. 3D all-station purple rings, active cross-section loop & wing control-point handles
	if renderGizmo {
		for _, loop := range s.StationLoops {
			if len(loop) >= 2 {
				drawStationLoop(fb, loop, vp)
			}
		}
		if len(s.ActiveLoop) >= 2 {
			drawActiveLoop(fb, s.ActiveLoop, vp)
		}
		if len(s.ControlPoints) > 0 && len(s.ActiveLoop) > 0 {
			drawControlPoints(fb, s.ControlPoints, vp)
		}
	}

	// 6b. Always-on-top 3D interactive translation gizmo
	if renderGizmo && s.Gizmo != nil && s.Gizmo.Visible {
		drawGizmo(fb, s.Gizmo, vp, opts.Camera, sctx, hitScale)
	}
}

func upscale2x2(src, dst *Framebuffer) {
	srcW, srcH := src.Width, src.Height
	dstW, dstH := dst.Width, dst.Height
	srcPix, dstPix := src.Image.Pix, dst.Image.Pix
	srcStride, dstStride := src.Image.Stride, dst.Image.Stride
	rowBytes := dstW * 4

	workers := runtime.GOMAXPROCS(0)
	if workers > srcH {
		workers = srcH
	}
	if workers < 1 {
		workers = 1
	}

	maxFullSX := dstW / 2
	if maxFullSX > srcW {
		maxFullSX = srcW
	}

	var wg sync.WaitGroup
	wg.Add(workers)
	for wi := 0; wi < workers; wi++ {
		yStart := wi * srcH / workers
		yEnd := (wi + 1) * srcH / workers
		go func(y0, y1 int) {
			defer wg.Done()
			for sy := y0; sy < y1; sy++ {
				dy0 := sy * 2
				if dy0 >= dstH {
					break
				}
				sRowPix := srcPix[sy*srcStride : sy*srcStride+srcW*4]
				dRow0 := dstPix[dy0*dstStride : dy0*dstStride+rowBytes]

				for sx := 0; sx < maxFullSX; sx++ {
					p := uint64(binary.LittleEndian.Uint32(sRowPix[sx*4:]))
					binary.LittleEndian.PutUint64(dRow0[sx*8:], p|(p<<32))
				}
				if maxFullSX < srcW && maxFullSX*2 < dstW {
					copy(dRow0[maxFullSX*8:maxFullSX*8+4], sRowPix[maxFullSX*4:maxFullSX*4+4])
				}
				if dy1 := dy0 + 1; dy1 < dstH {
					copy(dstPix[dy1*dstStride:dy1*dstStride+rowBytes], dRow0)
				}
			}
		}(yStart, yEnd)
	}
	wg.Wait()
}

func clearBackground(fb *Framebuffer, dark bool) {
	clearBackgroundWithPitch(fb, dark, 0.44)
}

func clearBackgroundWithPitch(fb *Framebuffer, dark bool, pitchRad float64) {
	fb.DecalHitPixels = 0
	w, h := fb.Width, fb.Height
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	rowBytes := w * 4

	if len(fb.depthOne) != w {
		fb.depthOne = make([]float32, w)
		for i := range fb.depthOne {
			fb.depthOne[i] = 1.0
		}
	}

	horizonY := float32(0.42 - 0.32*math.Sin(pitchRad))
	if math.IsNaN(float64(horizonY)) || horizonY < 0.16 {
		horizonY = 0.16
	} else if horizonY > 0.78 {
		horizonY = 0.78
	}

	invH := float32(1.0) / float32(max(h-1, 1))
	workers := parallelBandWorkers(h)
	var wg sync.WaitGroup
	wg.Add(workers)
	for wi := 0; wi < workers; wi++ {
		yStart := wi * h / workers
		yEnd := (wi + 1) * h / workers
		go func(y0, y1 int) {
			defer wg.Done()
			clear(fb.PickIDs[y0*w : y1*w])
			for y := y0; y < y1; y++ {
				t := float32(y) * invH
				var r, g, b uint8
				if dark {
					// Rich deep charcoal studio backdrop with subtle slate horizon glow
					if t < horizonY {
						u := (horizonY - t) / max32(horizonY, 0.01)
						r = clampU8f(58 - u*30)
						g = clampU8f(67 - u*34)
						b = clampU8f(82 - u*40)
					} else {
						u := (t - horizonY) / max32(1.0-horizonY, 0.01)
						r = clampU8f(48 - u*28)
						g = clampU8f(56 - u*32)
						b = clampU8f(69 - u*38)
					}
				} else {
					// Daylight atmospheric blue sky above horizon + neutral airfield tarmac below
					if t < horizonY {
						u := (horizonY - t) / max32(horizonY, 0.01)
						r = clampU8f(222 - u*150)
						g = clampU8f(234 - u*106)
						b = clampU8f(246 - u*50)
					} else {
						u := (t - horizonY) / max32(1.0-horizonY, 0.01)
						r = clampU8f(198 - u*58)
						g = clampU8f(208 - u*58)
						b = clampU8f(218 - u*56)
					}
				}
				row := pix[y*stride : y*stride+rowBytes]
				row[0] = r
				row[1] = g
				row[2] = b
				row[3] = 255
				for filled := 4; filled < rowBytes; filled *= 2 {
					copy(row[filled:], row[:filled])
				}
				copy(fb.Depth[y*w:(y+1)*w], fb.depthOne)
			}
		}(yStart, yEnd)
	}
	wg.Wait()
}

func projectMesh(
	out []projTri,
	m *scene.MeshBuffer,
	aero *scene.AeroOverlay,
	selectedComp uint32,
	failingComps map[uint32]bool,
	liv *livery.LiverySpec,
	compNames map[uint32]string,
	vp camera.Mat4,
	w, h int,
	opts Options,
	lut *colormap.LUT,
	isGhost bool,
) []projTri {
	nTris := m.TriangleCount()

	eye := opts.Camera.Eye()
	eyeX, eyeY, eyeZ := float32(eye.X), float32(eye.Y), float32(eye.Z)

	valSpan := float32(1.0)
	if aero != nil && aero.MaxVal > aero.MinVal {
		valSpan = aero.MaxVal - aero.MinVal
	}

	// Pre-average PerPanel scalars (e.g. Cp / RCS) onto spatially welded vertices
	// so ShadingColormap renders silky-smooth continuous contour gradients instead
	// of flat faceted triangle stripes.
	type posKey [3]int32
	quantPos := func(x, y, z float32) posKey {
		return posKey{
			int32(math.Round(float64(x) * 1000.0)),
			int32(math.Round(float64(y) * 1000.0)),
			int32(math.Round(float64(z) * 1000.0)),
		}
	}
	var smoothVertScalar map[posKey]float32
	if !isGhost && opts.Shading == ShadingColormap && aero != nil && aero.PerPanel && len(aero.Values) > 0 {
		sums := make(map[posKey]float64, nTris)
		cnts := make(map[posKey]int32, nTris)
		nVerts := len(m.Positions) / 3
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

	halfW := float32(w) * 0.5
	halfH := float32(h) * 0.5

	nVerts := len(m.Positions) / 3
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

		// Optional cross-section slicing plane clip
		var hasClip bool
		var clip0, clip1, clip2 float32
		if opts.SlicePlane != nil {
			pl := *opts.SlicePlane
			clip0 = pl[0]*p0x + pl[1]*p0y + pl[2]*p0z + pl[3]
			clip1 = pl[0]*p1x + pl[1]*p1y + pl[2]*p1z + pl[3]
			clip2 = pl[0]*p2x + pl[1]*p2y + pl[2]*p2z + pl[3]
			if clip0 < 0 && clip1 < 0 && clip2 < 0 {
				continue
			}
			hasClip = clip0 < 0 || clip1 < 0 || clip2 < 0
		}

		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if !(c0w > 1e-4) || !(c1w > 1e-4) || !(c2w > 1e-4) {
			continue
		}

		sx0 := (c0x/c0w + 1.0) * halfW
		sy0 := (1.0 - c0y/c0w) * halfH
		sz0 := c0z / c0w
		sx1 := (c1x/c1w + 1.0) * halfW
		sy1 := (1.0 - c1y/c1w) * halfH
		sz1 := c1z / c1w
		sx2 := (c2x/c2w + 1.0) * halfW
		sy2 := (1.0 - c2y/c2w) * halfH
		sz2 := c2z / c2w
		if math.IsNaN(float64(sx0+sy0+sx1+sy1+sx2+sy2)) || math.IsInf(float64(sx0+sy0+sx1+sy1+sx2+sy2), 0) {
			continue
		}

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			continue
		}

		// Compute geometric flat face normal and crease-aware per-vertex smooth normals.
		// When a vertex normal deviates > 42 deg from the geometric face normal
		// (sharp wing LE/TE, tip caps, stealth chines), fall back to the flat face
		// normal for that vertex so curved skins shade butter-smooth while sharp
		// edges stay razor-crisp.
		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		fnx := e1y*e2z - e1z*e2y
		fny := e1z*e2x - e1x*e2z
		fnz := e1x*e2y - e1y*e2x
		fnLen := float32(math.Sqrt(float64(fnx*fnx + fny*fny + fnz*fnz)))
		if fnLen > 1e-6 {
			invFN := 1.0 / fnLen
			fnx, fny, fnz = fnx*invFN, fny*invFN, fnz*invFN
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

		// View vector from triangle centroid toward camera eye for two-sided orientation
		vx := eyeX - (p0x+p1x+p2x)*(1.0/3.0)
		vy := eyeY - (p0y+p1y+p2y)*(1.0/3.0)
		vz := eyeZ - (p0z+p1z+p2z)*(1.0/3.0)
		vLen := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))
		if vLen > 1e-6 {
			invV := 1.0 / vLen
			vx, vy, vz = vx*invV, vy*invV, vz*invV
		} else {
			vx, vy, vz = 0, 0, 1
		}
		if fnx*vx+fny*vy+fnz*vz < 0 {
			fnx, fny, fnz = -fnx, -fny, -fnz
		}

		resolveVertNormal := func(vi uint32) (float32, float32, float32) {
			if int(vi*3+2) >= len(m.Normals) {
				return fnx, fny, fnz
			}
			vnx, vny, vnz := m.Normals[vi*3], m.Normals[vi*3+1], m.Normals[vi*3+2]
			vl := float32(math.Sqrt(float64(vnx*vnx + vny*vny + vnz*vnz)))
			if vl <= 1e-6 {
				return fnx, fny, fnz
			}
			inv := 1.0 / vl
			vnx, vny, vnz = vnx*inv, vny*inv, vnz*inv
			dot := vnx*fnx + vny*fny + vnz*fnz
			if dot < 0 {
				vnx, vny, vnz = -vnx, -vny, -vnz
				dot = -dot
			}
			// cos(42 deg) ~= 0.74314: crease-split sharp edges while preserving smooth curvature
			if dot < 0.74314 {
				return fnx, fny, fnz
			}
			return vnx, vny, vnz
		}
		n0x, n0y, n0z := resolveVertNormal(vi0)
		n1x, n1y, n1z := resolveVertNormal(vi1)
		n2x, n2y, n2z := resolveVertNormal(vi2)

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}

		var baseCol color.RGBA
		rBase, gBase, bBase := float32(188), float32(198), float32(212)
		var rimR, rimG, rimB, rimStrength float32
		alpha := float32(1.0)
		wire := opts.Shading == ShadingWireframeHLR
		wireCol := color.RGBA{R: 35, G: 44, B: 56, A: 255}
		if opts.DarkTheme {
			wireCol = color.RGBA{R: 165, G: 185, B: 210, A: 255}
		}

		var s0, s1, s2 float32
		smoothScalar := false
		smoothPhong := !isGhost

		if isGhost {
			baseCol = color.RGBA{R: 168, G: 85, B: 247, A: 255} // AIGhostAccent
			wireCol = color.RGBA{R: 56, G: 189, B: 248, A: 255}
			alpha = 0.28
			wire = true
		} else if opts.Shading == ShadingColormap && aero != nil && len(aero.Values) > 0 {
			smoothScalar = true
			if aero.PerPanel && smoothVertScalar != nil {
				v0 := smoothVertScalar[quantPos(p0x, p0y, p0z)]
				v1 := smoothVertScalar[quantPos(p1x, p1y, p1z)]
				v2 := smoothVertScalar[quantPos(p2x, p2y, p2z)]
				s0 = (v0 - aero.MinVal) / valSpan
				s1 = (v1 - aero.MinVal) / valSpan
				s2 = (v2 - aero.MinVal) / valSpan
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
		}
		isSelected := !isGhost && selectedComp != 0 && compID == selectedComp
		isFailing := !isGhost && len(failingComps) > 0 && failingComps[compID]
		isColormap := !isGhost && opts.Shading == ShadingColormap && aero != nil && len(aero.Values) > 0
		if !isGhost && !isColormap {
			if opts.Shading == ShadingXRay {
				// Crisp translucent ghost cutaway: cool neutral steel-gray + subtle silhouette rim
				rBase, gBase, bBase = 168, 178, 192
				rimR, rimG, rimB, rimStrength = 195, 212, 232, 0.85
				alpha = 0.24
				wire = false
			}
			if isSelected {
				// Crisp Flyout-style warm amber-gold Fresnel silhouette rim (#FACC15 / #F59E0B)
				// while keeping interior material detail cleanly visible.
				rimR, rimG, rimB, rimStrength = 250, 204, 21, 1.05
			}
			if isFailing {
				// Strong 72% crimson buildability warning tint (#DC2626) + crimson rim
				rBase = rBase*0.28 + 220.0*0.72
				gBase = gBase*0.28 + 38.0*0.72
				bBase = bBase*0.28 + 38.0*0.72
				rimR, rimG, rimB, rimStrength = 220, 38, 38, 0.92
			}
		} else if isFailing {
			rimR, rimG, rimB, rimStrength = 220, 38, 38, 0.92
		} else if isSelected {
			rimR, rimG, rimB, rimStrength = 250, 204, 21, 1.05
		}

		pid := uint32(0)
		if !isGhost {
			pid = pick.EncodePickID(compID, panelID)
		}

		useLiv := !isGhost && liv != nil && (opts.Shading == ShadingMatte || opts.Shading == ShadingPathTrace)
		var compName string
		if useLiv && compNames != nil {
			compName = compNames[compID]
		}

		out = append(out, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			c0: baseCol, c1: baseCol, c2: baseCol,
			pickID: pid,
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			wireframe: wire,
			alpha:     alpha,
			wireColor: wireCol,
			p0x:       p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			s0: s0, s1: s1, s2: s2,
			baseR: rBase, baseG: gBase, baseB: bBase,
			rimR:         rimR,
			rimG:         rimG,
			rimB:         rimB,
			rimStrength:  rimStrength,
			compName:     compName,
			useLivery:    useLiv,
			selected:     isSelected,
			failing:      isFailing,
			smoothScalar: smoothScalar,
			smoothPhong:  smoothPhong,
			hasClip:      hasClip,
			clip0:        clip0,
			clip1:        clip1,
			clip2:        clip2,
		})
	}
	return out
}

func projectVortexSheet(out []projTri, vs *scene.VortexSheet, vp camera.Mat4, w, h int, lut *colormap.LUT) []projTri {
	nQuads := len(vs.Quads) / 4
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	for q := 0; q < nQuads; q++ {
		idx := [4]uint32{vs.Quads[q*4], vs.Quads[q*4+1], vs.Quads[q*4+2], vs.Quads[q*4+3]}
		var sx, sy, sz [4]float32
		ok := true
		for k := 0; k < 4; k++ {
			vi := idx[k] * 3
			cx, cy, cz, cw := vp.TransformPoint(vs.Positions[vi], vs.Positions[vi+1], vs.Positions[vi+2])
			if cw <= 1e-4 {
				ok = false
				break
			}
			sx[k] = (cx/cw + 1.0) * halfW
			sy[k] = (1.0 - cy/cw) * halfH
			sz[k] = cz / cw
		}
		if !ok {
			continue
		}
		col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
		if int(idx[0]) < len(vs.Gamma) {
			col = lut.Sample(clamp01(0.5 + vs.Gamma[idx[0]]*0.25))
		}
		for _, tri := range [2][3]int{{0, 1, 2}, {0, 2, 3}} {
			a, b, c := tri[0], tri[1], tri[2]
			minX := max(0, int(math.Floor(float64(min3(sx[a], sx[b], sx[c])))))
			minY := max(0, int(math.Floor(float64(min3(sy[a], sy[b], sy[c])))))
			maxX := min(w-1, int(math.Ceil(float64(max3(sx[a], sx[b], sx[c])))))
			maxY := min(h-1, int(math.Ceil(float64(max3(sy[a], sy[b], sy[c])))))
			if minX <= maxX && minY <= maxY {
				out = append(out, projTri{
					sx0: sx[a], sy0: sy[a], sz0: sz[a],
					sx1: sx[b], sy1: sy[b], sz1: sz[b],
					sx2: sx[c], sy2: sy[c], sz2: sz[c],
					c0: col, c1: col, c2: col,
					minX: minX, minY: minY, maxX: maxX, maxY: maxY,
					alpha: 0.28,
				})
			}
		}
	}
	return out
}

func machConeBasis(mc scene.MachCone, maxLen float32) (coneLen, radius float32, ax, ay, az, ux, uy, uz, vx, vy, vz float32, ok bool) {
	if mc.HalfAngle <= 0.01 || mc.Length <= 0.01 {
		return
	}
	coneLen = mc.Length
	if maxLen > 0.1 && coneLen > maxLen {
		coneLen = maxLen
	}
	radius = coneLen * float32(math.Tan(float64(mc.HalfAngle)))
	ax, ay, az = mc.Axis[0], mc.Axis[1], mc.Axis[2]
	aLen := float32(math.Sqrt(float64(ax*ax + ay*ay + az*az)))
	if aLen < 1e-6 {
		ax, ay, az = 1, 0, 0
	} else {
		ax, ay, az = ax/aLen, ay/aLen, az/aLen
	}
	// Construct orthonormal basis (u, v) perpendicular to cone axis
	ux, uy, uz = 0, 1, 0
	if abs32(ay) > 0.9 {
		ux, uy, uz = 0, 0, 1
	}
	vx = ay*uz - az*uy
	vy = az*ux - ax*uz
	vz = ax*uy - ay*ux
	vLen := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))
	if vLen < 1e-6 {
		return
	}
	vx, vy, vz = vx/vLen, vy/vLen, vz/vLen
	ux = vy*az - vz*ay
	uy = vz*ax - vx*az
	uz = vx*ay - vy*ax
	ok = true
	return
}

func projectMachCone(out []projTri, mc scene.MachCone, maxLen float32, vp camera.Mat4, w, h int) []projTri {
	const segs = 32
	coneLen, radius, ax, ay, az, ux, uy, uz, vx, vy, vz, ok := machConeBasis(mc, maxLen)
	if !ok {
		return out
	}

	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	cAx, cAy, cAz, cAw := vp.TransformPoint(mc.Apex[0], mc.Apex[1], mc.Apex[2])
	if cAw <= 1e-4 {
		return out
	}
	aSX, aSY, aSZ := (cAx/cAw+1)*halfW, (1-cAy/cAw)*halfH, cAz/cAw

	// Clean subtle translucent cyan cone shell (no blobby barycentric triangle edges)
	col := color.RGBA{R: 34, G: 211, B: 238, A: 255}
	for k := 0; k < segs; k++ {
		t0 := 2.0 * math.Pi * float64(k) / float64(segs)
		t1 := 2.0 * math.Pi * float64(k+1) / float64(segs)
		c0, s0 := float32(math.Cos(t0)), float32(math.Sin(t0))
		c1, s1 := float32(math.Cos(t1)), float32(math.Sin(t1))

		b0x := mc.Apex[0] + ax*coneLen + radius*(c0*ux+s0*vx)
		b0y := mc.Apex[1] + ay*coneLen + radius*(c0*uy+s0*vy)
		b0z := mc.Apex[2] + az*coneLen + radius*(c0*uz+s0*vz)
		b1x := mc.Apex[0] + ax*coneLen + radius*(c1*ux+s1*vx)
		b1y := mc.Apex[1] + ay*coneLen + radius*(c1*uy+s1*vy)
		b1z := mc.Apex[2] + az*coneLen + radius*(c1*uz+s1*vz)

		p0x, p0y, p0z, p0w := vp.TransformPoint(b0x, b0y, b0z)
		p1x, p1y, p1z, p1w := vp.TransformPoint(b1x, b1y, b1z)
		if p0w <= 1e-4 || p1w <= 1e-4 {
			continue
		}
		sx1, sy1, sz1 := (p0x/p0w+1)*halfW, (1-p0y/p0w)*halfH, p0z/p0w
		sx2, sy2, sz2 := (p1x/p1w+1)*halfW, (1-p1y/p1w)*halfH, p1z/p1w
		minX := max(0, int(math.Floor(float64(min3(aSX, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(aSY, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(aSX, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(aSY, sy1, sy2)))))
		if minX <= maxX && minY <= maxY {
			out = append(out, projTri{
				sx0: aSX, sy0: aSY, sz0: aSZ,
				sx1: sx1, sy1: sy1, sz1: sz1,
				sx2: sx2, sy2: sy2, sz2: sz2,
				c0: col, c1: col, c2: col,
				minX: minX, minY: minY, maxX: maxX, maxY: maxY,
				alpha: 0.12, wireframe: false,
			})
		}
	}
	return out
}

func drawMachConeWireframe(fb *Framebuffer, mc scene.MachCone, maxLen float32, vp camera.Mat4) {
	coneLen, radius, ax, ay, az, ux, uy, uz, vx, vy, vz, ok := machConeBasis(mc, maxLen)
	if !ok {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	wireCol := color.RGBA{R: 56, G: 224, B: 248, A: 255}

	projectPt := func(x, y, z float32) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(x, y, z)
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}

	// 1. Crisp thin cyan generator lines (8 evenly spaced rays from apex to base)
	ax0, ay0, az0, okA := projectPt(mc.Apex[0], mc.Apex[1], mc.Apex[2])
	if okA {
		const nGen = 8
		for k := 0; k < nGen; k++ {
			th := 2.0 * math.Pi * float64(k) / float64(nGen)
			ct, st := float32(math.Cos(th)), float32(math.Sin(th))
			bx := mc.Apex[0] + ax*coneLen + radius*(ct*ux+st*vx)
			by := mc.Apex[1] + ay*coneLen + radius*(ct*uy+st*vy)
			bz := mc.Apex[2] + az*coneLen + radius*(ct*uz+st*vz)
			if bx0, by0, bz0, okB := projectPt(bx, by, bz); okB {
				drawLineAA(fb, ax0, ay0, az0, bx0, by0, bz0, wireCol, 0.45, true)
			}
		}
	}

	// 2. Crisp thin cyan circular rings at 33%, 66%, and 100% of cone length
	const ringSegs = 36
	for _, frac := range [3]float32{0.33, 0.66, 1.0} {
		l := coneLen * frac
		r := radius * frac
		alpha := float32(0.42)
		if frac > 0.99 {
			alpha = 0.60
		}
		for k := 0; k < ringSegs; k++ {
			t0 := 2.0 * math.Pi * float64(k) / float64(ringSegs)
			t1 := 2.0 * math.Pi * float64(k+1) / float64(ringSegs)
			c0, s0 := float32(math.Cos(t0)), float32(math.Sin(t0))
			c1, s1 := float32(math.Cos(t1)), float32(math.Sin(t1))
			p0x := mc.Apex[0] + ax*l + r*(c0*ux+s0*vx)
			p0y := mc.Apex[1] + ay*l + r*(c0*uy+s0*vy)
			p0z := mc.Apex[2] + az*l + r*(c0*uz+s0*vz)
			p1x := mc.Apex[0] + ax*l + r*(c1*ux+s1*vx)
			p1y := mc.Apex[1] + ay*l + r*(c1*uy+s1*vy)
			p1z := mc.Apex[2] + az*l + r*(c1*uz+s1*vz)
			x0, y0, z0, ok0 := projectPt(p0x, p0y, p0z)
			x1, y1, z1, ok1 := projectPt(p1x, p1y, p1z)
			if ok0 && ok1 {
				drawLineAA(fb, x0, y0, z0, x1, y1, z1, wireCol, alpha, true)
			}
		}
	}
}

func rasterizeTiles(fb *Framebuffer, tris []projTri, sctx shadeRenderCtx) {
	if len(tris) == 0 {
		return
	}
	// Horizontal scanline-strip parallelism: each 16-row strip owns disjoint
	// pixel/depth/pick rows (100% race-free, zero locks) and processes triangles
	// in deterministic index order. Dynamic atomic work-stealing balances load
	// when the aircraft is concentrated in the middle rows of the viewport.
	const stripH = 16
	numStrips := (fb.Height + stripH - 1) / stripH

	if cap(fb.tileBins) < numStrips {
		fb.tileBins = make([][]int, numStrips)
	} else {
		fb.tileBins = fb.tileBins[:numStrips]
	}
	bins := fb.tileBins
	for i := range bins {
		bins[i] = bins[i][:0]
	}

	for ti := range tris {
		tr := &tris[ti]
		s0 := tr.minY >> 4
		s1 := tr.maxY >> 4
		if s1 >= numStrips {
			s1 = numStrips - 1
		}
		for s := s0; s <= s1; s++ {
			bins[s] = append(bins[s], ti)
		}
	}

	workers := parallelBandWorkers(numStrips)
	var nextStrip atomic.Int32
	var totalDecalHits atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	xEnd := fb.Width - 1
	for wi := 0; wi < workers; wi++ {
		go func() {
			defer wg.Done()
			var localHits int64
			for {
				s := int(nextStrip.Add(1) - 1)
				if s >= numStrips {
					break
				}
				list := bins[s]
				if len(list) == 0 {
					continue
				}
				yStart := s * stripH
				yEnd := min(fb.Height-1, yStart+stripH-1)
				for _, ti := range list {
					localHits += rasterTriInTile(fb, &tris[ti], 0, yStart, xEnd, yEnd, sctx)
				}
			}
			if localHits > 0 {
				totalDecalHits.Add(localHits)
			}
		}()
	}
	wg.Wait()
	fb.DecalHitPixels = int(totalDecalHits.Load())
}

func edgeFn(ax, ay, bx, by, px, py float32) float32 {
	return (px-ax)*(by-ay) - (py-ay)*(bx-ax)
}

func rasterTriInTile(fb *Framebuffer, tr *projTri, x0, y0, x1, y1 int, sctx shadeRenderCtx) int64 {
	area := edgeFn(tr.sx0, tr.sy0, tr.sx1, tr.sy1, tr.sx2, tr.sy2)
	if abs32(area) < 1e-4 {
		return 0
	}
	invArea := 1.0 / area
	minX := max(x0, tr.minX)
	minY := max(y0, tr.minY)
	maxX := min(x1, tr.maxX)
	maxY := min(y1, tr.maxY)
	if minX > maxX || minY > maxY {
		return 0
	}

	pix := fb.Image.Pix
	stride := fb.Image.Stride
	depth := fb.Depth
	pickIDs := fb.PickIDs
	w := fb.Width
	var decalHits int64

	// Incremental barycentric edge gradients eliminate per-pixel edgeFn calls.
	dw0dx := (tr.sy2 - tr.sy1) * invArea
	dw0dy := (tr.sx1 - tr.sx2) * invArea
	dw1dx := (tr.sy0 - tr.sy2) * invArea
	dw1dy := (tr.sx2 - tr.sx0) * invArea

	startPX := float32(minX) + 0.5
	startPY := float32(minY) + 0.5
	w0Row := edgeFn(tr.sx1, tr.sy1, tr.sx2, tr.sy2, startPX, startPY) * invArea
	w1Row := edgeFn(tr.sx2, tr.sy2, tr.sx0, tr.sy0, startPX, startPY) * invArea

	span := maxX - minX
	opaque := tr.alpha >= 0.999
	alpha := tr.alpha
	invAlpha := 1.0 - alpha
	smooth := tr.smoothPhong
	wire := tr.wireframe
	pickID := tr.pickID
	sz0, sz1, sz2 := tr.sz0, tr.sz1, tr.sz2
	hasClip := tr.hasClip
	cw0, cw1, cw2 := tr.clip0*tr.invW0, tr.clip1*tr.invW1, tr.clip2*tr.invW2

	for y := minY; y <= maxY; y++ {
		dStart := y*w + minX
		pStart := y*stride + minX*4
		depthRow := depth[dStart : dStart+span+1]
		pickRow := pickIDs[dStart : dStart+span+1]
		pixRow := pix[pStart : pStart+(span+1)*4]

		w0 := w0Row
		w1 := w1Row
		for i := 0; i <= span; i++ {
			w2 := 1.0 - w0 - w1
			if w0 >= 0 && w1 >= 0 && w2 >= 0 {
				if hasClip && w0*cw0+w1*cw1+w2*cw2 < 0 {
					w0 += dw0dx
					w1 += dw1dx
					continue
				}
				z := w0*sz0 + w1*sz1 + w2*sz2
				if z >= 0 && z < depthRow[i] {
					col := tr.c0
					if smooth {
						var hit bool
						col, hit = shadeSmoothPixel(tr, w0, w1, w2, sctx)
						if hit {
							decalHits++
						}
					}
					if wire {
						edgeMin := min3(w0, w1, w2)
						if edgeMin < 0.042 {
							wt := clamp01((0.042 - edgeMin) * (1.0 / 0.022))
							invW := 1.0 - wt
							col = color.RGBA{
								R: clampU8f(float32(tr.wireColor.R)*wt + float32(col.R)*invW),
								G: clampU8f(float32(tr.wireColor.G)*wt + float32(col.G)*invW),
								B: clampU8f(float32(tr.wireColor.B)*wt + float32(col.B)*invW),
								A: 255,
							}
						}
					}
					off := i * 4
					if opaque {
						depthRow[i] = z
						if pickID != 0 {
							pickRow[i] = pickID
						}
						pixRow[off] = col.R
						pixRow[off+1] = col.G
						pixRow[off+2] = col.B
						pixRow[off+3] = 255
					} else {
						pixRow[off] = clampU8f(float32(col.R)*alpha + float32(pixRow[off])*invAlpha)
						pixRow[off+1] = clampU8f(float32(col.G)*alpha + float32(pixRow[off+1])*invAlpha)
						pixRow[off+2] = clampU8f(float32(col.B)*alpha + float32(pixRow[off+2])*invAlpha)
					}
				}
			}
			w0 += dw0dx
			w1 += dw1dx
		}
		w0Row += dw0dy
		w1Row += dw1dy
	}
	return decalHits
}

func shadeSmoothPixel(tr *projTri, w0, w1, w2 float32, sctx shadeRenderCtx) (color.RGBA, bool) {
	// Perspective-correct barycentric weights for warp-free normal, scalar & decal interpolation.
	pw0 := w0 * tr.invW0
	pw1 := w1 * tr.invW1
	pw2 := w2 * tr.invW2
	pSum := pw0 + pw1 + pw2
	var bw0, bw1, bw2 float32
	if pSum > 1e-9 {
		invSum := 1.0 / pSum
		bw0, bw1, bw2 = pw0*invSum, pw1*invSum, pw2*invSum
	} else {
		bw0, bw1, bw2 = w0, w1, w2
	}

	// Interpolate 3D CAD world position
	px := bw0*tr.p0x + bw1*tr.p1x + bw2*tr.p2x
	py := bw0*tr.p0y + bw1*tr.p1y + bw2*tr.p2y
	pz := bw0*tr.p0z + bw1*tr.p1z + bw2*tr.p2z

	// Interpolate smooth vertex normal and re-normalize per pixel (true Phong shading)
	nx := bw0*tr.n0x + bw1*tr.n1x + bw2*tr.n2x
	ny := bw0*tr.n0y + bw1*tr.n1y + bw2*tr.n2y
	nz := bw0*tr.n0z + bw1*tr.n1z + bw2*tr.n2z
	nLen := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
	if nLen > 1e-6 {
		invN := 1.0 / nLen
		nx, ny, nz = nx*invN, ny*invN, nz*invN
	} else {
		nx, ny, nz = 0, 0, 1
	}

	// Per-pixel view direction toward camera eye
	vx, vy, vz := sctx.eyeX-px, sctx.eyeY-py, sctx.eyeZ-pz
	vLen := float32(math.Sqrt(float64(vx*vx + vy*vy + vz*vz)))
	if vLen > 1e-6 {
		invV := 1.0 / vLen
		vx, vy, vz = vx*invV, vy*invV, vz*invV
	} else {
		vx, vy, vz = 0, 0, 1
	}
	ndotv := nx*vx + ny*vy + nz*vz
	if ndotv < 0 {
		nx, ny, nz = -nx, -ny, -nz
		ndotv = -ndotv
	}
	ndotv = clamp01(ndotv)

	// Studio 3-point lighting: bright overhead-front key, soft neutral fill, crisp top-back rim
	const (
		lx0, ly0, lz0 float32 = -0.3482, 0.4477, 0.8238
		lx1, ly1, lz1 float32 = 0.7171, -0.5976, -0.3586
		lx2, ly2, lz2 float32 = 0.3536, 0.3536, 0.8660
	)
	diff0 := max32(0, nx*lx0+ny*ly0+nz*lz0)
	diff1 := max32(0, nx*lx1+ny*ly1+nz*lz1)
	diff2 := max32(0, nx*lx2+ny*ly2+nz*lz2)
	hemi := 0.5 + 0.5*nz

	// Halfway vector for Blinn-Phong key specular
	hx, hy, hz := lx0+vx, ly0+vy, lz0+vz
	hLen := float32(math.Sqrt(float64(hx*hx + hy*hy + hz*hz)))
	var ndoth float32
	if hLen > 1e-6 {
		ndoth = max32(0, (nx*hx+ny*hy+nz*hz)/hLen)
	}

	// Case 1: Full PBR Materials + Livery + 3D UV-projected Decals/Logos
	if tr.useLivery && sctx.liv != nil {
		albedo, metallic, roughness, hit := livery.SampleLiveryAt(
			sctx.liv,
			tr.compName,
			math3d.Vec3{X: float64(px), Y: float64(py), Z: float64(pz)},
			math3d.Vec3{X: float64(nx), Y: float64(ny), Z: float64(nz)},
			sctx.bbox,
		)
		rClamped := roughness
		if rClamped < 0.10 {
			rClamped = 0.10
		}
		if rClamped > 0.96 {
			rClamped = 0.96
		}
		smooth1 := 1.0 - rClamped
		metalFactor := smoothstep32(0.18, 0.75, metallic)
		kd := 1.0 - 0.65*metalFactor
		diffTerm := clamp01(0.22+0.14*hemi+0.46*diff0+0.14*diff1+0.08*diff2+0.06*ndotv) * kd

		shininess := float64(16.0 + (128.0-16.0)*smooth1*smooth1)
		var spec float32
		if ndoth > 1e-4 {
			spec = float32(math.Pow(float64(ndoth), shininess))
		}
		dielecSpec := 0.06 + 0.16*smooth1
		metalSpec := 0.35 + 0.65*smooth1
		specStrength := dielecSpec*(1.0-metalFactor) + metalSpec*metalFactor

		ar, ag, ab := float32(albedo.R), float32(albedo.G), float32(albedo.B)
		if tr.failing {
			ar = ar*0.28 + 220.0*0.72
			ag = ag*0.28 + 38.0*0.72
			ab = ab*0.28 + 38.0*0.72
		}
		specR := 255.0*(1.0-metalFactor) + ar*metalFactor
		specG := 255.0*(1.0-metalFactor) + ag*metalFactor
		specB := 255.0*(1.0-metalFactor) + ab*metalFactor

		oneMinusV := 1.0 - ndotv
		fresnelPow := oneMinusV * oneMinusV * oneMinusV * oneMinusV * oneMinusV
		dielecFresnel := (0.04*(1.0-fresnelPow) + 0.22*fresnelPow) * smooth1 * (1.0 - metalFactor)

		// View-reflected studio sky/ground for metallic surfaces only
		rz := 2.0*ndotv*nz - vz
		reflHemi := clamp01(0.5 + 0.5*rz)
		envR := 0.16*(1.0-reflHemi) + 0.52*reflHemi
		envG := 0.18*(1.0-reflHemi) + 0.56*reflHemi
		envB := 0.21*(1.0-reflHemi) + 0.62*reflHemi
		metalReflWeight := metalFactor * (0.24 + 0.52*smooth1)
		metalFresnel := (0.35 + 0.65*fresnelPow) * metalReflWeight

		nbR := 0.04 * hemi * (1.0 - metalFactor)
		nbG := 0.04 * hemi * (1.0 - metalFactor)
		nbB := 0.045 * hemi * (1.0 - metalFactor)
		outR := ar*(diffTerm+nbR) + specR*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envR*0.35+ar*envR*0.65)*metalFresnel
		outG := ag*(diffTerm+nbG) + specG*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envG*0.35+ag*envG*0.65)*metalFresnel
		outB := ab*(diffTerm+nbB) + specB*spec*specStrength + 255.0*dielecFresnel*0.25 + (255.0*envB*0.35+ab*envB*0.65)*metalFresnel
		if tr.failing {
			selRim := oneMinusV * oneMinusV * float32(math.Sqrt(float64(oneMinusV)))
			outR += tr.rimR * tr.rimStrength * selRim
			outG += tr.rimG * tr.rimStrength * selRim
			outB += tr.rimB * tr.rimStrength * selRim
		} else if tr.selected {
			tightRim := smoothstep32(0.68, 0.94, oneMinusV)
			om2 := oneMinusV * oneMinusV
			outerRim := om2 * om2 * oneMinusV
			selRim := clamp01(tightRim*0.85 + outerRim*0.65)
			outR = outR*(1.0-selRim*0.85) + tr.rimR*(selRim*0.85+tightRim*0.28)
			outG = outG*(1.0-selRim*0.85) + tr.rimG*(selRim*0.85+tightRim*0.28)
			outB = outB*(1.0-selRim*0.85) + tr.rimB*(selRim*0.85+tightRim*0.28)
		}
		return color.RGBA{
			R: clampU8f(outR),
			G: clampU8f(outG),
			B: clampU8f(outB),
			A: 255,
		}, hit
	}

	// Fast Blinn-Phong ndoth^36 specular + cubic Fresnel rim for Colormap & Matte CAD
	s2 := ndoth * ndoth
	s4 := s2 * s2
	s8 := s4 * s4
	s16 := s8 * s8
	spec := s16 * s16 * s4
	oneMinusV := 1.0 - ndotv
	rim := oneMinusV * oneMinusV * oneMinusV
	shade := clamp01(0.20 + 0.13*hemi + 0.54*diff0 + 0.16*diff1 + 0.12*diff2)

	// Case 2: Smooth continuous aerodynamic/RCS scalar colormap (Cp / RCS) x per-pixel Phong
	if tr.smoothScalar && sctx.lut != nil {
		sv := bw0*tr.s0 + bw1*tr.s1 + bw2*tr.s2
		raw := sctx.lut.Sample(sv)
		lit := 0.52 + 0.48*shade
		outR := float32(raw.R)*lit + 48*spec + 18*rim
		outG := float32(raw.G)*lit + 48*spec + 20*rim
		outB := float32(raw.B)*lit + 48*spec + 24*rim
		if tr.selected && tr.rimStrength > 0 {
			thinRim := smoothstep32(0.58, 0.92, oneMinusV) * 0.75
			outR = outR*(1.0-thinRim) + tr.rimR*thinRim
			outG = outG*(1.0-thinRim) + tr.rimG*thinRim
			outB = outB*(1.0-thinRim) + tr.rimB*thinRim
		}
		return color.RGBA{
			R: clampU8f(outR),
			G: clampU8f(outG),
			B: clampU8f(outB),
			A: 255,
		}, false
	}

	// Case 3: Photorealistic studio metallic specular CAD MatCap + role-aware moving-part Phong
	studioShade := clamp01(0.26 + 0.18*hemi + 0.52*diff0 + 0.16*diff1 + 0.10*diff2)
	specMul := float32(1.0)
	if tr.specBoost > 0 {
		specMul = tr.specBoost
	}
	rimR, rimG, rimB := float32(42), float32(46), float32(54)
	if tr.rimStrength > 0 {
		rimR = tr.rimR * tr.rimStrength
		rimG = tr.rimG * tr.rimStrength
		rimB = tr.rimB * tr.rimStrength
	}
	return color.RGBA{
		R: clampU8f(tr.baseR*studioShade + 94*specMul*spec + rimR*rim),
		G: clampU8f(tr.baseG*studioShade + 96*specMul*spec + rimG*rim),
		B: clampU8f(tr.baseB*studioShade + 100*specMul*spec + rimB*rim),
		A: 255,
	}, false
}

func isExternalHardwareRole(role string) bool {
	r := strings.ToLower(role)
	return strings.Contains(r, "hw_pylon") || strings.Contains(r, "external") ||
		strings.Contains(r, "hw_engine_nozzle") || strings.Contains(r, "hw_exhaust_shroud") ||
		strings.Contains(r, "hw_engine_prop") || strings.Contains(r, "hw_engine_spinner")
}

func movingPartStyle(role string, col color.RGBA, deflected bool) (rBase, gBase, bBase, alpha, specBoost, rimR, rimG, rimB, rimStrength float32) {
	r := strings.ToLower(role)
	alpha = 1.0
	specBoost = 1.0
	rBase, gBase, bBase = 166, 181, 198 // Default brushed aerospace alloy

	switch {
	// --- 3D Hardware & X-Ray Cutaway Industrial Color Coding ---
	case r == "hw_clash":
		// Crimson clash/protrusion alert (#E53E3E) with high rim glow
		rBase, gBase, bBase = 229, 62, 62
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 110, 110, 1.10
	case r == "hw_fuel_pipe":
		// Crisp golden-amber metallic fuel plumbing
		rBase, gBase, bBase = 232, 178, 52
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 255, 224, 120, 0.45
	case r == "hw_inlet_duct":
		// Cool dark titanium air intake duct
		rBase, gBase, bBase = 76, 94, 114
		specBoost = 1.40
		rimR, rimG, rimB, rimStrength = 132, 168, 206, 0.38
	case r == "hw_exhaust_shroud":
		// Heat-treated titanium exhaust shroud
		rBase, gBase, bBase = 58, 66, 77
		specBoost = 1.50
		rimR, rimG, rimB, rimStrength = 120, 155, 210, 0.35
	case r == "hw_engine":
		// Burnt orange propulsion core (#E07A2F)
		rBase, gBase, bBase = 224, 122, 47
		specBoost = 1.35
		rimR, rimG, rimB, rimStrength = 255, 168, 96, 0.45
	case r == "hw_duct":
		// Steel blue inlet/nozzle ducting (#5B87B8)
		rBase, gBase, bBase = 91, 135, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 140, 185, 232, 0.38
	case r == "hw_fuel":
		// Amber internal/external fuel tanks (#D4A72C)
		rBase, gBase, bBase = 212, 167, 44
		specBoost = 1.10
		rimR, rimG, rimB, rimStrength = 248, 212, 104, 0.35
	case r == "hw_avionics":
		// Cyan radar/avionics/ECS racks (#2EA8B8)
		rBase, gBase, bBase = 46, 168, 184
		specBoost = 1.25
		rimR, rimG, rimB, rimStrength = 104, 224, 240, 0.42
	case r == "hw_cockpit":
		// Emerald pressurized cockpit & ejection seat (#3C9A6E)
		rBase, gBase, bBase = 60, 154, 110
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 112, 218, 168, 0.40
	case r == "hw_weapons":
		// Violet internal weapons bay (#8B6CE8)
		rBase, gBase, bBase = 139, 108, 232
		specBoost = 1.20
		rimR, rimG, rimB, rimStrength = 188, 164, 255, 0.42
	case r == "hw_gear":
		// Silver landing gear bay (#B8C2CC)
		rBase, gBase, bBase = 184, 194, 204
		specBoost = 1.45
		rimR, rimG, rimB, rimStrength = 224, 234, 244, 0.35
	case r == "hw_pylon":
		// Slate external underwing pylons & stores (#7A8696)
		rBase, gBase, bBase = 122, 134, 150
		specBoost = 1.15
		rimR, rimG, rimB, rimStrength = 172, 186, 204, 0.32

	// --- Articulated Control Surfaces & Exterior Sub-Assemblies ---
	case strings.Contains(r, "tire") || strings.Contains(r, "wheel"):
		// Dark vulcanized rubber tire (#1E242B)
		rBase, gBase, bBase = 30, 36, 43
		specBoost = 0.25
		rimR, rimG, rimB, rimStrength = 55, 65, 78, 0.22
	case strings.Contains(r, "canopy") || strings.Contains(r, "glass") || strings.Contains(r, "cockpit"):
		// Translucent golden-tinted radar-absorbent canopy (#D4A73A)
		rBase, gBase, bBase = 212, 167, 58
		alpha = 0.58
		specBoost = 1.90
		rimR, rimG, rimB, rimStrength = 250, 215, 110, 0.55
	case strings.Contains(r, "nozzle") || strings.Contains(r, "tvc") || strings.Contains(r, "exhaust") || strings.Contains(r, "petal"):
		// Dark heat-treated titanium TVC nozzle petals
		rBase, gBase, bBase = 58, 66, 77
		specBoost = 1.55
		rimR, rimG, rimB, rimStrength = 120, 155, 210, 0.35
	case strings.Contains(r, "strut") || strings.Contains(r, "oleo") || strings.Contains(r, "gear"):
		// Chrome/steel landing gear strut (#C8D4E0)
		rBase, gBase, bBase = 200, 212, 224
		specBoost = 1.65
		rimR, rimG, rimB, rimStrength = 220, 235, 250, 0.30
	case strings.Contains(r, "speedbrake") || strings.Contains(r, "spoiler") || strings.Contains(r, "bay") || strings.Contains(r, "door"):
		rBase, gBase, bBase = 150, 168, 188
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 245, 158, 11, 0.65 // Amber deflection rim accent
		}
	case strings.Contains(r, "flap") || strings.Contains(r, "aileron") || strings.Contains(r, "elevator") ||
		strings.Contains(r, "elevon") || strings.Contains(r, "rudder") || strings.Contains(r, "canard") || strings.Contains(r, "slat"):
		rBase, gBase, bBase = 158, 176, 196
		specBoost = 1.05
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.65 // Cyan deflection rim accent
		}
	default:
		if deflected {
			rimR, rimG, rimB, rimStrength = 56, 189, 248, 0.55
		}
	}

	if col.A > 0 {
		rBase, gBase, bBase = float32(col.R), float32(col.G), float32(col.B)
		if col.A < 255 {
			alpha = float32(col.A) / 255.0
		}
	}
	return
}

func projectMovingPart(
	dst []projTri,
	mp scene.MovingPartMesh,
	selectedComp uint32,
	vp camera.Mat4,
	w, h int,
	opts Options,
	forceOpaque bool,
) []projTri {
	m := mp.Mesh
	if m == nil || m.TriangleCount() == 0 {
		return dst
	}
	rStyle, gStyle, bStyle, alpha, specBoost, rimR, rimG, rimB, rimStrength := movingPartStyle(mp.Role, mp.Color, mp.Deflected)

	eye := opts.Camera.Eye()
	eyeX, eyeY, eyeZ := float32(eye.X), float32(eye.Y), float32(eye.Z)
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	wire := opts.Shading == ShadingWireframeHLR
	wireCol := color.RGBA{R: 35, G: 44, B: 56, A: 255}
	if opts.DarkTheme {
		wireCol = color.RGBA{R: 165, G: 185, B: 210, A: 255}
	}
	if forceOpaque {
		alpha = 1.0
		wire = false
	} else if opts.Shading == ShadingXRay {
		if alpha > 0.24 {
			alpha = 0.24
		}
		wire = false
	}

	nTris := m.TriangleCount()
	nVerts := len(m.Positions) / 3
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

		var hasClip bool
		var clip0, clip1, clip2 float32
		if opts.SlicePlane != nil {
			pl := *opts.SlicePlane
			clip0 = pl[0]*p0x + pl[1]*p0y + pl[2]*p0z + pl[3]
			clip1 = pl[0]*p1x + pl[1]*p1y + pl[2]*p1z + pl[3]
			clip2 = pl[0]*p2x + pl[1]*p2y + pl[2]*p2z + pl[3]
			if clip0 < 0 && clip1 < 0 && clip2 < 0 {
				continue
			}
			hasClip = clip0 < 0 || clip1 < 0 || clip2 < 0
		}

		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if c0w <= 1e-4 || c1w <= 1e-4 || c2w <= 1e-4 {
			continue
		}

		sx0, sy0, sz0 := (c0x/c0w+1.0)*halfW, (1.0-c0y/c0w)*halfH, c0z/c0w
		sx1, sy1, sz1 := (c1x/c1w+1.0)*halfW, (1.0-c1y/c1w)*halfH, c1z/c1w
		sx2, sy2, sz2 := (c2x/c2w+1.0)*halfW, (1.0-c2y/c2w)*halfH, c2z/c2w

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			continue
		}

		e1x, e1y, e1z := p1x-p0x, p1y-p0y, p1z-p0z
		e2x, e2y, e2z := p2x-p0x, p2y-p0y, p2z-p0z
		fnx := e1y*e2z - e1z*e2y
		fny := e1z*e2x - e1x*e2z
		fnz := e1x*e2y - e1y*e2x
		fnLen := float32(math.Sqrt(float64(fnx*fnx + fny*fny + fnz*fnz)))
		if fnLen > 1e-6 {
			invFN := 1.0 / fnLen
			fnx, fny, fnz = fnx*invFN, fny*invFN, fnz*invFN
		} else {
			fnx, fny, fnz = 0, 0, 1
		}

		vx := eyeX - (p0x+p1x+p2x)*(1.0/3.0)
		vy := eyeY - (p0y+p1y+p2y)*(1.0/3.0)
		vz := eyeZ - (p0z+p1z+p2z)*(1.0/3.0)
		if fnx*vx+fny*vy+fnz*vz < 0 {
			fnx, fny, fnz = -fnx, -fny, -fnz
		}

		resolveN := func(vi uint32) (float32, float32, float32) {
			if int(vi*3+2) >= len(m.Normals) {
				return fnx, fny, fnz
			}
			vnx, vny, vnz := m.Normals[vi*3], m.Normals[vi*3+1], m.Normals[vi*3+2]
			vl := float32(math.Sqrt(float64(vnx*vnx + vny*vny + vnz*vnz)))
			if vl <= 1e-6 {
				return fnx, fny, fnz
			}
			inv := 1.0 / vl
			vnx, vny, vnz = vnx*inv, vny*inv, vnz*inv
			dot := vnx*fnx + vny*fny + vnz*fnz
			if dot < 0 {
				vnx, vny, vnz = -vnx, -vny, -vnz
				dot = -dot
			}
			if dot < 0.74314 {
				return fnx, fny, fnz
			}
			return vnx, vny, vnz
		}
		n0x, n0y, n0z := resolveN(vi0)
		n1x, n1y, n1z := resolveN(vi1)
		n2x, n2y, n2z := resolveN(vi2)

		var compID, panelID uint32
		if t < len(m.ComponentID) {
			compID = m.ComponentID[t]
		}
		if t < len(m.PanelID) {
			panelID = m.PanelID[t]
		}
		rB, gB, bB := rStyle, gStyle, bStyle
		rr, rg, rb, rs := rimR, rimG, rimB, rimStrength
		if selectedComp != 0 && compID == selectedComp {
			rr, rg, rb, rs = 250, 204, 21, 1.05
		}
		var pid uint32
		if compID != 0 || panelID != 0 {
			pid = pick.EncodePickID(compID, panelID)
		}

		dst = append(dst, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			pickID: pid,
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			wireframe: wire,
			alpha:     alpha,
			wireColor: wireCol,
			p0x:       p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			baseR: rB, baseG: gB, baseB: bB,
			specBoost:   specBoost,
			rimR:        rr,
			rimG:        rg,
			rimB:        rb,
			rimStrength: rs,
			smoothPhong: true,
			hasClip:     hasClip,
			clip0:       clip0,
			clip1:       clip1,
			clip2:       clip2,
		})
	}
	return dst
}

// drawGizmo renders an always-on-top 3D Red (+X), Green (+Y), Blue (+Z)
// translation gizmo with cylindrical shafts, conical arrowheads, and a white
// center sphere, stamping CompGizmoX/Y/Z into fb.PickIDs with a generous 10px
// hit tolerance for effortless interactive dragging.
func drawGizmo(fb *Framebuffer, g *scene.GizmoState, vp camera.Mat4, cam camera.State, sctx shadeRenderCtx, hitScale float32) {
	if g == nil || !g.Visible || fb.Width < 4 || fb.Height < 4 {
		return
	}
	scale := float32(g.Scale)
	if scale <= 0 {
		d := cam.Distance * 0.10
		if d < 0.55 {
			d = 0.55
		}
		if d > 2.0 {
			d = 2.0
		}
		scale = float32(d)
	}
	ox, oy, oz := float32(g.Origin.X), float32(g.Origin.Y), float32(g.Origin.Z)
	w, h := fb.Width, fb.Height
	halfW, halfH := float32(w)*0.5, float32(h)*0.5

	tris := fb.gizmoBuf[:0]
	appendGizmoTri := func(
		p0x, p0y, p0z, n0x, n0y, n0z float32,
		p1x, p1y, p1z, n1x, n1y, n1z float32,
		p2x, p2y, p2z, n2x, n2y, n2z float32,
		rB, gB, bB float32,
		pickID uint32,
	) {
		c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
		c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
		c2x, c2y, c2z, c2w := vp.TransformPoint(p2x, p2y, p2z)
		if c0w <= 1e-4 || c1w <= 1e-4 || c2w <= 1e-4 {
			return
		}
		sx0, sy0, sz0 := (c0x/c0w+1.0)*halfW, (1.0-c0y/c0w)*halfH, c0z/c0w
		sx1, sy1, sz1 := (c1x/c1w+1.0)*halfW, (1.0-c1y/c1w)*halfH, c1z/c1w
		sx2, sy2, sz2 := (c2x/c2w+1.0)*halfW, (1.0-c2y/c2w)*halfH, c2z/c2w

		minX := max(0, int(math.Floor(float64(min3(sx0, sx1, sx2)))))
		minY := max(0, int(math.Floor(float64(min3(sy0, sy1, sy2)))))
		maxX := min(w-1, int(math.Ceil(float64(max3(sx0, sx1, sx2)))))
		maxY := min(h-1, int(math.Ceil(float64(max3(sy0, sy1, sy2)))))
		if minX > maxX || minY > maxY {
			return
		}
		tris = append(tris, projTri{
			sx0: sx0, sy0: sy0, sz0: sz0,
			sx1: sx1, sy1: sy1, sz1: sz1,
			sx2: sx2, sy2: sy2, sz2: sz2,
			pickID: pidOrZero(pickID),
			minX:   minX, minY: minY,
			maxX: maxX, maxY: maxY,
			alpha: 1.0,
			p0x:   p0x, p0y: p0y, p0z: p0z,
			p1x: p1x, p1y: p1y, p1z: p1z,
			p2x: p2x, p2y: p2y, p2z: p2z,
			n0x: n0x, n0y: n0y, n0z: n0z,
			n1x: n1x, n1y: n1y, n1z: n1z,
			n2x: n2x, n2y: n2y, n2z: n2z,
			invW0: 1.0 / c0w, invW1: 1.0 / c1w, invW2: 1.0 / c2w,
			baseR: rB, baseG: gB, baseB: bB,
			specBoost:   1.35,
			rimR:        rB,
			rimG:        gB,
			rimB:        bB,
			rimStrength: 0.25,
			smoothPhong: true,
		})
	}

	type axisSpec struct {
		ax, ay, az float32
		ux, uy, uz float32
		vx, vy, vz float32
		rB, gB, bB float32
		compID     uint32
	}
	// Desaturated industrial CAD RGB axis palette (X: #D94A4A, Y: #3CA85C, Z: #3B82F6)
	axes := [3]axisSpec{
		{ax: 1, ay: 0, az: 0, ux: 0, uy: 1, uz: 0, vx: 0, vy: 0, vz: 1, rB: 217, gB: 74, bB: 74, compID: pick.CompGizmoX},
		{ax: 0, ay: 1, az: 0, ux: 0, uy: 0, uz: 1, vx: 1, vy: 0, vz: 0, rB: 60, gB: 168, bB: 92, compID: pick.CompGizmoY},
		{ax: 0, ay: 0, az: 1, ux: 1, uy: 0, uz: 0, vx: 0, vy: 1, vz: 0, rB: 59, gB: 130, bB: 246, compID: pick.CompGizmoZ},
	}

	const segs = 12
	shaftR := 0.018 * scale
	headLen := 0.22 * scale
	shaftStart := 0.04 * scale
	coneBase := scale - headLen
	shaftEnd := coneBase + 0.02*scale
	coneR := 0.055 * scale
	coneTip := 1.0 * scale

	for ai, a := range axes {
		rB, gB, bB := a.rB, a.gB, a.bB
		if g.ActiveAxis == ai {
			rB = min32(255, rB*0.65+255*0.35)
			gB = min32(255, gB*0.65+255*0.35)
			bB = min32(255, bB*0.65+255*0.35)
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

			// Cylindrical shaft quad (2 triangles)
			b0x, b0y, b0z := ox+a.ax*shaftStart+n0x*shaftR, oy+a.ay*shaftStart+n0y*shaftR, oz+a.az*shaftStart+n0z*shaftR
			b1x, b1y, b1z := ox+a.ax*shaftStart+n1x*shaftR, oy+a.ay*shaftStart+n1y*shaftR, oz+a.az*shaftStart+n1z*shaftR
			t0x, t0y, t0z := ox+a.ax*shaftEnd+n0x*shaftR, oy+a.ay*shaftEnd+n0y*shaftR, oz+a.az*shaftEnd+n0z*shaftR
			t1x, t1y, t1z := ox+a.ax*shaftEnd+n1x*shaftR, oy+a.ay*shaftEnd+n1y*shaftR, oz+a.az*shaftEnd+n1z*shaftR

			appendGizmoTri(b0x, b0y, b0z, n0x, n0y, n0z, t0x, t0y, t0z, n0x, n0y, n0z, t1x, t1y, t1z, n1x, n1y, n1z, rB, gB, bB, pid)
			appendGizmoTri(b0x, b0y, b0z, n0x, n0y, n0z, t1x, t1y, t1z, n1x, n1y, n1z, b1x, b1y, b1z, n1x, n1y, n1z, rB, gB, bB, pid)

			if g.Mode != scene.GizmoScale {
				// Conical arrowhead side + base cap
				cb0x, cb0y, cb0z := baseCX+n0x*coneR, baseCY+n0y*coneR, baseCZ+n0z*coneR
				cb1x, cb1y, cb1z := baseCX+n1x*coneR, baseCY+n1y*coneR, baseCZ+n1z*coneR
				cn0x, cn0y, cn0z := n0x*0.92+a.ax*0.39, n0y*0.92+a.ay*0.39, n0z*0.92+a.az*0.39
				cn1x, cn1y, cn1z := n1x*0.92+a.ax*0.39, n1y*0.92+a.ay*0.39, n1z*0.92+a.az*0.39
				appendGizmoTri(cb0x, cb0y, cb0z, cn0x, cn0y, cn0z, tipX, tipY, tipZ, a.ax, a.ay, a.az, cb1x, cb1y, cb1z, cn1x, cn1y, cn1z, rB, gB, bB, pid)
				appendGizmoTri(baseCX, baseCY, baseCZ, -a.ax, -a.ay, -a.az, cb1x, cb1y, cb1z, -a.ax, -a.ay, -a.az, cb0x, cb0y, cb0z, -a.ax, -a.ay, -a.az, rB, gB, bB, pid)
			}
		}

		if g.Mode == scene.GizmoScale {
			halfC := float32(0.055) * scale
			ccx := baseCX + a.ax*halfC
			ccy := baseCY + a.ay*halfC
			ccz := baseCZ + a.az*halfC
			pt := func(da, du, dv float32) (float32, float32, float32) {
				return ccx + a.ax*da + a.ux*du + a.vx*dv,
					ccy + a.ay*da + a.uy*du + a.vy*dv,
					ccz + a.az*da + a.uz*du + a.vz*dv
			}
			addCubeQuad := func(p0x, p0y, p0z, p1x, p1y, p1z, p2x, p2y, p2z, p3x, p3y, p3z, nx, ny, nz float32) {
				appendGizmoTri(p0x, p0y, p0z, nx, ny, nz, p1x, p1y, p1z, nx, ny, nz, p2x, p2y, p2z, nx, ny, nz, rB, gB, bB, pid)
				appendGizmoTri(p0x, p0y, p0z, nx, ny, nz, p2x, p2y, p2z, nx, ny, nz, p3x, p3y, p3z, nx, ny, nz, rB, gB, bB, pid)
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

	// Crisp white metallic center sphere at gizmo origin
	const stacks, slices = 6, 12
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

			p00x, p00y, p00z := ox+n00x*sphR, oy+n00y*sphR, oz+n00z*sphR
			p01x, p01y, p01z := ox+n01x*sphR, oy+n01y*sphR, oz+n01z*sphR
			p10x, p10y, p10z := ox+n10x*sphR, oy+n10y*sphR, oz+n10z*sphR
			p11x, p11y, p11z := ox+n11x*sphR, oy+n11y*sphR, oz+n11z*sphR

			appendGizmoTri(p00x, p00y, p00z, n00x, n00y, n00z, p10x, p10y, p10z, n10x, n10y, n10z, p11x, p11y, p11z, n11x, n11y, n11z, 241, 245, 249, 0)
			appendGizmoTri(p00x, p00y, p00z, n00x, n00y, n00z, p11x, p11y, p11z, n11x, n11y, n11z, p01x, p01y, p01z, n01x, n01y, n01z, 241, 245, 249, 0)
		}
	}

	fb.gizmoBuf = tris
	if len(tris) == 0 {
		return
	}

	// Compute tight screen-space bounding box of gizmo and clear depth in that
	// region so the gizmo renders crisply always-on-top while still self-occluding in 3D.
	gMinX, gMinY := w-1, h-1
	gMaxX, gMaxY := 0, 0
	for i := range tris {
		tr := &tris[i]
		if tr.minX < gMinX {
			gMinX = tr.minX
		}
		if tr.minY < gMinY {
			gMinY = tr.minY
		}
		if tr.maxX > gMaxX {
			gMaxX = tr.maxX
		}
		if tr.maxY > gMaxY {
			gMaxY = tr.maxY
		}
	}
	if gMinX <= gMaxX && gMinY <= gMaxY {
		for y := gMinY; y <= gMaxY; y++ {
			row := fb.Depth[y*w+gMinX : y*w+gMaxX+1]
			for i := range row {
				row[i] = 1.0
			}
		}
		for i := range tris {
			rasterTriInTile(fb, &tris[i], gMinX, gMinY, gMaxX, gMaxY, sctx)
		}
	}

	// Stamp generous 10px (scaled by hitScale for SSAA) hit tolerance around each projected axis shaft & arrowhead
	// into fb.PickIDs (without overriding exact 3D-rasterized gizmo axis pixels).
	stampGizmoHitTolerance(fb, ox, oy, oz, scale, vp, hitScale)
}

func pidOrZero(pid uint32) uint32 {
	return pid
}

func stampGizmoHitTolerance(fb *Framebuffer, ox, oy, oz, scale float32, vp camera.Mat4, hitScale float32) {
	w, h := fb.Width, fb.Height
	halfW, halfH := float32(w)*0.5, float32(h)*0.5
	cOx, cOy, cOz, cOw := vp.TransformPoint(ox, oy, oz)
	if cOw <= 1e-4 {
		return
	}
	oSX, oSY := (cOx/cOw+1.0)*halfW, (1.0-cOy/cOw)*halfH
	_ = cOz

	type seg2D struct {
		x0, y0, x1, y1 float32
		pickID         uint32
		valid          bool
	}
	dirs := [3][3]float32{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	comps := [3]uint32{pick.CompGizmoX, pick.CompGizmoY, pick.CompGizmoZ}
	var segs [3]seg2D
	bMinX, bMinY := w-1, h-1
	bMaxX, bMaxY := 0, 0
	if hitScale < 1.0 {
		hitScale = 1.0
	}
	hitTol := float32(10.0) * hitScale
	hitTolSq := hitTol * hitTol

	for i := 0; i < 3; i++ {
		tx, ty, tz := ox+dirs[i][0]*scale, oy+dirs[i][1]*scale, oz+dirs[i][2]*scale
		cTx, cTy, _, cTw := vp.TransformPoint(tx, ty, tz)
		if cTw <= 1e-4 {
			continue
		}
		tSX, tSY := (cTx/cTw+1.0)*halfW, (1.0-cTy/cTw)*halfH
		// Start hit segment slightly outside the center sphere (12% along shaft)
		s0x := oSX + (tSX-oSX)*0.12
		s0y := oSY + (tSY-oSY)*0.12
		segs[i] = seg2D{
			x0:     s0x,
			y0:     s0y,
			x1:     tSX,
			y1:     tSY,
			pickID: pick.EncodePickID(comps[i], 0),
			valid:  true,
		}
		minX := max(0, int(math.Floor(float64(min32(s0x, tSX)-hitTol))))
		minY := max(0, int(math.Floor(float64(min32(s0y, tSY)-hitTol))))
		maxX := min(w-1, int(math.Ceil(float64(max32(s0x, tSX)+hitTol))))
		maxY := min(h-1, int(math.Ceil(float64(max32(s0y, tSY)+hitTol))))
		if minX < bMinX {
			bMinX = minX
		}
		if minY < bMinY {
			bMinY = minY
		}
		if maxX > bMaxX {
			bMaxX = maxX
		}
		if maxY > bMaxY {
			bMaxY = maxY
		}
	}
	if bMinX > bMaxX || bMinY > bMaxY {
		return
	}

	pickIDs := fb.PickIDs
	for y := bMinY; y <= bMaxY; y++ {
		py := float32(y) + 0.5
		row := pickIDs[y*w : (y+1)*w]
		for x := bMinX; x <= bMaxX; x++ {
			// Preserve exact 3D-rasterized gizmo pixels
			if existing := row[x]; existing != 0 {
				comp, _ := pick.DecodePickID(existing)
				if _, isGizmo := pick.IsGizmoComp(comp); isGizmo {
					continue
				}
			}
			px := float32(x) + 0.5
			bestDistSq := hitTolSq + 1.0
			var bestPID uint32
			for i := 0; i < 3; i++ {
				if !segs[i].valid {
					continue
				}
				d2 := distPointSegSq(px, py, segs[i].x0, segs[i].y0, segs[i].x1, segs[i].y1)
				if d2 <= hitTolSq && d2 < bestDistSq {
					bestDistSq = d2
					bestPID = segs[i].pickID
				}
			}
			if bestPID != 0 {
				row[x] = bestPID
			}
		}
	}
}

func distPointSegSq(px, py, ax, ay, bx, by float32) float32 {
	abx, aby := bx-ax, by-ay
	abLenSq := abx*abx + aby*aby
	if abLenSq < 1e-6 {
		dx, dy := px-ax, py-ay
		return dx*dx + dy*dy
	}
	t := ((px-ax)*abx + (py-ay)*aby) / abLenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx, cy := ax+t*abx, ay+t*aby
	dx, dy := px-cx, py-cy
	return dx*dx + dy*dy
}

func drawStreamlines(fb *Framebuffer, sl *scene.StreamlineSet, vp camera.Mat4, lut *colormap.LUT) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	for li := 0; li < len(sl.Offsets)-1; li++ {
		start := int(sl.Offsets[li])
		end := int(sl.Offsets[li+1])
		for i := start; i < end-1; i++ {
			p0 := i * 3
			p1 := (i + 1) * 3
			c0x, c0y, c0z, c0w := vp.TransformPoint(sl.Points[p0], sl.Points[p0+1], sl.Points[p0+2])
			c1x, c1y, c1z, c1w := vp.TransformPoint(sl.Points[p1], sl.Points[p1+1], sl.Points[p1+2])
			if c0w <= 1e-4 || c1w <= 1e-4 {
				continue
			}
			col := color.RGBA{R: 56, G: 189, B: 248, A: 255}
			if i < len(sl.Scalars) {
				col = lut.Sample(clamp01(sl.Scalars[i]))
			}
			drawLineAA(fb,
				(c0x/c0w+1)*halfW, (1-c0y/c0w)*halfH, c0z/c0w,
				(c1x/c1w+1)*halfW, (1-c1y/c1w)*halfH, c1z/c1w,
				col, 1.0, true)
		}
	}
}

func drawStationLoop(fb *Framebuffer, loop []math3d.Vec3, vp camera.Mat4) {
	n := len(loop)
	if n < 2 {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	loopCol := color.RGBA{R: 168, G: 85, B: 247, A: 255}
	projectPt := func(p math3d.Vec3) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(float32(p.X), float32(p.Y), float32(p.Z))
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}
	segCount := n - 1
	if n >= 3 {
		segCount = n
	}
	for i := 0; i < segCount; i++ {
		x0, y0, z0, ok0 := projectPt(loop[i])
		x1, y1, z1, ok1 := projectPt(loop[(i+1)%n])
		if !ok0 || !ok1 {
			continue
		}
		drawLineAA(fb, x0, y0, z0, x1, y1, z1, loopCol, 0.35, true)
	}
}

func drawActiveLoop(fb *Framebuffer, loop []math3d.Vec3, vp camera.Mat4) {
	n := len(loop)
	if n < 2 {
		return
	}
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	loopCol := color.RGBA{R: 232, G: 121, B: 249, A: 255} // Crisp magenta/accent cross-section highlight
	projectPt := func(p math3d.Vec3) (float32, float32, float32, bool) {
		cx, cy, cz, cw := vp.TransformPoint(float32(p.X), float32(p.Y), float32(p.Z))
		if cw <= 1e-4 {
			return 0, 0, 0, false
		}
		return (cx/cw + 1) * halfW, (1 - cy/cw) * halfH, cz / cw, true
	}
	segCount := n - 1
	if n >= 3 {
		segCount = n // Close cross-section loop
	}
	for i := 0; i < segCount; i++ {
		x0, y0, z0, ok0 := projectPt(loop[i])
		x1, y1, z1, ok1 := projectPt(loop[(i+1)%n])
		if !ok0 || !ok1 {
			continue
		}
		// 2px crisp anti-aliased polyline
		drawLineAA(fb, x0, y0, z0, x1, y1, z1, loopCol, 1.0, false)
		drawLineAA(fb, x0+0.8, y0, z0, x1+0.8, y1, z1, loopCol, 0.75, false)
		drawLineAA(fb, x0, y0+0.8, z0, x1, y1+0.8, z1, loopCol, 0.75, false)
	}
}

func drawControlPoints(fb *Framebuffer, pts []math3d.Vec3, vp camera.Mat4) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	fillCol := color.RGBA{R: 226, G: 238, B: 252, A: 255}
	ringCol := color.RGBA{R: 59, G: 130, B: 246, A: 255}
	const r = float32(1.5)
	const ir = 2
	for _, pt := range pts {
		cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
		if cw <= 1e-4 {
			continue
		}
		fpx := (cx/cw + 1) * halfW
		fpy := (1 - cy/cw) * halfH
		px := int(math.Round(float64(fpx)))
		py := int(math.Round(float64(fpy)))
		for dy := -ir; dy <= ir; dy++ {
			y := py + dy
			if y < 0 || y >= fb.Height {
				continue
			}
			for dx := -ir; dx <= ir; dx++ {
				x := px + dx
				if x < 0 || x >= fb.Width {
					continue
				}
				ddx := float32(x) - fpx
				ddy := float32(y) - fpy
				dist := float32(math.Sqrt(float64(ddx*ddx + ddy*ddy)))
				if dist > r+0.6 {
					continue
				}
				col := fillCol
				if dist > r-0.55 {
					col = ringCol
				}
				cov := clamp01(r + 0.5 - dist)
				off := y*stride + x*4
				inv := 1.0 - cov
				pix[off] = clampU8f(float32(col.R)*cov + float32(pix[off])*inv)
				pix[off+1] = clampU8f(float32(col.G)*cov + float32(pix[off+1])*inv)
				pix[off+2] = clampU8f(float32(col.B)*cov + float32(pix[off+2])*inv)
				pix[off+3] = 255
			}
		}
	}
}

func drawMarkers(fb *Framebuffer, markers []scene.Marker, vp camera.Mat4) {
	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for _, mk := range markers {
		cx, cy, _, cw := vp.TransformPoint(float32(mk.Position.X), float32(mk.Position.Y), float32(mk.Position.Z))
		if cw <= 1e-4 {
			continue
		}
		px := int((cx/cw + 1) * halfW)
		py := int((1 - cy/cw) * halfH)
		col := mk.Color
		if col.A == 0 {
			col = color.RGBA{R: 234, G: 179, B: 8, A: 255}
		}
		if mk.Kind == scene.MarkerCG {
			// Classic aerospace black-and-yellow quartered CG sphere (9px radius, AA edge + 1px outline)
			const r = float32(9.0)
			const ir = 10
			blackQ := color.RGBA{R: 24, G: 27, B: 32, A: 255}   // #181B20
			yellowQ := color.RGBA{R: 234, G: 179, B: 8, A: 255} // #EAB308
			outline := color.RGBA{R: 17, G: 20, B: 24, A: 255}
			for dy := -ir; dy <= ir; dy++ {
				y := py + dy
				if y < 0 || y >= fb.Height {
					continue
				}
				for dx := -ir; dx <= ir; dx++ {
					x := px + dx
					if x < 0 || x >= fb.Width {
						continue
					}
					dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
					if dist > r+0.75 {
						continue
					}
					var c color.RGBA
					if dist >= r-1.05 {
						c = outline
					} else if (dx >= 0 && dy < 0) || (dx < 0 && dy >= 0) {
						c = blackQ
					} else {
						c = yellowQ
					}
					cov := clamp01(r + 0.5 - dist)
					off := y*stride + x*4
					if cov >= 0.999 {
						pix[off] = c.R
						pix[off+1] = c.G
						pix[off+2] = c.B
						pix[off+3] = 255
					} else if cov > 0.001 {
						inv := 1.0 - cov
						pix[off] = clampU8f(float32(c.R)*cov + float32(pix[off])*inv)
						pix[off+1] = clampU8f(float32(c.G)*cov + float32(pix[off+1])*inv)
						pix[off+2] = clampU8f(float32(c.B)*cov + float32(pix[off+2])*inv)
					}
				}
			}
			continue
		}
		const r = 5
		for dy := -r; dy <= r; dy++ {
			for dx := -r; dx <= r; dx++ {
				if dx*dx+dy*dy > r*r {
					continue
				}
				x, y := px+dx, py+dy
				if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
					continue
				}
				fb.Image.SetRGBA(x, y, col)
			}
		}
	}
}

func drawTriad(fb *Framebuffer, cam camera.State) {
	if fb.Width < 80 || fb.Height < 80 {
		return
	}
	r, u, _ := cam.Basis()
	ox, oy := 36, fb.Height-36
	const L = 24.0
	axes := [3]struct {
		v   [3]float64
		col color.RGBA
	}{
		{[3]float64{1, 0, 0}, color.RGBA{R: 224, G: 82, B: 82, A: 255}},  // +X aft
		{[3]float64{0, 1, 0}, color.RGBA{R: 76, G: 185, B: 99, A: 255}},  // +Y right
		{[3]float64{0, 0, 1}, color.RGBA{R: 74, G: 144, B: 226, A: 255}}, // +Z up
	}
	for _, ax := range axes {
		dx := r.X*ax.v[0] + r.Y*ax.v[1] + r.Z*ax.v[2]
		dy := u.X*ax.v[0] + u.Y*ax.v[1] + u.Z*ax.v[2]
		drawLineAA(fb, float32(ox), float32(oy), 0, float32(ox)+float32(dx*L), float32(oy)-float32(dy*L), 0, ax.col, 1.0, false)
	}
}

func drawGroundGrid(fb *Framebuffer, bb math3d.BBox3, vp camera.Mat4, dark bool) {
	if fb.Width < 64 || fb.Height < 64 || bb.IsEmpty() {
		return
	}
	z := float32(bb.Min.Z - 0.15)
	cx := 0.5 * (bb.Min.X + bb.Max.X)
	cy := 0.5 * (bb.Min.Y + bb.Max.Y)
	span := math.Max(bb.Max.X-bb.Min.X, bb.Max.Y-bb.Min.Y)
	if span < 2.0 {
		span = 2.0
	}
	// Choose clean engineering datum grid spacing (1m, 2m, 5m, 10m, ...)
	rawStep := span / 8.0
	step := 1.0
	switch {
	case rawStep <= 0.75:
		step = 0.5
	case rawStep <= 1.5:
		step = 1.0
	case rawStep <= 3.5:
		step = 2.0
	case rawStep <= 7.5:
		step = 5.0
	default:
		step = 10.0
	}

	halfExt := math.Ceil((span*0.85)/step) * step
	xMin := math.Floor((cx-halfExt)/step) * step
	xMax := math.Ceil((cx+halfExt)/step) * step
	yMin := math.Floor((cy-halfExt)/step) * step
	yMax := math.Ceil((cy+halfExt)/step) * step

	minorCol := color.RGBA{R: 118, G: 125, B: 136, A: 255} // Crisp subtle #767D88 studio grid
	minorAlpha := float32(0.42)
	axisXCol := color.RGBA{R: 217, G: 83, B: 88, A: 255}  // Thin red +X datum center axis
	axisYCol := color.RGBA{R: 74, G: 143, B: 226, A: 255} // Thin blue +Y datum center axis
	axisAlpha := float32(0.62)
	if !dark {
		minorCol = color.RGBA{R: 115, G: 130, B: 150, A: 255}
		minorAlpha = 0.28
		axisAlpha = 0.48
	}

	halfW, halfH := float32(fb.Width)*0.5, float32(fb.Height)*0.5
	drawSeg3D := func(ax, ay, az, bx, by, bz float32, col color.RGBA, alpha float32) {
		const subs = 8
		for s := 0; s < subs; s++ {
			t0 := float32(s) / float32(subs)
			t1 := float32(s+1) / float32(subs)
			p0x, p0y, p0z := ax+(bx-ax)*t0, ay+(by-ay)*t0, az+(bz-az)*t0
			p1x, p1y, p1z := ax+(bx-ax)*t1, ay+(by-ay)*t1, az+(bz-az)*t1
			c0x, c0y, c0z, c0w := vp.TransformPoint(p0x, p0y, p0z)
			c1x, c1y, c1z, c1w := vp.TransformPoint(p1x, p1y, p1z)
			if c0w <= 1e-4 || c1w <= 1e-4 {
				continue
			}
			drawLineAA(fb,
				(c0x/c0w+1)*halfW, (1-c0y/c0w)*halfH, c0z/c0w,
				(c1x/c1w+1)*halfW, (1-c1y/c1w)*halfH, c1z/c1w,
				col, alpha, true)
		}
	}

	for x := xMin; x <= xMax+1e-6; x += step {
		col, a := minorCol, minorAlpha
		if math.Abs(x) < 1e-4 {
			col, a = axisYCol, axisAlpha
		}
		drawSeg3D(float32(x), float32(yMin), z, float32(x), float32(yMax), z, col, a)
	}
	for y := yMin; y <= yMax+1e-6; y += step {
		col, a := minorCol, minorAlpha
		if math.Abs(y) < 1e-4 {
			col, a = axisXCol, axisAlpha
		}
		drawSeg3D(float32(xMin), float32(y), z, float32(xMax), float32(y), z, col, a)
	}
}

func drawColorbar(fb *Framebuffer, lut *colormap.LUT, minVal, maxVal float32, dark bool) {
	if fb.Width < 100 || fb.Height < 140 {
		return
	}
	barW := 14
	barH := min(220, fb.Height-60)
	x0 := fb.Width - barW - 18
	y0 := (fb.Height - barH) / 2
	border := color.RGBA{R: 60, G: 72, B: 88, A: 255}
	textCol := color.RGBA{R: 214, G: 224, B: 236, A: 255}
	if !dark {
		border = color.RGBA{R: 120, G: 132, B: 148, A: 255}
		textCol = color.RGBA{R: 32, G: 42, B: 56, A: 255}
	}
	for y := 0; y < barH; y++ {
		t := 1.0 - float32(y)/float32(max(barH-1, 1))
		c := lut.Sample(t)
		for x := 0; x < barW; x++ {
			col := c
			if x == 0 || x == barW-1 || y == 0 || y == barH-1 {
				col = border
			}
			fb.Image.SetRGBA(x0+x, y0+y, col)
		}
	}

	// Crisp 2x scaled 3x5 bitmap numeric labels (6x10 px glyphs) with subtle backdrop
	// right-aligned to the left of the bar so numbers are legible at workstation & tiled sizes.
	midVal := 0.5 * (minVal + maxVal)
	bgCol := color.RGBA{R: 18, G: 22, B: 28, A: 210}
	if !dark {
		bgCol = color.RGBA{R: 244, G: 246, B: 250, A: 225}
	}
	labels := [3]struct {
		text string
		y    int
	}{
		{formatScaleVal(maxVal), y0},
		{formatScaleVal(midVal), y0 + barH/2 - 5},
		{formatScaleVal(minVal), y0 + barH - 10},
	}
	for _, lb := range labels {
		drawBitmapTextRightScaled(fb, x0-6, lb.y, lb.text, textCol, bgCol, 2)
	}
}

func formatScaleVal(v float32) string {
	av := abs32(v)
	switch {
	case av >= 100:
		return fmt.Sprintf("%.0f", v)
	case av >= 10:
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

// 3x5 bitmap glyphs (each row is 3 bits MSB-first) for crisp numeric legend labels.
var miniFont3x5 = map[byte][5]uint8{
	'0': {0b111, 0b101, 0b101, 0b101, 0b111},
	'1': {0b010, 0b110, 0b010, 0b010, 0b111},
	'2': {0b111, 0b001, 0b111, 0b100, 0b111},
	'3': {0b111, 0b001, 0b111, 0b001, 0b111},
	'4': {0b101, 0b101, 0b111, 0b001, 0b001},
	'5': {0b111, 0b100, 0b111, 0b001, 0b111},
	'6': {0b111, 0b100, 0b111, 0b101, 0b111},
	'7': {0b111, 0b001, 0b010, 0b010, 0b010},
	'8': {0b111, 0b101, 0b111, 0b101, 0b111},
	'9': {0b111, 0b101, 0b111, 0b001, 0b111},
	'-': {0b000, 0b000, 0b111, 0b000, 0b000},
	'+': {0b000, 0b010, 0b111, 0b010, 0b000},
	'.': {0b000, 0b000, 0b000, 0b000, 0b010},
}

func drawBitmapTextRightScaled(fb *Framebuffer, rightX, topY int, text string, col, bg color.RGBA, scale int) {
	if len(text) == 0 || scale < 1 {
		return
	}
	charAdv := 4 * scale
	totalW := len(text)*charAdv - scale
	totalH := 5 * scale
	startX := rightX - totalW

	// Draw subtle padded backdrop behind the label for guaranteed contrast over any 3D mesh/grid
	padX, padY := 3, 2
	alpha := float32(bg.A) / 255.0
	inv := 1.0 - alpha
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for py := topY - padY; py < topY+totalH+padY; py++ {
		if py < 0 || py >= fb.Height {
			continue
		}
		for px := startX - padX; px < startX+totalW+padX; px++ {
			if px < 0 || px >= fb.Width {
				continue
			}
			off := py*stride + px*4
			pix[off] = clampU8f(float32(bg.R)*alpha + float32(pix[off])*inv)
			pix[off+1] = clampU8f(float32(bg.G)*alpha + float32(pix[off+1])*inv)
			pix[off+2] = clampU8f(float32(bg.B)*alpha + float32(pix[off+2])*inv)
		}
	}

	for i := 0; i < len(text); i++ {
		glyph, ok := miniFont3x5[text[i]]
		if !ok {
			continue
		}
		gx := startX + i*charAdv
		for row := 0; row < 5; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 3; colIdx++ {
				if (bits>>(2-colIdx))&1 == 0 {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					py := topY + row*scale + dy
					if py < 0 || py >= fb.Height {
						continue
					}
					for dx := 0; dx < scale; dx++ {
						px := gx + colIdx*scale + dx
						if px >= 0 && px < fb.Width {
							fb.Image.SetRGBA(px, py, col)
						}
					}
				}
			}
		}
	}
}

func drawLineDepthAlpha(fb *Framebuffer, x0, y0 int, z0 float32, x1, y1 int, z1 float32, col color.RGBA, alpha float32, depthTest bool) {
	dx := absInt(x1 - x0)
	dy := absInt(y1 - y0)
	steps := max(dx, dy)
	if steps == 0 {
		return
	}
	inv := 1.0 - alpha
	pix := fb.Image.Pix
	stride := fb.Image.Stride
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		x := x0 + int(float32(x1-x0)*t+0.5)
		y := y0 + int(float32(y1-y0)*t+0.5)
		if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
			continue
		}
		z := z0 + (z1-z0)*t
		if depthTest && z > fb.Depth[y*fb.Width+x]+0.002 {
			continue
		}
		off := y*stride + x*4
		pix[off] = clampU8f(float32(col.R)*alpha + float32(pix[off])*inv)
		pix[off+1] = clampU8f(float32(col.G)*alpha + float32(pix[off+1])*inv)
		pix[off+2] = clampU8f(float32(col.B)*alpha + float32(pix[off+2])*inv)
	}
}

func drawLineDepth(fb *Framebuffer, x0, y0 int, z0 float32, x1, y1 int, z1 float32, col color.RGBA, depthTest bool) {
	dx := absInt(x1 - x0)
	dy := absInt(y1 - y0)
	steps := max(dx, dy)
	if steps == 0 {
		return
	}
	for i := 0; i <= steps; i++ {
		t := float32(i) / float32(steps)
		x := x0 + int(float32(x1-x0)*t+0.5)
		y := y0 + int(float32(y1-y0)*t+0.5)
		if x < 0 || y < 0 || x >= fb.Width || y >= fb.Height {
			continue
		}
		z := z0 + (z1-z0)*t
		if depthTest && z > fb.Depth[y*fb.Width+x]+0.002 {
			continue
		}
		fb.Image.SetRGBA(x, y, col)
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}
func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
func min3(a, b, c float32) float32 {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}
func max3(a, b, c float32) float32 {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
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
func smoothstep32(edge0, edge1, x float32) float32 {
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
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
