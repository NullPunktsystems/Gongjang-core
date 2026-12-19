package composites

import (
	"errors"
	"fmt"
	"math"
)

// DefaultAdhesiveFilmGm2PerInterface is the default structural epoxy film
// adhesive areal density per face-to-core bondline (180 g/m^2, e.g. FM 300-2M).
const DefaultAdhesiveFilmGm2PerInterface = 180.0

// PlyLayer defines one oriented lamina in a composite stack.
type PlyLayer struct {
	MaterialID     string       `json:"material_id"`
	CustomMaterial *PlyMaterial `json:"custom_material,omitempty"`
	AngleDeg       float64      `json:"angle_deg"`
	DropOffEndFrac float64      `json:"drop_off_end_frac,omitempty"` // Optional [0..1] termination fraction along panel length (0 or 1 = full length)
}

// ResolveMaterial resolves either CustomMaterial or a built-in catalog ply.
func (p PlyLayer) ResolveMaterial() (PlyMaterial, error) {
	if !isFinite(p.AngleDeg) || !isFinite(p.DropOffEndFrac) {
		return PlyMaterial{}, errors.New("composites: non-finite ply angle or drop-off fraction")
	}
	if p.DropOffEndFrac < 0 || p.DropOffEndFrac > 1.0 {
		return PlyMaterial{}, fmt.Errorf("composites: drop_off_end_frac must be in [0, 1] (got %g)", p.DropOffEndFrac)
	}
	var mat PlyMaterial
	if p.CustomMaterial != nil {
		mat = *p.CustomMaterial
	} else {
		var ok bool
		mat, ok = LookupPly(p.MaterialID)
		if !ok {
			return PlyMaterial{}, fmt.Errorf("composites: unknown ply material %q", p.MaterialID)
		}
	}
	if err := ValidatePlyMaterial(mat); err != nil {
		return PlyMaterial{}, err
	}
	if mat.Eps1t <= 0 {
		mat.Eps1t = mat.XtMPa / (mat.E1GPa * 1e3)
	}
	if mat.Eps1c <= 0 {
		mat.Eps1c = mat.XcMPa / (mat.E1GPa * 1e3)
	}
	if mat.Eps2t <= 0 {
		mat.Eps2t = mat.YtMPa / (mat.E2GPa * 1e3)
	}
	if mat.Eps2c <= 0 {
		mat.Eps2c = mat.YcMPa / (mat.E2GPa * 1e3)
	}
	if mat.Gamma12u <= 0 {
		mat.Gamma12u = mat.S12MPa / (mat.G12GPa * 1e3)
	}
	return mat, nil
}

// SandwichCoreLayer defines an optional structural foam or honeycomb core plus
// face-to-core structural adhesive bondlines.
type SandwichCoreLayer struct {
	MaterialID             string        `json:"material_id"`
	CustomMaterial         *CoreMaterial `json:"custom_material,omitempty"`
	ThicknessMM            float64       `json:"thickness_mm"`
	AdhesiveFilmGm2PerSide float64       `json:"adhesive_film_gm2_per_side,omitempty"` // 0 defaults to 180 g/m^2; <0 disables adhesive mass
}

// ResolveCore resolves either CustomMaterial or a built-in sandwich core.
func (c SandwichCoreLayer) ResolveCore() (CoreMaterial, float64, error) {
	if !isFinite(c.ThicknessMM) || c.ThicknessMM <= 0 {
		return CoreMaterial{}, 0, fmt.Errorf("composites: core thickness_mm must be finite and > 0 (got %g)", c.ThicknessMM)
	}
	if !isFinite(c.AdhesiveFilmGm2PerSide) {
		return CoreMaterial{}, 0, errors.New("composites: non-finite adhesive_film_gm2_per_side")
	}
	var mat CoreMaterial
	if c.CustomMaterial != nil {
		mat = *c.CustomMaterial
	} else {
		var ok bool
		mat, ok = LookupCore(c.MaterialID)
		if !ok {
			return CoreMaterial{}, 0, fmt.Errorf("composites: unknown core material %q", c.MaterialID)
		}
	}
	if err := ValidateCoreMaterial(mat); err != nil {
		return CoreMaterial{}, 0, err
	}
	adh := c.AdhesiveFilmGm2PerSide
	if adh == 0 {
		adh = DefaultAdhesiveFilmGm2PerInterface
	} else if adh < 0 {
		adh = 0
	}
	return mat, adh, nil
}

