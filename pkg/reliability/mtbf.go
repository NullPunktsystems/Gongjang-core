package reliability

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/thermal"
)

const (
	boltzmannEVK       = 8.617333262e-5 // Boltzmann constant [eV/K]
	refTempK           = 298.15         // 25 C reference temperature [K]
	kelvinOffset       = 273.15
	hoursPerYear       = 8760.0
	defaultDerateGapC  = 25.0 // MIL-STD-975 / aerospace junction derating margin [C]
	defaultMaxJunction = 125.0
)

// MTBFOptions configures AnalyzeMTBF.
type MTBFOptions struct {
	Environment       OperatingEnv `json:"environment"`
	AmbientC          float64      `json:"ambient_c"`
	QualityFactor     float64      `json:"quality_factor"`       // pi_Q (default 1.0 industrial, 0.5 MIL)
	DeratingMarginC   float64      `json:"derating_margin_c"`    // required Tj margin below MaxJunctionC (default 25C)
	CapRatedTempC     float64      `json:"cap_rated_temp_c"`     // default 105 C
	CapRatedLifeHours float64      `json:"cap_rated_life_hours"` // default 5000 h at rated temp
	TopRiskLimit      int          `json:"top_risk_limit"`       // default 5
}

// DefaultMTBFOptions returns standard Ground Benign reliability options.
func DefaultMTBFOptions() MTBFOptions {
	return MTBFOptions{
		Environment:       EnvGroundBenign,
		AmbientC:          25.0,
		QualityFactor:     1.0,
		DeratingMarginC:   defaultDerateGapC,
		CapRatedTempC:     105.0,
		CapRatedLifeHours: 5000.0,
		TopRiskLimit:      5,
	}
}

// ComponentReliability reports the MIL-HDBK-217F / Telcordia SR-332 failure rate
// breakdown for a single part.
type ComponentReliability struct {
	ID            string  `json:"id"`
	PartNumber    string  `json:"part_number"`
	Category      string  `json:"category"`
	JunctionTempC float64 `json:"junction_temp_c"`
	MaxJunctionC  float64 `json:"max_junction_c"`
	BaseFIT       float64 `json:"base_fit"`
	PiT           float64 `json:"pi_t"`
	PiE           float64 `json:"pi_e"`
	PiQ           float64 `json:"pi_q"`
	FIT           float64 `json:"fit"`
	SharePct      float64 `json:"share_pct"`
}

// CapacitorLifetime holds the Arrhenius 10C-rule endurance estimate for an
// electrolytic or polymer bulk capacitor.
type CapacitorLifetime struct {
	ID             string  `json:"id"`
	PartNumber     string  `json:"part_number"`
	OperatingTempC float64 `json:"operating_temp_c"`
	RatedTempC     float64 `json:"rated_temp_c"`
	RatedLifeHours float64 `json:"rated_life_hours"`
	EstimatedHours float64 `json:"estimated_hours"`
	EstimatedYears float64 `json:"estimated_years"`
	Meets5YearGoal bool    `json:"meets_5_year_goal"`
}

// DeratingViolation records a part that violates thermal or electrical
// derating rules.
type DeratingViolation struct {
	ID       string  `json:"id"`
	Rule     string  `json:"rule"`
	Actual   float64 `json:"actual"`
	Limit    float64 `json:"limit"`
	Unit     string  `json:"unit"`
	Severity string  `json:"severity"` // WARNING, CRITICAL
	Message  string  `json:"message"`
}

// MTBFReport summarizes assembly-level reliability, Arrhenius capacitor lifetime,
// top failure-rate contributors, and derating violations.
type MTBFReport struct {
	SystemID           string                 `json:"system_id"`
	Environment        OperatingEnv           `json:"environment"`
	AmbientC           float64                `json:"ambient_c"`
	TotalFIT           float64                `json:"total_fit"`
	MTBFHours          float64                `json:"mtbf_hours"`
	MTBFYears          float64                `json:"mtbf_years"`
	Components         []ComponentReliability `json:"components"`
	TopRiskComponents  []ComponentReliability `json:"top_risk_components"`
	CapacitorLifetimes []CapacitorLifetime    `json:"capacitor_lifetimes"`
	DeratingViolations []DeratingViolation    `json:"derating_violations"`
}

