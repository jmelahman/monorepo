# Central Park map: architecture, sources and step-1 plan

Plan for adding Central Park's full Park Drive loop as Veloverse's second playable map
(`riders-can-ride-central-park`). Step 1 covers the audit, data-source licensing table,
MVP scope, risks, schedule, and an offline converter (`scripts/osm_to_world.py`) tested only on
synthetic data in `tests/data/sample_loop/`. **No real map data has been downloaded yet** — disk
is tight (99% full, **14 GB free** on `/` as of 26 Dec 2026); the director handles disk space, and
downloads wait for approval.

Prerequisite: `the-game-can-load-more-than-one-map` (Part 1 landed in `b38e19011..874c22b04`;
Part 2 adds map switching in the Routes page, `LastMap`, `segments.json` key prefixing,
`CustomRoutes.json` `"map"`, `-RideDevMaps`, and `OC_MAP` across helper scripts).

---

## 1. How today's world is built and what a new map must supply

### Today's pipeline (`/Game/World/L_World`, Harbour Isle)

1. **`scripts/make_chain.py` → `world_gen/hub/`** (procedural numpy, ~1–2 min):
   - Writes `height.npy` (`float32`, 2033², 14 m spacing), `weights.npz` (`float16` for
     `town`, `meadow`, `forest`, `heath`, `mountain`, `snow`), `roads.json` (routes at 10 m),
     `graph.json` (22 junctions, 38 edges), `world.json`, `preview.png`, `preview_small.jpg`.
2. **`scripts/make_world_level.py` → `world_gen/ride_hub/`** (numpy/scipy/shapely, ~2–4 min):
   - Upsamples `hub/` to a **4065²** landscape at **7 m** (`32×32` components of `127` quads,
     origin at minus half its size: X east, Y south, Z up in Unreal cm).
   - Calls `scripts/road_network.py` to smooth edges, build junction pads, and compute
     per-metre ride centrelines (`routes.json` `"island"`, `"routes"`, `"network"`).
   - Carves roads into `height.r16` (`<u2`, `32768 + h_m * 100 * 128 / Z_SCALE`,
     `Z_SCALE = 512.0`), writes 10 `<Layer>.r8` weight maps (`Grass`, `Forest`, `Rock`, `Snow`,
     `Desert`, `Sand`, `Dirt`, `Verge`, `Heath`, `Litter`), `info.json`, `routes.json`,
     `road_*.gltf`, `pads.json`, `road_dist.png`, `road_fine.png`, `road_town.{png,json}`,
     `canopy.png`, `trees.json`, `trees_far.json`, `trail.json`, `roundabouts.json`,
     `rails.json`, `props.json`, `layers.png`.
   - Verifies road coverage with `scripts/road_cover.py`.
3. **`scripts/make_features.py` → `world_gen/ride_hub/features.json` + `feat_*.gltf`**:
   - Places rocks, cliffs, bridges, harbour, 606 viaduct, Chicago skyline/walkups, coastal
     guardrails, hamlets, tower, deadfall, undergrowth, roadside props, and road markings.
   - Runs `rock_seat.py` and `road_clear.py` before writing `features.json`.
4. **`scripts/climb_world.py` + `scripts/oc_climb.py` (via `scripts/oc.py`) → `/Game/World/L_World`**:
   - Uses `OC_SRC` and `OC_LEVEL` to build ground/road materials, import `height.r16` and
     `*.r8` layers via `WorldBuilderLibrary.make_landscape`, place `road_*.gltf` meshes (with
     `whole_fallback` so physics traces hit every Nanite triangle), sea plane, far hills,
     instanced Fab trees (`FAB_TREES` in `climb_world.py`), `features.json` kits/meshes, and
     writes `DA_RideTrack` + `DA_Route_<key>` via `climb_world.track()`.
   - Writes `<level_folder>/Ride/DA_RideTrack` (`RidePawn` / `MapDef.h`), with ground material
     named `M_<stem>Ground`/`MI_<stem>Ground` beside the level (`oc_climb._ground_names`).
5. **Menu map & audio**:
   - `scripts/make_menu_map.py` → `Content/Menu/map.jpg` + `map.json` (plus bundled fonts).
   - `scripts/make_sound_field.py` → `Content/Audio/sound_field.bin` (768×768×6 bytes:
     distance/direction to sea water and tree canopy).

### Reuse vs. Harbour-tied scripts

