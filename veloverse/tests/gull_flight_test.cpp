// Engine-free checks for coastal gull flight scaling, speed, low over-water orbits, MayAppear,
// Chase-camera visibility over a 5 km coast ride, animation cycle, LOD hysteresis and pose throttling.
#include "GullFlight.h"

#include <cassert>
#include <cmath>
#include <iomanip>
#include <iostream>
#include <vector>

using namespace Veloverse::Gull;

namespace
{
bool Near(double A, double B, double Tol = 1e-6) { return std::fabs(A - B) <= Tol; }

struct FCoastRideStats
{
	double Share3At8Px = 0.0;
	double Share1At25Px = 0.0;
	double Share3WithinCull = 0.0;
	double MinCamDistM = 1e9;
	double MaxWidthPx = 0.0;
	double AvgInFrame = 0.0;
	double AvgLow = 0.0;
	int MaxLowSeen = 0;
	double MaxStepRatio = 0.0; // max visible single-frame 3D step / ((Airspeed + UrgentClimbRateMps) * Dt)
};

FCoastRideStats SimulateCoastRide(int Tier, bool bHasOpenWater, double ShoreOffsetM, bool bMidRideEntry,
                                  bool bIntermittentHeadlands = false, bool bSuddenObstacle = false,
                                  bool bTightBends = false)
{
	const FQuality Q = Quality(Tier);
	constexpr double WaterSide = -1.0;
	struct FSimGull
	{
		FOrbit Orbit;
		bool bPlaced = false;
		bool bVisible = false;
		int Gen = 0;
		double Wait = 0.0;
		double CurrentZM = 0.0;
		double SafeFloorZM = 0.0;
		double SafeLeadSec = ObstacleLookaheadFarSec;
		double LowCheckWait = 0.0;
		int LookaheadPhase = 0;
		bool bHasPrevPos = false;
		FPoint3 PrevPos;
	};
	std::vector<FSimGull> Flock(Q.MaxGulls);

	auto RoadPose = [&](double DistM, FPoint2& OutPos, FPoint2& OutFwd)
	{
		if (!bTightBends)
		{
			OutPos = {DistM, 0.0};
			OutFwd = {1.0, 0.0};
			return;
		}
		// S-curve coastal road with tight bends (radius ~28 m at peak curvature) over 5 km.
		const double K = 2.0 * Pi / 320.0;
		const double Amp = 28.0;
		const double Y = Amp * std::sin(K * DistM);
		const double Dy = Amp * K * std::cos(K * DistM);
		OutPos = {DistM, Y};
		OutFwd = Unit2({1.0, Dy});
	};

	auto IsOpenWaterAt = [&](FPoint2 Center) -> bool
	{
		if (!bHasOpenWater)
		{
			return false;
		}
		if (!bIntermittentHeadlands)
		{
			return true;
		}
		// Headland blocks open water for 200 m out of every 700 m along the coast.
		return std::fmod(std::fabs(Center.X), 700.0) < 500.0;
	};

	auto ActiveLowCenters = [&](int SkipIdx)
	{
		std::vector<FPoint2> Out;
		for (int J = 0; J < Q.MaxGulls; ++J)
		{
			if (J != SkipIdx && Flock[J].bPlaced && Flock[J].Orbit.bLow && Flock[J].SafeFloorZM < 20.0)
			{
				Out.push_back(Flock[J].Orbit.Center);
			}
		}
		return Out;
	};

	auto InitGullState = [&](FSimGull& G, int Idx, double T)
	{
		G.SafeFloorZM = 0.0;
		G.SafeLeadSec = ObstacleLookaheadFarSec;
		G.LowCheckWait = 0.20 + (Idx % 4) * 0.07;
		G.LookaheadPhase = Idx % 3;
		const double Thermal = ThermalAmp(G.Orbit.bLow) * std::sin(T * 0.25 + Idx * 0.9);
		G.CurrentZM = G.Orbit.AltitudeM + Thermal;
		G.bHasPrevPos = false;
	};

	auto PlaceOrbit = [&](int Idx, bool bInitial, FPoint2 Rider, FPoint2 Fwd, double T)
	{
		const std::vector<FPoint2> LowCenters = ActiveLowCenters(Idx);
		const bool bTryLow = CanUseLowLane(static_cast<int>(LowCenters.size()), Q) && (!bInitial || IsLowGull(Idx));
		const int Gen = bInitial ? 0 : Flock[Idx].Gen++;
		if (bTryLow)
		{
			const FOrbit Cand = bInitial ? InitialOrbit(Idx, Rider, Fwd, Q, true, WaterSide, ShoreOffsetM)
			                             : RecentreOrbit(Idx, Gen, Rider, Fwd, Q, true, WaterSide, ShoreOffsetM);
			const double ClearM = bInitial ? 45.0 : LowLaneClearM;
			if (Cand.bLow && IsLowLaneClear(Cand.Center, LowCenters, ClearM) && IsOpenWaterAt(Cand.Center))
			{
				Flock[Idx].Orbit = Cand;
				InitGullState(Flock[Idx], Idx, T);
				return;
			}
		}
		Flock[Idx].Orbit =
		    bInitial ? InitialOrbit(Idx, Rider, Fwd, Q, false) : RecentreOrbit(Idx, Gen, Rider, Fwd, Q, false);
		InitGullState(Flock[Idx], Idx, T);
	};

	FPoint2 StartPos, StartFwd;
	RoadPose(0.0, StartPos, StartFwd);
	for (int I = 0; I < Q.MaxGulls; ++I)
	{
		if (bMidRideEntry)
		{
			Flock[I].Wait = I * ZoneEntryStaggerSec;
		}
		else
		{
			PlaceOrbit(I, true, StartPos, StartFwd, 0.0);
			Flock[I].bPlaced = true;
			Flock[I].bVisible = true;
		}
	}

	constexpr double Dt = 0.1; // 10 Hz over 500 s = 5000 m (fine enough to catch single-frame height jumps)
	constexpr int Steps = 5000;
	int Steps3At8 = 0;
	int Steps1At25 = 0;
	int Steps3Cull = 0;
	double SumInFrame = 0.0;
	double SumLow = 0.0;
	FCoastRideStats Stats;
	FPoint2 PrevCam2{StartPos.X - StartFwd.X * ChaseBackM, StartPos.Y - StartFwd.Y * ChaseBackM};

	for (int Step = 1; Step <= Steps; ++Step)
	{
		const double T = Step * Dt;
		FPoint2 Rider, Fwd;
		RoadPose(10.0 * T, Rider, Fwd);
		const FPoint3 CamPos{Rider.X - Fwd.X * ChaseBackM, Rider.Y - Fwd.Y * ChaseBackM, ChaseAimM + 0.186};
		const FPoint2 CamVel{(CamPos.X - PrevCam2.X) / Dt, (CamPos.Y - PrevCam2.Y) / Dt};
		PrevCam2 = {CamPos.X, CamPos.Y};

		int InFrame8 = 0;
		int InFrame25 = 0;
		int WithinCull = 0;
		int InFrameAny = 0;
		int LowNow = 0;
		for (int I = 0; I < Q.MaxGulls; ++I)
		{
			FSimGull& G = Flock[I];
			if (!G.bPlaced)
			{
				G.Wait -= Dt;
				if (G.Wait > 0.0)
				{
					continue;
				}
				PlaceOrbit(I, false, Rider, Fwd, T);
				G.bPlaced = true;
			}
			G.Orbit.AngleRad += G.Orbit.AngularSpeedRad * Dt;
			const double Thermal = ThermalAmp(G.Orbit.bLow) * std::sin(T * 0.25 + I * 0.9);
			const double NominalZ = G.Orbit.AltitudeM + Thermal;
			if (G.bVisible)
			{
				G.CurrentZM = AdvanceAltitudeM(G.CurrentZM, NominalZ, G.SafeFloorZM, G.SafeLeadSec, G.Orbit, CamPos,
				                               CamVel, Dt);
				if (G.Orbit.bLow && G.SafeFloorZM > NominalZ && G.CurrentZM < G.SafeFloorZM)
				{
					G.SafeLeadSec = std::max(0.0, G.SafeLeadSec - Dt);
				}
			}
			else
			{
				G.CurrentZM = NominalZ;
			}
			FPoint2 P = OrbitPos2(G.Orbit);
			double D = std::hypot(std::hypot(P.X - Rider.X, P.Y - Rider.Y), G.CurrentZM);
			FPoint2 To = Unit2({P.X - Rider.X, P.Y - Rider.Y});
			double Ahead = To.X * Fwd.X + To.Y * Fwd.Y;

			if (G.bVisible && (D > HideDistanceM(Q) || ShouldRecycleBehind(D, Ahead)))
			{
				G.bVisible = false;
				G.bHasPrevPos = false;
				PlaceOrbit(I, false, Rider, Fwd, T);
				P = OrbitPos2(G.Orbit);
				D = std::hypot(std::hypot(P.X - Rider.X, P.Y - Rider.Y), G.CurrentZM);
				To = Unit2({P.X - Rider.X, P.Y - Rider.Y});
				Ahead = To.X * Fwd.X + To.Y * Fwd.Y;
			}
			if (!G.bVisible)
			{
				if (D > HideDistanceM(Q))
				{
					PlaceOrbit(I, false, Rider, Fwd, T);
					P = OrbitPos2(G.Orbit);
					D = std::hypot(std::hypot(P.X - Rider.X, P.Y - Rider.Y), G.CurrentZM);
					To = Unit2({P.X - Rider.X, P.Y - Rider.Y});
					Ahead = To.X * Fwd.X + To.Y * Fwd.Y;
				}
				if (D <= HideDistanceM(Q) && MayAppear(D, Ahead, Q))
				{
					// Verify no post-start first appearance violates the pop-in rule.
					assert(D >= Q.CullM || (Ahead <= 0.0 && D >= MinBehindAppearM));
					G.bVisible = true;
					G.bHasPrevPos = false;
				}
			}
			if (G.bVisible)
			{
				if (bSuddenObstacle && G.Orbit.bLow)
				{
					G.LowCheckWait -= Dt;
					if (G.LowCheckWait <= 0.0)
					{
						G.LowCheckWait = 0.25;
						const double LeadSec = ObstacleLookaheadSec(G.LookaheadPhase++);
						const FPoint2 AheadPt = OrbitPointAt(G.Orbit, LeadSec);
						// Periodically inject an obstacle band along the coast under low gulls.
						if (std::fmod(std::fabs(AheadPt.X), 600.0) > 450.0)
						{
							if (MinHighAltitudeM > G.SafeFloorZM)
							{
								G.SafeFloorZM = MinHighAltitudeM;
								G.SafeLeadSec = LeadSec;
							}
							else
							{
								G.SafeLeadSec = std::min(G.SafeLeadSec, LeadSec);
							}
						}
					}
				}
				if (G.Orbit.bLow)
				{
					++LowNow;
				}
				const FPoint3 NowPos{P.X, P.Y, G.CurrentZM};
				if (G.bHasPrevPos)
				{
					const double Dx = NowPos.X - G.PrevPos.X;
					const double Dy = NowPos.Y - G.PrevPos.Y;
					const double Dz = NowPos.Z - G.PrevPos.Z;
					const double Step3D = std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz);
					const double Airspeed = std::fabs(G.Orbit.AngularSpeedRad * G.Orbit.RadiusM);
					const double MaxStep = (Airspeed + UrgentClimbRateMps) * Dt + 1e-4;
					Stats.MaxStepRatio = std::max(Stats.MaxStepRatio, Step3D / MaxStep);
					assert(Step3D <= MaxStep);
				}
				G.PrevPos = NowPos;
				G.bHasPrevPos = true;

				const FProjection Proj = ProjectToChaseFrame(NowPos, Rider, Fwd, WingspanCm(I) / 100.0);
				Stats.MinCamDistM = std::min(Stats.MinCamDistM, Proj.DistM);
				if (D <= Q.CullM)
				{
					++WithinCull;
				}
				if (Proj.bInFrame)
				{
					++InFrameAny;
					Stats.MaxWidthPx = std::max(Stats.MaxWidthPx, Proj.WidthPx);
					if (Proj.WidthPx >= InFrameMinPx)
					{
						++InFrame8;
					}
					if (Proj.WidthPx >= CloseMinPx)
					{
						++InFrame25;
					}
				}
			}
		}
		SumInFrame += InFrameAny;
		SumLow += LowNow;
		Stats.MaxLowSeen = std::max(Stats.MaxLowSeen, LowNow);
		if (InFrame8 >= 3)
		{
			++Steps3At8;
		}
		if (InFrame25 >= 1)
		{
			++Steps1At25;
		}
		if (WithinCull >= 3)
		{
			++Steps3Cull;
		}
	}

