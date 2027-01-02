// Checks MapDef.h without the engine. Run with tests/run.sh.
#include "MapDef.h"

#include <cmath>
#include <cstdio>
#include <string>
#include <string_view>
#include <type_traits>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What)
{
	std::printf("%s %s\n", Ok ? "ok  " : "FAIL", What);
	Failures += Ok ? 0 : 1;
}

static bool Near(double A, double B, double Tol = 1e-6) { return std::abs(A - B) <= Tol; }

int main()
{
	// Registry has today's world as its sole entry.
	Check(Maps::AllMaps().size() == 1, "registry has exactly one map in Part 1");
	const FMapDef& Def = Maps::DefaultMap();
	Check(std::string_view(Def.Id) == "harbour_isle", "default map id is harbour_isle");
	Check(std::string_view(Def.DisplayName) == "Harbor Isle", "default display name is Harbor Isle");
	Check(std::string_view(Def.Level) == "/Game/World/L_World", "default level is /Game/World/L_World");
	Check(std::string_view(Def.TrackAsset) == "/Game/World/Ride/DA_RideTrack.DA_RideTrack",
	      "default track asset path matches");
	Check(std::string_view(Def.RoadGraphAsset) == "/Game/World/Ride/DA_RideTrack.DA_RideTrack",
	      "default road graph asset path matches");
	Check(std::string_view(Def.MenuMapJson) == "Menu/map.json", "menu map json matches");
	Check(std::string_view(Def.MenuMapImage) == "Menu/map.jpg", "menu map image matches");
	Check(std::string_view(Def.SoundField) == "Audio/sound_field.bin", "default sound field path matches");
	Check(Def.RetiredRoutes.size() == 1, "default map lists 1 retired route");
	Check(Maps::IsRetiredRoute(Def, "Twin Peaks: Vael & Frostholm"), "retired route recognized");
	Check(!Maps::IsRetiredRoute(Def, "The Grand Tour"), "active route is not retired");
	Check(Def.BackdropSpots.size() == 1, "default map has 1 backdrop spot");
	Check(Near(Def.BackdropSpots[0].XCm, -602273.0) && Near(Def.BackdropSpots[0].YCm, -615128.0) &&
	          Near(Def.BackdropSpots[0].ZCm, 44519.0),
	      "backdrop spot matches ride_02_vael coordinates");
	Check(Def.TourStops.size() == 3 && std::string_view(Def.TourStops[0]) == "QUAY", "tour stops match");
	Check(Near(Def.OriginLat, -48.876667) && Near(Def.OriginLon, -123.393333), "geo origin is Point Nemo");

	// Id and level lookups.
	Check(Maps::FindById("harbour_isle") == &Def, "FindById finds harbour_isle");
	Check(Maps::FindById("HARBOUR_ISLE") == &Def, "FindById is case-insensitive");
	Check(Maps::FindById("central_park") == nullptr, "FindById returns null for a dev map");
	Check(Maps::FindById("") == nullptr, "FindById returns null for empty id");
	Check(&Maps::FindOrDefault("") == &Def, "FindOrDefault returns default for empty id");
	Check(&Maps::FindOrDefault("central_park") == &Def, "FindOrDefault returns default for unknown id");

	Check(Maps::FindByLevel("/Game/World/L_World") == &Def, "FindByLevel matches bare package");
	Check(Maps::FindByLevel("/Game/World/L_World.L_World") == &Def, "FindByLevel strips object suffix");
	Check(Maps::FindByLevel("/Game/World/UEDPIE_0_L_World") == &Def, "FindByLevel strips PIE prefix");
	Check(Maps::FindByLevel("/Game/Coast/L_Coast") == nullptr, "FindByLevel returns null for test level");

	// Returning owning std::string prevents dangling views when callers pass temporaries.
	static_assert(std::is_same_v<decltype(Maps::ResolveRideMapId(std::string_view{})), std::string>,
	              "ResolveRideMapId must return owning std::string");
	static_assert(std::is_same_v<decltype(Maps::RegionLabel(Def, std::string_view{})), std::string>,
	              "RegionLabel must return owning std::string");
	const std::string OwnedMapId = Maps::ResolveRideMapId(std::string("central_park_temporary_id_long_enough"));
	const std::string OwnedLabel = Maps::RegionLabel(Def, std::string("Greenwood_temporary_label_long_enough"));
	Check(OwnedMapId == "central_park_temporary_id_long_enough", "ResolveRideMapId owns bytes past temporary");
	Check(OwnedLabel == "Greenwood_temporary_label_long_enough", "RegionLabel owns bytes past temporary");

	// Ride map id resolution: missing/empty -> default map; unknown non-empty preserved.
	Check(Maps::ResolveRideMapId("") == "harbour_isle", "old ride without map id counts as harbour_isle");
	Check(Maps::ResolveRideMapId("harbour_isle") == "harbour_isle", "explicit harbour_isle preserved");
	Check(Maps::ResolveRideMapId("central_park") == "central_park", "future map id preserved verbatim");

	// Regions: colours, labels and listed order.
	int Listed = 0;
	for (const FMapRegion& R : Def.Regions)
	{
		if (R.bListed)
		{
			++Listed;
		}
	}
	Check(Listed == 6, "6 listed regions match Stats > Regions ridden");
	Check(Maps::RegionColourHex(Def, "Harbor") == 0xE08B5A, "Harbor colour matches");
	Check(Maps::RegionColourHex(Def, "Harbour Town") == 0xE08B5A, "Harbour alias colour matches");
	Check(Maps::RegionColourHex(Def, "The Coast") == 0x5BB5C9, "The Coast colour matches");
	Check(Maps::RegionColourHex(Def, "Greenwood") == 0x4E9A5B, "Greenwood colour matches");
	Check(Maps::RegionColourHex(Def, "Vael") == 0xD9D4CC, "Vael colour matches");
	Check(Maps::RegionColourHex(Def, "The Moor") == 0xA77BC0, "The Moor colour matches");
	Check(Maps::RegionColourHex(Def, "Frostholm") == 0xDCEEFF, "Frostholm colour matches");
	Check(Maps::RegionColourHex(Def, "Unknown", 0xBDB6A8) == 0xBDB6A8, "unknown region returns fallback colour");
	Check(Maps::RegionColourHex(Def, "Moor & Sea Cliffs", 0xBDB6A8) == 0xBDB6A8,
	      "climb title matching preserves old exact colour behaviour");

	Check(Maps::RegionLabel(Def, "Harbour") == "Harbor", "Harbour normalizes to Harbor");
	Check(Maps::RegionLabel(Def, "Harbour Isle") == "Harbor", "Harbour Isle normalizes to Harbor");
	Check(Maps::RegionLabel(Def, "Greenwood") == "Greenwood", "Greenwood label unchanged");
	Check(Maps::RegionLabel(Def, "The Coast") == "The Coast", "The Coast label unchanged");

	// Biome flags for audio, surface, snow and birds.
	const FRegionFlags Harbour = Maps::RegionFlagsFor(Def, "Harbour");
	Check(Harbour.bSea && Harbour.bCoastal && Harbour.bHarbour && !Harbour.bForest && !Harbour.bSnow,
	      "Harbour flags match");
	const FRegionFlags Coast = Maps::RegionFlagsFor(Def, "The Coast");
	Check(Coast.bSea && Coast.bCoastal && !Coast.bHarbour && !Coast.bOffRoadFallback, "Coast flags match");
	const FRegionFlags Town = Maps::RegionFlagsFor(Def, "Old Town");
	Check(Town.bSea && Town.bHarbour && !Town.bCoastal, "Town flags match");
	const FRegionFlags Forest = Maps::RegionFlagsFor(Def, "Greenwood");
	Check(Forest.bForest && !Forest.bMoor && Near(Forest.BirdLevel, 1.f), "Greenwood flags match");
	const FRegionFlags Vael = Maps::RegionFlagsFor(Def, "Vael");
	Check(Vael.bOffRoadFallback && Vael.bMoor && !Vael.bSnow && Near(Vael.BirdLevel, 0.35f), "Vael flags match");
	const FRegionFlags Moor = Maps::RegionFlagsFor(Def, "Moorland");
	Check(Moor.bOffRoadFallback && Moor.bMoor && !Moor.bSnow && Near(Moor.BirdLevel, 0.5f), "Moor flags match");
	const FRegionFlags Frost = Maps::RegionFlagsFor(Def, "Frostholm");
	Check(Frost.bOffRoadFallback && Frost.bMoor && Frost.bSnow && Near(Frost.BirdLevel, 0.12f), "Frostholm flags match");
	const FRegionFlags Sands = Maps::RegionFlagsFor(Def, "Red Sands");
	Check(Sands.bDesert && !Sands.bCoastal && !Sands.bSea, "Sands flags match");

	// Dev-only test map is hidden from players and only exposed with bIncludeDev=true.
	Check(Maps::AvailableMaps(false).size() == 1, "AvailableMaps(false) hides dev maps");
	Check(Maps::AvailableMaps(true).size() == 4, "AvailableMaps(true) includes the dev maps");
	Check(Maps::FindById("coast_test") == nullptr, "FindById hides dev map by default");
	Check(Maps::FindByLevel("/Game/Coast/L_Coast") == nullptr, "FindByLevel hides dev map by default");
	const FMapDef* DevMap = Maps::FindById("coast_test", true);
	Check(DevMap != nullptr && DevMap->bDevOnly && std::string_view(DevMap->Level) == "/Game/Coast/L_Coast",
	      "FindById(true) returns coast_test");
	Check(Maps::FindByLevel("/Game/Coast/L_Coast.L_Coast", true) == DevMap, "FindByLevel(true) matches coast_test");

	const FMapDef* Park = Maps::FindByLevel("/Game/CentralPark/L_CentralPark", true);
	Check(Park != nullptr && Park->bDevOnly && std::string_view(Park->Id) == "central_park" && Park->Credits[0],
	      "Central Park is a dev map with credits");

	// Inner Sound: registered dev map with its own menu map, regions, audio flags and no Harbour sound field.
	Check(Maps::FindById("inner_sound") == nullptr, "FindById hides inner_sound by default");
	const FMapDef* Inner = Maps::FindByLevel("/Game/World_v2/L_World_v2", true);
	Check(Inner != nullptr && Inner->bDevOnly && std::string_view(Inner->Id) == "inner_sound",
	      "FindByLevel(true) matches inner_sound");
	Check(Inner != nullptr && Maps::FindByLevel("/Game/World_v2/UEDPIE_0_L_World_v2.L_World_v2", true) == Inner,
	      "FindByLevel(true) strips PIE and suffix for inner_sound");
	Check(Inner != nullptr && std::string_view(Inner->MenuMapJson) == "Menu/inner_sound.json" &&
	          std::string_view(Inner->MenuMapImage) == "Menu/inner_sound.jpg",
	      "inner_sound has its own menu map files");
	Check(Inner != nullptr && std::string_view(Inner->SoundField) == "Audio/inner_sound_field.bin",
	      "inner_sound has its own sound field");
	Check(Inner != nullptr && std::string_view(Inner->DefaultRegion) == "Lakefront",
	      "inner_sound default region is Lakefront");
	Check(Inner != nullptr && Inner->TourStops.size() == 3 && std::string_view(Inner->TourStops[0]) == "H",
	      "inner_sound tour stops match");
	if (Inner)
	{
		int InnerListed = 0;
		for (const FMapRegion& R : Inner->Regions)
		{
			if (R.bListed)
			{
				++InnerListed;
			}
		}
		Check(InnerListed == 8, "inner_sound has 8 listed regions");
		Check(Maps::RegionColourHex(*Inner, "Lakefront") == 0xE08B5A, "Lakefront colour matches");
		Check(Maps::RegionColourHex(*Inner, "Turquoise Cay") == 0x45C4B0, "Turquoise Cay colour matches");
		Check(Maps::RegionColourHex(*Inner, "Dune Well") == 0xD4B574, "Dune Well colour matches");
		Check(Maps::RegionColourHex(*Inner, "Olive Steps") == 0xA3AD62, "Olive Steps colour matches");
		Check(Maps::RegionColourHex(*Inner, "Jade Gorge") == 0x4E9A5B, "Jade Gorge colour matches");
		Check(Maps::RegionColourHex(*Inner, "West Shelf") == 0x5BB5C9, "West Shelf colour matches");
		Check(Maps::RegionColourHex(*Inner, "Basalt & Steam") == 0x8C7B75, "Basalt & Steam colour matches");
		Check(Maps::RegionColourHex(*Inner, "The Crown") == 0xDCEEFF, "The Crown colour matches");

		const FRegionFlags Lake = Maps::RegionFlagsFor(*Inner, "Lakefront");
		Check(Lake.bSea && Lake.bCoastal && Lake.bHarbour && !Lake.bForest && !Lake.bDesert && !Lake.bSnow,
		      "Lakefront flags match");
		const FRegionFlags Cay = Maps::RegionFlagsFor(*Inner, "Turquoise Cay");
		Check(Cay.bSea && Cay.bCoastal && !Cay.bHarbour && !Cay.bDesert, "Turquoise Cay flags match");
		const FRegionFlags Dunes = Maps::RegionFlagsFor(*Inner, "Dune Well");
		Check(Dunes.bDesert && !Dunes.bSea && !Dunes.bCoastal && !Dunes.bSnow, "Dune Well flags match");
		const FRegionFlags Olives = Maps::RegionFlagsFor(*Inner, "Olive Steps");
		Check(Olives.bMoor && !Olives.bDesert && !Olives.bSnow && !Olives.bForest, "Olive Steps flags match");
		const FRegionFlags Jade = Maps::RegionFlagsFor(*Inner, "Jade Gorge");
		Check(Jade.bForest && !Jade.bSea && !Jade.bMoor && Near(Jade.BirdLevel, 1.f), "Jade Gorge flags match");
		const FRegionFlags Shelf = Maps::RegionFlagsFor(*Inner, "West Shelf");
		Check(Shelf.bSea && Shelf.bCoastal && !Shelf.bHarbour && !Shelf.bMoor, "West Shelf flags match");
		const FRegionFlags Basalt = Maps::RegionFlagsFor(*Inner, "Basalt & Steam");
		Check(Basalt.bSea && Basalt.bCoastal && Basalt.bMoor && !Basalt.bDesert && Near(Basalt.BirdLevel, 0.35f),
		      "Basalt & Steam flags match");
		const FRegionFlags Crown = Maps::RegionFlagsFor(*Inner, "The Crown");
		Check(Crown.bMoor && Crown.bSnow && !Crown.bOffRoadFallback && Near(Crown.BirdLevel, 0.15f),
		      "The Crown flags match");
		Check(Maps::ResolveRideMapId("inner_sound") == "inner_sound", "inner_sound ride map id preserved");
	}

	// LastMap fallback against available maps.
	const auto PlayerMaps = Maps::AvailableMaps(false);
	const auto PreviewMaps = Maps::AvailableMaps(false, true);
	const auto DevMaps = Maps::AvailableMaps(true);
	Check(PreviewMaps.size() == 2 && std::string_view(PreviewMaps[0]->Id) == "harbour_isle" &&
	          std::string_view(PreviewMaps[1]->Id) == "inner_sound",
	      "AvailableMaps(false, true) exposes only harbour_isle and inner_sound");
	Check(Maps::AvailableMaps(true, true).size() == 4, "AvailableMaps(true, true) keeps all four maps");
	Check(Maps::FindById("inner_sound", false, true) == Inner, "FindById exposes inner_sound in preview mode");
	Check(Maps::FindById("central_park", false, true) == nullptr, "FindById still hides central_park in preview mode");
	Check(Maps::FindById("coast_test", false, true) == nullptr, "FindById still hides coast_test in preview mode");
	Check(Maps::FindByLevel("/Game/World_v2/L_World_v2", false, true) == Inner,
	      "FindByLevel exposes inner_sound in preview mode");
	Check(Maps::FindByLevel("/Game/World/L_World", false, true) == &Def,
	      "FindByLevel preserves DefaultMap pointer identity in preview mode");
	Check(Maps::FindById("harbour_isle", false, true) == &Def,
	      "FindById preserves DefaultMap pointer identity in preview mode");
	Check(Maps::FindByLevel("/Game/CentralPark/L_CentralPark", false, true) == nullptr,
	      "FindByLevel still hides central_park in preview mode");
	Check(&Maps::ResolveLastMap("", PlayerMaps) == &Def, "empty last_map falls back to default");
	Check(&Maps::ResolveLastMap("missing_map", PlayerMaps) == &Def, "missing last_map falls back to default");
	Check(&Maps::ResolveLastMap("coast_test", PlayerMaps) == &Def, "dev last_map falls back when dev maps are off");
	Check(&Maps::ResolveLastMap("inner_sound", PlayerMaps) == &Def,
	      "inner_sound last_map falls back in normal release");
	Check(&Maps::ResolveLastMap("inner_sound", PreviewMaps) == Inner,
	      "inner_sound last_map resolves in preview build");
	Check(&Maps::ResolveLastMap("central_park", PreviewMaps) == &Def,
	      "central_park last_map still falls back in preview build");
	Check(&Maps::ResolveLastMap("coast_test", DevMaps) == DevMap, "dev last_map resolves when dev maps are on");

	// NextRegionAfter: never repeat the current region name.
	{
		const std::vector<Maps::FStretchSpan> Loop = {{"Harbor", 0.0}, {"The Coast", 2000.0}, {"Harbor", 7000.0}};
		const Maps::FNextRegion FromFirst = Maps::NextRegionAfter(Loop, 0, 500.0, 8900.0, true);
		Check(FromFirst.Label == "The Coast" && Near(FromFirst.Metres, 1500.0), "next region from Harbor is The Coast");
		const Maps::FNextRegion FromWrap = Maps::NextRegionAfter(Loop, 2, 7700.0, 8900.0, true);
		Check(FromWrap.Label == "The Coast" && Near(FromWrap.Metres, 3200.0),
		      "closed loop wrap skips same-name Harbor to next different region");

		const std::vector<Maps::FStretchSpan> SameAdj = {{"Harbor", 0.0}, {"harbor", 1200.0}, {"Greenwood", 3000.0}};
		const Maps::FNextRegion Skipped = Maps::NextRegionAfter(SameAdj, 0, 200.0, 5000.0, true);
		Check(Skipped.Label == "Greenwood" && Near(Skipped.Metres, 2800.0),
		      "adjacent same-name stretches are skipped case-insensitively");

		const std::vector<Maps::FStretchSpan> OnlyHarbor = {{"Harbor", 0.0}, {"Harbor", 2000.0}};
		const Maps::FNextRegion ClosedSame = Maps::NextRegionAfter(OnlyHarbor, 0, 800.0, 4000.0, true);
		Check(ClosedSame.Label.empty(), "closed loop in one region reports no next region");
		const Maps::FNextRegion OpenSame = Maps::NextRegionAfter(OnlyHarbor, 0, 800.0, 4000.0, false);
		Check(OpenSame.Label == "finish" && Near(OpenSame.Metres, 3200.0),
		      "open route remaining in one region reports finish");
	}

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
