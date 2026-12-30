// RoboPacer & pack simulation: a lead pacer holding a target W/kg (steady or dynamic on climbs/descents)
// plus optional companion riders with smooth lateral passing and aerodynamic drafting.
//
// The player's passing and draft rule:
// - Following: a rider closing on a pacer settles HoldGapM behind it, sheltered, however far the
//   draft would otherwise carry them past (PlayerSpeedLimit).
// - Passing: an effort of PassEffort times the lead pacer's power pulls them out to the side, out of
//   the draft, so going by is on their own legs.
// - Easing below TuckEffort while still behind slides them back into the shelter. The gap between the
//   two efforts and StateHoldS between changes stop any weaving.
// Plain C++ with no engine types, matching RidePhysics.h.
#pragma once

#include "RidePhysics.h"

#include <algorithm>
#include <cmath>
#include <vector>

namespace Veloverse
{
struct FPacerConfig
{
	int32_t Mode = 0;      // 0 Off, 1 Solo, 2 Small group (5), 3 Peloton (10)
	float TargetWkg = 2.0f; // 1.0 .. 4.5 W/kg
	bool bDynamic = true;   // true: +12% climbs / -10% descents; false: steady W/kg
	// For captures: where a lone pacer starts ahead of the player, and how far it holds outward of the
	// player's line (negative: toward the road's middle).
	float LeadAheadM = 3.5f;
	float LeadOutCm = 0.f;
};

struct FPacerRider
{
	bool bLeader = false;
	double DistanceCm = 0.0;
	double Speed = 0.0;       // m/s
	double Watts = 150.0;
	float BaseCadence = 75.f;
	float Cadence = 75.f;
	float CrankTurns = 0.f;   // crank angle in revolutions [0, 1), drives the legs and cranks
	float LaneHomeCm = 0.f;   // preferred offset outward from the player's line (cm)
	float LaneCm = 70.f;      // current smoothed lateral offset (cm)
	float PackOffsetM = 0.f;  // target offset relative to leader (m)
	float PhaseSeed = 0.f;
	int32_t JerseyIdx = 0;
};

// A distance along the track brought onto it, and A less B in metres, the short way round a loop.
inline double WrapTrack(double DistCm, double LenCm, bool bClosed)
{
	if (bClosed)
	{
		const double R = std::fmod(DistCm, LenCm);
		return R < 0.0 ? R + LenCm : R;
	}
	return std::clamp(DistCm, 0.0, LenCm);
}

inline double TrackDeltaM(double A_Cm, double B_Cm, double LenCm, bool bClosed)
{
	double D = A_Cm - B_Cm;
	if (bClosed)
	{
		if (D > LenCm * 0.5)
		{
			D -= LenCm;
		}
		else if (D < -LenCm * 0.5)
		{
			D += LenCm;
		}
	}
	return D / 100.0;
}

// The share of a rider's drag area that a wheel this far ahead and to the side takes away, 0..0.28.
inline double WheelShelter(double AheadM, float LatCm)
{
	if (AheadM <= 0.8 || AheadM >= 8.5 || LatCm >= 95.f)
	{
		return 0.0;
	}
	const double Prox = 1.0 - (AheadM - 0.8) / 7.7;
	const double Align = 1.0 - static_cast<double>(LatCm) / 95.0;
	return 0.28 * Prox * (0.5 + 0.5 * Align);
}

// What differs among a bunch (RaceGroup.h) from a few pacers.
struct FTraffic
{
	bool bOutClear = true;    // room on the passing line: a pull out waits for it
	bool bInClear = true;     // room back in the player's own line
	bool bShelterOut = false; // wheels on the passing line give shelter there
	double HoldsFrom = 2.0;   // m/s: a slower wheel than this holds nobody
};

// The player among other riders: their passing, draft and speed limit, as described at the top.
class FPlayerLine
{
public:
	static constexpr double PassEffort = 1.10; // x the lead pacer's power pulls out to pass
	static constexpr double TuckEffort = 1.04; // below this, still behind, tuck back in
	static constexpr double EffortTauS = 1.5;  // the player's power is averaged over about this
	static constexpr double StateHoldS = 2.5;  // least time between pulling out and tucking in
	static constexpr double HoldGapM = 2.5;    // where a follower settles behind a wheel
	static constexpr double PassGapM = 1.8;    // as close as a rider pulling out gets before clear
	static constexpr double ReachM = 9.0;      // a pacer this far ahead is one to follow or pass
	static constexpr float PassCm = 90.f;      // how far out the passing line is
	static constexpr float InLineCm = 55.f;    // closer than this sideways is behind, not beside

