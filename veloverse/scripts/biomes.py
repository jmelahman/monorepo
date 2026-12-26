"""Biome presets for the climb pipeline: what each landscape layer is made of and what grows on
it, per biome. No Unreal here, so the generator and the tests can read it too.

One level slot (L_Hero) holds one biome at a time. To switch:

    OC_BIOME=desert <generator>                            (writes "biome" into info.json)
    oc.py restart && oc.py rebuild-ground && oc.py restart && oc.py build-level && oc.py look ...

`oc_climb.py` reads the biome from info.json when it loads and lays the preset over its own
tables with `apply`. The alpine forest is the base: its preset is empty. Grass types are saved
per biome (GT_<biome>_<layer>), so switching back is quick.

The seven paint layers are fixed names; a preset says what each one *is* in that biome:

| layer  | alpine              | desert                  | coast                     |
| Forest | litter + grass      | sand + dry mud patches  | dry sand + grass patches  |
| Grass  | meadow              | dry mud flats           | meadow                    |
| Desert | treeline heath      | (unused)                | (unused)                  |
| Sand   | cut banks' soil     | cracked mud banks       | rippled sand banks        |
| Dirt   | path edge           | path edge, dusty        | path edge, sandy          |
| Rock   | granite             | granite tinted red      | granite                   |
| Snow   | snow                | (unused)                | wet beach at the waterline|

A preset's keys are oc_climb table names. SURFACES, MIXES, LOOK_TINTS, LOOK_GREYS, STEEP,
SHADE, BLADE_LOOK and PROP_LOOK are laid over the base key by key; FLAT and GRASS replace the
base
(GRASS keeps the base's layers named in KEEP_GRASS). Rows are oc_climb's: see GRASS there.

Every value below is a first guess that has been built once at most. Tune with `oc.py look`
(--tint, --grey, --blade-param) before baking, as CLAUDE.md says.
"""

DRY_BLADES = {
    "Root colour": (0.12, 0.1, 0.04),
    "Tip colour": (0.3, 0.25, 0.1),
    "Drift tint": (1.0, 0.9, 0.7),
    "Dry share": 0.8,
    "Translucency": (0.2, 0.17, 0.06),
}
SAND = (0.62, 0.47, 0.29)
MUD = (0.42, 0.31, 0.19)

