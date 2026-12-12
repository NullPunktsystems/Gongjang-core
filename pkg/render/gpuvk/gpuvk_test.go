package gpuvk

import (
	"math"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/livery"
	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

func TestDefaultEmptyStudioGrid80mMajorMinor(t *testing.T) {
	t.Parallel()

	bb := defaultEmptyGridBBox()
	if bb.Min.X != -40 || bb.Max.X != 40 || bb.Min.Y != -40 || bb.Max.Y != 40 || bb.Min.Z != 0 || bb.Max.Z != 0 {
		t.Fatalf("defaultEmptyGridBBox() = %+v, want [-40..40, -40..40, 0]", bb)
	}

	lines, center := buildGroundGridLines(bb, true)
	if len(lines) < 320 {
		t.Fatalf("expected >= 320 vertices for 80m x 80m 1m/5m grid, got %d", len(lines))
	}
	if center[0] != 0 || center[1] != 0 {
		t.Fatalf("grid center = %v, want [0, 0, z]", center)
	}

	var sawMinor, sawMajor, sawAxis bool
	for i := 0; i < len(lines); i += 2 {
		v := lines[i]
		if math.Abs(float64(v.fadeRadius)-45.0*1.05) > 0.05 && math.Abs(float64(v.fadeRadius)-40.0*1.05) > 0.05 {
			t.Fatalf("unexpected fadeRadius=%v (expected halfExt*1.05)", v.fadeRadius)
		}
		switch {
		case v.a > 0.55:
			sawAxis = true
		case v.a > 0.25:
			sawMajor = true
		case v.a > 0.10:
			sawMinor = true
		}
	}
	if !sawMinor || !sawMajor || !sawAxis {
		t.Fatalf("grid missing contrast tiers: minor=%v major=%v axis=%v", sawMinor, sawMajor, sawAxis)
	}
}

func TestSampleCrispSurfaceMaterialCADPrimerAndOverrides(t *testing.T) {
	t.Parallel()

	bbox := math3d.BBox3{
		Min: math3d.Vec3{X: 0, Y: -2, Z: -1},
		Max: math3d.Vec3{X: 10, Y: 2, Z: 1},
	}
	pos := math3d.Vec3{X: 5, Y: 0, Z: 0.5}
	nrm := math3d.Vec3{X: 0, Y: 0, Z: 1}

	const (
		wantR     = float32(184.0 / 255.0)
		wantG     = float32(192.0 / 255.0)
		wantB     = float32(202.0 / 255.0)
		wantMet   = float32(0.05)
		wantRough = float32(0.62)
	)

	cases := []struct {
		name string
		liv  *livery.LiverySpec
		comp string
	}{
		{name: "nil_fuselage", liv: nil, comp: "fuselage"},
		{name: "nil_nose", liv: nil, comp: "fuselage"},
		{name: "base_scheme_cad_primer", liv: &livery.LiverySpec{ID: "custom", BaseScheme: "cad_primer"}, comp: "fuselage"},
		{name: "base_scheme_blank", liv: &livery.LiverySpec{ID: "custom", BaseScheme: "blank"}, comp: "main_wing"},
		{
			name: "explicit_cad_primer_gray",
			liv: &livery.LiverySpec{
				ID:                 "studio",
				ComponentMaterials: map[string]string{"fuselage": "cad_primer_gray"},
			},
			comp: "fuselage",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := pos
			if tc.name == "nil_nose" {
				p = math3d.Vec3{X: 0.5, Y: 0, Z: 0.2}
			}
			r, g, b, met, rough := sampleCrispSurfaceMaterial(tc.liv, tc.comp, p, nrm, bbox, false)
			if math.Abs(float64(r-wantR)) > 1e-4 || math.Abs(float64(g-wantG)) > 1e-4 || math.Abs(float64(b-wantB)) > 1e-4 {
				t.Errorf("albedo = (%v, %v, %v), want (%v, %v, %v)", r, g, b, wantR, wantG, wantB)
			}
			if met != wantMet || rough != wantRough {
				t.Errorf("PBR = (met=%v, rough=%v), want (%v, %v)", met, rough, wantMet, wantRough)
			}
		})
	}

	// Explicit metallic override on a cad_primer base scheme must be respected.
	metalLiv := &livery.LiverySpec{
		ID:                 "cad_primer",
		BaseScheme:         "cad_primer",
		ComponentMaterials: map[string]string{"fuselage": "al_2024_polished"},
	}
	if isBlankLivery(metalLiv) {
		t.Fatalf("isBlankLivery returned true when explicit ComponentMaterials override is present")
	}
	_, _, _, met, rough := sampleCrispSurfaceMaterial(metalLiv, "fuselage", pos, nrm, bbox, false)
	if met < 0.85 || rough > 0.25 {
		t.Errorf("explicit metallic override got met=%v rough=%v, want polished aluminum (~0.92, ~0.18)", met, rough)
	}
}