| Script | Status | Notes |
| --- | --- | --- |
| `scripts/road_mesh.py` | **Reuse as-is** | Pure glTF road ribbon/skirt/bank generator; takes any centreline in cm. |
| `scripts/road_network.py` | **Reuse as-is** | Smooths edges, builds junction pads and `turns` connectors from any `graph.json`. Note: assumes undirected bidirectional edges in `steps()`/`turns`; for a one-way loop, emit a single directed loop or restrict `turns` in the converter. |
| `scripts/gltf_writer.py` | **Reuse as-is** | Low-level glTF mesh writer. |
| `scripts/route_regions.py` | **Reuse as-is** | Pure region-boundary snapping shared by `climb_world.py` and `oc.py route-regions`. |
| `scripts/road_cover.py` | **Reuse as-is** | Verifies every route metre has road mesh coverage. |
| `scripts/road_clear.py` | **Reuse as-is** | Keeps props/rocks out of road lanes. |
| `scripts/rock_seat.py` | **Reuse as-is** | Beds rock meshes onto terrain. |
| `scripts/climb_world.py` | **Mostly reusable** | Already reads `OC_SRC` and `OC_LEVEL`, names `M_<stem>Ground`/`MI_<stem>Ground` and `<folder>/Ride/DA_RideTrack`, reuses `FAB_TREES` (`DZ_Trees` oak/maple/pine). Minor caveats: `track()` loads `/Game/Coast/Ride/DA_RideTrack` for `rain_shell`/`collection` (fine if Coast stays in repo); `sea()` makes a single flat plane at `sea_cm` (Central Park water bodies sit at *different* elevations, e.g. the Reservoir vs. The Lake vs. Harlem Meer, so lakes need per-waterbody planes in `features.json` instead of `sea_cm`!). `tree_variants()` runs fine without rebuilding `/Game/Trees`. |
| `scripts/oc_climb.py` | **Mostly reusable** | Already uses `OC_SRC`/`OC_LEVEL`/`_ground_names`. Uses `biomes.PRESETS[info["biome"]]`; rebuilding a new map's ground material shares `/Game/Climb/Grass` grass types unless a new biome key is added (don't mutate `PRESETS["world"]` or `L_World` changes!). |
| `scripts/oc.py` | **Reusable with env** | Pass `OC_SRC` and `OC_LEVEL=/Game/CentralPark/L_CentralPark`. Note `MAP_ASSETS` defaults to `/workspace/ue/Veloverse/Content/Climb/Road` — verify road texture maps (`road_dist.png`, `road_fine.png`) don't overwrite `L_World`'s! **Important:** `climb_world.roads()` imports road meshes into `/Game/Climb/Road/SM_road_*` by name (`road_asphalt_000`, etc.) — **must** namespace road mesh folder per level or prefix stems (`cp_road_...`) before building Central Park so it never clobbers `L_World`'s road assets! |
| `scripts/preflight.py` | **Reusable with care** | Hardcodes `DIST_NEAR = 16.0` and `BARE_MAX = 0.15` (works if same `.r8` layer names and `road_dist.png` format are written). |
| `scripts/make_menu_map.py` | **Needs small tweak** | Defaults to `ride_hub` and `Content/Menu/map.{jpg,json}`, assumes `rides["tour"]` exists and skips `COAST = "The Coast"`. Needs `OC_MENU_OUT` filename stem (e.g. `central_park.jpg` / `central_park.json`), default ride fallback (`info["rides"][0]["key"]`), and optional label override. |
| `scripts/make_sound_field.py` | **Tied to Harbour** | Hardcoded `WORLD_DIR = "/workspace/ue/world_gen/ride_hub"` and writes one `Content/Audio/sound_field.bin`. `RideAudio.cpp` also loads one file. Needs per-map sound field path in `MapDef.h` (or rely on `MapDef.h` fallback flags `bForest=true, bCoastal=false, bHarbour=false` for MVP). |
| `scripts/make_chain.py` | **Harbour-only** | Procedural 2-landmass archipelago, `RAW_NODES`, `GRAPH_EDGES`, `GRAPH_ROUTES`, `NODE_NAMES`, `FEEL`, `SWITCHBACKS`, hydraulic erosion. Replaced for real maps by `scripts/osm_to_world.py`. |
| `scripts/make_world_level.py` | **Harbour-only** | Tied to `make_chain` (`mc.GRAPH_ROUTES`, `mc.NODE_NAMES`), `CHAIN_NAMES`, `TREELINE=820`/`SNOWLINE=900`, `ROUNDABOUT`, `open_greenwood_coast`, `lakefront_cut`, `cliff_cut`, `city.py`, `town_street`, `trail_mask`. Its *reusable* helpers (`carve`, `clear_road`, `road_distance`, `fine_distance`, `canopy_map`, `paint_litter`, `road_mesh` writing) should either be imported or factored into a small map-level packager for Central Park. |
| `scripts/make_features.py` | **Harbour-only** | Hardcodes Harbour/606/Big Sur/Moor/Vael/Frostholm (`harbour`, `bloomingdale_606`, `pch_coast`, `sea_cliffs`, `city`, `turbines`, `hamlets`, `tower`, `snow_pass`). Central Park needs a small sibling script (`make_cp_features.py`) emitting `features.json` + `feat_*.gltf` for extruded skyline blocks, lake water sheets, and simple park benches/lamps/guard walls. |
| `scripts/city.py`, `scripts/coast_layout.py`, `scripts/make_island.py` (generator), `scripts/make_coast*.py`, `scripts/kits/build_chicago_*`, `build_harbour_kit.py`, `build_alpine_chalet_kit.py`, `build_bloomingdale_kit.py` | **Harbour-only** | Procedural Harbour/Chicago/coast assets. (Only `make_island.Z_SCALE`, `make_island.LAYERS`, `make_island.grade_fit`, `make_island.smooth` are reusable math helpers.) |
| `scripts/ride_track.py` | **Legacy (`L_Coast`)** | Writes `/Game/Coast/Ride/DA_RideTrack` from `coast_layout.py`. Not used for hub or Central Park. |
| `scripts/bench_ab.sh`, `play.sh`, `ride_test.sh`, `grass_qa.sh`, `build_trailer.py`, `road_probe.py`, `instance_flags.py` | **Default to `L_World`** | Part 2 of `the-game-can-load-more-than-one-map` updates these to honor `OC_MAP`. |

### What a new map (`central_park`) must supply

