package materials

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxImportBytes bounds all material import parsers to 8 MiB to prevent memory DoS.
const MaxImportBytes int64 = 8 * 1024 * 1024

func readBounded(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, fmt.Errorf("nil reader: %w", ErrUnsupportedInput)
	}
	lr := io.LimitReader(r, MaxImportBytes+1)
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, fmt.Errorf("read import payload: %w", err)
	}
	if int64(len(data)) > MaxImportBytes {
		return nil, fmt.Errorf("payload exceeds %d bytes: %w", MaxImportBytes, ErrImportTooLarge)
	}
	return data, nil
}

// ValidateImportPath rejects null bytes and directory traversal segments ("..").
func ValidateImportPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("empty or null-containing path: %w", ErrUnsafePath)
	}
	slashed := filepath.ToSlash(path)
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal segment %q: %w", seg, ErrUnsafePath)
		}
	}
	clean := filepath.Clean(path)
	return clean, nil
}

// ImportFile reads and parses a bounded material file (<= 8 MiB) using format
// ("auto", "json", "csv", "matml", "fcmat") or file extension detection.
func ImportFile(path string, format string) ([]EngineeringMaterial, error) {
	clean, err := ValidateImportPath(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", clean, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%q is a directory: %w", clean, ErrUnsafePath)
	}
	if info.Size() > MaxImportBytes {
		return nil, fmt.Errorf("%q size %d exceeds %d: %w", clean, info.Size(), MaxImportBytes, ErrImportTooLarge)
	}
	f, err := os.Open(clean)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", clean, err)
	}
	defer f.Close()

	hint := format
	if hint == "" || strings.EqualFold(hint, "auto") {
		hint = clean
	}
	return ImportAuto(hint, f)
}

// ImportAuto dispatches to MatML, FCMat, CSV, or JSON based on format name or filename.
func ImportAuto(formatOrName string, r io.Reader) ([]EngineeringMaterial, error) {
	key := strings.ToLower(strings.TrimSpace(formatOrName))
	ext := strings.ToLower(filepath.Ext(key))
	switch {
	case key == "matml" || key == "xml" || ext == ".xml" || ext == ".matml":
		return ImportMatML(r)
	case key == "fcmat" || key == "ini" || ext == ".fcmat":
		return ImportFCMat(r)
	case key == "csv" || ext == ".csv":
		return ImportCSV(r)
	case key == "json" || ext == ".json":
		return ImportJSON(r)
	default:
		return nil, fmt.Errorf("unknown format %q: %w", formatOrName, ErrUnsupportedInput)
	}
}

// ImportAndRegister parses materials from r and registers every valid material into the catalog.
func (c *EngineeringCatalog) ImportAndRegister(formatOrName string, r io.Reader) ([]EngineeringMaterial, error) {
	mats, err := ImportAuto(formatOrName, r)
	if err != nil {
		return nil, err
	}
	for _, m := range mats {
		if err := c.Register(m); err != nil {
			return nil, fmt.Errorf("register imported material %q: %w", m.ID, err)
		}
	}
	return mats, nil
}

// --- JSON Import & Export ---

// ImportJSON parses a single JSON EngineeringMaterial object, a JSON array of Materials,
// or an object envelope {"materials": [...]}.
func ImportJSON(r io.Reader) ([]EngineeringMaterial, error) {
	raw, err := readBounded(r)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty json payload: %w", ErrInvalidMaterial)
	}

	var mats []EngineeringMaterial
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &mats); err != nil {
			return nil, fmt.Errorf("parse json array: %w", err)
		}
	case '{':
		var env struct {
			Materials []EngineeringMaterial `json:"materials"`
		}
		if err := json.Unmarshal(trimmed, &env); err == nil && len(env.Materials) > 0 {
			mats = env.Materials
		} else {
			var single EngineeringMaterial
			if err := json.Unmarshal(trimmed, &single); err != nil {
				return nil, fmt.Errorf("parse json material: %w", err)
			}
			mats = []EngineeringMaterial{single}
		}
	default:
		return nil, fmt.Errorf("json must start with '{' or '[': %w", ErrInvalidMaterial)
	}

	return finalizeImported(mats, "JSON Import")
}

