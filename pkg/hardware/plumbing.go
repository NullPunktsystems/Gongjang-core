package hardware

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/materials"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

const (
	inletMassFluxKgSM2     = 310.0
	exhaustClearanceLimitM = 1.2
	fuelLineFlowVelMS      = 3.5

	plumeAmbientTempK      = 300.0
	plumeDryExitTempK      = 1050.0
	plumeABExitTempK       = 1950.0
	plumeHalfAngleDeg      = 7.5
	plumeShroudGapLimitM   = 0.12
	plumeHardwareTempLimK  = 500.0
	plumeHardwareMeltTempK = 750.0
)

// AirTunnelRoute describes the air-breathing intake duct connection and
// MIL-E-5008B pressure recovery for a single non-electric engine.
type AirTunnelRoute struct {
	EngineID         string        `json:"engine_id"`
	IntakeID         string        `json:"intake_id,omitempty"`
	Connected        bool          `json:"connected"`
	ExternalPod      bool          `json:"external_pod,omitempty"`
	CaptureAreaM2    float64       `json:"capture_area_m2"`
	RequiredAreaM2   float64       `json:"required_area_m2"`
	AreaRatio        float64       `json:"area_ratio"`
	DuctBendDeg      float64       `json:"duct_bend_deg"`
	DuctLengthM      float64       `json:"duct_length_m"`
	InletRecoveryEta float64       `json:"inlet_recovery_eta"`
	ThrustScale      float64       `json:"thrust_scale"`
	TSFCFactor       float64       `json:"tsfc_factor"`
	Waypoints        []math3d.Vec3 `json:"waypoints,omitempty"`
}

// ExhaustPlumeHazard describes a thermal impingement or shroud-seal hazard
// along a jet engine's direct aft exhaust heatbeam path.
type ExhaustPlumeHazard struct {
	EngineID       string      `json:"engine_id"`
	Kind           string      `json:"kind"` // "shroud_gap", "airframe_wing", "airframe_body", "hardware_item"
	TargetID       string      `json:"target_id"`
	TargetKind     string      `json:"target_kind"`
	ImpingementX   float64     `json:"impingement_x_m"`
	ImpingementCAD math3d.Vec3 `json:"impingement_cad_m"`
	PlumeTempK     float64     `json:"plume_temp_k"`
	MaterialLimitK float64     `json:"material_limit_k"`
	MaterialMeltK  float64     `json:"material_melt_k"`
	MeltsMetal     bool        `json:"melts_metal"`
	GapM           float64     `json:"gap_m,omitempty"`
	FixHint        string      `json:"fix_hint"`
}

// ExhaustRoute describes the exhaust exit path, tailpipe clearance, and thermal
// plume cone for a non-electric engine.
type ExhaustRoute struct {
	EngineID          string               `json:"engine_id"`
	ExhaustID         string               `json:"exhaust_id,omitempty"`
	IsJetEngine       bool                 `json:"is_jet_engine"`
	Unobstructed      bool                 `json:"unobstructed"`
	ExternalPod       bool                 `json:"external_pod,omitempty"`
	ExitClearanceM    float64              `json:"exit_clearance_m"`
	ShroudGapM        float64              `json:"shroud_gap_m,omitempty"`
	PlumeOriginCAD    math3d.Vec3          `json:"plume_origin_cad_m,omitempty"`
	PlumeExitRadiusM  float64              `json:"plume_exit_radius_m,omitempty"`
	PlumePeakTempK    float64              `json:"plume_peak_temp_k,omitempty"`
	PlumeHalfAngleDeg float64              `json:"plume_half_angle_deg,omitempty"`
	PlumeLengthM      float64              `json:"plume_length_m,omitempty"`
	PlumeHazards      []ExhaustPlumeHazard `json:"plume_hazards,omitempty"`
	Waypoints         []math3d.Vec3        `json:"waypoints,omitempty"`
}

