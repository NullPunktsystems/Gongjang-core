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
	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/colormap"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"image"
	"image/color"
	"math"
	"runtime"
	"strings"
	"sync"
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
	bgPix    []byte
	bgW      int
	bgH      int
	bgDark   bool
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
	vx, vy, vz          float32
	hx, hy, hz          float32
	fastView            bool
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
			tris = projectMovingPart(tris, hp, s, vp, w, h, opts, true)
		}
		// 1b. Render translucent outer OML shell AFTER opaque hardware (depth-test ON, depth-write OFF).
		if s.Primary != nil && s.Primary.TriangleCount() > 0 {
			tris = projectMesh(tris, s.Primary, s.Aero, s, failingComps, s.Livery, s.CompNames, vp, w, h, opts, lut, false)
		}
		for _, mp := range s.MovingParts {
			if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
				continue
			}
			tris = projectMovingPart(tris, mp, s, vp, w, h, opts, false)
		}
	} else {
		// 1a. Standard opaque outer OML skin
		emptyPrimary := s.Primary == nil || s.Primary.TriangleCount() == 0
		if !emptyPrimary {
			tris = projectMesh(tris, s.Primary, s.Aero, s, failingComps, sctx.liv, s.CompNames, vp, w, h, opts, lut, false)
		}

		// 1b. External-only hardware parts (or all hardware when canvas is empty).
		for _, hp := range s.HardwareParts {
			if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
				continue
			}
			if !emptyPrimary && !hp.External && !isExternalHardwareRole(hp.Role) {
				continue
			}
			tris = projectMovingPart(tris, hp, s, vp, w, h, opts, false)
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
			tris = projectMovingPart(tris, mp, s, vp, w, h, opts, false)
		}

		// 1d. Project translucent articulated moving parts (e.g., golden-tinted canopy) after opaque geometry
		for _, mp := range translucentParts {
			tris = projectMovingPart(tris, mp, s, vp, w, h, opts, false)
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
		tris = projectMesh(tris, s.Ghost, nil, nil, nil, nil, nil, vp, w, h, opts, lut, true)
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

func ensureCachedBackground(fb *Framebuffer, dark bool) {
	w, h := fb.Width, fb.Height
	stride := fb.Image.Stride
	need := h * stride
	if len(fb.bgPix) == need && fb.bgW == w && fb.bgH == h && fb.bgDark == dark {
		return
	}
	if cap(fb.bgPix) < need {
		fb.bgPix = make([]byte, need)
	} else {
		fb.bgPix = fb.bgPix[:need]
	}
	rowBytes := w * 4
	invW := float32(1.0) / float32(max(w-1, 1))
	invH := float32(1.0) / float32(max(h-1, 1))
	for y := 0; y < h; y++ {
		row := fb.bgPix[y*stride : y*stride+rowBytes]
		if dark {
			// Pure OLED black (#000000) outer clear with ultra-subtle radial #090A0E center lift.
			dy := (float32(y)*invH - 0.5) * 2.0
			dy2 := dy * dy
			for x := 0; x < w; x++ {
				dx := (float32(x)*invW - 0.5) * 2.0
				r2 := dx*dx + dy2
				off := x * 4
				if r2 >= 1.0 {
					row[off] = 0
					row[off+1] = 0
					row[off+2] = 0
					row[off+3] = 255
					continue
				}
				r := float32(math.Sqrt(float64(r2)))
				s := r * r * (3.0 - 2.0*r)
				lift := (1.0 - s) * (1.0 - s)
				row[off] = uint8(9.0*lift + 0.5)
				row[off+1] = uint8(10.0*lift + 0.5)
				row[off+2] = uint8(14.0*lift + 0.5)
				row[off+3] = 255
			}
		} else {
			// Crisp warm drafting vellum (#E8E6DF) matching gpuvk TechnicalDaylight.
			row[0] = 232
			row[1] = 230
			row[2] = 223
			row[3] = 255
			for filled := 4; filled < rowBytes; filled *= 2 {
				copy(row[filled:], row[:filled])
			}
		}
	}
	fb.bgW = w
	fb.bgH = h
	fb.bgDark = dark
}

func clearBackgroundRows(fb *Framebuffer, y0, y1 int) {
	w := fb.Width
	stride := fb.Image.Stride
	clear(fb.PickIDs[y0*w : y1*w])
	copy(fb.Image.Pix[y0*stride:y1*stride], fb.bgPix[y0*stride:y1*stride])
	depthOne := fb.depthOne
	depth := fb.Depth
	start := y0 * w
	end := y1 * w
	step := len(depthOne)
	for off := start; off < end; off += step {
		copy(depth[off:min(off+step, end)], depthOne)
	}
}

func clearBackgroundWithPitch(fb *Framebuffer, dark bool, _ float64) {
	fb.DecalHitPixels = 0
	w, h := fb.Width, fb.Height
	stripLen := w * min(16, h)
	if len(fb.depthOne) != stripLen {
		fb.depthOne = make([]float32, stripLen)
		for i := range fb.depthOne {
			fb.depthOne[i] = 1.0
		}
	}
	ensureCachedBackground(fb, dark)

	if w*h >= 16384 && h >= 64 {
		pool := getRowPool()
		if pool.workers > 1 && pool.mu.TryLock() {
			tileH := max(32, h/(pool.workers*4))
			helpers := min(pool.workers-1, max(1, h/tileH-1))
			pool.clearFB = fb
			pool.dispatch(rowTaskClearBg, h, tileH, helpers)
			pool.clearFB = nil
			pool.mu.Unlock()
			return
		}
	}
	clearBackgroundRows(fb, 0, h)
}
