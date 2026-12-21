# home-manager module: kanban as a systemd user service, equivalent to
# deploy/systemd/kanban.service (keep the two in step).
{ self }:
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.kanban;
  inherit (lib) mkOption types;

  # Double-quote each assignment so values may hold spaces; systemd still
  # expands specifiers such as %h and %t inside quotes.
  quote = s: ''"${lib.escape [ "\\" ''"'' ] s}"'';
in
{
  options.services.kanban = {
    enable = lib.mkEnableOption "the kanban server as a systemd user service";

    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.kanban;
      defaultText = lib.literalExpression "agentic-kanban.packages.\${system}.kanban";
      description = "The kanban package to run.";
    };

    agentsPackage = mkOption {
      type = types.nullOr types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.agents;
      defaultText = lib.literalExpression "agentic-kanban.packages.\${system}.agents";
      description = ''
        Package providing the pinned agent CLIs (claude, agy, opencode, codex) under
        `bin/`. Passed to the server as `KANBAN_AGENTS_BIN` so worker and
        director sessions run the flake-pinned binaries instead of whatever is
        on PATH. Set to `null` to fall back to PATH.
      '';
    };

    addr = mkOption {
      type = types.str;
      default = "127.0.0.1:7474";
      description = ''
        Address `kanban serve` listens on. Keep it on loopback: kanban has no
        login, and anyone who reaches it gets a shell as you.
      '';
    };

    dataDir = mkOption {
      type = types.str;
      default = "${config.xdg.dataHome}/kanban";
      defaultText = lib.literalExpression ''"''${config.xdg.dataHome}/kanban"'';
      description = "Database and worktrees directory, passed as KANBAN_DATA_DIR.";
    };

    environment = mkOption {
      type = types.attrsOf types.str;
      default = { };
      example = lib.literalExpression ''
        {
          SSH_AUTH_SOCK = "%t/ssh-agent";
          PATH = "%h/.local/bin:/run/wrappers/bin:/etc/profiles/per-user/%u/bin:/run/current-system/sw/bin";
        }
      '';
      description = ''
        Extra environment for the server and so for every session it starts.
        Sessions run in bubblewrap, so `bwrap` (and `nix`, for boards with
        `[sandbox].nix_develop`) must be on PATH, as must the agent CLIs.
        systemd specifiers such as `%h`, `%t` and `%u` are expanded.
      '';
    };

    extraArgs = mkOption {
      type = types.listOf types.str;
      default = [ ];
      example = [
        "--worktrees-dir"
        "/srv/worktrees"
      ];
      description = "Extra arguments for `kanban serve`.";
    };
  };

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];

    systemd.user.services.kanban = {
      Unit.Description = "kanban server";
      Service = {
        Environment = lib.mapAttrsToList (n: v: quote "${n}=${v}") (
          {
            KANBAN_DATA_DIR = cfg.dataDir;
          }
          // lib.optionalAttrs (cfg.agentsPackage != null) {
            KANBAN_AGENTS_BIN = "${cfg.agentsPackage}/bin";
          }
          // cfg.environment
        );
        ExecStart = lib.escapeShellArgs (
          [
            (lib.getExe cfg.package)
            "serve"
            "--addr"
            cfg.addr
          ]
          ++ cfg.extraArgs
        );
        # Worker session PTYs run in their own transient systemd scopes
        # outside this cgroup, so restarting the server leaves them running.
        # Jobs run in transient user services (kanban-job-*) likewise.
        KillMode = "control-group";
        Restart = "on-failure";
        RestartSec = 2;
      };
      Install.WantedBy = [ "default.target" ];
    };
  };
}
