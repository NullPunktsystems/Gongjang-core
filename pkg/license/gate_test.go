package license

import (
	"bytes"
	"errors"
	"sync"
	"testing"
)

func TestProcessGateLifecycleAndWatermarks(t *testing.T) {
	t.Parallel()

	g := NewProcessGate()

	// Uninitialized under go test defaults to unlocked.
	if !g.Allows(FeatureNeural) || !g.Allows(FeatureCollabServer) || g.RequiresWatermark() {
		t.Fatalf("expected uninitialized ProcessGate to bypass in go test")
	}

	// EnforceInTests activates fail-closed Evaluation Mode.
	g.EnforceInTests(true)
	if g.Allows(FeatureNeural) || !g.RequiresWatermark() {
		t.Fatalf("expected EnforceInTests(true) to lock features and require watermarks")
	}
	if err := g.CheckFeature(FeatureMCP); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked, got %v", err)
	}

	// Watermarks applied when locked.
	svg := g.WatermarkSVG([]byte(`<svg viewBox="0 0 100 100"></svg>`))
	if !bytes.Contains(svg, []byte(EvalWatermarkText)) {
		t.Fatalf("expected SVG watermark in evaluation mode")
	}
	if !bytes.Contains(g.WatermarkDXF([]byte("0\nEOF\n")), []byte(EvalWatermarkText)) {
		t.Fatalf("expected DXF watermark in evaluation mode")
	}
	stepOut := g.WatermarkSTEP([]byte("ISO-10303-21;\nEND-ISO-10303-21;\n"))
	if !bytes.Contains(stepOut, []byte(EvalWatermarkASCII)) {
		t.Fatalf("expected ASCII STEP watermark in evaluation mode")
	}
	for i, c := range stepOut {
		if c > 0x7f {
			t.Fatalf("STEP watermark emitted non-ASCII byte 0x%02x at offset %d", c, i)
		}
	}
	gbrOut := g.WatermarkGerber([]byte("%FSLAX36Y36*%\n"))
	if !bytes.Contains(gbrOut, []byte(EvalWatermarkASCII)) {
		t.Fatalf("expected ASCII Gerber watermark in evaluation mode")
	}
	for i, c := range gbrOut {
		if c > 0x7f {
			t.Fatalf("Gerber watermark emitted non-ASCII byte 0x%02x at offset %d", c, i)
		}
	}
	if !bytes.Contains(g.WatermarkPDF([]byte("%PDF-1.4\n%%EOF\n")), []byte(EvalWatermarkText)) {
		t.Fatalf("expected PDF watermark in evaluation mode")
	}

	// SetStatus to valid Pro unlocks workstation features and clears watermarks,
	// while keeping collab server locked (ServerEnabled=false).
	g.SetStatus(Status{
		Code:     CodeOK,
		Valid:    true,
		Unlocked: true,
		Payload:  &Payload{LicenseID: "LIC-PRO-1", Tier: TierPro, Seats: 1, ServerEnabled: false},
	})
	if !g.Allows(FeatureNeural) || g.RequiresWatermark() {
		t.Fatalf("expected Pro status to unlock neural and clear watermarks")
	}
	if g.Allows(FeatureCollabServer) {
		t.Fatalf("Pro without ServerEnabled must not unlock FeatureCollabServer")
	}
	plainSVG := []byte(`<svg></svg>`)
	if !bytes.Equal(g.WatermarkSVG(plainSVG), plainSVG) {
		t.Fatalf("licensed Pro should not stamp SVG watermark")
	}

	// Reset restores uninitialized state.
	g.Reset()
	if !g.Allows(FeatureCollabServer) || g.LicenseFlagPath() != "" {
		t.Fatalf("Reset did not restore default test state")
	}
}

func TestProcessGateConcurrentRace(t *testing.T) {
	t.Parallel()
	g := NewProcessGate()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for k := 0; k < 25; k++ {
				if (id+k)%2 == 0 {
					g.SetStatus(Status{Code: CodeOK, Valid: true, Unlocked: true, Payload: &Payload{Tier: TierPro, Seats: 1}})
				} else {
					g.SetStatus(Status{Code: CodeNoLicense})
				}
				_ = g.Active()
				_ = g.Allows(FeatureMCP)
				_ = g.RequiresWatermark()
			}
		}(i)
	}
	wg.Wait()
}
