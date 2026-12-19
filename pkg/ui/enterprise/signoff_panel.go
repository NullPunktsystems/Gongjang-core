package enterprise

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	coresrv "github.com/NullPunktsystems/Gongjang-core/pkg/server"
	srvclient "github.com/NullPunktsystems/Gongjang-core/pkg/server/client"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// SignOffBadgeState represents the tamper-evident verification badge state.
type SignOffBadgeState string

const (
	SignOffBadgeUnsigned SignOffBadgeState = "UNSIGNED"
	SignOffBadgeVerified SignOffBadgeState = "VERIFIED"
	SignOffBadgeTampered SignOffBadgeState = "TAMPERED"
)

// SignOffSnapshot is a thread-safe readout of Cryptographic Design Sign-Off state.
type SignOffSnapshot struct {
	Connected       bool
	ProjectID       string
	Digests         *srvclient.SignOffDigestBundle
	ActiveEnvelope  *coresrv.DesignSignOffEnvelope
	BadgeState      SignOffBadgeState
	VerifyError     string
	RecordedHistory []coresrv.DesignSignOffEnvelope
	Busy            bool
	StatusMsg       string
	StatusTone      components.Tone
}

// SignOffPanel implements the optional Cryptographic Design Sign-Off modal/panel:
// computes STEP AP242 + TDP bundle digests, triggers Ed25519 sign-off, records envelopes on
// Collab Server when connected, and renders a tamper-evident verification badge.
type SignOffPanel struct {
	ModalBase

	mu              sync.RWMutex
	projectID       string
	digests         *srvclient.SignOffDigestBundle
	activeEnvelope  *coresrv.DesignSignOffEnvelope
	badgeState      SignOffBadgeState
	verifyError     string
	recordedHistory []coresrv.DesignSignOffEnvelope
	signingKey      ed25519.PrivateKey
	trustedPub      ed25519.PublicKey
	statusMsg       string
	statusTone      components.Tone

	scrollList   widget.List
	edSignerID   widget.Editor
	edSignerRole widget.Editor
	btnCompute   widget.Clickable
	btnSign      widget.Clickable
	btnVerify    widget.Clickable
	btnRefresh   widget.Clickable
}

// NewSignOffPanel constructs the Cryptographic Design Sign-Off panel/modal.
func NewSignOffPanel(hooks HostHooks) *SignOffPanel {
	p := &SignOffPanel{
		ModalBase:  ModalBase{hooks: hooks},
		badgeState: SignOffBadgeUnsigned,
	}
	p.scrollList.Axis = layout.Vertical
	p.edSignerID.SingleLine = true
	p.edSignerID.SetText("chief-engineer")
	p.edSignerRole.SingleLine = true
	p.edSignerRole.SetText("lead-reviewer")
	return p
}

// ID implements dock.Panel.
func (p *SignOffPanel) ID() dock.PanelID { return "enterprise_signoff" }

// Title implements dock.Panel.
func (p *SignOffPanel) Title() string { return "Design Sign-Off" }

// SetProjectID overrides the target Collab Server project ID.
func (p *SignOffPanel) SetProjectID(id string) {
	p.mu.Lock()
	p.projectID = strings.TrimSpace(id)
	p.mu.Unlock()
}

// SetSigningKey configures an explicit Ed25519 private key and optional trusted public key.
func (p *SignOffPanel) SetSigningKey(priv ed25519.PrivateKey, trustedPub ed25519.PublicKey) {
	p.mu.Lock()
	if len(priv) == ed25519.PrivateKeySize {
		p.signingKey = append(ed25519.PrivateKey(nil), priv...)
	}
	if len(trustedPub) == ed25519.PublicKeySize {
		p.trustedPub = append(ed25519.PublicKey(nil), trustedPub...)
	}
	p.mu.Unlock()
}

