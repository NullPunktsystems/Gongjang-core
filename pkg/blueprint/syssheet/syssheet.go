// Package syssheet generates publication-grade ISO A1 ASME Y14.5 / ISO 128
// 4-zone Vehicle/Industrial Systems Schematic Blueprint Sheets documenting
// live closed-loop electrical power buses, fuel/hydraulic piping networks,
// control deck bus bindings, and articulated kinematics actuator schedules.
package syssheet

import (
	"fmt"
	"math"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/layout"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fluidnet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/powernet"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vehiclesim"
)

// DefaultSheetID is the canonical SheetID for the Vehicle Systems master blueprint.
const DefaultSheetID = "SET09-VSYS-001"

// VehicleMeta supplies domain-agnostic vehicle/system metadata for the title block and banner.
type VehicleMeta struct {
	ID               string
	Name             string
	PartNumberPrefix string
	Revision         string
	MaterialSpec     string
	MassKg           float64
	Organization     string
}

// Config supplies drawing format, units, release status, and provenance metadata.
type Config struct {
	Format         standards.SheetFormat
	Units          standards.UnitDisplayMode
	ReleaseStatus  standards.ReleaseStatus
	DFMSummary     string
	ProvenanceHash string
}

// Option configures BuildVehicleSystemsSheet.
type Option func(*buildOpts)

type buildOpts struct {
	sheetID  string
	sheetNum int
	cfg      Config
	tb       standards.TitleBlockData
}

// WithSheetID overrides the output SheetID.
func WithSheetID(id string) Option {
	return func(o *buildOpts) {
		if strings.TrimSpace(id) != "" {
			o.sheetID = id
		}
	}
}

// WithSheetNumber overrides the 1-based sheet number.
func WithSheetNumber(num int) Option {
	return func(o *buildOpts) {
		if num > 0 {
			o.sheetNum = num
		}
	}
}

// WithConfig supplies drawing format, units, release status, and provenance.
func WithConfig(cfg Config) Option {
	return func(o *buildOpts) {
		o.cfg = cfg
	}
}

// WithTitleBlock overrides title block metadata.
func WithTitleBlock(tb standards.TitleBlockData) Option {
	return func(o *buildOpts) {
		o.tb = tb
	}
}