// ExportJSON writes materials as formatted JSON for lossless round-trip persistence.
func ExportJSON(w io.Writer, mats []EngineeringMaterial) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(mats); err != nil {
		return fmt.Errorf("encode json materials: %w", err)
	}
	return nil
}

// --- CSV Import & Export ---

var csvExportHeader = []string{
	"id", "name", "category", "standard", "source",
	"density_kg_m3", "youngs_modulus_gpa", "shear_modulus_gpa", "poisson_ratio",
	"yield_strength_mpa", "ultimate_strength_mpa", "fatigue_endurance_mpa",
	"thermal_conductivity_w_mk", "cte_micro_per_k", "max_service_temp_k",
	"dielectric_er", "dielectric_tan_delta", "is_composite", "notes",
}

// ImportCSV parses header-mapped CSV records into validated Materials.
func ImportCSV(r io.Reader) ([]EngineeringMaterial, error) {
	raw, err := readBounded(r)
	if err != nil {
		return nil, err
	}
	cr := csv.NewReader(bytes.NewReader(raw))
	cr.TrimLeadingSpace = true
	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse csv: %w", err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("csv requires header and at least one row: %w", ErrInvalidMaterial)
	}

	colIdx := make(map[string]int, len(records[0]))
	for i, h := range records[0] {
		key := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		colIdx[key] = i
	}

	get := func(row []string, keys ...string) string {
		for _, k := range keys {
			if idx, ok := colIdx[k]; ok && idx < len(row) {
				return strings.TrimSpace(row[idx])
			}
		}
		return ""
	}
	getFloat := func(row []string, def float64, keys ...string) (float64, error) {
		val := get(row, keys...)
		if val == "" {
			return def, nil
		}
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid float %q for %s: %w", val, keys[0], err)
		}
		return f, nil
	}

	mats := make([]EngineeringMaterial, 0, len(records)-1)
	for rowNum, row := range records[1:] {
		name := get(row, "name", "material_name")
		id := get(row, "id", "material_id")
		if id == "" && name == "" {
			continue
		}
		if id == "" {
			id = normalizeID(name)
		}
		if name == "" {
			name = id
		}

		rho, err := getFloat(row, 0, "density_kg_m3", "density")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		eGPa, err := getFloat(row, 0, "youngs_modulus_gpa", "youngs_modulus", "e_gpa")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		gGPa, err := getFloat(row, 0, "shear_modulus_gpa", "g_gpa")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		nu, err := getFloat(row, 0.30, "poisson_ratio", "nu")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		ys, err := getFloat(row, 0, "yield_strength_mpa", "yield_mpa")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		uts, err := getFloat(row, 0, "ultimate_strength_mpa", "uts_mpa")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		fat, err := getFloat(row, 0, "fatigue_endurance_mpa", "fatigue_mpa")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		kVal, err := getFloat(row, 0, "thermal_conductivity_w_mk", "thermal_conductivity")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		cte, err := getFloat(row, 0, "cte_micro_per_k", "cte")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		tMax, err := getFloat(row, 400, "max_service_temp_k", "max_temp_k")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		er, err := getFloat(row, 0, "dielectric_er", "er")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}
		tanD, err := getFloat(row, 0, "dielectric_tan_delta", "tan_delta")
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowNum+2, err)
		}

		isComp := strings.EqualFold(get(row, "is_composite"), "true") || get(row, "is_composite") == "1"
		cat := ParseCategory(get(row, "category"))
		if cat == CategoryComposite {
			isComp = true
		}

		mats = append(mats, EngineeringMaterial{
			ID:                     id,
			Name:                   name,
			Category:               cat,
			Standard:               get(row, "standard", "spec"),
			Source:                 get(row, "source"),
			DensityKgM3:            rho,
			YoungsModulusGPa:       eGPa,
			ShearModulusGPa:        gGPa,
			PoissonRatio:           nu,
			YieldStrengthMPa:       ys,
			UltimateStrengthMPa:    uts,
			FatigueEnduranceMPa:    fat,
			ThermalConductivityWMK: kVal,
			CTEMicroPerK:           cte,
			MaxServiceTempK:        tMax,
			DielectricEr:           er,
			DielectricTanDelta:     tanD,
			IsComposite:            isComp,
			Notes:                  get(row, "notes", "description"),
		})
	}

	return finalizeImported(mats, "CSV Import")
}

