package lidar

import (
	"errors"
	"fmt"
	"math"
)

// Vec3 is a 3D Cartesian vector in meters.
type Vec3 struct {
	X, Y, Z float64
}

func (v Vec3) add(o Vec3) Vec3      { return Vec3{v.X + o.X, v.Y + o.Y, v.Z + o.Z} }
func (v Vec3) sub(o Vec3) Vec3      { return Vec3{v.X - o.X, v.Y - o.Y, v.Z - o.Z} }
func (v Vec3) scale(s float64) Vec3 { return Vec3{v.X * s, v.Y * s, v.Z * s} }
func (v Vec3) dot(o Vec3) float64   { return v.X*o.X + v.Y*o.Y + v.Z*o.Z }
func (v Vec3) cross(o Vec3) Vec3 {
	return Vec3{
		X: v.Y*o.Z - v.Z*o.Y,
		Y: v.Z*o.X - v.X*o.Z,
		Z: v.X*o.Y - v.Y*o.X,
	}
}
func (v Vec3) length() float64 { return math.Sqrt(v.dot(v)) }
func (v Vec3) normalize() Vec3 {
	l := v.length()
	if l <= 1e-15 {
		return Vec3{}
	}
	return v.scale(1.0 / l)
}

// DirectionFromAzEl converts azimuth and elevation angles [deg] into a unit
// direction vector pointing from the target origin toward the sensor/emitter.
// Azimuth 0 deg = +X, 90 deg = +Y; elevation 0 deg = XY plane, +90 deg = +Z.
func DirectionFromAzEl(azDeg, elDeg float64) Vec3 {
	az := azDeg * math.Pi / 180.0
	el := elDeg * math.Pi / 180.0
	cosEl := math.Cos(el)
	return Vec3{
		X: cosEl * math.Cos(az),
		Y: cosEl * math.Sin(az),
		Z: math.Sin(el),
	}.normalize()
}

// Facet is a single triangular surface element of a 3D target mesh.
type Facet struct {
	ID        string `json:"id,omitempty"`
	V0        Vec3   `json:"v0"`
	V1        Vec3   `json:"v1"`
	V2        Vec3   `json:"v2"`
	CoatingID string `json:"coating_id,omitempty"`
}

// Geometry computes the outward unit normal, area [m^2], and centroid of the facet.
func (f Facet) Geometry() (normal Vec3, areaM2 float64, centroid Vec3) {
	e1 := f.V1.sub(f.V0)
	e2 := f.V2.sub(f.V0)
	n := e1.cross(e2)
	mag := n.length()
	if mag <= 1e-15 {
		return Vec3{}, 0, f.V0
	}
	centroid = f.V0.add(f.V1).add(f.V2).scale(1.0 / 3.0)
	return n.scale(1.0 / mag), 0.5 * mag, centroid
}

// Mesh is a faceted triangle-mesh target for LiDAR LCS integration.
type Mesh struct {
	Name             string  `json:"name,omitempty"`
	DefaultCoatingID string  `json:"default_coating_id,omitempty"`
	Facets           []Facet `json:"facets"`
}

// LCSOptions configures a monostatic or bistatic LCS evaluation.
type LCSOptions struct {
	WavelengthNM        float64         `json:"wavelength_nm"` // e.g. 905, 1064, 1550
	Catalog             *CoatingCatalog `json:"-"`             // defaults to DefaultCatalog()
	OverrideCoating     *CoatingMaterial
	EnableSelfShadowing bool `json:"enable_self_shadowing,omitempty"`
	TopHotspots         int  `json:"top_hotspots,omitempty"` // default 10
}

// FacetHotspot records a single facet's contribution to total LCS for 3D
// stealth heatmaps and engineering hotspot ranking.
type FacetHotspot struct {
	FacetIndex int     `json:"facet_index"`
	FacetID    string  `json:"facet_id,omitempty"`
	CoatingID  string  `json:"coating_id"`
	Centroid   Vec3    `json:"centroid"`
	AreaM2     float64 `json:"area_m2"`
	LCS_M2     float64 `json:"lcs_m2"`
	SharePct   float64 `json:"share_pct"`
	DiffuseM2  float64 `json:"diffuse_m2"`
	SpecularM2 float64 `json:"specular_m2"`
	RetroM2    float64 `json:"retro_m2"`
}

