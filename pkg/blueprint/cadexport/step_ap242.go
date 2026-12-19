// Package cadexport implements pure-Go manufacturing CAD exporters:
// STEP AP242 Ed.3 (ISO 10303-21 / 10303-242) with ASME Y14.41 semantic PMI,
// IGES 5.3 NURBS, binary STL, Wavefront OBJ, 3MF, and 2D CNC DXF.
package cadexport

import (
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Triangle is a single oriented 3D facet in millimeters.
type Triangle struct {
	N, A, B, C math3d.Vec3
}

// NURBSSurface represents a general (K1+1)x(K2+1) rational B-spline surface in millimeters.
// ControlPoints is indexed as [u][v] where 0 <= u <= K1 and 0 <= v <= K2.
// When Weights is omitted, uniform weights of 1.0 (polynomial surface) are emitted.
// When KnotsU or KnotsV is omitted, clamped uniform knots on [0, 1] are synthesized.
type NURBSSurface struct {
	Label         string          `json:"label,omitempty"`
	DegreeU       int             `json:"degree_u"`
	DegreeV       int             `json:"degree_v"`
	ClosedU       bool            `json:"closed_u,omitempty"`
	ClosedV       bool            `json:"closed_v,omitempty"`
	PeriodicU     bool            `json:"periodic_u,omitempty"`
	PeriodicV     bool            `json:"periodic_v,omitempty"`
	KnotsU        []float64       `json:"knots_u,omitempty"`
	KnotsV        []float64       `json:"knots_v,omitempty"`
	Weights       [][]float64     `json:"weights,omitempty"`
	ControlPoints [][]math3d.Vec3 `json:"control_points"`
}

// AssemblyPart represents one manufacturable part in a CAD Assembly.
type AssemblyPart struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	MaterialSpec  string            `json:"material_spec,omitempty"`
	Material      string            `json:"material,omitempty"`
	ColorRGB      [3]float64        `json:"color_rgb,omitempty"`
	HasColor      bool              `json:"has_color,omitempty"`
	ControlNet    [2][4]math3d.Vec3 `json:"control_net"` // 2x4 NURBS surface control points [mm]
	HasNURBS      bool              `json:"has_nurbs"`
	NURBSSurfaces []NURBSSurface    `json:"nurbs_surfaces,omitempty"`
	Triangles     []Triangle        `json:"triangles,omitempty"`
	Contours2D    [][]math3d.Vec2   `json:"contours_2d,omitempty"`
}

// Assembly is a domain-agnostic CAD assembly ready for multi-format export.
type Assembly struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Revision     string         `json:"revision"`
	MaterialSpec string         `json:"material_spec"`
	ProfileTolMM float64        `json:"profile_tol_mm"`
	Parts        []AssemblyPart `json:"parts"`
}

// STEPExportMode selects how ExportSTEPAP242 emits geometry for parts that carry
// both watertight triangle meshes and NURBS surface patches.
type STEPExportMode int

const (
	// SolidBRepDFM (zero-value default) emits closed MANIFOLD_SOLID_BREP solids
	// from triangle meshes even when NURBS patches are also present on a part.
	SolidBRepDFM STEPExportMode = iota
	// NURBSPatches emits B_SPLINE_SURFACE_WITH_KNOTS surface models whenever a
	// part provides NURBS patches, falling back to triangle B-Rep otherwise.
	NURBSPatches
)

// String returns the canonical name of the STEP export mode.
func (m STEPExportMode) String() string {
	switch m {
	case NURBSPatches:
		return "NURBSPatches"
	default:
		return "SolidBRepDFM"
	}
}

// STEPPMIOptions controls semantic PMI, export mode, and structural assembly inclusion in STEP AP242.
type STEPPMIOptions struct {
	IncludePMI               bool
	IncludeInternalStructure bool
	ProvenanceHash           string
	Mode                     STEPExportMode
}

const (
	stepVertexQuant   = 1e5  // 1e-5 mm vertex weld tolerance
	stepMinTriAreaMM2 = 1e-8 // degenerate triangle filter threshold [mm^2]
	stepMaxPoolCap    = 2 << 20
)

var stepChunkPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 64<<10)
		return &b
	},
}

func getStepChunkBuf(capHint int) *[]byte {
	bp := stepChunkPool.Get().(*[]byte)
	if cap(*bp) < capHint {
		*bp = make([]byte, 0, capHint)
	} else {
		*bp = (*bp)[:0]
	}
	return bp
}