// FuelPipeRoute describes an auto-routed 3D fuel/coolant/fluid transfer line.
type FuelPipeRoute struct {
	FromID      string        `json:"from_id"`
	ToID        string        `json:"to_id"`
	Waypoints   []math3d.Vec3 `json:"waypoints"`
	LengthM     float64       `json:"length_m"`
	PipeODmm    float64       `json:"pipe_od_mm"`
	MaxFlowLMin float64       `json:"max_flow_l_min"`
}

// PropulsionPlumbingReport summarizes engine air-intake tunnels, exhaust exit
// clearance, thermal plume impingement hazards, 3D fuel pipe routes, and
// coupled inlet pressure recovery.
type PropulsionPlumbingReport struct {
	Mach                 float64              `json:"mach"`
	EngineCount          int                  `json:"engine_count"`
	AirBreathingCount    int                  `json:"air_breathing_count"`
	FuelTankCount        int                  `json:"fuel_tank_count"`
	TotalFuelCapacityKg  float64              `json:"total_fuel_capacity_kg"`
	AirTunnels           []AirTunnelRoute     `json:"air_tunnels"`
	Exhausts             []ExhaustRoute       `json:"exhausts"`
	PlumeHazards         []ExhaustPlumeHazard `json:"plume_hazards"`
	FuelPipes            []FuelPipeRoute      `json:"fuel_pipes"`
	InletRecoveryEta     float64              `json:"inlet_recovery_eta"`
	InstalledThrustScale float64              `json:"installed_thrust_scale"`
	TSFCFactor           float64              `json:"tsfc_factor"`
	Summary              []string             `json:"summary"`
}

