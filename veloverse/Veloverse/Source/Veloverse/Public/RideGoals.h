// What a ride's summary announces: what riding earns. Levels open bikes and kits, and four goals —
// the first ride of each route, climb PRs, a weekly distance and total climbing — open kits of
// their own. The starter bike, both rider bodies and every HUD colour (Themes below) stay open
// from the start, and none of it touches a ride's speed. A goal once finished stays finished: the
// profile keeps it (KeepGoals), so what it opened is never locked again. Plain C++, tested in
// tests/ride_goals_test.cpp.
#pragma once

#include "Progress.h"

#include <algorithm>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

namespace Veloverse
{
// ---- The rewards: what a level opens --------------------------------------------------------

// A cosmetic a rider earns: a bike (RiderShapes.h's Bikes carry the same Key, so this table is
// the one source of the levels) or a kit colourway. Level 1 with no Goal is open from the start;
// a level entry opens at its rider level, a Goal entry when that goal is finished.
struct FReward
{
	const char* Key;     // the profile's "bike" key, or a kit's
	const char* Name;    // what the Kit page and the ride summary call it
	bool bBike;          // true: a bike shape (RiderShapes.h); false: a kit
	int Level;           // the rider level (Progress.h) that opens it
	const char* Goal;    // a goal key that opens it instead, or ""
	unsigned Colours[6]; // a kit's sRGB (0xRRGGBB): jersey, accent, shorts, socks, helmet, shoes
};

// An ordinary ride earns 200-400 XP (the real rides behind the numbers: 204, 279, 386, 352 and
// 360 for 9-15 km; 723, 746 and 720 for the big 29-36 km days), so level 2's 500 XP is one big
// ride or two ordinary ones: Road Coral arrives within the first ride or two (the user, 21 Dec),
// and the rest spread over the early levels — 3 at four ordinary rides, 5 at nine, 7 at fifteen,
// 10 at twenty-seven, 13 at forty-two, 16 at sixty.
inline const std::vector<FReward>& Rewards()
{
	static const std::vector<FReward> All = {
		// Bikes, in RiderShapes.h's order. Road Midnight is the one bike an older build had, and
		// it stays open: a profile from before this change rode nothing else.
		{"road_midnight", "Road Midnight", true, 1, "", {0, 0, 0, 0, 0, 0}},
		{"road_coral", "Road Coral", true, 2, "", {0, 0, 0, 0, 0, 0}},
		{"endurance_jade", "Endurance Jade", true, 3, "", {0, 0, 0, 0, 0, 0}},
		{"gravel_ochre", "Gravel Ochre", true, 5, "", {0, 0, 0, 0, 0, 0}},
		{"endurance_pearl", "Endurance Pearl", true, 7, "", {0, 0, 0, 0, 0, 0}},
		{"gravel_sage", "Gravel Sage", true, 10, "", {0, 0, 0, 0, 0, 0}},
		{"tt_ion", "TT Ion", true, 13, "", {0, 0, 0, 0, 0, 0}},
		{"tt_orchid", "TT Orchid", true, 16, "", {0, 0, 0, 0, 0, 0}},
		// Kits, by level. The Kit page applies a kit's Colours by appending each to its part's
		// swatches (RiderKit.h), so a saved swatch pick keeps its index; a locked one is shown
		// with the level it needs, never hidden.
		{"tide", "Tide", false, 4, "", {0x0E7490, 0xF8FAFC, 0x1E293B, 0xF8FAFC, 0xF8FAFC, 0x0E7490}},
		{"meadow", "Meadow", false, 6, "", {0x4D7C0F, 0xD9F99D, 0x1F2937, 0xECFCCB, 0x4D7C0F, 0x1F2937}},
		{"dusk", "Dusk", false, 9, "", {0x5B21B6, 0xF97316, 0x111827, 0x111827, 0x111827, 0xF97316}},
		// Kits the goals earn: their Goal opens them, at any level.
		{"coast", "Coast", false, 1, "every_route", {0x38BDF8, 0xFEF3C7, 0x0C4A6E, 0xFFFFFF, 0xFFFFFF, 0x38BDF8}},
		{"polka", "Polka", false, 1, "climb_prs", {0xF9FAFB, 0xDC2626, 0xFFFFFF, 0xF9FAFB, 0xF9FAFB, 0xDC2626}},
		{"summit", "Summit", false, 1, "climb_1000m", {0xDC2626, 0xFFFFFF, 0x111827, 0xFFFFFF, 0xDC2626, 0x111827}},
		{"crit", "Crit", false, 1, "week_30km", {0x111827, 0xFACC15, 0x111827, 0xFACC15, 0x111827, 0xFACC15}},
	};
	return All;
}

// The reward a key names, or null when the key isn't one: a pick from an older build, or a key
// that arrives later. Both stay usable — nothing outside this table is ever held back.
inline const FReward* RewardOf(const char* Key)
{
	if (Key == nullptr)
	{
		return nullptr;
	}
	for (const FReward& R : Rewards())
	{
		if (std::strcmp(R.Key, Key) == 0)
		{
			return &R;
		}
	}
	return nullptr;
}

// What a rider can use now: a level entry opens at its rider level, a goal entry when its goal
// is finished. The starter bike and every theme (IsUnlocked(const FTheme&, ...) stays true) are
// open from the start; both bodies are RiderShapes.h's and always open there.
inline bool IsUnlocked(const FReward& Reward, long long Xp, const std::vector<std::string>& DoneGoals)
{
	if (Reward.Goal != nullptr && Reward.Goal[0] != '\0')
	{
		return std::find(DoneGoals.begin(), DoneGoals.end(), std::string(Reward.Goal)) != DoneGoals.end();
	}
	return LevelFor(Xp).Level >= Reward.Level;
}

// ---- The goals: what riding opens -----------------------------------------------------------

// What a goal asks for. Every goal completes once: after that it is shown done, never reset.
enum class EGoalKind
{
	Routes,   // the first ride of each route in the list
	ClimbPrs, // PRs on that many different climbs
	WeekKm,   // that many km in one Monday-to-Sunday week
	Climbed,  // that many metres climbed over every ride
};

struct FGoalDef
{
	const char* Key;    // Rewards()' and the profile's "goal" language
	const char* Title;  // "Set PRs on 3 climbs"
	EGoalKind Kind;
	double Target;      // Routes counts the list itself; 3 PRs, 30 km, 1000 m
	const char* Reward; // the FReward::Key finishing it opens
};

inline const std::vector<FGoalDef>& Goals()
{
	static const std::vector<FGoalDef> All = {
		{"every_route", "Ride every route", EGoalKind::Routes, 0.0, "coast"},
		{"climb_prs", "Set PRs on 3 climbs", EGoalKind::ClimbPrs, 3.0, "polka"},
		{"week_30km", "Ride 30 km in a week", EGoalKind::WeekKm, 30.0, "crit"},
		{"climb_1000m", "Climb 1,000 m in total", EGoalKind::Climbed, 1000.0, "summit"},
	};
	return All;
}

// One ride as the goals read it: the ride's own summary, straight from its file (RideRecord.h's
// FRideEntry in the engine).
struct FGoalRide
{
	std::string Route;                 // its title; a ride that changed routes joins them with ", then "
	long long Started = 0;             // Unix seconds
	double Metres = 0.0, Climbed = 0.0;
	std::vector<std::string> Prs; // every climb this ride took a PR on, by name
};

// Where a rider stands: how far they've got against the finish line, and whether it's done.
struct FGoalProgress
{
	double Done = 0.0, Target = 0.0;
	bool bComplete = false;
};

// The goals a history has finished, as IsUnlocked takes them. A rider's finished goals are these
// plus what the profile kept (KeepGoals): once finished, a goal stays finished.
inline std::vector<std::string> GoalsDone(const std::vector<FGoalRide>& History,
                                          const std::vector<std::string>& Routes, long long Now,
                                          long long UtcOffset = 0);

// The goal definition a key names, or null. Rewards' Goal fields and the profile's kept goals
// both speak in these keys.
inline const FGoalDef* GoalOf(const char* Key)
{
	if (Key == nullptr)
	{
		return nullptr;
	}
	for (const FGoalDef& G : Goals())
	{
		if (std::strcmp(G.Key, Key) == 0)
		{
			return &G;
		}
	}
	return nullptr;
}

// Where the rider stands on one goal, worked out from every ride they've kept. Routes is the
// world's route titles; Now (Unix seconds) picks the week the weekly goal shows progress for —
// a week that passed keeps its completion, one-time, whatever Now is. Weeks run in the rider's
// local time: UtcOffset is their zone's seconds east of UTC, so the Monday a ride counts from is
// the one on their wall clock, not the epoch's.
inline FGoalProgress GoalProgress(const FGoalDef& Goal, const std::vector<FGoalRide>& History,
                                  const std::vector<std::string>& Routes, long long Now, long long UtcOffset = 0)
{
	FGoalProgress Out;
	Out.Target = Goal.Target;
	switch (Goal.Kind)
	{
	case EGoalKind::Routes:
	{
		Out.Target = static_cast<double>(Routes.size());
		for (const std::string& Title : Routes)
		{
			// A ride that changed routes joins titles with ", then ", so a route counts when the
			// ride's title contains it.
			for (const FGoalRide& Ride : History)
			{
				if (Ride.Route.find(Title) != std::string::npos)
				{
					++Out.Done;
					break;
				}
			}
		}
		Out.bComplete = !Routes.empty() && Out.Done >= Out.Target;
		return Out;
	}
	case EGoalKind::ClimbPrs:
	{
		std::vector<std::string> Distinct;
		for (const FGoalRide& Ride : History)
		{
			for (const std::string& Pr : Ride.Prs)
			{
				if (std::find(Distinct.begin(), Distinct.end(), Pr) == Distinct.end())
				{
					Distinct.push_back(Pr);
				}
			}
		}
		Out.Done = static_cast<double>(Distinct.size());
		Out.bComplete = Out.Done >= Goal.Target;
		return Out;
	}
	case EGoalKind::WeekKm:
	{
		// Weeks start Monday: Unix day 0 was a Thursday, so the weekday of a day D is (D + 3) % 7,
		// and the week is the Monday it counts from, floored for the days before the epoch. The
		// days are the rider's local ones: every timestamp is moved to their wall clock first.
		const auto WeekOf = [](long long Unix)
		{
			const long long Days = Unix / 86400, Weekday = (Days + 3) % 7, Since = Days - Weekday;
			return Since >= 0 ? Since / 7 : -((-Since + 6) / 7);
		};
		std::vector<std::pair<long long, double>> Km; // a week's index and its km
		for (const FGoalRide& Ride : History)
		{
			if (Ride.Metres <= 0.0)
			{
				continue;
			}
			const long long Week = WeekOf(Ride.Started + UtcOffset);
			const auto It = std::find_if(Km.begin(), Km.end(), [Week](const std::pair<long long, double>& K)
			                              { return K.first == Week; });
			if (It != Km.end())
			{
				It->second += Ride.Metres / 1000.0;
			}
			else
			{
				Km.emplace_back(Week, Ride.Metres / 1000.0);
			}
		}
		Out.Done = 0.0;
		for (const std::pair<long long, double>& K : Km)
		{
			Out.bComplete = Out.bComplete || K.second >= Goal.Target;
			if (K.first == WeekOf(Now + UtcOffset))
			{
				Out.Done = K.second;
			}
		}
		return Out;
	}
	case EGoalKind::Climbed:
		for (const FGoalRide& Ride : History)
		{
			Out.Done += std::max(Ride.Climbed, 0.0);
		}
		Out.bComplete = Out.Done >= Goal.Target;
		return Out;
	}
	return Out;
}

inline std::vector<std::string> GoalsDone(const std::vector<FGoalRide>& History,
                                          const std::vector<std::string>& Routes, long long Now,
                                          long long UtcOffset)
{
	std::vector<std::string> Done;
	for (const FGoalDef& Goal : Goals())
	{
		if (GoalProgress(Goal, History, Routes, Now, UtcOffset).bComplete)
		{
			Done.push_back(Goal.Key);
		}
	}
	return Done;
}

// What a rider has finished for good: what the history says now, plus what the profile kept from
// before. A goal once finished stays finished — deleting the ride that finished it, or moving to a
// machine with only some of the rides, never takes back what it opened.
inline std::vector<std::string> KeepGoals(std::vector<std::string> Done, const std::vector<std::string>& Kept)
{
	for (const std::string& Key : Kept)
	{
		if (std::find(Done.begin(), Done.end(), Key) == Done.end())
		{
			Done.push_back(Key);
		}
	}
	return Done;
}

// Adds any finished goal keys not already in Kept, returning whether Kept grew. Used when syncing
// what the rides say into the profile's persistent keeps list.
inline bool MergeKeptGoals(std::vector<std::string>& Kept, const std::vector<std::string>& Done)
{
	bool bChanged = false;
	for (const std::string& Key : Done)
	{
		if (std::find(Kept.begin(), Kept.end(), Key) == Kept.end())
		{
			Kept.push_back(Key);
			bChanged = true;
		}
	}
	return bChanged;
}

// What a ride's review compares to decide what to announce: where the rider stood before the ride
// (from the history without this ride plus the keeps captured before it saved, so a menu sync
// running between save and review can't swallow a newly finished goal) and where they stand after.
struct FRideGoalsDiff
{
	std::vector<std::string> Before;
	std::vector<std::string> After;
};

inline FRideGoalsDiff RideGoalsDiff(const std::vector<FGoalRide>& HistoryWithoutRide,
                                    const std::vector<FGoalRide>& HistoryWithRide,
                                    const std::vector<std::string>& Routes, long long Now, long long UtcOffset,
                                    const std::vector<std::string>& KeptBefore,
                                    const std::vector<std::string>& KeptNow)
{
	return {
	    KeepGoals(GoalsDone(HistoryWithoutRide, Routes, Now, UtcOffset), KeptBefore),
	    KeepGoals(GoalsDone(HistoryWithRide, Routes, Now, UtcOffset), KeptNow),
	};
}

// What a ride opened: the rewards whose level the ride's XP reached (a level entry open before is
// not announced again), and those whose goal finished with it (DoneAfter holds it, DoneBefore
// didn't). In Rewards()' order, so the first bike (or kit, if the ride opened no bike) is the one
// the summary's "try it on" reaches for.
inline std::vector<const FReward*> NewlyUnlocked(long long XpBefore, long long XpAfter,
                                                const std::vector<std::string>& DoneBefore,
                                                const std::vector<std::string>& DoneAfter)
{
	std::vector<const FReward*> Out;
	const int From = LevelFor(XpBefore).Level, To = LevelFor(XpAfter).Level;
	for (const FReward& R : Rewards())
	{
		if (R.Goal != nullptr && R.Goal[0] != '\0')
		{
			const bool Was = std::find(DoneBefore.begin(), DoneBefore.end(), std::string(R.Goal)) != DoneBefore.end();
			const bool NowDone = std::find(DoneAfter.begin(), DoneAfter.end(), std::string(R.Goal)) != DoneAfter.end();
			if (!Was && NowDone)
			{
				Out.push_back(&R);
			}
		}
		else if (R.Level > From && R.Level <= To)
		{
			Out.push_back(&R);
		}
	}
	return Out;
}
} // namespace Veloverse
