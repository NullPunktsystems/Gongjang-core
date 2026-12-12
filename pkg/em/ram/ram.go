// Package ram implements a frequency-dependent, multilayer Radar Absorbent Material
// (RAM) and dielectric radome electromagnetic solver using the exact 2x2 Transfer-Matrix
// Method (TMM) for oblique incidence TE (s-pol) and TM (p-pol) plane waves across
// IEEE radar bands (VHF through Ka).
package ram

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"math/cmplx"
)

// Physical electromagnetic constants (exact SI 2019 definitions).
const (
	SpeedOfLight = 299792458.0    // c0 [m/s]
	Mu0          = 4e-7 * math.Pi // Vacuum permeability [H/m]
	Eps0         = 1.0 / (Mu0 * SpeedOfLight * SpeedOfLight)
	Eta0         = Mu0 * SpeedOfLight // Free-space wave impedance ~376.730313668 [Ohm]
)

// Band identifies an IEEE standard radar frequency band.
type Band string

const (
	BandVHF Band = "VHF" // 30 - 300 MHz (center 150 MHz)
	BandUHF Band = "UHF" // 300 - 1000 MHz (center 450 MHz)
	BandL   Band = "L"   // 1 - 2 GHz (center 1.3 GHz)
	BandS   Band = "S"   // 2 - 4 GHz (center 3.0 GHz)
	BandC   Band = "C"   // 4 - 8 GHz (center 5.6 GHz)
	BandX   Band = "X"   // 8 - 12 GHz (center 10.0 GHz)
	BandKu  Band = "Ku"  // 12 - 18 GHz (center 15.0 GHz)
	BandKa  Band = "Ka"  // 26.5 - 40 GHz (center 35.0 GHz)
)

// BandSpec describes an IEEE radar band's nominal frequency bounds and center frequency.
type BandSpec struct {
	Band      Band    `json:"band"`
	MinFreqHz float64 `json:"min_freq_hz"`
	MaxFreqHz float64 `json:"max_freq_hz"`
	CenterHz  float64 `json:"center_hz"`
}

//go:embed data/ieee_bands.json
var ieeeBandsJSON []byte

//go:embed data/ram_stacks.json
var ramStacksJSON []byte

// IEEEBands maps each IEEE radar band to its standard frequency limits (data/ieee_bands.json).
var IEEEBands = func() map[Band]BandSpec {
	var bands map[Band]BandSpec
	if err := json.Unmarshal(ieeeBandsJSON, &bands); err != nil {
		panic(fmt.Sprintf("ram: invalid data/ieee_bands.json: %v", err))
	}
	return bands
}()

var parsedPresetStacks = func() map[string]*Stack {
	var stacks map[string]*Stack
	if err := json.Unmarshal(ramStacksJSON, &stacks); err != nil {
		panic(fmt.Sprintf("ram: invalid data/ram_stacks.json: %v", err))
	}
	return stacks
}()

var orderedBands = [8]Band{BandVHF, BandUHF, BandL, BandS, BandC, BandX, BandKu, BandKa}

// presetStack returns a fresh deep copy of the named stack from data/ram_stacks.json.
func presetStack(key string) *Stack {
	src, ok := parsedPresetStacks[key]
	if !ok {
		panic(fmt.Sprintf("ram: missing preset %q in data/ram_stacks.json", key))
	}
	layers := make([]Layer, len(src.Layers))
	copy(layers, src.Layers)
	return &Stack{
		Name:    src.Name,
		Backing: src.Backing,
		Layers:  layers,
	}
}

// Wavelength returns the free-space wavelength lambda0 = c0 / f [m].
func Wavelength(freqHz float64) float64 {
	if freqHz <= 0 {
		return 0
	}
	return SpeedOfLight / freqHz
}

// WaveNumber returns the free-space propagation constant k0 = 2*pi*f / c0 [rad/m].
func WaveNumber(freqHz float64) float64 {
	return 2.0 * math.Pi * freqHz / SpeedOfLight
}

// BandForFreq returns the IEEE radar band containing freqHz.
func BandForFreq(freqHz float64) Band {
	for _, b := range orderedBands {
		sp := IEEEBands[b]
		if freqHz >= sp.MinFreqHz && freqHz <= sp.MaxFreqHz {
			return b
		}
	}
	if freqHz < 30e6 {
		return BandVHF
	}
	return BandKa
}