// ComputePropulsionPlumbing matches every non-electric engine against installed
// intake tunnels and exhaust shrouds, computes MIL-E-5008B inlet pressure
// recovery with bend and capture-area losses, and auto-routes 3D fuel pipes.
func ComputePropulsionPlumbing(env *Envelope, layout *HardwareLayout, mach float64) PropulsionPlumbingReport {
	if !isFinite(mach) || mach < 0 {
		mach = 0
	}
	rep := PropulsionPlumbingReport{
		Mach:                 mach,
		AirTunnels:           []AirTunnelRoute{},
		Exhausts:             []ExhaustRoute{},
		PlumeHazards:         []ExhaustPlumeHazard{},
		FuelPipes:            []FuelPipeRoute{},
		InletRecoveryEta:     1.0,
		InstalledThrustScale: 1.0,
		TSFCFactor:           1.0,
		Summary:              []string{},
	}
	if layout == nil || len(layout.Items) == 0 {
		return rep
	}

	_, _, fuseXMax, _, hasFuse := primaryBodyBounds(env)

	var engines, intakes, exhausts, tanks []HardwareItem
	manifoldODmm := 0.0

	for _, it := range layout.Items {
		switch it.Category {
		case CategoryEngine:
			rep.EngineCount += it.InstanceCount()
			if !isElectricEngine(it) {
				engines = append(engines, it)
				rep.AirBreathingCount += it.InstanceCount()
			}
		case CategoryInletNozzle:
			if isExhaustItem(it) {
				exhausts = append(exhausts, it)
			} else {
				intakes = append(intakes, it)
			}
		case CategoryFuel:
			if isFinite(it.FuelCapacityKg) && it.FuelCapacityKg > 0 {
				tanks = append(tanks, it)
				rep.FuelTankCount += it.InstanceCount()
				rep.TotalFuelCapacityKg += it.FuelCapacityKg * float64(it.InstanceCount())
			}
			if e, ok := Lookup(it.CatalogID); ok && e.PipeODmm > manifoldODmm {
				manifoldODmm = e.PipeODmm
			}
		}
	}

	if len(engines) == 0 {
		return rep
	}

	etaMIL := milE5008BRecovery(mach)

	internalEngines := 0
	totalThrustKN := 0.0
	for _, eng := range engines {
		cnt := eng.InstanceCount()
		totalThrustKN += sanitizeNonNeg(eng.ThrustSLkN) * float64(cnt)
		if eng.Mount != MountExternal {
			internalEngines += cnt
		}
	}

	totalIntakeArea := 0.0
	weightedBend := 0.0
	for _, in := range intakes {
		area, bend, _ := intakeDuctSpecs(in)
		cnt := float64(in.InstanceCount())
		totalIntakeArea += area * cnt
		weightedBend += bend * area * cnt
	}
	avgBendDeg := 0.0
	if totalIntakeArea > 1e-9 {
		avgBendDeg = weightedBend / totalIntakeArea
	}

	var sumWeight, sumEta, sumThrustScale, sumTSFC float64
	for _, eng := range engines {
		engCnt := eng.InstanceCount()
		reqArea := requiredEngineCaptureArea(eng)
		weight := math.Max(sanitizeNonNeg(eng.ThrustSLkN), 1.0) * float64(engCnt)

		tunnel := evaluateAirTunnel(eng, intakes, internalEngines, totalIntakeArea, avgBendDeg, reqArea, etaMIL)
		rep.AirTunnels = append(rep.AirTunnels, tunnel)

		sumWeight += weight
		sumEta += tunnel.InletRecoveryEta * weight
		sumThrustScale += tunnel.ThrustScale * weight
		sumTSFC += tunnel.TSFCFactor * weight

		ex := evaluateExhaustRoute(env, layout, eng, exhausts, fuseXMax, hasFuse)
		rep.Exhausts = append(rep.Exhausts, ex)
		if len(ex.PlumeHazards) > 0 {
			rep.PlumeHazards = append(rep.PlumeHazards, ex.PlumeHazards...)
		}
	}

	if sumWeight > 0 {
		rep.InletRecoveryEta = sumEta / sumWeight
		rep.InstalledThrustScale = clampFloat(sumThrustScale/sumWeight, 0.55, 1.02)
		rep.TSFCFactor = clampFloat(sumTSFC/sumWeight, 0.98, 1.45)
	}

	pipeOD := resolveFuelPipeODmm(manifoldODmm, totalThrustKN)
	maxFlowLMin := fuelPipeMaxFlowLMin(pipeOD)
	for _, tank := range tanks {
		tankCenters := tank.InstanceCenters()
		for ti, pTank := range tankCenters {
			fromID := instanceLabel(tank.ID, ti, len(tankCenters))
			for _, eng := range engines {
				engCenters := eng.InstanceCenters()
				for ei, pEng := range engCenters {
					toID := instanceLabel(eng.ID, ei, len(engCenters))
					rep.FuelPipes = append(rep.FuelPipes, buildFuelPipeRoute(fromID, toID, pTank, pEng, pipeOD, maxFlowLMin))
				}
			}
		}
	}

	rep.Summary = []string{
		fmt.Sprintf("Inlet Recovery (M=%.2f): eta_R=%.3f, ThrustScale=%.3f, TSFC=%.3fx",
			mach, rep.InletRecoveryEta, rep.InstalledThrustScale, rep.TSFCFactor),
		fmt.Sprintf("Plumbing: %d air-breathing engine(s), %d intake duct(s), %d fuel tank(s) (%.0f kg), %d fuel line(s) (OD %.0f mm)",
			rep.AirBreathingCount, len(intakes), rep.FuelTankCount, rep.TotalFuelCapacityKg, len(rep.FuelPipes), pipeOD),
	}
	return rep
}

