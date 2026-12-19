// Package montecarlo implements a seeded deterministic manufacturing-tolerance
// and environmental uncertainty Monte Carlo dispersion engine.
//
// Each trial index i derives an independent deterministic 128-bit PCG sub-seed
// (math/rand/v2) from (BaseSeed, i) and writes into pre-allocated storage,
// guaranteeing 100% bit-identical statistics regardless of worker count or
// goroutine scheduling order.
package montecarlo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"sync"
)

const (
	maxMonteCarloSamples = 100_000
	chi22DF95            = 5.991464547107982 // -2 * ln(1 - 0.95)
)

// DistKind selects a probability distribution for an uncertain input parameter.
type DistKind string

const (
	DistNormalTrunc3Sigma DistKind = "normal_trunc_3sigma"
	DistUniform           DistKind = "uniform"
	DistTriangular        DistKind = "triangular"
)

// ParamDist defines one uncertain manufacturing or environmental parameter.
type ParamDist struct {
	Name       string   `json:"name"`
	Kind       DistKind `json:"kind"`
	Mean       float64  `json:"mean,omitempty"`
	Sigma      float64  `json:"sigma,omitempty"`
	TruncSigma float64  `json:"trunc_sigma,omitempty"` // Default 3.0 (+/-3 sigma) when <= 0
	Min        float64  `json:"min,omitempty"`
	Mode       float64  `json:"mode,omitempty"`
	Max        float64  `json:"max,omitempty"`
}

// Validate checks distribution parameters for finiteness and domain validity.
func (d ParamDist) Validate() error {
	if d.Name == "" {
		return errors.New("montecarlo: parameter name is required")
	}
	for _, v := range [6]float64{d.Mean, d.Sigma, d.TruncSigma, d.Min, d.Mode, d.Max} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("montecarlo: parameter %q has non-finite distribution bound", d.Name)
		}
	}
	switch d.Kind {
	case DistNormalTrunc3Sigma:
		if d.Sigma < 0 {
			return fmt.Errorf("montecarlo: parameter %q sigma must be >= 0 (got %g)", d.Name, d.Sigma)
		}
	case DistUniform:
		if d.Max < d.Min {
			return fmt.Errorf("montecarlo: parameter %q uniform max (%g) < min (%g)", d.Name, d.Max, d.Min)
		}
	case DistTriangular:
		if d.Max < d.Min || d.Mode < d.Min || d.Mode > d.Max {
			return fmt.Errorf("montecarlo: parameter %q triangular requires min <= mode <= max (got [%g, %g, %g])", d.Name, d.Min, d.Mode, d.Max)
		}
	default:
		return fmt.Errorf("montecarlo: parameter %q unsupported distribution kind %q", d.Name, d.Kind)
	}
	return nil
}

// Sample draws one deterministic variate from d using rng.
func (d ParamDist) Sample(rng *rand.Rand) float64 {
	switch d.Kind {
	case DistNormalTrunc3Sigma:
		if d.Sigma == 0 {
			return d.Mean
		}
		trunc := d.TruncSigma
		if trunc <= 0 {
			trunc = 3.0
		}
		for attempt := 0; attempt < 64; attempt++ {
			z := rng.NormFloat64()
			if math.Abs(z) <= trunc {
				return d.Mean + z*d.Sigma
			}
		}
		// Fallback clamp (probability < (0.0027)^64, unreachable in practice).
		z := math.Max(-trunc, math.Min(trunc, rng.NormFloat64()))
		return d.Mean + z*d.Sigma

	case DistUniform:
		if d.Max == d.Min {
			return d.Min
		}
		return d.Min + rng.Float64()*(d.Max-d.Min)

	case DistTriangular:
		if d.Max == d.Min {
			return d.Min
		}
		u := rng.Float64()
		fc := (d.Mode - d.Min) / (d.Max - d.Min)
		if u < fc {
			return d.Min + math.Sqrt(u*(d.Max-d.Min)*(d.Mode-d.Min))
		}
		return d.Max - math.Sqrt((1.0-u)*(d.Max-d.Min)*(d.Max-d.Mode))

	default:
		return d.Mean
	}
}