// Laminate specifies a monolithic or sandwich composite layup schedule.
//
// Stack expansion rules:
//   - Monolithic (Core == nil):
//     If Symmetric is true, Plies is the half-stack [p_0 .. p_{k-1}] mirrored to
//     [p_0 .. p_{k-1}, p_{k-1} .. p_0]. Otherwise Plies is used bottom-to-top directly.
//   - Sandwich (Core != nil):
//     If len(BottomPlies) > 0, BottomPlies sits below Core (-z) and Plies sits above Core (+z).
//     Otherwise Plies forms the outer bottom facesheet [p_0 .. p_{k-1}] below Core,
//     and if Symmetric is true (recommended), the upper facesheet mirrors it [p_{k-1} .. p_0]
//     above Core so mid-plane coupling B = 0; if Symmetric is false, Plies is repeated
//     in the same order [p_0 .. p_{k-1}] above Core.
type Laminate struct {
	ID                  string             `json:"id"`
	Name                string             `json:"name,omitempty"`
	Plies               []PlyLayer         `json:"plies"`
	Symmetric           bool               `json:"symmetric"`
	Core                *SandwichCoreLayer `json:"core,omitempty"`
	BottomPlies         []PlyLayer         `json:"bottom_plies,omitempty"`
	ExtraSurfaceFilmGm2 float64            `json:"extra_surface_film_gm2,omitempty"` // Optional lightning-strike mesh / primer / paint (g/m^2)
}

type resolvedLayer struct {
	isCore   bool
	zone     string // "MONOLITHIC" | "BOT_FACE" | "CORE" | "TOP_FACE"
	plyIndex int    // 0-based structural ply index (-1 for core)
	plyLayer PlyLayer
	plyMat   PlyMaterial
	coreMat  CoreMaterial
	zBotM    float64
	zTopM    float64
	sinA     float64
	cosA     float64
	qBar     [3][3]float64 // Pa
	alphaXY  [3]float64    // 1/C in laminate axes
	betaXY   [3]float64    // 1/%M in laminate axes
}

// expandLayers resolves all plies and optional sandwich core from bottom (-H/2) to top (+H/2).
func (lam Laminate) expandLayers() (layers []resolvedLayer, totalThickMM, faceThickMM, coreThickMM, arealGm2 float64, maxCureTempC float64, err error) {
	if len(lam.Plies) == 0 {
		return nil, 0, 0, 0, 0, 0, errors.New("composites: laminate requires at least 1 ply")
	}
	if !isFinite(lam.ExtraSurfaceFilmGm2) || lam.ExtraSurfaceFilmGm2 < 0 {
		return nil, 0, 0, 0, 0, 0, errors.New("composites: extra_surface_film_gm2 must be finite and >= 0")
	}

	var coreMat CoreMaterial
	var adhPerSideGm2 float64
	if lam.Core != nil {
		coreMat, adhPerSideGm2, err = lam.Core.ResolveCore()
		if err != nil {
			return nil, 0, 0, 0, 0, 0, err
		}
		coreThickMM = lam.Core.ThicknessMM
	}

	capHint := len(lam.Plies)
	if lam.Core == nil {
		if lam.Symmetric {
			capHint = 2 * len(lam.Plies)
		}
	} else {
		if len(lam.BottomPlies) > 0 {
			capHint = len(lam.BottomPlies) + len(lam.Plies) + 1
		} else {
			capHint = 2*len(lam.Plies) + 1
		}
	}

	raw := make([]resolvedLayer, 0, capHint)
	plyCounter := 0
	addPly := func(pl PlyLayer, zone string) error {
		mat, rErr := pl.ResolveMaterial()
		if rErr != nil {
			return rErr
		}
		qBar, aXY, bXY, sinA, cosA := computeQBarAndExpansion(mat, pl.AngleDeg)
		raw = append(raw, resolvedLayer{
			isCore:   false,
			zone:     zone,
			plyIndex: plyCounter,
			plyLayer: pl,
			plyMat:   mat,
			sinA:     sinA,
			cosA:     cosA,
			qBar:     qBar,
			alphaXY:  aXY,
			betaXY:   bXY,
		})
		plyCounter++
		faceThickMM += mat.CuredThickMM
		arealGm2 += mat.EffectiveArealWeightGm2()
		if mat.CureTempC > maxCureTempC {
			maxCureTempC = mat.CureTempC
		}
		return nil
	}

	if lam.Core == nil {
		for _, pl := range lam.Plies {
			if err := addPly(pl, "MONOLITHIC"); err != nil {
				return nil, 0, 0, 0, 0, 0, err
			}
		}
		if lam.Symmetric {
			for i := len(lam.Plies) - 1; i >= 0; i-- {
				if err := addPly(lam.Plies[i], "MONOLITHIC"); err != nil {
					return nil, 0, 0, 0, 0, 0, err
				}
			}
		}
	} else {
		botSrc := lam.Plies
		if len(lam.BottomPlies) > 0 {
			botSrc = lam.BottomPlies
		}
		for _, pl := range botSrc {
			if err := addPly(pl, "BOT_FACE"); err != nil {
				return nil, 0, 0, 0, 0, 0, err
			}
		}
		// Isotropic low-modulus core contribution to [A B; B D].
		eCorePa := math.Max(coreMat.InPlaneEMPa, 0.5) * 1e6
		nuCore := 0.25
		q11c := eCorePa / (1.0 - nuCore*nuCore)
		q12c := nuCore * q11c
		q66c := eCorePa / (2.0 * (1.0 + nuCore))
		raw = append(raw, resolvedLayer{
			isCore:   true,
			zone:     "CORE",
			plyIndex: -1,
			coreMat:  coreMat,
			qBar: [3][3]float64{
				{q11c, q12c, 0},
				{q12c, q11c, 0},
				{0, 0, q66c},
			},
		})
		arealGm2 += coreThickMM*coreMat.DensityKgM3 + 2.0*adhPerSideGm2
		if len(lam.BottomPlies) == 0 && lam.Symmetric {
			for i := len(lam.Plies) - 1; i >= 0; i-- {
				if err := addPly(lam.Plies[i], "TOP_FACE"); err != nil {
					return nil, 0, 0, 0, 0, 0, err
				}
			}
		} else {
			for _, pl := range lam.Plies {
				if err := addPly(pl, "TOP_FACE"); err != nil {
					return nil, 0, 0, 0, 0, 0, err
				}
			}
		}
	}

	arealGm2 += lam.ExtraSurfaceFilmGm2
	totalThickMM = faceThickMM + coreThickMM
	curZ := -0.5 * (totalThickMM * 1e-3)
	for i := range raw {
		var dz float64
		if raw[i].isCore {
			dz = coreThickMM * 1e-3
		} else {
			dz = raw[i].plyMat.CuredThickMM * 1e-3
		}
		raw[i].zBotM = curZ
		raw[i].zTopM = curZ + dz
		curZ += dz
	}
	return raw, totalThickMM, faceThickMM, coreThickMM, arealGm2, maxCureTempC, nil
}

