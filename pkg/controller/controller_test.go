package controller

import (
	"strings"
	"testing"
)

func TestDefaultControllerCompileBenchAndC99Export(t *testing.T) {
	prog, err := Compile(DefaultControlScript())
	if err != nil {
		t.Fatalf("Compile(DefaultControlScript): %v", err)
	}

	// Nominal multi-axis Iron-Bird bench test must stabilize cleanly with zero brownout.
	rep, err := RunIronBirdBench(prog, nil, "multi_axis_check", 4.0, 200)
	if err != nil {
		t.Fatalf("RunIronBirdBench nominal: %v", err)
	}
	if !rep.Pass || rep.BrownoutDetected || rep.ThermalFault {
		t.Fatalf("expected nominal bench test PASS, got %+v", rep)
	}
	if len(rep.Trace) < 50 {
		t.Fatalf("expected oscilloscope trace samples, got %d", len(rep.Trace))
	}

	// Brownout stress scenario must detect electrical bus overload on the .np-board.
	stress, err := RunIronBirdBench(prog, nil, "brownout_stress", 3.5, 200)
	if err != nil {
		t.Fatalf("RunIronBirdBench stress: %v", err)
	}
	if !stress.BrownoutDetected || stress.Pass {
		t.Fatalf("expected brownout_stress to trip .np-board brownout fault, got %+v", stress)
	}

	// Export standalone C99 firmware and verify core symbols.
	cSrc, err := ExportC99(prog, "nara_fbw")
	if err != nil {
		t.Fatalf("ExportC99: %v", err)
	}
	for _, want := range []string{"void nara_fbw_step(", "out->elevator_deg =", "nara_fbw_pid(", "nara_fbw_lpf("} {
		if !strings.Contains(cSrc, want) {
			t.Errorf("C99 firmware missing %q", want)
		}
	}
}
