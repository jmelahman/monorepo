{ pkgs, ... }:

let
  # Reads the SSH key passphrase from the login keyring; never logs it.
  sshAskpass = pkgs.writeShellScriptBin "ssh-askpass-keyring" ''
    exec ${pkgs.libsecret}/bin/secret-tool lookup ssh-key id_ed25519
  '';
  # Agents are emptied whenever ssh-agent restarts (e.g. nixos-rebuild). Load
  # the login key again after every start; at boot the keyring may still be
  # locked, so retry a bounded number of times without ever prompting or
  # hanging.
  sshAddLoginKey = pkgs.writeShellScriptBin "ssh-add-login-key" ''
    set -u
    key="$HOME/.ssh/id_ed25519"

    if [ ! -f "$key" ]; then
      echo "ssh-add-login-key: $key not found; skipping"
      exit 0
    fi

    key_loaded() {
      [ -f "$key.pub" ] && ${pkgs.openssh}/bin/ssh-add -T "$key.pub" >/dev/null 2>&1
    }

    if key_loaded; then
      echo "ssh-add-login-key: key already loaded; skipping"
      exit 0
    fi

    attempts=5
    attempt=1
    while [ "$attempt" -le "$attempts" ]; do
      if [ -S "''${SSH_AUTH_SOCK:-}" ] && ${pkgs.coreutils}/bin/timeout 5s env \
        SSH_ASKPASS="${sshAskpass}/bin/ssh-askpass-keyring" \
        SSH_ASKPASS_REQUIRE=force \
        ${pkgs.openssh}/bin/ssh-add "$key" </dev/null >/dev/null 2>&1; then
        echo "ssh-add-login-key: loaded $key into ssh-agent"
        exit 0
      fi
      if key_loaded; then
        echo "ssh-add-login-key: key already loaded; skipping"
        exit 0
      fi
      echo "ssh-add-login-key: attempt $attempt/$attempts failed (keyring may be locked or ssh-agent not ready yet)" >&2
      if [ "$attempt" -lt "$attempts" ]; then
        ${pkgs.coreutils}/bin/sleep 2
      fi
      attempt=$((attempt + 1))
    done

    echo "ssh-add-login-key: failed to load $key after $attempts attempts; ensure the login keyring is unlocked and the passphrase is stored as ssh-key id_ed25519" >&2
    exit 1
  '';
in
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

  # OpenSSH agent. ssh-add-login-key.service loads id_ed25519 whenever the
  # agent starts or restarts, reading the passphrase from the login keyring
  # (which greetd unlocks via PAM) through ssh-askpass-keyring. The load in
  # .zshrc remains as a fallback for sessions where the service could not load
  # it (e.g. the keyring was still locked at boot). gcr-ssh-agent is off: it
  # hung signing requests without ever prompting.
  # git signs commits with the first key in the agent (gpg.ssh.defaultKeyCommand).
  programs.ssh.startAgent = true;
  systemd.user.services.ssh-add-login-key = {
    description = "Load the SSH login key into the user ssh-agent";
    wantedBy = [ "ssh-agent.service" ];
    partOf = [ "ssh-agent.service" ];
    after = [ "ssh-agent.service" ];
    serviceConfig = {
      Type = "oneshot";
      ExecStart = "${sshAddLoginKey}/bin/ssh-add-login-key";
      Environment = [ "SSH_AUTH_SOCK=%t/ssh-agent" ];
    };
  };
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
    sshAskpass
    mako
    mpvpaper
    pianobar
    python3
    slurp
    waybar
    wl-clipboard
  ];
}
