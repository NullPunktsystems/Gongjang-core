package workbench

import (
	"image"
	"strings"
	"sync"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// FilePathModalSpec configures a generic single-path import/open modal card.
type FilePathModalSpec struct {
	Title       string
	Description string
	Placeholder string
	ApplyLabel  string
	CancelLabel string // Default: "Cancel"
	BrowseLabel string // Default: "Browse..."
	MaxWidthDp  int    // Default: 520
	OnBrowse    func() // Optional async file picker trigger.
	OnApply     func(path string) error
	OnCancel    func()
}

// FilePathModal manages reusable modal state for path-entry/import dialogs
// (dimmed backdrop, card container, monospace text input with Enter submit,
// thread-safe async browse delivery, inline validation error, and Apply/Cancel
// buttons).
type FilePathModal struct {
	open        bool
	errText     string
	editor      widget.Editor
	backdropClk widget.Clickable
	browseClk   widget.Clickable
	applyClk    widget.Clickable
	cancelClk   widget.Clickable

	pendingMu   sync.Mutex
	pendingPath string
}

// Open opens the modal and clears any stale error message.
func (m *FilePathModal) Open() {
	m.open = true
	m.errText = ""
	m.editor.SingleLine = true
	m.editor.Submit = true
}

// Close closes the modal and clears any error message.
func (m *FilePathModal) Close() {
	m.open = false
	m.errText = ""
}

// IsOpen reports whether the modal is currently visible.
func (m *FilePathModal) IsOpen() bool {
	return m != nil && m.open
}

// SetPath sets the current text input value directly (UI thread).
func (m *FilePathModal) SetPath(p string) {
	m.editor.SetText(p)
	m.errText = ""
}

// DeliverAsyncPath safely queues a path selected from a background file-picker
// goroutine to be applied on the next Layout frame.
func (m *FilePathModal) DeliverAsyncPath(p string) {
	m.pendingMu.Lock()
	m.pendingPath = p
	m.pendingMu.Unlock()
}

// Layout renders the modal if open, returning zero dimensions when closed.
func (m *FilePathModal) Layout(gtx layout.Context, th *theme.Theme, spec FilePathModalSpec) layout.Dimensions {
	if m == nil || !m.open || th == nil {
		return layout.Dimensions{}
	}
	m.editor.SingleLine = true
	m.editor.Submit = true

	m.pendingMu.Lock()
	if m.pendingPath != "" {
		m.editor.SetText(m.pendingPath)
		m.pendingPath = ""
		m.errText = ""
	}
	m.pendingMu.Unlock()

	cancel := func() {
		m.open = false
		m.errText = ""
		if spec.OnCancel != nil {
			spec.OnCancel()
		}
	}
	apply := func() {
		p := strings.TrimSpace(m.editor.Text())
		if spec.OnApply != nil {
			if err := spec.OnApply(p); err != nil {
				m.errText = err.Error()
				return
			}
		}
		m.errText = ""
		m.open = false
	}

	for {
		ev, ok := m.editor.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			apply()
		}
	}
	for m.backdropClk.Clicked(gtx) {
		cancel()
	}

	maxWDp := spec.MaxWidthDp
	if maxWDp <= 0 {
		maxWDp = 520
	}
	applyLbl := spec.ApplyLabel
	if applyLbl == "" {
		applyLbl = "Apply"
	}
	cancelLbl := spec.CancelLabel
	if cancelLbl == "" {
		cancelLbl = "Cancel"
	}
	browseLbl := spec.BrowseLabel
	if browseLbl == "" {
		browseLbl = "Browse..."
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.GlassShadow, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			full := gtx.Constraints.Max
			modalW := min(gtx.Dp(unit.Dp(maxWDp)), max(gtx.Dp(unit.Dp(320)), full.X-gtx.Dp(unit.Dp(32))))
			cgtx := gtx
			cgtx.Constraints.Min.X = modalW
			cgtx.Constraints.Max.X = modalW
			modalPos := image.Pt(max(0, (full.X-modalW)/2), max(0, (full.Y-gtx.Dp(unit.Dp(180)))/2))
			return components.GlassSurface(cgtx, th, components.GlassOpts{
				Radius:         th.RadiusCADPanel,
				Elevated:       true,
				UseStyle:       true,
				Style:          components.GlassStyleFrosted,
				NoBorder:       true,
				BackdropOffset: modalPos,
				Padding:        layout.UniformInset(unit.Dp(16)),
			}, func(gtx layout.Context) layout.Dimensions {
				var rows []layout.FlexChild
				if spec.Title != "" {
					rows = append(rows,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, spec.Title)
							lbl.TextSize = unit.Sp(13)
							lbl.Font.Weight = font.SemiBold
							lbl.Color = th.Pal.TextPrimary
							return lbl.Layout(gtx, th)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					)
				}
				if spec.Description != "" {
					rows = append(rows,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, spec.Description)
							lbl.Color = th.Pal.TextSecondary
							return lbl.Layout(gtx, th)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					)
				}
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					cols := []layout.FlexChild{
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return components.TextInput(gtx, th, &m.editor, spec.Placeholder, components.TextInputOpts{
								Monospace: true,
								HeightDp:  28,
							})
						}),
					}
					if spec.OnBrowse != nil {
						cols = append(cols,
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.browseClk, browseLbl, components.ButtonSecondary, components.ButtonStandard, false, spec.OnBrowse)
							}),
						)
					}
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, cols...)
				}))
				if m.errText != "" {
					errMsg := m.errText
					rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, errMsg)
							lbl.Color = th.Pal.StatusCritical
							return lbl.Layout(gtx, th)
						})
					}))
				}
				rows = append(rows,
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.applyClk, applyLbl, components.ButtonPrimary, components.ButtonStandard, false, apply)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.cancelClk, cancelLbl, components.ButtonSecondary, components.ButtonStandard, false, cancel)
							}),
						)
					}),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		}),
	)
}

