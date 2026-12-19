// Package composites implements aerospace composite Classical Laminate Theory
// (CLT) [A B; B D] stiffness assembly, orthotropic CFK/GFK/Aramid/Core material
// catalogs, ply-by-ply stress/strain recovery, Tsai-Wu and Max-Strain failure
// envelopes, sandwich wrinkling/crimping/buckling stability, OML areal-mass
// synchronization, and ASME Y14.5 / ISO 128 TDP ply-book & cut-pattern export.
package composites

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// PlyMaterial defines an orthotropic unidirectional or woven composite lamina
// in principal material coordinates (1 = fiber/warp, 2 = transverse/fill).
type PlyMaterial struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Family         string  `json:"family"` // "CFK" | "GFK" | "AFK"
	SpecCode       string  `json:"spec_code"`
	E1GPa          float64 `json:"e1_gpa"`
	E2GPa          float64 `json:"e2_gpa"`
	G12GPa         float64 `json:"g12_gpa"`
	Nu12           float64 `json:"nu12"`
	CuredThickMM   float64 `json:"cured_thick_mm"`
	DensityKgM3    float64 `json:"density_kg_m3"`
	ArealWeightGm2 float64 `json:"areal_weight_gm2"` // Cured prepreg areal density (g/m^2); if 0, derived from CuredThickMM * DensityKgM3
	XtMPa          float64 `json:"xt_mpa"`           // Longitudinal tensile strength (MPa, > 0)
	XcMPa          float64 `json:"xc_mpa"`           // Longitudinal compressive strength magnitude (MPa, > 0)
	YtMPa          float64 `json:"yt_mpa"`           // Transverse tensile strength (MPa, > 0)
	YcMPa          float64 `json:"yc_mpa"`           // Transverse compressive strength magnitude (MPa, > 0)
	S12MPa         float64 `json:"s12_mpa"`          // In-plane shear strength (MPa, > 0)
	Eps1t          float64 `json:"eps1t"`            // Max longitudinal tensile strain (> 0)
	Eps1c          float64 `json:"eps1c"`            // Max longitudinal compressive strain magnitude (> 0)
	Eps2t          float64 `json:"eps2t"`            // Max transverse tensile strain (> 0)
	Eps2c          float64 `json:"eps2c"`            // Max transverse compressive strain magnitude (> 0)
	Gamma12u       float64 `json:"gamma12u"`         // Max engineering shear strain (> 0)
	Alpha1PerC     float64 `json:"alpha1_per_c"`     // Longitudinal CTE (1/C)
	Alpha2PerC     float64 `json:"alpha2_per_c"`     // Transverse CTE (1/C)
	Beta1          float64 `json:"beta1"`            // Longitudinal moisture expansion coeff (1/%M)
	Beta2          float64 `json:"beta2"`            // Transverse moisture expansion coeff (1/%M)
	CureTempC      float64 `json:"cure_temp_c"`      // Nominal cure temperature (C)
}

// EffectiveArealWeightGm2 returns cured ply areal weight in g/m^2.
func (m PlyMaterial) EffectiveArealWeightGm2() float64 {
	if isFinite(m.ArealWeightGm2) && m.ArealWeightGm2 > 0 {
		return m.ArealWeightGm2
	}
	// (mm / 1000 m) * (kg/m^3) * 1000 g/kg = mm * DensityKgM3 g/m^2.
	return m.CuredThickMM * m.DensityKgM3
}

// CoreMaterial defines a structural foam or honeycomb sandwich core material.
type CoreMaterial struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Family         string  `json:"family"` // "FOAM" | "HONEYCOMB"
	SpecCode       string  `json:"spec_code"`
	DensityKgM3    float64 `json:"density_kg_m3"`
	EcMPa          float64 `json:"ec_mpa"`        // Through-thickness compressive modulus (MPa)
	GcMPa          float64 `json:"gc_mpa"`        // Transverse shear modulus (MPa)
	InPlaneEMPa    float64 `json:"inplane_e_mpa"` // Small membrane stiffness contribution in [A B; B D] (MPa)
	TauCrMPa       float64 `json:"tau_cr_mpa"`    // Core shear strength (MPa)
	SigmaCrMPa     float64 `json:"sigma_cr_mpa"`  // Core compressive crush strength (MPa)
	CellSizeMM     float64 `json:"cell_size_mm"`  // Honeycomb cell diameter (mm); 0 for closed-cell foam
	SpliceAdhesive string  `json:"splice_adhesive"`
}

