package viewport

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/units"
)

func TestComputeMeasureDeltaAndSummary(t *testing.T) {
	t.Parallel()

	a := math3d.Vec3{X: 0, Y: 0, Z: 0}
	b := math3d.Vec3{X: 3, Y: 4, Z: 0}
	r := ComputeMeasureDelta(a, b, "PartA", "PartB")
	if !r.Valid || math.Abs(r.DistM-5.0) > 1e-9 {
		t.Fatalf("ComputeMeasureDelta = %+v, want DistM=5", r)
	}
	if s := FormatMeasureSummary(r, units.SystemSI); s == "" || s == "CALIPER: —" {
		t.Fatalf("unexpected summary: %q", s)
	}

	// Non-finite rejection.
	bad := ComputeMeasureDelta(math3d.Vec3{X: math.NaN()}, b, "A", "B")
	if bad.Valid {
		t.Fatalf("expected invalid readout for NaN point, got %+v", bad)
	}
}

func TestViewportBackendSelectionFallback(t *testing.T) {
	t.Parallel()

	res := ResolveViewportBackend("linux", "swrast", ViewportBackendFactory{})
	if res.BackendID != ViewportBackendSWRast {
		t.Fatalf("forced swrast BackendID = %q, want %q", res.BackendID, ViewportBackendSWRast)
	}
	resMac := ResolveViewportBackend("darwin", "vulkan", ViewportBackendFactory{})
	if resMac.BackendID != ViewportBackendSWRast || !resMac.IsFallback {
		t.Fatalf("incompatible OS fallback = %+v, want swrast fallback", resMac)
	}
}
