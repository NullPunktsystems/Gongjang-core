package enterprise

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	coresrv "github.com/NullPunktsystems/Gongjang-core/pkg/server"
	srvclient "github.com/NullPunktsystems/Gongjang-core/pkg/server/client"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// ReviewsSnapshot is a thread-safe readout of RBAC review & audit state.
type ReviewsSnapshot struct {
	Connected       bool
	ProjectID       string
	ProtectedMain   bool
	Reviews         []coresrv.ReviewRequest
	SelectedID      string
	AuditEvents     []coresrv.AuditEvent
	AuditChainValid bool
	AuditHeadHash   string
	LastAuditJSON   []byte
	LastAuditCSV    []byte
	Busy            bool
	StatusMsg       string
	StatusTone      components.Tone
}

// ReviewsPanel implements the optional Enterprise Collab RBAC,
// Production-Branch Approval Reviews, and Tamper-Evident Audit Log modal/panel.
type ReviewsPanel struct {
	ModalBase

	mu              sync.RWMutex
	projectID       string
	protectedMain   bool
	reviews         []coresrv.ReviewRequest
	selectedID      string
	auditEvents     []coresrv.AuditEvent
	auditChainValid bool
	auditHeadHash   string
	lastAuditJSON   []byte
	lastAuditCSV    []byte
	statusMsg       string
	statusTone      components.Tone

	scrollList     widget.List
	reviewList     widget.List
	edSourceBranch widget.Editor
	edTargetBranch widget.Editor
	edTitle        widget.Editor
	edComment      widget.Editor
	btnRefresh     widget.Clickable
	btnToggleProt  widget.Clickable
	btnCreate      widget.Clickable
	btnApprove     widget.Clickable
	btnReject      widget.Clickable
	btnMerge       widget.Clickable
	btnAuditJSON   widget.Clickable
	btnAuditCSV    widget.Clickable
	rowClicks      map[string]*widget.Clickable
}

// NewReviewsPanel constructs the Collab RBAC Reviews & Audit Log panel/modal.
func NewReviewsPanel(hooks HostHooks) *ReviewsPanel {
	p := &ReviewsPanel{
		ModalBase: ModalBase{hooks: hooks},
		rowClicks: make(map[string]*widget.Clickable),
	}
	p.scrollList.Axis = layout.Vertical
	p.reviewList.Axis = layout.Vertical
	p.edSourceBranch.SingleLine = true
	p.edTargetBranch.SingleLine = true
	p.edTargetBranch.SetText("main")
	p.edTitle.SingleLine = true
	p.edComment.SingleLine = true
	return p
}

// ID implements dock.Panel.
func (p *ReviewsPanel) ID() dock.PanelID { return "enterprise_reviews" }

// Title implements dock.Panel.
func (p *ReviewsPanel) Title() string { return "Collab Reviews & Audit" }

// SetProjectID overrides the target Collab Server project ID.
func (p *ReviewsPanel) SetProjectID(id string) {
	p.mu.Lock()
	p.projectID = strings.TrimSpace(id)
	p.mu.Unlock()
}

func (p *ReviewsPanel) effectiveProjectID() string {
	p.mu.RLock()
	id := p.projectID
	p.mu.RUnlock()
	if id != "" {
		return id
	}
	if c := p.hooks.client(); c != nil {
		return c.ProjectID()
	}
	return "default"
}

func (p *ReviewsPanel) effectiveProjectIDLocked() string {
	if p.projectID != "" {
		return p.projectID
	}
	if c := p.hooks.client(); c != nil {
		return c.ProjectID()
	}
	return "default"
}

// Snapshot returns a thread-safe copy of the panel state.
func (p *ReviewsPanel) Snapshot() ReviewsSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	revs := make([]coresrv.ReviewRequest, len(p.reviews))
	copy(revs, p.reviews)
	evs := make([]coresrv.AuditEvent, len(p.auditEvents))
	copy(evs, p.auditEvents)
	return ReviewsSnapshot{
		Connected:       p.hooks.connected(),
		ProjectID:       p.effectiveProjectIDLocked(),
		ProtectedMain:   p.protectedMain,
		Reviews:         revs,
		SelectedID:      p.selectedID,
		AuditEvents:     evs,
		AuditChainValid: p.auditChainValid,
		AuditHeadHash:   p.auditHeadHash,
		LastAuditJSON:   append([]byte(nil), p.lastAuditJSON...),
		LastAuditCSV:    append([]byte(nil), p.lastAuditCSV...),
		Busy:            p.busy.Load(),
		StatusMsg:       p.statusMsg,
		StatusTone:      p.statusTone,
	}
}

