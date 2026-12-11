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
          ];

          buildInputs = pkgs.lib.optionals isLinux linuxGuiLibs;

          LD_LIBRARY_PATH = pkgs.lib.optionalString isLinux (pkgs.lib.makeLibraryPath linuxGuiLibs);

          shellHook = ''
            export APERTURE_DEV=1
          '';
        };
      });
}