var builtinPlies = []PlyMaterial{
	{
		ID:             "CFK_IM7_8552_UD",
		Name:           "IM7/8552 Carbon/Epoxy UD Tape",
		Family:         "CFK",
		SpecCode:       "IM7/8552 190GSM UD (NCAMP NMS 128/2)",
		E1GPa:          164.0,
		E2GPa:          11.4,
		G12GPa:         5.17,
		Nu12:           0.32,
		CuredThickMM:   0.131,
		DensityKgM3:    1590.0,
		ArealWeightGm2: 208.3,
		XtMPa:          2724.0,
		XcMPa:          1690.0,
		YtMPa:          64.1,
		YcMPa:          285.0,
		S12MPa:         91.0,
		Eps1t:          0.0162,
		Eps1c:          0.0103,
		Eps2t:          0.0056,
		Eps2c:          0.0250,
		Gamma12u:       0.0185,
		Alpha1PerC:     -0.4e-6,
		Alpha2PerC:     28.0e-6,
		Beta1:          0.0,
		Beta2:          0.0040,
		CureTempC:      177.0,
	},
	{
		ID:             "CFK_T700_UD",
		Name:           "T700S/2510 Carbon/Epoxy UD Tape",
		Family:         "CFK",
		SpecCode:       "TORAY T700G/2510 150GSM UD (AGATE)",
		E1GPa:          135.0,
		E2GPa:          9.5,
		G12GPa:         4.8,
		Nu12:           0.32,
		CuredThickMM:   0.140,
		DensityKgM3:    1570.0,
		ArealWeightGm2: 219.8,
		XtMPa:          2450.0,
		XcMPa:          1470.0,
		YtMPa:          55.0,
		YcMPa:          240.0,
		S12MPa:         85.0,
		Eps1t:          0.0178,
		Eps1c:          0.0108,
		Eps2t:          0.0058,
		Eps2c:          0.0245,
		Gamma12u:       0.0180,
		Alpha1PerC:     -0.3e-6,
		Alpha2PerC:     30.0e-6,
		Beta1:          0.0,
		Beta2:          0.0042,
		CureTempC:      132.0,
	},
	{
		ID:             "CFK_T300_UD",
		Name:           "T300/934 Standard-Modulus Carbon UD",
		Family:         "CFK",
		SpecCode:       "T300/934 145GSM UD (CMH-17)",
		E1GPa:          132.0,
		E2GPa:          10.3,
		G12GPa:         5.0,
		Nu12:           0.30,
		CuredThickMM:   0.125,
		DensityKgM3:    1580.0,
		ArealWeightGm2: 197.5,
		XtMPa:          1860.0,
		XcMPa:          1480.0,
		YtMPa:          52.0,
		YcMPa:          228.0,
		S12MPa:         78.0,
		Eps1t:          0.0140,
		Eps1c:          0.0112,
		Eps2t:          0.0050,
		Eps2c:          0.0220,
		Gamma12u:       0.0160,
		Alpha1PerC:     -0.2e-6,
		Alpha2PerC:     26.0e-6,
		Beta1:          0.0,
		Beta2:          0.0038,
		CureTempC:      177.0,
	},
	{
		ID:             "CFK_T300_PW",
		Name:           "T300 3K Plain-Weave Carbon Fabric",
		Family:         "CFK",
		SpecCode:       "T300 3K PW 198GSM FABRIC (BMS 8-212)",
		E1GPa:          68.0,
		E2GPa:          68.0,
		G12GPa:         4.9,
		Nu12:           0.06,
		CuredThickMM:   0.210,
		DensityKgM3:    1550.0,
		ArealWeightGm2: 325.5,
		XtMPa:          880.0,
		XcMPa:          760.0,
		YtMPa:          860.0,
		YcMPa:          750.0,
		S12MPa:         95.0,
		Eps1t:          0.0129,
		Eps1c:          0.0111,
		Eps2t:          0.0126,
		Eps2c:          0.0110,
		Gamma12u:       0.0195,
		Alpha1PerC:     2.2e-6,
		Alpha2PerC:     2.2e-6,
		Beta1:          0.0008,
		Beta2:          0.0008,
		CureTempC:      177.0,
	},
	{
		ID:             "GFK_EGLASS_UD",
		Name:           "E-Glass/Epoxy UD Prepreg",
		Family:         "GFK",
		SpecCode:       "E-GLASS/2510 UD (CMH-17)",
		E1GPa:          39.0,
		E2GPa:          8.6,
		G12GPa:         3.8,
		Nu12:           0.28,
		CuredThickMM:   0.180,
		DensityKgM3:    1950.0,
		ArealWeightGm2: 351.0,
		XtMPa:          1080.0,
		XcMPa:          620.0,
		YtMPa:          39.0,
		YcMPa:          128.0,
		S12MPa:         62.0,
		Eps1t:          0.0275,
		Eps1c:          0.0158,
		Eps2t:          0.0045,
		Eps2c:          0.0148,
		Gamma12u:       0.0165,
		Alpha1PerC:     6.5e-6,
		Alpha2PerC:     26.0e-6,
		Beta1:          0.0002,
		Beta2:          0.0040,
		CureTempC:      125.0,
	},
	{
		ID:             "GFK_EGLASS_8HS",
		Name:           "E-Glass 7781 8-Harness Satin Fabric",
		Family:         "GFK",
		SpecCode:       "7781 E-GLASS/EPOXY 8HS 300GSM",
		E1GPa:          24.5,
		E2GPa:          23.2,
		G12GPa:         4.1,
		Nu12:           0.13,
		CuredThickMM:   0.230,
		DensityKgM3:    1880.0,
		ArealWeightGm2: 432.4,
		XtMPa:          455.0,
		XcMPa:          420.0,
		YtMPa:          430.0,
		YcMPa:          400.0,
		S12MPa:         68.0,
		Eps1t:          0.0185,
		Eps1c:          0.0171,
		Eps2t:          0.0185,
		Eps2c:          0.0172,
		Gamma12u:       0.0166,
		Alpha1PerC:     11.0e-6,
		Alpha2PerC:     11.5e-6,
		Beta1:          0.0012,
		Beta2:          0.0012,
		CureTempC:      125.0,
	},
	{
		ID:             "GFK_S2GLASS_UD",
		Name:           "S-2 Glass/8552 High-Strength UD",
		Family:         "GFK",
		SpecCode:       "S-2 GLASS/8552 UD (CMH-17)",
		E1GPa:          50.0,
		E2GPa:          11.2,
		G12GPa:         4.7,
		Nu12:           0.28,
		CuredThickMM:   0.165,
		DensityKgM3:    2020.0,
		ArealWeightGm2: 333.3,
		XtMPa:          1680.0,
		XcMPa:          1050.0,
		YtMPa:          52.0,
		YcMPa:          175.0,
		S12MPa:         78.0,
		Eps1t:          0.0330,
		Eps1c:          0.0210,
		Eps2t:          0.0046,
		Eps2c:          0.0156,
		Gamma12u:       0.0166,
		Alpha1PerC:     4.2e-6,
		Alpha2PerC:     24.0e-6,
		Beta1:          0.0001,
		Beta2:          0.0036,
		CureTempC:      177.0,
	},
	{
		ID:             "AFK_KEVLAR49_PW",
		Name:           "Aramid 285 Plain-Weave Fabric",
		Family:         "AFK",
		SpecCode:       "ARAMID 49 STYLE 285/EPOXY",
		E1GPa:          30.5,
		E2GPa:          30.5,
		G12GPa:         2.2,
		Nu12:           0.18,
		CuredThickMM:   0.200,
		DensityKgM3:    1380.0,
		ArealWeightGm2: 276.0,
		XtMPa:          540.0,
		XcMPa:          195.0,
		YtMPa:          525.0,
		YcMPa:          190.0,
		S12MPa:         48.0,
		Eps1t:          0.0177,
		Eps1c:          0.0064,
		Eps2t:          0.0172,
		Eps2c:          0.0062,
		Gamma12u:       0.0218,
		Alpha1PerC:     -2.0e-6,
		Alpha2PerC:     -2.0e-6,
		Beta1:          0.0025,
		Beta2:          0.0025,
		CureTempC:      125.0,
	},
}

