#pragma once

// The rider's own goal: so much riding time or distance each week or each month, or none. Plain
// C++, so tests/ride_goal_test.cpp checks it without the engine.
//
// A week runs Monday to Sunday and a month by the calendar, both on the rider's wall clock: every
// time here is "wall seconds", seconds since 1970 as a clock on the rider's wall would count them
// (a saved ride's Started is local time, so its ToUnixTimestamp is exactly that). Progress is
// worked out from the saved rides each time, so there is nothing to reset when a period turns. A
// ride counts wholly to the period it started in.

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <optional>
#include <string>
#include <vector>

namespace Veloverse
{

enum class EGoalPeriod
{
	Off,
	Week,
	Month
};

enum class EGoalMeasure
{
	Time,
	Distance
};

// As the profile keeps it. Each period's two targets are kept apart, so switching between weekly
// and monthly or between time and distance loses nothing, and each is kept exactly as it was set:
// a distance in metres, which changing between miles and kilometres only ever reads.
struct FRideGoal
{
	EGoalPeriod Period = EGoalPeriod::Off;
	EGoalMeasure Measure = EGoalMeasure::Distance;
	int WeekMinutes = 0;     // 0 until first chosen
	double WeekMetres = 0.0; // 0 until first chosen
	int MonthMinutes = 0;    // 0 until first chosen
	double MonthMetres = 0.0;// 0 until first chosen

	int Minutes() const { return Period == EGoalPeriod::Month ? MonthMinutes : WeekMinutes; }
	double Metres() const { return Period == EGoalPeriod::Month ? MonthMetres : WeekMetres; }
	int& MinutesFor(EGoalPeriod P) { return P == EGoalPeriod::Month ? MonthMinutes : WeekMinutes; }
	double& MetresFor(EGoalPeriod P) { return P == EGoalPeriod::Month ? MonthMetres : WeekMetres; }