func evaluateAirTunnel(
	eng HardwareItem,
	intakes []HardwareItem,
	internalEngines int,
	totalIntakeArea, avgBendDeg, reqArea, etaMIL float64,
) AirTunnelRoute {
	if eng.Mount == MountExternal {
		eta := clampFloat(etaMIL*0.985, 0.50, 1.0)
		thrustScale := clampFloat(1.0-1.35*(1.0-eta), 0.55, 1.02)
		tsfc := clampFloat(1.0+0.85*(1.0-eta), 0.98, 1.45)
		inletFace := math3d.Vec3{X: eng.PositionCAD.X - 0.5*math.Abs(eng.LengthM), Y: eng.PositionCAD.Y, Z: eng.PositionCAD.Z}
		return AirTunnelRoute{
			EngineID: eng.ID, Connected: true, ExternalPod: true,
			CaptureAreaM2: reqArea, RequiredAreaM2: reqArea, AreaRatio: 1.0,
			DuctLengthM: 0.25 * math.Abs(eng.LengthM),
			InletRecoveryEta: eta, ThrustScale: thrustScale, TSFCFactor: tsfc,
			Waypoints: []math3d.Vec3{inletFace, eng.PositionCAD},
		}
	}

	if len(intakes) == 0 {
		return AirTunnelRoute{
			EngineID: eng.ID, Connected: false, RequiredAreaM2: reqArea,
			InletRecoveryEta: 0.55, ThrustScale: 0.55, TSFCFactor: 1.45,
		}
	}

	best := nearestItem(eng.PositionCAD, intakes)
	_, bestBend, bestLen := intakeDuctSpecs(best)

	denom := math.Max(float64(internalEngines), 1.0)
	availArea := totalIntakeArea / denom
	bendDeg := bestBend
	if avgBendDeg > 0 && len(intakes) > 1 {
		bendDeg = avgBendDeg
	}

	areaRatio := 1.0
	if reqArea > 1e-6 {
		areaRatio = availArea / reqArea
	}

	bendLoss := clampFloat(1.0-0.0022*bendDeg, 0.65, 1.0)
	areaFactor := 1.0
	if areaRatio < 1.0 {
		areaFactor = 0.55 + 0.45*areaRatio
	}
	eta := clampFloat(etaMIL*bendLoss*areaFactor, 0.50, 1.0)

	ramBonus := 0.0
	if areaRatio > 1.0 && eta > 0.90 {
		ramBonus = math.Min(0.02, 0.02*(areaRatio-1.0))
	}
	thrustScale := clampFloat(1.0-1.35*(1.0-eta)+ramBonus, 0.55, 1.02)
	tsfc := clampFloat(1.0+0.85*(1.0-eta)-0.5*ramBonus, 0.98, 1.45)

	inletEntry := math3d.Vec3{X: best.PositionCAD.X - 0.5*math.Abs(best.LengthM), Y: best.PositionCAD.Y, Z: best.PositionCAD.Z}
	engFace := math3d.Vec3{X: eng.PositionCAD.X - 0.5*math.Abs(eng.LengthM), Y: eng.PositionCAD.Y, Z: eng.PositionCAD.Z}

	return AirTunnelRoute{
		EngineID: eng.ID, IntakeID: best.ID, Connected: true,
		CaptureAreaM2: availArea, RequiredAreaM2: reqArea, AreaRatio: areaRatio,
		DuctBendDeg: bendDeg, DuctLengthM: bestLen,
		InletRecoveryEta: eta, ThrustScale: thrustScale, TSFCFactor: tsfc,
		Waypoints: []math3d.Vec3{inletEntry, best.PositionCAD, engFace},
	}
}

func evaluateExhaustRoute(
	env *Envelope,
	layout *HardwareLayout,
	eng HardwareItem,
	exhausts []HardwareItem,
	fuseXMax float64,
	hasFuse bool,
) ExhaustRoute {
	isJet := isJetEngine(eng)
	engAft := math3d.Vec3{X: eng.PositionCAD.X + 0.5*math.Abs(eng.LengthM), Y: eng.PositionCAD.Y, Z: eng.PositionCAD.Z}

	var route ExhaustRoute
	if eng.Mount == MountExternal {
		route = ExhaustRoute{
			EngineID: eng.ID, IsJetEngine: isJet, Unobstructed: true, ExternalPod: true,
			Waypoints: []math3d.Vec3{eng.PositionCAD, engAft},
		}
	} else {
		clearance := 0.0
		if hasFuse {
			clearance = sanitizeNonNeg(fuseXMax - engAft.X)
		}
		if len(exhausts) > 0 {
			best := nearestItem(engAft, exhausts)
			exExit := math3d.Vec3{X: best.PositionCAD.X + 0.5*math.Abs(best.LengthM), Y: best.PositionCAD.Y, Z: best.PositionCAD.Z}
			route = ExhaustRoute{
				EngineID: eng.ID, ExhaustID: best.ID, IsJetEngine: isJet,
				Unobstructed: true, ExitClearanceM: clearance,
				Waypoints: []math3d.Vec3{engAft, best.PositionCAD, exExit},
			}
		} else {
			route = ExhaustRoute{
				EngineID: eng.ID, IsJetEngine: isJet,
				Unobstructed: !hasFuse || clearance <= exhaustClearanceLimitM, ExitClearanceM: clearance,
				Waypoints: []math3d.Vec3{eng.PositionCAD, engAft},
			}
		}
	}

	if isJet {
		evaluateExhaustPlume(env, layout, eng, exhausts, &route)
	}
	return route
}

