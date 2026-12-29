{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.services.kanban-server;
  home = "/var/lib/kanban";
in
{
  options.services.kanban-server = {
    enable = lib.mkEnableOption "the dedicated Kanban system user and server";

    package = lib.mkOption {
      type = lib.types.package;
      description = ''
        Pinned Kanban server package. Its main executable must support
        `serve --addr` (currently kanban; use the server package after the
        binary split). Required when enabled.
      '';
    };

    extraPackages = lib.mkOption {
      type = lib.types.listOf lib.types.package;
      default = [ ];
      description = "Additional trusted store packages on the service PATH (e.g. pinned harness CLIs).";
    };

    startAtBoot = lib.mkEnableOption "starting the system service at boot after cutover";
  };

  config = lib.mkIf cfg.enable {
    users.groups.kanban = { };
    users.users.kanban = {
      isSystemUser = true;
      group = "kanban";
      inherit home;
      createHome = true;
      homeMode = "0700";
    };

    systemd.services.kanban-server = {
      description = "Kanban server (dedicated account)";
      after = [ "network.target" ];
      # Provision and test before taking over the existing port.
      wantedBy = lib.optional cfg.startAtBoot "multi-user.target";
      path = [
        cfg.package
        pkgs.bash
        pkgs.bubblewrap
        pkgs.git
        pkgs.git-lfs
        pkgs.nix
        pkgs.openssh
      ]
      ++ cfg.extraPackages;

      environment = {
        HOME = home;
        KANBAN_CONFIG = "${home}/.config/kanban/config.toml";
        KANBAN_DATA_DIR = "${home}/.local/share/kanban";
        KANBAN_NO_SYSTEMD_SCOPE = "1";
      };

      serviceConfig = {
        ExecStart = "${lib.getExe cfg.package} serve --addr 127.0.0.1:7474";
        User = "kanban";
        Group = "kanban";
        WorkingDirectory = home;
        UMask = "0077";
        Restart = "on-failure";
        RestartSec = 2;
        KillMode = "control-group";

        # StateDirectory is the only persistent writable exception to
        # ProtectSystem=strict; PrivateTmp supplies disposable scratch space.
        StateDirectory = "kanban";
        StateDirectoryMode = "0700";
        ProtectSystem = "strict";
        ProtectHome = true;
        PrivateTmp = true;
        PrivateDevices = true;
        NoNewPrivileges = true;
        RestrictSUIDSGID = true;
        InaccessiblePaths = [
          "-/run/user"
          "-/run/libvirt"
          "-/var/lib/libvirt"
        ];
        UnsetEnvironment = [
          "DBUS_SESSION_BUS_ADDRESS"
          "XDG_RUNTIME_DIR"
          "DISPLAY"
          "WAYLAND_DISPLAY"
          "XAUTHORITY"
          "SSH_AUTH_SOCK"
        ];
      };
    };
  };
}
