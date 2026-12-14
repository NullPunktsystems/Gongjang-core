package licenseui

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

var (
	seenGiftsMu   sync.Mutex
	seenGiftsPath = defaultSeenGiftsPath
)

type seenGiftsStore struct {
	SeenIDs []string `json:"seen_ids"`
}

func defaultSeenGiftsPath() (string, error) {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "nullpunkt", "seen_gifts.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "nullpunkt", "seen_gifts.json"), nil
}

// HasSeenGift reports whether giftID has already been acknowledged locally in
// ~/.config/nullpunkt/seen_gifts.json.
func HasSeenGift(giftID string) bool {
	id := strings.TrimSpace(giftID)
	if id == "" {
		return true
	}
	seenGiftsMu.Lock()
	defer seenGiftsMu.Unlock()

	p, err := seenGiftsPath()
	if err != nil || p == "" {
		return false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return false
	}
	var store seenGiftsStore
	if err := json.Unmarshal(raw, &store); err != nil {
		return false
	}
	return slices.Contains(store.SeenIDs, id)
}

// MarkGiftSeen persists giftID to ~/.config/nullpunkt/seen_gifts.json with
// 0600 permissions using an atomic rename so each gift pops up at most once.
func MarkGiftSeen(giftID string) error {
	id := strings.TrimSpace(giftID)
	if id == "" {
		return nil
	}
	seenGiftsMu.Lock()
	defer seenGiftsMu.Unlock()

	p, err := seenGiftsPath()
	if err != nil {
		return fmt.Errorf("licenseui: resolve seen_gifts path: %w", err)
	}
	var store seenGiftsStore
	if raw, readErr := os.ReadFile(p); readErr == nil {
		_ = json.Unmarshal(raw, &store)
	}
	if slices.Contains(store.SeenIDs, id) {
		return nil
	}
	store.SeenIDs = append(store.SeenIDs, id)

	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return fmt.Errorf("licenseui: encode seen_gifts: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("licenseui: mkdir seen_gifts dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".seen_gifts-*.tmp")
	if err != nil {
		return fmt.Errorf("licenseui: create temp seen_gifts: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, p); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// GiftModal renders the one-time in-app license gift announcement popup when
// an active .nplic carries an unseen GiftID.
type GiftModal struct {
	cfg Config

	mu   sync.Mutex
	open bool

	backdropClk widget.Clickable
	cardClk     widget.Clickable
	acceptBtn   widget.Clickable
}

// NewGiftModal constructs a GiftModal bound to cfg.
func NewGiftModal(cfg Config) *GiftModal {
	return &GiftModal{cfg: cfg}
}

// ShouldOpen reports whether st carries a valid license gift that has not yet
// been seen locally.
func (m *GiftModal) ShouldOpen(st license.Status) bool {
	return st.HasGift() && !HasSeenGift(st.Payload.GiftID)
}

// Open displays the gift modal.
func (m *GiftModal) Open() {
	m.mu.Lock()
	m.open = true
	m.mu.Unlock()
}

// Close hides the gift modal.
func (m *GiftModal) Close() {
	m.mu.Lock()
	m.open = false
	m.mu.Unlock()
}

// IsOpen reports whether the gift modal is currently visible.
func (m *GiftModal) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open
}

func formatGiftPresentation(st license.Status) (title, badge, msg string) {
	title = "License Gift Received"
	tierLabel := "PRO"
	if st.Payload != nil && st.Payload.Tier == license.TierEnterprise {
		tierLabel = "ENTERPRISE"
	}
	badge = tierLabel
	if st.Payload != nil {
		if st.Payload.Infinite {
			title = "Lifetime Founder License Activated"
			badge = fmt.Sprintf("Infinite Access (%s)", tierLabel)
		} else if st.Payload.GiftDays > 0 {
			badge = fmt.Sprintf("+%d Days %s", st.Payload.GiftDays, tierLabel)
		}
		msg = strings.TrimSpace(st.Payload.GiftMessage)
	}
	if msg == "" {
		msg = "Your workstation license has been upgraded."
	}
	return title, badge, msg
}

// Layout draws the centered GiftModal overlay when open.
func (m *GiftModal) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if !m.IsOpen() || th == nil {
		return layout.Dimensions{}
	}
	st := currentStatus(m.cfg)

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			m.handleAccept(st)
			return layout.Dimensions{}
		}
	}

	if m.backdropClk.Clicked(gtx) {
		m.handleAccept(st)
		return layout.Dimensions{}
	}
	for m.cardClk.Clicked(gtx) {
	}

	scrim := modalBackdropColor(th, false)
	title, badge, msg := formatGiftPresentation(st)

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(unit.Dp(640))
				margin := gtx.Dp(unit.Dp(32))
				if availW := gtx.Constraints.Max.X - margin; availW > 0 && availW < maxW {
					maxW = availW
				}
				cgtx := gtx
				cgtx.Constraints.Min = image.Pt(maxW, 0)
				cgtx.Constraints.Max.X = maxW
				if availH := gtx.Constraints.Max.Y - margin; availH > 0 {
					cgtx.Constraints.Max.Y = availH
				}
				return m.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return m.layoutCard(gtx, th, st, title, badge, msg)
				})
			})
		}),
	)
}

