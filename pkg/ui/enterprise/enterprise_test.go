package enterprise

import (
	"context"
	"image"
	"testing"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	srvclient "github.com/NullPunktsystems/Gongjang-core/pkg/server/client"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestRegisterAndOfflinePanels(t *testing.T) {
	reg := make(map[dock.PanelID]dock.Panel)
	RegisterPanels(reg, HostHooks{AppName: "Nullpunkt Studio"})

	if len(reg) != 3 {
		t.Fatalf("registered %d panels, want 3", len(reg))
	}
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(1024, 720)),
	}
	for id, panel := range reg {
		dims := panel.Layout(gtx, th)
		if dims.Size.X <= 0 || dims.Size.Y <= 0 {
			t.Errorf("panel %q rendered empty dims: %v", id, dims.Size)
		}
	}
}

func TestSignOffPanelOfflineSignAndTamper(t *testing.T) {
	p := NewSignOffPanel(HostHooks{AppName: "Nullpunkt Studio"})
	p.Open()
	if !p.IsOpen() {
		t.Fatal("expected modal open")
	}

	dig := p.ComputeDigestsFromBytes("proj-a", "rev-42", []byte("STEP-BYTES"), []byte("TDP-BYTES"))
	env, err := p.SignAndRecord(context.Background(), "alice", "lead-reviewer")
	if err != nil {
		t.Fatalf("SignAndRecord: %v", err)
	}
	snap := p.Snapshot()
	if snap.BadgeState != SignOffBadgeVerified {
		t.Fatalf("BadgeState = %q, want VERIFIED", snap.BadgeState)
	}

	if err := p.VerifyEnvelope(*env, "0000", dig.TDPSHA256, nil); err == nil {
		t.Fatal("expected tampered verify error")
	}
	if p.Snapshot().BadgeState != SignOffBadgeTampered {
		t.Fatalf("BadgeState = %q, want TAMPERED", p.Snapshot().BadgeState)
	}

	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(1024, 720)),
	}
	if dims := p.LayoutModal(gtx, th); dims.Size.X <= 0 {
		t.Fatalf("open modal dims = %v", dims.Size)
	}
	p.Close()
	if dims := p.LayoutModal(gtx, th); dims.Size != (image.Point{}) {
		t.Fatalf("closed modal dims = %v, want 0x0", dims.Size)
	}
}

func TestReviewsAndLibraryOfflineErrors(t *testing.T) {
	rp := NewReviewsPanel(HostHooks{})
	if err := rp.RefreshReviews(context.Background()); err != srvclient.ErrNotConnected {
		t.Fatalf("RefreshReviews = %v, want ErrNotConnected", err)
	}
	lp := NewLibraryPanel(HostHooks{})
	if _, err := lp.RefreshLibrary(context.Background(), ""); err != srvclient.ErrNotConnected {
		t.Fatalf("RefreshLibrary = %v, want ErrNotConnected", err)
	}
}

func BenchmarkClosedModalZeroAlloc(b *testing.B) {
	p := NewReviewsPanel(HostHooks{})
	th := theme.New()
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Constraints: layout.Exact(image.Pt(1024, 720)),
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = p.LayoutModal(gtx, th)
	}
}