// computeQBarAndExpansion builds the transformed reduced stiffness [\bar{Q}] in Pa
// and transformed CTE/CME vectors (\alpha_x, \alpha_y, \alpha_{xy}) in laminate coordinates.
func computeQBarAndExpansion(mat PlyMaterial, angleDeg float64) (qBar [3][3]float64, alphaXY, betaXY [3]float64, sinA, cosA float64) {
	e1 := mat.E1GPa * 1e9
	e2 := mat.E2GPa * 1e9
	g12 := mat.G12GPa * 1e9
	nu12 := mat.Nu12
	nu21 := nu12 * (e2 / e1)
	denom := 1.0 - nu12*nu21

	q11 := e1 / denom
	q22 := e2 / denom
	q12 := nu12 * e2 / denom
	q66 := g12

	rad := angleDeg * math.Pi / 180.0
	n, m := math.Sincos(rad)
	sinA, cosA = n, m
	m2, n2 := m*m, n*n
	m3, n3 := m2*m, n2*n
	m4, n4 := m2*m2, n2*n2

	qb11 := q11*m4 + 2.0*(q12+2.0*q66)*m2*n2 + q22*n4
	qb22 := q11*n4 + 2.0*(q12+2.0*q66)*m2*n2 + q22*m4
	qb12 := (q11+q22-4.0*q66)*m2*n2 + q12*(m4+n4)
	qb66 := (q11+q22-2.0*q12-2.0*q66)*m2*n2 + q66*(m4+n4)
	qb16 := (q11-q12-2.0*q66)*n*m3 + (q12-q22+2.0*q66)*n3*m
	qb26 := (q11-q12-2.0*q66)*n3*m + (q12-q22+2.0*q66)*n*m3

	qBar = [3][3]float64{
		{qb11, qb12, qb16},
		{qb12, qb22, qb26},
		{qb16, qb26, qb66},
	}

	// Engineering shear thermal expansion: \gamma_{xy}^{th} = 2 * (\alpha_1 - \alpha_2) * m * n * \Delta T.
	alphaXY = [3]float64{
		mat.Alpha1PerC*m2 + mat.Alpha2PerC*n2,
		mat.Alpha1PerC*n2 + mat.Alpha2PerC*m2,
		2.0 * (mat.Alpha1PerC - mat.Alpha2PerC) * m * n,
	}
	betaXY = [3]float64{
		mat.Beta1*m2 + mat.Beta2*n2,
		mat.Beta1*n2 + mat.Beta2*m2,
		2.0 * (mat.Beta1 - mat.Beta2) * m * n,
	}
	return qBar, alphaXY, betaXY, sinA, cosA
}

// CLTProperties holds the assembled 6x6 [A B; B D] stiffness and compliance
// matrices, effective engineering moduli, areal density, and cure-warpage checks.
type CLTProperties struct {
	A                         [3][3]float64 `json:"a_nm"`  // Extensional stiffness (N/m)
	B                         [3][3]float64 `json:"b_n"`   // Bending-extension coupling (N)
	D                         [3][3]float64 `json:"d_nm"`  // Bending stiffness (N*m)
	ABD                       [6][6]float64 `json:"abd"`   // Full 6x6 stiffness matrix
	Compliance                [6][6]float64 `json:"compliance"`
	NumStructuralPlies        int           `json:"num_structural_plies"`
	TotalThicknessMM          float64       `json:"total_thickness_mm"`
	FacesheetThicknessMM      float64       `json:"facesheet_thickness_mm"`
	CoreThicknessMM           float64       `json:"core_thickness_mm"`
	ArealDensityGm2           float64       `json:"areal_density_gm2"`
	ArealDensityKgM2          float64       `json:"areal_density_kg_m2"`
	ExGPa                     float64       `json:"ex_gpa"`
	EyGPa                     float64       `json:"ey_gpa"`
	GxyGPa                    float64       `json:"gxy_gpa"`
	NuXY                      float64       `json:"nu_xy"`
	NuYX                      float64       `json:"nu_yx"`
	FacesheetExGPa            float64       `json:"facesheet_ex_gpa"`
	FacesheetEyGPa            float64       `json:"facesheet_ey_gpa"`
	FacesheetGxyGPa           float64       `json:"facesheet_gxy_gpa"`
	IsSymmetric               bool          `json:"is_symmetric"`
	IsBalanced                bool          `json:"is_balanced"`
	CureWarpageRisk           bool          `json:"cure_warpage_risk"`
	ThermalCureCurvature1PerM [3]float64    `json:"thermal_cure_curvature_1_per_m"`
}