// Material defines frequency-dependent complex relative permittivity eps_r(f) = eps' - j*eps''
// and permeability mu_r(f) = mu' - j*mu'' using physics-based Debye dielectric relaxation,
// DC conductivity sigma, and Snoek/Lorentz magnetic ferrite dispersion.
//
// Convention: time-harmonic factor exp(+j*omega*t), so passive lossy media have
// Im(eps_r) <= 0 and Im(mu_r) <= 0.
type Material struct {
	Name string `json:"name"`

	// Static/high-frequency permittivity & Debye relaxation.
	EpsInf     float64 `json:"eps_inf"`       // High-frequency real permittivity (>= 1)
	EpsStatic  float64 `json:"eps_static"`    // Low-frequency real permittivity (>= EpsInf)
	EpsRelaxHz float64 `json:"eps_relax_hz"`  // Debye relaxation frequency [Hz] (0 = non-dispersive)
	LossTanE   float64 `json:"loss_tan_e"`    // Constant dielectric loss tangent tan(delta_e)
	SigmaSPerM float64 `json:"sigma_s_per_m"` // Bulk electrical conductivity [S/m]

	// Magnetic permeability & Snoek/Debye magnetic dispersion (carbonyl iron / ferrite).
	MuInf     float64 `json:"mu_inf"`      // High-frequency real permeability (typically 1.0)
	MuStatic  float64 `json:"mu_static"`   // Low-frequency real permeability (>= MuInf)
	MuRelaxHz float64 `json:"mu_relax_hz"` // Magnetic relaxation/resonance frequency [Hz]
	LossTanM  float64 `json:"loss_tan_m"`  // Constant magnetic loss tangent tan(delta_m)
}

// ComplexEpsMu evaluates (eps_r, mu_r) at freqHz under the exp(+j*omega*t) convention
// (passive lossy imaginary parts are <= 0).
func (m Material) ComplexEpsMu(freqHz float64) (epsR, muR complex128) {
	if freqHz <= 0 {
		freqHz = 1e6
	}
	omega := 2.0 * math.Pi * freqHz

	epsInf := m.EpsInf
	if epsInf <= 0 {
		epsInf = 1.0
	}
	epsS := m.EpsStatic
	if epsS < epsInf {
		epsS = epsInf
	}
	if m.EpsRelaxHz > 0 {
		// Debye model: eps = eps_inf + (eps_s - eps_inf) / (1 + j*f/f_rel)
		denom := complex(1.0, freqHz/m.EpsRelaxHz)
		epsR = complex(epsInf, 0) + complex(epsS-epsInf, 0)/denom
	} else {
		epsR = complex(epsS, -epsS*math.Max(0, m.LossTanE))
	}
	if m.LossTanE > 0 && m.EpsRelaxHz > 0 {
		epsR -= complex(0, real(epsR)*m.LossTanE)
	}
	if m.SigmaSPerM > 0 {
		epsR -= complex(0, m.SigmaSPerM/(omega*Eps0))
	}

	muInf := m.MuInf
	if muInf <= 0 {
		muInf = 1.0
	}
	muS := m.MuStatic
	if muS < muInf {
		muS = muInf
	}
	if m.MuRelaxHz > 0 {
		denom := complex(1.0, freqHz/m.MuRelaxHz)
		muR = complex(muInf, 0) + complex(muS-muInf, 0)/denom
	} else {
		muR = complex(muS, -muS*math.Max(0, m.LossTanM))
	}
	if m.LossTanM > 0 && m.MuRelaxHz > 0 {
		muR -= complex(0, real(muR)*m.LossTanM)
	}
	return epsR, muR
}

// Layer represents one physical layer in a stratified RAM coating or radome wall.
// If SheetResistanceOhm > 0, the layer is treated as a thin resistive sheet (e.g.,
// Salisbury screen, Jaumann layer, or ITO canopy film) of surface impedance Rs [Ohm/sq]
// placed in shunt with the transmission line (zero thickness unless ThicknessM > 0).
type Layer struct {
	Name               string   `json:"name"`
	ThicknessM         float64  `json:"thickness_m"`
	Material           Material `json:"material"`
	SheetResistanceOhm float64  `json:"sheet_resistance_ohm,omitempty"` // >0 => resistive shunt sheet [Ohm/sq]
}

// BackingType specifies the terminating medium behind the final layer.
type BackingType string

