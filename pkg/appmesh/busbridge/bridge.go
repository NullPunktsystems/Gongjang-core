// Package busbridge connects Nullpunkt engineering applications to the
// gongjang-core Unix IPC bus and zero-daemon appmesh, enabling sub-millisecond
// cross-app RPC, validated live .np-board hot-reload, wire-harness & bay-env
// co-simulation, and closed-loop HIL telemetry.
package busbridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
	"github.com/NullPunktsystems/Gongjang-core/pkg/controller"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

// BoardHotReloadHandler is invoked whenever a peer app shares an updated
// .np-board artifact over the gongjang-core IPC bus.
type BoardHotReloadHandler func(art bus.Artifact, board mechatronics.BoardPackage)

// Bridge owns a live connection to the gongjang-core IPC bus.
type Bridge struct {
	client *bus.Client
	appID  string

	mu            sync.RWMutex
	latestBoards  map[string]mechatronics.BoardPackage
	onBoardReload BoardHotReloadHandler
	activeScript  string
	vehicleName   string
}

// ConnectApp dials sockPath (or bus.DefaultSocketPath()) and registers info
// on the gongjang-core instant IPC bus.
func ConnectApp(ctx context.Context, sockPath string, info bus.AppInfo) (*Bridge, error) {
	if strings.TrimSpace(info.AppID) == "" {
		info.AppID = "aperture"
	}
	if strings.TrimSpace(info.DisplayName) == "" {
		info.DisplayName = info.AppID
	}
	c, err := bus.Connect(ctx, sockPath, info)
	if err != nil {
		return nil, err
	}

	b := &Bridge{
		client:       c,
		appID:        info.AppID,
		latestBoards: map[string]mechatronics.BoardPackage{},
		activeScript: controller.DefaultControlScript(),
	}
	b.registerHandlers(ctx)
	return b, nil
}

// Connect dials sockPath (or bus.DefaultSocketPath()) and registers a vehicle
// engineering peer on the gongjang-core instant IPC bus.
func Connect(ctx context.Context, sockPath, version string) (*Bridge, error) {
	return ConnectApp(ctx, sockPath, bus.AppInfo{
		AppID:       "aperture",
		DisplayName: "Aperture Aerospace IDE",
		Version:     version,
		Capabilities: []string{
			"aerospace.oml",
			"aerospace.6dof",
			"mechatronics.frames",
			"mechatronics.fasteners",
			"controller.runtime",
			"board.hotreload",
		},
	})
}

// ConnectIfAvailable attempts a non-blocking quick connect (250ms timeout) when
// GONGJANG_BUS_SOCK is set or a local core broker is already running. Returns
// (nil, nil) when running standalone without a running core bus.
func ConnectIfAvailable(version string) (*Bridge, error) {
	sock := strings.TrimSpace(os.Getenv(bus.EnvBusSocket))
	if sock == "" {
		sock = bus.DefaultSocketPath()
	}
	if _, err := os.Stat(sock); err != nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	b, err := Connect(ctx, sock, version)
	if err != nil {
		return nil, nil
	}
	return b, nil
}

// Close disconnects cleanly from the core bus.
func (b *Bridge) Close() error {
	if b == nil || b.client == nil {
		return nil
	}
	return b.client.Close()
}

// Client returns the underlying gongjang-core bus client.
func (b *Bridge) Client() *bus.Client {
	if b == nil {
		return nil
	}
	return b.client
}

// SetBoardHotReloadHandler registers a callback invoked on instant .np-board updates.
func (b *Bridge) SetBoardHotReloadHandler(fn BoardHotReloadHandler) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.onBoardReload = fn
	b.mu.Unlock()
}

// SetActiveContext updates the active vehicle name and programmable controller
// script exposed to peer apps over the core bus.
func (b *Bridge) SetActiveContext(vehicleName, script string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if vehicleName != "" {
		b.vehicleName = vehicleName
	}
	if strings.TrimSpace(script) != "" {
		b.activeScript = script
	}
	b.mu.Unlock()
}

