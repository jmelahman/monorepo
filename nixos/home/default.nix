# Home Manager configuration for jamison, shared by every host.
{ config, ... }:

{
  imports = [
    ./shell.nix
    ./git.nix
    ./desktop.nix
    ./apps.nix
  ];

  home.username = "jamison";
  home.homeDirectory = "/home/jamison";

  # The Home Manager release this config was first activated with. Don't change it.
  home.stateVersion = "26.11";
  # Home Manager master tracks nixos-unstable, which lags its version number.
  home.enableNixpkgsReleaseCheck = false;

  # Configs that their apps rewrite (settings menus, model lists) can't live in
  # the read-only Nix store. Link them to this checkout instead, so changes
  # the apps make show up in `git diff` here.
  _module.args.mutable =
    path: config.lib.file.mkOutOfStoreSymlink "${config.home.homeDirectory}/code/monorepo/nixos/home/files/mutable/${path}";
}