func (m *GiftModal) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	st license.Status,
	title, badge, msg string,
) layout.Dimensions {
	radius := gtx.Dp(unit.Dp(2))

	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return m.layoutHeader(gtx, th, title, badge)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(unit.Dp(26)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutMessageBox(gtx, th, msg)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "Signed Ed25519 license verified and installed locally · Zero telemetry")
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(20)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						bgtx := gtx
						bgtx.Constraints.Min.Y = gtx.Dp(unit.Dp(44))
						return components.Button(bgtx, th, &m.acceptBtn, "Accept & Continue", components.ButtonPrimary, components.ButtonStandard, false, func() {
							m.handleAccept(st)
						})
					}),
				)
			})
		}),
	)
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Min.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, radius)
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(rect.Max.X, gtx.Dp(unit.Dp(2)))}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *GiftModal) layoutHeader(gtx layout.Context, th *theme.Theme, title, badge string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(54))
	w := gtx.Constraints.Max.X
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, h)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, max(0, h-1)), Max: image.Pt(w, h)}.Op())

	hgtx := gtx
	hgtx.Constraints = layout.Exact(image.Pt(w, h))
	return layout.Inset{Left: unit.Dp(24), Right: unit.Dp(20)}.Layout(hgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body1(th.Mat, title)
				lbl.TextSize = unit.Sp(16)
				lbl.Font.Weight = font.Bold
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextPrimary
				return components.CenteredLabel(gtx, h, layout.W, lbl)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, badge, components.ToneAccent)
			}),
		)
	})
}

func (m *GiftModal) layoutMessageBox(gtx layout.Context, th *theme.Theme, msg string) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: unit.Dp(18), Bottom: unit.Dp(18), Left: unit.Dp(18), Right: unit.Dp(18)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Body2(th.Mat, msg)
		lbl.TextSize = unit.Sp(14)
		lbl.Color = th.Pal.TextPrimary
		return lbl.Layout(gtx)
	})
	call := macro.Stop()

	rect := image.Rect(0, 0, max(dims.Size.X, gtx.Constraints.Max.X), dims.Size.Y)
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(3, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: rect.Max}
}

func (m *GiftModal) handleAccept(st license.Status) {
	m.Close()
	if st.Payload == nil || strings.TrimSpace(st.Payload.GiftID) == "" {
		return
	}
	giftID := strings.TrimSpace(st.Payload.GiftID)
	_ = MarkGiftSeen(giftID)

	// Never make network calls for air-gapped static .nplic files.
	if !st.IsAccountBacked() || m.cfg.OnAckGift == nil {
		return
	}
	ackFn := m.cfg.OnAckGift
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = ackFn(ctx, giftID)
	}()
}
