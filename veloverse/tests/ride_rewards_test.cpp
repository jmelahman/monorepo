// Checks RideRewards.h without the engine: the reward table and what unlocks when, over the same
// numbers the real rides earn. Run with tests/run.sh.
#include "RideRewards.h"

#include <cstdio>
#include <cstring>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

int main()
{
	// ---- What a ride earns, from the real numbers ------------------------------------------------
	// An ordinary ride: 12 km with 100 m up and two segments ridden (9-15 km real rides earn
	// 204-386 XP). One ordinary ride is still level 1; two reach level 2's 500 XP.
	const int Ordinary = RideXp(12000.0, 100.0, 2, 0, false).Total();
	Check(Ordinary >= 200 && Ordinary <= 400, "an ordinary ride earns 200-400 XP", Ordinary);
	Check(LevelFor(Ordinary).Level == 1, "one ordinary ride is level 1", LevelFor(Ordinary).Level);
	Check(LevelFor(2LL * Ordinary).Level == 2, "two ordinary rides reach level 2", LevelFor(2LL * Ordinary).Level);
	// A big day (29-36 km, 723-746 XP on the real rides) reaches it in one ride.
	Check(LevelFor(723LL).Level == 2, "a big ride reaches level 2 in one", LevelFor(723LL).Level);

	// ---- The table --------------------------------------------------------------------------------
	bool Unique = true, Ordered = true, Bounded = true;
	std::vector<std::string> Keys;
	for (const FReward& R : Rewards())
	{
		Unique = Unique && std::find(Keys.begin(), Keys.end(), std::string(R.Key)) == Keys.end();
		Keys.emplace_back(R.Key);
		Bounded = Bounded && R.Level >= 1 && R.Level <= MaxLevel;
	}
	Check(Unique, "every reward key is unique");
	Check(Bounded, "every level is reachable");

	int LastLevel = 0;
	Ordered = true;
	for (const FReward& R : Rewards())
	{
		if (R.bBike)
		{
			Ordered = Ordered && R.Level > LastLevel;
			LastLevel = R.Level;
		}
	}
	Check(Ordered, "bikes climb in level order", LastLevel);

	// The first new bike is level 2, the one two ordinary rides reach: the rider learns bikes
	// exist without digging through Settings.
	const FReward* Coral = RewardOf("road_coral");
	Check(Coral != nullptr && Coral->Level == 2, "Road Coral, the first new bike, is level 2",
	      Coral ? Coral->Level : 0.0);
	// The seven bikes after the starter match RiderShapes.h's list; their levels are the early
	// ones the user asked for.
	const std::vector<std::string> BikeKeys = {"road_midnight", "road_coral", "endurance_jade", "gravel_ochre",
	                                          "endurance_pearl", "gravel_sage", "tt_ion", "tt_orchid"};
	bool Bikes = Rewards().size() > BikeKeys.size();
	for (std::size_t I = 0; Bikes && I < BikeKeys.size(); ++I)
	{
		const FReward* R = RewardOf(BikeKeys[I].c_str());
		Bikes = Bikes && R != nullptr && R->bBike && R->Level <= 16 &&
		        std::strcmp(R->Key, BikeKeys[I].c_str()) == 0;
	}
	Check(Bikes, "the eight bikes, all inside the early levels");

	// ---- Existing profiles keep everything -------------------------------------------------------
	// A profile from before this change holds a theme and kit swatch indices, and rode the one
	// bike there was, Road Midnight: none of it is held back now.
	Check(IsUnlocked(Themes()[0], 0LL) && IsUnlocked(Themes().back(), 0LL), "every theme stays open");
	bool NoThemeKey = true;
	for (const FReward& R : Rewards())
	{
		for (const FTheme& T : Themes())
		{
			NoThemeKey = NoThemeKey && std::strcmp(R.Key, T.Name) != 0;
		}
	}
	Check(NoThemeKey, "no reward hides behind a theme's name");
	const FReward* Starter = RewardOf("road_midnight");
	Check(Starter != nullptr && IsUnlocked(*Starter, 0LL), "the starter bike stays open");
	// Only Road Midnight is a bike at level 1: every other bike is new, so nothing an old rider
	// could already be riding is newly locked.
	bool StarterAlone = true;
	for (const FReward& R : Rewards())
	{
		StarterAlone = StarterAlone && (!R.bBike || R.Level != 1 || std::strcmp(R.Key, "road_midnight") == 0);
	}
	Check(StarterAlone, "the only open bike is the one the old build had");
	// ---- Unlocking --------------------------------------------------------------------------------
	// Levels: the first new bike opens with the second ordinary ride, not before.
	Check(!IsUnlocked(*Coral, 499LL), "Road Coral locked at 499 XP");
	Check(IsUnlocked(*Coral, 500LL), "Road Coral opens at 500 XP");
	const FReward* Orchid = RewardOf("tt_orchid");
	Check(Orchid != nullptr && !IsUnlocked(*Orchid, 17999LL) && IsUnlocked(*Orchid, 18000LL),
	      "TT Orchid opens at its level's XP");
	// Kits: every colourway is open at level 1, those the goals once earned too.
	int Kits = 0;
	bool AllOpen = true;
	for (const FReward& R : Rewards())
	{
		if (!R.bBike)
		{
			++Kits;
			AllOpen = AllOpen && R.Level == 1 && IsUnlocked(R, 0LL);
		}
	}
	Check(AllOpen && Kits == 7, "all seven kit colourways are open from level 1", Kits);
	// Saved swatch picks are indices into this order.
	const std::vector<std::string> KitOrder = {"tide", "meadow", "dusk", "coast", "polka", "summit", "crit"};
	std::vector<std::string> KitKeys;
	for (const FReward& R : Rewards())
	{
		if (!R.bBike)
		{
			KitKeys.emplace_back(R.Key);
		}
	}
	Check(KitKeys == KitOrder, "the colourways keep their order");

	// ---- What a ride announces --------------------------------------------------------------------
	// The rewards between two XP counts, once each.
	{
		std::vector<const FReward*> ToTwo = NewlyUnlocked(499, 520);
		Check(ToTwo.size() == 1 && std::strcmp(ToTwo[0]->Key, "road_coral") == 0,
		      "the ride to level 2 opens Road Coral", static_cast<double>(ToTwo.size()));
		Check(NewlyUnlocked(0, 400).empty(), "a ride below the first level opens nothing");
		Check(NewlyUnlocked(520, 900).empty(), "an already-open reward isn't announced again");
		bool NoKit = true;
		for (const FReward* R : NewlyUnlocked(0, 1000000000LL))
		{
			NoKit = NoKit && R->bBike;
		}
		Check(NoKit, "no level announces a kit");
	}

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