// BuildVehicleSystemsSheet generates an ISO A1 ASME Y14.5 / ISO 128 4-zone
// engineering blueprint documenting a VehiclePlant's live closed-loop systems:
//   - Zone A (Top-Left): 28V Electrical Power Grid & Circuit Breaker Single-Line Schematic + Schedule
//   - Zone B (Top-Right): Fuel & 3000 psi Hydraulic Piping Schematic + Tank/Pipe Schedule
//   - Zone C (Bottom-Left): Control Deck, Bus Binding Table & HIL Link Spec
//   - Zone D (Bottom-Right): Articulated Kinematics & Actuator Schedule
func BuildVehicleSystemsSheet(
	meta VehicleMeta,
	plant *vehiclesim.VehiclePlant,
	opts ...Option,
) *vector.SheetDocument {
	bo := buildOpts{
		sheetID:  DefaultSheetID,
		sheetNum: 9,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&bo)
		}
	}

	if plant == nil {
		plant = buildSteadyDefaultPlant()
	}

	cfg := bo.cfg
	if cfg.Format == "" {
		cfg.Format = standards.FormatISOA1
	}
	if cfg.Units == "" {
		cfg.Units = standards.UnitsMM
	}
	if cfg.ReleaseStatus == "" {
		cfg.ReleaseStatus = standards.ReleaseProduction
	}
	if cfg.DFMSummary == "" {
		cfg.DFMSummary = "PASS (0 BLOCKS)"
	}

	tb := bo.tb
	if tb.Organization == "" {
		tb.Organization = nonEmpty(meta.Organization, "NULLPUNKT SYSTEMS")
	}
	if tb.DrawingTitle == "" {
		tb.DrawingTitle = "VEHICLE SYSTEMS - 28V POWER, FLUID/HYD, CONTROL BUS & KINEMATICS"
	}
	if tb.DrawingNumber == "" {
		prefix := "GJ-SYS"
		if meta.PartNumberPrefix != "" {
			prefix = meta.PartNumberPrefix
		} else if meta.ID != "" {
			prefix = "GJ-" + sanitizePrefix(meta.ID)
		}
		tb.DrawingNumber = fmt.Sprintf("%s-24-09-001", prefix)
	}
	if tb.PartNumber == "" {
		tb.PartNumber = "GJ-VSYS-100"
	}
	if tb.Revision == "" {
		tb.Revision = nonEmpty(meta.Revision, "A")
	}
	if tb.ScaleLabel == "" {
		tb.ScaleLabel = "NTS"
	}
	if tb.Units == "" {
		tb.Units = cfg.Units
	}
	if tb.ReleaseStatus == "" {
		tb.ReleaseStatus = cfg.ReleaseStatus
	}
	if tb.DFMSummary == "" {
		tb.DFMSummary = cfg.DFMSummary
	}
	if tb.SheetNumber <= 0 {
		tb.SheetNumber = bo.sheetNum
	}
	if tb.TotalSheets <= 0 {
		tb.TotalSheets = tb.SheetNumber
	}
	if tb.MaterialSpec == "" {
		tb.MaterialSpec = nonEmpty(meta.MaterialSpec, "ETFE CU / TI-6AL-4V / TI-3AL-2.5V")
	}
	if tb.FinishSpec == "" {
		tb.FinishSpec = "MIL-W-22759 / AS4059 CLASS 6"
	}
	if tb.MassKg <= 0 && meta.MassKg > 0 {
		tb.MassKg = meta.MassKg
	}
	if tb.RevisionID == "" {
		tb.RevisionID = meta.Revision
	}
	if tb.ProvenanceHash == "" {
		tb.ProvenanceHash = cfg.ProvenanceHash
	}

	doc := vector.NewSheetDocument(bo.sheetID, bo.sheetNum, cfg.Format, tb)
	occ := &layout.OccupancyIndex{}

	s := doc.Spec
	minX := s.MarginLeft + 8.0
	maxX := s.WidthMM - s.MarginRight - 8.0
	minY := s.MarginBot + 11.0
	maxY := s.HeightMM - s.MarginTop - 18.0
	tbTopY := s.MarginBot + s.TitleBlockH

	vehName := strings.ToUpper(nonEmpty(meta.Name, nonEmpty(meta.ID, "VEHICLE")))
	mainBusV := resolveMainBusVoltage(plant)
	genW, loadW := resolvePowerTotals(plant)
	fuelKg, hydBar := resolveFluidTotals(plant)
	jointCount := countRigJoints(plant)

	placeNonOverlapText(
		doc, occ, standards.LayerTitleBlock,
		minX, maxY-5.5, 4.2, vector.AlignLeft,
		"VEHICLE SYSTEMS - 28V POWER GRID, FUEL/3000 PSI HYD PIPING, CONTROL BUS & KINEMATICS",
	)
	placeNonOverlapText(
		doc, occ, standards.LayerIMLVisible,
		minX, maxY-11.2, 2.8, vector.AlignLeft,
		fmt.Sprintf(
			"SYSTEM: %s  |  MAIN BUS: %.1f V  |  GEN/LOAD: %.0fW / %.0fW  |  FUEL: %.0f KG  |  HYD: %.0f BAR (%.0f PSI)  |  JOINTS: %d  |  HIL: TRACE FC-H7",
			truncateASCII(vehName, 22), mainBusV, genW, loadW, fuelKg, hydBar, hydBar*14.5038, jointCount,
		),
	)
	doc.AddLine(standards.LayerIMLVisible, minX, maxY-13.5, maxX, maxY-13.5)

	gridTopY := maxY - 16.5
	gapX := 14.0
	gapY := 11.0
	colW := (maxX - minX - gapX) * 0.5
	leftX0, leftX1 := minX, minX+colW
	rightX0, rightX1 := leftX1+gapX, maxX

	midY := minY + (gridTopY-minY)*0.50
	topY0, topY1 := midY+gapY*0.5, gridTopY
	botLeftY0, botLeftY1 := minY, midY-gapY*0.5
	botRightY0 := math.Max(botLeftY0, tbTopY+7.0)
	botRightY1 := botLeftY1

	zoneA := vector.BBox2D{MinX: leftX0, MinY: topY0, MaxX: leftX1, MaxY: topY1}
	zoneB := vector.BBox2D{MinX: rightX0, MinY: topY0, MaxX: rightX1, MaxY: topY1}
	zoneC := vector.BBox2D{MinX: leftX0, MinY: botLeftY0, MaxX: leftX1, MaxY: botLeftY1}
	zoneD := vector.BBox2D{MinX: rightX0, MinY: botRightY0, MaxX: rightX1, MaxY: botRightY1}

	renderZonePowerGrid(doc, occ, zoneA, plant)
	renderZoneFluidHydraulic(doc, occ, zoneB, plant)
	renderZoneCockpitControls(doc, occ, zoneC, plant)
	renderZoneKinematicsActuators(doc, occ, zoneD, plant)

	return doc
}

