# Amber's Nix binary cache

Harmonia serves paths directly from amber's `/nix/store`. It does not keep a
separate copy: once amber's garbage collector removes a path, the cache no
longer serves it.

1. On amber, generate the key **once**:

   ```sh
   sudo sh -c 'umask 077; nix-store --generate-binary-cache-key amber.snapper-pride.ts.net-1 /etc/nix/harmonia.pem /etc/nix/harmonia.pem.pub'
   ```

   Keep `/etc/nix/harmonia.pem` root-only and out of Git and the Nix store.
   Systemd passes it to Harmonia as a credential. Back it up securely; don't
   regenerate it during routine deploys. The cache stays off until the key
   exists. If amber already activated this configuration, run
   `sudo systemctl start harmonia.socket` after generating the key.

2. If not already enrolled, run `sudo tailscale up` on amber, ava, and kyoko
   and sign them in to the same tailnet. Ensure MagicDNS is enabled so clients
   can resolve `amber.snapper-pride.ts.net`. If the tailnet policy restricts
   traffic, allow ava and kyoko to reach amber on TCP port 5000. No additional
   NixOS firewall opening is needed: `common.nix` already trusts
   `tailscale0`. Do not open TCP port 5000 on LAN/WAN interfaces.

3. Read **only** the public key with `sudo cat /etc/nix/harmonia.pem.pub` on
   amber. Paste the entire line into the commented `trusted-public-keys`
   entry in `modules/amber-cache-client.nix` and uncomment both
   `substituters` and `trusted-public-keys` before deploying that config
   to ava and kyoko. Keep signature verification enabled. After
   deployment, check connectivity from a client with
   `curl --fail http://amber.snapper-pride.ts.net:5000/nix-cache-info`.

## Optional remote builder

The cache does not send builds to amber. To opt in on ava or kyoko, set
`nix.distributedBuilds = true` and add a `nix.buildMachines` entry targeting
`amber.snapper-pride.ts.net` with `protocol = "ssh-ng"`. Configure a dedicated
SSH identity usable by the client Nix daemon, verify amber's SSH host key, and
authorize only the designated builder account on amber.
