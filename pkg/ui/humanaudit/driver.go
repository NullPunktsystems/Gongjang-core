package humanaudit

import (
	"image"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// PickBuffer abstracts a 2D GPU or CPU R32_UINT pick attachment.
type PickBuffer interface {
	// PickAt returns the decoded (componentID, panelID) at physical pixel (x, y).
	PickAt(x, y int) (compID uint32, panelID uint32)
	// PickRect returns raw encoded uint32 pick IDs (decoded via pick.DecodePickID)
	// for the inclusive pixel rectangle [x0..x1] x [y0..y1], along with its width
	// and height.
	PickRect(x0, y0, x1, y1 int) (rawIDs []uint32, w, h int)
}

// SlicePickBuffer is a pure-Go PickBuffer backed by a flat row-major slice of
// encoded pick IDs (pick.EncodePickID).
type SlicePickBuffer struct {
	Width  int
	Height int
	IDs    []uint32
}

// PickAt returns the decoded (compID, panelID) at (x, y), or (0, 0) if out of bounds.
func (b *SlicePickBuffer) PickAt(x, y int) (uint32, uint32) {
	if b == nil || x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return 0, 0
	}
	idx := y*b.Width + x
	if idx < 0 || idx >= len(b.IDs) {
		return 0, 0
	}
	return pick.DecodePickID(b.IDs[idx])
}

// PickRect copies the inclusive sub-rectangle [x0..x1] x [y0..y1] of raw encoded IDs.
func (b *SlicePickBuffer) PickRect(x0, y0, x1, y1 int) ([]uint32, int, int) {
	if b == nil || b.Width <= 0 || b.Height <= 0 || len(b.IDs) < b.Width*b.Height {
		return nil, 0, 0
	}
	cx0 := max(0, min(x0, x1))
	cy0 := max(0, min(y0, y1))
	cx1 := min(b.Width-1, max(x0, x1))
	cy1 := min(b.Height-1, max(y0, y1))
	if cx1 < cx0 || cy1 < cy0 {
		return nil, 0, 0
	}
	rw := cx1 - cx0 + 1
	rh := cy1 - cy0 + 1
	out := make([]uint32, rw*rh)
	for dy := 0; dy < rh; dy++ {
		srcRow := (cy0 + dy) * b.Width
		copy(out[dy*rw:(dy+1)*rw], b.IDs[srcRow+cx0:srcRow+cx0+rw])
	}
	return out, rw, rh
}

// MarqueeBounds holds normalized, viewport-clamped inclusive pixel bounds for a
// marquee selection rectangle.
type MarqueeBounds struct {
	X0, Y0 int
	X1, Y1 int
}

// NormalizeMarqueeBounds clamps and orders marquee endpoints against (physW, physH).
// Returns ok=false if the resulting rectangle has zero width or height.
func NormalizeMarqueeBounds(x0f, y0f, x1f, y1f float32, physW, physH int) (MarqueeBounds, bool) {
	if physW < 2 || physH < 2 {
		return MarqueeBounds{}, false
	}
	xMin := max(0, int(math.Floor(float64(min(x0f, x1f)))))
	yMin := max(0, int(math.Floor(float64(min(y0f, y1f)))))
	xMax := min(physW-1, int(math.Ceil(float64(max(x0f, x1f)))))
	yMax := min(physH-1, int(math.Ceil(float64(max(y0f, y1f)))))
	if xMax <= xMin || yMax <= yMin {
		return MarqueeBounds{}, false
	}
	return MarqueeBounds{X0: xMin, Y0: yMin, X1: xMax, Y1: yMax}, true
}

// ResolveFloatCoord converts either normalized [0..1] or pixel coordinates into
// physical floating-point viewport coordinates.
func ResolveFloatCoord(x, y float64, norm *bool, physW, physH int) (float64, float64) {
	useNorm := false
	if norm != nil {
		useNorm = *norm
	} else if x >= 0 && x <= 1.0 && y >= 0 && y <= 1.0 {
		useNorm = true
	}
	if useNorm {
		return x * float64(physW), y * float64(physH)
	}
	return x, y
}

