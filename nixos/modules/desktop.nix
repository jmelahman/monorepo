{ pkgs, ... }:

{
  imports = [
    ./common.nix
    ./pia
  ];

  programs.sway = {
    enable = true;
    package = pkgs.swayfx;
    wrapperFeatures.gtk = true;
  };
  security.polkit.enable = true;

  # OpenSSH agent. .zshrc loads id_ed25519 into it at login, reading the
  # passphrase from the login keyring (which greetd unlocks via PAM) through
  # ssh-askpass-keyring. gcr-ssh-agent is off: it hung signing requests
  # without ever prompting.
  # git signs commits with the first key in the agent (gpg.ssh.defaultKeyCommand).
  programs.ssh.startAgent = true;
  services.gnome.gnome-keyring.enable = true;
  services.gnome.gcr-ssh-agent.enable = false;
  security.pam.services.greetd.enableGnomeKeyring = true;
  programs.seahorse.enable = true;

  services.greetd = {
    enable = true;
    settings.default_session = {
      command = "${pkgs.tuigreet}/bin/tuigreet --time --remember --cmd sway";
      user = "greeter";
    };
  };
  # Pre-select jamison on a fresh install; --remember overwrites it later.
  systemd.tmpfiles.rules = [
    "f /var/cache/tuigreet/lastuser 0644 greeter greeter - jamison"
  ];
  hardware.bluetooth.enable = true;

  # Prefer dark mode. xdg-desktop-portal-gtk reads this from dconf and exposes
  # it as org.freedesktop.appearance color-scheme, which Firefox and other
  # apps (GTK4/libadwaita, Electron) follow.
  programs.dconf = {
    enable = true;
    profiles.user.databases = [
      {
        settings."org/gnome/desktop/interface" = {
          color-scheme = "prefer-dark";
          gtk-theme = "Adwaita-dark"; # for GTK3 apps, which ignore color-scheme
        };
      }
    ];
  };

  fonts.packages = with pkgs; [
    font-awesome
    inter
    jetbrains-mono
    nerd-fonts.symbols-only
  ];
  fonts.fontconfig.defaultFonts = {
    sansSerif = [ "Inter" ];
    monospace = [ "JetBrains Mono" ];
  };

  services.power-profiles-daemon.enable = true;

  environment.systemPackages = with pkgs; [
    adwaita-icon-theme # cursor theme, selected in the sway config
    firefox
    kitty
    libnotify
    libsecret # secret-tool
    (writeShellScriptBin "ssh-askpass-keyring" ''
      exec ${libsecret}/bin/secret-tool lookup ssh-key id_ed25519
    '')
    mako
    mpvpaper
    pianobar
    python3
    slurp
    waybar
    wl-clipboard
  ];
}
