{
  imports = [
    ./common.nix
    ./kanban-user.nix
  ];

  # Allow unprivileged processes to bind the DNS port.
  boot.kernel.sysctl."net.ipv4.ip_unprivileged_port_start" = 53;

  networking.firewall.allowedUDPPorts = [
    53
    41641
  ];
  networking.firewall.allowedTCPPorts = [
    53
    80
    443
    1985
    2222
  ];
}