	float Draft() const { return DraftFactor; }
	float OffsetCm() const { return PassOffsetCm; }
	bool Passing() const { return bPassing; }
	double Cap() const { return SpeedCap; } // m/s, what the wheel ahead allows

	// The player's speed after the wheel ahead has had its say: unchanged in the clear, else brought
	// down (no harder than a firm brake) to what keeps them behind it.
	double SpeedLimit(double Speed, double Dt) const
	{
		return SpeedCap < Speed ? std::max(SpeedCap, Speed - 3.0 * Dt) : Speed;
	}

	// The player's passing, draft and speed limit. Whether a pacer is in their way is judged from
	// their unshifted line, so pulling out never changes the answer and sets off a weave.
	// RefWatts is the power Effort is measured against.
	void Step(const std::vector<FPacerRider>& Riders, double RefWatts, double Dt, double TrackLenCm, bool bClosed,
	          double PlayerDistCm, float PlayerLaneCm, double PlayerWatts, const FTraffic& Traffic = {})
	{
		EffortW += (std::max(PlayerWatts, 0.0) - EffortW) * (1.0 - std::exp(-Dt / EffortTauS));
		SinceChangeS += Dt;
		const double Effort = EffortW / std::max(RefWatts, 1.0);

		bool bBehind = false;  // a pacer in the player's line, ahead and within reach
		bool bBeside = false;  // one whose length the player's bike is still alongside
		bool bAhead = false;   // one still to get clear of
		for (const FPacerRider& R : Riders)
		{
			const double AheadM = TrackDeltaM(R.DistanceCm, PlayerDistCm, TrackLenCm, bClosed);
			if (std::abs(R.LaneCm - PlayerLaneCm) >= InLineCm)
			{
				continue;
			}
			bBehind = bBehind || (AheadM > 0.0 && AheadM < ReachM);
			bBeside = bBeside || std::abs(AheadM) < PassGapM;
			bAhead = bAhead || (AheadM > -3.5 && AheadM < ReachM + 2.0);
		}

		if (!bPassing && Traffic.bOutClear && bBehind && Effort >= PassEffort && SinceChangeS >= StateHoldS)
		{
			bPassing = true;
			SinceChangeS = 0.0;
		}
		else if (bPassing && Traffic.bInClear && (!bAhead || (Effort < TuckEffort && !bBeside && SinceChangeS >= StateHoldS)))
		{
			bPassing = false;
			SinceChangeS = 0.0;
		}

		// Critically damped spring + 65 cm/s lateral speed cap so lane changes have zero jerk.
		const float PassDir = -Outward(PlayerLaneCm);
		const float WantPassCm = bPassing ? PassDir * PassCm : 0.f;
		constexpr float Omega = 2.6f;
		const float Accel = -(Omega * Omega) * (PassOffsetCm - WantPassCm) - 2.f * Omega * PassVelCm;
		PassVelCm = std::clamp(PassVelCm + Accel * static_cast<float>(Dt), -65.f, 65.f);
		PassOffsetCm = std::clamp(PassOffsetCm + PassVelCm * static_cast<float>(Dt), -PassCm, PassCm);

		double BestDraft = 0.0;
		SpeedCap = NoCap;
		const float ActualLaneCm = PlayerLaneCm + PassOffsetCm;
		for (const FPacerRider& R : Riders)
		{
			const double AheadM = TrackDeltaM(R.DistanceCm, PlayerDistCm, TrackLenCm, bClosed);
			const float LatCm = std::abs(R.LaneCm - ActualLaneCm);
			BestDraft = std::max(BestDraft, WheelShelter(AheadM, LatCm));
			// Behind a wheel: close up no further than the gap. A pacer all but stopped holds nobody.
			if (AheadM > 0.0 && AheadM < ReachM && LatCm < InLineCm && R.Speed > Traffic.HoldsFrom)
			{
				const double Gap = bPassing ? PassGapM : HoldGapM;
				SpeedCap = std::min(SpeedCap, std::max(R.Speed + 0.5 * (AheadM - Gap), 0.0));
			}
			// Eased off while pulled out and not yet past: drift back to where there is room to tuck in.
			if (bPassing && Effort < TuckEffort && AheadM > 0.0 && AheadM < PassGapM && R.Speed > 2.0 &&
			    std::abs(R.LaneCm - PlayerLaneCm) < InLineCm)
			{
				SpeedCap = std::min(SpeedCap, R.Speed - 0.5);
			}
		}
		// Out on the passing line there is no shelter from anyone.
		if (!Traffic.bShelterOut)
		{
			BestDraft *= 1.0 - std::abs(static_cast<double>(PassOffsetCm)) / PassCm;
		}
		const float DraftAlpha = static_cast<float>(1.0 - std::exp(-Dt * 3.0));
		DraftFactor += (static_cast<float>(BestDraft) - DraftFactor) * DraftAlpha;
	}

