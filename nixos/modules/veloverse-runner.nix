{ pkgs, ... }:

# Self-hosted Linux GitHub Actions runner for Veloverse/Veloverse releases
# (the linux and publish jobs of veloverse/.github/workflows/release.yml). Runs as jamison so it can
# reach rootless Docker (`ghcr.io/jmelahman/unreal-devcontainer:latest`),
# the Unreal folder under `/home/jamison/.cache`, and the host's Ed25519 release signing key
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
      VELOVERSE_UE_DDC_VOLUME = "opencycle-ue-ddc";
    };
    extraPackages = with pkgs; [
      coreutils
      curl
      docker
      gh
      git
      gnutar
      go
      procps
      python3
      xz
    ];
    serviceOverrides = {
      ProtectHome = false;
      ReadWritePaths = [
        "/run/user/1000"
        # The Unreal folder before and after veloverse/scripts/move_cache.py; the release
        # workflow picks one. "-" lets either be missing. Restart the runner after the move.
        "-/home/jamison/.cache/veloverse"
        "-/home/jamison/.cache/opencycle"
      ];
    };
  };
}
