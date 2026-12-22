{ pkgs, ... }:

# A Windows 11 VM under libvirt: the Epic Games Launcher (Fab's "UE only"
# listings download only through it) and Veloverse's self-hosted Windows runner
# (veloverse/docs/windows-build.md).
#
# `windows-vm-create ~/Downloads/Win11_*.iso` defines and boots the VM; open it
# in virt-manager. After Windows installs, run virtio-win-guest-tools.exe from
# the second CD drive: it installs qemu-ga, which lets the host run commands in
# the guest (veloverse/scripts/windows/vm_exec.py).
#
# It shares one host folder, read-only over virtiofs: the Veloverse Content,
# which the runner's package builds mirror from V:\ (WinFsp and the virtio-fs
# service in the guest). Never make it writable: the runner builds a public
# repository.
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
        ue=$(${pkgs.bash}/bin/bash ${../../veloverse/scripts/cache_dir.sh} /home/jamison)
        export LIBVIRT_DEFAULT_URI=qemu:///system

        # The NAT network the VM uses. Pi-hole (a rootless Docker container)
        # holds port 53 on every address, so libvirt's dnsmasq can't serve
        # DNS: it does DHCP only and hands out public resolvers instead.
        virsh net-destroy default >/dev/null 2>&1 || true
        virsh net-undefine default >/dev/null 2>&1 || true
        virsh net-define /dev/stdin >/dev/null <<'EOF'
        <network xmlns:dnsmasq='http://libvirt.org/schemas/network/dnsmasq/1.0'>
          <name>default</name>
          <forward mode='nat'/>
          <bridge name='virbr0'/>
          <dns enable='no'/>
          <ip address='192.168.122.1' netmask='255.255.255.0'>
            <dhcp><range start='192.168.122.2' end='192.168.122.254'/></dhcp>
          </ip>
          <dnsmasq:options>
            <dnsmasq:option value='dhcp-option=option:dns-server,1.1.1.1,1.0.0.1'/>
          </dnsmasq:options>
        </network>
        EOF
        virsh net-autostart default >/dev/null
        virsh net-start default >/dev/null

        # SATA disk and e1000e NIC so Windows setup needs no extra drivers;
        # the virtio-win CD is attached for the guest tools afterwards.
        # Windows 11 Home uses one socket, so the vCPUs are cores and threads
        # of one. The RTC runs on UTC; set RealTimeIsUniversal=1 in the guest,
        # or its clock is off by the time zones' difference after each boot.
        # The VM's CPU weight is half the host's default.
        # The disk is sparse and may be bigger than the host's free space:
        # watch df on / as the guest fills it.
        virt-install \
          --name ${name} \
          --osinfo win11 \
          --boot uefi,firmware.feature0.name=secure-boot,firmware.feature0.enabled=yes \
          --tpm backend.type=emulator,backend.version=2.0,model=tpm-crb \
          --vcpus 10,sockets=1,cores=5,threads=2 \
          --xml ./cputune/shares=512 \
          --memory 32768 \
          --memorybacking source.type=memfd,access.mode=shared \
          --disk size=500,format=qcow2,bus=sata \
          --check disk_size=off \
          --cdrom "$iso" \
          --disk ${pkgs.virtio-win.src},device=cdrom,bus=sata \
          --network network=default,model=e1000e \
          --channel unix,target.type=virtio,target.name=org.qemu.guest_agent.0 \
          --filesystem type=mount,accessmode=passthrough,driver.type=virtiofs,source.dir="$ue/Veloverse/Content",target.dir=veloverse-content,readonly=yes \
          --clock offset=utc \
          --graphics spice \
          --video qxl \
          --noautoconsole

        echo "created VM '${name}'; open it with virt-manager to install Windows"
      '';
    })
  ];
}