1. **Registry entry in `Veloverse/Source/Veloverse/Public/MapDef.h`**:
   - `Id = "central_park"`, `DisplayName = "Central Park"`, `Level = "/Game/CentralPark/L_CentralPark"`
   - `TrackAsset = "/Game/CentralPark/Ride/DA_RideTrack.DA_RideTrack"`
   - `RoadGraphAsset = "/Game/CentralPark/Ride/DA_RideTrack.DA_RideTrack"`
   - `MenuMapJson = "Menu/central_park.json"`, `MenuMapImage = "Menu/central_park.jpg"`
   - `BackdropSpots` (1+ hero camera coords in cm, e.g. looking north over the Reservoir or West Drive treeline)
   - `TourStops` (e.g. `{"START"}` or 3 named park drive landmarks)
   - `DefaultRegion = "Central Park"`, `FallbackRegion = "Central Park"`
   - `OriginLat`, `OriginLon` (exact WGS84 lat/lon of the map origin `(0, 0)` for accurate GPS/FIT/GPX/Strava export — **not** Point Nemo!)
   - `Regions` table: park sections with colours & audio flags (e.g. `West Drive`, `Harlem Hill`, `East Drive`, `Cat Hill`, `South Drive`, `bForest = true`, `bSea = false`, `bCoastal = false`, `bHarbour = false`, `BirdLevel = 0.8f`).
2. **Heights**: `height.r16` (`<u2`, `(size, size)`, `(size - 1) % 127 == 0`, `32768 + h_m * 100 * 128 / z_scale`) and `height.npy` (`float32` metres).
   - Recommended grid: **`1017 × 1017` at `7 m` spacing** (`8×8` components = `7.112 km × 7.112 km`). That covers Central Park (~4.0 km N-S × ~0.8 km E-W) plus ~1.5 km skyline margin N/S and ~3.1 km E/W while keeping 7 m sample spacing aligned with existing landscape tools. (Optional finer grid: `2033 × 2033` at `3 m` = `6.096 km` — 4× more landscape data/memory; only consider if 7 m looks too coarse on Harlem Hill or the Ramble.)
   - Vertical scale: `Z_SCALE = 512.0` gives `4 cm` steps (`512/128 cm`) and keeps exact compatibility with `make_island.Z_SCALE`. Central Park ranges ~8 m to ~42 m above sea level (all well inside `±1310 m`).
3. **Road track and road graph**:
   - `routes.json`: `"island"` (default loop at 1 m spacing, `x, y, z` metres), `"bridges"`, `"routes"`, `"ground_drawn"`, `"network"` (`nodes`, `roads`, `turns`).
   - `roads.json` (10 m spacing) and `graph.json` (`nodes`, `edges`) in the plan dir.
   - `info.json`: `size`, `spacing` (cm), `z_scale`, `layers`, `biome`, `window`, `sea_cm`, `road_half` (Park Drive is wider than a 3.5 m bike path — ~9–10 m total width, or start with `road_half = 3.5–4.5 m` and tune visually), `road_look`, `keep_left` (negative = rider keeps right, US rule), `ride`, `rides`, `views`.
   - Cooked Unreal assets: `/Game/CentralPark/Ride/DA_RideTrack` (and any extra `DA_Route_<key>` loops, e.g. Upper Loop / Lower Loop later).
4. **Routes**: At minimum 1 closed loop (`full_loop`, counterclockwise, ~9.7–10.0 km).
5. **Regions**: Ordered `stretches` in `info.json["rides"][0]` matching `MapDef.h` `Regions` (e.g. South Drive, West Drive, Harlem Hill, East Drive, Cat Hill — or single `Central Park` region for MVP).
6. **Biomes and features**:
   - `<Layer>.r8` weight maps matching `info["layers"]` (`Grass`, `Forest`, `Litter`, `Dirt`, `Rock`, `Verge`, plus zeroed `Sand`, `Desert`, `Heath`, `Snow` if reusing `PRESETS["world"]` so `M_WorldGround` works with zero shader recompiles!).
   - `road_dist.png` + `road_fine.png` (for grass/blade road-edge clearing).
   - `trees.json` (+ optional `trees_far.json`) and `canopy.png`.
   - `features.json` + `feat_*.gltf`: per-waterbody flat water sheets (Reservoir, The Lake, Harlem Meer, The Pond, Turtle Pond — each at its own DEM height), extruded skyline buildings around the park perimeter (from NYC Building Footprints `HEIGHTROOF`), and basic bridge side walls/parapets.
   - **Important asset isolation:** save Central Park road meshes under `/Game/CentralPark/Road/` (not `/Game/Climb/Road/`) and feature meshes under `/Game/CentralPark/Features/` (not `/Game/World/Features/`) so builds never collide with `L_World`.
7. **Menu map**: `Content/Menu/central_park.jpg` + `Content/Menu/central_park.json` (`width`, `height`, `scale`, `x0`, `y0`, `labels`), staged automatically by `+DirectoriesToAlwaysStageAsNonUFS=(Path="Menu")` in `DefaultGame.ini`.
8. **Level**: `/Game/CentralPark/L_CentralPark` (World Partition, `OpenWorld` template, sky dome dropped, baked daylight via `production_light()`, `RVT_Ground` or its own `RVT_CentralPark` — verify no clash).
9. **HLOD**: Today `L_World` uses `L_World_HLOD0_Instancing.uasset` (auto-created by the `OpenWorld` template; there are no custom HLOD build scripts in `scripts/`, `Config/`, or `Source/`). `L_CentralPark` gets `L_CentralPark_HLOD0_Instancing.uasset` the same way from `fresh_level()`. Verify distant skyline buildings keep `is_spatially_loaded = False` (or have HLODs) so Midtown/Upper East/West Side silhouettes never pop out across the park.
10. **Packaging entry**:
    - `Veloverse/Config/DefaultGame.ini`: add `+MapsToCook=(FilePath="/Game/CentralPark/L_CentralPark")` and `+DirectoriesToAlwaysCook=(Path="/Game/CentralPark/Ride")`.
    - Per `Veloverse/Config/DefaultGame.ini` and `.ai/steam-updates.md`: chunking is enabled
      (`bGenerateChunks=True`, `bForceOneChunkPerFile=True`, `bDeterministicShaderCodeOrder=True`,
      1 MiB IoStore blocks), with `0` everything else, `1` `L_World`, and `2` `/Game/Rider`. Add
      `/Game/CentralPark` to `PrimaryAssetTypesToScan` (`Map` `Directories`) and give the new map
      one `+PrimaryAssetRules` line under `[/Script/Engine.AssetManagerSettings]` with its own
      `ChunkId` from `10` up (e.g.
      `+PrimaryAssetRules=(PrimaryAssetId="Map:/Game/CentralPark/L_CentralPark",Rules=(Priority=-1,ChunkId=10,bApplyRecursively=True,CookRule=Unknown))`).
