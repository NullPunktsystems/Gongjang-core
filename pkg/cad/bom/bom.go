// Package bom provides a shared, deterministic Bill of Materials (BOM) and
// mass-properties rollup engine for aerospace (Aperture) and electronics/harness
// (Trace) assemblies, with RFC 4180 formula-safe CSV, JSON, and Markdown export.
package bom

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// PartEntry describes one component or sub-assembly instance in a BOM rollup.
type PartEntry struct {
	RefDes        string            `json:"ref_des,omitempty"`
	PartNumber    string            `json:"part_number"`
	Manufacturer  string            `json:"manufacturer,omitempty"`
	Category      string            `json:"category,omitempty"`
	Description   string            `json:"description,omitempty"`
	Quantity      int               `json:"quantity"`
	UnitMassKG    float64           `json:"unit_mass_kg"`
	UnitCostEUR   float64           `json:"unit_cost_eur"`
	CenterOfMassM [3]float64        `json:"center_of_mass_m"`
	Compliance    []string          `json:"compliance,omitempty"`
	Attributes    map[string]string `json:"attributes,omitempty"`
}

// BOMLine is one consolidated BOM row grouped by (PartNumber, Manufacturer, Category).
type BOMLine struct {
	PartNumber   string            `json:"part_number"`
	Manufacturer string            `json:"manufacturer,omitempty"`
	Category     string            `json:"category"`
	Description  string            `json:"description,omitempty"`
	RefDes       []string          `json:"ref_des,omitempty"`
	TotalQty     int               `json:"total_qty"`
	UnitMassKG   float64           `json:"unit_mass_kg"`
	TotalMassKG  float64           `json:"total_mass_kg"`
	UnitCostEUR  float64           `json:"unit_cost_eur"`
	TotalCostEUR float64           `json:"total_cost_eur"`
	Compliance   []string          `json:"compliance,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
}

// BOMReport holds the consolidated BOM lines, mass/cost rollups, mass-weighted
// center of gravity, per-category mass breakdown, and canonical SHA-256 digest.
type BOMReport struct {
	Lines            []BOMLine          `json:"lines"`
	TotalUniqueParts int                `json:"total_unique_parts"`
	TotalQuantity    int                `json:"total_quantity"`
	TotalMassKG      float64            `json:"total_mass_kg"`
	TotalCostEUR     float64            `json:"total_cost_eur"`
	CenterOfGravityM [3]float64         `json:"center_of_gravity_m"`
	MassByCategory   map[string]float64 `json:"mass_by_category"`
	SHA256           string             `json:"sha256"`
}

type groupKey struct {
	partNumber   string
	manufacturer string
	category     string
}

// BuildBOM validates entries, groups parts canonically by
// (PartNumber, Manufacturer, Category), computes exact mass-weighted CG and
// cost rollups, and stamps a permutation-invariant canonical SHA-256 digest.
func BuildBOM(entries []PartEntry) (*BOMReport, error) {
	// Validate and normalize a sorted working copy so floating-point accumulation
	// is 100% invariant under arbitrary input permutations.
	norm := make([]PartEntry, len(entries))
	for i, e := range entries {
		if e.Quantity < 0 {
			return nil, fmt.Errorf("bom: entry %d (%q) has negative quantity %d", i, e.PartNumber, e.Quantity)
		}
		if !isFiniteNonNeg(e.UnitMassKG) {
			return nil, fmt.Errorf("bom: entry %d (%q) has invalid unit_mass_kg %v", i, e.PartNumber, e.UnitMassKG)
		}
		if !isFiniteNonNeg(e.UnitCostEUR) {
			return nil, fmt.Errorf("bom: entry %d (%q) has invalid unit_cost_eur %v", i, e.PartNumber, e.UnitCostEUR)
		}
		for k := 0; k < 3; k++ {
			if math.IsNaN(e.CenterOfMassM[k]) || math.IsInf(e.CenterOfMassM[k], 0) {
				return nil, fmt.Errorf("bom: entry %d (%q) has non-finite center_of_mass_m[%d]", i, e.PartNumber, k)
			}
		}
		pn := strings.TrimSpace(e.PartNumber)
		if pn == "" {
			pn = "UNSPECIFIED"
		}
		cat := strings.TrimSpace(e.Category)
		if cat == "" {
			cat = "Uncategorized"
		}
		e.PartNumber = pn
		e.Manufacturer = strings.TrimSpace(e.Manufacturer)
		e.Category = cat
		e.RefDes = strings.TrimSpace(e.RefDes)
		e.Description = strings.TrimSpace(e.Description)
		norm[i] = e
	}

	sort.Slice(norm, func(i, j int) bool {
		a, b := &norm[i], &norm[j]
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.PartNumber != b.PartNumber {
			return a.PartNumber < b.PartNumber
		}
		if a.Manufacturer != b.Manufacturer {
			return a.Manufacturer < b.Manufacturer
		}
		if a.RefDes != b.RefDes {
			return a.RefDes < b.RefDes
		}
		if a.Quantity != b.Quantity {
			return a.Quantity < b.Quantity
		}
		if a.UnitMassKG != b.UnitMassKG {
			return a.UnitMassKG < b.UnitMassKG
		}
		if a.UnitCostEUR != b.UnitCostEUR {
			return a.UnitCostEUR < b.UnitCostEUR
		}
		if a.CenterOfMassM[0] != b.CenterOfMassM[0] {
			return a.CenterOfMassM[0] < b.CenterOfMassM[0]
		}
		if a.CenterOfMassM[1] != b.CenterOfMassM[1] {
			return a.CenterOfMassM[1] < b.CenterOfMassM[1]
		}
		if a.CenterOfMassM[2] != b.CenterOfMassM[2] {
			return a.CenterOfMassM[2] < b.CenterOfMassM[2]
		}
		return a.Description < b.Description
	})

	rep := &BOMReport{
		MassByCategory: make(map[string]float64, 8),
	}
	var moment [3]float64

	// norm is already sorted by (Category, PartNumber, Manufacturer, RefDes, ...),
	// so grouping is a single linear run-length scan with zero intermediate group map.
	n := len(norm)
	rep.Lines = make([]BOMLine, 0, min(n, 64))
	for i := 0; i < n; {
		first := &norm[i]
		cat, pn, mfg := first.Category, first.PartNumber, first.Manufacturer
		j := i + 1
		for j < n && norm[j].Category == cat && norm[j].PartNumber == pn && norm[j].Manufacturer == mfg {
			j++
		}

		line := BOMLine{
			PartNumber:   pn,
			Manufacturer: mfg,
			Category:     cat,
		}
		var compSet map[string]struct{}
		var attrs map[string]string
		var refDes []string

		for k := i; k < j; k++ {
			e := &norm[k]
			if e.Description != "" && (line.Description == "" || e.Description < line.Description) {
				line.Description = e.Description
			}
			if e.RefDes != "" {
				if refDes == nil {
					refDes = make([]string, 0, j-i)
				}
				refDes = append(refDes, e.RefDes)
			}
			for _, c := range e.Compliance {
				if tc := strings.TrimSpace(c); tc != "" {
					if compSet == nil {
						compSet = make(map[string]struct{}, len(e.Compliance))
					}
					compSet[tc] = struct{}{}
				}
			}
			if len(e.Attributes) > 0 {
				if attrs == nil {
					attrs = make(map[string]string, len(e.Attributes))
				}
				for ak, av := range e.Attributes {
					if prev, exists := attrs[ak]; !exists || av < prev {
						attrs[ak] = av
					}
				}
			}

			qtyF := float64(e.Quantity)
			entryMass := qtyF * e.UnitMassKG
			entryCost := qtyF * e.UnitCostEUR

			line.TotalQty += e.Quantity
			line.TotalMassKG += entryMass
			line.TotalCostEUR += entryCost

			rep.TotalQuantity += e.Quantity
			rep.TotalMassKG += entryMass
			rep.TotalCostEUR += entryCost
			rep.MassByCategory[cat] += entryMass

			moment[0] += entryMass * e.CenterOfMassM[0]
			moment[1] += entryMass * e.CenterOfMassM[1]
			moment[2] += entryMass * e.CenterOfMassM[2]
		}

		// RefDes is already in ascending order from the norm sort.
		line.RefDes = refDes
		if len(compSet) > 0 {
			comp := make([]string, 0, len(compSet))
			for tag := range compSet {
				comp = append(comp, tag)
			}
			sort.Strings(comp)
			line.Compliance = comp
		}
		if len(attrs) > 0 {
			line.Attributes = attrs
		}
		if line.TotalQty > 0 {
			line.UnitMassKG = line.TotalMassKG / float64(line.TotalQty)
			line.UnitCostEUR = line.TotalCostEUR / float64(line.TotalQty)
		}
		rep.Lines = append(rep.Lines, line)
		i = j
	}
	rep.TotalUniqueParts = len(rep.Lines)
	if rep.TotalMassKG > 0 {
		rep.CenterOfGravityM = [3]float64{
			moment[0] / rep.TotalMassKG,
			moment[1] / rep.TotalMassKG,
			moment[2] / rep.TotalMassKG,
		}
	}

	raw, err := json.Marshal(rep)
	if err != nil {
		return nil, fmt.Errorf("bom: canonical hash marshal: %w", err)
	}
	sum := sha256.Sum256(raw)
	rep.SHA256 = hex.EncodeToString(sum[:])
	return rep, nil
}

// FormatJSON encodes report as deterministic indented UTF-8 JSON.
func FormatJSON(r *BOMReport) ([]byte, error) {
	if r == nil {
		return nil, errors.New("bom: nil BOMReport")
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// FormatCSV renders report as RFC 4180 CSV with strict spreadsheet formula
// injection neutralization for cells starting with '=', '+', '-', '@', '\t', or '\r'.
func FormatCSV(r *BOMReport) string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"PartNumber", "Manufacturer", "Category", "Description",
		"RefDes", "Quantity", "UnitMassKG", "TotalMassKG",
		"UnitCostEUR", "TotalCostEUR", "Compliance",
	})
	if r != nil {
		for _, ln := range r.Lines {
			_ = w.Write([]string{
				sanitizeCSVCell(ln.PartNumber),
				sanitizeCSVCell(ln.Manufacturer),
				sanitizeCSVCell(ln.Category),
				sanitizeCSVCell(ln.Description),
				sanitizeCSVCell(strings.Join(ln.RefDes, ";")),
				strconv.Itoa(ln.TotalQty),
				strconv.FormatFloat(ln.UnitMassKG, 'f', 6, 64),
				strconv.FormatFloat(ln.TotalMassKG, 'f', 6, 64),
				strconv.FormatFloat(ln.UnitCostEUR, 'f', 2, 64),
				strconv.FormatFloat(ln.TotalCostEUR, 'f', 2, 64),
				sanitizeCSVCell(strings.Join(ln.Compliance, ";")),
			})
		}
	}
	w.Flush()
	return buf.String()
}

// FormatMarkdown renders a concise Markdown BOM and mass-properties summary table.
func FormatMarkdown(r *BOMReport) string {
	if r == nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# Bill of Materials\n\n")
	fmt.Fprintf(&sb, "- **Unique Parts:** %d | **Total Qty:** %d\n", r.TotalUniqueParts, r.TotalQuantity)
	fmt.Fprintf(&sb, "- **Total Mass:** %.4f kg | **Total Cost:** %.2f EUR\n", r.TotalMassKG, r.TotalCostEUR)
	fmt.Fprintf(&sb, "- **Center of Gravity:** (%.4f, %.4f, %.4f) m\n", r.CenterOfGravityM[0], r.CenterOfGravityM[1], r.CenterOfGravityM[2])
	if r.SHA256 != "" {
		fmt.Fprintf(&sb, "- **SHA-256:** `%s`\n", r.SHA256)
	}
	sb.WriteString("\n| Part Number | Manufacturer | Category | RefDes | Qty | Total Mass (kg) | Total Cost (EUR) |\n")
	sb.WriteString("| :--- | :--- | :--- | :--- | ---: | ---: | ---: |\n")
	for _, ln := range r.Lines {
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %d | %.4f | %.2f |\n",
			escapeMD(ln.PartNumber),
			escapeMD(ln.Manufacturer),
			escapeMD(ln.Category),
			escapeMD(strings.Join(ln.RefDes, ", ")),
			ln.TotalQty,
			ln.TotalMassKG,
			ln.TotalCostEUR,
		)
	}
	return sb.String()
}

func sanitizeCSVCell(s string) string {
	if s == "" {
		return ""
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

func escapeMD(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.ReplaceAll(s, "|", "\\|")
}

func isFiniteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}
