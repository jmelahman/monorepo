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
- **Suno** (AI-generated): menu music, Steam trailer music, ride cues and some interface sounds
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
- **Needs confirming: the DZ tree credit** (see "What the 1.1.0 package holds" below).
- Fonts: Fraunces, Source Serif 4, Inter (OFL 1.1); icons: Lucide (ISC). Texts in `Veloverse/Fonts/`.
- Poly Haven: CC0. MakeHuman/MPFB rider data: CC0 (`rider/README.md`).
- OpenSSL (Apache 2.0) is linked; FreeType is credited in the package's notices. Unreal Engine
  trademark and copyright notice (wording from the ticket / search summary; fetching
  https://www.unrealengine.com/eula/unreal returned HTTP 403): in Settings > Credits and appended to
  `NOTICES.txt` by `scripts/package.sh` and `scripts/windows/build.ps1` (for the next build).
- The project's own code: MIT.
- Fab and engine assets on the download list: `THIRD-PARTY-ASSETS.md`.

### What the 1.1.0 package holds
From UnrealPak's listing of the Linux 1.1.0 package's containers (built from 81b78ba58), matched by
folder and asset name.

Licence wording below comes from web search summaries on 26 December 2026. The pages themselves were
**not read**, so open them before relying on a quote.

**What Fab's licences say**
- Fab's licence page (https://www.fab.com/eula): "you may Distribute a Project that incorporates
  Content as an included dependency to end users", including video games, subject to its Section 6
  restrictions; content may not be distributed on its own. No bar on a free game or on Steam was
  reported.
- Personal tier (https://dev.epicgames.com/documentation/fab/licenses-and-pricing-in-fab): for
  buyers who "have not generated more than $100,000 USD in gross revenue from commercial activity in
  the last 12 months". Above that, Professional.

**CC BY 4.0**
- Sounds: `CREDITS.txt` and Settings > Credits give author, title, licence, change and link.
- Models: no CC BY 4.0 model on the download list is in the package. English oak, Japanese maple,
  northern red oak, `desktop_trees_pack_60` and the LOLIPOP birches are all absent. The birches are
  still credited, as the release ticket asked.
- No credit needed adding.

**"Standard (Personal, free)"**: fine if you were under the revenue limit when you acquired them
(couldn't confirm).
- In: `dead_birch_snag_01`
  (https://www.fab.com/listings/112d9dd1-a447-4340-825f-31b532b6220f) and
  `dead_broadleaf_snag_01`, as `Trees/snag` per `scripts/prep_trees.py`
  (https://www.fab.com/listings/c0c4ec3a-8773-4175-9136-4e505acc5140).
- Probably in: `yellow_flower_01`, as `Megascans/shared/yellow_flower`
  (https://www.fab.com/listings/297473a0-b4d1-4b9d-bf70-e6dffa397624).
- Not found by name: the other 13.

**Megascans and city props**
- Megascans folders with a manifest line say "Standard", apart from the snag above.
- No manifest line under these names: `coast/bigleaf_hydrangea`, `coast/boxwood_wfypfa3ha`,
  `coast/granite_cliff_rivav`, `coast/nordic_beach_boulder_venjcjyqx`. Couldn't confirm; look for
  them in your Fab library. `coast/modular_metal_guardrail_kit` matches the manifest's
  `urban/modular_metal_guardrail_kit_xb1icckdw` (Standard).
- `World/CityProps` (`scripts/import_city_props.py`) is not on `THIRD-PARTY-ASSETS.md`. The manifest
  records all four as "Standard": https://www.fab.com/listings/f54f6a30-33dc-43eb-b220-a95de3325dc8,
  https://www.fab.com/listings/e7b74a17-8b46-4b08-96e7-3575ee959b47,
  https://www.fab.com/listings/b34c4162-44f4-4902-bd6f-489943afa4bd,
  https://www.fab.com/listings/eb26f76c-7755-4874-ad95-e0dfef1d11f8.

**Packs with no recorded licence, all in the package.** Couldn't confirm the terms of any. Check each
in your Fab library (https://www.fab.com/library), including the tier.

| Folder | Likely listing (identity not verified) |
|---|---|
| ANGRY_MESH | Winter Environment - Nature Pack (paid): https://www.fab.com/listings/6a8a8c3b-e6e7-4ccc-8a11-82bca55e7c6c or https://www.fab.com/listings/0cf5ba79-440a-4322-9f38-50b482e416c7 |
| Coast_Dunes_Environment_Set | NatureManufacture: https://www.fab.com/listings/15697157-fccc-45dc-8e23-2897ece19c99 |
| DZ_Assets | a DZ Trees pack, see below: https://www.unrealengine.com/marketplace/en-US/product/dz-tree-bundle-vol1-conifers-oaks-and-maples |
| Deko_MatrixDemo | Dekogon City Street Props: https://www.fab.com/listings/717d655e-923f-4c03-bc0b-3509fd1b0ec8 |
| European_Col_Traffic_Props_vol2 | https://www.fab.com/listings/7a46b7dd-6bb4-43d2-9318-1f0d89c80b6e |
| ModernCityEnvironment01 | https://www.fab.com/listings/7a8f0942-d578-4567-95dd-f3d91b7132c7 |
| PN_MeadowFlowers | not found |
| Rock_Pack | not found |

- **Deko_MatrixDemo:** Dekogon made art for Epic's Matrix Awakens demo and offers some of it free.
  Epic's own City Sample is marked "UE-Only Content - Licensed for Use Only with Unreal Engine-based
  Products" (https://api.unrealengine.com/marketplace/en-US/product/city-sample). The game is built
  with Unreal, so engine-only terms would not by themselves bar it. Which pack this is: couldn't
  confirm.
- **DZ trees:** the free "DZ Sample Trees" pack is described as five trees
  (https://www.fab.com/listings/7c95ac5f-246e-42fb-9d2a-4807db87f69d). `DZ_Assets` has many more,
  across pines, firs, cypress, oaks and maples, so it looks like a larger DZ pack (the species match
  Bundle Vol1, except that bundle's maples couldn't be confirmed). If so, the in-game credit ("DZ
  Sample Trees", CC BY 4.0) names the wrong pack and licence. Project notes say the sample pack is CC
  BY; its Fab page was recorded as showing terms "-". Couldn't confirm either.
- **Birch pack** (https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29): recorded as
  CC BY 4.0; couldn't confirm from the listing. It is not in the package.
- **Unreal Engine notice:** Epic's EULA (https://www.unrealengine.com/eula/unreal, HTTP 403 when
  fetched directly) asks products that have credits to carry its trademark and copyright notice.
  Added to Settings > Credits and packaged `NOTICES.txt` (via `scripts/unreal_notice.txt`,
  `scripts/package.sh` and `scripts/windows/build.ps1`); the 1.1.0 package does not yet have it.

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
