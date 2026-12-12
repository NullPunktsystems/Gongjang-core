package cmm

import (
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestCMMGenerateAndExports(t *testing.T) {
	pkg := Generate(InspectionSpec{
		AssemblyID:          "HOUSING-01",
		RevisionID:          "A",
		DefaultProfileTolMM: 0.15,
		Features: []InspectionPoint{
			{FeatureID: "BORE_1", PosMM: math3d.Vec3{X: 120, Y: 40, Z: 15}, Normal: math3d.Vec3{Z: 2}},
			{FeatureID: "PAD_2", PosMM: math3d.Vec3{X: 250, Y: -30, Z: 0}, Normal: math3d.Vec3{Y: -1}},
		},
	})
	if len(pkg.Points) != 5 {
		t.Fatalf("expected 3 default datums + 2 features = 5 points, got %d", len(pkg.Points))
	}
	if pkg.Points[3].Normal.Z != 1.0 {
		t.Fatalf("expected normalized normal, got %+v", pkg.Points[3].Normal)
	}

	csvOut, err := pkg.ExportCSV()
	if err != nil || !strings.Contains(string(csvOut), "BORE_1") {
		t.Fatalf("ExportCSV failed: err=%v", err)
	}
	qifOut, err := pkg.ExportQIF()
	if err != nil || !strings.Contains(string(qifOut), "<QIFDocument") {
		t.Fatalf("ExportQIF failed: err=%v", err)
	}
	dmisOut, err := pkg.ExportDMIS()
	if err != nil || !strings.Contains(string(dmisOut), "DMISMN/'HOUSING-01_QA_INSPECTION',05.3") {
		t.Fatalf("ExportDMIS failed: err=%v", err)
	}
}
