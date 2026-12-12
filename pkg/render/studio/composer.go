package studio

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"sort"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
)

// CutawayPlane defines a 3D clipping half-space: points with (P - Origin).Dot(Normal) >= 0 are kept.
type CutawayPlane struct {
	Origin  math3d.Vec3
	Normal  math3d.Vec3
	Enabled bool
}

// ComposeOptions configures non-destructive scene composition (cutaway, decals, gizmo, markers).
type ComposeOptions struct {
	Cutaway       *CutawayPlane
	Gizmo         *scene.GizmoState
	Decals        []livery.DecalSpec
	Markers       []scene.Marker
	FailingComps  map[uint32]bool
	FocusCompID   uint32
	FocusDimAlpha float32
}

// ComposeScene produces a non-destructive composed snapshot of base with optional
// cutaway plane clipping, gizmo attachment (auto-scaled), merged decals, and markers.
func ComposeScene(base *scene.Scene, opts ComposeOptions) *scene.Scene {
	if base == nil {
		return &scene.Scene{}
	}
	out := *base

	if opts.Cutaway != nil && opts.Cutaway.Enabled && opts.Cutaway.Normal.NormSq() > 1e-12 {
		if base.Primary != nil {
			out.Primary = ClipMeshByPlane(base.Primary, *opts.Cutaway)
		}
	}

	if len(opts.Decals) > 0 {
		var liv livery.LiverySpec
		if base.Livery != nil {
			liv = base.Livery.Clone()
		}
		liv.Decals = append(liv.Decals, opts.Decals...)
		out.Livery = &liv
	}

	if len(opts.Markers) > 0 {
		merged := make([]scene.Marker, 0, len(base.Markers)+len(opts.Markers))
		merged = append(merged, base.Markers...)
		merged = append(merged, opts.Markers...)
		out.Markers = merged
	}

	if len(opts.FailingComps) > 0 {
		merged := make(map[uint32]bool, len(base.FailingComps)+len(opts.FailingComps))
		for k, v := range base.FailingComps {
			merged[k] = v
		}
		for k, v := range opts.FailingComps {
			merged[k] = v
		}
		out.FailingComps = merged
	}

	if opts.FocusCompID != 0 {
		out.FocusCompID = opts.FocusCompID
		if opts.FocusDimAlpha > 0 {
			out.FocusDimAlpha = opts.FocusDimAlpha
		} else {
			out.FocusDimAlpha = 0.12
		}
	}

	if opts.Gizmo != nil {
		g := *opts.Gizmo
		if g.Scale <= 0 {
			bb := SceneBounds(&out)
			if !bb.IsEmpty() {
				g.Scale = math.Max(0.25, 0.12*bb.Size().Norm())
			} else {
				g.Scale = 1.0
			}
		}
		out.Gizmo = &g
	}
	return &out
}