	bool On() const { return Period != EGoalPeriod::Off && Target() > 0.0; }
	// Seconds of riding, or metres.
	double Target() const { return Measure == EGoalMeasure::Time ? Minutes() * 60.0 : Metres(); }
};

struct FGoalRide
{
	long long Started = 0; // wall seconds
	double Seconds = 0.0;  // moving time
	double Metres = 0.0;
};

// Metres in the unit the rider reads distances in.
inline double GoalUnitMetres(bool bImperial) { return bImperial ? 1609.344 : 1000.0; }

// ---- The calendar ---------------------------------------------------------------------------------

inline long long GoalFloorDiv(long long A, long long B) { return A / B - (A % B != 0 && (A < 0) != (B < 0) ? 1 : 0); }

// The month, counted from the year 0, that a day (days since 1 January 1970) falls in. Howard
// Hinnant's civil_from_days.
inline long long GoalMonthOfDay(long long Day)
{
	const long long Z = Day + 719468;
	const long long Era = GoalFloorDiv(Z, 146097);
	const long long Doe = Z - Era * 146097;
	const long long Yoe = (Doe - Doe / 1460 + Doe / 36524 - Doe / 146096) / 365;
	const long long Doy = Doe - (365 * Yoe + Yoe / 4 - Yoe / 100);
	const long long Mp = (5 * Doy + 2) / 153;
	const long long Month = Mp < 10 ? Mp + 3 : Mp - 9;
	const long long Year = Yoe + Era * 400 + (Month <= 2 ? 1 : 0);
	return Year * 12 + Month - 1;
}

// Which week or month a moment is in: equal for two moments of the same one.
inline long long GoalPeriodOf(long long WallSeconds, EGoalPeriod Period)
{
	const long long Day = GoalFloorDiv(WallSeconds, 86400);
	// 1 January 1970 was a Thursday, three days after a Monday.
	return Period == EGoalPeriod::Month ? GoalMonthOfDay(Day) : GoalFloorDiv(Day + 3, 7);
}

// ---- Progress -------------------------------------------------------------------------------------

// The riding in the period At is in, in the goal's measure (seconds or metres).
inline double GoalDone(const FRideGoal& Goal, const std::vector<FGoalRide>& Rides, long long At)
{
	const long long Period = GoalPeriodOf(At, Goal.Period);
	double Done = 0.0;
	for (const FGoalRide& Ride : Rides)
	{
		if (GoalPeriodOf(Ride.Started, Goal.Period) == Period)
		{
			Done += Goal.Measure == EGoalMeasure::Time ? Ride.Seconds : Ride.Metres;
		}
	}
	return Done;
}

inline bool GoalReached(const FRideGoal& Goal, double Done) { return Goal.On() && Done >= Goal.Target(); }

inline float GoalShare(const FRideGoal& Goal, double Done)
{
	return Goal.On() ? static_cast<float>(std::clamp(Done / Goal.Target(), 0.0, 1.0)) : 0.f;
}

// Whether this ride is the one that reached the goal in its period: short of it without the ride,
// there with it. Others are every other saved ride.
inline bool GoalReachedBy(const FRideGoal& Goal, const std::vector<FGoalRide>& Others, const FGoalRide& Ride)
{
	const double Before = GoalDone(Goal, Others, Ride.Started);
	const double Own = Goal.Measure == EGoalMeasure::Time ? Ride.Seconds : Ride.Metres;
	return Goal.On() && !GoalReached(Goal, Before) && GoalReached(Goal, Before + Own);
}

// ---- In words -------------------------------------------------------------------------------------

// "45 min", "3 h", "2 h 30 min".
inline std::string GoalTimeText(long long Minutes)
{
	const long long H = Minutes / 60, M = Minutes % 60;
	if (H == 0)
	{
		return std::to_string(M) + " min";
	}
	return std::to_string(H) + " h" + (M ? " " + std::to_string(M) + " min" : std::string());
}

// "0 h 30 min", "1 h 00 min": both parts always, so the goal editor's time keeps its shape as the
// slider moves.
inline std::string GoalClockText(long long Minutes)
{
	const long long M = Minutes % 60;
	return std::to_string(Minutes / 60) + (M < 10 ? " h 0" : " h ") + std::to_string(M) + " min";
}

// The target in the rider's units: "100 km", "62 mi", "3 h" (bClock: "3 h 00 min").
inline std::string GoalTargetText(const FRideGoal& Goal, bool bImperial, bool bClock = false)
{
	if (Goal.Measure == EGoalMeasure::Time)
	{
		return bClock ? GoalClockText(Goal.Minutes()) : GoalTimeText(Goal.Minutes());
	}
	return std::to_string(std::llround(Goal.Metres() / GoalUnitMetres(bImperial))) + (bImperial ? " mi" : " km");
}

// "42 of 100 km this week". What's done is rounded down, and never reads as the target before the
// goal is reached, or as short of it after. bClock writes times as the goal editor does.
inline std::string GoalLine(const FRideGoal& Goal, double Done, bool bImperial, bool bClock = false)
{
	const bool bReached = GoalReached(Goal, Done);
	const double Unit = Goal.Measure == EGoalMeasure::Time ? 60.0 : GoalUnitMetres(bImperial);
	const long long Target = std::llround(Goal.Target() / Unit);
	long long Whole = static_cast<long long>(std::floor(Done / Unit + 1e-9));
	Whole = bReached ? std::max(Whole, Target) : std::clamp(Whole, 0LL, std::max(Target - 1, 0LL));
	const std::string So = Goal.Measure != EGoalMeasure::Time ? std::to_string(Whole)
	                       : bClock                           ? GoalClockText(Whole)
	                                                          : GoalTimeText(Whole);
	return So + " of " + GoalTargetText(Goal, bImperial, bClock) +
	       (Goal.Period == EGoalPeriod::Month ? " this month" : " this week");
}

// ---- Setting it -----------------------------------------------------------------------------------

// The editor's range for the target, in minutes, or in whole kilometres or miles.
struct FGoalRange
{
	int Lo, Hi, Step, Start;
};

inline FGoalRange GoalRange(EGoalPeriod Period, EGoalMeasure Measure, bool bImperial)
{
	const bool bMonth = Period == EGoalPeriod::Month;
	if (Measure == EGoalMeasure::Time)
	{
		return bMonth ? FGoalRange{60, 120 * 60, 60, 12 * 60} : FGoalRange{30, 30 * 60, 30, 3 * 60};
	}
	if (bImperial)
	{
		return bMonth ? FGoalRange{20, 1200, 10, 250} : FGoalRange{5, 300, 5, 60};
	}
	return bMonth ? FGoalRange{20, 2000, 20, 400} : FGoalRange{10, 500, 10, 100};
}

// The target in the editor's terms: minutes, or the rider's distance unit.
inline double GoalValue(const FRideGoal& Goal, bool bImperial)
{
	return Goal.Measure == EGoalMeasure::Time ? Goal.Minutes() : Goal.Metres() / GoalUnitMetres(bImperial);
}

// The target clamped to the editor slider's range for the given units, without changing Goal.
inline double GoalSliderValue(const FRideGoal& Goal, bool bImperial)
{
	const FGoalRange R = GoalRange(Goal.Period, Goal.Measure, bImperial);
	return std::clamp(GoalValue(Goal, bImperial), static_cast<double>(R.Lo), static_cast<double>(R.Hi));
}

// The editor slider's label in the given units, kept inside its range without changing Goal.
inline std::string GoalSliderText(const FRideGoal& Goal, bool bImperial)
{
	if (Goal.Measure == EGoalMeasure::Time)
	{
		return GoalClockText(std::llround(GoalSliderValue(Goal, bImperial)));
	}
	return std::to_string(std::llround(GoalSliderValue(Goal, bImperial))) + (bImperial ? " mi" : " km");
}

// Sets the target to the step nearest Value, inside the range.
inline void SetGoalValue(FRideGoal& Goal, double Value, bool bImperial)
{
	const FGoalRange R = GoalRange(Goal.Period, Goal.Measure, bImperial);
	const int Snapped = std::clamp(static_cast<int>(std::lround(Value / R.Step)) * R.Step, R.Lo, R.Hi);
	if (Goal.Measure == EGoalMeasure::Time)
	{
		Goal.MinutesFor(Goal.Period) = Snapped;
	}
	else
	{
		Goal.MetresFor(Goal.Period) = Snapped * GoalUnitMetres(bImperial);
	}
}

// One step up or down, to the next whole step: from 161 km (100 mi) up is 170.
inline void StepGoalValue(FRideGoal& Goal, int By, bool bImperial)
{
	const int Step = GoalRange(Goal.Period, Goal.Measure, bImperial).Step;
	const double At = GoalSliderValue(Goal, bImperial) / Step;
	const double Next = By > 0 ? std::floor(At + 1e-6) + By : std::ceil(At - 1e-6) + By;
	SetGoalValue(Goal, Next * Step, bImperial);
}

// A goal turned on, or switched to a measure never chosen, starts at an ordinary target.
inline void FillGoalTarget(FRideGoal& Goal, bool bImperial)
{
	if (Goal.Period != EGoalPeriod::Off && Goal.Target() <= 0.0)
	{
		SetGoalValue(Goal, GoalRange(Goal.Period, Goal.Measure, bImperial).Start, bImperial);
	}
}

// ---- The profile ----------------------------------------------------------------------------------

// Get is (const char* Key) -> std::optional<double>. A profile without a goal, or with one that
// makes no sense, has it off. Profiles from before per-period keys fill the active period's slot.
template <typename FGet>
FRideGoal ReadProfileGoal(const FGet& Get)
{
	const auto Read = [&Get](const char* Key, double Hi)
	{
		const std::optional<double> Value = Get(Key);
		return Value && *Value > 0.0 && *Value <= Hi ? *Value : 0.0;
	};
	const auto ReadSlot = [&](const char* Key, const char* Legacy, bool bUseLegacy, double Hi)
	{
		return Get(Key) ? Read(Key, Hi) : (bUseLegacy ? Read(Legacy, Hi) : 0.0);
	};
	FRideGoal Goal;
	Goal.Period = static_cast<EGoalPeriod>(static_cast<int>(Read("goal_period", 2.0)));
	Goal.Measure = Get("goal_measure").value_or(1.0) == 0.0 ? EGoalMeasure::Time : EGoalMeasure::Distance;
	const bool bMonth = Goal.Period == EGoalPeriod::Month;
	Goal.WeekMinutes = static_cast<int>(ReadSlot("goal_week_minutes", "goal_minutes", !bMonth, 100000.0));
	Goal.WeekMetres = ReadSlot("goal_week_metres", "goal_metres", !bMonth, 1e8);
	Goal.MonthMinutes = static_cast<int>(ReadSlot("goal_month_minutes", "goal_minutes", bMonth, 100000.0));
	Goal.MonthMetres = ReadSlot("goal_month_metres", "goal_metres", bMonth, 1e8);
	return Goal;
}

// Set is (const char* Key, double Value).
template <typename FSet>
void WriteProfileGoal(const FRideGoal& Goal, const FSet& Set)
{
	Set("goal_period", static_cast<double>(Goal.Period));
	Set("goal_measure", static_cast<double>(Goal.Measure));
	// Keep the legacy single-target keys populated with the active period for older builds.
	Set("goal_minutes", Goal.Minutes());
	Set("goal_metres", Goal.Metres());
	Set("goal_week_minutes", Goal.WeekMinutes);
	Set("goal_week_metres", Goal.WeekMetres);
	Set("goal_month_minutes", Goal.MonthMinutes);
	Set("goal_month_metres", Goal.MonthMetres);
}

} // namespace Veloverse
