{
  description = "Offline, filesystem-jailed launcher for untrusted Linux and Windows (wine) games";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      system = "x86_64-linux";
      pkgs = nixpkgs.legacyPackages.${system};

      wine = pkgs.wineWow64Packages.full;

      # Libraries that prebuilt (FHS) Linux game binaries expect, mostly
      # dlopen()ed by SDL.
      runtimeLibs = with pkgs; [
        glibc
        stdenv.cc.cc.lib
        zlib
        libglvnd
        vulkan-loader
        wayland
        libxkbcommon
        libdecor
        libpulseaudio
        alsa-lib
        dbus
        pipewire
        libx11
        libxext
        libxcursor
        libxrandr
        libxi
        libxinerama
        libxscrnsaver
        libxxf86vm
        libxfixes
        libxrender
      ];

      play = pkgs.writeShellApplication {
        name = "play";
        runtimeInputs = [ pkgs.bubblewrap pkgs.coreutils pkgs.gnused pkgs.socat wine ];
        text = ''
          LIBPATH="${pkgs.lib.makeLibraryPath runtimeLibs}"
          LOADER="${pkgs.glibc}/lib/ld-linux-x86-64.so.2"
          WINE_BIN="${wine}/bin"
          SH="${pkgs.bash}/bin/sh"
          COREUTILS="${pkgs.coreutils}/bin"
          SOCAT="${pkgs.socat}/bin/socat"
          ${builtins.readFile ./play.sh}
        '';
      };
    in {
      packages.${system}.default = play;
      apps.${system}.default = { type = "app"; program = "${play}/bin/play"; };
    };
}
