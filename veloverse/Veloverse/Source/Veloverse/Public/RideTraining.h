// Optional training metadata for version-1 ride files. No inference from workout names,
// current definitions, or the profile's completion bits when reading a saved ride.
#pragma once

#include "TrainingPlan.h"
#include "Workout.h"

#include <bit>
#include <cstdint>
#include <string_view>

namespace Veloverse
{
struct FRideInterval
{
	int Step; // one-based definition order, with gaps for unridden steps
	std::string Label;
	double Seconds;
	std::optional<double> PlannedWatts; // none for free riding; zero is a real target
	double ActualWatts;
};

struct FRiddenWorkout
{
	std::string Name;
	std::string Revision;
	std::vector<FRideInterval> Intervals;
};

struct FPlanRide
{
	std::string Plan;
	std::string Enrollment;
	int Session; // one-based index within Plan

	bool MatchesEnrollment(std::string_view PlanId, std::string_view EnrollmentId) const
	{
		return Plan == PlanId && Enrollment == EnrollmentId;
	}
};

struct FRideTraining
{
	std::vector<FRiddenWorkout> Workouts;
	std::optional<FPlanRide> PlanRide;
};

inline bool IsLowerHex(std::string_view Text, std::size_t Length)
{
	return Text.size() == Length && std::all_of(Text.begin(), Text.end(), [](char C)
	{ return (C >= '0' && C <= '9') || (C >= 'a' && C <= 'f'); });
}

inline bool IsPlanEnrollmentId(std::string_view Id)
{
	return IsLowerHex(Id, 32) && Id.find_first_not_of('0') != std::string_view::npos;
}

inline std::optional<FPlanRide> MakePlanRide(const FTrainingPlan& Plan, std::string_view Enrollment, int Index,
                                             std::string_view WorkoutName)
{
	if (!IsPlanEnrollmentId(Enrollment) || Index < 0 || Index >= 64 ||
	    static_cast<std::size_t>(Index) >= Plan.Sessions.size() || Plan.Sessions[Index].Workout != WorkoutName)
	{
		return std::nullopt;
	}
	return FPlanRide{Plan.Id, std::string(Enrollment), Index + 1};
}

// Stable content fingerprint, not a security hash. v1 hashes ordered, length-prefixed UTF-8
// and little-endian binary64 (not formatted text, object memory, or a source path).
inline std::string WorkoutRevision(const FWorkout& W)
{
	uint64_t Hash = 14695981039346656037ull;
	const auto Byte = [&](uint8_t Value)
	{
		Hash ^= Value;
		Hash *= 1099511628211ull;
	};
	const auto Word = [&](uint64_t Value)
	{
		for (int I = 0; I < 8; ++I, Value >>= 8) Byte(static_cast<uint8_t>(Value));
	};
	const auto Text = [&](const std::string& Value)
	{
		Word(Value.size());
		for (unsigned char C : Value) Byte(C);
	};
	const auto Number = [&](double Value) { Word(std::bit_cast<uint64_t>(Value == 0.0 ? 0.0 : Value)); };
	Text(W.Name);
	Text(W.Description);
	Word(static_cast<uint64_t>(W.Category));
	Byte(W.bRampTest);
	Word(W.Steps.size());
	for (const FWorkoutStep& Step : W.Steps)
	{
		Number(Step.Seconds);
		Number(Step.Start);
		Number(Step.End);
		Number(Step.Cadence);
		Byte(Step.bFree);
		Text(Step.Label);
	}
	std::string Out = "v1:0000000000000000";
	for (int I = 18; I >= 3; --I, Hash >>= 4) Out[I] = "0123456789abcdef"[Hash & 15];
	return Out;
}

inline bool ValidRideWatts(double Value) { return std::isfinite(Value) && Value >= 0.0; }

inline FRiddenWorkout CaptureWorkout(const FWorkoutPlayer& Player)
{
	const FWorkout& W = Player.Workout();
	FRiddenWorkout Out{W.Name, WorkoutRevision(W), {}};
	for (std::size_t I = 0; I < W.Steps.size(); ++I)
	{
		const FWorkoutBlockStat& B = Player.BlockStats()[I];
		const FWorkoutStep& Step = W.Steps[I];
		if (std::isfinite(B.Seconds) && B.Seconds > 0.0 && ValidRideWatts(B.ActualAvg()) &&
		    (Step.bFree || ValidRideWatts(B.TargetAvg())))
		{
			Out.Intervals.push_back({static_cast<int>(I + 1), Step.Label, B.Seconds,
			                         Step.bFree ? std::nullopt : std::optional<double>(B.TargetAvg()), B.ActualAvg()});
		}
	}
	return Out;
}

// In-flight state for one ride (owned by its pawn). Keep a ride's launch link
// even if its workout is cleared on "Keep riding" or replaced later on.
class FRideTrainingCapture
{
public:
	void SelectPlanSession(std::optional<FPlanRide> Link, bool bRideStarted)
	{
		Current = std::move(Link);
		if (!bRideStarted)
		{
			Training.PlanRide = Current;
		}
	}