// ResolvePixelCoord converts normalized or pixel coordinates into clamped integer pixels.
func ResolvePixelCoord(x, y float64, norm *bool, physW, physH int) (int, int) {
	if physW <= 0 || physH <= 0 {
		return 0, 0
	}
	fx, fy := ResolveFloatCoord(x, y, norm, physW, physH)
	px := max(0, min(physW-1, int(math.Round(fx))))
	py := max(0, min(physH-1, int(math.Round(fy))))
	return px, py
}

// ClampDragSteps clamps a drag step count into [1, maxSteps], defaulting <= 0 to 10.
func ClampDragSteps(steps, maxSteps int) int {
	if maxSteps < 1 {
		maxSteps = 200
	}
	if steps <= 0 {
		return min(10, maxSteps)
	}
	if steps > maxSteps {
		return maxSteps
	}
	return steps
}

// EntityMeta describes one domain-agnostic selectable 3D entity for screen-space
// bounding box projection.
type EntityMeta struct {
	CompID uint32
	ID     string
	Kind   string
	Origin math3d.Vec3
}

// ProjectWorldPoint projects a 3D world point to integer physical pixel coordinates.
// Returns ok=false if behind the camera or outside [0, physW) x [0, physH).
func ProjectWorldPoint(pt math3d.Vec3, physW, physH int, cam camera.State) (int, int, bool) {
	if physW < 2 || physH < 2 {
		return 0, 0, false
	}
	aspect := float64(physW) / float64(physH)
	vp := cam.ViewProj(aspect)
	cx, cy, _, cw := vp.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
	if cw <= 1e-4 {
		return 0, 0, false
	}
	sx := int(math.Round((float64(cx)/float64(cw) + 1.0) * float64(physW) * 0.5))
	sy := int(math.Round((1.0 - float64(cy)/float64(cw)) * float64(physH) * 0.5))
	if sx < 0 || sx >= physW || sy < 0 || sy >= physH {
		return sx, sy, false
	}
	return sx, sy, true
}

// ProjectScreenBBoxes projects mesh triangles (grouped by ComponentID) and
// EntityMeta descriptors into 2D screen-space bounding boxes.
func ProjectScreenBBoxes(
	mesh *scene.MeshBuffer,
	entities []EntityMeta,
	physW, physH int,
	cam camera.State,
) []ScreenBBox {
	if physW < 2 || physH < 2 {
		return nil
	}
	aspect := float64(physW) / float64(physH)
	vpMat := cam.ViewProj(aspect)
	halfW, halfH := float64(physW)*0.5, float64(physH)*0.5

	projectPt := func(pt math3d.Vec3) (float64, float64, bool) {
		cx, cy, _, cw := vpMat.TransformPoint(float32(pt.X), float32(pt.Y), float32(pt.Z))
		if cw <= 1e-4 {
			return 0, 0, false
		}
		sx := (float64(cx)/float64(cw) + 1.0) * halfW
		sy := (1.0 - float64(cy)/float64(cw)) * halfH
		return sx, sy, true
	}

	type acc struct {
		minX, minY, maxX, maxY float64
		count                  int
	}
	byComp := make(map[uint32]*acc, len(entities))
	addCompPt := func(cid uint32, pt math3d.Vec3) {
		sx, sy, ok := projectPt(pt)
		if !ok {
			return
		}
		a := byComp[cid]
		if a == nil {
			byComp[cid] = &acc{minX: sx, minY: sy, maxX: sx, maxY: sy, count: 1}
			return
		}
		if sx < a.minX {
			a.minX = sx
		}
		if sy < a.minY {
			a.minY = sy
		}
		if sx > a.maxX {
			a.maxX = sx
		}
		if sy > a.maxY {
			a.maxY = sy
		}
		a.count++
	}

	if mesh != nil && len(mesh.Indices) >= 3 {
		nTris := len(mesh.Indices) / 3
		step := max(1, nTris/2048)
		for t := 0; t < nTris; t += step {
			if t >= len(mesh.ComponentID) {
				break
			}
			cid := mesh.ComponentID[t]
			if cid == 0 {
				continue
			}
			for k := 0; k < 3; k++ {
				vi := int(mesh.Indices[3*t+k]) * 3
				if vi < 0 || vi+2 >= len(mesh.Positions) {
					continue
				}
				addCompPt(cid, math3d.Vec3{
					X: float64(mesh.Positions[vi]),
					Y: float64(mesh.Positions[vi+1]),
					Z: float64(mesh.Positions[vi+2]),
				})
			}
		}
	}

	makeBBox := func(cid uint32, id, kind string, a *acc) ScreenBBox {
		cx := 0.5 * (a.minX + a.maxX)
		cy := 0.5 * (a.minY + a.maxY)
		vis := a.maxX >= 0 && a.minX <= float64(physW) && a.maxY >= 0 && a.minY <= float64(physH)
		return ScreenBBox{
			CompID:  cid,
			ID:      id,
			Kind:    kind,
			MinX:    a.minX,
			MinY:    a.minY,
			MaxX:    a.maxX,
			MaxY:    a.maxY,
			CenterX: cx,
			CenterY: cy,
			NormCX:  cx / float64(physW),
			NormCY:  cy / float64(physH),
			Visible: vis,
		}
	}

	out := make([]ScreenBBox, 0, len(entities))
	for _, ent := range entities {
		if ent.CompID != 0 {
			a := byComp[ent.CompID]
			if a == nil {
				addCompPt(ent.CompID, ent.Origin)
				a = byComp[ent.CompID]
			}
			if a != nil {
				out = append(out, makeBBox(ent.CompID, ent.ID, ent.Kind, a))
			}
			continue
		}
		if sx, sy, ok := projectPt(ent.Origin); ok {
			a := &acc{minX: sx, minY: sy, maxX: sx, maxY: sy, count: 1}
			out = append(out, makeBBox(0, ent.ID, ent.Kind, a))
		}
	}
	return out
}

