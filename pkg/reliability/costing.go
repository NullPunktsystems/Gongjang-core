package reliability

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// SurfaceFinish identifies the bare-substrate pad plating finish.
type SurfaceFinish string

const (
	FinishHASL         SurfaceFinish = "HASL"
	FinishLeadFreeHASL SurfaceFinish = "LEAD_FREE_HASL"
	FinishOSP          SurfaceFinish = "OSP"
	FinishENIG         SurfaceFinish = "ENIG"
	FinishENEPIG       SurfaceFinish = "ENEPIG"
)

// FabOptions configures offline bare-board fabrication, assembly, and BOM
// cost estimation.
type FabOptions struct {
	SurfaceFinish    SurfaceFinish      `json:"surface_finish"`
	ImpedanceControl bool               `json:"impedance_control"`
	HDIMicrovias     bool               `json:"hdi_microvias"`
	LeadTimeDays     int                `json:"lead_time_days"`
	Currency         string             `json:"currency"`
	CustomUnitPrices map[string]float64 `json:"custom_unit_prices,omitempty"`
}

// DefaultFabOptions returns aerospace-standard ENIG fabrication options.
func DefaultFabOptions() FabOptions {
	return FabOptions{
		SurfaceFinish:    FinishENIG,
		ImpedanceControl: false,
		HDIMicrovias:     false,
		LeadTimeDays:     10,
		Currency:         "USD",
	}
}

// FabCostBreakdown itemizes bare fabrication and assembly costs per unit.
type FabCostBreakdown struct {
	BoardAreaCM2      float64 `json:"board_area_cm2"`
	Layers            int     `json:"layers"`
	OuterCopperOz     float64 `json:"outer_copper_oz"`
	InnerCopperOz     float64 `json:"inner_copper_oz"`
	HDIDetected       bool    `json:"hdi_detected"`
	DualSidedAssembly bool    `json:"dual_sided_assembly"`
	SMDCount          int     `json:"smd_count"`
	THTCount          int     `json:"tht_count"`
	FinePitchICCount  int     `json:"fine_pitch_ic_count"`
	PCBNREUSD         float64 `json:"pcb_nre_usd"`
	AssemblyNREUSD    float64 `json:"assembly_nre_usd"`
	PCBMaterialUnit   float64 `json:"pcb_material_unit_usd"`
	FinishAdderUnit   float64 `json:"finish_adder_unit_usd"`
	HDIAdderUnit      float64 `json:"hdi_adder_unit_usd"`
	ImpedanceUnit     float64 `json:"impedance_unit_usd"`
	CopperAdderUnit   float64 `json:"copper_adder_unit_usd"`
	SMTAssemblyUnit   float64 `json:"smt_assembly_unit_usd"`
	THTAssemblyUnit   float64 `json:"tht_assembly_unit_usd"`
}

// BOMCostLine itemizes unit and extended pricing for one BOM line (grouped by PartNumber).
type BOMCostLine struct {
	PartNumber   string   `json:"part_number"`
	Footprint    string   `json:"footprint"`
	QtyPerUnit   int      `json:"qty_per_unit"`
	TotalQty     int      `json:"total_qty"`
	UnitPriceUSD float64  `json:"unit_price_usd"`
	ExtPriceUSD  float64  `json:"ext_price_usd"`
	PartIDs      []string `json:"part_ids"`
}

// PartRisk captures single-source or obsolescence risk for a part.
type PartRisk struct {
	PartNumber   string   `json:"part_number"`
	PartIDs      []string `json:"part_ids"`
	RiskScore    int      `json:"risk_score"` // 0..100
	SingleSource bool     `json:"single_source"`
	Reason       string   `json:"reason"`
}

// SupplyChainRisk summarizes assembly-level sourcing and obsolescence exposure.
type SupplyChainRisk struct {
	OverallRiskScore  int        `json:"overall_risk_score"` // 0..100
	SingleSourceCount int        `json:"single_source_count"`
	HighRiskParts     []PartRisk `json:"high_risk_parts"`
}

// CostEstimate is the complete offline manufacturing, assembly, BOM, and risk report.
type CostEstimate struct {
	SystemID         string           `json:"system_id"`
	Currency         string           `json:"currency"`
	Quantity         int              `json:"quantity"`
	SetupNREUSD      float64          `json:"setup_nre_usd"`
	BarePCBUnitUSD   float64          `json:"bare_pcb_unit_usd"`
	AssemblyUnitUSD  float64          `json:"assembly_unit_usd"`
	BOMUnitUSD       float64          `json:"bom_unit_usd"`
	TotalUnitUSD     float64          `json:"total_unit_usd"`
	TotalExtendedUSD float64          `json:"total_extended_usd"`
	Breakdown        FabCostBreakdown `json:"breakdown"`
	BOMLines         []BOMCostLine    `json:"bom_lines"`
	SupplyChain      SupplyChainRisk  `json:"supply_chain"`
}

