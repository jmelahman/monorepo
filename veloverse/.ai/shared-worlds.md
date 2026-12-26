# Shared worlds: plan

26 December. Post-19 January plan only (no code, downloads, Unreal jobs, or Steamworks edits).

**Answer: yes, as a data-only runtime world builder — not a Landscape importer and not an in-game editor.** Shared worlds carry only data (height grid, roads, water, scenery IDs from our shipped library), never Unreal content from strangers. The best first version is an **external converter** turning a real place's open map and height data into one checked `world.vworld` file built onto chunked `UProceduralMeshComponent` geometry with instanced trees. If you only want a handful of real places, building them offline ourselves is cheaper and looks better; build the runtime loader only when riders should publish places themselves.

*Grounded claims cite repo or Unreal 5.8 files; unverified items are marked **(assumption)** or **(needs checking)**.*

## 1. What a rider sees, and which v1 to build

- **Make:** Run our standalone converter on an OpenStreetMap extract and a height grid, pick a scenery palette and start/loop road, check length/climb and credits, export `world.vworld` + preview.
- **Share:** Same Steam Workshop flow as `.ai/steam-workshop.md`: accept legal terms, upload `world.vworld`, update/delete on Steam.
- **Find & ride:** A **Worlds** tab in Routes lists subscribed items alongside `MapDef.h` maps. Picking one validates the file, builds the world on a loading screen, computes distance/climb, and starts the ride. **Remove** unsubscribes and hides it.

| Option | Strength | Cost / flaw |
| --- | --- | --- |
| **(a) Real-place converter** | Reuses `osm_to_world.py` / `make_cp_level.py` logic; fast recognizable 5–15 km rides | Needs clean open data and ODbL credit; no hand sculpting |
| **(b) In-game editor** | No external files; visual sculpting and placement | Huge UI/undo/save/camera work (L+ on top of runtime builder); hard to recreate real places |

**Recommend (a).** An in-game editor needs the same runtime builder underneath, so prove the converter path first.

## 2. Building a world from data at run time

Today's offline pipeline (`scripts/oc_map.py`, `osm_to_world.py`, `make_cp_level.py`, `road_mesh.py`, `road_network.py`, `climb_world.py`, `VeloverseEditor/Private/WorldBuilderLibrary.cpp`) uses editor-only APIs compiled out of shipped UE 5.8 builds:

- `LandscapeProxy.h:1326-1423` (`#if WITH_EDITOR`): `Import`, `UpdateAllComponentMaterialInstances`, `RecreateCollisionComponents`, `UpdateNaniteMaterials`.
- `Landscape.h:406-541`: `ForceUpdateLayersContent`.
- `LandscapeComponent.h:1116-1272`: `UpdateMaterialInstances`, `RequestHeightmapUpdate`.
- `LandscapeSubsystem.h:34-44, 135-153`: `BuildGrassMaps`, `BuildNanite`, `ChangeGridSize`, `BuildAll`.
- `LandscapeEdit.h:34, 125`: `FLandscapeEditDataInterface`.
- `LandscapeHeightfieldCollisionComponent.h:240-257`: `CookCollisionData`, `UpdateHeightfieldRegion`.
- `LandscapeNaniteComponent.h:141-151`: `InitializeForLandscape`.
- `StaticMesh.cpp:7974`: `UStaticMesh::Build` loads `NaniteBuilder` (`Engine/Source/Developer/NaniteBuilder`; gated in `Engine.Build.cs:422,449`). **Runtime meshes cannot build Nanite.**

Use one small empty container level (no World Partition needed for a bounded world; `WorldPartition.h`).

