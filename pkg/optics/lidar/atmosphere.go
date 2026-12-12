package lidar

import (
	"fmt"
	"math"
)

const (
	planckJSec    = 6.62607015e-34 // Planck constant [J*s]
	speedOfLight  = 2.99792458e8   // Speed of light [m/s]
	electronQ     = 1.602176634e-19
	boltzmannJK   = 1.380649e-23
	ln10Over10    = 0.23025850929940458 // dB to Np conversion
)

// WeatherCondition enumerates standard atmospheric propagation regimes.
type WeatherCondition string

const (
	WeatherClear    WeatherCondition = "clear"
	WeatherHaze     WeatherCondition = "haze"
	WeatherMaritime WeatherCondition = "maritime"
	WeatherRain     WeatherCondition = "rain"
	WeatherFog      WeatherCondition = "fog"
)

// AtmosphereSpec configures Kruse/Kim visibility extinction and rain loss.
type AtmosphereSpec struct {
	Condition       WeatherCondition `json:"condition"`
	VisibilityKM    float64          `json:"visibility_km"`
	RainRateMMH     float64          `json:"rain_rate_mmh,omitempty"`
	AerosolFloorKM1 float64          `json:"aerosol_floor_km1,omitempty"`
	SolarIrradWM2NM float64          `json:"solar_irrad_wm2_nm,omitempty"` // background solar spectral irradiance
}

// AtmospherePreset returns a physically grounded AtmosphereSpec for cond.
func AtmospherePreset(cond WeatherCondition) AtmosphereSpec {
	switch cond {
	case WeatherHaze:
		return AtmosphereSpec{
			Condition:       WeatherHaze,
			VisibilityKM:    6.0,
			SolarIrradWM2NM: 0.35,
		}
	case WeatherMaritime:
		return AtmosphereSpec{
			Condition:       WeatherMaritime,
			VisibilityKM:    10.0,
			AerosolFloorKM1: 0.08,
			SolarIrradWM2NM: 0.40,
		}
	case WeatherRain:
		return AtmosphereSpec{
			Condition:       WeatherRain,
			VisibilityKM:    3.0,
			RainRateMMH:     10.0,
			SolarIrradWM2NM: 0.15,
		}
	case WeatherFog:
		return AtmosphereSpec{
			Condition:       WeatherFog,
			VisibilityKM:    0.5,
			SolarIrradWM2NM: 0.10,
		}
	default:
		return AtmosphereSpec{
			Condition:       WeatherClear,
			VisibilityKM:    23.0,
			SolarIrradWM2NM: 0.50,
		}
	}
}

// ExtinctionPerKM computes the one-way atmospheric extinction coefficient
// alpha(lambda) [km^-1] using the Kim/Kruse visibility model plus optional
// Carbonneau rain attenuation.
func (a AtmosphereSpec) ExtinctionPerKM(wavelengthNM float64) float64 {
	vis := a.VisibilityKM
	if vis <= 0 {
		vis = 23.0
	}
	wl := wavelengthNM
	if wl <= 0 {
		wl = 905.0
	}

	// Kim/Kruse particle-size distribution exponent q(V).
	var q float64
	switch {
	case vis > 50.0:
		q = 1.6
	case vis > 6.0:
		q = 1.3
	case vis > 1.0:
		q = 0.16*vis + 0.34
	case vis > 0.5:
		q = vis - 0.5
	default:
		q = 0.0
	}

	alpha := (3.91 / vis) * math.Pow(wl/550.0, -q)
	if a.AerosolFloorKM1 > 0 {
		alpha += a.AerosolFloorKM1
	}
	if a.RainRateMMH > 0 {
		// Carbonneau empirical rain attenuation [dB/km] converted to Np/km.
		rainDBPerKM := 1.076 * math.Pow(a.RainRateMMH, 0.67)
		alpha += rainDBPerKM * ln10Over10
	}
	return alpha
}

// OneWayTransmittance returns exp(-alpha * R_km) at rangeM [m].
func (a AtmosphereSpec) OneWayTransmittance(wavelengthNM, rangeM float64) float64 {
	if rangeM <= 0 {
		return 1.0
	}
	alpha := a.ExtinctionPerKM(wavelengthNM)
	return math.Exp(-alpha * (rangeM * 1e-3))
}

// SensorSpec defines the transmitter, optics, and photodetector parameters of
// a pulsed monostatic LiDAR sensor.
type SensorSpec struct {
	Name                string  `json:"name"`
	WavelengthNM        float64 `json:"wavelength_nm"`
	PeakPowerW          float64 `json:"peak_power_w"`
	PulseWidthNS        float64 `json:"pulse_width_ns"`
	BeamDivergenceMRad  float64 `json:"beam_divergence_mrad"`
	ApertureDiameterM   float64 `json:"aperture_diameter_m"`
	ReceiverFOVMRad     float64 `json:"receiver_fov_mrad"`
	OpticalFilterNM     float64 `json:"optical_filter_nm"`
	OpticsEfficiency    float64 `json:"optics_efficiency"` // eta_tx * eta_rx
	QuantumEfficiency   float64 `json:"quantum_efficiency"`
	APDGain             float64 `json:"apd_gain"`
	ExcessNoiseFactor   float64 `json:"excess_noise_factor"`
	DarkCurrentA        float64 `json:"dark_current_a"`
	LoadResistanceOhm   float64 `json:"load_resistance_ohm"`
	NoiseTempK          float64 `json:"noise_temp_k"`
	AmplifierNoiseFigDB float64 `json:"amplifier_noise_fig_db"`
	PulsesIntegrated    int     `json:"pulses_integrated"`
}

