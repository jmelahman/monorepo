{ pkgs, ... }:

# Self-hosted Linux GitHub Actions runner for Veloverse/Veloverse releases
# (veloverse/.github/workflows/release-linux.yml). Runs as jamison so it can
# reach rootless Docker (`ghcr.io/jmelahman/unreal-devcontainer:latest`),
# `/home/jamison/.cache/opencycle`, and the host's Ed25519 release signing key
# (~/.config/veloverse/release-signing.key).
#
# One-time setup before `nixos-rebuild switch`:
#   veloverse/scripts/linux/register-runner.sh
# (configures the Veloverse runner group and writes ~/.config/veloverse/runner-token).
{
  services.github-runners.veloverse = {
    enable = true;
    name = "veloverse-linux";
    url = "https://github.com/Veloverse";
    tokenFile = "/home/jamison/.config/veloverse/runner-token";
    user = "jamison";
    group = "users";
    replace = true;
    extraLabels = [ "X64" ];
    extraEnvironment = {
      DOCKER_HOST = "unix:///run/user/1000/docker.sock";
      VELOVERSE_UE_IMAGE = "ghcr.io/jmelahman/unreal-devcontainer:latest";
      VELOVERSE_UE_DIR = "/home/jamison/.cache/opencycle";
      VELOVERSE_UE_DDC_VOLUME = "opencycle-ue-ddc";
      VELOVERSE_SIGN_KEY = "/home/jamison/.config/veloverse/release-signing.key";
    };
    extraPackages = with pkgs; [
      coreutils
      curl
      docker
      gh
      git
      gnutar
      go
      openssl
      procps
      python3
      xz
    ];
    serviceOverrides = {
      ProtectHome = false;
      ReadWritePaths = [
        "/run/user/1000"
        "/home/jamison/.cache/opencycle"
      ];
    };
  };
}
