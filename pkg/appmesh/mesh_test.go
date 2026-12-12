package appmesh

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppMesh_ZeroDaemonCrossAppMenusAndLiveSync(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "mesh.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. App A (Aperture) joins first with NO external daemon running -> silently hosts embedded broker.
	aperture, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest: AppManifest{
			AppID:       "aperture",
			DisplayName: "Aperture Aerospace IDE",
			Version:     "0.5.0",
			Domain:      "aerospace",
			Menus: []MenuContribution{
				{
					ID:           "aperture.iron_bird",
					Label:        "Run Iron-Bird Bench in Aperture",
					MenuPath:     "Apps",
					Action:       "run_iron_bird",
					AcceptsTypes: []string{"np-board", "controller"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("aperture Join: %v", err)
	}
	defer func() { _ = aperture.Close() }()
	if !aperture.IsHost() {
		t.Fatalf("expected first app (aperture) to silently host embedded broker")
	}

	// 2. App B (Trace PCB) joins second -> attaches to aperture's embedded broker transparently.
	trace, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest: AppManifest{
			AppID:       "trace",
			DisplayName: "Trace PCB & Electronics",
			Version:     "0.1.0",
			Domain:      "pcb",
			Menus: []MenuContribution{
				{
					ID:           "trace.edit_pcb",
					Label:        "Edit PCB in Trace…",
					MenuPath:     "Apps",
					Action:       "open_board",
					AcceptsTypes: []string{"np-board"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("trace Join: %v", err)
	}
	defer func() { _ = trace.Close() }()
	if trace.IsHost() {
		t.Fatalf("expected second app (trace) to attach as peer, not start a second broker")
	}

	// 3. Aperture discovers Trace's contributed menu for .np-board items.
	boardMenus := aperture.ForeignMenus(ctx, "np-board")
	if len(boardMenus) != 1 || boardMenus[0].ID != "trace.edit_pcb" || !boardMenus[0].Running {
		t.Fatalf("unexpected foreign menus for np-board: %+v", boardMenus)
	}

	// 4. Aperture clicks "Edit PCB in Trace…" targeting fc_primary_01 -> Trace receives instant deep-link.
	var gotInv ActionInvocation
	trace.OnAction(func(_ context.Context, inv ActionInvocation) (ActionResult, error) {
		gotInv = inv
		return ActionResult{OK: true, Focused: true, Message: "opened " + inv.TargetID}, nil
	})

	res, err := aperture.InvokeMenu(ctx, "trace.edit_pcb", ActionInvocation{
		TargetType: "np-board",
		TargetID:   "fc_primary_01",
	})
	if err != nil {
		t.Fatalf("InvokeMenu(trace.edit_pcb): %v", err)
	}
	if !res.OK || !res.Focused || gotInv.TargetID != "fc_primary_01" || gotInv.FromApp != "aperture" {
		t.Fatalf("unexpected action result/invocation: res=%+v inv=%+v", res, gotInv)
	}

	// 5. Real-time live state sync: Trace edits fc_primary_01 -> Aperture receives live update in <50ms.
	var mu sync.Mutex
	var received []StateUpdate
	doneCh := make(chan struct{}, 2)
	aperture.OnStateUpdate("np-board", func(upd StateUpdate) {
		mu.Lock()
		received = append(received, upd)
		mu.Unlock()
		select {
		case doneCh <- struct{}{}:
		default:
		}
	})

	// Allow subscription registration to settle.
	time.Sleep(30 * time.Millisecond)

	boardPayload := map[string]any{"board_id": "fc_primary_01", "width_mm": 74.5, "rail_28v_amps": 11.2}
	if _, err := trace.PublishState(ctx, "np-board", "fc_primary_01", boardPayload); err != nil {
		t.Fatalf("trace PublishState: %v", err)
	}
	// Identical duplicate should be deduplicated by SHA-256.
	if _, err := trace.PublishState(ctx, "np-board", "fc_primary_01", boardPayload); err != nil {
		t.Fatalf("trace PublishState dup: %v", err)
	}

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for live np-board state update in aperture")
	}
	time.Sleep(60 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 {
		t.Fatalf("expected 1 deduplicated live update, got %d", len(received))
	}
	if received[0].SenderApp != "trace" || received[0].EntityID != "fc_primary_01" {
		t.Fatalf("unexpected live update: %+v", received[0])
	}
}

func TestAppMesh_AutomaticHostFailover(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "failover.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	hostApp, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		ReconnectInterval: 50 * time.Millisecond,
		DisableAutoLaunch: true,
		Manifest:          AppManifest{AppID: "aperture", DisplayName: "Aperture"},
	})
	if err != nil {
		t.Fatalf("hostApp Join: %v", err)
	}

	peerApp, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		ReconnectInterval: 50 * time.Millisecond,
		DisableAutoLaunch: true,
		Manifest:          AppManifest{AppID: "trace", DisplayName: "Trace"},
	})
	if err != nil {
		t.Fatalf("peerApp Join: %v", err)
	}
	defer func() { _ = peerApp.Close() }()

	liveCh := make(chan StateUpdate, 1)
	peerApp.OnStateUpdate("np-board", func(upd StateUpdate) {
		liveCh <- upd
	})

	// Close the original host app — peerApp must automatically elect itself as new host!
	if err := hostApp.Close(); err != nil {
		t.Fatalf("hostApp Close: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for !peerApp.IsHost() {
		if time.Now().After(deadline) {
			t.Fatalf("peerApp did not automatically promote itself to host broker after hostApp closed")
		}
		time.Sleep(40 * time.Millisecond)
	}

	// A third app joins the promoted host and streams a live state update immediately!
	app3, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		ReconnectInterval: 50 * time.Millisecond,
		DisableAutoLaunch: true,
		Manifest:          AppManifest{AppID: "marine", DisplayName: "Marine"},
	})
	if err != nil {
		t.Fatalf("app3 Join after failover: %v", err)
	}
	defer func() { _ = app3.Close() }()

	if _, err := app3.PublishState(ctx, "np-board", "hull_ecu", map[string]any{"temp_c": 41.2}); err != nil {
		t.Fatalf("app3 PublishState: %v", err)
	}
	select {
	case upd := <-liveCh:
		if upd.SenderApp != "marine" || upd.EntityID != "hull_ecu" {
			t.Fatalf("unexpected failover update: %+v", upd)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for live update after automatic broker failover")
	}
}

// TestAppMesh_ColdLaunchFromForeignMenu verifies real OS-level spawning of a
// closed sibling app when the user clicks its menu item in another app.
func TestAppMesh_ColdLaunchFromForeignMenu(t *testing.T) {
	if os.Getenv("APPMESH_HELPER_CHILD") == "1" {
		runHelperPeerChild(t)
		return
	}

	dir := t.TempDir()
	sock := filepath.Join(dir, "launch.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Create a tiny shell wrapper that launches this test binary in helper-peer mode.
	selfBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	launcherScript := filepath.Join(dir, "trace-peer.sh")
	scriptBody := "#!/bin/sh\nexport APPMESH_HELPER_CHILD=1\nexec \"" + selfBin + "\" -test.run=^TestAppMesh_ColdLaunchFromForeignMenu$\n"
	if err := os.WriteFile(launcherScript, []byte(scriptBody), 0o700); err != nil {
		t.Fatalf("write launcher script: %v", err)
	}

	// Persist the closed Trace app's manifest so Aperture discovers its menu on disk.
	store := NewManifestStore(regDir)
	if err := store.Save(AppManifest{
		AppID:       "trace",
		DisplayName: "Trace PCB",
		Version:     "0.1.0",
		Executable:  launcherScript,
		Menus: []MenuContribution{
			{
				ID:           "trace.edit_pcb",
				Label:        "Edit PCB in Trace…",
				MenuPath:     "Apps",
				Action:       "open_board",
				AcceptsTypes: []string{"np-board"},
			},
		},
	}); err != nil {
		t.Fatalf("save trace manifest: %v", err)
	}

	aperture, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		LaunchWaitTimeout: 6 * time.Second,
		Manifest:          AppManifest{AppID: "aperture", DisplayName: "Aperture"},
	})
	if err != nil {
		t.Fatalf("aperture Join: %v", err)
	}
	defer func() { _ = aperture.Close() }()

	menus := aperture.ForeignMenus(ctx, "np-board")
	if len(menus) != 1 || menus[0].Running {
		t.Fatalf("expected 1 offline menu before click, got %+v", menus)
	}

	// Click the menu item! appmesh spawns trace-peer.sh, waits for join, delivers RPC!
	res, err := aperture.InvokeMenu(ctx, "trace.edit_pcb", ActionInvocation{
		TargetType: "np-board",
		TargetID:   "fc_primary_01",
	})
	if err != nil {
		t.Fatalf("InvokeMenu cold launch failed: %v", err)
	}
	if !res.OK || !res.Launched || !res.Focused {
		t.Fatalf("expected OK+Launched+Focused, got %+v", res)
	}
	var payload map[string]string
	if err := json.Unmarshal(res.Payload, &payload); err != nil || payload["opened"] != "fc_primary_01" {
		t.Fatalf("unexpected child payload: %s", string(res.Payload))
	}
}

func runHelperPeerChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan struct{})
	node, err := Join(ctx, Options{
		SocketPath:  os.Getenv("GONGJANG_BUS_SOCK"),
		RegistryDir: os.Getenv("NULLPUNKT_APP_REGISTRY"),
		Manifest: AppManifest{
			AppID:       "trace",
			DisplayName: "Trace PCB",
			Version:     "0.1.0",
		},
	})
	if err != nil {
		t.Fatalf("helper child Join: %v", err)
	}
	defer func() { _ = node.Close() }()

	node.OnAction(func(_ context.Context, inv ActionInvocation) (ActionResult, error) {
		raw, _ := json.Marshal(map[string]string{"opened": inv.TargetID})
		go func() {
			time.Sleep(150 * time.Millisecond)
			close(done)
		}()
		return ActionResult{OK: true, Focused: true, Payload: raw}, nil
	})

	select {
	case <-done:
	case <-ctx.Done():
	}
}