// PresetAutomotive905 returns an eye-safe Class-1 905 nm automotive/UAV LiDAR.
func PresetAutomotive905() SensorSpec {
	return SensorSpec{
		Name:                "Automotive-905nm-Class1",
		WavelengthNM:        905.0,
		PeakPowerW:          75.0,
		PulseWidthNS:        5.0,
		BeamDivergenceMRad:  2.0,
		ApertureDiameterM:   0.025,
		ReceiverFOVMRad:     3.0,
		OpticalFilterNM:     25.0,
		OpticsEfficiency:    0.72,
		QuantumEfficiency:   0.75,
		APDGain:             80.0,
		ExcessNoiseFactor:   3.5,
		DarkCurrentA:        5e-9,
		LoadResistanceOhm:   1000.0,
		NoiseTempK:          300.0,
		AmplifierNoiseFigDB: 3.0,
		PulsesIntegrated:    1,
	}
}

// PresetEyeSafe1550 returns an eye-safe 1550 nm fiber-laser long-range LiDAR.
func PresetEyeSafe1550() SensorSpec {
	return SensorSpec{
		Name:                "EyeSafe-1550nm-Fiber",
		WavelengthNM:        1550.0,
		PeakPowerW:          5000.0,
		PulseWidthNS:        5.0,
		BeamDivergenceMRad:  0.6,
		ApertureDiameterM:   0.050,
		ReceiverFOVMRad:     1.0,
		OpticalFilterNM:     10.0,
		OpticsEfficiency:    0.78,
		QuantumEfficiency:   0.80,
		APDGain:             20.0,
		ExcessNoiseFactor:   4.0,
		DarkCurrentA:        20e-9,
		LoadResistanceOhm:   1000.0,
		NoiseTempK:          300.0,
		AmplifierNoiseFigDB: 2.5,
		PulsesIntegrated:    1,
	}
}

// PresetTactical1064 returns a high-power 1064 nm airborne/tactical ladar.
func PresetTactical1064() SensorSpec {
	return SensorSpec{
		Name:                "Tactical-1064nm-NdYAG",
		WavelengthNM:        1064.0,
		PeakPowerW:          50000.0,
		PulseWidthNS:        8.0,
		BeamDivergenceMRad:  0.5,
		ApertureDiameterM:   0.080,
		ReceiverFOVMRad:     0.8,
		OpticalFilterNM:     5.0,
		OpticsEfficiency:    0.80,
		QuantumEfficiency:   0.70,
		APDGain:             50.0,
		ExcessNoiseFactor:   3.2,
		DarkCurrentA:        10e-9,
		LoadResistanceOhm:   1000.0,
		NoiseTempK:          300.0,
		AmplifierNoiseFigDB: 2.5,
		PulsesIntegrated:    4,
	}
}

// LinkBudget holds received optical power, photon count, noise currents, and
// single-pulse / N-pulse SNR at a specific range.
type LinkBudget struct {
	RangeM              float64 `json:"range_m"`
	LCS_M2              float64 `json:"lcs_m2"`
	OneWayTransmittance float64 `json:"one_way_transmittance"`
	TwoWayTransmittance float64 `json:"two_way_transmittance"`
	ReceivedPowerW      float64 `json:"received_power_w"`
	ReceivedPhotons     float64 `json:"received_photons"`
	BackgroundPowerW    float64 `json:"background_power_w"`
	SignalCurrentA      float64 `json:"signal_current_a"`
	NoiseRMSCurrentA    float64 `json:"noise_rms_current_a"`
	SinglePulseSNR      float64 `json:"single_pulse_snr"`
	SinglePulseSNR_dB   float64 `json:"single_pulse_snr_db"`
	IntegratedSNR       float64 `json:"integrated_snr"`
	IntegratedSNR_dB    float64 `json:"integrated_snr_db"`
}