func putStepChunkBuf(bp *[]byte) {
	if cap(*bp) <= stepMaxPoolCap {
		*bp = (*bp)[:0]
		stepChunkPool.Put(bp)
	}
}

func stepString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\r' || c == '\n' || c < 0x20 || c >= 0x7f {
			continue
		}
		if c == '\'' {
			b.WriteString("''")
			continue
		}
		if c == '\\' {
			b.WriteString(`\\`)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func stepCleanFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) < 1e-15 {
		return 0
	}
	return v
}

type stepWriter struct {
	buf    []byte
	nextID int
}

func newStepWriter(capHint int) *stepWriter {
	if capHint < 4096 {
		capHint = 4096
	}
	return &stepWriter{
		buf:    make([]byte, 0, capHint),
		nextID: 10,
	}
}

func (w *stepWriter) alloc() int {
	id := w.nextID
	w.nextID += 10
	return id
}

func (w *stepWriter) appendRef(id int) {
	w.buf = append(w.buf, '#')
	w.buf = strconv.AppendInt(w.buf, int64(id), 10)
}

func (w *stepWriter) appendFloat(v float64, prec int) {
	w.buf = strconv.AppendFloat(w.buf, stepCleanFloat(v), 'f', prec, 64)
}

func (w *stepWriter) emitPoint(name string, p math3d.Vec3) int {
	id := w.alloc()
	w.appendRef(id)
	w.buf = append(w.buf, "=CARTESIAN_POINT('"...)
	w.buf = append(w.buf, name...)
	w.buf = append(w.buf, "',("...)
	w.appendFloat(p.X, 12)
	w.buf = append(w.buf, ',')
	w.appendFloat(p.Y, 12)
	w.buf = append(w.buf, ',')
	w.appendFloat(p.Z, 12)
	w.buf = append(w.buf, "));\n"...)
	return id
}

func (w *stepWriter) emitDirection(name string, d math3d.Vec3) int {
	id := w.alloc()
	w.appendRef(id)
	w.buf = append(w.buf, "=DIRECTION('"...)
	w.buf = append(w.buf, name...)
	w.buf = append(w.buf, "',("...)
	w.appendFloat(d.X, 15)
	w.buf = append(w.buf, ',')
	w.appendFloat(d.Y, 15)
	w.buf = append(w.buf, ',')
	w.appendFloat(d.Z, 15)
	w.buf = append(w.buf, "));\n"...)
	return id
}

func (w *stepWriter) emitLineEdge(vStart, vEnd, ptStart int, pStart, pEnd math3d.Vec3) int {
	dir := pEnd.Sub(pStart).Normalized()
	if dir.NormSq() == 0 {
		dir = math3d.Vec3{X: 1}
	}
	dirID := w.emitDirection("", dir)

	vecID := w.alloc()
	w.appendRef(vecID)
	w.buf = append(w.buf, "=VECTOR('',"...)
	w.appendRef(dirID)
	w.buf = append(w.buf, ",1.);\n"...)

	lineID := w.alloc()
	w.appendRef(lineID)
	w.buf = append(w.buf, "=LINE('',"...)
	w.appendRef(ptStart)
	w.buf = append(w.buf, ',')
	w.appendRef(vecID)
	w.buf = append(w.buf, ");\n"...)

	edgeID := w.alloc()
	w.appendRef(edgeID)
	w.buf = append(w.buf, "=EDGE_CURVE('',"...)
	w.appendRef(vStart)
	w.buf = append(w.buf, ',')
	w.appendRef(vEnd)
	w.buf = append(w.buf, ',')
	w.appendRef(lineID)
	w.buf = append(w.buf, ",.T.);\n"...)
	return edgeID
}

func (w *stepWriter) emitOrientedEdge(i, j, edgeID int) int {
	oeID := w.alloc()
	w.appendRef(oeID)
	w.buf = append(w.buf, "=ORIENTED_EDGE('',*,*,"...)
	w.appendRef(edgeID)
	if i > j {
		w.buf = append(w.buf, ",.F.);\n"...)
	} else {
		w.buf = append(w.buf, ",.T.);\n"...)
	}
	return oeID
}

type quantVertexKey struct {
	x, y, z int64
}

