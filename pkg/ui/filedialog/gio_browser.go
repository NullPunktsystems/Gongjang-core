package filedialog

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/io/pointer"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/clip"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"
	"github.com/NullPunktsystems/santokki/widget"
	"github.com/NullPunktsystems/santokki/widget/material"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// Browser is a native Gio in-app file open/save browser overlay used as a
// fallback when OS native file pickers (zenity/kdialog) are unavailable.
type Browser struct {
	onInvalidate func()

	mu           sync.Mutex
	open         bool
	req          Request
	currentDir   string
	entries      []Entry
	selectedIdx  int
	showAllFiles bool
	errMsg       string
	onDone       func(string, error)
	pendingDir   string
	pendingName  string
	needSyncEd   bool
	needFocus    bool

	dirEd       widget.Editor
	nameEd      widget.Editor
	list        widget.List
	rowClicks   []widget.Clickable
	rowHovered  []bool
	upBtn       widget.Clickable
	homeBtn     widget.Clickable
	filterBtn   widget.Clickable
	confirmBtn  widget.Clickable
	cancelBtn   widget.Clickable
	backdropBtn widget.Clickable
	cardClk     widget.Clickable
}

// NewBrowser constructs a retained Gio in-app file browser overlay.
// onInvalidate optionally wakes the host window (e.g. w.Invalidate) when Open
// or Pick is invoked from a background goroutine.
func NewBrowser(onInvalidate func()) *Browser {
	b := &Browser{
		onInvalidate: onInvalidate,
		selectedIdx:  -1,
		list:         widget.List{List: layout.List{Axis: layout.Vertical}},
	}
	b.dirEd.SingleLine = true
	b.dirEd.Submit = true
	b.nameEd.SingleLine = true
	b.nameEd.Submit = true
	return b
}

func (b *Browser) notifyInvalidate() {
	if b.onInvalidate != nil {
		b.onInvalidate()
	}
}

// Open displays the in-app file browser for req and invokes onDone when the
// user selects a file or cancels with ErrCanceled.
func (b *Browser) Open(req Request, onDone func(string, error)) {
	dir := strings.TrimSpace(req.InitialDir)
	if dir == "" {
		if wd, err := os.Getwd(); err == nil && wd != "" {
			dir = wd
		} else if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir = home
		} else {
			dir = string(filepath.Separator)
		}
	}
	dir = filepath.Clean(dir)
	entries, loadErr := readDirEntries(dir, req.Pattern, isAllFilesPattern(req.Pattern))

	b.mu.Lock()
	b.open = true
	b.req = req
	b.currentDir = dir
	b.entries = entries
	b.selectedIdx = -1
	b.showAllFiles = isAllFilesPattern(req.Pattern)
	b.errMsg = ""
	if loadErr != nil {
		b.errMsg = loadErr.Error()
	}
	b.onDone = onDone
	b.pendingDir = dir
	b.pendingName = strings.TrimSpace(req.DefaultName)
	b.needSyncEd = true
	b.needFocus = true
	b.mu.Unlock()
	b.notifyInvalidate()
}

// Pick opens the browser and blocks until the user selects a file or cancels.
// Intended to be passed to RegisterFallbackPicker from a background goroutine.
func (b *Browser) Pick(req Request) (string, error) {
	type res struct {
		path string
		err  error
	}
	ch := make(chan res, 1)
	b.Open(req, func(path string, err error) {
		ch <- res{path: path, err: err}
	})
	r := <-ch
	return r.path, r.err
}

// Close dismisses the browser and reports ErrCanceled to any pending callback.
func (b *Browser) Close() {
	b.finish("", ErrCanceled)
}

// IsOpen reports whether the file browser overlay is currently visible.
func (b *Browser) IsOpen() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.open
}

// CurrentDir returns the currently displayed directory path.
func (b *Browser) CurrentDir() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.currentDir
}

