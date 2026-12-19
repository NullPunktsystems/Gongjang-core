# Gongjang Core Agent Entrypoint

`github.com/NullPunktsystems/Gongjang-core` is the domain-agnostic industrial CAD/CAE core engine and multi-app launcher (`cmd/gongjang`, `pkg/appmesh`, `pkg/bus`, `pkg/launcher`, `pkg/hwproto`, `pkg/mechatronics`, `pkg/controller`, Go + Gio + Hardware Vulkan 4x MSAA + ASME Y14.5 HLR blueprints + pure-Go ResNet-MLP + encrypted vaults). See `docs/ARCHITECTURE_CORE_BUS.md` for the launcher and cross-app Unix IPC bus spec.

## Zero-Context Skills Index

Skills live in the standalone `NullPunktsystems/Docs` repository (`/mnt/bigdrive/Projects/Docs`):

| Skill | Read When Working On |
| :--- | :--- |
| [gongjang-core-overview/SKILL.md](/mnt/bigdrive/Projects/Docs/core/gongjang-core-overview/SKILL.md) | Package map, `ext.Registry` and `app.IndustryPlugin` contracts, `archcheck` invariants, release workflow |
| [gongjang-core-appmesh/SKILL.md](/mnt/bigdrive/Projects/Docs/core/gongjang-core-appmesh/SKILL.md) | Zero-daemon Unix-socket mesh (`pkg/appmesh`, `pkg/bus`), auto-failover broker, manifests, menu contributions |
| [gongjang-core-hwproto-mechatronics/SKILL.md](/mnt/bigdrive/Projects/Docs/core/gongjang-core-hwproto-mechatronics/SKILL.md) | Real wire protocols, C99 HAL codegen, `.np-board` contracts, frames, fasteners, joints, 38 open-data parts, controller runtime |
| [gongjang-core-ui-render/SKILL.md](/mnt/bigdrive/Projects/Docs/core/gongjang-core-ui-render/SKILL.md) | Hardware Vulkan 4x MSAA PBR + CAD edges, `swrast`, Precision Dark & Technical Daylight Gio themes, 4-zone dock, UI schemas |

## Rules
- **Zero domain leakage**: Never import aircraft, rocket, automotive, or other vertical-domain models into `gongjang-core`. Keep all packages generic and composable.
- **Nix devShell only**: Run all Go and GLSL commands inside `nix develop --command ...`.
- **Headless isolation**: Only `pkg/ui/...`, `pkg/app`, and `cmd/...` may import `gioui.org/...`.
- **Verification (Mandatory Syubil v0.7.0 Gate)**: Always run `nix develop --command ./scripts/np-vv verify` (covering fail-closed Syubil `check ./...` with `syubil.toml` + `.syubil-baseline.json`, `go vet`, `go test -race -count=1 ./...`, `internal/archcheck`, `detect.js`, Lean 4, oracles, and ELF hygiene) before committing. `pre-commit` runs fail-closed `syubil diff --base HEAD`, and `pre-push` requires `"syubil": "PASS"` in `.git/np-vv-stamps/<HEAD>.json`. `nix develop` exposes `.nix-bin/syubil` on `$PATH` (resolving `$NP_SYUBIL_BIN`, `/nix/store/*-syubil-*/bin/syubil`, or sibling `../syubil` cached under `~/.cache/nullpunkt/syubil-<sha>`).
- **Zero-Wait Continuous PR Mode**: Never push directly to `main`, never run `gh pr merge`, and never run blocking `./scripts/np-vv pr wait` or `pr wait --sync`. Open feature PRs with `nix develop --command ./scripts/np-vv pr` (without `--wait`), keep committing and pushing follow-up work to open feature PR branches, and let downstream repos pin to the pushed PR commit SHA (`0` local `replace` directives) until the human batch-merges PRs.
- **Skill maintenance**: Update the matching skill under `/mnt/bigdrive/Projects/Docs/core/` whenever packages, plugin contracts, protocols, or invariants change.
- **Internal AI (Aero) & Automated Benchmarks**: All AI training scripts (`Docs/ai/training/`), unified Aero checkpoints (`Docs/ai/models/`), and automated pure-Go benchmark & SVG scorecard tools (`Docs/ai/benchmarks/`) live in `/mnt/bigdrive/Projects/Docs/ai/`. After changing `pkg/neural` or retraining Aero, always run `cd /mnt/bigdrive/Projects/Docs && nix develop --command python3 ai/benchmarks/run_ai_benchmarks.py --record --label "<version>"` and inspect the generated SVGs before committing.
