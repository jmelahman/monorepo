{
  nix.settings = {
    substituters = [ "http://amber.snapper-pride.ts.net:5000" ];
    # After provisioning amber, uncomment and paste the actual public key.
    # trusted-public-keys = [ "amber.snapper-pride.ts.net-1:<PUBLIC_KEY>" ];
  };
}