const (
	BackingPEC       BackingType = "pec"        // Perfect electrical conductor substrate (airframe skin)
	BackingFreeSpace BackingType = "free_space" // Free-space exit medium (radome wall / canopy transmission)
)

// Stack defines a stratified multilayer RAM coating or radome wall ordered from
// incident air interface (index 0) to substrate/backing (last index).
type Stack struct {
	Name    string      `json:"name"`
	Backing BackingType `json:"backing"`
	Layers  []Layer     `json:"layers"`
}

// Response holds the exact electromagnetic reflection and transmission coefficients
// of a Stack at a given frequency and incidence angle.
type Response struct {
	FreqHz        float64    `json:"freq_hz"`
	ThetaIncRad   float64    `json:"theta_inc_rad"`
	RTE           complex128 `json:"-"`               // TE (s-pol) complex electric-field reflection coefficient
	RTM           complex128 `json:"-"`               // TM (p-pol) complex electric-field reflection coefficient
	TTE           complex128 `json:"-"`               // TE complex transmission coefficient (0 if PEC-backed)
	TTM           complex128 `json:"-"`               // TM complex transmission coefficient (0 if PEC-backed)
	ReflectTEDB   float64    `json:"reflect_te_db"`   // 20*log10(|R_TE|) [dB]
	ReflectTMDB   float64    `json:"reflect_tm_db"`   // 20*log10(|R_TM|) [dB]
	ReflectAvgDB  float64    `json:"reflect_avg_db"`  // 10*log10(0.5*(|R_TE|^2+|R_TM|^2)) [dB]
	InsertLossDB  float64    `json:"insert_loss_db"`  // -10*log10(0.5*(|T_TE|^2+|T_TM|^2)) [dB] (radome)
	PhaseDelayRad float64    `json:"phase_delay_rad"` // Insertion phase delay (IPD) [rad] (radome)
}

// mat2 is a 2x2 complex ABCD transfer matrix.
type mat2 [2][2]complex128

func mat2Eye() mat2 {
	return mat2{{1, 0}, {0, 1}}
}

func (a mat2) mul(b mat2) mat2 {
	return mat2{
		{a[0][0]*b[0][0] + a[0][1]*b[1][0], a[0][0]*b[0][1] + a[0][1]*b[1][1]},
		{a[1][0]*b[0][0] + a[1][1]*b[1][0], a[1][0]*b[0][1] + a[1][1]*b[1][1]},
	}
}

// principalSqrtPassive returns sqrt(z) chosen with Re >= 0 and Im <= 0 (for exp(+j*omega*t)
// passive wave propagation exp(-j*kz*z) so amplitude decays as z increases).
func principalSqrtPassive(z complex128) complex128 {
	s := cmplx.Sqrt(z)
	if imag(s) > 0 {
		s = -s
	}
	if imag(s) == 0 && real(s) < 0 {
		s = -s
	}
	return s
}

