# Gongjang Core

**Domain-agnostic Go + Gio + Hardware Vulkan 4× MSAA engine and starter template for industrial CAD, simulation, and ASME Y14.5 blueprint applications.**

*Gongjang (`공장`, Korean for "factory") extracts the reusable native desktop, 3D rendering, technical drafting, neural surrogate, and encrypted-vault foundation originally built for Aperture — with zero aircraft-specific code.*

## Included Packages

| Area | Packages | Capabilities |
| :--- | :--- | :--- |
| **3D Vulkan & Rendering** | `pkg/render/{gpuvk,scene,swrast,camera,colormap,pick}`, `pkg/livery` | Hardware Vulkan 4× MSAA PBR, `SHADED \| EDGES \| WIRE` CAD mode (`>= 28°` topological hard edges + grazing silhouettes), staggered dual-bevel panel-gap normal maps, 512×512 per-fragment GPU decals, GPU path tracer, CPU fallback rasterizer, ray picking, colormaps, and CAD solid primitives |
| **Plugin Host & MCP Core** | `pkg/app`, `pkg/mcpcore` | Unified `IndustryPlugin` contract + `app.Run(plugin, opts)` 4-zone desktop IDE host (top tab bar, Explorer, Vulkan 4× MSAA 3D viewport with `SHADED \| EDGES \| WIRE` + orbit/pan/zoom, Inspector, Console, ASME Y14.5 Blueprint Studio, status bar), `app.RenderHeadlessFrame`, and generic `mcpcore.Registry` |
| **Native Industrial UI** | `pkg/ui/{theme,components,dock,schema}` | Go + Gio machined non-SaaS widgets (`0–2dp` corners, `1px` hairlines), Precision Dark & Technical Daylight themes, 4-zone docking IDE layout, and declarative JSON UI schemas |
| **ASME Y14.5 / ISO 128 Blueprints** | `pkg/blueprint/{standards,vector,hlr,layout,flatpattern,tdp}`, `pkg/app` | 10× user-space lossless SVG (`viewBox="0 0 8410 5940"`), PDF/A-1b, DXF, GD&T Feature Control Frames, Datum triangles, phantom cutting-plane lines, 32×32 spatial-grid 3D-to-2D Möller-Trumbore HLR & planar `SliceMeshPlaneX`, sheet-metal flat patterns, and SHA-256-signed TDP ZIP archives |
| **Pure-Go Neural & Compute** | `pkg/neural`, `pkg/colab`, `pkg/compute` | Zero-alloc 4×-unrolled Pre-Norm ResNet-MLP deep ensembles (`~59 µs/eval`), analytical input backpropagation (`ForwardWithGrad`, `ScalarGrad`), Google Colab GPU runner wrapper, and local GPU probe |
| **Encrypted Vaults & PLM** | `pkg/vault`, `pkg/plm`, `pkg/materials`, `pkg/allowables` | Zero-knowledge AES-256-GCM vaults (`600,000` PBKDF2-HMAC-SHA512 iterations, HKDF-SHA512, power-of-two CSPRNG bucket padding), Linux off-heap `mlock` `SecretBuf` RAM guard, material allowables, and PLM/ECN tracking |
| **Math & Geometry** | `pkg/math3d`, `pkg/units`, `pkg/coord`, `pkg/geom/nurbs`, `pkg/plot` | Vectors/quaternions/AABB, SI/Aviation/Imperial unit conversion, coordinate transforms, NURBS curves/surfaces, and technical charts |

## Quick Start

```bash
git clone https://github.com/cinderflaer/gongjang-core.git
cd gongjang-core

# Enter Nix devShell (Go, Vulkan, GLSL, Wayland/X11)
nix develop

# Run the full race-checked test suite
go test -race -count=1 ./...

# Launch the native Vulkan + Gio Industrial CAD starter desktop app
go run ./cmd/gongjang-starter

# Or export an ASME Y14.5 3D-HLR SVG blueprint headlessly
go run ./cmd/gongjang-starter -export-svg sample_blueprint.svg
```

## Building a New App on Gongjang Core (Multi-Repo Workflow)

Use standard versioned Go modules in production and a local `go.work` file when editing `gongjang-core` alongside a domain app (rockets, robotics, vehicles, CNC, naval, or architecture):

```bash
# In your new domain app repo:
go mod init github.com/cinderflaer/my-cad-app
go get github.com/cinderflaer/gongjang-core@v0.1.0
```

For simultaneous local development across `gongjang-core` and your app without pushing tags on every edit:

```bash
# In your parent workspace directory (do not commit go.work):
go work init ./gongjang-core ./my-cad-app
```

When ready to release core improvements to downstream apps:

```bash
# In gongjang-core:
git tag v0.2.0 && git push origin v0.2.0

# In any downstream app:
go get github.com/cinderflaer/gongjang-core@v0.2.0 && go test -race ./...
```

## Architecture Invariants

`internal/archcheck/dag_test.go` enforces two strict rules on every test run:
1. **Strict DAG acyclicity** across all packages.
2. **Headless core isolation**: `gioui.org/*` may only be imported under `pkg/ui/...` and `cmd/...`, keeping every math, rendering, blueprint, neural, and vault package buildable with `CGO_ENABLED=0` (except Linux Vulkan CGO in `pkg/render/gpuvk`).
