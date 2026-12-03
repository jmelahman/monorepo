{ pkgs, ... }:

{
  imports = [ ./common.nix ];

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

  # Private Internet Access over OpenVPN, as NetworkManager connections.
  # `pia-import <region>...` adds a "PIA <region>" connection per region
  # (no args lists them); then `nmcli con up "PIA us_chicago"`. PIA has no
  # static WireGuard configs (keys are registered per session via its API),
  # so this uses its OpenVPN "strong" profiles (AES-256, UDP 1197).
  networking.networkmanager.plugins = [ pkgs.networkmanager-openvpn ];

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
    (writeShellApplication {
      name = "pia-import";
      runtimeInputs = [ curl unzip networkmanager util-linux ];
      text = ''
        url=https://www.privateinternetaccess.com/openvpn/openvpn-strong.zip
        dir=$(mktemp -d)
        trap 'rm -rf "$dir"' EXIT
        curl -fsSL "$url" -o "$dir/pia.zip"
        unzip -q "$dir/pia.zip" -d "$dir"

        if [ $# -eq 0 ]; then
          echo "usage: pia-import <region>..." >&2
          echo "regions:" >&2
          for f in "$dir"/*.ovpn; do basename "$f" .ovpn; done | column >&2
          exit 1
        fi

        read -rp "PIA username: " user
        read -rsp "PIA password: " pass
        echo

        for region in "$@"; do
          ovpn="$dir/$region.ovpn"
          if [ ! -f "$ovpn" ]; then
            echo "unknown region: $region" >&2
            exit 1
          fi
          name="PIA $region"
          nmcli connection delete "$name" >/dev/null 2>&1 || true
          # Import names the connection after the file; rename it after.
          cp "$ovpn" "$dir/import.ovpn"
          # Prints: Connection 'import' (<uuid>) successfully added.
          uuid=$(nmcli connection import type openvpn file "$dir/import.ovpn" \
            | sed -n 's/.*(\([0-9a-f-]*\)).*/\1/p')
          # password-flags 0: store the password in the root-only connection
          # file, so connecting needs no secret agent under sway.
          nmcli connection modify "$uuid" \
            connection.id "$name" \
            connection.autoconnect no \
            vpn.user-name "$user" \
            +vpn.data password-flags=0 \
            vpn.secrets "password=$pass"
          echo "added: $name"
        done
      '';
    })
    pianobar
    python3
    slurp
    waybar
    wl-clipboard
  ];
}