// AnalyzeMTBF computes MIL-HDBK-217F / Telcordia SR-332 system FIT, MTBF,
// Arrhenius capacitor lifetime, and thermal derating violations for sys.
// If field is nil, a steady-state thermal field is solved automatically.
func AnalyzeMTBF(
	sys *SystemSpec,
	field *thermal.ThermalField,
	opts MTBFOptions,
) (*MTBFReport, error) {
	if sys == nil {
		return nil, errors.New("reliability: nil system spec")
	}
	cfg, err := normalizeMTBFOptions(sys, opts)
	if err != nil {
		return nil, err
	}

	if field == nil {
		grid := synthesizeThermalGrid(sys, cfg.AmbientC)
		tOpts := thermal.DefaultSolveOptions()
		tOpts.AmbientC = cfg.AmbientC
		tOpts.ChassisTempC = cfg.AmbientC
		field, err = thermal.Solve(grid, tOpts)
		if err != nil {
			return nil, fmt.Errorf("solve thermal field for mtbf: %w", err)
		}
	}

	thermalByID := make(map[string]thermal.SourceThermalResult, len(field.Sources))
	for _, sr := range field.Sources {
		thermalByID[strings.ToUpper(strings.TrimSpace(sr.ID))] = sr
	}

	compResults := make([]ComponentReliability, 0, len(sys.Parts))
	capLifetimes := []CapacitorLifetime{}
	violations := []DeratingViolation{}
	totalFIT := 0.0

	for _, c := range sys.Parts {
		category, baseFIT, eaEV := classifyPartReliability(c)
		tjC := cfg.AmbientC + c.PowerW*15.0
		maxJC := c.MaxJunctionC
		if maxJC <= 0 {
			maxJC = defaultMaxJunction
		}
		if tr, ok := thermalByID[strings.ToUpper(strings.TrimSpace(c.ID))]; ok {
			tjC = tr.JunctionTempC
			if tr.MaxJunctionC > 0 {
				maxJC = tr.MaxJunctionC
			}
		} else if boardT, ok := field.ProbeTempC(c.XMM, c.YMM); ok {
			rjb := c.ThermalRjbCW
			if rjb <= 0 {
				rjb = 12.0
			}
			tjC = boardT + c.PowerW*rjb
		}

		if tjC < cfg.AmbientC {
			tjC = cfg.AmbientC
		}

		piT := arrheniusPiT(tjC, eaEV)
		piE := environmentPiE(cfg.Environment, category)
		piQ := cfg.QualityFactor
		fit := baseFIT * piT * piE * piQ
		if c.WeibullBeta > 0 && c.WeibullEtaHours > 0 {
			meanH := WeibullMeanLife(c.WeibullBeta, c.WeibullEtaHours)
			if meanH > 0 {
				weibullFIT := (1e9 / meanH) * piT * piE * piQ
				if weibullFIT > fit {
					fit = weibullFIT
				}
			}
		}
		if !isFinite(fit) || fit <= 0 {
			fit = baseFIT
		}
		totalFIT += fit

		compResults = append(compResults, ComponentReliability{
			ID:            c.ID,
			PartNumber:    c.PartNumber,
			Category:      category,
			JunctionTempC: tjC,
			MaxJunctionC:  maxJC,
			BaseFIT:       baseFIT,
			PiT:           piT,
			PiE:           piE,
			PiQ:           piQ,
			FIT:           fit,
		})

		deratedLimitC := maxJC - cfg.DeratingMarginC
		if tjC > maxJC {
			violations = append(violations, DeratingViolation{
				ID:       c.ID,
				Rule:     "JUNCTION_MAX_EXCEEDED",
				Actual:   tjC,
				Limit:    maxJC,
				Unit:     "C",
				Severity: "CRITICAL",
				Message:  fmt.Sprintf("%s Tj %.1fC exceeds absolute max %.1fC", c.ID, tjC, maxJC),
			})
		} else if tjC > deratedLimitC {
			violations = append(violations, DeratingViolation{
				ID:       c.ID,
				Rule:     "JUNCTION_DERATING_MARGIN",
				Actual:   tjC,
				Limit:    deratedLimitC,
				Unit:     "C",
				Severity: "WARNING",
				Message:  fmt.Sprintf("%s Tj %.1fC exceeds derated limit %.1fC (margin %.0fC)", c.ID, tjC, deratedLimitC, cfg.DeratingMarginC),
			})
		}

		if isBulkCapacitor(c, category) {
			opTempC := tjC
			estHours := cfg.CapRatedLifeHours * math.Pow(2.0, (cfg.CapRatedTempC-opTempC)/10.0)
			if estHours > 1e7 {
				estHours = 1e7
			}
			estYears := estHours / hoursPerYear
			capLifetimes = append(capLifetimes, CapacitorLifetime{
				ID:             c.ID,
				PartNumber:     c.PartNumber,
				OperatingTempC: opTempC,
				RatedTempC:     cfg.CapRatedTempC,
				RatedLifeHours: cfg.CapRatedLifeHours,
				EstimatedHours: estHours,
				EstimatedYears: estYears,
				Meets5YearGoal: estYears >= 5.0,
			})
			if opTempC > cfg.CapRatedTempC-15.0 {
				violations = append(violations, DeratingViolation{
					ID:       c.ID,
					Rule:     "CAPACITOR_TEMP_DERATING",
					Actual:   opTempC,
					Limit:    cfg.CapRatedTempC - 15.0,
					Unit:     "C",
					Severity: "WARNING",
					Message:  fmt.Sprintf("%s capacitor operating at %.1fC reduces Arrhenius life to %.1f years", c.ID, opTempC, estYears),
				})
			}
		}
	}

	if totalFIT == 0 {
		totalFIT = 5.0 * environmentPiE(cfg.Environment, "SUBSTRATE")
	} else {
		totalFIT += 2.5 * float64(max(sys.LayerCount, 2)) * environmentPiE(cfg.Environment, "SUBSTRATE")
	}

	for i := range compResults {
		compResults[i].SharePct = (compResults[i].FIT / totalFIT) * 100.0
	}

	topRisk := make([]ComponentReliability, len(compResults))
	copy(topRisk, compResults)
	sort.Slice(topRisk, func(i, j int) bool {
		if topRisk[i].FIT != topRisk[j].FIT {
			return topRisk[i].FIT > topRisk[j].FIT
		}
		return topRisk[i].ID < topRisk[j].ID
	})
	if len(topRisk) > cfg.TopRiskLimit {
		topRisk = topRisk[:cfg.TopRiskLimit]
	}

	mtbfHours := 1e9 / totalFIT
	return &MTBFReport{
		SystemID:           sys.ID,
		Environment:        cfg.Environment,
		AmbientC:           cfg.AmbientC,
		TotalFIT:           totalFIT,
		MTBFHours:          mtbfHours,
		MTBFYears:          mtbfHours / hoursPerYear,
		Components:         compResults,
		TopRiskComponents:  topRisk,
		CapacitorLifetimes: capLifetimes,
		DeratingViolations: violations,
	}, nil
}

