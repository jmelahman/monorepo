{
  description = "NixOS configurations for my machines";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };
    zwift = {
      url = "github:netbrain/zwift";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      nixpkgs,
      home-manager,
      zwift,
      ...
    }:
    let
      # Each host is hosts/<name>/default.nix. `nixos-rebuild switch` builds
      # the entry matching the machine's hostname.
      mkHost =
        name:
        nixpkgs.lib.nixosSystem {
          modules = [
            ./hosts/${name}
            { networking.hostName = name; }
            # Options only; each host opts in via modules/zwift.nix.
            zwift.nixosModules.zwift
            home-manager.nixosModules.home-manager
            {
              home-manager = {
                useGlobalPkgs = true;
                useUserPackages = true;
                # Delete files in the way rather than refusing to activate or
                # leaving *.backup copies; anything worth keeping is in git.
                # (The command is word-split, so the flags pass through.)
                backupCommand = "rm -rf";
                users.jamison = import ./home;
              };
            }
          ];
        };
    in
    {
      nixosConfigurations = nixpkgs.lib.genAttrs [ "amber" "ava" "kyoko" ] mkHost;
    };
}
