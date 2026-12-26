# Veloverse v1.1 on Steam (App ID 5971810)

## Build, depots and store facts

No images here, so no sizes in pixels. The Credits still (1920x1080) is attached to the ticket.

| File | What it is |
| --- | --- |
| `make_depot.py` | Turns a packaged build into a depot folder: `python3 steam-release/make_depot.py PACKAGE`. PACKAGE is a `Linux` or `Windows` folder from packaging; the result goes in `depots/linux/` or `depots/windows/` (ignored by git). Hard-links files so it takes no extra disk space, copying only across filesystems or to make a non-executable game binary executable without touching the package. |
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

## Store screenshots

In `screenshots/`, numbered in store order; there is no 12. All are 2560x1440 PNG frames of the
game at Epic quality, unretouched. The rides show the normal HUD, 09 and 11 from the Cockpit view.
06 is the Stats page with a demo rider's data, not a ride.

| File | Scene | Tour metre | Time of day, weather | Seconds in | Extra flags |
| --- | --- | --- | --- | --- | --- |
| `01-coast-road.png` | Bay seen from the Greenwood road | 19475 | 2, 1 | 14 | `-RideSunPitch=34 -RideFogMul=2.6 -RideTreeCull=800` |
| `02-robopacers-bridge.png` | Group of RoboPacers on the bridge to Vael | 26750 | 1, 1 | 12 | `-RideSunYaw=-41 -RideSunPitch=16 -RidePacer=2 -RideFogMul=0.6`, camera `-17,0.6,4.6,3,58` |
| `03-the-moor.png` | The Moor | 62950 | 2, 1 | 28 | `-RideSunPitch=30 -RideTreeCull=900` |
| `04-rain-workout.png` | Sweet Spot workout in the rain | 71000 | 3, 3 | 24 | `-RideWorkout=Sweet -RideWorkoutSkip=593` |
| `05-greenwood.png` | Greenwood | 19475 | 2, 1 | 24 | as 01 |
| `06-stats-overview.png` | Stats page, Overview, Year | 14600 | 2, 1 | 13 | see below |
| `07-the-coast.png` | The Coast, Harbor Isle | 14600 | 2, 1 | 20 | `-RideTreeCull=900` |
| `08-harbor-lakefront.png` | Harbor lakefront and skyline | 72705 | 2, 1 | 12 | |
| `09-cockpit-greenwood.png` | Cockpit view, bay from the Greenwood road | 19475 | 2, 1 | 11 | as 01, `-RideView=1` |
| `10-frostholm-snow.png` | Snow falling on Frostholm | 40265 | 2, 3 | 12 | |
| `11-cockpit-vael-climb.png` | Cockpit view, climb in Vael | 33500 | 2, 1 | 10 | `-RideView=1` |
| `13-harbor-dusk.png` | Lakefront at dusk, lamps on | 73200 | 3, 1 | 20 | |

13 is the game's own Evening setting; there is no later time of day to choose, and a sun forced
below the horizon came out almost black.

To shoot one again, inside `vv` from `veloverse/`, as a kanban job on the `unreal` resource, after
`scripts/build_editor.sh` (09 and 11 take `-RideView=1` in place of `-RideView=2`):

    OC_CVARS=r.VolumetricRenderTarget=0 OC_RES=2560x1440 OC_TIMEOUT=500 OC_OUT=OUT \
      bash scripts/ride_test.sh 230 SECONDS METRE -RideView=2 -RideQuality=3 \
      -RideCVars=r.ScreenPercentage=100 -RideMotion=2 -RideSway -RideFtp=260 \
      -RideTimeOfDay=TIME -RideWeather=WEATHER -Benchmark -FPS=24 \
      "-ExecCmds=r.Streaming.FullyLoadUsedTextures 1,grass.CullDistanceScale 2.5" EXTRA

`OC_DRY_RUN=1 bash scripts/steam_shots.sh submit` prints the jobs that retake the ride pictures at
these settings, with a few seconds to choose from; without the variable it queues them. Rebase first.
The frames go to shared scratch, to be looked at before any replaces a file here.

The camera of 02 is `-RideCine=track,` and those numbers, with
`-RideClip=OUT/clip -RideClipStart=9999 -RideClipFrames=1 -RideClipHud=1`.

