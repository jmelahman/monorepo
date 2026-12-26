// Which instanced scatter meshes thin with foliage.DensityScale on lower Foliage quality presets.
// Placed objects (benches, bins, signs, lamps, bollards, fences, guardrails, walls, vehicles,
// building props, road markings, waymarkers) must never thin: only natural plants, ground cover,
// trees, rocks, logs and coastal debris do. Allowlist so newly added prop assets default to staying
// in place. Plain C++ with no engine types, tested by tests/scatter_kind_test.cpp.
#pragma once

#include <initializer_list>
#include <string_view>

namespace Veloverse
{
inline bool ContainsAny(std::string_view Text, std::initializer_list<std::string_view> Needles)
{
	for (std::string_view Needle : Needles)
	{
		if (Text.find(Needle) != std::string_view::npos)
		{
			return true;
		}
	}
	return false;
}

inline bool ShouldThinScatter(std::string_view Path, std::string_view Name)
{
	// Grass blades (L_World, L_Hero, L_CentralPark).
	if (Path.find("/Blades/") != std::string_view::npos)
	{
		return true;
	}
	// Legacy L_Coast generated kit: only tufts and hydrangeas are plants; lanterns, fences and
	// vending machines share the /Gen/ folder and must stay.
	if (Path.find("/Gen/") != std::string_view::npos)
	{
		return Name.starts_with("V_tuft") || Name.starts_with("V_ajisai");
	}
	// Trees and shrubs (matches both /Trees/ and /DZ_Trees/, as RideGameMode::IsTree does).
	if (Path.find("Trees/") != std::string_view::npos)
	{
		return true;
	}
	// Wildflowers and coastal dune foliage/natural debris (never Coast_Dunes/Fences/).
	if (ContainsAny(Path, {"/PN_MeadowFlowers/", "/Coast_Dunes_Environment_Set/Foliage/",
	                       "/Coast_Dunes_Environment_Set/Details/"}))
	{
		return true;
	}
	// Rocks, boulders and winter fallen logs.
	if (ContainsAny(Path, {"/Rock_Pack/", "/NaturePack_WinterEnvironment/Meshes/Rocks/",
	                       "/NaturePack_WinterEnvironment/Meshes/Props/SM_Log_"}))
	{
		return true;
	}
	// Natural Megascans biome folders.
	if (ContainsAny(Path, {"/Megascans/shared/", "/Megascans/forest/", "/Megascans/mountain/",
	                       "/Megascans/desert/", "/Megascans/climb/"}))
	{
		return true;
	}
	// Megascans coast mixes natural assets with guardrails, stone walls, bollards, posts and ropes.
	if (Path.find("/Megascans/coast/") != std::string_view::npos)
	{
		return ContainsAny(
			Path, {"/alexandra_palm/", "/beach_pebbles/", "/beach_rock", "/bigleaf_hydrangea/",
		           "/boxwood_", "/coast_african_debris_driftwood", "/driftwood_", "/eroded_pine_log/",
		           "/granite_cliff", "/huge_beach_rock", "/huge_nordic_coastal_cliff/",
		           "/large_nordic_coastal_cliff/", "/marram_grass/", "/nordic_beach_",
		           "/rauk_formation_", "/scattered_beach_rocks/", "/thai_beach_log/",
		           "/tropical_palm/", "/volcanic_dolerite_cliff/"});
	}
	// Megascans urban is mostly street furniture and industrial props; only plants thin.
	if (Path.find("/Megascans/urban/") != std::string_view::npos)
	{
		return ContainsAny(Path, {"/boxwood/", "/chinese_fan_palm/"});
	}
	// Legacy L_Coast Poly Haven ground cover: exempt the non-plant props that live beside it.
	if (Path.find("/Coast/PH/") != std::string_view::npos)
	{
		return !ContainsAny(
			Path, {"/painted_wooden_bench/", "/concrete_road_barrier/", "/modular_electricity_poles/",
		           "/trashbag/", "/Barrel_02/", "/plastic_crate_01/", "/wooden_bucket_01/",
		           "/wooden_crate_02/"});
	}
	// Everything else (/World/Features/, /World/CityProps/, /European_Col_Traffic_Props_vol2/,
	// /ModernCityEnvironment01/, /Deko_MatrixDemo/, /Coast_Dunes_Environment_Set/Fences/, unknown)
	// stays at full count on every quality preset.
	return false;
}
} // namespace Veloverse
