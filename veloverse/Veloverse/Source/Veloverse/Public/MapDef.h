// Map definitions: each playable map's identity, level, track and road graph, routes, menu map
// files, start-screen camera spots, regions and geo origin. Plain C++ with no engine types, so
// tests/map_def_test.cpp checks it without Unreal.
//
// Part 1 keeps today's world (Harbour Isle, /Game/World/L_World) as the sole entry so players see
// no change yet; adding a map later is a new FMapDef entry here plus its level, assets, menu map
// and packaging chunk.
#pragma once

#include <algorithm>
#include <array>
#include <cctype>
#include <cstddef>
#include <cstdint>
#include <span>
#include <string>
#include <string_view>
#include <vector>

namespace Veloverse
{
struct FMapBackdropSpot
{
	const char* Name = "";
	double XCm = 0.0;
	double YCm = 0.0;
	double ZCm = 0.0;
	double RadiusCm = 5000.0;
};

struct FMapRegion
{
	const char* Name = "";  // display and stats key
	const char* Match = ""; // primary substring matched on stretch/climb names (case-insensitive)
	const char* Alias = nullptr; // optional alternate substring (e.g. British spelling, short form)
	std::uint32_t Colour = 0xBDB6A8; // 0xRRGGBB on maps, charts and HUD stretch bar
	bool bColourMatchesAlias = false; // true to match Alias when resolving chart/HUD colour
	bool bListed = true;              // shown as a row in Stats > Regions ridden
	bool bOffRoadFallback = false;
	bool bSea = false;
	bool bCoastal = false;
	bool bHarbour = false;
	bool bForest = false;
	bool bMoor = false;
	bool bDesert = false;
	bool bSnow = false;
	float BirdLevel = 1.f;
};

// Aggregated biome flags for a stretch name on a map, matching any overlapping regions.
struct FRegionFlags
{
	bool bOffRoadFallback = false;
	bool bSea = false;
	bool bCoastal = false;
	bool bHarbour = false;
	bool bForest = false;
	bool bMoor = false;
	bool bDesert = false;
	bool bSnow = false;
	float BirdLevel = 1.f;
};

struct FMapDef
{
	const char* Id = "";             // stable id stored in saved rides ("harbour_isle")
	const char* DisplayName = "";    // player-facing name ("Harbor Isle")
	const char* Level = "";          // long package name ("/Game/World/L_World")
	const char* TrackAsset = "";     // default track asset path (also owns DA_RideTrack->Routes)
	const char* RoadGraphAsset = ""; // asset carrying NetNodes/NetRoads/NetTurns/NetPoints
	std::span<const char* const> RetiredRoutes;
	const char* MenuMapJson = "";  // relative to Content/
	const char* MenuMapImage = ""; // relative to Content/
	std::span<const FMapBackdropSpot> BackdropSpots;
	std::span<const char* const> TourStops;
	const char* DefaultRegion = "";  // fallback start label when no place matches
	const char* FallbackRegion = ""; // label used for unknown stretches on route maps
	double OriginLat = -48.876667;   // Point Nemo default for fictional worlds
	double OriginLon = -123.393333;
	std::span<const FMapRegion> Regions;
	bool bDevOnly = false;           // shown only with -RideDevMaps; never listed to players
	const char* Credits = "";        // data attribution shown on screen while riding this map
	const char* SoundField = "";     // relative to Content/ (e.g. "Audio/sound_field.bin"); empty if none
};

namespace Maps
{
inline bool ContainsIgnoreCase(std::string_view Haystack, std::string_view Needle)
{
	if (Needle.empty())
	{
		return false;
	}
	if (Needle.size() > Haystack.size())
	{
		return false;
	}
	auto Eq = [](char A, char B)
	{
		return std::tolower(static_cast<unsigned char>(A)) == std::tolower(static_cast<unsigned char>(B));
	};
	return std::search(Haystack.begin(), Haystack.end(), Needle.begin(), Needle.end(), Eq) != Haystack.end();
}

inline bool EqualsIgnoreCase(std::string_view A, std::string_view B)
{
	if (A.size() != B.size())
	{
		return false;
	}
	for (std::size_t I = 0; I < A.size(); ++I)
	{
		if (std::tolower(static_cast<unsigned char>(A[I])) != std::tolower(static_cast<unsigned char>(B[I])))
		{
			return false;
		}
	}
	return true;
}

inline std::string StripPieAndSuffix(std::string_view LevelName)
{
	std::string Out(LevelName);
	const std::size_t Pie = Out.find("UEDPIE_");
	if (Pie != std::string::npos)
	{
		const std::size_t AfterNum = Out.find('_', Pie + 7);
		if (AfterNum != std::string::npos)
		{
			Out.erase(Pie, AfterNum + 1 - Pie);
		}
	}
	const std::size_t Dot = Out.find('.');
	if (Dot != std::string::npos)
	{
		Out.erase(Dot);
	}
	return Out;
}

namespace Detail
{
inline constexpr std::array<const char*, 1> HarbourRetiredRoutes = {
    "Twin Peaks: Vael & Frostholm",
};

// The design board's Vael still: where its camera stood, in cm ("ride_02_vael" in info.json).
inline constexpr std::array<FMapBackdropSpot, 1> HarbourBackdrops = {{
    {"vael_pine_valley", -6022.73 * 100.0, -6151.28 * 100.0, 445.19 * 100.0, 5000.0},
}};

inline constexpr std::array<const char*, 3> HarbourTourStops = {"QUAY", "GW_C", "MOOR_C"};

// Listed regions appear in Stats > Regions ridden in this order.
// Harbor (flat urban lakefront/606) and The Coast (Big Sur cliffs/rollers) are distinct regions.
// Non-listed entries ("Town", "Sands") carry biome/audio flags without adding Stats rows.
inline constexpr std::array<FMapRegion, 8> HarbourRegions = {{
    {"Harbor", "Harbor", "Harbour", 0xE08B5A, true, true, false, true, true, true, false, false, false, false, 1.f},
    {"The Coast", "The Coast", "Coast", 0x5BB5C9, false, true, false, true, true, false, false, false, false, false,
     1.f},
    {"Greenwood", "Greenwood", nullptr, 0x4E9A5B, false, true, false, false, false, false, true, false, false, false,
     1.f},
    {"Vael", "Vael", nullptr, 0xD9D4CC, false, true, true, false, false, false, false, true, false, false, 0.35f},
    {"The Moor", "The Moor", "Moor", 0xA77BC0, false, true, true, false, false, false, false, true, false, false,
     0.5f},
    {"Frostholm", "Frostholm", "Frost", 0xDCEEFF, false, true, true, false, false, false, false, true, false, true,
     0.12f},
    {"Town", "Town", nullptr, 0xE08B5A, false, false, false, true, false, true, false, false, false, false, 1.f},
    {"Sands", "Sands", nullptr, 0xBDB6A8, false, false, false, false, false, false, false, false, true, false, 1.f},
}};

inline constexpr std::array<FMapRegion, 1> CoastTestRegions = {{
    {"The Coast", "Coast", nullptr, 0x5BB5C9, false, true, false, true, true, false, false, false, false, false, 1.f},
}};

inline constexpr std::array<FMapDef, 1> PlayerRegistry = {{
    {
        "harbour_isle",
        "Harbor Isle",
        "/Game/World/L_World",
        "/Game/World/Ride/DA_RideTrack.DA_RideTrack",
        "/Game/World/Ride/DA_RideTrack.DA_RideTrack",
        HarbourRetiredRoutes,
        "Menu/map.json",
        "Menu/map.jpg",
        HarbourBackdrops,
        HarbourTourStops,
        "Harbor",
        "The Coast",
        -48.876667, // Point Nemo
        -123.393333,
        HarbourRegions,
        false,
        "",
        "Audio/sound_field.bin",
    },
}};

inline constexpr std::array<FMapRegion, 1> CentralParkRegions = {{
    {"Central Park", "Central Park", nullptr, 0x6FAE52, false, true, false, false, false, false, true, false, false,
     false, 0.8f},
}};

inline constexpr std::array<const char*, 3> InnerSoundTourStops = {"H", "C", "M"};

// Listed regions match LINK_REGIONS in scripts/v2_1/atlas.py and drive map labels, route region
// shares, Stats > Regions ridden, audio beds, bird levels and weather flags.
inline constexpr std::array<FMapRegion, 8> InnerSoundRegions = {{
    {"Lakefront", "Lakefront", nullptr, 0xE08B5A, false, true, false, true, true, true, false, false, false, false,
     1.f},
    {"Turquoise Cay", "Turquoise Cay", "Cay", 0x45C4B0, false, true, false, true, true, false, false, false, false,
     false, 1.f},
    {"Dune Well", "Dune Well", nullptr, 0xD4B574, false, true, false, false, false, false, false, false, true, false,
     0.6f},
    {"Olive Steps", "Olive Steps", nullptr, 0xA3AD62, false, true, false, false, false, false, false, true, false,
     false, 0.6f},
    {"Jade Gorge", "Jade Gorge", "Jade", 0x4E9A5B, false, true, false, false, false, false, true, false, false, false,
     1.f},
    {"West Shelf", "West Shelf", nullptr, 0x5BB5C9, false, true, false, true, true, false, false, false, false, false,
     0.9f},
    {"Basalt & Steam", "Basalt & Steam", nullptr, 0x8C7B75, false, true, false, true, true, false, false, true, false,
     false, 0.35f},
    {"The Crown", "The Crown", "Crown", 0xDCEEFF, false, true, false, false, false, false, false, true, false, true,
     0.15f},
}};

// Includes developer-only maps, never listed to players. The test maps are never cooked into
// packages; Central Park is (DefaultGame.ini).
inline constexpr std::array<FMapDef, 4> AllRegistry = {{
    PlayerRegistry[0],
    {
        "coast_test",
        "Coast (Dev)",
        "/Game/Coast/L_Coast",
        "/Game/Coast/Ride/DA_RideTrack.DA_RideTrack",
        "/Game/Coast/Ride/DA_RideTrack.DA_RideTrack",
        {},
        "",
        "",
        {},
        {},
        "The Coast",
        "The Coast",
        -48.876667,
        -123.393333,
        CoastTestRegions,
        true,
    },
    {
        "central_park",
        "Central Park (Dev)",
        "/Game/CentralPark/L_CentralPark",
        "/Game/CentralPark/Ride/DA_RideTrack.DA_RideTrack",
        "/Game/CentralPark/Ride/DA_RideTrack.DA_RideTrack",
        {},
        "Menu/central_park.json",
        "Menu/central_park.jpg",
        {},
        {},
        "Central Park",
        "Central Park",
        40.7825,
        -73.972,
        CentralParkRegions,
        true,
        "Map data: © OpenStreetMap contributors (ODbL) · NYC Open Data · USGS",
    },
    {
        "inner_sound",
        "Inner Sound (Dev)",
        "/Game/World_v2/L_World_v2",
        "/Game/World_v2/Ride/DA_RideTrack.DA_RideTrack",
        "/Game/World_v2/Ride/DA_RideTrack.DA_RideTrack",
        {},
        "Menu/inner_sound.json",
        "Menu/inner_sound.jpg",
        {},
        InnerSoundTourStops,
        "Lakefront",
        "Lakefront",
        -48.876667, // Point Nemo
        -123.393333,
        InnerSoundRegions,
        true,
        "",
        "Audio/inner_sound_field.bin",
    },
}};
} // namespace Detail

inline std::span<const FMapDef> AllMaps() { return Detail::PlayerRegistry; }

inline bool IsMapIncluded(const FMapDef& M, bool bIncludeDev, bool bIncludeInnerSound)
{
	return !M.bDevOnly || bIncludeDev || (bIncludeInnerSound && EqualsIgnoreCase(M.Id, "inner_sound"));
}

inline const FMapDef* CanonicalMapPtr(const FMapDef& M)
{
	return &M == &Detail::AllRegistry[0] ? &Detail::PlayerRegistry[0] : &M;
}

inline std::vector<const FMapDef*> AvailableMaps(bool bIncludeDev = false, bool bIncludeInnerSound = false)
{
	std::vector<const FMapDef*> Out;
	for (const FMapDef& M : Detail::AllRegistry)
	{
		if (IsMapIncluded(M, bIncludeDev, bIncludeInnerSound))
		{
			Out.push_back(CanonicalMapPtr(M));
		}
	}
	return Out;
}

inline const FMapDef& DefaultMap() { return Detail::PlayerRegistry[0]; }

inline const FMapDef* FindById(std::string_view Id, bool bIncludeDev = false, bool bIncludeInnerSound = false)
{
	if (Id.empty())
	{
		return nullptr;
	}
	for (const FMapDef& M : Detail::AllRegistry)
	{
		if (IsMapIncluded(M, bIncludeDev, bIncludeInnerSound) && EqualsIgnoreCase(M.Id, Id))
		{
			return CanonicalMapPtr(M);
		}
	}
	return nullptr;
}

inline const FMapDef& FindOrDefault(std::string_view Id, bool bIncludeDev = false, bool bIncludeInnerSound = false)
{
	const FMapDef* Found = FindById(Id, bIncludeDev, bIncludeInnerSound);
	return Found ? *Found : DefaultMap();
}

inline const FMapDef* FindByLevel(std::string_view LevelName, bool bIncludeDev = false, bool bIncludeInnerSound = false)
{
	if (LevelName.empty())
	{
		return nullptr;
	}
	const std::string Clean = StripPieAndSuffix(LevelName);
	for (const FMapDef& M : Detail::AllRegistry)
	{
		if (IsMapIncluded(M, bIncludeDev, bIncludeInnerSound) && EqualsIgnoreCase(M.Level, Clean))
		{
			return CanonicalMapPtr(M);
		}
	}
	return nullptr;
}

// Resolve a saved profile's last_map against the currently available maps, falling back to
// DefaultMap() when empty or missing from this build (e.g. dev map flag off or map removed).
inline const FMapDef& ResolveLastMap(std::string_view StoredMapId, std::span<const FMapDef* const> Available)
{
	if (!StoredMapId.empty())
	{
		for (const FMapDef* M : Available)
		{
			if (M && EqualsIgnoreCase(M->Id, StoredMapId))
			{
				return *M;
			}
		}
	}
	return DefaultMap();
}

// Old rides saved before map ids existed have an empty/missing "map" field and belong to today's
// default world. Unknown non-empty ids are preserved verbatim so rides from another build/map are
// not silently reassigned to Harbour Isle.
// Returns an owning std::string so callers passing temporaries (such as TCHAR_TO_UTF8) can never
// keep a dangling view past the full-expression.
inline std::string ResolveRideMapId(std::string_view StoredMapId)
{
	return StoredMapId.empty() ? std::string(DefaultMap().Id) : std::string(StoredMapId);
}

inline bool IsRetiredRoute(const FMapDef& Map, std::string_view Title)
{
	for (const char* Retired : Map.RetiredRoutes)
	{
		if (EqualsIgnoreCase(Retired, Title))
		{
			return true;
		}
	}
	return false;
}

inline std::uint32_t RegionColourHex(const FMapDef& Map, std::string_view Name, std::uint32_t Fallback = 0xBDB6A8)
{
	// Match aliases marked for colour first (preserves Harbour -> Harbor orange priority).
	for (const FMapRegion& R : Map.Regions)
	{
		if (R.bListed && R.bColourMatchesAlias && R.Alias && ContainsIgnoreCase(Name, R.Alias))
		{
			return R.Colour;
		}
	}
	for (const FMapRegion& R : Map.Regions)
	{
		if (R.bListed && ContainsIgnoreCase(Name, R.Match))
		{
			return R.Colour;
		}
	}
	return Fallback;
}

// Returns an owning std::string so callers passing temporaries (such as TCHAR_TO_UTF8) can never
// keep a dangling view past the full-expression.
inline std::string RegionLabel(const FMapDef& Map, std::string_view Name)
{
	for (const FMapRegion& R : Map.Regions)
	{
		if (!R.bListed || !R.Alias)
		{
			continue;
		}
		if (Name == R.Alias)
		{
			return std::string(R.Name);
		}
	}
	if (EqualsIgnoreCase(Map.Id, "harbour_isle") && Name == "Harbour Isle")
	{
		return std::string(Map.DefaultRegion);
	}
	return std::string(Name);
}

inline FRegionFlags RegionFlagsFor(const FMapDef& Map, std::string_view StretchName)
{
	FRegionFlags Out;
	bool bBirdSet = false;
	for (const FMapRegion& R : Map.Regions)
	{
		const bool bHit =
		    ContainsIgnoreCase(StretchName, R.Match) || (R.Alias && ContainsIgnoreCase(StretchName, R.Alias));
		if (!bHit)
		{
			continue;
		}
		Out.bOffRoadFallback = Out.bOffRoadFallback || R.bOffRoadFallback;
		Out.bSea = Out.bSea || R.bSea;
		Out.bCoastal = Out.bCoastal || R.bCoastal;
		Out.bHarbour = Out.bHarbour || R.bHarbour;
		Out.bForest = Out.bForest || R.bForest;
		Out.bMoor = Out.bMoor || R.bMoor;
		Out.bDesert = Out.bDesert || R.bDesert;
		Out.bSnow = Out.bSnow || R.bSnow;
		if (!bBirdSet || R.BirdLevel < Out.BirdLevel)
		{
			Out.BirdLevel = R.BirdLevel;
			bBirdSet = true;
		}
	}
	return Out;
}

inline bool StretchHasSea(const FMapDef& Map, std::string_view StretchName)
{
	return RegionFlagsFor(Map, StretchName).bSea;
}

struct FStretchSpan
{
	std::string Label;
	double Metres = 0.0;
};

struct FNextRegion
{
	std::string Label; // empty when no different region (or finish on an open route) lies ahead
	double Metres = 0.0;
};

// The next region to announce after stretch In on a route of LengthM metres, skipping stretches
// whose display label matches the current region so the HUD never reads "HARBOR · Harbor in 1.2 km".
inline FNextRegion NextRegionAfter(const std::vector<FStretchSpan>& Stretches, int In, double Here, double LengthM,
                                   bool bClosed)
{
	const int N = static_cast<int>(Stretches.size());
	if (In < 0)
	{
		if (N > 0)
		{
			return {Stretches[0].Label, Stretches[0].Metres - Here};
		}
		return !bClosed ? FNextRegion{"finish", LengthM - Here} : FNextRegion{};
	}
	if (In >= N)
	{
		return !bClosed ? FNextRegion{"finish", LengthM - Here} : FNextRegion{};
	}
	const std::string_view Current = Stretches[In].Label;
	const int MaxSteps = bClosed ? (N - 1) : (N - 1 - In);
	for (int Step = 1; Step <= MaxSteps; ++Step)
	{
		const int J = bClosed ? ((In + Step) % N) : (In + Step);
		if (!EqualsIgnoreCase(Stretches[J].Label, Current))
		{
			const double Dist = J > In ? (Stretches[J].Metres - Here) : (LengthM - Here + Stretches[J].Metres);
			return {Stretches[J].Label, Dist};
		}
	}
	return !bClosed ? FNextRegion{"finish", LengthM - Here} : FNextRegion{};
}
} // namespace Maps
} // namespace Veloverse
