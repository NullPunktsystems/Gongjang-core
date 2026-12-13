package livery

import (
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestResolveMaterialSkipsSubZoningForPlainUniformLiveries(t *testing.T) {
	t.Parallel()

	bbox := math3d.BBox3{
		Min: math3d.Vec3{X: 0, Y: -1, Z: -1},
		Max: math3d.Vec3{X: 10, Y: 1, Z: 1},
	}
	nrm := math3d.Vec3{X: 0, Y: 1, Z: 0}
	pts := []math3d.Vec3{
		{X: 0.4, Y: 0, Z: 0}, // xFrac = 0.04 (< 0.13)
		{X: 5.0, Y: 0, Z: 0}, // xFrac = 0.50 (mid)
		{X: 9.6, Y: 0, Z: 0}, // xFrac = 0.96 (> 0.88)
	}

	plainCases := []*LiverySpec{
		nil,
		{ID: "blank", BaseScheme: "blank", ComponentMaterials: map[string]string{"fuselage": "cad_primer_gray", "radome": "quartz_radome", "aft_deck": "ti_6al_4v_raw"}},
		{ID: "primer", BaseScheme: "primer", ComponentMaterials: map[string]string{"fuselage": "cad_primer_gray", "radome": "quartz_radome", "aft_deck": "ti_6al_4v_raw"}},
		{ID: "bare_metal", BaseScheme: "bare_metal", ComponentMaterials: map[string]string{"fuselage": "al_2024_polished", "radome": "quartz_radome", "aft_deck": "ti_6al_4v_raw"}},
	}

	for _, liv := range plainCases {
		base := ResolveMaterial(liv, "fuselage", pts[1], nrm, bbox)
		for _, p := range pts {
			got := ResolveMaterial(liv, "fuselage", p, nrm, bbox)
			if got.ID != base.ID || got.Albedo != base.Albedo {
				t.Fatalf("livery %+v at X=%.1f: got %s (%v), want uniform %s (%v)", liv, p.X, got.ID, got.Albedo, base.ID, base.Albedo)
			}
		}
	}
}