| Part | Reuse? | Runtime replacement | Worse than our maps? |
| --- | --- | --- | --- |
| **Land** | No | Tiled `UProceduralMeshComponent` grid (already in `Veloverse.Build.cs`) with vertex-blended/triplanar shipped material | Yes: no edit layers, no `RVT_Ground` (`climb_world.py:500`), simpler LODs |
| **Roads / junctions** | Math only (`road_mesh.py`, `road_network.py`) | C++ port of cross-section sweep + bend rounding into `UProceduralMeshComponent` ribbons + flat pads | Yes: simpler kerbs, no bespoke bridges/viaducts |
| **Markings** | Shader logic (`M_ClimbRoad`, `climb_world.py:1152`) | Simpler shipped road material reading `(u, v)` + vertex colour (`R=wear, G=no_edge, B=no_line`) | Slightly worse at complex junctions |
| **Water** | Material (`sea()`, `lake_water`) | Flat `UProceduralMeshComponent` sheets per lake/river at its height (`make_cp_level.py:233`) | Like Central Park MVP; no waves/foam |
| **Trees / grass** | Meshes (`FAB_TREES`, `climb_world.py:149`) | `UHierarchicalInstancedStaticMeshComponent` for shipped Nanite trees. No Landscape grass maps (`grass.GrassMap.UseRuntimeGeneration=1`, `DefaultEngine.ini:40`, still needs a `ULandscapeComponent`) | Yes: sparse/no meadow grass, no baked `canopy.png` litter |
| **Collision** | `UProceduralMeshComponent` (`bUseAsyncCooking`, `bUseComplexAsSimpleCollision`) | Enable on road chunks and nearby land tiles only | Comparable on road; slower off-road cook |
| **Rider height** | `URideTrack` (`RideTrack.h:117` `Along()`) | Update `IsGround()` (`RidePawn.cpp:3571`), which only accepts `UStaticMeshComponent` named `road`/`junction`/`bridge` or `Landscape`, so `TyreLift` (`:3593`) and chase cam (`:4423`) hit runtime roads | No |
| **Route finding** | **Reuse as-is** (`RouteGraph.h`) | Fill `URideTrack` `NetNodes`/`NetRoads`/`NetTurns`/`NetPoints` in memory | No |
| **Menu map** | Not `Content/Menu/` (`RideMenu.cpp:1456`) | Rasterize heights, water and roads into a transient `UTexture2D` (like `make_menu_map.py`) | Less styled, still clear |
| **Far ground** | Not `far()` Nanite horizon (`climb_world.py:834`) | Low-res outer skirt mesh blended into height fog | Yes: simpler horizon |

`RideAudio.cpp:322` already falls back when `sound_field.bin` is missing. Keep `landscape.RenderNanite=0` (`DefaultEngine.ini:85` notes a 57 GB blow-up).

## 3. Alternative: build submitted worlds offline ourselves

Riders submit source data; we run `osm_to_world.py` + `make_cp_level.py` + `climb_world.py` and ship accepted maps as DLC chunks (like `ChunkId=10`, `DefaultGame.ini:35`).

- **Cost & limits:** Operator review, disk/cook time per map, depot bandwidth, and curating third-party data; cannot scale to hundreds of personal loops.
- **When it wins:** For **5–20 showcase maps** needing full `ALandscape`, RVT, baked grass maps, Nanite roads, and hand-dressed landmarks.

## 4. File format and untrusted-input checks

Mirror `SharedRoute.h`: single-purpose parser, no exceptions, reject unknown fields, regular file only (no links/pipes/extra files; `ReadFolder`, `:500`), Steam title passed through `CleanName()` (`:307`).

- **Contents:** One file `world.vworld` — binary header (`magic`, `format_version`, `scenery_catalog_version`, `sha256`, credit strings) + typed bounded sections: height grid, road graph, water polygons, scenery placements. **No** `.uasset`, `.umap`, `.pak`, `.dll`, scripts, or textures.
- **Limits (proposed, unmeasured):** ≤ 32 MB total; height grid 500²–1025² `uint16` (spacing 4–20 m, extent ≤ 16 km); ≤ 64 junctions, ≤ 128 roads, ≤ 60,000 road points; ≤ 64 water polygons (≤ 2,000 verts each); ≤ 15,000 placements; ≤ 16 palette IDs; ≤ 20 installed worlds.
- **Checks:** Bounds-check size before reading; reject NaN/Inf, out-of-range coords/grades, self-intersecting rings, broken `RouteGraph` connectivity; match `palette_id`/`asset_id` against a strict **allowlist table** (never raw `/Game/...` paths).
- **Library changes:** Map IDs via `scenery_catalog_version`. Retired IDs fall back to a same-category default; newer IDs warn or fall back on older builds instead of failing.

## 5. Licences

Packs stay inside the game; `world.vworld` holds only short allowlist names.

