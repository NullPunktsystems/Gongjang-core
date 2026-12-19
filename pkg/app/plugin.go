package app

import (
	"image"
	"image/color"

	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/vector"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ext"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/gpuvk"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/scene"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

// TabKind identifies how the Gongjang Core Shell renders a workspace tab.
type TabKind uint8

const (
	TabViewport3D TabKind = iota // Managed Hardware Vulkan 4x MSAA 3D viewport
	TabBlueprint                 // Managed ASME Y14.5 / ISO 128 Blueprint Studio viewer
	TabCustom                    // Plugin-rendered engineering canvas (Aero, Stealth, Sim, Optimize, etc.)
)

// AppManifest describes an industrial engineering application hosted by Gongjang Core.
type AppManifest struct {
	ID             string
	Name           string
	DisplayTitle   string
	Version        string
	CoreAPIVersion int    // Must match ext.APIVersion (defaults to ext.APIVersion if 0 in dev)
	FileExtension  string // e.g., ".aperture", ".cnc", ".rocket"
	DefaultWidth   int
	DefaultHeight  int
	DefaultDark    bool
	ShowLeftDock   bool
	ShowRightDock  bool
	ShowBottomDock bool
}

// TabSpec declares a single top-level workspace tab rendered in Core's unified tab strip.
type TabSpec struct {
	ID     string
	Label  string
	Kind   TabKind
	Render func(gtx layout.Context, th *theme.Theme) layout.Dimensions
}

// StatusBarSnapshot provides live telemetry rendered in Core's bottom 24dp machined strip.
type StatusBarSnapshot struct {
	ProjectLabel  string
	StatusBadge   string // e.g., "BUILDABLE", "READY", "WARNING"
	StatusOK      bool
	HintText      string
	UnitsLabel    string
	SyncLabel     string
	ExtraStatus   string
	AccentColor   color.NRGBA
}

// LaunchOptions configures the Gongjang Core application host.
type LaunchOptions struct {
	InitialTab string
	DarkTheme  *bool
	Headless   bool
}

// IndustryPlugin is the single contract implemented by every vertical industrial
// application built on Gongjang Core (aerospace, robotics, CNC, automotive, naval).
// Core owns the 4-zone industrial chrome, Hardware Vulkan 4x MSAA 3D viewport,
// orbit/pick controls, SHADED|EDGES|WIRE switch, Blueprint Studio, theme engine,
// and status bar so every app shares one unmistakable industrial look and feel.
type IndustryPlugin interface {
	Manifest() AppManifest
	Tabs() []TabSpec

	// RegisterExtensions attaches menus, renderers, physics solvers, exporters,
	// and backend-agnostic GongjangPanel UI panels to Core's explicit Extension Points.
	RegisterExtensions(reg *ext.Registry) error

	// 3D Scene & Camera state rendered by Core's Hardware Vulkan 4x MSAA viewport.
	Scene() *scene.Scene
	Camera() *camera.State
	ViewportShading() gpuvk.ViewportShadingMode
	SetViewportShading(mode gpuvk.ViewportShadingMode)

	// Dock zone renderers (called inside Core's machined 4-zone shell).
	RenderExplorer(gtx layout.Context, th *theme.Theme) layout.Dimensions
	RenderInspector(gtx layout.Context, th *theme.Theme) layout.Dimensions
	RenderBottomDock(gtx layout.Context, th *theme.Theme) layout.Dimensions
	RenderViewportBarExtra(gtx layout.Context, th *theme.Theme) layout.Dimensions
	RenderOverlay(gtx layout.Context, th *theme.Theme) (bool, layout.Dimensions)

	// Blueprints & live status strip telemetry.
	BlueprintSheets() []*vector.SheetDocument
	StatusBar() StatusBarSnapshot

	// Lifecycle hooks invoked by Core's event loop.
	OnTick(dt float64)
	OnPick(compID, panelID uint32)
	OnKey(name key.Name, mods key.Modifiers)
}

// BasePlugin provides sensible zero-boilerplate defaults that any IndustryPlugin
// can embed and selectively override.
type BasePlugin struct {
	Cam         camera.State
	ShadingMode gpuvk.ViewportShadingMode
}

func (b *BasePlugin) Camera() *camera.State {
	if b.Cam.Distance <= 0 {
		b.Cam = camera.DefaultIso()
	}
	return &b.Cam
}

func (b *BasePlugin) ViewportShading() gpuvk.ViewportShadingMode {
	return b.ShadingMode
}

func (b *BasePlugin) SetViewportShading(mode gpuvk.ViewportShadingMode) {
	b.ShadingMode = mode
}

func (b *BasePlugin) RenderExplorer(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}

func (b *BasePlugin) RenderInspector(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}

func (b *BasePlugin) RenderBottomDock(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Min.X, 0)}
}

func (b *BasePlugin) RenderViewportBarExtra(gtx layout.Context, _ *theme.Theme) layout.Dimensions {
	return layout.Dimensions{}
}

func (b *BasePlugin) RenderOverlay(_ layout.Context, _ *theme.Theme) (bool, layout.Dimensions) {
	return false, layout.Dimensions{}
}

func (b *BasePlugin) RegisterExtensions(_ *ext.Registry) error { return nil }
func (b *BasePlugin) BlueprintSheets() []*vector.SheetDocument { return nil }
func (b *BasePlugin) OnTick(_ float64)                         {}
func (b *BasePlugin) OnPick(_, _ uint32)                       {}
func (b *BasePlugin) OnKey(_ key.Name, _ key.Modifiers)        {}
