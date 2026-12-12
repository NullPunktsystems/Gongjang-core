package bench

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

// GPIOState represents the observed electrical/digital state of a probed pin
// via SWD, JTAG, or logic analyzer.
type GPIOState string

const (
	GPIOHigh   GPIOState = "HIGH"
	GPIOLow    GPIOState = "LOW"
	GPIOPWM    GPIOState = "PWM"
	GPIOAnalog GPIOState = "ANALOG"
	GPIOHighZ  GPIOState = "HIGH_Z"
)

// AlertSeverity classifies the urgency of a predicted-vs-measured delta alert.
type AlertSeverity string

const (
	AlertInfo     AlertSeverity = "INFO"
	AlertWarning  AlertSeverity = "WARNING"
	AlertCritical AlertSeverity = "CRITICAL"
)

// OverlayRail specifies expected nominal and brownout voltages for a power rail.
type OverlayRail struct {
	Name          string  `json:"name"`
	NominalVoltV  float64 `json:"nominal_volt_v"`
	BrownoutVoltV float64 `json:"brownout_volt_v,omitempty"`
}

// OverlayPad describes a probeable pad on an OverlayPart.
type OverlayPad struct {
	Number   string  `json:"number"`
	Net      string  `json:"net,omitempty"`
	LocalXMM float64 `json:"local_x_mm"`
	LocalYMM float64 `json:"local_y_mm"`
}

// OverlayPart describes a component/node on the board for probe & thermal mapping.
type OverlayPart struct {
	RefDes       string       `json:"refdes"`
	MPN          string       `json:"mpn,omitempty"`
	RailName     string       `json:"rail_name,omitempty"`
	XMM          float64      `json:"x_mm"`
	YMM          float64      `json:"y_mm"`
	RotationDeg  float64      `json:"rotation_deg,omitempty"`
	MaxJunctionC float64      `json:"max_junction_c,omitempty"`
	Pads         []OverlayPad `json:"pads,omitempty"`
}

// OverlaySpec is the domain-agnostic board/hardware layout descriptor for ComputeOverlay.
type OverlaySpec struct {
	BoardID    string        `json:"board_id"`
	AmbientC   float64       `json:"ambient_c,omitempty"`
	PowerRails []OverlayRail `json:"power_rails,omitempty"`
	Parts      []OverlayPart `json:"parts"`
}

// PinVoltageReading records a live DMM/scope voltage measurement on a pad or net.
type PinVoltageReading struct {
	RefDes    string  `json:"refdes,omitempty"`
	PadNumber string  `json:"pad_number,omitempty"`
	Net       string  `json:"net,omitempty"`
	MeasuredV float64 `json:"measured_v"`
	ExpectedV float64 `json:"expected_v,omitempty"`
}

// GPIOReading records a live SWD/JTAG/logic pin state measurement.
type GPIOReading struct {
	RefDes       string    `json:"refdes"`
	PadNumber    string    `json:"pad_number,omitempty"`
	Net          string    `json:"net,omitempty"`
	State        GPIOState `json:"state"`
	VoltageV     float64   `json:"voltage_v,omitempty"`
	FrequencyHz  float64   `json:"frequency_hz,omitempty"`
	DutyCyclePct float64   `json:"duty_cycle_pct,omitempty"`
}

// ThermalCameraFrame represents a 2D radiometric IR thermal camera image
// registered to local millimeter coordinates.
type ThermalCameraFrame struct {
	Width         int       `json:"width"`
	Height        int       `json:"height"`
	OriginXMM     float64   `json:"origin_x_mm"`
	OriginYMM     float64   `json:"origin_y_mm"`
	BoardWidthMM  float64   `json:"board_width_mm"`
	BoardHeightMM float64   `json:"board_height_mm"`
	GridC         []float64 `json:"grid_c"`
	Emissivity    float64   `json:"emissivity"`
	AmbientC      float64   `json:"ambient_c"`
}