func TestAppMesh_WildcardAndCoRegisteredStateHandlers(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "wild.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	listener, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest:          AppManifest{AppID: "aperture", DisplayName: "Aperture"},
	})
	if err != nil {
		t.Fatalf("listener Join: %v", err)
	}
	defer func() { _ = listener.Close() }()

	sender, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest:          AppManifest{AppID: "trace", DisplayName: "Trace"},
	})
	if err != nil {
		t.Fatalf("sender Join: %v", err)
	}
	defer func() { _ = sender.Close() }()

	var exact1, exact2, wildCount atomic.Int32
	allDone := make(chan struct{}, 4)
	bump := func(ctr *atomic.Int32) {
		ctr.Add(1)
		if exact1.Load() >= 1 && exact2.Load() >= 1 && wildCount.Load() >= 2 {
			select {
			case allDone <- struct{}{}:
			default:
			}
		}
	}

	listener.OnStateUpdate("np-board", func(_ StateUpdate) { bump(&exact1) })
	listener.OnStateUpdate("np-board", func(_ StateUpdate) { bump(&exact2) })
	listener.OnStateUpdate("*", func(_ StateUpdate) { bump(&wildCount) })

	time.Sleep(30 * time.Millisecond)

	if _, err := sender.PublishState(ctx, "np-board", "b1", map[string]any{"rev": 1}); err != nil {
		t.Fatalf("PublishState np-board: %v", err)
	}
	if _, err := sender.PublishState(ctx, "np-harness", "h1", map[string]any{"rev": 1}); err != nil {
		t.Fatalf("PublishState np-harness: %v", err)
	}

	select {
	case <-allDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out: exact1=%d exact2=%d wild=%d", exact1.Load(), exact2.Load(), wildCount.Load())
	}
	time.Sleep(40 * time.Millisecond)
	if exact1.Load() != 1 || exact2.Load() != 1 || wildCount.Load() != 2 {
		t.Fatalf("unexpected counts: exact1=%d exact2=%d wild=%d, want 1, 1, 2", exact1.Load(), exact2.Load(), wildCount.Load())
	}
}

