{
  description = "Native Linux client for agentic-kanban (GTK4, libadwaita, VTE)";

  inputs = {
    nixpkgs.url = "nixpkgs";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: {
        default = pkgs.rustPlatform.buildRustPackage {
          pname = "agentic-kanban-native";
          version = "0.1.0";
          src = ./.;
          cargoLock.lockFile = ./Cargo.lock;

          nativeBuildInputs = with pkgs; [
            pkg-config
            wrapGAppsHook4
          ];

          buildInputs = with pkgs; [
            gtk4
            libadwaita
            vte-gtk4
            glib
            pango
            cairo
            gdk-pixbuf
            graphene
          ];

          meta = with pkgs.lib; {
            description = "Native Linux GTK4/libadwaita/VTE client for agentic-kanban";
            mainProgram = "agentic-kanban-native";
            platforms = platforms.linux;
          };
        };
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          nativeBuildInputs = with pkgs; [
            rustc
            cargo
            clippy
            rustfmt
            pkg-config
            watchexec
          ];

          buildInputs = with pkgs; [
            gtk4
            libadwaita
            vte-gtk4
            glib
            pango
            cairo
            gdk-pixbuf
            graphene
          ];

          RUST_BACKTRACE = 1;
        };
      });
    };
}
