# The Windows build

A self-hosted GitHub runner on a Windows VM builds Veloverse for Windows, with
`scripts/windows/build.ps1` in two modes:

- **compile**: builds the C++ module, Win64 Development, straight from the checkout. It needs no
  Content and takes minutes. `.github/workflows/windows.yml` runs it on every push to `master`
  that touches `Veloverse/Source`, the `.uproject` or the Windows build itself.
- **package**: mirrors the host's `Veloverse/Content` from a read-only virtiofs share (`V:\`)
  into a persistent workspace, lays the checkout's Source, Config, `.uproject`, cursors, icon font
  and audio over it, as `package_snapshot.sh` does, runs BuildCookRun for Win64, zips the game,
  splits the zip into < 1.8 GiB parts (GitHub Releases' limit is 2 GiB a file) and wraps the Go
  launcher in the NSIS `Veloverse-Setup.exe`. Start it by hand with mode `package` (Actions,
  windows, Run workflow) to try a build without releasing it.

**Releases** are `.github/workflows/release.yml`, on a `v*` tag (or by hand with the tag). The
Linux and Windows runners both live on amber, so its jobs run one after the other: `linux`
packages and writes an unsigned `latest.json`; `windows` packages on the VM; `windows-upload`
attaches the Windows parts, `windows-platform.json` and Setup.exe to the tag's release (a draft if
it's new); `publish` waits for the one approval (environment `release`), merges the Windows half
into `latest.json`, signs it, checks it with the new launcher's embedded keys, uploads the Linux
files and publishes. A cold Windows cook takes about three hours; with the cook cache warm, the
Windows half takes minutes.

The code comes from the commit, but the Content is whatever is in amber's
`~/.cache/veloverse/Veloverse/Content` (`opencycle` until
`scripts/move_cache.py` has run) when the job starts (R2 was retired on 5 Dec). Don't save in
the editor while a package build cooks.

Output stays on the VM, in `C:\veloverse\out\<version>\`: `Windows\` is the game, `parts\` what
goes on the release. The installer is per-user, with shortcuts and an uninstaller; it downloads and
checks the parts. The repository is public, so anyone can download a published release: it carries
the game as Fab's licence allows it, never the raw assets. The installer isn't code-signed yet, so
SmartScreen asks players to choose "Run anyway".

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
   The Linux box uses Epic's container image, so keep the two on the same 5.8 release. The launcher
   may put it under your profile (`C:\Users\<you>\Epic Games\UE_5.8`, as on our VM), which the
   runner's account can't read until you grant it: `icacls "<engine>" /grant "*S-1-5-20:(OI)(CI)RX"` (S-1-5-20 is `NETWORK SERVICE`).
   BuildCookRun also writes all over the engine: `Engine\Programs\AutomationTool\Saved` and
   `Engine\Saved` at the start (exit 25), and `Engine\Intermediate\Build\BuildCookRun` when
   staging begins, after a three-hour cold cook. So grant Modify on the whole `Engine` folder:
   `icacls "<engine>\Engine" /grant "*S-1-5-20:(OI)(CI)M" /T /C /Q` (about 6 minutes).
   That account still can't list the profile above it, which breaks Unreal Build Accelerator, so
   `build.ps1` builds with `-NoUBA`.
5. **Tools:** in PowerShell, run
   `winget install Git.Git NSIS.NSIS GoLang.Go`, and put NSIS and Go on the **machine** `PATH`, so
   the runner's service sees them (the build also looks for NSIS in `C:\Program Files (x86)\NSIS`).
   A release tag fails without both: Go builds the launcher, NSIS the Setup.exe. winget doesn't run
   as SYSTEM, so over the guest agent install Go from go.dev's signed MSI instead.
6. **Content share:** give the domain a read-only virtiofs share of the host's Content with tag
   `veloverse-content` (`windows-vm-create` does). In the guest: install the virtio-fs driver
   (`pnputil /add-driver E:\viofs\w11\amd64\viofs.inf /install`), install WinFsp (its signed MSI
   from github.com/winfsp/winfsp), set `HKLM\SOFTWARE\VirtIO-FS` `MountPoint` to `V:`, and point
   the `VirtioFsSvc` service at `virtiofs.exe` from `viofs\w11\amd64`, depending on
   `WinFsp.Launcher`, auto start. `build.ps1` falls back to R2 (`R2_ENV`, a credentials file) or
   to the Content already in the workspace when `V:\` isn't mounted.
7. **Runner:** register it with the organisation. On our VM, unpack the runner into
   `C:\actions-runner`, then run `scripts/windows/register-runner.sh` on the host (it needs gh's
   `admin:org` scope). It does the rest of this step through the guest agent and never prints the
   token. By hand: go to github.com/Veloverse, Settings, Actions,
   Runners, New runner, New self-hosted runner, Windows x64. Follow its download steps into
   `C:\actions-runner` (a short path), then configure it as a service:

   ```
   .\config.cmd --url https://github.com/Veloverse --token <token> `
       --runasservice --work C:\actions-runner\_work
   ```

   Organisation runners don't serve public repositories by default. In Settings, Actions, Runner
   groups, Default, allow public repositories, and limit the group to `Veloverse/Veloverse`. The
   workflow asks for `[self-hosted, Windows, X64]`, the labels every Windows runner gets, so give
   the organisation only one Windows runner.

   The service runs as `NETWORK SERVICE` unless you give it an account. Let that account write to
   `C:\veloverse` and `C:\actions-runner`.
8. **Runner environment:** create `C:\actions-runner\.env`. The runner reads it at start, and each
   job gets the variables:

   ```
   VELOVERSE_WORK=C:\veloverse
   UE_ROOT=C:\Program Files\Epic Games\UE_5.8
   ```

   Restart the service after you edit the file.
9. **Defender (optional, but much faster):** exclude `C:\veloverse`, `C:\actions-runner` and the
   engine folder from real-time scanning. Cooking writes hundreds of thousands of files.
10. **Approvals (required):** the repository is public, and pull requests from forks could otherwise
    run code on this VM. The workflow itself never runs on `pull_request`, but a fork could add a
    workflow that does. Terraform's GitHub provider can't set this, so set it once with:

    ```
    gh api -X PUT repos/Veloverse/Veloverse/actions/permissions/fork-pr-contributor-approval \
        -f approval_policy=all_external_contributors
    ```

## Our VM

It's the libvirt domain `windows` on amber, from `windows-vm-create` in
`nixos/modules/windows-vm.nix`: 10 vCPUs as one socket (Windows 11 Home uses only one socket, so
the default of a socket per vCPU leaves it a single core), 32 GiB and a 500 GiB disk.

- **Running it:** it doesn't autostart, so the runner is online only while you run the VM:
  `virsh -c qemu:///system start windows`, and
  `virsh -c qemu:///system shutdown windows --mode agent` when it's done building. The runner's
  service starts with Windows.
- **Memory:** it holds all 32 GiB from boot until shutdown, idle or not: Windows touches its
  memory soon after boot, and the shared memfd backing never gives any back. Stop the host's
  Unreal editor and llama-server before you start it, or the host runs out.
- **CPU:** up to 10 of the host's 16 threads, at half the default weight, so the host's own work
  wins when both are busy.
- **Disk:** the qcow2 in `/var/lib/libvirt/images` is sparse. It grows as the guest writes, up to
  500 GiB, and doesn't shrink, while the host's root filesystem has less than that free.
- **Clock:** the virtual RTC runs on UTC (`<clock offset='utc'>`) and Windows reads it that way
  (`RealTimeIsUniversal=1`), with `w32time` set to Automatic. With the RTC on host local time and
  the guest in another time zone, the clock was hours off after a boot, and GitHub refused the
  runner's session ("The token is not valid until ...").
- **Guest agent:** the `org.qemu.guest_agent.0` channel and qemu-ga let the host run commands in
  the guest as SYSTEM: `python3 -I scripts/windows/vm_exec.py [TIMEOUT_S] < script.ps1`.
- **Isolation:** the repository is public and QEMU runs as root, so the only host folder the VM
  sees is the Content, read-only over virtiofs (virtiofsd from a GC-rooted build at
  `~/.local/share/veloverse-vm/virtiofsd`). Never add a writable share.
- **Disk, again:** Content lives twice on amber (the host's, and the mirror inside the qcow2), so a
  package build needs roughly 150 GB free on `/`.

## First runs

1. In Actions, open windows, choose Run workflow, and pick mode `compile`. This checks the engine and
   Visual Studio, and whether the module builds for Win64. Trainers connect through `WinBleLink`
   there (Windows' own Bluetooth, C++/WinRT from the Windows SDK) in place of `BlueZLink`. The phone
   bridge, `PhoneLink`, uses Winsock there and keeps its certificate in the rider's profile folder
   (`%LOCALAPPDATA%\Veloverse`). Windows Firewall asks about the game the first time it listens: a
   phone can't reach it until it's allowed on private networks.
2. Run it with mode `package` and version `dev`. The first run pulls the full Content and builds a
   cold DDC, so it takes hours. Later runs fetch only what changed.
3. Install `C:\veloverse\out\dev\Veloverse-Setup-dev.exe` and ride.