06 rides as the demo rider that `python3 scripts/make_demo_rides.py HOME` writes, up to that day. Run
the command above with `HOME=HOME XDG_CONFIG_HOME=HOME/.config` and the real `XDG_CACHE_HOME`,
shots at `12,13`, without `-RideFtp`, `-RideMotion` and `-RideSway`, and with
`-RideClip=OUT/clip -RideClipStart=12 -RideClipFrames=24 -RideClipMenu=stats`; the picture is the
last frame in `OUT/clip`.

## Capsules, library art and icons

Every file is in `art/`; [contact-sheet.jpg](contact-sheet.jpg) shows them together, including at
the sizes Steam displays them.

| File | Pixels | Format | For |
| --- | --- | --- | --- |
| `header_capsule.png` | 920x430 | PNG | Store header capsule |
| `small_capsule.png` | 462x174 | PNG | Store small capsule |
| `main_capsule.png` | 1232x706 | PNG | Store main capsule |
| `vertical_capsule.png` | 748x896 | PNG | Store vertical capsule |
| `page_background.png` | 1438x810 | PNG | Store page background; without it Steam uses a screenshot, HUD and all |
| `library_capsule.png` | 600x900 | PNG | Library capsule |
| `library_header.png` | 920x430 | PNG | Library header |
| `library_hero.png` | 3840x1240 | PNG | Library hero: no text or logo |
| `library_logo.png` | 1280x720 | PNG, transparent | Library logo, placed over the hero in Steamworks |
| `shortcut_icon.png` | 256x256 | PNG, transparent corners | Shortcut icon |
| `app_icon.jpg` | 184x184 | JPG | App icon |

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
| `vael-bridge.jpg` | 5, Vael bridge (group from behind) | 26750 | `-24, 0.3, 5.2, 4.2, 54` | 1 (morning) | `-41, 16` | `-RidePacer=2 -RideFogMul=0.6` | Header, small, main capsules; library header |
| `vael-valley.jpg` | 4, Vael valley (small silhouette) | 36200 | `-26, 2, 5.5, 5.2, 48` | 1 (early morning) | `144, 15` | default fog | Vertical and library capsules |
| `vael-valley-hero.jpg` | 4, Vael valley (wider hero shot) | 36200 | `-32, 2, 5.5, 4.8, 54` | 1 (early morning) | `144, 15` | default fog | Library hero |

On upload Steam asks you to confirm that each logo is legible and covers at least a third of the
image (most of it on the small capsule); `test_steam_art.py` checks the third.

The title is set in Fraunces (`fonts/`, SIL Open Font License).

## Gameplay trailer

Step 1 (shot list, dry-run capture and cut scripts) lives in [trailer/SHOTS.md](trailer/SHOTS.md),
driven by [scripts/build_trailer.py](../scripts/build_trailer.py) (`--steam`) and
[scripts/capture_steam_trailer.sh](../scripts/capture_steam_trailer.sh).

| Deliverable | Pixels | Format | Status |
| --- | --- | --- | --- |
| `trailer/veloverse_steam_1080p.mp4` | 1920x1080 | MP4, 30 fps, H.264 High (8,544 kbps) / AAC 48 kHz stereo (274 kbps), 8,827 kbps total, 63.1 MB, 59.97 s | Captured and cut (all 13 shots inspected at full size; `ffprobe.txt` and `contact-sheet.jpg` attached to ticket) |

Still missing:

- Upload to Steamworks.

## Steam Cloud (Auto-Cloud)

Progress follows the rider between PCs via **Steam Auto-Cloud** (no Steam Cloud API code needed).
The game stores rider data in `%LOCALAPPDATA%\Veloverse` on Windows and `~/.config/Veloverse`
(or `$XDG_CONFIG_HOME/Veloverse`) on Linux (`FRideProfile::Folder`).

Machine-specific settings (`graphics_quality`, `upscaling`, `tune_graphics`, `grass_reach`,
`hud_scale`, `fps`) live in `device.json` (not synced). On first start with a pre-split
`profile.json` and no `device.json`, the game migrates those keys (and legacy `grass`) into
`device.json` and removes them from `profile.json`. If a synced `profile.json` arrives on a new
PC with no `device.json`, those six settings start at defaults. If `device.json` already exists,
it always wins over any stale keys in `profile.json`.

### Steamworks settings

Enter these in **Steamworks > Application > Steam Cloud** (set the Workshop Cloud quota at the
same time):

**Auto-Cloud Root Paths** — five separate patterns (never use `*` on the `Veloverse` root itself):