// ClipMeshByPlane clips triangles in mb against plane, keeping geometry on the
// positive half-space (P - Origin).Dot(Normal) >= 0 and subdividing straddling triangles.
func ClipMeshByPlane(mb *scene.MeshBuffer, plane CutawayPlane) *scene.MeshBuffer {
	if mb == nil || mb.TriangleCount() == 0 || plane.Normal.NormSq() < 1e-12 {
		return mb
	}
	nPlane := plane.Normal.Normalized()
	out := &scene.MeshBuffer{
		RevisionID:  mb.RevisionID,
		Positions:   make([]float32, 0, len(mb.Positions)),
		Normals:     make([]float32, 0, len(mb.Normals)),
		Indices:     make([]uint32, 0, len(mb.Indices)),
		ComponentID: make([]uint32, 0, len(mb.ComponentID)),
		PanelID:     make([]uint32, 0, len(mb.PanelID)),
		BBox:        math3d.EmptyBBox3(),
	}

	nVerts := len(mb.Positions) / 3
	nTris := mb.TriangleCount()
	readPos := func(vi int) math3d.Vec3 {
		return math3d.Vec3{
			X: float64(mb.Positions[vi*3]),
			Y: float64(mb.Positions[vi*3+1]),
			Z: float64(mb.Positions[vi*3+2]),
		}
	}
	readNorm := func(vi int) math3d.Vec3 {
		if vi*3+2 >= len(mb.Normals) {
			return math3d.Vec3{Z: 1}
		}
		return math3d.Vec3{
			X: float64(mb.Normals[vi*3]),
			Y: float64(mb.Normals[vi*3+1]),
			Z: float64(mb.Normals[vi*3+2]),
		}
	}

	emitTri := func(a, b, c, na, nb, nc math3d.Vec3, compID, panelID uint32) {
		base := uint32(len(out.Positions) / 3)
		for _, p := range []math3d.Vec3{a, b, c} {
			out.Positions = append(out.Positions, float32(p.X), float32(p.Y), float32(p.Z))
			out.BBox.Expand(p)
		}
		for _, n := range []math3d.Vec3{na, nb, nc} {
			out.Normals = append(out.Normals, float32(n.X), float32(n.Y), float32(n.Z))
		}
		out.Indices = append(out.Indices, base, base+1, base+2)
		out.ComponentID = append(out.ComponentID, compID)
		out.PanelID = append(out.PanelID, panelID)
	}

	type clipVert struct {
		p math3d.Vec3
		n math3d.Vec3
		d float64
	}
	interp := func(a, b clipVert) clipVert {
		t := a.d / (a.d - b.d)
		return clipVert{
			p: a.p.Lerp(b.p, t),
			n: a.n.Lerp(b.n, t).Normalized(),
			d: 0,
		}
	}

	for t := 0; t < nTris; t++ {
		i0, i1, i2 := int(mb.Indices[t*3]), int(mb.Indices[t*3+1]), int(mb.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		var compID, panelID uint32
		if t < len(mb.ComponentID) {
			compID = mb.ComponentID[t]
		}
		if t < len(mb.PanelID) {
			panelID = mb.PanelID[t]
		}
		vs := [3]clipVert{
			{p: readPos(i0), n: readNorm(i0)},
			{p: readPos(i1), n: readNorm(i1)},
			{p: readPos(i2), n: readNorm(i2)},
		}
		var inside, outside []clipVert
		for k := 0; k < 3; k++ {
			vs[k].d = vs[k].p.Sub(plane.Origin).Dot(nPlane)
			if vs[k].d >= 0 {
				inside = append(inside, vs[k])
			} else {
				outside = append(outside, vs[k])
			}
		}
		switch len(inside) {
		case 3:
			emitTri(vs[0].p, vs[1].p, vs[2].p, vs[0].n, vs[1].n, vs[2].n, compID, panelID)
		case 1:
			pAB := interp(inside[0], outside[0])
			pAC := interp(inside[0], outside[1])
			emitTri(inside[0].p, pAB.p, pAC.p, inside[0].n, pAB.n, pAC.n, compID, panelID)
		case 2:
			pAC := interp(inside[0], outside[0])
			pBC := interp(inside[1], outside[0])
			emitTri(inside[0].p, inside[1].p, pBC.p, inside[0].n, inside[1].n, pBC.n, compID, panelID)
			emitTri(inside[0].p, pBC.p, pAC.p, inside[0].n, pBC.n, pAC.n, compID, panelID)
		}
	}
	return out
}

// SceneBounds computes the combined finite bounding box across Primary, MovingParts, and HardwareParts.
func SceneBounds(sc *scene.Scene) math3d.BBox3 {
	b := math3d.EmptyBBox3()
	expandMesh := func(mb *scene.MeshBuffer) {
		if mb == nil {
			return
		}
		if !mb.BBox.IsEmpty() && vecFinite(mb.BBox.Min) && vecFinite(mb.BBox.Max) {
			b.Expand(mb.BBox.Min)
			b.Expand(mb.BBox.Max)
			return
		}
		mbBB := computeMeshBBox(mb)
		if !mbBB.IsEmpty() {
			b.Expand(mbBB.Min)
			b.Expand(mbBB.Max)
		}
	}
	if sc == nil {
		return b
	}
	expandMesh(sc.Primary)
	for _, mp := range sc.MovingParts {
		expandMesh(mp.Mesh)
	}
	for _, hp := range sc.HardwareParts {
		expandMesh(hp.Mesh)
	}
	return b
}

func computeMeshBBox(mb *scene.MeshBuffer) math3d.BBox3 {
	b := math3d.EmptyBBox3()
	if mb == nil {
		return b
	}
	for i := 0; i+2 < len(mb.Positions); i += 3 {
		v := math3d.Vec3{
			X: float64(mb.Positions[i]),
			Y: float64(mb.Positions[i+1]),
			Z: float64(mb.Positions[i+2]),
		}
		if vecFinite(v) {
			b.Expand(v)
		}
	}
	return b
}

func vecFinite(v math3d.Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) &&
		!math.IsNaN(v.Y) && !math.IsInf(v.Y, 0) &&
		!math.IsNaN(v.Z) && !math.IsInf(v.Z, 0)
}

