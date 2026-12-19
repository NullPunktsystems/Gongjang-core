package appmesh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
)

const (
	TopicAppsChanged = "mesh.apps.changed"
	TopicStatePrefix = "mesh.state."
	RPCInvokeAction  = "mesh.invoke_action"
	RPCGetManifest   = "mesh.get_manifest"
)

// StateUpdate carries a live versioned entity update streamed between apps.
type StateUpdate struct {
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Revision   uint64          `json:"revision"`
	SenderApp  string          `json:"sender_app"`
	SHA256     string          `json:"sha256"`
	Payload    json.RawMessage `json:"payload"`
	SentAtUnix int64           `json:"sent_at_unix_ns"`
}

// ActionInvocation is delivered when a user clicks a cross-app menu item in one
// app to open, focus, or act on a target item in another app.
type ActionInvocation struct {
	MenuID       string          `json:"menu_id"`
	Action       string          `json:"action"`
	FromApp      string          `json:"from_app"`
	TargetType   string          `json:"target_type,omitempty"`
	TargetID     string          `json:"target_id,omitempty"`
	ProjectPath  string          `json:"project_path,omitempty"`
	ArtifactPath string          `json:"artifact_path,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
}

// ActionResult is returned by the target app after handling a cross-app menu click.
type ActionResult struct {
	OK       bool            `json:"ok"`
	Launched bool            `json:"launched"`
	Focused  bool            `json:"focused"`
	Message  string          `json:"message,omitempty"`
	Payload  json.RawMessage `json:"payload,omitempty"`
}

// ActionHandler processes incoming cross-app menu invocations for this app.
type ActionHandler func(ctx context.Context, inv ActionInvocation) (ActionResult, error)

// StateHandler receives live real-time state updates from sibling apps.
type StateHandler func(upd StateUpdate)

// MenuChangeHandler is invoked whenever peer apps join, leave, or change menus.
type MenuChangeHandler func(menus []ResolvedMenu)

// Options configures how an application joins the zero-daemon live app mesh.
type Options struct {
	SocketPath        string
	RegistryDir       string
	Manifest          AppManifest
	LaunchWaitTimeout time.Duration
	ReconnectInterval time.Duration
	DisableAutoLaunch bool
}

// Node represents a single running Nullpunkt application participating in the
// zero-daemon live cross-app mesh.
type Node struct {
	opts     Options
	sockPath string
	store    *ManifestStore

	ctx    context.Context
	cancel context.CancelFunc

	mu             sync.RWMutex
	client         *bus.Client
	embeddedBroker *bus.Broker
	actionHandler  ActionHandler
	stateHandlers  map[string][]StateHandler // entityType ("*" or specific) -> handlers
	menuHandlers   []MenuChangeHandler
	lastStateHash  map[string]string // entityType/entityID -> sha256
	latestState    map[string]StateUpdate

	rev    atomic.Uint64
	closed atomic.Bool
	wg     sync.WaitGroup
}

// Join persists this app's menu manifest and connects to the live local mesh.
// If no broker is currently running, Join silently bootstraps an in-process
// embedded broker so users never have to run a separate daemon.
func Join(parentCtx context.Context, opts Options) (*Node, error) {
	appID, err := sanitizeAppID(opts.Manifest.AppID)
	if err != nil {
		return nil, err
	}
	opts.Manifest.AppID = appID
	if strings.TrimSpace(opts.Manifest.Executable) == "" {
		if exe, err := os.Executable(); err == nil {
			opts.Manifest.Executable = exe
		}
	}
	if opts.LaunchWaitTimeout <= 0 {
		opts.LaunchWaitTimeout = 4 * time.Second
	}
	if opts.ReconnectInterval <= 0 {
		opts.ReconnectInterval = 120 * time.Millisecond
	}
	sockPath := strings.TrimSpace(opts.SocketPath)
	if sockPath == "" {
		sockPath = bus.DefaultSocketPath()
	}

	store := NewManifestStore(opts.RegistryDir)
	if err := store.Save(opts.Manifest); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parentCtx)
	n := &Node{
		opts:          opts,
		sockPath:      sockPath,
		store:         store,
		ctx:           ctx,
		cancel:        cancel,
		stateHandlers: map[string][]StateHandler{},
		lastStateHash: map[string]string{},
		latestState:   map[string]StateUpdate{},
	}

	if err := n.connectOrBootstrap(ctx); err != nil {
		cancel()
		return nil, err
	}

	// Notify peers that our menus & live presence are online.
	_ = n.broadcastAppsChanged(ctx)

	n.wg.Add(1)
	go n.failoverLoop()

	return n, nil
}

// SocketPath returns the active Unix domain socket path for the mesh.
func (n *Node) SocketPath() string { return n.sockPath }

// AppID returns this node's canonical app identifier.
func (n *Node) AppID() string { return n.opts.Manifest.AppID }

// IsHost reports whether this process is currently hosting the embedded broker.
func (n *Node) IsHost() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.embeddedBroker != nil
}

// Close leaves the mesh cleanly. If this node was hosting the embedded broker,
// sibling peer apps automatically elect a new host and reconnect seamlessly.
func (n *Node) Close() error {
	if !n.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Best-effort goodbye broadcast before disconnecting.
	byeCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_ = n.broadcastAppsChanged(byeCtx)
	cancel()

	n.cancel()
	n.mu.Lock()
	c := n.client
	b := n.embeddedBroker
	n.client = nil
	n.embeddedBroker = nil
	n.mu.Unlock()

	if c != nil {
		_ = c.Close()
	}
	if b != nil {
		_ = b.Close()
	}
	n.wg.Wait()
	return nil
}

// OnAction sets the handler invoked when another app clicks one of our
// contributed menu items to open or focus a target item inside this app.
func (n *Node) OnAction(fn ActionHandler) {
	n.mu.Lock()
	n.actionHandler = fn
	n.mu.Unlock()
}

// OnMenuChange registers a callback fired whenever sibling apps join or leave.
func (n *Node) OnMenuChange(fn MenuChangeHandler) {
	if fn == nil {
		return
	}
	n.mu.Lock()
	n.menuHandlers = append(n.menuHandlers, fn)
	n.mu.Unlock()
}

// OnStateUpdate registers a live listener for real-time entity state updates
// from peer apps. Pass entityType="*" to listen to all entity types.
func (n *Node) OnStateUpdate(entityType string, fn StateHandler) {
	if fn == nil {
		return
	}
	key := normalizeEntityType(entityType)
	if key == "" {
		key = "*"
	}
	n.mu.Lock()
	firstForKey := len(n.stateHandlers[key]) == 0
	n.stateHandlers[key] = append(n.stateHandlers[key], fn)
	c := n.client
	n.mu.Unlock()

	if c != nil && firstForKey {
		subCtx, cancel := context.WithTimeout(n.ctx, time.Second)
		defer cancel()
		_ = n.subscribeEntityTopic(subCtx, c, key)
	}
}

// PublishState broadcasts a live versioned state update to all connected apps
// with instant SHA-256 deduplication.
func (n *Node) PublishState(ctx context.Context, entityType, entityID string, payload any) (StateUpdate, error) {
	et := normalizeEntityType(entityType)
	if et == "" || et == "*" {
		return StateUpdate{}, errors.New("appmesh: concrete entityType required")
	}
	eid := strings.TrimSpace(entityID)
	if eid == "" {
		return StateUpdate{}, errors.New("appmesh: entityID required")
	}
	raw, err := fastjson.Marshal(payload)
	if err != nil {
		return StateUpdate{}, err
	}
	sum := sha256.Sum256(raw)
	upd := StateUpdate{
		EntityType: et,
		EntityID:   eid,
		Revision:   n.rev.Add(1),
		SenderApp:  n.opts.Manifest.AppID,
		SHA256:     hex.EncodeToString(sum[:]),
		Payload:    raw,
		SentAtUnix: time.Now().UTC().UnixNano(),
	}

	cacheKey := et + "/" + eid
	n.mu.Lock()
	n.lastStateHash[cacheKey] = upd.SHA256
	n.latestState[cacheKey] = upd
	c := n.client
	n.mu.Unlock()

	if c == nil {
		return upd, errors.New("appmesh: not connected")
	}
	if err := c.Publish(ctx, TopicStatePrefix+et, upd); err != nil {
		return upd, err
	}
	return upd, nil
}

// ForeignMenus discovers all menu items contributed by OTHER Nullpunkt apps
// (combining persisted disk manifests with live connected peer presence).
// Pass acceptType="" or "*" to return all menus, or e.g. "np-board" for context menus.
func (n *Node) ForeignMenus(ctx context.Context, acceptType string) []ResolvedMenu {
	manifests, _ := n.store.LoadAll()
	byID := make(map[string]AppManifest, len(manifests))
	for _, m := range manifests {
		if m.AppID == n.opts.Manifest.AppID {
			continue
		}
		byID[m.AppID] = m
	}

	livePID := map[string]int{}
	n.mu.RLock()
	c := n.client
	n.mu.RUnlock()
	if c != nil {
		if peers, err := c.ListApps(ctx); err == nil {
			for _, p := range peers {
				if p.AppID == n.opts.Manifest.AppID {
					continue
				}
				livePID[p.AppID] = p.PID
				// Pull fresh live manifest if peer is running (covers newly added menus).
				if _, ok := byID[p.AppID]; !ok {
					var liveM AppManifest
					if err := c.Call(ctx, p.AppID, RPCGetManifest, map[string]any{}, &liveM); err == nil && liveM.AppID != "" {
						byID[liveM.AppID] = liveM
					}
				}
			}
		}
	}

	out := make([]ResolvedMenu, 0, len(byID)*2)
	for appID, m := range byID {
		pid, running := livePID[appID]
		for _, mc := range m.Menus {
			if !mc.Accepts(acceptType) {
				continue
			}
			if mc.TargetAppID == "" {
				mc.TargetAppID = appID
			}
			out = append(out, ResolvedMenu{
				MenuContribution: mc,
				AppDisplayName:   m.DisplayName,
				Executable:       m.Executable,
				Args:             append([]string(nil), m.Args...),
				Running:          running,
				PID:              pid,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MenuPath != out[j].MenuPath {
			return out[i].MenuPath < out[j].MenuPath
		}
		if out[i].AppDisplayName != out[j].AppDisplayName {
			return out[i].AppDisplayName < out[j].AppDisplayName
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// InvokeMenu executes a cross-app menu item by ID. If the target app is already
// open on the mesh, it delivers the deep-link action in <1 ms; if closed, it
// auto-launches the target binary with the active mesh socket, waits for it to
// register, and delivers the deep-link action seamlessly.
func (n *Node) InvokeMenu(ctx context.Context, menuID string, inv ActionInvocation) (ActionResult, error) {
	menus := n.ForeignMenus(ctx, "")
	var chosen *ResolvedMenu
	for i := range menus {
		if menus[i].ID == menuID {
			chosen = &menus[i]
			break
		}
	}
	if chosen == nil {
		return ActionResult{}, fmt.Errorf("appmesh: foreign menu %q not found", menuID)
	}
	inv.MenuID = chosen.ID
	if strings.TrimSpace(inv.Action) == "" {
		inv.Action = chosen.Action
	}
	inv.FromApp = n.opts.Manifest.AppID

	launched := false
	if !chosen.Running {
		if n.opts.DisableAutoLaunch {
			return ActionResult{}, fmt.Errorf("appmesh: target app %q is not running (auto-launch disabled)", chosen.TargetAppID)
		}
		if strings.TrimSpace(chosen.Executable) == "" {
			return ActionResult{}, fmt.Errorf("appmesh: target app %q has no registered executable", chosen.TargetAppID)
		}
		if err := n.spawnTargetApp(chosen.Executable, chosen.Args, inv); err != nil {
			return ActionResult{}, err
		}
		launched = true
		if err := n.waitForPeer(ctx, chosen.TargetAppID, n.opts.LaunchWaitTimeout); err != nil {
			return ActionResult{OK: false, Launched: true, Message: err.Error()}, err
		}
	}

	n.mu.RLock()
	c := n.client
	n.mu.RUnlock()
	if c == nil {
		return ActionResult{}, errors.New("appmesh: not connected")
	}
	var res ActionResult
	if err := c.Call(ctx, chosen.TargetAppID, RPCInvokeAction, inv, &res); err != nil {
		return ActionResult{Launched: launched}, err
	}
	if launched {
		res.Launched = true
	}
	return res, nil
}

func (n *Node) spawnTargetApp(executable string, args []string, inv ActionInvocation) error {
	cmd := exec.Command(executable, args...)
	cmd.Env = append(os.Environ(),
		"GONGJANG_BUS_SOCK="+n.sockPath,
		"NULLPUNKT_APP_REGISTRY="+n.store.Dir(),
		"NULLPUNKT_OPEN_ACTION="+inv.Action,
		"NULLPUNKT_OPEN_TARGET="+inv.TargetID,
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("appmesh: launch %q: %w", executable, err)
	}
	// Reap child in background so closing it never leaves a zombie process.
	go func() { _ = cmd.Wait() }()
	return nil
}

func (n *Node) waitForPeer(ctx context.Context, targetAppID string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		n.mu.RLock()
		c := n.client
		n.mu.RUnlock()
		if c != nil {
			if peers, err := c.ListApps(ctx); err == nil {
				for _, p := range peers {
					if p.AppID == targetAppID {
						return nil
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("appmesh: timed out waiting for %q to join mesh", targetAppID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (n *Node) connectOrBootstrap(ctx context.Context) error {
	info := bus.AppInfo{
		AppID:        n.opts.Manifest.AppID,
		DisplayName:  n.opts.Manifest.DisplayName,
		Version:      n.opts.Manifest.Version,
		PID:          os.Getpid(),
		Capabilities: []string{RPCInvokeAction, RPCGetManifest},
	}

	var lastErr error
	var retryTimer *time.Timer
	defer func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
	}()
	for attempt := 0; attempt < 5; attempt++ {
		// 1. Try dialing an existing peer-hosted broker first.
		dialCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		c, err := bus.Connect(dialCtx, n.sockPath, info)
		cancel()
		if err == nil {
			return n.attachClient(ctx, c, nil)
		}
		lastErr = err

		// 2. No live broker reachable — bootstrap an embedded broker silently in-process.
		// Bind broker lifetime to n.ctx (node lifetime), never the short dial timeout.
		b := bus.NewBroker(n.sockPath)
		if startErr := b.Start(n.ctx); startErr == nil {
			dialCtx2, cancel2 := context.WithTimeout(ctx, 500*time.Millisecond)
			c2, err2 := bus.Connect(dialCtx2, n.sockPath, info)
			cancel2()
			if err2 == nil {
				return n.attachClient(ctx, c2, b)
			}
			_ = b.Close()
			lastErr = err2
		} else {
			lastErr = startErr
		}

		// Brief jittered retry in case two apps raced to start simultaneously.
		delay := time.Duration(25+attempt*25) * time.Millisecond
		if retryTimer == nil {
			retryTimer = time.NewTimer(delay)
		} else {
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			retryTimer.Reset(delay)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-retryTimer.C:
		}
	}
	return fmt.Errorf("appmesh: connect or bootstrap failed: %w", lastErr)
}

func (n *Node) attachClient(ctx context.Context, c *bus.Client, b *bus.Broker) error {
	c.HandleRPC(RPCGetManifest, func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		return n.opts.Manifest, nil
	})
	c.HandleRPC(RPCInvokeAction, func(rctx context.Context, fromApp string, payload json.RawMessage) (any, error) {
		var inv ActionInvocation
		if err := fastjson.Unmarshal(payload, &inv); err != nil {
			return ActionResult{OK: false, Message: err.Error()}, err
		}
		if inv.FromApp == "" {
			inv.FromApp = fromApp
		}
		n.mu.RLock()
		h := n.actionHandler
		n.mu.RUnlock()
		if h == nil {
			return ActionResult{OK: true, Focused: true, Message: "received by " + n.opts.Manifest.AppID}, nil
		}
		return h(rctx, inv)
	})

	if err := c.Subscribe(ctx, TopicAppsChanged, func(_, _ string, _ json.RawMessage) {
		go n.notifyMenuHandlers()
	}); err != nil {
		_ = c.Close()
		if b != nil {
			_ = b.Close()
		}
		return err
	}

	// Re-subscribe all existing state topics BEFORE exposing the new client/host
	// so live updates are guaranteed active the moment IsHost() becomes true.
	n.mu.RLock()
	topics := make([]string, 0, len(n.stateHandlers))
	for k := range n.stateHandlers {
		topics = append(topics, k)
	}
	n.mu.RUnlock()
	for _, k := range topics {
		_ = n.subscribeEntityTopic(ctx, c, k)
	}

	n.mu.Lock()
	oldC := n.client
	oldB := n.embeddedBroker
	n.client = c
	n.embeddedBroker = b
	n.mu.Unlock()

	if oldC != nil && oldC != c {
		_ = oldC.Close()
	}
	if oldB != nil && oldB != b {
		_ = oldB.Close()
	}
	return nil
}

func (n *Node) subscribeEntityTopic(ctx context.Context, c *bus.Client, key string) error {
	topic := TopicStatePrefix + key
	if key == "*" {
		topic = "*"
	}
	return c.Subscribe(ctx, topic, func(recvTopic string, fromApp string, payload json.RawMessage) {
		if !strings.HasPrefix(recvTopic, TopicStatePrefix) {
			return
		}
		if fromApp == n.opts.Manifest.AppID {
			return
		}
		var upd StateUpdate
		if err := fastjson.Unmarshal(payload, &upd); err != nil {
			return
		}
		if upd.SenderApp == n.opts.Manifest.AppID {
			return
		}
		upd.EntityType = normalizeEntityType(upd.EntityType)
		if upd.EntityType == "" {
			upd.EntityType = normalizeEntityType(strings.TrimPrefix(recvTopic, TopicStatePrefix))
		}
		hash := upd.SHA256
		if hash == "" && len(upd.Payload) > 0 {
			sum := sha256.Sum256(upd.Payload)
			hash = hex.EncodeToString(sum[:])
			upd.SHA256 = hash
		}
		cacheKey := upd.EntityType + "/" + upd.EntityID
		n.mu.Lock()
		if hash != "" && n.lastStateHash[cacheKey] == hash {
			n.mu.Unlock()
			return
		}
		n.lastStateHash[cacheKey] = hash
		n.latestState[cacheKey] = upd
		exact := n.stateHandlers[upd.EntityType]
		var wild []StateHandler
		if upd.EntityType != "*" {
			wild = n.stateHandlers["*"]
		}
		handlers := make([]StateHandler, 0, len(exact)+len(wild))
		handlers = append(handlers, exact...)
		handlers = append(handlers, wild...)
		n.mu.Unlock()

		for _, h := range handlers {
			h(upd)
		}
	})
}

func (n *Node) notifyMenuHandlers() {
	n.mu.RLock()
	handlers := append([]MenuChangeHandler(nil), n.menuHandlers...)
	n.mu.RUnlock()
	if len(handlers) == 0 {
		return
	}
	qctx, cancel := context.WithTimeout(n.ctx, time.Second)
	defer cancel()
	menus := n.ForeignMenus(qctx, "")
	for _, h := range handlers {
		h(menus)
	}
}

func (n *Node) broadcastAppsChanged(ctx context.Context) error {
	n.mu.RLock()
	c := n.client
	n.mu.RUnlock()
	if c == nil {
		return nil
	}
	return c.Publish(ctx, TopicAppsChanged, map[string]any{
		"app_id": n.opts.Manifest.AppID,
		"pid":    os.Getpid(),
	})
}

// failoverLoop monitors the current bus connection and, if the host app closes,
// automatically promotes a new embedded broker and restores all subscriptions.
func (n *Node) failoverLoop() {
	defer n.wg.Done()
	ticker := time.NewTicker(n.opts.ReconnectInterval)
	defer ticker.Stop()

	for {
		select {
		case <-n.ctx.Done():
			return
		case <-ticker.C:
			if n.closed.Load() {
				return
			}
			n.mu.RLock()
			c := n.client
			n.mu.RUnlock()
			if c != nil {
				pctx, cancel := context.WithTimeout(n.ctx, 250*time.Millisecond)
				_, err := c.Ping(pctx)
				cancel()
				if err == nil {
					continue
				}
			}
			// Host app closed or connection broke — transparently reconnect or promote self!
			rctx, cancel := context.WithTimeout(n.ctx, 2*time.Second)
			err := n.connectOrBootstrap(rctx)
			cancel()
			if err == nil {
				_ = n.broadcastAppsChanged(n.ctx)
				go n.notifyMenuHandlers()
			}
		}
	}
}

func normalizeEntityType(t string) string {
	return strings.ToLower(strings.TrimSpace(t))
}
