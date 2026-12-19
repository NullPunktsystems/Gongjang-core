{
  description = "Aperture — Industrial Aerospace Engineering IDE, Parametric CAD, Multi-Fidelity Aero & 6-DOF Simulator";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs { inherit system; };
        isLinux = pkgs.stdenv.hostPlatform.isLinux;

        linuxGuiLibs = with pkgs; [
          wayland
          wayland-protocols
          libxkbcommon
          vulkan-loader
          vulkan-headers
          libGL
          libX11
          libxcb
          libXcursor
          libXfixes
          libXi
          fontconfig
          freetype
        ];
      in {
        devShells.default = pkgs.mkShell {
          name = "aperture-dev";

          nativeBuildInputs = with pkgs; [
            go
            pkg-config
            golangci-lint
            gopls
            glslang
            git
            lean4
          ];

          buildInputs = pkgs.lib.optionals isLinux linuxGuiLibs;

          LD_LIBRARY_PATH = pkgs.lib.optionalString isLinux (pkgs.lib.makeLibraryPath linuxGuiLibs);

          shellHook = ''
            export APERTURE_DEV=1
            if [ -d "$PWD/.githooks" ] && command -v git >/dev/null 2>&1; then
              git config core.hooksPath .githooks 2>/dev/null || true
            fi
            mkdir -p "$PWD/.nix-bin"
            cat > "$PWD/.nix-bin/go" <<'LINEGUARD_EOF'
            #!/usr/bin/env bash
            set -euo pipefail
            REAL_GO="${pkgs.go}/bin/go"
            case "''${1:-}" in
              build|install)
                if [ "''${NULLPUNKT_LINEGUARD_ACTIVE:-0}" != "1" ]; then
                  root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
                  if ! (
                    cd "$root"
                    find . \
                      \( -name .git -o -name .worktrees -o -name vendor -o -name node_modules -o -name dist -o -name build -o -name .cache -o -name .unslop-anything -o -name third_party -o -name testdata -o -name .nix-bin \) -prune \
                      -o -type f \
                      \( -name '*.go' -o -name '*.ts' -o -name '*.tsx' -o -name '*.js' -o -name '*.jsx' -o -name '*.css' -o -name '*.frag' -o -name '*.vert' -o -name '*.comp' -o -name '*.glsl' -o -name '*.py' -o -name '*.c' -o -name '*.h' -o -name '*.sh' -o -name '*.nix' \) \
                      ! -name '*_generated.go' ! -name '*.pb.go' ! -name '*_string.go' \
                      -print0 | xargs -0 -r awk '
                        FNR == 1001 {
                          f = FILENAME
                          sub(/^\.\//, "", f)
                          printf "%s:1001: exceeds max 1000 lines\n", f > "/dev/stderr"
                          fail = 1
                        }
                        END { exit fail }
                      '
                  ); then
                    exit 1
                  fi
                fi
                if [ "''${NULLPUNKT_ALLOW_UNSTAMPED_BUILD:-0}" != "1" ]; then
                  has_ts=0
                  for arg in "$@"; do
                    case "$arg" in
                      *Gongjang-core/pkg/license.BuildTimestamp=[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]*)
                        has_ts=1
                        ;;
                    esac
                  done
                  if [ "$has_ts" != "1" ]; then
                    echo "FAIL: refusing to build without burned-in license.BuildTimestamp (RFC3339 UTC)!" >&2
                    echo "  Pass: -ldflags \"\$NULLPUNKT_BUILD_LDFLAGS\"" >&2
                    exit 1
                  fi
                fi
                ;;
            esac
            export NULLPUNKT_LINEGUARD_ACTIVE=1
            exec "$REAL_GO" "$@"
            LINEGUARD_EOF
            chmod +x "$PWD/.nix-bin/go"
            cat > "$PWD/.nix-bin/syubil" <<'SYUBIL_EOF'
            #!/usr/bin/env bash
            set -euo pipefail
            if [ -n "''${NP_SYUBIL_BIN:-}" ] && [ -x "$NP_SYUBIL_BIN" ]; then
              exec "$NP_SYUBIL_BIN" "$@"
            fi
            for cand in /nix/store/*-syubil-*/bin/syubil; do
              if [ -x "$cand" ]; then
                exec "$cand" "$@"
              fi
            done
            root="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
            syubil_dir=""
            for anc in "$(dirname "$root")" "$(dirname "$(dirname "$root")")" "$(dirname "$(dirname "$(dirname "$root")")")"; do
              if [ -d "$anc/syubil/cmd/syubil" ]; then
                syubil_dir="$anc/syubil"
                break
              fi
            done
            if [ -z "$syubil_dir" ]; then
              echo "FAIL: syubil not found (set NP_SYUBIL_BIN or clone sibling ../syubil)" >&2
              exit 1
            fi
            sha="$(git -C "$syubil_dir" rev-parse --short=12 HEAD 2>/dev/null || echo local)"
            cache_dir="''${HOME}/.cache/nullpunkt"
            cache_bin="$cache_dir/syubil-$sha"
            if [ ! -x "$cache_bin" ]; then
              mkdir -p "$cache_dir"
              tmp_bin="$cache_bin.tmp.$$"
              if ! (cd "$syubil_dir" && CGO_ENABLED=0 "${pkgs.go}/bin/go" build -trimpath -o "$tmp_bin" ./cmd/syubil); then
                rm -f "$tmp_bin"
                exit 1
              fi
              chmod +x "$tmp_bin"
              mv -f "$tmp_bin" "$cache_bin"
            fi
            exec "$cache_bin" "$@"
            SYUBIL_EOF
            chmod +x "$PWD/.nix-bin/syubil"
            export PATH="$PWD/.nix-bin:$PATH"
            export NULLPUNKT_BUILD_TIMESTAMP="''${NULLPUNKT_BUILD_TIMESTAMP:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
            export NULLPUNKT_BUILD_LDFLAGS="-X github.com/NullPunktsystems/Gongjang-core/pkg/license.BuildTimestamp=$NULLPUNKT_BUILD_TIMESTAMP"
          '';
        };
      });
}
