{
  imports = [
    ./hardware-configuration.nix
    ../../modules/desktop.nix
    ../../modules/server.nix
    ../../modules/veloverse-runner.nix
    ../../modules/windows-vm.nix
    ../../modules/zwift.nix
  ];

  # The NixOS release amber was first installed with. Don't change it.
  system.stateVersion = "26.11";
}
