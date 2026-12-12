package atmo

import "math"

// WindSample is returned by wind/turbulence models on the 6-DOF hot path.
type WindSample struct {
	WindNED       [3]float64 // Total wind + gust velocity in NED [m/s]
	GustRatesBody [3]float64 // Rotational gust rates (p_g, q_g, r_g) in Body FRD [rad/s]
}

// SteadyWindShear models a planetary boundary layer (PBL) logarithmic wind profile.
type SteadyWindShear struct {
	W20        float64 // Wind speed at 20 ft (6.096 m) AGL [m/s]
	DirFromRad float64 // Wind direction FROM (0 = North, pi/2 = East) [rad]
	Z0         float64 // Surface roughness length [m] (default 0.05)
}

// Sample returns the steady wind vector in NED [m/s] at height altAGL [m].
func (w SteadyWindShear) Sample(altAGL float64) [3]float64 {
	if w.W20 == 0 {
		return [3]float64{}
	}
	z0 := w.Z0
	if z0 <= 0 {
		z0 = 0.05
	}
	const h20 = 6.096
	h := altAGL
	if h < z0*1.1 {
		h = z0 * 1.1
	}
	if h > 304.8 {
		h = 304.8
	}
	speed := w.W20 * math.Log(h/z0) / math.Log(h20/z0)
	wN := -speed * math.Cos(w.DirFromRad)
	wE := -speed * math.Sin(w.DirFromRad)
	return [3]float64{wN, wE, 0}
}

// Microburst implements the Oseguera-Bowles / NASA Langley analytical ring-vortex
// downburst model satisfying exact incompressible continuity div(V) = 0.
type Microburst struct {
	CenterN float64
	CenterE float64
	RadiusM float64
	ZStar   float64
	Epsilon float64
	Lambda  float64
}

// Sample returns the microburst wind velocity in NED [m/s] at position (n, e, altAGL).
func (m Microburst) Sample(n, e, altAGL float64) [3]float64 {
	if m.Lambda == 0 || m.RadiusM <= 0 || altAGL < 0 {
		return [3]float64{}
	}
	dn := n - m.CenterN
	de := e - m.CenterE
	r := math.Hypot(dn, de)
	zStar := m.ZStar
	if zStar <= 0 {
		zStar = 200.0
	}
	eps := m.Epsilon
	if eps <= 0 {
		eps = 30.0
	}
	rNorm2 := (r / m.RadiusM) * (r / m.RadiusM)
	expR := math.Exp(-rNorm2)
	expZ := math.Exp(-altAGL / zStar)
	expE := math.Exp(-altAGL / eps)

	var uN, uE float64
	if r > 1e-6 {
		ur := 0.5 * m.Lambda * m.RadiusM * (1.0 - expR) * (expZ - expE) / (r / m.RadiusM)
		uN = ur * (dn / r)
		uE = ur * (de / r)
	}
	wzUp := m.Lambda * expR * (zStar*(expZ-1.0) - eps*(expE-1.0))
	return [3]float64{uN, uE, -wzUp}
}

// TurbulenceModel selects the MIL-F-8785C / MIL-HDBK-1797 turbulence spectrum.
type TurbulenceModel uint8

const (
	TurbNone TurbulenceModel = iota
	TurbDryden
	TurbVonKarman
)

// TurbulenceConfig configures deterministic continuous stochastic turbulence.
type TurbulenceConfig struct {
	Model    TurbulenceModel
	Severity uint8 // 0=Light, 1=Moderate, 2=Severe, 3=Custom
	W20      float64
	Seed     uint64
}

type pcg64State struct {
	state uint64
	inc   uint64
}

func newPCG64(seed uint64) pcg64State {
	p := pcg64State{state: 0, inc: (seed << 1) | 1}
	p.nextU32()
	p.state += seed + 0x9e3779b97f4a7c15
	p.nextU32()
	return p
}

func (p *pcg64State) nextU32() uint32 {
	old := p.state
	p.state = old*6364136223846793005 + p.inc
	xorshifted := uint32(((old >> 18) ^ old) >> 27)
	rot := uint32(old >> 59)
	return (xorshifted >> rot) | (xorshifted << ((-rot) & 31))
}

func (p *pcg64State) nextFloat64() float64 {
	hi := uint64(p.nextU32() >> 5)
	lo := uint64(p.nextU32() >> 6)
	return (float64((hi<<26)|lo) + 0.5) * (1.0 / 9007199254740992.0)
}

