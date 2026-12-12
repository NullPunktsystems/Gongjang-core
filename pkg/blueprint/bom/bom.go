// Package bom generates indented multi-level Bills of Materials (BOM) with
// buy-to-fly ratios, cost/vendor rollups, revision tables, and load-driven
// AN/MS/NAS/Hi-Lok/CherryMAX fastener & grip-length schedules.
package bom

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

// BOMItem represents one line in an indented multi-level production Assembly BOM.
type BOMItem struct {
	Level           int      `json:"level"`
	ItemNumber      string   `json:"item_number"`
	PartNumber      string   `json:"part_number"`
	Revision        string   `json:"revision"`
	Description     string   `json:"description"`
	QuantityPerAssy int      `json:"qty_per_assy"`
	TotalQuantity   int      `json:"total_qty"`
	MakeOrBuy       string   `json:"make_or_buy"` // "MAKE" | "BUY" | "COTS"
	Vendor          string   `json:"vendor,omitempty"`
	UnitCostUSD     float64  `json:"unit_cost_usd,omitempty"`
	MaterialSpec    string   `json:"material_spec"`
	RawStockForm    string   `json:"raw_stock_form"`
	FinishedMassKg  float64  `json:"finished_mass_kg"`
	RawStockMassKg  float64  `json:"raw_stock_mass_kg"`
	BuyToFlyRatio   float64  `json:"buy_to_fly_ratio"`
	FinishSpec      string   `json:"finish_spec"`
	ProcessRouting  []string `json:"process_routing"`
	DrawingRef      string   `json:"drawing_ref"`
	StructuralMoS   *float64 `json:"structural_mos,omitempty"`
}

// RevisionEntry records one formal engineering change in the BOM revision table.
type RevisionEntry struct {
	Revision    string `json:"revision"`
	DateISO     string `json:"date_iso"`
	Author      string `json:"author"`
	Description string `json:"description"`
}

// FastenerJointInput represents a structural joint load for fastener sizing.
type FastenerJointInput struct {
	JointID        string  `json:"joint_id"`
	Location       string  `json:"location"`
	ShearLoadN     float64 `json:"shear_load_n"`
	TensionLoadN   float64 `json:"tension_load_n"`
	StackupThickM  float64 `json:"stackup_thick_m"`
	MinSheetThickM float64 `json:"min_sheet_thick_m"`
	SheetMaterial  string  `json:"sheet_material"`
	BlindAccess    bool    `json:"blind_access"`
	FlushRequired  bool    `json:"flush_required"`
	FuelWetZone    bool    `json:"fuel_wet_zone"`
	Quantity       int     `json:"quantity"`
}

// FastenerEntry is one sized hardware line item in the production Fastener Schedule.
type FastenerEntry struct {
	JointID        string  `json:"joint_id"`
	Location       string  `json:"location"`
	SpecCallout    string  `json:"spec_callout"` // e.g. "HL18PB-6-4 + HL70-6"
	Family         string  `json:"family"`       // "HI-LOK" | "NAS_BOLT" | "SOLID_RIVET" | "CHERRYMAX"
	DiameterMM     float64 `json:"diameter_mm"`
	GripDash16th   int     `json:"grip_dash_16th"`
	HoleTolMM      string  `json:"hole_tol_mm"`
	MinEdgeDistMM  float64 `json:"min_edge_dist_mm"`
	MinPitchMM     float64 `json:"min_pitch_mm"`
	TorqueNm       float64 `json:"torque_nm"`
	WetSealant     bool    `json:"wet_sealant"`
	Quantity       int     `json:"quantity"`
	InteractionRat float64 `json:"interaction_ratio"`
}

// AssemblySpec describes a domain-agnostic top-level assembly and its child items
// for indented BOM rollup.
type AssemblySpec struct {
	AssemblyID       string          `json:"assembly_id"`
	Name             string          `json:"name"`
	PartNumberPrefix string          `json:"part_number_prefix"`
	Revision         string          `json:"revision"`
	DefaultMaterial  string          `json:"default_material"`
	TopFinishSpec    string          `json:"top_finish_spec"`
	TopDrawingRef    string          `json:"top_drawing_ref"`
	TopRouting       []string        `json:"top_routing,omitempty"`
	Children         []BOMItem       `json:"children"`
	Revisions        []RevisionEntry `json:"revisions,omitempty"`
}