// MarqueePick samples buf over bounds (skipping 0 and gizmo IDs), unions with
// projected ScreenBBoxes whose center or full box falls inside bounds, and
// returns component IDs sorted by descending pixel hit count plus non-mesh item IDs.
func MarqueePick(buf PickBuffer, bounds MarqueeBounds, bboxes []ScreenBBox) (compIDs []uint32, itemIDs []string) {
	counts := make(map[uint32]int, 8)
	if buf != nil && bounds.X1 >= bounds.X0 && bounds.Y1 >= bounds.Y0 {
		ids, rw, rh := buf.PickRect(bounds.X0, bounds.Y0, bounds.X1, bounds.Y1)
		if len(ids) == rw*rh && rw > 0 && rh > 0 {
			stepX := max(1, rw/64)
			stepY := max(1, rh/64)
			for dy := 0; dy < rh; dy += stepY {
				rowOff := dy * rw
				for dx := 0; dx < rw; dx += stepX {
					raw := ids[rowOff+dx]
					if raw == 0 {
						continue
					}
					cid, _ := pick.DecodePickID(raw)
					if cid == 0 {
						continue
					}
					if _, isGizmo := pick.IsGizmoComp(cid); isGizmo {
						continue
					}
					counts[cid]++
				}
			}
		}
	}

	fx0, fy0 := float64(bounds.X0), float64(bounds.Y0)
	fx1, fy1 := float64(bounds.X1), float64(bounds.Y1)
	seenItems := make(map[string]bool)
	for _, bb := range bboxes {
		centerInside := bb.CenterX >= fx0 && bb.CenterX <= fx1 && bb.CenterY >= fy0 && bb.CenterY <= fy1
		boxContained := bb.MinX >= fx0 && bb.MaxX <= fx1 && bb.MinY >= fy0 && bb.MaxY <= fy1
		if !centerInside && !boxContained {
			continue
		}
		if bb.CompID == 0 {
			if bb.ID != "" && !seenItems[bb.ID] {
				seenItems[bb.ID] = true
				itemIDs = append(itemIDs, bb.ID)
			}
			continue
		}
		if _, ok := counts[bb.CompID]; !ok {
			counts[bb.CompID] = 0
		}
	}

	if len(counts) > 0 {
		compIDs = make([]uint32, 0, len(counts))
		for cid := range counts {
			compIDs = append(compIDs, cid)
		}
		sort.Slice(compIDs, func(i, j int) bool {
			hi, hj := counts[compIDs[i]], counts[compIDs[j]]
			if hi != hj {
				return hi > hj
			}
			return compIDs[i] < compIDs[j]
		})
	}
	return compIDs, itemIDs
}