func (p *pcg64State) nextNorm() float64 {
	u1 := p.nextFloat64()
	u2 := p.nextFloat64()
	return math.Sqrt(-2.0*math.Log(u1)) * math.Cos(2.0*math.Pi*u2)
}

// Turbulence implements zero-allocation discrete-time MIL-F-8785C Dryden and
// von Karman continuous stochastic turbulence filters.
type Turbulence struct {
	cfg   TurbulenceConfig
	rng   pcg64State
	su    [2]float64
	sv    [3]float64
	sw    [3]float64
	sp    float64
	sq    float64
	sr    float64
	prevV float64
	prevW float64
}

// NewTurbulence creates a seeded deterministic turbulence generator.
func NewTurbulence(cfg TurbulenceConfig) *Turbulence {
	t := &Turbulence{cfg: cfg}
	t.Reset(cfg.Seed)
	return t
}

// Reset restores the deterministic RNG and zeroes all filter states.
func (t *Turbulence) Reset(seed uint64) {
	t.cfg.Seed = seed
	t.rng = newPCG64(seed)
	t.su = [2]float64{}
	t.sv = [3]float64{}
	t.sw = [3]float64{}
	t.sp, t.sq, t.sr = 0, 0, 0
	t.prevV, t.prevW = 0, 0
}

// ScaleParams returns MIL-F-8785C (Lu, Lv, Lw, sigmaU, sigmaV, sigmaW) at altAGL [m].
func (t *Turbulence) ScaleParams(altAGL float64) (lu, lv, lw, sigU, sigV, sigW float64) {
	w20 := t.cfg.W20
	if w20 <= 0 {
		switch t.cfg.Severity {
		case 0:
			w20 = 7.72
		case 1:
			w20 = 15.43
		default:
			w20 = 23.15
		}
	}
	h := altAGL
	if h < 3.0 {
		h = 3.0
	}
	lowParams := func(hm float64) (float64, float64, float64, float64, float64, float64) {
		denom := 0.177 + 0.0027001*hm
		lHoriz := hm / math.Pow(denom, 1.2)
		sW := 0.1 * w20
		sHoriz := sW / math.Pow(denom, 0.4)
		return lHoriz, lHoriz, hm, sHoriz, sHoriz, sW
	}
	highParams := func() (float64, float64, float64, float64, float64, float64) {
		l := 533.4
		if t.cfg.Model == TurbVonKarman {
			l = 762.0
		}
		sig := 1.5
		switch t.cfg.Severity {
		case 0:
			sig = 1.5
		case 1:
			sig = 3.0
		default:
			sig = 6.0
		}
		if t.cfg.Severity == 3 && t.cfg.W20 > 0 {
			sig = 0.15 * t.cfg.W20
		}
		return l, l, l, sig, sig, sig
	}

	if h <= 304.8 {
		return lowParams(h)
	}
	if h >= 609.6 {
		return highParams()
	}
	f := (h - 304.8) / (609.6 - 304.8)
	lu1, lv1, lw1, su1, sv1, sw1 := lowParams(304.8)
	lu2, lv2, lw2, su2, sv2, sw2 := highParams()
	lerp := func(a, b float64) float64 { return a + f*(b-a) }
	return lerp(lu1, lu2), lerp(lv1, lv2), lerp(lw1, lw2), lerp(su1, su2), lerp(sv1, sv2), lerp(sw1, sw2)
}