// Evaluate computes the exact TE and TM complex reflection and transmission coefficients
// of the multilayer Stack at frequency freqHz [Hz] and incidence angle thetaIncRad [rad]
// measured from the surface normal (0 = normal incidence, < pi/2 = grazing).
//
// Sign convention (standard Fresnel / IEEE):
//   - At normal incidence on PEC: R_TE = -1, R_TM = +1 (so both polarizations invert tangential E).
//   - Specifically, we compute ABCD in terms of tangential (E_t, H_t) where:
//   - For TE: E_t = E_y, H_t = -H_x = (1/Z_TE) E_y => Z_TE = eta / cos(theta)
//     Then R_TE = (Z_in - Z_0,TE) / (Z_in + Z_0,TE). On PEC (Z_in=0): R_TE = -1.
//   - For TM: E_t = E_x, H_t = H_y = (1/Z_TM) E_x => Z_TM = eta * cos(theta)
//     Tangential E reflection is R_Et = (Z_in - Z_0,TM) / (Z_in + Z_0,TM) = -1 on PEC.
//     Standard Fresnel magnetic-field / IEEE TM reflection is R_TM = -R_Et = +1 on PEC.
func (s *Stack) Evaluate(freqHz, thetaIncRad float64) Response {
	if thetaIncRad < 0 {
		thetaIncRad = -thetaIncRad
	}
	if thetaIncRad > math.Pi/2-1e-6 {
		thetaIncRad = math.Pi/2 - 1e-6
	}
	if freqHz <= 0 {
		freqHz = 10e9
	}

	k0 := WaveNumber(freqHz)
	sinT := math.Sin(thetaIncRad)
	cosT := math.Cos(thetaIncRad)
	sin2T := sinT * sinT

	z0TE := complex(Eta0/cosT, 0)
	z0TM := complex(Eta0*cosT, 0)

	mTE := mat2Eye()
	mTM := mat2Eye()

	if s != nil {
		for _, layer := range s.Layers {
			if layer.SheetResistanceOhm > 0 {
				// Thin resistive sheet in shunt: Y_s = 1 / R_s
				ys := complex(1.0/layer.SheetResistanceOhm, 0)
				shunt := mat2{{1, 0}, {ys, 1}}
				mTE = mTE.mul(shunt)
				mTM = mTM.mul(shunt)
			}
			if layer.ThicknessM > 0 {
				epsR, muR := layer.Material.ComplexEpsMu(freqHz)
				// Complex normal cosine: n_z = sqrt(eps_r*mu_r - sin^2(theta))
				nz := principalSqrtPassive(epsR*muR - complex(sin2T, 0))
				kz := complex(k0, 0) * nz
				phi := kz * complex(layer.ThicknessM, 0)
				// cos(phi) and j*sin(phi) for exp(+j*omega*t) propagation exp(-j*kz*d)
				cPhi := cmplx.Cos(phi)
				jSPhi := complex(0, 1) * cmplx.Sin(phi)

				// Layer wave impedances for tangential (E_t, H_t):
				// Z_TE = (omega*mu / kz) = Eta0 * mu_r / nz
				// Z_TM = (kz / (omega*eps)) = Eta0 * nz / eps_r
				zTE := complex(Eta0, 0) * muR / nz
				zTM := complex(Eta0, 0) * nz / epsR

				layerTE := mat2{{cPhi, jSPhi * zTE}, {jSPhi / zTE, cPhi}}
				layerTM := mat2{{cPhi, jSPhi * zTM}, {jSPhi / zTM, cPhi}}
				mTE = mTE.mul(layerTE)
				mTM = mTM.mul(layerTM)
			}
		}
	}

	var rTE, rTM, tTE, tTM complex128
	backing := BackingPEC
	if s != nil && s.Backing != "" {
		backing = s.Backing
	}

	if backing == BackingPEC {
		// Short-circuit termination: E_t(end) = 0 => Z_in = B / D
		// R_Et = (B - D*Z0) / (B + D*Z0)
		bTE, dTE := mTE[0][1], mTE[1][1]
		rTE = (bTE - dTE*z0TE) / (bTE + dTE*z0TE)

		bTM, dTM := mTM[0][1], mTM[1][1]
		rEtTM := (bTM - dTM*z0TM) / (bTM + dTM*z0TM)
		rTM = -rEtTM // IEEE TM convention (+1 on PEC)
	} else {
		// Free-space termination: Z_load = Z_0
		// R_Et = (A*Z0 + B - C*Z0^2 - D*Z0) / (A*Z0 + B + C*Z0^2 + D*Z0)
		// T    = 2*Z0 / (A*Z0 + B + C*Z0^2 + D*Z0)
		denTE := mTE[0][0]*z0TE + mTE[0][1] + mTE[1][0]*z0TE*z0TE + mTE[1][1]*z0TE
		numTE := mTE[0][0]*z0TE + mTE[0][1] - mTE[1][0]*z0TE*z0TE - mTE[1][1]*z0TE
		rTE = numTE / denTE
		tTE = (2 * z0TE) / denTE

		denTM := mTM[0][0]*z0TM + mTM[0][1] + mTM[1][0]*z0TM*z0TM + mTM[1][1]*z0TM
		numTM := mTM[0][0]*z0TM + mTM[0][1] - mTM[1][0]*z0TM*z0TM - mTM[1][1]*z0TM
		rTM = -(numTM / denTM)
		tTM = (2 * z0TM) / denTM
	}

	mag2TE := real(rTE)*real(rTE) + imag(rTE)*imag(rTE)
	mag2TM := real(rTM)*real(rTM) + imag(rTM)*imag(rTM)
	avgMag2 := 0.5 * (mag2TE + mag2TM)

	resp := Response{
		FreqHz:       freqHz,
		ThetaIncRad:  thetaIncRad,
		RTE:          rTE,
		RTM:          rTM,
		TTE:          tTE,
		TTM:          tTM,
		ReflectTEDB:  powerToDB(mag2TE),
		ReflectTMDB:  powerToDB(mag2TM),
		ReflectAvgDB: powerToDB(avgMag2),
	}

	if backing == BackingFreeSpace {
		t2TE := real(tTE)*real(tTE) + imag(tTE)*imag(tTE)
		t2TM := real(tTM)*real(tTM) + imag(tTM)*imag(tTM)
		tAvg := 0.5 * (t2TE + t2TM)
		resp.InsertLossDB = -powerToDB(tAvg)

		// Insertion Phase Delay (IPD): phase lag relative to equivalent free-space thickness.
		var totalD float64
		if s != nil {
			for _, l := range s.Layers {
				totalD += l.ThicknessM
			}
		}
		freePhase := -k0 * totalD * cosT
		tPhase := 0.5 * (cmplx.Phase(tTE) + cmplx.Phase(tTM))
		ipd := freePhase - tPhase
		// Wrap to (-pi, pi]
		for ipd > math.Pi {
			ipd -= 2 * math.Pi
		}
		for ipd <= -math.Pi {
			ipd += 2 * math.Pi
		}
		resp.PhaseDelayRad = ipd
	}

	return resp
}