func TestAppMesh_ColdLaunchForwardsManifestArgs(t *testing.T) {
	if os.Getenv("APPMESH_ARGS_CHILD") == "1" {
		want := os.Getenv("APPMESH_EXPECTED_ARG")
		found := false
		for _, a := range os.Args {
			if a == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected manifest arg %q in os.Args %v", want, os.Args)
		}
		runHelperPeerChild(t)
		return
	}

	dir := t.TempDir()
	sock := filepath.Join(dir, "args.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	selfBin, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	launcherScript := filepath.Join(dir, "trace-args.sh")
	scriptBody := "#!/bin/sh\nexport APPMESH_ARGS_CHILD=1\nexport APPMESH_EXPECTED_ARG=\"--custom-mesh-flag\"\nexec \"" + selfBin + "\" -test.run=^TestAppMesh_ColdLaunchForwardsManifestArgs$ -- \"$@\"\n"
	if err := os.WriteFile(launcherScript, []byte(scriptBody), 0o700); err != nil {
		t.Fatalf("write launcher script: %v", err)
	}

	store := NewManifestStore(regDir)
	if err := store.Save(AppManifest{
		AppID:       "trace",
		DisplayName: "Trace PCB",
		Version:     "0.1.0",
		Executable:  launcherScript,
		Args:        []string{"--custom-mesh-flag"},
		Menus: []MenuContribution{
			{ID: "trace.open_with_args", Label: "Open", MenuPath: "Apps", Action: "open_board"},
		},
	}); err != nil {
		t.Fatalf("save manifest: %v", err)
	}

	aperture, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		LaunchWaitTimeout: 6 * time.Second,
		Manifest:          AppManifest{AppID: "aperture", DisplayName: "Aperture"},
	})
	if err != nil {
		t.Fatalf("aperture Join: %v", err)
	}
	defer func() { _ = aperture.Close() }()

	res, err := aperture.InvokeMenu(ctx, "trace.open_with_args", ActionInvocation{TargetID: "board_args_ok"})
	if err != nil || !res.OK || !res.Launched {
		t.Fatalf("InvokeMenu with Args failed: res=%+v err=%v", res, err)
	}
}
