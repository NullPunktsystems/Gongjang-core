package nesting

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// TriangulateWatertightSection builds a closed watertight triangle mesh and
// optional keyed alignment pins/sockets from lofted thin-wall LayerGrid slices.
func TriangulateWatertightSection(
	layers []LayerGrid,
	webs []WebBand,
	cells [][2]int,
	hasMaleTop, hasFemaleBot bool,
	nomPinR, pinH, clearance float64,
) ([]TriangleMM, []AlignmentFeatureReport) {
	return triangulateWatertightSection(layers, webs, cells, hasMaleTop, hasFemaleBot, nomPinR, pinH, clearance)
}

func triangulateWatertightSection(
	layers []layerGrid,
	webs []webBand,
	cells [][2]int,
	hasMaleTop, hasFemaleBot bool,
	nomPinR, pinH, clearance float64,
) ([]TriangleMM, []AlignmentFeatureReport) {
	var tris []TriangleMM
	var pins []AlignmentFeatureReport

	emitTri := func(a, b, c math3d.Vec3) {
		n := b.Sub(a).Cross(c.Sub(a)).Normalized()
		tris = append(tris, TriangleMM{N: n, A: a, B: b, C: c})
	}
	emitQuad := func(a, b, c, d math3d.Vec3) {
		emitTri(a, b, c)
		emitTri(a, c, d)
	}

	outerRing := func(lg *layerGrid) []math3d.Vec3 {
		ring := make([]math3d.Vec3, 0, 2*shellGridS)
		for s := 0; s <= shellGridS; s++ {
			ring = append(ring, lg.LowerOut[s])
		}
		for s := shellGridS - 1; s >= 1; s-- {
			ring = append(ring, lg.UpperOut[s])
		}
		return ring
	}

	cellRing := func(lg *layerGrid, sA, sB int) []math3d.Vec3 {
		ring := make([]math3d.Vec3, 0, 2*(sB-sA+1))
		for s := sA; s <= sB; s++ {
			ring = append(ring, lg.LowerIn[s])
		}
		for s := sB; s >= sA; s-- {
			ring = append(ring, lg.UpperIn[s])
		}
		return ring
	}

	// 1. Outer skin tube (outward normals).
	for k := 0; k < len(layers)-1; k++ {
		r0 := outerRing(&layers[k])
		r1 := outerRing(&layers[k+1])
		m := len(r0)
		for i := range m {
			inext := (i + 1) % m
			emitQuad(r0[i], r0[inext], r1[inext], r1[i])
		}
	}

	// 2. Internal hollow cell tubes + internal shear-web walls (normals pointing into each cell).
	for _, cell := range cells {
		for k := 0; k < len(layers)-1; k++ {
			c0 := cellRing(&layers[k], cell[0], cell[1])
			c1 := cellRing(&layers[k+1], cell[0], cell[1])
			m := len(c0)
			for i := range m {
				inext := (i + 1) % m
				emitQuad(c0[inext], c0[i], c1[i], c1[inext])
			}
		}
	}

	// 3. Top cap at layers[last] (+Z outward) and Bottom cap at layers[0] (-Z outward).
	sFirst := cells[0][0]
	sLast := cells[len(cells)-1][1]

	emitEndCap := func(lg *layerGrid, isTop bool) {
		add := func(a, b, c math3d.Vec3) {
			if isTop {
				emitTri(a, b, c)
			} else {
				emitTri(a, c, b)
			}
		}
		addQ := func(a, b, c, d math3d.Vec3) {
			add(a, b, c)
			add(a, c, d)
		}

		// Leading-edge solid bead cap [0 .. sFirst] (sFirst == 2).
		add(lg.LowerOut[0], lg.LowerOut[1], lg.UpperOut[1])
		for s := 1; s < sFirst; s++ {
			addQ(lg.LowerOut[s], lg.LowerOut[s+1], lg.UpperOut[s+1], lg.UpperOut[s])
		}
		addQ(lg.LowerOut[sFirst], lg.LowerIn[sFirst], lg.UpperIn[sFirst], lg.UpperOut[sFirst])

		// Upper and lower thin-wall skin rims [sFirst .. sLast].
		for s := sFirst; s < sLast; s++ {
			addQ(lg.LowerOut[s], lg.LowerOut[s+1], lg.LowerIn[s+1], lg.LowerIn[s])
			addQ(lg.UpperIn[s], lg.UpperIn[s+1], lg.UpperOut[s+1], lg.UpperOut[s])
		}

		// Trailing-edge solid bead cap [sLast .. shellGridS].
		addQ(lg.LowerIn[sLast], lg.LowerOut[sLast], lg.UpperOut[sLast], lg.UpperIn[sLast])
		for s := sLast; s < shellGridS-1; s++ {
			addQ(lg.LowerOut[s], lg.LowerOut[s+1], lg.UpperOut[s+1], lg.UpperOut[s])
		}
		add(lg.LowerOut[shellGridS-1], lg.LowerOut[shellGridS], lg.UpperOut[shellGridS-1])

		// Internal web end-caps + male/female D-keyed alignment pin bosses & sockets.
		for _, wb := range webs {
			midSub := wb.SL + 1
			for s := wb.SL; s < wb.SR; s++ {
				v0, v1, v2, v3 := lg.LowerIn[s], lg.LowerIn[s+1], lg.UpperIn[s+1], lg.UpperIn[s]
				wantPin := wb.HasBoss && (wb.SR-wb.SL >= 3) && (s == midSub) &&
					((isTop && hasMaleTop) || (!isTop && hasFemaleBot))
				if !wantPin {
					addQ(v0, v1, v2, v3)
					continue
				}
				feat, ok := emitKeyedPinOrSocketOnQuad(add, v0, v1, v2, v3, isTop, nomPinR, pinH, clearance)
				if !ok {
					addQ(v0, v1, v2, v3)
				} else {
					pins = append(pins, feat)
				}
			}
		}
	}

	emitEndCap(&layers[len(layers)-1], true)
	emitEndCap(&layers[0], false)

	return tris, pins
}