// EvaluateCLT assembles the 6x6 Classical Laminate Theory [A B; B D] matrix,
// effective engineering moduli, areal weight, and thermal/hygroscopic warpage flags.
func EvaluateCLT(lam Laminate) (CLTProperties, error) {
	layers, totalMM, faceMM, coreMM, arealGm2, maxCureC, err := lam.expandLayers()
	if err != nil {
		return CLTProperties{}, err
	}
	return evaluateCLTFromLayers(layers, totalMM, faceMM, coreMM, arealGm2, maxCureC)
}

func evaluateCLTFromLayers(layers []resolvedLayer, totalMM, faceMM, coreMM, arealGm2, maxCureC float64) (CLTProperties, error) {

	var aMat, bMat, dMat [3][3]float64
	var nThermal, mThermal [3]float64
	deltaTCure := 22.0 - math.Max(maxCureC, 120.0) // Cooldown from cure hold to 22 C ambient

	numPlies := 0
	for _, lyr := range layers {
		if !lyr.isCore {
			numPlies++
		}
		dz1 := lyr.zTopM - lyr.zBotM
		dz2 := 0.5 * (lyr.zTopM*lyr.zTopM - lyr.zBotM*lyr.zBotM)
		dz3 := (1.0 / 3.0) * (lyr.zTopM*lyr.zTopM*lyr.zTopM - lyr.zBotM*lyr.zBotM*lyr.zBotM)

		for r := 0; r < 3; r++ {
			var qAlpha float64
			for c := 0; c < 3; c++ {
				q := lyr.qBar[r][c]
				aMat[r][c] += q * dz1
				bMat[r][c] += q * dz2
				dMat[r][c] += q * dz3
				qAlpha += q * lyr.alphaXY[c] * deltaTCure
			}
			nThermal[r] += qAlpha * dz1
			mThermal[r] += qAlpha * dz2
		}
	}

	var abd [6][6]float64
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			abd[r][c] = aMat[r][c]
			abd[r][c+3] = bMat[r][c]
			abd[r+3][c] = bMat[r][c]
			abd[r+3][c+3] = dMat[r][c]
		}
	}

	comp, err := invert6x6(abd)
	if err != nil {
		return CLTProperties{}, err
	}

	hTotalM := totalMM * 1e-3
	hFaceM := faceMM * 1e-3
	exPa := 1.0 / (hTotalM * comp[0][0])
	eyPa := 1.0 / (hTotalM * comp[1][1])
	gxyPa := 1.0 / (hTotalM * comp[2][2])
	nuXY := -comp[0][1] / comp[0][0]
	nuYX := -comp[1][0] / comp[1][1]

	faceExPa := 1.0 / (hFaceM * comp[0][0])
	faceEyPa := 1.0 / (hFaceM * comp[1][1])
	faceGxyPa := 1.0 / (hFaceM * comp[2][2])

	// Symmetry & balance tolerances scaled relative to stiffness magnitudes.
	aRef := math.Max(aMat[0][0], aMat[1][1])
	bTol := 1e-6 * aRef * hTotalM
	isSym := true
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			if math.Abs(bMat[r][c]) > bTol {
				isSym = false
			}
		}
	}
	aTol := 1e-6 * aRef
	isBal := math.Abs(aMat[0][2]) <= aTol && math.Abs(aMat[1][2]) <= aTol

	thRhs := [6]float64{nThermal[0], nThermal[1], nThermal[2], mThermal[0], mThermal[1], mThermal[2]}
	thDef := mul6x6Vec(comp, thRhs)
	cureKappa := [3]float64{thDef[3], thDef[4], thDef[5]}
	kappaMag := math.Sqrt(cureKappa[0]*cureKappa[0] + cureKappa[1]*cureKappa[1] + cureKappa[2]*cureKappa[2])
	warpageRisk := !isSym || !isBal || kappaMag > 1e-4

	return CLTProperties{
		A:                         aMat,
		B:                         bMat,
		D:                         dMat,
		ABD:                       abd,
		Compliance:                comp,
		NumStructuralPlies:        numPlies,
		TotalThicknessMM:          totalMM,
		FacesheetThicknessMM:      faceMM,
		CoreThicknessMM:           coreMM,
		ArealDensityGm2:           arealGm2,
		ArealDensityKgM2:          arealGm2 / 1000.0,
		ExGPa:                     exPa * 1e-9,
		EyGPa:                     eyPa * 1e-9,
		GxyGPa:                    gxyPa * 1e-9,
		NuXY:                      nuXY,
		NuYX:                      nuYX,
		FacesheetExGPa:            faceExPa * 1e-9,
		FacesheetEyGPa:            faceEyPa * 1e-9,
		FacesheetGxyGPa:           faceGxyPa * 1e-9,
		IsSymmetric:               isSym,
		IsBalanced:                isBal,
		CureWarpageRisk:           warpageRisk,
		ThermalCureCurvature1PerM: cureKappa,
	}, nil
}

