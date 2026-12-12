package busbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/appmesh"
	"github.com/NullPunktsystems/Gongjang-core/pkg/mechatronics"
)

const (
	defaultVersion  = "1.0.0"
	boardEntityType = "np-board"
	deepLinkWindow  = 10 * time.Second
)

// LiveMeshOptions configures a zero-daemon cross-app live mesh node.
type LiveMeshOptions struct {
	AppID             string
	DisplayName       string
	Domain            string
	Menus             []appmesh.MenuContribution
	SocketPath        string
	RegistryDir       string
	Version           string
	Executable        string
	DisableAutoLaunch bool
}

// LiveMesh wraps gongjang-core's zero-daemon appmesh.Node with cross-app menu
// contributions, validated .np-board bidirectional sync, SHA-256 echo-loop
// protection, deep-link deduplication, and co-simulation topic handlers.
type LiveMesh struct {
	node  *appmesh.Node
	appID string

	mu              sync.RWMutex
	latestBoards    map[string]mechatronics.BoardPackage
	lastBoardHash   map[string]string
	deepLinkSeen    map[string]time.Time
	foreignMenus    []appmesh.ResolvedMenu
	onBoardLive     func(mechatronics.BoardPackage)
	onMenusLive     func([]appmesh.ResolvedMenu)
	onAction        func(appmesh.ActionInvocation) (appmesh.ActionResult, error)
	latestHarness   AirframeHarnessPayload
	hasHarness      bool
	lastHarnessHash string
	onHarnessLive   func(AirframeHarnessPayload)
	latestEnv       AirframeEnvPayload
	hasEnv          bool
	lastEnvHash     string
	onEnvLive       func(AirframeEnvPayload)
	latestHIL       HILTelemetryPayload
	hasHIL          bool
	onHILLive       func(HILTelemetryPayload)
}

// DefaultApertureMenus returns the cross-app menu entries a vehicle/aerospace
// CAD app contributes into sibling Nullpunkt apps.
func DefaultApertureMenus() []appmesh.MenuContribution {
	return []appmesh.MenuContribution{
		{
			ID:           "aperture.open_airframe",
			Label:        "Open in Aperture (3D Airframe)",
			MenuPath:     "Apps",
			TargetAppID:  "aperture",
			Action:       "open_airframe",
			AcceptsTypes: []string{"*"},
			Description:  "Focus or launch Aperture Aerospace IDE",
		},
		{
			ID:           "aperture.iron_bird",
			Label:        "Sync & Run Iron-Bird Bench in Aperture",
			MenuPath:     "Apps",
			TargetAppID:  "aperture",
			Action:       "run_iron_bird",
			AcceptsTypes: []string{boardEntityType, "controller"},
			Description:  "Hot-sync this board/controller into Aperture and run live 200-1000 Hz coupled flight bench",
		},
	}
}

// DefaultTraceMenus returns the cross-app menu entries an electronics/PCB app
// contributes into sibling Nullpunkt apps.
func DefaultTraceMenus() []appmesh.MenuContribution {
	return []appmesh.MenuContribution{
		{
			ID:           "trace.edit_pcb",
			Label:        "Edit PCB in Trace…",
			MenuPath:     "Apps",
			TargetAppID:  "trace",
			Action:       "open_board",
			AcceptsTypes: []string{boardEntityType},
			Description:  "Focus or launch Nullpunkt Trace to edit this .np-board live",
		},
		{
			ID:           "trace.open_harness",
			Label:        "Inspect Wire Harness in Trace…",
			MenuPath:     "Apps",
			TargetAppID:  "trace",
			Action:       "open_harness",
			AcceptsTypes: []string{"*"},
			Description:  "Focus or launch Nullpunkt Trace to inspect wire harness and EWIS separation",
		},
	}
}

// RegisterInstalledManifest persists an AppManifest to registryDir so sibling
// apps discover its cross-app menus even before first GUI launch.
func RegisterInstalledManifest(manifest appmesh.AppManifest, registryDir string) error {
	if strings.TrimSpace(manifest.AppID) == "" {
		return errors.New("busbridge: manifest app_id is required")
	}
	if strings.TrimSpace(manifest.Version) == "" {
		manifest.Version = defaultVersion
	}
	if strings.TrimSpace(manifest.Executable) == "" {
		if resolved, err := os.Executable(); err == nil {
			manifest.Executable = resolved
		}
	}
	if err := appmesh.NewManifestStore(registryDir).Save(manifest); err != nil {
		return fmt.Errorf("busbridge: save %s manifest: %w", manifest.AppID, err)
	}
	return nil
}