// ConstraintBound specifies a pass/fail engineering bound on a trial output metric.
type ConstraintBound struct {
	Name   string   `json:"name"`
	Metric string   `json:"metric"`
	Min    *float64 `json:"min,omitempty"`
	Max    *float64 `json:"max,omitempty"`
}

// TrialOutcome is returned by an EvalFunc for a single Monte Carlo sample.
type TrialOutcome struct {
	Metrics map[string]float64 `json:"metrics"`
	Point2D [2]float64         `json:"point_2d"`
}

// EvalFunc evaluates one perturbed parameter draw at sampleIdx.
type EvalFunc func(ctx context.Context, sampleIdx int, params map[string]float64) (TrialOutcome, error)

// Config specifies a deterministic Monte Carlo dispersion study.
type Config struct {
	Seed            uint64            `json:"seed"`
	NumSamples      int               `json:"num_samples"`
	Workers         int               `json:"workers"` // <= 1 runs single-threaded; >= 2 runs parallel worker pool
	Distributions   []ParamDist       `json:"distributions"`
	Constraints     []ConstraintBound `json:"constraints,omitempty"`
	DispersionAxisX string            `json:"dispersion_axis_x,omitempty"`
	DispersionAxisY string            `json:"dispersion_axis_y,omitempty"`
}

// SampleRecord stores the exact inputs, outputs, and constraint status of trial Index.
type SampleRecord struct {
	Index             int                `json:"index"`
	SubSeedHi         uint64             `json:"sub_seed_hi"`
	SubSeedLo         uint64             `json:"sub_seed_lo"`
	Params            map[string]float64 `json:"params"`
	Metrics           map[string]float64 `json:"metrics"`
	Point2D           [2]float64         `json:"point_2d"`
	Passed            bool               `json:"passed"`
	FailedConstraints []string           `json:"failed_constraints,omitempty"`
}

// MetricStats holds parametric and order-statistic summary bands for one scalar metric.
type MetricStats struct {
	Mean     float64 `json:"mean"`
	Variance float64 `json:"variance"`
	StdDev   float64 `json:"std_dev"`
	Min      float64 `json:"min"`
	P5       float64 `json:"p5"`
	P50      float64 `json:"p50"` // Median
	P95      float64 `json:"p95"`
	P99      float64 `json:"p99"`
	Max      float64 `json:"max"`
}

// DispersionEllipse2D characterizes the 2D covariance ellipse and CEP50/CEP95
// radii for a sampled (X, Y) output pair.
// eigen-ellipse and Circular Error Probable (50% and 95% CEP radii).
type DispersionEllipse2D struct {
	AxisXName       string  `json:"axis_x_name"`
	AxisYName       string  `json:"axis_y_name"`
	CenterX         float64 `json:"center_x"`
	CenterY         float64 `json:"center_y"`
	CovXX           float64 `json:"cov_xx"`
	CovXY           float64 `json:"cov_xy"`
	CovYY           float64 `json:"cov_yy"`
	EigenvalueMax   float64 `json:"eigenvalue_max"`
	EigenvalueMin   float64 `json:"eigenvalue_min"`
	SemiMajor1Sigma float64 `json:"semi_major_1sigma"`
	SemiMinor1Sigma float64 `json:"semi_minor_1sigma"`
	SemiMajor95     float64 `json:"semi_major_95"`
	SemiMinor95     float64 `json:"semi_minor_95"`
	AzimuthDeg      float64 `json:"azimuth_deg"`
	CEP50Radius     float64 `json:"cep50_radius"`
	CEP95Radius     float64 `json:"cep95_radius"`
}

// ConstraintSummary reports overall constraint pass probability and Wilson 95% confidence bounds.
type ConstraintSummary struct {
	PassCount       int            `json:"pass_count"`
	TotalCount      int            `json:"total_count"`
	PassProbability float64        `json:"pass_probability"`
	Wilson95Low     float64        `json:"wilson_95_low"`
	Wilson95High    float64        `json:"wilson_95_high"`
	FailureCounts   map[string]int `json:"failure_counts,omitempty"`
}

// ConvergencePoint records running Welford sample mean, sample variance, and
// standard error of the mean (StdDev / sqrt(n)) at prefix length SampleCount.
type ConvergencePoint struct {
	SampleCount    int     `json:"sample_count"`
	RunningMean    float64 `json:"running_mean"`
	RunningVar     float64 `json:"running_variance"`
	RunningStdDev  float64 `json:"running_std_dev"`
	StdErrorOfMean float64 `json:"std_error_of_mean"`
}