// SampleTempC returns the bilinearly interpolated IR camera temperature [C] at
// local coordinates (xMM, yMM).
func (f *ThermalCameraFrame) SampleTempC(xMM, yMM float64) (float64, bool) {
	if f == nil || f.Width <= 0 || f.Height <= 0 || len(f.GridC) != f.Width*f.Height {
		return 0, false
	}
	if !isFinite(xMM) || !isFinite(yMM) || f.BoardWidthMM <= 0 || f.BoardHeightMM <= 0 {
		return 0, false
	}
	if xMM < f.OriginXMM || xMM > f.OriginXMM+f.BoardWidthMM ||
		yMM < f.OriginYMM || yMM > f.OriginYMM+f.BoardHeightMM {
		return 0, false
	}

	dx := f.BoardWidthMM / float64(f.Width)
	dy := f.BoardHeightMM / float64(f.Height)
	fx := (xMM-f.OriginXMM)/dx - 0.5
	fy := (yMM-f.OriginYMM)/dy - 0.5
	if fx < 0 {
		fx = 0
	}
	if fx > float64(f.Width-1) {
		fx = float64(f.Width - 1)
	}
	if fy < 0 {
		fy = 0
	}
	if fy > float64(f.Height-1) {
		fy = float64(f.Height - 1)
	}

	ix0 := int(math.Floor(fx))
	iy0 := int(math.Floor(fy))
	ix1 := min(ix0+1, f.Width-1)
	iy1 := min(iy0+1, f.Height-1)
	tx := fx - float64(ix0)
	ty := fy - float64(iy0)

	t00 := f.GridC[iy0*f.Width+ix0]
	t10 := f.GridC[iy0*f.Width+ix1]
	t01 := f.GridC[iy1*f.Width+ix0]
	t11 := f.GridC[iy1*f.Width+ix1]

	b0 := t00*(1-tx) + t10*tx
	b1 := t01*(1-tx) + t11*tx
	val := b0*(1-ty) + b1*ty
	if !isFinite(val) {
		return 0, false
	}
	return val, true
}

// BenchMeasurementSet bundles all live lab measurements to project onto a board.
type BenchMeasurementSet struct {
	Voltages     []PinVoltageReading `json:"voltages"`
	GPIOs        []GPIOReading       `json:"gpios"`
	ThermalFrame *ThermalCameraFrame `json:"thermal_frame,omitempty"`
}

// OverlayOptions controls delta alert thresholds for ComputeOverlay.
type OverlayOptions struct {
	VoltageWarnPct      float64 `json:"voltage_warn_pct"`
	VoltageCritPct      float64 `json:"voltage_crit_pct"`
	VoltageAbsMinDeltaV float64 `json:"voltage_abs_min_delta_v"`
	ThermalWarnDeltaC   float64 `json:"thermal_warn_delta_c"`
	ThermalCritDeltaC   float64 `json:"thermal_crit_delta_c"`
}

// DefaultOverlayOptions returns standard lab correlation thresholds.
func DefaultOverlayOptions() OverlayOptions {
	return OverlayOptions{
		VoltageWarnPct:      5.0,
		VoltageCritPct:      10.0,
		VoltageAbsMinDeltaV: 0.15,
		ThermalWarnDeltaC:   8.0,
		ThermalCritDeltaC:   15.0,
	}
}

// PinOverlay maps a live electrical measurement onto a board coordinate.
type PinOverlay struct {
	RefDes       string    `json:"refdes"`
	PadNumber    string    `json:"pad_number,omitempty"`
	Net          string    `json:"net,omitempty"`
	XMM          float64   `json:"x_mm"`
	YMM          float64   `json:"y_mm"`
	MeasuredV    float64   `json:"measured_v"`
	ExpectedV    float64   `json:"expected_v"`
	DeltaV       float64   `json:"delta_v"`
	GPIOState    GPIOState `json:"gpio_state,omitempty"`
	FrequencyHz  float64   `json:"frequency_hz,omitempty"`
	DutyCyclePct float64   `json:"duty_cycle_pct,omitempty"`
}

