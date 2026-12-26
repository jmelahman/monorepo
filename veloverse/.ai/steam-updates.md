# Small Steam updates: measurement and plan

Step 1 of ticket `small-game-changes-make-small-steam-updates` (26 Dec). Nothing in the packaging
config has changed. SteamPipe cuts each file into ~1 MiB pieces and sends the pieces the old build
does not have ([Valve, Uploading to Steam](https://partner.steamgames.com/doc/sdk/uploading)).

## Measure

    nix develop -c python3 scripts/steam_delta.py OLD_PACKAGE NEW_PACKAGE \
        --containers OLD/containers.csv NEW/containers.csv

`containers.csv` is written by `package_job.sh` under `<scratch>/<branch>/pkg_job/<time>/`. Keep
the released one. A run takes about 2.5 minutes. It is a model of SteamPipe (fixed 1 MiB pieces,
zlib for the download estimate), not Steam's own answer; only a preview build gives that.

## 23 Dec build to 1.1.0

Resent: **6,705 MB of 6,990 MB** (6,434 of 6,744 pieces).

| File | resent MB | why |
| --- | ---: | --- |
| `Veloverse-Linux.ucas` (all cooked assets and shaders) | 6,370 | changed chunks, and unchanged ones that moved by less than a piece |
| `Veloverse` (binary) | 315 (~124 compressed) | relinked; every piece differs |
| `menu_alt.wav`, `global.ucas`, `.utoc`, `.pak`, menu pictures | ~20 | real changes and indexes |

Inside the `.ucas` (compressed MB of chunks):

| Group | changed or added | unchanged | why it changed |
| --- | ---: | ---: | --- |
| shared art (Megascans, DZ, Climb) | 1,892 | 3,917 | mostly static meshes rebuilt by the cook, see below |
| world | 196 | 75 | world edits, and rebuilt meshes |
| rider and kit | 139 | 47 | rider edits, and rebuilt meshes |
| shaders | 18 | 130 | material changes |

## Why: two causes

**1. The cook rebuilt meshes, and a rebuild is not byte-identical.** The 1.1.0 cook logged 239
static meshes built, 383 distance fields and 37 mesh cards. The 22, 23 and 25 Dec cooks logged no
mesh build or distance field. Megascans meshes whose source files date from November came out with
different bytes. The clearest pair is the 25 Dec 23:58 build against 1.1.0, which is as near a
code-only update as there is: the commits between them change C++ HUD code, store art, docs and
scripts, and no content file is dated between them (28 have changed since, which could hide an
earlier edit). Even so, **5,590 MB of the `.ucas` resent**, with 1,879 MB of shared-art chunks
changed. The DDC entries missed because **the shared cache was cleared by mistake** that night:
`~/.cache/veloverse/unreal/ddc` was created again at 01:25 on 26 Dec, after the 25 Dec cook (23:58)
and before the 1.1.0 cook (02:28). The 22 and 23 Dec cooks show the normal case.

**2. Any change in size shifts everything after it.** IoStore packs chunks back to back, aligned
only to 64 KiB where they cross a boundary. Against the 22 Dec build, the 23 Dec build changed
about 200 MB of chunks and resent 6,361 MB.

## What-if layouts

`steam_delta.py` replays the container layout with other settings. The replay gets the file size
exactly and the as-shipped resend within 0.3%, though about 10% of its offsets differ.

| Resent MB of the `.ucas` | 22→23 Dec | 23 Dec→1.1.0 | 25 Dec→1.1.0 |
| --- | ---: | ---: | ---: |
| as shipped | 6,361 | 6,371 | 5,590 |
| 64 KiB, split into chunks | 6,240 | 6,402 | 5,978 |
| **1 MiB alignment** | **374** | 2,703 | 2,531 |
| 1 MiB, split | 394 | 2,682 | 2,529 |
| 1 MiB, previous release's order | 340 | 2,658 | 2,504 |

The `.ucas` grows from 6.54 to 7.11 GB (padding, which downloads as almost nothing).

- **1 MiB alignment is the fix.** It works when the cook is stable (22→23 Dec).
- It cannot help bytes that really changed, so the DDC matters as much: both 1.1.0 columns show
  what losing the cache costs.
- Splitting into chunks and keeping order barely change the download. Splitting still keeps each
  map's data apart and limits how much of each file Steam rewrites on the player's disk.

## Plan (one change, after the v1.1 upload)

1. **Alignment.** In `scripts/package.sh`, add to `RunUAT BuildCookRun`:
   `-AdditionalIoStoreOptions=-blocksize=1048576`.
   Valve's page names `-patchpaddingalign=1048576`; for IoStore that option can only lower the
   alignment (`IoStoreUtilities.cpp`), so it does nothing here.
2. **Chunks.** In `Veloverse/Config/DefaultGame.ini`,
   `[/Script/UnrealEd.ProjectPackagingSettings]`:

       bGenerateChunks=True
       bForceOneChunkPerFile=True
       bDeterministicShaderCodeOrder=True

   `bForceOneChunkPerFile` puts an asset two chunks want into the lower one only, so nothing is
   stored twice. Assign chunks with `PrimaryAssetLabel` assets (not Blueprint subclasses) or
   `PrimaryAssetRules` under `[/Script/Engine.AssetManagerSettings]`:

   | Chunk | Holds | Today, compressed |
   | ---: | --- | ---: |
   | 0 | engine, menus and anything unassigned | small |
   | 1 | `L_World` and everything it uses | ~6.2 GB (world 0.27, art 5.8, shaders 0.15) |
   | 2 | `/Game/Rider` (rider, bikes, kit) | 0.19 GB |
   | 10+ | one per new map, such as Central Park or a crit circuit | new |

   A new map's chunk holds its `.umap`, its actor and HLOD data, and only the meshes, textures and
   shaders that no lower chunk has. Its size is unknown until it exists; reusing Harbour Isle's art
   keeps it small. Give labels "Always Cook", or list the map in `MapsToCook`.
   Code is already its own file (the binary), and audio is already loose files.
3. **Keep the cache between releases.** `~/.cache/veloverse/unreal/ddc` must not be cleared or
   pruned between one release and the next. `kanban disk clear --until` leaves it alone (commit
   88f0c5291); naming it still clears it. After each cook, count `Building static mesh` and
   `Finished distance field build` in the cook log; with no mesh or material change both should be
   0. **Not yet proven:** that the cook of 1.1.0's successor, from the kept cache, gives 0.
4. **Compression: keep it.** Oodle Kraken level 4 in 64 KiB blocks compresses each asset alone,
   which is what Valve asks for. No encryption. When an engine or Oodle upgrade comes, add
   `-ReferenceContainerGlobalFileName=<released global.utoc>` to the options in step 1, so
   unchanged assets keep their old compressed bytes.
5. **Order: leave it.** No order file is used now ("fallback bundle order"). Keeping the last
   release's order gained 25 to 45 MB in the replay. If a later measurement shows movement, commit
   the cook's `-fileopenlog` output as `Veloverse/Build/Linux/FileOpenOrder/CookerOpenOrder.log`.

The first release with these settings moves nearly every piece once: a full download. Ship it with
the official release (19 January) or earlier, not as a patch afterwards. Windows is separate: UAT
already passes `-patchpaddingalign=2048` there, and it needs the same option and measurement.

## Verify (one package build)

1. Package with steps 1 and 2 on the commit of the release being compared, plus a one-line HUD
   change in C++.
2. Check the UAT log: compression block alignment 1048576, several `pakchunk*` containers, and no
   mesh builds in the cook log.
3. `steam_delta.py` against a second package of the same settings without the HUD change. Expected:
   the binary (~124 MB compressed) plus a few MB of indexes, and next to nothing in the `.ucas`
   files: about 2% of the download. This needs one build if the previous package already has these
   settings; the first time it needs that baseline too.
4. Start the package and ride: chunking can leave an asset out.
5. The user's step (needs the Steam login): a preview build (`"Preview" "1"` in the app build
   script, then `steamcmd +run_app_build`), and note its reported update size here.

## Not shown

- Steam's real numbers: no preview build was run.
- A clean code-only update: the 25 Dec pair is one in the repo, but its cook rebuilt meshes, and
  only its container listing was compared (not its binary or loose files).
- The chunked layout: the "split" rows divide the old listing by group, not by Unreal's own
  assignment. The settings in steps 1 and 2 have not been cooked.
- Three pairs from five days of heavy content work say little about a normal month of patches.

Sources: Valve's page above; Epic's
[chunking](https://dev.epicgames.com/documentation/en-us/unreal-engine/cooking-content-and-creating-chunks-in-unreal-engine),
[preparing assets for chunking](https://dev.epicgames.com/documentation/en-us/unreal-engine/preparing-assets-for-chunking-in-unreal-engine)
and [packaging settings](https://dev.epicgames.com/documentation/en-us/unreal-engine/project-section-of-the-unreal-engine-project-settings)
pages (they showed 5.9). Those pages do not cover alignment or order files; those come from this
engine's source.
