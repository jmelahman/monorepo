// Checks RideGoals.h without the engine: the reward table, what unlocks when, and every goal's
// progress and one-time completion, over the same numbers the real rides earn. Run with
// tests/run.sh.
#include "RideGoals.h"

#include <cstdio>
#include <cstring>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

// A ride as the history keeps it, joined up for the tests.
static FGoalRide Ride(const char* Route, double Km, double Climbed, std::vector<std::string> Prs = {})
{
	FGoalRide R;
	R.Route = Route;
	R.Metres = Km * 1000.0;
	R.Climbed = Climbed;
	R.Prs = std::move(Prs);
	return R;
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
	bool Unique = true, Ordered = true, Bounded = true, Linked = true;
	std::vector<std::string> Keys;
	for (const FReward& R : Rewards())
	{
		Unique = Unique && std::find(Keys.begin(), Keys.end(), std::string(R.Key)) == Keys.end();
		Keys.emplace_back(R.Key);
		Bounded = Bounded && R.Level >= 1 && R.Level <= MaxLevel;
	}
	for (const FGoalDef& G : Goals())
	{
		Linked = Linked && GoalOf(G.Key) == &G;
	}
	Check(Unique, "every reward key is unique");
	Check(Bounded, "every level is reachable");
	Check(Linked, "every goal key resolves");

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
	// A save written then reloaded keeps the same unlocks: the rules read only XP and the ride
	// history, so re-deriving them from a copy of the same state gives the same answer.
	const std::vector<std::string> Routes = {"The Grand Tour", "Harbour Isle", "Greenwood Loop"};
	const std::vector<FGoalRide> History = {
	    Ride("The Grand Tour, then Harbour Isle", 12.0, 100.0), Ride("Greenwood Loop", 9.0, 30.0)};
	const std::vector<std::string> Once = GoalsDone(History, Routes, 1000000000LL);
	const std::vector<std::string> Again = GoalsDone(History, Routes, 1000000000LL);
	Check(Once == Again, "unlock state survives being re-derived");
	Check(std::find(Once.begin(), Once.end(), "every_route") != Once.end(), "that history rode every route",
	      static_cast<double>(Once.size()));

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

	// ---- Goals: progress and one-time completion --------------------------------------------------
	const FGoalDef* EveryRoute = GoalOf("every_route");
	Check(EveryRoute != nullptr, "every route is a goal");

	// Routes: the compound title counts as two routes ridden.
	const FGoalDef* RouteGoal = GoalOf("every_route");
	FGoalProgress Routes1 = GoalProgress(*RouteGoal, {Ride("The Grand Tour, then Harbour Isle", 12.0, 100.0)},
	                                     Routes, 1000000000LL);
	Check(Routes1.Done == 2 && Routes1.Target == 3 && !Routes1.bComplete, "two of three routes ridden",
	      Routes1.Done);
	FGoalProgress RoutesAll = GoalProgress(*RouteGoal, {Ride("The Grand Tour, then Harbour Isle", 12.0, 100.0),
	                                                    Ride("Greenwood Loop", 9.0, 30.0)},
	                                       Routes, 1000000000LL);
	Check(RoutesAll.bComplete, "the third route finishes it", RoutesAll.Done);

	// Climb PRs: the same climb twice counts once, three different climbs finish it.
	const FGoalDef* PrGoal = GoalOf("climb_prs");
	const std::vector<FGoalRide> SameClimb = {
	    Ride("Vael Loop", 10.0, 200.0, {"Greenwood climb"}), Ride("Vael Loop", 10.0, 200.0, {"Greenwood climb"})};
	FGoalProgress OnePr = GoalProgress(*PrGoal, SameClimb, {}, 1000000000LL);
	Check(OnePr.Done == 1 && !OnePr.bComplete, "a PR on one climb, however often", OnePr.Done);
	const std::vector<FGoalRide> ThreeClimbs = {
	    Ride("Vael Loop", 10.0, 200.0, {"Greenwood climb", "The Coast climb 3"}),
	    Ride("Harbour Isle", 8.0, 30.0, {"The Coast climb 2"})};
	FGoalProgress ThreePrs = GoalProgress(*PrGoal, ThreeClimbs, {}, 1000000000LL);
	Check(ThreePrs.Done == 3 && ThreePrs.bComplete, "PRs on three climbs finish it", ThreePrs.Done);

	// Weekly distance: weeks run Monday to Sunday, so a Sunday and the Tuesday after are separate
	// weeks and a straddling effort never counts as one.
	const FGoalDef* WeekGoal = GoalOf("week_30km");
	const long long Day = 86400LL;
	// A Monday: Unix day 20773, by the week arithmetic above.
	const long long Monday = 20773LL * Day;
	const std::vector<FGoalRide> SameWeek = {
	    Ride("Harbour Isle", 14.0, 30.0), Ride("Greenwood Loop", 8.0, 0.0)};
	std::vector<FGoalRide> InWeek = SameWeek;
	InWeek[0].Started = Monday;
	InWeek[1].Started = Monday + 2 * Day;
	FGoalProgress Midweek = GoalProgress(*WeekGoal, InWeek, {}, Monday + Day);
	Check(Midweek.Done == 22 && !Midweek.bComplete, "22 km in the week is not 30", Midweek.Done);
	std::vector<FGoalRide> OverWeek = SameWeek;
	OverWeek[0].Started = Monday - Day; // Sunday
	OverWeek[1].Started = Monday + Day; // Tuesday
	FGoalProgress Split = GoalProgress(*WeekGoal, OverWeek, {}, Monday + Day);
	Check(!Split.bComplete && Split.Done == 8.0, "20 km Sunday and 8 km Tuesday are two weeks", Split.Done);
	std::vector<FGoalRide> FullWeek = SameWeek;
	FullWeek[0].Started = Monday;
	FullWeek[1].Started = Monday + 3 * Day;
	FullWeek[1].Metres = 20.0 * 1000.0;
	FGoalProgress Done = GoalProgress(*WeekGoal, FullWeek, {}, Monday + 4 * Day);
	Check(Done.bComplete, "34 km in one week finishes it", Done.Done);
	// One-time: the finished week keeps its completion after the week itself has passed.
	FGoalProgress Later = GoalProgress(*WeekGoal, FullWeek, {}, Monday + 40 * Day);
	Check(Later.bComplete && Later.Done == 0.0, "a finished week stays finished", Later.Done);

	// The weekly goal counts weeks on the rider's wall clock, not the epoch's (the user, 21 Dec:
	// "use the rider's local week"). Two rides in one UTC week — a Saturday and the Sunday after —
	// make the goal at UTC, but a rider nine hours ahead has already had their Monday: for them
	// it's two weeks, and neither reaches 30 km.
	std::vector<FGoalRide> Weekend = {
	    Ride("Harbour Isle", 15.0, 30.0), Ride("Greenwood Loop", 15.0, 0.0)};
	Weekend[0].Started = Monday + 5 * Day + 12 * 3600; // Saturday, week W
	Weekend[1].Started = Monday + 6 * Day + 16 * 3600; // Sunday 16:00 UTC, week W in UTC
	FGoalProgress UtcWeek = GoalProgress(*WeekGoal, Weekend, {}, Monday + 6 * Day + 17 * 3600, 0);
	Check(UtcWeek.bComplete, "one UTC week, 30 km, done at UTC", UtcWeek.Done);
	FGoalProgress TokyoWeek = GoalProgress(*WeekGoal, Weekend, {}, Monday + 8 * Day, 9 * 3600);
	Check(!TokyoWeek.bComplete && TokyoWeek.Done == 15.0, "a local Monday splits the same rides",
	      TokyoWeek.Done);

	// Total climbing: every ride's metres climbed add up.
	const FGoalDef* ClimbGoal = GoalOf("climb_1000m");
	const std::vector<FGoalRide> Nearly = {Ride("Vael Loop", 10.0, 300.0), Ride("Vael Loop", 10.0, 649.0)};
	FGoalProgress Short = GoalProgress(*ClimbGoal, Nearly, {}, 1000000000LL);
	Check(Short.Done == 949 && !Short.bComplete, "949 m climbed is not 1000", Short.Done);
	std::vector<FGoalRide> Over = Nearly;
	Over.push_back(Ride("Frostholm Loop", 5.0, 51.0));
	FGoalProgress Top = GoalProgress(*ClimbGoal, Over, {}, 1000000000LL);
	Check(Top.bComplete, "1,000 m climbed finishes it", Top.Done);

	// ---- Kept goals: once earned, always earned ---------------------------------------------------
	// A climb PR a ride really took — kept in its file as a climb with its PR flag (RideRecord's
	// FRideClimb), read back into FGoalRide::Prs — is what counts here; no ride on file has one
	// yet, so the goal starts empty and the first real PR moves it.
	{
		std::vector<std::string> Kept = GoalsDone(ThreeClimbs, {}, 1000000000LL);
		Check(std::find(Kept.begin(), Kept.end(), "climb_prs") != Kept.end(), "the PRs goal finishes on real PRs");
		// The profile keeps what finished: deleting every ride that did it (or moving machines
		// with only some of them) never takes the colourway back.
		const std::vector<std::string> Saved = KeepGoals({}, Kept);
		const std::vector<std::string> Empty = GoalsDone({}, {}, 1000000000LL);
		const std::vector<std::string> Still = KeepGoals(Empty, Saved);
		Check(std::find(Still.begin(), Still.end(), "climb_prs") != Still.end(),
		      "a kept goal stays finished without its rides");
		Check(std::find(Still.begin(), Still.end(), "climb_prs") != Still.end(), "a kept goal stays finished");
		// And the keeps never un-finish anything the history still says.
		const std::vector<std::string> Union = KeepGoals(GoalsDone(ThreeClimbs, {}, 1000000000LL), Saved);
		Check(Union == Kept, "the history's word and the keeps agree");

		// MergeKeptGoals reports whether the profile's keeps actually grew, and never drops or
		// duplicates an entry.
		std::vector<std::string> ProfileKeeps;
		Check(MergeKeptGoals(ProfileKeeps, Kept), "syncing a newly finished goal mutates keeps");
		Check(ProfileKeeps == Kept, "synced keeps match what the rides finished");
		Check(!MergeKeptGoals(ProfileKeeps, Kept), "re-syncing the same goal is a no-op");
		Check(!MergeKeptGoals(ProfileKeeps, {}), "syncing an empty history keeps saved goals");
		Check(ProfileKeeps == Kept, "kept goals remain intact after rides disappear");
		std::vector<std::string> WithMore = Kept;
		WithMore.push_back("climb_1000m");
		Check(MergeKeptGoals(ProfileKeeps, WithMore), "syncing an additional goal reports a change");
		Check(ProfileKeeps == WithMore, "old and new keeps are both present");
	}

	// ---- Review diff: syncing between save and review can't swallow an announcement ---------------
	{
		const std::vector<FGoalRide> BeforeRides = {
		    Ride("Harbour Isle", 5.0, 40.0, {"First Climb"}),
		    Ride("Greenwood Loop", 5.0, 40.0, {"Second Climb"}),
		};
		std::vector<FGoalRide> AfterRides = BeforeRides;
		AfterRides.push_back(Ride("Vael Loop", 5.0, 40.0, {"Third Climb"}));

		// Normal case: nothing synced yet.
		const FRideGoalsDiff Normal =
		    RideGoalsDiff(BeforeRides, AfterRides, {}, 1000000000LL, 0, {}, {});
		const std::vector<const FGoalDef*> NormalNew = NewlyDone(Normal);
		Check(NormalNew.size() == 1 && std::strcmp(NormalNew[0]->Key, "climb_prs") == 0,
		      "normal ride diff announces the newly finished goal",
		      static_cast<double>(NormalNew.size()));

		// Intermediate sync ran between EndRide and ReviewJustRidden: Profile.GoalsDone (KeptNow)
		// already holds climb_prs, but GoalsBefore (KeptBefore) does not.
		const FRideGoalsDiff SyncedEarly =
		    RideGoalsDiff(BeforeRides, AfterRides, {}, 1000000000LL, 0, {}, {"climb_prs"});
		const std::vector<const FGoalDef*> SyncedNew = NewlyDone(SyncedEarly);
		Check(SyncedNew.size() == 1 && std::strcmp(SyncedNew[0]->Key, "climb_prs") == 0,
		      "an intermediate sync before review still announces the goal",
		      static_cast<double>(SyncedNew.size()));

		// A goal already finished by older rides on file (even if not yet kept before the ride)
		// is not announced by a new ride.
		std::vector<FGoalRide> PlusClimb = ThreeClimbs;
		PlusClimb.push_back(Ride("Vael Loop", 5.0, 1000.0));
		const FRideGoalsDiff PriorUnsynced =
		    RideGoalsDiff(ThreeClimbs, PlusClimb, {}, 1000000000LL, 0, {}, {"climb_prs", "climb_1000m"});
		const std::vector<const FGoalDef*> PriorNew = NewlyDone(PriorUnsynced);
		Check(PriorNew.size() == 1 && std::strcmp(PriorNew[0]->Key, "climb_1000m") == 0,
		      "only the goal finished by this ride is announced, not an older unsynced one",
		      static_cast<double>(PriorNew.size()));

		// A goal already kept before the ride stays done even after its rides are gone, and is
		// never announced again.
		const FRideGoalsDiff AlreadyKept =
		    RideGoalsDiff({}, {}, {}, 1000000000LL, 0, {"climb_prs"}, {"climb_prs"});
		Check(std::find(AlreadyKept.Before.begin(), AlreadyKept.Before.end(), "climb_prs") !=
		          AlreadyKept.Before.end(),
		      "kept goal stays complete in Before without rides");
		Check(NewlyDone(AlreadyKept).empty(),
		      "kept goal from before the ride is not announced again");
	}

	// ---- What a ride announces --------------------------------------------------------------------
	// The rewards between two XP counts, and the goals the ride finished, once each.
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
		const std::vector<const FGoalDef*> Finished = NewlyDone({{}, {"climb_prs"}});
		Check(Finished.size() == 1 && std::strcmp(Finished[0]->Key, "climb_prs") == 0, "a finished goal is announced",
		      static_cast<double>(Finished.size()));
		Check(NewlyDone({{"climb_prs"}, {"climb_prs"}}).empty(), "a goal finished before the ride isn't announced");
	}

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