// ExportCSV writes materials as a clean header-mapped CSV table.
func ExportCSV(w io.Writer, mats []EngineeringMaterial) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(csvExportHeader); err != nil {
		return fmt.Errorf("write csv header: %w", err)
	}
	fmtF := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, m := range mats {
		rec := []string{
			m.ID,
			m.Name,
			string(m.Category),
			m.Standard,
			m.Source,
			fmtF(m.DensityKgM3),
			fmtF(m.YoungsModulusGPa),
			fmtF(m.ShearModulusGPa),
			fmtF(m.PoissonRatio),
			fmtF(m.YieldStrengthMPa),
			fmtF(m.UltimateStrengthMPa),
			fmtF(m.FatigueEnduranceMPa),
			fmtF(m.ThermalConductivityWMK),
			fmtF(m.CTEMicroPerK),
			fmtF(m.MaxServiceTempK),
			fmtF(m.DielectricEr),
			fmtF(m.DielectricTanDelta),
			strconv.FormatBool(m.IsComposite),
			m.Notes,
		}
		if err := cw.Write(rec); err != nil {
			return fmt.Errorf("write csv row %q: %w", m.ID, err)
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("flush csv: %w", err)
	}
	return nil
}

// --- FreeCAD .FCMat INI Importer ---

// ImportFCMat parses a FreeCAD .FCMat INI card with unit-aware quantity parsing.
func ImportFCMat(r io.Reader) ([]EngineeringMaterial, error) {
	raw, err := readBounded(r)
	if err != nil {
		return nil, err
	}
	kv := make(map[string]string, 32)
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "[") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:eq]))
		v := strings.TrimSpace(line[eq+1:])
		if v != "" {
			kv[k] = v
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("scan fcmat: %w", err)
	}
	if len(kv) == 0 {
		return nil, fmt.Errorf("no key=value properties in fcmat: %w", ErrInvalidMaterial)
	}

	name := kv["name"]
	if name == "" {
		name = kv["cardname"]
	}
	id := kv["id"]
	if id == "" {
		id = normalizeID(name)
	}

	m := EngineeringMaterial{
		ID:              id,
		Name:            name,
		Category:        ParseCategory(firstNonEmpty(kv["category"], kv["father"], kv["kindofmaterial"])),
		Standard:        firstNonEmpty(kv["standardcode"], kv["standard"]),
		Source:          firstNonEmpty(kv["source"], "FreeCAD .FCMat"),
		PoissonRatio:    0.30,
		MaxServiceTempK: 420,
		Notes:           kv["description"],
	}

	if v, ok := kv["density"]; ok {
		val, err := parseDensityKgM3(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat Density: %w", err)
		}
		m.DensityKgM3 = val
	}
	if v, ok := kv["youngsmodulus"]; ok {
		val, err := parseModulusGPa(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat YoungsModulus: %w", err)
		}
		m.YoungsModulusGPa = val
	}
	if v, ok := kv["shearmodulus"]; ok {
		if val, err := parseModulusGPa(v); err == nil {
			m.ShearModulusGPa = val
		}
	}
	if v, ok := kv["poissonratio"]; ok {
		val, _, err := parseQuantity(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat PoissonRatio: %w", err)
		}
		m.PoissonRatio = val
	}
	if v, ok := kv["yieldstrength"]; ok {
		val, err := parseStressMPa(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat YieldStrength: %w", err)
		}
		m.YieldStrengthMPa = val
	}
	if v := firstNonEmpty(kv["ultimatetensilestrength"], kv["ultimatestrength"]); v != "" {
		val, err := parseStressMPa(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat UltimateTensileStrength: %w", err)
		}
		m.UltimateStrengthMPa = val
	}
	if v, ok := kv["fatiguestrength"]; ok {
		if val, err := parseStressMPa(v); err == nil {
			m.FatigueEnduranceMPa = val
		}
	}
	if v, ok := kv["thermalconductivity"]; ok {
		val, _, err := parseQuantity(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat ThermalConductivity: %w", err)
		}
		m.ThermalConductivityWMK = val
	}
	if v, ok := kv["thermalexpansioncoefficient"]; ok {
		val, err := parseCTEMicroPerK(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat ThermalExpansionCoefficient: %w", err)
		}
		m.CTEMicroPerK = val
	}
	if v := firstNonEmpty(kv["maxservicetemperature"], kv["maxtemperature"]); v != "" {
		val, err := parseTempK(v)
		if err != nil {
			return nil, fmt.Errorf("fcmat MaxServiceTemperature: %w", err)
		}
		m.MaxServiceTempK = val
	}
	if v, ok := kv["relativepermittivity"]; ok {
		if val, _, err := parseQuantity(v); err == nil {
			m.DielectricEr = val
		}
	}
	if v, ok := kv["losstangent"]; ok {
		if val, _, err := parseQuantity(v); err == nil {
			m.DielectricTanDelta = val
		}
	}

	return finalizeImported([]EngineeringMaterial{m}, "FreeCAD .FCMat")
}

