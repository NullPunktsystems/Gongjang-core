package reliability

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

// FaultType enumerates supported hardware fault injection modes.
type FaultType string

const (
	FaultShortToGND  FaultType = "SHORT_TO_GND"
	FaultShortPins   FaultType = "SHORT_PINS"
	FaultOpenCircuit FaultType = "OPEN_CIRCUIT"
	FaultOverload2X  FaultType = "OVERLOAD_2X"
)

// FaultSpec defines a single fault injected onto a component or power rail.
type FaultSpec struct {
	Type               FaultType `json:"type"`
	TargetID           string    `json:"target_id,omitempty"`
	TargetNet          string    `json:"target_net,omitempty"`
	SecondaryNet       string    `json:"secondary_net,omitempty"`
	ShortResistanceOhm float64   `json:"short_resistance_ohm,omitempty"` // default 0.05 Ohm
	FuseRatingA        float64   `json:"fuse_rating_a,omitempty"`        // optional override
	AmbientC           float64   `json:"ambient_c,omitempty"`
}

// FaultInjectionResult captures the electrical, protection, thermal, and FMEA
// impact of a single injected hardware fault.
type FaultInjectionResult struct {
	Fault              FaultSpec `json:"fault"`
	ResolvedRail       string    `json:"resolved_rail"`
	RailVoltageBeforeV float64   `json:"rail_voltage_before_v"`
	RailVoltageAfterV  float64   `json:"rail_voltage_after_v"`
	VoltageCollapse    bool      `json:"voltage_collapse"`
	NominalCurrentA    float64   `json:"nominal_current_a"`
	PeakFaultCurrentA  float64   `json:"peak_fault_current_a"`
	OvercurrentAlert   bool      `json:"overcurrent_alert"`
	ProtectionTripped  bool      `json:"protection_tripped"`
	FuseTripTimeMS     float64   `json:"fuse_trip_time_ms"`
	BaselineMaxTempC   float64   `json:"baseline_max_temp_c"`
	FaultMaxTempC      float64   `json:"fault_max_temp_c"`
	TempRiseC          float64   `json:"temp_rise_c"`
	ThermalAlert       bool      `json:"thermal_alert"`
	Severity           int       `json:"severity"`      // 1..10
	Occurrence         int       `json:"occurrence"`    // 1..10
	Detectability      int       `json:"detectability"` // 1..10
	RPN                int       `json:"rpn"`           // Severity * Occurrence * Detectability
	FailureEffect      string    `json:"failure_effect"`
	Mitigation         string    `json:"mitigation"`
}

// FMEAEntry is a single row in the system-level FMEA table.
type FMEAEntry struct {
	ID            string               `json:"id"`
	Target        string               `json:"target"`
	FaultMode     FaultType            `json:"fault_mode"`
	Severity      int                  `json:"severity"`
	Occurrence    int                  `json:"occurrence"`
	Detectability int                  `json:"detectability"`
	RPN           int                  `json:"rpn"`
	Effect        string               `json:"effect"`
	Mitigation    string               `json:"mitigation"`
	Result        FaultInjectionResult `json:"result"`
}

// SystemFMEAReport holds the complete FMEA table generated across a system.
type SystemFMEAReport struct {
	SystemID      string      `json:"system_id"`
	Entries       []FMEAEntry `json:"entries"`
	TotalCases    int         `json:"total_cases"`
	CriticalCount int         `json:"critical_count"`  // RPN >= 200 or Severity >= 9
	HighRiskCount int         `json:"high_risk_count"` // RPN >= 120
	MaxRPN        int         `json:"max_rpn"`
}

// InjectFault simulates an electrical and thermal fault on sys, propagating
// rail voltage collapse, peak fault current, fuse/PTC I^2*t trip time, and
// temperature rise via pkg/thermal.Solve.
func InjectFault(sys *SystemSpec, fault FaultSpec) (*FaultInjectionResult, error) {
	if sys == nil {
		return nil, errors.New("reliability: nil system spec")
	}
	switch fault.Type {
	case FaultShortToGND, FaultShortPins, FaultOpenCircuit, FaultOverload2X:
	default:
		return nil, fmt.Errorf("reliability: unsupported fault type %q", fault.Type)
	}

	ambientC := fault.AmbientC
	if ambientC == 0 {
		ambientC = sys.AmbientC
	}
	if ambientC == 0 {
		ambientC = 25.0
	}

	baseGrid := synthesizeThermalGrid(sys, ambientC)
	baseOpts := thermal.DefaultSolveOptions()
	baseOpts.AmbientC = ambientC
	baseOpts.ChassisTempC = ambientC
	baseOpts.GridStepMM = 4.0
	baseField, err := thermal.Solve(baseGrid, baseOpts)
	if err != nil {
		return nil, fmt.Errorf("solve baseline thermal: %w", err)
	}

	return injectFaultWithBaseline(sys, baseGrid, baseField, fault, ambientC)
}