// LCSResult holds the integrated Laser Cross Section [m^2 and dBsm] and
// per-facet hotspot breakdown for one viewing geometry.
type LCSResult struct {
	WavelengthNM        float64        `json:"wavelength_nm"`
	TotalLCS_M2         float64        `json:"total_lcs_m2"`
	TotalLCS_dBsm       float64        `json:"total_lcs_dbsm"`
	DiffuseLCS_M2       float64        `json:"diffuse_lcs_m2"`
	SpecularLCS_M2      float64        `json:"specular_lcs_m2"`
	RetroLCS_M2         float64        `json:"retro_lcs_m2"`
	ProjectedAreaM2     float64        `json:"projected_area_m2"`
	IlluminatedFacets   int            `json:"illuminated_facets"`
	ShadowedFacets      int            `json:"shadowed_facets"`
	Hotspots            []FacetHotspot `json:"hotspots"`
}

// EvaluateBRDF computes the physically-based bidirectional reflectance
// distribution function f_r(wi, wo) [sr^-1], broken into diffuse, Cook-Torrance
// GGX specular, and monostatic retro-reflection components.
func EvaluateBRDF(
	n, wi, wo Vec3,
	mat CoatingMaterial,
	wavelengthNM float64,
) (diffuse, specular, retro float64) {
	nDotL := n.dot(wi)
	nDotV := n.dot(wo)
	if nDotL <= 0 || nDotV <= 0 {
		return 0, 0, 0
	}

	rho := mat.ReflectanceAt(wavelengthNM)
	if rho <= 0 {
		return 0, 0, 0
	}

	h := wi.add(wo).normalize()
	nDotH := clamp(n.dot(h), 0, 1)
	vDotH := clamp(wo.dot(h), 0, 1)

	// Schlick Fresnel approximation for grazing-angle reflection increase.
	f0 := clamp(mat.FresnelF0, 0, 1)
	oneMinusVH := 1.0 - vDotH
	fresnel := f0 + (1.0-f0)*oneMinusVH*oneMinusVH*oneMinusVH*oneMinusVH*oneMinusVH

	// Energy-conserving Lambertian diffuse component.
	diffWeight := clamp(mat.DiffuseFraction, 0, 1)
	specWeight := clamp(mat.SpecularFraction, 0, 1)
	if specWeight == 0 {
		// Pure Lambertian limit: f_d = rho / pi.
		diffuse = (rho * diffWeight) / math.Pi
	} else {
		diffuse = (rho * diffWeight * (1.0 - fresnel*specWeight)) / math.Pi
	}

	// Cook-Torrance / GGX microfacet specular lobe (optical slope roughness alpha).
	if specWeight > 0 {
		alpha := math.Max(mat.Roughness, 0.02)
		alpha2 := alpha * alpha
		denom := nDotH*nDotH*(alpha2-1.0) + 1.0
		dGGX := alpha2 / (math.Pi * denom * denom)

		g1L := smithG1GGX(nDotL, alpha2)
		g1V := smithG1GGX(nDotV, alpha2)
		gSmith := g1L * g1V

		specular = rho * specWeight * (dGGX * fresnel * gSmith) / math.Max(4.0*nDotL*nDotV, 1e-6)
	}

	// Retro-reflection / optical cavity glint penalty near monostatic backscatter.
	if mat.RetroReflectFactor > 0 {
		cosBack := wi.dot(wo)
		if cosBack > 0.99 {
			// Narrow Gaussian angular lobe (half-angle ~ 1.5 deg).
			sinTheta2 := math.Max(0, 1.0-cosBack*cosBack)
			const sigmaRad = 0.026
			lobe := math.Exp(-sinTheta2 / (2.0 * sigmaRad * sigmaRad))
			retro = (mat.RetroReflectFactor * rho / math.Pi) * lobe
		}
	}

	return diffuse, specular, retro
}

