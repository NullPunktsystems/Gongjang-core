package components_test

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

type stubPropStore struct {
	floats  map[string]float64
	bools   map[string]bool
	texts   map[string]string
	actions []string
}

func (s *stubPropStore) GetFloat(key string) float64    { return s.floats[key] }
func (s *stubPropStore) SetFloat(key string, v float64) { s.floats[key] = v }
func (s *stubPropStore) GetBool(key string) bool        { return s.bools[key] }
func (s *stubPropStore) SetBool(key string, v bool)     { s.bools[key] = v }
func (s *stubPropStore) GetText(key string) string      { return s.texts[key] }
func (s *stubPropStore) Action(key string)              { s.actions = append(s.actions, key) }

func newTestGtx(w, h int) layout.Context {
	return layout.Context{
		Ops: new(op.Ops),
		Metric: unit.Metric{
			PxPerDp: 1,
			PxPerSp: 1,
		},
		Constraints: layout.Constraints{
			Max: image.Pt(w, h),
		},
	}
}

func bothThemes() []*theme.Theme {
	dark := theme.New()
	light := theme.New()
	light.ToggleTheme()
	return []*theme.Theme{dark, light}
}

func TestExportFormatBarLayout(t *testing.T) {
	formats := []schema.ExportFormatDef{
		{ID: "gerber", Label: "Gerber", Extension: ".gbr", CommandID: "export.gerber", Primary: true},
		{ID: "bom", Label: "BOM", Extension: ".csv", CommandID: "export.bom"},
		{ID: "step", Label: "STEP", Extension: ".step", CommandID: "export.step"},
	}

	for _, th := range bothThemes() {
		gtx := newTestGtx(640, 48)
		clicks := make([]widget.Clickable, len(formats))
		var primaryClk widget.Clickable
		dims := components.ExportFormatBar(gtx, th, formats, "gerber", clicks, &primaryClk, nil, nil)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("ExportFormatBar returned empty dimensions: %+v", dims.Size)
		}
	}
}

func TestSchemaToolRailLayout(t *testing.T) {
	defs := []schema.ToolRailItemDef{
		{ID: "select", Icon: "select", Label: "SEL", Tooltip: "Select tool", Shortcut: "Esc", CommandID: "tool.select"},
		{ID: "route", Icon: "route", Label: "RTE", Tooltip: "Route trace", Shortcut: "X", CommandID: "tool.route", SeparatorBefore: true},
		{ID: "custom", Icon: "unknown_icon", Label: "CST", CommandID: "tool.custom"},
		{ID: "settings", Icon: "settings", Label: "SET", Tooltip: "Settings", CommandID: "app.settings", PinBottom: true},
	}

	var rail components.SchemaToolRailState
	for _, th := range bothThemes() {
		gtx := newTestGtx(400, 500)
		dims := components.SchemaToolRail(gtx, th, &rail, defs, "select", nil)
		if dims.Size.X != 42 || dims.Size.Y != 500 {
			t.Fatalf("SchemaToolRail dims = %+v, want (42, 500)", dims.Size)
		}
	}
}

func TestSchemaInspectorLayout(t *testing.T) {
	cats := []schema.PropCategoryDef{
		{
			Title:    "Geometry",
			Expanded: true,
			Rows: []schema.PropRowDef{
				{Key: "wing.span", Label: "Wingspan", Unit: "m", Editor: "stepper", Min: 2, Max: 40, Step: 0.5},
				{Key: "wing.sweep", Label: "Sweep", Unit: "deg", Editor: "slider", Min: 0, Max: 65, Step: 1},
				{Key: "wing.mirror", Label: "Mirror", Editor: "toggle"},
				{Key: "wing.area", Label: "Planform", Unit: "m^2", Editor: "readonly"},
				{Key: "wing.reset", Label: "Reset Wing", Editor: "action"},
			},
		},
		{
			Title:    "Collapsed Section",
			Expanded: false,
			Rows: []schema.PropRowDef{
				{Key: "hidden.row", Label: "Hidden", Editor: "readonly"},
			},
		},
	}

	store := &stubPropStore{
		floats: map[string]float64{"wing.span": 12.5, "wing.sweep": 32},
		bools:  map[string]bool{"wing.mirror": true},
		texts:  map[string]string{"wing.area": "28.4", "wing.reset": "Reset"},
	}

	var state components.SchemaInspectorState
	for _, th := range bothThemes() {
		gtx := newTestGtx(304, 480)
		dims := components.SchemaInspector(gtx, th, &state, cats, store)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("SchemaInspector returned empty dimensions: %+v", dims.Size)
		}
	}
}

type stubEnumPropStore struct {
	stubPropStore
	enumOpts map[string][]string
}

func (s *stubEnumPropStore) GetEnumOptions(key string) []string { return s.enumOpts[key] }
func (s *stubEnumPropStore) SetEnum(key, val string)            { s.texts[key] = val }

func TestSchemaInspectorUnitsAndPropEnum(t *testing.T) {
	cats := []schema.PropCategoryDef{
		{
			Title:    "Units & Enum",
			Expanded: true,
			Rows: []schema.PropRowDef{
				{Key: "wing.span", Label: "Semi-Span", Unit: "length", Editor: "stepper", Min: 0.5, Max: 60, Step: 0.25},
				{Key: "mass.dry", Label: "Dry Mass", Unit: "mass", Editor: "slider", Min: 0, Max: 50, Step: 0.01},
				{Key: "wing.airfoil", Label: "Airfoil", Editor: "PropEnum"},
				{Key: "mass.total", Label: "Gross Mass", Unit: "mass", Editor: "readonly"},
			},
		},
	}

	store := &stubEnumPropStore{
		stubPropStore: stubPropStore{
			floats: map[string]float64{"wing.span": 12.0, "mass.dry": 0.45},
			texts:  map[string]string{"wing.airfoil": "NACA 2412", "mass.total": "0.45"},
		},
		enumOpts: map[string][]string{
			"wing.airfoil": {"NACA 0012", "NACA 2412", "NACA 4415"},
		},
	}

	var state components.SchemaInspectorState
	for u := 0; u < 3; u++ {
		th := theme.New()
		for k := 0; k < u; k++ {
			th.CycleUnits()
		}
		gtx := newTestGtx(304, 480)
		dims := components.SchemaInspector(gtx, th, &state, cats, store)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Fatalf("SchemaInspector(units=%v) returned empty dimensions: %+v", th.Units, dims.Size)
		}
	}
}
