# Building an Industrial CAD App on Gongjang Core

Gongjang Core separates the reusable native desktop engine (Go + Gio + Hardware Vulkan 4× MSAA + ASME Y14.5 HLR + ResNet-MLP + AES-256-GCM vaults) from domain engineering code behind versioned Go interfaces.

## 1. Core API Versioning (`ext.APIVersion`)

Every plugin declares `CoreAPIVersion` in its `AppManifest`. When Core checks a plugin at startup (`app.NewHost` / `app.Run` / `ext.ValidateAPIVersion`), mismatched API versions fail fast with `ext.ErrIncompatibleAPIVersion`.

```go
func (p *MyPlugin) Manifest() app.AppManifest {
    return app.AppManifest{
        ID:             "rocket-studio",
        Name:           "Rocket Studio",
        CoreAPIVersion: ext.APIVersion, // enforced at startup
        FileExtension:  ".rocket",
        DefaultDark:    true,
        ShowRightDock:  true,
    }
}
```

## 2. Five Explicit Extension Points (`pkg/ext`)

Instead of exposing backend internals, plugins register capabilities through five explicit extension points on `host.Extensions()`:

- `RegisterMenu(ext.MenuExtension)` — menu bar commands and shortcuts
- `RegisterRenderer(ext.RendererExtension)` — custom 3D visualization passes
- `RegisterPhysicsSolver(ext.PhysicsSolver)` — domain physics / FEA / CFD / thermal kernels
- `RegisterExporter(ext.Exporter)` — STEP AP242, IGES, DXF, SVG, PDF/A, or TDP ZIP exporters
- `RegisterUIPanel(ext.GongjangPanel)` — backend-agnostic declarative UI panels rendered by Core's machined Gio chrome

## 3. Writing a Backend-Agnostic Panel (`ext.GongjangPanel`)

Plugins never need to import `gioui.org` to draw inspector controls:

```go
type NozzlePanel struct{ throatMM float64; onRebuild func() }

func (p *NozzlePanel) ID() string          { return "nozzle_geom" }
func (p *NozzlePanel) Title() string       { return "NOZZLE GEOMETRY" }
func (p *NozzlePanel) Zone() ext.PanelZone { return ext.ZoneInspector }
func (p *NozzlePanel) Build(b ext.PanelBuilder) {
    b.Section("BELL NOZZLE")
    b.Metric("STATUS", "NOMINAL", true)
    b.Slider("throat", "Throat Diameter", p.throatMM, 40, 400, "mm", func(v float64) {
        p.throatMM = v
        p.onRebuild()
    })
}
```

## 4. Golden Integration Testing

Every commit to `gongjang-core` runs `go test -race ./...` (including `internal/archcheck`, headless Vulkan rendering, ASME Y14.5 HLR blueprints, and `ext` contract tests) plus downstream golden validation against Aperture to catch breaking API changes before tagging a release.