// VendorRollup aggregates line count, mass, and extended cost per vendor.
type VendorRollup struct {
	Vendor        string  `json:"vendor"`
	LineItems     int     `json:"line_items"`
	TotalQuantity int     `json:"total_quantity"`
	TotalMassKg   float64 `json:"total_mass_kg"`
	TotalCostUSD  float64 `json:"total_cost_usd"`
}

// ProductionBOM holds the full indented BOM, fastener schedule, and rollups.
type ProductionBOM struct {
	AssemblyID     string          `json:"assembly_id"`
	RevisionID     string          `json:"revision_id"`
	Items          []BOMItem       `json:"items"`
	Fasteners      []FastenerEntry `json:"fasteners"`
	Revisions      []RevisionEntry `json:"revisions,omitempty"`
	TotalMassKg    float64         `json:"total_mass_kg"`
	TotalCostUSD   float64         `json:"total_cost_usd"`
	AvgBuyToFly    float64         `json:"avg_buy_to_fly"`
	TotalFasteners int             `json:"total_fasteners"`
}

// SizeFastener selects a qualified fastener, diameter, grip dash number (1/16"
// increments), hole tolerance, and installation torque from joint loads.
func SizeFastener(j FastenerJointInput) FastenerEntry {
	alloy := standards.LookupAlloy(j.SheetMaterial)
	tMin := math.Max(j.MinSheetThickM, 0.001)
	stackMM := math.Max(j.StackupThickM*1000.0, 2.0)

	diasMM := []float64{3.175, 3.969, 4.7625, 6.350, 7.9375, 9.525}
	dashCodes := []int{4, 5, 6, 8, 10, 12}

	family := "HI-LOK"
	prefix := "HL18PB"
	if j.BlindAccess {
		family = "CHERRYMAX"
		prefix = "CR3213"
		if j.FlushRequired {
			prefix = "CR3212"
		}
	} else if j.TensionLoadN > 0.35*math.Max(j.ShearLoadN, 1.0) {
		family = "NAS_BOLT"
		prefix = "NAS6604"
	} else if j.ShearLoadN < 2500.0 && stackMM < 6.0 {
		family = "SOLID_RIVET"
		prefix = "MS20470AD"
		if j.FlushRequired {
			prefix = "MS20426AD"
		}
	} else if j.FlushRequired {
		prefix = "HL19PB"
	}

	selIdx := len(diasMM) - 1
	bestIR := 1.0
	for i, dMM := range diasMM {
		areaMM2 := 0.25 * math.Pi * dMM * dMM
		pShear := areaMM2 * 655.0
		pBear := dMM * (tMin * 1000.0) * alloy.FbruMPa
		pShAllow := math.Min(pShear, pBear)
		pTenAllow := areaMM2 * 950.0
		rs := j.ShearLoadN / math.Max(pShAllow, 1.0)
		rt := j.TensionLoadN / math.Max(pTenAllow, 1.0)
		ir := rs*rs + rt*rt
		if ir <= 1.0 {
			selIdx = i
			bestIR = ir
			break
		}
		bestIR = ir
	}

	dMM := diasMM[selIdx]
	diaDash := dashCodes[selIdx]
	gripDash := int(math.Ceil(stackMM / 1.5875))
	if gripDash < 1 {
		gripDash = 1
	}

	callout := fmt.Sprintf("%s-%d-%d", prefix, diaDash, gripDash)
	torqueNm := 0.0
	switch family {
	case "HI-LOK":
		callout += fmt.Sprintf(" + HL70-%d", diaDash)
		torqueNm = 0.45 * dMM * dMM * 0.25
	case "NAS_BOLT":
		callout = fmt.Sprintf("NAS66%02d-%d + MS21042-%d", diaDash, gripDash, diaDash)
		torqueNm = 0.65 * dMM * dMM * 0.28
	}

	qty := j.Quantity
	if qty < 1 {
		qty = 1
	}
	return FastenerEntry{
		JointID:        j.JointID,
		Location:       j.Location,
		SpecCallout:    callout,
		Family:         family,
		DiameterMM:     dMM,
		GripDash16th:   gripDash,
		HoleTolMM:      fmt.Sprintf("%.3f +0.025/-0.000", dMM),
		MinEdgeDistMM:  2.0 * dMM,
		MinPitchMM:     4.0 * dMM,
		TorqueNm:       torqueNm,
		WetSealant:     j.FuelWetZone,
		Quantity:       qty,
		InteractionRat: bestIR,
	}
}

