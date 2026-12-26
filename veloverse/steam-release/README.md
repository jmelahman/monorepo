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

The folder holds the game only: no launcher, installer, debug symbols or saved rides.
Package from this code or later: an older build still checks GitHub for updates.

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

## Capsules, library art and icons

Every file is in `art/`; [contact-sheet.jpg](contact-sheet.jpg) shows them together, including at
the sizes Steam displays them.

| File | Pixels | Format | For |
| --- | --- | --- | --- |
| `header_capsule.png` | 920x430 | PNG | Store header capsule |
| `small_capsule.png` | 462x174 | PNG | Store small capsule |
| `main_capsule.png` | 1232x706 | PNG | Store main capsule |
| `vertical_capsule.png` | 748x896 | PNG | Store vertical capsule |
| `library_capsule.png` | 600x900 | PNG | Library capsule |
| `library_header.png` | 920x430 | PNG | Library header |
| `library_hero.png` | 3840x1240 | PNG | Library hero: no text or logo |
| `library_logo.png` | 1280x720 | PNG, transparent | Library logo, placed over the hero in Steamworks |
| `shortcut_icon.png` | 256x256 | PNG, transparent corners | Shortcut icon |
| `app_icon.jpg` | 184x184 | JPG | App icon |

Still missing:

- The user's approval of the look.
- A slightly wider capture of Vael bridge if breathing room is wanted below the rear wheel of the
  trailing green-jersey rider (it touches the bottom edge of `vael-bridge.jpg` itself; the crops
  keep the full height down to `y=2160` so nothing more is cut).
- A wider capture of Vael valley if the entire rider must sit inside the hero's central 860x380
  safe area (`vael-valley.jpg` has only 207 px below the rear wheel while the rider is 271 px tall,
  so in a pure crop the helmet enters the box at `y=762` and the rear wheel sits at `y=1033`).

### Rebuild

From `veloverse/`, inside `nix develop`:

    python3 scripts/steam_art.py          # builds, checks and writes the contact sheet
    python3 scripts/steam_art.py --check  # only checks

To use new captures, save them in `captures/` under the same names and rebuild. `LAYOUTS` in
[steam_art.py](../scripts/steam_art.py) holds each file's own framing, title position and grade
(`haze`, `shadows`, `gain`, `contrast`, `warm`, `colour`); adjust `focus` if the rider sits
elsewhere in the new capture. `BRIDGE_GRADE` lifts haze and warms the morning light on scene 5;
`VALLEY_GRADE` opens the darkest tree shadows on scene 4 so small sizes keep foliage detail.

The captures are 3840x2160 at Epic quality, clear weather (HUD off, sixth frame written).
Camera is `-RideCine=track,forward,right,up,look_height,fov` in metres from the rider; sun is
`-RideSunYaw` and `-RideSunPitch`.

| Capture | Scene | Tour metre | Camera | Time of day | Sun | Extra | Used in |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `vael-bridge.jpg` | 5, Vael bridge (group from behind) | 26750 | `-20, 0.3, 4.8, 4.2, 54` | 1 (morning) | `-41, 16` | `-RidePacer=2 -RideFogMul=0.6` | Header, small, main capsules; library header |
| `vael-valley.jpg` | 4, Vael valley (small silhouette) | 36200 | `-26, 2, 5.5, 5.2, 48` | 1 (early morning) | `144, 15` | default fog | Vertical and library capsules; library hero |

The title is set in Fraunces (`fonts/`, SIL Open Font License).