| Root | Subdirectory | Pattern | OS | Matches |
| --- | --- | --- | --- | --- |
| `WinAppDataLocal` | `Veloverse` | `profile.json` | Cross-Platform | XP, FTP, weight, theme, kit, goal, panel, audio, plan, `last_map` |
| `WinAppDataLocal` | `Veloverse` | `segments.json` | Cross-Platform | Climb segment history and PR ghosts |
| `WinAppDataLocal` | `Veloverse` | `CustomRoutes.json` | Cross-Platform | Rider-created custom routes |
| `WinAppDataLocal` | `Veloverse/Workouts` | `*` | Cross-Platform | Custom workouts (`Workouts/*`: `.zwo`, `.erg`, `.mrc`) |
| `WinAppDataLocal` | `Veloverse/Rides` | `*` | Cross-Platform | Saved rides (`Rides/*`: `.json`, `.fit`, optional `.gpx`) |

Steam matches `Pattern` against filenames inside `Subdirectory` rather than relative paths with
slashes, so `Workouts/*` and `Rides/*` are entered with `Veloverse/Workouts` and `Veloverse/Rides`
as the `Subdirectory` and `*` as the `Pattern`.

**Root Override (Linux)** — maps all five Windows rules onto `~/.config/Veloverse`:

| Original Root | OS | New Root | Add/Replace Path | Replace Path |
| --- | --- | --- | --- | --- |
| `WinAppDataLocal` | `Linux` | `LinuxHome` | `.config` | **Unchecked (No)** |

With **Replace Path** unchecked, `.config` is inserted between `LinuxHome` and each original
subdirectory (`Veloverse` → `~/.config/Veloverse`, `Veloverse/Workouts` →
`~/.config/Veloverse/Workouts`, `Veloverse/Rides` → `~/.config/Veloverse/Rides`). After saving,
verify Steam creates `steam_autocloud.vdf` in all three Linux directories; Steam Auto-Cloud
cannot follow a custom `XDG_CONFIG_HOME`.

The game ignores `steam_autocloud.vdf` everywhere (`FRideRecorder::History` reads `*.json`,
`FRideRecorder::ImportRides` reads `*.fit`/`*.gpx`, `ARidePawn::WorkoutLibrary` accepts only
`.zwo`/`.erg`/`.mrc`, and `segments.json` / `CustomRoutes.json` are opened by exact filename).

### Must NOT sync

Never add a pattern that covers the whole `Veloverse` folder. These files stay per-PC:

- `strava.json` (Strava OAuth login/tokens)
- `bridge_key.pem` (phone bridge TLS private key)
- `bridge_cert.pem` (phone bridge TLS certificate)
- `bridge_ip.txt` (local LAN address)
- `bluetooth.json` (paired trainer / heart-rate strap)
- `running.lock` (local lock file)
- `device.json` (local graphics settings: `graphics_quality`, `upscaling`, `tune_graphics`, `grass_reach`, `hud_scale`, `fps`)

### Suggested quota (and math)

- **Byte quota per user:** `500 MB` (`524288000` bytes)
- **File quota per user:** `6000` files

How the sum works out:

- Measured real rides today: **72 rides = 5.3 MB** (~**74 KB/ride**). Each saved ride writes **2
  files** (`<when>.json` and `<when>.fit`); exporting GPX adds a **3rd file** (`<when>.gpx`).
- Heavy stress point (`scripts/make_demo_rides.py`): 48 × ~1.5 h rides = **11.74 MB** JSON alone
  (~**245 KB/ride** JSON; budget ~**250 KB/ride** with `.fit`/`.gpx`).
- Non-ride files: `profile.json` (~1 KB, 1 file), `segments.json` (~54 KB in the 48-ride demo;
  budget 2 MB, 1 file), `CustomRoutes.json` (budget 1 MB, 1 file), custom workouts (budget 500
  files at ~5 KB = 2.5 MB).
- Over ~1,500 rides (5 rides/week × ~5.7 years):
  - At measured ~74 KB/ride: `1,500 × 74 KB + 5.5 MB ≈ 117 MB`
  - At heavy ~250 KB/ride: `1,500 × 250 KB + 5.5 MB ≈ 381 MB`
  - Worst-case file count (every ride exported to `.gpx`): `1,500 × 3 + 500 + 3 = 5,003 files`
- `500 MB` / `6000` files leaves comfortable headroom for growth and Steam Workshop uploads (set
  the Workshop Cloud quota at the same time in Steamworks).
