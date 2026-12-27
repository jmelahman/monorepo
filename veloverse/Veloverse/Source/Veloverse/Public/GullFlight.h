// Coastal herring gull flight animation, scaling, LOD switching and pose throttling.
// Engine-free C++20 so tests/gull_flight_test.cpp runs without Unreal.
// Units: metres, centimetres where suffixed Cm, seconds, radians.
#pragma once

#include <algorithm>
#include <cmath>

namespace Veloverse::Gull
{
// Asset geometry from wildlife/GULL.md and Gull.json.
inline constexpr double NativeWingspanCm = 140.8;
inline constexpr double BodyPivotZCm = 20.4;

// Clip lengths at 24 Hz (skipping the duplicate endpoint on looping clips).
inline constexpr double ClipFps = 24.0;
inline constexpr double GlideSec = 96.0 / ClipFps;   // 4.0 s, loops
inline constexpr double FlapSec = 14.0 / ClipFps;    // 7/12 s, loops
inline constexpr double SettleSec = 28.0 / ClipFps;  // 7/6 s, one-shot (Flap(0) -> Glide(0))

// 3 beats of Flap (42 intervals) + 1 Settle (28 intervals) = 70 intervals.
// Played at 70/72 rate -> 1.8 s Flap + 1.2 s Settle = 3.0 s active, plus 2 Glide cycles = 8.0 s -> 11.0 s cycle.
inline constexpr double FlapRate = 70.0 / 72.0;
inline constexpr double FlapSpanSec = (3.0 * 14.0 / ClipFps) / FlapRate;   // 1.8 s
inline constexpr double SettleSpanSec = (28.0 / ClipFps) / FlapRate;       // 1.2 s
inline constexpr double ActiveSpanSec = FlapSpanSec + SettleSpanSec;       // 3.0 s
inline constexpr double GlideSpanSec = 2.0 * GlideSec;                     // 8.0 s
inline constexpr double CycleSec = ActiveSpanSec + GlideSpanSec;           // 11.0 s
inline constexpr double CrossfadeSec = 0.25;                               // Glide -> Flap crossfade

enum class EClip
{
	Glide = 0,
	Flap = 1,
	Settle = 2,
};

struct FAnimSample
{
	EClip Primary = EClip::Glide;
	double PrimaryTime = 0.0;
	EClip Secondary = EClip::Glide;
	double SecondaryTime = 0.0;
	double BlendAlpha = 0.0; // 0 = Primary only; (0, 1] = blend from Primary toward Secondary
	bool bFlapping = false;  // true during Flap, Settle or crossfade into Flap
};

struct FQuality
{
	int MaxGulls;          // how many of the 12 gulls fly at this tier
	double LodSwitchM;     // switch between LOD0 (1) and LOD1 (2) around this distance
	double LodHysteresisM; // half-width deadband to prevent popping/flickering
	double FullPoseM;      // pose every frame within this distance
	double MidPoseM;       // moderate pose rate up to this distance
	double FarPoseM;       // slower pose rate up to this distance, slowest beyond
	double CullM;          // hide & stop posing beyond this distance
};

inline double UniformScale(double WingspanCm) { return WingspanCm / NativeWingspanCm; }

inline double PivotOffsetZCm(double WingspanCm) { return BodyPivotZCm * UniformScale(WingspanCm); }

inline double WrapPositive(double Value, double Period)
{
	if (Period <= 0.0)
	{
		return 0.0;
	}
	double R = std::fmod(Value, Period);
	if (R < 0.0)
	{
		R += Period;
	}
	// Guard against tiny negative value rounding up to Period.
	return R >= Period ? 0.0 : R;
}

inline double SmoothStep01(double T)
{
	const double U = std::clamp(T, 0.0, 1.0);
	return U * U * (3.0 - 2.0 * U);
}

// Evaluate the 11 s coastal gull flight animation cycle at ClockSec + PhaseOffsetSec.
inline FAnimSample SampleCycle(double ClockSec, double PhaseOffsetSec)
{
	const double U = WrapPositive(ClockSec + PhaseOffsetSec, CycleSec);
	FAnimSample Out;
	if (U < FlapSpanSec)
	{
		Out.Primary = EClip::Flap;
		Out.PrimaryTime = WrapPositive(U * FlapRate, FlapSec);
		Out.bFlapping = true;
		return Out;
	}
	if (U < ActiveSpanSec)
	{
		// One-shot Settle: do not wrap, land cleanly at SettleSec == Glide(0).
		Out.Primary = EClip::Settle;
		Out.PrimaryTime = std::clamp((U - FlapSpanSec) * FlapRate, 0.0, SettleSec);
		Out.bFlapping = true;
		return Out;
	}
	Out.Primary = EClip::Glide;
	Out.PrimaryTime = WrapPositive(U - ActiveSpanSec, GlideSec);
	const double FadeStart = CycleSec - CrossfadeSec;
	if (U >= FadeStart && CrossfadeSec > 0.0)
	{
		const double Left = CycleSec - U;
		Out.Secondary = EClip::Flap;
		Out.SecondaryTime = WrapPositive(FlapSec - Left * FlapRate, FlapSec);
		Out.BlendAlpha = SmoothStep01((U - FadeStart) / CrossfadeSec);
		Out.bFlapping = true;
	}
	return Out;
}

// Scalability tiers: 0 Low, 1 Medium, 2 High, 3 Epic.
inline FQuality Quality(int Tier)
{
	static constexpr FQuality Table[] = {
	    {6, 40.0, 3.0, 30.0, 70.0, 130.0, 320.0},
	    {12, 55.0, 3.0, 45.0, 90.0, 150.0, 450.0},
	    {12, 65.0, 3.0, 55.0, 110.0, 180.0, 500.0},
	    {12, 75.0, 3.0, 65.0, 130.0, 210.0, 550.0},
	};
	return Table[std::clamp(Tier, 0, 3)];
}

// ForcedLOD value for UPoseableMeshComponent::SetForcedLOD: 1 = LOD0 (full), 2 = LOD1 (reduced).
inline int SelectForcedLod(double DistanceM, int CurrentForcedLod, const FQuality& Q)
{
	const double Threshold = Q.LodSwitchM + (CurrentForcedLod == 2 ? -Q.LodHysteresisM : Q.LodHysteresisM);
	return DistanceM > Threshold ? 2 : 1;
}

// Minimum seconds between skeletal pose evaluations (0.0 = every frame).
inline double PoseIntervalSec(double DistanceM, bool bFlapping, const FQuality& Q)
{
	if (DistanceM <= Q.FullPoseM)
	{
		return 0.0;
	}
	if (DistanceM <= Q.MidPoseM)
	{
		return bFlapping ? (1.0 / 24.0) : (1.0 / 12.0);
	}
	if (DistanceM <= Q.FarPoseM)
	{
		return bFlapping ? (1.0 / 12.0) : (1.0 / 6.0);
	}
	return bFlapping ? (1.0 / 6.0) : (1.0 / 4.0);
}

// Whether gull Index (0..11) should be visible and ticked.
inline bool ShouldShow(int Index, bool bPlacedInZone, double DistanceM, const FQuality& Q)
{
	return bPlacedInZone && Index >= 0 && Index < Q.MaxGulls && DistanceM <= Q.CullM;
}
} // namespace Veloverse::Gull