	// +1 or -1: which way is away from the road's middle, from a rider's line.
	static float Outward(float LineCm) { return LineCm >= 0.f ? 1.f : -1.f; }

private:
	static constexpr double NoCap = 1e9;

	float DraftFactor = 0.f;
	float PassOffsetCm = 0.f;
	float PassVelCm = 0.f;
	bool bPassing = false;
	double EffortW = 0.0;
	double SinceChangeS = StateHoldS;
	double SpeedCap = NoCap;
};

class FPacerGroup
{
public:
	static constexpr double PassEffort = FPlayerLine::PassEffort;
	static constexpr double TuckEffort = FPlayerLine::TuckEffort;
	static constexpr double PacerMassKg = 75.0; // reference rider mass for W/kg
	static constexpr double BikeMassKg = 9.0;
	static constexpr double CadenceMinRpm = 60.0;
	static constexpr double CadenceMaxRpm = 90.0;

	bool Active() const { return !Riders.empty(); }
	const std::vector<FPacerRider>& All() const { return Riders; }
	const FPacerConfig& Config() const { return Cfg; }
	double LeaderGapM() const { return GapM; } // >0: leader ahead of player; <0: player ahead
	double LeaderDistCm() const { return Riders.empty() ? 0.0 : Riders[0].DistanceCm; }
	double LeaderSpeedMs() const { return Riders.empty() ? 0.0 : Riders[0].Speed; }
	double LeadInRemaining() const { return (Active() && bLeadInEnabled) ? std::max(0.0, 10.0 - Clock) : 0.0; }
	float PlayerDraft() const { return Line.Draft(); }          // 0..0.28 CdA reduction
	float PlayerPassOffsetCm() const { return Line.OffsetCm(); } // smooth lateral pass offset (cm)
	bool PlayerPassing() const { return Line.Passing(); }
	double PlayerSpeedLimit(double Speed, double Dt) const { return Line.SpeedLimit(Speed, Dt); }

	void Reset()
	{
		Riders.clear();
		GapM = 0.0;
		Line = {};
		Clock = 0.0;
		bLeadInEnabled = false;
	}

