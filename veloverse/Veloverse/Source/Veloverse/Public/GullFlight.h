// Coastal herring gull flight animation, scaling, speed, placement, LOD switching and pose throttling.
// Engine-free C++20 so tests/gull_flight_test.cpp runs without Unreal.
// Units: metres, centimetres where suffixed Cm, seconds, radians.
#pragma once

#include <algorithm>
#include <cmath>

namespace Veloverse::Gull
{
inline constexpr double Pi = 3.14159265358979323846;
inline constexpr double TwoPi = 2.0 * Pi;

// Asset geometry from wildlife/GULL.md and Gull.json.
inline constexpr double NativeWingspanCm = 140.8;
inline constexpr double BodyPivotZCm = 20.4;

// Flight speed and altitude bounds.
inline constexpr double MinSpeedMps = 9.0;
inline constexpr double MaxSpeedMps = 15.0;
inline constexpr double MinAltitudeM = 26.5;   // >= 22 m above chase camera even at -2.2 m thermal trough
inline constexpr double ThermalAmpM = 2.2;     // vertical thermal sway amplitude
inline constexpr double MaxCameraHeightM = 2.0; // chase camera height above rider road level
inline constexpr double MinClosestDistM = 22.0;

// Visibility & pop-in rules (matching RideCattle's MayAppear pattern).
inline constexpr double MinBehindAppearM = 60.0; // minimum distance when first appearing behind camera
inline constexpr double CullHysteresisM = 25.0;  // visible gull hides past CullM + CullHysteresisM
inline constexpr double RecentreLeadM = 8.0;     // recentred gull starts beyond CullM, inside hide limit
inline constexpr double ZoneEntryStaggerSec = 2.0;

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

struct FPoint2
{
	double X = 0.0;
	double Y = 0.0;
};

struct FOrbit
{
	FPoint2 Center;
	double RadiusM = 85.0;
	double AltitudeM = MinAltitudeM;
	double AngleRad = 0.0;
	double AngularSpeedRad = 0.12;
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
	double CullM;          // cull boundary; new gulls may first appear beyond this distance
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
	return R >= Period ? 0.0 : R;
}

inline double SmoothStep01(double T)
{
	const double U = std::clamp(T, 0.0, 1.0);
	return U * U * (3.0 - 2.0 * U);
}

inline FPoint2 Unit2(FPoint2 V)
{
	const double Len = std::hypot(V.X, V.Y);
	return Len > 1e-6 ? FPoint2{V.X / Len, V.Y / Len} : FPoint2{1.0, 0.0};
}

// Realistic coastal herring gull airspeed in [9, 15] m/s, varied per bird.
inline double FlightSpeedMps(int Index)
{
	const int Slot = ((Index % 5) + 5) % 5;
	return 9.8 + Slot * 1.15; // 9.8, 10.95, 12.1, 13.25, 14.4 m/s
}

inline double OrbitRadiusM(int Index)
{
	const int Slot = ((Index % 4) + 4) % 4;
	return 55.0 + Slot * 18.0; // 55, 73, 91, 109 m
}

inline double OrbitAltitudeM(int Index)
{
	const int Slot = ((Index % 6) + 6) % 6;
	return MinAltitudeM + Slot * 4.0; // 26.5 .. 46.5 m (>= 22.3 m above chase camera)
}

// Derive angular speed from realistic gull airspeed and orbit radius.
inline double AngularSpeedRad(int Index, double RadiusM)
{
	const double Dir = (Index % 2 == 0) ? 1.0 : -1.0;
	return Dir * FlightSpeedMps(Index) / std::max(RadiusM, 1.0);
}

// 2D position of an orbiting gull at its current AngleRad.
inline FPoint2 OrbitPos2(const FOrbit& O)
{
	return {O.Center.X + std::cos(O.AngleRad) * O.RadiusM, O.Center.Y + std::sin(O.AngleRad) * O.RadiusM};
}

// 3D distance from RiderM (at Z = 0 relative to AltitudeM) to an orbiting gull.
inline double OrbitDistanceM(const FOrbit& O, FPoint2 RiderM, double ThermalM = 0.0)
{
	const FPoint2 P = OrbitPos2(O);
	return std::hypot(std::hypot(P.X - RiderM.X, P.Y - RiderM.Y), O.AltitudeM + ThermalM);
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

// Initial coastal flock at ride start (may place anywhere around the rider).
// Spread along a forward coastal corridor so gulls already soar across the rider's sky at t=0.
inline FOrbit InitialOrbit(int Index, FPoint2 RiderM, FPoint2 ForwardM)
{
	const FPoint2 Fwd = Unit2(ForwardM);
	const FPoint2 Right{-Fwd.Y, Fwd.X};
	const double AheadM = 60.0 + (static_cast<double>(Index) / 11.0) * 320.0; // 60 .. 380 m ahead
	const double LatU = WrapPositive(Index * 0.61803398875 + 0.25, 1.0) * 2.0 - 1.0;
	const double SideM = LatU * 120.0; // -120 .. +120 m across the coast
	FOrbit O;
	O.RadiusM = OrbitRadiusM(Index);
	O.AltitudeM = OrbitAltitudeM(Index);
	O.Center = {RiderM.X + Fwd.X * AheadM + Right.X * SideM, RiderM.Y + Fwd.Y * AheadM + Right.Y * SideM};
	O.AngleRad = static_cast<double>(Index) * 1.37;
	O.AngularSpeedRad = AngularSpeedRad(Index, O.RadiusM);
	return O;
}

// Place a hidden gull ahead of the rider so its first position is strictly beyond CullM
// (at CullM + RecentreLeadM) and its orbit curves inward across the coastal sky ahead.
inline FOrbit RecentreOrbit(int Index, int Generation, FPoint2 RiderM, FPoint2 ForwardM, const FQuality& Q)
{
	const FPoint2 Fwd = Unit2(ForwardM);
	const double BaseYaw = std::atan2(Fwd.Y, Fwd.X);
	const double U = WrapPositive(Index * 0.61803398875 + Generation * 0.38196601125 + 0.13, 1.0);
	const double Bear = (U * 2.0 - 1.0) * 0.45; // +-25.8 deg ahead of travel direction
	const double Az = BaseYaw + Bear;
	const double DirX = std::cos(Az);
	const double DirY = std::sin(Az);

	FOrbit O;
	O.RadiusM = OrbitRadiusM(Index);
	O.AltitudeM = OrbitAltitudeM(Index);
	const double TargetDistM = Q.CullM + RecentreLeadM;
	const double HorizM = std::sqrt(std::max(1.0, TargetDistM * TargetDistM - O.AltitudeM * O.AltitudeM));
	const double CenterDistM = HorizM - O.RadiusM;
	O.Center = {RiderM.X + DirX * CenterDistM, RiderM.Y + DirY * CenterDistM};
	O.AngleRad = Az;
	O.AngularSpeedRad = AngularSpeedRad(Index, O.RadiusM);
	return O;
}

// A gull after ride start may only first appear beyond the cull distance, or outside the camera's
// view (Ahead <= 0) and at least 60 m away.
inline bool MayAppear(double DistanceM, double Ahead, const FQuality& Q)
{
	return DistanceM >= Q.CullM || (Ahead <= 0.0 && DistanceM >= MinBehindAppearM);
}

inline double HideDistanceM(const FQuality& Q) { return Q.CullM + CullHysteresisM; }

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

// Whether gull Index (0..11) is within the active cap and hide boundary.
inline bool ShouldShow(int Index, bool bPlacedInZone, double DistanceM, const FQuality& Q)
{
	return bPlacedInZone && Index >= 0 && Index < Q.MaxGulls && DistanceM <= HideDistanceM(Q);
}
} // namespace Veloverse::Gull
