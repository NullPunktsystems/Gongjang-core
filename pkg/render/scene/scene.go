// Package scene defines the immutable Structure-of-Arrays (SoA) 3D scene graph
// shared between GPU renderers, the deterministic pure-Go software rasterizer,
// aerodynamic overlays, and the Native Gio IDE.
package scene

import (
	"image/color"
	"math"
	"slices"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// ScalarChannel identifies an aerodynamic or structural scalar field overlay.
type ScalarChannel uint8

const (
	ChannelNone ScalarChannel = iota
	ChannelCp
	ChannelCf
	ChannelGamma
	ChannelMachLocal
	ChannelVorticity
	ChannelStressVM
)

// MeshBuffer holds watertight CAD surface or VLM camber geometry in CAD meters
// (+X aft, +Y right, +Z up) using flat SoA slices for zero-copy GPU upload.
type MeshBuffer struct {
	RevisionID    string
	Positions     []float32    // 3*N: [x0,y0,z0, ...]
	Normals       []float32    // 3*N: outward unit normals
	SmoothNormals [][3]float32 // 3*T: auto-smooth area-weighted vertex normals (3 per triangle)
	Indices       []uint32     // 3*T: CCW triangle indices
	ComponentID   []uint32     // T: per-triangle component ID for picking
	PanelID       []uint32     // T: per-triangle aero panel ID
	BBox          math3d.BBox3
}

const defaultSmoothCreaseAngleDeg = 42.0

// High-bit panel flags stored in MeshBuffer.PanelID (bits 0..15 remain the
// 16-bit pick panel index masked by pick.EncodePickID).
const (
	// Sub-surface CAD shade variant (bits 24..26, 0..7) and highlight flag (bit 27)
	// for articulated sub-assemblies tagged with PanelFlagControlSurface.
	PanelSubSurfaceShift uint32 = 24
	PanelSubSurfaceMask  uint32 = 0x7 << PanelSubSurfaceShift
	PanelFlagSubSelected uint32 = 1 << 27

	PanelFlagCockpitInterior uint32 = 1 << 29
	PanelFlagControlSurface  uint32 = 1 << 30
	PanelFlagHingeGroove     uint32 = 1 << 31
)

// TriangleCount returns the number of triangles in the mesh.
func (m *MeshBuffer) TriangleCount() int {
	if m == nil {
		return 0
	}
	return len(m.Indices) / 3
}

// ComputeBBox recomputes the axis-aligned bounding box from Positions.
func (m *MeshBuffer) ComputeBBox() {
	b := math3d.EmptyBBox3()
	for i := 0; i+2 < len(m.Positions); i += 3 {
		b.Expand(math3d.Vec3{
			X: float64(m.Positions[i]),
			Y: float64(m.Positions[i+1]),
			Z: float64(m.Positions[i+2]),
		})
	}
	m.BBox = b
}

type smoothVertKey32 struct {
	comp    uint32
	x, y, z int32
}

type smoothVertSlot struct {
	key     smoothVertKey32
	idPlus1 uint32 // 0 = empty, otherwise vertex ID + 1
}

type smoothVertTable struct {
	slots []smoothVertSlot
	head  []int32
	mask  uint64
}

func nextSmoothPow2(n int) int {
	p := 64
	for p < n {
		p <<= 1
	}
	return p
}

func newSmoothVertTable(triCount int) smoothVertTable {
	// Closed meshes have ~triCount/2 unique welded vertices; size to nextPow2(triCount*2)
	// for ~0.25 load factor so linear probing averages ~1.1 steps.
	sz := nextSmoothPow2(triCount * 2)
	return smoothVertTable{
		slots: make([]smoothVertSlot, sz),
		head:  make([]int32, 0, triCount/2+64),
		mask:  uint64(sz - 1),
	}
}

func hashSmoothKey32(k smoothVertKey32) uint64 {
	h := uint64(k.comp)*0x9E3779B185EBCA87 ^
		uint64(uint32(k.x))*0xC2B2AE3D27D4EB4F ^
		uint64(uint32(k.y))*0x165667B19E3779F9 ^
		uint64(uint32(k.z))*0x85EBCA77C2B2AE63
	return h ^ (h >> 32)
}

func (t *smoothVertTable) grow() {
	old := t.slots
	newSz := len(old) * 2
	slots := make([]smoothVertSlot, newSz)
	mask := uint64(newSz - 1)
	for i := range old {
		s := old[i]
		if s.idPlus1 == 0 {
			continue
		}
		p := hashSmoothKey32(s.key) & mask
		for slots[p].idPlus1 != 0 {
			p = (p + 1) & mask
		}
		slots[p] = s
	}
	t.slots = slots
	t.mask = mask
}

func (t *smoothVertTable) intern(k smoothVertKey32) uint32 {
	slots := t.slots
	mask := t.mask
	p := hashSmoothKey32(k) & mask
	for {
		s := &slots[p]
		if s.idPlus1 == 0 {
			id := uint32(len(t.head))
			s.key = k
			s.idPlus1 = id + 1
			t.head = append(t.head, 0)
			if len(t.head)*10 >= len(slots)*7 {
				t.grow()
			}
			return id
		}
		if s.key == k {
			return s.idPlus1 - 1
		}
		p = (p + 1) & mask
	}
}

func quantizeCoord32(v float32) int32 {
	f := float64(v)
	if !(f > -2e5 && f < 2e5) {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		if f >= 2e5 {
			return math.MaxInt32
		}
		return math.MinInt32
	}
	return int32(math.Round(f * 1e4))
}

func fallbackTriNormal(m *MeshBuffer, vIdx uint32) [3]float64 {
	base := int(vIdx) * 3
	if base >= 0 && base+2 < len(m.Normals) {
		nx, ny, nz := float64(m.Normals[base]), float64(m.Normals[base+1]), float64(m.Normals[base+2])
		l := math.Sqrt(nx*nx + ny*ny + nz*nz)
		if l > 1e-12 && !math.IsNaN(l) && !math.IsInf(l, 0) {
			return [3]float64{nx / l, ny / l, nz / l}
		}
	}
	return [3]float64{0, 0, 1}
}

// ComputeSmoothNormals computes area-weighted auto-smooth vertex normals with
// crease splitting at creaseAngleDeg (typically 42 deg). Incident triangles on
// the same ComponentID whose face normals have dot >= cos(creaseAngleDeg) are
// averaged by face area; sharper edges remain crisp. Results are stored in
// SmoothNormals (3 unit normals per triangle) and also mirrored into Normals
// when vertices are not shared across triangles.
func (m *MeshBuffer) ComputeSmoothNormals(creaseAngleDeg float64) {
	if m == nil {
		return
	}
	triCount := m.TriangleCount()
	if triCount == 0 {
		m.SmoothNormals = nil
		return
	}

	if math.IsNaN(creaseAngleDeg) || creaseAngleDeg < 0 {
		creaseAngleDeg = 0
	} else if creaseAngleDeg > 180 {
		creaseAngleDeg = 180
	}
	cosCrease := math.Cos(creaseAngleDeg * math.Pi / 180.0)

	pos := m.Positions
	indices := m.Indices
	compIDs := m.ComponentID
	normals := m.Normals
	nPos := len(pos)
	nVerts := nPos / 3
	canUpdateFlat := len(normals) == nPos && nVerts > 0
	var seenVert []bool
	if canUpdateFlat {
		seenVert = make([]bool, nVerts)
	}

	nCorners := triCount * 3
	triUnitN := make([][3]float64, triCount)
	triWeightedN := make([][3]float64, triCount)
	triDegenerate := make([]bool, triCount)
	cornerVID := make([]uint32, nCorners)
	next := make([]int32, nCorners)
	vt := newSmoothVertTable(triCount)

	for t := 0; t < triCount; t++ {
		t3 := t * 3
		i0, i1, i2 := indices[t3], indices[t3+1], indices[t3+2]
		var comp uint32
		if t < len(compIDs) {
			comp = compIDs[t]
		}

		if canUpdateFlat {
			if int(i0) >= nVerts || seenVert[i0] {
				canUpdateFlat = false
			} else {
				seenVert[i0] = true
				if int(i1) >= nVerts || seenVert[i1] {
					canUpdateFlat = false
				} else {
					seenVert[i1] = true
					if int(i2) >= nVerts || seenVert[i2] {
						canUpdateFlat = false
					} else {
						seenVert[i2] = true
					}
				}
			}
		}

		b0, b1, b2 := int(i0)*3, int(i1)*3, int(i2)*3
		if b0+2 >= nPos || b1+2 >= nPos || b2+2 >= nPos {
			triUnitN[t] = fallbackTriNormal(m, i0)
			triDegenerate[t] = true
			continue
		}

		p0x, p0y, p0z := float64(pos[b0]), float64(pos[b0+1]), float64(pos[b0+2])
		e1x, e1y, e1z := float64(pos[b1])-p0x, float64(pos[b1+1])-p0y, float64(pos[b1+2])-p0z
		e2x, e2y, e2z := float64(pos[b2])-p0x, float64(pos[b2+1])-p0y, float64(pos[b2+2])-p0z

		cx := e1y*e2z - e1z*e2y
		cy := e1z*e2x - e1x*e2z
		cz := e1x*e2y - e1y*e2x
		cLen := math.Sqrt(cx*cx + cy*cy + cz*cz)
		if cLen > 1e-12 && !math.IsInf(cLen, 0) {
			invLen := 1.0 / cLen
			triUnitN[t] = [3]float64{cx * invLen, cy * invLen, cz * invLen}
			triWeightedN[t] = [3]float64{cx, cy, cz}
		} else {
			triUnitN[t] = fallbackTriNormal(m, i0)
			triDegenerate[t] = true
		}

		vid0 := vt.intern(smoothVertKey32{
			comp: comp,
			x:    quantizeCoord32(pos[b0]),
			y:    quantizeCoord32(pos[b0+1]),
			z:    quantizeCoord32(pos[b0+2]),
		})
		cornerVID[t3] = vid0
		next[t3] = vt.head[vid0]
		vt.head[vid0] = int32(t3 + 1)

		vid1 := vt.intern(smoothVertKey32{
			comp: comp,
			x:    quantizeCoord32(pos[b1]),
			y:    quantizeCoord32(pos[b1+1]),
			z:    quantizeCoord32(pos[b1+2]),
		})
		cornerVID[t3+1] = vid1
		next[t3+1] = vt.head[vid1]
		vt.head[vid1] = int32(t3 + 2)

		vid2 := vt.intern(smoothVertKey32{
			comp: comp,
			x:    quantizeCoord32(pos[b2]),
			y:    quantizeCoord32(pos[b2+1]),
			z:    quantizeCoord32(pos[b2+2]),
		})
		cornerVID[t3+2] = vid2
		next[t3+2] = vt.head[vid2]
		vt.head[vid2] = int32(t3 + 3)
	}

	if cap(m.SmoothNormals) >= nCorners {
		m.SmoothNormals = m.SmoothNormals[:nCorners]
	} else {
		m.SmoothNormals = make([][3]float32, nCorners)
	}
	smoothNormals := m.SmoothNormals
	head := vt.head

	for t := 0; t < triCount; t++ {
		uN := triUnitN[t]
		tDegen := triDegenerate[t]
		t3 := t * 3
		for k := 0; k < 3; k++ {
			cIdx := t3 + k
			var accX, accY, accZ float64
			for e := head[cornerVID[cIdx]]; e != 0; e = next[e-1] {
				nt := (e - 1) / 3
				if triDegenerate[nt] {
					continue
				}
				nU := triUnitN[nt]
				dot := uN[0]*nU[0] + uN[1]*nU[1] + uN[2]*nU[2]
				if (tDegen && dot >= 0) || (!tDegen && dot >= cosCrease) {
					wN := triWeightedN[nt]
					accX += wN[0]
					accY += wN[1]
					accZ += wN[2]
				}
			}

			accLen := math.Sqrt(accX*accX + accY*accY + accZ*accZ)
			var out [3]float32
			if accLen > 1e-12 && !math.IsInf(accLen, 0) {
				invAcc := 1.0 / accLen
				out = [3]float32{float32(accX * invAcc), float32(accY * invAcc), float32(accZ * invAcc)}
			} else {
				out = [3]float32{float32(uN[0]), float32(uN[1]), float32(uN[2])}
			}
			smoothNormals[cIdx] = out
			if canUpdateFlat {
				vb := indices[cIdx] * 3
				normals[vb] = out[0]
				normals[vb+1] = out[1]
				normals[vb+2] = out[2]
			}
		}
	}
}

// AeroOverlay holds per-vertex or per-panel scalar values mapped via a colormap.
type AeroOverlay struct {
	ProvenanceHash string
	Channel        ScalarChannel
	Values         []float32 // len == N (vertex) or T (triangle)
	PerPanel       bool
	MinVal, MaxVal float32
	VulkanSSBO     uintptr // Optional zero-readback GPU compute SSBO handle
}

// StreamlineSet stores 3D streamlines or vortex wake filaments in CSR layout.
type StreamlineSet struct {
	Points  []float32 // 3*P
	Scalars []float32 // P
	Offsets []uint32  // L+1
}

// VortexSheet stores trailing wake quads and 3D spanwise lift curtains.
type VortexSheet struct {
	Positions []float32 // 3*N
	Gamma     []float32 // N
	Quads     []uint32  // 4*Q
}

// MachCone represents an analytical supersonic Mach cone (mu = asin(1/M)).
type MachCone struct {
	Apex      [3]float32 // CAD frame meters
	Axis      [3]float32 // Unit downstream direction (+X aft in zero-alpha cruise)
	HalfAngle float32    // radians: asin(1/M)
	Length    float32    // meters
}

// MarkerKind classifies engineering reference markers rendered in the 3D viewport.
type MarkerKind uint8

const (
	MarkerCG MarkerKind = iota
	MarkerNP
	MarkerAC
	MarkerCP
	MarkerDFMViolation
)

// Marker represents an annotated 3D aerospace reference point (CG, NP, AC, DFM).
type Marker struct {
	Kind     MarkerKind
	Label    string
	Position math3d.Vec3
	Color    color.RGBA
}

// GizmoMode selects the active 3D manipulator tool (translate vs scale).
type GizmoMode uint8

const (
	GizmoTranslate GizmoMode = iota
	GizmoScale
	GizmoRotate
)

// GizmoState configures an interactive 3D XYZ gizmo rendered on top
// of the scene for direct CAD component manipulation.
type GizmoState struct {
	Visible    bool
	Origin     math3d.Vec3
	Scale      float64 // Axis length in CAD meters (auto-scaled if <= 0)
	ActiveAxis int     // -1 = none, 0 = X, 1 = Y, 2 = Z
	Mode       GizmoMode
}

// MovingPartMesh represents an articulated aircraft sub-assembly (landing gear,
// flaps, ailerons, rudder, canopy, TVC nozzle, speedbrake) or internal/external
// hardware subsystem rendered with role-aware industrial shading.
type MovingPartMesh struct {
	Mesh      *MeshBuffer
	Role      string
	Deflected bool
	Color     color.RGBA
	External  bool // True for external hardware stores/pylons/nacelles visible outside X-Ray mode
}

// Scene is an immutable snapshot passed to any 3D renderer backend.
type Scene struct {
	Primary             *MeshBuffer
	Ghost               *MeshBuffer // Optional AI-proposed revision overlay
	MovingParts         []MovingPartMesh
	HardwareParts       []MovingPartMesh // Internal & external 3D hardware cutaway assemblies
	Gizmo               *GizmoState
	StationLoops        [][]math3d.Vec3 // All station cross-section loops of selected fuselage (subtle purple)
	ActiveLoop          []math3d.Vec3   // Selected fuselage cross-section loop highlighted in 3D (bright magenta)
	ControlPoints       []math3d.Vec3   // Active wing LE/TE root & tip handle points
	Aero                *AeroOverlay
	Streamlines         *StreamlineSet
	VortexSheet         *VortexSheet
	MachCones           []MachCone
	Markers             []Marker
	SelectedComp        uint32
	SelectedComps       map[uint32]bool    // Optional multi-selection set of 1-based component (or >=1000 hardware) IDs
	FocusCompID         uint32             // Active 1-based component (or >=1000 hardware) ID isolated by Part Focus
	FocusSymCompID      uint32             // Optional symmetric twin hardware component ID when focusing symmetric hardware
	FocusHardwareID     string             // Active hardware item ID isolated by Part Focus
	FocusDimAlpha       float32            // Non-focused ghost opacity (1.0 = normal, 0.08 = softly ghosted)
	Livery              *livery.LiverySpec // Optional exterior materials, paint scheme & decals
	CompNames           map[uint32]string  // Optional componentID -> role/name map for livery lookup
	FailingComponentIDs []string           // Optional buildability-failing component IDs to tint crimson (#DC2626)
	FailingComps        map[uint32]bool    // Optional pre-resolved 1-based ComponentID set for failing parts
}

// ResolvedFailingComps returns the union of pre-resolved FailingComps with
// FailingComponentIDs matched case-insensitively against CompNames.
func (s *Scene) ResolvedFailingComps() map[uint32]bool {
	if s == nil || (len(s.FailingComps) == 0 && len(s.FailingComponentIDs) == 0) {
		return nil
	}
	out := make(map[uint32]bool, len(s.FailingComps)+len(s.FailingComponentIDs))
	for id, ok := range s.FailingComps {
		if ok {
			out[id] = true
		}
	}
	if len(s.FailingComponentIDs) > 0 && len(s.CompNames) > 0 {
		want := make(map[string]struct{}, len(s.FailingComponentIDs))
		for _, id := range s.FailingComponentIDs {
			norm := strings.ToLower(strings.TrimSpace(id))
			if norm != "" {
				want[norm] = struct{}{}
			}
		}
		for compID, name := range s.CompNames {
			norm := strings.ToLower(strings.TrimSpace(name))
			if _, ok := want[norm]; ok {
				out[compID] = true
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// IsComponentSelected reports whether compID is currently selected via either
// SelectedComp or the multi-select SelectedComps set.
func (s *Scene) IsComponentSelected(compID uint32) bool {
	if s == nil || compID == 0 {
		return false
	}
	if s.SelectedComp == compID {
		return true
	}
	return len(s.SelectedComps) > 0 && s.SelectedComps[compID]
}

func fnv1aUint32(h uint64, v uint32) uint64 {
	const prime64 = 1099511628211
	h ^= uint64(v & 0xff)
	h *= prime64
	h ^= uint64((v >> 8) & 0xff)
	h *= prime64
	h ^= uint64((v >> 16) & 0xff)
	h *= prime64
	h ^= uint64((v >> 24) & 0xff)
	h *= prime64
	return h
}

// SelectedCompsFingerprint returns a deterministic, order-independent 64-bit
// hash of SelectedComp union SelectedComps (0 when nothing is selected).
func (s *Scene) SelectedCompsFingerprint() uint64 {
	if s == nil {
		return 0
	}
	const offset64 = 14695981039346656037
	if len(s.SelectedComps) == 0 {
		if s.SelectedComp == 0 {
			return 0
		}
		h := fnv1aUint32(offset64, s.SelectedComp)
		if h == 0 {
			return 1
		}
		return h
	}
	ids := make([]uint32, 0, len(s.SelectedComps)+1)
	hasSingle := false
	for id, ok := range s.SelectedComps {
		if !ok || id == 0 {
			continue
		}
		if id == s.SelectedComp {
			hasSingle = true
		}
		ids = append(ids, id)
	}
	if s.SelectedComp != 0 && !hasSingle {
		ids = append(ids, s.SelectedComp)
	}
	if len(ids) == 0 {
		return 0
	}
	slices.Sort(ids)
	h := uint64(offset64)
	for _, id := range ids {
		h = fnv1aUint32(h, id)
	}
	if h == 0 {
		return 1
	}
	return h
}