// EstimateManufacturingCost computes an offline bare-substrate, assembly, BOM,
// and supply-chain risk estimate for qty units of spec.
func EstimateManufacturingCost(
	spec *CostSpec,
	qty int,
	opts FabOptions,
) (*CostEstimate, error) {
	if spec == nil {
		return nil, errors.New("reliability: nil cost spec")
	}
	if qty <= 0 {
		return nil, fmt.Errorf("reliability: quantity must be positive, got %d", qty)
	}

	cfg := normalizeFabOptions(opts)
	areaCM2 := spec.AreaCM2
	if areaCM2 <= 0 {
		areaCM2 = (spec.LengthMM * spec.WidthMM) / 100.0
	}
	if !isFinite(areaCM2) || areaCM2 <= 0 {
		return nil, fmt.Errorf("reliability: invalid area %.4f cm^2", areaCM2)
	}

	layers := spec.Layers
	if layers < 1 {
		layers = 2
	}
	outerOz := spec.OuterCopperOz
	if outerOz <= 0 {
		outerOz = 1.0
	}
	innerOz := spec.InnerCopperOz
	if innerOz <= 0 && layers > 2 {
		innerOz = 0.5
	}

	hdi := cfg.HDIMicrovias || spec.HasMicrovias
	volFactor := volumePriceFactor(qty)

	// 1. Bare fabrication cost.
	layerFactor := 1.0 + 0.55*float64(max(layers-2, 0)) + 0.04*float64(max(layers-4, 0)*max(layers-4, 0))
	pcbNRE := 35.0 + 22.0*float64(layers)
	if hdi {
		pcbNRE += 180.0
	}
	if cfg.ImpedanceControl {
		pcbNRE += 45.0
	}

	baseMaterialPerCM2 := 0.022
	subUpper := strings.ToUpper(spec.SubstrateMaterial)
	if strings.Contains(subUpper, "ISOLA") || strings.Contains(subUpper, "ROGERS") || strings.Contains(subUpper, "ALUM") {
		baseMaterialPerCM2 = 0.036
	}
	pcbMaterialUnit := math.Max(1.20, areaCM2*baseMaterialPerCM2*layerFactor) * volFactor

	finishAdder := surfaceFinishAdderPerCM2(cfg.SurfaceFinish) * areaCM2 * volFactor
	copperAdder := 0.0
	if outerOz > 1.0 {
		copperAdder += (outerOz - 1.0) * 0.012 * areaCM2 * volFactor
	}
	if innerOz > 1.0 && layers > 2 {
		copperAdder += (innerOz - 1.0) * 0.008 * float64(layers-2) * areaCM2 * volFactor
	}
	hdiAdder := 0.0
	if hdi {
		hdiAdder = (2.50 + 0.025*areaCM2) * volFactor
	}
	impAdder := 0.0
	if cfg.ImpedanceControl {
		impAdder = (0.80 + 0.006*areaCM2) * volFactor
	}

	leadMult := 1.0
	if cfg.LeadTimeDays > 0 && cfg.LeadTimeDays <= 3 {
		leadMult = 1.45
	} else if cfg.LeadTimeDays > 0 && cfg.LeadTimeDays <= 5 {
		leadMult = 1.20
	}

	barePCBVarUnit := (pcbMaterialUnit + finishAdder + copperAdder + hdiAdder + impAdder) * leadMult
	barePCBUnit := barePCBVarUnit + (pcbNRE*leadMult)/float64(qty)

	// 2. Assembly cost.
	hasFront := false
	hasBack := false
	smdCount := 0
	thtCount := 0
	thtPins := 0
	finePitchCount := 0

	type bomBucket struct {
		partNum   string
		footprint string
		value     string
		ids       []string
	}
	bomBuckets := make(map[string]*bomBucket)

	for _, c := range spec.Parts {
		sideUpper := strings.ToUpper(strings.TrimSpace(c.Side))
		if sideUpper == "B.CU" || sideUpper == "BOTTOM" {
			hasBack = true
		} else {
			hasFront = true
		}
		fpUpper := strings.ToUpper(c.Footprint)
		if c.IsThroughHole || strings.Contains(fpUpper, "D38999") || strings.Contains(fpUpper, "THT") {
			thtCount++
			thtPins += max(c.PinCount, 2)
		} else {
			smdCount++
		}
		if strings.Contains(fpUpper, "QFN") || strings.Contains(fpUpper, "BGA") ||
			strings.Contains(fpUpper, "LGA") || strings.Contains(fpUpper, "LQFP") {
			finePitchCount++
		}

		mpnKey := strings.TrimSpace(c.PartNumber)
		if mpnKey == "" {
			mpnKey = "UNSPECIFIED_" + strings.TrimSpace(c.Footprint)
		}
		b, ok := bomBuckets[mpnKey]
		if !ok {
			b = &bomBucket{
				partNum:   mpnKey,
				footprint: c.Footprint,
				value:     c.Value,
				ids:       []string{},
			}
			bomBuckets[mpnKey] = b
		}
		b.ids = append(b.ids, c.ID)
	}

	dualSided := hasFront && hasBack
	stencilNRE := 35.0
	if dualSided {
		stencilNRE = 70.0
	}
	feederNRE := 4.50 * float64(len(bomBuckets))
	assemblyNRE := stencilNRE + feederNRE

	smtUnit := (float64(smdCount)*0.035 + float64(finePitchCount)*0.35) * volFactor
	if dualSided {
		smtUnit *= 1.35
	}
	thtUnit := (float64(thtCount)*0.45 + float64(thtPins)*0.05) * volFactor
	assemblyUnit := (smtUnit + thtUnit) + assemblyNRE/float64(qty)

	// 3. BOM pricing + supply-chain risk.
	bomLines := make([]BOMCostLine, 0, len(bomBuckets))
	partRisks := []PartRisk{}
	singleSourceCount := 0
	bomUnitTotal := 0.0
	riskWeightedSum := 0.0

	for _, b := range bomBuckets {
		sort.Strings(b.ids)
		qtyPerUnit := len(b.ids)
		totalPartQty := qtyPerUnit * qty

		unitPrice := estimatePartUnitPrice(b.partNum, b.footprint, b.value, totalPartQty, cfg.CustomUnitPrices)
		extPrice := unitPrice * float64(totalPartQty)
		bomUnitTotal += unitPrice * float64(qtyPerUnit)

		bomLines = append(bomLines, BOMCostLine{
			PartNumber:   b.partNum,
			Footprint:    b.footprint,
			QtyPerUnit:   qtyPerUnit,
			TotalQty:     totalPartQty,
			UnitPriceUSD: roundCents(unitPrice),
			ExtPriceUSD:  roundCents(extPrice),
			PartIDs:      b.ids,
		})

		riskScore, singleSrc, reason := evaluatePartSupplyRisk(b.partNum, b.footprint, b.value)
		riskWeightedSum += float64(riskScore)
		if singleSrc {
			singleSourceCount++
		}
		if riskScore >= 55 {
			partRisks = append(partRisks, PartRisk{
				PartNumber:   b.partNum,
				PartIDs:      b.ids,
				RiskScore:    riskScore,
				SingleSource: singleSrc,
				Reason:       reason,
			})
		}
	}

	sort.Slice(bomLines, func(i, j int) bool {
		if bomLines[i].ExtPriceUSD != bomLines[j].ExtPriceUSD {
			return bomLines[i].ExtPriceUSD > bomLines[j].ExtPriceUSD
		}
		return bomLines[i].PartNumber < bomLines[j].PartNumber
	})
	sort.Slice(partRisks, func(i, j int) bool {
		if partRisks[i].RiskScore != partRisks[j].RiskScore {
			return partRisks[i].RiskScore > partRisks[j].RiskScore
		}
		return partRisks[i].PartNumber < partRisks[j].PartNumber
	})

	overallRisk := 0
	if len(bomBuckets) > 0 {
		overallRisk = int(math.Round(riskWeightedSum / float64(len(bomBuckets))))
		if singleSourceCount > 0 && overallRisk < 25 {
			overallRisk = 25
		}
		if overallRisk > 100 {
			overallRisk = 100
		}
	}

	totalUnit := barePCBUnit + assemblyUnit + bomUnitTotal
	totalExtended := totalUnit * float64(qty)

	return &CostEstimate{
		SystemID:         spec.ID,
		Currency:         cfg.Currency,
		Quantity:         qty,
		SetupNREUSD:      roundCents(pcbNRE*leadMult + assemblyNRE),
		BarePCBUnitUSD:   roundCents(barePCBUnit),
		AssemblyUnitUSD:  roundCents(assemblyUnit),
		BOMUnitUSD:       roundCents(bomUnitTotal),
		TotalUnitUSD:     roundCents(totalUnit),
		TotalExtendedUSD: roundCents(totalExtended),
		Breakdown: FabCostBreakdown{
			BoardAreaCM2:      roundCents(areaCM2),
			Layers:            layers,
			OuterCopperOz:     outerOz,
			InnerCopperOz:     innerOz,
			HDIDetected:       hdi,
			DualSidedAssembly: dualSided,
			SMDCount:          smdCount,
			THTCount:          thtCount,
			FinePitchICCount:  finePitchCount,
			PCBNREUSD:         roundCents(pcbNRE * leadMult),
			AssemblyNREUSD:    roundCents(assemblyNRE),
			PCBMaterialUnit:   roundCents(pcbMaterialUnit),
			FinishAdderUnit:   roundCents(finishAdder),
			HDIAdderUnit:      roundCents(hdiAdder),
			ImpedanceUnit:     roundCents(impAdder),
			CopperAdderUnit:   roundCents(copperAdder),
			SMTAssemblyUnit:   roundCents(smtUnit),
			THTAssemblyUnit:   roundCents(thtUnit),
		},
		BOMLines: bomLines,
		SupplyChain: SupplyChainRisk{
			OverallRiskScore:  overallRisk,
			SingleSourceCount: singleSourceCount,
			HighRiskParts:     partRisks,
		},
	}, nil
}

