package enterprise

import (
	"context"
	"errors"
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

// LibrarySnapshot is a thread-safe readout of Org Component Library state.
type LibrarySnapshot struct {
	Connected       bool
	ActiveCategory  coresrv.LibraryCategory
	SearchQuery     string
	Items           []coresrv.OrgLibraryEntry
	SelectedKey     string
	LastVerifiedSHA string
	IntegrityError  string
	LastInserted    string
	Busy            bool
	StatusMsg       string
	StatusTone      components.Tone
}

// LibraryPanel implements the optional Org Component Library Browser:
// browse/search centrally versioned components, materials, and ASME/ISO templates
// from Collab Server with client-side SHA-256 verification and 1-click Undo-safe insert.
type LibraryPanel struct {
	ModalBase

	mu              sync.RWMutex
	categories      []LibraryCategoryTab
	activeCatIdx    int
	searchQuery     string
	items           []coresrv.OrgLibraryEntry
	selectedKey     string
	lastVerifiedSHA string
	integrityError  string
	lastInserted    string
	statusMsg       string
	statusTone      components.Tone

	scrollList widget.List
	itemList   widget.List
	edSearch   widget.Editor
	catClicks  []widget.Clickable
	btnRefresh widget.Clickable
	btnInsert  widget.Clickable
	rowClicks  map[string]*widget.Clickable
}

// NewLibraryPanel constructs the Org Component Library Browser panel/modal.
func NewLibraryPanel(hooks HostHooks) *LibraryPanel {
	cats := append([]LibraryCategoryTab(nil), hooks.LibraryCategories...)
	if len(cats) == 0 {
		cats = DefaultLibraryCategories()
	}
	p := &LibraryPanel{
		ModalBase:  ModalBase{hooks: hooks},
		categories: cats,
		catClicks:  make([]widget.Clickable, len(cats)),
		rowClicks:  make(map[string]*widget.Clickable),
	}
	p.scrollList.Axis = layout.Vertical
	p.itemList.Axis = layout.Vertical
	p.edSearch.SingleLine = true
	return p
}

// ID implements dock.Panel.
func (p *LibraryPanel) ID() dock.PanelID { return "enterprise_library" }

// Title implements dock.Panel.
func (p *LibraryPanel) Title() string { return "Org Library" }

func (p *LibraryPanel) headerTitle() string {
	if s := strings.TrimSpace(p.hooks.LibraryTitle); s != "" {
		return s
	}
	return "Org Component Library"
}

func libraryItemKey(e coresrv.OrgLibraryEntry) string {
	return string(e.Category) + "/" + e.Slug + "@" + e.Version
}

// SetSearchQuery updates the live search filter.
func (p *LibraryPanel) SetSearchQuery(q string) {
	p.mu.Lock()
	p.searchQuery = strings.TrimSpace(q)
	p.mu.Unlock()
}

// Snapshot returns a thread-safe copy of the library browser state.
func (p *LibraryPanel) Snapshot() LibrarySnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	items := make([]coresrv.OrgLibraryEntry, len(p.items))
	copy(items, p.items)
	var activeCat coresrv.LibraryCategory
	if p.activeCatIdx >= 0 && p.activeCatIdx < len(p.categories) {
		activeCat = p.categories[p.activeCatIdx].Category
	}
	return LibrarySnapshot{
		Connected:       p.hooks.connected(),
		ActiveCategory:  activeCat,
		SearchQuery:     p.searchQuery,
		Items:           items,
		SelectedKey:     p.selectedKey,
		LastVerifiedSHA: p.lastVerifiedSHA,
		IntegrityError:  p.integrityError,
		LastInserted:    p.lastInserted,
		Busy:            p.busy.Load(),
		StatusMsg:       p.statusMsg,
		StatusTone:      p.statusTone,
	}
}

// FilteredItems returns items matching the current search query.
func (p *LibraryPanel) FilteredItems() []coresrv.OrgLibraryEntry {
	snap := p.Snapshot()
	q := strings.ToLower(strings.TrimSpace(snap.SearchQuery))
	if q == "" {
		return snap.Items
	}
	out := make([]coresrv.OrgLibraryEntry, 0, len(snap.Items))
	for _, it := range snap.Items {
		if strings.Contains(strings.ToLower(it.Name), q) ||
			strings.Contains(strings.ToLower(it.Slug), q) ||
			strings.Contains(strings.ToLower(string(it.Category)), q) ||
			strings.Contains(strings.ToLower(it.Standard), q) {
			out = append(out, it)
		}
	}
	return out
}

func (p *LibraryPanel) setStatus(msg string, tone components.Tone) {
	p.mu.Lock()
	p.statusMsg = msg
	p.statusTone = tone
	p.mu.Unlock()
	p.hooks.markDirty()
}