// InPlaneAndBendingLoad specifies running force resultants (N/m) and running
// moment resultants (N*m/m = N) plus optional hygrothermal delta conditions.
type InPlaneAndBendingLoad struct {
	Nx               float64 `json:"nx_nm"`
	Ny               float64 `json:"ny_nm"`
	Nxy              float64 `json:"nxy_nm"`
	Mx               float64 `json:"mx_nmm"`
	My               float64 `json:"my_nmm"`
	Mxy              float64 `json:"mxy_nmm"`
	DeltaTempC       float64 `json:"delta_temp_c,omitempty"`
	DeltaMoisturePct float64 `json:"delta_moisture_pct,omitempty"`
}

// PlyStressResult reports rotated principal stresses, strains, and Tsai-Wu /
// Max-Strain failure indices and reserve factors for one lamina.
type PlyStressResult struct {
	PlyIndex    int     `json:"ply_index"`
	Zone        string  `json:"zone"`
	MaterialID  string  `json:"material_id"`
	AngleDeg    float64 `json:"angle_deg"`
	ZBotMM      float64 `json:"z_bot_mm"`
	ZTopMM      float64 `json:"z_top_mm"`
	Sigma1MPa   float64 `json:"sigma1_mpa"`
	Sigma2MPa   float64 `json:"sigma2_mpa"`
	Tau12MPa    float64 `json:"tau12_mpa"`
	Eps1        float64 `json:"eps1"`
	Eps2        float64 `json:"eps2"`
	Gamma12     float64 `json:"gamma12"`
	TsaiWuFI    float64 `json:"tsai_wu_fi"`
	TsaiWuRF    float64 `json:"tsai_wu_rf"`
	MaxStrainFI float64 `json:"max_strain_fi"`
	MaxStrainRF float64 `json:"max_strain_rf"`
	FailureMode string  `json:"failure_mode"`
}

// StrengthAnalysis summarizes ply-by-ply CLT stress recovery and first-ply failure margins.
type StrengthAnalysis struct {
	MidplaneStrain   [3]float64        `json:"midplane_strain"`
	Curvature1PerM   [3]float64        `json:"curvature_1_per_m"`
	Plies            []PlyStressResult `json:"plies"`
	MaxTsaiWuFI      float64           `json:"max_tsai_wu_fi"`
	MinTsaiWuRF      float64           `json:"min_tsai_wu_rf"`
	MaxStrainFI      float64           `json:"max_strain_fi"`
	MinMaxStrainRF   float64           `json:"min_max_strain_rf"`
	CriticalPlyIndex int               `json:"critical_ply_index"`
	FirstPlyFailed   bool              `json:"first_ply_failed"`
}

const maxReserveFactorCap = 999.0