PRESETS = {
    "alpine": {},
    # Farmland and lanes: the alpine tables on a generator shape with open fields.
    "meadow": {},
    "desert": {
        # Sand is several times brighter than the alpine greens the standard look is exposed
        # for: at ev=-2.6 it blew out to white whatever its tint (10 Nov).
        "POST": {"ev": -0.4},
        "SURFACES": {
            "Forest": ("desert", "bright_desert_sand", (1.0, 1.0, 1.0)),
            "Grass": ("desert", "dry_mud_ground", (1.0, 1.0, 1.0)),
            "Sand": ("desert", "dry_cracked_mud", (1.0, 1.0, 1.0)),
            "Dirt": ("desert", "dry_mud_ground", (1.0, 1.0, 1.0)),
        },
        "MIXES": {
            # Dry mud pans in the sand, tens of metres across: the scrub grows on them.
            "Forest": ("desert", "dry_mud_ground", "patches", 18.0, (-1.0, 2.0)),
            "Grass": ("desert", "dry_cracked_mud", "patches", 20.0),
            "Sand": ("desert", "bright_desert_sand", "patches", 4.0),
            "Dirt": ("desert", "bright_desert_sand", "patches", 4.0),
            "Rock": ("desert", "dry_cracked_mud", "patches", 12.0),
        },
        "LOOK_TINTS": {
            "Forest": SAND,
            "Forest mix": MUD,
            "Grass": MUD,
            "Grass mix": (0.5, 0.38, 0.24),
            "Sand": (0.45, 0.3, 0.18),
            "Sand mix": SAND,
            "Dirt": MUD,
            "Dirt mix": SAND,
            "Rock": (0.5, 0.29, 0.17),  # red sandstone from grey granite
            "Rock mix": (0.5, 0.33, 0.2),
        },
        "LOOK_GREYS": {
            "Forest": 0.5,
            "Forest mix": 0.5,
            "Grass": 0.5,
            "Grass mix": 0.5,
            "Sand": 0.5,
            "Sand mix": 0.5,
            "Dirt": 0.5,
            "Dirt mix": 0.5,
            "Rock": 0.8,
            "Rock mix": 0.6,
        },
        "STEEP": {k: (0.85, 0.7, 0.55) for k in ("Forest", "Sand", "Dirt")},
        "BLADE_LOOK": DRY_BLADES,
        "PROP_LOOK": {
            "canyon_sandstone_boulder": {"Tint": (1.0, 1.0, 1.0)},
            "rock_sandstone": {"Tint": (1.0, 1.0, 1.0)},
        },
        "GRASS": {
            # The mud pans: straw tufts, dry grass and dead scrub.
            "Forest": (
                ("climb", "blade_short", 30.0, 2500, 4000, (0.6, 1.0)),
                ("climb", "blade_mid", 25.0, 3000, 5000, (0.6, 1.0)),
                ("desert", "dry_grass", 2.0, 4000, 6000, (0.8, 1.5)),
                ("desert", "dead_shrubs", 0.6, 6000, 9000, (0.8, 1.6)),
            ),
            # Open sand: cacti and sandstone, far apart.
            "Forest floor": (
                ("desert", "dead_shrubs", 0.25, 6000, 9000, (0.8, 1.6)),
                ("desert", "desert_american_plant_cactus_medium_11", 0.12, 9000, 12000, (1.0, 2.2)),
                (
                    "desert",
                    "desert_american_plant_branch_cactus_large_03",
                    0.08,
                    9000,
                    12000,
                    (3.0, 6.0),
                ),
                ("desert", "canyon_sandstone_boulder", 0.15, 9000, 12000, (0.8, 2.5)),
                ("desert", "rock_sandstone", 0.6, 6000, 8000, (0.8, 2.0)),
                ("desert", "desert_western_cluster_rock_medium_05", 0.04, 12000, 15000),
            ),
            "Grass": (
                ("climb", "blade_short", 60.0, 2500, 4000, (0.6, 1.1)),
                ("climb", "blade_mid", 50.0, 3000, 5000, (0.6, 1.1)),
                ("desert", "dry_grass", 3.0, 4000, 6000, (0.8, 1.5)),
                ("desert", "dead_shrubs", 0.3, 6000, 9000),
            ),
            "Sand": (
                ("desert", "rock_sandstone", 1.0, 6000, 8000, (0.6, 1.6)),
                ("desert", "dry_grass", 1.0, 4000, 6000),
            ),
        },
    },
    "coast": {
        "POST": {"ev": -1.6},  # between the greens and the sand: -0.8 left the grass dark
        "SURFACES": {
            "Forest": ("coast", "trampled_beach_sand", (1.0, 1.0, 1.0)),
            "Sand": ("coast", "rippled_sand", (1.0, 1.0, 1.0)),
            "Dirt": ("coast", "trampled_beach_sand", (1.0, 1.0, 1.0)),
        },
        "MIXES": {
            "Forest": ("shared", "uncut_grass", "patches", 14.0, (-1.8, 1.4)),
            "Sand": ("coast", "beach_pebbles", "patches", 5.0),
            "Dirt": ("coast", "beach_pebbles", "patches", 4.0),
        },
        "LOOK_TINTS": {
            "Forest": (0.55, 0.47, 0.33),
            "Sand": (0.55, 0.47, 0.33),
            "Sand mix": (0.4, 0.37, 0.32),
            "Dirt": (0.5, 0.43, 0.3),
            "Dirt mix": (0.4, 0.37, 0.32),
            "Snow": (0.42, 0.36, 0.26),  # wet sand, darker than the dry sand above it
        },
        "LOOK_GREYS": {"Forest": 0.3, "Sand": 0.3, "Dirt": 0.3, "Sand mix": 0.3, "Dirt mix": 0.3},
        "STEEP": {k: (0.9, 0.85, 0.75) for k in ("Forest", "Sand", "Dirt")},
        "FLAT": {},  # the Snow layer is wet sand here, in its own colour
        "KEEP_GRASS": ("Grass",),
        "GRASS": {
            # Grass patches behind the beach, with fan palms.
            "Forest": (
                ("climb", "blade_short", 120.0, 2500, 4000, (0.8, 1.3)),
                ("climb", "blade_mid", 100.0, 3000, 5000, (0.8, 1.3)),
                ("coast", "marram_grass", 3.0, 3000, 5000, (1.0, 1.8)),
                ("urban", "chinese_fan_palm", 0.1, 9000, 12000, (1.5, 3.0)),
            ),
            # Dry sand: marram, palms, driftwood.
            "Forest floor": (
                ("coast", "marram_grass", 4.0, 3000, 5000, (1.0, 1.8)),
                ("coast", "alexandra_palm", 0.15, 9000, 12000, (2.0, 4.0)),
                ("coast", "tropical_palm", 0.15, 9000, 12000, (2.0, 4.0)),
                ("coast", "nordic_beach_rocks", 0.05, 12000, 15000),
                ("coast", "eroded_pine_log", 0.03, 9000, 12000),
            ),
            "Sand": (("coast", "marram_grass", 3.0, 3000, 5000, (1.0, 1.8)),),
            # The waterline.
            "Snow": (
                ("coast", "nordic_beach_rocks", 0.08, 12000, 15000),
                ("coast", "thai_beach_log", 0.03, 9000, 12000),
            ),
        },
    },
}
# "POST" is not laid over a table: the look setup adds it to the look's `--post` keys.
# The whole world as one level (make_world_level.py, L_World): the alpine climb's layers for the
# green ground, with the desert's sand on the Desert layer and the beaches on Sand. The look is
# the alpine daylight (ev -2.6), so the sand is tinted darker than in the desert's own preset
# (ev -0.4). Grass keeps the alpine rows bar the heath's and the cut banks'.
PRESETS["world"] = {
    # Dirt is the cut banks' ground: short turf, the Grass layer's look. Until 23 Nov it was also
    # the road's shoulder (make_world_level.paint_band).
    "SURFACES": {
        "Desert": ("desert", "bright_desert_sand", (1.0, 1.0, 1.0)),
        # v55: rippled sand, not trampled: its footprints, with the pebbles' near-white patches
        # over them, read as cracked mud from the road and at the harbour (v52-v54 stills).
        "Sand": ("coast", "rippled_sand", (1.0, 1.0, 1.0)),
        "Dirt": ("shared", "uncut_grass", (0.55, 0.58, 0.42)),
        # Verge is the bare sand beside the road in the desert and on the beaches
        # (make_world_level.py): Desert's sand with no mix and no GRASS row, so nothing grows.
        "Verge": ("desert", "bright_desert_sand", (1.0, 1.0, 1.0)),
        # The Moor's heath (make_world_level.py): bare peat between the heather, with stony
        # gravel through it. The moss floor used until 22 Dec was near black under its tint
        # beside the pale gravel: the gaps between clumps read as holes (art-direction fix 10).
        "Heath": ("forest", "soil_mud", (1.0, 1.0, 1.0)),
        # Frostholm's snow: the scanned snow cover (grain and dirty melt flecks in its D/N/M)
        # instead of smooth wet sand, tiled at drift scale (TILE_CM); its height shade keeps the
        # blue hollows and white crests.
        "Snow": ("mountain", "snow_pile_xgxhcjxqx", (1.0, 1.0, 1.0)),
        # The woods' floor under the crowns (make_world_level.paint_litter): Forest's litter with
        # no grass patches, so the deadfall and the trunks' feet show (v129: a lawn hid them).
        "Litter": ("forest", "forest_floor", (0.5, 0.46, 0.44)),
        # Vael's rock walls (art-direction row 8): the cliff-face scan, whose large fractured
        # planes and cracks read as bedded granite. granite_rocky_ground is a 2 m prop scan of
        # rock clumps on black padding; tiled on a wall it read as repeated cells.
        "Rock": ("coast", "granite_cliff_rivav", (0.85, 0.85, 0.85)),
    },
    "MIXES": {
        # Large slabs of a second cliff scan break up the granite wall's tiling (no soil patches:
        # rocky_forest_path's 2 m dark clumps made the wall's cells).
        "Rock": ("mountain", "sharp_cliff", "patches", 55.0, (-1.4, 1.8)),
        "Heath": ("shared", "gravel_on_soil", "patches", 6.0, (-2.6, 1.6)),
        "Desert": ("desert", "dry_mud_ground", "patches", 30.0),
        # Wet sand along the water (the sea is at 0): below 1.2 m, fading over the next 0.6 m.
        "Sand": ("coast", "thai_wet_beach_sand", "wet", 120.0),
        "Dirt": ("shared", "lawn_grass", "patches", 30.0),
    },
    "FLAT": {},
    "SHADE": {
        # Snow's scan colour multiplied by the blue low to white high shade of its height map
        # (brighter than the base wet-sand preset so the scan stays white).
        "Snow": ((0.70, 0.77, 0.89), (0.98, 1.0, 1.04)),
    },
    "LOOK_TINTS": {
        "Dirt": (0.04, 0.075, 0.014),
        "Dirt mix": (0.04, 0.07, 0.014),
        "Desert": (0.2, 0.15, 0.09),
        # 15 Nov: nearer the sand, as its patches read as dark blotches on the dunes (wf_70000).
        "Desert mix": (0.16, 0.115, 0.07),
        "Verge": (0.2, 0.15, 0.09),
        # Heath: warm dark peat and grey-brown stones within twice its brightness, so the gaps
        # read as ground and not as holes.
        "Heath": (0.75, 0.72, 0.80),
        "Heath mix": (0.20, 0.19, 0.18),
        # Darker and warmer than Forest's open floor, as shaded litter is (Gemini, g7).
        "Litter": (0.26, 0.18, 0.085),
        # Warm natural coastal beach sand instead of dark mud; wet waterline darker.
        "Sand": (0.40, 0.34, 0.23),
        "Sand mix": (0.24, 0.21, 0.17),
        # Snow: the scanned snow cover's mean is 0.88, so the height shade above is scaled up to
        # read white.
        "Snow": (1.30, 1.27, 1.22),
        # Grey granite, lifted to balance matte Rock specular (0.05 vs 0.3) so slopes keep
        # today's brightness while LOOK_GREYS 0.85 keeps Frostholm cool.
        "Rock": (0.48, 0.49, 0.52),
        "Rock mix": (0.45, 0.46, 0.50),
    },
    "LOOK_GREYS": {
        # Cliff scans carry warm tan stains; grey them almost fully so the wall stays cool granite.
        "Rock": 0.85,
        "Rock mix": 0.85,
        "Desert": 0.4,
        "Desert mix": 0.4,
        "Verge": 0.4,
        "Sand": 0.3,
        "Sand mix": 0.3,
        "Dirt": 0.0,
        "Dirt mix": 0.0,
        "Heath": 0.2,
        "Heath mix": 0.45,
        "Litter": 0.25,
    },
    # Past the heather's cull the heath takes its colour (MI_Heath's olive and rust, a little
    # straw), as the meadow takes its blades'.
    # The meadow's canopy from 0 m in the blades' own deep green: the lime floor between near
    # blades was the brightest thing on the Moor and the coast (v93; trial B in g1e won). In full
    # sun even (0.05, 0.09, 0.02) read lime: g1i's darkest green, a deep olive, won.
    "CANOPY": {
        "Grass": (0.02, 0.04, 0.008),
        "Dirt": (0.02, 0.04, 0.008),
        "Heath": (0.075, 0.066, 0.03),
    },
    "CANOPY_NEAR": {"Grass": (0.0, 800.0 / 1.4), "Dirt": (0.0, 800.0 / 1.4)},
    "CANOPY_SLOPE": {"Grass": 0.6, "Dirt": 0.6, "Heath": 0.7},
    # Rock's steep faces darker and bedded (gap 7): Vael's and the Moor's cuts read as pale
    # plaster in the sun (vael_still_30300).
    "STEEP": {
        "Desert": (0.85, 0.7, 0.55),
        "Sand": (0.9, 0.85, 0.75),
        # 30 Nov (h9a, Gemini): darker and a little cooler, with no strata bands, so the cliff
        # walls read as grey crag, not striped tan sandstone (out/qa/harbor_plan/rock_*.jpg).
        "Rock": (0.85, 0.85, 0.88),
    },
    "STRATA": {"Rock": 0.0},
    # 15 Nov (gap 10, out/qa/wf_*): Red Sands' mud patches fade at their edge, not chequered by
    # the mud scan's tiled height; the rock's border wanders off the paint's 7 m samples; the far
    # grass is dimmer on slopes, where it read lime in the sun; and the faces' scans are sampled
    # larger far off, as the tops' are (SIDE_FAR, below).
    "MIX_EDGE": {"Desert": 0.15},
    # Cliff-scan tiles in cm (their scans are 20-30 m faces, not 2 m ground patches): near
    # planes and cracks read first, and the far 6x sample tiles at ~75 m so one face spans the
    # wall rather than repeating cell-sized clumps.
    "TILE_CM": {"granite_cliff_rivav": 1200.0, "sharp_cliff": 1300.0, "soil_mud": 220.0},
    "EDGE_NOISE": {"Rock": 1.6},
    "SIDE_FAR": True,
    # Vael's and the Moor's cut banks: broken stone close by, under the cliff scans' 12 m tiles.
    "NEAR_DETAIL": {"Rock": ("shared", "gravel", 260.0, 0.157, (4000.0, 14000.0))},
    "KEEP_GRASS": ("Grass", "Forest", "Forest floor", "Rock"),
    "GRASS": {
        # Plush natural meadow turf: shorter procedural turf base + 3-4x denser broad-leaf
        # Megascans clovers, dandelions, plantain, thyme, and real grass tufts (eliminating
        # tall vertical "angel hair pasta" uniformity).
        "Grass": (
            ("climb", "blade_short", 210.0, 3500, 7500, (0.45, 0.78)),
            ("climb", "blade_mid", 95.0, 4500, 8500, (0.42, 0.70)),
            ("climb", "blade_tall", 10.0, 4500, 8500, (0.45, 0.72)),
            # Sparse far-clump LOD reaching ~115 m base for seamless progressive fade.
            ("climb", "blade_mid", 22.0, 5500, 11500, (0.95, 1.40)),
            ("shared", "wheat_grass", 4.5, 2800, 4500),
            ("shared", "tall_grass", 2.8, 3000, 4800),
            ("shared", "ribbon_grass", 2.4, 2600, 4200),
            ("shared", "clovers", 32.0, 2000, 3400),
            ("shared", "clover_varieties", 18.0, 2000, 3400),
            ("shared", "leafy_dandelions", 10.0, 2000, 3400),
            ("shared", "yellow_flower", 0.45, 2400, 3800),
            ("shared", "bermuda_buttercup", 0.35, 2400, 3800),
            ("shared", "white_everlasting", 0.28, 2400, 3800),
            ("shared", "white_windflower", 0.35, 2400, 3800),
            ("shared", "thyme", 3.0, 2000, 3400),
            ("shared", "ribwort_plantain", 2.5, 2400, 3800),
            ("shared", "field_poppy", 0.12, 2600, 4000),
            ("shared", "common_hemp_nettle", 0.25, 2600, 4000),
        ),
        # Harbour Town / Lincoln Park mowed lawn & cut banks (G6): plush, dense short-cut turf
        # with low clover and no tall meadow stalks or wildflowers. EndCull=18500 puts Dirt ahead
        # of Forest floor/Sand in UE5's far-first UpdateGrass() queue so Harbor's lawn loads first
        # (MI_Blade's Fade end still smoothly fades blades out before culling).
        "Dirt": (
            ("climb", "blade_short", 310.0, 10000, 18500, (0.72, 1.05)),
            ("shared", "clovers", 18.0, 2000, 3600),
            ("shared", "clover_varieties", 10.0, 2000, 3600),
        ),
        "Desert": (
            ("desert", "dry_grass", 4.5, 4000, 6500, (0.8, 1.5)),
            ("desert", "dead_shrubs", 1.3, 11000, 16500, (0.8, 1.6)),
            ("desert", "desert_american_plant_cactus_medium_11", 0.14, 12000, 18000, (1.0, 2.2)),
            ("desert", "canyon_sandstone_boulder", 0.14, 12000, 18000, (0.8, 2.5)),
            ("desert", "rock_sandstone", 0.55, 6000, 9000, (0.8, 2.0)),
        ),
        # The Moor's heath (gap 8): dense woody crowberry/lingonberry scrub, tundra grass, sedge,
        # and cotton grass breaking up the procedural heath tussocks so it reads as moorland.
        # Woody shrubs (crowberry/lingonberry) load far out (95-145 m base) so they appear first
        # and never visibly bounce/pop up in mid-range.
        "Heath": (
            ("climb", "heath_low", 190.0, 4000, 8000, (0.65, 1.15)),
            ("climb", "heath_tuft", 65.0, 4000, 8000, (0.65, 1.15)),
            # Sparse far-heather LOD stretching Moor heather out to ~120 m base.
            ("climb", "heath_tuft", 16.0, 5500, 12000, (1.10, 1.65)),
            ("climb", "blade_short", 45.0, 3500, 7500, (0.50, 0.90)),
            ("mountain", "crowberry", 6.0, 9500, 14500),
            ("forest", "lingonberry", 4.5, 9500, 14500),
            ("shared", "tundra_grass", 12.0, 3200, 5500),
            ("shared", "dense_flat_sedge", 4.5, 3200, 5500),
            ("mountain", "cotton_grass", 3.0, 3200, 5500),
            ("forest", "nordic_forest_rock_small", 0.5, 6000, 9000),
            # Small stones lying in the peat between clumps, 8-35 cm (the scan is 0.6-1.2 m).
            ("forest", "nordic_forest_rock_small", 4.0, 6000, 9000, (0.14, 0.32)),
            ("mountain", "tundra_boulder", 0.05, 12000, 16000),
        ),
        "Sand": (
            # California coastal headlands & clean sandy beaches (no yellow marram straw).
            # Larger shrubs (hydrangea, boxwood, crowberry) load first at 120-180 m base.
            ("coast", "bigleaf_hydrangea", 0.35, 12000, 18000, (0.7, 1.15)),
            ("urban", "boxwood", 0.45, 12000, 18000, (0.7, 1.2)),
            ("coast", "nordic_beach_rocks", 0.06, 12000, 16000),
            ("coast", "eroded_pine_log", 0.02, 9000, 13000),
            ("shared", "sea_campion", 0.55, 2500, 4500),
            ("mountain", "crowberry", 0.45, 9500, 14500),
            ("shared", "three_cornered_garlic", 0.25, 2500, 4000),
            ("coast", "scattered_beach_rocks", 0.12, 9000, 12000),
            ("coast", "driftwood_branch_02", 0.03, 9000, 12000),
            ("coast", "coast_african_debris_driftwood_01", 0.02, 9000, 12000),
            ("coast", "rauk_formation_rock_small_09", 0.015, 12000, 15000),
        ),
    },
}
LAID_OVER = (
    "SURFACES",
    "MIXES",
    "LOOK_TINTS",
    "LOOK_GREYS",
    "STEEP",
    "SHADE",
    "BLADE_LOOK",
    "PROP_LOOK",
    "MIX_EDGE",
    "TILE_CM",
    "EDGE_NOISE",
    "CANOPY_SLOPE",
    "STRATA",
    "CANOPY",
    "CANOPY_NEAR",
    "NEAR_DETAIL",
)


def apply(name, tables):
    """Lays preset `name` over `tables` (oc_climb's globals), in place."""
    preset = PRESETS[name]
    for key in LAID_OVER:
        tables[key].update(preset.get(key, {}))
    if "SIDE_FAR" in preset:
        tables["SIDE_FAR"] = preset["SIDE_FAR"]
    if "FLAT" in preset:
        tables["FLAT"].clear()
        tables["FLAT"].update(preset["FLAT"])
    if "GRASS" in preset:
        kept = {k: tables["GRASS"][k] for k in preset.get("KEEP_GRASS", ())}
        tables["GRASS"].clear()
        tables["GRASS"].update({**kept, **preset["GRASS"]})