// --- MatML 3.1 XML Importer (XXE & Entity-Expansion Safe) ---

type matMLDoc struct {
	Materials []matMLMaterial `xml:"EngineeringMaterial"`
	Metadata  matMLMetadata   `xml:"Metadata"`
}

type matMLMaterial struct {
	ID          string           `xml:"id,attr"`
	BulkDetails matMLBulkDetails `xml:"BulkDetails"`
}

type matMLBulkDetails struct {
	Name         string              `xml:"Name"`
	Class        matMLClass          `xml:"Class"`
	Description  string              `xml:"Description"`
	PropertyData []matMLPropertyData `xml:"PropertyData"`
}

type matMLClass struct {
	Name string `xml:"Name"`
}

type matMLPropertyData struct {
	PropertyRef string `xml:"property,attr"`
	Data        string `xml:"Data"`
}

type matMLMetadata struct {
	PropertyDetails []matMLPropertyDetails `xml:"PropertyDetails"`
}

type matMLPropertyDetails struct {
	ID    string     `xml:"id,attr"`
	Name  string     `xml:"Name"`
	Units matMLUnits `xml:"Units"`
}

type matMLUnits struct {
	Name string      `xml:"name,attr"`
	Unit []matMLUnit `xml:"Unit"`
}

type matMLUnit struct {
	Name  string `xml:"Name"`
	Power string `xml:"power,attr"`
}

