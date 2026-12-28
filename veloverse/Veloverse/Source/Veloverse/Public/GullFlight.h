// Coastal herring gull flight animation, scaling, speed, placement, open-water low orbits,
// Chase-camera projection, LOD switching and pose throttling.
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

// Real Chase camera parameters from RidePawn.cpp (23.76 mm sensor / 20 mm lens, -2 deg tilt,
// 5.328 m back, 1.62 m aim height, 1920x1080).
inline constexpr double ChaseSensorMm = 23.76;
inline constexpr double ChaseFocalMm = 20.0;
inline constexpr double ChaseHalfTanH = ChaseSensorMm / (2.0 * ChaseFocalMm); // 0.594
inline constexpr double ChaseAspect = 16.0 / 9.0;
inline constexpr double ChasePitchDeg = -2.0;
inline constexpr double ChaseBackM = 5.328;
inline constexpr double ChaseAimM = 1.62;
inline constexpr double ChaseWidthPx = 1920.0;
inline constexpr double InFrameMinPx = 8.0;
inline constexpr double CloseMinPx = 25.0;

// Flight speed, altitude, and open-water bounds.
inline constexpr double MinSpeedMps = 9.0;
inline constexpr double MaxSpeedMps = 15.0;
inline constexpr double MinHighAltitudeM = 25.1; // >= 22.09 m above chase camera at -1.2 m thermal trough
inline constexpr double HighThermalAmpM = 1.2;
inline constexpr double LowThermalAmpM = 0.8;
inline constexpr double MaxCameraHeightM = 1.85; // chase camera height above road (~1.806 m)
inline constexpr double MinClosestDistM = 22.0;
inline constexpr double WaterMarginM = 8.0;    // extra open-water clearance outside a low orbit
inline constexpr double LowLaneClearM = 50.0;  // min center separation so low gulls stay spaced along the lane

// Smooth vertical climb/descent bounds so no visible gull ever pops in height.
inline constexpr double ClimbRateMps = 3.5;             // normal believable climb rate (3-4 m/s)
inline constexpr double UrgentClimbRateMps = 5.5;       // faster smooth climb if an obstacle/bend is close
inline constexpr double DescentRateMps = 2.5;           // gentle descent once clear
inline constexpr double ObstacleLookaheadFarSec = 5.0;  // 5.0 s * 3.5 m/s = 17.5 m (> 16.3 m low->high climb)
inline constexpr double ObstacleLookaheadMidSec = 3.0;
inline constexpr double ObstacleLookaheadNearSec = 1.5;
inline constexpr double CameraLookaheadSec = 5.0;       // predict tight bends early enough to climb smoothly
inline constexpr double CameraClearBufferM = 0.5;       // 22.5 m trigger leaves straight 22 m passes untouched

// Visibility & pop-in rules (matching RideCattle's MayAppear pattern).
inline constexpr double MinBehindAppearM = 60.0; // minimum distance when first appearing behind camera
inline constexpr double CullHysteresisM = 20.0;  // visible gull hides past CullM + CullHysteresisM
inline constexpr double RecentreLeadM = 6.0;     // recentred gull starts beyond CullM, inside hide limit
inline constexpr double BehindRecycleM = 65.0;   // recycle gull once well behind camera and >= 65 m away
inline constexpr double BehindRecycleDot = -0.25;
inline constexpr double ZoneEntryStaggerSec = 1.5;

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

struct FPoint3
{
	double X = 0.0;
	double Y = 0.0;
	double Z = 0.0;
};

struct FProjection
{
	bool bInFrame = false;
	double WidthPx = 0.0;
	double DistM = 0.0;
};