func (p *ReviewsPanel) setStatus(msg string, tone components.Tone) {
	p.mu.Lock()
	p.statusMsg = msg
	p.statusTone = tone
	p.mu.Unlock()
	p.hooks.markDirty()
}

// RefreshReviews fetches branch governance and review requests from the Collab Server.
func (p *ReviewsPanel) RefreshReviews(ctx context.Context) error {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		p.setStatus("Collab Server not connected (Solo/Pro offline mode)", components.ToneNeutral)
		return srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	gov, govErr := cli.GetProjectGovernance(ctx, projID)
	revs, err := cli.ListReviews(ctx, projID, "")
	if err != nil {
		p.setStatus("Refresh reviews failed: "+err.Error(), components.ToneCritical)
		return err
	}
	p.mu.Lock()
	if govErr == nil && gov != nil {
		p.protectedMain = gov.ProtectedMain
	}
	p.reviews = revs
	if p.selectedID == "" && len(revs) > 0 {
		p.selectedID = revs[0].ID
	}
	p.statusMsg = fmt.Sprintf("Loaded %d review request(s) for %s", len(revs), projID)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return nil
}

// ToggleProtectedMain flips the RBAC protected-main governance setting.
func (p *ReviewsPanel) ToggleProtectedMain(ctx context.Context, enabled bool) (*coresrv.ProjectGovernanceConfig, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	cfg, err := cli.SetProjectGovernance(ctx, projID, enabled)
	if err != nil {
		p.setStatus("Governance update failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	p.protectedMain = cfg.ProtectedMain
	p.statusMsg = fmt.Sprintf("Protected main set to %v", cfg.ProtectedMain)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return cfg, nil
}

// CreateReview opens a new production-branch review request.
func (p *ReviewsPanel) CreateReview(ctx context.Context, req coresrv.CreateReviewRequestInput) (*coresrv.ReviewRequest, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	rr, err := cli.CreateReview(ctx, projID, req)
	if err != nil {
		p.setStatus("Open review failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	p.reviews = append(p.reviews, *rr)
	p.selectedID = rr.ID
	p.statusMsg = fmt.Sprintf("Opened review %s (%s -> %s)", rr.ID, rr.SourceBranch, rr.TargetBranch)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.logf("ENTERPRISE", "Opened review %s on %s", rr.ID, projID)
	p.hooks.markDirty()
	return rr, nil
}

// DecideReview submits an approval or rejection decision.
func (p *ReviewsPanel) DecideReview(ctx context.Context, reviewID, decision, comment string, autoMerge bool) (*coresrv.ReviewRequest, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	rr, err := cli.DecideReview(ctx, projID, reviewID, coresrv.ReviewDecisionInput{
		Decision:  decision,
		Comment:   comment,
		AutoMerge: autoMerge,
	})
	if err != nil {
		p.setStatus("Review decision failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.upsertReview(*rr)
	p.setStatus(fmt.Sprintf("Review %s marked %s", rr.ID, rr.Status), components.ToneNominal)
	return rr, nil
}

// MergeReview merges an approved review request into its target branch.
func (p *ReviewsPanel) MergeReview(ctx context.Context, reviewID string) (*coresrv.ReviewRequest, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	rr, err := cli.MergeApprovedReview(ctx, projID, reviewID)
	if err != nil {
		p.setStatus("Merge review failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.upsertReview(*rr)
	p.setStatus(fmt.Sprintf("Merged review %s (commit %.10s)", rr.ID, rr.MergeCommitID), components.ToneNominal)
	return rr, nil
}

// FetchAuditLog downloads the audit log in "json" or "csv" format and verifies hash-chain integrity.
func (p *ReviewsPanel) FetchAuditLog(ctx context.Context, format string) ([]byte, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	raw, env, chainValid, err := cli.FetchAuditLog(ctx, format, projID)
	if err != nil {
		p.setStatus("Audit export failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	if strings.EqualFold(strings.TrimSpace(format), "csv") {
		p.lastAuditCSV = append([]byte(nil), raw...)
		p.statusMsg = fmt.Sprintf("Exported CSV audit log (%d bytes)", len(raw))
		p.statusTone = components.ToneNominal
	} else {
		p.lastAuditJSON = append([]byte(nil), raw...)
		if env != nil {
			p.auditEvents = env.Events
			p.auditHeadHash = env.HeadHash
		}
		p.auditChainValid = chainValid
		if chainValid {
			p.statusMsg = fmt.Sprintf("Audit log verified (%d events, chain intact)", len(p.auditEvents))
			p.statusTone = components.ToneNominal
		} else {
			p.statusMsg = "Audit log hash-chain verification FAILED"
			p.statusTone = components.ToneCritical
		}
	}
	p.mu.Unlock()
	p.hooks.markDirty()
	return raw, nil
}

func (p *ReviewsPanel) upsertReview(rr coresrv.ReviewRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range p.reviews {
		if p.reviews[i].ID == rr.ID {
			p.reviews[i] = rr
			return
		}
	}
	p.reviews = append(p.reviews, rr)
}

// LayoutModal renders the floating modal when open.
func (p *ReviewsPanel) LayoutModal(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return LayoutModalShell(
		gtx, th, &p.open, &p.backdropClk, &p.cardClk, &p.closeClk,
		"Collab RBAC, Approval Reviews & Audit Log",
		unit.Dp(760), unit.Dp(600),
		func(gtx layout.Context) layout.Dimensions {
			return p.layoutContent(gtx, th)
		},
	)
}

// Layout implements dock.Panel.
func (p *ReviewsPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Collab RBAC Reviews & Audit Log", func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnRefresh, "Refresh", false, func() {
					p.runAsync(func(ctx context.Context) { _ = p.RefreshReviews(ctx) })
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return p.layoutContent(gtx, th)
			})
		}),
	)
}

func (p *ReviewsPanel) layoutContent(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	snap := p.Snapshot()
	if !snap.Connected {
		return LayoutOfflineCard(
			gtx, th,
			"Optional Enterprise Collab Server Not Connected",
			fmt.Sprintf("Launch %s with -server http://host:port to manage RBAC branch protection, Lead-Reviewer approvals, and tamper-evident JSON/CSV audit logs. Local Solo and Pro workflows remain 100%% unrestricted.", p.hooks.appName()),
		)
	}

	branchHint := strings.TrimSpace(p.hooks.BranchPlaceholder)
	if branchHint == "" {
		branchHint = "Source branch (e.g. feat/design-rev2)"
	}

	protLabel := "Protected Main: OFF"
	if snap.ProtectedMain {
		protLabel = "Protected Main: ON"
	}

	auditRows := make([][]components.TableCell, 0, len(snap.AuditEvents))
	for _, ev := range snap.AuditEvents {
		tone := components.ToneNominal
		if ev.Outcome == "deny" || ev.Outcome == "error" {
			tone = components.ToneCritical
		}
		auditRows = append(auditRows, []components.TableCell{
			{Text: fmt.Sprintf("#%d", ev.Seq)},
			{Text: ev.ActorID + " (" + ev.ActorRole + ")"},
			{Text: ev.Action},
			{Text: ev.Target},
			{Text: strings.ToUpper(ev.Outcome), IsBadge: true, Tone: tone},
		})
	}

	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return LayoutStatusBanner(gtx, th, snap.StatusMsg, snap.StatusTone)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Project Governance", snap.ProjectID, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnToggleProt, protLabel, snap.ProtectedMain, func() {
							next := !snap.ProtectedMain
							p.runAsync(func(ctx context.Context) { _, _ = p.ToggleProtectedMain(ctx, next) })
						})
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, "Open Branch Review Request (Engineer / Lead-Reviewer)", true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return components.TextInput(gtx, th, &p.edSourceBranch, branchHint)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Flexed(0.6, func(gtx layout.Context) layout.Dimensions {
								return components.TextInput(gtx, th, &p.edTargetBranch, "Target (main)")
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return components.TextInput(gtx, th, &p.edTitle, "Review title")
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.ToolButton(gtx, th, &p.btnCreate, "Open Review", true, func() {
									req := coresrv.CreateReviewRequestInput{
										SourceBranch: strings.TrimSpace(p.edSourceBranch.Text()),
										TargetBranch: strings.TrimSpace(p.edTargetBranch.Text()),
										Title:        strings.TrimSpace(p.edTitle.Text()),
									}
									p.runAsync(func(ctx context.Context) { _, _ = p.CreateReview(ctx, req) })
								})
							}),
						)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, fmt.Sprintf("Review Requests (%d)", len(snap.Reviews)), true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			if len(snap.Reviews) == 0 {
				lbl := components.Label(th, "No review requests yet. Open a feature-branch review above.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextMuted
				return lbl.Layout(gtx, th)
			}
			cgtx := gtx
			cgtx.Constraints.Max.Y = gtx.Dp(unit.Dp(180))
			return p.reviewList.Layout(cgtx, len(snap.Reviews), func(gtx layout.Context, idx int) layout.Dimensions {
				rev := snap.Reviews[idx]
				clk := p.rowClicks[rev.ID]
				if clk == nil {
					clk = new(widget.Clickable)
					p.rowClicks[rev.ID] = clk
				}
				if clk.Clicked(gtx) {
					p.mu.Lock()
					p.selectedID = rev.ID
					p.mu.Unlock()
				}
				selected := rev.ID == snap.SelectedID
				tone := components.ToneAccent
				switch rev.Status {
				case coresrv.ReviewStatusApproved, coresrv.ReviewStatusMerged:
					tone = components.ToneNominal
				case coresrv.ReviewStatusRejected:
					tone = components.ToneCritical
				}
				return components.SelectableListRow(gtx, th, clk, components.SelectableListRowOpts{
					Selected: selected,
					HeightDp: unit.Dp(28),
				}, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, fmt.Sprintf("%s  %s -> %s  %s", rev.ID, rev.SourceBranch, rev.TargetBranch, rev.Title))
							lbl.TextSize = unit.Sp(12)
							return lbl.Layout(gtx, th)
						}),
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, strings.ToUpper(string(rev.Status)), tone)
						}),
					)
				})
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(8)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edComment, "Lead-Reviewer decision comment")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnApprove, "Approve", true, func() {
							selID := snap.SelectedID
							cmt := strings.TrimSpace(p.edComment.Text())
							if selID == "" {
								p.setStatus("Select a review request first", components.ToneCaution)
								return
							}
							p.runAsync(func(ctx context.Context) { _, _ = p.DecideReview(ctx, selID, "approved", cmt, false) })
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnReject, "Reject", false, func() {
							selID := snap.SelectedID
							cmt := strings.TrimSpace(p.edComment.Text())
							if selID == "" {
								p.setStatus("Select a review request first", components.ToneCaution)
								return
							}
							p.runAsync(func(ctx context.Context) { _, _ = p.DecideReview(ctx, selID, "rejected", cmt, false) })
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnMerge, "Merge", false, func() {
							selID := snap.SelectedID
							if selID == "" {
								p.setStatus("Select an approved review first", components.ToneCaution)
								return
							}
							p.runAsync(func(ctx context.Context) {
								if _, err := p.MergeReview(ctx, selID); err == nil {
									p.hooks.toast(appbase.ToastSuccess, "Merged review "+selID, 3*time.Second)
								}
							})
						})
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, fmt.Sprintf("Tamper-Evident Audit Log (%d events)", len(snap.AuditEvents)), true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(snap.AuditEvents) == 0 {
						return components.Badge(gtx, th, "NOT LOADED", components.ToneNeutral)
					}
					if snap.AuditChainValid {
						return components.Badge(gtx, th, "HASH CHAIN VALID", components.ToneNominal)
					}
					return components.Badge(gtx, th, "CHAIN TAMPERED", components.ToneCritical)
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &p.btnAuditJSON, "Load JSON", false, func() {
						p.runAsync(func(ctx context.Context) { _, _ = p.FetchAuditLog(ctx, "json") })
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return components.ToolButton(gtx, th, &p.btnAuditCSV, "Export CSV", false, func() {
						p.runAsync(func(ctx context.Context) { _, _ = p.FetchAuditLog(ctx, "csv") })
					})
				}),
			)
		},
		func(gtx layout.Context) layout.Dimensions {
			if len(auditRows) == 0 {
				lbl := components.Label(th, "Click Load JSON or Export CSV to inspect the hash-chained audit ledger.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextMuted
				return lbl.Layout(gtx, th)
			}
			return components.DenseGridTable(gtx, th,
				[]string{"Seq", "Actor", "Action", "Target", "Outcome"},
				[]float32{0.45, 1.25, 1.15, 1.0, 0.7},
				auditRows,
			)
		},
	}

	return p.scrollList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, rows[i])
	})
}
