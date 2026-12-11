# Gongjang Core Agent Entrypoint

`github.com/Ingeniumware/gongjang-core` is the domain-agnostic industrial CAD/CAE core engine and multi-app launcher (`cmd/gongjang`, `pkg/bus`, `pkg/launcher`, `pkg/mechatronics`, `pkg/controller`, Go + Gio + Hardware Vulkan 4× MSAA + ASME Y14.5 HLR blueprints + pure-Go ResNet-MLP + encrypted vaults). See `docs/ARCHITECTURE_CORE_BUS.md` for the 3-binary launcher & instant cross-app Unix IPC bus spec.

## Rules
- **Zero domain leakage**: Never import aircraft, rocket, automotive, or other vertical-domain models into `gongjang-core`. Keep all packages generic and composable.
- **Nix devShell only**: Run all Go and GLSL commands inside `nix develop --command ...`.
- **Headless isolation**: Only `pkg/ui/...` and `cmd/...` may import `gioui.org/...`.
- **Verification**: Always run `nix develop --command go vet ./...` and `nix develop --command go test -race -count=1 ./...` before committing.