// EvaluateStrength solves [A B; B D][eps0; kappa] = [N + N_env; M + M_env] and
// evaluates rotated lamina stresses, Tsai-Wu FI/RF, and Max-Strain FI/RF across
// both top and bottom faces of every structural ply.
func EvaluateStrength(lam Laminate, load InPlaneAndBendingLoad) (StrengthAnalysis, error) {
	for _, v := range [8]float64{load.Nx, load.Ny, load.Nxy, load.Mx, load.My, load.Mxy, load.DeltaTempC, load.DeltaMoisturePct} {
		if !isFinite(v) {
			return StrengthAnalysis{}, errors.New("composites: non-finite load component")
		}
	}
	layers, totalMM, faceMM, coreMM, arealGm2, maxCureC, err := lam.expandLayers()
	if err != nil {
		return StrengthAnalysis{}, err
	}
	clt, err := evaluateCLTFromLayers(layers, totalMM, faceMM, coreMM, arealGm2, maxCureC)
	if err != nil {
		return StrengthAnalysis{}, err
	}

	var nEnv, mEnv [3]float64
	if load.DeltaTempC != 0 || load.DeltaMoisturePct != 0 {
		for _, lyr := range layers {
			if lyr.isCore {
				continue
			}
			dz1 := lyr.zTopM - lyr.zBotM
			dz2 := 0.5 * (lyr.zTopM*lyr.zTopM - lyr.zBotM*lyr.zBotM)
			eFree := [3]float64{
				lyr.alphaXY[0]*load.DeltaTempC + lyr.betaXY[0]*load.DeltaMoisturePct,
				lyr.alphaXY[1]*load.DeltaTempC + lyr.betaXY[1]*load.DeltaMoisturePct,
				lyr.alphaXY[2]*load.DeltaTempC + lyr.betaXY[2]*load.DeltaMoisturePct,
			}
			for r := 0; r < 3; r++ {
				var qFree float64
				for c := 0; c < 3; c++ {
					qFree += lyr.qBar[r][c] * eFree[c]
				}
				nEnv[r] += qFree * dz1
				mEnv[r] += qFree * dz2
			}
		}
	}

	rhs := [6]float64{
		load.Nx + nEnv[0],
		load.Ny + nEnv[1],
		load.Nxy + nEnv[2],
		load.Mx + mEnv[0],
		load.My + mEnv[1],
		load.Mxy + mEnv[2],
	}
	sol := mul6x6Vec(clt.Compliance, rhs)
	eps0 := [3]float64{sol[0], sol[1], sol[2]}
	kappa := [3]float64{sol[3], sol[4], sol[5]}

	outPlies := make([]PlyStressResult, 0, clt.NumStructuralPlies)
	maxTW := 0.0
	minTWRF := maxReserveFactorCap
	maxMS := 0.0
	minMSRF := maxReserveFactorCap
	critIdx := 0

	for i := range layers {
		lyr := &layers[i]
		if lyr.isCore {
			continue
		}
		best := evalPlyWorstFace(lyr, eps0, kappa, load.DeltaTempC, load.DeltaMoisturePct)
		outPlies = append(outPlies, best)
		if best.TsaiWuFI > maxTW {
			maxTW = best.TsaiWuFI
			critIdx = best.PlyIndex
		}
		if best.TsaiWuRF < minTWRF {
			minTWRF = best.TsaiWuRF
		}
		if best.MaxStrainFI > maxMS {
			maxMS = best.MaxStrainFI
		}
		if best.MaxStrainRF < minMSRF {
			minMSRF = best.MaxStrainRF
		}
	}

	return StrengthAnalysis{
		MidplaneStrain:   eps0,
		Curvature1PerM:   kappa,
		Plies:            outPlies,
		MaxTsaiWuFI:      maxTW,
		MinTsaiWuRF:      minTWRF,
		MaxStrainFI:      maxMS,
		MinMaxStrainRF:   minMSRF,
		CriticalPlyIndex: critIdx,
		FirstPlyFailed:   maxTW >= 1.0 || maxMS >= 1.0,
	}, nil
}

func evalPlyWorstFace(lyr *resolvedLayer, eps0, kappa [3]float64, dT, dM float64) PlyStressResult {
	m, n := lyr.cosA, lyr.sinA
	m2, n2, mn := m*m, n*n, m*n

	mat := &lyr.plyMat
	e1 := mat.E1GPa * 1e3 // MPa
	e2 := mat.E2GPa * 1e3
	g12 := mat.G12GPa * 1e3
	nu12 := mat.Nu12
	nu21 := nu12 * (e2 / e1)
	denom := 1.0 - nu12*nu21

	q11 := e1 / denom
	q22 := e2 / denom
	q12 := nu12 * e2 / denom

	// Tsai-Wu coefficients in MPa^-1 and MPa^-2 (shared by bottom & top faces).
	f1 := 1.0/mat.XtMPa - 1.0/mat.XcMPa
	f2 := 1.0/mat.YtMPa - 1.0/mat.YcMPa
	f11 := 1.0 / (mat.XtMPa * mat.XcMPa)
	f22 := 1.0 / (mat.YtMPa * mat.YcMPa)
	f66 := 1.0 / (mat.S12MPa * mat.S12MPa)
	f12 := -0.5 * math.Sqrt(f11*f22)

	envX := lyr.alphaXY[0]*dT + lyr.betaXY[0]*dM
	envY := lyr.alphaXY[1]*dT + lyr.betaXY[1]*dM
	envXY := lyr.alphaXY[2]*dT + lyr.betaXY[2]*dM

	evalFace := func(z float64) PlyStressResult {
		ex := eps0[0] + z*kappa[0] - envX
		ey := eps0[1] + z*kappa[1] - envY
		gxy := eps0[2] + z*kappa[2] - envXY

		eps1 := m2*ex + n2*ey + mn*gxy
		eps2 := n2*ex + m2*ey - mn*gxy
		gam12 := -2.0*mn*ex + 2.0*mn*ey + (m2-n2)*gxy

		sig1 := q11*eps1 + q12*eps2
		sig2 := q12*eps1 + q22*eps2
		tau12 := g12 * gam12

		aq := f11*sig1*sig1 + f22*sig2*sig2 + f66*tau12*tau12 + 2.0*f12*sig1*sig2
		bl := f1*sig1 + f2*sig2
		twFI := math.Max(0, aq+bl)

		twRF := maxReserveFactorCap
		if aq > 1e-18 {
			disc := math.Max(0, bl*bl+4.0*aq)
			rf := (-bl + math.Sqrt(disc)) / (2.0 * aq)
			if rf > 0 && rf < twRF {
				twRF = rf
			}
		} else if bl > 1e-12 {
			twRF = math.Min(maxReserveFactorCap, 1.0/bl)
		}

		var r1, r2 float64
		mode1 := "fiber_tension"
		if eps1 >= 0 {
			r1 = eps1 / mat.Eps1t
		} else {
			r1 = -eps1 / mat.Eps1c
			mode1 = "fiber_compression"
		}
		mode2 := "matrix_tension"
		if eps2 >= 0 {
			r2 = eps2 / mat.Eps2t
		} else {
			r2 = -eps2 / mat.Eps2c
			mode2 = "matrix_compression"
		}
		r12 := math.Abs(gam12) / mat.Gamma12u

		msFI := r1
		mode := mode1
		if r2 > msFI {
			msFI = r2
			mode = mode2
		}
		if r12 > msFI {
			msFI = r12
			mode = "inplane_shear"
		}
		msRF := maxReserveFactorCap
		if msFI > 1e-12 {
			msRF = math.Min(maxReserveFactorCap, 1.0/msFI)
		}

		return PlyStressResult{
			PlyIndex:    lyr.plyIndex,
			Zone:        lyr.zone,
			MaterialID:  mat.ID,
			AngleDeg:    lyr.plyLayer.AngleDeg,
			ZBotMM:      lyr.zBotM * 1e3,
			ZTopMM:      lyr.zTopM * 1e3,
			Sigma1MPa:   sig1,
			Sigma2MPa:   sig2,
			Tau12MPa:    tau12,
			Eps1:        eps1,
			Eps2:        eps2,
			Gamma12:     gam12,
			TsaiWuFI:    twFI,
			TsaiWuRF:    twRF,
			MaxStrainFI: msFI,
			MaxStrainRF: msRF,
			FailureMode: mode,
		}
	}

	resBot := evalFace(lyr.zBotM)
	resTop := evalFace(lyr.zTopM)
	if resBot.TsaiWuFI > resTop.TsaiWuFI {
		return resBot
	}
	return resTop
}

