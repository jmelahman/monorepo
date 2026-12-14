{
  description = "vv: the Veloverse build environment (Unreal 5 on NixOS, without Docker)";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      system = "x86_64-linux";
      pkgs = nixpkgs.legacyPackages.${system};

      # An FHS root for the prebuilt Unreal editor, its bundled .NET (UnrealBuildTool), clang
      # toolchain and CEF, plus the tools our scripts call. The host's /home, /nix, /run, /tmp and
      # /var are bound in as they are, so host tools (claude, gemini, uv) keep working inside.
      fhs = pkgs.buildFHSEnv {
        name = "vv-fhs";
        targetPkgs = p: with p; [
          # editor runtime: SDL3 loads display, input and audio libraries at run time
          glibc stdenv.cc.cc.lib zlib libglvnd vulkan-loader mesa libdrm libgbm
          wayland libxkbcommon libdecor libpulseaudio alsa-lib pipewire dbus systemd
          libx11 libxext libxcursor libxrandr libxi libxinerama libxscrnsaver libxxf86vm
          libxfixes libxrender libxcomposite libxdamage libxshmfence libxcb libxtst
          # CEF (web browser widget) and the crash reporter
          nss nspr atk at-spi2-atk at-spi2-core cups gtk3 glib pango cairo expat fontconfig freetype
          # .NET (UnrealBuildTool, AutomationTool)
          icu openssl krb5 libunwind lttng-ust_2_12
          # what the scripts use
          bash coreutils findutils gnugrep gnused gawk procps psmisc util-linux which file
          git python3 uv xz zstd gnutar gzip curl rsync imagemagick ffmpeg
        ];
        # /workspace keeps the container's layout, so the scripts' paths still hold:
        #   /workspace     the repo checkout (VV_WORKSPACE)
        #   /workspace/ue  the Unreal project, its outputs and the world data (VV_UE)
        extraBwrapArgs = [
          ''--bind "$VV_WORKSPACE" /workspace''
          ''--bind "$VV_UE" /workspace/ue''
          ''--setenv UE_ROOT "$UE_ROOT"''
          ''--setenv VV_SANDBOX 1''
        ];
        runScript = "bash";
        profile = ''
          export UE_ROOT VV_SANDBOX=1
          export PS1="(vv) $PS1"
        '';
      };

      vv = pkgs.writeShellApplication {
        name = "vv";
        runtimeInputs = [ pkgs.git pkgs.coreutils ];
        text = ''
          # vv                 an interactive shell in the Veloverse environment
          # vv CMD [ARGS...]   runs CMD there, from /workspace/veloverse unless --here
          #
          # VV_WORKSPACE  repo checkout bound at /workspace (default: the git checkout around $PWD)
          # VV_UE         bound at /workspace/ue (default ~/.cache/opencycle)
          # UE_ROOT       the engine (default ~/.local/share/unreal/UnrealEngine)
          here=0
          if [[ ''${1:-} == --here ]]; then here=1; shift; fi
          ws=''${VV_WORKSPACE:-$(git -C "$PWD" rev-parse --path-format=absolute --show-toplevel 2>/dev/null || true)}
          [[ -n $ws && -d $ws/veloverse ]] || {
            echo "vv: run it inside a checkout that has veloverse/, or set VV_WORKSPACE" >&2
            exit 2
          }
          export VV_WORKSPACE=$ws
          export VV_UE=''${VV_UE:-$HOME/.cache/opencycle}
          export UE_ROOT=''${UE_ROOT:-$HOME/.local/share/unreal/UnrealEngine}
          [[ -d $VV_UE ]] || { echo "vv: no $VV_UE" >&2; exit 2; }
          [[ -x $UE_ROOT/Engine/Binaries/Linux/UnrealEditor ]] || { echo "vv: no editor under $UE_ROOT" >&2; exit 2; }
          # /workspace/ue must exist in the checkout as a mount point (it is gitignored)
          mkdir -p "$ws/ue"
          if [[ $here == 0 ]]; then cd "$ws/veloverse"; fi
          if [[ $# -eq 0 ]]; then exec ${fhs}/bin/vv-fhs; fi
          # cd into the /workspace view of the same folder, so relative paths agree with the scripts
          rel=''${PWD#"$ws"}
          if [[ $rel != "$PWD" ]]; then start=/workspace$rel; else start=$PWD; fi
          # shellcheck disable=SC2016 # expanded by the inner shell
          exec ${fhs}/bin/vv-fhs -c 'cd "$0" && exec "$@"' "$start" "$@"
        '';
      };
    in {
      packages.${system} = { default = vv; inherit vv fhs; };
      apps.${system}.default = { type = "app"; program = "${vv}/bin/vv"; };
    };
}