// Entries returns a snapshot of the currently listed directories and files.
func (b *Browser) Entries() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Entry, len(b.entries))
	copy(out, b.entries)
	return out
}

// ShowAllFiles reports whether the file extension filter is currently bypassed.
func (b *Browser) ShowAllFiles() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.showAllFiles
}

// SetShowAllFiles toggles between the requested pattern filter and All Files (*).
func (b *Browser) SetShowAllFiles(show bool) {
	b.mu.Lock()
	dir := b.currentDir
	pat := b.req.Pattern
	b.showAllFiles = show
	b.mu.Unlock()

	entries, err := readDirEntries(dir, pat, show)
	b.mu.Lock()
	b.entries = entries
	b.selectedIdx = -1
	if err != nil {
		b.errMsg = err.Error()
	} else {
		b.errMsg = ""
	}
	b.mu.Unlock()
	b.notifyInvalidate()
}

// Navigate switches the browser to dir and reloads its directory listing.
func (b *Browser) Navigate(dir string) error {
	target := filepath.Clean(strings.TrimSpace(dir))
	if target == "" {
		return os.ErrInvalid
	}
	info, err := os.Stat(target)
	if err != nil {
		b.mu.Lock()
		b.errMsg = err.Error()
		b.mu.Unlock()
		return err
	}
	if !info.IsDir() {
		target = filepath.Dir(target)
	}
	b.mu.Lock()
	pat := b.req.Pattern
	showAll := b.showAllFiles
	b.mu.Unlock()

	entries, err := readDirEntries(target, pat, showAll)
	b.mu.Lock()
	if err != nil {
		b.errMsg = err.Error()
		b.mu.Unlock()
		return err
	}
	b.currentDir = target
	b.entries = entries
	b.selectedIdx = -1
	b.errMsg = ""
	b.pendingDir = target
	b.needSyncEd = true
	b.mu.Unlock()
	b.notifyInvalidate()
	return nil
}

// NavigateUp navigates to the parent directory of CurrentDir.
func (b *Browser) NavigateUp() error {
	cur := b.CurrentDir()
	parent := filepath.Dir(cur)
	if parent == cur {
		return nil
	}
	return b.Navigate(parent)
}

// SelectIndex highlights the entry at idx (or clears selection if out of range).
func (b *Browser) SelectIndex(idx int) {
	b.mu.Lock()
	if idx < 0 || idx >= len(b.entries) {
		b.selectedIdx = -1
	} else {
		b.selectedIdx = idx
		if !b.entries[idx].IsDir {
			b.pendingName = b.entries[idx].Name
			b.needSyncEd = true
		}
	}
	b.mu.Unlock()
}

// SelectedIndex returns the currently selected entry index, or -1 if none.
func (b *Browser) SelectedIndex() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.selectedIdx
}

// Confirm confirms the current selection or save filename. If a directory is
// selected, Confirm navigates into it and returns ("", nil).
func (b *Browser) Confirm() (string, error) {
	b.mu.Lock()
	mode := b.req.Mode
	dir := b.currentDir
	pat := b.req.Pattern
	idx := b.selectedIdx
	var sel *Entry
	if idx >= 0 && idx < len(b.entries) {
		cp := b.entries[idx]
		sel = &cp
	}
	pendingName := b.pendingName
	b.mu.Unlock()

	if sel != nil && sel.IsDir {
		return "", b.Navigate(sel.Path)
	}
	if mode == ModeSave {
		name := strings.TrimSpace(pendingName)
		if name == "" && sel != nil {
			name = sel.Name
		}
		if name == "" {
			b.mu.Lock()
			b.errMsg = "Enter a file name."
			b.mu.Unlock()
			return "", nil
		}
		full := name
		if !filepath.IsAbs(full) {
			full = filepath.Join(dir, full)
		}
		full = EnforceSaveExtension(full, pat)
		b.finish(full, nil)
		return full, nil
	}
	if sel == nil {
		b.mu.Lock()
		b.errMsg = "Select a file to open."
		b.mu.Unlock()
		return "", nil
	}
	b.finish(sel.Path, nil)
	return sel.Path, nil
}

