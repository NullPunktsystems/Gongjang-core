package cadexport

import (
	"fmt"
	"math"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// AnnularStation defines one axial cross-section of a hollow-wall tubular body
// with matching closed outer and inner loops (len(Outer) == len(Inner) >= 3).
type AnnularStation struct {
	Outer []math3d.Vec3
	Inner []math3d.Vec3
}

const annularMinPointDistSq = 1e-12

// LoftAnnularDuctTriangles lofts ordered axial stations of closed outer and
// inner loops into a watertight 2-manifold closed triangle mesh:
//   - Outer wall with outward normals
//   - Inner wall with inward-toward-bore (outward-from-wall) normals
//   - Crisp front annular end rim connecting stations[0].Outer <-> stations[0].Inner
//   - Crisp aft annular end rim connecting stations[M-1].Outer <-> stations[M-1].Inner
//
// The returned triangles are guaranteed to form a closed 2-manifold with
// positive enclosed wall volume and zero degenerate/non-finite triangles.
func LoftAnnularDuctTriangles(stations []AnnularStation) ([]Triangle, error) {
	m := len(stations)
	if m < 2 {
		return nil, fmt.Errorf("annular duct requires at least 2 axial stations, got %d", m)
	}
	n := len(stations[0].Outer)
	if n < 3 {
		return nil, fmt.Errorf("annular duct requires at least 3 circumferential vertices per ring, got %d", n)
	}

	for s, st := range stations {
		if len(st.Outer) != n || len(st.Inner) != n {
			return nil, fmt.Errorf("annular duct station %d has mismatched loop lengths (outer=%d, inner=%d, want %d)",
				s, len(st.Outer), len(st.Inner), n)
		}
		for j := 0; j < n; j++ {
			o := st.Outer[j]
			in := st.Inner[j]
			if !o.IsFinite() || !in.IsFinite() {
				return nil, fmt.Errorf("annular duct station %d vertex %d has non-finite coordinates", s, j)
			}
			if o.Sub(in).NormSq() <= annularMinPointDistSq {
				return nil, fmt.Errorf("annular duct station %d vertex %d has zero wall thickness (outer == inner)", s, j)
			}
			jn := (j + 1) % n
			if st.Outer[jn].Sub(o).NormSq() <= annularMinPointDistSq {
				return nil, fmt.Errorf("annular duct station %d outer ring has coincident vertices %d and %d", s, j, jn)
			}
			if st.Inner[jn].Sub(in).NormSq() <= annularMinPointDistSq {
				return nil, fmt.Errorf("annular duct station %d inner ring has coincident vertices %d and %d", s, j, jn)
			}
			if s > 0 {
				if o.Sub(stations[s-1].Outer[j]).NormSq() <= annularMinPointDistSq {
					return nil, fmt.Errorf("annular duct stations %d and %d have coincident outer vertex %d", s-1, s, j)
				}
				if in.Sub(stations[s-1].Inner[j]).NormSq() <= annularMinPointDistSq {
					return nil, fmt.Errorf("annular duct stations %d and %d have coincident inner vertex %d", s-1, s, j)
				}
			}
		}
	}

	tris := make([]Triangle, 0, 4*m*n)
	addTri := func(a, b, c math3d.Vec3) error {
		cross := b.Sub(a).Cross(c.Sub(a))
		area := 0.5 * cross.Norm()
		if !cross.IsFinite() || area < stepMinTriAreaMM2 {
			return fmt.Errorf("annular duct produced degenerate triangle (area=%.3e mm^2)", area)
		}
		tris = append(tris, Triangle{
			N: cross.Normalized(),
			A: a,
			B: b,
			C: c,
		})
		return nil
	}

	// Outer wall: axial stations s -> s+1.
	for s := 0; s < m-1; s++ {
		o0 := stations[s].Outer
		o1 := stations[s+1].Outer
		for j := 0; j < n; j++ {
			jn := (j + 1) % n
			if err := addTri(o0[j], o1[j], o1[jn]); err != nil {
				return nil, err
			}
			if err := addTri(o0[j], o1[jn], o0[jn]); err != nil {
				return nil, err
			}
		}
	}

	// Inner wall: opposite orientation to outer wall so normals point into the bore.
	for s := 0; s < m-1; s++ {
		i0 := stations[s].Inner
		i1 := stations[s+1].Inner
		for j := 0; j < n; j++ {
			jn := (j + 1) % n
			if err := addTri(i0[j], i1[jn], i1[j]); err != nil {
				return nil, err
			}
			if err := addTri(i0[j], i0[jn], i1[jn]); err != nil {
				return nil, err
			}
		}
	}

	// Front annular end rim (station 0): pairs outer[0] and inner[0] boundary half-edges.
	oFront := stations[0].Outer
	iFront := stations[0].Inner
	for j := 0; j < n; j++ {
		jn := (j + 1) % n
		if err := addTri(oFront[j], oFront[jn], iFront[jn]); err != nil {
			return nil, err
		}
		if err := addTri(oFront[j], iFront[jn], iFront[j]); err != nil {
			return nil, err
		}
	}

	// Aft annular end rim (station M-1): pairs outer[M-1] and inner[M-1] boundary half-edges.
	oAft := stations[m-1].Outer
	iAft := stations[m-1].Inner
	for j := 0; j < n; j++ {
		jn := (j + 1) % n
		if err := addTri(oAft[j], iAft[jn], oAft[jn]); err != nil {
			return nil, err
		}
		if err := addTri(oAft[j], iAft[j], iAft[jn]); err != nil {
			return nil, err
		}
	}

	// Enforce positive enclosed wall volume regardless of input ring CW/CCW convention.
	var vol6 float64
	for _, t := range tris {
		vol6 += t.A.Dot(t.B.Cross(t.C))
	}
	if !math.IsInf(vol6, 0) && !math.IsNaN(vol6) && math.Abs(vol6) <= 1e-9 {
		return nil, fmt.Errorf("annular duct has zero enclosed wall volume")
	}
	if math.IsNaN(vol6) || math.IsInf(vol6, 0) {
		return nil, fmt.Errorf("annular duct enclosed wall volume is non-finite")
	}
	if vol6 < 0 {
		for i := range tris {
			tris[i].B, tris[i].C = tris[i].C, tris[i].B
			tris[i].N = tris[i].B.Sub(tris[i].A).Cross(tris[i].C.Sub(tris[i].A)).Normalized()
		}
	}

	return tris, nil
}

// LoftAnnularDuctPart constructs a watertight AssemblyPart from ordered annular stations.
func LoftAnnularDuctPart(id, name string, stations []AnnularStation) (AssemblyPart, error) {
	tris, err := LoftAnnularDuctTriangles(stations)
	if err != nil {
		return AssemblyPart{}, err
	}
	return AssemblyPart{
		ID:        id,
		Name:      name,
		Triangles: tris,
	}, nil
}
