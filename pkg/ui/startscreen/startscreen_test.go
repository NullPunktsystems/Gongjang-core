package startscreen_test

import (
	"errors"
	"image"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/startscreen"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func testContext(w, h int) layout.Context {
	var ops op.Ops
	return layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(w, h)),
	}
}

func TestPasswordStrength(t *testing.T) {
	cases := []struct {
		name     string
		pw       string
		want     int
		wantTone components.Tone
	}{
		{"empty", "", 0, components.ToneNeutral},
		{"short_weak", "abc123", 1, components.ToneCritical},
		{"single_class_long", "abcdefghijklmnop", 1, components.ToneCritical},
		{"fair_two_classes", "alpha1234", 2, components.ToneCaution},
		{"strong_three_classes", "Alpha1234567", 3, components.ToneNeutral},
		{"very_strong_16", "Alpha1234567890!", 4, components.ToneNeutral},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			score, label, tone := startscreen.PasswordStrength(tc.pw)
			if score != tc.want {
				t.Fatalf("score(%q) = %d, want %d", tc.pw, score, tc.want)
			}
			if tone != tc.wantTone {
				t.Fatalf("tone(%q) = %v, want %v", tc.pw, tone, tc.wantTone)
			}
			if label == "" {
				t.Fatalf("label(%q) is empty", tc.pw)
			}
		})
	}
}

func TestShortenPath(t *testing.T) {
	short := "/tmp/demo.prj"
	if got := startscreen.ShortenPath(short, 32); got != short {
		t.Fatalf("short path changed: got %q, want %q", got, short)
	}

	long := "/home/engineer/workspaces/classified/aircraft/rev42/baseline_wing.aperture"
	got := startscreen.ShortenPath(long, 28)
	if !utf8.ValidString(got) {
		t.Fatalf("ShortenPath produced invalid UTF-8: %q", got)
	}
	if utf8.RuneCountInString(got) > 28 {
		t.Fatalf("ShortenPath length %d > 28: %q", utf8.RuneCountInString(got), got)
	}
	if got[0:len("…")] != "…" {
		t.Fatalf("ShortenPath missing leading ellipsis: %q", got)
	}

	tiny := startscreen.ShortenPath(long, 2)
	if utf8.RuneCountInString(tiny) > 4 {
		t.Fatalf("ShortenPath min clamp failed: %q", tiny)
	}
}

func TestFilterProjectsAndTemplates(t *testing.T) {
	projects := []startscreen.ProjectEntry{
		{Name: "Delta Wing", Path: "/work/delta.aperture", SizeBytes: 4096},
		{Name: "Hull Alpha", Path: "/work/marine/hull_alpha.keel", Encrypted: true, SizeBytes: 2 << 20},
		{Name: "FC-H7 Board", Path: "/work/pcb/fc_h7.trace", SizeBytes: 512},
	}
	if got := startscreen.FilterProjects(projects, ""); len(got) != 3 {
		t.Fatalf("empty filter returned %d, want 3", len(got))
	}
	if got := startscreen.FilterProjects(projects, "MARINE"); len(got) != 1 || got[0].Name != "Hull Alpha" {
		t.Fatalf("path filter returned %+v, want Hull Alpha", got)
	}
	if got := startscreen.FilterProjects(projects, "delta"); len(got) != 1 || got[0].Name != "Delta Wing" {
		t.Fatalf("name filter returned %+v, want Delta Wing", got)
	}
	if got := startscreen.FilterProjects(projects, "nonexistent"); len(got) != 0 {
		t.Fatalf("miss filter returned %d, want 0", len(got))
	}

	templates := []startscreen.TemplateCard{
		{ID: "blank", Title: "Blank Canvas", Description: "Empty parametric workspace", Tag: "CORE"},
		{ID: "canard", Title: "Transonic Canard", Description: "High-speed baseline", Tag: "AERO"},
		{ID: "esc", Title: "60A ESC", Description: "4-layer power stage", Tag: "PCB"},
	}
	if got := startscreen.FilterTemplates(templates, ""); len(got) != 3 {
		t.Fatalf("empty template filter returned %d, want 3", len(got))
	}
	if got := startscreen.FilterTemplates(templates, "power"); len(got) != 1 || got[0].ID != "esc" {
		t.Fatalf("description filter returned %+v, want esc", got)
	}
	if got := startscreen.FilterTemplates(templates, "aero"); len(got) != 1 || got[0].ID != "canard" {
		t.Fatalf("tag filter returned %+v, want canard", got)
	}
}

func TestValidateNewProjectAndFormatBytes(t *testing.T) {
	if err := startscreen.ValidateNewProject("   ", false, "", ""); !errors.Is(err, startscreen.ErrNameRequired) {
		t.Fatalf("blank name err = %v, want ErrNameRequired", err)
	}
	if err := startscreen.ValidateNewProject("demo", false, "", ""); err != nil {
		t.Fatalf("unencrypted valid project failed: %v", err)
	}
	if err := startscreen.ValidateNewProject("demo", true, "short", "short"); !errors.Is(err, startscreen.ErrPasswordShort) {
		t.Fatalf("short password err = %v, want ErrPasswordShort", err)
	}
	if err := startscreen.ValidateNewProject("demo", true, "StrongPass1!", "Different1!"); !errors.Is(err, startscreen.ErrPasswordMismatch) {
		t.Fatalf("mismatch err = %v, want ErrPasswordMismatch", err)
	}
	if err := startscreen.ValidateNewProject("demo", true, "StrongPass1!", "StrongPass1!"); err != nil {
		t.Fatalf("valid encrypted project failed: %v", err)
	}

	if got := startscreen.FormatBytes(512); got != "512 B" {
		t.Fatalf("FormatBytes(512) = %q", got)
	}
	if got := startscreen.FormatBytes(2048); got != "2.0 KiB" {
		t.Fatalf("FormatBytes(2048) = %q", got)
	}
	if got := startscreen.FormatBytes(3 << 20); got != "3.0 MiB" {
		t.Fatalf("FormatBytes(3MiB) = %q", got)
	}
}

