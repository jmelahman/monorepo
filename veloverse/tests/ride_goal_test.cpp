// Checks RideGoal.h without the engine: where weeks and months begin on the rider's wall clock,
// both measures and both units, off, reaching the goal once in a period, the editor's steps and
// what the profile keeps. Run with tests/run.sh.
#include "RideGoal.h"

#include <cstdio>
#include <map>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static void CheckText(const std::string& Got, const std::string& Want)
{
	std::printf("%s \"%s\" (want \"%s\")\n", Got == Want ? "ok  " : "FAIL", Got.c_str(), Want.c_str());
	Failures += Got == Want ? 0 : 1;
}

// Wall seconds, from days since 1970 and a time of day.
static long long Wall(long long Day, int Hour = 12, int Minute = 0, int Second = 0)
{
	return Day * 86400 + Hour * 3600 + Minute * 60 + Second;
}

// Days since 1970 of some dates (checked against `date -u -d <date> +%s`).
constexpr long long Mon21Dec2026 = 20808;
constexpr long long Sun27Dec2026 = 20814;
constexpr long long Mon28Dec2026 = 20815;
constexpr long long Thu31Dec2026 = 20818;
constexpr long long Fri1Jan2027 = 20819;
constexpr long long Mon28Feb2028 = 21242;
constexpr long long Tue29Feb2028 = 21243;
constexpr long long Wed1Mar2028 = 21244;

static FGoalRide Ride(long long Started, double Km, double Minutes = 60.0)
{
	return {Started, Minutes * 60.0, Km * 1000.0};
}