// RefreshLibrary fetches versioned items from Collab Server for the selected category.
func (p *LibraryPanel) RefreshLibrary(ctx context.Context, cat coresrv.LibraryCategory) ([]coresrv.OrgLibraryEntry, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		p.setStatus("Collab Server not connected (Solo/Pro offline mode)", components.ToneNeutral)
		return nil, srvclient.ErrNotConnected
	}
	items, err := cli.ListOrgLibraryItems(ctx, cat)
	if err != nil {
		p.setStatus("Library refresh failed: "+err.Error(), components.ToneCritical)
		return nil, err
	}
	p.mu.Lock()
	p.items = items
	if len(items) > 0 {
		found := false
		for _, it := range items {
			if libraryItemKey(it) == p.selectedKey {
				found = true
				break
			}
		}
		if !found {
			p.selectedKey = libraryItemKey(items[0])
		}
	}
	p.statusMsg = fmt.Sprintf("Loaded %d org library item(s)", len(items))
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.markDirty()
	return items, nil
}

// FetchAndInsert downloads a pinned library item, verifies its SHA-256 digest client-side,
// and inserts it into the active project via HostHooks.InsertLibraryEntry.
func (p *LibraryPanel) FetchAndInsert(ctx context.Context, cat coresrv.LibraryCategory, slug, version string) (string, error) {
	cli := p.hooks.client()
	if cli == nil || !cli.Available() {
		return "", srvclient.ErrNotConnected
	}
	entry, err := cli.FetchOrgLibraryItem(ctx, cat, slug, version)
	if err != nil {
		p.mu.Lock()
		p.integrityError = err.Error()
		p.statusMsg = "SHA-256 fetch/verify rejected: " + err.Error()
		p.statusTone = components.ToneCritical
		p.mu.Unlock()
		p.hooks.markDirty()
		return "", err
	}
	if p.hooks.InsertLibraryEntry == nil {
		err := errors.New("enterprise: no library insert handler configured")
		p.setStatus(err.Error(), components.ToneCritical)
		return "", err
	}
	desc, err := p.hooks.InsertLibraryEntry(entry)
	if err != nil {
		p.setStatus("Insert failed: "+err.Error(), components.ToneCritical)
		return "", err
	}
	p.mu.Lock()
	p.lastVerifiedSHA = entry.SHA256
	p.integrityError = ""
	p.lastInserted = desc
	p.statusMsg = fmt.Sprintf("SHA-256 verified & inserted: %s (Undo-safe)", desc)
	p.statusTone = components.ToneNominal
	p.mu.Unlock()
	p.hooks.logf("ORGLIB", "%s (sha256 %.16s)", desc, entry.SHA256)
	p.hooks.toast(appbase.ToastSuccess, desc, 3*time.Second)
	p.hooks.markDirty()
	return desc, nil
}

// LayoutModal renders the floating modal when open.
func (p *LibraryPanel) LayoutModal(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	return LayoutModalShell(
		gtx, th, &p.open, &p.backdropClk, &p.cardClk, &p.closeClk,
		p.headerTitle(),
		unit.Dp(760), unit.Dp(600),
		func(gtx layout.Context) layout.Dimensions {
			return p.layoutContent(gtx, th)
		},
	)
}