	Stats.Share3At8Px = static_cast<double>(Steps3At8) / Steps;
	Stats.Share1At25Px = static_cast<double>(Steps1At25) / Steps;
	Stats.Share3WithinCull = static_cast<double>(Steps3Cull) / Steps;
	Stats.AvgInFrame = SumInFrame / Steps;
	Stats.AvgLow = SumLow / Steps;
	return Stats;
}
} // namespace

int main()
{
	// 1. Scale and body pivot from wildlife/GULL.md.
	assert(Near(UniformScale(140.8), 1.0));
	assert(Near(PivotOffsetZCm(140.8), 20.4));
	assert(Near(UniformScale(115.0), 115.0 / 140.8));
	assert(Near(PivotOffsetZCm(115.0), 20.4 * (115.0 / 140.8)));

	// 2. Real Chase camera geometry matches RidePawn.cpp (61.421 deg HFOV, -2 deg tilt, 1920 wide).
	{
		assert(Near(ChaseFovDeg(), 61.420624, 1e-4));
		// A 1.408 m gull 50 m ahead of the Chase camera at eye height is centered and ~45.5 px wide.
		const FProjection Mid = ProjectToChaseFrame({50.0 - ChaseBackM, 0.0, 2.0}, {0.0, 0.0}, {1.0, 0.0}, 1.408);
		assert(Mid.bInFrame);
		assert(Mid.WidthPx > 44.0 && Mid.WidthPx < 47.0);
		// A gull high above the top edge (+16.47 deg above horizon) is out of frame.
		const FProjection TooHigh = ProjectToChaseFrame({30.0, 0.0, 25.0}, {0.0, 0.0}, {1.0, 0.0}, 1.408);
		assert(!TooHigh.bInFrame);
		// A gull behind the camera is out of frame.
		const FProjection Behind = ProjectToChaseFrame({-30.0, 0.0, 10.0}, {0.0, 0.0}, {1.0, 0.0}, 1.408);
		assert(!Behind.bInFrame);
	}

	// 3. About 1/3 low gulls, varied wingspans across both tiers, realistic speeds [9, 15] m/s,
	//    and high orbits stay >= 22 m above the Chase camera even directly overhead.
	{
		int LowMed = 0;
		int LowLow = 0;
		for (int I = 0; I < 12; ++I)
		{
			if (IsLowGull(I))
			{
				++LowMed;
				if (I < 6)
				{
					++LowLow;
				}
			}
			assert(WingspanCm(I) >= 115.0 && WingspanCm(I) <= 151.0);
			for (bool bLow : {false, true})
			{
				const double R = OrbitRadiusM(I, bLow);
				const double W = AngularSpeedRad(I, R);
				const double Speed = std::fabs(W * R);
				assert(Speed >= MinSpeedMps && Speed <= MaxSpeedMps);
			}
			const double MinHighClear = OrbitAltitudeM(I, false) - ThermalAmp(false) - MaxCameraHeightM;
			assert(MinHighClear >= MinClosestDistM);
			const double LowAlt = OrbitAltitudeM(I, true);
			assert(LowAlt >= 8.0 && LowAlt <= 18.0);
		}
		assert(LowMed == 4); // 4 of 12 on Medium
		assert(LowLow == 2); // 2 of 6 on Low
		assert(MaxLowGulls(Quality(1)) == 4);
		assert(MaxLowGulls(Quality(0)) == 2);
		assert(CanUseLowLane(0, Quality(1)) && CanUseLowLane(3, Quality(1)) && !CanUseLowLane(4, Quality(1)));
		assert(CanUseLowLane(1, Quality(0)) && !CanUseLowLane(2, Quality(0)));
		const std::vector<FPoint2> Busy{{100.0, -40.0}};
		assert(!IsLowLaneClear({120.0, -40.0}, Busy, LowLaneClearM));
		assert(IsLowLaneClear({100.0 + LowLaneClearM + 1.0, -40.0}, Busy, LowLaneClearM));
	}

	// 4. Exact 11 s cycle lengths: 3 Flap beats (1.8 s) + 1 Settle (1.2 s) + 2 Glide (8.0 s).
	assert(Near(FlapSpanSec, 1.8));
	assert(Near(SettleSpanSec, 1.2));
	assert(Near(ActiveSpanSec, 3.0));
	assert(Near(GlideSpanSec, 8.0));
	assert(Near(CycleSec, 11.0));

	// 5. Flap, Settle, Glide and Glide -> Flap crossfade phases.
	{
		const FAnimSample S0 = SampleCycle(0.0, 0.0);
		assert(S0.Primary == EClip::Flap && Near(S0.PrimaryTime, 0.0) && Near(S0.BlendAlpha, 0.0) && S0.bFlapping);
		const FAnimSample S1 = SampleCycle(0.6, 0.0);
		assert(S1.Primary == EClip::Flap && std::min(S1.PrimaryTime, FlapSec - S1.PrimaryTime) < 1e-5);
		const FAnimSample SStart = SampleCycle(1.8, 0.0);
		assert(SStart.Primary == EClip::Settle && Near(SStart.PrimaryTime, 0.0) && SStart.bFlapping);
		const FAnimSample SEnd = SampleCycle(2.999999, 0.0);
		assert(SEnd.Primary == EClip::Settle && SEnd.PrimaryTime <= SettleSec && SEnd.PrimaryTime > SettleSec - 1e-4);
		const FAnimSample G0 = SampleCycle(3.0, 0.0);
		assert(G0.Primary == EClip::Glide && Near(G0.PrimaryTime, 0.0) && !G0.bFlapping);
		const FAnimSample FMid = SampleCycle(CycleSec - CrossfadeSec * 0.5, 0.0);
		assert(FMid.Primary == EClip::Glide && FMid.Secondary == EClip::Flap && Near(FMid.BlendAlpha, 0.5));
		const FAnimSample Neg = SampleCycle(-1.0, 0.0);
		assert(Neg.Primary == EClip::Glide && Near(Neg.PrimaryTime, 3.0));
	}

	// 6. MayAppear and behind-camera recycling rules against the closer CullM.
	{
		const FQuality Med = Quality(1);
		assert(Med.CullM >= 220.0 && Med.CullM <= 250.0);
		assert(!MayAppear(50.0, 1.0, Med));
		assert(!MayAppear(Med.CullM - 1.0, 0.5, Med));
		assert(MayAppear(Med.CullM, 1.0, Med));
		assert(MayAppear(Med.CullM + RecentreLeadM, 1.0, Med));
		assert(!MayAppear(59.9, -1.0, Med));
		assert(MayAppear(60.0, -1.0, Med));
		assert(MayAppear(120.0, 0.0, Med));

		assert(!ShouldRecycleBehind(80.0, 0.2));   // in front -> never recycle
		assert(!ShouldRecycleBehind(40.0, -0.8));  // behind but < 65 m -> keep
		assert(ShouldRecycleBehind(65.0, -0.5));   // well behind and >= 65 m -> recycle
	}

	// 7. RecentreOrbit (both high and low over-water) starts beyond CullM, inside HideDistanceM,
	//    and moves strictly inward on the next step for arbitrary rider headings.
	for (int Tier : {0, 1})
	{
		const FQuality Q = Quality(Tier);
		for (int I = 0; I < Q.MaxGulls; ++I)
		{
			for (bool bLow : {false, true})
			{
				for (int Gen = 0; Gen < 3; ++Gen)
				{
					const FOrbit O = RecentreOrbit(I, Gen, {100.0, -50.0}, {0.6, 0.8}, Q, bLow, -1.0, 22.0);
					const double D0 = OrbitDistanceM(O, {100.0, -50.0});
					assert(D0 >= Q.CullM && D0 <= HideDistanceM(Q));
					assert(MayAppear(D0, 1.0, Q));
					FOrbit Next = O;
					Next.AngleRad += Next.AngularSpeedRad * 0.5;
					const double D1 = OrbitDistanceM(Next, {100.0, -50.0});
					assert(D1 < D0);
				}
			}
		}
	}

	// 8. Simulated 5 km coast ride at 10 m/s in real Chase view (61.4 deg HFOV, -2 deg pitch, 1920 wide):
	//    - Medium target: >= 3 gulls in frame & >= 8 px for >= 60%, >= 1 gull >= 25 px for >= 30%.
	//    - Print both shares for Medium and Low (plus mid-ride coast entry and no-water fallback).
	std::cout << std::fixed << std::setprecision(1);
	{
		const FCoastRideStats Med = SimulateCoastRide(1, true, 22.0, false);
		std::cout << "5 km coast ride Medium (q=1): >=3@8px=" << (Med.Share3At8Px * 100.0)
		          << "% >=1@25px=" << (Med.Share1At25Px * 100.0) << "% avg_low=" << Med.AvgLow
		          << " avg_in_frame=" << Med.AvgInFrame << " min_cam=" << Med.MinCamDistM
		          << "m max_px=" << Med.MaxWidthPx << "\n";
		assert(Med.MinCamDistM >= MinClosestDistM);
		assert(Med.Share3At8Px >= 0.60);
		assert(Med.Share1At25Px >= 0.30);
		assert(Med.AvgLow >= 2.0 && Med.MaxLowSeen <= MaxLowGulls(Quality(1)));

		const FCoastRideStats MedMid = SimulateCoastRide(1, true, 22.0, true);
		std::cout << "5 km mid-ride coast entry Medium (q=1): >=3@8px=" << (MedMid.Share3At8Px * 100.0)
		          << "% >=1@25px=" << (MedMid.Share1At25Px * 100.0) << "% avg_low=" << MedMid.AvgLow
		          << " min_cam=" << MedMid.MinCamDistM << "m\n";
		assert(MedMid.MinCamDistM >= MinClosestDistM);
		assert(MedMid.Share3At8Px >= 0.60);
		assert(MedMid.Share1At25Px >= 0.30);
		assert(MedMid.AvgLow >= 2.0);

		const FCoastRideStats MedHeadlands = SimulateCoastRide(1, true, 22.0, false, true);
		std::cout << "5 km coast w/ headlands Medium (q=1): >=3@8px=" << (MedHeadlands.Share3At8Px * 100.0)
		          << "% >=1@25px=" << (MedHeadlands.Share1At25Px * 100.0) << "% avg_low=" << MedHeadlands.AvgLow
		          << " min_cam=" << MedHeadlands.MinCamDistM << "m\n";
		assert(MedHeadlands.MinCamDistM >= MinClosestDistM);
		assert(MedHeadlands.Share3At8Px >= 0.60);
		assert(MedHeadlands.Share1At25Px >= 0.30);
		assert(MedHeadlands.AvgLow >= 1.5);

		const FCoastRideStats MedNoWater = SimulateCoastRide(1, false, 22.0, false);
		std::cout << "5 km coast ride Medium no-water fallback: >=3@8px=" << (MedNoWater.Share3At8Px * 100.0)
		          << "% >=1@25px=" << (MedNoWater.Share1At25Px * 100.0) << "% min_cam=" << MedNoWater.MinCamDistM
		          << "m\n";
		assert(MedNoWater.MinCamDistM >= MinClosestDistM);
		assert(MedNoWater.Share3At8Px >= 0.60);

		const FCoastRideStats Low = SimulateCoastRide(0, true, 22.0, false);
		std::cout << "5 km coast ride Low (q=0): >=3@8px=" << (Low.Share3At8Px * 100.0)
		          << "% >=1@25px=" << (Low.Share1At25Px * 100.0) << "% avg_low=" << Low.AvgLow
		          << " avg_in_frame=" << Low.AvgInFrame << " min_cam=" << Low.MinCamDistM
		          << "m max_px=" << Low.MaxWidthPx << "\n";
		assert(Low.MinCamDistM >= MinClosestDistM);
		assert(Low.MaxLowSeen <= MaxLowGulls(Quality(0)));

		const FCoastRideStats MedObstacle = SimulateCoastRide(1, true, 22.0, false, false, true, false);
		std::cout << "5 km coast w/ sudden obstacle Medium (q=1): max_step_ratio=" << MedObstacle.MaxStepRatio
		          << " min_cam=" << MedObstacle.MinCamDistM << "m\n";
		assert(MedObstacle.MinCamDistM >= MinClosestDistM);
		assert(MedObstacle.MaxStepRatio <= 1.0);

		const FCoastRideStats MedBends = SimulateCoastRide(1, true, 22.0, false, false, false, true);
		std::cout << "5 km coast w/ tight bends Medium (q=1): max_step_ratio=" << MedBends.MaxStepRatio
		          << " min_cam=" << MedBends.MinCamDistM << "m\n";
		assert(MedBends.MinCamDistM >= MinClosestDistM);
		assert(MedBends.MaxStepRatio <= 1.0);
	}

	// 8b. Focused smooth climb checks at 24 fps:
	//     - Far lookahead obstacle (5 s ahead) climbs smoothly at 3.5 m/s and clears 25.1 m BEFORE arrival.
	//     - Straight 22 m harbour pass never triggers unnecessary camera-clearance climbs.
	//     - Tight 25 m hairpin bend toward a low gull climbs smoothly clear with zero frame jump.
	{
		constexpr double Dt = 1.0 / 24.0;
		const FQuality Med = Quality(1);

		// Obstacle 5 s ahead along the orbit: climbs at ClimbRateMps (3.5 m/s) and reaches 25.1 m before t = 5 s.
		FOrbit O = InitialOrbit(0, {0.0, 0.0}, {1.0, 0.0}, Med, true, -1.0, 22.0);
		double Z = O.AltitudeM;
		double Lead = ObstacleLookaheadFarSec;
		const double Airspeed = std::fabs(O.AngularSpeedRad * O.RadiusM);
		for (int S = 1; S <= 120; ++S) // 5.0 s
		{
			const FPoint2 P0 = OrbitPos2(O);
			const double Z0 = Z;
			O.AngleRad += O.AngularSpeedRad * Dt;
			Z = AdvanceAltitudeM(Z, O.AltitudeM, MinHighAltitudeM, Lead, O, {-200.0, 0.0, 1.81}, {0.0, 0.0}, Dt);
			Lead = std::max(0.0, Lead - Dt);
			const FPoint2 P1 = OrbitPos2(O);
			const double Step = std::hypot(std::hypot(P1.X - P0.X, P1.Y - P0.Y), Z - Z0);
			assert(Z - Z0 <= ClimbRateMps * Dt + 1e-6);
			assert(Step <= (Airspeed + ClimbRateMps) * Dt + 1e-6);
		}
		assert(Z >= MinHighAltitudeM - 1e-4);

		// Straight 22 m harbour pass: PredictCameraClearance stays clear so low gulls do not climb.
		const FOrbit Straight = InitialOrbit(0, {0.0, 0.0}, {1.0, 0.0}, Med, true, -1.0, 22.0);
		const FClearanceTarget ClearStraight =
		    PredictCameraClearance(Straight, {-ChaseBackM, 0.0, 1.81}, {10.0, 0.0}, Straight.AltitudeM);
		assert(!ClearStraight.bNeeded);

		// Tight 25 m radius left hairpin bend at 12 m/s toward a low gull at Y = -22 m.
		FOrbit BendGull = InitialOrbit(0, {0.0, 0.0}, {1.0, 0.0}, Med, true, -1.0, 22.0);
		BendGull.AngleRad = 0.5 * Pi;
		double BendZ = BendGull.AltitudeM;
		FPoint2 PrevCam{0.0, 0.0};
		double MinBendDist = 1e9;
		for (int S = 0; S < 120; ++S)
		{
			const double T = S * Dt;
			const double Theta = (12.0 * T) / 25.0;
			const FPoint3 Cam{25.0 * std::sin(Theta), -25.0 * (1.0 - std::cos(Theta)), 1.81};
			const FPoint2 CamVel = S > 0 ? FPoint2{(Cam.X - PrevCam.X) / Dt, (Cam.Y - PrevCam.Y) / Dt}
			                             : FPoint2{12.0, 0.0};
			PrevCam = {Cam.X, Cam.Y};
			const FPoint2 P0 = OrbitPos2(BendGull);
			const double Z0 = BendZ;
			BendGull.AngleRad += BendGull.AngularSpeedRad * Dt;
			BendZ = AdvanceAltitudeM(BendZ, BendGull.AltitudeM, 0.0, ObstacleLookaheadFarSec, BendGull, Cam, CamVel, Dt);
			const FPoint2 P1 = OrbitPos2(BendGull);
			const double Step = std::hypot(std::hypot(P1.X - P0.X, P1.Y - P0.Y), BendZ - Z0);
			assert(Step <= (Airspeed + UrgentClimbRateMps) * Dt + 1e-6);
			const double Dist = std::hypot(std::hypot(P1.X - Cam.X, P1.Y - Cam.Y), BendZ - Cam.Z);
			MinBendDist = std::min(MinBendDist, Dist);
		}
		assert(MinBendDist >= MinClosestDistM);
	}

	// 9. LOD switching with hysteresis and pose throttling.
	{
		const FQuality Med = Quality(1);
		const FQuality Low = Quality(0);
		assert(Low.MaxGulls == 6 && Med.MaxGulls == 12);
		assert(SelectForcedLod(22.0, 1, Med) == 1);
		assert(SelectForcedLod(Med.LodSwitchM + 1.0, 1, Med) == 1);
		assert(SelectForcedLod(Med.LodSwitchM + Med.LodHysteresisM + 0.1, 1, Med) == 2);
		assert(SelectForcedLod(Med.LodSwitchM - 1.0, 2, Med) == 2);
		assert(SelectForcedLod(Med.LodSwitchM - Med.LodHysteresisM - 0.1, 2, Med) == 1);

		const double NearInt = PoseIntervalSec(20.0, true, Med);
		const double MidInt = PoseIntervalSec(60.0, true, Med);
		const double FarInt = PoseIntervalSec(120.0, true, Med);
		const double VeryFarInt = PoseIntervalSec(200.0, true, Med);
		assert(NearInt == 0.0 && NearInt < MidInt && MidInt < FarInt && FarInt < VeryFarInt);
		assert(PoseIntervalSec(60.0, false, Med) > PoseIntervalSec(60.0, true, Med));

		assert(!ShouldShow(0, false, 30.0, Low));
		assert(ShouldShow(0, true, 30.0, Low));
		assert(!ShouldShow(Low.MaxGulls, true, 30.0, Low));
		assert(!ShouldShow(0, true, HideDistanceM(Low) + 1.0, Low));
	}

	std::cout << "gull_flight_test: ok\n";
	return 0;
}