// Step advances the stochastic turbulence forming filters by dt [s] at true airspeed
// tas [m/s], height altAGL [m], and wingspan [m]. Zero heap allocations.
func (t *Turbulence) Step(dt, tas, altAGL, span float64) WindSample {
	if t.cfg.Model == TurbNone || dt <= 0 || tas <= 0.1 {
		return WindSample{}
	}
	if span <= 0.5 {
		span = 10.0
	}
	lu, lv, lw, sigU, sigV, sigW := t.ScaleParams(altAGL)
	invSqrtDt := 1.0 / math.Sqrt(dt)
	nu := t.rng.nextNorm() * invSqrtDt
	nv := t.rng.nextNorm() * invSqrtDt
	nw := t.rng.nextNorm() * invSqrtDt
	np := t.rng.nextNorm() * invSqrtDt

	var ug, vg, wg float64

	if t.cfg.Model == TurbDryden {
		tauU := lu / tas
		kU := sigU * math.Sqrt(2.0*lu/tas)
		aU := (2.0*tauU - dt) / (2.0*tauU + dt)
		bU := dt / (2.0*tauU + dt)
		uNew := aU*t.su[0] + bU*kU*(nu+t.su[1])
		t.su[0] = uNew
		t.su[1] = nu
		ug = uNew

		vg = stepDryden2nd(&t.sv, dt, lv/tas, sigV*math.Sqrt(lv/tas), nv)
		wg = stepDryden2nd(&t.sw, dt, lw/tas, sigW*math.Sqrt(lw/tas), nw)
	} else {
		ug = stepVonKarmanU(&t.su, dt, lu/tas, sigU*math.Sqrt(2.0*lu/tas), nu)
		vg = stepVonKarmanVW(&t.sv, dt, lv/tas, sigV*math.Sqrt(lv/tas), nv)
		wg = stepVonKarmanVW(&t.sw, dt, lw/tas, sigW*math.Sqrt(lw/tas), nw)
	}

	tauP := (4.0 * span) / (math.Pi * tas)
	kP := sigW * math.Sqrt(0.8/tas) * math.Pow(math.Pi/(4.0*span), 1.0/6.0) / math.Pow(lw, 1.0/3.0)
	t.sp += (dt / tauP) * (kP*np - t.sp)

	dwdt := (wg - t.prevW) / dt
	dvdt := (vg - t.prevV) / dt
	t.prevW = wg
	t.prevV = vg

	tauQ := (4.0 * span) / (math.Pi * tas)
	tauR := (3.0 * span) / (math.Pi * tas)
	t.sq += (dt / tauQ) * (dwdt/tas - t.sq)
	t.sr += (dt / tauR) * (-dvdt/tas - t.sr)

	return WindSample{
		WindNED:       [3]float64{ug, vg, wg},
		GustRatesBody: [3]float64{t.sp, t.sq, t.sr},
	}
}

func stepDryden2nd(st *[3]float64, dt, tau, gain, input float64) float64 {
	if tau <= 1e-6 {
		return 0
	}
	const sub = 4
	h := dt / sub
	invT := 1.0 / tau
	invT2 := invT * invT
	x1, x2 := st[0], st[1]
	for i := 0; i < sub; i++ {
		dx1a := x2
		dx2a := -invT2*x1 - 2.0*invT*x2 + invT2*input
		xm1 := x1 + 0.5*h*dx1a
		xm2 := x2 + 0.5*h*dx2a
		x1 += h * xm2
		x2 += h * (-invT2*xm1 - 2.0*invT*xm2 + invT2*input)
	}
	st[0], st[1] = x1, x2
	return gain * (x1 + math.Sqrt(3.0)*tau*x2)
}

func stepVonKarmanU(st *[2]float64, dt, tau, gain, input float64) float64 {
	if tau <= 1e-6 {
		return 0
	}
	const a2 = 0.1987
	const a1 = 1.357
	const b1 = 0.25
	const sub = 4
	h := dt / sub
	c0 := 1.0 / (a2 * tau * tau)
	c1 := a1 / (a2 * tau)
	x1, x2 := st[0], st[1]
	for i := 0; i < sub; i++ {
		dx1a := x2
		dx2a := -c0*x1 - c1*x2 + c0*input
		xm1 := x1 + 0.5*h*dx1a
		xm2 := x2 + 0.5*h*dx2a
		x1 += h * xm2
		x2 += h * (-c0*xm1 - c1*xm2 + c0*input)
	}
	st[0], st[1] = x1, x2
	return gain * (x1 + b1*tau*x2)
}

func stepVonKarmanVW(st *[3]float64, dt, tau, gain, input float64) float64 {
	if tau <= 1e-6 {
		return 0
	}
	const a3 = 0.1539
	const a2 = 1.9754
	const a1 = 2.9958
	const b2 = 0.3398
	const b1 = 2.7478
	const sub = 4
	h := dt / sub
	t2 := tau * tau
	t3 := t2 * tau
	c0 := 1.0 / (a3 * t3)
	c1 := a1 / (a3 * t2)
	c2 := a2 / (a3 * tau)
	x1, x2, x3 := st[0], st[1], st[2]
	for i := 0; i < sub; i++ {
		dx1a := x2
		dx2a := x3
		dx3a := -c0*x1 - c1*x2 - c2*x3 + c0*input
		xm1 := x1 + 0.5*h*dx1a
		xm2 := x2 + 0.5*h*dx2a
		xm3 := x3 + 0.5*h*dx3a
		x1 += h * xm2
		x2 += h * xm3
		x3 += h * (-c0*xm1 - c1*xm2 - c2*xm3 + c0*input)
	}
	st[0], st[1], st[2] = x1, x2, x3
	return gain * (x1 + b1*tau*x2 + b2*t2*x3)
}
