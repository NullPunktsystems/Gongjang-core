package rcs

import (
	"context"
	"math"
	"math/cmplx"
	"runtime"
	"sort"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/em/ram"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// Polarization selects transmit/receive linear radar polarization.
type Polarization string

const (
	PolHH Polarization = "HH" // Horizontal transmit, Horizontal receive
	PolVV Polarization = "VV" // Vertical transmit, Vertical receive
	PolHV Polarization = "HV" // Horizontal transmit, Vertical receive (cross-pol)
)

// Config controls the PO + SBR + PTD electromagnetic RCS solver.
type Config struct {
	FreqHz          float64               `json:"freq_hz"`          // Radar carrier frequency [Hz] (default 10 GHz)
	Pol             Polarization          `json:"pol"`              // HH, VV, HV (default HH)
	DefaultRAM      *ram.Stack            `json:"-"`                // Default surface RAM (nil => bare PEC)
	ComponentRAM    map[uint32]*ram.Stack `json:"-"`                // Optional per-ComponentID RAM override
	EnableShadowing bool                  `json:"enable_shadowing"` // BVH self-shadowing for PO facets
	EnableSBR       bool                  `json:"enable_sbr"`       // Multi-bounce Shooting-and-Bouncing Rays
	SBRMaxBounces   int                   `json:"sbr_max_bounces"`  // Max bounces (2..4, default 3)
	SBRGridN        int                   `json:"sbr_grid_n"`       // Ray grid resolution per axis (default 48)
	EnablePTD       bool                  `json:"enable_ptd"`       // Ufimtsev PTD sharp-edge diffraction
	EdgeRAMFactor   float64               `json:"edge_ram_factor"`  // Edge diffraction multiplier [0..1] (1=PEC, 0.25=stealth treated)
	ParallelWorkers int                   `json:"parallel_workers"` // Concurrent sweep workers (0=NumCPU)
}

// DefaultConfig returns an X-band (10 GHz) HH PO+SBR+PTD solver configuration.
func DefaultConfig() Config {
	return Config{
		FreqHz:          10e9,
		Pol:             PolHH,
		EnableShadowing: true,
		EnableSBR:       true,
		SBRMaxBounces:   3,
		SBRGridN:        48,
		EnablePTD:       true,
		EdgeRAMFactor:   1.0,
	}
}

func (c Config) normalized() Config {
	if math.IsNaN(c.FreqHz) || math.IsInf(c.FreqHz, 0) || c.FreqHz <= 0 {
		c.FreqHz = 10e9
	}
	if c.Pol == "" {
		c.Pol = PolHH
	}
	if c.SBRMaxBounces < 2 {
		c.SBRMaxBounces = 3
	}
	if c.SBRMaxBounces > 4 {
		c.SBRMaxBounces = 4
	}
	if c.SBRGridN < 8 {
		c.SBRGridN = 48
	}
	if math.IsNaN(c.EdgeRAMFactor) || math.IsInf(c.EdgeRAMFactor, 0) || c.EdgeRAMFactor <= 0 {
		c.EdgeRAMFactor = 1.0
	}
	if c.ParallelWorkers <= 0 {
		c.ParallelWorkers = runtime.NumCPU()
		if c.ParallelWorkers < 1 {
			c.ParallelWorkers = 1
		}
	}
	return c
}

// AspectResult holds the electromagnetic RCS breakdown at one (azimuth, elevation) look angle.
type AspectResult struct {
	AzDeg     float64 `json:"az_deg"`
	ElDeg     float64 `json:"el_deg"`
	TotalM2   float64 `json:"total_m2"`
	TotalDBSM float64 `json:"total_dbsm"`
	POM2      float64 `json:"po_m2"`
	SBRM2     float64 `json:"sbr_m2"`
	PTDM2     float64 `json:"ptd_m2"`
	LitFacets int     `json:"lit_facets"`
	MultiHits int     `json:"multi_hits"`
}

// SectorBudget summarizes RCS statistics over an angular sector.
type SectorBudget struct {
	Name       string  `json:"name"`
	MedianM2   float64 `json:"median_m2"`
	MedianDBSM float64 `json:"median_dbsm"`
	MeanM2     float64 `json:"mean_m2"`
	MeanDBSM   float64 `json:"mean_dbsm"`
	PeakM2     float64 `json:"peak_m2"`
	PeakDBSM   float64 `json:"peak_dbsm"`
	PeakAzDeg  float64 `json:"peak_az_deg"`
}

// SweepResult holds a 360-degree polar sweep, sector budgets, and per-facet hot-spot dBsm map.
type SweepResult struct {
	FreqHz           float64        `json:"freq_hz"`
	Band             ram.Band       `json:"band"`
	Pol              Polarization   `json:"pol"`
	ElDeg            float64        `json:"el_deg"`
	Samples          []AspectResult `json:"samples"`
	Frontal          SectorBudget   `json:"frontal"`    // -30..+30 deg
	Beam             SectorBudget   `json:"beam"`       // 60..120 & 240..300 deg
	Rear             SectorBudget   `json:"rear"`       // 150..210 deg
	AllAspect        SectorBudget   `json:"all_aspect"` // 0..360 deg
	FacetHotspotDBSM []float32      `json:"-"`          // len == len(SurfaceMesh.Faces), frontal-sector hot-spot dBsm
}

// Solver evaluates monostatic and bistatic RCS on a pre-built BVH of a SurfaceMesh.
type Solver struct {
	BVH *BVH
	Cfg Config
}

// NewSolver creates a thread-safe RCS solver for pm with cfg.
func NewSolver(pm *SurfaceMesh, cfg Config) *Solver {
	return &Solver{
		BVH: BuildBVH(pm),
		Cfg: cfg.normalized(),
	}
}

// M2ToDBSM converts linear RCS [m^2] to dBsm (floored at -80 dBsm).
func M2ToDBSM(sigmaM2 float64) float64 {
	if math.IsNaN(sigmaM2) || math.IsInf(sigmaM2, 0) || sigmaM2 < 1e-8 {
		return -80.0
	}
	return 10.0 * math.Log10(sigmaM2)
}

// DBSMToM2 converts dBsm to linear RCS [m^2].
func DBSMToM2(dbsm float64) float64 {
	return math.Pow(10.0, dbsm/10.0)
}

// LookDirCAD returns the unit vector pointing FROM the target TOWARD the radar
// in standard CAD coordinates (+X aft, +Y starboard/right, +Z up):
//
//	az=0, el=0 => (-1, 0, 0) (bow/nose-on)
//	az=90, el=0 => (0, +1, 0) (starboard beam)
//	az=180, el=0 => (+1, 0, 0) (stern/tail-on)
//	el=+90 => (0, 0, +1) (directly above)
func LookDirCAD(azRad, elRad float64) math3d.Vec3 {
	se, ce := math.Sincos(elRad)
	sa, ca := math.Sincos(azRad)
	return math3d.Vec3{
		X: -ce * ca,
		Y: ce * sa,
		Z: se,
	}
}

// polBasis returns orthonormal (eH, eV) linear polarization basis vectors perpendicular to kToRadar.
func polBasis(kToRadar math3d.Vec3) (eH, eV math3d.Vec3) {
	up := math3d.Vec3{X: 0, Y: 0, Z: 1}
	eH = up.Cross(kToRadar)
	if eH.NormSq() < 1e-10 {
		eH = math3d.Vec3{X: 0, Y: 1, Z: 0}
	} else {
		eH = eH.Normalized()
	}
	eV = kToRadar.Cross(eH).Normalized()
	return eH, eV
}

func selectPolVectors(pol Polarization, kInc, kScat math3d.Vec3) (eInc, eRec math3d.Vec3) {
	eHi, eVi := polBasis(kInc)
	eHr, eVr := polBasis(kScat)
	switch pol {
	case PolVV:
		return eVi, eVr
	case PolHV:
		return eHi, eVr
	default: // PolHH
		return eHi, eHr
	}
}

func (s *Solver) stackForComp(compID uint32) *ram.Stack {
	if s.Cfg.ComponentRAM != nil {
		if st, ok := s.Cfg.ComponentRAM[compID]; ok {
			return st
		}
	}
	return s.Cfg.DefaultRAM
}

// cVec3 is a 3D complex electric field vector.
type cVec3 struct {
	X, Y, Z complex128
}

func cVec3FromReal(v math3d.Vec3, s complex128) cVec3 {
	return cVec3{complex(v.X, 0) * s, complex(v.Y, 0) * s, complex(v.Z, 0) * s}
}

func (c cVec3) dotReal(v math3d.Vec3) complex128 {
	return c.X*complex(v.X, 0) + c.Y*complex(v.Y, 0) + c.Z*complex(v.Z, 0)
}

func (c cVec3) add(o cVec3) cVec3 {
	return cVec3{c.X + o.X, c.Y + o.Y, c.Z + o.Z}
}

// poPolFactor computes the exact Physical Optics equivalent-current polarization
// projection factor for incident polarization eInc, receive polarization eRec,
// look direction kInc (toward radar), and facet outward normal n.
func poPolFactor(eInc, eRec, kInc, n math3d.Vec3, stack *ram.Stack, freqHz float64) complex128 {
	if stack == nil {
		return complex(eInc.Dot(eRec), 0)
	}
	cosI := kInc.Dot(n)
	if cosI < 0 {
		cosI = 0
	}
	if cosI > 1 {
		cosI = 1
	}
	resp := stack.Evaluate(freqHz, math.Acos(cosI))

	eTE := kInc.Cross(n)
	if eTE.NormSq() < 1e-12 {
		return (-resp.RTE) * complex(eInc.Dot(eRec), 0)
	}
	eTE = eTE.Normalized()
	eTM := eTE.Cross(kInc).Normalized()

	cTE := complex(eInc.Dot(eTE)*eRec.Dot(eTE), 0)
	cTM := complex(eInc.Dot(eTM)*eRec.Dot(eTM), 0)
	return (-resp.RTE)*cTE + resp.RTM*cTM
}

// reflectField applies local TE/TM Fresnel RAM reflection to incident complex field eIn
// arriving along unit propagation vector dIn (pointing toward surface) hitting normal n.
func reflectField(eIn cVec3, dIn, n math3d.Vec3, stack *ram.Stack, freqHz float64) (eOut cVec3, dOut math3d.Vec3, rEffMag float64) {
	cosI := -dIn.Dot(n)
	if cosI < 0 {
		cosI = 0
	}
	if cosI > 1 {
		cosI = 1
	}
	thetaI := math.Acos(cosI)
	dOut = dIn.Add(n.Scale(2.0 * cosI)).Normalized()

	var rTE, rTM complex128
	if stack == nil {
		rTE = complex(-1, 0)
		rTM = complex(1, 0)
	} else {
		resp := stack.Evaluate(freqHz, thetaI)
		rTE = resp.RTE
		rTM = resp.RTM
	}

	eTE := dIn.Cross(n)
	if eTE.NormSq() < 1e-12 {
		ref := math3d.Vec3{X: 1, Y: 0, Z: 0}
		if math.Abs(n.X) > 0.9 {
			ref = math3d.Vec3{X: 0, Y: 1, Z: 0}
		}
		eTE = n.Cross(ref).Normalized()
	} else {
		eTE = eTE.Normalized()
	}
	eTMIn := eTE.Cross(dIn).Normalized()
	eTMOut := eTE.Cross(dOut).Normalized()

	compTE := eIn.dotReal(eTE)
	compTM := eIn.dotReal(eTMIn)

	eOut = cVec3FromReal(eTE, rTE*compTE).add(cVec3FromReal(eTMOut, rTM*compTM))
	rEffMag = 0.5 * (cmplx.Abs(rTE) + cmplx.Abs(rTM))
	return eOut, dOut, rEffMag
}

func unitPhaseExp(phase float64) complex128 {
	s, c := math.Sincos(phase)
	return complex(c, s)
}

func cmplxNormSq(z complex128) float64 {
	r, im := real(z), imag(z)
	return r*r + im*im
}

// gordonTriangleIntegral computes the exact closed-form Gordon (1975) polygonal
// Physical Optics surface integral I = \iint_T exp(j * w . r) dS.
func gordonTriangleIntegral(tri *Tri, w math3d.Vec3) complex128 {
	n := tri.Normal
	wn := w.Dot(n)
	wPerp := math3d.Vec3{X: w.X - n.X*wn, Y: w.Y - n.Y*wn, Z: w.Z - n.Z*wn}
	wPerpSq := wPerp.X*wPerp.X + wPerp.Y*wPerp.Y + wPerp.Z*wPerp.Z

	if wPerpSq*tri.Area < 1e-8 {
		phase := w.Dot(tri.Centroid)
		s, c := math.Sincos(phase)
		return complex(tri.Area*c, tri.Area*s)
	}

	nxw := n.Cross(wPerp)
	v0, v1, v2 := tri.V0, tri.V1, tri.V2

	var sumRe, sumIm float64
	// Edge 0: v0 -> v1 (tri.E1)
	{
		e := tri.E1
		coeff := nxw.X*e.X + nxw.Y*e.Y + nxw.Z*e.Z
		halfArg := 0.5 * (w.X*e.X + w.Y*e.Y + w.Z*e.Z)
		if math.Abs(halfArg) > 1e-8 {
			coeff *= math.Sin(halfArg) / halfArg
		}
		phase := 0.5 * (w.X*(v0.X+v1.X) + w.Y*(v0.Y+v1.Y) + w.Z*(v0.Z+v1.Z))
		s, c := math.Sincos(phase)
		sumRe += coeff * c
		sumIm += coeff * s
	}
	// Edge 1: v1 -> v2 (tri.E2 - tri.E1)
	{
		ex, ey, ez := tri.E2.X-tri.E1.X, tri.E2.Y-tri.E1.Y, tri.E2.Z-tri.E1.Z
		coeff := nxw.X*ex + nxw.Y*ey + nxw.Z*ez
		halfArg := 0.5 * (w.X*ex + w.Y*ey + w.Z*ez)
		if math.Abs(halfArg) > 1e-8 {
			coeff *= math.Sin(halfArg) / halfArg
		}
		phase := 0.5 * (w.X*(v1.X+v2.X) + w.Y*(v1.Y+v2.Y) + w.Z*(v1.Z+v2.Z))
		s, c := math.Sincos(phase)
		sumRe += coeff * c
		sumIm += coeff * s
	}
	// Edge 2: v2 -> v0 (-tri.E2)
	{
		ex, ey, ez := -tri.E2.X, -tri.E2.Y, -tri.E2.Z
		coeff := nxw.X*ex + nxw.Y*ey + nxw.Z*ez
		halfArg := 0.5 * (w.X*ex + w.Y*ey + w.Z*ez)
		if math.Abs(halfArg) > 1e-8 {
			coeff *= math.Sin(halfArg) / halfArg
		}
		phase := 0.5 * (w.X*(v2.X+v0.X) + w.Y*(v2.Y+v0.Y) + w.Z*(v2.Z+v0.Z))
		s, c := math.Sincos(phase)
		sumRe += coeff * c
		sumIm += coeff * s
	}
	// sum / (i * wPerpSq) == (sumIm / wPerpSq) - i * (sumRe / wPerpSq)
	inv := 1.0 / wPerpSq
	return complex(sumIm*inv, -sumRe*inv)
}

// SolveAspect evaluates monostatic RCS at look angle (azRad, elRad) in CAD frame.
// If facetEnergy is non-nil (length >= NumFaces), per-face RCS contribution [m^2] is added to it.
func (s *Solver) SolveAspect(azRad, elRad float64, facetEnergy []float64) AspectResult {
	kInc := LookDirCAD(azRad, elRad)
	res := s.solvePair(kInc, kInc, facetEnergy)
	res.AzDeg = azRad * 180.0 / math.Pi
	res.ElDeg = elRad * 180.0 / math.Pi
	return res
}

// SolveBistatic evaluates bistatic RCS for incident radar direction (azInc, elInc)
// and receiver direction (azScat, elScat).
func (s *Solver) SolveBistatic(azIncRad, elIncRad, azScatRad, elScatRad float64) AspectResult {
	kInc := LookDirCAD(azIncRad, elIncRad)
	kScat := LookDirCAD(azScatRad, elScatRad)
	res := s.solvePair(kInc, kScat, nil)
	res.AzDeg = azScatRad * 180.0 / math.Pi
	res.ElDeg = elScatRad * 180.0 / math.Pi
	return res
}

func (s *Solver) solvePair(kInc, kScat math3d.Vec3, facetEnergy []float64) AspectResult {
	if s.BVH == nil || len(s.BVH.Tris) == 0 {
		return AspectResult{TotalDBSM: -80.0}
	}
	k0 := ram.WaveNumber(s.Cfg.FreqHz)
	eInc, eRec := selectPolVectors(s.Cfg.Pol, kInc, kScat)
	w := kInc.Add(kScat).Scale(k0)

	// 1. Physical Optics (PO) exact Gordon facet integration.
	var sPO complex128
	litCount := 0
	const epsShadow = 1e-4
	invSqrtPi := 1.0 / math.Sqrt(math.Pi)
	invKInc := precomputeInvDir(kInc)

	for i := range s.BVH.Tris {
		tri := &s.BVH.Tris[i]
		cosInc := tri.Normal.Dot(kInc)
		if cosInc <= 1e-9 {
			continue
		}
		if s.Cfg.EnableShadowing {
			orig := tri.Centroid.Add(tri.Normal.Scale(epsShadow))
			if s.BVH.occludedPrecomp(orig, kInc, invKInc, epsShadow, 1e9) {
				continue
			}
		}
		litCount++

		stack := s.stackForComp(tri.CompID)
		rPol := poPolFactor(eInc, eRec, kInc, tri.Normal, stack, s.Cfg.FreqHz)
		if cmplxNormSq(rPol) < 1e-24 {
			continue
		}

		I := gordonTriangleIntegral(tri, w)
		si := complex(0, k0*invSqrtPi*cosInc) * rPol * I
		sPO += si

		if facetEnergy != nil && int(tri.FaceID) < len(facetEnergy) {
			facetEnergy[tri.FaceID] += cmplxNormSq(si)
		}
	}

	// 2. Shooting-and-Bouncing Rays (SBR) multi-bounce (bounces 2..SBRMaxBounces).
	var sSBR complex128
	multiHits := 0
	if s.Cfg.EnableSBR {
		sSBR, multiHits = s.solveSBR(kInc, kScat, eInc, eRec, k0, facetEnergy)
	}

	// 3. Physical Theory of Diffraction (PTD / Ufimtsev) sharp-edge fringe waves.
	var sPTD complex128
	if s.Cfg.EnablePTD && len(s.BVH.SharpEdges) > 0 {
		sPTD = s.solvePTD(kInc, kScat, eInc, eRec, k0)
	}

	sTot := sPO + sSBR + sPTD
	poM2 := cmplxNormSq(sPO)
	sbrM2 := cmplxNormSq(sSBR)
	ptdM2 := cmplxNormSq(sPTD)
	totM2 := cmplxNormSq(sTot)

	return AspectResult{
		TotalM2:   totM2,
		TotalDBSM: M2ToDBSM(totM2),
		POM2:      poM2,
		SBRM2:     sbrM2,
		PTDM2:     ptdM2,
		LitFacets: litCount,
		MultiHits: multiHits,
	}
}

// solveSBR shoots a uniform ray-tube grid perpendicular to kInc, tracks multi-bounce
// reflections (2..SBRMaxBounces) with full TE/TM RAM Fresnel updates, and integrates
// exit-ray PO contribution toward kScat for every ray undergoing >= 2 bounces.
func (s *Solver) solveSBR(kInc, kScat, eInc, eRec math3d.Vec3, k0 float64, facetEnergy []float64) (complex128, int) {
	bb := s.BVH.RootBBox
	if bb.IsEmpty() {
		return 0, 0
	}
	uAxis, vAxis := polBasis(kInc)
	center := bb.Center()
	diag := bb.Size().Norm()
	if diag < 1e-6 {
		return 0, 0
	}

	corners := [8]math3d.Vec3{
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Min.Z},
		{X: bb.Min.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Min.Y, Z: bb.Max.Z},
		{X: bb.Min.X, Y: bb.Max.Y, Z: bb.Max.Z},
		{X: bb.Max.X, Y: bb.Max.Y, Z: bb.Max.Z},
	}
	uMin, uMax := math.Inf(1), math.Inf(-1)
	vMin, vMax := math.Inf(1), math.Inf(-1)
	kMax := math.Inf(-1)
	for _, c := range corners {
		rel := c.Sub(center)
		u := rel.Dot(uAxis)
		v := rel.Dot(vAxis)
		kp := rel.Dot(kInc)
		if u < uMin {
			uMin = u
		}
		if u > uMax {
			uMax = u
		}
		if v < vMin {
			vMin = v
		}
		if v > vMax {
			vMax = v
		}
		if kp > kMax {
			kMax = kp
		}
	}

	du := (uMax - uMin) / float64(s.Cfg.SBRGridN)
	dv := (vMax - vMin) / float64(s.Cfg.SBRGridN)
	if du < 1e-9 || dv < 1e-9 {
		return 0, 0
	}
	dArea := du * dv
	launchDist := kMax + 0.5*diag + 0.5
	launchPlaneOrigin := center.Add(kInc.Scale(launchDist))
	d0 := kInc.Neg()

	const epsRay = 1e-4
	invSqrtPi := 1.0 / math.Sqrt(math.Pi)
	tubeSize := math.Sqrt(dArea)
	halfK0Tube := 0.5 * k0 * tubeSize
	invD0 := precomputeInvDir(d0)
	invKScat := precomputeInvDir(kScat)

	var sSBR complex128
	multiHits := 0
	launchRef := launchPlaneOrigin.Dot(kInc)
	initEField := cVec3FromReal(eInc, 1)

	for iu := 0; iu < s.Cfg.SBRGridN; iu++ {
		u := uMin + (float64(iu)+0.5)*du
		uBase := launchPlaneOrigin.Add(uAxis.Scale(u))
		for iv := 0; iv < s.Cfg.SBRGridN; iv++ {
			v := vMin + (float64(iv)+0.5)*dv
			orig := uBase.Add(vAxis.Scale(v))
			hit, ok := s.BVH.intersectPrecomp(orig, d0, invD0, epsRay, 1e9)
			if !ok {
				continue
			}

			dir := d0
			eField := initEField
			pathLen := 0.0

			var lastHit Hit
			var lastDirIn math3d.Vec3
			bounces := 0

			for b := 0; b < s.Cfg.SBRMaxBounces; b++ {
				if b > 0 {
					hit, ok = s.BVH.Intersect(orig, dir, epsRay, 1e9)
					if !ok {
						break
					}
				}
				n := hit.Normal
				if dir.Dot(n) > 0 {
					n = n.Neg()
				}
				pathLen += hit.T
				tri := &s.BVH.Tris[hit.TriIdx]
				stack := s.stackForComp(tri.CompID)
				eNext, dNext, _ := reflectField(eField, dir, n, stack, s.Cfg.FreqHz)

				lastHit = hit
				lastHit.Normal = n
				lastDirIn = dir
				eField = eNext
				dir = dNext
				orig = hit.Point.Add(n.Scale(epsRay))
				bounces++
			}

			if bounces >= 2 {
				multiHits++
				exitOrig := lastHit.Point.Add(lastHit.Normal.Scale(epsRay))
				cosScat := lastHit.Normal.Dot(kScat)
				if cosScat <= 1e-6 {
					continue
				}
				if s.BVH.occludedPrecomp(exitOrig, kScat, invKScat, epsRay, 1e9) {
					continue
				}
				align := dir.Dot(kScat)
				if align < 0.70 {
					continue
				}
				sinAng := math.Sqrt(math.Max(0, 1.0-align*align))
				arg := halfK0Tube * sinAng
				beamWeight := 1.0
				if arg > 1e-6 {
					beamWeight = math.Sin(arg) / arg
				}
				cosIn := math.Max(1e-3, -lastDirIn.Dot(lastHit.Normal))
				phase := k0 * (launchRef - pathLen + kScat.Dot(lastHit.Point))
				polAmp := -eField.dotReal(eRec)
				contrib := complex(0, k0*invSqrtPi*dArea*(cosScat/cosIn)*beamWeight) * polAmp * unitPhaseExp(phase)
				sSBR += contrib

				if facetEnergy != nil {
					tri := &s.BVH.Tris[lastHit.TriIdx]
					if int(tri.FaceID) < len(facetEnergy) {
						facetEnergy[tri.FaceID] += cmplxNormSq(contrib)
					}
				}
			}
		}
	}
	return sSBR, multiHits
}