// ImportMatML parses a MatML 3.1 XML document with strict XXE and entity-expansion protection.
func ImportMatML(r io.Reader) ([]EngineeringMaterial, error) {
	raw, err := readBounded(r)
	if err != nil {
		return nil, err
	}

	// Pre-scan token stream to reject DOCTYPE / ENTITY directives before unmarshaling.
	checkDec := xml.NewDecoder(bytes.NewReader(raw))
	checkDec.Strict = true
	checkDec.Entity = map[string]string{}
	for {
		tok, err := checkDec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse matml xml: %w", err)
		}
		if dir, ok := tok.(xml.Directive); ok {
			upper := strings.ToUpper(string(dir))
			if strings.Contains(upper, "DOCTYPE") || strings.Contains(upper, "ENTITY") {
				return nil, fmt.Errorf("matml directive %q not permitted: %w", strings.TrimSpace(string(dir)), ErrUnsafeXML)
			}
		}
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true
	dec.Entity = map[string]string{}
	var doc matMLDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode matml document: %w", err)
	}
	if len(doc.Materials) == 0 {
		return nil, fmt.Errorf("matml document contains no <EngineeringMaterial> elements: %w", ErrInvalidMaterial)
	}

	type propMeta struct {
		name string
		unit string
	}
	metaByID := make(map[string]propMeta, len(doc.Metadata.PropertyDetails))
	for _, pd := range doc.Metadata.PropertyDetails {
		unitStr := strings.TrimSpace(pd.Units.Name)
		if unitStr == "" && len(pd.Units.Unit) > 0 {
			parts := make([]string, 0, len(pd.Units.Unit))
			for _, u := range pd.Units.Unit {
				if u.Power != "" && u.Power != "1" {
					parts = append(parts, u.Name+"^"+u.Power)
				} else {
					parts = append(parts, u.Name)
				}
			}
			unitStr = strings.Join(parts, " ")
		}
		metaByID[pd.ID] = propMeta{
			name: strings.ToLower(strings.TrimSpace(pd.Name)),
			unit: strings.TrimSpace(unitStr),
		}
	}

	mats := make([]EngineeringMaterial, 0, len(doc.Materials))
	for _, xm := range doc.Materials {
		name := strings.TrimSpace(xm.BulkDetails.Name)
		id := strings.TrimSpace(xm.ID)
		if id == "" {
			id = normalizeID(name)
		}
		m := EngineeringMaterial{
			ID:              id,
			Name:            name,
			Category:        ParseCategory(xm.BulkDetails.Class.Name),
			Standard:        "MatML 3.1",
			Source:          "MatML 3.1 Import",
			PoissonRatio:    0.30,
			MaxServiceTempK: 420,
			Notes:           strings.TrimSpace(xm.BulkDetails.Description),
		}
		for _, pd := range xm.BulkDetails.PropertyData {
			meta := metaByID[pd.PropertyRef]
			pName := meta.name
			if pName == "" {
				pName = strings.ToLower(strings.TrimSpace(pd.PropertyRef))
			}
			valWithUnit := strings.TrimSpace(pd.Data)
			if meta.unit != "" && !strings.ContainsAny(valWithUnit, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ/") {
				valWithUnit = valWithUnit + " " + meta.unit
			}

			switch {
			case strings.Contains(pName, "density"):
				v, err := parseDensityKgM3(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q density: %w", name, err)
				}
				m.DensityKgM3 = v
			case strings.Contains(pName, "young") || strings.Contains(pName, "elastic modulus"):
				v, err := parseModulusGPa(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q youngs modulus: %w", name, err)
				}
				m.YoungsModulusGPa = v
			case strings.Contains(pName, "shear modulus"):
				if v, err := parseModulusGPa(valWithUnit); err == nil {
					m.ShearModulusGPa = v
				}
			case strings.Contains(pName, "poisson"):
				v, _, err := parseQuantity(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q poisson ratio: %w", name, err)
				}
				m.PoissonRatio = v
			case strings.Contains(pName, "yield"):
				v, err := parseStressMPa(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q yield strength: %w", name, err)
				}
				m.YieldStrengthMPa = v
			case strings.Contains(pName, "ultimate") || strings.Contains(pName, "tensile strength"):
				v, err := parseStressMPa(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q ultimate strength: %w", name, err)
				}
				m.UltimateStrengthMPa = v
			case strings.Contains(pName, "fatigue") || strings.Contains(pName, "endurance"):
				if v, err := parseStressMPa(valWithUnit); err == nil {
					m.FatigueEnduranceMPa = v
				}
			case strings.Contains(pName, "thermal conductivity"):
				v, _, err := parseQuantity(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q thermal conductivity: %w", name, err)
				}
				m.ThermalConductivityWMK = v
			case strings.Contains(pName, "expansion") || strings.Contains(pName, "cte"):
				v, err := parseCTEMicroPerK(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q cte: %w", name, err)
				}
				m.CTEMicroPerK = v
			case strings.Contains(pName, "service temp") || strings.Contains(pName, "max temp"):
				v, err := parseTempK(valWithUnit)
				if err != nil {
					return nil, fmt.Errorf("matml %q max temp: %w", name, err)
				}
				m.MaxServiceTempK = v
			case strings.Contains(pName, "permittivity") || strings.Contains(pName, "dielectric"):
				if strings.Contains(pName, "loss") || strings.Contains(pName, "tan") {
					if v, _, err := parseQuantity(valWithUnit); err == nil {
						m.DielectricTanDelta = v
					}
				} else if v, _, err := parseQuantity(valWithUnit); err == nil {
					m.DielectricEr = v
				}
			}
		}
		mats = append(mats, m)
	}

	return finalizeImported(mats, "MatML 3.1 Import")
}

// --- Unit Parsing & Finalization Helpers ---