func smithG1GGX(nDotX, alpha2 float64) float64 {
	if nDotX <= 0 {
		return 0
	}
	return (2.0 * nDotX) / (nDotX + math.Sqrt(alpha2+(1.0-alpha2)*nDotX*nDotX))
}

// preparedFacet caches per-facet geometry, edge vectors, and resolved coating
// so multi-aspect sweeps avoid recomputing normals/areas/map lookups per angle.
type preparedFacet struct {
	index     int
	id        string
	v0        Vec3
	e1, e2    Vec3
	normal    Vec3
	areaM2    float64
	centroid  Vec3
	coatingID string
	mat       CoatingMaterial
	matOK     bool
}

func prepareMesh(mesh *Mesh, opts LCSOptions) ([]preparedFacet, float64, int, error) {
	if mesh == nil || len(mesh.Facets) == 0 {
		return nil, 0, 0, errors.New("lidar: empty target mesh")
	}
	wl := opts.WavelengthNM
	if wl <= 0 {
		wl = 905.0
	}
	cat := opts.Catalog
	if cat == nil && opts.OverrideCoating == nil {
		var err error
		cat, err = DefaultCatalog()
		if err != nil {
			return nil, 0, 0, err
		}
	}
	topK := opts.TopHotspots
	if topK <= 0 {
		topK = 10
	}
	defaultID := mesh.DefaultCoatingID
	if defaultID == "" {
		defaultID = "matte_primer"
	}

	prepped := make([]preparedFacet, 0, len(mesh.Facets))
	for i, facet := range mesh.Facets {
		e1 := facet.V1.sub(facet.V0)
		e2 := facet.V2.sub(facet.V0)
		n := e1.cross(e2)
		mag := n.length()
		if mag <= 1e-15 {
			continue
		}
		pf := preparedFacet{
			index:    i,
			id:       facet.ID,
			v0:       facet.V0,
			e1:       e1,
			e2:       e2,
			normal:   n.scale(1.0 / mag),
			areaM2:   0.5 * mag,
			centroid: facet.V0.add(facet.V1).add(facet.V2).scale(1.0 / 3.0),
		}
		if opts.OverrideCoating != nil {
			pf.mat = *opts.OverrideCoating
			pf.coatingID = pf.mat.ID
			pf.matOK = true
		} else {
			cid := facet.CoatingID
			if cid == "" {
				cid = defaultID
			}
			pf.coatingID = cid
			pf.mat, pf.matOK = cat.Get(cid)
		}
		prepped = append(prepped, pf)
	}
	return prepped, wl, topK, nil
}

func insertTopHotspot(top []FacetHotspot, capK int, cand FacetHotspot) []FacetHotspot {
	n := len(top)
	if n == capK {
		last := top[n-1]
		if cand.LCS_M2 < last.LCS_M2 || (cand.LCS_M2 == last.LCS_M2 && cand.FacetIndex >= last.FacetIndex) {
			return top
		}
	}
	pos := n
	for pos > 0 {
		prev := top[pos-1]
		if cand.LCS_M2 > prev.LCS_M2 || (cand.LCS_M2 == prev.LCS_M2 && cand.FacetIndex < prev.FacetIndex) {
			pos--
		} else {
			break
		}
	}
	if n < capK {
		top = append(top, FacetHotspot{})
		copy(top[pos+1:], top[pos:n])
		top[pos] = cand
		return top
	}
	copy(top[pos+1:], top[pos:capK-1])
	top[pos] = cand
	return top
}