// RunSystemFMEA automatically injects representative faults across power rails
// and key components on sys and returns a prioritized FMEA table.
func RunSystemFMEA(sys *SystemSpec) (*SystemFMEAReport, error) {
	if sys == nil {
		return nil, errors.New("reliability: nil system spec")
	}
	ambientC := sys.AmbientC
	if ambientC == 0 {
		ambientC = 25.0
	}

	baseGrid := synthesizeThermalGrid(sys, ambientC)
	baseOpts := thermal.DefaultSolveOptions()
	baseOpts.AmbientC = ambientC
	baseOpts.ChassisTempC = ambientC
	baseOpts.GridStepMM = 4.0
	baseField, err := thermal.Solve(baseGrid, baseOpts)
	if err != nil {
		return nil, fmt.Errorf("solve baseline thermal for fmea: %w", err)
	}

	specs := buildSystemFaultSpecs(sys, ambientC)
	entries := make([]FMEAEntry, 0, len(specs))
	critCount := 0
	highCount := 0
	maxRPN := 0

	for i, spec := range specs {
		res, err := injectFaultWithBaseline(sys, baseGrid, baseField, spec, ambientC)
		if err != nil {
			return nil, fmt.Errorf("inject fault %d (%s): %w", i+1, spec.Type, err)
		}
		target := spec.TargetID
		if target == "" {
			target = spec.TargetNet
		}
		entry := FMEAEntry{
			ID:            fmt.Sprintf("FMEA-%03d", i+1),
			Target:        target,
			FaultMode:     spec.Type,
			Severity:      res.Severity,
			Occurrence:    res.Occurrence,
			Detectability: res.Detectability,
			RPN:           res.RPN,
			Effect:        res.FailureEffect,
			Mitigation:    res.Mitigation,
			Result:        *res,
		}
		if entry.RPN >= 200 || entry.Severity >= 9 {
			critCount++
		}
		if entry.RPN >= 120 {
			highCount++
		}
		if entry.RPN > maxRPN {
			maxRPN = entry.RPN
		}
		entries = append(entries, entry)
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].RPN != entries[j].RPN {
			return entries[i].RPN > entries[j].RPN
		}
		return entries[i].ID < entries[j].ID
	})

	return &SystemFMEAReport{
		SystemID:      sys.ID,
		Entries:       entries,
		TotalCases:    len(entries),
		CriticalCount: critCount,
		HighRiskCount: highCount,
		MaxRPN:        maxRPN,
	}, nil
}

type resolvedRailInfo struct {
	name         string
	nominalV     float64
	brownoutV    float64
	maxCurrentA  float64
	seriesOhm    float64
	nominalLoadA float64
}