func finalizeImported(mats []EngineeringMaterial, defaultSource string) ([]EngineeringMaterial, error) {
	if len(mats) == 0 {
		return nil, fmt.Errorf("no materials found: %w", ErrInvalidMaterial)
	}
	out := make([]EngineeringMaterial, 0, len(mats))
	for _, m := range mats {
		m.ID = normalizeID(m.ID)
		if m.ID == "" {
			m.ID = normalizeID(m.Name)
		}
		if m.Category == "" {
			m.Category = CategoryCustom
		}
		if m.Source == "" {
			m.Source = defaultSource
		}
		if len(m.TempDeratingCurve) == 0 {
			m.TempDeratingCurve = defaultDeratingCurve(m.MaxServiceTempK)
		}
		if m.ShearModulusGPa == 0 && !m.IsComposite && m.YoungsModulusGPa > 0 {
			m.ShearModulusGPa = m.EffectiveShearModulusGPa()
		}
		if err := m.Validate(); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func parseQuantity(raw string) (float64, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, "", errors.New("empty numeric value")
	}
	// Split leading numeric token from trailing unit string.
	end := 0
	for end < len(s) {
		ch := s[end]
		if (ch >= '0' && ch <= '9') || ch == '.' || ch == '-' || ch == '+' || ch == 'e' || ch == 'E' {
			end++
			continue
		}
		break
	}
	if end == 0 {
		return 0, "", fmt.Errorf("no leading number in %q", raw)
	}
	val, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0, "", fmt.Errorf("parse number %q: %w", s[:end], err)
	}
	unit := strings.ToLower(strings.TrimSpace(s[end:]))
	return val, unit, nil
}

func parseDensityKgM3(raw string) (float64, error) {
	v, u, err := parseQuantity(raw)
	if err != nil {
		return 0, err
	}
	switch {
	case strings.Contains(u, "g/cm") || strings.Contains(u, "g/cc") || strings.Contains(u, "g cm^-3"):
		return v * 1000.0, nil
	case strings.Contains(u, "lb/in"):
		return v * 27679.9047, nil
	default:
		return v, nil
	}
}

func parseModulusGPa(raw string) (float64, error) {
	v, u, err := parseQuantity(raw)
	if err != nil {
		return 0, err
	}
	switch {
	case strings.Contains(u, "gpa"):
		return v, nil
	case strings.Contains(u, "mpa"):
		return v / 1e3, nil
	case strings.Contains(u, "kpa"):
		return v / 1e6, nil
	case strings.Contains(u, "pa"):
		return v / 1e9, nil
	case strings.Contains(u, "msi"):
		return v * 6.894757, nil
	default:
		// Heuristic: if unitless and > 10000, assume MPa; if > 1e7, assume Pa.
		if v > 1e7 {
			return v / 1e9, nil
		}
		if v > 5000 {
			return v / 1e3, nil
		}
		return v, nil
	}
}

func parseStressMPa(raw string) (float64, error) {
	v, u, err := parseQuantity(raw)
	if err != nil {
		return 0, err
	}
	switch {
	case strings.Contains(u, "gpa"):
		return v * 1e3, nil
	case strings.Contains(u, "mpa"):
		return v, nil
	case strings.Contains(u, "kpa"):
		return v / 1e3, nil
	case strings.Contains(u, "pa"):
		return v / 1e6, nil
	case strings.Contains(u, "ksi"):
		return v * 6.894757, nil
	case strings.Contains(u, "psi"):
		return v * 0.006894757, nil
	default:
		if v > 1e5 {
			return v / 1e6, nil
		}
		return v, nil
	}
}

func parseCTEMicroPerK(raw string) (float64, error) {
	v, u, err := parseQuantity(raw)
	if err != nil {
		return 0, err
	}
	if strings.Contains(u, "um") || strings.Contains(u, "µm") || strings.Contains(u, "1e-6") || strings.Contains(u, "ppm") {
		return v, nil
	}
	if v != 0 && v > -0.01 && v < 0.01 {
		return v * 1e6, nil
	}
	return v, nil
}

func parseTempK(raw string) (float64, error) {
	v, u, err := parseQuantity(raw)
	if err != nil {
		return 0, err
	}
	if strings.Contains(u, "c") && !strings.Contains(u, "k") {
		return v + 273.15, nil
	}
	if strings.Contains(u, "f") {
		return (v-32.0)*5.0/9.0 + 273.15, nil
	}
	return v, nil
}