func (p *SignOffPanel) effectiveProjectID() string {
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

// Snapshot returns a thread-safe copy of the sign-off panel state.
func (p *SignOffPanel) Snapshot() SignOffSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var dig *srvclient.SignOffDigestBundle
	if p.digests != nil {
		cp := *p.digests
		dig = &cp
	}
	var env *coresrv.DesignSignOffEnvelope
	if p.activeEnvelope != nil {
		cp := *p.activeEnvelope
		env = &cp
	}
	hist := make([]coresrv.DesignSignOffEnvelope, len(p.recordedHistory))
	copy(hist, p.recordedHistory)
	projID := p.projectID
	if projID == "" {
		if c := p.hooks.client(); c != nil {
			projID = c.ProjectID()
		}
	}
	return SignOffSnapshot{
		Connected:       p.hooks.connected(),
		ProjectID:       projID,
		Digests:         dig,
		ActiveEnvelope:  env,
		BadgeState:      p.badgeState,
		VerifyError:     p.verifyError,
		RecordedHistory: hist,
		Busy:            p.busy.Load(),
		StatusMsg:       p.statusMsg,
		StatusTone:      p.statusTone,
	}
}

func (p *SignOffPanel) setStatus(msg string, tone components.Tone) {
	p.mu.Lock()
	p.statusMsg = msg
	p.statusTone = tone
	p.mu.Unlock()
	p.hooks.markDirty()
}