int main()
{
	const EGoalPeriod Week = EGoalPeriod::Week, Month = EGoalPeriod::Month;

	// ---- Weeks, Monday to Sunday ------------------------------------------------------------------
	Check(GoalPeriodOf(Wall(Mon21Dec2026, 0), Week) == GoalPeriodOf(Wall(Sun27Dec2026, 23, 59, 59), Week),
	      "Monday's first second and Sunday's last are one week");
	Check(GoalPeriodOf(Wall(Sun27Dec2026, 23, 59, 59), Week) + 1 == GoalPeriodOf(Wall(Mon28Dec2026, 0), Week),
	      "Monday midnight starts the next");
	Check(GoalPeriodOf(Wall(Thu31Dec2026), Week) == GoalPeriodOf(Wall(Fri1Jan2027), Week), "a week spans the new year");

	// ---- Months, by the calendar ------------------------------------------------------------------
	Check(GoalPeriodOf(Wall(Thu31Dec2026, 23, 59, 59), Month) + 1 == GoalPeriodOf(Wall(Fri1Jan2027, 0), Month),
	      "New Year's midnight starts a month");
	Check(GoalPeriodOf(Wall(Mon28Feb2028), Month) == GoalPeriodOf(Wall(Tue29Feb2028, 23, 59, 59), Month),
	      "29 February is February");
	Check(GoalPeriodOf(Wall(Tue29Feb2028, 23, 59, 59), Month) + 1 == GoalPeriodOf(Wall(Wed1Mar2028, 0), Month),
	      "1 March is not");

	// ---- The rider's local time -------------------------------------------------------------------
	// Monday 08:00 in Sydney is Sunday 22:00 UTC. The ride's saved start is the wall clock's, so it
	// counts to the week the rider is in.
	const std::vector<FGoalRide> Early = {Ride(Wall(Mon28Dec2026, 8), 20.0)};
	FRideGoal Weekly{Week, EGoalMeasure::Distance, 0, 100000.0};
	Check(GoalDone(Weekly, Early, Wall(Mon28Dec2026, 9)) == 20000.0, "a Monday morning ride counts to the new week");
	Check(GoalDone(Weekly, Early, Wall(Sun27Dec2026, 23)) == 0.0, "and not to the one before");

	// ---- Both measures ----------------------------------------------------------------------------
	const std::vector<FGoalRide> Rides = {Ride(Wall(Mon21Dec2026), 30.0, 70.0), Ride(Wall(Sun27Dec2026), 12.0, 25.0),
	                                      Ride(Wall(Mon28Dec2026), 40.0, 90.0)};
	Check(GoalDone(Weekly, Rides, Wall(Sun27Dec2026)) == 42000.0, "the week's distance");
	FRideGoal Time{Week, EGoalMeasure::Time, 180, 0.0};
	Check(GoalDone(Time, Rides, Wall(Sun27Dec2026)) == 95.0 * 60.0, "the week's riding time");
	FRideGoal Monthly{Month, EGoalMeasure::Distance, 0, 0.0, 0, 200000.0};
	Check(GoalDone(Monthly, Rides, Wall(Thu31Dec2026)) == 82000.0, "the month's distance");
	Check(GoalDone(Monthly, Rides, Wall(Fri1Jan2027)) == 0.0, "which starts again in January");
	CheckText(GoalLine(Weekly, 42000.0, false), "42 of 100 km this week");
	CheckText(GoalLine(Time, 95.0 * 60.0, false), "1 h 35 min of 3 h this week");
	CheckText(GoalLine(Monthly, 0.0, false), "0 of 200 km this month");
	CheckText(GoalTargetText({Week, EGoalMeasure::Time, 30, 0.0}, false), "30 min");

	// The goal editor keeps both parts of a time; the card and the summary keep the short form.
	CheckText(GoalTimeText(30), "30 min");
	CheckText(GoalTimeText(60), "1 h");
	CheckText(GoalTimeText(390), "6 h 30 min");
	CheckText(GoalClockText(30), "0 h 30 min");
	CheckText(GoalClockText(60), "1 h 00 min");
	CheckText(GoalClockText(65), "1 h 05 min");
	CheckText(GoalClockText(390), "6 h 30 min");
	CheckText(GoalClockText(120 * 60), "120 h 00 min");
	for (const EGoalPeriod Period : {Week, Month})
	{
		FRideGoal Hours{Period, EGoalMeasure::Time, 720, 0.0, 720, 0.0};
		const char* Of = Period == Month ? " this month" : " this week";
		CheckText(GoalSliderText(Hours, false), "12 h 00 min");
		CheckText(GoalLine(Hours, 95.0 * 60.0, false, true), std::string("1 h 35 min of 12 h 00 min") + Of);
		CheckText(GoalLine(Hours, 0.0, false, true), std::string("0 h 00 min of 12 h 00 min") + Of);
		CheckText(GoalLine(Hours, 95.0 * 60.0, false), std::string("1 h 35 min of 12 h") + Of);
	}
	CheckText(GoalLine(Weekly, 42000.0, false, true), "42 of 100 km this week");

	// ---- Units ------------------------------------------------------------------------------------
	FRideGoal Miles{Week, EGoalMeasure::Distance, 0, 0.0};
	SetGoalValue(Miles, 100.0, true);
	const double Stored = Miles.Metres();
	CheckText(GoalTargetText(Miles, true), "100 mi");
	CheckText(GoalTargetText(Miles, false), "161 km");
	CheckText(GoalTargetText(Miles, true), "100 mi");
	Check(Miles.Metres() == Stored && std::fabs(Stored - 160934.4) < 1e-6, "reading another unit changes nothing", Stored);
	CheckText(GoalLine(Weekly, 42000.0, true), "26 of 62 mi this week");
	// Rounding never makes a short ride read as done, or a done one as short.
	CheckText(GoalLine(Weekly, 99999.0, false), "99 of 100 km this week");
	CheckText(GoalLine(Weekly, 100000.0, false), "100 of 100 km this week");
	CheckText(GoalLine(Weekly, 99800.0, true), "61 of 62 mi this week");
	CheckText(GoalLine(Miles, 160800.0, false), "160 of 161 km this week");
	CheckText(GoalLine(Miles, 160940.0, false), "161 of 161 km this week");

	// Switching units keeps the editor slider inside the active unit's range without altering the stored target.
	FRideGoal MaxMonth{Month, EGoalMeasure::Distance, 0, 0.0, 0, 0.0};
	SetGoalValue(MaxMonth, 2000.0, false);
	Check(MaxMonth.Metres() == 2000000.0, "monthly metric top is 2000 km", MaxMonth.Metres());
	Check(GoalValue(MaxMonth, true) > 1200.0, "raw miles exceed the 1200 mi slider top", GoalValue(MaxMonth, true));
	Check(GoalSliderValue(MaxMonth, true) == 1200.0, "slider value clamps 2000 km to 1200 mi",
	      GoalSliderValue(MaxMonth, true));
	CheckText(GoalSliderText(MaxMonth, true), "1200 mi");
	Check(MaxMonth.Metres() == 2000000.0, "showing miles keeps stored 2000 km", MaxMonth.Metres());
	CheckText(GoalSliderText(MaxMonth, false), "2000 km");
	StepGoalValue(MaxMonth, -1, true);
	Check(std::fabs(MaxMonth.Metres() - 1190.0 * GoalUnitMetres(true)) < 1e-6,
	      "stepping down from clamped 1200 mi moves to 1190 mi", MaxMonth.Metres());

	FRideGoal MinMonth{Month, EGoalMeasure::Distance, 0, 0.0, 0, 0.0};
	SetGoalValue(MinMonth, 20.0, false);
	Check(GoalSliderValue(MinMonth, true) == 20.0, "slider value clamps 20 km up to 20 mi",
	      GoalSliderValue(MinMonth, true));
	CheckText(GoalSliderText(MinMonth, true), "20 mi");
	Check(MinMonth.Metres() == 20000.0, "showing miles keeps stored 20 km", MinMonth.Metres());
	StepGoalValue(MinMonth, 1, true);
	Check(std::fabs(MinMonth.Metres() - 30.0 * GoalUnitMetres(true)) < 1e-6,
	      "stepping up from clamped 20 mi moves to 30 mi", MinMonth.Metres());

	FRideGoal MaxWeek{Week, EGoalMeasure::Distance, 0, 0.0};
	SetGoalValue(MaxWeek, 500.0, false);
	Check(GoalSliderValue(MaxWeek, true) == 300.0, "slider value clamps 500 km to 300 mi",
	      GoalSliderValue(MaxWeek, true));
	CheckText(GoalSliderText(MaxWeek, true), "300 mi");
	Check(MaxWeek.Metres() == 500000.0, "showing miles keeps stored 500 km", MaxWeek.Metres());

	FRideGoal MinWeek{Week, EGoalMeasure::Distance, 0, 0.0};
	SetGoalValue(MinWeek, 5.0, true);
	const double MinWeekStored = MinWeek.Metres();
	Check(GoalSliderValue(MinWeek, false) == 10.0, "slider value clamps 5 mi up to 10 km",
	      GoalSliderValue(MinWeek, false));
	CheckText(GoalSliderText(MinWeek, false), "10 km");
	Check(MinWeek.Metres() == MinWeekStored, "showing km keeps stored 5 mi", MinWeek.Metres());

	// ---- Off --------------------------------------------------------------------------------------
	const FRideGoal Off;
	Check(!Off.On(), "a new rider's goal is off");
	Check(!GoalReached(Off, 1e9) && GoalShare(Off, 1e9) == 0.f, "off is never reached");
	Check(!GoalReachedBy(Off, {}, Ride(Wall(Mon21Dec2026), 500.0)), "nor reached by a ride");
	Check(!FRideGoal{Week, EGoalMeasure::Time, 0, 5000.0}.On(), "a measure with no target is off");

	// ---- Reaching it, once ------------------------------------------------------------------------
	std::vector<FGoalRide> Before = {Ride(Wall(Mon21Dec2026), 60.0)};
	const FGoalRide Second = Ride(Wall(Mon21Dec2026, 18), 40.0);
	Check(GoalReachedBy(Weekly, Before, Second), "the ride that gets there reaches it");
	Before.push_back(Second);
	Check(!GoalReachedBy(Weekly, Before, Ride(Wall(Sun27Dec2026), 10.0)), "the next one doesn't again");
	Check(GoalReachedBy(Weekly, Before, Ride(Wall(Mon28Dec2026), 100.0)), "a new week can be reached again");
	Check(!GoalReachedBy(Weekly, Before, Ride(Wall(Mon28Dec2026), 99.0)), "from nothing");
	Check(GoalShare(Weekly, 50000.0) == 0.5f && GoalShare(Weekly, 150000.0) == 1.f, "the bar stops at full");

	// ---- Setting it -------------------------------------------------------------------------------
	FRideGoal Set;
	FillGoalTarget(Set, false);
	Check(Set.Target() == 0.0, "nothing is filled in while off");
	Set.Period = Week;
	FillGoalTarget(Set, false);
	Check(Set.Metres() == 100000.0, "a week starts at 100 km", Set.Metres());
	Set.Measure = EGoalMeasure::Time;
	FillGoalTarget(Set, false);
	Check(Set.Minutes() == 180 && Set.Metres() == 100000.0, "or 3 h, keeping the distance", Set.Minutes());
	StepGoalValue(Set, 1, false);
	Check(Set.Minutes() == 210, "a step of time is half an hour", Set.Minutes());
	StepGoalValue(Miles, 1, false);
	Check(Miles.Metres() == 170000.0, "from 161 km, up is 170", Miles.Metres());
	Miles.WeekMetres = Stored;
	StepGoalValue(Miles, -1, false);
	Check(Miles.Metres() == 160000.0, "and down is 160", Miles.Metres());
	SetGoalValue(Miles, 9999.0, false);
	Check(Miles.Metres() == 500000.0, "the range has a top", Miles.Metres());
	SetGoalValue(Miles, -5.0, false);
	Check(Miles.Metres() == 10000.0, "and a bottom", Miles.Metres());
	StepGoalValue(Miles, -1, false);
	Check(Miles.Metres() == 10000.0, "which a step doesn't pass", Miles.Metres());

	// ---- Switching between weekly and monthly -----------------------------------------------------
	FRideGoal Switch;
	Switch.Period = Month;
	Switch.Measure = EGoalMeasure::Distance;
	SetGoalValue(Switch, 1000.0, false);
	Switch.Period = Week;
	FillGoalTarget(Switch, false);
	const FGoalRange WeekKm = GoalRange(Week, EGoalMeasure::Distance, false);
	Check(GoalValue(Switch, false) >= WeekKm.Lo && GoalValue(Switch, false) <= WeekKm.Hi,
	      "switching high monthly distance to weekly stays in weekly slider range", GoalValue(Switch, false));
	Check(Switch.Metres() == 100000.0, "and weekly gets its own default", Switch.Metres());
	SetGoalValue(Switch, 180.0, false);
	Switch.Period = Month;
	FillGoalTarget(Switch, false);
	Check(Switch.Metres() == 1000000.0, "switching back keeps the monthly distance", Switch.Metres());
	Switch.Period = Week;
	Check(Switch.Metres() == 180000.0, "and switching to weekly again keeps the weekly distance", Switch.Metres());

	// High monthly time -> weekly -> back.
	Switch.Period = Month;
	Switch.Measure = EGoalMeasure::Time;
	SetGoalValue(Switch, 60 * 60, false);
	Switch.Period = Week;
	FillGoalTarget(Switch, false);
	const FGoalRange WeekMin = GoalRange(Week, EGoalMeasure::Time, false);
	Check(GoalValue(Switch, false) >= WeekMin.Lo && GoalValue(Switch, false) <= WeekMin.Hi,
	      "switching high monthly time to weekly stays in weekly slider range", GoalValue(Switch, false));
	Switch.Period = Month;
	Check(Switch.Minutes() == 60 * 60, "switching back keeps the monthly time", Switch.Minutes());

	// Low weekly target -> monthly -> back.
	Switch.Period = Week;
	Switch.Measure = EGoalMeasure::Distance;
	SetGoalValue(Switch, 10.0, false);
	Switch.Period = Month;
	Switch.MonthMetres = 0.0;
	FillGoalTarget(Switch, false);
	const FGoalRange MonthKm = GoalRange(Month, EGoalMeasure::Distance, false);
	Check(GoalValue(Switch, false) >= MonthKm.Lo && GoalValue(Switch, false) <= MonthKm.Hi,
	      "switching low weekly distance to monthly stays in monthly slider range", GoalValue(Switch, false));
	Switch.Period = Week;
	Check(Switch.Metres() == 10000.0, "switching back keeps the weekly distance", Switch.Metres());

	// ---- The profile ------------------------------------------------------------------------------
	std::map<std::string, double> Json;
	const auto Get = [&Json](const char* Key)
	{ return Json.count(Key) ? std::optional<double>(Json[Key]) : std::optional<double>(); };
	const auto Put = [&Json](const char* Key, double Value) { Json[Key] = Value; };
	Check(!ReadProfileGoal(Get).On(), "an old profile, with no goal keys, has it off");
	WriteProfileGoal(FRideGoal{Month, EGoalMeasure::Time, 180, 100000.0, 600, Stored}, Put);
	const FRideGoal Back = ReadProfileGoal(Get);
	Check(Back.Period == Month && Back.Measure == EGoalMeasure::Time && Back.Minutes() == 600 &&
	          Back.Metres() == Stored && Back.WeekMinutes == 180 && Back.WeekMetres == 100000.0,
	      "both weekly and monthly goals survive saving", Back.Minutes());
	// A profile saved before per-period keys loads its target into the active period only.
	Json = {{"goal_period", 2.0}, {"goal_measure", 1.0}, {"goal_minutes", 600.0}, {"goal_metres", 1000000.0}};
	const FRideGoal Legacy = ReadProfileGoal(Get);
	Check(Legacy.Period == Month && Legacy.MonthMinutes == 600 && Legacy.MonthMetres == 1000000.0 &&
	          Legacy.WeekMinutes == 0 && Legacy.WeekMetres == 0.0,
	      "a legacy monthly profile loads into the monthly slot", Legacy.MonthMetres);
	Json = {{"goal_period", 7.0}, {"goal_metres", -3.0}};
	Check(ReadProfileGoal(Get).Period == EGoalPeriod::Off && ReadProfileGoal(Get).Metres() == 0.0,
	      "nonsense reads as off");

	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