func buildSteadyDefaultPlant() *vehiclesim.VehiclePlant {
	p := vehiclesim.DefaultJetSystemsPlant()
	if p.Deck != nil {
		_ = p.Deck.SetToggle("master_batt", true)
		_ = p.Deck.SetToggle("avionics", true)
		_ = p.Deck.SetToggle("fuel_pump_l", true)
		_ = p.Deck.SetToggle("fuel_pump_r", true)
		_ = p.Deck.SetToggle("hyd_pump", true)
		_ = p.Deck.LiftGuard("eng_start_l", true)
		_ = p.Deck.LiftGuard("eng_start_r", true)
		_ = p.Deck.SetToggle("eng_start_l", true)
		_ = p.Deck.SetToggle("eng_start_r", true)
		_ = p.Deck.SetAnalog("throttle_l", 0.35)
		_ = p.Deck.SetAnalog("throttle_r", 0.35)
		_ = p.Deck.SetDetent("flaps", 0)
	}
	env := vehiclesim.StandardAmbientEnv()
	for range 32 {
		_, _ = p.Step(0.25, env, nil)
	}
	return p
}

func renderZonePowerGrid(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	box vector.BBox2D,
	plant *vehiclesim.VehiclePlant,
) {
	drawPanelFrame(doc, occ, box, "A. 28V ELECTRICAL POWER GRID & I^2t CIRCUIT BREAKER SCHEMATIC")

	contentTop := box.MaxY - 14.0
	contentBot := box.MinY + 3.0
	innerX0 := box.MinX + 4.0
	innerX1 := box.MaxX - 4.0
	innerW := innerX1 - innerX0
	splitY := contentBot + (contentTop-contentBot)*0.52

	pwr := plant.Power
	batts := sortedBatteries(pwr)
	gens := sortedGenerators(pwr)
	breakers := sortedBreakers(pwr)

	schemBot := splitY + 3.0
	schemTop := contentTop - 1.0
	schemH := schemTop - schemBot

	srcX0 := innerX0 + 2.0
	srcW := 94.0
	srcRight := srcX0 + srcW

	for i, b := range batts {
		if i >= 2 {
			break
		}
		cy := schemTop - 13.0 - float64(i)*24.0
		drawBatterySymbol(doc, occ, srcX0, cy-9.0, srcW, 18.0, b)
		doc.AddLine(standards.LayerOMLVisible, srcRight, cy, srcRight+20.0, cy)
		drawContactorInline(doc, srcRight+6.0, cy, 8.0)
	}

	for i, g := range gens {
		if i >= 2 {
			break
		}
		cy := schemBot + 34.0 - float64(i)*24.0
		drawGeneratorSymbol(doc, occ, srcX0, cy-9.0, srcW, 18.0, g)
		doc.AddLine(standards.LayerOMLVisible, srcRight, cy, srcRight+20.0, cy)
	}

	trunkX := srcRight + 20.0
	doc.AddLine(standards.LayerOMLVisible, trunkX, schemBot+10.0, trunkX, schemTop-13.0)

	busX0 := trunkX + 12.0
	busX1 := innerX1 - 4.0
	busSpan := busX1 - busX0
	doc.AddLine(standards.LayerOMLVisible, trunkX, schemTop-16.0, busX0, schemTop-16.0)

	busOrder := []string{"bus_main", "bus_essential", "bus_avionics"}
	busY := make(map[string]float64, 3)
	for i, bid := range busOrder {
		by := schemTop - 16.0 - float64(i)*(schemH*0.30)
		busY[bid] = by
		doc.AddLine(standards.LayerOMLVisible, busX0, by, busX1, by)
		doc.AddLine(standards.LayerOMLVisible, busX0, by-1.2, busX1, by-1.2)

		v := 28.0
		label := strings.ToUpper(strings.ReplaceAll(bid, "_", " "))
		if pwr != nil {
			if bObj, ok := pwr.Buses[bid]; ok && bObj != nil {
				v = finiteOr(bObj.VoltageV, bObj.NominalV)
				if v <= 0 {
					v = bObj.NominalV
				}
			}
		}
		placeNonOverlapText(doc, occ, standards.LayerTitleBlock, busX0+20.0, by+2.5, 2.7, vector.AlignLeft, fmt.Sprintf("%s (%.1fV)", label, v))

		if i > 0 {
			prevY := busY[busOrder[i-1]]
			tieX := busX0 + 8.0
			doc.AddLine(standards.LayerIMLVisible, tieX, prevY-1.2, tieX, by)
			midTieY := 0.5 * (prevY + by)
			doc.AddRect(standards.LayerIMLVisible, tieX-3.0, midTieY-2.2, 6.0, 4.4)
			placeNonOverlapText(doc, occ, standards.LayerDimGDT, tieX+4.2, midTieY-1.1, 2.2, vector.AlignLeft, "TIE")
		}
	}

	nBrk := len(breakers)
	if nBrk > 10 {
		nBrk = 10
	}
	topBrkCount := (nBrk + 1) / 2
	botBrkCount := nBrk - topBrkCount
	for i := 0; i < nBrk; i++ {
		brk := breakers[i]
		var bx, by float64
		if i < topBrkCount {
			frac := float64(i+1) / float64(topBrkCount+1)
			bx = busX0 + 28.0 + frac*(busSpan-32.0)
			by = busY["bus_main"] - 1.2
		} else {
			j := i - topBrkCount
			frac := float64(j+1) / float64(botBrkCount+1)
			bx = busX0 + 28.0 + frac*(busSpan-32.0)
			by = busY["bus_essential"] - 1.2
		}
		dropLen := 14.0
		doc.AddLine(standards.LayerIMLVisible, bx, by, bx, by-4.0)
		doc.AddArc(standards.LayerOMLVisible, bx, by-7.0, 3.0, -math.Pi*0.5, math.Pi*0.5)
		doc.AddLine(standards.LayerIMLVisible, bx, by-10.0, bx, by-dropLen)
		doc.AddArrowhead(standards.LayerDimGDT, bx, by-dropLen, 0, 1, 2.2, 0.7)

		shortID := compactBreakerLabel(brk.ID)
		placeNonOverlapText(doc, occ, standards.LayerDimGDT, bx, by-dropLen-3.6, 2.1, vector.AlignCenter, fmt.Sprintf("%s %.0fA", shortID, brk.RatedAmps))
	}

	tblCols := []vsTableCol{
		{Title: "BREAKER ID", Width: innerW * 0.21, Align: vector.AlignLeft},
		{Title: "RATE", Width: innerW * 0.09, Align: vector.AlignRight},
		{Title: "BUS", Width: innerW * 0.16, Align: vector.AlignLeft},
		{Title: "CABLE / AWG", Width: innerW * 0.21, Align: vector.AlignLeft},
		{Title: "LEN(m)", Width: innerW * 0.09, Align: vector.AlignRight},
		{Title: "dV(mV)", Width: innerW * 0.11, Align: vector.AlignRight},
		{Title: "LOAD(W)", Width: innerW * 0.13, Align: vector.AlignRight},
	}
	rows := buildPowerScheduleRows(pwr, breakers)
	drawVSTable(doc, occ, innerX0, contentBot, innerW, splitY-contentBot, "ELECTRICAL BREAKER, AWG FEEDER & LOAD SCHEDULE", tblCols, rows, 2.2)
}

