//go:build unix

package discordrpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSuiteCoordination_SoloToMultiAndFailover(t *testing.T) {
	t.Parallel()

	srv := startFakeDiscordServer(t)
	presenceDir := t.TempDir()
	alwaysAlive := func(int) bool { return true }

	// 1. Start solo Aperture (PID 1001).
	apertureStart := int64(1700000100)
	aperture := NewManager(
		AppIDAperture,
		WithSocketPath(srv.path),
		WithPresenceDir(presenceDir),
		WithUpdateInterval(20*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
		WithSuiteCoordination(SuiteConfig{
			AppName:      "Aperture",
			PollInterval: 30 * time.Millisecond,
			PID:          1001,
			IsPIDAlive:   alwaysAlive,
		}),
	)
	defer func() { _ = aperture.Close() }()

	aperture.SetActivity(Activity{
		Details:    "Designing Arrow-X1",
		State:      "Mach 0.92",
		Project:    "Arrow-X1",
		Timestamps: &Timestamps{Start: apertureStart},
	})

	waitFor(t, 2*time.Second, "solo Aperture handshake and activity", func() bool {
		hs, acts, _, _ := srv.snapshot()
		st := aperture.Status()
		return len(hs) >= 1 && len(acts) >= 1 && st.Connected && st.ActiveClientID == AppIDAperture && !st.SuiteMode
	})

	hs, acts, _, _ := srv.snapshot()
	if hs[0].ClientID != AppIDAperture {
		t.Fatalf("first handshake client_id = %q, want %q", hs[0].ClientID, AppIDAperture)
	}
	var soloAct wireActivity
	if err := json.Unmarshal(acts[0].Args.Activity, &soloAct); err != nil {
		t.Fatalf("unmarshal solo activity: %v", err)
	}
	if soloAct.Details != "Designing Arrow-X1" {
		t.Errorf("solo details = %q, want %q", soloAct.Details, "Designing Arrow-X1")
	}

	// 2. Start Trace (PID 1002 > 1001, so Aperture becomes deterministic leader).
	traceStart := int64(1700000200)
	trace := NewManager(
		AppIDTrace,
		WithSocketPath(srv.path),
		WithPresenceDir(presenceDir),
		WithUpdateInterval(20*time.Millisecond),
		WithBackoff(20*time.Millisecond, 100*time.Millisecond),
		WithSuiteCoordination(SuiteConfig{
			AppName:      "Trace",
			PollInterval: 30 * time.Millisecond,
			PID:          1002,
			IsPIDAlive:   alwaysAlive,
		}),
	)
	defer func() { _ = trace.Close() }()

	trace.SetActivity(Activity{
		Details:    "Routing Flight Controller",
		State:      "6-Layer PCB",
		Project:    "np_fc_h7_v1",
		Timestamps: &Timestamps{Start: traceStart},
	})

	waitFor(t, 2*time.Second, "Aperture switches to NullPunkt suite leader and Trace disconnects", func() bool {
		apSt := aperture.Status()
		trSt := trace.Status()
		if !apSt.Connected || !apSt.SuiteMode || apSt.ActiveClientID != AppIDNullpunktSuite {
			return false
		}
		if trSt.Connected || !trSt.SuiteMode {
			return false
		}
		_, allActs, _, _ := srv.snapshot()
		for i := len(allActs) - 1; i >= 0; i-- {
			var decoded wireActivity
			if err := json.Unmarshal(allActs[i].Args.Activity, &decoded); err == nil {
				if decoded.Details == "Using Aperture, Trace" &&
					strings.Contains(decoded.State, "Aperture: Arrow-X1") &&
					strings.Contains(decoded.State, "Trace: np_fc_h7_v1") {
					return true
				}
			}
		}
		return false
	})

	// Verify earliest timestamp across peers is published by suite leader.
	_, allActs, _, _ := srv.snapshot()
	var suiteAct wireActivity
	for i := len(allActs) - 1; i >= 0; i-- {
		var decoded wireActivity
		if err := json.Unmarshal(allActs[i].Args.Activity, &decoded); err == nil && decoded.Details == "Using Aperture, Trace" {
			suiteAct = decoded
			break
		}
	}
	if suiteAct.Timestamps == nil || suiteAct.Timestamps.Start != apertureStart {
		t.Errorf("suite start timestamp = %+v, want %d", suiteAct.Timestamps, apertureStart)
	}

	// 3. Close leader (Aperture) -> surviving Trace must automatically switch back to solo AppIDTrace!
	if err := aperture.Close(); err != nil {
		t.Fatalf("aperture.Close(): %v", err)
	}

	waitFor(t, 2*time.Second, "Trace fails over to solo AppIDTrace", func() bool {
		trSt := trace.Status()
		if !trSt.Connected || trSt.SuiteMode || trSt.ActiveClientID != AppIDTrace {
			return false
		}
		_, latestActs, _, _ := srv.snapshot()
		for i := len(latestActs) - 1; i >= 0; i-- {
			var decoded wireActivity
			if err := json.Unmarshal(latestActs[i].Args.Activity, &decoded); err == nil {
				if decoded.Details == "Routing Flight Controller" {
					return true
				}
			}
		}
		return false
	})
}

func TestSuiteCoordination_PrunesStaleAndDeadPeers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	now := time.Now()

	// Write a stale peer record (updated 2 minutes ago) and a dead PID peer record.
	staleRec, _ := json.Marshal(peerRecord{
		PID:       2001,
		AppName:   "StaleApp",
		UpdatedAt: now.Add(-2 * time.Minute).Unix(),
	})
	deadRec, _ := json.Marshal(peerRecord{
		PID:       2002,
		AppName:   "DeadApp",
		UpdatedAt: now.Unix(),
	})
	stalePath := filepath.Join(dir, "2001-staleapp.json")
	deadPath := filepath.Join(dir, "2002-deadapp.json")
	if err := os.WriteFile(stalePath, staleRec, 0o600); err != nil {
		t.Fatalf("write stale peer: %v", err)
	}
	if err := os.WriteFile(deadPath, deadRec, 0o600); err != nil {
		t.Fatalf("write dead peer: %v", err)
	}

	st := newSuiteState(&SuiteConfig{
		AppName:     "Aperture",
		PresenceDir: dir,
		PID:         3000,
		StaleAfter:  30 * time.Second,
		IsPIDAlive:  func(pid int) bool { return pid == 3000 },
	}, "")

	dec := st.evaluate(AppIDAperture, Activity{Details: "Solo", Project: "X-1"}, true, now)
	if dec.suiteMode || dec.clientID != AppIDAperture || !dec.shouldConnect {
		t.Fatalf("expected solo mode after pruning stale/dead peers, got %+v", dec)
	}

	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Errorf("expected stale peer file to be pruned")
	}
	if _, err := os.Stat(deadPath); !os.IsNotExist(err) {
		t.Errorf("expected dead peer file to be pruned")
	}
}