// GlassModal renders a centered elevated GlassSurface dialog with dimmed
// dismiss backdrop, a 34dp header row (title + "Close [Esc]" button), and a
// caller-supplied flexed body slot.
type GlassModal struct {
	open        bool
	backdropClk widget.Clickable
	closeClk    widget.Clickable
}

// Open opens the glass modal.
func (m *GlassModal) Open() { m.open = true }

// Close closes the glass modal.
func (m *GlassModal) Close() { m.open = false }

// IsOpen reports whether the glass modal is open.
func (m *GlassModal) IsOpen() bool { return m != nil && m.open }

// Layout renders the glass modal if open.
func (m *GlassModal) Layout(
	gtx layout.Context,
	th *theme.Theme,
	title string,
	maxW, maxH unit.Dp,
	body SlotFunc,
) layout.Dimensions {
	if m == nil || !m.open || th == nil {
		return layout.Dimensions{}
	}
	for m.backdropClk.Clicked(gtx) {
		m.open = false
		return layout.Dimensions{}
	}
	for m.closeClk.Clicked(gtx) {
		m.open = false
		return layout.Dimensions{}
	}
	if maxW <= 0 {
		maxW = unit.Dp(820)
	}
	if maxH <= 0 {
		maxH = unit.Dp(560)
	}
	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, th.Pal.GlassShadow, clip.Rect{Max: gtx.Constraints.Max}.Op())
			return m.backdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			full := gtx.Constraints.Max
			modalW := min(gtx.Dp(maxW), max(gtx.Dp(unit.Dp(420)), full.X-gtx.Dp(unit.Dp(48))))
			modalH := min(gtx.Dp(maxH), max(gtx.Dp(unit.Dp(320)), full.Y-gtx.Dp(unit.Dp(64))))
			modalPos := image.Pt(max(0, (full.X-modalW)/2), max(0, (full.Y-modalH)/2))
			mgtx := gtx
			mgtx.Constraints = layout.Exact(image.Pt(modalW, modalH))
			return components.GlassSurface(mgtx, th, components.GlassOpts{
				Radius:         th.RadiusCADPanel,
				Elevated:       true,
				UseStyle:       true,
				Style:          components.GlassStyleFrosted,
				NoBorder:       true,
				BackdropOffset: modalPos,
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						hdrH := gtx.Dp(unit.Dp(34))
						return components.HRow(gtx, hdrH, unit.Dp(12),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								lbl := components.Label(th, title)
								lbl.TextSize = unit.Sp(12)
								lbl.Font.Weight = font.SemiBold
								lbl.Color = th.Pal.TextPrimary
								return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return lbl.Layout(gtx, th)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.Button(gtx, th, &m.closeClk, "Close [Esc]", components.ButtonGhost, components.ButtonCompact, false, func() {
									m.open = false
								})
							}),
						)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if body != nil {
							return body(gtx, th)
						}
						return layout.Dimensions{Size: gtx.Constraints.Max}
					}),
				)
			})
		}),
	)
}

// HeaderPickerItem defines one selectable row inside a HeaderPickerPopover.
type HeaderPickerItem struct {
	Label   string
	Checked bool
	OnClick func()
}

// HeaderPickerPopover renders a right-aligned header dropdown popover with a
// dismiss backdrop directly below headerHeightDp.
type HeaderPickerPopover struct {
	open     bool
	backdrop widget.Clickable
	clicks   []widget.Clickable
}

// Open opens the popover.
func (p *HeaderPickerPopover) Open() { p.open = true }

// Close closes the popover.
func (p *HeaderPickerPopover) Close() { p.open = false }

// Toggle toggles the popover open state.
func (p *HeaderPickerPopover) Toggle() { p.open = !p.open }

// IsOpen reports whether the popover is open.
func (p *HeaderPickerPopover) IsOpen() bool { return p != nil && p.open }

// Layout renders the right-aligned dropdown popover when open.
func (p *HeaderPickerPopover) Layout(
	gtx layout.Context,
	th *theme.Theme,
	headerHeightDp unit.Dp,
	widthDp int,
	items []HeaderPickerItem,
) layout.Dimensions {
	if p == nil || !p.open || th == nil {
		return layout.Dimensions{}
	}
	yOff := gtx.Dp(headerHeightDp)
	components.MenuDismissBackdrop(gtx, yOff, &p.backdrop, func() {
		if p.open {
			p.open = false
			gtx.Execute(op.InvalidateCmd{})
		}
	})
	if !p.open {
		return layout.Dimensions{}
	}
	if widthDp <= 0 {
		widthDp = 240
	}
	if len(p.clicks) < len(items) {
		p.clicks = make([]widget.Clickable, len(items))
	}
	menuItems := make([]components.MenuItem, len(items))
	for i, it := range items {
		onClick := it.OnClick
		menuItems[i] = components.MenuItem{
			Label:   it.Label,
			Checked: it.Checked,
			Click:   &p.clicks[i],
			OnClick: func() {
				p.open = false
				if onClick != nil {
					onClick()
				}
			},
		}
	}
	dropW := gtx.Dp(unit.Dp(widthDp))
	xOff := max(gtx.Dp(unit.Dp(4)), gtx.Constraints.Max.X-dropW-gtx.Dp(unit.Dp(8)))
	off := op.Offset(image.Pt(xOff, yOff)).Push(gtx.Ops)
	dims := components.MenuDropdownWithStateAt(gtx, th, widthDp, menuItems, nil, image.Pt(xOff, yOff))
	off.Pop()
	return dims
}