// Report is the complete deterministic output of a Monte Carlo dispersion run.
type Report struct {
	Seed         uint64                        `json:"seed"`
	NumSamples   int                           `json:"num_samples"`
	Workers      int                           `json:"workers"`
	Samples      []SampleRecord                `json:"samples"`
	Metrics      map[string]MetricStats        `json:"metrics"`
	Dispersion2D DispersionEllipse2D           `json:"dispersion_2d"`
	Constraints  ConstraintSummary             `json:"constraints"`
	Convergence  map[string][]ConvergencePoint `json:"convergence"`
}

func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// DeriveSampleSeeds computes the deterministic 128-bit PCG seed pair for sample index i.
func DeriveSampleSeeds(baseSeed uint64, sampleIdx int) (hi, lo uint64) {
	hi = splitMix64(baseSeed ^ (uint64(sampleIdx+1) * 0x517cc1b727220a95))
	lo = splitMix64(hi ^ (uint64(sampleIdx+1) * 0x94d049bb133111eb))
	return hi, lo
}

// Run executes a deterministic Monte Carlo dispersion study over Config.NumSamples
// using seeded math/rand/v2 PCG sub-streams per sample index.
func Run(ctx context.Context, cfg Config, evalFn EvalFunc) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if evalFn == nil {
		return nil, errors.New("montecarlo: evalFn is nil")
	}
	if cfg.NumSamples <= 0 || cfg.NumSamples > maxMonteCarloSamples {
		return nil, fmt.Errorf("montecarlo: NumSamples must be in [1, %d], got %d", maxMonteCarloSamples, cfg.NumSamples)
	}

	dists := make([]ParamDist, len(cfg.Distributions))
	copy(dists, cfg.Distributions)
	seenParam := make(map[string]bool, len(dists))
	for _, d := range dists {
		if err := d.Validate(); err != nil {
			return nil, err
		}
		if seenParam[d.Name] {
			return nil, fmt.Errorf("montecarlo: duplicate parameter distribution %q", d.Name)
		}
		seenParam[d.Name] = true
	}
	// Canonical lexical sort so sampling draw order never depends on caller map iteration.
	sort.Slice(dists, func(i, j int) bool { return dists[i].Name < dists[j].Name })

	workers := cfg.Workers
	if workers <= 0 {
		workers = 1
	}
	if workers > cfg.NumSamples {
		workers = cfg.NumSamples
	}

	samples := make([]SampleRecord, cfg.NumSamples)
	errs := make([]error, cfg.NumSamples)

	runOne := func(idx int, pcg *rand.PCG, rng *rand.Rand) {
		if err := ctx.Err(); err != nil {
			errs[idx] = err
			return
		}
		hi, lo := DeriveSampleSeeds(cfg.Seed, idx)
		pcg.Seed(hi, lo)
		params := make(map[string]float64, len(dists))
		for _, d := range dists {
			params[d.Name] = d.Sample(rng)
		}
		out, err := evalFn(ctx, idx, params)
		if err != nil {
			errs[idx] = fmt.Errorf("montecarlo sample %d: %w", idx, err)
			return
		}
		for k, v := range out.Metrics {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				errs[idx] = fmt.Errorf("montecarlo sample %d: metric %q is non-finite", idx, k)
				return
			}
		}
		if math.IsNaN(out.Point2D[0]) || math.IsInf(out.Point2D[0], 0) ||
			math.IsNaN(out.Point2D[1]) || math.IsInf(out.Point2D[1], 0) {
			errs[idx] = fmt.Errorf("montecarlo sample %d: Point2D is non-finite", idx)
			return
		}

		pt := out.Point2D
		if cfg.DispersionAxisX != "" {
			if vx, ok := out.Metrics[cfg.DispersionAxisX]; ok {
				pt[0] = vx
			}
		}
		if cfg.DispersionAxisY != "" {
			if vy, ok := out.Metrics[cfg.DispersionAxisY]; ok {
				pt[1] = vy
			}
		}

		passed := true
		var failed []string
		for _, c := range cfg.Constraints {
			v, ok := out.Metrics[c.Metric]
			if !ok {
				passed = false
				failed = append(failed, c.Name)
				continue
			}
			if (c.Min != nil && v < *c.Min) || (c.Max != nil && v > *c.Max) {
				passed = false
				label := c.Name
				if label == "" {
					label = c.Metric
				}
				failed = append(failed, label)
			}
		}

		samples[idx] = SampleRecord{
			Index:             idx,
			SubSeedHi:         hi,
			SubSeedLo:         lo,
			Params:            params,
			Metrics:           out.Metrics,
			Point2D:           pt,
			Passed:            passed,
			FailedConstraints: failed,
		}
	}

	if workers == 1 {
		pcg := rand.NewPCG(0, 0)
		rng := rand.New(pcg)
		for i := 0; i < cfg.NumSamples; i++ {
			runOne(i, pcg, rng)
			if errs[i] != nil {
				return nil, errs[i]
			}
		}
	} else {
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			start := (w * cfg.NumSamples) / workers
			end := ((w + 1) * cfg.NumSamples) / workers
			if start >= end {
				continue
			}
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				pcg := rand.NewPCG(0, 0)
				rng := rand.New(pcg)
				for idx := lo; idx < hi; idx++ {
					if ctx.Err() != nil {
						errs[idx] = ctx.Err()
						continue
					}
					runOne(idx, pcg, rng)
				}
			}(start, end)
		}
		wg.Wait()
		for i := 0; i < cfg.NumSamples; i++ {
			if errs[i] != nil {
				return nil, errs[i]
			}
		}
	}

	return summarizeDeterministically(cfg, workers, samples), nil
}