struct FOrbit
{
	FPoint2 Center;
	double RadiusM = 40.0;
	double AltitudeM = MinHighAltitudeM;
	double AngleRad = 0.0;
	double AngularSpeedRad = 0.25;
	bool bLow = false;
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

inline double ChaseFovDeg() { return 2.0 * std::atan(ChaseHalfTanH) * (180.0 / Pi); }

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

// About a third of the coastal flock flies low over open water (up to 4 of 12 on Medium, 2 of 6 on Low).
inline bool IsLowGull(int Index)
{
	const int Slot = ((Index % 3) + 3) % 3;
	return Slot == 0;
}

inline int MaxLowGulls(const FQuality& Q) { return std::max(1, Q.MaxGulls / 3); }

// True when the low over-water lane still has capacity below the ~1/3 flock target.
inline bool CanUseLowLane(int ActiveLowCount, const FQuality& Q)
{
	return ActiveLowCount < MaxLowGulls(Q);
}

// True when no other active low-lane orbit center is within ClearM of CandidateCenter.
template <typename TContainer>
inline bool IsLowLaneClear(FPoint2 CandidateCenter, const TContainer& ActiveLowCenters,
                           double ClearM = LowLaneClearM)
{
	const double ClearSq = ClearM * ClearM;
	for (const FPoint2& Other : ActiveLowCenters)
	{
		const double Dx = CandidateCenter.X - Other.X;
		const double Dy = CandidateCenter.Y - Other.Y;
		if (Dx * Dx + Dy * Dy < ClearSq)
		{
			return false;
		}
	}
	return true;
}

// Mix realistic adult herring gull wingspans (115, 133, 151 cm) across both low and high birds.
inline double WingspanCm(int Index)
{
	const int Positive = Index < 0 ? 0 : Index;
	const int Slot = (Positive + Positive / 3) % 3;
	return 115.0 + Slot * 18.0;
}

// Realistic coastal herring gull airspeed in [9, 15] m/s, varied per bird.
inline double FlightSpeedMps(int Index)
{
	const int Slot = ((Index % 5) + 5) % 5;
	return 9.8 + Slot * 1.15; // 9.8, 10.95, 12.1, 13.25, 14.4 m/s
}

inline double OrbitRadiusM(int Index, bool bLow = false)
{
	const int Positive = Index < 0 ? 0 : Index;
	if (bLow)
	{
		const int Slot = Positive % 4;
		return 18.0 + Slot * 2.5; // 18.0, 20.5, 23.0, 25.5 m
	}
	const int Slot = Positive % 4;
	return 34.0 + Slot * 7.0; // 34, 41, 48, 55 m
}

inline double OrbitAltitudeM(int Index, bool bLow = false)
{
	const int Positive = Index < 0 ? 0 : Index;
	if (bLow)
	{
		const int Slot = Positive % 4;
		return 8.8 + Slot * 1.6; // 8.8, 10.4, 12.0, 13.6 m above road (~11.8..16.6 m over harbour water)
	}
	const int Slot = Positive % 4;
	return MinHighAltitudeM + Slot * 1.6; // 25.1, 26.7, 28.3, 29.9 m (>= 22.09 m above chase camera)
}

inline double ThermalAmp(bool bLow) { return bLow ? LowThermalAmpM : HighThermalAmpM; }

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

// 2D position of an orbiting gull LeadSec seconds ahead along its circular orbit.
inline FPoint2 OrbitPointAt(const FOrbit& O, double LeadSec)
{
	const double A = O.AngleRad + O.AngularSpeedRad * LeadSec;
	return {O.Center.X + std::cos(A) * O.RadiusM, O.Center.Y + std::sin(A) * O.RadiusM};
}

// Staggered lookahead horizons along a low gull's orbit (far -> mid -> near, 1 trace per guard tick).
inline double ObstacleLookaheadSec(int Phase)
{
	static constexpr double Horizons[] = {ObstacleLookaheadFarSec, ObstacleLookaheadMidSec, ObstacleLookaheadNearSec};
	const int Slot = ((Phase % 3) + 3) % 3;
	return Horizons[Slot];
}

struct FClearanceTarget
{
	double FloorZM = 0.0;
	double TimeToBreachSec = 0.0;
	bool bNeeded = false;
};

// Predict whether the gull's orbit and moving camera will converge inside MinClosestDistM over
// CameraLookaheadSec, returning the height floor and lead time needed to climb smoothly clear.
inline FClearanceTarget PredictCameraClearance(const FOrbit& O, FPoint3 CamPosM, FPoint2 CamVelM, double CurrentZM)
{
	FClearanceTarget Out;
	const double ClearR = MinClosestDistM + CameraClearBufferM;
	const double ClearRSq = ClearR * ClearR;
	constexpr int Steps = 20;
	for (int K = 0; K <= Steps; ++K)
	{
		const double T = (CameraLookaheadSec * K) / Steps;
		const FPoint2 P = OrbitPointAt(O, T);
		const double Cx = CamPosM.X + CamVelM.X * T;
		const double Cy = CamPosM.Y + CamVelM.Y * T;
		const double Dx = P.X - Cx;
		const double Dy = P.Y - Cy;
		const double HorizSq = Dx * Dx + Dy * Dy;
		if (HorizSq < ClearRSq)
		{
			const double NeedZ = CamPosM.Z + std::sqrt(ClearRSq - HorizSq);
			if (NeedZ > CurrentZM)
			{
				if (!Out.bNeeded)
				{
					Out.bNeeded = true;
					Out.TimeToBreachSec = T;
					Out.FloorZM = NeedZ;
				}
				else if (NeedZ > Out.FloorZM)
				{
					Out.FloorZM = NeedZ;
				}
			}
		}
	}
	return Out;
}

// Pick a bounded climb rate (3.5..5.5 m/s) to reach TargetZM within TimeToClearSec without ever jumping.
inline double ChooseClimbRateMps(double CurrentZM, double TargetZM, double TimeToClearSec)
{
	const double NeedM = TargetZM - CurrentZM;
	if (NeedM <= 0.0)
	{
		return ClimbRateMps;
	}
	if (TimeToClearSec > 0.05)
	{
		return std::clamp(NeedM / TimeToClearSec, ClimbRateMps, UrgentClimbRateMps);
	}
	return UrgentClimbRateMps;
}

// Ease CurrentZM toward TargetZM within bounded upward and downward rates.
inline double StepAltitudeM(double CurrentZM, double TargetZM, double MaxUpMps, double MaxDownMps, double Dt)
{
	if (Dt <= 0.0)
	{
		return CurrentZM;
	}
	const double Delta = TargetZM - CurrentZM;
	if (Delta > 0.0)
	{
		return CurrentZM + std::min(Delta, std::max(MaxUpMps, 0.0) * Dt);
	}
	return CurrentZM - std::min(-Delta, std::max(MaxDownMps, 0.0) * Dt);
}

// Advance a visible gull's Z smoothly toward nominal altitude, any obstacle safe floor, and any
// predicted tight-bend camera clearance floor — never jumping in a single frame.
inline double AdvanceAltitudeM(double CurrentZM, double NominalZM, double SafeFloorZM, double SafeLeadSec,
                               const FOrbit& O, FPoint3 CamPosM, FPoint2 CamVelM, double Dt)
{
	double TargetZM = NominalZM;
	double ClimbMps = ClimbRateMps;
	if (O.bLow && SafeFloorZM > TargetZM)
	{
		TargetZM = SafeFloorZM;
		ClimbMps = std::max(ClimbMps, ChooseClimbRateMps(CurrentZM, SafeFloorZM, SafeLeadSec));
	}
	const FClearanceTarget CamClear = PredictCameraClearance(O, CamPosM, CamVelM, CurrentZM);
	if (CamClear.bNeeded && CamClear.FloorZM > TargetZM)
	{
		TargetZM = CamClear.FloorZM;
		ClimbMps = std::max(ClimbMps, ChooseClimbRateMps(CurrentZM, CamClear.FloorZM, CamClear.TimeToBreachSec));
	}
	return StepAltitudeM(CurrentZM, TargetZM, ClimbMps, DescentRateMps, Dt);
}

// 3D distance from RiderM (at Z = 0 relative to AltitudeM) to an orbiting gull.
inline double OrbitDistanceM(const FOrbit& O, FPoint2 RiderM, double ThermalM = 0.0)
{
	const FPoint2 P = OrbitPos2(O);
	return std::hypot(std::hypot(P.X - RiderM.X, P.Y - RiderM.Y), O.AltitudeM + ThermalM);
}

// Scalability tiers: 0 Low, 1 Medium, 2 High, 3 Epic.
// Closer CullM (~220..260 m) keeps gulls arriving as ~5 px specks while filling the coastal sky.
inline FQuality Quality(int Tier)
{
	static constexpr FQuality Table[] = {
	    {6, 40.0, 3.0, 30.0, 70.0, 120.0, 220.0},
	    {12, 55.0, 3.0, 45.0, 90.0, 140.0, 235.0},
	    {12, 65.0, 3.0, 55.0, 105.0, 160.0, 250.0},
	    {12, 75.0, 3.0, 65.0, 120.0, 175.0, 260.0},
	};
	return Table[std::clamp(Tier, 0, 3)];
}

// Project a gull of WingspanM into a camera with basis (CamFwd, CamRight, CamUp).
inline FProjection ProjectToCamera(FPoint3 TargetM, FPoint3 CamPosM, FPoint3 CamFwd, FPoint3 CamRight, FPoint3 CamUp,
                                   double HFovDeg, double Aspect, double ViewWidthPx, double WingspanM)
{
	const double Dx = TargetM.X - CamPosM.X;
	const double Dy = TargetM.Y - CamPosM.Y;
	const double Dz = TargetM.Z - CamPosM.Z;
	FProjection Out;
	Out.DistM = std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz);
	const double Fwd = Dx * CamFwd.X + Dy * CamFwd.Y + Dz * CamFwd.Z;
	if (Fwd <= 0.1)
	{
		return Out;
	}
	const double Right = Dx * CamRight.X + Dy * CamRight.Y + Dz * CamRight.Z;
	const double Up = Dx * CamUp.X + Dy * CamUp.Y + Dz * CamUp.Z;
	const double TanHalfH = std::tan(0.5 * HFovDeg * (Pi / 180.0));
	const double TanHalfV = TanHalfH / std::max(Aspect, 1e-3);
	Out.bInFrame = std::fabs(Right) <= Fwd * TanHalfH && std::fabs(Up) <= Fwd * TanHalfV;
	Out.WidthPx = (0.5 * ViewWidthPx / std::max(TanHalfH, 1e-6)) * WingspanM / Fwd;
	return Out;
}