func injectFaultWithBaseline(
	sys *SystemSpec,
	baseGrid *thermal.GridSpec,
	baseField *thermal.ThermalField,
	fault FaultSpec,
	ambientC float64,
) (*FaultInjectionResult, error) {
	rail := resolveFaultRail(sys, fault)
	rShort := fault.ShortResistanceOhm
	if rShort <= 0 {
		rShort = 0.05
	}
	fuseRatingA := fault.FuseRatingA
	if fuseRatingA <= 0 {
		fuseRatingA = math.Max(rail.maxCurrentA*1.15, rail.nominalLoadA*1.5)
		if fuseRatingA <= 0 {
			fuseRatingA = 5.0
		}
	}

	rSource := rail.seriesOhm
	if rSource <= 0 {
		rSource = 0.025
	}

	vBefore := math.Max(0, rail.nominalV-rail.nominalLoadA*rSource)
	vAfter := vBefore
	peakCurrentA := rail.nominalLoadA
	faultPowerW := 0.0
	overcurrent := false
	voltageCollapse := false
	tripped := false
	tripTimeMS := 0.0
	effect := ""
	mitigation := ""

	switch fault.Type {
	case FaultShortToGND:
		peakCurrentA = rail.nominalV / (rSource + rShort)
		vAfter = peakCurrentA * rShort
		overcurrent = peakCurrentA > rail.maxCurrentA || peakCurrentA > rail.nominalLoadA*1.5
		voltageCollapse = vAfter < rail.brownoutV || vAfter < 0.7*rail.nominalV
		tripped, tripTimeMS = computeFuseTripMS(peakCurrentA, fuseRatingA)
		effectiveI := math.Min(peakCurrentA, fuseRatingA*2.5)
		faultPowerW = effectiveI * effectiveI * (rShort + rSource)
		effect = fmt.Sprintf("Rail %s collapses %.2fV -> %.2fV with %.1fA short-circuit surge", rail.name, vBefore, vAfter, peakCurrentA)
		mitigation = "Add fast-blow fuse / eFuse with current foldback and split bulk capacitors into series pairs on input rail"

	case FaultShortPins:
		rBridge := math.Max(rShort, 0.25)
		peakCurrentA = rail.nominalV / (rSource + rBridge)
		vAfter = math.Max(0, rail.nominalV-peakCurrentA*rSource)
		overcurrent = peakCurrentA > rail.nominalLoadA*1.35 || peakCurrentA > rail.maxCurrentA
		voltageCollapse = vAfter < rail.brownoutV
		tripped, tripTimeMS = computeFuseTripMS(peakCurrentA, fuseRatingA)
		effectiveI := math.Min(peakCurrentA, fuseRatingA*1.8)
		faultPowerW = effectiveI * effectiveI * rBridge
		effect = fmt.Sprintf("Pin-to-pin bridge on %s draws %.1fA and stresses adjacent I/O & rail", firstNonEmptyStr(fault.TargetID, rail.name), peakCurrentA)
		mitigation = "Enforce solder-mask dams between fine-pitch pads and add series current-limiting resistors on exposed I/O"

	case FaultOpenCircuit:
		peakCurrentA = 0.0
		vAfter = 0.0
		voltageCollapse = true
		overcurrent = false
		faultPowerW = 0.0
		effect = fmt.Sprintf("Open circuit on %s causes total downstream loss of power/signal", firstNonEmptyStr(fault.TargetID, rail.name))
		mitigation = "Use redundant power paths, dual-via stitching on power pads, and hardware watchdog telemetry"

	case FaultOverload2X:
		peakCurrentA = math.Max(rail.nominalLoadA*2.0, 1.0)
		vAfter = math.Max(0, rail.nominalV-peakCurrentA*rSource)
		overcurrent = peakCurrentA > rail.maxCurrentA || peakCurrentA > rail.nominalLoadA*1.5
		voltageCollapse = vAfter < rail.brownoutV
		tripped, tripTimeMS = computeFuseTripMS(peakCurrentA, fuseRatingA)
		faultPowerW = math.Max(2.0, (peakCurrentA-rail.nominalLoadA)*rail.nominalV*0.18)
		effect = fmt.Sprintf("2x load surge (%.1fA) on %s elevates converter & conductor temperatures", peakCurrentA, rail.name)
		mitigation = "Size thermal vias and heat spreaders for 2x fault margin and add thermal shutdown supervisor"
	}

	faultGrid := baseGrid.Clone()
	if faultPowerW > 0 {
		addedW := math.Min(faultPowerW, 45.0)
		applied := false
		for i := range faultGrid.HeatSources {
			c := &faultGrid.HeatSources[i]
			if fault.TargetID != "" && strings.EqualFold(c.ID, fault.TargetID) {
				c.PowerW += addedW
				applied = true
				break
			}
			if fault.TargetID == "" && rail.name != "" && strings.EqualFold(c.RailName, rail.name) {
				c.PowerW += addedW
				applied = true
				break
			}
		}
		if !applied && len(faultGrid.HeatSources) > 0 {
			faultGrid.HeatSources[0].PowerW += addedW
		}
	}
	if fault.Type == FaultOverload2X && rail.name != "" {
		if faultGrid.RailLoadsA == nil {
			faultGrid.RailLoadsA = map[string]float64{}
		}
		faultGrid.RailLoadsA[rail.name] = peakCurrentA
	}

	faultOpts := thermal.DefaultSolveOptions()
	faultOpts.AmbientC = ambientC
	faultOpts.ChassisTempC = ambientC
	faultOpts.GridStepMM = 4.0
	faultField, err := thermal.Solve(faultGrid, faultOpts)
	if err != nil {
		return nil, fmt.Errorf("solve fault thermal: %w", err)
	}

	tempRiseC := faultField.MaxC - baseField.MaxC
	thermalAlert := faultField.MaxC >= 105.0 || tempRiseC >= 15.0
	for _, sr := range faultField.Sources {
		if sr.JunctionTempC >= sr.MaxJunctionC {
			thermalAlert = true
			break
		}
	}

	sev, occ, det := scoreFMEA(fault.Type, voltageCollapse, overcurrent, thermalAlert, tripped)
	return &FaultInjectionResult{
		Fault:              fault,
		ResolvedRail:       rail.name,
		RailVoltageBeforeV: vBefore,
		RailVoltageAfterV:  vAfter,
		VoltageCollapse:    voltageCollapse,
		NominalCurrentA:    rail.nominalLoadA,
		PeakFaultCurrentA:  peakCurrentA,
		OvercurrentAlert:   overcurrent,
		ProtectionTripped:  tripped,
		FuseTripTimeMS:     tripTimeMS,
		BaselineMaxTempC:   baseField.MaxC,
		FaultMaxTempC:      faultField.MaxC,
		TempRiseC:          tempRiseC,
		ThermalAlert:       thermalAlert,
		Severity:           sev,
		Occurrence:         occ,
		Detectability:      det,
		RPN:                sev * occ * det,
		FailureEffect:      effect,
		Mitigation:         mitigation,
	}, nil
}