// RadomeBoresightErrorRad estimates the radome boresight error (BSE) in radians at
// gimbal scan angle thetaRad [rad] for a radome wall Stack using the finite-difference
// Insertion Phase Delay (IPD) gradient: BSE ~ -(1 / (k0 * D_ap)) * d(IPD)/d(theta)
// scaled by incidence asymmetry across an aperture of diameter apertureM [m].
func (s *Stack) RadomeBoresightErrorRad(freqHz, thetaRad, apertureM float64) float64 {
	if s == nil || s.Backing != BackingFreeSpace || apertureM <= 0 {
		return 0
	}
	dTheta := 0.5 * math.Pi / 180.0
	t1 := math.Max(0, thetaRad-dTheta)
	t2 := math.Min(math.Pi/2-0.01, thetaRad+dTheta)
	if t2 <= t1 {
		return 0
	}
	r1 := s.Evaluate(freqHz, t1)
	r2 := s.Evaluate(freqHz, t2)
	dIPD := r2.PhaseDelayRad - r1.PhaseDelayRad
	// Unwrap small step
	if dIPD > math.Pi {
		dIPD -= 2 * math.Pi
	} else if dIPD < -math.Pi {
		dIPD += 2 * math.Pi
	}
	slope := dIPD / (t2 - t1)
	k0 := WaveNumber(freqHz)
	// Ogive nose radome incidence-angle asymmetry across aperture
	return math.Abs(slope) / (k0 * apertureM)
}

func powerToDB(p float64) float64 {
	if p < 1e-12 {
		return -120.0
	}
	return 10.0 * math.Log10(p)
}

// --- Built-In Industrial RAM & Radome Library ---

// PEC returns a bare Perfect Electrical Conductor surface (0 dB reflection).
func PEC() *Stack {
	return &Stack{
		Name:    "Bare PEC Metal",
		Backing: BackingPEC,
	}
}

// SalisburyScreen constructs a classic quarter-wave Salisbury screen tuned to
// designFreqHz [Hz] with spacer permittivity epsR (>= 1) and resistive sheet Rs = Eta0.
// Produces an exact analytical reflection null (>30 dB reduction) at designFreqHz, normal incidence.
func SalisburyScreen(designFreqHz, epsR float64) *Stack {
	if designFreqHz <= 0 {
		designFreqHz = 10e9
	}
	if epsR < 1.0 {
		epsR = 1.0
	}
	d := Wavelength(designFreqHz) / (4.0 * math.Sqrt(epsR))
	return &Stack{
		Name:    fmt.Sprintf("Salisbury Screen (%.2f GHz)", designFreqHz*1e-9),
		Backing: BackingPEC,
		Layers: []Layer{
			{
				Name:               "Resistive Front Sheet",
				SheetResistanceOhm: Eta0,
			},
			{
				Name:       "Quarter-Wave Dielectric Spacer",
				ThicknessM: d,
				Material: Material{
					Name:      "Lossless Honeycomb Spacer",
					EpsInf:    epsR,
					EpsStatic: epsR,
					MuInf:     1.0,
					MuStatic:  1.0,
				},
			},
		},
	}
}

