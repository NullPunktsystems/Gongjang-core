package busbridge

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

func TestRegisterInstalledManifest(t *testing.T) {
	t.Parallel()

	regDir := filepath.Join(t.TempDir(), "apps")
	manifest := appmesh.AppManifest{
		AppID:       "trace",
		DisplayName: "Nullpunkt Trace",
		Version:     "1.2.3",
		Executable:  "/usr/local/bin/trace",
		Domain:      "electronics",
		Menus:       DefaultTraceMenus(),
	}
	if err := RegisterInstalledManifest(manifest, regDir); err != nil {
		t.Fatalf("RegisterInstalledManifest: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(regDir, "trace.json"))
	if err != nil {
		t.Fatalf("read trace.json: %v", err)
	}
	var got appmesh.AppManifest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal trace.json: %v", err)
	}
	if got.AppID != "trace" || got.Version != "1.2.3" || len(got.Menus) != 2 {
		t.Fatalf("unexpected saved manifest: %+v", got)
	}
}

func TestLiveMesh_PeerDiscoveryBoardSyncAndCosim(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	sock := filepath.Join(dir, "cosim.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ap, err := JoinLiveMesh(ctx, LiveMeshOptions{
		AppID:             "aperture",
		SocketPath:        sock,
		RegistryDir:       regDir,
		Version:           "1.0.0",
		DisableAutoLaunch: true,
	})
	if err != nil {
		t.Fatalf("aperture JoinLiveMesh: %v", err)
	}
	defer func() { _ = ap.Close() }()

	tr, err := JoinLiveMesh(ctx, LiveMeshOptions{
		AppID:             "trace",
		SocketPath:        sock,
		RegistryDir:       regDir,
		Version:           "0.2.0",
		DisableAutoLaunch: true,
	})
	if err != nil {
		t.Fatalf("trace JoinLiveMesh: %v", err)
	}
	defer func() { _ = tr.Close() }()

	// 1. Cross-app menu discovery.
	menus := ap.ForeignMenus("np-board")
	foundTrace := false
	for _, m := range menus {
		if m.ID == "trace.edit_pcb" && m.Running {
			foundTrace = true
		}
	}
	if !foundTrace {
		t.Fatalf("expected running trace.edit_pcb in aperture ForeignMenus, got %+v", menus)
	}

	// 2. Live .np-board delivery from Trace -> Aperture.
	apBoardCh := make(chan mechatronics.BoardPackage, 2)
	ap.SetBoardLiveHandler(func(bp mechatronics.BoardPackage) {
		apBoardCh <- bp
	})
	bp := mechatronics.DefaultFlightControllerBoard()
	bp.ID = "fc_primary_01"
	bp.WidthMM = 82.5

	if err := tr.PublishBoardLive(ctx, bp); err != nil {
		t.Fatalf("PublishBoardLive: %v", err)
	}
	select {
	case got := <-apBoardCh:
		if got.ID != bp.ID || got.WidthMM != 82.5 {
			t.Fatalf("got board %+v, want width 82.5", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for board sync")
	}

	// 3. Co-sim: Trace publishes aperture-harness/v1 -> Aperture receives.
	harnessCh := make(chan AirframeHarnessPayload, 1)
	ap.SetHarnessLiveHandler(func(p AirframeHarnessPayload) {
		harnessCh <- p
	})
	hp := AirframeHarnessPayload{
		SystemID:          "avionics_main",
		SystemName:        "Main Avionics Harness",
		Vehicle:           "Arrow-X1",
		TotalSystemMassG:  420.0,
		TotalHarnessMassG: 185.0,
		Boards: []AirframeBoardMount{
			{BoardID: "fc_primary_01", BayID: "fwd_bay", MassG: 68.0, ConnectorCount: 3},
		},
		Bundles: []AirframeBundle3D{
			{
				LinkID:          "L1",
				BundleID:        "B_CAN",
				AWG:             22,
				ConductorCount:  2,
				Shielded:        true,
				LengthMM:        1200.0,
				OuterDiameterMM: 4.5,
				MinBendRadiusMM: 22.5,
				MassG:           42.0,
				Waypoints3D:     []HarnessVec3MM{{X: 100, Y: 0, Z: 0}, {X: 1300, Y: 0, Z: 0}},
			},
		},
	}
	if err := tr.PublishAirframeHarness(ctx, hp); err != nil {
		t.Fatalf("PublishAirframeHarness: %v", err)
	}
	select {
	case got := <-harnessCh:
		if got.SystemID != "avionics_main" || len(got.Bundles) != 1 {
			t.Fatalf("unexpected harness payload: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for harness payload")
	}

	// 4. Co-sim: Aperture publishes airframe-env/v1 -> Trace receives.
	envCh := make(chan AirframeEnvPayload, 1)
	tr.SetAirframeEnvHandler(func(e AirframeEnvPayload) {
		envCh <- e
	})
	env := AirframeEnvPayload{
		AircraftID:      "arrow_x1",
		BayLengthMM:     650,
		BayWidthMM:      380,
		BayRoofHeightMM: 180,
		AltitudeKM:      12.0,
		Mach:            0.92,
		AmbientTempC:    -45.0,
		BayAirflowMPS:   4.2,
		GLoad:           1.0,
		BusCurrentA:     22.0,
	}
	if err := ap.PublishAirframeEnv(ctx, env); err != nil {
		t.Fatalf("PublishAirframeEnv: %v", err)
	}
	select {
	case got := <-envCh:
		if got.AircraftID != "arrow_x1" || got.BayRoofHeightMM != 180 {
			t.Fatalf("unexpected env payload: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for env payload")
	}

	// 5. Co-sim: Bidirectional hil-telemetry/v1 with echo guard.
	apHILCh := make(chan HILTelemetryPayload, 1)
	trHILCh := make(chan HILTelemetryPayload, 1)
	ap.SetHILTelemetryHandler(func(p HILTelemetryPayload) { apHILCh <- p })
	tr.SetHILTelemetryHandler(func(p HILTelemetryPayload) { trHILCh <- p })

	if err := tr.PublishHILTelemetry(ctx, HILTelemetryPayload{
		BoardID:  "fc_primary_01",
		Throttle: 0.75,
		Aileron:  0.15,
	}); err != nil {
		t.Fatalf("trace PublishHILTelemetry: %v", err)
	}
	select {
	case got := <-apHILCh:
		if got.Throttle != 0.75 {
			t.Fatalf("expected throttle 0.75, got %.2f", got.Throttle)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Trace -> Aperture HIL packet")
	}

	if err := ap.PublishHILTelemetry(ctx, HILTelemetryPayload{
		BoardID:     "fc_primary_01",
		AltitudeM:   3200,
		AirspeedMPS: 185,
		BusVoltageV: 27.8,
	}); err != nil {
		t.Fatalf("aperture PublishHILTelemetry: %v", err)
	}
	select {
	case got := <-trHILCh:
		if got.AltitudeM != 3200 || got.BusVoltageV != 27.8 {
			t.Fatalf("unexpected Aperture -> Trace HIL packet: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Aperture -> Trace HIL packet")
	}
}

func TestLiveMesh_EchoGuardDeepLinkAndHostilePayloads(t *testing.T) {
	t.Setenv("NULLPUNKT_OPEN_ACTION", "  open_board  ")
	t.Setenv("NULLPUNKT_OPEN_TARGET", "  fc_deep_01 ")
	act, target := ParseStartupDeepLink()
	if act != "open_board" || target != "fc_deep_01" {
		t.Fatalf("ParseStartupDeepLink() = (%q, %q)", act, target)
	}

	dir := t.TempDir()
	sock := filepath.Join(dir, "guard.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tr, err := JoinLiveMesh(ctx, LiveMeshOptions{
		AppID:             "trace",
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
	})
	if err != nil {
		t.Fatalf("trace JoinLiveMesh: %v", err)
	}
	defer func() { _ = tr.Close() }()

	if !tr.RecordDeepLink(act, target) {
		t.Fatal("first RecordDeepLink returned false")
	}
	if tr.RecordDeepLink(act, target) {
		t.Fatal("duplicate RecordDeepLink returned true")
	}

	var callbacks atomic.Int32
	tr.SetBoardLiveHandler(func(bp mechatronics.BoardPackage) {
		callbacks.Add(1)
		_ = tr.PublishBoardLive(ctx, bp)
	})

	good := mechatronics.DefaultFlightControllerBoard()
	good.ID = "fc_safe_01"
	if err := tr.PublishBoardLive(ctx, good); err != nil {
		t.Fatalf("PublishBoardLive(good): %v", err)
	}
	// Duplicate publish must be a no-op.
	if err := tr.PublishBoardLive(ctx, good); err != nil {
		t.Fatalf("duplicate PublishBoardLive: %v", err)
	}

	// Hostile board payloads must be rejected.
	badDim := good
	badDim.WidthMM = math.NaN()
	if err := tr.PublishBoardLive(ctx, badDim); err == nil {
		t.Error("expected error for NaN WidthMM")
	}
	badID := good
	badID.ID = "../escape"
	if err := tr.PublishBoardLive(ctx, badID); err == nil {
		t.Error("expected error for path-traversal ID")
	}
	badHole := good
	badHole.MountingHoles = append([]mechatronics.BoardMountingHole(nil), good.MountingHoles...)
	badHole.MountingHoles[0].DrillDiaMM = 0
	if err := tr.PublishBoardLive(ctx, badHole); err == nil {
		t.Error("expected error for zero drill diameter")
	}

	// Hostile co-sim payloads must be rejected.
	if err := ValidateAirframeEnv(&AirframeEnvPayload{BayLengthMM: -10, BayWidthMM: 100, BayRoofHeightMM: 100}); err == nil {
		t.Error("expected error for negative bay length")
	}
	if err := ValidateHILTelemetry(&HILTelemetryPayload{Direction: HILDirectionTraceToAperture, Throttle: math.NaN()}); err == nil {
		t.Error("expected error for NaN throttle")
	}
	if err := ValidateHarnessPayload(&AirframeHarnessPayload{SystemID: ""}); err == nil {
		t.Error("expected error for empty system_id")
	}
}
