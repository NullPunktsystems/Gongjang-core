package humanaudit

import (
	"errors"
	"testing"
)

func TestParseGizmoAxis(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"x", 0, true},
		{" Y ", 1, true},
		{"2", 2, true},
		{"w", -1, false},
	} {
		got, err := ParseGizmoAxis(tc.in)
		if tc.ok && (err != nil || got != tc.want) {
			t.Fatalf("ParseGizmoAxis(%q) = (%d, %v), want (%d, nil)", tc.in, got, err, tc.want)
		}
		if !tc.ok && err == nil {
			t.Fatalf("ParseGizmoAxis(%q) expected error", tc.in)
		}
	}
}

func TestHasNonFiniteSVG(t *testing.T) {
	if HasNonFiniteSVG(`<svg><path d="M 0 0 L 10 20"/></svg>`) {
		t.Fatal("clean SVG flagged as non-finite")
	}
	if !HasNonFiniteSVG(`<svg><path d="M NaN 0 L 10 20"/></svg>`) {
		t.Fatal("NaN SVG not detected")
	}
	if !HasNonFiniteSVG(`<svg viewBox="0 0 +Inf 100"/>`) {
		t.Fatal("+Inf SVG not detected")
	}
}

func TestDispatchKeyActionAndMergeAuditChecks(t *testing.T) {
	xray := false
	wire := false
	fitted := false
	escaped := false

	h := KeyDispatchHandlers{
		OnDelete: func(d map[string]any) bool {
			d["deleted"] = true
			return true
		},
		OnUndo:            func() error { return nil },
		OnRedo:            func() error { return errors.New("nothing to redo") },
		OnEscape:          func() { escaped = true },
		OnFitCamera:       func() { fitted = true },
		OnToggleXRay:      func() bool { xray = !xray; return xray },
		OnToggleWireframe: func() bool { wire = !wire; return wire },
	}

	if mut, det, err := DispatchKeyAction("Delete", h); err != nil || !mut || det["deleted"] != true {
		t.Fatalf("Delete dispatch failed: mut=%v det=%v err=%v", mut, det, err)
	}
	if mut, det, err := DispatchKeyAction("Ctrl+Z", h); err != nil || !mut || det["undone"] != true {
		t.Fatalf("Ctrl+Z dispatch failed: mut=%v det=%v err=%v", mut, det, err)
	}
	if mut, det, err := DispatchKeyAction("Ctrl+Y", h); err != nil || mut || det["redone"] != false {
		t.Fatalf("Ctrl+Y dispatch failed: mut=%v det=%v err=%v", mut, det, err)
	}
	if _, _, err := DispatchKeyAction("Esc", h); err != nil || !escaped {
		t.Fatalf("Esc dispatch failed")
	}
	if _, _, err := DispatchKeyAction("F", h); err != nil || !fitted {
		t.Fatalf("F dispatch failed")
	}
	if _, det, err := DispatchKeyAction("X", h); err != nil || det["xray"] != true {
		t.Fatalf("X dispatch failed: %v %v", det, err)
	}
	if _, det, err := DispatchKeyAction("W", h); err != nil || det["wireframe"] != true {
		t.Fatalf("W dispatch failed: %v %v", det, err)
	}
	if _, _, err := DispatchKeyAction("unknown_key", h); err == nil {
		t.Fatal("expected unsupported key error")
	}

	base := BuildAuditReport("TestApp", "subj", "swrast", 1.2, 5.0, []UsabilityCheck{
		{Name: "a", Status: StatusPass},
	}, nil, nil)
	merged := MergeAuditChecks(base, []UsabilityCheck{
		{Name: "b", Status: StatusFail},
	})
	if merged.TotalChecks != 2 || merged.PassedChecks != 1 || merged.OverallPass {
		t.Fatalf("unexpected merged audit report: %+v", merged)
	}
}