func drawBatterySymbol(doc *vector.SheetDocument, occ *layout.OccupancyIndex, x, y, w, h float64, b *powernet.Battery) {
	doc.AddRect(standards.LayerOMLVisible, x, y, w, h)
	px := x + 7.0
	cy := y + h*0.5
	doc.AddLine(standards.LayerOMLVisible, px, cy-5.0, px, cy+5.0)
	doc.AddLine(standards.LayerOMLVisible, px+3.5, cy-2.8, px+3.5, cy+2.8)
	doc.AddLine(standards.LayerOMLVisible, px+7.0, cy-5.0, px+7.0, cy+5.0)
	doc.AddLine(standards.LayerOMLVisible, px+10.5, cy-2.8, px+10.5, cy+2.8)

	v := finiteOr(b.TerminalV, b.NominalV)
	if v <= 0 {
		v = b.NominalV
	}
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, x+21.0, y+h-6.0, 2.4, vector.AlignLeft, fmt.Sprintf("%s (%s)", strings.ToUpper(b.ID), string(b.Chemistry)))
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, x+21.0, y+3.2, 2.2, vector.AlignLeft, fmt.Sprintf("%.1fV  %.0fAh  SoC %.0f%%", v, b.CapacityAh, b.SoC*100.0))
}

func drawGeneratorSymbol(doc *vector.SheetDocument, occ *layout.OccupancyIndex, x, y, w, h float64, g *powernet.Generator) {
	doc.AddRect(standards.LayerIMLVisible, x, y, w, h)
	cx := x + 10.0
	cy := y + h*0.5
	doc.AddCircle(standards.LayerOMLVisible, cx, cy, 6.2)
	placeNonOverlapText(doc, occ, standards.LayerOMLVisible, cx, cy-1.5, 3.0, vector.AlignCenter, "G")

	v := finiteOr(g.OutputV, g.RatedV)
	if v <= 0 {
		v = g.RatedV
	}
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, x+20.0, y+h-6.0, 2.4, vector.AlignLeft, fmt.Sprintf("%s (%s)", strings.ToUpper(g.ID), string(g.Kind)))
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, x+20.0, y+3.2, 2.2, vector.AlignLeft, fmt.Sprintf("%.1fV  %.0fA MAX  %.0fW", v, g.MaxCurrentA, g.PowerW))
}