func makeQuantVertexKey(p math3d.Vec3) quantVertexKey {
	return quantVertexKey{
		x: int64(math.Round(p.X * stepVertexQuant)),
		y: int64(math.Round(p.Y * stepVertexQuant)),
		z: int64(math.Round(p.Z * stepVertexQuant)),
	}
}

type undirectedEdgeKey struct {
	u, v int
}

func makeUndirectedEdgeKey(a, b int) undirectedEdgeKey {
	if a < b {
		return undirectedEdgeKey{u: a, v: b}
	}
	return undirectedEdgeKey{u: b, v: a}
}

func packUndirectedEdgeKey(a, b int) uint64 {
	if a < b {
		return uint64(uint32(a))<<32 | uint64(uint32(b))
	}
	return uint64(uint32(b))<<32 | uint64(uint32(a))
}

type edgeHalfCounts struct {
	fwd int32
	rev int32
}

type indexedTri struct {
	a, b, c int
}

// emitTriangleBRep builds a mathematically exact, shared-edge STEP AP242 B-Rep
// from a triangle mesh. Closed 2-manifolds are oriented outward (positive signed
// volume) and emitted as CLOSED_SHELL -> MANIFOLD_SOLID_BREP; open meshes are
// emitted as OPEN_SHELL -> SHELL_BASED_SURFACE_MODEL.
func (w *stepWriter) emitTriangleBRep(partID string, raw []Triangle) (repItemID int, isSolid bool) {
	vertCap := len(raw)/2 + 16
	vertIndex := make(map[quantVertexKey]int, vertCap)
	verts := make([]math3d.Vec3, 0, vertCap)
	tris := make([]indexedTri, 0, len(raw))

	addVertex := func(p math3d.Vec3) int {
		k := makeQuantVertexKey(p)
		if idx, ok := vertIndex[k]; ok {
			return idx
		}
		idx := len(verts)
		verts = append(verts, p)
		vertIndex[k] = idx
		return idx
	}

	for _, t := range raw {
		if !t.A.IsFinite() || !t.B.IsFinite() || !t.C.IsFinite() {
			continue
		}
		rawCross := t.B.Sub(t.A).Cross(t.C.Sub(t.A))
		if !rawCross.IsFinite() || 0.5*rawCross.Norm() < stepMinTriAreaMM2 {
			continue
		}
		ia := addVertex(t.A)
		ib := addVertex(t.B)
		ic := addVertex(t.C)
		if ia == ib || ib == ic || ic == ia {
			continue
		}
		cross := verts[ib].Sub(verts[ia]).Cross(verts[ic].Sub(verts[ia]))
		if !cross.IsFinite() || 0.5*cross.Norm() < stepMinTriAreaMM2 {
			continue
		}
		tris = append(tris, indexedTri{a: ia, b: ib, c: ic})
	}
	if len(tris) == 0 {
		return 0, false
	}

	// Count forward/reverse half-edges on each canonical undirected edge using
	// packed uint64 keys to cut hash-map footprint and lookup overhead in half.
	edgeCap := len(tris)*3/2 + 1
	edgeIndex := make(map[uint64]int, edgeCap)
	edgeOrder := make([]undirectedEdgeKey, 0, edgeCap)
	edgeCounts := make([]edgeHalfCounts, 0, edgeCap)
	triEdges := make([][3]int, len(tris))
	recordHalfEdge := func(i, j int) int {
		pk := packUndirectedEdgeKey(i, j)
		idx, ok := edgeIndex[pk]
		if !ok {
			idx = len(edgeOrder)
			edgeIndex[pk] = idx
			if i < j {
				edgeOrder = append(edgeOrder, undirectedEdgeKey{u: i, v: j})
			} else {
				edgeOrder = append(edgeOrder, undirectedEdgeKey{u: j, v: i})
			}
			edgeCounts = append(edgeCounts, edgeHalfCounts{})
		}
		if i < j {
			edgeCounts[idx].fwd++
		} else {
			edgeCounts[idx].rev++
		}
		return idx
	}
	for ti, tri := range tris {
		triEdges[ti] = [3]int{
			recordHalfEdge(tri.a, tri.b),
			recordHalfEdge(tri.b, tri.c),
			recordHalfEdge(tri.c, tri.a),
		}
	}

	// Verify closed 2-manifold condition: >= 4 faces and every undirected edge
	// shared by exactly 2 opposite half-edges (1 forward, 1 reverse).
	isClosed := len(tris) >= 4
	if isClosed {
		for _, c := range edgeCounts {
			if c.fwd != 1 || c.rev != 1 {
				isClosed = false
				break
			}
		}
	}

	// Ensure outward normals (positive signed volume) for closed solids.
	if isClosed {
		var vol6 float64
		for _, tri := range tris {
			vol6 += verts[tri.a].Dot(verts[tri.b].Cross(verts[tri.c]))
		}
		if vol6 < 0 {
			for i := range tris {
				tris[i].b, tris[i].c = tris[i].c, tris[i].b
				triEdges[i][0], triEdges[i][2] = triEdges[i][2], triEdges[i][0]
			}
		}
	}

	// Emit CARTESIAN_POINT + VERTEX_POINT for all referenced vertices.
	usedVert := make([]bool, len(verts))
	for _, tri := range tris {
		usedVert[tri.a] = true
		usedVert[tri.b] = true
		usedVert[tri.c] = true
	}
	ptIDs := make([]int, len(verts))
	vertIDs := make([]int, len(verts))
	for i, p := range verts {
		if !usedVert[i] {
			continue
		}
		ptID := w.emitPoint("", p)
		ptIDs[i] = ptID
		vid := w.alloc()
		w.appendRef(vid)
		w.buf = append(w.buf, "=VERTEX_POINT('',"...)
		w.appendRef(ptID)
		w.buf = append(w.buf, ");\n"...)
		vertIDs[i] = vid
	}

	edgeBaseID := w.nextID
	faceBaseID := edgeBaseID + len(edgeOrder)*40
	w.nextID = faceBaseID + len(tris)*100

	emitEdges := func(dst *stepWriter, start, end int) {
		for i := start; i < end; i++ {
			k := edgeOrder[i]
			dst.emitLineEdge(vertIDs[k.u], vertIDs[k.v], ptIDs[k.u], verts[k.u], verts[k.v])
		}
	}

	emitFaces := func(dst *stepWriter, start, end int) {
		for ti := start; ti < end; ti++ {
			tri := tris[ti]
			e1 := verts[tri.b].Sub(verts[tri.a])
			e2 := verts[tri.c].Sub(verts[tri.a])
			unitN := e1.Cross(e2).Normalized()
			unitX := e1.Normalized()

			dirNID := dst.emitDirection("", unitN)
			dirXID := dst.emitDirection("", unitX)
			axisID := dst.alloc()
			dst.appendRef(axisID)
			dst.buf = append(dst.buf, "=AXIS2_PLACEMENT_3D('',"...)
			dst.appendRef(ptIDs[tri.a])
			dst.buf = append(dst.buf, ',')
			dst.appendRef(dirNID)
			dst.buf = append(dst.buf, ',')
			dst.appendRef(dirXID)
			dst.buf = append(dst.buf, ");\n"...)

			planeID := dst.alloc()
			dst.appendRef(planeID)
			dst.buf = append(dst.buf, "=PLANE('',"...)
			dst.appendRef(axisID)
			dst.buf = append(dst.buf, ");\n"...)

			te := triEdges[ti]
			oe0 := dst.emitOrientedEdge(tri.a, tri.b, edgeBaseID+te[0]*40+30)
			oe1 := dst.emitOrientedEdge(tri.b, tri.c, edgeBaseID+te[1]*40+30)
			oe2 := dst.emitOrientedEdge(tri.c, tri.a, edgeBaseID+te[2]*40+30)

			loopID := dst.alloc()
			dst.appendRef(loopID)
			dst.buf = append(dst.buf, "=EDGE_LOOP('',("...)
			dst.appendRef(oe0)
			dst.buf = append(dst.buf, ',')
			dst.appendRef(oe1)
			dst.buf = append(dst.buf, ',')
			dst.appendRef(oe2)
			dst.buf = append(dst.buf, "));\n"...)

			boundID := dst.alloc()
			dst.appendRef(boundID)
			dst.buf = append(dst.buf, "=FACE_OUTER_BOUND('',"...)
			dst.appendRef(loopID)
			dst.buf = append(dst.buf, ",.T.);\n"...)

			faceID := dst.alloc()
			dst.appendRef(faceID)
			dst.buf = append(dst.buf, "=ADVANCED_FACE('',("...)
			dst.appendRef(boundID)
			dst.buf = append(dst.buf, "),#"...)
			dst.buf = strconv.AppendInt(dst.buf, int64(planeID), 10)
			dst.buf = append(dst.buf, ",.T.);\n"...)
		}
	}

	workers := runtime.GOMAXPROCS(0)
	if len(tris) < 512 || workers <= 1 {
		serial := stepWriter{buf: w.buf, nextID: edgeBaseID}
		emitEdges(&serial, 0, len(edgeOrder))
		emitFaces(&serial, 0, len(tris))
		w.buf = serial.buf
	} else {
		if workers > 6 {
			workers = 6
		}
		runParallel := func(total, idStride, bytesPerItem int, fn func(*stepWriter, int, int), baseID int) {
			nWorkers := min(workers, (total+255)/256)
			if nWorkers <= 1 {
				serial := stepWriter{buf: w.buf, nextID: baseID}
				fn(&serial, 0, total)
				w.buf = serial.buf
				return
			}
			chunks := make([]*[]byte, nWorkers)
			var wg sync.WaitGroup
			wg.Add(nWorkers)
			for wi := range nWorkers {
				start := wi * total / nWorkers
				end := (wi + 1) * total / nWorkers
				go func(idx, s, e int) {
					defer wg.Done()
					bp := getStepChunkBuf((e - s) * bytesPerItem)
					cw := stepWriter{buf: *bp, nextID: baseID + s*idStride}
					fn(&cw, s, e)
					*bp = cw.buf
					chunks[idx] = bp
				}(wi, start, end)
			}
			wg.Wait()
			for _, bp := range chunks {
				w.buf = append(w.buf, *bp...)
				putStepChunkBuf(bp)
			}
		}
		runParallel(len(edgeOrder), 40, 210, emitEdges, edgeBaseID)
		runParallel(len(tris), 100, 560, emitFaces, faceBaseID)
	}

	safeID := stepString(partID)
	shellID := w.alloc()
	w.appendRef(shellID)
	if isClosed {
		w.buf = append(w.buf, "=CLOSED_SHELL('"...)
	} else {
		w.buf = append(w.buf, "=OPEN_SHELL('"...)
	}
	w.buf = append(w.buf, safeID...)
	w.buf = append(w.buf, "_SHELL',("...)
	for ti := range tris {
		if ti > 0 {
			w.buf = append(w.buf, ',')
		}
		w.appendRef(faceBaseID + ti*100 + 90)
	}
	w.buf = append(w.buf, "));\n"...)

	if isClosed {
		solidID := w.alloc()
		w.appendRef(solidID)
		w.buf = append(w.buf, "=MANIFOLD_SOLID_BREP('"...)
		w.buf = append(w.buf, safeID...)
		w.buf = append(w.buf, "_BREP',"...)
		w.appendRef(shellID)
		w.buf = append(w.buf, ");\n"...)
		return solidID, true
	}
	surfModelID := w.alloc()
	w.appendRef(surfModelID)
	w.buf = append(w.buf, "=SHELL_BASED_SURFACE_MODEL('"...)
	w.buf = append(w.buf, safeID...)
	w.buf = append(w.buf, "_SURF_MODEL',("...)
	w.appendRef(shellID)
	w.buf = append(w.buf, "));\n"...)
	return surfModelID, false
}