// ComponentThermalOverlay compares PDE-predicted temperature against an IR
// thermal camera reading at a part's coordinates.
type ComponentThermalOverlay struct {
	RefDes       string  `json:"refdes"`
	MPN          string  `json:"mpn"`
	XMM          float64 `json:"x_mm"`
	YMM          float64 `json:"y_mm"`
	PredictedC   float64 `json:"predicted_c"`
	MeasuredC    float64 `json:"measured_c"`
	DeltaC       float64 `json:"delta_c"`
	MaxJunctionC float64 `json:"max_junction_c"`
}

// DeltaAlert flags a significant discrepancy between predicted simulation/spec
// values and live hardware measurements.
type DeltaAlert struct {
	Category  string        `json:"category"` // VOLTAGE, THERMAL, GPIO
	Severity  AlertSeverity `json:"severity"`
	RefDes    string        `json:"refdes,omitempty"`
	Net       string        `json:"net,omitempty"`
	Predicted float64       `json:"predicted"`
	Measured  float64       `json:"measured"`
	Delta     float64       `json:"delta"`
	Unit      string        `json:"unit"`
	Message   string        `json:"message"`
}

// BenchOverlay is the correlated hardware-vs-simulation lab overlay.
type BenchOverlay struct {
	BoardID          string                    `json:"board_id"`
	Pins             []PinOverlay              `json:"pins"`
	Thermal          []ComponentThermalOverlay `json:"thermal"`
	Alerts           []DeltaAlert              `json:"alerts"`
	MaxVoltageDeltaV float64                   `json:"max_voltage_delta_v"`
	MaxThermalDeltaC float64                   `json:"max_thermal_delta_c"`
}