func drawContactorInline(doc *vector.SheetDocument, x, y, w float64) {
	doc.AddCircle(standards.LayerOMLVisible, x, y, 1.0)
	doc.AddCircle(standards.LayerOMLVisible, x+w, y, 1.0)
	doc.AddLine(standards.LayerOMLVisible, x, y+1.0, x+w, y+3.2)
}

func buildPowerScheduleRows(pwr *powernet.PowerNetwork, breakers []*powernet.Breaker) [][]string {
	if pwr == nil {
		return nil
	}
	loadByBrk := make(map[string]*powernet.Load, len(pwr.Loads))
	for _, ld := range pwr.Loads {
		if ld != nil && ld.BreakerID != "" {
			loadByBrk[ld.BreakerID] = ld
		}
	}

	rows := make([][]string, 0, len(breakers))
	for _, brk := range breakers {
		busName := "BUS_MAIN"
		cableLabel := "AWG 2 ETFE"
		lenStr := "2.95"
		dvStr := "0.0"
		loadWStr := "0"

		if ld, ok := loadByBrk[brk.ID]; ok {
			busName = strings.ToUpper(ld.BusID)
			loadWStr = fmt.Sprintf("%.0f", finiteOr(ld.PowerW, ld.NominalWatts))
			if ld.CableID != "" {
				if c, ok := pwr.Cables[ld.CableID]; ok && c != nil {
					cableLabel = fmt.Sprintf("%s AWG%s", truncateASCII(strings.TrimPrefix(c.ID, "cable_"), 10), c.AWG)
					lenStr = fmt.Sprintf("%.2f", c.EffectiveLengthM())
					dvMV := c.VoltageDropV * 1000.0
					if dvMV <= 0 && c.ResistanceOhm > 0 && ld.CurrentA > 0 {
						dvMV = c.ResistanceOhm * ld.CurrentA * 1000.0
					}
					if dvMV <= 0 {
						if r, err := c.ComputeResistanceOhm(25.0); err == nil && r > 0 {
							dvMV = r * (ld.NominalWatts / 28.0) * 1000.0
						}
					}
					dvStr = fmt.Sprintf("%.1f", dvMV)
				}
			}
		} else if brk.ID == "MASTER_BATT" {
			if c, ok := pwr.Cables["cable_batt_main"]; ok && c != nil {
				cableLabel = fmt.Sprintf("batt_main AWG%s", c.AWG)
				lenStr = fmt.Sprintf("%.2f", c.EffectiveLengthM())
				dvMV := c.VoltageDropV * 1000.0
				if dvMV <= 0 {
					if r, err := c.ComputeResistanceOhm(25.0); err == nil {
						dvMV = r * math.Max(brk.CurrentA, 40.0) * 1000.0
					}
				}
				dvStr = fmt.Sprintf("%.1f", dvMV)
			}
			loadWStr = fmt.Sprintf("%.0f", totalLoadEstimateW(pwr))
		}

		rows = append(rows, []string{
			brk.ID,
			fmt.Sprintf("%.0fA", brk.RatedAmps),
			strings.TrimPrefix(busName, "BUS_"),
			strings.ToUpper(cableLabel),
			lenStr,
			dvStr,
			loadWStr,
		})
	}
	return rows
}