func isAfterburningEngine(eng HardwareItem) bool {
	if e, ok := Lookup(eng.CatalogID); ok && e.ABThrustKN > e.DryThrustKN+1e-3 {
		return true
	}
	s := strings.ToLower(eng.CatalogID + " " + eng.ID + " " + eng.Name)
	for _, tok := range []string{"afterburn", "_ab", " ab", "m88", "f135", "f110", "f119", "f414", "ej200", "al31", "rd33"} {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func resolveEnvelopeMaterialTemps(env *Envelope) (serviceK, meltK float64, label string) {
	serviceK, meltK, label = 475.0, 750.0, "Al-7075"
	if env == nil {
		return serviceK, meltK, label
	}
	raw := strings.TrimSpace(env.MaterialSpec)
	if raw == "" {
		return serviceK, meltK, label
	}
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "inconel") || strings.Contains(low, "718") || strings.Contains(low, "nickel"):
		return 1050.0, 1533.0, "Inconel-718"
	case strings.Contains(low, "ti-6al-4v") || strings.Contains(low, "ti6al4v") || strings.Contains(low, "titanium") || strings.Contains(low, "4911"):
		return 870.0, 1877.0, "Ti-6Al-4V"
	case strings.Contains(low, "cfrp") || strings.Contains(low, "carbon") || strings.Contains(low, "composite") || strings.Contains(low, "graphite"):
		return 450.0, 610.0, "CFRP"
	case strings.Contains(low, "steel") || strings.Contains(low, "17-4"):
		return 750.0, 1670.0, "Steel"
	case strings.Contains(low, "7075") || strings.Contains(low, "2024") || strings.Contains(low, "6061") || strings.Contains(low, "alum") || strings.Contains(low, "4045"):
		return 475.0, 750.0, "Al-7075"
	}
	if mat, ok := materials.Lookup(low); ok && isFinite(mat.MaxTempK) && mat.MaxTempK > 300 {
		return mat.MaxTempK, mat.MaxTempK * 1.55, mat.Name
	}
	return serviceK, meltK, label
}

func plumeTempAt(exitTempK, diameterM, r0, tanHalf, dx, radialR float64) float64 {
	if dx < 0 || diameterM <= 1e-6 {
		return plumeAmbientTempK
	}
	rCone := r0 + dx*tanHalf
	if rCone <= 1e-6 || radialR > rCone {
		return plumeAmbientTempK
	}
	tCore := plumeAmbientTempK + (exitTempK-plumeAmbientTempK)/(1.0+0.22*dx/diameterM)
	ratio := radialR / rCone
	return plumeAmbientTempK + (tCore-plumeAmbientTempK)*math.Exp(-1.8*ratio*ratio)
}

