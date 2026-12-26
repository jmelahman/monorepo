#include "ScatterKind.h"

#include <cassert>

int main()
{
	using Veloverse::ShouldThinScatter;

	// Real plants, grass blades, flowers, bushes, trees, rocks, logs and roots still thin.
	assert(ShouldThinScatter("/Game/Climb/Blades/blade_short/blade_short_A/StaticMeshes/SM_blade_short_A.SM_blade_short_A", "SM_blade_short_A"));
	assert(ShouldThinScatter("/Game/CentralPark/Blades/blade_mid/SM_blade_mid.SM_blade_mid", "SM_blade_mid"));
	assert(ShouldThinScatter("/Game/PN_MeadowFlowers/Meshes/flowerMesh/flower_02_01.flower_02_01", "flower_02_01"));
	assert(ShouldThinScatter("/Game/Coast_Dunes_Environment_Set/Foliage/Meshes/SM_beach_grass_01_1.SM_beach_grass_01_1", "SM_beach_grass_01_1"));
	assert(ShouldThinScatter("/Game/Coast_Dunes_Environment_Set/Foliage/Meshes/SM_beach_rose_01_with_white_flowers.SM_beach_rose_01_with_white_flowers", "SM_beach_rose_01_with_white_flowers"));
	assert(ShouldThinScatter("/Game/Coast_Dunes_Environment_Set/Details/Meshes/SM_beach_driftwood_05.SM_beach_driftwood_05", "SM_beach_driftwood_05"));
	assert(ShouldThinScatter("/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Trees/SM_Bush_A_01.SM_Bush_A_01", "SM_Bush_A_01"));
	assert(ShouldThinScatter("/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Rocks/SM_Rock_12.SM_Rock_12", "SM_Rock_12"));
	assert(ShouldThinScatter("/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Props/SM_Log_01.SM_Log_01", "SM_Log_01"));
	assert(ShouldThinScatter("/Game/DZ_Assets/DZ_Trees/Meshes/Oak/SM_Oak_1.SM_Oak_1", "SM_Oak_1"));
	assert(ShouldThinScatter("/Game/Rock_Pack/Mesh/Low/SM_Rock_C.SM_Rock_C", "SM_Rock_C"));
	assert(ShouldThinScatter("/Game/Megascans/shared/fern/SM_fern_VarA.SM_fern_VarA", "SM_fern_VarA"));
	assert(ShouldThinScatter("/Game/Megascans/forest/nordic_forest_ground_patch_root/SM_nordic_forest_ground_patch_root.SM_nordic_forest_ground_patch_root", "SM_nordic_forest_ground_patch_root"));
	assert(ShouldThinScatter("/Game/Megascans/forest/fallen_log/SM_fallen_log.SM_fallen_log", "SM_fallen_log"));
	assert(ShouldThinScatter("/Game/Megascans/mountain/tundra_boulder/SM_tundra_boulder.SM_tundra_boulder", "SM_tundra_boulder"));
	assert(ShouldThinScatter("/Game/Megascans/mountain/rocky_snow_pile/SM_rocky_snow_pile.SM_rocky_snow_pile", "SM_rocky_snow_pile"));
	assert(ShouldThinScatter("/Game/Megascans/coast/eroded_pine_log/SM_eroded_pine_log.SM_eroded_pine_log", "SM_eroded_pine_log"));
	assert(ShouldThinScatter("/Game/Megascans/coast/nordic_beach_boulder_venjcjyqx/SM_nordic_beach_boulder_venjcjyqx.SM_nordic_beach_boulder_venjcjyqx", "SM_nordic_beach_boulder_venjcjyqx"));
	assert(ShouldThinScatter("/Game/Megascans/coast/marram_grass/SM_marram_grass.SM_marram_grass", "SM_marram_grass"));
	assert(ShouldThinScatter("/Game/Megascans/urban/boxwood/SM_boxwood_VarC.SM_boxwood_VarC", "SM_boxwood_VarC"));
	assert(ShouldThinScatter("/Game/Megascans/urban/chinese_fan_palm/SM_chinese_fan_palm.SM_chinese_fan_palm", "SM_chinese_fan_palm"));
	assert(ShouldThinScatter("/Game/Coast/Gen/Kit/V_tuft_0.V_tuft_0", "V_tuft_0"));
	assert(ShouldThinScatter("/Game/Coast/Gen/Kit/V_ajisai_1.V_ajisai_1", "V_ajisai_1"));
	assert(ShouldThinScatter("/Game/Coast/PH/fern_02/SM_fern_02.SM_fern_02", "SM_fern_02"));

	// Benches never thin.
	assert(!ShouldThinScatter("/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_Bench.SM_TP2_Bench", "SM_TP2_Bench"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/park_bench_wood/SM_park_bench_wood.SM_park_bench_wood", "SM_park_bench_wood"));
	assert(!ShouldThinScatter("/Game/ModernCityEnvironment01/Meshes/SM_Bench01.SM_Bench01", "SM_Bench01"));
	assert(!ShouldThinScatter("/Game/ModernCityEnvironment01/Meshes/SM_Bench02.SM_Bench02", "SM_Bench02"));
	assert(!ShouldThinScatter("/Game/Coast/PH/painted_wooden_bench/SM_painted_wooden_bench.SM_painted_wooden_bench", "SM_painted_wooden_bench"));

	// Bins and trash cans never thin.
	assert(!ShouldThinScatter("/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_Trashcan.SM_TP2_Trashcan", "SM_TP2_Trashcan"));
	assert(!ShouldThinScatter("/Game/ModernCityEnvironment01/Meshes/SM_Bin_001.SM_Bin_001", "SM_Bin_001"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/street_trash_can/SM_street_trash_can.SM_street_trash_can", "SM_street_trash_can"));
	assert(!ShouldThinScatter("/Game/Coast/PH/trashbag/SM_trashbag.SM_trashbag", "SM_trashbag"));

	// Signs and waymarkers never thin.
	assert(!ShouldThinScatter("/Game/Megascans/urban/no_stopping_road_sign_uiyvcgffa/SM_no_stopping_road_sign_uiyvcgffa.SM_no_stopping_road_sign_uiyvcgffa", "SM_no_stopping_road_sign_uiyvcgffa"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/parking_road_sign_ui1lbhlbb/SM_parking_road_sign_ui1lbhlbb.SM_parking_road_sign_ui1lbhlbb", "SM_parking_road_sign_ui1lbhlbb"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/stop_slow_traffic_sign/SM_stop_slow_traffic_sign.SM_stop_slow_traffic_sign", "SM_stop_slow_traffic_sign"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_pch_route_sign/StaticMeshes/pch_route_sign.pch_route_sign", "pch_route_sign"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_wood_signpost/StaticMeshes/wood_signpost.wood_signpost", "wood_signpost"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_stone_milestone/StaticMeshes/stone_milestone.stone_milestone", "stone_milestone"));

	// Lamps and traffic lights never thin.
	assert(!ShouldThinScatter("/Game/World/CityProps/old_street_lamp/Old_street_lamp.Old_street_lamp", "Old_street_lamp"));
	assert(!ShouldThinScatter("/Game/World/CityProps/old_street_lamp/Bulb.Bulb", "Bulb"));
	assert(!ShouldThinScatter("/Game/ModernCityEnvironment01/Meshes/SM_Lamp_001.SM_Lamp_001", "SM_Lamp_001"));
	assert(!ShouldThinScatter("/Game/ModernCityEnvironment01/Meshes/SM_Traffic_Lamp_001.SM_Traffic_Lamp_001", "SM_Traffic_Lamp_001"));
	assert(!ShouldThinScatter("/Game/Deko_MatrixDemo/City/Meshes/SM_BLDG_Prop_Lamp_Wall_A01_N1.SM_BLDG_Prop_Lamp_Wall_A01_N1", "SM_BLDG_Prop_Lamp_Wall_A01_N1"));
	assert(!ShouldThinScatter("/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_Lantern_1.SM_TP2_Lantern_1", "SM_TP2_Lantern_1"));
	assert(!ShouldThinScatter("/Game/Coast/Gen/Kit/V_toro_0.V_toro_0", "V_toro_0"));

	// Bollards, fences, guardrails, walls and barriers never thin.
	assert(!ShouldThinScatter("/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_Bollard_1.SM_TP2_Bollard_1", "SM_TP2_Bollard_1"));
	assert(!ShouldThinScatter("/Game/Megascans/coast/wooden_bollard/SM_wooden_bollard.SM_wooden_bollard", "SM_wooden_bollard"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/metal_bollard/SM_metal_bollard.SM_metal_bollard", "SM_metal_bollard"));
	assert(!ShouldThinScatter("/Game/Coast_Dunes_Environment_Set/Fences/Meshes/SM_wooden_fence_A.SM_wooden_fence_A", "SM_wooden_fence_A"));
	assert(!ShouldThinScatter("/Game/Deko_MatrixDemo/City/Meshes/SM_Fence_ChainLink_A01_N1.SM_Fence_ChainLink_A01_N1", "SM_Fence_ChainLink_A01_N1"));
	assert(!ShouldThinScatter("/Game/Coast/Gen/Kit/V_fence_0.V_fence_0", "V_fence_0"));
	assert(!ShouldThinScatter("/Game/Megascans/coast/modular_metal_guardrail_kit/xb1icckdw_LOD0_TIER1_000.xb1icckdw_LOD0_TIER1_000", "xb1icckdw_LOD0_TIER1_000"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_pch_rail_post_ext/StaticMeshes/pch_rail_post_ext.pch_rail_post_ext", "pch_rail_post_ext"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_pch_rail_bent_m020/StaticMeshes/pch_rail_bent_m020.pch_rail_bent_m020", "pch_rail_bent_m020"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_pch_rail_terminal/StaticMeshes/pch_rail_terminal.pch_rail_terminal", "pch_rail_terminal"));
	assert(!ShouldThinScatter("/Game/Megascans/coast/mossy_stone_wall/SM_mossy_stone_wall.SM_mossy_stone_wall", "SM_mossy_stone_wall"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/modular_concrete_median/SM_modular_concrete_median.SM_modular_concrete_median", "SM_modular_concrete_median"));
	assert(!ShouldThinScatter("/Game/European_Col_Traffic_Props_vol2/Meshes/SM_TP2_Barrier_1.SM_TP2_Barrier_1", "SM_TP2_Barrier_1"));
	assert(!ShouldThinScatter("/Game/Coast/PH/concrete_road_barrier/SM_concrete_road_barrier.SM_concrete_road_barrier", "SM_concrete_road_barrier"));

	// Other placed street/building/harbour props and unknown assets never thin.
	assert(!ShouldThinScatter("/Game/Megascans/urban/fire_hydrant_uh4ocfafa/SM_fire_hydrant_uh4ocfafa.SM_fire_hydrant_uh4ocfafa", "SM_fire_hydrant_uh4ocfafa"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/mailbox_uhcjaisfa/SM_mailbox_uhcjaisfa.SM_mailbox_uhcjaisfa", "SM_mailbox_uhcjaisfa"));
	assert(!ShouldThinScatter("/Game/Megascans/urban/parking_meter_ujpkaadfa/SM_parking_meter_ujpkaadfa.SM_parking_meter_ujpkaadfa", "SM_parking_meter_ujpkaadfa"));
	assert(!ShouldThinScatter("/Game/World/CityProps/police_classic/PDoor_FL.PDoor_FL", "PDoor_FL"));
	assert(!ShouldThinScatter("/Game/World/CityProps/bus_stop/bus_stop_LOD0.bus_stop_LOD0", "bus_stop_LOD0"));
	assert(!ShouldThinScatter("/Game/Deko_MatrixDemo/City/Meshes/SM_BLDG_Prop_AC_Window_A01_N1.SM_BLDG_Prop_AC_Window_A01_N1", "SM_BLDG_Prop_AC_Window_A01_N1"));
	assert(!ShouldThinScatter("/Game/World/Features/v0000000000/feat_town_sidewalk_seg/StaticMeshes/town_sidewalk_seg.town_sidewalk_seg", "town_sidewalk_seg"));
	assert(!ShouldThinScatter("/Game/FuturePack/Props/SM_NewBench.SM_NewBench", "SM_NewBench"));
}
