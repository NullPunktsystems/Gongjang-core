package busbridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

func TestPeerAppsInstantCoSimViaCoreBus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sock := filepath.Join(t.TempDir(), "gongjang.sock")
	broker := bus.NewBroker(sock)
	if err := broker.Start(ctx); err != nil {
		t.Fatalf("broker start: %v", err)
	}
	defer func() {
		_ = broker.Close()
	}()

	apBridge, err := Connect(ctx, sock, "1.0.0")
	if err != nil {
		t.Fatalf("aperture bridge connect: %v", err)
	}
	defer func() {
		_ = apBridge.Close()
	}()
	apBridge.SetActiveContext("Nara-X1", "")

	traceApp, err := bus.Connect(ctx, sock, bus.AppInfo{
		AppID:        "trace",
		DisplayName:  "Nullpunkt Trace PCB",
		Version:      "0.1.0",
		Capabilities: []string{"pcb.layout", "board.evaluate_step"},
	})
	if err != nil {
		t.Fatalf("trace connect: %v", err)
	}
	defer func() {
		_ = traceApp.Close()
	}()

	board := mechatronics.DefaultFlightControllerBoard()
	traceApp.HandleRPC("board.evaluate_step", func(_ context.Context, _ string, payload json.RawMessage) (any, error) {
		var req struct {
			AmbientC   float64            `json:"ambient_c"`
			DtS        float64            `json:"dt_s"`
			RailLoadsA map[string]float64 `json:"rail_loads_a"`
		}
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		return board.EvaluateElectricalStep(req.AmbientC, req.DtS, req.RailLoadsA), nil
	})

	hotReloaded := make(chan string, 1)
	apBridge.SetBoardHotReloadHandler(func(_ bus.Artifact, bp mechatronics.BoardPackage) {
		hotReloaded <- bp.ID
	})

	if _, err := traceApp.ShareArtifact(ctx, board.ID, "np-board", board); err != nil {
		t.Fatalf("trace share board: %v", err)
	}
	select {
	case id := <-hotReloaded:
		if id != board.ID {
			t.Fatalf("expected hot-reloaded board %q, got %q", board.ID, id)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for .np-board hot-reload")
	}

	stepRes, err := apBridge.CallPeerBoardStep(ctx, "trace", board.ID, 30.0, 0.25, map[string]float64{
		"28V_MAIN":     18.0,
		"5V_SERVO_BEC": 5.0,
		"3V3_MCU":      0.7,
	})
	if err != nil {
		t.Fatalf("CallPeerBoardStep failed: %v", err)
	}
	if stepRes.Brownout || stepRes.RailVoltagesV["28V_MAIN"] < 26.0 {
		t.Fatalf("unexpected peer board electrical step: %+v", stepRes)
	}

	var benchOut map[string]any
	if err := traceApp.Call(ctx, "aperture", "controller.run_bench", map[string]any{
		"scenario":   "step_pitch",
		"duration_s": 2.0,
		"rate_hz":    200,
	}, &benchOut); err != nil {
		t.Fatalf("controller.run_bench RPC failed: %v", err)
	}
	if pass, _ := benchOut["pass"].(bool); !pass {
		t.Fatalf("expected controller.run_bench pass=true, got %+v", benchOut)
	}
}
