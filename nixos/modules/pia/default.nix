{ pkgs, ... }:

# Private Internet Access over WireGuard, managed by the `pia` command (see
# pia.sh) and the custom/pia Waybar module. Run `pia login` once per machine.
let
  # PIA's CA, which signs the certificates of its WireGuard servers' key API.
  ca = pkgs.fetchurl {
    url = "https://raw.githubusercontent.com/pia-foss/manual-connections/645377e87238a52596c004f760d238e3faea68d1/ca.rsa.4096.crt";
    sha256 = "1av6dilvm696h7pb5xn91ibw0mrziqsnwk51y8a7da9y8g8v3s9j";
  };
  pia = pkgs.writeShellApplication {
    name = "pia";
    runtimeInputs = with pkgs; [
      curl
      jq
      libnotify
      libsecret
      networkmanager
      procps # pkill
      util-linux # flock
      wireguard-tools
      wmenu
    ];
    text = builtins.replaceStrings [ "@ca@" ] [ "${ca}" ] (builtins.readFile ./pia.sh);
  };
in
{
  environment.systemPackages = [ pia ];

  # The tunnel's replies arrive on the physical interface while the route
  # back to the server points into the tunnel; strict checking drops them.
  networking.firewall.checkReversePath = "loose";
}