func renderZoneFluidHydraulic(
	doc *vector.SheetDocument,
	occ *layout.OccupancyIndex,
	box vector.BBox2D,
	plant *vehiclesim.VehiclePlant,
) {
	drawPanelFrame(doc, occ, box, "B. FUEL & 3000 PSI (210 BAR) HYDRAULIC PIPING SCHEMATIC")

	contentTop := box.MaxY - 14.0
	contentBot := box.MinY + 3.0
	innerX0 := box.MinX + 4.0
	innerX1 := box.MaxX - 4.0
	innerW := innerX1 - innerX0
	splitY := contentBot + (contentTop-contentBot)*0.48
	schemBot := splitY + 3.0
	schemTop := contentTop - 1.0

	fld := plant.Fluid
	fuelTanks := make([]*fluidnet.Tank, 0, 3)
	var centerTank *fluidnet.Tank
	var hydTank *fluidnet.Tank
	for _, tk := range sortedTanks(fld) {
		switch {
		case tk.Fluid == fluidnet.HydraulicMIL5606 || tk.Fluid == fluidnet.HydraulicSkydrol || strings.Contains(strings.ToLower(tk.ID), "hyd"):
			hydTank = tk
		case strings.HasSuffix(strings.ToLower(tk.ID), "_c"):
			centerTank = tk
		default:
			fuelTanks = append(fuelTanks, tk)
		}
	}
	if centerTank != nil {
		fuelTanks = append(fuelTanks, centerTank)
	}

	divX := innerX0 + innerW*0.64
	doc.AddLine(standards.LayerHidden, divX, schemBot, divX, schemTop)
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, innerX0+2.0, schemTop-4.0, 2.6, vector.AlignLeft, "PRIMARY FUEL SYSTEM")

	tankX := innerX0 + 3.0
	tankW := 68.0
	tankH := 23.0
	tankYs := []float64{schemTop - 32.0, schemTop - 62.0, schemTop - 92.0}
	for i, tk := range fuelTanks {
		if i >= 3 {
			break
		}
		drawTankSymbol(doc, occ, tankX, tankYs[i], tankW, tankH, tk)
	}

	pumpX := tankX + tankW + 24.0
	pumpYTop := tankYs[0] + tankH*0.5
	pumpYBot := tankYs[1] + tankH*0.5
	if len(fuelTanks) >= 3 {
		cMidY := tankYs[2] + tankH*0.5
		doc.AddLine(standards.LayerIMLVisible, tankX+tankW, cMidY, tankX+tankW+10.0, cMidY)
		doc.AddLine(standards.LayerIMLVisible, tankX+tankW+10.0, cMidY, tankX+tankW+10.0, pumpYTop)
	}
	doc.AddLine(standards.LayerOMLVisible, tankX+tankW, pumpYTop, pumpX-7.0, pumpYTop)
	doc.AddLine(standards.LayerOMLVisible, tankX+tankW, pumpYBot, pumpX-7.0, pumpYBot)
	drawPumpSymbol(doc, occ, pumpX, pumpYTop, 7.0, "PUMP L", "3.6 BAR")
	drawPumpSymbol(doc, occ, pumpX, pumpYBot, 7.0, "PUMP R", "3.6 BAR")

	valX := pumpX + 34.0
	doc.AddLine(standards.LayerOMLVisible, pumpX+7.0, pumpYTop, valX-6.0, pumpYTop)
	doc.AddLine(standards.LayerOMLVisible, pumpX+7.0, pumpYBot, valX-6.0, pumpYBot)
	drawValveSymbol(doc, occ, valX, pumpYTop, 6.0, "SHUTOFF L")
	drawValveSymbol(doc, occ, valX, pumpYBot, 6.0, "SHUTOFF R")

	xfX := valX + 34.0
	engX := xfX + 24.0
	engW := 46.0
	doc.AddLine(standards.LayerOMLVisible, valX+6.0, pumpYTop, engX, pumpYTop)
	doc.AddLine(standards.LayerOMLVisible, valX+6.0, pumpYBot, engX, pumpYBot)
	doc.AddLine(standards.LayerIMLVisible, xfX, pumpYTop, xfX, pumpYBot)
	drawValveSymbol(doc, occ, xfX, 0.5*(pumpYTop+pumpYBot), 5.0, "XFEED")

	placeNonOverlapText(doc, occ, standards.LayerDimGDT, valX+16.0, pumpYTop+3.0, 2.1, vector.AlignCenter, "22mm Ti-6Al-4V")
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, valX+16.0, pumpYBot+3.0, 2.1, vector.AlignCenter, "22mm Ti-6Al-4V")

	drawEngineManifoldBox(doc, occ, engX, pumpYTop-9.0, engW, 18.0, "ENG L MANIFOLD", plant, 0)
	drawEngineManifoldBox(doc, occ, engX, pumpYBot-9.0, engW, 18.0, "ENG R MANIFOLD", plant, 1)

	hydX0 := divX + 6.0
	hydW := innerX1 - hydX0 - 2.0
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, hydX0, schemTop-4.0, 2.6, vector.AlignLeft, "3000 PSI (210 BAR) HYDRAULIC")

	if hydTank != nil {
		drawTankSymbol(doc, occ, hydX0+4.0, schemTop-34.0, hydW-8.0, 22.0, hydTank)
	}
	hydMidX := hydX0 + hydW*0.34
	hydPumpY := schemTop - 55.0
	doc.AddLine(standards.LayerOMLVisible, hydMidX, schemTop-34.0, hydMidX, hydPumpY+7.0)
	drawPumpSymbolSideLabel(doc, occ, hydMidX, hydPumpY, 7.0, "HYD PUMP", "210 BAR / 65 LPM")

	hydManY := schemBot + 8.0
	doc.AddLine(standards.LayerOMLVisible, hydMidX, hydPumpY-7.0, hydMidX, hydManY+18.0)
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, hydMidX+4.0, 0.5*(hydPumpY-7.0+hydManY+18.0)-1.0, 2.1, vector.AlignLeft, "16mm Ti-3Al-2.5V")

	doc.AddRect(standards.LayerOMLVisible, hydX0+4.0, hydManY, hydW-8.0, 18.0)
	_, hydBar := resolveFluidTotals(plant)
	hydBoxMidX := hydX0 + hydW*0.5
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, hydBoxMidX, hydManY+11.5, 2.4, vector.AlignCenter, "HYD ACTUATOR MANIFOLD")
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, hydBoxMidX, hydManY+4.5, 2.2, vector.AlignCenter,
		fmt.Sprintf("%.0f BAR (%.0f PSI)  MIN 120 BAR", hydBar, hydBar*14.5038))

	tblCols := []vsTableCol{
		{Title: "COMPONENT ID", Width: innerW * 0.22, Align: vector.AlignLeft},
		{Title: "TYPE / FLUID", Width: innerW * 0.19, Align: vector.AlignLeft},
		{Title: "SPEC / DIA", Width: innerW * 0.16, Align: vector.AlignLeft},
		{Title: "MASS / MATL", Width: innerW * 0.17, Align: vector.AlignLeft},
		{Title: "3D CG / MAX BAR", Width: innerW * 0.26, Align: vector.AlignLeft},
	}
	rows := buildFluidScheduleRows(fld)
	drawVSTable(doc, occ, innerX0, contentBot, innerW, splitY-contentBot, "FLUID TANKS, PUMPS, VALVES & PIPING SCHEDULE", tblCols, rows, 2.2)
}