11. **Credits**: Display OpenStreetMap and NYC Open Data attributions in the game's Credits / About view (and README/store listing where required).

---

## 2. Open data sources, licences, credits, areas and download sizes

> **Status:** None of these have been downloaded yet. Sizes marked `unconfirmed` must be checked
> on the download page (or via HTTP `Content-Length` / tile listing) after approval before fetching.

| Need | Exact Dataset Name | URL | Licence | Required Credit Text | Area | Download Size | Where Read / Confidence |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Roads & paths (plus optional water polygons) | **OpenStreetMap — Geofabrik New York Extract** (`new-york-latest.osm.pbf`) *or* **Overpass API bbox query** (recommended: tiny extract for Central Park bbox only) | https://download.geofabrik.de/north-america/us/new-york-latest.osm.pbf (state extract) / https://overpass-api.de/api/interpreter (bbox query) | **ODbL 1.0** (Open Database License) | `© OpenStreetMap contributors` with link to `https://www.openstreetmap.org/copyright` (visible without clicking, per OSMF Attribution Guidelines). For derivative database distribution, also reference ODbL. | Geofabrik: New York State. Overpass bbox: ~40.76–40.81°N, -73.99 to -73.94°W (~25 km²) | Geofabrik: **~478 MB** (fluctuates daily). Overpass bbox JSON/XML: **~2–10 MB** (`unconfirmed` exact size until queried). | Geofabrik size & ODbL/attribution guidelines confirmed via web search (`geofabrik.de`, `openstreetmap.org/copyright`, `osmfoundation.org`). Overpass bbox size is an estimate (`unconfirmed`). |
| LiDAR heights (Option A — preferred NYC-specific) | **NYC Topobathymetric DEM 2017 (1-foot bare-earth)** (`NYC_topobathy_BE_DEM_2017_9307`) | https://noaa-nos-coastal-lidar-pds.s3.amazonaws.com/dem/NYC_topobathy_BE_DEM_2017_9307/index.html (NOAA Digital Coast S3) / https://data.gov (NYC 2017 Topobathy LiDAR) | **NYC Open Data Terms of Use / Public Domain** (produced by City of New York — Mayor's Office of Recovery & Resiliency, OTI, NYC Parks). Check NOAA metadata XML before bundling derivative data (`unconfirmed` exact clause wording). | `Source: City of New York (OTI / NYC Parks), NYC Open Data` (and NOAA Digital Coast if fetched from S3). | Manhattan / Central Park tiles (~5–15 km² of tiles covering the park) | Per-tile / total Central Park subset: **`unconfirmed`** (check S3 directory listing / tile index before download; full NYC 1 ft DEM is multi-GB). | Dataset name, ID `9307`, S3 URL, and 1 ft / US Survey Feet vertical units confirmed via search (`noaa.gov`, `amazonaws.com`, `data.gov`). Tile sizes/count `unconfirmed`. |
| LiDAR heights (Option B — federal fallback) | **USGS 3D Elevation Program (3DEP) 1-Meter DEM** | https://apps.nationalmap.gov/downloader/ / https://catalog.data.gov/dataset/usgs-1-meter-digital-elevation-model | **Public Domain** (U.S. Government work, free of copyright). | `Map data: U.S. Geological Survey, 3DEP 1-Meter DEM` (good practice; not legally required for public domain). | Single 10 km × 10 km tile covering Manhattan / Central Park | ~100–400 MB per 10,000×10,000 float32 GeoTIFF (`unconfirmed` exact compressed size for the Manhattan tile until checked on National Map). | Name, URL, 1 m NAVD88 spec, and Public Domain status confirmed via search (`usgs.gov`, `data.gov`, `nationalmap.gov`). Exact Manhattan tile MB `unconfirmed`. |
| Building outlines & heights (skyline) | **NYC Building Footprints** (`BUILDING`, dataset ID `5zhs-2jue`) | https://data.cityofnewyork.us/City-Government/BUILDING/5zhs-2jue (metadata: https://github.com/CityOfNewYork/nyc-geo-metadata/blob/master/Metadata/Metadata_BuildingFootprints.md) | **NYC Open Data Terms of Use** (NYC Open Data Law, Local Law 11 of 2012; free public reuse & commercial use, provided as-is). | `Source: NYC Office of Technology and Innovation (OTI), NYC Open Data` | Citywide (~1.08M footprints); bbox-filtered via Socrata API for Manhattan around Central Park (~59th–110th St, 2–3 avenue blocks deep) | Citywide: "several hundred MB" GeoJSON/Shapefile, >1 GB File Geodatabase (`unconfirmed` exact MB). Socrata bbox query around Central Park: **`unconfirmed`** (likely ~5–25 MB). | Dataset name, ID `5zhs-2jue`, URL, `HEIGHTROOF` (feet above ground), `GROUNDELEV`, `BIN`, ~1.08M rows, and NYC Open Data terms confirmed via search (`cityofnewyork.us`, `data.gov`, `github.com/CityOfNewYork/nyc-geo-metadata`). Exact download MB `unconfirmed`. |
| Water bodies | **NYC Planimetric Database: Hydrography** *or* OSM `natural=water` polygons | https://data.cityofnewyork.us/Environment/NYC-Planimetric-Database-Hydrography/ (or from OSM extract above) | **NYC Open Data Terms of Use** (or **ODbL 1.0** if from OSM) | `Source: NYC Open Data` (or `© OpenStreetMap contributors`) | Central Park inland water bodies (Reservoir, The Lake, Harlem Meer, The Pond, Turtle Pond, The Pool, Conservatory Water) | **`unconfirmed`** for NYC Planimetric Hydrography export (likely <50 MB); 0 extra MB if taken from OSM extract. | NYC dataset name, URL, `MultiPolygon` / `NAME` / `FEAT_CODE` attributes confirmed via search (`cityofnewyork.us`). Exact dataset ID and download MB `unconfirmed`. |
| Trees & canopy | **NYC Land Cover Raster Data (2017) – 6in Resolution** *and/or* **NYC Forestry Tree Points** (`k5ta-2trh`) *and/or* OSM `natural=wood` / `landuse=grass` + `natural=tree` | Land cover: https://data.cityofnewyork.us/Environment/Land-Cover-Raster-Data-2017-6in-Resolution/hefz-a37g (note: GitHub metadata search also showed ID `he6d-2qns` — **verify exact live ID before download!**). Tree points: https://data.cityofnewyork.us/Environment/Forestry-Tree-Points/k5ta-2trh | **NYC Open Data Terms of Use** (note: **do NOT** use Central Park Conservancy's proprietary Fall Foliage/Tree maps, which are copyright © Central Park Conservancy; also note TNC's derivative canopy dataset uses CC BY-NC-SA 4.0, non-commercial, so **avoid TNC's derivative**!). | `Source: City of New York (OTI / NYC Parks), NYC Open Data` | **Caveat:** NYC Parks' `Forestry Tree Points` largely *excludes* interior Central Park trees (managed by Central Park Conservancy)! Use the **2017 LiDAR Land Cover** canopy mask (clipped by COG/window if supported) or OSM `natural=wood`/`natural=tree` + procedural fill in wooded zones (The Ramble, North Woods, perimeter lawns). | Full 2017 Land Cover COG mirror is **~37.6 GB** (far too big for this disk!). Clipped Central Park window via HTTP range request / COG or raw zip size: **`unconfirmed`**. Forestry Tree Points: **`unconfirmed`** (street trees outside park perimeter only). | Exclusion of interior Central Park trees confirmed via `nycgovparks.org` NYC Tree Map FAQ. `37.6 GB` COG figure from `source.coop`. ID mismatch (`hefz-a37g` vs `he6d-2qns`) flagged `unconfirmed`. |

