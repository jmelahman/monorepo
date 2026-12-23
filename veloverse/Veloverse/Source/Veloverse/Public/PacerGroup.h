// RoboPacer & pack simulation: a lead pacer holding a target W/kg (steady or dynamic on climbs/descents)
// plus optional companion riders with smooth lateral passing and aerodynamic drafting.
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
};

struct FPacerRider
{
	bool bLeader = false;
	double DistanceCm = 0.0;
	double Speed = 0.0;       // m/s
	double Watts = 150.0;
	float Cadence = 85.f;
	float PedalPhase = 0.f;   // seconds, drives leg animation
	float LaneHomeCm = 70.f;  // preferred lateral offset from road centreline (cm, +right)
	float LaneCm = 70.f;      // current smoothed lateral offset (cm)
	float PackOffsetM = 0.f;  // target offset relative to leader (m)
	float PhaseSeed = 0.f;
	int32_t JerseyIdx = 0;
};

class FPacerGroup
{
public:
	static constexpr double PacerMassKg = 75.0; // reference rider mass for W/kg
	static constexpr double BikeMassKg = 9.0;

	bool Active() const { return !Riders.empty(); }
	const std::vector<FPacerRider>& All() const { return Riders; }
	const FPacerConfig& Config() const { return Cfg; }
	double LeaderGapM() const { return GapM; } // >0: leader ahead of player; <0: player ahead
	double LeaderDistCm() const { return Riders.empty() ? 0.0 : Riders[0].DistanceCm; }
	double LeaderSpeedMs() const { return Riders.empty() ? 0.0 : Riders[0].Speed; }
	double LeadInRemaining() const { return (Active() && bLeadInEnabled) ? std::max(0.0, 10.0 - Clock) : 0.0; }
	float PlayerDraft() const { return DraftFactor; }           // 0..0.28 CdA reduction
	float PlayerPassOffsetCm() const { return PassOffsetCm; }   // smooth lateral pass offset (cm)

	void Reset()
	{
		Riders.clear();
		GapM = 0.0;
		DraftFactor = 0.f;
		PassOffsetCm = 0.f;
		PassVelCm = 0.f;
		Clock = 0.0;
		bLeadInEnabled = false;
	}

	void Init(const FPacerConfig& InCfg, double StartDistCm, double TrackLenCm, bool bClosed, double StartGrade,
	          bool bWithLeadIn = true, double Feel = 1.0)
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
		const double InitSpeed = std::max(SteadyFeltSpeed(Phys, BaseW, StartGrade, Feel), 4.0);

		// Staggered echelon formation on the right side (25..75 cm), keeping the -15 cm passing lane clear.
		static constexpr float OffsetsM[5] = {3.5f, 1.4f, 5.8f, -1.5f, 7.8f};
		static constexpr float LanesCm[5] = {65.f, 28.f, 75.f, 34.f, 52.f};
		static constexpr int32_t Jerseys[5] = {0, 3, 5, 4, 6};