func normalizeMTBFOptions(sys *SystemSpec, opts MTBFOptions) (MTBFOptions, error) {
	def := DefaultMTBFOptions()
	if opts.Environment == "" {
		opts.Environment = def.Environment
	}
	switch opts.Environment {
	case EnvGroundBenign, EnvGroundMobile, EnvNavalSheltered, EnvAirborneInhabited, EnvAirborneUninhabited, EnvSpaceFlight:
	default:
		return opts, fmt.Errorf("reliability: unsupported environment %q", opts.Environment)
	}
	if opts.AmbientC == 0 {
		if sys.AmbientC != 0 {
			opts.AmbientC = sys.AmbientC
		} else {
			opts.AmbientC = def.AmbientC
		}
	}
	if !isFinite(opts.AmbientC) || opts.AmbientC < -65 || opts.AmbientC > 200 {
		return opts, fmt.Errorf("reliability: ambient_c %.2f out of range [-65, 200]", opts.AmbientC)
	}
	if opts.QualityFactor <= 0 {
		opts.QualityFactor = def.QualityFactor
	}
	if opts.DeratingMarginC <= 0 {
		opts.DeratingMarginC = def.DeratingMarginC
	}
	if opts.CapRatedTempC <= 0 {
		opts.CapRatedTempC = def.CapRatedTempC
	}
	if opts.CapRatedLifeHours <= 0 {
		opts.CapRatedLifeHours = def.CapRatedLifeHours
	}
	if opts.TopRiskLimit <= 0 {
		opts.TopRiskLimit = def.TopRiskLimit
	}
	return opts, nil
}