// Generate builds an indented ProductionBOM and fastener schedule from a generic AssemblySpec.
func Generate(spec AssemblySpec, joints []FastenerJointInput) ProductionBOM {
	prefix := spec.PartNumberPrefix
	if prefix == "" {
		prefix = "GJ-" + strings.ToUpper(spec.AssemblyID)
	}
	rev := spec.Revision
	if rev == "" {
		rev = "A"
	}
	topFinish := spec.TopFinishSpec
	if topFinish == "" {
		topFinish = "MIL-PRF-85285 TOPCOAT"
	}
	topDraw := spec.TopDrawingRef
	if topDraw == "" {
		topDraw = prefix + "-00-01-001"
	}
	topRouting := spec.TopRouting
	if len(topRouting) == 0 {
		topRouting = []string{"FINAL ASSY", "INSPECTION", "QA RELEASE"}
	}

	items := make([]BOMItem, 0, len(spec.Children)+1)
	items = append(items, BOMItem{
		Level:           0,
		ItemNumber:      "1",
		PartNumber:      prefix + "-00-000",
		Revision:        rev,
		Description:     "TOP ASSEMBLY - " + strings.ToUpper(spec.Name),
		QuantityPerAssy: 1,
		TotalQuantity:   1,
		MakeOrBuy:       "MAKE",
		MaterialSpec:    "ASSY",
		RawStockForm:    "N/A",
		FinishSpec:      topFinish,
		ProcessRouting:  topRouting,
		DrawingRef:      topDraw,
	})

	totalMass, totalRaw, totalCost := 0.0, 0.0, 0.0
	for i, child := range spec.Children {
		if child.Level < 1 {
			child.Level = 1
		}
		if child.ItemNumber == "" {
			child.ItemNumber = fmt.Sprintf("1.%d", i+1)
		}
		if child.Revision == "" {
			child.Revision = rev
		}
		if child.QuantityPerAssy < 1 {
			child.QuantityPerAssy = 1
		}
		if child.TotalQuantity < child.QuantityPerAssy {
			child.TotalQuantity = child.QuantityPerAssy
		}
		if child.MakeOrBuy == "" {
			child.MakeOrBuy = "MAKE"
		}
		if child.MaterialSpec == "" && spec.DefaultMaterial != "" {
			child.MaterialSpec = spec.DefaultMaterial
		}
		if child.FinishedMassKg > 0 && child.RawStockMassKg > 0 && child.BuyToFlyRatio <= 0 {
			child.BuyToFlyRatio = child.RawStockMassKg / child.FinishedMassKg
		}
		totalMass += child.FinishedMassKg * float64(child.TotalQuantity)
		totalRaw += child.RawStockMassKg * float64(child.TotalQuantity)
		totalCost += child.UnitCostUSD * float64(child.TotalQuantity)
		items = append(items, child)
	}

	fasteners := make([]FastenerEntry, 0, len(joints))
	totFast := 0
	for _, j := range joints {
		fe := SizeFastener(j)
		fasteners = append(fasteners, fe)
		totFast += fe.Quantity
	}

	btf := 1.0
	if totalMass > 0 && totalRaw > 0 {
		btf = totalRaw / totalMass
	}
	revs := append([]RevisionEntry(nil), spec.Revisions...)
	if len(revs) == 0 {
		revs = []RevisionEntry{{Revision: rev, Description: "Initial production release"}}
	}
	return ProductionBOM{
		AssemblyID:     spec.AssemblyID,
		RevisionID:     rev,
		Items:          items,
		Fasteners:      fasteners,
		Revisions:      revs,
		TotalMassKg:    totalMass,
		TotalCostUSD:   totalCost,
		AvgBuyToFly:    btf,
		TotalFasteners: totFast,
	}
}