// JoinLiveMesh connects an application to the zero-daemon live cross-app mesh.
// If no sibling app is running yet, appmesh silently bootstraps an embedded
// local broker with automatic failover.
func JoinLiveMesh(ctx context.Context, opts LiveMeshOptions) (*LiveMesh, error) {
	appID := strings.TrimSpace(opts.AppID)
	if appID == "" {
		appID = "aperture"
	}
	displayName := strings.TrimSpace(opts.DisplayName)
	if displayName == "" {
		switch appID {
		case "trace":
			displayName = "Nullpunkt Trace"
		case "aperture":
			displayName = "Aperture Aerospace IDE"
		default:
			displayName = appID
		}
	}
	domain := strings.TrimSpace(opts.Domain)
	if domain == "" {
		if appID == "trace" {
			domain = "electronics"
		} else {
			domain = "aerospace"
		}
	}
	menus := opts.Menus
	if menus == nil {
		if appID == "trace" {
			menus = DefaultTraceMenus()
		} else if appID == "aperture" {
			menus = DefaultApertureMenus()
		}
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = defaultVersion
	}

	node, err := appmesh.Join(ctx, appmesh.Options{
		SocketPath:        opts.SocketPath,
		RegistryDir:       opts.RegistryDir,
		DisableAutoLaunch: opts.DisableAutoLaunch,
		Manifest: appmesh.AppManifest{
			AppID:       appID,
			DisplayName: displayName,
			Version:     ver,
			Executable:  strings.TrimSpace(opts.Executable),
			Domain:      domain,
			Menus:       menus,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("busbridge: join live mesh: %w", err)
	}

	lm := &LiveMesh{
		node:          node,
		appID:         appID,
		latestBoards:  map[string]mechatronics.BoardPackage{},
		lastBoardHash: map[string]string{},
		deepLinkSeen:  map[string]time.Time{},
		foreignMenus:  []appmesh.ResolvedMenu{},
	}

	node.OnAction(func(_ context.Context, inv appmesh.ActionInvocation) (appmesh.ActionResult, error) {
		lm.mu.RLock()
		h := lm.onAction
		lm.mu.RUnlock()
		if h != nil {
			return h(inv)
		}
		return appmesh.ActionResult{
			OK:      true,
			Focused: true,
			Message: fmt.Sprintf("%s received %q for %q", displayName, inv.Action, inv.TargetID),
		}, nil
	})

	node.OnStateUpdate(boardEntityType, func(upd appmesh.StateUpdate) {
		var bp mechatronics.BoardPackage
		if err := json.Unmarshal(upd.Payload, &bp); err != nil {
			return
		}
		if err := ValidateBoardPackage(bp); err != nil {
			return
		}
		hash, err := boardSHA256(bp)
		if err != nil {
			return
		}

		lm.mu.Lock()
		if lm.lastBoardHash[bp.ID] == hash {
			lm.mu.Unlock()
			return
		}
		lm.lastBoardHash[bp.ID] = hash
		lm.latestBoards[bp.ID] = bp
		cb := lm.onBoardLive
		lm.mu.Unlock()

		if cb != nil {
			cb(bp)
		}
	})

	node.OnMenuChange(func(menus []appmesh.ResolvedMenu) {
		snapshot := append([]appmesh.ResolvedMenu(nil), menus...)
		lm.mu.Lock()
		lm.foreignMenus = snapshot
		cb := lm.onMenusLive
		lm.mu.Unlock()

		if cb != nil {
			cb(snapshot)
		}
	})

	lm.registerCosimHandlers()

	qctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	initialMenus := node.ForeignMenus(qctx, "")
	cancel()

	lm.mu.Lock()
	lm.foreignMenus = append([]appmesh.ResolvedMenu(nil), initialMenus...)
	lm.mu.Unlock()

	return lm, nil
}

// ValidateBoardPackage checks finite physical bounds and safe identifiers on a
// .np-board payload received from or published to the mesh.
func ValidateBoardPackage(bp mechatronics.BoardPackage) error {
	id := strings.TrimSpace(bp.ID)
	if id == "" || len(id) > maxPayloadEntityLen {
		return errors.New("busbridge: board id must be 1..128 chars")
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return fmt.Errorf("busbridge: invalid board id %q", bp.ID)
	}
	if !isFiniteVal(bp.LengthMM) || bp.LengthMM <= 0 || bp.LengthMM > 5000 ||
		!isFiniteVal(bp.WidthMM) || bp.WidthMM <= 0 || bp.WidthMM > 5000 ||
		!isFiniteVal(bp.ThicknessMM) || bp.ThicknessMM <= 0 || bp.ThicknessMM > 100 ||
		!isFiniteVal(bp.ComponentMaxHeightMM) || bp.ComponentMaxHeightMM < 0 || bp.ComponentMaxHeightMM > 1000 ||
		!isFiniteVal(bp.MassG) || bp.MassG < 0 || bp.MassG > 1e6 {
		return errors.New("busbridge: board dimensions or mass out of bounds")
	}
	for i, h := range bp.MountingHoles {
		if !isFiniteVal(h.LocalXMM) || !isFiniteVal(h.LocalYMM) ||
			!isFiniteVal(h.DrillDiaMM) || h.DrillDiaMM <= 0 || h.DrillDiaMM > 100 {
			return fmt.Errorf("busbridge: invalid mounting hole[%d]", i)
		}
	}
	for i, r := range bp.PowerRails {
		if !isFiniteVal(r.NominalVoltV) || r.NominalVoltV < 0 ||
			!isFiniteVal(r.MaxCurrentA) || r.MaxCurrentA < 0 ||
			!isFiniteVal(r.SeriesOhm) || r.SeriesOhm < 0 ||
			!isFiniteVal(r.BrownoutVoltV) || r.BrownoutVoltV < 0 {
			return fmt.Errorf("busbridge: invalid power rail[%d]", i)
		}
	}
	for i, n := range bp.ThermalNodes {
		if !isFiniteVal(n.QuiescentW) || n.QuiescentW < 0 ||
			!isFiniteVal(n.RdsOnOhm) || n.RdsOnOhm < 0 ||
			!isFiniteVal(n.ThermalRJaCW) || n.ThermalRJaCW < 0 ||
			!isFiniteVal(n.MaxJunctionC) || math.IsNaN(n.CurrentTempC) || math.IsInf(n.CurrentTempC, 0) {
			return fmt.Errorf("busbridge: invalid thermal node[%d]", i)
		}
	}
	return nil
}

// Close leaves the live mesh cleanly (sibling apps auto-failover if we were host).
func (lm *LiveMesh) Close() error {
	if lm == nil || lm.node == nil {
		return nil
	}
	return lm.node.Close()
}

// Node returns the underlying gongjang-core appmesh node.
func (lm *LiveMesh) Node() *appmesh.Node {
	if lm == nil {
		return nil
	}
	return lm.node
}

// PublishBoardLive validates bp and broadcasts it to sibling apps unless its
// canonical SHA-256 matches the last published or received state for bp.ID.
func (lm *LiveMesh) PublishBoardLive(ctx context.Context, bp mechatronics.BoardPackage) error {
	if lm == nil || lm.node == nil {
		return errors.New("busbridge: live mesh not active")
	}
	if err := ValidateBoardPackage(bp); err != nil {
		return fmt.Errorf("busbridge: invalid board package: %w", err)
	}
	hash, err := boardSHA256(bp)
	if err != nil {
		return err
	}

	lm.mu.Lock()
	if lm.lastBoardHash[bp.ID] == hash {
		lm.mu.Unlock()
		return nil
	}
	prevHash, hadPrevHash := lm.lastBoardHash[bp.ID]
	prevBoard, hadPrevBoard := lm.latestBoards[bp.ID]
	lm.lastBoardHash[bp.ID] = hash
	lm.latestBoards[bp.ID] = bp
	lm.mu.Unlock()

	if _, err := lm.node.PublishState(ctx, boardEntityType, bp.ID, bp); err != nil {
		lm.mu.Lock()
		if lm.lastBoardHash[bp.ID] == hash {
			if hadPrevHash {
				lm.lastBoardHash[bp.ID] = prevHash
			} else {
				delete(lm.lastBoardHash, bp.ID)
			}
			if hadPrevBoard {
				lm.latestBoards[bp.ID] = prevBoard
			} else {
				delete(lm.latestBoards, bp.ID)
			}
		}
		lm.mu.Unlock()
		return fmt.Errorf("busbridge: publish board %q: %w", bp.ID, err)
	}
	return nil
}

// SetBoardLiveHandler registers a callback triggered when a sibling app sends
// a validated, non-duplicate .np-board update.
func (lm *LiveMesh) SetBoardLiveHandler(fn func(mechatronics.BoardPackage)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onBoardLive = fn
	lm.mu.Unlock()
}

// SetActionHandler registers a handler for incoming cross-app menu invocations.
func (lm *LiveMesh) SetActionHandler(fn func(appmesh.ActionInvocation) (appmesh.ActionResult, error)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onAction = fn
	lm.mu.Unlock()
}

// SetMenusLiveHandler registers a callback fired when sibling apps join or leave.
func (lm *LiveMesh) SetMenusLiveHandler(fn func([]appmesh.ResolvedMenu)) {
	if lm == nil {
		return
	}
	lm.mu.Lock()
	lm.onMenusLive = fn
	lm.mu.Unlock()
}

// ForeignMenus queries live sibling menu contributions matching acceptType.
func (lm *LiveMesh) ForeignMenus(acceptType string) []appmesh.ResolvedMenu {
	if lm == nil || lm.node == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	menus := lm.node.ForeignMenus(ctx, acceptType)
	if acceptType == "" || acceptType == "*" {
		lm.mu.Lock()
		lm.foreignMenus = append([]appmesh.ResolvedMenu(nil), menus...)
		lm.mu.Unlock()
	}
	return menus
}

// CachedForeignMenus returns the last menu snapshot without blocking the UI thread.
func (lm *LiveMesh) CachedForeignMenus() []appmesh.ResolvedMenu {
	if lm == nil {
		return nil
	}
	lm.mu.RLock()
	defer lm.mu.RUnlock()
	return append([]appmesh.ResolvedMenu(nil), lm.foreignMenus...)
}

// InvokeForeignMenu opens or focuses the sibling app owning menuID on targetID.
func (lm *LiveMesh) InvokeForeignMenu(
	ctx context.Context,
	menuID string,
	targetType string,
	targetID string,
) (appmesh.ActionResult, error) {
	if lm == nil || lm.node == nil {
		return appmesh.ActionResult{}, errors.New("busbridge: live mesh not active")
	}
	return lm.node.InvokeMenu(ctx, menuID, appmesh.ActionInvocation{
		TargetType: targetType,
		TargetID:   targetID,
	})
}

// LatestBoard returns the most recently synced .np-board by ID.
func (lm *LiveMesh) LatestBoard(id string) (mechatronics.BoardPackage, bool) {
	if lm == nil {
		return mechatronics.BoardPackage{}, false
	}
	lm.mu.RLock()
	defer lm.mu.RUnlock()
	bp, ok := lm.latestBoards[id]
	return bp, ok
}

// ParseStartupDeepLink reads and trims the cold-launch deep-link environment
// variables set by appmesh when a sibling app launches this app on demand.
func ParseStartupDeepLink() (action, targetID string) {
	return strings.TrimSpace(os.Getenv("NULLPUNKT_OPEN_ACTION")),
		strings.TrimSpace(os.Getenv("NULLPUNKT_OPEN_TARGET"))
}

// RecordDeepLink tracks (action, targetID) deliveries within a recent startup
// window so cold-launch env-var activation and an immediate RPC for the same
// target are idempotent. Returns true on the first delivery.
func (lm *LiveMesh) RecordDeepLink(action, targetID string) bool {
	if lm == nil {
		return false
	}
	act := strings.TrimSpace(action)
	target := strings.TrimSpace(targetID)
	if act == "" && target == "" {
		return false
	}
	key := act + "\x00" + target
	now := time.Now()

	lm.mu.Lock()
	defer lm.mu.Unlock()

	for k, ts := range lm.deepLinkSeen {
		if now.Sub(ts) > deepLinkWindow {
			delete(lm.deepLinkSeen, k)
		}
	}
	if ts, ok := lm.deepLinkSeen[key]; ok && now.Sub(ts) <= deepLinkWindow {
		return false
	}
	lm.deepLinkSeen[key] = now
	return true
}

func boardSHA256(bp mechatronics.BoardPackage) (string, error) {
	raw, err := json.Marshal(bp)
	if err != nil {
		return "", fmt.Errorf("busbridge: marshal board %q: %w", bp.ID, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