func summarizeDeterministically(cfg Config, workers int, samples []SampleRecord) *Report {
	n := len(samples)
	metricKeySet := make(map[string]bool)
	for _, s := range samples {
		for k := range s.Metrics {
			metricKeySet[k] = true
		}
	}
	metricKeys := make([]string, 0, len(metricKeySet))
	for k := range metricKeySet {
		metricKeys = append(metricKeys, k)
	}
	sort.Strings(metricKeys)

	metricsOut := make(map[string]MetricStats, len(metricKeys))
	convOut := make(map[string][]ConvergencePoint, len(metricKeys))

	vals := make([]float64, 0, n)
	for _, key := range metricKeys {
		vals = vals[:0]
		var wMean, wM2 float64
		var conv []ConvergencePoint
		for i, s := range samples {
			v, ok := s.Metrics[key]
			if !ok {
				continue
			}
			vals = append(vals, v)
			cnt := len(vals)
			delta := v - wMean
			wMean += delta / float64(cnt)
			delta2 := v - wMean
			wM2 += delta * delta2

			if shouldRecordConvergence(cnt, n) || i == n-1 {
				variance := 0.0
				if cnt > 1 {
					variance = wM2 / float64(cnt-1)
				}
				sd := math.Sqrt(math.Max(0, variance))
				sem := sd / math.Sqrt(float64(cnt))
				conv = append(conv, ConvergencePoint{
					SampleCount:    cnt,
					RunningMean:    wMean,
					RunningVar:     variance,
					RunningStdDev:  sd,
					StdErrorOfMean: sem,
				})
			}
		}
		metricsOut[key] = computeMetricStatsInPlace(vals, wMean, wM2)
		convOut[key] = conv
	}

	axisX := cfg.DispersionAxisX
	if axisX == "" {
		axisX = "x"
	}
	axisY := cfg.DispersionAxisY
	if axisY == "" {
		axisY = "y"
	}
	ellipse := computeDispersionEllipse2D(samples, axisX, axisY)

	passCnt := 0
	failCounts := make(map[string]int)
	for _, s := range samples {
		if s.Passed {
			passCnt++
		}
		for _, fc := range s.FailedConstraints {
			failCounts[fc]++
		}
	}
	pHat := float64(passCnt) / float64(n)
	lo95, hi95 := wilsonInterval95(passCnt, n)

	return &Report{
		Seed:         cfg.Seed,
		NumSamples:   n,
		Workers:      workers,
		Samples:      samples,
		Metrics:      metricsOut,
		Dispersion2D: ellipse,
		Constraints: ConstraintSummary{
			PassCount:       passCnt,
			TotalCount:      n,
			PassProbability: pHat,
			Wilson95Low:     lo95,
			Wilson95High:    hi95,
			FailureCounts:   failCounts,
		},
		Convergence: convOut,
	}
}

