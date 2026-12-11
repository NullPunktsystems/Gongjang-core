//go:build unix

package discordrpc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedActivity struct {
	Cmd   string `json:"cmd"`
	Nonce string `json:"nonce"`
	Args  struct {
		PID      int             `json:"pid"`
		Activity json.RawMessage `json:"activity"`
	} `json:"args"`
}

type fakeDiscordServer struct {
	t        *testing.T
	path     string
	listener net.Listener

	mu          sync.Mutex
	conns       []net.Conn
	handshakes  []handshakePayload
	activities  []capturedActivity
	pingCount   int
	closeFrames int
	closed      bool

	wg sync.WaitGroup
}

func startFakeDiscordServer(t *testing.T) *fakeDiscordServer {
	t.Helper()

	path := filepath.Join(t.TempDir(), "discord-ipc-0")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix %s: %v", path, err)
	}

	s := &fakeDiscordServer{
		t:          t,
		path:       path,
		listener:   ln,
		conns:      []net.Conn{},
		handshakes: []handshakePayload{},
		activities: []capturedActivity{},
	}

	s.wg.Add(1)
	go s.acceptLoop()

	t.Cleanup(func() {
		s.stop()
	})
	return s
}

func (s *fakeDiscordServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns = append(s.conns, conn)
		s.mu.Unlock()

		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *fakeDiscordServer) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() { _ = conn.Close() }()

	for {
		op, payload, err := readFrame(conn)
		if err != nil {
			return
		}

		switch op {
		case OpHandshake:
			var hs handshakePayload
			if err := json.Unmarshal(payload, &hs); err != nil {
				return
			}
			s.mu.Lock()
			s.handshakes = append(s.handshakes, hs)
			s.mu.Unlock()

			ready := `{"cmd":"DISPATCH","evt":"READY","data":{"v":1,"user":{"id":"12345","username":"tester"}}}`
			if err := writeFrame(conn, OpFrame, []byte(ready)); err != nil {
				return
			}

		case OpFrame:
			var capAct capturedActivity
			if err := json.Unmarshal(payload, &capAct); err != nil {
				return
			}
			s.mu.Lock()
			s.activities = append(s.activities, capAct)
			s.mu.Unlock()

			reply, _ := json.Marshal(map[string]any{
				"cmd":   capAct.Cmd,
				"nonce": capAct.Nonce,
				"data":  map[string]any{},
			})
			if err := writeFrame(conn, OpFrame, reply); err != nil {
				return
			}

		case OpPing:
			s.mu.Lock()
			s.pingCount++
			s.mu.Unlock()
			if err := writeFrame(conn, OpPong, payload); err != nil {
				return
			}

		case OpClose:
			s.mu.Lock()
			s.closeFrames++
			s.mu.Unlock()
			return
		}
	}
}

func (s *fakeDiscordServer) dropActiveConns() {
	s.mu.Lock()
	conns := append([]net.Conn(nil), s.conns...)
	s.conns = s.conns[:0]
	s.mu.Unlock()

	for _, c := range conns {
		_ = c.Close()
	}
}

func (s *fakeDiscordServer) stop() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	conns := append([]net.Conn(nil), s.conns...)
	s.mu.Unlock()

	_ = s.listener.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
}