func normalizeFabOptions(opts FabOptions) FabOptions {
	def := DefaultFabOptions()
	if opts.SurfaceFinish == "" {
		opts.SurfaceFinish = def.SurfaceFinish
	}
	if opts.LeadTimeDays <= 0 {
		opts.LeadTimeDays = def.LeadTimeDays
	}
	if strings.TrimSpace(opts.Currency) == "" {
		opts.Currency = def.Currency
	}
	return opts
}

func surfaceFinishAdderPerCM2(finish SurfaceFinish) float64 {
	switch finish {
	case FinishHASL:
		return 0.002
	case FinishOSP:
		return 0.003
	case FinishLeadFreeHASL:
		return 0.004
	case FinishENIG:
		return 0.014
	case FinishENEPIG:
		return 0.024
	default:
		return 0.010
	}
}

func volumePriceFactor(qty int) float64 {
	if qty <= 1 {
		return 1.0
	}
	return 0.32 + 0.68/math.Pow(float64(qty), 0.22)
}

func estimatePartUnitPrice(
	partNum string,
	footprint string,
	value string,
	totalQty int,
	overrides map[string]float64,
) float64 {
	if overrides != nil {
		if p, ok := overrides[partNum]; ok && isFinite(p) && p >= 0 {
			return p
		}
	}
	combined := strings.ToUpper(partNum + " " + footprint + " " + value)
	base := 0.25
	switch {
	case strings.Contains(combined, "D38999"):
		base = 42.00
	case strings.Contains(combined, "STM32H7") || strings.Contains(combined, "MCU") || strings.Contains(combined, "FPGA"):
		base = 11.50
	case strings.Contains(combined, "ICM-") || strings.Contains(combined, "IMU"):
		base = 4.80
	case strings.Contains(combined, "LM5") || strings.Contains(combined, "BUCK") || strings.Contains(combined, "REG"):
		base = 3.40
	case strings.Contains(combined, "FET") || strings.Contains(combined, "MOSFET") || strings.Contains(combined, "IPT"):
		base = 2.10
	case strings.Contains(combined, "IND_") || strings.Contains(combined, "XAL"):
		base = 1.85
	case strings.Contains(combined, "JST") || strings.Contains(combined, "CONN"):
		base = 1.15
	case strings.Contains(combined, "1210") || strings.Contains(combined, "1206") || strings.Contains(combined, "UF"):
		base = 0.18
	case strings.Contains(combined, "0603") || strings.Contains(combined, "0402") || strings.Contains(combined, "0805"):
		base = 0.02
	}

	mult := 1.0
	switch {
	case totalQty >= 1000:
		mult = 0.58
	case totalQty >= 100:
		mult = 0.72
	case totalQty >= 10:
		mult = 0.86
	}
	return base * mult
}

