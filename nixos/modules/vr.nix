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
}
