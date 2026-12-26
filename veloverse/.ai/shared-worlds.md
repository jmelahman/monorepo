# Shared worlds: plan

26 December. Post-19 January plan only (no code, downloads, Unreal jobs, or Steamworks edits).

**Answer: yes, as a data-only runtime world builder — not a Landscape importer or in-game editor.** Shared worlds carry only data (height grid, roads, water, scenery IDs from our shipped library), never Unreal content from strangers. The best v1 is an **external converter** turning a real place's open map and height data into one checked `world.vworld` file built at run time into ordinary **`UStaticMesh`** assets (`BuildFromMeshDescriptions` with `bFastBuild`) plus instanced trees. For a handful of places, building them offline ourselves is cheaper and looks better.

*Grounded claims cite repo or Unreal 5.8 files; unverified items say **(assumption)** or **(needs checking)**.*

## 1. What a rider sees, and which v1 to build

- **Make:** Run our standalone converter on OpenStreetMap + height data, pick a scenery palette and start/loop road, check length/climb and credits, export `world.vworld` + preview.
- **Share:** Same Steam Workshop flow as `.ai/steam-workshop.md`: accept terms, upload `world.vworld`, update/delete on Steam.
- **Find & ride:** A **Worlds** tab in Routes lists subscribed items beside `MapDef.h` maps. Selecting one validates the file, builds runtime `UStaticMesh` chunks and trees on a loading screen, computes distance/climb, and rides. **Remove** unsubscribes and hides it.

| Option | Strength | Cost / flaw |
| --- | --- | --- |
| **(a) Real-place converter** | Reuses `osm_to_world.py` / `make_cp_level.py`; fast 5–15 km rides | Needs clean open data + ODbL credit; no sculpting |
| **(b) In-game editor** | No external files; visual sculpting/placement | Huge UI/undo/save work (L+ atop runtime builder) |

**Recommend (a):** an in-game editor needs the same runtime builder underneath anyway.

## 2. Building a world from data at run time

Our offline pipeline (`oc_map.py`, `osm_to_world.py`, `make_cp_level.py`, `road_mesh.py`, `road_network.py`, `climb_world.py`, `WorldBuilderLibrary.cpp`) relies on editor-only UE 5.8 APIs:

- `LandscapeProxy.h:1326-1423` (`#if WITH_EDITOR`): `Import`, `UpdateAllComponentMaterialInstances`, `RecreateCollisionComponents`, `UpdateNaniteMaterials`.
- `Landscape.h:406-541`: `ForceUpdateLayersContent`; `LandscapeComponent.h:1116-1272`: `UpdateMaterialInstances`, `RequestHeightmapUpdate`.
- `LandscapeSubsystem.h:34-44,135-153`: `BuildGrassMaps`, `BuildNanite`, `ChangeGridSize`, `BuildAll`.
- `LandscapeEdit.h:34,125`: `FLandscapeEditDataInterface`; `LandscapeHeightfieldCollisionComponent.h:240-257`: `CookCollisionData`, `UpdateHeightfieldRegion`; `LandscapeNaniteComponent.h:141-151`: `InitializeForLandscape`.
- `StaticMesh.cpp:7974`: `UStaticMesh::Build` loads `NaniteBuilder` (`Developer/NaniteBuilder`; gated in `Engine.Build.cs:422,449`). **No runtime Nanite.**

Use one empty container level (no World Partition needed for a bounded world; `WorldPartition.h`).

| Runtime mesh | Cached draws & LODs | Collision / CPU access | Lumen & shadows |
| --- | --- | --- | --- |
| **`UStaticMesh` (`BuildFromMeshDescriptions`)** *— recommended* | Cached static draws (`bStaticRelevance=true`, `StaticMeshSceneProxy.cpp:2494`); multi-LOD (`StaticMesh.h:1891`, `StaticMesh.cpp:8917`, screen sizes `0.75^LOD`, `:9029`). Only `bFastBuild=true` outside editor (`:8928`). Needs `MeshDescription` / `StaticMeshDescription` modules. | Simple box if `bBuildSimpleCollision=true` (`:9055`). **Gotcha:** `Params.bAllowCpuAccess` flags index buffers only (`:8979`), while `GetPhysicsTriMeshDataCheckComplex` (`:9274`) checks `UStaticMesh::bAllowCPUAccess` — set **both** for complex collision. | Normal/VSM shadows. `BuildFromMeshDescription` (`:8558`) leaves `DistanceFieldData` and `CardRepresentationData` empty (`StaticMeshSceneProxy.cpp:337-338`): no per-mesh Lumen cards or DF AO **(test Medium/High)**. |
| **`UProceduralMeshComponent`** | No: `bDynamicRelevance=true`, draws via `GetDynamicMeshElements` (`ProceduralMeshComponent.cpp:309,395`); no LODs. | Async complex (`:518,1021,1039`). | Dynamic shadows only; no DF/Lumen cards. Fine for rain/birds, wrong for worlds. |
| **`UDynamicMeshComponent`** | Static draw path (`DynamicMeshSceneProxy.h:662`); **no LODs** (`hidecategories=(LOD)`, `DynamicMeshComponent.h:170`). | Optional async complex (`:777,784`). | Bounds-based Lumen cards only (`DynamicMeshSceneProxy.h:91`). |

