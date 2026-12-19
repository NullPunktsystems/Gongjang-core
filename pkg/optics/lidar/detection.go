package lidar

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
)

// DetectionConfig configures Neyman-Pearson detection probability and polar
// stealth envelope evaluation.
type DetectionConfig struct {
	Sensor              SensorSpec       `json:"sensor"`
	Atmosphere          AtmosphereSpec   `json:"atmosphere"`
	FalseAlarmRate      float64          `json:"false_alarm_rate"` // P_fa, default 1e-6
	Catalog             *CoatingCatalog  `json:"-"`
	OverrideCoating     *CoatingMaterial `json:"-"`
	EnableSelfShadowing bool             `json:"enable_self_shadowing,omitempty"`
	AzimuthStepDeg      float64          `json:"azimuth_step_deg,omitempty"`   // default 15 deg
	ElevationDeg        float64          `json:"elevation_deg,omitempty"`      // default 0 deg
	MaxSearchRangeM     float64          `json:"max_search_range_m,omitempty"` // default 50000 m
}

// PolarEnvelopePoint summarizes LCS and detection ranges at one aspect angle.
type PolarEnvelopePoint struct {
	AzimuthDeg   float64 `json:"azimuth_deg"`
	ElevationDeg float64 `json:"elevation_deg"`
	LCS_M2       float64 `json:"lcs_m2"`
	LCS_dBsm     float64 `json:"lcs_dbsm"`
	MaxRange50M  float64 `json:"max_range_50_m"`
	MaxRange90M  float64 `json:"max_range_90_m"`
}

// StealthSummary aggregates polar LCS statistics, max detection ranges, and
// worst-case facet hotspots for 3D viewport heatmaps and design briefs.
type StealthSummary struct {
	MeshName         string               `json:"mesh_name"`
	SensorName       string               `json:"sensor_name"`
	WavelengthNM     float64              `json:"wavelength_nm"`
	Weather          WeatherCondition     `json:"weather"`
	FalseAlarmRate   float64              `json:"false_alarm_rate"`
	MeanLCS_M2       float64              `json:"mean_lcs_m2"`
	MeanLCS_dBsm     float64              `json:"mean_lcs_dbsm"`
	PeakLCS_M2       float64              `json:"peak_lcs_m2"`
	PeakLCS_dBsm     float64              `json:"peak_lcs_dbsm"`
	PeakAzimuthDeg   float64              `json:"peak_azimuth_deg"`
	MinLCS_M2        float64              `json:"min_lcs_m2"`
	MaxRange50M      float64              `json:"max_range_50_m"`
	MaxRange90M      float64              `json:"max_range_90_m"`
	MeanRange90M     float64              `json:"mean_range_90_m"`
	PolarEnvelope    []PolarEnvelopePoint `json:"polar_envelope"`
	PeakViewHotspots []FacetHotspot       `json:"peak_view_hotspots"`
}

// DetectionProbability computes the Neyman-Pearson detection probability P_d
// for a given linear electrical power SNR, false-alarm probability P_fa, and
// non-coherently integrated pulse count N using the North/Marcum-Q Gaussian-Q
// approximation for envelope-detected laser radar.
func DetectionProbability(snrLinear, pfa float64, pulses int) float64 {
	if !isFinite(snrLinear) || snrLinear <= 0 {
		return clamp(pfa, 0, 1)
	}
	if !isFinite(pfa) || pfa <= 0 {
		pfa = 1e-6
	}
	if pfa >= 1 {
		return 1.0
	}
	if pulses < 1 {
		pulses = 1
	}

	// Non-coherent integration effective SNR using Albersheim's scaling.
	snrEff := snrLinear * math.Pow(float64(pulses), 0.8)

	// Detection threshold T_th = sqrt(-2 * ln(P_fa)) for Rayleigh noise envelope.
	thresh := math.Sqrt(-2.0 * math.Log(pfa))
	// Non-central Ricean / Marcum-Q1 approximation (North / Parl):
	// Q_1(a, b) ~= 0.5 * erfc((b - sqrt(a^2 + 1)) / sqrt(2)) for a = sqrt(2*SNR), b = thresh.
	a := math.Sqrt(2.0 * snrEff)
	z := (thresh - math.Sqrt(a*a+1.0)) / math.Sqrt2
	pd := 0.5 * math.Erfc(z)
	return clamp(pd, pfa, 1.0)
}

