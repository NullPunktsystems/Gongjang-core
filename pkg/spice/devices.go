// Package spice provides a pure-Go Modified Nodal Analysis (MNA) circuit
// simulator supporting DC operating point, AC small-signal Bode sweeps,
// adaptive-step transient analysis, thermal/shot noise, sensitivity,
// Monte Carlo tolerance analysis, and an optional ngspice bridge.
package spice

import (
	"math"
	"strings"
)

const (
	// BoltzmannK is Boltzmann's constant in J/K.
	BoltzmannK = 1.380649e-23
	// ElectronQ is the elementary charge in Coulombs.
	ElectronQ = 1.602176634e-19
	// DefaultTempK is 27 C (300.15 K), standard SPICE nominal temperature.
	DefaultTempK = 300.15
	// ThermalVoltageV is kT/q at 300.15 K (~25.865 mV).
	ThermalVoltageV = BoltzmannK * DefaultTempK / ElectronQ
)

// ElementKind identifies the circuit element type.
type ElementKind uint8

const (
	ElemResistor ElementKind = iota
	ElemCapacitor
	ElemInductor
	ElemVSource
	ElemISource
	ElemDiode
	ElemBJT
	ElemMOSFET
	ElemVCVS
	ElemVCCS
)

// WaveKind identifies the time-domain waveform of an independent source.
type WaveKind uint8

const (
	WaveDC WaveKind = iota
	WaveSin
	WavePulse
	WavePWL
)

// PWLPoint is a single (time, value) pair for a piecewise-linear waveform.
type PWLPoint struct {
	TimeS float64
	Value float64
}

// Waveform parameterizes a time-varying independent voltage or current source.
type Waveform struct {
	Kind     WaveKind
	DC       float64
	Amp      float64
	FreqHz   float64
	PhaseDeg float64
	V1       float64
	V2       float64
	DelayS   float64
	RiseS    float64
	FallS    float64
	WidthS   float64
	PeriodS  float64
	Points   []PWLPoint
}

// Eval evaluates the waveform value at time t (seconds).
func (w Waveform) Eval(t float64) float64 {
	switch w.Kind {
	case WaveDC:
		return w.DC
	case WaveSin:
		phaseRad := w.PhaseDeg * math.Pi / 180.0
		return w.DC + w.Amp*math.Sin(2*math.Pi*w.FreqHz*t+phaseRad)
	case WavePulse:
		if t < w.DelayS {
			return w.V1
		}
		tp := t - w.DelayS
		if w.PeriodS > 0 {
			tp = math.Mod(tp, w.PeriodS)
		}
		tr := w.RiseS
		if tr <= 0 {
			tr = 1e-12
		}
		tf := w.FallS
		if tf <= 0 {
			tf = 1e-12
		}
		if tp < tr {
			return w.V1 + (w.V2-w.V1)*(tp/tr)
		}
		if tp < tr+w.WidthS {
			return w.V2
		}
		if tp < tr+w.WidthS+tf {
			return w.V2 + (w.V1-w.V2)*((tp-tr-w.WidthS)/tf)
		}
		return w.V1
	case WavePWL:
		if len(w.Points) == 0 {
			return w.DC
		}
		if t <= w.Points[0].TimeS {
			return w.Points[0].Value
		}
		for i := 1; i < len(w.Points); i++ {
			p0, p1 := w.Points[i-1], w.Points[i]
			if t <= p1.TimeS {
				dt := p1.TimeS - p0.TimeS
				if dt <= 0 {
					return p1.Value
				}
				return p0.Value + (p1.Value-p0.Value)*((t-p0.TimeS)/dt)
			}
		}
		return w.Points[len(w.Points)-1].Value
	default:
		return w.DC
	}
}

