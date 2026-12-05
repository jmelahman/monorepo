# The Windows build

A self-hosted GitHub runner on a Windows VM builds Veloverse for Windows.
`.github/workflows/windows.yml` runs `scripts/windows/build.ps1` on it in two modes:

- **compile**: builds the C++ module, Win64 Development, straight from the checkout. It needs no
  Content and takes minutes. It runs on every push to `main` that touches `VeloverseUE/Source`, the
  `.uproject` or the Windows build itself.
- **package**: pulls `VeloverseUE/` from R2 into a persistent workspace, lays the checkout's
  Source, Config, `.uproject`, cursors, icon font and audio over it, as `package_snapshot.sh`
  does, runs BuildCookRun for Win64 and wraps the result in the NSIS installer. It runs for a `v*`
  tag, or when you start the workflow by hand with mode `package` (Actions, windows, Run workflow).

The code comes from the commit, but the Content comes from whatever `scripts/r2_sync.sh push` last
sent from the Linux box. Push before you tag.

Output stays on the VM, in `C:\veloverse\out\<version>\`: `Windows\` is the game, and
`Veloverse-Setup-<version>.exe` is the installer. Nothing is uploaded: the repository is public, and
Fab's licence forbids republishing the Megascans outside a game.

## Setting up the VM

1. **Disk:** give it at least 250 GB free. Content is tens of GB, and the DDC and each build's
   output take tens more.
2. **Long paths:** Unreal's paths overrun 260 characters. In an admin PowerShell, run
   `Set-ItemProperty HKLM:\SYSTEM\CurrentControlSet\Control\FileSystem LongPathsEnabled 1`, then
   run `git config --system core.longpaths true` once Git is installed.
3. **Visual Studio:** install Visual Studio 2022 (Community or Build Tools) with the workload
   "Game development with C++". Add the MSVC toolset and Windows SDK that Epic's 5.8 release notes
   ask for, and the .NET desktop build tools.
4. **Unreal Engine 5.8:** install it from the Epic Games Launcher, or build it from source. The
   default path is `C:\Program Files\Epic Games\UE_5.8`; set `UE_ROOT` (step 8) if yours differs.
   The Linux box uses Epic's container image, so keep the two on the same 5.8 release.
5. **Tools:** in PowerShell, run
   `winget install Git.Git Rclone.Rclone NSIS.NSIS`, and put NSIS on `PATH` (or leave it in
   `C:\Program Files (x86)\NSIS`, where the build also looks).
6. **R2 key:** create a **read-only** R2 API token for the bucket `veloverse-sync`. Write it to a
   file that only the runner's account can read, for example `C:\veloverse\r2.env`, in the same
   format as `r2_sync.sh` uses:

   ```
   R2_ACCOUNT_ID=...
   R2_ACCESS_KEY_ID=...
   R2_SECRET_ACCESS_KEY=...
   R2_BUCKET=veloverse-sync
   ```

   The script hands the key to rclone through the environment, so it never reaches a config file
   or the job log. Keep it off GitHub: the runner reads it from disk.
7. **Runner:** in the repository, go to Settings, Actions, Runners, New self-hosted runner,
   Windows x64. Follow its download steps into `C:\actions-runner` (a short path), then configure
   it as a service:

   ```
   .\config.cmd --url https://github.com/<owner>/<repo> --token <token> `
       --runasservice --work C:\actions-runner\_work
   ```

   The workflow asks for `[self-hosted, Windows, X64]`, the labels every Windows runner gets, so
   don't register a second Windows runner with the repository.

   The service runs as `NETWORK SERVICE` unless you give it an account. Let that account write to
   `C:\veloverse` and `C:\actions-runner`, and read `C:\veloverse\r2.env`.
8. **Runner environment:** create `C:\actions-runner\.env`. The runner reads it at start, and each
   job gets the variables:

   ```
   R2_ENV=C:\veloverse\r2.env
   VELOVERSE_WORK=C:\veloverse
   UE_ROOT=C:\Program Files\Epic Games\UE_5.8
   ```

   Restart the service after you edit the file.
9. **Defender (optional, but much faster):** exclude `C:\veloverse`, `C:\actions-runner` and the
   engine folder from real-time scanning. Cooking writes hundreds of thousands of files.
10. **Approvals (required):** the repository is public, and pull requests from forks could otherwise
    run code on this VM. In Settings, Actions, General, under "Approval for running fork pull request
    workflows from contributors", choose **Require approval for all external contributors**. The
    workflow itself never runs on `pull_request`, but a fork could add a workflow that does.

## First runs

1. In Actions, open windows, choose Run workflow, and pick mode `compile`. This checks the engine and
   Visual Studio, and whether the module builds for Win64. The Linux-only parts are guarded:
   `PhoneLink` and `RideRecord` by `PLATFORM_LINUX`, and `BlueZLink` loads libdbus at run time, so on
   Windows it finds no trainer.
2. Run it with mode `package` and version `dev`. The first run pulls the full Content and builds a
   cold DDC, so it takes hours. Later runs fetch only what changed.
3. Install `C:\veloverse\out\dev\Veloverse-Setup-dev.exe` and ride.

## Moving to the veloverse organisation

When the repository moves to `github.com/veloverse`, register the runner with the organisation
instead:

1. Run `.\config.cmd remove --token <removal token>` from the old runner page.
2. Configure it again with `--url https://github.com/veloverse` and a token from the organisation's
   Settings, Actions, Runners page.
3. Organisation runners don't serve public repositories by default. In the runner group's settings,
   allow public repositories and limit the group to the Veloverse repository.