- **Poly Haven & rider data (`THIRD-PARTY-ASSETS.md`, `STORE-FACTS.md`):** CC0 1.0 — safe to reference.
- **Fab Standard packs:** `STORE-FACTS.md:101` quotes Fab's EULA permitting distribution inside a game (not standalone). Data-only IDs fit **(needs checking: read full Fab EULA §6 for UGC/editor clauses)**. Personal tier caps at $100k/12 mo gross revenue.
- **Unverified packs (`STORE-FACTS.md:138-150`):** `ANGRY_MESH`, `Coast_Dunes_Environment_Set`, `DZ_Assets`, `Deko_MatrixDemo`, `European_Col_Traffic_Props_vol2`, `ModernCityEnvironment01`, `PN_MeadowFlowers`, `Rock_Pack` — **needs checking** in Fab library; exclude from allowlist until verified. (No CC BY 4.0 models ship in 1.1.0, `STORE-FACTS.md:111`.)
- **OpenStreetMap (ODbL 1.0):** Must show `© OpenStreetMap contributors` + `openstreetmap.org/copyright` without clicking (`.ai/central-park.md:128`). **Share-alike (needs legal check):** publishing OSM-derived `world.vworld` likely forms a Derivative Database, requiring attribution and offering the derived data under ODbL.
- **Heights:** USGS 3DEP is Public Domain; NYC Open Data allows commercial reuse with credit (`.ai/central-park.md:129-130`). Other DEMs vary **(needs checking per source)**; store source credit in the file. Avoid non-commercial data (e.g. TNC CC BY-NC-SA 4.0).

## 6. Performance on Radeon 780M (~33 fps Medium baseline)

Measured (`STORE-FACTS.md:24-35`): 33 fps Medium (40 Low, 22 High), 2.2 GB RAM, 3.2 GB dedicated + 8.3 GB shared VRAM on `L_World`'s flat start. Biggest risks first:

1. **Non-Nanite land/road GPU cost:** Un-LOD'd 1025² grid (~2.1M tris) will bog down the 780M **(assumption)**. Cap default grid (513², ~524k tris), cull chunks, add 2-LOD rings and a coarse skirt.
2. **VRAM & load spikes:** Mesh build + collision cook alongside 11.5 GB GPU footprint can squeeze shared RAM. Use `bUseAsyncCooking`, drop raw arrays post-upload, cap trees at ~10–15k HISM instances.
3. **Grass:** CPU-driven grass rings risk frame drops and GPU-Scene's 16M cap (`DefaultEngine.ini:27`). Skip dense blade grass in v1.
4. **Load time:** Expect a few seconds to parse/cook 16–64 chunks **(assumption — measure)**. Ship all runtime materials cooked so no shaders compile at load.

## 7. Steps (no calendar promises)

| | Step | Size | Notes |
| --- | --- | --- | --- |
| 1 | **Proof/kill test:** fixed height grid + 1 loop + 2k instanced trees in blank runtime level on 780M | S | **Pass:** builds < 10 s, no crash, **≥ 30 fps Medium (1080p)**, RAM ≤ +1 GB vs `L_World` |
| 2 | `world.vworld` v1 spec, allowlist catalog, strict reader + hostile tests | M | Plain C++ (like `SharedRoute.h`) |
| 3 | Runtime roads/water, `IsGround()` edit, transient menu map | M | Reuse `RouteGraph.h`, `Along()` |
| 4 | Real-place converter CLI (`osm_to_world.py` + `make_cp_level.py`) with credit fields | M | Exports `world.vworld` + preview |
| 5 | Workshop wiring (after `.ai/steam-workshop.md`), Worlds tab, legal check | M | Same moderation/limits |

## 8. Questions for you

1. **Curated offline maps or runtime shared worlds first?** Recommend offline curated maps first, plus Step 1's small proof test.
2. **Real-place converter or in-game editor for v1?** Recommend real-place converter.
3. **Accept simpler look (no grass maps, simpler roads/horizon) for shared worlds?** Recommend yes.
4. **Verify the unconfirmed Fab packs and Fab EULA §6 before building the allowlist?** Recommend yes; allowlist verified packs only.
5. **Show OSM/ODbL credit and share-alike notice on the Share page?** Recommend yes, after a quick legal check.