func evaluateExhaustPlume(env *Envelope, layout *HardwareLayout, eng HardwareItem, exhausts []HardwareItem, route *ExhaustRoute) {
	diam := math.Max(0.15, math.Min(math.Abs(eng.WidthM), math.Abs(eng.HeightM)))
	r0 := 0.42 * diam
	tanHalf := math.Tan(plumeHalfAngleDeg * math.Pi / 180.0)
	plumeLen := math.Max(4.5, 6.5*diam)

	exitTempK := plumeDryExitTempK
	if isAfterburningEngine(eng) {
		exitTempK = plumeABExitTempK
	}
	serviceK, meltK, matLabel := resolveEnvelopeMaterialTemps(env)

	engBoxes := eng.InstanceBBoxes()
	engCenters := eng.InstanceCenters()
	if len(engBoxes) == 0 {
		return
	}

	route.PlumeOriginCAD = math3d.Vec3{X: engBoxes[0].Max.X, Y: engCenters[0].Y, Z: engCenters[0].Z}
	route.PlumeExitRadiusM = r0
	route.PlumePeakTempK = exitTempK
	route.PlumeHalfAngleDeg = plumeHalfAngleDeg
	route.PlumeLengthM = plumeLen

	for ei, engBB := range engBoxes {
		engC := engCenters[ei]
		engLabel := instanceLabel(eng.ID, ei, len(engBoxes))
		xExit := engBB.Max.X
		y0, z0 := engC.Y, engC.Z
		freePlumeX := xExit

		matchedShroudID, matchedShroudBB, hasShroud := matchEngineShroud(engBB, engC, diam, exhausts)
		if hasShroud {
			gap := matchedShroudBB.Min.X - engBB.Max.X
			if gap > route.ShroudGapM {
				route.ShroudGapM = sanitizeNonNeg(gap)
			}
			if gap > plumeShroudGapLimitM {
				route.PlumeHazards = append(route.PlumeHazards, ExhaustPlumeHazard{
					EngineID: engLabel, Kind: "shroud_gap", TargetID: matchedShroudID, TargetKind: "shroud",
					ImpingementX: xExit, ImpingementCAD: math3d.Vec3{X: xExit, Y: y0, Z: z0},
					PlumeTempK: exitTempK, MaterialLimitK: serviceK, MaterialMeltK: meltK, GapM: gap,
					FixHint: fmt.Sprintf("%.0f mm gap between %s nozzle and %s leaks %.0f K gas into bay; mate %s directly into engine (shift forward %.1f cm)",
						gap*1000.0, engLabel, matchedShroudID, exitTempK, matchedShroudID, gap*100.0),
				})
			}
			if matchedShroudBB.Max.X > freePlumeX {
				freePlumeX = matchedShroudBB.Max.X
			}
		}

		if env != nil && eng.Mount != MountExternal {
			for _, b := range env.Bodies {
				if len(b.Sections) < 2 || !pointInsideBody(b, engC, -0.05) {
					continue
				}
				fMinX := b.OriginCAD.X + b.Sections[0].StationX
				fMaxX := b.OriginCAD.X + b.Sections[len(b.Sections)-1].StationX
				if fMaxX < fMinX {
					fMaxX = fMinX
				}
				if (b.OpenAft || fMaxX-freePlumeX <= 1.5) && fMaxX > freePlumeX {
					freePlumeX = fMaxX
				}
			}
		}

		if env != nil {
			for _, ws := range env.Wings {
				if h, ok := checkSurfacePlumeImpingement(ws, engLabel, freePlumeX, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK, serviceK, meltK, matLabel); ok {
					route.PlumeHazards = append(route.PlumeHazards, h)
				}
			}
			for _, b := range env.Bodies {
				if h, ok := checkBodyPlumeImpingement(b, engLabel, engC, freePlumeX, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK, serviceK, meltK, matLabel); ok {
					route.PlumeHazards = append(route.PlumeHazards, h)
				}
			}
		}

		if layout != nil {
			for _, other := range layout.Items {
				if other.ID == eng.ID || isExhaustItem(other) {
					continue
				}
				for oi, otherBB := range other.InstanceBBoxes() {
					targetID := instanceLabel(other.ID, oi, other.InstanceCount())
					if h, ok := checkHardwarePlumeImpingement(other, targetID, otherBB, engLabel, freePlumeX, y0, z0, diam, r0, tanHalf, plumeLen, exitTempK); ok {
						route.PlumeHazards = append(route.PlumeHazards, h)
					}
				}
			}
		}
	}
}