	void Init(const FPacerConfig& InCfg, double StartDistCm, double TrackLenCm, bool bClosed, double StartGrade,
	          bool bWithLeadIn = true, double Feel = 1.0, float PlayerLaneCm = 70.f)
	{
		Reset();
		Cfg = InCfg;
		bLeadInEnabled = bWithLeadIn;
		Cfg.TargetWkg = std::clamp(Cfg.TargetWkg, 1.0f, 4.5f);
		const int32_t Count = Cfg.Mode == 1 ? 1 : Cfg.Mode >= 2 ? 5 : 0;
		if (Count <= 0 || TrackLenCm <= 100.0)
		{
			return;
		}
		FRider Phys;
		Phys.MassKg = PacerMassKg + BikeMassKg;
		const double BaseW = static_cast<double>(Cfg.TargetWkg) * PacerMassKg;
		const double InitSpeed = std::max(SteadySpeedWithFloor(Phys, BaseW, StartGrade, Feel), 4.0);

		// Staggered formation on the player's line and outside it, leaving the passing line clear.
		static constexpr float OffsetsM[5] = {3.5f, 1.4f, 5.8f, -1.5f, 7.8f};
		static constexpr float OutCm[5] = {0.f, 26.f, 10.f, 30.f, 16.f};
		static constexpr int32_t Jerseys[5] = {0, 3, 5, 4, 6};
		// Midpoints of 5 equal bins in [60, 90] rpm (sorted: 63, 69, 75, 81, 87); leader at 81 rpm.
		static constexpr float BaseCadences[5] = {81.f, 63.f, 87.f, 69.f, 75.f};

		Riders.reserve(Count);
		for (int32_t I = 0; I < Count; ++I)
		{
			FPacerRider R;
			R.bLeader = (I == 0);
			R.PackOffsetM = I == 0 ? 0.f : (OffsetsM[I] - OffsetsM[0]);
			const float AheadM = I == 0 ? Cfg.LeadAheadM : OffsetsM[I];
			R.DistanceCm = WrapTrack(StartDistCm + static_cast<double>(AheadM) * 100.0, TrackLenCm, bClosed);
			R.Speed = InitSpeed;
			R.Watts = BaseW;
			R.BaseCadence = BaseCadences[I];
			R.Cadence = R.BaseCadence;
			R.CrankTurns = std::fmod(static_cast<float>(I) * 0.37f, 1.f);
			R.LaneHomeCm = I == 0 ? Cfg.LeadOutCm : OutCm[I];
			R.LaneCm = PlayerLaneCm + FPlayerLine::Outward(PlayerLaneCm) * R.LaneHomeCm;
			R.PhaseSeed = static_cast<float>(I) * 1.618f;
			R.JerseyIdx = Jerseys[I];
			Riders.push_back(R);
		}
		GapM = TrackDeltaM(Riders[0].DistanceCm, StartDistCm, TrackLenCm, bClosed);
	}