func (s *fakeDiscordServer) snapshot() (handshakes []handshakePayload, activities []capturedActivity, pings, closes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	handshakes = append([]handshakePayload(nil), s.handshakes...)
	activities = append([]capturedActivity(nil), s.activities...)
	return handshakes, activities, s.pingCount, s.closeFrames
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestNormalizeActivity(t *testing.T) {
	t.Parallel()

	longText := strings.Repeat("a", 150)
	tests := []struct {
		name  string
		input Activity
		check func(t *testing.T, got Activity)
	}{
		{
			name: "pads single-rune details and state",
			input: Activity{
				Details: "X",
				State:   "Y",
			},
			check: func(t *testing.T, got Activity) {
				if got.Details != "X " {
					t.Errorf("Details = %q, want %q", got.Details, "X ")
				}
				if got.State != "Y " {
					t.Errorf("State = %q, want %q", got.State, "Y ")
				}
			},
		},
		{
			name: "clamps text above 128 runes",
			input: Activity{
				Details: longText,
				State:   strings.Repeat("é", 140),
			},
			check: func(t *testing.T, got Activity) {
				if len([]rune(got.Details)) != maxTextRunes {
					t.Errorf("Details rune len = %d, want %d", len([]rune(got.Details)), maxTextRunes)
				}
				if len([]rune(got.State)) != maxTextRunes {
					t.Errorf("State rune len = %d, want %d", len([]rune(got.State)), maxTextRunes)
				}
			},
		},
		{
			name: "filters invalid button URLs and caps to 2",
			input: Activity{
				Details: "Designing Wing",
				Buttons: []Button{
					{Label: "Insecure", URL: "http://example.com"},
					{Label: "EmptyLabel", URL: "https://"},
					{Label: "Valid 1", URL: "https://ingeniumware.com/aperture"},
					{Label: "Valid 2", URL: "https://github.com/Ingeniumware"},
					{Label: "Overflow 3", URL: "https://example.com/third"},
				},
			},
			check: func(t *testing.T, got Activity) {
				if len(got.Buttons) != 2 {
					t.Fatalf("Buttons len = %d, want 2", len(got.Buttons))
				}
				if got.Buttons[0].Label != "Valid 1" || got.Buttons[1].Label != "Valid 2" {
					t.Errorf("unexpected buttons: %+v", got.Buttons)
				}
			},
		},
		{
			name: "drops zero timestamps and empty assets",
			input: Activity{
				Details:    "Idle",
				Timestamps: &Timestamps{},
				Assets:     &Assets{},
			},
			check: func(t *testing.T, got Activity) {
				if got.Timestamps != nil {
					t.Errorf("expected nil Timestamps, got %+v", got.Timestamps)
				}
				if got.Assets != nil {
					t.Errorf("expected nil Assets, got %+v", got.Assets)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := normalizeActivity(tt.input)
			tt.check(t, got)
		})
	}
}

func TestFramePayloadLimit(t *testing.T) {
	t.Parallel()

	t.Run("writeFrame rejects oversized payload", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		oversized := make([]byte, MaxPayloadSize+1)
		err := writeFrame(&buf, OpFrame, oversized)
		if !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("writeFrame err = %v, want ErrPayloadTooLarge", err)
		}
	})

	t.Run("readFrame rejects oversized header", func(t *testing.T) {
		t.Parallel()
		var header [8]byte
		binary.LittleEndian.PutUint32(header[0:4], OpFrame)
		binary.LittleEndian.PutUint32(header[4:8], MaxPayloadSize+1)

		_, _, err := readFrame(bytes.NewReader(header[:]))
		if !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("readFrame err = %v, want ErrPayloadTooLarge", err)
		}
	})
}