// ComputeOverlay projects live lab voltage, GPIO, and IR thermal measurements
// onto spec and compares them against expected power rails and predictedThermal.
func ComputeOverlay(
	spec *OverlaySpec,
	predictedThermal *thermal.ThermalField,
	input BenchMeasurementSet,
	opts OverlayOptions,
) (*BenchOverlay, error) {
	if spec == nil {
		return nil, errors.New("bench: nil overlay spec")
	}
	cfg := normalizeOverlayOptions(opts)

	railNominal := make(map[string]float64, len(spec.PowerRails))
	railBrownout := make(map[string]float64, len(spec.PowerRails))
	for _, rail := range spec.PowerRails {
		key := strings.ToUpper(strings.TrimSpace(rail.Name))
		railNominal[key] = rail.NominalVoltV
		railBrownout[key] = rail.BrownoutVoltV
	}

	compByRef := make(map[string]OverlayPart, len(spec.Parts))
	for _, c := range spec.Parts {
		compByRef[strings.ToUpper(strings.TrimSpace(c.RefDes))] = c
	}

	predByRef := make(map[string]thermal.SourceThermalResult)
	if predictedThermal != nil {
		for _, cr := range predictedThermal.Sources {
			predByRef[strings.ToUpper(strings.TrimSpace(cr.ID))] = cr
		}
	}

	overlay := &BenchOverlay{
		BoardID: spec.BoardID,
		Pins:    []PinOverlay{},
		Thermal: []ComponentThermalOverlay{},
		Alerts:  []DeltaAlert{},
	}

	for _, vr := range input.Voltages {
		if !isFinite(vr.MeasuredV) {
			return nil, fmt.Errorf("bench: non-finite measured voltage for %q/%q", vr.RefDes, vr.Net)
		}
		xMM, yMM, resolvedNet := resolvePinCoords(spec, compByRef, vr.RefDes, vr.PadNumber, vr.Net)
		expectedV := vr.ExpectedV
		brownoutV := 0.0
		if expectedV == 0 && resolvedNet != "" {
			key := strings.ToUpper(strings.TrimSpace(resolvedNet))
			if nom, ok := railNominal[key]; ok {
				expectedV = nom
				brownoutV = railBrownout[key]
			}
		} else if resolvedNet != "" {
			brownoutV = railBrownout[strings.ToUpper(strings.TrimSpace(resolvedNet))]
		}

		deltaV := vr.MeasuredV - expectedV
		absDelta := math.Abs(deltaV)
		if absDelta > overlay.MaxVoltageDeltaV && expectedV > 0 {
			overlay.MaxVoltageDeltaV = absDelta
		}

		overlay.Pins = append(overlay.Pins, PinOverlay{
			RefDes:    vr.RefDes,
			PadNumber: vr.PadNumber,
			Net:       resolvedNet,
			XMM:       xMM,
			YMM:       yMM,
			MeasuredV: vr.MeasuredV,
			ExpectedV: expectedV,
			DeltaV:    deltaV,
		})

		if expectedV > 0 {
			pctErr := (absDelta / expectedV) * 100.0
			belowBrownout := brownoutV > 0 && vr.MeasuredV < brownoutV
			if belowBrownout || (pctErr >= cfg.VoltageCritPct && absDelta >= cfg.VoltageAbsMinDeltaV) {
				overlay.Alerts = append(overlay.Alerts, DeltaAlert{
					Category:  "VOLTAGE",
					Severity:  AlertCritical,
					RefDes:    vr.RefDes,
					Net:       resolvedNet,
					Predicted: expectedV,
					Measured:  vr.MeasuredV,
					Delta:     deltaV,
					Unit:      "V",
					Message:   fmt.Sprintf("rail/pin %s measured %.3fV vs expected %.3fV (delta %+.3fV, %.1f%%)", firstNonEmpty(resolvedNet, vr.RefDes), vr.MeasuredV, expectedV, deltaV, pctErr),
				})
			} else if pctErr >= cfg.VoltageWarnPct && absDelta >= cfg.VoltageAbsMinDeltaV {
				overlay.Alerts = append(overlay.Alerts, DeltaAlert{
					Category:  "VOLTAGE",
					Severity:  AlertWarning,
					RefDes:    vr.RefDes,
					Net:       resolvedNet,
					Predicted: expectedV,
					Measured:  vr.MeasuredV,
					Delta:     deltaV,
					Unit:      "V",
					Message:   fmt.Sprintf("rail/pin %s drift %.3fV vs expected %.3fV (delta %+.3fV, %.1f%%)", firstNonEmpty(resolvedNet, vr.RefDes), vr.MeasuredV, expectedV, deltaV, pctErr),
				})
			}
		}
	}

	for _, gr := range input.GPIOs {
		xMM, yMM, resolvedNet := resolvePinCoords(spec, compByRef, gr.RefDes, gr.PadNumber, gr.Net)
		overlay.Pins = append(overlay.Pins, PinOverlay{
			RefDes:       gr.RefDes,
			PadNumber:    gr.PadNumber,
			Net:          resolvedNet,
			XMM:          xMM,
			YMM:          yMM,
			MeasuredV:    gr.VoltageV,
			GPIOState:    gr.State,
			FrequencyHz:  gr.FrequencyHz,
			DutyCyclePct: gr.DutyCyclePct,
		})
	}

	if input.ThermalFrame != nil {
		for _, c := range spec.Parts {
			measC, ok := input.ThermalFrame.SampleTempC(c.XMM, c.YMM)
			if !ok {
				continue
			}
			predC := spec.AmbientC
			maxJC := c.MaxJunctionC
			if maxJC <= 0 {
				maxJC = 125.0
			}
			if cr, found := predByRef[strings.ToUpper(strings.TrimSpace(c.RefDes))]; found {
				predC = cr.BoardTempC
				if cr.MaxJunctionC > 0 {
					maxJC = cr.MaxJunctionC
				}
			} else if predictedThermal != nil {
				if pt, ok := predictedThermal.ProbeTempC(c.XMM, c.YMM); ok {
					predC = pt
				}
			}

			deltaC := measC - predC
			absDeltaC := math.Abs(deltaC)
			if absDeltaC > overlay.MaxThermalDeltaC {
				overlay.MaxThermalDeltaC = absDeltaC
			}

			overlay.Thermal = append(overlay.Thermal, ComponentThermalOverlay{
				RefDes:       c.RefDes,
				MPN:          c.MPN,
				XMM:          c.XMM,
				YMM:          c.YMM,
				PredictedC:   predC,
				MeasuredC:    measC,
				DeltaC:       deltaC,
				MaxJunctionC: maxJC,
			})

			switch {
			case measC >= maxJC || absDeltaC >= cfg.ThermalCritDeltaC:
				overlay.Alerts = append(overlay.Alerts, DeltaAlert{
					Category:  "THERMAL",
					Severity:  AlertCritical,
					RefDes:    c.RefDes,
					Predicted: predC,
					Measured:  measC,
					Delta:     deltaC,
					Unit:      "C",
					Message:   fmt.Sprintf("%s IR camera %.1fC vs PDE %.1fC (delta %+.1fC, Tj_max %.0fC)", c.RefDes, measC, predC, deltaC, maxJC),
				})
			case absDeltaC >= cfg.ThermalWarnDeltaC:
				overlay.Alerts = append(overlay.Alerts, DeltaAlert{
					Category:  "THERMAL",
					Severity:  AlertWarning,
					RefDes:    c.RefDes,
					Predicted: predC,
					Measured:  measC,
					Delta:     deltaC,
					Unit:      "C",
					Message:   fmt.Sprintf("%s IR camera %.1fC vs PDE %.1fC (delta %+.1fC)", c.RefDes, measC, predC, deltaC),
				})
			}
		}
	}

	sort.SliceStable(overlay.Alerts, func(i, j int) bool {
		si := severityRank(overlay.Alerts[i].Severity)
		sj := severityRank(overlay.Alerts[j].Severity)
		if si != sj {
			return si > sj
		}
		return math.Abs(overlay.Alerts[i].Delta) > math.Abs(overlay.Alerts[j].Delta)
	})

	return overlay, nil
}