// JaumannAbsorber constructs a broadband multi-layer Jaumann absorber with nLayers
// tapered resistive sheets separated by quarter-wave low-permittivity foam spacers.
func JaumannAbsorber(centerFreqHz float64, nLayers int) *Stack {
	if centerFreqHz <= 0 {
		centerFreqHz = 10e9
	}
	if nLayers < 2 {
		nLayers = 2
	}
	if nLayers > 5 {
		nLayers = 5
	}
	epsSpacer := 1.08
	d := Wavelength(centerFreqHz) / (4.0 * math.Sqrt(epsSpacer))
	spacerMat := Material{
		Name:      "Rohacell Foam Spacer",
		EpsInf:    epsSpacer,
		EpsStatic: epsSpacer,
		LossTanE:  0.002,
		MuInf:     1.0,
		MuStatic:  1.0,
	}
	// Exponentially tapered sheet resistances from outer (high R) to inner (low R)
	layers := make([]Layer, 0, nLayers*2)
	for i := 0; i < nLayers; i++ {
		frac := float64(i) / float64(nLayers-1)
		// Outer sheet ~ 2.4*Eta0, inner sheet ~ 0.65*Eta0
		rs := Eta0 * (2.4 * math.Pow(0.27, frac))
		layers = append(layers,
			Layer{
				Name:               fmt.Sprintf("Jaumann Sheet %d", i+1),
				SheetResistanceOhm: rs,
			},
			Layer{
				Name:       fmt.Sprintf("Jaumann Spacer %d", i+1),
				ThicknessM: d,
				Material:   spacerMat,
			},
		)
	}
	return &Stack{
		Name:    fmt.Sprintf("Jaumann %d-Layer Broadband (%.1f GHz)", nLayers, centerFreqHz*1e-9),
		Backing: BackingPEC,
		Layers:  layers,
	}
}

// CarbonylIronRAM constructs a thin elastomeric magnetic ferrite / carbonyl-iron
// RAM coating (typical military fighter tactical paint / iron-ball paint).
func CarbonylIronRAM(thicknessM float64) *Stack {
	s := presetStack("carbonyl_iron") // default 1.8 mm tuned near X-band
	if thicknessM > 0 {
		s.Layers[0].ThicknessM = thicknessM
	}
	s.Name = fmt.Sprintf("Carbonyl-Iron Magnetic RAM (%.2f mm)", s.Layers[0].ThicknessM*1e3)
	return s
}

// BroadbandStealthRAM constructs a 3-layer graded 5th-gen fighter RAS/RAM stack
// (low-eps polyurethane topcoat + tapered carbon resistive sheet + low-eps syntactic
// spacer + magnetic ferrite base) delivering >15 dB X-band reduction (~4.0 mm total).
func BroadbandStealthRAM() *Stack {
	return presetStack("broadband_stealth")
}

// ITOGoldCanopy models an Indium-Tin-Oxide / vapor-deposited gold canopy film
// (Rs ~ 15 Ohm/sq) that prevents X-band radar penetration into the cockpit cavity
// while preserving optical visibility.
func ITOGoldCanopy() *Stack {
	return presetStack("ito_gold_canopy")
}

// QuartzRadome constructs a half-wave monolithic fused-quartz/cyanate-ester nose radome
// wall tuned for minimum insertion loss and boresight error at designFreqHz (e.g. 10 GHz X-band).
func QuartzRadome(designFreqHz float64) *Stack {
	if designFreqHz <= 0 {
		designFreqHz = 10e9
	}
	epsR := 3.78 // Fused quartz / astroquartz-cyanate-ester
	// Half-wave wall thickness at nominal 30 deg incidence: d = lambda / (2 * sqrt(eps_r - sin^2(30 deg)))
	sin30 := 0.5
	d := Wavelength(designFreqHz) / (2.0 * math.Sqrt(epsR-sin30*sin30))
	return &Stack{
		Name:    fmt.Sprintf("Astroquartz Half-Wave Radome (%.1f GHz)", designFreqHz*1e-9),
		Backing: BackingFreeSpace,
		Layers: []Layer{
			{
				Name:       "Astroquartz-Cyanate Ester Wall",
				ThicknessM: d,
				Material: Material{
					Name:      "Astroquartz-II / Cyanate Ester",
					EpsInf:    epsR,
					EpsStatic: epsR,
					LossTanE:  0.004,
					MuInf:     1.0,
					MuStatic:  1.0,
				},
			},
		},
	}
}
