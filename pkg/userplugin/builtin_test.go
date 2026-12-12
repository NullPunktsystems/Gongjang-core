package userplugin

import (
	"sync"
	"testing"
)

func TestManifestValidateBuiltinEntrypoint(t *testing.T) {
	m := Manifest{
		SchemaVersion: 1,
		ID:            "builtin.stealth",
		Name:          "Stealth & RCS Suite",
		Version:       "1.0.0",
		Description:   "Radar cross-section and BVR observability workspaces",
		Apps:          []string{"aperture"},
		Runtime:       RuntimeBuiltin,
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("expected RuntimeBuiltin with empty entrypoint to validate, got %v", err)
	}

	mBad := m
	mBad.Entrypoint = "../escape.go"
	if err := mBad.Validate(); err == nil {
		t.Fatalf("expected unsafe entrypoint on RuntimeBuiltin to fail validation")
	}

	mScript := m
	mScript.Runtime = RuntimeScript
	if err := mScript.Validate(); err == nil {
		t.Fatalf("expected RuntimeScript with empty entrypoint to fail validation")
	}
}

func TestBuiltinLifecycleReloadAndOnChange(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})

	type changeEvt struct {
		id      string
		enabled bool
		seen    bool
	}
	var mu sync.Mutex
	var events []changeEvt
	mgr.SetOnChange(func(id string, enabled bool) {
		// Verify calling back into mgr inside onChange does not deadlock.
		seen := mgr.IsEnabled(id)
		mu.Lock()
		events = append(events, changeEvt{id: id, enabled: enabled, seen: seen})
		mu.Unlock()
	})

	mgr.RegisterBuiltin(
		BuiltinSpec{
			Manifest: Manifest{
				ID:          "builtin.stealth",
				Name:        "Stealth & RCS",
				Description: "Adds Stealth workspace and RCS polar overlays.",
				Apps:        []string{"aperture"},
			},
			DefaultEnabled: false,
			Contributes:    []string{"Stealth", "RCS Polar"},
		},
		BuiltinSpec{
			Manifest: Manifest{
				ID:          "builtin.core-aero",
				Name:        "Core Aero",
				Description: "Default enabled aerodynamic workspace.",
				Apps:        []string{"aperture"},
			},
			DefaultEnabled: true,
			Contributes:    []string{"Aero"},
		},
		BuiltinSpec{
			Manifest: Manifest{
				ID:   "builtin.trace-only",
				Name: "Trace EMC",
				Apps: []string{"trace"},
			},
			DefaultEnabled: true,
		},
	)

	// Trace-only builtin should be filtered out for aperture app.
	if _, ok := mgr.Get("builtin.trace-only"); ok {
		t.Fatalf("expected trace-only builtin to be filtered out for aperture")
	}

	list := mgr.List()
	if len(list) != 2 {
		t.Fatalf("expected 2 builtins in List(), got %d", len(list))
	}
	if mgr.IsEnabled("builtin.stealth") {
		t.Fatalf("expected builtin.stealth to start disabled")
	}
	if !mgr.IsEnabled("builtin.core-aero") {
		t.Fatalf("expected builtin.core-aero to start enabled")
	}

	rec, ok := mgr.Get("builtin.stealth")
	if !ok || !rec.Verified || rec.Manifest.Runtime != RuntimeBuiltin {
		t.Fatalf("unexpected builtin record: %+v", rec)
	}
	if len(rec.Contributes) != 2 || rec.Contributes[0] != "Stealth" {
		t.Fatalf("expected Contributes preserved on record, got %+v", rec.Contributes)
	}

	// Enable builtin.stealth -> fires onChange, preserved across Reload.
	if err := mgr.Enable("builtin.stealth"); err != nil {
		t.Fatalf("Enable builtin.stealth failed: %v", err)
	}
	if !mgr.IsEnabled("builtin.stealth") {
		t.Fatalf("expected builtin.stealth enabled after Enable")
	}
	// Disable builtin.core-aero -> fires onChange, preserved across Reload.
	if err := mgr.Disable("builtin.core-aero"); err != nil {
		t.Fatalf("Disable builtin.core-aero failed: %v", err)
	}
	if mgr.IsEnabled("builtin.core-aero") {
		t.Fatalf("expected builtin.core-aero disabled after Disable")
	}

	if err := mgr.Reload(); err != nil {
		t.Fatalf("Reload failed: %v", err)
	}
	if !mgr.IsEnabled("builtin.stealth") {
		t.Fatalf("expected builtin.stealth to remain enabled after Reload")
	}
	if mgr.IsEnabled("builtin.core-aero") {
		t.Fatalf("expected builtin.core-aero to remain disabled after Reload")
	}

	// AuditPermissions should not emit sha256 warning for builtins.
	aud, err := mgr.AuditPermissions("builtin.stealth")
	if err != nil {
		t.Fatalf("AuditPermissions failed: %v", err)
	}
	if len(aud.Warnings) != 0 {
		t.Fatalf("expected 0 audit warnings for builtin, got %v", aud.Warnings)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 2 {
		t.Fatalf("expected 2 onChange events, got %d (%+v)", len(events), events)
	}
	if events[0].id != "builtin.stealth" || !events[0].enabled || !events[0].seen {
		t.Fatalf("unexpected first onChange event: %+v", events[0])
	}
	if events[1].id != "builtin.core-aero" || events[1].enabled || events[1].seen {
		t.Fatalf("unexpected second onChange event: %+v", events[1])
	}
}

func TestBuiltinConcurrentAccess(t *testing.T) {
	mgr := NewManager(ManagerConfig{AppID: "trace"})
	mgr.RegisterBuiltin(BuiltinSpec{
		Manifest: Manifest{
			ID:   "builtin.rf-emc",
			Name: "RF & EMC Solver",
		},
		DefaultEnabled: false,
		Contributes:    []string{"RF/EMC"},
	})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if (idx+i)%2 == 0 {
					_ = mgr.Enable("builtin.rf-emc")
				} else {
					_ = mgr.Disable("builtin.rf-emc")
				}
				_ = mgr.IsEnabled("builtin.rf-emc")
				_ = mgr.List()
			}
		}(g)
	}
	wg.Wait()
}