// solvePTD computes Ufimtsev Physical Theory of Diffraction (PTD) sharp-edge fringe-wave
// scattering using the Michaeli/Knott Incremental Length Diffraction Coefficient (ILDC).
func (s *Solver) solvePTD(kInc, kScat, eInc, eRec math3d.Vec3, k0 float64) complex128 {
	w := kInc.Add(kScat).Scale(k0)
	var sPTD complex128
	const epsShadow = 1e-3
	invSqrtPi := 1.0 / math.Sqrt(math.Pi)
	invKInc := precomputeInvDir(kInc)

	defaultRAMScale := s.Cfg.EdgeRAMFactor
	if s.Cfg.DefaultRAM != nil {
		resp := s.Cfg.DefaultRAM.Evaluate(s.Cfg.FreqHz, 0.25)
		defaultRAMScale *= 0.5 * (cmplx.Abs(resp.RTE) + cmplx.Abs(resp.RTM))
	}
	var compRAMScale map[uint32]float64
	if len(s.Cfg.ComponentRAM) > 0 {
		compRAMScale = make(map[uint32]float64, len(s.Cfg.ComponentRAM))
		for cid, st := range s.Cfg.ComponentRAM {
			sc := s.Cfg.EdgeRAMFactor
			if st != nil {
				resp := st.Evaluate(s.Cfg.FreqHz, 0.25)
				sc *= 0.5 * (cmplx.Abs(resp.RTE) + cmplx.Abs(resp.RTM))
			}
			compRAMScale[cid] = sc
		}
	}

	for i := range s.BVH.SharpEdges {
		e := &s.BVH.SharpEdges[i]
		lit1 := e.N1.Dot(kInc) > 0
		lit2 := e.N2.Dot(kInc) > 0
		if !lit1 && !lit2 {
			continue
		}
		bisect := e.N1.Add(e.N2)
		if bisect.NormSq() < 1e-8 {
			bisect = e.N1
		} else {
			bisect = bisect.Normalized()
		}
		if s.Cfg.EnableShadowing && s.BVH.occludedPrecomp(e.Mid.Add(bisect.Scale(epsShadow)), kInc, invKInc, epsShadow, 1e9) {
			continue
		}

		cosBeta := e.Dir.Dot(kInc)
		sin2Beta := math.Max(1e-4, 1.0-cosBeta*cosBeta)

		halfArg := 0.5 * w.Dot(e.Dir) * e.Len
		sinc := 1.0
		if math.Abs(halfArg) > 1e-8 {
			sinc = math.Sin(halfArg) / halfArg
		}

		nWedge := e.WedgeRad / math.Pi
		if nWedge <= 1.01 {
			continue
		}
		ePar := eInc.Dot(e.Dir) * eRec.Dot(e.Dir)
		ePerp := (eInc.Cross(e.Dir)).Dot(eRec.Cross(e.Dir))
		wedgeGain := math.Sin(math.Pi/nWedge) / nWedge
		polWeight := (ePar - 0.5*ePerp) * wedgeGain

		ramScale := defaultRAMScale
		if compRAMScale != nil {
			if sc, ok := compRAMScale[e.CompID]; ok {
				ramScale = sc
			}
		}

		amp := (0.5 * invSqrtPi / math.Sqrt(sin2Beta)) * e.Len * polWeight * ramScale * sinc
		s, c := math.Sincos(w.Dot(e.Mid))
		sPTD += complex(amp*c, amp*s)
	}
	return sPTD
}

