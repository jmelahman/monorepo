# Veloverse v1.1 on Steam (App ID 5971810)

## Build, depots and store facts

No images here, so no sizes in pixels. The Credits still (1920x1080) is attached to the ticket.

| File | What it is |
| --- | --- |
| `make_depot.py` | Turns a packaged build into a depot folder: `python3 steam-release/make_depot.py PACKAGE`. PACKAGE is a `Linux` or `Windows` folder from packaging; the result goes in `depots/linux/` or `depots/windows/` (ignored by git). |
| `test_make_depot.py` | Its tests, on made-up packages. |
| `steampipe/app_build_5971810.vdf` | SteamPipe build script for the app. Sets no branch live. |
| `steampipe/depot_build_5971811.vdf` | Windows x64 depot, from `depots/windows/`. |
| `steampipe/depot_build_5971812.vdf` | Linux x86-64 depot, from `depots/linux/`. |
| `STORE-FACTS.md` | Launch options, redistributables, specs, controllers, AI content, licences, changes since v1.0.0, accounts. |
| `THIRD-PARTY-ASSETS.md` | The licence recorded for every entry of `assets.lock.toml`. |

The folder holds the game only: no launcher, installer, debug symbols or saved rides. It adds
`Veloverse/SteamBuild.txt`, which turns the game's own update check and upgrade button off.
Package from this code or later: an older build ignores the file and still checks for updates.

## Packaging

Steam is the only place new versions come from. Build each platform from the same commit:

- **Linux**, on the host, from `veloverse/`: `bash scripts/package_job.sh`, run as a kanban job
  (its header shows the command). It packages and smoke-tests; the game is in
  `out/package_<date>/Linux` under the Unreal folder (`bash scripts/cache_dir.sh` prints it).
  `scripts/package_snapshot.sh`, inside `vv`, packages without the checks, into `out/package_snap`.
- **Windows**, on the VM ([.ai/windows-build.md](../.ai/windows-build.md)): in Actions, run the
  `windows` workflow in mode `package`, or run
  `scripts\windows\build.ps1 -Mode package -Version 1.1.0`. The game is in
  `C:\veloverse\out\<version>\Windows`. Nothing copies it off the VM: do that by hand, without
  adding a writable share.

Then run `make_depot.py` on each of the two folders.

## Uploading

To upload (by the account holder; nothing here logs in, stores credentials or uploads):
build both folders, then run `steamcmd +login <account> +run_app_build <full path to
steampipe/app_build_5971810.vdf> +quit`, and set the build live in Steamworks. Both depot folders
must exist, or remove the missing depot's line from the app script.

Still missing:

- Packages of v1.1.0 for both platforms. The script has run only on the Linux package of 23
  December, which predates the Steam switch. No Windows package was available, so the Windows
  folder is untested.
- A launch through Steam on either platform. Nothing has been uploaded.
- The unknowns listed at the end of `STORE-FACTS.md`.
