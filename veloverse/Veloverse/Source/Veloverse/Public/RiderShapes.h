// The rider's body and the bike's shape, picked on the Kit page and kept in the profile
// (RideRecord.h's "body" and "bike" fields). Plain C++, tested in tests/rider_shapes_test.cpp.
//
// Both bodies are open from the start. A bike's unlock level is not here at all: Rewards()
// (RideRewards.h) is the one source, so the table a rider sees and the check that gates it can
// never disagree. A locked bike shows in the Kit page with the level it needs (BikeLevel) and
// can't be equipped until the rider reaches it — except the one they already ride, which is never
// taken away (BikeUnlocked's Riding).
//
// The assets (import_bike_parts.py's nine parts a folder, import_rider.py's mesh and four takes)
// live under /Game/Rider. The default body and bike are today's look at their existing paths:
// an old profile, an unknown key or a missing asset all fall back to them, and nothing here
// replaces them. A body's mesh is one skeletal mesh; its takes are fitted to the bike's bars, so
// each bike names, per body, the folder that holds that pair's four takes (A_Rider_Pedal_Easy,
// A_Rider_Pedal, A_Rider_Pedal_Hard, A_Rider_Cockpit). Bikes whose bars sit where the road
// bike's do share the road fit; the endurance and TT fits have their own.
#pragma once

#include "Progress.h"
#include "RideRewards.h"

#include <cstring>

namespace Veloverse::Shapes
{
// A rider body: its skeletal mesh. Both open (Level 1).
struct FBody
{
	const char* Key;  // the profile's "body" field
	const char* Name; // the Kit page's choice
	const char* Mesh; // /Game/Rider/...: SK_Rider
	int Level;        // both stay open
};

// A bike shape: its parts' folder and, per body (Bodies' order), the folder of that body's takes
// on these bars. Screen is the GPS head unit's quad on SM_Bike_Computer, in cm from the part's
// origin (build_bike.py's GPS_SCREEN print, 2 mm behind the face along its up): every stem holds
// the computer at the same 28-degree tilt, so only the position moves. Paint is the frame's
// colourway (build_bike.py's COLORWAYS, linear), the paint on its Kit page tile. What level
// opens it is Rewards()' to say (RideRewards.h), one source.
struct FBike
{
	const char* Key;   // the profile's "bike" field
	const char* Name;  // the Kit page's choice
	const char* Folder; // /Game/Rider/...: the nine SM_Bike_* parts
	double Screen[3]; // the head unit's quad, cm in the Computer part's frame
	double Paint[3];  // the frame's linear colour
	const char* Takes[2]; // takes per body, in Bodies' order
};

inline constexpr std::size_t BodyCount = 2;

inline const FBody Bodies[BodyCount] = {
	{"male", "Male", "/Game/Rider/Body/SK_Rider", 1},
	{"female", "Female", "/Game/Rider/Body_Female/SK_Rider", 1},
};

inline const FBike Bikes[] = {
	{"road_midnight", "Road Midnight", "/Game/Rider/Bike", {55.806, 0.0, 90.589},
	 {0.010, 0.024, 0.075}, {"/Game/Rider/Body", "/Game/Rider/Body_Female"}},
	{"road_coral", "Road Coral", "/Game/Rider/Bikes/Road_Coral", {55.806, 0.0, 90.589},
	 {0.87, 0.055, 0.032}, {"/Game/Rider/Body", "/Game/Rider/Body_Female"}},
	{"endurance_jade", "Endurance Jade", "/Game/Rider/Bikes/Endurance_Jade", {53.170, 0.0, 92.519},
	 {0.012, 0.26, 0.18}, {"/Game/Rider/Takes_Endurance_Male", "/Game/Rider/Takes_Endurance_Female"}},
	{"endurance_pearl", "Endurance Pearl", "/Game/Rider/Bikes/Endurance_Pearl", {53.170, 0.0, 92.519},
	 {0.88, 0.82, 0.68}, {"/Game/Rider/Takes_Endurance_Male", "/Game/Rider/Takes_Endurance_Female"}},
	{"gravel_ochre", "Gravel Ochre", "/Game/Rider/Bikes/Gravel_Ochre", {55.806, 0.0, 90.589},
	 {0.81, 0.33, 0.025}, {"/Game/Rider/Body", "/Game/Rider/Body_Female"}},
	{"gravel_sage", "Gravel Sage", "/Game/Rider/Bikes/Gravel_Sage", {55.806, 0.0, 90.589},
	 {0.29, 0.43, 0.25}, {"/Game/Rider/Body", "/Game/Rider/Body_Female"}},
	{"tt_ion", "TT Ion", "/Game/Rider/Bikes/TT_Ion", {55.806, 0.0, 90.589},
	 {0.025, 0.16, 0.88}, {"/Game/Rider/Takes_TT_Male", "/Game/Rider/Takes_TT_Female"}},
	{"tt_orchid", "TT Orchid", "/Game/Rider/Bikes/TT_Orchid", {55.806, 0.0, 90.589},
	 {0.49, 0.028, 0.36}, {"/Game/Rider/Takes_TT_Male", "/Game/Rider/Takes_TT_Female"}},
};

inline constexpr std::size_t BikeCount = sizeof(Bikes) / sizeof(Bikes[0]);

// The body a profile key names: 0, today's look, when it's unknown, missing or null.
inline int BodyIndex(const char* Key)
{
	if (Key == nullptr)
	{
		return 0;
	}
	for (std::size_t I = 0; I < BodyCount; ++I)
	{
		if (std::strcmp(Key, Bodies[I].Key) == 0)
		{
			return static_cast<int>(I);
		}
	}
	return 0;
}

// The bike a profile key names: 0, today's bike, when it's unknown, missing or null.
inline int BikeIndex(const char* Key)
{
	if (Key == nullptr)
	{
		return 0;
	}
	for (std::size_t I = 0; I < sizeof(Bikes) / sizeof(Bikes[0]); ++I)
	{
		if (std::strcmp(Key, Bikes[I].Key) == 0)
		{
			return static_cast<int>(I);
		}
	}
	return 0;
}

// Do the takes on this bike lie on aero extensions? The forearms rest on the pads there, so the
// rider's own movement (RiderMotion.h) is smaller.
inline bool IsAero(const FBike& Bike) { return std::strncmp(Bike.Key, "tt_", 3) == 0; }

// The level that opens a bike, from Rewards() (RideRewards.h, the one source). A bike that isn't a
// reward at all is open: nothing outside the table is ever held back.
inline int BikeLevel(const FBike& Bike)
{
	const FReward* R = RewardOf(Bike.Key);
	return R != nullptr ? R->Level : 1;
}

// Can this rider equip the bike? Locked below the level its reward names, except the bike they
// already ride (Riding is the profile's "bike" key): what a rider is using is never taken away.
// A locked bike stays visible in the Kit page, named with the level it needs.
inline bool BikeUnlocked(const FBike& Bike, long long Xp, const char* Riding = nullptr)
{
	if (Riding != nullptr && std::strcmp(Riding, Bike.Key) == 0)
	{
		return true;
	}
	return LevelFor(Xp).Level >= BikeLevel(Bike);
}
} // namespace Veloverse::Shapes
