# Renders the module's unit for a throwaway home-manager user and checks the
# directives it shares with deploy/systemd/kanban.service.
{
  pkgs,
  self,
  home-manager,
}:
let
  hm = home-manager.lib.homeManagerConfiguration {
    inherit pkgs;
    modules = [
      self.homeManagerModules.kanban
      {
        home = {
          username = "kanban-check";
          homeDirectory = "/home/kanban-check";
          stateVersion = "26.05";
        };
        services.kanban = {
          enable = true;
          environment.SSH_AUTH_SOCK = "%t/ssh-agent";
        };
      }
    ];
  };
  unit = hm.config.xdg.configFile."systemd/user/kanban.service".source;
in
pkgs.runCommand "kanban-hm-module-check" { passthru = { inherit unit; }; } ''
  set -x
  u=${unit}
  cat $u
  grep -qxF 'Description=kanban server' $u
  grep -qxF 'Environment="KANBAN_AGENTS_BIN=${
    self.packages.${pkgs.stdenv.hostPlatform.system}.agents
  }/bin"' $u
  grep -qxF 'Environment="KANBAN_DATA_DIR=/home/kanban-check/.local/share/kanban"' $u
  grep -qxF 'Environment="SSH_AUTH_SOCK=%t/ssh-agent"' $u
  grep -qxF 'ExecStart=${
    pkgs.lib.getExe self.packages.${pkgs.stdenv.hostPlatform.system}.kanban
  } serve --addr 127.0.0.1:7474' $u
  grep -qxF 'KillMode=control-group' $u
  grep -qxF 'Restart=on-failure' $u
  grep -qxF 'RestartSec=2' $u
  grep -qxF 'WantedBy=default.target' $u
  cp $u $out
''
