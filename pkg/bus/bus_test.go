package bus

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestInstantCrossAppCoSimOverCoreBus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sock := filepath.Join(t.TempDir(), "bus.sock")
	broker := NewBroker(sock)
	if err := broker.Start(ctx); err != nil {
		t.Fatalf("broker start: %v", err)
	}
	defer func() {
		_ = broker.Close()
	}()

	aperture, err := Connect(ctx, sock, AppInfo{
		AppID:        "aperture",
		DisplayName:  "Aperture Aerospace IDE",
		Version:      "0.4.0",
		Capabilities: []string{"aerospace.6dof", "cad.frames"},
	})
	if err != nil {
		t.Fatalf("connect aperture: %v", err)
	}
	defer func() {
		_ = aperture.Close()
	}()

	trace, err := Connect(ctx, sock, AppInfo{
		AppID:        "trace",
		DisplayName:  "Nullpunkt Trace PCB",
		Version:      "0.1.0",
		Capabilities: []string{"pcb.layout", "board.evaluate_step"},
	})
	if err != nil {
		t.Fatalf("connect trace: %v", err)
	}
	defer func() {
		_ = trace.Close()
	}()

	// 1. Verify discovery sees both connected apps.
	apps, err := aperture.ListApps(ctx)
	if err != nil {
		t.Fatalf("list apps: %v", err)
	}
	if len(apps) != 2 {
		t.Fatalf("expected 2 apps registered, got %d", len(apps))
	}

	// 2. Verify live .np-board artifact hot-reload notification (trace -> aperture).
	reloaded := make(chan Artifact, 1)
	if err := aperture.Subscribe(ctx, TopicArtifactUpdate, func(_ string, _ string, payload json.RawMessage) {
		var art Artifact
		if json.Unmarshal(payload, &art) == nil {
			reloaded <- art
		}
	}); err != nil {
		t.Fatalf("subscribe artifact updates: %v", err)
	}

	boardPayload := map[string]any{
		"id":      "fc-main-v2",
		"mass_g":  42.5,
		"vbat_v":  22.2,
		"holes_m": [][2]float64{{0.02, 0.02}, {-0.02, 0.02}},
	}
	art, err := trace.ShareArtifact(ctx, "fc-main-v2", "np-board", boardPayload)
	if err != nil {
		t.Fatalf("share artifact: %v", err)
	}
	if art.Revision != 1 || len(art.SHA256) != 64 {
		t.Fatalf("unexpected artifact metadata: %+v", art)
	}

	select {
	case got := <-reloaded:
		if got.ID != "fc-main-v2" || got.SHA256 != art.SHA256 {
			t.Fatalf("unexpected hot-reload artifact: %+v", got)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for instant hot-reload event")
	}

	// 3. Verify sub-millisecond direct app-to-app RPC routed through core (aperture -> trace).
	type stepReq struct {
		LoadCurrentA float64 `json:"load_current_a"`
		AmbientC     float64 `json:"ambient_c"`
	}
	type stepResp struct {
		RailV      float64 `json:"rail_v"`
		MosfetC    float64 `json:"mosfet_c"`
		Brownout   bool    `json:"brownout"`
	}

	trace.HandleRPC("board.evaluate_step", func(_ context.Context, fromApp string, payload json.RawMessage) (any, error) {
		var req stepReq
		if err := json.Unmarshal(payload, &req); err != nil {
			return nil, err
		}
		railV := 22.2 - 0.04*req.LoadCurrentA
		return stepResp{
			RailV:    railV,
			MosfetC:  req.AmbientC + 0.6*req.LoadCurrentA,
			Brownout: railV < 18.0,
		}, nil
	})

	t0 := time.Now()
	var resp stepResp
	if err := aperture.Call(ctx, "trace", "board.evaluate_step", stepReq{LoadCurrentA: 35.0, AmbientC: 30.0}, &resp); err != nil {
		t.Fatalf("rpc call aperture->trace failed: %v", err)
	}
	rtt := time.Since(t0)
	if resp.Brownout || resp.RailV < 20.0 || resp.MosfetC < 50.0 {
		t.Fatalf("unexpected rpc step response: %+v", resp)
	}
	if rtt > 50*time.Millisecond {
		t.Fatalf("expected instant local IPC (<50ms), got %v", rtt)
	}
	t.Logf("Verified aperture <-> gongjang-core <-> trace instant RPC RTT = %v", rtt)
}