| Part | Reuse? | Runtime replacement | Worse than our maps? |
| --- | --- | --- | --- |
| **Land** | No | Tiled `UStaticMesh` chunks, 2–3 LODs, triplanar/vertex-blended material | Yes: no edit layers or `RVT_Ground` (`climb_world.py:500`) |
| **Roads / junctions** | Math (`road_mesh.py`, `road_network.py`) | C++ sweep + bend rounding into `UStaticMesh` ribbons + flat pads | Yes: simpler kerbs, no bespoke bridges |
| **Markings** | Shader (`M_ClimbRoad`, `climb_world.py:1152`) | Shipped road material reading `(u,v)` + vertex colour (`R=wear,G=no_edge,B=no_line`) | Slightly worse at junctions |
| **Water** | Material (`sea()`, `lake_water`) | Flat `UStaticMesh` polygon sheets per lake/river (`make_cp_level.py:233`) | No waves/foam |
| **Trees / grass** | Trees (`FAB_TREES`, `climb_world.py:149`) | HISM Nanite trees. **`-RideNearGrass` (`RideGameMode.cpp:165-231`) only clones `/Blades/` varieties onto existing `ULandscapeGrassType` assets (`GT_world_*`) — it requires a Landscape.** | Yes: bare ground in v1 without a new HISM `/Blades/` spawner; no `canopy.png` litter |
| **Collision** | Complex `UStaticMesh` | Road/junction chunks + nearby land (`bAllowCPUAccess=true`) | Comparable on road; test cook time |
| **Rider height** | `URideTrack::Along()` (`RideTrack.h:117`) | **`IsGround()` (`RidePawn.cpp:3571`) already accepts `UStaticMeshComponent` named `road`/`junction`/`bridge`.** Name them accordingly; only off-road land needs an `IsGround()` update. | No |
| **Route finding** | **As-is** (`RouteGraph.h`) | Fill `URideTrack` `NetNodes`/`NetRoads`/`NetTurns`/`NetPoints` | No |
| **Menu map** | Not `Content/Menu/` (`RideMenu.cpp:1456`) | Rasterize heights/water/roads to transient `UTexture2D` | Plainer, still clear |
| **Far ground** | Not `far()` (`climb_world.py:834`) | Low-res `UStaticMesh` outer skirt into height fog | Yes: simpler horizon |

`RideAudio.cpp:322` falls back without `sound_field.bin`. Keep `landscape.RenderNanite=0` (`DefaultEngine.ini:85`: 57 GB blow-up).

## 3. Alternative: build submitted worlds offline ourselves

Riders submit source data; we run `osm_to_world.py` + `make_cp_level.py` + `climb_world.py` and ship accepted maps as DLC chunks (`ChunkId=10`, `DefaultGame.ini:35`). High operator/review cost and curating third-party data; cannot serve hundreds of personal loops. **Best for 5–20 showcase maps** needing `ALandscape`, RVT, baked grass maps, Nanite roads, and landmarks.

## 4. File format and untrusted-input checks

Mirror `SharedRoute.h`: single-purpose parser, no exceptions, reject unknown fields, regular file only (no links/pipes/extra files; `ReadFolder`, `:500`), Steam title via `CleanName()` (`:307`).

- **One file, `world.vworld`:** header (`magic`, `format_version`, `scenery_catalog_version`, `sha256`, credits) + bounded sections (height grid, road graph, water polygons, placements). **No** `.uasset`, `.umap`, `.pak`, `.dll`, scripts, or textures.
- **Proposed limits (unmeasured):** ≤ 32 MB; height grid 500²–1025² `uint16` (4–20 m spacing, ≤ 16 km); ≤ 64 junctions, ≤ 128 roads, ≤ 60,000 road points; ≤ 64 water polygons (≤ 2,000 verts); ≤ 15,000 placements; ≤ 16 palettes; ≤ 20 installed worlds.
- **Checks:** size-check before reading; reject NaN/Inf, out-of-range coords/grades, self-intersections, broken `RouteGraph`; match IDs to a strict **allowlist table** (never `/Game/...` paths).
- **Library changes:** `scenery_catalog_version` maps IDs; retired IDs fall back to a category default, newer IDs warn or fall back on older builds.

## 5. Licences