func matchEngineShroud(engBB math3d.BBox3, engC math3d.Vec3, diam float64, exhausts []HardwareItem) (string, math3d.BBox3, bool) {
	if len(exhausts) == 0 {
		return "", math3d.BBox3{}, false
	}
	maxLatTol := math.Max(0.75, diam*0.9)
	bestDist := math.Inf(1)
	var bestID string
	var bestBB math3d.BBox3
	found := false
	for _, ex := range exhausts {
		exBoxes := ex.InstanceBBoxes()
		exCenters := ex.InstanceCenters()
		for i, exBB := range exBoxes {
			exC := exCenters[i]
			if exBB.Max.X <= engC.X {
				continue
			}
			latDist := math.Hypot(exC.Y-engC.Y, exC.Z-engC.Z)
			if latDist > maxLatTol {
				continue
			}
			score := math.Abs(exBB.Min.X-engBB.Max.X) + latDist
			if score < bestDist {
				bestDist = score
				bestID = instanceLabel(ex.ID, i, len(exBoxes))
				bestBB = exBB
				found = true
			}
		}
	}
	return bestID, bestBB, found
}

type plumeWingStrip struct {
	le0, le1 math3d.Vec3
	c0, c1   float64
	ht0, ht1 float64
	ny, nz   float64
}

func plumeSurfaceStrips(w SurfaceEnvelope) []plumeWingStrip {
	if len(w.Sections) < 2 {
		return nil
	}
	n := len(w.Sections)
	dih := make([]float64, n)
	allZero := true
	for i, sec := range w.Sections {
		dih[i] = sec.Dihedral
		if math.Abs(sec.Dihedral) >= 1e-9 {
			allZero = false
		}
	}
	role := strings.ToLower(strings.TrimSpace(w.Role))
	if allZero {
		if role == "vstab" || (role == "vtail" && !w.Symmetric) {
			for i := range dih {
				dih[i] = math.Pi * 0.5
			}
		} else if role == "vtail" && w.Symmetric {
			for i := range dih {
				dih[i] = math.Pi * 0.25
			}
		}
	}

	les := make([]math3d.Vec3, n)
	hts := make([]float64, n)
	for i, sec := range w.Sections {
		sinD, cosD := math.Sincos(dih[i])
		if i == 0 {
			les[0] = math3d.Vec3{X: w.OriginCAD.X, Y: w.OriginCAD.Y + sec.SpanY*cosD, Z: w.OriginCAD.Z + sec.SpanY*sinD}.Add(sec.OffsetCAD)
		} else {
			prev := w.Sections[i-1]
			ds := sec.SpanY - prev.SpanY
			dxLE := ds*math.Tan(sec.SweepRad) + sec.SweepFrac*(prev.Chord-sec.Chord)
			les[i] = math3d.Vec3{X: les[i-1].X + dxLE, Y: les[i-1].Y + ds*cosD, Z: les[i-1].Z + ds*sinD}.Add(sec.OffsetCAD)
		}
		hts[i] = 0.5 * surfaceThickRatio(sec) * sec.Chord
	}

	strips := make([]plumeWingStrip, 0, (n-1)*2)
	for i := 1; i < n; i++ {
		sinD, cosD := math.Sincos(dih[i])
		st := plumeWingStrip{le0: les[i-1], le1: les[i], c0: w.Sections[i-1].Chord, c1: w.Sections[i].Chord, ht0: hts[i-1], ht1: hts[i], ny: -sinD, nz: cosD}
		strips = append(strips, st)
		if w.Symmetric {
			mLE0, mLE1 := st.le0, st.le1
			mLE0.Y, mLE1.Y = -mLE0.Y, -mLE1.Y
			strips = append(strips, plumeWingStrip{le0: mLE0, le1: mLE1, c0: st.c0, c1: st.c1, ht0: st.ht0, ht1: st.ht1, ny: sinD, nz: cosD})
		}
	}
	return strips
}