// Breakpoints returns transition times within [0, tStop] for accurate transient stepping.
func (w Waveform) Breakpoints(tStop float64) []float64 {
	if w.Kind == WavePWL {
		out := make([]float64, 0, len(w.Points))
		for _, pt := range w.Points {
			if pt.TimeS > 0 && pt.TimeS <= tStop {
				out = append(out, pt.TimeS)
			}
		}
		return out
	}
	if w.Kind != WavePulse || tStop <= 0 {
		return nil
	}
	out := []float64{}
	period := w.PeriodS
	if period <= 0 {
		period = tStop + 1
	}
	for k := 0; k < 10000; k++ {
		base := w.DelayS + float64(k)*period
		if base > tStop {
			break
		}
		pts := []float64{base, base + w.RiseS, base + w.RiseS + w.WidthS, base + w.RiseS + w.WidthS + w.FallS}
		for _, p := range pts {
			if p > 0 && p <= tStop {
				out = append(out, p)
			}
		}
		if w.PeriodS <= 0 {
			break
		}
	}
	return out
}

// DeviceModel stores compact semiconductor model parameters for diodes, BJTs, and MOSFETs.
type DeviceModel struct {
	Name   string
	Type   string // "D", "NPN", "PNP", "NMOS", "PMOS"
	Is     float64
	N      float64
	Rs     float64
	BV     float64
	Cjo    float64
	BF     float64
	BR     float64
	NF     float64
	NR     float64
	VAF    float64
	Vto    float64
	Kp     float64
	Lambda float64
	W      float64
	L      float64
}

// DefaultDiodeModel returns standard silicon Shockley diode parameters (~0.7 V drop).
func DefaultDiodeModel(name string) DeviceModel {
	return DeviceModel{
		Name: name,
		Type: "D",
		Is:   1e-14,
		N:    1.0,
		Rs:   0.0,
		BV:   100.0,
	}
}

// DefaultBJTModel returns a general-purpose NPN or PNP Ebers-Moll BJT model.
func DefaultBJTModel(name string, pnp bool) DeviceModel {
	typ := "NPN"
	if pnp {
		typ = "PNP"
	}
	return DeviceModel{
		Name: name,
		Type: typ,
		Is:   1e-14,
		BF:   100.0,
		BR:   1.0,
		NF:   1.0,
		NR:   1.0,
		VAF:  100.0,
	}
}

// DefaultMOSFETModel returns a Level-1 Shichman-Hodges NMOS or PMOS model.
func DefaultMOSFETModel(name string, pmos bool) DeviceModel {
	typ := "NMOS"
	vto := 1.5
	if pmos {
		typ = "PMOS"
		vto = -1.5
	}
	return DeviceModel{
		Name:   name,
		Type:   typ,
		Vto:    vto,
		Kp:     2e-2,
		Lambda: 0.01,
		W:      1.0,
		L:      1.0,
	}
}

// Element represents a single component in a SPICE Circuit.
type Element struct {
	Name       string
	Kind       ElementKind
	Nodes      []string
	Value      float64
	ACMag      float64
	ACPhaseDeg float64
	Wave       Waveform
	ModelName  string
	Tolerance  float64
}

// Circuit holds a complete electrical circuit ready for MNA simulation.
type Circuit struct {
	Title    string
	Elements []Element
	Models   map[string]DeviceModel
}

// NewCircuit creates an empty Circuit with an initialized model map.
func NewCircuit(title string) *Circuit {
	return &Circuit{
		Title:    title,
		Elements: []Element{},
		Models:   map[string]DeviceModel{},
	}
}

// Clone returns a deep copy of c for thread-safe Monte Carlo or sensitivity sweeps.
func (c *Circuit) Clone() *Circuit {
	cp := &Circuit{
		Title:    c.Title,
		Elements: make([]Element, len(c.Elements)),
		Models:   make(map[string]DeviceModel, len(c.Models)),
	}
	for i, e := range c.Elements {
		e.Nodes = append([]string(nil), e.Nodes...)
		e.Wave.Points = append([]PWLPoint(nil), e.Wave.Points...)
		cp.Elements[i] = e
	}
	for k, v := range c.Models {
		cp.Models[k] = v
	}
	return cp
}

