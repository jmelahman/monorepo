{
  imports = [
    ./hardware-configuration.nix
    ../../modules/amber-cache-client.nix
    ../../modules/desktop.nix
  ];

  # The NixOS release ava was first installed with. Don't change it.
  system.stateVersion = "24.11";
}