// PanelBucklingInput configures orthotropic plate and sandwich panel stability sizing
// for a simply-supported rectangular panel of axial length LengthAM and width WidthBM
// under axial compressive running load NxCompNm > 0 (N/m).
type PanelBucklingInput struct {
	LengthAM float64 `json:"length_a_m"`
	WidthBM  float64 `json:"width_b_m"`
	NxCompNm float64 `json:"nx_comp_nm"` // Compressive magnitude in N/m (> 0)
}

// SandwichStabilityResult reports global orthotropic Euler buckling, core-shear
// knockdown buckling, facesheet wrinkling, core-shear crimping, and honeycomb dimpling.
type SandwichStabilityResult struct {
	GlobalEulerBucklingNm      float64 `json:"global_euler_buckling_nm"`
	ShearKnockdownBucklingNm   float64 `json:"shear_knockdown_buckling_nm"`
	WrinklingCriticalStressMPa float64 `json:"wrinkling_critical_stress_mpa"`
	WrinklingCriticalLoadNm    float64 `json:"wrinkling_critical_load_nm"`
	CoreShearCrimpingNm        float64 `json:"core_shear_crimping_nm"`
	HoneycombDimplingStressMPa float64 `json:"honeycomb_dimpling_stress_mpa"`
	HoneycombDimplingLoadNm    float64 `json:"honeycomb_dimpling_load_nm"`
	GoverningCriticalLoadNm    float64 `json:"governing_critical_load_nm"`
	GoverningMode              string  `json:"governing_mode"`
	CriticalHalfWavesM         int     `json:"critical_half_waves_m"`
	ReserveFactor              float64 `json:"reserve_factor"`
}

