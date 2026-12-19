package components

import (
	"image"
	"strings"

	"github.com/NullPunktsystems/santokki/io/event"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// FeatureTreeRow describes one row in a collapsible CAD/EDA feature tree.
type FeatureTreeRow struct {
	Key        string
	Label      string
	Depth      int
	IsGroup    bool
	Expanded   bool
	Selected   bool
	Hidden     bool
	Locked     bool
	Isolated   bool
	CanRename  bool
	BadgeCount int
}

// FeatureTreeCallbacks wires row interactions to the host controller.
type FeatureTreeCallbacks struct {
	OnSelect         func(row FeatureTreeRow)
	OnToggleExpand   func(key string)
	OnToggleHidden   func(row FeatureTreeRow)
	OnToggleLocked   func(row FeatureTreeRow)
	OnToggleIsolate  func(row FeatureTreeRow)
	OnRename         func(key, newLabel string) bool
	OnDuplicate      func(row FeatureTreeRow)
	OnDelete         func(row FeatureTreeRow)
	OnSubmitComment  func(row FeatureTreeRow, text string) bool
	OnDirty          func()
}

// FeatureTreeState owns transient widget state for inline rename, inline review
// comment input, right-click context menu, and scrollable row clickables.
type FeatureTreeState struct {
	List                widget.List
	rowClicks           map[string]*widget.Clickable
	rowMenuTags         map[string]*uint8
	renameKey           string
	renameEd            widget.Editor
	renameFocusPending  bool
	commentKey          string
	commentEd           widget.Editor
	commentFocusPending bool
	commentPostClk      widget.Clickable
	commentCancelClk    widget.Clickable
	ctxMenuOpen         bool
	ctxMenuKey          string
	ctxMenuPos          image.Point
	ctxMenuRect         image.Rectangle
	ctxBackdropClk      widget.Clickable
	ctxMenuClicks       [8]widget.Clickable
}

func (s *FeatureTreeState) clickFor(k string) *widget.Clickable {
	if s.rowClicks == nil {
		s.rowClicks = make(map[string]*widget.Clickable)
	}
	if c, ok := s.rowClicks[k]; ok {
		return c
	}
	c := new(widget.Clickable)
	s.rowClicks[k] = c
	return c
}

func (s *FeatureTreeState) rowTagFor(k string) *uint8 {
	if s.rowMenuTags == nil {
		s.rowMenuTags = make(map[string]*uint8)
	}
	if tag, ok := s.rowMenuTags[k]; ok {
		return tag
	}
	tag := new(uint8)
	s.rowMenuTags[k] = tag
	return tag
}

// IsRenaming reports whether an inline rename editor is active.
func (s *FeatureTreeState) IsRenaming() bool { return s != nil && s.renameKey != "" }

// StartRename enters inline rename mode for featureKey.
func (s *FeatureTreeState) StartRename(featureKey, currentLabel string, cb FeatureTreeCallbacks) bool {
	if s == nil || featureKey == "" {
		return false
	}
	s.ctxMenuOpen = false
	s.commentKey = ""
	s.renameKey = featureKey
	s.renameEd.SingleLine = true
	s.renameEd.Submit = true
	s.renameEd.SetText(currentLabel)
	s.renameEd.SetCaret(0, len(currentLabel))
	s.renameFocusPending = true
	if cb.OnDirty != nil {
		cb.OnDirty()
	}
	return true
}

// CommitRename saves the inline rename text and exits rename mode.
func (s *FeatureTreeState) CommitRename(cb FeatureTreeCallbacks) bool {
	if s == nil || s.renameKey == "" {
		return false
	}
	k := s.renameKey
	nextName := strings.TrimSpace(s.renameEd.Text())
	s.renameKey = ""
	s.renameFocusPending = false
	ok := false
	if nextName != "" && cb.OnRename != nil {
		ok = cb.OnRename(k, nextName)
	}
	if cb.OnDirty != nil {
		cb.OnDirty()
	}
	return ok
}

// CancelRename exits inline rename mode without applying changes.
func (s *FeatureTreeState) CancelRename(cb FeatureTreeCallbacks) {
	if s != nil && s.renameKey != "" {
		s.renameKey = ""
		s.renameFocusPending = false
		if cb.OnDirty != nil {
			cb.OnDirty()
		}
	}
}

// OpenCommentInput toggles the inline review comment editor for featureKey.
func (s *FeatureTreeState) OpenCommentInput(featureKey string, cb FeatureTreeCallbacks) {
	if s == nil || featureKey == "" {
		return
	}
	if s.commentKey == featureKey {
		s.CloseCommentInput(cb)
		return
	}
	s.renameKey = ""
	s.ctxMenuOpen = false
	s.commentKey = featureKey
	s.commentEd.SingleLine = true
	s.commentEd.Submit = true
	s.commentEd.SetText("")
	s.commentFocusPending = true
	if cb.OnDirty != nil {
		cb.OnDirty()
	}
}

// IsCommentInputOpen reports whether the inline review comment input is open.
func (s *FeatureTreeState) IsCommentInputOpen() bool { return s != nil && s.commentKey != "" }

// CloseCommentInput closes the inline review comment input without posting.
func (s *FeatureTreeState) CloseCommentInput(cb FeatureTreeCallbacks) {
	if s != nil && s.commentKey != "" {
		s.commentKey = ""
		s.commentFocusPending = false
		s.commentEd.SetText("")
		if cb.OnDirty != nil {
			cb.OnDirty()
		}
	}
}

// OpenContextMenu opens the context menu for featureKey at pos.
func (s *FeatureTreeState) OpenContextMenu(featureKey string, pos image.Point, cb FeatureTreeCallbacks) {
	if s == nil || featureKey == "" {
		return
	}
	s.ctxMenuOpen = true
	s.ctxMenuKey = featureKey
	s.ctxMenuPos = pos
	if cb.OnDirty != nil {
		cb.OnDirty()
	}
}

// CloseContextMenu dismisses the context menu.
func (s *FeatureTreeState) CloseContextMenu(cb FeatureTreeCallbacks) {
	if s != nil && s.ctxMenuOpen {
		s.ctxMenuOpen = false
		s.ctxMenuKey = ""
		if cb.OnDirty != nil {
			cb.OnDirty()
		}
	}
}

// IsContextMenuOpen reports whether the row context menu is visible.
func (s *FeatureTreeState) IsContextMenuOpen() bool { return s != nil && s.ctxMenuOpen }

// DismissPopups closes any active context menu, rename editor, or comment input.
func (s *FeatureTreeState) DismissPopups(cb FeatureTreeCallbacks) bool {
	if s == nil {
		return false
	}
	if s.ctxMenuOpen {
		s.CloseContextMenu(cb)
		return true
	}
	if s.renameKey != "" {
		s.CancelRename(cb)
		return true
	}
	if s.commentKey != "" {
		s.CloseCommentInput(cb)
		return true
	}
	return false
}

// FeatureTree renders a scrollable, collapsible feature tree with inline rename,
// inline review comment input, and floating right-click context menu.
func FeatureTree(
	gtx layout.Context,
	th *theme.Theme,
	state *FeatureTreeState,
	rows []FeatureTreeRow,
	cb FeatureTreeCallbacks,
) layout.Dimensions {
	if state == nil || th == nil {
		return layout.Dimensions{Size: gtx.Constraints.Min}
	}
	state.List.Axis = layout.Vertical
	rowH := gtx.Dp(unit.Dp(26))

	var commentTarget *FeatureTreeRow
	for i := range rows {
		if !rows[i].IsGroup && rows[i].Key == state.commentKey {
			commentTarget = &rows[i]
			break
		}
	}

	baseDims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if commentTarget == nil {
				return layout.Dimensions{}
			}
			return state.layoutCommentBar(gtx, th, *commentTarget, cb)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return state.List.Layout(gtx, len(rows), func(gtx layout.Context, idx int) layout.Dimensions {
				return state.layoutRow(gtx, th, rows[idx], rowH, cb)
			})
		}),
	)

	if state.ctxMenuOpen {
		state.layoutContextMenu(gtx, th, rows, cb)
	}
	return baseDims
}

