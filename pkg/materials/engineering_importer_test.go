package materials_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ingeniumware/gongjang-core/pkg/materials"
)

func TestImportMatML(t *testing.T) {
	t.Parallel()

	sample := `<?xml version="1.0" encoding="UTF-8"?>
<MatML_Doc>
  <EngineeringMaterial id="custom_ti_sheet">
    <BulkDetails>
      <Name>Custom Ti-6Al-4V Sheet</Name>
      <Class><Name>Titanium</Name></Class>
      <Description>Test MatML 3.1 titanium import</Description>
      <PropertyData property="pr_rho"><Data>4.43</Data></PropertyData>
      <PropertyData property="pr_e"><Data>113800</Data></PropertyData>
      <PropertyData property="pr_nu"><Data>0.34</Data></PropertyData>
      <PropertyData property="pr_ys"><Data>880</Data></PropertyData>
      <PropertyData property="pr_uts"><Data>950</Data></PropertyData>
      <PropertyData property="pr_k"><Data>6.7</Data></PropertyData>
      <PropertyData property="pr_cte"><Data>8.6</Data></PropertyData>
      <PropertyData property="pr_tmax"><Data>400</Data></PropertyData>
    </BulkDetails>
  </EngineeringMaterial>
  <Metadata>
    <PropertyDetails id="pr_rho"><Name>Density</Name><Units name="g/cm^3"/></PropertyDetails>
    <PropertyDetails id="pr_e"><Name>Young's Modulus</Name><Units name="MPa"/></PropertyDetails>
    <PropertyDetails id="pr_nu"><Name>Poisson Ratio</Name><Units name="-"/></PropertyDetails>
    <PropertyDetails id="pr_ys"><Name>Yield Strength</Name><Units name="MPa"/></PropertyDetails>
    <PropertyDetails id="pr_uts"><Name>Ultimate Tensile Strength</Name><Units name="MPa"/></PropertyDetails>
    <PropertyDetails id="pr_k"><Name>Thermal Conductivity</Name><Units name="W/m/K"/></PropertyDetails>
    <PropertyDetails id="pr_cte"><Name>Thermal Expansion Coefficient</Name><Units name="um/m/K"/></PropertyDetails>
    <PropertyDetails id="pr_tmax"><Name>Max Service Temp</Name><Units name="C"/></PropertyDetails>
  </Metadata>
</MatML_Doc>`

	mats, err := materials.ImportMatML(strings.NewReader(sample))
	if err != nil {
		t.Fatalf("ImportMatML failed: %v", err)
	}
	if len(mats) != 1 {
		t.Fatalf("expected 1 material, got %d", len(mats))
	}
	m := mats[0]
	if m.ID != "custom_ti_sheet" || m.Category != materials.CategoryTitanium {
		t.Errorf("unexpected id/category: %q / %q", m.ID, m.Category)
	}
	if math.Abs(m.DensityKgM3-4430) > 1.0 {
		t.Errorf("density = %.1f, want 4430", m.DensityKgM3)
	}
	if math.Abs(m.YoungsModulusGPa-113.8) > 0.1 {
		t.Errorf("E = %.2f GPa, want 113.8", m.YoungsModulusGPa)
	}
	if math.Abs(m.MaxServiceTempK-673.15) > 0.5 {
		t.Errorf("MaxServiceTempK = %.2f, want 673.15", m.MaxServiceTempK)
	}
}

func TestImportMatML_RejectsXXEAndEntityBombs(t *testing.T) {
	t.Parallel()

	xxe := `<?xml version="1.0"?>
<!DOCTYPE foo [ <!ENTITY xxe SYSTEM "file:///etc/passwd"> ]>
<MatML_Doc><EngineeringMaterial><BulkDetails><Name>&xxe;</Name></BulkDetails></EngineeringMaterial></MatML_Doc>`

	_, err := materials.ImportMatML(strings.NewReader(xxe))
	if !errors.Is(err, materials.ErrUnsafeXML) {
		t.Fatalf("expected ErrUnsafeXML for XXE payload, got %v", err)
	}
}