		Riders.reserve(Count);
		for (int32_t I = 0; I < Count; ++I)
		{
			FPacerRider R;
			R.bLeader = (I == 0);
			R.PackOffsetM = I == 0 ? 0.f : (OffsetsM[I] - OffsetsM[0]);
			R.DistanceCm = Wrap(StartDistCm + static_cast<double>(OffsetsM[I]) * 100.0, TrackLenCm, bClosed);
			R.Speed = InitSpeed;
			R.Watts = BaseW;
			R.Cadence = 84.f + static_cast<float>((I * 3) % 9);
			R.PedalPhase = static_cast<float>(I) * 0.37f;
			R.LaneHomeCm = LanesCm[I];
			R.LaneCm = LanesCm[I];
			R.PhaseSeed = static_cast<float>(I) * 1.618f;
			R.JerseyIdx = Jerseys[I];
			Riders.push_back(R);
		}
		GapM = SignedDeltaM(Riders[0].DistanceCm, StartDistCm, TrackLenCm, bClosed);
	}

	template <typename GradeFn>
	void Step(double Dt, double TrackLenCm, bool bClosed, double PlayerDistCm, float PlayerLaneCm, double PlayerSpeed,
	          GradeFn&& GradeAtCm, double Feel = 1.0) // Feel: the player's Climb difficulty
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
				const double WantDist = Wrap(Riders[0].DistanceCm + static_cast<double>(R.PackOffsetM) * 100.0,
				                             TrackLenCm, bClosed);
				const double ErrM = SignedDeltaM(WantDist, R.DistanceCm, TrackLenCm, bClosed);
				const double SwayW = 8.0 * std::sin(Clock * 0.45 + R.PhaseSeed);
				TargetW += std::clamp(ErrM * 12.0, -45.0, 65.0) + SwayW;
				TargetW = std::max(TargetW, 60.0);
			}

			// AI-to-AI drafting so the pack naturally bunches together.
			double AiDraft = 0.0;
			for (size_t J = 0; J < Riders.size(); ++J)
			{
				if (J == I)
				{
					continue;
				}
				const double AheadM = SignedDeltaM(Riders[J].DistanceCm, R.DistanceCm, TrackLenCm, bClosed);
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
			R.Speed = StepFelt(Phys, R.Speed, R.Watts, Grade, Dt, Feel);
			R.DistanceCm = Wrap(R.DistanceCm + R.Speed * Dt * 100.0, TrackLenCm, bClosed);
			if (!bClosed && R.DistanceCm >= TrackLenCm - 1.0)
			{
				R.Speed = 0.0;
			}
			// Natural cadence responds slightly to grade and effort.
			R.Cadence = static_cast<float>(std::clamp(88.0 - Grade * 120.0 + (R.Watts - BaseW) * 0.05, 68.0, 98.0));
			R.PedalPhase += static_cast<float>(Dt) * (R.Cadence / 85.f);
		}

		// 2. Smooth lateral passing & anti-overlap for every AI rider.
		for (size_t I = 0; I < Riders.size(); ++I)
		{
			FPacerRider& R = Riders[I];
			const float OrganicCm = 12.f * static_cast<float>(std::sin(Clock * 0.35 + R.PhaseSeed));
			float WantLane = R.LaneHomeCm + OrganicCm;

			// Pass slower AI riders ahead in the same line.
			for (size_t J = 0; J < Riders.size(); ++J)
			{
				if (J == I)
				{
					continue;
				}
				const double AheadM = SignedDeltaM(Riders[J].DistanceCm, R.DistanceCm, TrackLenCm, bClosed);
				if (AheadM > -1.2 && AheadM < 4.0 && std::abs(Riders[J].LaneCm - WantLane) < 68.f)
				{
					WantLane = (Riders[J].LaneCm > 20.f) ? Riders[J].LaneCm - 80.f : Riders[J].LaneCm + 80.f;
				}
			}
			// Keep clear of the player's bike too.
			const double PlayerAheadM = SignedDeltaM(PlayerDistCm, R.DistanceCm, TrackLenCm, bClosed);
			if (PlayerAheadM > -1.8 && PlayerAheadM < 4.5 && std::abs(PlayerLaneCm - WantLane) < 78.f)
			{
				WantLane = (PlayerLaneCm > 15.f) ? PlayerLaneCm - 85.f : PlayerLaneCm + 85.f;
			}
			WantLane = std::clamp(WantLane, -110.f, 105.f);
			const float Alpha = static_cast<float>(1.0 - std::exp(-Dt * 2.4));
			R.LaneCm += (WantLane - R.LaneCm) * Alpha;
		}

		// 3. Player drafting & smooth lateral pass offset when overtaking a pacer.
		// Evaluate LatCm against the UNSHIFTED PlayerBaseLaneCm so shifting to pass never
		// feeds back into bOvertaking (preventing lateral oscillation/weaving).
		double BestDraft = 0.0;
		float WantPassCm = 0.f;
		const float PassDir = (PlayerLaneCm >= 0.f) ? -1.f : 1.f;
		const float ActualPlayerLaneCm = PlayerLaneCm + PassOffsetCm;
		for (const FPacerRider& R : Riders)
		{
			const double AheadM = SignedDeltaM(R.DistanceCm, PlayerDistCm, TrackLenCm, bClosed);
			const float DraftLatCm = std::abs(R.LaneCm - ActualPlayerLaneCm);
			if (AheadM > 0.8 && AheadM < 8.5 && DraftLatCm < 95.f)
			{
				const double Prox = 1.0 - (AheadM - 0.8) / 7.7;
				const double Align = 1.0 - static_cast<double>(DraftLatCm) / 95.0;
				BestDraft = std::max(BestDraft, 0.28 * Prox * (0.5 + 0.5 * Align));
			}
			// Smooth bell-shaped passing envelope: begin gliding out 9 m before a slower pacer,
			// hold full clearance beside them, and ease back once 3.5 m clear ahead.
			const float BaseLatCm = std::abs(R.LaneCm - PlayerLaneCm);
			const bool bOvertaking = (AheadM > -3.5 && AheadM < 9.0 && BaseLatCm < 82.f) &&
			                         (PlayerSpeed > R.Speed + 0.15 || (AheadM > -3.5 && AheadM < 2.2));
			if (bOvertaking)
			{
				auto Smooth = [](double E0, double E1, double X)
				{
					const double T = std::clamp((X - E0) / (E1 - E0), 0.0, 1.0);
					return T * T * (3.0 - 2.0 * T);
				};
				const double InW = 1.0 - Smooth(2.2, 9.0, AheadM);
				const double OutW = Smooth(-3.5, -0.5, AheadM);
				const double Env = std::min(InW, OutW);
				const float Target = static_cast<float>(PassDir * 85.0 * Env);
				if (std::abs(Target) > std::abs(WantPassCm))
				{
					WantPassCm = Target;
				}
			}
		}
		const float DraftAlpha = static_cast<float>(1.0 - std::exp(-Dt * 3.0));
		DraftFactor += (static_cast<float>(BestDraft) - DraftFactor) * DraftAlpha;
		// Critically damped spring + 65 cm/s lateral speed cap so lane changes have zero jerk.
		constexpr float Omega = 2.6f;
		const float Disp = PassOffsetCm - WantPassCm;
		const float Accel = -(Omega * Omega) * Disp - 2.f * Omega * PassVelCm;
		PassVelCm = std::clamp(PassVelCm + Accel * static_cast<float>(Dt), -65.f, 65.f);
		PassOffsetCm = std::clamp(PassOffsetCm + PassVelCm * static_cast<float>(Dt), -90.f, 90.f);
		GapM = SignedDeltaM(Riders[0].DistanceCm, PlayerDistCm, TrackLenCm, bClosed);
	}

	static double Wrap(double DistCm, double LenCm, bool bClosed)
	{
		if (bClosed)
		{
			const double R = std::fmod(DistCm, LenCm);
			return R < 0.0 ? R + LenCm : R;
		}
		return std::clamp(DistCm, 0.0, LenCm);
	}

	static double SignedDeltaM(double A_Cm, double B_Cm, double LenCm, bool bClosed)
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

private:
	FPacerConfig Cfg;
	std::vector<FPacerRider> Riders;
	double GapM = 0.0;
	float DraftFactor = 0.f;
	float PassOffsetCm = 0.f;
	float PassVelCm = 0.f;
	double Clock = 0.0;
	bool bLeadInEnabled = false;
};
} // namespace Veloverse