### Legal / trademark & artwork checklist

- Avoid trademarked event names/logos (e.g., NYRR race branding, commercial sponsor signage) and copyrighted public sculptures/artworks (e.g., do not model protected statues, murals, or distinctive modern skyscraper logos/signs). Simple extruded building massing from `HEIGHTROOF` footprints avoids architectural trade dress and keeps geometry light.
- Do **not** use The Nature Conservancy's CC BY-NC-SA 4.0 land cover update (non-commercial restriction incompatible with a paid Steam game).
- Do **not** scrape Central Park Conservancy's proprietary tree map.
- OpenStreetMap **requires visible credit** (`© OpenStreetMap contributors`, `openstreetmap.org/copyright`) in the game's UI/Credits.

### Checking one-way direction, real loop length and climb

1. **One-way direction (counterclockwise)**:
   - Central Park Drive is mandatory **counterclockwise** for cyclists (verified via `triptins.com` / cycling references).
   - `scripts/osm_to_world.py` reads OSM `oneway:bicycle` ahead of `oneway` (`yes`/`1`/`true` forward only, `-1`/`reverse` reverse only, `no`/`0`/`false` bidirectional for bikes), splits ways at every node shared with another road way, and traces the selected loop via `--way-ids`, `--name` filters, or ordered `--waypoints` (Dijkstra shortest paths, never exhaustive cycle enumeration).
   - It reads the DEM CRS from GeoTIFF `GeoKeyDirectoryTag` (`34735`) or `--dem-crs` (`epsg:4326`, `epsg:4269`, `epsg:26918`, `epsg:32618`, `epsg:2263`, or explicit `local_meters` for synthetic grids), refuses unknown CRSs, handles vertical units explicitly (`--dem-z-unit`: `meters`, `ft`, `ftus`, or `auto` requiring explicit/GeoTIFF units for `epsg:2263`), and fails if any loop point falls outside the raster or touches nodata.
   - Multipolygon water relations (`type=multipolygon`, `outer`/`inner` rings) are parsed from both OSM XML and Overpass JSON, keeping islands as `holes`.
   - In our local Unreal coordinate frame (`X = east`, `Y = south`, `Z = up`), a counterclockwise geographic loop (East → North → West → South → East) has **negative signed shoelace area** (`sum(x_i * y_{i+1} - x_{i+1} * y_i) < 0`).
   - When `--direction ccw` is passed, the converter checks the traced loop's signed area: if an undirected loop is clockwise it reverses it; if `oneway` tags force it clockwise it **fails with an error** so bad OSM extraction or wrong turn relations are caught immediately.
