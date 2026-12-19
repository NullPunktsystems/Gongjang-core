package server

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSeatTrackerConnectSSEEnforcesMaxSeatsUnderRace(t *testing.T) {
	tr := newSeatTracker(3, 15*time.Minute)

	// Occupy all 3 seats via acquire.
	for i := 0; i < 3; i++ {
		ok, _, _ := tr.acquire(fmt.Sprintf("peer-%d", i))
		if !ok {
			t.Fatalf("expected peer-%d acquire to succeed", i)
		}
	}
	// A 4th peer attempting connectSSE directly (e.g. after TOCTOU) must be rejected.
	if ok, active, maxSeats := tr.connectSSE("peer-4"); ok {
		t.Fatalf("expected peer-4 connectSSE to fail when at maxSeats=%d (active=%d)", maxSeats, active)
	}
	// Existing peer opening SSE must still succeed.
	if ok, _, _ := tr.connectSSE("peer-0"); !ok {
		t.Fatalf("expected existing peer-0 connectSSE to succeed")
	}
	tr.disconnectSSE("peer-0")

	// Concurrent stress test under -race: active count must never exceed maxSeats.
	tr2 := newSeatTracker(3, 15*time.Minute)
	var wg sync.WaitGroup
	var violations atomic.Int64
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			seatID := fmt.Sprintf("u-%d", id%8)
			for i := 0; i < 100; i++ {
				if ok, active, maxS := tr2.connectSSE(seatID); ok {
					if active > maxS {
						violations.Add(1)
					}
					tr2.disconnectSSE(seatID)
				}
			}
		}(g)
	}
	wg.Wait()
	if v := violations.Load(); v > 0 {
		t.Fatalf("seat tracker exceeded maxSeats %d times under concurrency", v)
	}
}