Packs stay in the game; `world.vworld` carries only allowlist names.

- **Poly Haven & rider data (`THIRD-PARTY-ASSETS.md`, `STORE-FACTS.md`):** CC0 1.0.
- **Fab Standard packs:** `STORE-FACTS.md:97-107` notes its Fab wording came from **web search summaries (26 Dec 2026); the pages were not read**. Read full Fab EULA §6 (incl. UGC/editor clauses) before relying on it. Personal tier caps at $100k/12 mo gross revenue.
- **Unverified packs (`STORE-FACTS.md:138-150`):** `ANGRY_MESH`, `Coast_Dunes_Environment_Set`, `DZ_Assets`, `Deko_MatrixDemo`, `European_Col_Traffic_Props_vol2`, `ModernCityEnvironment01`, `PN_MeadowFlowers`, `Rock_Pack` — **needs checking**; keep out of allowlist until verified. (No CC BY 4.0 models ship in 1.1.0, `:111`.)
- **OpenStreetMap (ODbL 1.0):** Must show `© OpenStreetMap contributors` + `openstreetmap.org/copyright` without clicking (`.ai/central-park.md:128`). **Share-alike (needs legal check):** publishing OSM-derived `world.vworld` likely forms a Derivative Database.
- **Heights:** USGS 3DEP is Public Domain; NYC Open Data allows commercial reuse with credit (`.ai/central-park.md:129-130`). Other DEMs vary **(needs checking)**; avoid non-commercial sets (TNC CC BY-NC-SA 4.0).

## 6. Performance on Radeon 780M (~33 fps Medium baseline)

Measured (`STORE-FACTS.md:24-35`, flat 1.1 km start of `L_World`, 1080p): **33 fps** Medium (30–35; Low 40, High 22, Epic 7). Memory was measured **at Epic only** (2.2 GB process RAM; **whole-machine** GPU memory 3.2 GB dedicated + 8.3 GB shared); **Medium memory is not measured.** Biggest risks first:

1. **Non-Nanite land/road GPU cost:** un-LOD'd 1025² grid (~2.1M tris) will hurt 780M **(assumption)**; use chunked `UStaticMesh` with 2–3 LODs + cached draws + coarse skirt (default 513² if needed).
2. **RAM/VRAM & load spikes:** `FMeshDescription` + `bFastBuild` + complex collision cooks; free raw arrays post-upload, cap trees at 10–15k HISM instances.
3. **No Lumen cards / DF AO:** `bFastBuild` leaves them empty (`StaticMesh.cpp:8558`); inspect lighting on 780M.
4. **Grass:** no Landscape grass maps; a CPU HISM `/Blades/` ring risks GPU-Scene's 16M cap (`DefaultEngine.ini:27`).
5. **Load time:** expect several seconds **(assumption — measure)**; ship runtime materials cooked.

## 7. Steps (no calendar promises)

| | Step | Size | Notes |
| --- | --- | --- | --- |
| 1 | **Proof/kill test (cooked/packaged build):** 513²–1025² height grid as LOD'd `UStaticMesh` chunks + road with **1 junction & complex collision** + **10–15k** instanced trees on 780M. Capture chase-view stills; measure load time, RAM, fps vs `L_World` in the same run. | M | **Pass:** builds < 10 s, no crash, **≥ 30 fps Medium (1080p)**, RAM ≤ +1 GB vs `L_World`, chase stills look worth shipping |
| 2 | **Licences & ODbL:** check unverified Fab packs (`STORE-FACTS.md`) and read Fab EULA §6; legal check on ODbL share-alike and add required credit/ODbL notice to Share UI | S | User action + legal duty before opening uploads |
| 3 | `world.vworld` v1, allowlist catalog, strict reader + hostile tests | M | Plain C++ (like `SharedRoute.h`) |
| 4 | Runtime roads/junctions/water (`UStaticMesh`), land `IsGround()`, transient menu map | M | Reuse `RouteGraph.h`, `Along()` |
| 5 | Real-place converter CLI (`osm_to_world.py` + `make_cp_level.py`) + credits | M | Exports `world.vworld` + preview |
| 6 | Workshop wiring (after `.ai/steam-workshop.md`), Worlds tab, optional `/Blades/` grass test | M | Same moderation/limits |

## 8. Questions for you

1. **Curated offline maps or runtime shared worlds first?** Recommend offline first + Step 1 proof test. *For riders:* polished official maps sooner vs rider-published loops sooner.
2. **Real-place converter or in-game editor for v1?** Recommend converter. *For riders:* ride real hometown roads fast vs hand-sculpting inside the game much later.
3. **Accept plainer look (bare ground, simpler roads/horizon) for shared worlds?** Recommend yes. *For riders:* community worlds arrive sooner, visibly plainer than Harbour Isle.
