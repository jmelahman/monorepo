// Engine-free checks for coastal gull flight scaling, animation cycle, LOD hysteresis and throttling.
#include "GullFlight.h"

#include <cassert>
#include <cmath>
#include <iostream>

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

	// 2. Exact 11 s cycle lengths: 3 Flap beats (1.8 s) + 1 Settle (1.2 s) + 2 Glide (8.0 s).
	assert(Near(FlapSpanSec, 1.8));
	assert(Near(SettleSpanSec, 1.2));
	assert(Near(ActiveSpanSec, 3.0));
	assert(Near(GlideSpanSec, 8.0));
	assert(Near(CycleSec, 11.0));

	// 3. Flap phase: loops 3 times in [0, 1.8), hitting phase 0 at 0.0, 0.6, 1.2, and wrapping before 1.8.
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

		// Just before 1.8 s: approaches FlapSec (which matches Flap(0) == Settle(0)).
		const FAnimSample SEnd = SampleCycle(1.799999, 0.0);
		assert(SEnd.Primary == EClip::Flap);
		assert(SEnd.PrimaryTime > FlapSec - 1e-4 && SEnd.PrimaryTime < FlapSec);
	}

	// 4. Settle phase: one-shot from 0 at 1.8 s to SettleSec at 3.0 s, never wraps.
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

	// 5. Glide phase: two 4 s loops in [3.0, 11.0), pure Glide until CycleSec - CrossfadeSec.
	{
		const FAnimSample G0 = SampleCycle(3.0, 0.0);
		assert(G0.Primary == EClip::Glide);
		assert(Near(G0.PrimaryTime, 0.0));
		assert(Near(G0.BlendAlpha, 0.0));
		assert(!G0.bFlapping);

		const FAnimSample G1 = SampleCycle(7.0, 0.0);
		assert(G1.Primary == EClip::Glide);
		assert(Near(G1.PrimaryTime, 0.0));
		assert(!G1.bFlapping);

		const FAnimSample GPreFade = SampleCycle(CycleSec - CrossfadeSec - 0.01, 0.0);
		assert(GPreFade.Primary == EClip::Glide);
		assert(Near(GPreFade.BlendAlpha, 0.0));
		assert(!GPreFade.bFlapping);
	}

	// 6. Crossfade from Glide into Flap over last CrossfadeSec of the cycle, landing on Flap(0).
	{
		const double FadeStart = CycleSec - CrossfadeSec;
		const FAnimSample F0 = SampleCycle(FadeStart, 0.0);
		assert(F0.Primary == EClip::Glide);
		assert(F0.Secondary == EClip::Flap);
		assert(Near(F0.BlendAlpha, 0.0));
		assert(F0.bFlapping);

		const FAnimSample FMid = SampleCycle(FadeStart + CrossfadeSec * 0.5, 0.0);
		assert(FMid.Primary == EClip::Glide);
		assert(FMid.Secondary == EClip::Flap);
		assert(Near(FMid.BlendAlpha, 0.5));

		const FAnimSample FEnd = SampleCycle(CycleSec - 1e-6, 0.0);
		assert(FEnd.Primary == EClip::Glide);
		assert(FEnd.Secondary == EClip::Flap);
		assert(FEnd.BlendAlpha > 0.999);
		// Approaches FlapSec == Flap(0) cleanly.
		assert(FEnd.SecondaryTime > FlapSec - 1e-4 && FEnd.SecondaryTime < FlapSec);
	}

	// 7. Phase offset shifts birds out of sync and handles negative clocks cleanly.
	{
		const FAnimSample A = SampleCycle(5.0, 0.0);
		const FAnimSample B = SampleCycle(5.0, 6.0);
		assert(A.Primary == EClip::Glide);
		assert(B.Primary == EClip::Flap);
		const FAnimSample Neg = SampleCycle(-1.0, 0.0);
		assert(Neg.Primary == EClip::Glide);
		assert(Near(Neg.PrimaryTime, 3.0));
	}

	// 8. LOD switching with hysteresis: no flickering near switch distance.
	{
		const FQuality Med = Quality(1);
		assert(Med.MaxGulls == 12);
		assert(SelectForcedLod(22.0, 1, Med) == 1);                     // closest pass: full LOD0
		assert(SelectForcedLod(Med.LodSwitchM + 1.0, 1, Med) == 1);     // stays LOD0 inside hysteresis band
		assert(SelectForcedLod(Med.LodSwitchM + Med.LodHysteresisM + 0.1, 1, Med) == 2); // switches to LOD1
		assert(SelectForcedLod(Med.LodSwitchM - 1.0, 2, Med) == 2);     // stays LOD1 inside hysteresis band
		assert(SelectForcedLod(Med.LodSwitchM - Med.LodHysteresisM - 0.1, 2, Med) == 1); // returns to LOD0
	}

	// 9. Animation tick rate falls monotonically with distance; Low has fewer gulls.
	{
		const FQuality Low = Quality(0);
		const FQuality Med = Quality(1);
		assert(Low.MaxGulls < Med.MaxGulls);
		assert(Low.MaxGulls >= 4);

		const double NearInt = PoseIntervalSec(20.0, true, Med);
		const double MidInt = PoseIntervalSec(60.0, true, Med);
		const double FarInt = PoseIntervalSec(120.0, true, Med);
		const double VeryFarInt = PoseIntervalSec(200.0, true, Med);
		assert(NearInt == 0.0);
		assert(NearInt < MidInt && MidInt < FarInt && FarInt < VeryFarInt);
		// Gliding relaxes pose rate compared to flapping past FullPoseM.
		assert(PoseIntervalSec(60.0, false, Med) > PoseIntervalSec(60.0, true, Med));
	}

	// 10. Visibility gating by placement, quality cap, and cull distance.
	{
		const FQuality Low = Quality(0);
		assert(!ShouldShow(0, false, 30.0, Low));
		assert(ShouldShow(0, true, 30.0, Low));
		assert(!ShouldShow(Low.MaxGulls, true, 30.0, Low));
		assert(!ShouldShow(0, true, Low.CullM + 1.0, Low));
	}

	std::cout << "gull_flight_test: ok\n";
	return 0;
}