// LatestBoard returns the most recently hot-reloaded .np-board by ID.
func (b *Bridge) LatestBoard(id string) (mechatronics.BoardPackage, bool) {
	if b == nil {
		return mechatronics.BoardPackage{}, false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	bp, ok := b.latestBoards[id]
	return bp, ok
}

// ShareStructuralAssembly publishes live frames/fasteners/joints/boards onto
// the core bus so peer apps can inspect mounting holes & keepouts.
func (b *Bridge) ShareStructuralAssembly(ctx context.Context, asm *mechatronics.StructuralAssembly) (bus.Artifact, error) {
	if b == nil || b.client == nil {
		return bus.Artifact{}, bus.ErrNotConnected
	}
	if asm == nil || strings.TrimSpace(asm.ID) == "" {
		return bus.Artifact{}, fmt.Errorf("busbridge: structural assembly with id required")
	}
	return b.client.ShareArtifact(ctx, asm.ID, "np-assembly", asm)
}

// CallPeerBoardStep routes an instant electrical/thermal step RPC through the
// gongjang-core bus to a peer PCB app (e.g. "trace").
func (b *Bridge) CallPeerBoardStep(
	ctx context.Context,
	peerAppID string,
	boardID string,
	ambientC float64,
	dt float64,
	railLoadsA map[string]float64,
) (mechatronics.BoardElectricalStepResult, error) {
	if b == nil || b.client == nil {
		return mechatronics.BoardElectricalStepResult{}, bus.ErrNotConnected
	}
	var res mechatronics.BoardElectricalStepResult
	err := b.client.Call(ctx, peerAppID, "board.evaluate_step", map[string]any{
		"board_id":     boardID,
		"ambient_c":    ambientC,
		"dt_s":         dt,
		"rail_loads_a": railLoadsA,
	}, &res)
	return res, err
}

func (b *Bridge) registerHandlers(ctx context.Context) {
	statusMethod := b.appID + ".status"
	b.client.HandleRPC(statusMethod, func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		b.mu.RLock()
		name := b.vehicleName
		nBoards := len(b.latestBoards)
		b.mu.RUnlock()
		return map[string]any{
			"app":            b.appID,
			"vehicle_name":   name,
			"aircraft_name":  name,
			"mounted_boards": nBoards,
		}, nil
	})

	b.client.HandleRPC("controller.run_bench", func(_ context.Context, _ string, payload json.RawMessage) (any, error) {
		var req struct {
			Scenario  string  `json:"scenario"`
			DurationS float64 `json:"duration_s"`
			RateHz    int     `json:"rate_hz"`
			Script    string  `json:"script"`
		}
		_ = json.Unmarshal(payload, &req)
		src := strings.TrimSpace(req.Script)
		if src == "" {
			b.mu.RLock()
			src = b.activeScript
			b.mu.RUnlock()
		}
		prog, err := controller.Compile(src)
		if err != nil {
			return nil, err
		}
		return controller.RunIronBirdBench(prog, nil, req.Scenario, req.DurationS, req.RateHz)
	})

	_ = b.client.Subscribe(ctx, bus.TopicArtifactUpdate, func(_ string, _ string, payload json.RawMessage) {
		var art bus.Artifact
		if err := json.Unmarshal(payload, &art); err != nil || art.Kind != "np-board" {
			return
		}
		var bp mechatronics.BoardPackage
		if err := json.Unmarshal(art.PayloadJSON, &bp); err != nil || bp.ID == "" {
			return
		}
		if err := ValidateBoardPackage(bp); err != nil {
			return
		}
		b.mu.Lock()
		b.latestBoards[bp.ID] = bp
		cb := b.onBoardReload
		b.mu.Unlock()
		if cb != nil {
			cb(art, bp)
		}
	})
}