func resolveFaultRail(sys *SystemSpec, fault FaultSpec) resolvedRailInfo {
	targetNet := strings.TrimSpace(fault.TargetNet)
	if targetNet == "" && fault.TargetID != "" {
		for _, c := range sys.Parts {
			if strings.EqualFold(c.ID, fault.TargetID) {
				if c.RailName != "" {
					targetNet = c.RailName
					break
				}
				for _, net := range c.NetNames {
					if net != "" && !strings.EqualFold(net, "GND") {
						targetNet = net
						break
					}
				}
				break
			}
		}
	}

	for _, r := range sys.PowerRails {
		if targetNet == "" || strings.EqualFold(r.Name, targetNet) {
			loadA := r.NominalLoadA
			if loadA <= 0 {
				loadA = math.Max(1.0, r.MaxCurrentA*0.25)
			}
			brownout := r.BrownoutVoltV
			if brownout <= 0 {
				brownout = r.NominalVoltV * 0.85
			}
			return resolvedRailInfo{
				name:         r.Name,
				nominalV:     r.NominalVoltV,
				brownoutV:    brownout,
				maxCurrentA:  r.MaxCurrentA,
				seriesOhm:    r.SeriesOhm,
				nominalLoadA: loadA,
			}
		}
	}

	name := firstNonEmptyStr(targetNet, "MAIN_RAIL")
	return resolvedRailInfo{
		name:         name,
		nominalV:     5.0,
		brownoutV:    4.5,
		maxCurrentA:  5.0,
		seriesOhm:    0.04,
		nominalLoadA: 2.0,
	}
}

func computeFuseTripMS(faultCurrentA, ratingA float64) (bool, float64) {
	if ratingA <= 0 || faultCurrentA <= 1.35*ratingA {
		return false, 0
	}
	ratio := faultCurrentA / ratingA
	denom := ratio*ratio - 1.5
	if denom <= 0.1 {
		denom = 0.1
	}
	tMS := 1200.0 / denom
	if tMS < 0.5 {
		tMS = 0.5
	}
	if tMS > 5000.0 {
		tMS = 5000.0
	}
	return true, tMS
}

func scoreFMEA(
	ft FaultType,
	voltageCollapse bool,
	overcurrent bool,
	thermalAlert bool,
	tripped bool,
) (severity, occurrence, detectability int) {
	severity = 5
	occurrence = 4
	detectability = 4

	switch ft {
	case FaultShortToGND:
		severity = 8
		occurrence = 4
		detectability = 3
		if voltageCollapse {
			severity = 9
		}
		if thermalAlert && !tripped {
			severity = 10
		}
	case FaultShortPins:
		severity = 7
		occurrence = 5
		detectability = 5
		if thermalAlert || voltageCollapse {
			severity = 8
		}
	case FaultOpenCircuit:
		severity = 8
		occurrence = 4
		detectability = 4
	case FaultOverload2X:
		severity = 6
		occurrence = 5
		detectability = 4
		if thermalAlert {
			severity = 8
		}
		if overcurrent && !tripped {
			detectability = 6
		}
	}
	return severity, occurrence, detectability
}

func buildSystemFaultSpecs(sys *SystemSpec, ambientC float64) []FaultSpec {
	specs := []FaultSpec{}
	for _, rail := range sys.PowerRails {
		specs = append(specs,
			FaultSpec{
				Type:      FaultShortToGND,
				TargetNet: rail.Name,
				AmbientC:  ambientC,
			},
			FaultSpec{
				Type:      FaultOverload2X,
				TargetNet: rail.Name,
				AmbientC:  ambientC,
			},
		)
	}
	added := 0
	for _, c := range sys.Parts {
		if added >= 6 {
			break
		}
		ref := strings.ToUpper(c.ID)
		if strings.HasPrefix(ref, "U") || strings.HasPrefix(ref, "Q") {
			specs = append(specs, FaultSpec{
				Type:      FaultShortPins,
				TargetID:  c.ID,
				TargetNet: c.RailName,
				AmbientC:  ambientC,
			})
			added++
		} else if strings.HasPrefix(ref, "J") {
			specs = append(specs, FaultSpec{
				Type:     FaultOpenCircuit,
				TargetID: c.ID,
				AmbientC: ambientC,
			})
			added++
		}
	}
	if len(specs) == 0 {
		specs = append(specs, FaultSpec{
			Type:     FaultShortToGND,
			AmbientC: ambientC,
		})
	}
	return specs
}

func firstNonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
