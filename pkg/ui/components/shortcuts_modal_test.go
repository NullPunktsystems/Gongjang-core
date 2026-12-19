package components

import (
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/schema"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestShortcutsModalGroupingFilteringAndLayout(t *testing.T) {
	t.Parallel()

	cmds := []schema.CommandDef{
		{ID: "file.save", Category: "File", Title: "Save Project", Shortcut: "Ctrl+S"},
		{ID: "file.export", Category: "File", Title: "Export STEP"}, // No shortcut: excluded
		{ID: "view.3d", Category: "View", Title: "3D Viewport", Shortcut: "1", Keywords: []string{"cad"}},
		{ID: "tools.plugins", Category: "Tools", Title: "Plugins Manager", Shortcut: "Ctrl+Shift+P"},
	}

	rows := buildShortcutRows(cmds, "")
	// 3 categories + 3 shortcut commands = 6 rows (file.export omitted).
	if len(rows) != 6 {
		t.Fatalf("expected 6 rows (3 headers + 3 commands), got %d: %+v", len(rows), rows)
	}
	if !rows[0].isHeader || rows[0].category != "File" || rows[1].shortcut != "Ctrl+S" {
		t.Fatalf("unexpected first group: %+v", rows[:2])
	}

	filtered := buildShortcutRows(cmds, "cad")
	if len(filtered) != 2 || filtered[1].title != "3D Viewport" {
		t.Fatalf("expected keyword match for 'cad', got %+v", filtered)
	}

	var modal ShortcutsModal
	if modal.IsOpen() {
		t.Fatalf("modal should start closed")
	}
	modal.Toggle()
	if !modal.IsOpen() {
		t.Fatalf("Toggle should open modal")
	}

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.Dark = false
			th.Pal = theme.TechnicalDaylight()
		}
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1440, 900)),
		}
		dims := modal.Layout(gtx, th, "Keyboard Shortcuts", cmds)
		if dims.Size != image.Pt(1440, 900) {
			t.Fatalf("dark=%v: got dims %+v, want (1440, 900)", dark, dims.Size)
		}
	}

	// Esc dismiss via input.Router.
	var router input.Router
	th := theme.New()
	render := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1440, 900)),
		}
		modal.Layout(gtx, th, "Keyboard Shortcuts", cmds)
		router.Frame(&ops)
	}
	render()
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	render()
	if modal.IsOpen() {
		t.Fatalf("expected Esc press to dismiss ShortcutsModal")
	}
}
