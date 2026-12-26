{
  description = "facet: pages of keys on a Stream Deck, in the colors of the desktop";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      forAllSystems =
        f:
        lib.genAttrs [
          "x86_64-linux"
          "aarch64-linux"
        ] (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: {
        default = pkgs.callPackage ./nix/package.nix { };
        vencord = pkgs.callPackage ./nix/vencord.nix { };
      });

      homeManagerModules.default = import ./nix/hm-module.nix self;
      nixosModules.default = import ./nix/nixos-module.nix;

      # The built program on a fake deck that the kernel takes for a real one.
      checks = lib.genAttrs [ "x86_64-linux" ] (system: {
        deck = import ./nix/vm-test.nix {
          pkgs = nixpkgs.legacyPackages.${system};
          facet = self.packages.${system}.default;
        };
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go_latest
            gopls
            golangci-lint
            govulncheck
            nixfmt
            statix
            deadnix
            typos
            actionlint
            zizmor
          ];
          # Use the Go from Nix; never download another toolchain.
          shellHook = "export GOTOOLCHAIN=local";
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
