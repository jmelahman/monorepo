// Engine-free checks for coastal gull flight scaling, speed, placement, MayAppear, 5 km ride
// coverage, animation cycle, LOD hysteresis and pose throttling.
#include "GullFlight.h"

#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>

using namespace Veloverse::Gull;

namespace
{
bool Near(double A, double B, double Tol = 1e-6) { return std::fabs(A - B) <= Tol; }
} // namespace

int main()
{
	// 1. Scale and body pivot from wildlife/GULL.md.
	assert(Near(UniformScale(140.8), 1.0));
	assert(Near(PivotOffsetZCm(140.8), 20.4));
	assert(Near(UniformScale(115.0), 115.0 / 140.8));
	assert(Near(PivotOffsetZCm(115.0), 20.4 * (115.0 / 140.8)));

	// 2. Gull airspeeds stay in [9, 15] m/s and closest possible distance stays >= 22 m.
	for (int I = 0; I < 12; ++I)
	{
		const double R = OrbitRadiusM(I);
		const double W = AngularSpeedRad(I, R);
		const double Speed = std::fabs(W * R);
		assert(Speed >= MinSpeedMps && Speed <= MaxSpeedMps);
		const double MinClear = OrbitAltitudeM(I) - ThermalAmpM - MaxCameraHeightM;
		assert(MinClear >= MinClosestDistM);
	}

	// 3. Exact 11 s cycle lengths: 3 Flap beats (1.8 s) + 1 Settle (1.2 s) + 2 Glide (8.0 s).
	assert(Near(FlapSpanSec, 1.8));
	assert(Near(SettleSpanSec, 1.2));
	assert(Near(ActiveSpanSec, 3.0));
	assert(Near(GlideSpanSec, 8.0));
	assert(Near(CycleSec, 11.0));

	// 4. Flap phase: loops 3 times in [0, 1.8), hitting phase 0 at 0.0, 0.6, 1.2, and wrapping before 1.8.
	{
		const FAnimSample S0 = SampleCycle(0.0, 0.0);
		assert(S0.Primary == EClip::Flap);
		assert(Near(S0.PrimaryTime, 0.0));
		assert(Near(S0.BlendAlpha, 0.0));
		assert(S0.bFlapping);

		const FAnimSample S1 = SampleCycle(0.6, 0.0);
		assert(S1.Primary == EClip::Flap);
		assert(std::min(S1.PrimaryTime, FlapSec - S1.PrimaryTime) < 1e-5);

		const FAnimSample S2 = SampleCycle(1.2, 0.0);
		assert(S2.Primary == EClip::Flap);
		assert(std::min(S2.PrimaryTime, FlapSec - S2.PrimaryTime) < 1e-5);

		const FAnimSample SEnd = SampleCycle(1.799999, 0.0);
		assert(SEnd.Primary == EClip::Flap);
		assert(SEnd.PrimaryTime > FlapSec - 1e-4 && SEnd.PrimaryTime < FlapSec);
	}

	// 5. Settle phase: one-shot from 0 at 1.8 s to SettleSec at 3.0 s, never wraps.
	{
		const FAnimSample SStart = SampleCycle(1.8, 0.0);
		assert(SStart.Primary == EClip::Settle);
		assert(Near(SStart.PrimaryTime, 0.0));
		assert(Near(SStart.BlendAlpha, 0.0));
		assert(SStart.bFlapping);

		const FAnimSample SMid = SampleCycle(2.4, 0.0);
		assert(SMid.Primary == EClip::Settle);
		assert(Near(SMid.PrimaryTime, SettleSec * 0.5));

		const FAnimSample SEnd = SampleCycle(2.999999, 0.0);
		assert(SEnd.Primary == EClip::Settle);
		assert(SEnd.PrimaryTime <= SettleSec && SEnd.PrimaryTime > SettleSec - 1e-4);
	}

	// 6. Glide phase and smooth Glide -> Flap crossfade over last CrossfadeSec.
	{
		const FAnimSample G0 = SampleCycle(3.0, 0.0);
		assert(G0.Primary == EClip::Glide && Near(G0.PrimaryTime, 0.0) && !G0.bFlapping);
		const FAnimSample G1 = SampleCycle(7.0, 0.0);
		assert(G1.Primary == EClip::Glide && Near(G1.PrimaryTime, 0.0) && !G1.bFlapping);

		const double FadeStart = CycleSec - CrossfadeSec;
		const FAnimSample F0 = SampleCycle(FadeStart, 0.0);
		assert(F0.Primary == EClip::Glide && F0.Secondary == EClip::Flap && Near(F0.BlendAlpha, 0.0) && F0.bFlapping);
		const FAnimSample FMid = SampleCycle(FadeStart + CrossfadeSec * 0.5, 0.0);
		assert(Near(FMid.BlendAlpha, 0.5));
		const FAnimSample FEnd = SampleCycle(CycleSec - 1e-6, 0.0);
		assert(FEnd.BlendAlpha > 0.999 && FEnd.SecondaryTime > FlapSec - 1e-4 && FEnd.SecondaryTime < FlapSec);
	}

	// 7. Phase offset shifts birds out of sync and handles negative clocks cleanly.
	{
		const FAnimSample A = SampleCycle(5.0, 0.0);
		const FAnimSample B = SampleCycle(5.0, 6.0);
		assert(A.Primary == EClip::Glide && B.Primary == EClip::Flap);
		const FAnimSample Neg = SampleCycle(-1.0, 0.0);
		assert(Neg.Primary == EClip::Glide && Near(Neg.PrimaryTime, 3.0));
	}

	// 8. MayAppear: never pops in inside view below CullM, nor behind camera within 60 m.
	{
		const FQuality Med = Quality(1);
		assert(!MayAppear(50.0, 1.0, Med));                    // near and in view -> refused
		assert(!MayAppear(200.0, 0.1, Med));                   // inside CullM and in view -> refused
		assert(!MayAppear(Med.CullM - 1.0, 0.5, Med));         // just inside CullM and in view -> refused
		assert(MayAppear(Med.CullM, 1.0, Med));                // at/beyond CullM in view -> allowed
		assert(MayAppear(Med.CullM + RecentreLeadM, 1.0, Med)); // recentre distance -> allowed
		assert(!MayAppear(59.9, -1.0, Med));                   // behind camera but < 60 m -> refused
		assert(MayAppear(60.0, -1.0, Med));                    // behind camera and >= 60 m -> allowed
		assert(MayAppear(120.0, 0.0, Med));                    // 90 deg off view and >= 60 m -> allowed
	}

	// 9. RecentreOrbit starts beyond CullM, within HideDistanceM, and moves inward on the next step.
	for (int Tier : {0, 1})
	{
		const FQuality Q = Quality(Tier);
		for (int I = 0; I < Q.MaxGulls; ++I)
		{
			for (int Gen = 0; Gen < 3; ++Gen)
			{
				const FOrbit O = RecentreOrbit(I, Gen, {100.0, -50.0}, {0.6, 0.8}, Q);
				const double D0 = OrbitDistanceM(O, {100.0, -50.0});
				assert(D0 >= Q.CullM && D0 <= HideDistanceM(Q));
				assert(MayAppear(D0, 1.0, Q));
				FOrbit Next = O;
				Next.AngleRad += Next.AngularSpeedRad * 0.5;
				const double D1 = OrbitDistanceM(Next, {100.0, -50.0});
				assert(D1 < D0); // curves inward even for a stationary rider
			}
		}
	}

	// 10. Simulated 5 km coast ride at 10 m/s (500 s, 0.5 s steps):
	//     - Check no post-start first appearance happens in view inside CullM or < 60 m.
	//     - Check no gull ever comes nearer than 22 m to the chase camera.
	//     - Check share of time with >= 3 gulls within CullM is high (>= 95% on Medium and Low).
	for (int Tier : {0, 1})
	{
		const FQuality Q = Quality(Tier);
		struct FSimGull
		{
			FOrbit Orbit;
			bool bVisible = false;
			int Gen = 0;
		};
		std::vector<FSimGull> Flock(Q.MaxGulls);
		const FPoint2 Fwd{1.0, 0.0};
		for (int I = 0; I < Q.MaxGulls; ++I)
		{
			Flock[I].Orbit = InitialOrbit(I, {0.0, 0.0}, Fwd);
			Flock[I].bVisible = true;
		}
		constexpr double Dt = 0.5;
		constexpr int Steps = 1000; // 500 s * 10 m/s = 5000 m
		int StepsWithAtLeast3 = 0;
		double MinCamDist = 1e9;
		for (int Step = 1; Step <= Steps; ++Step)
		{
			const double T = Step * Dt;
			const FPoint2 Rider{10.0 * T, 0.0};
			int WithinCull = 0;
			for (int I = 0; I < Q.MaxGulls; ++I)
			{
				FSimGull& G = Flock[I];
				G.Orbit.AngleRad += G.Orbit.AngularSpeedRad * Dt;
				const double Thermal = ThermalAmpM * std::sin(T * 0.25 + I * 0.9);
				double D = OrbitDistanceM(G.Orbit, Rider, Thermal);
				if (G.bVisible && D > HideDistanceM(Q))
				{
					G.bVisible = false;
					G.Orbit = RecentreOrbit(I, G.Gen++, Rider, Fwd, Q);
					D = OrbitDistanceM(G.Orbit, Rider, Thermal);
				}
				if (!G.bVisible)
				{
					if (D > HideDistanceM(Q))
					{
						G.Orbit = RecentreOrbit(I, G.Gen++, Rider, Fwd, Q);
						D = OrbitDistanceM(G.Orbit, Rider, Thermal);
					}
					const FPoint2 P = OrbitPos2(G.Orbit);
					const FPoint2 To = Unit2({P.X - Rider.X, P.Y - Rider.Y});
					const double Ahead = To.X * Fwd.X + To.Y * Fwd.Y;
					if (D <= HideDistanceM(Q) && MayAppear(D, Ahead, Q))
					{
						// Verify no post-start first appearance violates the pop-in rule.
						assert(D >= Q.CullM || (Ahead <= 0.0 && D >= MinBehindAppearM));
						G.bVisible = true;
					}
				}
				if (G.bVisible)
				{
					const FPoint2 P = OrbitPos2(G.Orbit);
					const double CamZ = G.Orbit.AltitudeM + Thermal - MaxCameraHeightM;
					MinCamDist = std::min(MinCamDist, std::hypot(std::hypot(P.X - Rider.X, P.Y - Rider.Y), CamZ));
					if (D <= Q.CullM)
					{
						++WithinCull;
					}
				}
			}
			if (WithinCull >= 3)
			{
				++StepsWithAtLeast3;
			}
		}
		const double Share = static_cast<double>(StepsWithAtLeast3) / Steps;
		assert(MinCamDist >= MinClosestDistM);
		assert(Share >= 0.95);
		std::cout << "5 km coast ride tier=" << Tier << ": >=3 gulls within CullM " << (Share * 100.0)
		          << "% of time, min cam dist=" << MinCamDist << " m\n";
	}

	// 10b. Entering a coast zone mid-ride (starting hidden inland): no gull pops in near/in-view,
	//      and gulls populate the coastal sky cleanly within seconds.
	{
		const FQuality Med = Quality(1);
		struct FEntryGull
		{
			FOrbit Orbit;
			bool bPlaced = false;
			bool bVisible = false;
			int Gen = 0;
			double Wait = 0.0;
		};
		std::vector<FEntryGull> Flock(Med.MaxGulls);
		for (int I = 0; I < Med.MaxGulls; ++I)
		{
			Flock[I].Wait = I * ZoneEntryStaggerSec;
		}
		const FPoint2 Fwd{1.0, 0.0};
		int StepsWithAtLeast3 = 0;
		constexpr double Dt = 0.5;
		constexpr int Steps = 1000;
		for (int Step = 1; Step <= Steps; ++Step)
		{
			const double T = Step * Dt;
			const FPoint2 Rider{10.0 * T, 0.0};
			int WithinCull = 0;
			for (int I = 0; I < Med.MaxGulls; ++I)
			{
				FEntryGull& G = Flock[I];
				if (!G.bPlaced)
				{
					G.Wait -= Dt;
					if (G.Wait > 0.0)
					{
						continue;
					}
					G.Orbit = RecentreOrbit(I, G.Gen++, Rider, Fwd, Med);
					G.bPlaced = true;
				}
				G.Orbit.AngleRad += G.Orbit.AngularSpeedRad * Dt;
				const double Thermal = ThermalAmpM * std::sin(T * 0.25 + I * 0.9);
				double D = OrbitDistanceM(G.Orbit, Rider, Thermal);
				if (G.bVisible && D > HideDistanceM(Med))
				{
					G.bVisible = false;
					G.Orbit = RecentreOrbit(I, G.Gen++, Rider, Fwd, Med);
					D = OrbitDistanceM(G.Orbit, Rider, Thermal);
				}
				if (!G.bVisible)
				{
					if (D > HideDistanceM(Med))
					{
						G.Orbit = RecentreOrbit(I, G.Gen++, Rider, Fwd, Med);
						D = OrbitDistanceM(G.Orbit, Rider, Thermal);
					}
					const FPoint2 P = OrbitPos2(G.Orbit);
					const FPoint2 To = Unit2({P.X - Rider.X, P.Y - Rider.Y});
					const double Ahead = To.X * Fwd.X + To.Y * Fwd.Y;
					if (D <= HideDistanceM(Med) && MayAppear(D, Ahead, Med))
					{
						assert(D >= Med.CullM || (Ahead <= 0.0 && D >= MinBehindAppearM));
						G.bVisible = true;
					}
				}
				if (G.bVisible && D <= Med.CullM)
				{
					++WithinCull;
				}
			}
			if (WithinCull >= 3)
			{
				++StepsWithAtLeast3;
			}
		}
		const double Share = static_cast<double>(StepsWithAtLeast3) / Steps;
		assert(Share >= 0.95);
		std::cout << "5 km mid-ride coast entry tier=1: >=3 gulls within CullM " << (Share * 100.0) << "% of time\n";
	}

	// 11. LOD switching with hysteresis: no flickering near switch distance.
	{
		const FQuality Med = Quality(1);
		assert(Med.MaxGulls == 12);
		assert(SelectForcedLod(22.0, 1, Med) == 1);
		assert(SelectForcedLod(Med.LodSwitchM + 1.0, 1, Med) == 1);
		assert(SelectForcedLod(Med.LodSwitchM + Med.LodHysteresisM + 0.1, 1, Med) == 2);
		assert(SelectForcedLod(Med.LodSwitchM - 1.0, 2, Med) == 2);
		assert(SelectForcedLod(Med.LodSwitchM - Med.LodHysteresisM - 0.1, 2, Med) == 1);
	}

	// 12. Animation tick rate falls monotonically with distance; Low has fewer gulls.
	{
		const FQuality Low = Quality(0);
		const FQuality Med = Quality(1);
		assert(Low.MaxGulls < Med.MaxGulls && Low.MaxGulls >= 4);

		const double NearInt = PoseIntervalSec(20.0, true, Med);
		const double MidInt = PoseIntervalSec(60.0, true, Med);
		const double FarInt = PoseIntervalSec(120.0, true, Med);
		const double VeryFarInt = PoseIntervalSec(200.0, true, Med);
		assert(NearInt == 0.0 && NearInt < MidInt && MidInt < FarInt && FarInt < VeryFarInt);
		assert(PoseIntervalSec(60.0, false, Med) > PoseIntervalSec(60.0, true, Med));
	}

	// 13. Visibility gating by placement, quality cap, and hide distance.
	{
		const FQuality Low = Quality(0);
		assert(!ShouldShow(0, false, 30.0, Low));
		assert(ShouldShow(0, true, 30.0, Low));
		assert(!ShouldShow(Low.MaxGulls, true, 30.0, Low));
		assert(!ShouldShow(0, true, HideDistanceM(Low) + 1.0, Low));
	}

	std::cout << "gull_flight_test: ok\n";
	return 0;
}
