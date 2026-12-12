package controls

import "math"

// PIDController is a zero-allocation, NaN-safe, deterministic discrete PID
// controller with conditional-integration anti-windup clamping and a first-order
// low-pass filtered derivative-on-measurement term.
type PIDController struct {
	Kp            float64 // Proportional gain.
	Ki            float64 // Integral gain.
	Kd            float64 // Derivative gain applied to -d(measured)/dt.
	OutMin        float64 // Lower output saturation bound (inactive when OutMin == 0 && OutMax == 0).
	OutMax        float64 // Upper output saturation bound.
	DerivAlpha    float64 // Low-pass smoothing factor in (0, 1]; <=0 or >1 defaults to 1 (unfiltered).
	IntegratorMin float64 // Optional explicit lower clamp on integrator state.
	IntegratorMax float64 // Optional explicit upper clamp on integrator state.

	integral     float64
	prevMeasured float64
	derivState   float64
	lastOut      float64
	initialized  bool
}

// Step advances the controller by dt seconds and returns the finite control output.
// Non-finite inputs or non-positive dt leave internal state unchanged and return
// the previous safe output.
func (p *PIDController) Step(setpoint, measured, dt float64) float64 {
	if !isFinite(setpoint) || !isFinite(measured) || !isFinite(dt) || dt <= 0 {
		return sanitizeFinite(p.lastOut, 0)
	}

	kp := sanitizeFinite(p.Kp, 0)
	ki := sanitizeFinite(p.Ki, 0)
	kd := sanitizeFinite(p.Kd, 0)

	errVal := setpoint - measured
	pTerm := kp * errVal

	if !p.initialized {
		p.prevMeasured = measured
		p.derivState = 0
		p.initialized = true
	} else {
		rawDeriv := -(measured - p.prevMeasured) / dt
		p.prevMeasured = measured
		alpha := p.DerivAlpha
		if !isFinite(alpha) || alpha <= 0 || alpha > 1 {
			alpha = 1
		}
		p.derivState = sanitizeFinite(alpha*rawDeriv+(1-alpha)*p.derivState, 0)
	}
	dTerm := kd * p.derivState

	hasOutLimits := isFinite(p.OutMin) && isFinite(p.OutMax) && (p.OutMin != 0 || p.OutMax != 0)
	outLo, outHi := p.OutMin, p.OutMax
	if hasOutLimits && outLo > outHi {
		outLo, outHi = outHi, outLo
	}

	candIntegral := sanitizeFinite(p.integral+errVal*dt, p.integral)
	hasIntLimits := isFinite(p.IntegratorMin) && isFinite(p.IntegratorMax) && (p.IntegratorMin != 0 || p.IntegratorMax != 0)
	if hasIntLimits {
		candIntegral = clamp(candIntegral, p.IntegratorMin, p.IntegratorMax)
	}

	unsat := pTerm + ki*candIntegral + dTerm
	var out float64
	if hasOutLimits {
		if (unsat > outHi && errVal > 0) || (unsat < outLo && errVal < 0) {
			// Freeze integrator while saturated in the same direction as the error.
			out = clamp(pTerm+ki*p.integral+dTerm, outLo, outHi)
		} else {
			p.integral = candIntegral
			out = clamp(unsat, outLo, outHi)
		}
	} else {
		p.integral = candIntegral
		out = unsat
	}

	out = sanitizeFinite(out, 0)
	p.lastOut = out
	return out
}

// Reset clears integrator, derivative filter, and previous output state.
func (p *PIDController) Reset() {
	p.integral = 0
	p.prevMeasured = 0
	p.derivState = 0
	p.lastOut = 0
	p.initialized = false
}

// RateLimiter enforces symmetric or asymmetric slew-rate limits and optional
// position limits on a scalar command signal.
type RateLimiter struct {
	MaxRiseRate float64 // Maximum upward rate (units/s). If one rate is 0 and the other > 0, limits are symmetric.
	MaxFallRate float64 // Maximum downward rate magnitude (units/s).
	Min         float64 // Lower position limit (active when Min != 0 || Max != 0).
	Max         float64 // Upper position limit.

	value float64
}

