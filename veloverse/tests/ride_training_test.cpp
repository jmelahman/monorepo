#include "RideTraining.h"

#include <cassert>
#include <limits>
#include <map>
#include <variant>

using namespace Veloverse;

namespace
{
// In-memory fixtures for the JSON DOM adapter. Missing keys, JSON null and
// invalid types stay distinct, as in the game adapter.
struct Object
{
	using Scalar = std::variant<std::nullptr_t, double, std::string>;
	std::map<std::string, Scalar> Fields;
	std::map<std::string, Object> Children;
	std::map<std::string, std::vector<Object>> Arrays;

	template <typename T>
	std::optional<T> Get(const char* Key) const
	{
		if (const auto I = Fields.find(Key); I != Fields.end())
		{
			if (const auto* Value = std::get_if<T>(&I->second)) return *Value;
		}
		return std::nullopt;
	}

	std::optional<std::string> String(const char* Key) const { return Get<std::string>(Key); }
	std::optional<double> Number(const char* Key) const { return Get<double>(Key); }
	bool IsNull(const char* Key) const { return Get<std::nullptr_t>(Key).has_value(); }
	const Object* Child(const char* Key) const
	{
		const auto I = Children.find(Key);
		return I == Children.end() ? nullptr : &I->second;
	}

	template <typename Visitor>
	void EachObject(const char* Key, Visitor Visit) const
	{
		if (const auto I = Arrays.find(Key); I != Arrays.end())
		{
			for (const Object& Item : I->second) Visit(Item);
		}
	}
};

void Capture()
{
	FWorkout Definition{"Intervals", "Test definition",
	                    {{10, .5, .5, 90, false, "Warm up"},
	                     {20, 1, 1, 0, false, "Skipped"},
	                     {10, 0, 0, 0, true, "Free"},
	                     {10, 0, 0, 0, false, "Zero target"},
	                     {40, 1.5, 1.5, 0, false, "Unridden"}}};
	FWorkoutPlayer Player(Definition);
	Player.RideSample(2, 0, 200, 0.0);
	Player.RideSample(8, 100, 200, 0.25);
	Player.Skip();
	Player.RideSample(12, 150, 200, 0.0); // crosses from free into the zero-watt step
	Player.FinishEarly();
	Player.RideSample(10, 100, 200, 0.0); // time after finish is not counted

	const auto Snapshot = CaptureWorkout(Player);
	assert(Snapshot.Name == "Intervals");
	assert(Snapshot.Intervals.size() == 3);
	const auto& Warm = Snapshot.Intervals[0];
	assert(Warm.Step == 1 && Warm.Label == "Warm up" && Warm.Seconds == 10);
	assert(Warm.PlannedWatts == 120 && Warm.ActualWatts == 80);
	const auto& Free = Snapshot.Intervals[1];
	assert(Free.Step == 3 && Free.Seconds == 10 && !Free.PlannedWatts && Free.ActualWatts == 150);
	const auto& Partial = Snapshot.Intervals[2];
	assert(Partial.Step == 4 && Partial.Seconds == 2 && Partial.PlannedWatts == 0 && Partial.ActualWatts == 150);

	FWorkoutPlayer Short(FWorkout{"Short", "", {{1, .0025, .0025, 0, false, "Tiny target"}}});
	Short.RideSample(2, 50, 200, 0.0);
	const auto ShortRun = CaptureWorkout(Short);
	assert(Short.Done() && ShortRun.Intervals[0].Seconds == 1 && ShortRun.Intervals[0].PlannedWatts == .5);

	// Same definition, even if the file was renamed or execution/FTP changes.
	assert(WorkoutRevision(Definition) == Snapshot.Revision);
	Definition.SourceFile = "renamed.zwo";
	assert(WorkoutRevision(Definition) == Snapshot.Revision);
	Definition.Steps[1].End = 1.25; // changing even a skipped step changes the definition
	assert(WorkoutRevision(Definition) != Snapshot.Revision);
}

void Plans()
{
	const auto Plans = BuiltInPlans();
	const auto* Plan = FindPlan(Plans, "ftp_builder");
	assert(Plan);
	const std::string First = "0ab10000000000000000000000000000";
	const std::string Again = "0ab20000000000000000000000000000";
	assert(!MakePlanRide(*Plan, "", 0, "Ramp test")); // no legacy identity to guess
	assert(!MakePlanRide(*Plan, First, 2, "Ramp test")); // wrong workout
	assert(!MakePlanRide(*Plan, First, 12, "Ramp test")); // out of range
	auto LastRamp = MakePlanRide(*Plan, First, 11, "Ramp test");
	assert(LastRamp && LastRamp->Session == 12); // not the first workout with this name
	assert(LastRamp->MatchesEnrollment("ftp_builder", First));
	assert(!LastRamp->MatchesEnrollment("ftp_builder", Again));
	const auto NewRide = MakePlanRide(*Plan, Again, 11, "Ramp test");
	assert(NewRide && NewRide->MatchesEnrollment("ftp_builder", Again));
	assert(LastRamp->Enrollment == First); // changing the profile cannot rewrite a captured link

	FRideTrainingCapture Capture;
	FWorkoutPlayer Ramp(FWorkout{"Ramp test", "", {{40, .5, .5, 0, false, "Warm up"}}});
	Capture.SelectPlanSession(LastRamp, false);
	Capture.ArchiveWorkout(Ramp, false); // replaced before the ride
	Capture.SelectPlanSession(std::nullopt, false);
	assert(!Capture.Snapshot({}).PlanRide && Capture.Snapshot({}).Workouts.empty());
	Capture.SelectPlanSession(LastRamp, false);
	Ramp.RideSample(5.0, 100, 200, 0);
	assert(Capture.Snapshot(Ramp).PlanRide->Session == 12);
	assert(Capture.Snapshot(Ramp).Workouts[0].Intervals[0].Seconds == 5.0); // save mid-workout
	Capture.ArchiveWorkout(Ramp, true);
	Capture.SelectPlanSession(std::nullopt, true); // keep riding after dismissing the workout
	assert(!Capture.CurrentPlanSession());
	assert(Capture.Snapshot({}).PlanRide->Session == 12 && Capture.Snapshot({}).Workouts.size() == 1);
	Capture.SelectPlanSession(NewRide, true);
	assert(Capture.Snapshot(Ramp).PlanRide->Enrollment == First); // later workout isn't the launch
	assert(Capture.Snapshot(Ramp).Workouts.size() == 2);
}

void ReadMetadata()
{
	Object Ride;
	Ride.Fields["version"] = 1.0;
	Ride.Fields["workout"] = "Ramp test";
	Ride.Children["summary"].Fields["seconds"] = 60.0;
	Ride.Children["samples"] = Object{};
	const auto Legacy = ReadRideTraining(Ride);
	assert(Legacy.Workouts.empty() && !Legacy.PlanRide);
	// Completion/checklist bits are not launch provenance, even for a ride with this workout name.
	Ride.Fields["active_plan_mask"] = 1.0;
	assert(!ReadRideTraining(Ride).PlanRide);

	Ride.Children["plan_session"].Fields = {
	    {"plan", "ftp_builder"}, {"enrollment", "0ab10000000000000000000000000000"}, {"session", 12.0}};
	const auto Revision = WorkoutRevision(FWorkout{});
	Object Run;
	Run.Fields = {{"name", "Ramp test"}, {"revision", Revision}};
	Object A, B;
	A.Fields = {{"step", 1.0}, {"label", ""}, {"seconds", .75}, {"actual_w", 145.0}, {"planned_w", 140.0}};
	B.Fields = {{"step", 3.0}, {"label", "Free"}, {"seconds", 5.0}, {"actual_w", 133.0}, {"planned_w", nullptr}};
	Run.Arrays["intervals"] = {A, B};
	Ride.Arrays["workouts"] = {Run, Run};
	auto Parsed = ReadRideTraining(Ride);
	assert(Parsed.PlanRide && Parsed.PlanRide->Session == 12);
	assert(Parsed.Workouts.size() == 2 && Parsed.Workouts[0].Revision == Revision);
	assert(Parsed.Workouts[0].Intervals[0].PlannedWatts == 140);
	assert(!Parsed.Workouts[0].Intervals[1].PlannedWatts);

	Object Bad = B, BadWorkout = Run;
	Bad.Fields.erase("planned_w"); // missing target isn't a known free row
	BadWorkout.Fields["revision"] = "broken";
	auto& Rows = Run.Arrays["intervals"];
	Rows = {A, Bad};
	Bad = B;
	Bad.Fields["seconds"] = std::numeric_limits<double>::infinity();
	Rows.push_back(Bad);
	Bad.Fields["seconds"] = 5.0;
	Bad.Fields["step"] = 2.5;
	Rows.push_back(Bad);
	Bad.Fields["step"] = 2.0;
	Bad.Fields["actual_w"] = "133"; // do not coerce corrupted JSON types
	Rows.push_back(Bad);
	Rows.push_back(B);
	Rows.push_back(B); // duplicate definition order
	Ride.Arrays["workouts"] = {BadWorkout, Run};
	Ride.Children["plan_session"].Fields["session"] = 1.25;
	Parsed = ReadRideTraining(Ride);
	assert(!Parsed.PlanRide && Parsed.Workouts.size() == 1 && Parsed.Workouts[0].Intervals.size() == 2);
	assert(Parsed.Workouts[0].Intervals[1].Step == 3);
	assert(Ride.Children.at("summary").Number("seconds") == 60.0 && Ride.Children.contains("samples"));

	Ride.Children["plan_session"].Fields["session"] = 1.0;
	Ride.Children["plan_session"].Fields["enrollment"] = "invalid";
	assert(!ReadRideTraining(Ride).PlanRide);
	Ride.Children.erase("plan_session");
	Ride.Arrays.erase("workouts");
	Ride.Fields["workouts"] = 1.0;
	assert(ReadRideTraining(Ride).Workouts.empty());
}
} // namespace

int main()
{
	Capture();
	Plans();
	ReadMetadata();
}