type quantKey struct{ x, y, z int64 }

type objMaterialGroup struct {
	verts [][3]float64
	index map[quantKey]int
	faces [][3]int
}

func newOBJMaterialGroup() *objMaterialGroup {
	return &objMaterialGroup{
		verts: make([][3]float64, 0, 256),
		index: make(map[quantKey]int, 256),
		faces: make([][3]int, 0, 256),
	}
}

func (g *objMaterialGroup) addTri(p0, p1, p2 math3d.Vec3) bool {
	if !vecFinite(p0) || !vecFinite(p1) || !vecFinite(p2) {
		return false
	}
	area2 := p1.Sub(p0).Cross(p2.Sub(p0)).Norm()
	if math.IsNaN(area2) || math.IsInf(area2, 0) || area2 < 1e-12 {
		return false
	}
	i0, i1, i2 := g.internVertex(p0), g.internVertex(p1), g.internVertex(p2)
	if i0 == i1 || i1 == i2 || i2 == i0 {
		return false
	}
	g.faces = append(g.faces, [3]int{i0, i1, i2})
	return true
}

func (g *objMaterialGroup) internVertex(p math3d.Vec3) int {
	const quantScale = 1e4
	k := quantKey{
		x: int64(math.Round(p.X * quantScale)),
		y: int64(math.Round(p.Y * quantScale)),
		z: int64(math.Round(p.Z * quantScale)),
	}
	if idx, ok := g.index[k]; ok {
		return idx
	}
	idx := len(g.verts)
	g.verts = append(g.verts, [3]float64{p.X, p.Y, p.Z})
	g.index[k] = idx
	return idx
}

