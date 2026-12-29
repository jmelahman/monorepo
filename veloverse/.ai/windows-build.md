# The Windows build

A self-hosted GitHub runner on a Windows VM builds Veloverse for Windows, with
`scripts/windows/build.ps1` in two modes:

- **compile**: builds the C++ module, Win64 Development, straight from the checkout. It needs no
  Content and takes minutes. `.github/workflows/windows.yml` runs it on every push to `master`
  that touches `Veloverse/Source`, the `.uproject` or the Windows build itself.
- **package**: mirrors the host's `Veloverse/Content` from a read-only virtiofs share (`V:\`)
  into a persistent workspace, lays the checkout's Source, Config, `.uproject`, cursors, icon font
  and audio over it, as `package_snapshot.sh` does, and runs BuildCookRun for Win64. Start it by
  hand with mode `package` (Actions, windows, Run workflow).

The code comes from the commit, but the Content is whatever is in amber's
`~/.cache/veloverse/Veloverse/Content` (`opencycle` until
`scripts/move_cache.py` has run) when the job starts (R2 was retired on 5 Dec). Don't save in
the editor while a package build cooks. A cold Windows cook takes about three hours; with the cook
cache warm it takes minutes.

Output stays on the VM, in `C:\veloverse\out\<version>\`: `Windows\` is the game, `symbols\` its
debug symbols. Players get it from Steam: see
[steam-release/README.md](../steam-release/README.md).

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
5. **Tools:** in PowerShell, run `winget install Git.Git`. winget doesn't run as SYSTEM, so over
   the guest agent use Git's signed installer instead.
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
- **Disk, again:** Content lives twice on amber (the host's, and the mirror inside the qcow2). The
  first, cold package needs roughly 150 GB free on `/`. With Content (45.6 GB), the derived-data
  cache (16.4 GB) and Intermediate warm in the guest (25 Dec), only what changed is copied in (1.4 GB
  then), and `vm_package.sh` asks for 25 GB free and stops below 12 GB.

## Quick Win64 compile check from the host

To check that a commit compiles and links for Win64 without pushing to GitHub, run
`scripts/windows/vm_compile.sh` inside one Unreal kanban job (the VM takes 32 GiB and cannot share
the host with an Unreal editor):

```bash
kanban job submit --resource unreal --expect 8m -- bash scripts/windows/vm_compile.sh
```

Pass an optional commit/ref argument (`scripts/windows/vm_compile.sh <ref>`) to check another
commit; it defaults to `HEAD`. It checks that the VM is shut off, the editor slot is free, and the
host has at least 34 GiB available (`VM_MIN_MEM_GB`), then starts `windows`, sends the commit's
`Veloverse/Source`, `Veloverse/Config`, `Veloverse/Veloverse.uproject` and
`scripts/windows/build.ps1` through the QEMU guest agent into `C:\veloverse\vm-compile`
(`VM_GUEST_DIR`), runs `build.ps1 -Mode compile` (reading `UE_ROOT` from `C:\actions-runner\.env`
when unset), prints errors/warnings and the log tail, removes `C:\veloverse\vm-compile` and runs
`Optimize-Volume -DriveLetter C -ReTrim` (even when the build fails), and shuts the VM down with
`virsh shutdown --mode agent`. It never calls `virsh destroy`, never changes VM settings, and never
adds a writable share.

## Package from the host

`scripts/windows/vm_package.sh [COMMIT]` packages a commit (default `HEAD`) and copies the game to
the host, inside one Unreal kanban job:

```bash
kanban job submit --resource unreal --expect 45m -- bash scripts/windows/vm_package.sh <commit>
```

It checks that `Content/Audio/sound_field.bin` matches the host `world_gen/ride_hub` content hashes before booting the VM (and `build.ps1` verifies `sound_field.bin` against `sound_field.stamp.json` inside the guest), starts the VM, stops the GitHub runner's service until the next boot (after any job the runner
has already taken, so a queued push build doesn't run beside the package), sends the commit's
project, and runs `build.ps1 -Mode package -Version 1.1.0` (`VM_VERSION`) in `C:\veloverse`. The
guest then serves `C:\veloverse\out\1.1.0` with Unreal's Python on its NAT address, behind a
firewall rule that lets only the host in and lasts as long as the copy. `vm_fetch.py` checks every
file's SHA-256. The result is `~/.cache/veloverse/out/package_win_<date>/` with `Windows/` (for
`steam-release/make_depot.py`), `symbols/`, `commit.txt` and `manifest.tsv`. The guest's copy is
then removed, C: trimmed and the VM shut down.

If the host's free disk falls below 12 GB (`VM_MIN_DISK_GB`), it stops the build or the copy and
shuts the VM down. After a failed copy the package stays in the VM: run it again for the same
commit with `VM_FETCH_ONLY=1` to copy without building.

The final v1.1.0 package (commit 81b78ba58, warm guest) took 582 s in all, 390 s of it packaging,
with 25 GB free on the host before and 22 GB after.

**The empty `out\1.0.0`:** the v1.0.0 tag run (7 Dec, run 47801145103) built the game
(`BUILD SUCCESSFUL`) and then failed while splitting the release zip (a `[char]` cast in a step
since removed). What is left in the folder is 0.4 GB in one file, which fits `Veloverse.pdb`, so
`Windows\` seems to have been removed afterwards (the folder last changed on 21 Dec). The script
lists the folder when it runs, to confirm.

## Start the package once

`scripts/windows/vm_smoke.sh [DEPOT]` (default `<cache>/steam/depots/windows`) starts the packaged
game in the VM, inside one Unreal kanban job:

```bash
kanban job submit --resource unreal --expect 14m -- bash scripts/windows/vm_smoke.sh
```

It attaches the depot folder to the running VM as a second read-only virtiofs share (`--live`, so
the definition is unchanged, and it diffs `dumpxml --inactive` to show that), mounts it as `W:` and
runs `Veloverse\Binaries\Win64\Veloverse.exe` as SYSTEM: a ride under `-nullrhi`, then the start
screen under software rendering (`-warp -RenderOffscreen`). Logs, screenshots and `run.txt` (the
exit code) land in the ticket's scratch folder (`VM_OUT`). Nothing is copied into the guest.
`-UserDir` moves `Saved` off the read-only share. The null run must exit 0; a WARP timeout
is acceptable only if that run wrote `menu_0_start.png`.

On 26 Dec, with the 81b78ba58 package:

- `null`: the DLLs loaded, the paks mounted, `L_World` loaded, a 30 s ride covered 180 m and the
  game exited 0.
- `warp`: the first-run start screen rendered (screenshot). WARP draws a frame in many seconds, so
  the menu tour gets no further before the 300 s limit.
- A ride under WARP (`VM_SMOKE_RUNS=ride`) ran 3.2 s of game time without a crash, and was stopped
  at 240 s before its screenshot reached the disk.
- The log has `Failed to load cursor 'Menu/Cursors/Arrow'` although the files are in the package;
  it may come from running offscreen (not checked).

**VC++ runtime:** `Veloverse.exe` imports `MSVCP140.dll`, `VCRUNTIME140.dll` and
`VCRUNTIME140_1.dll`, and the depot ships none of them. The VM has them (14.50, from Visual Studio),
so a start there does not show that a clean PC can start the game: Steam has to install the
Visual C++ x64 redistributable.

## First runs

1. In Actions, open windows, choose Run workflow, and pick mode `compile`. This checks the engine and
   Visual Studio, and whether the module builds for Win64. Trainers connect through `WinBleLink`
   there (Windows' own Bluetooth, C++/WinRT from the Windows SDK) in place of `BlueZLink`. The phone
   bridge, `PhoneLink`, uses Winsock there and keeps its certificate in the rider's profile folder
   (`%LOCALAPPDATA%\Veloverse`). Windows Firewall asks about the game the first time it listens: a
   phone can't reach it until it's allowed on private networks.
2. Run it with mode `package` and version `dev`. The first run pulls the full Content and builds a
   cold DDC, so it takes hours. Later runs fetch only what changed.
3. Run `C:\veloverse\out\dev\Windows\Veloverse.exe` and ride.
