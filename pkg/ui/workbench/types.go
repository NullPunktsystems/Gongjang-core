// Package workbench provides a pure-core, domain-agnostic declarative desktop
// IDE workbench shell for Gio applications (menu bar, workspace tab strip,
// resizable Left/Right/Bottom docks around a central canvas, responsive status
// bar, and canonical 3-layer overlay/modal z-ordering).
package workbench

import (
	"image"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

const (
	// MenuBarHeightDp is the canonical top menu bar height.
	MenuBarHeightDp = components.MenuBarHeightDp
	// TabStripHeightDp is the canonical workspace tab strip height (10dp top + 34dp pill + 10dp bottom)
	// so the floating workspace pill sits at the exact same Y (menuBarH + 10dp) in both floating and non-floating modes.
	TabStripHeightDp = unit.Dp(54)
	// StatusBarHeightDp is the canonical bottom status bar height.
	StatusBarHeightDp = unit.Dp(24)
	// MicroStatusBarHeightDp is the compact borderless status strip height in FloatingOverlay mode.
	MicroStatusBarHeightDp = unit.Dp(22)

	// DefaultMinCenterWidthDp is the default minimum horizontal width preserved
	// for the central canvas so side docks never crush the viewport.
	DefaultMinCenterWidthDp = 320
	// DefaultMinCenterHeightDp is the default minimum vertical height preserved
	// for the central canvas so the bottom dock never crushes the viewport.
	DefaultMinCenterHeightDp = 180

	// StatusCompactWidthDp is the window width threshold (dp) below which
	// status cells shorten to ShortLabel and drop Priority > 1 items.
	StatusCompactWidthDp = 1440
	// StatusNarrowWidthDp is the window width threshold (dp) below which
	// status cells drop Priority > 0 items and tabs prefer ShortLabel.
	StatusNarrowWidthDp = 1100
)

// SlotFunc renders a pluggable workbench region or overlay.
type SlotFunc func(gtx layout.Context, th *theme.Theme) layout.Dimensions

// DockSpec configures a single resizable dock region (Left, Right, or Bottom).
type DockSpec struct {
	DefaultDp int
	MinDp     int
	MaxDp     int
	Open      bool
}

// ShellConfig configures the persistent geometry and defaults of a Shell.
type ShellConfig struct {
	Left              DockSpec
	Right             DockSpec
	Bottom            DockSpec
	MinCenterWidthDp  int
	MinCenterHeightDp int
	OnMenuStateChange func(openIdx int)
}

// MenuItemSpec declares one row inside a top-level menu dropdown.
type MenuItemSpec struct {
	Label     string
	Shortcut  string
	Disabled  bool
	Separator bool
	IsHeader  bool
	Checked   bool
	Submenu   []MenuItemSpec
	OnClick   func()
}

// MenuSpec declares one top-level menu bar entry and its dropdown content.
type MenuSpec struct {
	Label          string
	WidthDp        int
	Items          []MenuItemSpec
	CustomDropdown func(gtx layout.Context, th *theme.Theme, close func()) layout.Dimensions
}

// TabSpec declares one workspace tab in the 30dp tab strip.
type TabSpec struct {
	ID         string
	Label      string
	ShortLabel string
	Disabled   bool
}

// HeaderActionSpec declares one progressive-compression action widget placed
// on the right side of the workspace tab strip. Lower Priority values survive
// longer at narrow widths (0 = highest priority).
type HeaderActionSpec struct {
	Priority   int
	MinWidthDp int
	Widget     SlotFunc
}

// StatusItem declares one cell in the responsive bottom status bar.
// Priority 0 is always retained (unless MinWidthDp is unmet); Priority 1 drops
// below StatusNarrowWidthDp (1100dp); Priority 2+ drops below
// StatusCompactWidthDp (1440dp).
type StatusItem struct {
	Label      string
	ShortLabel string
	Priority   int
	MinWidthDp int
	AlignRight bool
	Tone       components.Tone
	OnClick    func()
}

// ResolvedStatusItem is a status item after responsive width filtering and
// label shortening have been applied for a given window width.
type ResolvedStatusItem struct {
	Index      int
	Text       string
	AlignRight bool
	Tone       components.Tone
	OnClick    func()
}

// Frame supplies the declarative per-frame contents and callbacks for Shell.Layout.
type Frame struct {
	Menus               []MenuSpec
	AppIcon             func(gtx layout.Context, sizePx int) layout.Dimensions // Optional 16dp app icon rendered to the left of File in the top menu bar.
	Tabs                []TabSpec
	ActiveTab     int
	OnSelectTab   func(idx int)
	HeaderActions []HeaderActionSpec
	HeaderRight   SlotFunc
	Left          SlotFunc
	Right         SlotFunc
	Bottom        SlotFunc
	Center        SlotFunc
	StatusItems   []StatusItem
	Popover          SlotFunc
	Modal            SlotFunc
	FloatingOverlay         bool                                                                            // When true, Center renders full-bleed edge-to-edge behind floating glass docks & pills.
	BackdropProvider        func() (paint.ImageOp, image.Point)                                             // Called AFTER Center lays out so overlays get live same-frame blurred 3D backdrop.
	BackdropRGBAProvider    func() (*image.RGBA, uint64, image.Point)                                       // Optional RGBA+version provider for Snell's Law LiquidLens optics (0ms idle cache hit).
	BackdropSourcesProvider func() (sharp *image.RGBA, frosted *image.RGBA, version uint64, fullSize image.Point) // Optional dual sharp+frosted RGBA provider: sharp bends cleanly in Clear pills, frosted shines through Regular sheets.
	TopLeftSlot      SlotFunc                            // Optional floating pill anchored top-left over viewport (12dp inset).
	TopRightSlot     SlotFunc                            // Optional floating pill anchored top-right over viewport (12dp inset).
	LeftRailSlot        SlotFunc                            // Optional sleek 42dp vertical floating tool rail pill (12dp from left).
	BottomLeftSlot      SlotFunc                            // Optional bottom-left floating HUD pill anchored at the exact same bottomY and 34dp height.
	BottomCenterSlot    SlotFunc                            // Optional primary floating bottom HUD pill anchored above micro status strip.
	BottomSecondarySlot SlotFunc                            // Optional secondary floating bottom HUD pill grouped beside BottomCenterSlot (separate capsule).
}

// LayoutMetrics captures the pixel bounds and overlay stack state produced by
// the most recent Shell.Layout call.
type LayoutMetrics struct {
	Window           image.Point
	MenuBar          image.Rectangle
	TabStrip         image.Rectangle
	LeftDock         image.Rectangle
	Center           image.Rectangle
	RightDock        image.Rectangle
	BottomDock       image.Rectangle
	StatusBar        image.Rectangle
	MenuDropdownOpen bool
	PopoverRendered  bool
	ModalRendered    bool
	LayerOrder       []string
}
