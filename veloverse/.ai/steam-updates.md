# Small Steam updates: measurement and plan

Ticket `small-game-changes-make-small-steam-updates`. The settings below are in the repo and were
measured on Linux on 26 Dec: **a one-line C++ change now resends the binary only, ~106 MB.**
SteamPipe cuts each file into ~1 MiB pieces and sends the pieces the old build does not have
([Valve, Uploading to Steam](https://partner.steamgames.com/doc/sdk/uploading)).

## Measured: one-line HUD change

Two full cooks (4,919 packages each) in one job, from one frozen snapshot and the kept cache, the
second with one HUD string changed in the snapshot (never committed).

| | first | second |
| --- | ---: | ---: |
| `Building static mesh` in the cook log | 0 | 0 |
| `Finished distance field build` | 0 | 0 |
| compression block alignment | 1048576 | 1048576 |

| Second against first | |
| --- | ---: |
| depot | 7,555 MB |
| files that need nothing | 100 of 101 |
| `Veloverse` binary resent | 262 MB (251 of 301 pieces), **~106 MB compressed** |
| all containers, indexes and loose files | 0 |

That is about 1.6% of a full download. No content file changed between the cooks, in the live
project or the snapshot.

| Container | Holds | compressed MB |
| --- | --- | ---: |
| `pakchunk0` | engine, menus, anything unassigned (e.g. coast textures `L_World` doesn't use) | 371 |
| `pakchunk1` | `L_World` and what it uses | 5,724 |
| `pakchunk1optional` | its optional mips | 132 |
| `pakchunk2` | all of `/Game/Rider` | 187 |

The containers are 7.11 GB on disk, about 0.57 GB more than at 64 KiB alignment (padding, which
downloads as almost nothing). The second package started and rode `Harbor & Viaduct Loop` for
12 s: rider, bike and audio loaded, no error lines, the still looks right. Only that start, the
default rider and one bike were seen.

## Measure

    nix develop -c python3 scripts/steam_delta.py OLD_PACKAGE NEW_PACKAGE \
        --containers OLD/containers.csv NEW/containers.csv

To compare without keeping the old package, save its piece hashes first:
`steam_delta.py OLD_PACKAGE --sign old.json`, then give `old.json` as OLD.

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

## Settings

1. **Alignment.** `-AdditionalIoStoreOptions=-blocksize=1048576` in `scripts/package.sh` and
   `-AdditionalIoStoreOptions=-iostorepatchpaddingalign=1048576` in `scripts/windows/build.ps1`.
   On Windows, `WinPlatform.Automation.cs` adds `-patchpaddingalign=2048`, which can only lower
   `CompressionBlockAlignment` in `IoStoreUtilities.cpp` and silently clamped `-blocksize=1048576`
   down to `2048` (observed on BuildIDs `27766054` and `27773360`). `-iostorepatchpaddingalign=`
   runs afterward and overrides `CompressionBlockAlignment` directly. Verified at `e65b91b0b`:
   the retained Windows `build.log` reports `1048576`, and all 1,133 gaps over 2 KiB in
   `pakchunk1-Windows.utoc` end at 1 MiB boundaries.
2. **Chunks.** `bGenerateChunks`, `bForceOneChunkPerFile` (an asset two chunks want goes to the
   lower one only) and `bDeterministicShaderCodeOrder` in `DefaultGame.ini`.
   - `L_World` is chunk 1 by a `PrimaryAssetRules` line there.
   - `/Game/Rider` is chunk 2 in `UVeloverseAssetManager`. A config rule left 147 MB in chunk 0:
     primary assets are named by short name, and the bikes and riders repeat names.
   - **A new map** gets a `PrimaryAssetRules` line with its own `ChunkId` from 10 up, and goes in
     `MapsToCook`. Outside `/Game/World`, add its folder to the `Map` scan entry too. Its chunk
     holds what no lower chunk has, so reusing Harbour Isle's art keeps it small.
3. **Keep the cache between releases.** `~/.cache/veloverse/unreal/ddc` must not be cleared or
   pruned between one release and the next. `kanban disk clear --until` leaves it alone (commit
   88f0c5291); naming it still clears it. After each cook, count `Building static mesh` and
   `Finished distance field build` in the cook log; with no mesh or material change both should be
   0.
4. **Compression: unchanged.** Oodle Kraken level 4 in 64 KiB blocks compresses each asset alone,
   which is what Valve asks for. No encryption. When an engine or Oodle upgrade comes, add
   `-ReferenceContainerGlobalFileName=<released global.utoc>` to the options in step 1, so
   unchanged assets keep their old compressed bytes.
5. **Order: left alone.** No order file is used ("fallback bundle order"). Keeping the last
   release's order gained 25 to 45 MB in the replay. If a later measurement shows movement, commit
   the cook's `-fileopenlog` output as `Veloverse/Build/Linux/FileOpenOrder/CookerOpenOrder.log`.

The first release with these settings moves nearly every piece once: a full download. Ship it with
the official release (19 January) or earlier, not as a patch afterwards.

For actual SteamPipe upload deltas, see the [release records](../steam-release/README.md).
The first aligned Windows upload changed 2.07 GB against BuildID `27773360`, including
1,569,309 KB in `pakchunk1-Windows.ucas`. Compare subsequent builds against the aligned baseline.

## Not shown

- Player download sizes: SteamPipe's changed bytes are not a client download measurement.
- A content change. Only a code change was measured, the best case: how much a mesh, material or
  map edit resends with these settings is not known.
- A cook days later or after other work: both cooks ran minutes apart. Zero mesh builds here does
  not prove it for 1.1.0's successor.
- Windows.

Sources: Valve's page above; Epic's
[chunking](https://dev.epicgames.com/documentation/en-us/unreal-engine/cooking-content-and-creating-chunks-in-unreal-engine),
[preparing assets for chunking](https://dev.epicgames.com/documentation/en-us/unreal-engine/preparing-assets-for-chunking-in-unreal-engine)
and [packaging settings](https://dev.epicgames.com/documentation/en-us/unreal-engine/project-section-of-the-unreal-engine-project-settings)
pages (they showed 5.9). Those pages do not cover alignment or order files; those come from this
engine's source.
