# Store facts, Veloverse 1.1.0 (App ID 5971810)

Only what the repository or a measurement shows. "Unknown" means nobody has checked.

## Launch options
| OS | Executable | Arguments |
| --- | --- | --- |
| Windows x64 (depot 5971811) | `Veloverse\Binaries\Win64\Veloverse.exe` | none |
| Linux x86-64 (depot 5971812) | `Veloverse/Binaries/Linux/Veloverse` | none |

The Linux executable started from its depot folder without arguments, outside Steam. Whether an
upload from Windows keeps its executable bit is unknown: upload the Linux depot from Linux.

## Redistributables
- Windows: Microsoft Visual C++ x64 redistributable (the depot leaves out Unreal's prerequisite
  installer). Needed: `Veloverse.exe` imports `MSVCP140.dll`, `VCRUNTIME140.dll` and
  `VCRUNTIME140_1.dll`, and the depot ships none of them, so set the redistributable in Steamworks.
  Anything else: unknown, not tried on a clean Windows.
- Linux: none set. Bluetooth loads the system's libdbus at run time. Behaviour in the Steam Linux
  Runtime: unknown.
- No Steamworks SDK integration and no Windows code signing. Never launched through Steam.

## Specs
Measured: Ryzen 9 8945HS, Radeon 780M integrated GPU, Linux (RADV, Mesa 26.3.0), 1920x1080
offscreen, 23 December Linux package, the flat first 1.1 km of The Grand Tour, average from 30 s.

| Preset | Average fps (range of 5 s readings) |
| --- | --- |
| Low | 40 (33-46) |
| Medium | 33 (30-35) |
| High | 22 (20-24) |
| Epic | 7 (5-10) |

Heavier places (forest, climbs) were not measured. At Epic the game process peaked at 2.2 GB of
RAM; whole-machine GPU memory peaked at 3.2 GB dedicated plus 8.3 GB shared.

| | Minimum (estimate) | Recommended (estimate) |
| --- | --- | --- |
| OS | Windows 10/11 x64; a current x86-64 Linux with Vulkan | same |
| CPU | 6-core desktop or laptop CPU | 8-core |
| Memory | 16 GB | 32 GB |
| GPU | Radeon 780M class (Low, about 40 fps: measured on Linux only), DirectX 12 or Vulkan SM6 | RTX 3060 / RX 6600 class, 8 GB |
| Disk | 8 GB | 8 GB, SSD |

- Disk, Linux: 6,979,385,644 bytes in the depot folder (**measured**, 23 December package).
- Disk, Windows: about 7 GB (**estimate**). Download size: unknown.
- Windows performance: unknown.

## Controllers
From the input code (`RideMenu.cpp`, `RidePawn.cpp`); not tried with a physical controller.
- Works: menus (D-pad or left stick, A select, B or Start back); Start pauses a ride.
- Keyboard or mouse only: watts without a trainer, junction turns, view and dock keys, looking
  around, workout skip and intensity, answering the graphics offer, typing names and Strava fields.
- So: partial controller support at most.

## Trainers
Linux Bluetooth, and the phone page as a bridge. Windows trainer support is written and compiled
but untested (see `WINDOWS-TRAINER-TEST.md`).

## Network and accounts
- No account needed. Strava is optional (ride upload, set up in Settings).
- The phone page is served on the local network (HTTP 8765, HTTPS 8443); Windows may show a
  firewall prompt.
- The game does no update check: new versions come from Steam.

## AI content (for Steam's disclosure)
- **Suno** (AI-generated): menu music, ride cues and some interface sounds
  (`docs/audio/suno-tracks.md`, `sound-effects.md`).
- **AI coding assistants**: the code, including the world, bike and rider scripts, was written with
  them.
- Nothing is AI-generated while playing.
- **Fab packs:** no local record (download manifest, summaries, `assets.lock.toml`) labels a shipped
  Fab pack as made with AI. The records have no field for it, so this does not prove none is; check
  the listings. The one AI note found, "Victorian Street - Free" (scripts written with Claude), was
  not found in the package or referenced by the scripts.

