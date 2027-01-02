# Wireless VR from a Meta Quest. WiVRn streams to the headset over the LAN and
# provides OpenXR; WayVR shows the Sway outputs in it. The headset's WiVRn app
# must be the same version as the wivrn package here.
#
# Start "WiVRn server" (wivrn-dashboard), connect from the headset, then start
# WayVR from the dashboard's Application setting or the headset's launcher.
{ pkgs, ... }:
{
  services.wivrn = {
    enable = true;
    # 9757/tcp+udp; the module also enables avahi so the headset finds the PC.
    openFirewall = true;
  };

  environment.systemPackages = with pkgs; [
    wayvr
    android-tools # adb, to install the matching app or connect over USB
  ];

  # Load after zz-saved-config.json5 so its saved defaults don't mask these.
  home-manager.users.jamison.xdg.configFile."wayvr/conf.d/zz-wayvr-desktop.json".text =
    builtins.toJSON {
      capture_method = "ScreenCopyCpu";
      # Match Amber's resized desktop overlay (2.2 / WayVR's 1.5 base screen scale).
      default_overlay_scale = 1.47;
      # Relative to ~/.config/wayvr; the file itself is not managed here.
      skybox_texture = "sky.dds";
      # WayVR only draws the skybox with passthrough off.
      use_skybox = true;
      use_passthrough = false;
      grid_opacity = 0.0; # Hide the floor grid.
    };
}
