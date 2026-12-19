package cadexport

import (
	"math"
	"strings"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestExportSTEPAP242SanitizesNonFiniteFloats(t *testing.T) {
	asm := Assembly{
		ID:   "nonfinite_test",
		Name: "NonFinite Test",
		Parts: []AssemblyPart{
			{
				ID:   "p1",
				Name: "Part 1",
				Triangles: []Triangle{
					{
						N: math3d.Vec3{X: 0, Y: 0, Z: 1},
						A: math3d.Vec3{X: 0, Y: 0, Z: 0},
						B: math3d.Vec3{X: 100, Y: 0, Z: 0},
						C: math3d.Vec3{X: 0, Y: 100, Z: 0},
					},
					{
						N: math3d.Vec3{X: math.NaN(), Y: math.Inf(1), Z: math.Inf(-1)},
						A: math3d.Vec3{X: math.NaN(), Y: 0, Z: 0},
						B: math3d.Vec3{X: math.Inf(1), Y: 50, Z: 0},
						C: math3d.Vec3{X: 0, Y: math.Inf(-1), Z: 50},
					},
				},
			},
		},
	}

	raw, err := ExportSTEPAP242(asm, STEPPMIOptions{})
	if err != nil {
		t.Fatalf("ExportSTEPAP242: %v", err)
	}
	s := string(raw)
	for _, bad := range []string{"NaN", "Inf", "+Inf", "-Inf"} {
		if strings.Contains(s, bad) {
			t.Fatalf("STEP output contains non-finite literal %q", bad)
		}
	}
	if stepCleanFloat(math.NaN()) != 0 || stepCleanFloat(math.Inf(1)) != 0 || stepCleanFloat(math.Inf(-1)) != 0 {
		t.Fatalf("stepCleanFloat did not sanitize NaN/Inf to 0")
	}
}