func drawTankSymbol(doc *vector.SheetDocument, occ *layout.OccupancyIndex, x, y, w, h float64, tk *fluidnet.Tank) {
	doc.AddRect(standards.LayerOMLVisible, x, y, w, h)
	gaugeW := 4.5
	gaugeX := x + w - gaugeW - 2.0
	gaugeY := y + 2.0
	gaugeH := h - 4.0
	doc.AddRect(standards.LayerDatumGrid, gaugeX, gaugeY, gaugeW, gaugeH)
	fillH := gaugeH * tk.FillFraction()
	if fillH > 0.8 {
		doc.AddHatch45Rect(standards.LayerHatch, gaugeX, gaugeY, gaugeW, fillH, 2.2)
		doc.AddLine(standards.LayerIMLVisible, gaugeX, gaugeY+fillH, gaugeX+gaugeW, gaugeY+fillH)
	}
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, x+2.5, y+h-5.8, 2.3, vector.AlignLeft, fmt.Sprintf("%s  %.0fL", strings.ToUpper(strings.TrimPrefix(tk.ID, "tank_")), tk.CapacityLiters))
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, x+2.5, y+8.5, 2.1, vector.AlignLeft, fmt.Sprintf("%.0f/%.0fL (%.0f KG)", tk.LevelLiters, tk.CapacityLiters, tk.MassKg()))
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, x+2.5, y+2.5, 2.0, vector.AlignLeft, fmt.Sprintf("CG(%.1f,%.1f,%.1f)m", tk.PositionM[0], tk.PositionM[1], tk.PositionM[2]))
}

