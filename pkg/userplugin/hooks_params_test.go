package userplugin

import (
	"context"
	"encoding/json"
	"testing"
)

func TestLifecycleHooksTypedParamsAndPresets(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(ManagerConfig{
		AppID: "aperture",
		Roots: []string{root},
	})

	if _, err := mgr.ScaffoldPreset(root, "aero-guard", "aero-check"); err != nil {
		t.Fatalf("ScaffoldPreset aero-check: %v", err)
	}
	if _, err := mgr.ScaffoldPreset(root, "mat-custom", "material-pack"); err != nil {
		t.Fatalf("ScaffoldPreset material-pack: %v", err)
	}
	if err := mgr.Discover(); err != nil {
		t.Fatalf("Discover: %v", err)
	}

	// Verify defaults loaded via GetParams.
	params, err := mgr.GetParams("aero-guard")
	if err != nil {
		t.Fatalf("GetParams: %v", err)
	}
	if params["min_static_margin"] != 5.0 || params["strict_mode"] != true || params["regime"] != "subsonic" {
		t.Fatalf("unexpected default params: %+v", params)
	}

	// SetParam validates bounds & persists across Reload.
	if err := mgr.SetParam("aero-guard", "min_static_margin", 12.0); err != nil {
		t.Fatalf("SetParam number: %v", err)
	}
	if err := mgr.SetParam("aero-guard", "regime", "supersonic"); err != nil {
		t.Fatalf("SetParam enum: %v", err)
	}
	if err := mgr.SetParam("aero-guard", "regime", "invalid_regime"); err == nil {
		t.Fatal("expected error for invalid enum option")
	}

	// DispatchHook(on_solve) runs aero-guard with min_static_margin=12.0 against model SM=8.0 -> emits warning!
	results, err := mgr.DispatchHook(context.Background(), EventOnSolve, json.RawMessage(`{"static_margin_pct": 8.0}`))
	if err != nil {
		t.Fatalf("DispatchHook: %v", err)
	}
	if len(results) != 1 || len(results[0].Findings) != 1 || results[0].Findings[0].Code != "AERO_SM" {
		t.Fatalf("expected AERO_SM warning from on_solve hook, got %+v", results)
	}

	// ResetParams restores default 5.0 -> SM=8.0 now passes with 0 warnings!
	if err := mgr.ResetParams("aero-guard"); err != nil {
		t.Fatalf("ResetParams: %v", err)
	}
	results2, err := mgr.DispatchHook(context.Background(), EventOnSolve, json.RawMessage(`{"static_margin_pct": 8.0}`))
	if err != nil || len(results2) != 1 || len(results2[0].Findings) != 0 {
		t.Fatalf("expected 0 warnings after ResetParams, got %+v (err=%v)", results2, err)
	}
}
