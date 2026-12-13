package appmesh

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/bus"
)

func TestAppMesh_LatencyAndMalformedFrameTorture(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "torture.sock")
	regDir := filepath.Join(dir, "apps")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	host, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest: AppManifest{
			AppID:       "aperture",
			DisplayName: "Aperture Host",
			Version:     "1.0.0",
			Menus: []MenuContribution{
				{ID: "aperture.ping", Label: "Ping", MenuPath: "Apps", Action: "ping", AcceptsTypes: []string{"*"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("host Join: %v", err)
	}
	defer func() { _ = host.Close() }()

	peer, err := Join(ctx, Options{
		SocketPath:        sock,
		RegistryDir:       regDir,
		DisableAutoLaunch: true,
		Manifest: AppManifest{
			AppID:       "trace",
			DisplayName: "Trace Peer",
			Version:     "1.0.0",
			Menus: []MenuContribution{
				{ID: "trace.echo", Label: "Echo", MenuPath: "Apps", Action: "echo", AcceptsTypes: []string{"np-board"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("peer Join: %v", err)
	}
	defer func() { _ = peer.Close() }()

	var echoCount atomic.Int64
	peer.OnAction(func(_ context.Context, inv ActionInvocation) (ActionResult, error) {
		echoCount.Add(1)
		return ActionResult{OK: true, Focused: true, Message: inv.TargetID}, nil
	})

	// Warmup round-trip.
	if res, err := host.InvokeMenu(ctx, "trace.echo", ActionInvocation{TargetType: "np-board", TargetID: "warmup"}); err != nil || !res.OK {
		t.Fatalf("warmup InvokeMenu failed: res=%+v err=%v", res, err)
	}

	// 1. Measure 500 live Unix-socket RPC round-trips (assert p50 < 2.0ms, p99 < 10.0ms).
	const rounds = 500
	latencies := make([]time.Duration, rounds)
	for i := 0; i < rounds; i++ {
		start := time.Now()
		res, err := host.InvokeMenu(ctx, "trace.echo", ActionInvocation{
			TargetType: "np-board",
			TargetID:   fmt.Sprintf("rt-%d", i),
		})
		latencies[i] = time.Since(start)
		if err != nil || !res.OK {
			t.Fatalf("round-trip %d failed: res=%+v err=%v", i, res, err)
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	p50 := latencies[rounds/2]
	p99 := latencies[(rounds*99)/100]
	pMax := latencies[rounds-1]
	t.Logf("AppMesh %d live Unix-socket RPC round-trips: p50=%v p99=%v max=%v", rounds, p50, p99, pMax)
	if p50 >= 2*time.Millisecond {
		t.Errorf("AppMesh p50 latency %v exceeded 2.0ms budget", p50)
	}
	if p99 >= 10*time.Millisecond {
		t.Errorf("AppMesh p99 latency %v exceeded 10.0ms budget", p99)
	}

	// 2. Malformed & oversized frame torture on raw Unix socket connections while
	// concurrent legitimate RPCs continue uninterrupted.
	var tortureWG sync.WaitGroup
	malformedPayloads := [][]byte{
		[]byte("{invalid json\n"),
		[]byte("\xff\xfe\x00\x01\n"),
		append(bytes.Repeat([]byte("["), 4096), '\n'),
		append(bytes.Repeat([]byte("A"), bus.MaxMessageBytes+64*1024), '\n'),
		[]byte(`{"kind":"rpc_call","req_id":"bad","target_app":"nonexistent"}` + "\n"),
		[]byte(`{"kind":"register"`), // truncated EOF without newline
	}
	for _, payload := range malformedPayloads {
		p := payload
		tortureWG.Add(1)
		go func() {
			defer tortureWG.Done()
			conn, err := net.DialTimeout("unix", sock, 2*time.Second)
			if err != nil {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_, _ = conn.Write(p)
			_ = conn.Close()
		}()
	}

	// 3. Concurrent disconnect/reconnect peer storm + state broadcasts under -race.
	var stormErr atomic.Value
	for i := 0; i < 8; i++ {
		id := i
		tortureWG.Add(1)
		go func() {
			defer tortureWG.Done()
			for cycle := 0; cycle < 2; cycle++ {
				n, err := Join(ctx, Options{
					SocketPath:        sock,
					RegistryDir:       regDir,
					DisableAutoLaunch: true,
					Manifest: AppManifest{
						AppID:       fmt.Sprintf("storm-peer-%d-%d", id, cycle),
						DisplayName: "Storm Peer",
						Version:     "1.0.0",
					},
				})
				if err != nil {
					stormErr.Store(fmt.Errorf("storm peer %d.%d Join: %w", id, cycle, err))
					return
				}
				_, _ = n.PublishState(ctx, "np-board", fmt.Sprintf("b-%d-%d", id, cycle), map[string]any{"cycle": cycle})
				_ = n.Close()
			}
		}()
	}

	// Verify legitimate RPCs still succeed throughout the malformed-frame + storm wave.
	for i := 0; i < 20; i++ {
		res, err := host.InvokeMenu(ctx, "trace.echo", ActionInvocation{
			TargetType: "np-board",
			TargetID:   fmt.Sprintf("during-storm-%d", i),
		})
		if err != nil || !res.OK {
			t.Fatalf("RPC during storm failed at %d: res=%+v err=%v", i, res, err)
		}
	}
	tortureWG.Wait()

	if v := stormErr.Load(); v != nil {
		t.Fatalf("disconnect/reconnect storm error: %v", v)
	}
	if echoCount.Load() < rounds+21 {
		t.Fatalf("expected >= %d handled RPCs, got %d", rounds+21, echoCount.Load())
	}
}