func drawPumpSymbol(doc *vector.SheetDocument, occ *layout.OccupancyIndex, cx, cy, r float64, label, spec string) {
	doc.AddCircle(standards.LayerOMLVisible, cx, cy, r)
	doc.AddFilledPolygon(standards.LayerOMLVisible, []math3d.Vec2{
		{X: cx - r*0.45, Y: cy - r*0.50},
		{X: cx - r*0.45, Y: cy + r*0.50},
		{X: cx + r*0.70, Y: cy},
	})
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, cx, cy+r+2.2, 2.2, vector.AlignCenter, label)
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, cx, cy-r-4.5, 2.0, vector.AlignCenter, spec)
}

func drawPumpSymbolSideLabel(doc *vector.SheetDocument, occ *layout.OccupancyIndex, cx, cy, r float64, label, spec string) {
	doc.AddCircle(standards.LayerOMLVisible, cx, cy, r)
	doc.AddFilledPolygon(standards.LayerOMLVisible, []math3d.Vec2{
		{X: cx - r*0.50, Y: cy + r*0.45},
		{X: cx + r*0.50, Y: cy + r*0.45},
		{X: cx, Y: cy - r*0.70},
	})
	placeNonOverlapText(doc, occ, standards.LayerTitleBlock, cx+r+3.5, cy+1.4, 2.2, vector.AlignLeft, label)
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, cx+r+3.5, cy-3.4, 2.0, vector.AlignLeft, spec)
}

func drawValveSymbol(doc *vector.SheetDocument, occ *layout.OccupancyIndex, cx, cy, s float64, label string) {
	doc.AddPolyline(standards.LayerOMLVisible, []math3d.Vec2{
		{X: cx - s, Y: cy - s*0.65},
		{X: cx + s, Y: cy + s*0.65},
		{X: cx + s, Y: cy - s*0.65},
		{X: cx - s, Y: cy + s*0.65},
	}, true)
	placeNonOverlapText(doc, occ, standards.LayerDimGDT, cx, cy-s-3.8, 2.0, vector.AlignCenter, label)
}
