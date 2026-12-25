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
- The final v1.1 captures. These use the 23 December rider and bikes.
- A hero capture without the headlight's bright patch on the road, and with the tyres touching the
  road: on this coast bend (about 6190 m) the game draws the bike about 15 cm too high. The header
  and main capsules are cropped above the tyres to hide it.

### Rebuild

From `veloverse/`, inside `nix develop`:

    python3 scripts/steam_art.py          # builds, checks and writes the contact sheet
    python3 scripts/steam_art.py --check  # only checks

To use new captures, save them in `captures/` under the same names and rebuild. `LAYOUTS` in
[steam_art.py](../scripts/steam_art.py) holds each file's own framing, title position and grade;
adjust `focus` if the rider sits elsewhere in the new capture.

The captures are 3840x2160 at Epic quality, clear weather. Camera is metres forward, right and up
from the rider, the height it looks at, then its field of view; sun is the light's yaw and pitch.

| Capture | Tour metre | Camera | Time of day | Sun | Used in |
| --- | --- | --- | --- | --- | --- |
| `coast-morning.jpg` | 6110 | 5.2, 2.6, 0.9, 0.95, 38 | 1 | 279, 20 | Header capsule |
| `coast-evening.jpg` | 6110 | 5.2, 2.6, 0.9, 0.95, 38 | 3 | 279, 17 | Main capsule |
| `moor-coast.jpg` | 62960 | 5.2, 2.8, 0.9, 0.95, 40 | 1 | 218, 20 | Small and vertical capsules |
| `vael-bridge.jpg` | 27420 | -5.2, 1.9, 1.1, 1.75, 66 | 3 | 174, 16 | Library capsule |
| `frostholm-road.jpg` | 52820 | 6.0, 2.2, 0.7, 1.05, 40 | 1 | 297, 17 | Library header |
| `hero-coast.jpg` | 6110 | 13.0, 2.2, 2.0, 2.0, 58 | 3 | 279, 17 | Library hero |

The metre is where the ride starts; the frame used is the sixth one written. The title is set in
Fraunces (`fonts/`, SIL Open Font License).
