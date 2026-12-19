package ide

import (
	"image"
	"testing"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/hwvcs"
	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func TestVCSPanelHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	p := NewVCSPanel()
	data := VCSPanelData{
		Head: hwvcs.Head{Branch: "main", CommitID: "a1b2c3d4e5f6"},
		Commits: []*hwvcs.Commit{
			{ID: "a1b2c3d4e5f6", Branch: "main", Author: "eng", Message: "Initial rev", Timestamp: time.Now().UTC()},
		},
		DiffChanges: []hwvcs.FieldChange{
			{Path: "wing.span", Kind: hwvcs.ChangeModified, Before: "10.0", After: "11.5"},
		},
		Comments: []hwvcs.Comment{
			{ID: "CMT-0001", Target: hwvcs.Target{Kind: hwvcs.TargetPart, Ref: "wing_root"}, Author: "lead", Title: "Check spar thickness", Severity: hwvcs.SeverityWarn, Status: hwvcs.StatusOpen},
		},
		BugReport: &hwvcs.BugReport{
			TotalBugs: 1,
			BugCount:  1,
			Findings: []hwvcs.BugFinding{
				{ID: "bug-1", Severity: hwvcs.SeverityBug, TargetRef: "wing_root", Title: "Overstressed spar", Fixable: true},
			},
		},
		OnCommit:   func(string) {},
		OnRollback: func(string) {},
		OnScanBugs: func() {},
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(420, 500)),
	}

	for _, tab := range []VCSTab{VCSTabHistory, VCSTabDiff, VCSTabComments, VCSTabBugs} {
		ops.Reset()
		p.ActiveTab = tab
		dims := p.Layout(gtx, th, data)
		if dims.Size.X != 420 || dims.Size.Y != 500 {
			t.Fatalf("VCS tab %d: expected 420x500, got %v", tab, dims.Size)
		}
	}
}

func TestServerPanelHeadlessLayout(t *testing.T) {
	t.Parallel()

	th := theme.New()
	p := NewServerPanel()
	data := ServerPanelData{
		Connected: true,
		ServerURL: "http://127.0.0.1:8443",
		Health:    &server.HealthResponse{Status: "ok", Mode: "integrated"},
		ActiveProject: &server.ProjectSummary{
			ID:       "proj-1",
			Name:     "Demo Assembly",
			Revision: "rev_1234",
		},
		Collaborators: []server.Presence{
			{UserID: "u1", DisplayName: "Alice", ActiveMode: "3D", SelectedComp: "wing_main"},
		},
		Vaults: []server.BlindVaultSummary{
			{VaultID: "vlt_0123456789abcdef0123456789abcdef", Revision: 2, BlobBytes: 65536},
		},
		ComputeDomains: []server.ComputeDomain{"aero", "drc"},
		ComputeJobs: []server.ComputeJobRecord{
			{JobID: "job_1", Domain: "aero", Status: "completed", Stage: "done", ElapsedMS: 42},
		},
		OnSyncNow:     func() {},
		OnLockVault:   func() {},
		OnUnlockVault: func(string) {},
		OnRunCompute:  func(server.ComputeDomain) {},
		OnRefreshJobs: func() {},
	}

	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(420, 500)),
	}

	for _, tab := range []ServerTab{ServerTabSync, ServerTabVault, ServerTabCompute} {
		ops.Reset()
		p.ActiveTab = tab
		dims := p.Layout(gtx, th, data)
		if dims.Size.X != 420 || dims.Size.Y != 500 {
			t.Fatalf("Server tab %d: expected 420x500, got %v", tab, dims.Size)
		}
	}
}