func TestManager_HandshakeAndSetActivity(t *testing.T) {
	t.Parallel()

	srv := startFakeDiscordServer(t)
	mgr := NewManager(
		"123456789012345678",
		WithSocketPath(srv.path),
		WithUpdateInterval(50*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
	)
	defer func() { _ = mgr.Close() }()

	startTS := int64(1700000000)
	mgr.SetActivity(Activity{
		Details:    "Editing X-47 Wing",
		State:      "Mach 0.85 Cruise",
		Timestamps: &Timestamps{Start: startTS},
		Assets: &Assets{
			LargeImage: "aperture_logo",
			LargeText:  "Aperture Aerospace IDE",
			SmallImage: "cad_icon",
			SmallText:  "Parametric CAD",
		},
		Buttons: []Button{
			{Label: "View Project", URL: "https://github.com/Ingeniumware"},
		},
	})

	waitFor(t, 2*time.Second, "activity received by fake server", func() bool {
		_, acts, _, _ := srv.snapshot()
		return len(acts) >= 1
	})

	hs, acts, _, _ := srv.snapshot()
	if len(hs) != 1 {
		t.Fatalf("handshake count = %d, want 1", len(hs))
	}
	if hs[0].Version != 1 || hs[0].ClientID != "123456789012345678" {
		t.Errorf("unexpected handshake: %+v", hs[0])
	}

	got := acts[0]
	if got.Cmd != "SET_ACTIVITY" {
		t.Errorf("cmd = %q, want SET_ACTIVITY", got.Cmd)
	}
	if got.Args.PID != os.Getpid() {
		t.Errorf("pid = %d, want %d", got.Args.PID, os.Getpid())
	}
	if got.Nonce == "" {
		t.Errorf("expected non-empty nonce")
	}

	var decoded wireActivity
	if err := json.Unmarshal(got.Args.Activity, &decoded); err != nil {
		t.Fatalf("unmarshal activity: %v", err)
	}
	if decoded.Details != "Editing X-47 Wing" || decoded.State != "Mach 0.85 Cruise" {
		t.Errorf("unexpected activity text: %+v", decoded)
	}
	if decoded.Timestamps == nil || decoded.Timestamps.Start != startTS {
		t.Errorf("unexpected timestamps: %+v", decoded.Timestamps)
	}
	if decoded.Assets == nil || decoded.Assets.LargeImage != "aperture_logo" {
		t.Errorf("unexpected assets: %+v", decoded.Assets)
	}
	if len(decoded.Buttons) != 1 || decoded.Buttons[0].Label != "View Project" {
		t.Errorf("unexpected buttons: %+v", decoded.Buttons)
	}

	st := mgr.Status()
	if !st.Connected || !st.Enabled || st.SocketPath != srv.path || st.LastError != "" {
		t.Errorf("unexpected status: %+v", st)
	}
}

func TestManager_DeduplicationAndCoalescing(t *testing.T) {
	t.Parallel()

	srv := startFakeDiscordServer(t)
	mgr := NewManager(
		"app-dedup",
		WithSocketPath(srv.path),
		WithUpdateInterval(120*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
	)
	defer func() { _ = mgr.Close() }()

	first := Activity{Details: "First State", State: "v1"}
	mgr.SetActivity(first)

	waitFor(t, 2*time.Second, "first activity sent immediately", func() bool {
		_, acts, _, _ := srv.snapshot()
		return len(acts) == 1
	})

	// Duplicate activity must not trigger another frame.
	mgr.SetActivity(first)
	time.Sleep(160 * time.Millisecond)

	_, acts, _, _ := srv.snapshot()
	if len(acts) != 1 {
		t.Fatalf("expected deduplication (1 frame), got %d frames", len(acts))
	}

	// Burst of rapid distinct updates should coalesce into a single update with the final value.
	mgr.SetActivity(Activity{Details: "Burst 1", State: "step 1"})
	waitFor(t, 2*time.Second, "burst 1 sent", func() bool {
		_, a, _, _ := srv.snapshot()
		return len(a) == 2
	})

	mgr.SetActivity(Activity{Details: "Burst 2", State: "step 2"})
	mgr.SetActivity(Activity{Details: "Burst 3", State: "step 3"})
	mgr.SetActivity(Activity{Details: "Burst Final", State: "step 4"})

	waitFor(t, 2*time.Second, "coalesced final activity sent", func() bool {
		_, a, _, _ := srv.snapshot()
		return len(a) >= 3
	})

	_, acts, _, _ = srv.snapshot()
	if len(acts) != 3 {
		t.Fatalf("expected 3 total frames after coalescing, got %d", len(acts))
	}
	var last wireActivity
	if err := json.Unmarshal(acts[2].Args.Activity, &last); err != nil {
		t.Fatalf("unmarshal last activity: %v", err)
	}
	if last.Details != "Burst Final" || last.State != "step 4" {
		t.Errorf("expected coalesced final activity, got %+v", last)
	}
}

func TestManager_SetEnabledToggleAndClear(t *testing.T) {
	t.Parallel()

	srv := startFakeDiscordServer(t)
	mgr := NewManager(
		"app-toggle",
		WithSocketPath(srv.path),
		WithUpdateInterval(20*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
	)
	defer func() { _ = mgr.Close() }()

	mgr.SetActivity(Activity{Details: "Active Session", State: "Running"})
	waitFor(t, 2*time.Second, "initial activity sent", func() bool {
		_, acts, _, _ := srv.snapshot()
		return len(acts) == 1
	})

	mgr.SetEnabled(false)
	if mgr.Enabled() {
		t.Fatalf("Enabled() = true after SetEnabled(false)")
	}

	waitFor(t, 2*time.Second, "clear activity (null) and disconnect", func() bool {
		_, acts, _, closes := srv.snapshot()
		st := mgr.Status()
		return len(acts) >= 2 && closes >= 1 && !st.Connected
	})

	_, acts, _, _ := srv.snapshot()
	if string(acts[1].Args.Activity) != "null" {
		t.Errorf("clear activity payload = %s, want null", string(acts[1].Args.Activity))
	}

	// Re-enabling should reconnect and restore the desired activity.
	mgr.SetEnabled(true)
	waitFor(t, 2*time.Second, "reconnect and restore activity", func() bool {
		hs, a, _, _ := srv.snapshot()
		return len(hs) >= 2 && len(a) >= 3 && mgr.Status().Connected
	})
}

func TestManager_ReconnectAfterServerDrop(t *testing.T) {
	t.Parallel()

	srv := startFakeDiscordServer(t)
	mgr := NewManager(
		"app-reconnect",
		WithSocketPath(srv.path),
		WithUpdateInterval(20*time.Millisecond),
		WithBackoff(30*time.Millisecond, 100*time.Millisecond),
		WithPingInterval(40*time.Millisecond),
	)
	defer func() { _ = mgr.Close() }()

	mgr.SetActivity(Activity{Details: "Simulating 6-DOF", State: "Flight Test"})

	// Wait for initial activity and at least one ping/pong cycle.
	waitFor(t, 2*time.Second, "initial activity and ping", func() bool {
		_, acts, pings, _ := srv.snapshot()
		return len(acts) >= 1 && pings >= 1
	})

	// Drop the server-side connection; manager should detect it and reconnect.
	srv.dropActiveConns()

	waitFor(t, 2*time.Second, "reconnect handshake and activity re-send", func() bool {
		hs, acts, _, _ := srv.snapshot()
		return len(hs) >= 2 && len(acts) >= 2 && mgr.Status().Connected
	})
}

func TestManager_OfflineGraceful(t *testing.T) {
	t.Parallel()

	missingPath := filepath.Join(t.TempDir(), "does-not-exist-ipc-0")
	mgr := NewManager(
		"app-offline",
		WithSocketPath(missingPath),
		WithIOTimeout(100*time.Millisecond),
		WithBackoff(50*time.Millisecond, 150*time.Millisecond),
	)

	mgr.SetActivity(Activity{Details: "Offline Work", State: "No Discord"})

	waitFor(t, 2*time.Second, "offline error recorded in status", func() bool {
		st := mgr.Status()
		return !st.Connected && st.Enabled && st.LastError != ""
	})

	if err := mgr.Close(); err != nil {
		t.Fatalf("Close() err = %v", err)
	}
}

func TestManager_CloseClearsActivityAndNoGoroutineLeak(t *testing.T) {
	// Not parallel so runtime.NumGoroutine() stays deterministic.
	srv := startFakeDiscordServer(t)

	// Allow server accept goroutine to settle before measuring baseline.
	time.Sleep(20 * time.Millisecond)
	before := runtime.NumGoroutine()

	mgr := NewManager(
		"app-close",
		WithSocketPath(srv.path),
		WithUpdateInterval(20*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
	)
	mgr.SetActivity(Activity{Details: "Closing Soon", State: "Testing"})

	waitFor(t, 2*time.Second, "initial activity received", func() bool {
		_, acts, _, _ := srv.snapshot()
		return len(acts) >= 1
	})

	if err := mgr.Close(); err != nil {
		t.Fatalf("first Close() err = %v", err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatalf("second Close() err = %v", err)
	}

	waitFor(t, 2*time.Second, "clear activity on Close", func() bool {
		_, acts, _, closes := srv.snapshot()
		return len(acts) >= 2 && closes >= 1
	})

	_, acts, _, _ := srv.snapshot()
	if string(acts[len(acts)-1].Args.Activity) != "null" {
		t.Errorf("last activity on Close = %s, want null", string(acts[len(acts)-1].Args.Activity))
	}

	waitFor(t, 2*time.Second, "goroutine count returns to baseline", func() bool {
		return runtime.NumGoroutine() <= before
	})
}

func TestCandidateSocketDirs(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	t.Setenv("TMPDIR", "/var/tmp/custom")

	dirs := candidateSocketDirs()
	wantContains := []string{
		"/run/user/1000",
		"/var/tmp/custom",
		"/tmp",
		"/run/user/1000/app/com.discordapp.Discord",
		"/run/user/1000/snap.discord",
	}
	for _, want := range wantContains {
		found := false
		for _, got := range dirs {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("candidateSocketDirs() missing %q; got %v", want, dirs)
		}
	}
}