	template <typename GradeFn>
	void Step(double Dt, double TrackLenCm, bool bClosed, double PlayerDistCm, float PlayerLaneCm,
	          double PlayerWatts, GradeFn&& GradeAtCm, double Feel = 1.0) // Feel: anti-stall floor gate (<= 0.5)
	{
		if (Riders.empty() || Dt <= 0.0 || TrackLenCm <= 100.0)
		{
			return;
		}
		Clock += Dt;
		const double BaseW = static_cast<double>(Cfg.TargetWkg) * PacerMassKg;

		// 1. Update each rider's power, drafting, and forward speed.
		for (size_t I = 0; I < Riders.size(); ++I)
		{
			FPacerRider& R = Riders[I];
			const double Grade = std::clamp(static_cast<double>(GradeAtCm(R.DistanceCm)), -0.20, 0.25);

			// Dynamic pacing: +12% on climbs (>3%), -10% on descents (<-3%), smooth transition.
			double Dyn = 1.0;
			if (Cfg.bDynamic)
			{
				if (Grade > 0.02)
				{
					Dyn = 1.0 + std::min((Grade - 0.02) / 0.06, 1.0) * 0.14;
				}
				else if (Grade < -0.02)
				{
					Dyn = 1.0 - std::min((-Grade - 0.02) / 0.06, 1.0) * 0.12;
				}
			}

			double TargetW = BaseW * Dyn;
			if (!R.bLeader)
			{
				// Pack cohesion: smoothly hold PackOffsetM relative to the Lead Pacer + organic weave.
				const double WantDist = WrapTrack(Riders[0].DistanceCm + static_cast<double>(R.PackOffsetM) * 100.0,
				                                  TrackLenCm, bClosed);
				const double ErrM = TrackDeltaM(WantDist, R.DistanceCm, TrackLenCm, bClosed);
				const double SwayW = 8.0 * std::sin(Clock * 0.45 + R.PhaseSeed);
				TargetW += std::clamp(ErrM * 12.0, -45.0, 65.0) + SwayW;
				TargetW = std::max(TargetW, 60.0);
			}

			// AI-to-AI drafting so the pack naturally bunches together.
			// The lead pacer takes none: its speed is what its W/kg holds, so the player can beat it.
			double AiDraft = 0.0;
			for (size_t J = 0; !R.bLeader && J < Riders.size(); ++J)
			{
				if (J == I)
				{
					continue;
				}
				const double AheadM = TrackDeltaM(Riders[J].DistanceCm, R.DistanceCm, TrackLenCm, bClosed);
				const float LatCm = std::abs(Riders[J].LaneCm - R.LaneCm);
				if (AheadM > 0.8 && AheadM < 7.5 && LatCm < 90.f)
				{
					AiDraft = std::max(AiDraft, 0.22 * (1.0 - (AheadM - 0.8) / 6.7));
				}
			}

			FRider Phys;
			Phys.MassKg = PacerMassKg + BikeMassKg;
			Phys.CdA *= (1.0 - AiDraft);
			R.Watts = TargetW;
			R.Speed = StepWithFloor(Phys, R.Speed, R.Watts, Grade, Dt, Feel);
			R.DistanceCm = WrapTrack(R.DistanceCm + R.Speed * Dt * 100.0, TrackLenCm, bClosed);
			if (!bClosed && R.DistanceCm >= TrackLenCm - 1.0)
			{
				R.Speed = 0.0;
			}
			// Natural cadence responds slightly to grade and effort within [60, 90] rpm.
			R.Cadence = static_cast<float>(std::clamp(static_cast<double>(R.BaseCadence) - Grade * 120.0 +
			                                              (R.Watts - BaseW) * 0.05,
			                                          CadenceMinRpm, CadenceMaxRpm));
			R.CrankTurns = std::fmod(R.CrankTurns + static_cast<float>(Dt) * R.Cadence / 60.f, 1.f);
		}

		// 2. Smooth lateral passing & anti-overlap for every AI rider.
		const float ActualPlayerLaneCm = PlayerLaneCm + Line.OffsetCm();
		for (size_t I = 0; I < Riders.size(); ++I)
		{
			FPacerRider& R = Riders[I];
			const float OrganicCm = (R.bLeader ? 4.f : 12.f) * static_cast<float>(std::sin(Clock * 0.35 + R.PhaseSeed));
			// Sideways from here on is measured outward from the player's line, away from the passing
			// line, which no pacer moves into.
			const float Out = FPlayerLine::Outward(PlayerLaneCm);
			auto OutOf = [&](float LaneCm) { return Out * (LaneCm - PlayerLaneCm); };
			float WantOut = R.LaneHomeCm + OrganicCm;

			// The lead pacer holds its line; the others go round a rider they would ride into.
			for (size_t J = 0; !R.bLeader && J < Riders.size(); ++J)
			{
				const double AheadM = TrackDeltaM(Riders[J].DistanceCm, R.DistanceCm, TrackLenCm, bClosed);
				if (J != I && AheadM > 0.0 && AheadM < 1.9 && std::abs(OutOf(Riders[J].LaneCm) - WantOut) < 50.f)
				{
					WantOut = OutOf(Riders[J].LaneCm) + 55.f;
				}
			}
			// And out of the player's way when coming up on them. A pacer ahead holds its line: getting
			// round it is the player's job.
			const double PlayerAheadM = TrackDeltaM(PlayerDistCm, R.DistanceCm, TrackLenCm, bClosed);
			if (!R.bLeader && PlayerAheadM > -0.5 && PlayerAheadM < 4.5 &&
			    std::abs(OutOf(ActualPlayerLaneCm) - WantOut) < 60.f)
			{
				WantOut = OutOf(ActualPlayerLaneCm) + 65.f;
			}
			const float WantLane = PlayerLaneCm + Out * std::clamp(WantOut, std::min(-10.f, R.LaneHomeCm), 75.f);
			const float Alpha = static_cast<float>(1.0 - std::exp(-Dt * 2.4));
			R.LaneCm += (WantLane - R.LaneCm) * Alpha;
		}

		Line.Step(Riders, Riders[0].Watts, Dt, TrackLenCm, bClosed, PlayerDistCm, PlayerLaneCm, PlayerWatts);
		GapM = TrackDeltaM(Riders[0].DistanceCm, PlayerDistCm, TrackLenCm, bClosed);
	}

private:
	FPacerConfig Cfg;
	std::vector<FPacerRider> Riders;
	FPlayerLine Line;
	double GapM = 0.0;
	double Clock = 0.0;
	bool bLeadInEnabled = false;
};
} // namespace Veloverse