// Sweep360 runs a concurrent 360-degree azimuth sweep at fixed elevation elDeg [deg]
// with angular step stepDeg [deg] (e.g. 2.0 or 5.0 deg).
func (s *Solver) Sweep360(ctx context.Context, elDeg, stepDeg float64) (*SweepResult, error) {
	if math.IsNaN(elDeg) || math.IsInf(elDeg, 0) {
		elDeg = 0
	}
	if math.IsNaN(stepDeg) || math.IsInf(stepDeg, 0) || stepDeg <= 0 {
		stepDeg = 5.0
	}
	if stepDeg < 0.5 {
		stepDeg = 0.5
	}
	nSteps := int(math.Round(360.0 / stepDeg))
	if nSteps < 4 {
		nSteps = 4
	}
	if nSteps > 720 {
		nSteps = 720
	}
	actualStep := 360.0 / float64(nSteps)
	elRad := elDeg * math.Pi / 180.0

	samples := make([]AspectResult, nSteps)
	nFaces := 0
	if s.BVH != nil {
		nFaces = s.BVH.NumFaces
	}

	workers := s.Cfg.ParallelWorkers
	if workers > nSteps {
		workers = nSteps
	}

	type workerAccum struct {
		frontalEnergy []float64
		frontalCount  int
	}
	accums := make([]workerAccum, workers)
	for w := 0; w < workers; w++ {
		if nFaces > 0 {
			accums[w].frontalEnergy = make([]float64, nFaces)
		}
	}

	jobs := make(chan int, nSteps)
	for i := 0; i < nSteps; i++ {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			for idx := range jobs {
				if ctx != nil {
					if err := ctx.Err(); err != nil {
						errOnce.Do(func() { firstErr = err })
						return
					}
				}
				azDeg := float64(idx) * actualStep
				azRad := azDeg * math.Pi / 180.0
				inFrontal := azDeg <= 30.0 || azDeg >= 330.0
				var fe []float64
				if inFrontal && nFaces > 0 {
					fe = accums[wid].frontalEnergy
					accums[wid].frontalCount++
				}
				samples[idx] = s.SolveAspect(azRad, elRad, fe)
				samples[idx].AzDeg = azDeg
			}
		}(w)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}

	hotspots := make([]float32, nFaces)
	totalFrontal := 0
	merged := make([]float64, nFaces)
	for w := 0; w < workers; w++ {
		totalFrontal += accums[w].frontalCount
		for f := 0; f < nFaces; f++ {
			merged[f] += accums[w].frontalEnergy[f]
		}
	}
	if totalFrontal < 1 {
		totalFrontal = 1
	}
	for f := 0; f < nFaces; f++ {
		hotspots[f] = float32(M2ToDBSM(merged[f] / float64(totalFrontal)))
	}

	var frontalS, beamS, rearS []AspectResult
	for _, sm := range samples {
		az := math.Mod(sm.AzDeg+360.0, 360.0)
		switch {
		case az <= 30.0 || az >= 330.0:
			frontalS = append(frontalS, sm)
		case (az >= 60.0 && az <= 120.0) || (az >= 240.0 && az <= 300.0):
			beamS = append(beamS, sm)
		case az >= 150.0 && az <= 210.0:
			rearS = append(rearS, sm)
		}
	}

	return &SweepResult{
		FreqHz:           s.Cfg.FreqHz,
		Band:             ram.BandForFreq(s.Cfg.FreqHz),
		Pol:              s.Cfg.Pol,
		ElDeg:            elDeg,
		Samples:          samples,
		Frontal:          computeSectorBudget("Frontal (±30°)", frontalS),
		Beam:             computeSectorBudget("Beam/Side (60°–120°)", beamS),
		Rear:             computeSectorBudget("Rear (150°–210°)", rearS),
		AllAspect:        computeSectorBudget("All-Aspect (360°)", samples),
		FacetHotspotDBSM: hotspots,
	}, nil
}

func computeSectorBudget(name string, samples []AspectResult) SectorBudget {
	b := SectorBudget{Name: name}
	if len(samples) == 0 {
		b.MedianDBSM = -80
		b.MeanDBSM = -80
		b.PeakDBSM = -80
		return b
	}
	vals := make([]float64, len(samples))
	sum := 0.0
	peak := -1.0
	peakAz := 0.0
	for i, s := range samples {
		vals[i] = s.TotalM2
		sum += s.TotalM2
		if s.TotalM2 > peak {
			peak = s.TotalM2
			peakAz = s.AzDeg
		}
	}
	sort.Float64s(vals)
	mid := len(vals) / 2
	med := vals[mid]
	if len(vals)%2 == 0 {
		med = 0.5 * (vals[mid-1] + vals[mid])
	}
	mean := sum / float64(len(samples))
	b.MedianM2 = med
	b.MedianDBSM = M2ToDBSM(med)
	b.MeanM2 = mean
	b.MeanDBSM = M2ToDBSM(mean)
	b.PeakM2 = peak
	b.PeakDBSM = M2ToDBSM(peak)
	b.PeakAzDeg = peakAz
	return b
}