func evaluatePartSupplyRisk(partNum, footprint, value string) (score int, singleSource bool, reason string) {
	combined := strings.ToUpper(partNum + " " + footprint + " " + value)
	switch {
	case strings.Contains(combined, "D38999"):
		return 78, true, "MIL-DTL-38999 aerospace circular connector with 16-26 week lead time"
	case strings.Contains(combined, "STM32") || strings.Contains(combined, "FPGA") || strings.Contains(combined, "MCU"):
		return 72, true, "Single-vendor proprietary microcontroller / programmable silicon"
	case strings.Contains(combined, "ICM-") || strings.Contains(combined, "IMU"):
		return 65, true, "Proprietary MEMS IMU footprint with limited pin-compatible second sources"
	case strings.Contains(combined, "LM5") || strings.Contains(combined, "BUCK"):
		return 55, true, "Single-source switching controller IC"
	case strings.Contains(combined, "JST"):
		return 40, false, "Specialty connector series; cross-mating alternatives exist"
	case strings.Contains(combined, "UNSPECIFIED"):
		return 85, true, "Missing manufacturer part number"
	default:
		return 15, false, "Commodity multi-source passive or discrete component"
	}
}

func roundCents(v float64) float64 {
	return math.Round(v*10000.0) / 10000.0
}