// GroupByVendor returns deterministic mass/cost/quantity rollups grouped by Vendor.
func (b ProductionBOM) GroupByVendor() []VendorRollup {
	m := make(map[string]*VendorRollup)
	for _, it := range b.Items {
		if it.Level == 0 {
			continue
		}
		v := it.Vendor
		if v == "" {
			if it.MakeOrBuy == "MAKE" {
				v = "IN-HOUSE"
			} else {
				v = "UNASSIGNED"
			}
		}
		r, ok := m[v]
		if !ok {
			r = &VendorRollup{Vendor: v}
			m[v] = r
		}
		r.LineItems++
		r.TotalQuantity += it.TotalQuantity
		r.TotalMassKg += it.FinishedMassKg * float64(it.TotalQuantity)
		r.TotalCostUSD += it.UnitCostUSD * float64(it.TotalQuantity)
	}
	out := make([]VendorRollup, 0, len(m))
	for _, r := range m {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Vendor < out[j].Vendor })
	return out
}

// ExportCSV serializes the indented BOM to deterministic CSV.
func (b ProductionBOM) ExportCSV() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Level", "ItemNo", "PartNumber", "Rev", "Description", "QtyPerAssy", "TotalQty", "MakeBuy", "Vendor", "UnitCostUSD", "MaterialSpec", "RawStock", "FinishedKg", "RawKg", "BuyToFly", "Finish", "Routing", "DrawingRef"})
	for _, it := range b.Items {
		_ = w.Write([]string{
			fmt.Sprintf("%d", it.Level), it.ItemNumber, it.PartNumber, it.Revision, it.Description,
			fmt.Sprintf("%d", it.QuantityPerAssy), fmt.Sprintf("%d", it.TotalQuantity), it.MakeOrBuy,
			it.Vendor, fmt.Sprintf("%.2f", it.UnitCostUSD),
			it.MaterialSpec, it.RawStockForm, fmt.Sprintf("%.3f", it.FinishedMassKg),
			fmt.Sprintf("%.3f", it.RawStockMassKg), fmt.Sprintf("%.2f", it.BuyToFlyRatio),
			it.FinishSpec, strings.Join(it.ProcessRouting, " -> "), it.DrawingRef,
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// ExportFastenersCSV serializes the Fastener Schedule to deterministic CSV.
func (b ProductionBOM) ExportFastenersCSV() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"JointID", "Location", "SpecCallout", "Family", "DiaMM", "GripDash16th", "HoleTolMM", "MinEdgeMM", "MinPitchMM", "TorqueNm", "WetSealant", "Qty", "InteractionRatio"})
	for _, f := range b.Fasteners {
		_ = w.Write([]string{
			f.JointID, f.Location, f.SpecCallout, f.Family,
			fmt.Sprintf("%.3f", f.DiameterMM), fmt.Sprintf("%d", f.GripDash16th), f.HoleTolMM,
			fmt.Sprintf("%.2f", f.MinEdgeDistMM), fmt.Sprintf("%.2f", f.MinPitchMM),
			fmt.Sprintf("%.2f", f.TorqueNm), fmt.Sprintf("%t", f.WetSealant),
			fmt.Sprintf("%d", f.Quantity), fmt.Sprintf("%.4f", f.InteractionRat),
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// ExportJSON serializes the complete ProductionBOM to indented deterministic JSON.
func (b ProductionBOM) ExportJSON() ([]byte, error) {
	return json.MarshalIndent(b, "", "  ")
}