// Step slews the current state toward target over dt seconds. Non-finite inputs
// or non-positive dt leave the state unchanged and return the current finite value.
func (r *RateLimiter) Step(target, dt float64) float64 {
	if !isFinite(target) || !isFinite(dt) || dt <= 0 {
		return sanitizeFinite(r.value, 0)
	}

	riseRate := r.MaxRiseRate
	if !isFinite(riseRate) || riseRate < 0 {
		riseRate = 0
	}
	fallRate := r.MaxFallRate
	if !isFinite(fallRate) || fallRate < 0 {
		fallRate = 0
	}
	if riseRate > 0 && fallRate == 0 {
		fallRate = riseRate
	} else if fallRate > 0 && riseRate == 0 {
		riseRate = fallRate
	}

	hasPosLimits := isFinite(r.Min) && isFinite(r.Max) && (r.Min != 0 || r.Max != 0)
	posLo, posHi := r.Min, r.Max
	if hasPosLimits && posLo > posHi {
		posLo, posHi = posHi, posLo
	}

	cur := sanitizeFinite(r.value, 0)
	if hasPosLimits {
		cur = clamp(cur, posLo, posHi)
		target = clamp(target, posLo, posHi)
	}

	delta := target - cur
	if riseRate > 0 && delta > riseRate*dt {
		delta = riseRate * dt
	}
	if fallRate > 0 && delta < -fallRate*dt {
		delta = -fallRate * dt
	}

	next := sanitizeFinite(cur+delta, cur)
	if hasPosLimits {
		next = clamp(next, posLo, posHi)
	}
	r.value = next
	return next
}

// Reset sets the limiter's current output value, clamped to position limits if active.
func (r *RateLimiter) Reset(initial float64) {
	v := sanitizeFinite(initial, 0)
	if isFinite(r.Min) && isFinite(r.Max) && (r.Min != 0 || r.Max != 0) {
		v = clamp(v, r.Min, r.Max)
	}
	r.value = v
}

// Value returns the limiter's current finite output value.
func (r *RateLimiter) Value() float64 {
	return sanitizeFinite(r.value, 0)
}

// BiquadNotch is a zero-allocation, Direct Form II Transposed 2nd-order notch
// filter for suppressing structural resonance or switching-frequency ripple.
type BiquadNotch struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

// NewBiquadNotch constructs a notch filter centered at centerHz with quality
// factor q at sampleHz. Invalid parameters return a unity passthrough filter.
func NewBiquadNotch(centerHz, q, sampleHz float64) BiquadNotch {
	if !isFinite(centerHz) || !isFinite(q) || !isFinite(sampleHz) ||
		centerHz <= 0 || q <= 0 || sampleHz <= 0 || centerHz >= sampleHz*0.5 {
		return BiquadNotch{b0: 1}
	}

	w0 := 2.0 * math.Pi * centerHz / sampleHz
	cosW0 := math.Cos(w0)
	alpha := math.Sin(w0) / (2.0 * q)
	invA0 := 1.0 / (1.0 + alpha)

	return BiquadNotch{
		b0: invA0,
		b1: (-2.0 * cosW0) * invA0,
		b2: invA0,
		a1: (-2.0 * cosW0) * invA0,
		a2: (1.0 - alpha) * invA0,
	}
}

// Step filters a single sample x. Non-finite inputs return 0 without corrupting
// internal delay state.
func (f *BiquadNotch) Step(x float64) float64 {
	if !isFinite(x) {
		return 0
	}

	y := f.b0*x + f.z1
	z1 := f.b1*x - f.a1*y + f.z2
	z2 := f.b2*x - f.a2*y
	if !isFinite(y) || !isFinite(z1) || !isFinite(z2) {
		f.z1 = 0
		f.z2 = 0
		return 0
	}
	f.z1 = z1
	f.z2 = z2
	return y
}

