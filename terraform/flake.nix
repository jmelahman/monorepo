# Tools for the OpenTofu configs under terraform/. Loaded on `cd` by direnv
# (see .envrc), or by hand with `nix develop ./terraform`.
{
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShellNoCC {
          packages = [
            pkgs.opentofu
            # r2-credentials.sh: `cf` mints the state bucket's keys, jq reshapes them.
            pkgs.cf
            pkgs.jq
          ];
        };
      });
    };
}