func normalizeOverlayOptions(opts OverlayOptions) OverlayOptions {
	def := DefaultOverlayOptions()
	if opts.VoltageWarnPct <= 0 {
		opts.VoltageWarnPct = def.VoltageWarnPct
	}
	if opts.VoltageCritPct <= 0 {
		opts.VoltageCritPct = def.VoltageCritPct
	}
	if opts.VoltageAbsMinDeltaV <= 0 {
		opts.VoltageAbsMinDeltaV = def.VoltageAbsMinDeltaV
	}
	if opts.ThermalWarnDeltaC <= 0 {
		opts.ThermalWarnDeltaC = def.ThermalWarnDeltaC
	}
	if opts.ThermalCritDeltaC <= 0 {
		opts.ThermalCritDeltaC = def.ThermalCritDeltaC
	}
	return opts
}

func resolvePinCoords(
	spec *OverlaySpec,
	compByRef map[string]OverlayPart,
	refDes string,
	padNum string,
	net string,
) (float64, float64, string) {
	resolvedNet := strings.TrimSpace(net)
	if c, ok := compByRef[strings.ToUpper(strings.TrimSpace(refDes))]; ok {
		for _, pad := range c.Pads {
			if padNum != "" && strings.EqualFold(pad.Number, padNum) {
				wx, wy := padWorldPos(c.XMM, c.YMM, c.RotationDeg, pad.LocalXMM, pad.LocalYMM)
				if resolvedNet == "" {
					resolvedNet = pad.Net
				}
				return wx, wy, resolvedNet
			}
		}
		if resolvedNet == "" {
			resolvedNet = c.RailName
		}
		return c.XMM, c.YMM, resolvedNet
	}
	if resolvedNet != "" {
		for _, c := range spec.Parts {
			for _, pad := range c.Pads {
				if strings.EqualFold(pad.Net, resolvedNet) {
					wx, wy := padWorldPos(c.XMM, c.YMM, c.RotationDeg, pad.LocalXMM, pad.LocalYMM)
					return wx, wy, resolvedNet
				}
			}
		}
	}
	return 0, 0, resolvedNet
}

func severityRank(s AlertSeverity) int {
	switch s {
	case AlertCritical:
		return 3
	case AlertWarning:
		return 2
	default:
		return 1
	}
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