2. **Real loop length & climb**:
   - Reference targets from published sources (search results above):
     - **Length:** **~6.02 miles (~9.69–9.80 km)** (Central Park Conservancy: 6.02 mi; cycling trackers: 9.77–9.8 km).
     - **Elevation gain:** **~104–125 m (~340–413 ft)** depending on GPS smoothing/sampling (Harlem Hill ~20–25 m / ~80 ft at 4–5%; Cat Hill ~14 m / ~45 ft).
   - `osm_to_world.py` writes `report.json` with:
     - exact closed-loop length (km), cumulative climb (m) at **both** 1 m and 10 m (`RideMenu::SurveyRoutes`) sampling (so we see immediately how smoothing changes climb vs. Strava/RideWithGPS),
     - min/max elevation (m), steepest 100 m grade (%), average uphill grade (%),
     - detected bridge & tunnel/underpass spans and their max DEM correction (m),
     - optional pass/fail checks via `--expected-km 9.75 --expected-climb-m 115 --tolerance-pct 10` (loop length should match within ~2–3%; climb within ~10–15% depending on 10 m smoothing).
   - Cross-check visually against the 4 known transverse-road overpasses (65th, 79th, 86th, 97th St Transverse) and Harlem Hill / Cat Hill positions on the elevation profile before building in Unreal.

---

## 3. Smallest version worth shipping by 19 January (MVP)

### What's in the MVP

1. **Full Park Drive loop only** (~9.8 km, counterclockwise, single route `Full Park Loop`, no sub-loops or bridle paths): road mesh built with `road_mesh.py` (two-way width ~8–9 m or `road_half = 4.0 m`, simple asphalt material reusing `MI_WorldRoad` or `M_ClimbRoad`).
2. **Terrain from real LiDAR DEM** (`1017 × 1017` at `7 m`, `Z_SCALE = 512.0`, real park hills including Harlem Hill, Cat Hill, and gentle rollers, with bridge/underpass height smoothing across the transverse roads).
3. **Trees & park lawns reusing existing assets**:
   - Ground material/layers reusing `biomes.PRESETS["world"]` (`Grass` = park lawns, `Dirt` = mowed turf, `Forest`/`Litter` = wooded slopes, `Rock` = occasional Manhattan schist outcrops). **Zero new ground textures.**
   - Trees reusing already-imported Nanite Fab trees in `/Game/DZ_Assets/DZ_Trees/Meshes/` (`Oak`, `Maple`, `Pine`, `Northern_Red_Oak` via `climb_world.FAB_TREES`) placed from OSM `natural=wood`/`landuse=forest` polygons + sparse lawn scattering (staying clear of the Drive and water).