func classifyPartReliability(c PartRecord) (string, float64, float64) {
	if cat := strings.ToUpper(strings.TrimSpace(c.Category)); cat != "" {
		switch cat {
		case "POWER_IC":
			return cat, 32.0, 0.65
		case "DIGITAL_IC":
			return cat, 45.0, 0.70
		case "MEMS_SENSOR":
			return cat, 24.0, 0.55
		case "POWER_MOSFET":
			return cat, 28.0, 0.70
		case "CAP_ELECTROLYTIC":
			return cat, 22.0, 0.55
		case "CONNECTOR":
			return cat, 14.0, 0.30
		}
	}

	ref := strings.ToUpper(strings.TrimSpace(c.ID))
	val := strings.ToUpper(c.Value + " " + c.PartNumber + " " + c.Footprint)

	switch {
	case strings.HasPrefix(ref, "U"):
		if strings.Contains(val, "BUCK") || strings.Contains(val, "LDO") || strings.Contains(val, "REG") || strings.Contains(val, "LM5") {
			return "POWER_IC", 32.0, 0.65
		}
		if strings.Contains(val, "IMU") || strings.Contains(val, "MEMS") || strings.Contains(val, "ICM-") {
			return "MEMS_SENSOR", 24.0, 0.55
		}
		return "DIGITAL_IC", 45.0, 0.70
	case strings.HasPrefix(ref, "Q"):
		return "POWER_MOSFET", 28.0, 0.70
	case strings.HasPrefix(ref, "D"):
		return "DIODE", 12.0, 0.60
	case strings.HasPrefix(ref, "L"):
		return "INDUCTOR", 8.0, 0.40
	case strings.HasPrefix(ref, "C"):
		if strings.Contains(val, "ELEC") || strings.Contains(val, "POLY") || strings.Contains(val, "TANT") || strings.Contains(val, "ALUM") || strings.Contains(val, "UF") && c.HeightZMM >= 4.0 {
			return "CAP_ELECTROLYTIC", 22.0, 0.55
		}
		return "CAP_CERAMIC", 4.5, 0.35
	case strings.HasPrefix(ref, "R"):
		return "RESISTOR", 2.0, 0.25
	case strings.HasPrefix(ref, "J"):
		return "CONNECTOR", 14.0, 0.30
	case strings.HasPrefix(ref, "F"):
		return "FUSE", 10.0, 0.35
	default:
		return "DISCRETE", 10.0, 0.45
	}
}

func isBulkCapacitor(c PartRecord, category string) bool {
	if category == "CAP_ELECTROLYTIC" {
		return true
	}
	if !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(c.ID)), "C") {
		return false
	}
	combined := strings.ToUpper(c.Value + " " + c.PartNumber)
	return strings.Contains(combined, "ELEC") || strings.Contains(combined, "POLY") ||
		strings.Contains(combined, "UF") && c.HeightZMM >= 2.4
}

func arrheniusPiT(tjC, eaEV float64) float64 {
	tjK := tjC + kelvinOffset
	if tjK < 150.0 {
		tjK = 150.0
	}
	exponent := (eaEV / boltzmannEVK) * (1.0/refTempK - 1.0/tjK)
	if exponent > 20.0 {
		exponent = 20.0
	}
	if exponent < -10.0 {
		exponent = -10.0
	}
	return math.Exp(exponent)
}

func environmentPiE(env OperatingEnv, category string) float64 {
	var base float64
	switch env {
	case EnvGroundBenign:
		base = 1.0
	case EnvGroundMobile:
		base = 4.0
	case EnvNavalSheltered:
		base = 4.5
	case EnvAirborneInhabited:
		base = 5.5
	case EnvAirborneUninhabited:
		base = 12.0
	case EnvSpaceFlight:
		base = 0.75
	default:
		base = 1.0
	}
	if category == "CONNECTOR" && env != EnvGroundBenign {
		base *= 1.25
	}
	return base
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
