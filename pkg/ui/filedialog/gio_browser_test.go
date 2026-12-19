package filedialog

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestEnforceSaveExtensionAndMatchesFilter(t *testing.T) {
	t.Parallel()

	if got := EnforceSaveExtension("/tmp/wing", "*.aperture"); got != "/tmp/wing.aperture" {
		t.Fatalf("EnforceSaveExtension(no ext) = %q, want /tmp/wing.aperture", got)
	}
	if got := EnforceSaveExtension("/tmp/wing.APERTURE", "*.aperture"); got != "/tmp/wing.APERTURE" {
		t.Fatalf("EnforceSaveExtension(case-insensitive match) = %q", got)
	}
	if got := EnforceSaveExtension("/tmp/wing.stp", "*.step *.stp"); got != "/tmp/wing.stp" {
		t.Fatalf("EnforceSaveExtension(secondary ext) = %q", got)
	}
	if got := EnforceSaveExtension("/tmp/wing.v2", "*.step *.stp"); got != "/tmp/wing.v2.step" {
		t.Fatalf("EnforceSaveExtension(non-matching ext) = %q, want /tmp/wing.v2.step", got)
	}
	if got := EnforceSaveExtension("/tmp/readme", "*.*"); got != "/tmp/readme" {
		t.Fatalf("EnforceSaveExtension(*.*) = %q", got)
	}

	if !MatchesFilter("license.NPLIC", "*.nplic") {
		t.Fatal("MatchesFilter should be case-insensitive")
	}
	if MatchesFilter("notes.txt", "*.nplic") {
		t.Fatal("MatchesFilter should reject non-matching extension")
	}
	if !MatchesFilter("notes.txt", "") {
		t.Fatal("MatchesFilter with empty pattern should match all")
	}
}

func TestGioFallbackBrowserNavigationFilterAndConfirm(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	subDir := filepath.Join(root, "subdir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nplicFile := filepath.Join(root, "workstation.nplic")
	txtFile := filepath.Join(root, "readme.txt")
	nestedFile := filepath.Join(subDir, "airgap.nplic")
	for _, f := range []string{nplicFile, txtFile, nestedFile} {
		if err := os.WriteFile(f, []byte("ok"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var invalidations atomic.Int32
	var gotPath string
	var gotErr error
	b := NewBrowser(func() { invalidations.Add(1) })
	b.Open(Request{
		Mode:        ModeOpen,
		Title:       "Load License",
		InitialDir:  root,
		FilterLabel: "Nullpunkt License (*.nplic)",
		Pattern:     "*.nplic",
	}, func(p string, err error) {
		gotPath = p
		gotErr = err
	})

	if !b.IsOpen() {
		t.Fatal("expected browser to be open")
	}
	if b.CurrentDir() != root {
		t.Fatalf("CurrentDir = %q, want %q", b.CurrentDir(), root)
	}

	// Filtered listing should include subdir/ and workstation.nplic, excluding readme.txt.
	entries := b.Entries()
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Name != "subdir" || entries[1].Name != "workstation.nplic" {
		t.Fatalf("filtered entries = %+v, want [subdir/, workstation.nplic]", entries)
	}

	// Toggling ShowAllFiles(true) should reveal readme.txt as well.
	b.SetShowAllFiles(true)
	allEntries := b.Entries()
	if len(allEntries) != 3 {
		t.Fatalf("unfiltered entries len = %d, want 3 (%+v)", len(allEntries), allEntries)
	}
	b.SetShowAllFiles(false)

	// Selecting directory and confirming navigates into subdir.
	b.SelectIndex(0)
	if _, err := b.Confirm(); err != nil {
		t.Fatalf("Confirm on dir failed: %v", err)
	}
	if b.CurrentDir() != subDir {
		t.Fatalf("CurrentDir after dir confirm = %q, want %q", b.CurrentDir(), subDir)
	}
	if subEntries := b.Entries(); len(subEntries) != 1 || subEntries[0].Name != "airgap.nplic" {
		t.Fatalf("subdir entries = %+v, want [airgap.nplic]", subEntries)
	}

	// NavigateUp returns to root.
	if err := b.NavigateUp(); err != nil {
		t.Fatalf("NavigateUp failed: %v", err)
	}
	if b.CurrentDir() != root {
		t.Fatalf("CurrentDir after NavigateUp = %q, want %q", b.CurrentDir(), root)
	}

	// Render headless in both Dark and Daylight themes.
	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		var router input.Router
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(960, 640)),
		}
		dims := b.Layout(gtx, th)
		router.Frame(&ops)
		if dims.Size != image.Pt(960, 640) {
			t.Fatalf("dark=%v Browser.Layout dims = %v, want 960x640", dark, dims.Size)
		}
	}

	// Select workstation.nplic and confirm.
	b.SelectIndex(1)
	chosen, err := b.Confirm()
	if err != nil {
		t.Fatalf("Confirm file failed: %v", err)
	}
	if chosen != nplicFile || gotPath != nplicFile || gotErr != nil {
		t.Fatalf("confirm result = (%q, %q, %v), want %q", chosen, gotPath, gotErr, nplicFile)
	}
	if b.IsOpen() {
		t.Fatal("expected browser to close after file confirmation")
	}

	// ModeSave enforces extension and Esc cancels with ErrCanceled.
	var savePath string
	var saveErr error
	b.Open(Request{
		Mode:        ModeSave,
		Title:       "Export CAD",
		InitialDir:  root,
		DefaultName: "delta_wing",
		Pattern:     "*.step *.stp",
	}, func(p string, err error) {
		savePath = p
		saveErr = err
	})
	if _, err := b.Confirm(); err != nil {
		t.Fatalf("save Confirm failed: %v", err)
	}
	wantSave := filepath.Join(root, "delta_wing.step")
	if savePath != wantSave || saveErr != nil {
		t.Fatalf("save result = (%q, %v), want (%q, nil)", savePath, saveErr, wantSave)
	}

	// Esc dismisses with ErrCanceled.
	var cancelErr error
	b.Open(Request{Mode: ModeOpen, InitialDir: root}, func(_ string, err error) {
		cancelErr = err
	})
	var router input.Router
	th := theme.New()
	renderBrowser := func() {
		var ops op.Ops
		gtx := layout.Context{
			Ops:         &ops,
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(960, 640)),
		}
		b.Layout(gtx, th)
		router.Frame(&ops)
	}
	renderBrowser()
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	renderBrowser()
	if !errors.Is(cancelErr, ErrCanceled) {
		t.Fatalf("Esc cancel err = %v, want ErrCanceled", cancelErr)
	}
	if invalidations.Load() == 0 {
		t.Fatal("expected onInvalidate to be called during browser lifecycle")
	}
}

func TestRegisterFallbackPicker(t *testing.T) {
	t.Cleanup(func() { RegisterFallbackPicker(nil) })

	RegisterFallbackPicker(func(req Request) (string, error) {
		return "/fallback/" + req.DefaultName, nil
	})
	got, err := invokeFallbackPicker(Request{Mode: ModeSave, DefaultName: "out.step"})
	if err != nil || got != "/fallback/out.step" {
		t.Fatalf("invokeFallbackPicker = (%q, %v), want (/fallback/out.step, nil)", got, err)
	}

	RegisterFallbackPicker(nil)
	if _, err := invokeFallbackPicker(Request{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil fallback err = %v, want ErrUnavailable", err)
	}
}
