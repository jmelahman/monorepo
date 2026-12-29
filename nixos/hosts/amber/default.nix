let
  harmoniaKeyPath = "/etc/nix/harmonia.pem";
in
{
  imports = [
    ./hardware-configuration.nix
    ../../modules/desktop.nix
    ../../modules/server.nix
    ../../modules/windows-vm.nix
    ../../modules/vr.nix
    ../../modules/zwift.nix
  ];

  # Serve the local Nix store to the tailnet. See ../../README.md for setup.
  services.harmonia.cache = {
    enable = true;
    signKeyPaths = [ harmoniaKeyPath ];
    settings.bind = "[::]:5000";
  };

  # Auto-upgrades can deploy this configuration before the key is provisioned.
  systemd.services.harmonia.unitConfig.ConditionPathExists = harmoniaKeyPath;
  systemd.sockets.harmonia.unitConfig.ConditionPathExists = harmoniaKeyPath;

  # The NixOS release amber was first installed with. Don't change it.
  system.stateVersion = "26.11";
}