// emitKeyedPinOrSocketOnQuad subdivides convex quad (v0, v1, v2, v3) around an
// internal 12-sided D-keyed ring and extrudes either a male pin (+Z when isTop)
// or an inward female socket (+Z into the section bottom when !isTop, whose
// triangles are reversed by add() so all normals point outward).
func emitKeyedPinOrSocketOnQuad(
	addTri func(a, b, c math3d.Vec3),
	v0, v1, v2, v3 math3d.Vec3,
	isMaleTop bool,
	nomR, pinH, clearance float64,
) (AlignmentFeatureReport, bool) {
	center := v0.Add(v1).Add(v2).Add(v3).Scale(0.25)

	c2 := math3d.Vec2{X: center.X, Y: center.Y}
	q2 := [4]math3d.Vec2{
		{X: v0.X, Y: v0.Y},
		{X: v1.X, Y: v1.Y},
		{X: v2.X, Y: v2.Y},
		{X: v3.X, Y: v3.Y},
	}
	if SignedPolygonArea2D(q2[:]) <= 1e-4 {
		return AlignmentFeatureReport{}, false
	}
	inscribedR := math.Inf(1)
	for i := range 4 {
		d := math.Sqrt(pointSegmentDistanceSq2D(c2, q2[i], q2[(i+1)%4]))
		inscribedR = math.Min(inscribedR, d)
	}
	maxSafeNomR := 0.58*inscribedR - clearance
	if maxSafeNomR < 0.25 {
		return AlignmentFeatureReport{}, false
	}
	effNomR := math.Min(nomR, maxSafeNomR)
	effClear := math.Min(clearance, 0.22*effNomR)

	r := effNomR - effClear
	depthOrH := pinH
	role := "MALE_KEYED_PIN"
	tipScale := 0.92
	if !isMaleTop {
		r = effNomR + effClear
		depthOrH = pinH + 0.35
		role = "FEMALE_KEYED_SOCKET"
		tipScale = 1.0
	}
	if r < 0.18 || depthOrH < 0.4 {
		return AlignmentFeatureReport{}, false
	}

	eX3 := v1.Sub(v0).Add(v2.Sub(v3))
	eX3.Z = 0
	if eX3.Norm() < 1e-6 {
		return AlignmentFeatureReport{}, false
	}
	eX := eX3.Normalized()
	eY := math3d.Vec3{X: -eX.Y, Y: eX.X, Z: 0}

	var pBase, pEnd [12]math3d.Vec3
	zEnd := center.Z + depthOrH
	for i := range 12 {
		ang := 2.0 * math.Pi * float64(i) / 12.0
		radScale := 1.0
		if i == 3 {
			radScale = 0.78
		}
		ri := r * radScale
		dir := eX.Scale(math.Cos(ang)).Add(eY.Scale(math.Sin(ang)))
		pBase[i] = center.Add(dir.Scale(ri))
		endPt := center.Add(dir.Scale(ri * tipScale))
		endPt.Z = zEnd
		pEnd[i] = endPt
	}

	addTri(v0, pBase[7], pBase[6])
	addTri(v0, pBase[8], pBase[7])
	addTri(v0, pBase[9], pBase[8])
	addTri(v1, pBase[10], pBase[9])
	addTri(v1, pBase[11], pBase[10])
	addTri(v1, pBase[0], pBase[11])
	addTri(v2, pBase[1], pBase[0])
	addTri(v2, pBase[2], pBase[1])
	addTri(v2, pBase[3], pBase[2])
	addTri(v3, pBase[4], pBase[3])
	addTri(v3, pBase[5], pBase[4])
	addTri(v3, pBase[6], pBase[5])

	addTri(v0, v1, pBase[9])
	addTri(v1, v2, pBase[0])
	addTri(v2, v3, pBase[3])
	addTri(v3, v0, pBase[6])

	cEnd := math3d.Vec3{X: center.X, Y: center.Y, Z: zEnd}
	for i := range 12 {
		inext := (i + 1) % 12
		addTri(pBase[i], pBase[inext], pEnd[inext])
		addTri(pBase[i], pEnd[inext], pEnd[i])
		addTri(cEnd, pEnd[i], pEnd[inext])
	}

	return AlignmentFeatureReport{
		Role:       role,
		CenterMM:   center,
		RadiusMM:   r,
		DepthOrHMM: depthOrH,
	}, true
}