// Project a gull relative to a flat-road rider using the real Chase camera FOV, pitch and offset.
inline FProjection ProjectToChaseFrame(FPoint3 GullM, FPoint2 RiderM, FPoint2 ForwardM, double WingspanM)
{
	const FPoint2 Fwd2 = Unit2(ForwardM);
	const FPoint2 Right2{-Fwd2.Y, Fwd2.X};
	const double PitchRad = ChasePitchDeg * (Pi / 180.0);
	const double CosP = std::cos(PitchRad);
	const double SinP = std::sin(PitchRad);
	const FPoint3 CamFwd{Fwd2.X * CosP, Fwd2.Y * CosP, SinP};
	const FPoint3 CamRight{Right2.X, Right2.Y, 0.0};
	const FPoint3 CamUp{-Fwd2.X * SinP, -Fwd2.Y * SinP, CosP};
	const FPoint3 CamPos{RiderM.X - CamFwd.X * ChaseBackM, RiderM.Y - CamFwd.Y * ChaseBackM,
	                     ChaseAimM - CamFwd.Z * ChaseBackM};
	return ProjectToCamera(GullM, CamPos, CamFwd, CamRight, CamUp, ChaseFovDeg(), ChaseAspect, ChaseWidthPx, WingspanM);
}

// Initial coastal flock at ride start (may place anywhere around the rider).
// Low gulls are offset onto the open-water side at ShoreOffsetM + RadiusM; high gulls spread ahead.
inline FOrbit InitialOrbit(int Index, FPoint2 RiderM, FPoint2 ForwardM, const FQuality& Q, bool bLow = false,
                           double WaterSide = -1.0, double ShoreOffsetM = 22.0)
{
	const FPoint2 Fwd = Unit2(ForwardM);
	const FPoint2 Right{-Fwd.Y, Fwd.X};
	const double BaseYaw = std::atan2(Fwd.Y, Fwd.X);
	const double SideSign = WaterSide >= 0.0 ? 1.0 : -1.0;

	FOrbit O;
	O.bLow = bLow;
	O.RadiusM = OrbitRadiusM(Index, bLow);
	O.AltitudeM = OrbitAltitudeM(Index, bLow);
	O.AngularSpeedRad = AngularSpeedRad(Index, O.RadiusM);
	if (bLow)
	{
		const int Slot = (Index < 0 ? 0 : Index / 3) % 4;
		const double AheadM = 38.0 + Slot * 54.0; // 38, 92, 146, 200 m ahead (spaced across open water)
		const double SideM = SideSign * (O.RadiusM + std::max(ShoreOffsetM, MinClosestDistM));
		O.Center = {RiderM.X + Fwd.X * AheadM + Right.X * SideM, RiderM.Y + Fwd.Y * AheadM + Right.Y * SideM};
		const double ShorewardYaw = BaseYaw + (SideSign > 0.0 ? -0.5 * Pi : 0.5 * Pi);
		O.AngleRad = ShorewardYaw + (Slot - 1.5) * 0.45;
		return O;
	}
	const double SpanM = std::max(40.0, Q.CullM - 95.0);
	const double AheadM = 65.0 + (static_cast<double>(Index) / 11.0) * SpanM;
	const double LatU = WrapPositive(Index * 0.61803398875 + 0.25, 1.0) * 2.0 - 1.0;
	const double SideM = LatU * 65.0;
	O.Center = {RiderM.X + Fwd.X * AheadM + Right.X * SideM, RiderM.Y + Fwd.Y * AheadM + Right.Y * SideM};
	O.AngleRad = static_cast<double>(Index) * 1.37;
	return O;
}