var builtinCores = []CoreMaterial{
	{
		ID:             "CORE_NOMEX_HRH10_48",
		Name:           "Nomex HRH-10-1/8-3.0 Honeycomb (48 kg/m^3)",
		Family:         "HONEYCOMB",
		SpecCode:       "NOMEX HRH-10 3.2MM 48KG/M3",
		DensityKgM3:    48.0,
		EcMPa:          138.0,
		GcMPa:          40.0,
		InPlaneEMPa:    1.0,
		TauCrMPa:       1.25,
		SigmaCrMPa:     2.20,
		CellSizeMM:     3.175,
		SpliceAdhesive: "EA 9696 FOAMING FILM",
	},
	{
		ID:             "CORE_NOMEX_HRH10_96",
		Name:           "Nomex HRH-10-1/8-6.0 Honeycomb (96 kg/m^3)",
		Family:         "HONEYCOMB",
		SpecCode:       "NOMEX HRH-10 3.2MM 96KG/M3",
		DensityKgM3:    96.0,
		EcMPa:          414.0,
		GcMPa:          90.0,
		InPlaneEMPa:    2.0,
		TauCrMPa:       2.60,
		SigmaCrMPa:     7.20,
		CellSizeMM:     3.175,
		SpliceAdhesive: "EA 9696 FOAMING FILM",
	},
	{
		ID:             "CORE_ROHACELL_51WF",
		Name:           "Rohacell 51WF PMI Structural Foam",
		Family:         "FOAM",
		SpecCode:       "ROHACELL 51WF PMI 52KG/M3",
		DensityKgM3:    52.0,
		EcMPa:          75.0,
		GcMPa:          24.0,
		InPlaneEMPa:    70.0,
		TauCrMPa:       0.80,
		SigmaCrMPa:     0.90,
		CellSizeMM:     0.0,
		SpliceAdhesive: "FM 300-2EPOXY FILM",
	},
	{
		ID:             "CORE_ROHACELL_71WF",
		Name:           "Rohacell 71WF PMI Structural Foam",
		Family:         "FOAM",
		SpecCode:       "ROHACELL 71WF PMI 75KG/M3",
		DensityKgM3:    75.0,
		EcMPa:          105.0,
		GcMPa:          42.0,
		InPlaneEMPa:    100.0,
		TauCrMPa:       1.30,
		SigmaCrMPa:     1.50,
		CellSizeMM:     0.0,
		SpliceAdhesive: "FM 300-2 EPOXY FILM",
	},
	{
		ID:             "CORE_PVC_H80",
		Name:           "Closed-Cell PVC H80 Structural Foam",
		Family:         "FOAM",
		SpecCode:       "PVC H80 STRUCTURAL FOAM 80KG/M3",
		DensityKgM3:    80.0,
		EcMPa:          85.0,
		GcMPa:          27.0,
		InPlaneEMPa:    80.0,
		TauCrMPa:       1.15,
		SigmaCrMPa:     1.40,
		CellSizeMM:     0.0,
		SpliceAdhesive: "EPOXY STRUCTURAL PASTE",
	},
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ListPlies returns a copy of the built-in aerospace ply catalog.
func ListPlies() []PlyMaterial {
	out := make([]PlyMaterial, len(builtinPlies))
	copy(out, builtinPlies)
	return out
}

// LookupPly finds a built-in ply material by case-insensitive ID.
func LookupPly(id string) (PlyMaterial, bool) {
	key := strings.ToUpper(strings.TrimSpace(id))
	for _, m := range builtinPlies {
		if m.ID == key {
			return m, true
		}
	}
	return PlyMaterial{}, false
}

// ListCores returns a copy of the built-in sandwich core catalog.
func ListCores() []CoreMaterial {
	out := make([]CoreMaterial, len(builtinCores))
	copy(out, builtinCores)
	return out
}

// LookupCore finds a built-in sandwich core material by case-insensitive ID.
func LookupCore(id string) (CoreMaterial, bool) {
	key := strings.ToUpper(strings.TrimSpace(id))
	for _, c := range builtinCores {
		if c.ID == key {
			return c, true
		}
	}
	return CoreMaterial{}, false
}

// ValidatePlyMaterial verifies finite positive orthotropic moduli, thermodynamic
// Poisson stability (1 - nu12*nu21 > 0), thickness, density, and strength allowables.
func ValidatePlyMaterial(m PlyMaterial) error {
	vals := []float64{
		m.E1GPa, m.E2GPa, m.G12GPa, m.Nu12, m.CuredThickMM, m.DensityKgM3,
		m.ArealWeightGm2, m.XtMPa, m.XcMPa, m.YtMPa, m.YcMPa, m.S12MPa,
		m.Eps1t, m.Eps1c, m.Eps2t, m.Eps2c, m.Gamma12u,
		m.Alpha1PerC, m.Alpha2PerC, m.Beta1, m.Beta2, m.CureTempC,
	}
	for _, v := range vals {
		if !isFinite(v) {
			return fmt.Errorf("composites: ply %q contains non-finite property", m.ID)
		}
	}
	if m.E1GPa <= 0 || m.E2GPa <= 0 || m.G12GPa <= 0 {
		return fmt.Errorf("composites: ply %q moduli E1, E2, G12 must be > 0", m.ID)
	}
	if m.CuredThickMM <= 0 || m.DensityKgM3 <= 0 || m.ArealWeightGm2 < 0 {
		return fmt.Errorf("composites: ply %q thickness and density must be > 0", m.ID)
	}
	nu21 := m.Nu12 * (m.E2GPa / m.E1GPa)
	if 1.0-m.Nu12*nu21 <= 1e-6 {
		return fmt.Errorf("composites: ply %q violates orthotropic Poisson stability (1 - nu12*nu21 <= 0)", m.ID)
	}
	if m.XtMPa <= 0 || m.XcMPa <= 0 || m.YtMPa <= 0 || m.YcMPa <= 0 || m.S12MPa <= 0 {
		return fmt.Errorf("composites: ply %q strength allowables Xt, Xc, Yt, Yc, S12 must be > 0", m.ID)
	}
	return nil
}

// ValidateCoreMaterial verifies finite positive core density, thickness moduli, and shear allowables.
func ValidateCoreMaterial(c CoreMaterial) error {
	vals := []float64{c.DensityKgM3, c.EcMPa, c.GcMPa, c.InPlaneEMPa, c.TauCrMPa, c.SigmaCrMPa, c.CellSizeMM}
	for _, v := range vals {
		if !isFinite(v) {
			return fmt.Errorf("composites: core %q contains non-finite property", c.ID)
		}
	}
	if c.DensityKgM3 <= 0 || c.EcMPa <= 0 || c.GcMPa <= 0 || c.TauCrMPa <= 0 || c.SigmaCrMPa <= 0 {
		return fmt.Errorf("composites: core %q density, Ec, Gc, and strengths must be > 0", c.ID)
	}
	if c.CellSizeMM < 0 || c.InPlaneEMPa < 0 {
		return errors.New("composites: core cell_size_mm and inplane_e_mpa must be >= 0")
	}
	return nil
}