// AddModel registers a DeviceModel by uppercase name.
func (c *Circuit) AddModel(m DeviceModel) {
	if c.Models == nil {
		c.Models = map[string]DeviceModel{}
	}
	c.Models[strings.ToUpper(strings.TrimSpace(m.Name))] = m
}

func (c *Circuit) lookupModel(name string, fallback DeviceModel) DeviceModel {
	if m, ok := c.Models[strings.ToUpper(strings.TrimSpace(name))]; ok {
		return m
	}
	return fallback
}

// AddResistor adds a 2-terminal resistor between n1 and n2.
func (c *Circuit) AddResistor(name, n1, n2 string, ohms float64) {
	c.Elements = append(c.Elements, Element{Name: name, Kind: ElemResistor, Nodes: []string{n1, n2}, Value: ohms})
}

// AddCapacitor adds a 2-terminal capacitor between n1 and n2.
func (c *Circuit) AddCapacitor(name, n1, n2 string, farads float64) {
	c.Elements = append(c.Elements, Element{Name: name, Kind: ElemCapacitor, Nodes: []string{n1, n2}, Value: farads})
}

// AddInductor adds a 2-terminal inductor between n1 and n2.
func (c *Circuit) AddInductor(name, n1, n2 string, henries float64) {
	c.Elements = append(c.Elements, Element{Name: name, Kind: ElemInductor, Nodes: []string{n1, n2}, Value: henries})
}

// AddVSource adds an independent voltage source between nPos and nNeg.
func (c *Circuit) AddVSource(name, nPos, nNeg string, dc, acMag float64) {
	c.Elements = append(c.Elements, Element{
		Name: name, Kind: ElemVSource, Nodes: []string{nPos, nNeg},
		Value: dc, ACMag: acMag, Wave: Waveform{Kind: WaveDC, DC: dc},
	})
}

// AddISource adds an independent current source flowing from nPos to nNeg.
func (c *Circuit) AddISource(name, nPos, nNeg string, dc, acMag float64) {
	c.Elements = append(c.Elements, Element{
		Name: name, Kind: ElemISource, Nodes: []string{nPos, nNeg},
		Value: dc, ACMag: acMag, Wave: Waveform{Kind: WaveDC, DC: dc},
	})
}

// AddDiode adds a Shockley diode from anode to cathode.
func (c *Circuit) AddDiode(name, anode, cathode, modelName string) {
	c.Elements = append(c.Elements, Element{
		Name: name, Kind: ElemDiode, Nodes: []string{anode, cathode}, ModelName: modelName,
	})
}

// AddBJT adds an Ebers-Moll BJT (collector, base, emitter).
func (c *Circuit) AddBJT(name, collector, base, emitter, modelName string) {
	c.Elements = append(c.Elements, Element{
		Name: name, Kind: ElemBJT, Nodes: []string{collector, base, emitter}, ModelName: modelName,
	})
}

// AddMOSFET adds a Level-1 MOSFET (drain, gate, source).
func (c *Circuit) AddMOSFET(name, drain, gate, source, modelName string) {
	c.Elements = append(c.Elements, Element{
		Name: name, Kind: ElemMOSFET, Nodes: []string{drain, gate, source}, ModelName: modelName,
	})
}

func diodeEval(vd float64, m DeviceModel) (id, gd float64) {
	is := m.Is
	if is <= 0 {
		is = 1e-14
	}
	n := m.N
	if n <= 0 {
		n = 1.0
	}
	nvt := n * ThermalVoltageV
	const maxExpArg = 40.0
	arg := vd / nvt
	if arg > maxExpArg {
		expMax := math.Exp(maxExpArg)
		gd = (is / nvt) * expMax
		id = is*(expMax-1.0) + gd*(vd-maxExpArg*nvt)
		return id, gd + 1e-12
	}
	if arg < -40.0 {
		return -is + 1e-12*vd, 1e-12
	}
	e := math.Exp(arg)
	id = is*(e-1.0) + 1e-12*vd
	gd = (is/nvt)*e + 1e-12
	return id, gd
}

