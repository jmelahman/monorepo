# netbrain/zwift: runs the proprietary Zwift client inside a podman container
# with Wine, preinstalled and auto-updating (checks for a newer image at
# launch). Pair trainers/sensors through the Zwift Companion app on a phone;
# the container gets no host bluetooth by design.
#
# AMD/Intel GPUs work out of the box (amber's amdgpu). An NVIDIA card would
# additionally need nvidia-container-toolkit and cfg.vgaDeviceFlag.
{ pkgs, ... }:
{
  programs.zwift = {
    enable = true;
    containerTool = "podman";
  };

  # Zwift runs via XWayland, and Sway sets no XAUTHORITY, so the launch script
  # grants the container X11 access with `xhost +local:` instead.
  environment.systemPackages = with pkgs; [ xorg.xhost ];

  # Performance daemon the zwift launch script uses when present.
  programs.gamemode.enable = true;
}