func TestImportFCMat(t *testing.T) {
	t.Parallel()

	fcmat := `
; FreeCAD EngineeringMaterial Card
[General]
Name = Al 7075-T651 Custom
Father = Aluminum
StandardCode = AMS 4045
Description = Wingbox spar custom card

[Mechanical]
Density = 2810 kg/m^3
YoungsModulus = 71700 MPa
PoissonRatio = 0.33
YieldStrength = 503 MPa
UltimateTensileStrength = 572 MPa

[Thermal]
ThermalConductivity = 130 W/m/K
ThermalExpansionCoefficient = 23.6 um/m/K
MaxServiceTemperature = 122 C
`
	mats, err := materials.ImportFCMat(strings.NewReader(fcmat))
	if err != nil {
		t.Fatalf("ImportFCMat failed: %v", err)
	}
	if len(mats) != 1 {
		t.Fatalf("expected 1 material, got %d", len(mats))
	}
	m := mats[0]
	if m.Category != materials.CategoryAluminum {
		t.Errorf("category = %q, want aluminum", m.Category)
	}
	if math.Abs(m.YoungsModulusGPa-71.7) > 0.1 {
		t.Errorf("E = %.2f, want 71.7", m.YoungsModulusGPa)
	}
	if math.Abs(m.YieldStrengthMPa-503) > 0.5 {
		t.Errorf("Yield = %.1f, want 503", m.YieldStrengthMPa)
	}
	if math.Abs(m.MaxServiceTempK-395.15) > 0.5 {
		t.Errorf("MaxServiceTempK = %.2f, want 395.15", m.MaxServiceTempK)
	}
}

func TestJSONAndCSVRoundTrip(t *testing.T) {
	t.Parallel()

	sample := materials.DefaultEngineeringCatalog().Search("al_7075", "", 0, 0, 3)
	if len(sample) < 2 {
		t.Fatalf("expected >= 2 sample materials, got %d", len(sample))
	}

	t.Run("JSON round-trip", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		if err := materials.ExportJSON(&buf, sample); err != nil {
			t.Fatalf("ExportJSON: %v", err)
		}
		got, err := materials.ImportJSON(&buf)
		if err != nil {
			t.Fatalf("ImportJSON: %v", err)
		}
		if len(got) != len(sample) {
			t.Fatalf("round-trip len = %d, want %d", len(got), len(sample))
		}
		if got[0].ID != sample[0].ID || math.Abs(got[0].DensityKgM3-sample[0].DensityKgM3) > 0.01 {
			t.Errorf("round-trip mismatch: got %+v vs %+v", got[0], sample[0])
		}
	})

	t.Run("CSV round-trip", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		if err := materials.ExportCSV(&buf, sample); err != nil {
			t.Fatalf("ExportCSV: %v", err)
		}
		got, err := materials.ImportCSV(&buf)
		if err != nil {
			t.Fatalf("ImportCSV: %v", err)
		}
		if len(got) != len(sample) {
			t.Fatalf("round-trip len = %d, want %d", len(got), len(sample))
		}
		if got[0].ID != sample[0].ID || math.Abs(got[0].YoungsModulusGPa-sample[0].YoungsModulusGPa) > 0.01 {
			t.Errorf("csv round-trip mismatch: got %+v vs %+v", got[0], sample[0])
		}
	})
}

func TestImporterBoundsAndSecurity(t *testing.T) {
	t.Parallel()

	t.Run("rejects >8MiB payload", func(t *testing.T) {
		t.Parallel()
		huge := bytes.NewReader(make([]byte, materials.MaxImportBytes+10))
		_, err := materials.ImportJSON(huge)
		if !errors.Is(err, materials.ErrImportTooLarge) {
			t.Fatalf("expected ErrImportTooLarge, got %v", err)
		}
	})

	t.Run("rejects path traversal", func(t *testing.T) {
		t.Parallel()
		_, err := materials.ImportFile("../etc/passwd", "json")
		if !errors.Is(err, materials.ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath, got %v", err)
		}
	})

	t.Run("rejects invalid physics values", func(t *testing.T) {
		t.Parallel()
		badJSON := `{"id":"bad_mat","name":"Bad","density_kg_m3":-10,"youngs_modulus_gpa":70,"poisson_ratio":0.3,"max_service_temp_k":400}`
		_, err := materials.ImportJSON(strings.NewReader(badJSON))
		if !errors.Is(err, materials.ErrInvalidMaterial) {
			t.Fatalf("expected ErrInvalidMaterial, got %v", err)
		}
	})

	t.Run("ImportFile valid JSON", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		p := filepath.Join(dir, "custom.json")
		payload := `{"id":"custom_alloy_x","name":"Custom Alloy X","category":"aluminum","density_kg_m3":2750,"youngs_modulus_gpa":72.5,"poisson_ratio":0.33,"yield_strength_mpa":450,"ultimate_strength_mpa":510,"max_service_temp_k":430}`
		if err := os.WriteFile(p, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		mats, err := materials.ImportFile(p, "auto")
		if err != nil {
			t.Fatalf("ImportFile: %v", err)
		}
		if len(mats) != 1 || mats[0].ID != "custom_alloy_x" {
			t.Fatalf("unexpected imported materials: %+v", mats)
		}
	})
}
