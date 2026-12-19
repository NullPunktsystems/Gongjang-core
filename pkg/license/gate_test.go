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
	if !g.Allows(FeatureLocalPeerCollab) || !g.LocalPeerCollabAllowed() || g.MaxLocalPeers() != ProMaxLocalPeers {
		t.Fatalf("Pro must allow local-peer collab with MaxLocalPeers=%d, got allowed=%v max=%d",
			ProMaxLocalPeers, g.LocalPeerCollabAllowed(), g.MaxLocalPeers())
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
				_ = g.LocalPeerCollabAllowed()
				_ = g.MaxLocalPeers()
				_ = g.RequiresWatermark()
			}
		}(i)
	}
	wg.Wait()
}

func TestLocalPeerCollabPolicy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		st          Status
		wantAllowed bool
		wantMax     int
		wantHosted  bool
	}{
		{
			name:        "free_no_license",
			st:          Status{Code: CodeNoLicense},
			wantAllowed: false,
			wantMax:     0,
			wantHosted:  false,
		},
		{
			name: "expired_pro",
			st: Status{
				Code:     CodeExpired,
				Valid:    false,
				Unlocked: false,
				Payload:  &Payload{LicenseID: "exp-1", Tier: TierPro, Seats: 1, ServerEnabled: false},
			},
			wantAllowed: false,
			wantMax:     0,
			wantHosted:  false,
		},
		{
			name: "pro_active_3_local_peers_no_hosted",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "pro-1", Tier: TierPro, Seats: 1, ServerEnabled: false},
			},
			wantAllowed: true,
			wantMax:     ProMaxLocalPeers,
			wantHosted:  false,
		},
		{
			name: "trial_pro_active_3_local_peers_no_hosted",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "tpro-1", Tier: TierTrialPro, Seats: 1, ServerEnabled: false},
			},
			wantAllowed: true,
			wantMax:     ProMaxLocalPeers,
			wantHosted:  false,
		},
		{
			name: "enterprise_4_seats",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "ent-4", Tier: TierEnterprise, Seats: 4, ServerEnabled: true},
			},
			wantAllowed: true,
			wantMax:     4,
			wantHosted:  true,
		},
		{
			name: "enterprise_1_seat_floors_at_pro_cap",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "ent-1", Tier: TierEnterprise, Seats: 1, ServerEnabled: true},
			},
			wantAllowed: true,
			wantMax:     ProMaxLocalPeers,
			wantHosted:  true,
		},
		{
			name: "trial_ent_8_seats",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "tent-8", Tier: TierTrialEnt, Seats: 8, ServerEnabled: true},
			},
			wantAllowed: true,
			wantMax:     8,
			wantHosted:  true,
		},
		{
			name: "unknown_tier_rejected",
			st: Status{
				Code:     CodeOK,
				Valid:    true,
				Unlocked: true,
				Payload:  &Payload{LicenseID: "unk-1", Tier: "free", Seats: 1, ServerEnabled: false},
			},
			wantAllowed: false,
			wantMax:     0,
			wantHosted:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.st.LocalPeerCollabAllowed(); got != tc.wantAllowed {
				t.Fatalf("LocalPeerCollabAllowed() = %v, want %v", got, tc.wantAllowed)
			}
			if got := tc.st.Allows(FeatureLocalPeerCollab); got != tc.wantAllowed {
				t.Fatalf("Allows(FeatureLocalPeerCollab) = %v, want %v", got, tc.wantAllowed)
			}
			if got := tc.st.MaxLocalPeers(); got != tc.wantMax {
				t.Fatalf("MaxLocalPeers() = %d, want %d", got, tc.wantMax)
			}
			if got := tc.st.Allows(FeatureCollabServer); got != tc.wantHosted {
				t.Fatalf("Allows(FeatureCollabServer) = %v, want %v", got, tc.wantHosted)
			}
		})
	}
}