// Reset clears the filter's internal delay state.
func (f *BiquadNotch) Reset() {
	f.z1 = 0
	f.z2 = 0
}

// StepMetrics summarizes classical time-domain step-response characteristics.
type StepMetrics struct {
	RiseTime         float64 // Elapsed time from 10% to 90% of step magnitude.
	OvershootPct     float64 // Peak percentage overshoot past target relative to step magnitude.
	SettlingTime2Pct float64 // Time after which response remains within +/-2% of step magnitude around target.
	SteadyStateErr   float64 // Final error (target - y[last]).
}

// StepResponseMetrics computes rise time, percent overshoot, 2% settling time,
// and steady-state error from time-value samples (t, y) for the given target.
// Non-finite samples are skipped. Returns zero metrics for empty, mismatched,
// or non-finite inputs.
func StepResponseMetrics(t, y []float64, target float64) StepMetrics {
	if len(t) == 0 || len(t) != len(y) || !isFinite(target) {
		return StepMetrics{}
	}

	firstIdx := -1
	lastIdx := -1
	for i := 0; i < len(t); i++ {
		if isFinite(t[i]) && isFinite(y[i]) {
			if firstIdx < 0 {
				firstIdx = i
			}
			lastIdx = i
		}
	}
	if firstIdx < 0 {
		return StepMetrics{}
	}

	y0 := y[firstIdx]
	delta := target - y0
	absDelta := math.Abs(delta)
	dir := 1.0
	if delta < 0 {
		dir = -1.0
	}

	metrics := StepMetrics{
		SteadyStateErr: target - y[lastIdx],
	}

	if absDelta > 0 {
		lvl10 := 0.1 * absDelta
		lvl90 := 0.9 * absDelta
		t10 := math.NaN()
		t90 := math.NaN()
		peakProg := math.Inf(-1)

		prevIdx := firstIdx
		prevProg := (y[firstIdx] - y0) * dir
		if prevProg > peakProg {
			peakProg = prevProg
		}
		if prevProg >= lvl10 {
			t10 = t[firstIdx]
		}
		if prevProg >= lvl90 {
			t90 = t[firstIdx]
		}

		for i := firstIdx + 1; i <= lastIdx; i++ {
			if !isFinite(t[i]) || !isFinite(y[i]) {
				continue
			}
			prog := (y[i] - y0) * dir
			if prog > peakProg {
				peakProg = prog
			}
			if math.IsNaN(t10) && prog >= lvl10 {
				t10 = interpTime(t[prevIdx], prevProg, t[i], prog, lvl10)
			}
			if math.IsNaN(t90) && prog >= lvl90 {
				t90 = interpTime(t[prevIdx], prevProg, t[i], prog, lvl90)
			}
			prevIdx = i
			prevProg = prog
		}

		if !math.IsNaN(t10) && !math.IsNaN(t90) && t90 >= t10 {
			metrics.RiseTime = t90 - t10
		}
		if peakProg > absDelta {
			metrics.OvershootPct = ((peakProg - absDelta) / absDelta) * 100.0
		}
	}

	band := 0.02 * absDelta
	if band == 0 {
		band = 0.02
	}

	lastOutIdx := -1
	nextInIdx := -1
	for i := lastIdx; i >= firstIdx; i-- {
		if !isFinite(t[i]) || !isFinite(y[i]) {
			continue
		}
		if math.Abs(y[i]-target) > band {
			lastOutIdx = i
			break
		}
		nextInIdx = i
	}
	switch {
	case lastOutIdx < 0:
		metrics.SettlingTime2Pct = t[firstIdx]
	case nextInIdx >= 0:
		metrics.SettlingTime2Pct = t[nextInIdx]
	default:
		metrics.SettlingTime2Pct = t[lastIdx]
	}

	return metrics
}

func interpTime(t0, v0, t1, v1, level float64) float64 {
	dv := v1 - v0
	if dv == 0 {
		return t1
	}
	frac := clamp((level-v0)/dv, 0, 1)
	return t0 + frac*(t1-t0)
}