func (b *Browser) finish(path string, err error) {
	b.mu.Lock()
	if !b.open {
		b.mu.Unlock()
		return
	}
	b.open = false
	cb := b.onDone
	b.onDone = nil
	b.mu.Unlock()
	if cb != nil {
		cb(path, err)
	}
	b.notifyInvalidate()
}

func readDirEntries(dir, pattern string, showAll bool) ([]Entry, error) {
	raw, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	dirs := make([]Entry, 0, len(raw))
	files := make([]Entry, 0, len(raw))
	for _, de := range raw {
		name := de.Name()
		isDir := de.IsDir()
		if !isDir && !showAll && !MatchesFilter(name, pattern) {
			continue
		}
		var sz int64
		if !isDir {
			if info, err := de.Info(); err == nil {
				sz = info.Size()
			}
		}
		e := Entry{
			Name:      name,
			Path:      filepath.Join(dir, name),
			IsDir:     isDir,
			SizeBytes: sz,
		}
		if isDir {
			dirs = append(dirs, e)
		} else {
			files = append(files, e)
		}
	}
	sortEntries := func(list []Entry) {
		sort.Slice(list, func(i, j int) bool {
			return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
		})
	}
	sortEntries(dirs)
	sortEntries(files)
	return append(dirs, files...), nil
}

// Layout draws the centered native Gio file browser modal when open.
func (b *Browser) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	b.mu.Lock()
	open := b.open
	req := b.req
	curDir := b.currentDir
	entries := make([]Entry, len(b.entries))
	copy(entries, b.entries)
	selIdx := b.selectedIdx
	showAll := b.showAllFiles
	errMsg := b.errMsg
	syncEd := b.needSyncEd
	pendingDir := b.pendingDir
	pendingName := b.pendingName
	needFocus := b.needFocus
	b.needSyncEd = false
	b.needFocus = false
	b.mu.Unlock()

	if !open {
		return layout.Dimensions{}
	}

	b.list.Axis = layout.Vertical
	if syncEd {
		b.dirEd.SetText(pendingDir)
		b.nameEd.SetText(pendingName)
		b.list.Position = layout.Position{}
	}
	if needFocus {
		if req.Mode == ModeSave {
			gtx.Execute(key.FocusCmd{Tag: &b.nameEd})
		} else {
			gtx.Execute(key.FocusCmd{Tag: &b.dirEd})
		}
	}

	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, ok := ev.(key.Event); ok && ke.State == key.Press {
			b.Close()
			return layout.Dimensions{}
		}
	}
	if b.backdropBtn.Clicked(gtx) {
		b.Close()
		return layout.Dimensions{}
	}
	for b.cardClk.Clicked(gtx) {
	}
	for {
		ev, ok := b.dirEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			_ = b.Navigate(b.dirEd.Text())
		}
	}
	for {
		ev, ok := b.nameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			b.mu.Lock()
			b.pendingName = b.nameEd.Text()
			b.mu.Unlock()
			_, _ = b.Confirm()
			return layout.Dimensions{}
		}
	}

	if len(b.rowClicks) < len(entries) {
		b.rowClicks = append(b.rowClicks, make([]widget.Clickable, len(entries)-len(b.rowClicks))...)
	}
	if len(b.rowHovered) < len(entries) {
		b.rowHovered = append(b.rowHovered, make([]bool, len(entries)-len(b.rowHovered))...)
	}

	scrim := th.Pal.BgCanvas
	scrim.A = 0xA0

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return b.backdropBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				sz := gtx.Constraints.Max
				paint.FillShape(gtx.Ops, scrim, clip.Rect{Max: sz}.Op())
				return layout.Dimensions{Size: sz}
			})
		}),
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				margin := gtx.Dp(unit.Dp(32))
				modalW := min(gtx.Dp(unit.Dp(640)), max(gtx.Dp(unit.Dp(320)), gtx.Constraints.Max.X-margin))
				modalH := min(gtx.Dp(unit.Dp(480)), max(gtx.Dp(unit.Dp(260)), gtx.Constraints.Max.Y-margin))
				cgtx := gtx
				cgtx.Constraints.Min = image.Pt(modalW, modalH)
				cgtx.Constraints.Max = image.Pt(modalW, modalH)
				return b.cardClk.Layout(cgtx, func(gtx layout.Context) layout.Dimensions {
					return b.layoutCard(gtx, th, req, curDir, entries, selIdx, showAll, errMsg)
				})
			})
		}),
	)
}

