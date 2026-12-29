{
  imports = [
    ./hardware-configuration.nix
    ../../modules/amber-cache-client.nix
    ../../modules/desktop.nix
    ../../modules/vr.nix
  ];

  # The NixOS release kyoko was first installed with. Don't change it.
  system.stateVersion = "26.11";
}
