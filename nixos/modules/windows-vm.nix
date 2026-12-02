{ pkgs, ... }:

# A Windows 11 VM under libvirt, for the Epic Games Launcher: Fab's "UE only"
# listings download only through it (or the Fab plugin in a Windows editor).
#
# `windows-vm-create ~/Downloads/Win11_*.iso` defines and boots the VM; open it
# in virt-manager. The host's ~/fab is shared into the guest over virtiofs.
# After Windows installs, run virtio-win-guest-tools.exe from the second CD
# drive, install WinFsp (https://winfsp.dev), and start the "VirtIO-FS
# Service": ~/fab then shows up as Z:.
let
  name = "windows";
in
{
  virtualisation.libvirtd = {
    enable = true;
    qemu = {
      swtpm.enable = true; # Windows 11 requires a TPM 2.0
      vhostUserPackages = [ pkgs.virtiofsd ];
    };
  };
  programs.virt-manager.enable = true;
  virtualisation.spiceUSBRedirection.enable = true;

  users.users.jamison.extraGroups = [ "libvirtd" ];

  environment.systemPackages = [
    (pkgs.writeShellApplication {
      name = "windows-vm-create";
      runtimeInputs = [ pkgs.virt-manager pkgs.libvirt ];
      text = ''
        if [ $# -ne 1 ]; then
          echo "usage: windows-vm-create <Windows 11 ISO>" >&2
          echo "get one from https://www.microsoft.com/software-download/windows11" >&2
          exit 1
        fi
        iso=$(realpath "$1")
        share="$HOME/fab"
        mkdir -p "$share"
        export LIBVIRT_DEFAULT_URI=qemu:///system

        # The NAT network the VM uses; libvirt defines it but leaves it off.
        virsh net-autostart default >/dev/null
        virsh net-start default >/dev/null 2>&1 || true

        # SATA disk and e1000e NIC so Windows setup needs no extra drivers;
        # the virtio-win CD is attached for the guest tools afterwards.
        # Shared memory is what virtiofs needs.
        virt-install \
          --name ${name} \
          --osinfo win11 \
          --boot uefi,firmware.feature0.name=secure-boot,firmware.feature0.enabled=yes \
          --tpm backend.type=emulator,backend.version=2.0,model=tpm-crb \
          --vcpus 8 \
          --memory 16384 \
          --memorybacking source.type=memfd,access.mode=shared \
          --disk size=250,format=qcow2,bus=sata \
          --cdrom "$iso" \
          --disk ${pkgs.virtio-win.src},device=cdrom,bus=sata \
          --network network=default,model=e1000e \
          --filesystem "source=$share,target=fab,driver.type=virtiofs" \
          --graphics spice \
          --video qxl \
          --noautoconsole

        echo "created VM '${name}'; open it with virt-manager to install Windows"
      '';
    })
  ];
}