func (s *FeatureTreeState) layoutRow(
	gtx layout.Context,
	th *theme.Theme,
	row FeatureTreeRow,
	rowH int,
	cb FeatureTreeCallbacks,
) layout.Dimensions {
	w := max(1, gtx.Constraints.Max.X)
	if !row.IsGroup && s.renameKey == row.Key {
		return s.layoutRenameRow(gtx, th, rowH, cb)
	}

	clk := s.clickFor(row.Key)
	for clk.Clicked(gtx) {
		if row.IsGroup {
			if cb.OnToggleExpand != nil {
				cb.OnToggleExpand(row.Key)
			}
		} else if cb.OnSelect != nil {
			cb.OnSelect(row)
		}
	}

	rowRect := image.Rect(0, 0, w, rowH)
	if !row.IsGroup {
		tag := s.rowTagFor(row.Key)
		area := clip.Rect(rowRect).Push(gtx.Ops)
		event.Op(gtx.Ops, tag)
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press})
			if !ok {
				break
			}
			if pe, ok := ev.(pointer.Event); ok && pe.Kind == pointer.Press && pe.Buttons.Contain(pointer.ButtonSecondary) {
				if cb.OnSelect != nil {
					cb.OnSelect(row)
				}
				s.OpenContextMenu(row.Key, image.Pt(int(pe.Position.X), int(pe.Position.Y)), cb)
			}
		}
		area.Pop()
	}

	if row.Selected {
		paint.FillShape(gtx.Ops, th.Pal.BgSelection, clip.Rect(rowRect).Op())
	} else if clk.Hovered() {
		paint.FillShape(gtx.Ops, th.Pal.BgHover, clip.Rect(rowRect).Op())
	}

	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		indent := unit.Dp(8 + row.Depth*14)
		prefix := ""
		if row.IsGroup {
			if row.Expanded {
				prefix = "v "
			} else {
				prefix = "> "
			}
		}
		lbl := Label(th, prefix+row.Label)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if row.Hidden {
			lbl.Color = th.Pal.TextMuted
		} else if row.Selected {
			lbl.Color = th.Pal.TextPrimary
		} else {
			lbl.Color = th.Pal.TextSecondary
		}
		rgtx := gtx
		rgtx.Constraints = layout.Exact(image.Pt(w, rowH))
		return layout.Inset{Left: indent, Right: unit.Dp(8)}.Layout(rgtx, func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return lbl.Layout(gtx, th)
			})
		})
	})
}