func (b *Browser) layoutCard(
	gtx layout.Context,
	th *theme.Theme,
	req Request,
	curDir string,
	entries []Entry,
	selIdx int,
	showAll bool,
	errMsg string,
) layout.Dimensions {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		if req.Mode == ModeSave {
			title = "Save File"
		} else {
			title = "Open File"
		}
	}
	confirmLbl := "Open"
	if req.Mode == ModeSave {
		confirmLbl = "Save"
	}
	filterLbl := "Filter: All Files (*)"
	if !showAll && strings.TrimSpace(req.Pattern) != "" {
		lbl := strings.TrimSpace(req.FilterLabel)
		if lbl == "" {
			lbl = req.Pattern
		}
		filterLbl = "Filter: " + lbl
	}

	box := image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	rr := clip.UniformRRect(box, gtx.Dp(unit.Dp(2)))
	paint.FillShape(gtx.Ops, th.Pal.BgPanel, rr.Op(gtx.Ops))

	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, title, func(gtx layout.Context) layout.Dimensions {
				return components.Badge(gtx, th, "IN-APP BROWSER", components.ToneNeutral)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &b.upBtn, "Up", components.ButtonSecondary, components.ButtonCompact, false, func() {
							_ = b.NavigateUp()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &b.homeBtn, "Home", components.ButtonSecondary, components.ButtonCompact, false, func() {
							if home, err := os.UserHomeDir(); err == nil && home != "" {
								_ = b.Navigate(home)
							}
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layoutBrowserInput(gtx, th, &b.dirEd, curDir)
					}),
				)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				listBox := image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
				paint.FillShape(gtx.Ops, th.Pal.BgCanvas, clip.Rect(listBox).Op())
				paint.FillShape(gtx.Ops, th.Pal.BorderSubtle, clip.Stroke{Path: clip.Rect(listBox).Path(), Width: 1}.Op())
				if len(entries) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "No matching files in this directory")
						lbl.TextSize = unit.Sp(12)
						lbl.Color = th.Pal.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return b.list.Layout(gtx, len(entries), func(gtx layout.Context, idx int) layout.Dimensions {
					entry := entries[idx]
					clk := &b.rowClicks[idx]
					for clk.Clicked(gtx) {
						if entry.IsDir {
							_ = b.Navigate(entry.Path)
						} else if selIdx == idx {
							b.SelectIndex(idx)
							_, _ = b.Confirm()
						} else {
							b.SelectIndex(idx)
						}
					}
					return layoutBrowserRow(gtx, th, clk, &b.rowHovered[idx], entry, idx == selIdx)
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if req.Mode != ModeSave {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Body2(th.Mat, "File name:")
						lbl.TextSize = unit.Sp(12)
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layoutBrowserInput(gtx, th, &b.nameEd, "filename")
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if strings.TrimSpace(errMsg) == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, errMsg)
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.StatusCritical
				return lbl.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(12), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if isAllFilesPattern(req.Pattern) {
							return layout.Dimensions{}
						}
						return components.Button(gtx, th, &b.filterBtn, filterLbl, components.ButtonGhost, components.ButtonCompact, false, func() {
							b.SetShowAllFiles(!showAll)
						})
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &b.cancelBtn, "Cancel", components.ButtonSecondary, components.ButtonStandard, false, func() {
							b.Close()
						})
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.Button(gtx, th, &b.confirmBtn, confirmLbl, components.ButtonPrimary, components.ButtonStandard, false, func() {
							if req.Mode == ModeSave {
								b.mu.Lock()
								b.pendingName = b.nameEd.Text()
								b.mu.Unlock()
							}
							_, _ = b.Confirm()
						})
					}),
				)
			})
		}),
	)

	paint.FillShape(gtx.Ops, th.Pal.BorderStrong, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())
	return dims
}