func shouldRecordConvergence(k, total int) bool {
	if total <= 64 || k == 1 || k == total {
		return true
	}
	if k&(k-1) == 0 {
		return true
	}
	step := total / 10
	return step > 0 && k%step == 0
}

func computeMetricStatsInPlace(vals []float64, mean, m2 float64) MetricStats {
	m := len(vals)
	if m == 0 {
		return MetricStats{}
	}
	variance := 0.0
	if m > 1 {
		variance = m2 / float64(m-1)
	}
	sd := math.Sqrt(math.Max(0, variance))
	sort.Float64s(vals)

	return MetricStats{
		Mean:     mean,
		Variance: variance,
		StdDev:   sd,
		Min:      vals[0],
		P5:       quantileSorted(vals, 0.05),
		P50:      quantileSorted(vals, 0.50),
		P95:      quantileSorted(vals, 0.95),
		P99:      quantileSorted(vals, 0.99),
		Max:      vals[m-1],
	}
}

func quantileSorted(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 || q <= 0 {
		return sorted[0]
	}
	if q >= 1 {
		return sorted[n-1]
	}
	pos := q * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1.0-frac) + sorted[hi]*frac
}

func computeDispersionEllipse2D(samples []SampleRecord, axisX, axisY string) DispersionEllipse2D {
	n := len(samples)
	out := DispersionEllipse2D{
		AxisXName: axisX,
		AxisYName: axisY,
	}
	if n == 0 {
		return out
	}

	var cx, cy float64
	for _, s := range samples {
		cx += s.Point2D[0]
		cy += s.Point2D[1]
	}
	cx /= float64(n)
	cy /= float64(n)
	out.CenterX = cx
	out.CenterY = cy

	radii := make([]float64, n)
	var sxx, sxy, syy float64
	for i, s := range samples {
		dx := s.Point2D[0] - cx
		dy := s.Point2D[1] - cy
		sxx += dx * dx
		sxy += dx * dy
		syy += dy * dy
		radii[i] = math.Hypot(dx, dy)
	}

	denom := float64(n - 1)
	if n <= 1 {
		denom = 1.0
	}
	cxx := sxx / denom
	cxy := sxy / denom
	cyy := syy / denom
	out.CovXX = cxx
	out.CovXY = cxy
	out.CovYY = cyy

	trace := cxx + cyy
	disc := math.Hypot(cxx-cyy, 2.0*cxy)
	lam1 := math.Max(0, 0.5*(trace+disc))
	lam2 := math.Max(0, 0.5*(trace-disc))
	out.EigenvalueMax = lam1
	out.EigenvalueMin = lam2
	out.SemiMajor1Sigma = math.Sqrt(lam1)
	out.SemiMinor1Sigma = math.Sqrt(lam2)

	scale95 := math.Sqrt(chi22DF95)
	out.SemiMajor95 = scale95 * out.SemiMajor1Sigma
	out.SemiMinor95 = scale95 * out.SemiMinor1Sigma

	if math.Abs(cxy) > 1e-15 {
		out.AzimuthDeg = math.Atan2(lam1-cxx, cxy) * 180.0 / math.Pi
	} else if cyy > cxx {
		out.AzimuthDeg = 90.0
	} else {
		out.AzimuthDeg = 0.0
	}

	sort.Float64s(radii)
	out.CEP50Radius = quantileSorted(radii, 0.50)
	out.CEP95Radius = quantileSorted(radii, 0.95)
	return out
}

func wilsonInterval95(k, n int) (lo, hi float64) {
	if n <= 0 {
		return 0, 0
	}
	const z = 1.959963984540054
	z2 := z * z
	nf := float64(n)
	p := float64(k) / nf
	denom := 1.0 + z2/nf
	center := (p + z2/(2.0*nf)) / denom
	half := (z / denom) * math.Sqrt((p*(1.0-p)/nf)+(z2/(4.0*nf*nf)))
	return math.Max(0, center-half), math.Min(1, center+half)
}
