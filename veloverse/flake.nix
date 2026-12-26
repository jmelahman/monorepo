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
          # uv's default ~/.local/share/uv is read-only inside the sandbox, so keep uv's tools
          # and cache in the writable ~/.cache, as the devShell does.
          export UV_TOOL_DIR="''${UV_TOOL_DIR:-''${XDG_CACHE_HOME:-$HOME/.cache}/uv-tools}"
          export UV_CACHE_DIR="''${UV_CACHE_DIR:-''${XDG_CACHE_HOME:-$HOME/.cache}/uv}"
        '';
      };

      # The asset builds' Python: numpy/scipy/PIL/shapely for the world generators and clearance
      # tests, plus pytest so the dev shell runs the suite without a uv environment and playwright
      # for headless website screenshots.
      python = pkgs.python3.withPackages (ps:
        with ps; [
          pytest
          numpy
          scipy
          pillow
          shapely
          playwright
        ]);
      pythonSite = "${python}/lib/python${pkgs.python3.pythonVersion}/site-packages";

      # Only Chromium's headless shell (no full browser, Firefox, WebKit or ffmpeg)
      # to keep the dev shell's added size modest.
      playwrightBrowsers = pkgs.playwright-driver.browsers.override {
        withChromium = false;
        withChromiumHeadlessShell = true;
        withFirefox = false;
        withWebkit = false;
        withFfmpeg = false;
      };

      siteShot = pkgs.writeShellApplication {
        name = "site-shot";
        runtimeInputs = [ python ];
        text = ''
          export PLAYWRIGHT_BROWSERS_PATH="${playwrightBrowsers}"
          exec python3 ${./scripts/site_shot.py} "$@"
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
          # VV_UE         bound at /workspace/ue (default: what scripts/cache_dir.sh prints)
          # UE_ROOT       the engine (default ~/.local/share/unreal/UnrealEngine)
          here=0
          if [[ ''${1:-} == --here ]]; then here=1; shift; fi
          ws=''${VV_WORKSPACE:-$(git -C "$PWD" rev-parse --path-format=absolute --show-toplevel 2>/dev/null || true)}
          [[ -n $ws && -d $ws/veloverse ]] || {
            echo "vv: run it inside a checkout that has veloverse/, or set VV_WORKSPACE" >&2
            exit 2
          }
          export VV_WORKSPACE=$ws
          export VV_UE=''${VV_UE:-$(${pkgs.bash}/bin/bash ${./scripts/cache_dir.sh})}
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
          # A kanban job's command runs through job_run.sh, which closes the editor the job started.
          exec ${fhs}/bin/vv-fhs -c 'cd "$0" || exit
            job=/workspace/veloverse/scripts/job_run.sh
            if [[ -n ''${KANBAN_JOB_ID:-} && -f $job ]]; then exec bash "$job" "$@"; fi
            exec "$@"' "$start" "$@"
        '';
      };
    in {
      packages.${system} = { default = vv; inherit vv fhs; };
      apps.${system}.default = { type = "app"; program = "${vv}/bin/vv"; };

      devShells.${system}.default = pkgs.mkShellNoCC {
        name = "veloverse";
        packages = [
          # pkgs.blender is the wrapped build: its wrapper puts numpy, cattrs and Blender's other
          # Python modules on PYTHONPATH and passes --python-use-system-env.
          pkgs.blender
          pkgs.ruff
          pkgs.uv
          pkgs.git
          pkgs.util-linux
          python
          siteShot
        ];
        shellHook = ''
          # uv's NumPy wheels need libstdc++.so.6 from the Nix C++ runtime.
          export LD_LIBRARY_PATH="${pkgs.lib.makeLibraryPath [ pkgs.stdenv.cc.cc.lib ]}''${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
          # Workers' ~/.local/share/uv is read-only, so keep uv's tools and cache in the XDG cache.
          export UV_TOOL_DIR="''${UV_TOOL_DIR:-''${XDG_CACHE_HOME:-$HOME/.cache}/uv-tools}"
          export UV_CACHE_DIR="''${UV_CACHE_DIR:-''${XDG_CACHE_HOME:-$HOME/.cache}/uv}"
          # Let `uvx --with pytest pytest` see numpy/scipy/PIL/shapely without extra --with flags.
          export PYTHONPATH="''${PYTHONPATH:+$PYTHONPATH:}${pythonSite}"
          # Headless Chromium for Playwright and site-shot.
          export PLAYWRIGHT_BROWSERS_PATH="${playwrightBrowsers}"
        '';
      };
    };
}