func computeLCSPrepared(
	facets []preparedFacet,
	wi, wo Vec3,
	wl float64,
	selfShadow bool,
	topK int,
) (*LCSResult, error) {
	var hotspots []FacetHotspot
	if topK > 0 {
		hotspots = make([]FacetHotspot, 0, min(topK, len(facets)))
	}
	res, err := computeLCSPreparedValue(facets, wi, wo, wl, selfShadow, topK, hotspots)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func computeLCSPreparedValue(
	facets []preparedFacet,
	wi, wo Vec3,
	wl float64,
	selfShadow bool,
	topK int,
	hotspots []FacetHotspot,
) (LCSResult, error) {
	wi = wi.normalize()
	wo = wo.normalize()
	if wi.length() < 0.5 || wo.length() < 0.5 {
		return LCSResult{}, errors.New("lidar: zero incident or observation direction")
	}

	res := LCSResult{
		WavelengthNM: wl,
		Hotspots:     hotspots,
	}

	for i := range facets {
		pf := &facets[i]
		nDotL := pf.normal.dot(wi)
		nDotV := pf.normal.dot(wo)
		if nDotL <= 0 || nDotV <= 0 {
			continue
		}

		if selfShadow {
			origin := pf.centroid.add(pf.normal.scale(1e-5))
			if isOccludedPrepared(origin, wi, i, facets) || isOccludedPrepared(origin, wo, i, facets) {
				res.ShadowedFacets++
				continue
			}
		}

		if !pf.matOK {
			return LCSResult{}, fmt.Errorf("lidar: unknown coating id %q on facet %d", pf.coatingID, pf.index)
		}

		fd, fs, fr := EvaluateBRDF(pf.normal, wi, wo, pf.mat, wl)
		geomFactor := 4.0 * math.Pi * nDotL * nDotV * pf.areaM2
		dLCS := fd * geomFactor
		sLCS := fs * geomFactor
		rLCS := fr * geomFactor
		fLCS := dLCS + sLCS + rLCS

		res.DiffuseLCS_M2 += dLCS
		res.SpecularLCS_M2 += sLCS
		res.RetroLCS_M2 += rLCS
		res.TotalLCS_M2 += fLCS
		res.ProjectedAreaM2 += pf.areaM2 * nDotL
		res.IlluminatedFacets++

		if topK > 0 {
			res.Hotspots = insertTopHotspot(res.Hotspots, topK, FacetHotspot{
				FacetIndex: pf.index,
				FacetID:    pf.id,
				CoatingID:  pf.coatingID,
				Centroid:   pf.centroid,
				AreaM2:     pf.areaM2,
				LCS_M2:     fLCS,
				DiffuseM2:  dLCS,
				SpecularM2: sLCS,
				RetroM2:    rLCS,
			})
		}
	}

	if res.TotalLCS_M2 > 1e-12 {
		res.TotalLCS_dBsm = 10.0 * math.Log10(res.TotalLCS_M2)
		if len(res.Hotspots) > 0 {
			invTotal := 100.0 / res.TotalLCS_M2
			for i := range res.Hotspots {
				res.Hotspots[i].SharePct = res.Hotspots[i].LCS_M2 * invTotal
			}
		}
	} else {
		res.TotalLCS_dBsm = -120.0
	}
	return res, nil
}

// ComputeLCS integrates the monostatic or bistatic Laser Cross Section [m^2]
// over mesh for incident direction wi (from target to laser) and observation
// direction wo (from target to receiver). For monostatic LiDAR, pass wo = wi.
func ComputeLCS(mesh *Mesh, wi, wo Vec3, opts LCSOptions) (*LCSResult, error) {
	facets, wl, topK, err := prepareMesh(mesh, opts)
	if err != nil {
		return nil, err
	}
	return computeLCSPrepared(facets, wi, wo, wl, opts.EnableSelfShadowing, topK)
}

// isOccludedPrepared runs a Möller–Trumbore ray-triangle test against precomputed facets.
func isOccludedPrepared(origin, dir Vec3, skipIdx int, facets []preparedFacet) bool {
	const eps = 1e-9
	for i := range facets {
		if i == skipIdx {
			continue
		}
		f := &facets[i]
		p := dir.cross(f.e2)
		det := f.e1.dot(p)
		if math.Abs(det) < eps {
			continue
		}
		invDet := 1.0 / det
		tvec := origin.sub(f.v0)
		u := tvec.dot(p) * invDet
		if u < 0 || u > 1 {
			continue
		}
		q := tvec.cross(f.e1)
		v := dir.dot(q) * invDet
		if v < 0 || u+v > 1 {
			continue
		}
		t := f.e2.dot(q) * invDet
		if t > 1e-6 {
			return true
		}
	}
	return false
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

//syubil:no_nan
func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
