{
  config,
  lib,
  pkgs,
  ...
}:

let
  # Remove the pin once nixpkgs ships >= 2.1.354.
  claudeCodePinned = pkgs.claude-code.override {
    manifest = lib.importJSON ../claude-code-manifest.json;
  };
in
{
  boot.loader = {
    systemd-boot.enable = true;
    timeout = 0;
  };
  boot.loader.efi.canTouchEfiVariables = true;

  time.timeZone = "America/Chicago";

  i18n.defaultLocale = "en_US.UTF-8";
  i18n.extraLocaleSettings = {
    LC_ADDRESS = "en_US.UTF-8";
    LC_IDENTIFICATION = "en_US.UTF-8";
    LC_MEASUREMENT = "en_US.UTF-8";
    LC_MONETARY = "en_US.UTF-8";
    LC_NAME = "en_US.UTF-8";
    LC_NUMERIC = "en_US.UTF-8";
    LC_PAPER = "en_US.UTF-8";
    LC_TELEPHONE = "en_US.UTF-8";
    LC_TIME = "en_US.UTF-8";
  };

  services.xserver.xkb = {
    layout = "us";
    variant = "";
  };

  services.tailscale = {
    enable = true;
    extraSetFlags = [
      "--ssh"
      "--operator=jamison"
    ];
  };
  networking.firewall.trustedInterfaces = [ "tailscale0" ];
  networking.networkmanager.enable = true;

  # Kill the biggest memory hog before the machine thrashes into a freeze.
  # sway is this config's compositor; desktop.nix starts it via greetd.
  services.earlyoom = {
    enable = true;
    freeMemThreshold = 5;
    freeSwapThreshold = 10;
    enableNotifications = true;
    extraArgs = [
      "--avoid"
      "^(sway|systemd|sshd|tailscaled|kanban-server)$"
      "--prefer"
      "^(cc1plus|rustc|ld|clang|node|bun|UnrealEditor|java)$"
    ];
  };

  virtualisation.docker = {
    enable = true;
    rootless = {
      enable = true;
      setSocketVariable = true;
    };
  };

  users.users.jamison = {
    shell = pkgs.zsh;
    isNormalUser = true;
    description = "Jamison Lahman";
    extraGroups = [
      "networkmanager"
      "wheel"
    ];
    packages = with pkgs; [ ];
    openssh.authorizedKeys.keys = [
      "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEzyyOKdPjqCHLaVPqaUoUwrB6x6roZqjLrIwFwWSlfY jamison@kyoko"
    ];
  };

  nixpkgs.config.allowUnfree = true;

  environment.systemPackages = with pkgs; [
    antigravity-cli
    bat
    claudeCodePinned
    ethtool
    fd
    fzf
    gcc # cgo; nixpkgs go defaults CGO_ENABLED=1
    git
    git-lfs
    github-cli
    go
    htop
    jq
    pavucontrol
    # Find which Nixpkgs package provides a file (similar to pacman -F).
    nix-index
    # prek downloads prebuilt Linux binaries (ruff, ty, zizmor, uv, rustup).
    # Run it in an FHS sandbox that provides /lib64 so they work, rather than
    # making them runnable system-wide with nix-ld.
    (buildFHSEnv {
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
      profile = "export SSL_CERT_FILE=/etc/ssl/certs/ca-bundle.crt";
      runScript = "prek";
    })
    ripgrep
    tree
    unzip
    uv
    zsh
  ];

  programs.git.lfs.enable = true;

  programs.steam.enable = true;
  programs.zsh.enable = true;
  programs.fzf = {
    fuzzyCompletion = true;
    keybindings = true;
  };
  programs.neovim = {
    enable = true;
    defaultEditor = true;
    viAlias = true;
    vimAlias = true;
  };

  # Weekly: rebuild from the pushed config against the latest nixos-unstable,
  # without rewriting flake.lock (bump that with `nix flake update`).
  system.autoUpgrade = {
    enable = true;
    flake = "github:jmelahman/monorepo?dir=nixos";
    flags = [
      "--recreate-lock-file"
      "--no-write-lock-file"
    ];
    dates = "weekly";
    allowReboot = false;
  };

  nix.settings = {
    experimental-features = [
      "nix-command"
      "flakes"
    ];
    # If the store filesystem drops below 15 GiB free, GC tries to reach 30 GiB.
    min-free = 15 * 1024 * 1024 * 1024;
    max-free = 30 * 1024 * 1024 * 1024;
  };

  nix.gc = {
    automatic = true;
    dates = "weekly";
    options = "--delete-older-than 14d";
  };
  nix.optimise = {
    automatic = true;
    dates = [ "Sun 04:30" ]; # Weekly, separate from the GC timer.
  };
}