// ComputeDigests computes STEP AP242 + TDP SHA-256 digests via HostHooks.ComputeActiveBundleDigests.
func (p *SignOffPanel) ComputeDigests(ctx context.Context) (*srvclient.SignOffDigestBundle, error) {
	if p.hooks.ComputeActiveBundleDigests == nil {
		return nil, errors.New("signoff: no bundle digest provider configured")
	}
	bundle, err := p.hooks.ComputeActiveBundleDigests(ctx)
	if err != nil {
		p.setStatus("Digest computation failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	if p.projectID != "" {
		bundle.ProjectID = p.projectID
	}
	p.digests = bundle
	p.statusMsg = fmt.Sprintf("Computed STEP (%d B) + TDP (%d B) digests", bundle.StepBytes, bundle.TDPBytes)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return bundle, nil
}

// ComputeDigestsFromBytes sets deterministic in-memory STEP + TDP bundle digests.
func (p *SignOffPanel) ComputeDigestsFromBytes(projectID, revision string, stepBytes, tdpBytes []byte) *srvclient.SignOffDigestBundle {
	bundle := srvclient.ComputeSignOffDigestsFromBytes(projectID, revision, stepBytes, tdpBytes)
	p.mu.Lock()
	p.digests = bundle
	p.statusMsg = fmt.Sprintf("Computed bundle digest %.16s...", bundle.BundleSHA256)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return bundle
}

// SignAndRecord signs the current STEP + TDP digests with Ed25519, verifies the envelope,
// and records it on Collab Server when connected.
func (p *SignOffPanel) SignAndRecord(ctx context.Context, signerID, signerRole string) (*coresrv.DesignSignOffEnvelope, error) {
	p.mu.Lock()
	dig := p.digests
	priv := p.signingKey
	trusted := p.trustedPub
	p.mu.Unlock()

	if dig == nil {
		var err error
		dig, err = p.ComputeDigests(ctx)
		if err != nil {
			return nil, err
		}
	}
	if len(priv) != ed25519.PrivateKeySize {
		pub, genPriv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			p.setStatus("Generate Ed25519 key failed: "+err.Error(), components.ToneCritical)
			return nil, err
		}
		priv = genPriv
		if len(trusted) == 0 {
			trusted = pub
		}
		p.mu.Lock()
		p.signingKey = priv
		p.trustedPub = trusted
		p.mu.Unlock()
	}
	if strings.TrimSpace(signerID) == "" {
		signerID = "chief-engineer"
	}
	if strings.TrimSpace(signerRole) == "" {
		signerRole = "lead-reviewer"
	}
	projID := dig.ProjectID
	if projID == "" {
		projID = p.effectiveProjectID()
	}
	rev := dig.Revision
	if rev == "" {
		rev = "rev:local"
	}

	env, err := srvclient.SignDesignBundleLocal(priv, coresrv.SignDesignBundleInput{
		ProjectID:  projID,
		Revision:   rev,
		Standard:   coresrv.DefaultSignOffStandard,
		StepSHA256: dig.StepSHA256,
		TDPSHA256:  dig.TDPSHA256,
		SignerID:   signerID,
		SignerRole: signerRole,
		AuthMethod: coresrv.SignOffAuthEd25519,
	})
	if err != nil {
		p.setStatus("Ed25519 sign failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}

	recorded := &env
	if cli := p.hooks.client(); cli != nil && cli.Available() {
		rec, err := cli.RecordDesignSignOff(ctx, projID, env)
		if err != nil {
			p.setStatus("Server sign-off record failed: "+err.Error(), components.ToneCritical)
			return nil, err
		}
		recorded = rec
	}

	if err := p.VerifyEnvelope(*recorded, dig.StepSHA256, dig.TDPSHA256, trusted); err != nil {
		return nil, err
	}

	p.mu.Lock()
	p.recordedHistory = append(p.recordedHistory, *recorded)
	p.statusMsg = fmt.Sprintf("Signed and verified bundle %.16s... (%s)", recorded.BundleSHA256, recorded.Standard)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.logf("SIGNOFF", "Ed25519 sign-off recorded for %s rev %s", projID, rev)
	p.hooks.markDirty()
	return recorded, nil
}

// VerifyEnvelope validates a sign-off envelope and updates the tamper-evident badge state.
func (p *SignOffPanel) VerifyEnvelope(env coresrv.DesignSignOffEnvelope, expectedStepSHA, expectedTDPSHA string, trustedPub ed25519.PublicKey) error {
	err := srvclient.VerifyDesignSignOffLocal(env, expectedStepSHA, expectedTDPSHA, trustedPub)
	p.mu.Lock()
	cp := env
	p.activeEnvelope = &cp
	if err != nil {
		p.badgeState = SignOffBadgeTampered
		p.verifyError = err.Error()
		p.statusMsg = "Tamper check failed: " + err.Error()
		p.statusTone = components.ToneCritical
	} else {
		p.badgeState = SignOffBadgeVerified
		p.verifyError = ""
		p.statusMsg = fmt.Sprintf("Ed25519 signature VERIFIED for signer %s", env.SignerID)
		p.statusTone = components.ToneNominal
	}
	p.mu.Unlock()
	p.hooks.markDirty()
	return err
}

// RefreshSignOffs loads recorded design sign-offs from the Collab Server.
func (p *SignOffPanel) RefreshSignOffs(ctx context.Context) ([]coresrv.DesignSignOffEnvelope, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return nil, srvclient.ErrNotConnected
	}
	projID := p.effectiveProjectID()
	list, err := cli.ListDesignSignOffs(ctx, projID)
	if err != nil {
		p.setStatus("List sign-offs failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	p.recordedHistory = list
	p.statusMsg = fmt.Sprintf("Loaded %d recorded sign-off(s)", len(list))
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return list, nil
}

// LayoutModal renders the floating modal when open.
func (p *SignOffPanel) LayoutModal(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return LayoutModalShell(
		gtx, th, &p.open, &p.backdropClk, &p.cardClk, &p.closeClk,
		"Cryptographic Design Sign-Off (Ed25519)",
		unit.Dp(720), unit.Dp(560),
		func(gtx layout.Context) layout.Dimensions {
			return p.layoutContent(gtx, th)
		},
	)
}

// Layout implements dock.Panel.
func (p *SignOffPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, "Cryptographic Design Sign-Off", func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnRefresh, "Refresh", false, func() {
					p.runAsync(func(ctx context.Context) { _, _ = p.RefreshSignOffs(ctx) })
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

func (p *SignOffPanel) layoutContent(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	snap := p.Snapshot()
	badgeTone := components.ToneNeutral
	badgeLabel := "UNSIGNED"
	switch snap.BadgeState {
	case SignOffBadgeVerified:
		badgeTone = components.ToneNominal
		badgeLabel = "ED25519 VERIFIED"
	case SignOffBadgeTampered:
		badgeTone = components.ToneCritical
		badgeLabel = "TAMPERED / INVALID"
	}

	stepSHA := "-"
	tdpSHA := "-"
	bundleSHA := "-"
	if snap.Digests != nil {
		stepSHA = snap.Digests.StepSHA256
		tdpSHA = snap.Digests.TDPSHA256
		bundleSHA = snap.Digests.BundleSHA256
	}

	histRows := make([][]components.TableCell, 0, len(snap.RecordedHistory))
	for _, h := range snap.RecordedHistory {
		histRows = append(histRows, []components.TableCell{
			{Text: h.Revision},
			{Text: h.SignerID + " (" + h.SignerRole + ")"},
			{Text: h.Standard},
			{Text: shortHex16(h.BundleSHA256)},
			{Text: h.SignedAt},
		})
	}

	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return LayoutStatusBanner(gtx, th, snap.StatusMsg, snap.StatusTone)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Badge(gtx, th, badgeLabel, badgeTone)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						modeTxt := "Collab Server Connected"
						if !snap.Connected {
							modeTxt = "Offline Local Verification Mode (Collab Server Optional)"
						}
						lbl := components.Label(th, modeTxt)
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx, th)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, "Frozen STEP AP242 + TDP Bundle Digests", true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "STEP SHA-256", shortHex24(stepSHA), false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "TDP SHA-256", shortHex24(tdpSHA), true)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Bundle SHA-256", shortHex24(bundleSHA), false)
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edSignerID, "Signer ID")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Flexed(0.8, func(gtx layout.Context) layout.Dimensions {
						return components.TextInput(gtx, th, &p.edSignerRole, "Signer Role")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnCompute, "Compute Digests", false, func() {
							p.runAsync(func(ctx context.Context) { _, _ = p.ComputeDigests(ctx) })
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnSign, "Sign Ed25519", true, func() {
							sid := strings.TrimSpace(p.edSignerID.Text())
							srole := strings.TrimSpace(p.edSignerRole.Text())
							p.runAsync(func(ctx context.Context) { _, _ = p.SignAndRecord(ctx, sid, srole) })
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.ToolButton(gtx, th, &p.btnVerify, "Verify", false, func() {
							if snap.ActiveEnvelope == nil {
								p.setStatus("No signed envelope to verify yet", components.ToneCaution)
								return
							}
							var expStep, expTDP string
							if snap.Digests != nil {
								expStep = snap.Digests.StepSHA256
								expTDP = snap.Digests.TDPSHA256
							}
							p.mu.RLock()
							tp := p.trustedPub
							p.mu.RUnlock()
							_ = p.VerifyEnvelope(*snap.ActiveEnvelope, expStep, expTDP, tp)
						})
					}),
				)
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, fmt.Sprintf("Recorded Sign-Off Ledger (%d)", len(snap.RecordedHistory)), true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			if len(histRows) == 0 {
				lbl := components.Label(th, "No recorded sign-offs yet. Compute digests and click Sign Ed25519.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextMuted
				return lbl.Layout(gtx, th)
			}
			return components.DenseGridTable(gtx, th,
				[]string{"Revision", "Signer", "Standard", "Bundle SHA-256", "Signed At"},
				[]float32{0.9, 1.15, 0.9, 0.95, 1.1},
				histRows,
			)
		},
	}

	return p.scrollList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, rows[i])
	})
}