// ExportSceneOBJ writes sc (Primary, MovingParts, and HardwareParts) as a
// multi-material Wavefront OBJ with welded finite vertices in CAD coordinates.
func ExportSceneOBJ(w io.Writer, sc *scene.Scene, xray bool) (triCount int, matNames []string, err error) {
	if w == nil {
		return 0, nil, fmt.Errorf("%w: nil writer", ErrInvalidOptions)
	}
	if sc == nil {
		return 0, nil, ErrEmptyScene
	}

	groups := make(map[string]*objMaterialGroup, 13)
	getGroup := func(mat string) *objMaterialGroup {
		g, ok := groups[mat]
		if !ok {
			g = newOBJMaterialGroup()
			groups[mat] = g
		}
		return g
	}

	failing := sc.ResolvedFailingComps()
	hasCanopy := HasCanopyComponent(sc.CompNames)
	if sc.Primary != nil && sc.Primary.TriangleCount() > 0 {
		bbox := sc.Primary.BBox
		if bbox.IsEmpty() {
			bbox = computeMeshBBox(sc.Primary)
		}
		exportMeshBuffer(sc.Primary, func(triIdx int, p0, p1, p2 math3d.Vec3) string {
			var compID uint32
			if triIdx < len(sc.Primary.ComponentID) {
				compID = sc.Primary.ComponentID[triIdx]
			}
			if failing != nil && failing[compID] {
				return MatClashCrimson
			}
			compName := ""
			if sc.CompNames != nil {
				compName = sc.CompNames[compID]
			}
			centroid := p0.Add(p1).Add(p2).Scale(1.0 / 3.0)
			normal := p1.Sub(p0).Cross(p2.Sub(p0)).Normalized()
			return ResolvePrimaryMaterial(sc.Livery, compName, centroid, normal, bbox, xray, hasCanopy)
		}, getGroup)
	}

	for _, mp := range sc.MovingParts {
		if mp.Mesh == nil || mp.Mesh.TriangleCount() == 0 {
			continue
		}
		mat := ResolveMovingPartMaterial(mp.Role, sc.Livery, xray)
		exportMeshBuffer(mp.Mesh, func(_ int, _, _, _ math3d.Vec3) string { return mat }, getGroup)
	}

	for _, hp := range sc.HardwareParts {
		if hp.Mesh == nil || hp.Mesh.TriangleCount() == 0 {
			continue
		}
		mat := ResolveHardwareMaterial(hp.Role)
		exportMeshBuffer(hp.Mesh, func(_ int, _, _, _ math3d.Vec3) string { return mat }, getGroup)
	}

	matNames = make([]string, 0, len(groups))
	for name, g := range groups {
		if len(g.faces) > 0 {
			matNames = append(matNames, name)
		}
	}
	sort.Strings(matNames)
	if len(matNames) == 0 {
		return 0, nil, ErrEmptyScene
	}

	bw := bufio.NewWriterSize(w, 64*1024)
	if _, err := bw.WriteString("# Gongjang-core Studio Multi-Material OBJ (CAD meters: +X aft, +Y right, +Z up)\n"); err != nil {
		return 0, nil, fmt.Errorf("write obj header: %w", err)
	}

	vertOffset := 1
	for _, name := range matNames {
		g := groups[name]
		if _, err := fmt.Fprintf(bw, "o %s\nusemtl %s\ns 1\n", name, name); err != nil {
			return 0, nil, fmt.Errorf("write obj group %s: %w", name, err)
		}
		for _, v := range g.verts {
			if _, err := fmt.Fprintf(bw, "v %.6f %.6f %.6f\n", v[0], v[1], v[2]); err != nil {
				return 0, nil, fmt.Errorf("write obj vertex: %w", err)
			}
		}
		for _, f := range g.faces {
			if _, err := fmt.Fprintf(bw, "f %d %d %d\n", f[0]+vertOffset, f[1]+vertOffset, f[2]+vertOffset); err != nil {
				return 0, nil, fmt.Errorf("write obj face: %w", err)
			}
		}
		vertOffset += len(g.verts)
		triCount += len(g.faces)
	}
	if err := bw.Flush(); err != nil {
		return 0, nil, fmt.Errorf("flush obj: %w", err)
	}
	return triCount, matNames, nil
}

func exportMeshBuffer(
	mb *scene.MeshBuffer,
	matFn func(triIdx int, p0, p1, p2 math3d.Vec3) string,
	getGroup func(string) *objMaterialGroup,
) {
	nVerts := len(mb.Positions) / 3
	nTris := len(mb.Indices) / 3
	for t := 0; t < nTris; t++ {
		i0, i1, i2 := int(mb.Indices[t*3]), int(mb.Indices[t*3+1]), int(mb.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		p0 := math3d.Vec3{X: float64(mb.Positions[i0*3]), Y: float64(mb.Positions[i0*3+1]), Z: float64(mb.Positions[i0*3+2])}
		p1 := math3d.Vec3{X: float64(mb.Positions[i1*3]), Y: float64(mb.Positions[i1*3+1]), Z: float64(mb.Positions[i1*3+2])}
		p2 := math3d.Vec3{X: float64(mb.Positions[i2*3]), Y: float64(mb.Positions[i2*3+1]), Z: float64(mb.Positions[i2*3+2])}
		getGroup(matFn(t, p0, p1, p2)).addTri(p0, p1, p2)
	}
}