func layoutBrowserInput(gtx layout.Context, th *theme.Theme, ed *widget.Editor, hint string) layout.Dimensions {
	h := gtx.Dp(unit.Dp(28))
	w := gtx.Constraints.Max.X
	rect := image.Rect(0, 0, w, h)
	rr := clip.UniformRRect(rect, gtx.Dp(unit.Dp(2)))
	border := th.Pal.BorderStrong
	if gtx.Focused(ed) {
		border = th.Pal.AccentPrimary
	}
	paint.FillShape(gtx.Ops, th.Pal.BgCanvas, rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: 1}.Op())

	egtx := gtx
	egtx.Constraints = layout.Exact(image.Pt(w, h))
	st := clip.Rect(rect).Push(gtx.Ops)
	layout.Inset{Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(egtx, func(gtx layout.Context) layout.Dimensions {
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			e := material.Editor(th.Mat, ed, hint)
			e.TextSize = unit.Sp(12)
			e.Color = th.Pal.TextPrimary
			e.HintColor = th.Pal.TextMuted
			return e.Layout(gtx)
		})
	})
	st.Pop()
	return layout.Dimensions{Size: rect.Max}
}

func layoutBrowserRow(gtx layout.Context, th *theme.Theme, clk *widget.Clickable, wasHovered *bool, entry Entry, selected bool) layout.Dimensions {
	rowH := gtx.Dp(unit.Dp(28))
	w := gtx.Constraints.Max.X
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		clk.Update(gtx)
		hovered := clk.Hovered()
		if wasHovered != nil && hovered != *wasHovered {
			*wasHovered = hovered
			gtx.Execute(op.InvalidateCmd{})
		}
		var bg color.NRGBA
		if selected {
			bg = th.Pal.BgSelection
		} else if hovered {
			bg = th.Pal.BgHover
		}
		rect := image.Rect(0, 0, w, rowH)
		if bg.A > 0 {
			paint.FillShape(gtx.Ops, bg, clip.Rect(rect).Op())
		}
		if selected {
			paint.FillShape(gtx.Ops, th.Pal.AccentPrimary, clip.Rect{Max: image.Pt(2, rowH)}.Op())
		}
		cur := clip.Rect(rect).Push(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		cur.Pop()

		name := entry.Name
		meta := formatFileSize(entry.SizeBytes)
		if entry.IsDir {
			name += "/"
			meta = "DIR"
		}
		return components.HRow(gtx, rowH, unit.Dp(10),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, name)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				if entry.IsDir {
					lbl.Font.Weight = font.SemiBold
					lbl.Color = th.Pal.AccentPrimary
				} else {
					lbl.Color = th.Pal.TextPrimary
				}
				return components.CenteredLabel(gtx, rowH, layout.W, lbl)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Body2(th.Mat, meta)
				lbl.TextSize = unit.Sp(12)
				lbl.MaxLines = 1
				lbl.Color = th.Pal.TextMuted
				return components.CenteredLabel(gtx, rowH, layout.E, lbl)
			}),
		)
	})
}

func formatFileSize(n int64) string {
	switch {
	case n < 0:
		return "0 B"
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