// emitNURBSOpenShell emits a 2x4 degree-(1,3) B_SPLINE_SURFACE_WITH_KNOTS patch
// bounded by 4 real 3D boundary curves (2 LINE + 2 B_SPLINE_CURVE_WITH_KNOTS)
// wrapped in OPEN_SHELL -> SHELL_BASED_SURFACE_MODEL.
func (w *stepWriter) emitNURBSOpenShell(part AssemblyPart) int {
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			if !part.ControlNet[i][j].IsFinite() {
				return 0
			}
		}
	}

	var ctrlIDs [2][4]int
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			ctrlIDs[i][j] = w.emitPoint("", part.ControlNet[i][j])
		}
	}

	safeID := stepString(part.ID)
	surfID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=B_SPLINE_SURFACE_WITH_KNOTS('%s_SURF',1,3,((#%d,#%d,#%d,#%d),(#%d,#%d,#%d,#%d)),.UNSPECIFIED.,.F.,.F.,.F.,(2,2),(4,4),(0.,1.),(0.,1.),.UNSPECIFIED.);\n",
		surfID, safeID,
		ctrlIDs[0][0], ctrlIDs[0][1], ctrlIDs[0][2], ctrlIDs[0][3],
		ctrlIDs[1][0], ctrlIDs[1][1], ctrlIDs[1][2], ctrlIDs[1][3])

	v0, v1, v2, v3 := w.alloc(), w.alloc(), w.alloc(), w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v0, ctrlIDs[0][0]) // (u=0, v=0)
	w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v1, ctrlIDs[0][3]) // (u=0, v=1)
	w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v2, ctrlIDs[1][3]) // (u=1, v=1)
	w.buf = fmt.Appendf(w.buf, "#%d=VERTEX_POINT('',#%d);\n", v3, ctrlIDs[1][0]) // (u=1, v=0)

	// Emit CCW wire in parametric (u, v) space: (0,0)->(1,0)->(1,1)->(0,1)->(0,0).
	// Edge 0 (v=0, u: 0->1): linear span edge from p00 to p10.
	e0 := w.emitLineEdge(v0, v3, ctrlIDs[0][0], part.ControlNet[0][0], part.ControlNet[1][0])

	// Edge 1 (u=1, v: 0->1): degree-3 B-spline curve along p10..p13.
	c1 := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=B_SPLINE_CURVE_WITH_KNOTS('',3,(#%d,#%d,#%d,#%d),.UNSPECIFIED.,.F.,.F.,(4,4),(0.,1.),.UNSPECIFIED.);\n",
		c1, ctrlIDs[1][0], ctrlIDs[1][1], ctrlIDs[1][2], ctrlIDs[1][3])
	e1 := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e1, v3, v2, c1)

	// Edge 2 (v=1, u: 1->0): linear span edge from p13 to p03.
	e2 := w.emitLineEdge(v2, v1, ctrlIDs[1][3], part.ControlNet[1][3], part.ControlNet[0][3])

	// Edge 3 (u=0, v: 1->0): degree-3 B-spline curve along p03..p00.
	c3 := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=B_SPLINE_CURVE_WITH_KNOTS('',3,(#%d,#%d,#%d,#%d),.UNSPECIFIED.,.F.,.F.,(4,4),(0.,1.),.UNSPECIFIED.);\n",
		c3, ctrlIDs[0][3], ctrlIDs[0][2], ctrlIDs[0][1], ctrlIDs[0][0])
	e3 := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=EDGE_CURVE('',#%d,#%d,#%d,.T.);\n", e3, v1, v0, c3)

	oe0, oe1, oe2, oe3 := w.alloc(), w.alloc(), w.alloc(), w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe0, e0)
	w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe1, e1)
	w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe2, e2)
	w.buf = fmt.Appendf(w.buf, "#%d=ORIENTED_EDGE('',*,*,#%d,.T.);\n", oe3, e3)

	loopID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=EDGE_LOOP('',(#%d,#%d,#%d,#%d));\n", loopID, oe0, oe1, oe2, oe3)
	boundID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=FACE_OUTER_BOUND('',#%d,.T.);\n", boundID, loopID)
	faceID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=ADVANCED_FACE('%s_FACE',(#%d),#%d,.T.);\n", faceID, safeID, boundID, surfID)

	shellID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=OPEN_SHELL('%s_SHELL',(#%d));\n", shellID, safeID, faceID)
	surfModelID := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=SHELL_BASED_SURFACE_MODEL('%s_SURF_MODEL',(#%d));\n", surfModelID, safeID, shellID)
	return surfModelID
}

// ExportSTEPAP242 writes a deterministic, pure-Go ISO 10303-21 / STEP AP242 Ed.3
// file containing OpenCASCADE-compliant B-Rep solids (MANIFOLD_SOLID_BREP) for
// watertight triangle meshes, valid open NURBS surface models
// (SHELL_BASED_SURFACE_MODEL) for NURBS-only parts, assembly product structure
// (NAUO), and optional ASME Y14.41 semantic PMI.
func ExportSTEPAP242(a Assembly, opts STEPPMIOptions) ([]byte, error) {
	if a.ID == "" {
		a.ID = "ASSEMBLY"
	}
	if a.Name == "" {
		a.Name = a.ID
	}
	if a.Revision == "" {
		a.Revision = "A"
	}

	totalTris := 0
	for i := range a.Parts {
		totalTris += len(a.Parts[i].Triangles)
	}
	w := newStepWriter(4096 + totalTris*920)
	w.buf = append(w.buf, "ISO-10303-21;\nHEADER;\n"...)
	w.buf = fmt.Appendf(w.buf, "FILE_DESCRIPTION(('Gongjang-core Production CAD + Semantic PMI','REV=%s','PROV=%s'),'2;1');\n",
		stepString(a.Revision), stepString(opts.ProvenanceHash))
	w.buf = fmt.Appendf(w.buf, "FILE_NAME('%s.stp','2026-01-01T00:00:00',('Gongjang-core'),('Nullpunkt Systems'),'pkg/blueprint/cadexport','Gongjang-core','PRODUCTION');\n",
		stepString(a.ID))
	w.buf = append(w.buf, "FILE_SCHEMA(('AP242_MANAGED_MODEL_BASED_3D_ENGINEERING_MIM_LF { 1 0 10303 442 1 1 4 }'));\n"...)
	w.buf = append(w.buf, "ENDSEC;\nDATA;\n"...)

	appCtx := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=APPLICATION_CONTEXT('managed model based 3d engineering');\n", appCtx)
	appProto := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=APPLICATION_PROTOCOL_DEFINITION('international standard','ap242_managed_model_based_3d_engineering',2020,#%d);\n", appProto, appCtx)

	lenUnit := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=(LENGTH_UNIT()NAMED_UNIT(*)SI_UNIT(.MILLI.,.METRE.));\n", lenUnit)
	angUnit := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=(NAMED_UNIT(*)PLANE_ANGLE_UNIT()SI_UNIT($,.RADIAN.));\n", angUnit)
	solidUnit := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=(NAMED_UNIT(*)SI_UNIT($,.STERADIAN.)SOLID_ANGLE_UNIT());\n", solidUnit)
	unc := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=UNCERTAINTY_MEASURE_WITH_UNIT(LENGTH_MEASURE(1.E-5),#%d,'distance_accuracy_value','CAD B-Rep tolerance');\n", unc, lenUnit)
	geomCtx := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=(GEOMETRIC_REPRESENTATION_CONTEXT(3)GLOBAL_UNCERTAINTY_ASSIGNED_CONTEXT((#%d))GLOBAL_UNIT_ASSIGNED_CONTEXT((#%d,#%d,#%d))REPRESENTATION_CONTEXT('CAD_FRAME','+X aft +Y right +Z up'));\n",
		geomCtx, unc, lenUnit, angUnit, solidUnit)

	prodCtx := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_CONTEXT('',#%d,'mechanical');\n", prodCtx, appCtx)
	rootProd := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT('%s','%s','Top Assembly',(#%d));\n", rootProd, stepString(a.ID), stepString(a.Name), prodCtx)
	rootForm := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION_FORMATION('A','Rev %s',#%d);\n", rootForm, stepString(a.Revision), rootProd)
	defCtx := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION_CONTEXT('part definition',#%d,'design');\n", defCtx, appCtx)
	rootDef := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION('design','',#%d,#%d);\n", rootDef, rootForm, defCtx)
	rootShape := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION_SHAPE('','',#%d);\n", rootShape, rootDef)

	origPt := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=CARTESIAN_POINT('Origin',(0.,0.,0.));\n", origPt)
	dirZ := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=DIRECTION('Z_WL',(0.,0.,1.));\n", dirZ)
	dirX := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=DIRECTION('X_FS',(1.,0.,0.));\n", dirX)
	worldAxis := w.alloc()
	w.buf = fmt.Appendf(w.buf, "#%d=AXIS2_PLACEMENT_3D('CAD_ORIGIN',#%d,#%d,#%d);\n", worldAxis, origPt, dirZ, dirX)

	var repItems []int
	var styledItems []int
	var hasSolid, hasSurface bool

	for idx, part := range a.Parts {
		if len(part.Triangles) == 0 && !part.HasNURBS && len(part.NURBSSurfaces) == 0 {
			continue
		}
		if part.ID == "" {
			part.ID = fmt.Sprintf("PART_%02d", idx+1)
		}
		if part.Name == "" {
			part.Name = part.ID
		}

		var itemID int
		var solid bool
		if opts.Mode == NURBSPatches {
			if len(part.NURBSSurfaces) > 0 {
				itemID = w.emitGeneralNURBSSurfaceModel(part)
			} else if part.HasNURBS {
				itemID = w.emitNURBSOpenShell(part)
			} else if len(part.Triangles) > 0 {
				itemID, solid = w.emitTriangleBRep(part.ID, part.Triangles)
			}
		} else {
			if len(part.Triangles) > 0 {
				itemID, solid = w.emitTriangleBRep(part.ID, part.Triangles)
			} else if part.HasNURBS {
				itemID = w.emitNURBSOpenShell(part)
			} else if len(part.NURBSSurfaces) > 0 {
				itemID = w.emitGeneralNURBSSurfaceModel(part)
			}
		}
		if itemID == 0 {
			continue
		}

		subProd := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT('%s','%s','Part B-Rep',(#%d));\n", subProd, stepString(part.ID), stepString(part.Name), prodCtx)
		subForm := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION_FORMATION('A','',#%d);\n", subForm, subProd)
		subDef := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=PRODUCT_DEFINITION('design','',#%d,#%d);\n", subDef, subForm, defCtx)
		nauo := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=NEXT_ASSEMBLY_USAGE_OCCURRENCE('%s_INST','%s','',#%d,#%d,$);\n", nauo, stepString(part.ID), stepString(part.Name), rootDef, subDef)

		if part.HasColor {
			styledItems = append(styledItems, w.emitPartColorStyle(itemID, part.ColorRGB))
		}
		if mat := partMaterialLabel(part); mat != "" {
			w.emitPartMaterial(subDef, mat)
		}

		repItems = append(repItems, itemID)
		if solid {
			hasSolid = true
		} else {
			hasSurface = true
		}
	}

	if len(repItems) > 0 {
		repType := "SHAPE_REPRESENTATION"
		if hasSolid && !hasSurface {
			repType = "ADVANCED_BREP_SHAPE_REPRESENTATION"
		} else if !hasSolid && hasSurface {
			repType = "MANIFOLD_SURFACE_SHAPE_REPRESENTATION"
		}
		brepRep := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=%s('%s_STEP',(#%d", brepRep, repType, stepString(a.ID), worldAxis)
		for _, itemID := range repItems {
			w.buf = append(w.buf, ',')
			w.appendRef(itemID)
		}
		w.buf = fmt.Appendf(w.buf, "),#%d);\n", geomCtx)
		sdr := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=SHAPE_DEFINITION_REPRESENTATION(#%d,#%d);\n", sdr, rootShape, brepRep)
		if len(styledItems) > 0 {
			w.emitPresentationRepresentation(styledItems, geomCtx)
		}
	}

	if opts.IncludePMI {
		dA, dB, dC := w.alloc(), w.alloc(), w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=DATUM('A','DATUM_A',#%d,.F.,'A');\n", dA, rootShape)
		w.buf = fmt.Appendf(w.buf, "#%d=DATUM('B','DATUM_B',#%d,.F.,'B');\n", dB, rootShape)
		w.buf = fmt.Appendf(w.buf, "#%d=DATUM('C','DATUM_C',#%d,.F.,'C');\n", dC, rootShape)

		dSys := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=DATUM_SYSTEM('DRF_ABC','Primary Datum Frame',#%d,.F.,(#%d,#%d,#%d));\n", dSys, rootShape, dA, dB, dC)

		tolVal := a.ProfileTolMM
		if tolVal <= 0 {
			tolVal = 0.25
		}
		profMag := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=LENGTH_MEASURE_WITH_UNIT(LENGTH_MEASURE(%.4f),#%d);\n", profMag, tolVal, lenUnit)
		profTol := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=SURFACE_PROFILE_TOLERANCE('OML_PROFILE','ASME Y14.5-2018 Profile',#%d,#%d);\n", profTol, profMag, rootShape)

		posMag := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=LENGTH_MEASURE_WITH_UNIT(LENGTH_MEASURE(0.0800),#%d);\n", posMag, lenUnit)
		posTol := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=POSITION_TOLERANCE('BORE_POS','ASME Y14.5-2018 MMC Bore Position',#%d,#%d);\n", posTol, posMag, rootShape)

		matSpec := a.MaterialSpec
		if matSpec == "" {
			matSpec = "AL 7075-T651 AMS 4078"
		}
		matDes := w.alloc()
		w.buf = fmt.Appendf(w.buf, "#%d=MATERIAL_DESIGNATION('%s',(#%d));\n", matDes, stepString(matSpec), rootShape)
	}

	w.buf = append(w.buf, "ENDSEC;\nEND-ISO-10303-21;\n"...)
	return w.buf, nil
}