func (s *FeatureTreeState) layoutRenameRow(gtx layout.Context, th *theme.Theme, rowH int, cb FeatureTreeCallbacks) layout.Dimensions {
	if s.renameFocusPending {
		gtx.Execute(key.FocusCmd{Tag: &s.renameEd})
		s.renameFocusPending = false
	}
	for {
		ev, ok := s.renameEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			s.CommitRename(cb)
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, rowH)}
		}
	}
	TrackEditorFocus(gtx, &s.renameEd)
	return layout.Inset{Left: unit.Dp(4), Right: unit.Dp(4), Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return TextInput(gtx, th, &s.renameEd, "Feature name...", TextInputOpts{HeightDp: 22})
	})
}

func (s *FeatureTreeState) layoutCommentBar(gtx layout.Context, th *theme.Theme, row FeatureTreeRow, cb FeatureTreeCallbacks) layout.Dimensions {
	if s.commentFocusPending {
		gtx.Execute(key.FocusCmd{Tag: &s.commentEd})
		s.commentFocusPending = false
	}
	submit := func() {
		if cb.OnSubmitComment != nil && cb.OnSubmitComment(row, s.commentEd.Text()) {
			s.commentKey = ""
			s.commentFocusPending = false
			s.commentEd.SetText("")
		}
	}
	for {
		ev, ok := s.commentEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
			submit()
			return layout.Dimensions{}
		}
	}
	TrackEditorFocus(gtx, &s.commentEd)

	w := gtx.Constraints.Max.X
	barH := gtx.Dp(unit.Dp(32))
	paint.FillShape(gtx.Ops, th.Pal.BgHeader, clip.Rect{Max: image.Pt(w, barH)}.Op())
	paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Rect{Min: image.Pt(0, barH-1), Max: image.Pt(w, barH)}.Op())

	bgtx := gtx
	bgtx.Constraints = layout.Exact(image.Pt(w, barH))
	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(bgtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return TextInput(gtx, th, &s.commentEd, "Add review note...", TextInputOpts{HeightDp: 24})
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return Button(gtx, th, &s.commentPostClk, "Post", ButtonPrimary, ButtonCompact, false, submit)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(2)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return Button(gtx, th, &s.commentCancelClk, "Esc", ButtonGhost, ButtonCompact, false, func() {
					s.CloseCommentInput(cb)
				})
			}),
		)
	})
}