type qVert struct {
	x, y, z int64
}

func quantizeVert(v math3d.Vec3) qVert {
	const inv = 1e4
	return qVert{
		x: int64(math.Round(v.X * inv)),
		y: int64(math.Round(v.Y * inv)),
		z: int64(math.Round(v.Z * inv)),
	}
}

// ValidateWatertightMesh verifies that tris has finite coordinates, non-degenerate
// faces, positive enclosed volume, and exact 2-manifold edge pairing (every directed
// half-edge (u, v) is paired 1-to-1 with (v, u); zero boundary or non-manifold edges).
func ValidateWatertightMesh(tris []TriangleMM) (MeshValidationReport, error) {
	if len(tris) < 4 {
		return MeshValidationReport{}, fmt.Errorf("%w: too few triangles (%d)", ErrNonManifoldMesh, len(tris))
	}

	estVerts := len(tris)/2 + 16
	vSize := 64
	for vSize < estVerts*2 {
		vSize <<= 1
	}
	vSlots := make([]qVertSlot, vSize)
	vMask := uint64(vSize - 1)
	uniqueVerts := 0

	growVerts := func() {
		newSize := len(vSlots) * 2
		newMask := uint64(newSize - 1)
		ns := make([]qVertSlot, newSize)
		for i := range vSlots {
			if vSlots[i].idPlus1 == 0 {
				continue
			}
			p := hashQVert(vSlots[i].key) & newMask
			for ns[p].idPlus1 != 0 {
				p = (p + 1) & newMask
			}
			ns[p] = vSlots[i]
		}
		vSlots = ns
		vMask = newMask
	}

	idOf := func(v math3d.Vec3) (int, error) {
		if !v.IsFinite() {
			return -1, fmt.Errorf("%w: non-finite vertex (%v)", ErrNonManifoldMesh, v)
		}
		q := quantizeVert(v)
		p := hashQVert(q) & vMask
		for {
			s := &vSlots[p]
			if s.idPlus1 == 0 {
				id := uniqueVerts
				uniqueVerts++
				s.key = q
				s.idPlus1 = uint32(id + 1)
				if uniqueVerts*10 >= len(vSlots)*7 {
					growVerts()
				}
				return id, nil
			}
			if s.key == q {
				return int(s.idPlus1 - 1), nil
			}
			p = (p + 1) & vMask
		}
	}

	eSize := 64
	for eSize < len(tris)*6 {
		eSize <<= 1
	}
	eSlots := make([]halfEdgeSlot, eSize)
	eMask := uint64(eSize - 1)
	addHalfEdge := func(u, v int) {
		key := (uint64(uint32(u)) << 32) | uint64(uint32(v))
		p := hashHalfEdge(key) & eMask
		for {
			s := &eSlots[p]
			if s.count == 0 {
				s.key = key
				s.count = 1
				return
			}
			if s.key == key {
				s.count++
				return
			}
			p = (p + 1) & eMask
		}
	}
	getHalfEdgeCount := func(u, v uint32) uint32 {
		key := (uint64(u) << 32) | uint64(v)
		p := hashHalfEdge(key) & eMask
		for {
			s := &eSlots[p]
			if s.count == 0 {
				return 0
			}
			if s.key == key {
				return s.count
			}
			p = (p + 1) & eMask
		}
	}

	var vol6 float64
	for ti, tr := range tris {
		if !tr.N.IsFinite() {
			return MeshValidationReport{}, fmt.Errorf("%w: non-finite normal at triangle %d", ErrNonManifoldMesh, ti)
		}
		ia, err := idOf(tr.A)
		if err != nil {
			return MeshValidationReport{}, err
		}
		ib, err := idOf(tr.B)
		if err != nil {
			return MeshValidationReport{}, err
		}
		ic, err := idOf(tr.C)
		if err != nil {
			return MeshValidationReport{}, err
		}
		if ia == ib || ib == ic || ic == ia {
			return MeshValidationReport{}, fmt.Errorf("%w: degenerate collapsed triangle %d", ErrNonManifoldMesh, ti)
		}
		addHalfEdge(ia, ib)
		addHalfEdge(ib, ic)
		addHalfEdge(ic, ia)
		vol6 += tr.A.Dot(tr.B.Cross(tr.C))
	}

	boundary := 0
	nonManifold := 0
	for i := range eSlots {
		cnt := eSlots[i].count
		if cnt == 0 {
			continue
		}
		u := uint32(eSlots[i].key >> 32)
		v := uint32(eSlots[i].key)
		revCnt := getHalfEdgeCount(v, u)
		if cnt > 1 {
			nonManifold++
		}
		if revCnt == 0 {
			boundary++
		} else if revCnt != cnt {
			nonManifold++
		}
	}

	signedVol := vol6 / 6.0
	rep := MeshValidationReport{
		TriangleCount:    len(tris),
		UniqueVertices:   uniqueVerts,
		BoundaryEdges:    boundary,
		NonManifoldEdges: nonManifold,
		SignedVolumeMM3:  signedVol,
		Watertight:       boundary == 0 && nonManifold == 0 && signedVol > 1e-3,
	}
	if !rep.Watertight {
		return rep, fmt.Errorf("%w: boundary_edges=%d non_manifold_edges=%d signed_vol=%.4f mm^3",
			ErrNonManifoldMesh, boundary, nonManifold, signedVol)
	}
	return rep, nil
}