func pnjlim(vNew, vOld, vt, vCrit float64) float64 {
	if vNew > vCrit && math.Abs(vNew-vOld) > 2*vt {
		if vOld > 0 {
			arg := 1.0 + (vNew-vOld)/vt
			if arg > 0 {
				vNew = vOld + vt*math.Log(arg)
			} else {
				vNew = vCrit
			}
		} else {
			vNew = vt * math.Log(vNew/vt)
		}
	}
	return vNew
}

func bjtEval(vbe, vbc float64, m DeviceModel) (ic, ib, gce, gcc, gbe, gbc float64) {
	sign := 1.0
	if strings.EqualFold(m.Type, "PNP") {
		sign = -1.0
	}
	vbe *= sign
	vbc *= sign

	is := m.Is
	if is <= 0 {
		is = 1e-14
	}
	bf := m.BF
	if bf <= 0 {
		bf = 100.0
	}
	br := m.BR
	if br <= 0 {
		br = 1.0
	}
	nf := m.NF
	if nf <= 0 {
		nf = 1.0
	}
	nr := m.NR
	if nr <= 0 {
		nr = 1.0
	}

	ifwd, gf := diodeEval(vbe, DeviceModel{Is: is, N: nf})
	irev, gr := diodeEval(vbc, DeviceModel{Is: is, N: nr})

	early := 1.0
	dEarlyDVbc := 0.0
	if m.VAF > 0 {
		early = 1.0 - vbc/m.VAF
		if early < 0.1 {
			early = 0.1
		} else {
			dEarlyDVbc = -1.0 / m.VAF
		}
	}

	ic = (ifwd-irev)*early - irev/br
	ib = ifwd/bf + irev/br

	gce = gf * early
	gcc = -gr*early + (ifwd-irev)*dEarlyDVbc - gr/br
	gbe = gf / bf
	gbc = gr / br

	ic *= sign
	ib *= sign
	return ic, ib, gce, gcc, gbe, gbc
}

func mosfetEval(vgs, vds float64, m DeviceModel) (ids, gm, gds float64) {
	sign := 1.0
	if strings.EqualFold(m.Type, "PMOS") {
		sign = -1.0
	}
	vgs *= sign
	vds *= sign

	vto := math.Abs(m.Vto)
	if m.Vto == 0 {
		vto = 1.5
	}
	kp := m.Kp
	if kp <= 0 {
		kp = 2e-2
	}
	w := m.W
	if w <= 0 {
		w = 1.0
	}
	l := m.L
	if l <= 0 {
		l = 1.0
	}
	beta := kp * (w / l)
	lambda := m.Lambda
	if lambda < 0 {
		lambda = 0
	}

	rev := false
	if vds < 0 {
		rev = true
		vgs = vgs - vds
		vds = -vds
	}

	vov := vgs - vto
	if vov <= 0 {
		ids = 1e-12 * vds
		gm = 0
		gds = 1e-12
	} else if vds < vov {
		ids = beta * (vov*vds - 0.5*vds*vds) * (1.0 + lambda*vds)
		gm = beta * vds * (1.0 + lambda*vds)
		gds = beta*(vov-vds)*(1.0+lambda*vds) + beta*(vov*vds-0.5*vds*vds)*lambda + 1e-12
	} else {
		ids = 0.5 * beta * vov * vov * (1.0 + lambda*vds)
		gm = beta * vov * (1.0 + lambda*vds)
		gds = 0.5*beta*vov*vov*lambda + 1e-12
	}

	if rev {
		ids = -ids
		gds = gds + gm
		gm = -gm
	}
	ids *= sign
	return ids, gm, gds
}
