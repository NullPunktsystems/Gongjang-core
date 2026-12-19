package components

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestBuildDiscreteMassRows(t *testing.T) {
	t.Parallel()

	th := theme.New()
	clicks := map[string]*widget.Clickable{}
	sliders := map[string]*widget.Float{}
	hooks := DiscreteMassHooks{
		OnAdd:    func() {},
		OnDelete: func(int) {},
		OnUpdate: func(int, DiscreteMassEntry) {},
		Click: func(key string) *widget.Clickable {
			if c, ok := clicks[key]; ok {
				return c
			}
			c := new(widget.Clickable)
			clicks[key] = c
			return c
		},
		Slider: func(key string) *widget.Float {
			if fl, ok := sliders[key]; ok {
				return fl
			}
			fl := new(widget.Float)
			sliders[key] = fl
			return fl
		},
	}

	items := []DiscreteMassEntry{
		{ID: "bat_1", Name: "Main Battery", DryMassKg: 2.5, FuelMassKg: 0.0, CGCAD: math3d.Vec3{X: 0.8, Y: 0, Z: -0.05}},
		{ID: "tank_1", Name: "Fuel Tank", DryMassKg: 1.2, FuelMassKg: 6.4, CGCAD: math3d.Vec3{X: 1.4, Y: 0, Z: 0.0}},
	}
	rows := BuildDiscreteMassRows(th, items, hooks)
	// 1 add button + 6 rows per item = 13 rows.
	if len(rows) != 13 {
		t.Fatalf("len(rows) = %d, want 13", len(rows))
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(320, 32)),
	}
	for i, row := range rows {
		dims := row(gtx)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Errorf("row %d rendered zero dims: %+v", i, dims.Size)
		}
	}
}

func TestBuildDiscreteMassRowsUnitsAndUnclampedCG(t *testing.T) {
	t.Parallel()

	for _, unitSys := range []int{0, 1, 2} {
		th := theme.New()
		for k := 0; k < unitSys; k++ {
			th.CycleUnits()
		}
		clicks := map[string]*widget.Clickable{}
		sliders := map[string]*widget.Float{}
		hooks := DiscreteMassHooks{
			Click: func(key string) *widget.Clickable {
				if c, ok := clicks[key]; ok {
					return c
				}
				c := new(widget.Clickable)
				clicks[key] = c
				return c
			},
			Slider: func(key string) *widget.Float {
				if fl, ok := sliders[key]; ok {
					return fl
				}
				fl := new(widget.Float)
				sliders[key] = fl
				return fl
			},
		}

		// Sub-kg micro-UAV mass + large airliner CG X=42m (> legacy 25m clamp).
		items := []DiscreteMassEntry{
			{ID: "uav_fc", Name: "Flight Controller", DryMassKg: 0.45, FuelMassKg: 0.0, CGCAD: math3d.Vec3{X: 42.0, Y: -15.0, Z: 6.5}},
		}
		rows := BuildDiscreteMassRows(th, items, hooks)
		if len(rows) != 7 {
			t.Fatalf("len(rows) = %d, want 7", len(rows))
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Constraints: layout.Exact(image.Pt(320, 52)),
		}
		for _, row := range rows {
			row(gtx)
		}
		// CG X=42m must not be clamped to the right edge (1.0) of a 25m range.
		cgxFl := sliders["mi_0_uav_fc_cgx"]
		if cgxFl == nil || cgxFl.Value >= 0.99 {
			t.Fatalf("units=%v: CG X=42m slider norm = %v, appears clamped to old 25m cap", th.Units, cgxFl)
		}
	}
}