// ComputeLinkBudget evaluates the monostatic LiDAR range equation and
// photodetector noise model at rangeM for a target of laser cross section lcsM2.
func ComputeLinkBudget(
	sensor SensorSpec,
	atmo AtmosphereSpec,
	lcsM2 float64,
	rangeM float64,
) (LinkBudget, error) {
	if rangeM <= 0 || !isFinite(rangeM) {
		return LinkBudget{}, fmt.Errorf("lidar: invalid range %.4f m", rangeM)
	}
	if lcsM2 < 0 || !isFinite(lcsM2) {
		return LinkBudget{}, fmt.Errorf("lidar: invalid lcs %.4f m^2", lcsM2)
	}
	if sensor.WavelengthNM <= 0 || sensor.PeakPowerW <= 0 || sensor.ApertureDiameterM <= 0 || sensor.BeamDivergenceMRad <= 0 {
		return LinkBudget{}, fmt.Errorf("lidar: invalid sensor spec %q", sensor.Name)
	}

	wlM := sensor.WavelengthNM * 1e-9
	tau1 := atmo.OneWayTransmittance(sensor.WavelengthNM, rangeM)
	tau2 := tau1 * tau1

	divRad := sensor.BeamDivergenceMRad * 1e-3
	etaSys := sensor.OpticsEfficiency
	if etaSys <= 0 {
		etaSys = 0.75
	}

	// Monostatic LiDAR range equation:
	// P_r = P_t * eta_sys * tau_atm^2 * sigma * D_r^2 / (4 * pi * theta_div^2 * R^4)
	r2 := rangeM * rangeM
	r4 := r2 * r2
	pr := (sensor.PeakPowerW * etaSys * tau2 * lcsM2 * sensor.ApertureDiameterM * sensor.ApertureDiameterM) /
		(4.0 * math.Pi * divRad * divRad * r4)

	pulseS := sensor.PulseWidthNS * 1e-9
	if pulseS <= 0 {
		pulseS = 5e-9
	}
	photonE := (planckJSec * speedOfLight) / wlM
	photons := (pr * pulseS) / photonE

	// Photodetector responsivity R = QE * q * lambda / (h * c) [A/W].
	qe := sensor.QuantumEfficiency
	if qe <= 0 {
		qe = 0.75
	}
	resp := qe * electronQ / photonE
	gain := sensor.APDGain
	if gain <= 0 {
		gain = 1.0
	}
	fEx := sensor.ExcessNoiseFactor
	if fEx <= 0 {
		fEx = 1.0
	}

	// Receiver matched bandwidth B ~= 0.5 / tau_pulse.
	bwHz := 0.5 / pulseS

	// Solar background power entering receiver FOV.
	aRx := 0.25 * math.Pi * sensor.ApertureDiameterM * sensor.ApertureDiameterM
	fovRad := sensor.ReceiverFOVMRad * 1e-3
	if fovRad <= 0 {
		fovRad = divRad
	}
	omegaFOV := 0.25 * math.Pi * fovRad * fovRad
	solarL := atmo.SolarIrradWM2NM
	if solarL <= 0 {
		solarL = 0.30
	}
	// Scale solar background down at 1550 nm relative to 905 nm (solar spectrum drop).
	if sensor.WavelengthNM >= 1400 {
		solarL *= 0.28
	} else if sensor.WavelengthNM >= 1000 {
		solarL *= 0.72
	}
	filterNM := sensor.OpticalFilterNM
	if filterNM <= 0 {
		filterNM = 15.0
	}
	pBG := (solarL / math.Pi) * filterNM * aRx * omegaFOV * etaSys

	iSig := resp * gain * pr
	iShotVar := 2.0 * electronQ * gain * gain * fEx * (resp*(pr+pBG) + sensor.DarkCurrentA) * bwHz

	rLoad := sensor.LoadResistanceOhm
	if rLoad <= 0 {
		rLoad = 1000.0
	}
	tempK := sensor.NoiseTempK
	if tempK <= 0 {
		tempK = 300.0
	}
	ampNF := math.Pow(10.0, sensor.AmplifierNoiseFigDB/10.0)
	if ampNF < 1.0 {
		ampNF = 1.0
	}
	iThermVar := (4.0 * boltzmannJK * tempK * ampNF * bwHz) / rLoad

	noiseRMS := math.Sqrt(math.Max(iShotVar+iThermVar, 1e-30))
	snr1 := (iSig * iSig) / math.Max(iShotVar+iThermVar, 1e-30)

	pulses := sensor.PulsesIntegrated
	if pulses < 1 {
		pulses = 1
	}
	// Non-coherent N-pulse integration gain (~sqrt(N) in voltage, N^0.8 in power).
	snrN := snr1 * math.Pow(float64(pulses), 0.8)

	return LinkBudget{
		RangeM:              rangeM,
		LCS_M2:              lcsM2,
		OneWayTransmittance: tau1,
		TwoWayTransmittance: tau2,
		ReceivedPowerW:      pr,
		ReceivedPhotons:     photons,
		BackgroundPowerW:    pBG,
		SignalCurrentA:      iSig,
		NoiseRMSCurrentA:    noiseRMS,
		SinglePulseSNR:      snr1,
		SinglePulseSNR_dB:   toDB(snr1),
		IntegratedSNR:       snrN,
		IntegratedSNR_dB:    toDB(snrN),
	}, nil
}

func toDB(linear float64) float64 {
	if linear <= 1e-12 {
		return -120.0
	}
	return 10.0 * math.Log10(linear)
}
