# Gongjang Core Agent Entrypoint

`github.com/Ingeniumware/gongjang-core` is the domain-agnostic industrial CAD/CAE core engine extracted from Aperture (Go + Gio + Hardware Vulkan 4× MSAA + ASME Y14.5 HLR blueprints + pure-Go ResNet-MLP + encrypted vaults).

## Rules
- **Zero domain leakage**: Never import aircraft, rocket, automotive, or other vertical-domain models into `gongjang-core`. Keep all packages generic and composable.
- **Nix devShell only**: Run all Go and GLSL commands inside `nix develop --command ...`.
- **Headless isolation**: Only `pkg/ui/...` and `cmd/...` may import `gioui.org/...`.
- **Verification**: Always run `nix develop --command go vet ./...` and `nix develop --command go test -race -count=1 ./...` before committing.