// Layout implements dock.Panel.
func (p *LibraryPanel) Layout(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	if th == nil {
		return layout.Dimensions{}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return components.DockHeader(gtx, th, p.headerTitle(), func(gtx layout.Context) layout.Dimensions {
				return components.ToolButton(gtx, th, &p.btnRefresh, "Refresh", false, func() {
					p.mu.RLock()
					var cat coresrv.LibraryCategory
					if p.activeCatIdx >= 0 && p.activeCatIdx < len(p.categories) {
						cat = p.categories[p.activeCatIdx].Category
					}
					p.mu.RUnlock()
					p.runAsync(func(ctx context.Context) { _, _ = p.RefreshLibrary(ctx, cat) })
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

func (p *LibraryPanel) layoutContent(gtx layout.Context, th *theme.Theme) layout.Dimensions {
	snap := p.Snapshot()
	if !snap.Connected {
		return LayoutOfflineCard(
			gtx, th,
			"Optional "+p.headerTitle()+" Not Connected",
			"Connect to an Enterprise Collab Server (-server http://host:port) to browse SHA-256 verified company components, materials, and ASME Y14.5 / ISO 128 templates. Local Solo and Pro libraries remain 100% available.",
		)
	}

	if q := strings.TrimSpace(p.edSearch.Text()); q != snap.SearchQuery {
		p.SetSearchQuery(q)
	}
	filtered := p.FilteredItems()
	var selectedItem *coresrv.OrgLibraryEntry
	for i := range filtered {
		if libraryItemKey(filtered[i]) == snap.SelectedKey {
			selectedItem = &filtered[i]
			break
		}
	}
	if selectedItem == nil && len(filtered) > 0 {
		selectedItem = &filtered[0]
	}

	clicks := make([]*widget.Clickable, len(p.categories))
	labels := make([]string, len(p.categories))
	active := make([]bool, len(p.categories))
	p.mu.RLock()
	curIdx := p.activeCatIdx
	p.mu.RUnlock()
	for i, c := range p.categories {
		clicks[i] = &p.catClicks[i]
		labels[i] = c.Label
		active[i] = i == curIdx
	}

	searchHint := strings.TrimSpace(p.hooks.LibrarySearchPlaceholder)
	if searchHint == "" {
		searchHint = "Search components, materials, templates..."
	}

	rows := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return LayoutStatusBanner(gtx, th, snap.StatusMsg, snap.StatusTone)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.SegmentedStrip(gtx, th, clicks, labels, active, gtx.Dp(unit.Dp(26)), func(idx int) {
				p.mu.Lock()
				p.activeCatIdx = idx
				cat := p.categories[idx].Category
				p.mu.Unlock()
				p.runAsync(func(ctx context.Context) { _, _ = p.RefreshLibrary(ctx, cat) })
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.TextInput(gtx, th, &p.edSearch, searchHint)
		},
		func(gtx layout.Context) layout.Dimensions {
			return components.PropCategoryHeader(gtx, th, nil, fmt.Sprintf("Versioned Org Catalog (%d)", len(filtered)), true, nil)
		},
		func(gtx layout.Context) layout.Dimensions {
			if len(filtered) == 0 {
				lbl := components.Label(th, "No matching library entries. Click Refresh or clear your search filter.")
				lbl.TextSize = unit.Sp(12)
				lbl.Color = th.Pal.TextMuted
				return lbl.Layout(gtx, th)
			}
			cgtx := gtx
			cgtx.Constraints.Max.Y = gtx.Dp(unit.Dp(200))
			return p.itemList.Layout(cgtx, len(filtered), func(gtx layout.Context, idx int) layout.Dimensions {
				it := filtered[idx]
				keyStr := libraryItemKey(it)
				clk := p.rowClicks[keyStr]
				if clk == nil {
					clk = new(widget.Clickable)
					p.rowClicks[keyStr] = clk
				}
				if clk.Clicked(gtx) {
					p.mu.Lock()
					p.selectedKey = keyStr
					p.mu.Unlock()
				}
				isSel := selectedItem != nil && libraryItemKey(*selectedItem) == keyStr
				return components.SelectableListRow(gtx, th, clk, components.SelectableListRowOpts{
					Selected: isSel,
					HeightDp: unit.Dp(28),
				}, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := components.Label(th, fmt.Sprintf("%s  v%s", it.Name, it.Version))
							lbl.TextSize = unit.Sp(12)
							return lbl.Layout(gtx, th)
						}),
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return components.Badge(gtx, th, strings.ToUpper(string(it.Category)), components.ToneAccent)
						}),
					)
				})
			})
		},
		func(gtx layout.Context) layout.Dimensions {
			if selectedItem == nil {
				return layout.Dimensions{}
			}
			sel := *selectedItem
			return components.TonalCard(gtx, th, layout.UniformInset(unit.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Selected Item", fmt.Sprintf("%s (%s@%s)", sel.Name, sel.Slug, sel.Version), false)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "SHA-256 Digest", shortHex24(sel.SHA256), true)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return components.PropRowText(gtx, th, "Published By", sel.PublishedBy, false)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if snap.IntegrityError != "" {
									return components.Badge(gtx, th, "SHA-256 MISMATCH", components.ToneCritical)
								}
								if snap.LastVerifiedSHA != "" && snap.LastVerifiedSHA == sel.SHA256 {
									return components.Badge(gtx, th, "SHA-256 VERIFIED", components.ToneNominal)
								}
								return components.Badge(gtx, th, "VERIFY ON INSERT", components.ToneNeutral)
							}),
							layout.Flexed(1, layout.Spacer{}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return components.ToolButton(gtx, th, &p.btnInsert, "Insert into Project (Undo-Safe)", true, func() {
									p.runAsync(func(ctx context.Context) {
										_, _ = p.FetchAndInsert(ctx, sel.Category, sel.Slug, sel.Version)
									})
								})
							}),
						)
					}),
				)
			})
		},
	}

	return p.scrollList.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, rows[i])
	})
}