## Licences and attribution
- Sounds, with author, licence and change: `Veloverse/Content/Audio/CREDITS.txt` (CC0 and CC BY
  4.0), also in Settings > Credits.
- Birch trees: "Five Birch trees pack (lowpoly, LODs)", LOLIPOP, CC BY 4.0,
  https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29 (textures repacked, lower LODs
  dropped).
- **Needs confirming: DZ Sample Trees** (DropZone Studios,
  https://www.fab.com/listings/7c95ac5f-246e-42fb-9d2a-4807db87f69d). Project notes and the Credits
  page say CC BY 4.0, but the Fab page shows its licence terms as "-".
- Fonts: Fraunces, Source Serif 4, Inter (OFL 1.1); icons: Lucide (ISC). Texts in `Veloverse/Fonts/`.
- Poly Haven: CC0. MakeHuman/MPFB rider data: CC0 (`rider/README.md`).
- OpenSSL (Apache 2.0) is linked; FreeType is credited in the package's notices. Unreal Engine's
  EULA and notice requirements: not checked.
- The project's own code: MIT.
- Fab and engine assets on the download list: `THIRD-PARTY-ASSETS.md`.

### What the 23 December package holds
From UnrealPak's listing of its containers, matched by asset name. A v1.1.0 package may differ.

- **CC BY 4.0 trees on the download list:** English oak (`english_oak_set`), Japanese maple
  (`japanese_maple_01`) and northern red oak (`northern_red_oak_01`) are **not in it** (its oaks and
  maples are DropZone's). Nor is `desktop_trees_pack_60`. So they are not credited. None was found
  in the project's `Content` by name either: its `Northern_Red_Oak` folder is part of DZ_Trees, and
  `Coast/Gen/Kit/V_maple_*` is generated by `scripts/make_village.py`.
- **The LOLIPOP birches are not in it either:** the world plants DropZone maples for birches. They
  stay in Credits, which the release ticket asked for.
- **"Standard (Personal, free)", a tier with a revenue limit: check these ship terms.** In the
  package: `dead_birch_snag_01` (same name), `dead_broadleaf_snag_01` (as `Trees/snag`, going by
  `scripts/prep_trees.py`) and very likely `yellow_flower_01` (as `Megascans/shared/yellow_flower`).
  Not found by name: the other 13 (`pine_01`, `pine_sapling_01`, `windswept_pine_01`,
  `black_walnut_01`, `dead_snag_01`, `live_oak_01`, `silver_laurel_02`, `tundra_dead_tree_01`,
  `chamomile_01`, `sea_thrift_01`, `blue_lupin_01`, `elderberry_01`, `bilberry_01`).
- **Unknown licence, and all in it:** ANGRY_MESH, Coast_Dunes_Environment_Set, DZ_Assets,
  Deko_MatrixDemo, European_Col_Traffic_Props_vol2, ModernCityEnvironment01, PN_MeadowFlowers and
  Rock_Pack. No licence is recorded for any of them.

## Changes since v1.0.0 (7 December)
- Windows trainer support (untested) and the phone page and bridge on Windows.
- World: wet tyre spray, bridge wind, dressed snowy passes, promenade, lighthouse and biome work.
- Riders: endurance, gravel and TT bikes, female and male bodies, better movement, standing on the
  pedals, bottle; clothed walkers and background cyclists.
- Strava upload from the ride review, bikes unlocked by level (kit, both rider bodies and HUD
  colours are open from level 1), a weekly or monthly time or distance goal, and a configurable
  power panel.
- Recorded sounds, new music and cues; complete sound credits.

## Still unknown
Windows performance, looks and opening a window (the 81b78ba58 package has only run offscreen in a
VM with no GPU: `.ai/windows-build.md`); clean-machine redistributables; launch through Steam;
Steam Deck; physical controllers; the licence points above.