// Place a hidden gull ahead of the rider so its first position is strictly beyond CullM
// (at CullM + RecentreLeadM) and its orbit immediately curves inward toward the rider.
inline FOrbit RecentreOrbit(int Index, int Generation, FPoint2 RiderM, FPoint2 ForwardM, const FQuality& Q,
                            bool bLow = false, double WaterSide = -1.0, double ShoreOffsetM = 22.0)
{
	const FPoint2 Fwd = Unit2(ForwardM);
	const FPoint2 Right{-Fwd.Y, Fwd.X};
	const double BaseYaw = std::atan2(Fwd.Y, Fwd.X);
	const double SideSign = WaterSide >= 0.0 ? 1.0 : -1.0;
	const double TargetDistM = Q.CullM + RecentreLeadM;

	if (bLow)
	{
		FOrbit O;
		O.bLow = true;
		O.RadiusM = OrbitRadiusM(Index, true);
		O.AltitudeM = OrbitAltitudeM(Index, true);
		const double HorizM = std::sqrt(std::max(1.0, TargetDistM * TargetDistM - O.AltitudeM * O.AltitudeM));
		const double CenterDistM = HorizM - O.RadiusM;
		const double SideM = SideSign * (O.RadiusM + std::max(ShoreOffsetM, MinClosestDistM));
		if (std::fabs(SideM) < CenterDistM - 10.0)
		{
			const double AheadM = std::sqrt(CenterDistM * CenterDistM - SideM * SideM);
			O.Center = {RiderM.X + Fwd.X * AheadM + Right.X * SideM, RiderM.Y + Fwd.Y * AheadM + Right.Y * SideM};
			// Point outward along Rider -> Center so initial distance is exactly TargetDistM and
			// both clockwise and counter-clockwise turns curve strictly inward on the next tick.
			O.AngleRad = std::atan2(O.Center.Y - RiderM.Y, O.Center.X - RiderM.X);
			O.AngularSpeedRad = AngularSpeedRad(Index, O.RadiusM);
			return O;
		}
	}

	const double U = WrapPositive(Index * 0.61803398875 + Generation * 0.38196601125 + 0.13, 1.0);
	const double Bear = (U * 2.0 - 1.0) * 0.32; // +-18.3 deg ahead of travel direction
	const double Az = BaseYaw + Bear;
	const double DirX = std::cos(Az);
	const double DirY = std::sin(Az);

	FOrbit O;
	O.bLow = false;
	O.RadiusM = OrbitRadiusM(Index, false);
	O.AltitudeM = OrbitAltitudeM(Index, false);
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

// Recycle gulls that have passed well behind the camera so the flock stays in the coastal sky ahead.
inline bool ShouldRecycleBehind(double DistanceM, double Ahead)
{
	return Ahead < BehindRecycleDot && DistanceM >= BehindRecycleM;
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
