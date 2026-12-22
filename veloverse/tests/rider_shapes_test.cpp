// Checks RiderShapes.h without the engine: today's look is the default (an old profile, an
// unknown key or a missing asset), both bodies are open, a bike that needs a level can't be
// equipped below it, and the tables keep their shape. Run with tests/run.sh.
#include "RiderShapes.h"

#include <cstdio>
#include <cstring>
#include <set>
#include <string>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

int main()
{
	// An old profile has no "body" and no "bike": today's look, the male body and Road Midnight.
	Check(std::string(Shapes::Bodies[Shapes::BodyIndex("")].Key) == "male" &&
	          std::string(Shapes::Bikes[Shapes::BikeIndex("")].Key) == "road_midnight",
	      "an old profile rides today's look");
	Check(Shapes::BodyIndex(nullptr) == 0 && Shapes::BikeIndex(nullptr) == 0,
	      "a missing key is today's look");
	Check(std::strcmp(Shapes::Bikes[Shapes::BikeIndex("no_such_bike")].Key, "road_midnight") == 0 &&
	          std::strcmp(Shapes::Bodies[Shapes::BodyIndex("no_such_body")].Key, "male") == 0,
	      "an unknown key falls back to the default");

	// The choices the Kit page offers, and the keys the profile saves.
	Check(Shapes::BodyIndex("male") == 0 && Shapes::BodyIndex("female") == 1, "both bodies by key");
	bool AllBikes = true;
	for (std::size_t I = 0; I < Shapes::BikeCount; ++I)
	{
		AllBikes = AllBikes && Shapes::BikeIndex(Shapes::Bikes[I].Key) == static_cast<int>(I);
	}
	Check(AllBikes, "every bike's key finds itself");
	Check(Shapes::IsAero(Shapes::Bikes[Shapes::BikeIndex("tt_ion")]) && !Shapes::IsAero(Shapes::Bikes[0]),
	      "the TT bikes lie on aero bars");
	Check(Shapes::BikeIndex("road_coral") == 1 && Shapes::BikeIndex("tt_orchid") == 7,
	      "the bike keys the page lists", Shapes::BikeIndex("tt_orchid"));

	// Both bodies are open from the start, whatever the rider's level.
	bool BodiesOpen = true;
	for (const Shapes::FBody& B : Shapes::Bodies)
	{
		BodiesOpen = BodiesOpen && B.Level == 1;
	}
	Check(BodiesOpen, "both rider bodies are open");

	// A bike that needs a level stays locked below it and opens at it (the real levels are set
	// by give-levels-and-riding-goals-something-to-earn-m; the support is what's checked here).
	Shapes::FBike Locked = Shapes::Bikes[1];
	Locked.Level = 4; // level 4 opens at 500 + 600 + 700 XP
	Check(!Shapes::BikeUnlocked(Locked, 1799), "locked one XP short", 1799);
	Check(Shapes::BikeUnlocked(Locked, 1800), "opens at its level", 1800);
	Check(Shapes::BikeUnlocked(Locked, 1000000), "stays open above it");
	bool AllOpen = true;
	for (std::size_t I = 0; I < Shapes::BikeCount; ++I)
	{
		AllOpen = AllOpen && Shapes::BikeUnlocked(Shapes::Bikes[I], 0) && Shapes::Bikes[I].Level >= 1 &&
		          Shapes::Bikes[I].Level <= MaxLevel;
	}
	Check(AllOpen, "every bike in the table is open today, at a reachable level");

	// The table's shape: unique keys, a folder and takes per body for every bike, and the GPS
	// head unit's quad somewhere on the computer ahead of the saddle.
	std::set<std::string> Keys;
	bool Shaped = true;
	for (std::size_t I = 0; I < Shapes::BikeCount; ++I)
	{
		const Shapes::FBike& B = Shapes::Bikes[I];
		Keys.insert(B.Key);
		Shaped = Shaped && B.Name != nullptr && B.Folder != nullptr && B.Takes[0] != nullptr &&
		         B.Takes[1] != nullptr && B.Screen[1] == 0.0 && B.Screen[0] > 0.0 &&
		         B.Screen[0] < 200.0 && B.Screen[2] > 50.0 && B.Screen[2] < 200.0;
	}
	for (const Shapes::FBody& B : Shapes::Bodies)
	{
		Keys.insert(B.Key);
		Shaped = Shaped && B.Mesh != nullptr && std::strstr(B.Mesh, "SK_Rider") != nullptr;
	}
	Check(Keys.size() == Shapes::BikeCount + Shapes::BodyCount, "every key is unique",
	      static_cast<double>(Keys.size()));
	Check(Shaped, "each entry names its assets");

	// Today's look stays where it has always been: the default entry points at the live assets.
	Check(std::strcmp(Shapes::Bikes[0].Folder, "/Game/Rider/Bike") == 0 &&
	          std::strcmp(Shapes::Bodies[0].Mesh, "/Game/Rider/Body/SK_Rider") == 0,
	      "the default look is the live rider and bike");

	// The takes the pawn plays: the road bikes' fits are today's, the endurance and TT fits have
	// their own folders, and every folder holds all four takes for both bodies.
	bool Takes = true;
	for (std::size_t I = 0; I < Shapes::BikeCount; ++I)
	{
		for (std::size_t Body = 0; Body < Shapes::BodyCount; ++Body)
		{
			const char* Folder = Shapes::Bikes[I].Takes[Body];
			Takes = Takes && Folder != nullptr && std::strstr(Folder, "Rider") != nullptr;
		}
	}
	Check(Takes, "each bike names a takes folder per body");

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
