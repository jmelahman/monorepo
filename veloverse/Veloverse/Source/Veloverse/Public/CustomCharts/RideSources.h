// Maps a frozen game-owned summary index and projected sample reader to chart sources.
#pragma once

#include "CustomCharts/Evaluate.h"
#include "RideTraining.h"

namespace Veloverse::Charts
{
struct FRideSummary
{
	std::string Id, Route, Map, Workout;
	double Start = Null, Ftp = Null, Weight = Null, MaxBpm = Null;
	double Seconds = Null, Metres = Null, Climbed = Null, AverageWatts = Null, WeightedWatts = Null;
	double MaxWatts = Null, Kilojoules = Null, AverageRpm = Null, AverageBpm = Null, PeakBpm = Null;
	double AverageSpeed = Null, RelativePower = Null, Variability = Null, Load = Null;
	double Efficiency = Null, Drift = Null;
	std::array<double, 7> Zones{Null, Null, Null, Null, Null, Null, Null};
	// Positive watts at the respective durations, or null. Legacy best_w fits a subset.
	static constexpr std::array<int, 12> Durations{1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200};
	std::array<double, 12> Efforts{Null, Null, Null, Null, Null, Null, Null, Null, Null, Null, Null, Null};
	struct FSegment { std::string Name; double Seconds, Watts, Rank, Of; bool Pr; };
	std::vector<FSegment> Segments;
	FRideTraining Training;
	std::size_t SampleRows = 0, FileBytes = 0; // checked index counts, not existing decoded columns
};

inline bool HasSelectedRide(const FChart& Chart)
{
	return std::any_of(Chart.Streams.begin(),Chart.Streams.end(),
	                   [](const auto& S){return S.Reachable && S.Days == -1;});
}
inline bool UsableRide(const FChart& Chart,const FRideSummary& Ride)
{
	if (!HasSelectedRide(Chart)) return false;
	if (Chart.RideNeeds == "workout") return std::any_of(
	    Ride.Training.Workouts.begin(),Ride.Training.Workouts.end(),[](const auto& W){return !W.Intervals.empty();});
	if (Chart.RideNeeds == "cadence") return Ride.SampleRows > 0 && Ride.AverageRpm > 0;
	if (Chart.RideNeeds == "heart-rate") return Ride.SampleRows >= 600 && Ride.AverageBpm > 30 && Ride.AverageWatts > 1;
	if (Chart.RideNeeds == "power") return Ride.SampleRows > 0 && Ride.AverageWatts > 1;
	for (const auto& S : Chart.Streams)
		if (S.Reachable && S.Days == -1 &&
		    ((S.Source == ESource::Samples && Ride.SampleRows == 0) ||
		     (S.Source == ESource::Intervals && Ride.Training.Workouts.empty()))) return false;
	return true;
}

struct FIndexedPlanSession
{
	std::string Workout, Note;
	int Week;
	bool Done;
	double PlannedLoad;
};

enum class ESample { Metres, Watts, Rpm, Bpm, Speed, Elevation, East, South };
using FSampleRow = std::function<bool(std::span<const double>)>;
using FReadSamples = std::function<EError(const FRideSummary&, std::span<const ESample>,
                                         const FSampleRow&, const std::function<bool()>&)>;

// References stay valid until the worker finishes. Rides are in ascending (Start, Id) order;
// session order matches TrainingPlan.h. All fields are mapped once by the game's index reader.
// The sample callback reads ONLY the requested fields, in request order, one checked row per
// second. Pass Null for absent columns and stop on false from the sink or cancellation.
struct FRideSources final : ISources
{
	std::span<const FRideSummary> Rides;
	std::string_view Plan, Enrollment;
	std::span<const FIndexedPlanSession> Sessions;
	FReadSamples Samples;

private:
	static bool Matches(const FRequest& Req, const FRideSummary& R)
	{
		if (Req.Days == -1) return !Req.SelectedRide.empty() && Req.SelectedRide == R.Id;
		const auto Day = Detail::DayOf(R.Start);
		return Req.Days == 0 || (Day <= Req.Today && Day > Req.Today - Req.Days);
	}
	static double Positive(double N) { return N > 0 ? N : Null; }

	// Index order makes the first valid ride in scope cheap to find; no output in an empty scope.
	int FirstDay(const FRequest& Req) const
	{
		const int Begin = Req.Days == 0 ? Detail::FirstDay : std::max(Detail::FirstDay, Req.Today - Req.Days + 1);
		for (const auto& R : Rides)
		{
			const double Day = Detail::DayOf(R.Start);
			if (Day >= Begin && Day <= Req.Today) return Req.Days == 0 ? static_cast<int>(Day) : Begin;
		}
		return Req.Today + 1;
	}

