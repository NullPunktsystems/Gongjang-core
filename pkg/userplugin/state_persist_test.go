package userplugin

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPluginStatePersistenceAcrossRestarts(t *testing.T) {
	root := t.TempDir()

	builtinSpecs := []BuiltinSpec{
		{
			Manifest: Manifest{
				ID:          "observables-suite",
				Name:        "RF, RCS & LiDAR Observables",
				Description: "Opt-in observables workspace",
				Apps:        []string{"aperture"},
			},
			DefaultEnabled: false,
			Contributes:    []string{"Simulate → Observables"},
		},
		{
			Manifest: Manifest{
				ID:   "core-aero",
				Name: "Core Aero",
				Apps: []string{"aperture"},
			},
			DefaultEnabled: true,
		},
	}

	// Session 1: register built-ins, scaffold a user plugin, toggle both.
	mgr1 := NewManager(ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})
	if _, err := mgr1.Scaffold(root, ScaffoldSpec{
		ID:      "custom-check",
		Name:    "Custom Check",
		Apps:    []string{"aperture"},
		Runtime: RuntimeScript,
	}); err != nil {
		t.Fatalf("Scaffold failed: %v", err)
	}
	mgr1.RegisterBuiltin(builtinSpecs...)
	if err := mgr1.Discover(); err != nil {
		t.Fatalf("mgr1 Discover failed: %v", err)
	}

	if mgr1.IsEnabled("observables-suite") {
		t.Fatalf("observables-suite should start disabled")
	}
	if !mgr1.IsEnabled("custom-check") {
		t.Fatalf("custom-check should start enabled")
	}

	if err := mgr1.Enable("observables-suite"); err != nil {
		t.Fatalf("Enable observables-suite failed: %v", err)
	}
	if err := mgr1.Disable("custom-check"); err != nil {
		t.Fatalf("Disable custom-check failed: %v", err)
	}
	if err := mgr1.Disable("core-aero"); err != nil {
		t.Fatalf("Disable core-aero failed: %v", err)
	}

	statePath := filepath.Join(root, "aperture-plugin-state.json")
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("expected auto-default state file %q to exist: %v", statePath, err)
	}

	// Session 2 (simulated app restart): fresh Manager reading same root.
	mgr2 := NewManager(ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})
	mgr2.RegisterBuiltin(builtinSpecs...)
	if err := mgr2.Discover(); err != nil {
		t.Fatalf("mgr2 Discover failed: %v", err)
	}

	if !mgr2.IsEnabled("observables-suite") {
		t.Fatalf("expected observables-suite enabled after restart")
	}
	if mgr2.IsEnabled("custom-check") {
		t.Fatalf("expected custom-check disabled after restart")
	}
	if mgr2.IsEnabled("core-aero") {
		t.Fatalf("expected core-aero disabled after restart")
	}
}

func TestPluginStatePersistenceDisabledDashAndExplicitPath(t *testing.T) {
	root := t.TempDir()

	// StateFile == "-" disables disk persistence completely.
	mgrNoPersist := NewManager(ManagerConfig{
		AppID:     "trace",
		Roots:     []string{root},
		StateFile: "-",
	})
	mgrNoPersist.RegisterBuiltin(BuiltinSpec{
		Manifest:       Manifest{ID: "code-to-pcb", Name: "Code-to-PCB", Apps: []string{"trace"}},
		DefaultEnabled: false,
	})
	if err := mgrNoPersist.Enable("code-to-pcb"); err != nil {
		t.Fatalf("Enable failed: %v", err)
	}
	defaultPath := filepath.Join(root, "trace-plugin-state.json")
	if _, err := os.Stat(defaultPath); !os.IsNotExist(err) {
		t.Fatalf("StateFile='-' should not create %q", defaultPath)
	}

	// Restarting with StateFile: "-" must start back at DefaultEnabled: false.
	mgrFresh := NewManager(ManagerConfig{
		AppID:     "trace",
		Roots:     []string{root},
		StateFile: "-",
	})
	mgrFresh.RegisterBuiltin(BuiltinSpec{
		Manifest:       Manifest{ID: "code-to-pcb", Name: "Code-to-PCB", Apps: []string{"trace"}},
		DefaultEnabled: false,
	})
	if mgrFresh.IsEnabled("code-to-pcb") {
		t.Fatalf("expected code-to-pcb disabled when persistence is disabled")
	}

	// Explicit custom StateFile path works even without Roots.
	customFile := filepath.Join(root, "nested", "custom-state.json")
	mgrCustom := NewManager(ManagerConfig{
		AppID:     "trace",
		StateFile: customFile,
	})
	mgrCustom.RegisterBuiltin(BuiltinSpec{
		Manifest:       Manifest{ID: "code-to-pcb", Name: "Code-to-PCB", Apps: []string{"trace"}},
		DefaultEnabled: false,
	})
	if err := mgrCustom.Enable("code-to-pcb"); err != nil {
		t.Fatalf("Enable with custom StateFile failed: %v", err)
	}
	mgrCustom2 := NewManager(ManagerConfig{
		AppID:     "trace",
		StateFile: customFile,
	})
	mgrCustom2.RegisterBuiltin(BuiltinSpec{
		Manifest:       Manifest{ID: "code-to-pcb", Name: "Code-to-PCB", Apps: []string{"trace"}},
		DefaultEnabled: false,
	})
	if !mgrCustom2.IsEnabled("code-to-pcb") {
		t.Fatalf("expected code-to-pcb enabled from explicit custom StateFile")
	}
}

func TestPluginStatePersistenceConcurrentRace(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})
	mgr.RegisterBuiltin(BuiltinSpec{
		Manifest:       Manifest{ID: "observables-suite", Name: "Observables", Apps: []string{"aperture"}},
		DefaultEnabled: false,
	})

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if (id+i)%2 == 0 {
					_ = mgr.Enable("observables-suite")
				} else {
					_ = mgr.Disable("observables-suite")
				}
				_ = mgr.IsEnabled("observables-suite")
			}
		}(g)
	}
	wg.Wait()
}