// MaxDetectionRangeM computes the maximum range [m] at which the sensor
// achieves at least targetPd (e.g. 0.50 or 0.90) against a target of laser
// cross section lcsM2 via deterministic bisection.
func MaxDetectionRangeM(
	sensor SensorSpec,
	atmo AtmosphereSpec,
	lcsM2 float64,
	pfa float64,
	targetPd float64,
	maxSearchM float64,
) (float64, error) {
	if lcsM2 <= 0 {
		return 0, nil
	}
	if targetPd <= 0 || targetPd >= 1 {
		return 0, fmt.Errorf("lidar: target_pd %.4f must be in (0, 1)", targetPd)
	}
	if pfa <= 0 || pfa >= 1 {
		pfa = 1e-6
	}
	if maxSearchM <= 0 {
		maxSearchM = 50000.0
	}

	evalPd := func(r float64) (float64, error) {
		lb, err := ComputeLinkBudget(sensor, atmo, lcsM2, r)
		if err != nil {
			return 0, err
		}
		return DetectionProbability(lb.SinglePulseSNR, pfa, sensor.PulsesIntegrated), nil
	}

	pdMin, err := evalPd(1.0)
	if err != nil {
		return 0, err
	}
	if pdMin < targetPd {
		return 0, nil
	}

	pdMax, err := evalPd(maxSearchM)
	if err != nil {
		return 0, err
	}
	if pdMax >= targetPd {
		return maxSearchM, nil
	}

	lo := 1.0
	hi := maxSearchM
	for range 48 {
		mid := 0.5 * (lo + hi)
		pd, err := evalPd(mid)
		if err != nil {
			return 0, err
		}
		if pd >= targetPd {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi), nil
}

// EvaluateStealth runs a full 360-degree monostatic azimuth sweep at
// cfg.ElevationDeg over mesh and returns polar LCS, detection range envelopes
// (P_d = 0.50 and P_d = 0.90), and peak-aspect facet hotspots.
func EvaluateStealth(mesh *Mesh, cfg DetectionConfig) (*StealthSummary, error) {
	if mesh == nil || len(mesh.Facets) == 0 {
		return nil, errors.New("lidar: empty target mesh")
	}
	stepDeg := cfg.AzimuthStepDeg
	if stepDeg <= 0 {
		stepDeg = 15.0
	}
	pfa := cfg.FalseAlarmRate
	if pfa <= 0 || pfa >= 1 {
		pfa = 1e-6
	}
	maxSearch := cfg.MaxSearchRangeM
	if maxSearch <= 0 {
		maxSearch = 50000.0
	}

	nSteps := max(int(math.Round(360.0/stepDeg)), 1)
	lcsOpts := LCSOptions{
		WavelengthNM:        cfg.Sensor.WavelengthNM,
		Catalog:             cfg.Catalog,
		OverrideCoating:     cfg.OverrideCoating,
		EnableSelfShadowing: cfg.EnableSelfShadowing,
		TopHotspots:         10,
	}

	prepped, wl, topK, err := prepareMesh(mesh, lcsOpts)
	if err != nil {
		return nil, err
	}

	envelope := make([]PolarEnvelopePoint, nSteps)
	stepErrs := make([]error, nSteps)
	stepSpan := 360.0 / float64(nSteps)

	evalStep := func(i int) {
		az := float64(i) * stepSpan
		dir := DirectionFromAzEl(az, cfg.ElevationDeg)

		res, err := computeLCSPreparedValue(prepped, dir, dir, wl, cfg.EnableSelfShadowing, 0, nil)
		if err != nil {
			stepErrs[i] = fmt.Errorf("compute lcs at az=%.1f: %w", az, err)
			return
		}

		r50, err := MaxDetectionRangeM(cfg.Sensor, cfg.Atmosphere, res.TotalLCS_M2, pfa, 0.50, maxSearch)
		if err != nil {
			stepErrs[i] = err
			return
		}
		r90, err := MaxDetectionRangeM(cfg.Sensor, cfg.Atmosphere, res.TotalLCS_M2, pfa, 0.90, maxSearch)
		if err != nil {
			stepErrs[i] = err
			return
		}

		envelope[i] = PolarEnvelopePoint{
			AzimuthDeg:   az,
			ElevationDeg: cfg.ElevationDeg,
			LCS_M2:       res.TotalLCS_M2,
			LCS_dBsm:     res.TotalLCS_dBsm,
			MaxRange50M:  r50,
			MaxRange90M:  r90,
		}
	}

	workers := min(runtime.GOMAXPROCS(0), nSteps)
	if workers <= 1 {
		for i := range nSteps {
			evalStep(i)
		}
	} else {
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := range workers {
			go func(wid int) {
				defer wg.Done()
				for i := wid; i < nSteps; i += workers {
					evalStep(i)
				}
			}(w)
		}
		wg.Wait()
	}

	sumLCS := 0.0
	sumR90 := 0.0
	peakLCS := -1.0
	peakAz := 0.0
	peakIdx := -1
	minLCS := math.Inf(1)
	maxR50 := 0.0
	maxR90 := 0.0

	for i := range nSteps {
		if stepErrs[i] != nil {
			return nil, stepErrs[i]
		}
		pt := envelope[i]
		sumLCS += pt.LCS_M2
		sumR90 += pt.MaxRange90M
		if pt.LCS_M2 > peakLCS {
			peakLCS = pt.LCS_M2
			peakAz = pt.AzimuthDeg
			peakIdx = i
		}
		if pt.LCS_M2 < minLCS {
			minLCS = pt.LCS_M2
		}
		if pt.MaxRange50M > maxR50 {
			maxR50 = pt.MaxRange50M
		}
		if pt.MaxRange90M > maxR90 {
			maxR90 = pt.MaxRange90M
		}
	}

	var peakHotspots []FacetHotspot
	if peakIdx >= 0 {
		peakDir := DirectionFromAzEl(peakAz, cfg.ElevationDeg)
		peakRes, err := computeLCSPrepared(prepped, peakDir, peakDir, wl, cfg.EnableSelfShadowing, topK)
		if err != nil {
			return nil, fmt.Errorf("compute lcs at az=%.1f: %w", peakAz, err)
		}
		peakHotspots = peakRes.Hotspots
	}

	meanLCS := sumLCS / float64(len(envelope))
	return &StealthSummary{
		MeshName:         mesh.Name,
		SensorName:       cfg.Sensor.Name,
		WavelengthNM:     cfg.Sensor.WavelengthNM,
		Weather:          cfg.Atmosphere.Condition,
		FalseAlarmRate:   pfa,
		MeanLCS_M2:       meanLCS,
		MeanLCS_dBsm:     toDB(meanLCS),
		PeakLCS_M2:       peakLCS,
		PeakLCS_dBsm:     toDB(peakLCS),
		PeakAzimuthDeg:   peakAz,
		MinLCS_M2:        minLCS,
		MaxRange50M:      maxR50,
		MaxRange90M:      maxR90,
		MeanRange90M:     sumR90 / float64(len(envelope)),
		PolarEnvelope:    envelope,
		PeakViewHotspots: peakHotspots,
	}, nil
}