	class FProjection
	{
		const FEmit& Emit;
		std::array<int, 64> Index{};
		std::size_t Count;
	public:
		FProjection(const FRequest& Req, const FEmit& Fn) : Emit(Fn), Count(Req.Columns.size())
		{
			const auto& Schema = Fields(Req.Source);
			for (std::size_t I = 0; I < Count; ++I)
			{
				const auto At = std::find_if(Schema.begin(), Schema.end(), [&](const auto& F) { return F.Name == Req.Columns[I].Name; });
				Index[I] = static_cast<int>(At - Schema.begin());
			}
		}
		int At(std::size_t I) const { return Index[I]; }
		bool Row(std::initializer_list<FCell> Full) const
		{
			std::array<FCell, 64> Out;
			for (std::size_t I = 0; I < Count; ++I) Out[I] = Full.begin()[Index[I]];
			return Emit({Out.data(), Count});
		}
	};

	EError ReadSampleRide(const FRequest& Req, const FRideSummary& R, const FProjection& Projection,
	                      const FEmit& Emit, const std::function<bool()>& Cancelled) const
	{
		if (!R.SampleRows) return EError::Ok;
		if (!Samples) return EError::Source;
		std::array<ESample, 8> Names{};
		std::array<int, 13> From{};
		std::size_t Count = 0, Second = 0;
		for (std::size_t I = 0; I < Req.Columns.size(); ++I)
		{
			const int Id = Projection.At(I);
			if (Id >= 5)
			{
				Names[Count] = static_cast<ESample>(Id - 5);
				From[I] = static_cast<int>(Count++);
			}
		}
		bool Malformed = false;
		const auto Row = [&](std::span<const double> Payload)
		{
			if (++Second > R.SampleRows || Payload.size() != Count)
			{
				Malformed = true;
				return false;
			}
			std::array<FCell, 13> Out;
			for (std::size_t I = 0; I < Req.Columns.size(); ++I)
			{
				switch (const int Id = Projection.At(I))
				{
				case 0: Out[I] = std::string_view(R.Id); break;
				case 1: Out[I] = R.Start; break;
				case 2: Out[I] = R.Ftp; break;
				case 3: Out[I] = R.MaxBpm; break;
				case 4: Out[I] = static_cast<double>(Second); break;
				default: Out[I] = Id == 8 ? Positive(Payload[From[I]]) : Payload[From[I]]; break;
				}
			}
			return Emit({Out.data(), Req.Columns.size()});
		};
		const auto Why = Samples(R, {Names.data(), Count}, Row, Cancelled);
		return Malformed || (Why == EError::Ok && Second != R.SampleRows) ? EError::Source : Why;
	}

public:
	EError Measure(const FRequest& Req, FEstimate& Out) const override
	{
		if (Rides.size() > MaxRides || Sessions.size() > 64) return EError::Limit;
		Out = {};
		Out.Work = 4 * Rides.size();
		if (Req.Source == ESource::Days)
		{
			Out.Rows = Req.Today - FirstDay(Req) + 1;
			return Out.Rows <= MaxSummaryRows ? EError::Ok : EError::Limit;
		}
		if (Req.Source == ESource::PlanSessions) { Out.Rows = Plan.empty() ? 0 : Sessions.size(); return EError::Ok; }
		const std::size_t Limit = Req.Source == ESource::Samples ? MaxSamples : MaxSummaryRows;
		const auto Add = [&](std::size_t N)
		{
			if (N > Limit - Out.Rows) return false;
			Out.Rows += N;
			return true;
		};
		for (const auto& R : Rides)
		{
			if (!Matches(Req, R)) continue;
			switch (Req.Source)
			{
			case ESource::Samples:
				if (R.SampleRows > MaxRideSamples || R.FileBytes > 8 * MiB || R.FileBytes > 128 * MiB - Out.Bytes ||
				    !Add(R.SampleRows)) return EError::Limit;
				Out.Bytes += R.FileBytes;
				break;
			case ESource::Zones: if (!Add(7)) return EError::Limit; break;
			case ESource::Efforts:
			{
				std::size_t Count = R.Efforts.size();
				while (Count && !(Number(R.Efforts[Count - 1]) > 0)) --Count;
				Out.Work += 2 * R.Efforts.size();
				if (!Add(Count)) return EError::Limit;
				break;
			}
			case ESource::Segments: if (!Add(R.Segments.size())) return EError::Limit; break;
			case ESource::Intervals:
				for (const auto& W : R.Training.Workouts)
				{
					if (!Add(W.Intervals.size())) return EError::Limit;
					if (++Out.Work > MaxSummaryRows) return EError::Limit;
				}
				break;
			default: if (!Add(1)) return EError::Limit; break;
			}
		}
		return EError::Ok;
	}