func TestHeadlessLayoutHubAndLockModal(t *testing.T) {
	hub := startscreen.New(startscreen.Config{
		AppName:  "CAMBER",
		FileExt:  ".camber",
		Subtitle: "Project Hub",
		Templates: []startscreen.TemplateCard{
			{ID: "blank", Title: "Blank Assembly", Description: "Start from an empty parametric workspace", Tag: "CORE"},
			{ID: "frame", Title: "Chassis Frame", Description: "Tubular spaceframe baseline", Tag: "STRUCT"},
		},
		OnBlankWorkspace: func() error { return nil },
	})
	hub.SetProjects([]startscreen.ProjectEntry{
		{Name: "Prototype A", Path: "/work/proto_a.camber", Modified: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), SizeBytes: 16384},
		{Name: "Classified Vault", Path: "/work/vault_b.camber", Modified: time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC), SizeBytes: 2 << 20, Encrypted: true},
	})

	for _, dark := range []bool{true, false} {
		th := theme.New()
		if !dark {
			th.ToggleTheme()
		}
		for _, sz := range []image.Point{{1280, 800}, {960, 640}, {720, 600}} {
			// Projects view with encryption enabled and unlock strip open.
			hub.SetActiveSection(startscreen.SectionProjects)
			hub.SetEncryptEnabled(true)
			hub.OpenUnlockPrompt(hub.Projects()[1], "Incorrect passphrase")
			dims := hub.Layout(testContext(sz.X, sz.Y), th)
			if dims.Size.X <= 0 || dims.Size.Y <= 0 {
				t.Fatalf("Hub.Layout(%v, dark=%v) returned zero dims: %v", sz, dark, dims.Size)
			}

			// Templates view with filter query.
			hub.SetActiveSection(startscreen.SectionTemplates)
			hub.SetFilterQuery("frame")
			dimsT := hub.Layout(testContext(sz.X, sz.Y), th)
			if dimsT.Size.X <= 0 || dimsT.Size.Y <= 0 {
				t.Fatalf("Hub.Layout templates (%v, dark=%v) returned zero dims: %v", sz, dark, dimsT.Size)
			}
			hub.SetFilterQuery("")

			// Lock modal closed returns zero dims.
			hub.CloseLockModal()
			if d := hub.LayoutLockModal(testContext(sz.X, sz.Y), th); d.Size != (image.Point{}) {
				t.Fatalf("closed LayoutLockModal returned %v, want zero", d.Size)
			}

			// Lock modal open (both new lock and passphrase change).
			for _, alreadyEnc := range []bool{false, true} {
				hub.OpenLockModal(hub.Projects()[0], alreadyEnc)
				if !hub.IsLockModalOpen() {
					t.Fatal("expected IsLockModalOpen() == true")
				}
				d := hub.LayoutLockModal(testContext(sz.X, sz.Y), th)
				if d.Size.X <= 0 || d.Size.Y <= 0 {
					t.Fatalf("open LayoutLockModal(%v, dark=%v, enc=%v) returned zero dims: %v", sz, dark, alreadyEnc, d.Size)
				}
			}
			hub.CloseLockModal()
			hub.ClearSecrets()
			if hub.HasDraftSecrets() {
				t.Fatal("expected ClearSecrets to wipe all secret editors")
			}
		}
	}
}

func TestHubContextMenuRenameAndDeleteFlows(t *testing.T) {
	hub := startscreen.New(startscreen.Config{
		AppName:            "CAMBER",
		FileExt:            ".camber",
		Subtitle:           "Project Hub",
		StorageDir:         "/home/engineer/.local/share/camber/projects",
		OnOpenLocal:        func(startscreen.ProjectEntry) error { return nil },
		OnRenameProject:    func(startscreen.ProjectEntry, string) error { return nil },
		OnDuplicateProject: func(startscreen.ProjectEntry) error { return nil },
		OnRevealProject:    func(startscreen.ProjectEntry) error { return nil },
		OnDeleteProject:    func(startscreen.ProjectEntry) error { return nil },
		HeaderRight: func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
			return components.Badge(gtx, th, "ENTERPRISE", components.ToneAccent)
		},
	})
	entries := []startscreen.ProjectEntry{
		{Name: "Prototype A", Path: "/work/proto_a.camber", Modified: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), SizeBytes: 16384},
	}
	hub.SetProjects(entries)
	th := theme.New()

	hub.OpenContextMenu(entries[0], image.Pt(260, 180))
	if !hub.IsContextMenuOpen() {
		t.Fatal("expected context menu open")
	}
	if d := hub.Layout(testContext(1280, 800), th); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("layout with context menu returned zero dims: %v", d.Size)
	}
	hub.CloseContextMenu()
	if hub.IsContextMenuOpen() {
		t.Fatal("expected context menu closed")
	}

	hub.OpenRenamePrompt(entries[0])
	if d := hub.Layout(testContext(1280, 800), th); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("layout with rename prompt returned zero dims: %v", d.Size)
	}
	hub.CloseRenamePrompt()

	hub.OpenDeletePrompt(entries[0])
	if d := hub.Layout(testContext(1280, 800), th); d.Size.X <= 0 || d.Size.Y <= 0 {
		t.Fatalf("layout with delete prompt returned zero dims: %v", d.Size)
	}
	hub.CloseDeletePrompt()
}