	const std::optional<FPlanRide>& CurrentPlanSession() const { return Current; }

	void ArchiveWorkout(const FWorkoutPlayer& Player, bool bRideStarted)
	{
		if (bRideStarted && Player.Active())
		{
			Training.Workouts.push_back(CaptureWorkout(Player));
		}
	}

	FRideTraining Snapshot(const FWorkoutPlayer& Player) const
	{
		FRideTraining Out = Training;
		if (Player.Active())
		{
			Out.Workouts.push_back(CaptureWorkout(Player));
		}
		return Out;
	}

private:
	FRideTraining Training;
	std::optional<FPlanRide> Current;
};

inline std::optional<int> RideTrainingIndex(std::optional<double> Number, int Max)
{
	if (!Number || !std::isfinite(*Number) || *Number < 1.0 || *Number > Max || std::trunc(*Number) != *Number)
	{
		return std::nullopt;
	}
	return static_cast<int>(*Number);
}

// The DOM adapter reads exact JSON types (no string-to-number coercion). Metadata
// is best effort: an invalid link, workout, or interval doesn't reject the ride.
template <typename Object>
FRideTraining ReadRideTraining(const Object& Root)
{
	FRideTraining Out;
	if (const auto Link = Root.Child("plan_session"))
	{
		const auto Plan = Link->String("plan"), Enrollment = Link->String("enrollment");
		const auto Session = RideTrainingIndex(Link->Number("session"), 64);
		if (Plan && !Plan->empty() && Enrollment && IsPlanEnrollmentId(*Enrollment) && Session)
		{
			Out.PlanRide = FPlanRide{*Plan, *Enrollment, *Session};
		}
	}
	Root.EachObject("workouts", [&](const Object& Workout)
	{
		const auto Name = Workout.String("name"), Revision = Workout.String("revision");
		if (!Name || !Revision || !Revision->starts_with("v1:") || !IsLowerHex(Revision->substr(3), 16))
		{
			return;
		}
		FRiddenWorkout Run{*Name, *Revision, {}};
		int Last = 0;
		Workout.EachObject("intervals", [&](const Object& Interval)
		{
			const auto Step = RideTrainingIndex(Interval.Number("step"), INT32_MAX);
			const auto Label = Interval.String("label");
			const auto Seconds = Interval.Number("seconds"), Actual = Interval.Number("actual_w");
			const auto Planned = Interval.Number("planned_w");
			if (Step && *Step > Last && Label && Seconds && std::isfinite(*Seconds) && *Seconds > 0.0 &&
			    Actual && ValidRideWatts(*Actual) &&
			    (Planned ? ValidRideWatts(*Planned) : Interval.IsNull("planned_w")))
			{
				Run.Intervals.push_back({*Step, *Label, *Seconds, Planned, *Actual});
				Last = *Step;
			}
		});
		Out.Workouts.push_back(std::move(Run));
	});
	return Out;
}
} // namespace Veloverse