// FindPickablePixel locates a physical pixel belonging to a rendered non-gizmo
// component in buf. It first checks projected origins of preferredIDs, then
// performs a single-pass sampled scan preferring preferredIDs before any other
// non-gizmo component. Falls back to the viewport center with compID=0 if empty.
func FindPickablePixel(
	buf PickBuffer,
	physW, physH int,
	preferredIDs []uint32,
	cam camera.State,
	origins map[uint32]math3d.Vec3,
) (int, int, uint32) {
	if physW <= 0 || physH <= 0 {
		return 0, 0, 0
	}
	if buf == nil {
		return physW / 2, physH / 2, 0
	}

	// 1. Fast path: check projected world origins of preferred components.
	for _, cid := range preferredIDs {
		if pt, ok := origins[cid]; ok {
			if sx, sy, visible := ProjectWorldPoint(pt, physW, physH, cam); visible {
				if hit, _ := buf.PickAt(sx, sy); hit != 0 {
					if _, isGizmo := pick.IsGizmoComp(hit); !isGizmo {
						return sx, sy, hit
					}
				}
			}
		}
	}

	// 2. Sampled single-pass scan of the pick buffer.
	preferredSet := make(map[uint32]bool, len(preferredIDs))
	for _, cid := range preferredIDs {
		preferredSet[cid] = true
	}

	var prefX, prefY, prefN int
	var prefID uint32
	var anyX, anyY, anyN int
	var anyID uint32

	ids, rw, rh := buf.PickRect(0, 0, physW-1, physH-1)
	if len(ids) == rw*rh && rw > 0 && rh > 0 {
		stepX := max(1, rw/96)
		stepY := max(1, rh/96)
		for dy := 0; dy < rh; dy += stepY {
			rowOff := dy * rw
			for dx := 0; dx < rw; dx += stepX {
				raw := ids[rowOff+dx]
				if raw == 0 {
					continue
				}
				cid, _ := pick.DecodePickID(raw)
				if cid == 0 {
					continue
				}
				if _, isGizmo := pick.IsGizmoComp(cid); isGizmo {
					continue
				}
				if preferredSet[cid] {
					if prefID == 0 || cid == prefID {
						prefID = cid
						prefX += dx
						prefY += dy
						prefN++
					}
				}
				if anyID == 0 || cid == anyID {
					anyID = cid
					anyX += dx
					anyY += dy
					anyN++
				}
			}
		}
	}

	if prefN > 0 {
		return prefX / prefN, prefY / prefN, prefID
	}
	if anyN > 0 {
		return anyX / anyN, anyY / anyN, anyID
	}
	return physW / 2, physH / 2, 0
}

// SyntheticDriver is the domain-agnostic viewport driver contract implemented
// by Aperture, Trace, Keel, and Camber for --human-mode automation and audits.
type SyntheticDriver interface {
	ViewportSize() (int, int)
	RenderFrame(physW, physH int, darkTheme bool) (img *image.RGBA, frameMs float64, backend string)
	Click(x, y, physW, physH int) (compID uint32, isGizmo bool, gizmoAxis int)
	OrbitDrag(x0, y0, x1, y1 float64, steps int)
	PanDrag(x0, y0, x1, y1 float64, steps, physH int)
	ScrollZoom(scrollY float32) bool
	MarqueeSelect(x0, y0, x1, y1 float32, physW, physH int) (compIDs []uint32, itemIDs []string, latencyMs float64)
	ScreenBBoxes(physW, physH int) []ScreenBBox
}
