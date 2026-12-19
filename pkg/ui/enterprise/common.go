package enterprise

import (
	"context"
	"image"
	"strings"
	"sync/atomic"
	"time"

	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	coresrv "github.com/NullPunktsystems/Gongjang-core/pkg/server"
	srvclient "github.com/NullPunktsystems/Gongjang-core/pkg/server/client"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/appbase"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/dock"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const defaultCallTimeout = 15 * time.Second

// LibraryCategoryTab defines a category filter pill in LibraryPanel.
type LibraryCategoryTab struct {
	Label    string
	Category coresrv.LibraryCategory
}

// DefaultLibraryCategories returns generic engineering library categories.
func DefaultLibraryCategories() []LibraryCategoryTab {
	return []LibraryCategoryTab{
		{Label: "All", Category: ""},
		{Label: "Material", Category: coresrv.LibraryCategoryMaterial},
		{Label: "Template", Category: coresrv.LibraryCategoryDrawingTemplate},
	}
}

// HostHooks bridges domain-agnostic Enterprise UI modals/panels to a host desktop app.
type HostHooks struct {
	Client                     func() *srvclient.EnterpriseClient
	AppName                    string
	MarkDirty                  func()
	Log                        func(category, format string, args ...any)
	PushToast                  func(sev appbase.ToastSeverity, msg string, dur time.Duration)
	ComputeActiveBundleDigests func(ctx context.Context) (*srvclient.SignOffDigestBundle, error)
	InsertLibraryEntry         func(entry *coresrv.OrgLibraryEntry) (string, error)
	LibraryCategories          []LibraryCategoryTab
	LibraryTitle               string
	LibrarySearchPlaceholder   string
	BranchPlaceholder          string
}

func (h HostHooks) client() *srvclient.EnterpriseClient {
	if h.Client == nil {
		return nil
	}
	return h.Client()
}

func (h HostHooks) connected() bool {
	c := h.client()
	return c != nil && c.Available()
}

func (h HostHooks) appName() string {
	if s := strings.TrimSpace(h.AppName); s != "" {
		return s
	}
	return "the desktop IDE"
}

func (h HostHooks) markDirty() {
	if h.MarkDirty != nil {
		h.MarkDirty()
	}
}

func (h HostHooks) logf(cat, format string, args ...any) {
	if h.Log != nil {
		h.Log(cat, format, args...)
	}
}

func (h HostHooks) toast(sev appbase.ToastSeverity, msg string, dur time.Duration) {
	if h.PushToast != nil {
		h.PushToast(sev, msg, dur)
	}
}

// RegisterPanels mounts the optional Enterprise Collab desktop panels into reg.
func RegisterPanels(reg map[dock.PanelID]dock.Panel, hooks HostHooks) {
	if reg == nil {
		return
	}
	reg["enterprise_reviews"] = NewReviewsPanel(hooks)
	reg["enterprise_signoff"] = NewSignOffPanel(hooks)
	reg["enterprise_library"] = NewLibraryPanel(hooks)
}

// ModalBase provides shared modal open/close/toggle state and serialized
// async dispatch for optional Enterprise desktop modals.
type ModalBase struct {
	hooks       HostHooks
	open        atomic.Bool
	backdropClk widget.Clickable
	cardClk     widget.Clickable
	closeClk    widget.Clickable
	busy        atomic.Bool
}

// Open shows the panel as a floating modal.
func (b *ModalBase) Open() {
	b.open.Store(true)
	b.hooks.markDirty()
}

// Close hides the floating modal.
func (b *ModalBase) Close() {
	b.open.Store(false)
	b.hooks.markDirty()
}

// Toggle toggles modal visibility.
func (b *ModalBase) Toggle() {
	if b.open.Load() {
		b.Close()
		return
	}
	b.Open()
}

// IsOpen reports whether the floating modal is visible.
func (b *ModalBase) IsOpen() bool { return b.open.Load() }

func (b *ModalBase) runAsync(fn func(ctx context.Context)) {
	if !b.busy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() {
			b.busy.Store(false)
			b.hooks.markDirty()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), defaultCallTimeout)
		defer cancel()
		fn(ctx)
	}()
}

// LayoutModalShell renders a centered floating modal dialog using core primitives only
// (zero allocations when closed, Escape or backdrop click closes).
func LayoutModalShell(
	gtx layout.Context,
	th *theme.Theme,
	open *atomic.Bool,
	backdropClk *widget.Clickable,
	cardClk *widget.Clickable,
	closeClk *widget.Clickable,
	title string,
	maxWdp, maxHdp unit.Dp,
	body layout.Widget,
) layout.Dimensions {
	if th == nil || open == nil || !open.Load() {
		return layout.Dimensions{}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			open.Store(false)
			return layout.Dimensions{}
		}
	}
	if backdropClk.Clicked(gtx) {
		open.Store(false)
		return layout.Dimensions{}
	}
	for cardClk.Clicked(gtx) {
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, th.Pal.GlassShadow, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(maxWdp)
				maxH := gtx.Dp(maxHdp)
				margin := gtx.Dp(unit.Dp(32))
				if availW := gtx.Constraints.Max.X - margin; availW > 0 && availW < maxW {
					maxW = availW
				}
				if availH := gtx.Constraints.Max.Y - margin; availH > 0 && availH < maxH {
					maxH = availH
				}
				cgtx := gtx
				cgtx.Constraints = layout.Exact(image.Pt(maxW, maxH))
				return cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return components.GlassSurface(gtx, th, components.GlassOpts{
						Elevated: true,
						Padding:  layout.UniformInset(unit.Dp(12)),
					}, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.DockHeader(gtx, th, title, func(gtx layout.Context) layout.Dimensions {
									return components.ToolButton(gtx, th, closeClk, "Close", false, func() {
										open.Store(false)
									})
								})
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
							layout.Flexed(1, body),
						)
					})
				})
			})
		}),
	)
}

// LayoutOfflineCard renders a neutral offline notice when no Collab Server is attached.
func LayoutOfflineCard(gtx layout.Context, th *theme.Theme, heading, detail string) layout.Dimensions {
	return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(12)), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Badge(gtx, th, "SOLO / PRO OFFLINE", components.ToneNeutral)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := components.Label(th, heading)
						lbl.TextSize = unit.Sp(13)
						return lbl.Layout(gtx, th)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, detail)
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextSecondary
				return lbl.Layout(gtx, th)
			}),
		)
	})
}

// LayoutStatusBanner renders an inline status card with tone badge.
func LayoutStatusBanner(gtx layout.Context, th *theme.Theme, msg string, tone components.Tone) layout.Dimensions {
	if strings.TrimSpace(msg) == "" {
		return layout.Dimensions{}
	}
	return components.TonalCard(gtx, th, layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				tag := "INFO"
				switch tone {
				case components.ToneNominal:
					tag = "OK"
				case components.ToneCaution:
					tag = "WARN"
				case components.ToneCritical:
					tag = "ERROR"
				}
				return components.Badge(gtx, th, tag, tone)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := components.Label(th, msg)
				lbl.TextSize = unit.Sp(12)
				return lbl.Layout(gtx, th)
			}),
		)
	})
}

func shortHex16(s string) string {
	if len(s) <= 16 {
		return s
	}
	return s[:16] + "..."
}

func shortHex24(s string) string {
	if len(s) <= 24 {
		return s
	}
	return s[:24] + "..."
}
