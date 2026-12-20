//go:build linux && cgo

package gpuvk

import (
	"sync"
	"testing"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/pick"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/swrast"
)

func TestPickAtCacheHitsAndInvalidations(t *testing.T) {
	if !Available() {
		t.Skip("Vulkan unavailable")
	}

	r, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer r.Close()

	mb := &scene.MeshBuffer{}
	mb.AppendBox(math3d.Vec3{X: 0, Y: 0, Z: 0}, 2.0, 2.0, 2.0, 7)
	mb.ComputeBBox()
	mb.ComputeSmoothNormals(defaultCreaseAngleDeg)

	sc := &scene.Scene{
		Primary:   mb,
		CompNames: map[uint32]string{7: "fuselage"},
	}
	cam := camera.DefaultIso()
	cam.Target = math3d.Vec3{X: 0, Y: 0, Z: 0}
	cam.Distance = 5.0

	opts := swrast.Options{
		Width:     320,
		Height:    200,
		Camera:    cam,
		Shading:   swrast.ShadingMatte,
		DarkTheme: true,
	}

	if _, err := r.Render(nil, sc, opts, 1); err != nil {
		t.Fatalf("Render v1: %v", err)
	}
	if got := r.pickSubmissionCount(); got != 0 {
		t.Fatalf("expected 0 pick submissions before PickAt, got %d", got)
	}

	// First PickAt populates the cached pick buffer (1 GPU submission).
	cx, cy := opts.Width/2, opts.Height/2
	compID, panelID := r.PickAt(cx, cy)
	if compID != 7 {
		t.Fatalf("PickAt(%d,%d) = (%d,%d), want compID=7", cx, cy, compID, panelID)
	}
	if got := r.pickSubmissionCount(); got != 1 {
		t.Fatalf("expected 1 pick submission after initial PickAt, got %d", got)
	}

	// Repeated PickAt calls across the viewport hit the cache with 0 extra GPU submissions.
	for dx := -10; dx <= 10; dx += 2 {
		for dy := -10; dy <= 10; dy += 2 {
			_, _ = r.PickAt(cx+dx, cy+dy)
		}
	}
	if got := r.pickSubmissionCount(); got != 1 {
		t.Fatalf("expected 1 pick submission after repeated PickAt, got %d", got)
	}

	// Re-rendering unchanged (sceneVersion, camera, width, height) preserves pick cache.
	if _, err := r.Render(nil, sc, opts, 1); err != nil {
		t.Fatalf("Render static v1: %v", err)
	}
	c2, p2 := r.PickAt(cx, cy)
	if c2 != compID || p2 != panelID {
		t.Fatalf("cached PickAt mismatch after static redraw: got (%d,%d), want (%d,%d)", c2, p2, compID, panelID)
	}
	if got := r.pickSubmissionCount(); got != 1 {
		t.Fatalf("expected 1 pick submission after static redraw + PickAt, got %d", got)
	}

	// PickRect also reuses the cached pick buffer and matches PickAt pixel-for-pixel.
	rectBuf, rw, rh := r.PickRect(cx-2, cy-2, cx+2, cy+2)
	if rw != 5 || rh != 5 || len(rectBuf) != 25 {
		t.Fatalf("PickRect returned (%d,%d,len=%d), want (5,5,25)", rw, rh, len(rectBuf))
	}
	rc, rp := pick.DecodePickID(rectBuf[2*rw+2])
	if rc != compID || rp != panelID {
		t.Fatalf("PickRect center = (%d,%d), want (%d,%d)", rc, rp, compID, panelID)
	}
	if got := r.pickSubmissionCount(); got != 1 {
		t.Fatalf("expected 1 pick submission after PickRect cache hit, got %d", got)
	}

	// Concurrent PickAt and PickRect on unchanged frame must be race-free and submit 0 extra passes.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				gotC, _ := r.PickAt(cx, cy)
				if gotC != 7 {
					t.Errorf("goroutine %d PickAt = %d, want 7", id, gotC)
					return
				}
				if i%5 == 0 {
					buf, _, _ := r.PickRect(cx-1, cy-1, cx+1, cy+1)
					if len(buf) != 9 {
						t.Errorf("goroutine %d PickRect len = %d, want 9", id, len(buf))
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
	if got := r.pickSubmissionCount(); got != 1 {
		t.Fatalf("expected 1 pick submission after concurrent reads, got %d", got)
	}

	// Invalidating sceneVersion triggers a fresh pick pass.
	if _, err := r.Render(nil, sc, opts, 2); err != nil {
		t.Fatalf("Render v2: %v", err)
	}
	_, _ = r.PickAt(cx, cy)
	if got := r.pickSubmissionCount(); got != 2 {
		t.Fatalf("expected 2 pick submissions after sceneVersion change, got %d", got)
	}

	// Invalidating camera triggers a fresh pick pass.
	opts.Camera.YawRad += 0.35
	if _, err := r.Render(nil, sc, opts, 2); err != nil {
		t.Fatalf("Render camera move: %v", err)
	}
	_, _ = r.PickAt(cx, cy)
	if got := r.pickSubmissionCount(); got != 3 {
		t.Fatalf("expected 3 pick submissions after camera change, got %d", got)
	}

	// Invalidating dimensions triggers a fresh pick pass.
	opts.Width = 400
	opts.Height = 240
	if _, err := r.Render(nil, sc, opts, 2); err != nil {
		t.Fatalf("Render resize: %v", err)
	}
	_, _ = r.PickAt(opts.Width/2, opts.Height/2)
	if got := r.pickSubmissionCount(); got != 4 {
		t.Fatalf("expected 4 pick submissions after resize, got %d", got)
	}

	// Invalidating pick-affecting shading mode (X-Ray) triggers a fresh pick pass.
	opts.Shading = swrast.ShadingXRay
	if _, err := r.Render(nil, sc, opts, 2); err != nil {
		t.Fatalf("Render XRay: %v", err)
	}
	_, _ = r.PickAt(opts.Width/2, opts.Height/2)
	if got := r.pickSubmissionCount(); got != 5 {
		t.Fatalf("expected 5 pick submissions after XRay toggle, got %d", got)
	}
}
