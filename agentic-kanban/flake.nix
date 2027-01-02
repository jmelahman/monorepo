{
  description = "agentic-kanban: the kanban server with its web UI embedded, plus a home-manager service";

  # Pinned on its own rather than following ../nixos: go.mod sets the minimum Go
  # version, and the package builds with this lock's Go toolchain.
  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    # Only for `nix flake check`; a consumer can point it at its own copy with
    # `inputs.agentic-kanban.inputs.home-manager.follows = "home-manager"`.
    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      home-manager,
    }:
    let
      # The web dependencies are a fixed-output derivation, and bun installs
      # platform-specific native packages (rolldown, oxlint, tailwind), so its
      # hash holds for this system only. Add a system with its own hash.
      systems = [ "x86_64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      unfreeAgents = [
        "antigravity-cli"
        "claude-code"
      ];
      # Remove the pin once nixpkgs ships >= 1.27.5 (already in staging-next,
      # commit 766577bb85). Overriding just go avoids moving the whole nixpkgs
      # lock while fixing the 1.27.4 stdlib vulnerabilities govulncheck flags.
      goFor =
        pkgs:
        pkgs.go.overrideAttrs (finalAttrs: _: {
          version = "1.27.5";
          src = pkgs.fetchurl {
            url = "https://go.dev/dl/go${finalAttrs.version}.src.tar.gz";
            hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
          };
        });
      agentPkgsFor =
        system:
        import nixpkgs {
          inherit system;
          config.allowUnfreePredicate = pkg: builtins.elem (nixpkgs.lib.getName pkg) unfreeAgents;
        };
    in
    {
      packages = forAllSystems (
        pkgs:
        let
          agentPkgs = agentPkgsFor pkgs.stdenv.hostPlatform.system;
          go = goFor pkgs;
        in
        rec {
          kanban = pkgs.callPackage ./nix/package.nix {
            version = self.shortRev or self.dirtyShortRev or "dev";
            buildGoModule = pkgs.buildGoModule.override { inherit go; };
          };
          agents = pkgs.symlinkJoin {
            name = "kanban-agents";
            paths = [
              # Remove the pin once nixpkgs ships >= 2.1.354.
              (agentPkgs.claude-code.override {
                manifest = nixpkgs.lib.importJSON ./nix/claude-code-manifest.json;
              })
              agentPkgs.antigravity-cli
              agentPkgs.opencode
              # codex is free-licensed, so it needs no unfreeAgents entry.
              agentPkgs.codex
              # Not an agent: lets sandboxed agy reach the keyring and nothing
              # else on the session bus (internal/sandbox/runtime_dir.go).
              pkgs.xdg-dbus-proxy
            ];
          };
          default = kanban;
        }
      );

      homeManagerModules = rec {
        kanban = import ./nix/hm-module.nix { inherit self; };
        default = kanban;
      };

      # `nix flake check` renders the module's unit with real home-manager and
      # checks it against the directives of deploy/systemd/kanban.service.
      checks = forAllSystems (pkgs: {
        hm-module = import ./nix/hm-module-check.nix { inherit pkgs self home-manager; };
      });

      devShells = forAllSystems (
        pkgs:
        let
          # prek downloads prebuilt Linux binaries (ruff, ty, zizmor, uv, rustup).
          # Run it in an FHS sandbox that provides /lib64 so they work, rather
          # than making them runnable system-wide with nix-ld. Mirrors the
          # system wrapper in nixos/modules/common.nix.
          # See REGRESSIONS.md: "devShell prek needs the FHS sandbox".
          prekFhs = pkgs.buildFHSEnv {
            name = "prek";
            targetPkgs = p: [
              p.prek
              p.gcc # `cc` linker for rust hooks built from source
              p.stdenv.cc.cc.lib
              p.libffi # loaded at runtime by local-ai-detection's go tests
              p.zlib
              p.openssl
            ];
            # uv's downloaded Python looks for /etc/ssl/cert.pem, which NixOS lacks.
            # Keep each prek major.minor on its own PREK_HOME so 0.6.x's whole-run
            # shared .lock never blocks 0.5.x's exclusive .lock across devShell and
            # host commits. Preserve any explicit PREK_HOME override.
            profile = ''
              export SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt
              if [ -z "''${PREK_HOME:-}" ] && { [ -n "''${XDG_CACHE_HOME:-}" ] || [ -n "''${HOME:-}" ]; }; then
                export PREK_HOME="''${XDG_CACHE_HOME:-$HOME/.cache}/prek-${pkgs.lib.versions.majorMinor pkgs.prek.version}"
              fi
            '';
            runScript = "prek";
          };

          # benchstat is not in nixpkgs; pin the same revision scripts/perf/check.sh
          # falls back to with `go run`, so a fresh devShell never needs the proxy.
          benchstat = pkgs.buildGoModule {
            pname = "benchstat";
            version = "0.0.0-20261117185222-4febdb082b2c";
            src = pkgs.fetchgit {
              url = "https://go.googlesource.com/perf";
              rev = "4febdb082b2ce2a0f9f6f496698aa5a2273279b8";
              hash = "sha256-nHcqLEsIkT6GaF42hKsgGcoqCFgHY8bmPf5kdccjVE8=";
            };
            subPackages = [ "cmd/benchstat" ];
            vendorHash = "sha256-wJDyOBQ6aoOSv81QjCj+sUSeFkyvTnbNQLmG4H3eyDs=";
            doCheck = false;
          };
        in
        {
          default = pkgs.mkShell {
            # The full worker toolchain: Go and Bun for the server/UI, Cargo and
            # Rust with the native client's GTK/WebKit build inputs,
            # pkg-config and xvfb-run so native tests (including real-window
            # GTK tests) work in native/linux without a second
            # `nix develop ./native/linux`, and the commands the documented
            # checks, scripts, and pre-commit hooks call.
            nativeBuildInputs = with pkgs; [
              (goFor pkgs)
              bun
              cargo
              rustc
              clippy
              rustfmt
              pkg-config
              ruff
              chromium
              bc
              benchstat
              curl
              dbus
              git
              golangci-lint
              prekFhs
              procps
              shellcheck
              shfmt
              wgo
              xdg-dbus-proxy
              xvfb-run
            ];
            buildInputs = with pkgs; [
              gtk4
              libadwaita
              vte-gtk4
              glib
              pango
              cairo
              gdk-pixbuf
              librsvg
              graphene
              ibm-plex
              dejavu_fonts
            ];
            # nixpkgs enables vendor mode globally, but this repository does not
            # check in a vendor directory. Unset it: the repo uses a go.work,
            # where -mod=mod is not accepted by the Go toolchain.
            shellHook = ''
              unset GOFLAGS
              export KANBAN_E2E_CHROMIUM="${pkgs.chromium}/bin/chromium"
            '';
          };
        }
      );

      formatter = forAllSystems (pkgs: pkgs.nixfmt);
    };
}