4. **Water**: flat water-sheet glTF planes for the main visible bodies (Jacqueline Kennedy Onassis Reservoir, The Lake, Harlem Meer, The Pond, Turtle Pond) each placed at its local DEM surface elevation, reusing Harbour Isle's `sea_material()`.
5. **Simple skyline**: extruded flat-shaded / matte-glass boxes from NYC Building Footprints `HEIGHTROOF` for buildings within ~400–600 m outside the park boundary (5th Ave, Central Park South, Central Park West, 110th St), merged into tiled `feat_cp_skyline_*.gltf` meshes (reusing `climb_world`'s existing concrete/glass paints — **no bespoke building textures, no interiors, no windows/facades beyond a simple shared material**).
6. **Menu map & metadata**: `Content/Menu/central_park.{jpg,json}`, `MapDef.h` entry with real `OriginLat`/`OriginLon`, Credits line (`© OpenStreetMap contributors`, `NYC Open Data`).
7. **Packaging**: one `PrimaryAssetRules` line with `ChunkId=10` (or higher) under `[/Script/Engine.AssetManagerSettings]` in `DefaultGame.ini`, plus `+MapsToCook` and `+DirectoriesToAlwaysCook`.

### Explicitly left out of MVP (post-19 Jan)

- Transverse roads, pedestrian paths, bridle paths, The Mall, Bethesda Terrace, Belvedere Castle, Bow Bridge, statues/monuments, playgrounds, ice rink, zoo, boathouse, Metropolitan Museum exterior detail.
- Textured/custom skyscrapers, street-level Manhattan facades, cars/taxis, pedestrians, runners, other cyclists, traffic lights, street signage, park benches/trash cans (beyond optional minimal reuse).
- Per-species Central Park tree inventory matching real locations.
- Custom `sound_field.bin` (use `MapDef.h` biome audio flags `bForest = true, bHarbour = false, bCoastal = false` so `RideAudio.cpp` falls back cleanly).
- Real-world street lamps / night lighting.
- Multi-route road graph / intersections / Upper & Lower loops (keep the MVP a clean 1-edge closed loop so players can ride laps immediately).
- Autumn/winter seasonal variants.

### Expected extra download & disk size (with reasoning)

| Item | Size estimate | Reasoning |
| --- | --- | --- |
| **Source downloads (temporary, outside `Content/`)** | **~150–450 MB** | Overpass bbox (~2–10 MB) + 1 USGS 3DEP 1 m tile (~100–400 MB) *or* clipped NYC 2017 DEM tiles (`unconfirmed`) + Socrata bbox Building Footprints (~5–25 MB) + OSM water (0 MB). **Avoid** the 37.6 GB full Land Cover COG and the 478 MB full-NY Geofabrik PBF. |
| **Intermediate `world_gen/central_park/`** | **~40–80 MB** | `1017²` `height.r16` (2 MB) + 10 `.r8` layers (10 MB) + `road_dist`/`road_fine` (~10–20 MB) + road/skyline/water glTFs (~10–40 MB) + JSONs (~5 MB). Much smaller than `ride_hub`'s 695 MB because it is 1/16 the landscape area and has no custom city kits. |
| **New `Content/CentralPark/` uassets** | **~80–200 MB** | Small `8×8` World Partition landscape (~15–30 MB), ~15 road glTFs, ~10–20 merged skyline tiles, 5 water planes, `DA_RideTrack`, `L_CentralPark.umap` + HLOD. Reuses 100% of `DZ_Trees`, `Megascans`, `M_WorldGround`/`M_ClimbRoad`. |
| **Extra player download (compressed IoStore chunk)** | **~40–120 MB** | Landscape + merged untextured skyline boxes + road ribbons + `central_park.jpg` compress very tightly with Oodle Kraken; all heavy tree/ground textures are already in `chunk 1` (`L_World`). **Caveat:** if `bForceOneChunkPerFile=True` is NOT active when shipped, or if a shared mesh/material is dirtied, Steam update size explodes — see `.ai/steam-updates.md`. |
| **Disk warning (host right now)** | **14 GB free on `/`** | Current free space is tight for Unreal cooks/packages (the director handles disk space before downloads or `L_CentralPark` builds start). |

### FPS risks at Medium quality

1. **Skyline draw calls & Lumen surface cache**: Manhattan perimeter has hundreds of tall buildings visible across open lawns (Sheep Meadow, Great Lawn, Reservoir). *Mitigation:* merge building extrusions into ~8–16 spatial tile meshes (`feat_cp_skyline_*.gltf`), disable dynamic shadows on distant skyline tiles beyond 500 m, disable Nanite on tiny 2-box silhouettes if unnecessary, and keep simple matte materials (watch `DefaultEngine.ini`'s 4096 surface cache limit noted at line 53).
2. **Dense deciduous tree canopy**: Central Park is thickly wooded along the Drive and Ramble; Nanite foliage overdraw + Virtual Shadow Maps can hurt Medium FPS. *Mitigation:* keep far trees (`trees_far.json`) `shadows=False`, `wpo=False`, cap near-tree density to ~1/3–1/2 of Greenwood where needed, and verify `TREE_WIND_TO = 15000 cm` matches `L_World`.
3. **Landscape grass generation**: `grass.GrassMap.UseRuntimeGeneration=1` builds grass around the rider. On `1017²` it's lighter than `4065²`, *but* avoid dense wildflower rows on broad flat lawns until benchmarked on Medium with `bench_ab.sh`.
4. **Lumen Irradiance Volume black patches**: Park Drive sits in tree shade and crosses sunken transverse-road walls; keep `r.Lumen.IrradianceFieldGather.ProbeOcclusionBias=1.6` and check with `scripts/black_patches.py`.
5. **Road trace fallback triangles**: Always apply `climb_world.whole_fallback()` to road meshes so tyres don't float or sink on Harlem Hill / Cat Hill.

### Ordered steps with Unreal time estimates

| # | Step | Unreal time | Notes |
| --- | --- | --- | --- |
| 0 | **Done (this step):** `.ai/central-park.md` + `scripts/osm_to_world.py` + synthetic tests | 0 min | No downloads, no Unreal. |
| 1 | Director handles disk space & approves downloads | 0 min | Verify exact tile sizes before fetching. |
| 2 | Finish `the-game-can-load-more-than-one-map` Part 2 (map picker, `OC_MAP`, `-RideDevMaps`) | ~20–30 min | Build + short capture already planned on that ticket. |
| 3 | Download clipped source data (Overpass bbox, 1 USGS/NYC DEM tile, Socrata building bbox) & run `scripts/osm_to_world.py` | 0 min | Verify `report.json`: CCW winding, ~9.7–9.8 km, ~104–125 m climb, smooth transverse bridges. |
| 4 | Write `make_cp_level.py` (roads, `.r8` layers, `road_dist`/`road_fine`, trees, water sheets, extruded skyline tiles) & update `climb_world.py` road/feature folder isolation + `make_menu_map.py` stem support | 0 min | Offline numpy/glTF generation; verify with `road_cover.py` + `preflight.py`. |
| 5 | Add `central_park` to `MapDef.h` (`-RideDevMaps` first or feature-gated) + `DefaultGame.ini` | ~5 min | `syntax_check.sh --all` + `build_editor.sh` (~5 min). |
| 6 | First `L_CentralPark` build in Unreal (`ground` + `dress` + stills) | ~20–35 min | Smaller `1017²` landscape than `L_World` (~30 min full build), reusing existing ground/tree assets — no plant-master rebuild needed! |
| 7 | Visual fix loop (road width/tarmac, bridge parapets, skyline material/tint, water heights, tree density) — 2–3 passes | ~30–60 min | Each `dress` pass ~8–15 min; `look` checks seconds–minutes. |
| 8 | Ride QA (`ride_test.sh` full lap, `road_probe.py` + `road_touch.py`, `black_patches.py`, Medium `bench_ab.sh` FPS) | ~30–45 min | Verify Harlem Hill, Cat Hill, closure seam, GPS/GPX output lat/lon. |
| 9 | Update `MapDef.h` (player-visible), add OSM + NYC Open Data credits in UI, run package smoke test | ~25–45 min | One full package build + smoke ride (coordinate with `small-game-changes-make-small-steam-updates`). |
| | **Total Unreal time** | **~2.0–3.5 hours** | Spread across several shared-queue sessions. |

### Honest assessment: is 19 January realistic?

Today is **26 December 2026** (24 days until **19 January 2027**).

- **Yes, the MVP is realistic by 19 January — *with conditions*:**
  - The total Unreal time for the MVP is modest (~2–3.5 hours) because it reuses `DZ_Trees`, `M_WorldGround`, `MI_WorldRoad`, `road_mesh.py`, `climb_world.py`, and `MapDef.h`.
  - **Main risks to the date:**
    1. **Disk space** (14 GB free on `/` right now; the director handles disk space).
    2. **Dependencies on other tickets**: Part 2 of `the-game-can-load-more-than-one-map` must land first (chunking from `#1319` is already on `master`); if a **crit circuit** also goes ahead of Central Park (as suggested on `the-game-can-load-more-than-one-map`), Central Park's buffer shrinks sharply.
    3. **Real-world data cleanup**: OSM relations for Central Park Drive include pedestrian crossings, bike-lane splits, spurs, and bridge tags that may need manual way filtering before `osm_to_world.py` traces a clean single loop.
    4. **Visual bar**: An extruded-box skyline + reused `DZ_Trees` will look *good and rideable*, clearly recognizable as Central Park, **not** AAA Midtown Manhattan. If the user expects detailed landmarks (Bethesda Terrace, Gapstow Bridge, glass-curtain Midtown towers), **19 January is not realistic** and Central Park should either ship as this clean MVP or slip past release.

---

## 5. Steps 3 and 4: results on the real data (no Unreal yet)

Sources in `~/.cache/veloverse/central_park_src`: `dem_ny_cmpg_2013_x58y452.tif` (USGS 3DEP 1 m,
public domain, UTM 18N; used instead of the NYC 2017 DEM above), `osm.json` (Overpass, ODbL) and
`buildings.geojson` (NYC footprints). Run from `veloverse/` inside `nix develop`, about 30 s,
peak ~5 GB:

```sh
S=~/.cache/veloverse/central_park_src; OUT=<scratch outside the repo>
python3 scripts/osm_to_world.py --osm $S/osm.json --dem $S/dem_ny_cmpg_2013_x58y452.tif \
  --dem-z-unit meters --buildings $S/buildings.geojson --highways pedestrian \
  --name "West Drive,East Drive,Center Drive" --extra-way-ids 318476060 \
  --origin 40.7825,-73.9720 --start 40.7672,-73.9767 --res 890 --extent-m 6223 \
  --expected-km 9.8 --expected-climb-m 115 --ride-out $OUT/ride_cp
python3 scripts/make_cp_level.py --ride $OUT/ride_cp --osm $S/osm.json --out $OUT/level_cp
```

OSM tags the Park Drive `highway=pedestrian`; way 318476060 closes a gap in Center Drive.

| | Result | Plan |
| --- | --- | --- |
| Length | 9.78 km, counterclockwise | 9.69–9.80 km |
| Climb | **100.5 m** (100.4 m sampled at 10 m) | 104–125 m: 3.5% under the low end |
| Height | 7.8–37.8 m above sea level | |
| Steepest grade over 100 m | 5.2% | Harlem Hill 4–5% |

The climb shortfall: the raw DEM along the line gives 105.7 m at 10 m steps (134 m at 1 m, mostly
noise); bridge spans and grade fitting take it to 100. `report.json` says `climb_ok: false`.
The heights show no dips over 1 m where the Drive crosses the transverse roads.

Level: 890² at 7 m, 9,099 trees, 34 lakes each at its own height (Reservoir 35.0 m, The Lake
16.7 m, Harlem Meer 3.9 m), rivers carved under the sea plane, 6,045 buildings in 41 blocks.
`road_cover.py` and `preflight.py` pass on it.

### For the Unreal build

- `OC_SRC=$OUT/level_cp OC_LEVEL=/Game/CentralPark/L_CentralPark`. The source's `asset_root`
  refuses any level outside `/Game/CentralPark`, keeps road meshes and road maps there, loads
  the shared materials as saved, and refuses `rebuild-ground`.
- Not tried in Unreal: none of the import or build steps.
- The shared grass and plant materials read L_World's road maps, so grass is not folded back
  from the Park Drive. Check for bare patches and grass through the road; a fix needs Central
  Park's own blade materials. Ops that tune shared materials would change L_World too.
- No rock layer from slope; rock comes only from OSM `bare_rock`. Lake water is a flat paint.

### Credits (all three required wherever the map is shown)

- © OpenStreetMap contributors, ODbL: https://www.openstreetmap.org/copyright
- Buildings: NYC Office of Technology and Innovation (OTI), NYC Open Data
- Elevation: U.S. Geological Survey, 3DEP 1-Meter DEM (NY_CMPG_2013), public domain

`make_cp_level.py` writes them to `credits.txt`. Showing them in the game is not done.

## 6. Step 5: built and rideable (dev map, 26 Dec)

`/Game/CentralPark/L_CentralPark` is built from `level_cp` with `oc.py build-level --stage ground`,
then `--stage dress` (about 10 minutes each), with `OC_SRC` and `OC_LEVEL` set. `level_cp` is
`make_cp_level.py --ride .../ride_cp --osm .../osm.json --out <dir>`; the current one is in the
scratch of ticket `central-park-s-bridges-have-no-seams-and-the-city-stands-across-a-street-from-th`.
A change to roads, features or trees alone needs only `--stage dress`.
It is `central_park` in `MapDef.h`, behind `-RideDevMaps`, and is cooked. An own source writes only
under its own folder: ground, blades, plants, water, facades, cloud instance. The menu picture is
`OC_MENU_STEM=central_park python3 scripts/make_menu_map.py`.

Looks (26 Dec): lawn grass, leaf litter and ferns under the woods, dark mica schist on mapped rock,
procedural facades (`M_FeatureFacade`), stone parapets on the bridges. Plants fold off the road by
their base, so each gets a "Road clear" of its own reach.

The loop is one closed road, decks included (a road per deck left a wedge across the tarmac on
bends), with a stone ledge between a deck's edge and its parapet. Where the park boundary is within
90 m of the Drive, `border` adds a 1.15 m wall, pavement, a 16 m street, the far pavement and beech
street trees (2.7 km). Building positions and heights were checked against the data and are right:
they start about 28 m outside the boundary, and the road runs 13-19 m inside it at the reservoir.