func (s *FeatureTreeState) layoutContextMenu(gtx layout.Context, th *theme.Theme, rows []FeatureTreeRow, cb FeatureTreeCallbacks) layout.Dimensions {
	var target *FeatureTreeRow
	for i := range rows {
		if !rows[i].IsGroup && rows[i].Key == s.ctxMenuKey {
			target = &rows[i]
			break
		}
	}
	if target == nil {
		s.CloseContextMenu(cb)
		return layout.Dimensions{}
	}
	row := *target

	for s.ctxBackdropClk.Clicked(gtx) {
		s.CloseContextMenu(cb)
		return layout.Dimensions{}
	}

	type entry struct {
		label   string
		danger  bool
		onClick func()
	}
	hideLabel := "Hide"
	if row.Hidden {
		hideLabel = "Show"
	}
	lockLabel := "Lock"
	if row.Locked {
		lockLabel = "Unlock"
	}
	isoLabel := "Isolate"
	if row.Isolated {
		isoLabel = "Exit Isolate"
	}
	entries := []entry{
		{label: "Rename (F2)", onClick: func() {
			if cb.OnSelect != nil {
				cb.OnSelect(row)
			}
			s.StartRename(row.Key, row.Label, cb)
		}},
		{label: "Duplicate (Ctrl+D)", onClick: func() {
			if cb.OnDuplicate != nil {
				cb.OnDuplicate(row)
			}
		}},
		{label: hideLabel, onClick: func() {
			if cb.OnToggleHidden != nil {
				cb.OnToggleHidden(row)
			}
		}},
		{label: lockLabel, onClick: func() {
			if cb.OnToggleLocked != nil {
				cb.OnToggleLocked(row)
			}
		}},
		{label: isoLabel, onClick: func() {
			if cb.OnToggleIsolate != nil {
				cb.OnToggleIsolate(row)
			}
		}},
		{label: "Delete (Del)", danger: true, onClick: func() {
			if cb.OnDelete != nil {
				cb.OnDelete(row)
			}
		}},
	}

	items := make([]ContextMenuItem, 0, len(entries))
	for i := range entries {
		if i >= len(s.ctxMenuClicks) {
			break
		}
		clk := &s.ctxMenuClicks[i]
		for clk.Clicked(gtx) {
			s.ctxMenuOpen = false
			if entries[i].onClick != nil {
				entries[i].onClick()
			}
			if cb.OnDirty != nil {
				cb.OnDirty()
			}
		}
		items = append(items, ContextMenuItem{Label: entries[i].label, Click: clk, Danger: entries[i].danger})
	}

	sz := gtx.Constraints.Max
	s.ctxBackdropClk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: sz}
	})

	macro := op.Record(gtx.Ops)
	mgtx := gtx
	mgtx.Constraints.Min = image.Point{}
	mgtx.Constraints.Max = sz
	dims := FloatingContextMenu(mgtx, th, items)
	call := macro.Stop()

	mx := min(max(s.ctxMenuPos.X, 4), max(4, sz.X-dims.Size.X-4))
	my := min(max(s.ctxMenuPos.Y, 4), max(4, sz.Y-dims.Size.Y-4))
	s.ctxMenuRect = image.Rect(mx, my, mx+dims.Size.X, my+dims.Size.Y)

	off := op.Offset(image.Pt(mx, my)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
	return layout.Dimensions{Size: sz}
}