	EError Read(const FRequest& Req, const FEmit& Emit, const std::function<bool()>& Cancelled) const override
	{
		constexpr auto Stop = EError::Cancelled; // the evaluator preserves its original sink error
		const FProjection P(Req, Emit);
		if (Req.Source == ESource::Days)
		{
			const int First = FirstDay(Req);
			std::size_t At = 0;
			for (int Day = First; Day <= Req.Today; ++Day)
			{
				if (Cancelled()) return Stop;
				double Load = 0;
				int Ridden = 0, Known = 0;
				for (; At < Rides.size(); ++At)
				{
					const auto& R = Rides[At];
					const double RideDay = Detail::DayOf(R.Start);
					if (RideDay > Day) break;
					if (RideDay != Day) continue;
					++Ridden;
					if (!Missing(Number(R.Load))) { ++Known; Load = Number(Load + R.Load); }
				}
				if (!P.Row({static_cast<double>(Day), Ridden && !Known ? Null : Load, static_cast<double>(Ridden)}))
					return Stop;
			}
			return EError::Ok;
		}
		if (Req.Source == ESource::PlanSessions)
		{
			if (Plan.empty()) return EError::Ok;
			std::array<double, 64> Actual;
			Actual.fill(Null);
			for (const auto& R : Rides)
			{
				if (Cancelled()) return Stop;
				const auto& Link = R.Training.PlanRide;
				if (Link && !Enrollment.empty() && Link->MatchesEnrollment(Plan, Enrollment) &&
				    Link->Session >= 1 && Link->Session <= static_cast<int>(Sessions.size()))
					Actual[Link->Session - 1] = R.Load;
			}
			for (std::size_t I = 0; I < Sessions.size(); ++I)
			{
				const auto& S = Sessions[I];
				if (!P.Row({Plan, std::string_view(S.Workout), std::string_view(S.Note), static_cast<double>(I + 1),
				            static_cast<double>(S.Week), S.Done, S.PlannedLoad, Actual[I]})) return Stop;
			}
			return EError::Ok;
		}
		for (const auto& R : Rides)
		{
			if (Cancelled()) return Stop;
			if (!Matches(Req, R)) continue;
			const std::string_view Id = R.Id;
			switch (Req.Source)
			{
			case ESource::Rides:
				if (!P.Row({Id, std::string_view(R.Route), std::string_view(R.Map), std::string_view(R.Workout),
				            R.Start, R.Ftp, Positive(R.Weight), Positive(R.MaxBpm), R.Seconds, R.Metres, R.Climbed,
				            R.AverageWatts, R.WeightedWatts, R.MaxWatts, R.Kilojoules, R.AverageRpm,
				            Positive(R.AverageBpm), Positive(R.PeakBpm), R.AverageSpeed, R.RelativePower,
				            Missing(R.Variability) && R.AverageWatts > 1 ? Number(R.WeightedWatts / R.AverageWatts) : R.Variability,
				            R.Load >= 0 ? R.Load : Null,
				            Positive(Missing(R.Efficiency) && R.AverageBpm > 1 ?
				                Number(R.WeightedWatts / R.AverageBpm) : R.Efficiency),
				            R.Drift})) return Stop;
				break;
			case ESource::Samples:
				if (const auto Why = ReadSampleRide(Req, R, P, Emit, Cancelled); Why != EError::Ok) return Why;
				break;
			case ESource::Zones:
				for (std::size_t I = 0; I < R.Zones.size(); ++I)
					if (!Missing(R.Zones[I]) && !P.Row({Id, R.Start, static_cast<double>(I + 1), R.Zones[I]})) return Stop;
				break;
			case ESource::Efforts:
			{
				auto Watts = R.Efforts;
				double Best = 0;
				for (std::size_t I = Watts.size(); I-- > 0;) Watts[I] = Best = std::max(Best, Number(Watts[I]));
				for (std::size_t I = 0; I < Watts.size(); ++I)
					if (Watts[I] > 0 && !P.Row({Id, R.Start, static_cast<double>(FRideSummary::Durations[I]), Watts[I]}))
						return Stop;
				break;
			}
			case ESource::Segments:
				for (std::size_t I = 0; I < R.Segments.size(); ++I)
				{
					const auto& S = R.Segments[I];
					if (!P.Row({Id, std::string_view(S.Name), R.Start, static_cast<double>(I + 1), S.Seconds,
					            S.Watts, S.Rank, S.Of, S.Pr})) return Stop;
				}
				break;
			case ESource::Intervals:
				for (std::size_t I = 0; I < R.Training.Workouts.size(); ++I)
				{
					if (Cancelled()) return Stop;
					const auto& W = R.Training.Workouts[I];
					for (const auto& B : W.Intervals)
						if (!P.Row({Id, std::string_view(W.Name), std::string_view(W.Revision), std::string_view(B.Label),
						            R.Start, static_cast<double>(I + 1), static_cast<double>(B.Step), B.Seconds,
						            B.PlannedWatts.value_or(Null), B.ActualWatts})) return Stop;
				}
				break;
			default: break;
			}
		}
		return EError::Ok;
	}
};
} // namespace Veloverse::Charts