// EvaluatePanelBuckling computes critical compressive running loads (N/m) across
// global orthotropic plate buckling (with Plantema core-shear flexibility knockdown
// for sandwich panels), Hoff facesheet wrinkling, core-shear crimping, and honeycomb
// intracell dimpling.
func EvaluatePanelBuckling(lam Laminate, in PanelBucklingInput) (SandwichStabilityResult, error) {
	if !isFinite(in.LengthAM) || !isFinite(in.WidthBM) || !isFinite(in.NxCompNm) {
		return SandwichStabilityResult{}, errors.New("composites: non-finite panel buckling input")
	}
	if in.LengthAM <= 0 || in.WidthBM <= 0 {
		return SandwichStabilityResult{}, fmt.Errorf("composites: panel length_a (%g) and width_b (%g) must be > 0", in.LengthAM, in.WidthBM)
	}
	if in.NxCompNm < 0 {
		return SandwichStabilityResult{}, fmt.Errorf("composites: nx_comp_nm must be >= 0 compressive magnitude (got %g)", in.NxCompNm)
	}

	clt, err := EvaluateCLT(lam)
	if err != nil {
		return SandwichStabilityResult{}, err
	}

	d11 := clt.D[0][0]
	d22 := clt.D[1][1]
	d12 := clt.D[0][1]
	d66 := clt.D[2][2]

	a := in.LengthAM
	b := in.WidthBM
	pi2b2 := (math.Pi * math.Pi) / (b * b)

	// Minimize classical orthotropic plate buckling load over axial half-waves m = 1..20.
	bestEuler := math.Inf(1)
	bestM := 1
	for m := 1; m <= 20; m++ {
		mbOverA := float64(m) * b / a
		aOverMb := 1.0 / mbOverA
		nxEuler := pi2b2 * (d11*mbOverA*mbOverA + 2.0*(d12+2.0*d66) + d22*aOverMb*aOverMb)
		if nxEuler < bestEuler {
			bestEuler = nxEuler
			bestM = m
		}
	}

	res := SandwichStabilityResult{
		GlobalEulerBucklingNm:    bestEuler,
		ShearKnockdownBucklingNm: bestEuler,
		GoverningCriticalLoadNm:  bestEuler,
		GoverningMode:            "global_orthotropic_buckling",
		CriticalHalfWavesM:       bestM,
		ReserveFactor:            maxReserveFactorCap,
	}

	if lam.Core != nil {
		coreMat, _, err := lam.Core.ResolveCore()
		if err != nil {
			return SandwichStabilityResult{}, err
		}
		hc := clt.CoreThicknessMM * 1e-3
		tfTotal := clt.FacesheetThicknessMM * 1e-3
		tfSingle := 0.5 * tfTotal
		dCentroid := hc + tfSingle // Distance between top and bottom facesheet centroids

		efPa := clt.FacesheetExGPa * 1e9
		ecPa := coreMat.EcMPa * 1e6
		gcPa := coreMat.GcMPa * 1e6

		// 1. Core transverse shear stiffness & Plantema shear-flexible global buckling knockdown.
		crimpingNm := (dCentroid * dCentroid / hc) * gcPa
		shearBucklingNm := bestEuler / (1.0 + bestEuler/crimpingNm)

		// 2. Hoff & Mautner symmetric/antisymmetric facesheet wrinkling stress.
		sigmaWrinklePa := 0.5 * math.Cbrt(efPa*ecPa*gcPa)
		wrinkleLoadNm := tfTotal * sigmaWrinklePa

		res.ShearKnockdownBucklingNm = shearBucklingNm
		res.WrinklingCriticalStressMPa = sigmaWrinklePa * 1e-6
		res.WrinklingCriticalLoadNm = wrinkleLoadNm
		res.CoreShearCrimpingNm = crimpingNm

		res.GoverningCriticalLoadNm = shearBucklingNm
		res.GoverningMode = "global_sandwich_buckling"

		if wrinkleLoadNm < res.GoverningCriticalLoadNm {
			res.GoverningCriticalLoadNm = wrinkleLoadNm
			res.GoverningMode = "facesheet_wrinkling"
		}
		if crimpingNm < res.GoverningCriticalLoadNm {
			res.GoverningCriticalLoadNm = crimpingNm
			res.GoverningMode = "core_shear_crimping"
		}

		// 3. Honeycomb intracell dimpling check when CellSizeMM > 0.
		if coreMat.CellSizeMM > 0 {
			sCellM := coreMat.CellSizeMM * 1e-3
			nu2 := math.Min(0.49, clt.NuXY*clt.NuYX)
			sigmaDimpPa := (2.0 * efPa / (1.0 - nu2)) * (tfSingle / sCellM) * (tfSingle / sCellM)
			dimpLoadNm := tfTotal * sigmaDimpPa
			res.HoneycombDimplingStressMPa = sigmaDimpPa * 1e-6
			res.HoneycombDimplingLoadNm = dimpLoadNm
			if dimpLoadNm < res.GoverningCriticalLoadNm {
				res.GoverningCriticalLoadNm = dimpLoadNm
				res.GoverningMode = "honeycomb_intracell_dimpling"
			}
		}
	}

	if in.NxCompNm > 1e-9 {
		res.ReserveFactor = math.Min(maxReserveFactorCap, res.GoverningCriticalLoadNm/in.NxCompNm)
	}
	return res, nil
}

func mul6x6Vec(m [6][6]float64, v [6]float64) [6]float64 {
	var out [6]float64
	for r := 0; r < 6; r++ {
		var s float64
		for c := 0; c < 6; c++ {
			s += m[r][c] * v[c]
		}
		out[r] = s
	}
	return out
}

func invert6x6(a [6][6]float64) ([6][6]float64, error) {
	var aug [6][12]float64
	for r := 0; r < 6; r++ {
		for c := 0; c < 6; c++ {
			aug[r][c] = a[r][c]
		}
		aug[r][6+r] = 1.0
	}
	for col := 0; col < 6; col++ {
		piv := col
		best := math.Abs(aug[col][col])
		for r := col + 1; r < 6; r++ {
			if v := math.Abs(aug[r][col]); v > best {
				best = v
				piv = r
			}
		}
		if best <= 1e-12 || !isFinite(best) {
			return [6][6]float64{}, errors.New("composites: singular [A B; B D] laminate stiffness matrix")
		}
		if piv != col {
			aug[col], aug[piv] = aug[piv], aug[col]
		}
		invDiag := 1.0 / aug[col][col]
		for c := col; c < 12; c++ {
			aug[col][c] *= invDiag
		}
		for r := 0; r < 6; r++ {
			if r == col {
				continue
			}
			f := aug[r][col]
			if f == 0 {
				continue
			}
			for c := col; c < 12; c++ {
				aug[r][c] -= f * aug[col][c]
			}
		}
	}
	var inv [6][6]float64
	for r := 0; r < 6; r++ {
		for c := 0; c < 6; c++ {
			inv[r][c] = aug[r][6+c]
		}
	}
	return inv, nil
}
