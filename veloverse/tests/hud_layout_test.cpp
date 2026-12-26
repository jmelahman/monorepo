// Checks HudLayout.h without the engine: switch point from free corridor after HudScale,
// hysteresis while resizing or scaling across the boundary, and edge cases. Run with tests/run.sh.
#include "HudLayout.h"

#include <cmath>
#include <cstdio>

using namespace Veloverse;

namespace
{
int Failures = 0;

void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.2f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}
} // namespace

int main()
{
	// 1920x1080 default HUD stays unchanged (both normal and workout, entering or exiting).
	Check(!ShouldCombineRideStats(1920.f, 1080.f, 100.f, false, false), "1920x1080 100% separate");
	Check(!ShouldCombineRideStats(1920.f, 1080.f, 100.f, false, true), "1920x1080 100% exits combined");
	Check(!ShouldCombineRideStats(1920.f, 1080.f, 100.f, true, false), "1920x1080 100% workout separate");
	Check(!ShouldCombineRideStats(1920.f, 1080.f, 100.f, true, true), "1920x1080 100% workout exits combined");

	// Larger wide screens stay separate.
	Check(!ShouldCombineRideStats(2560.f, 1440.f, 100.f, false, false), "2560x1440 100% separate");
	Check(!ShouldCombineRideStats(3440.f, 1440.f, 100.f, false, false), "3440x1440 100% separate");
	Check(!ShouldCombineRideStats(1600.f, 900.f, 100.f, false, false), "1600x900 100% separate");

	// Small screens (Steam Deck 1280x800, 1280x720) and narrow windows combine.
	Check(ShouldCombineRideStats(1280.f, 800.f, 100.f, false, false), "1280x800 100% combines");
	Check(ShouldCombineRideStats(1280.f, 800.f, 100.f, true, false), "1280x800 100% workout combines");
	Check(ShouldCombineRideStats(1280.f, 720.f, 100.f, false, false), "1280x720 100% combines");
	Check(ShouldCombineRideStats(1280.f, 720.f, 100.f, true, false), "1280x720 100% workout combines");
	Check(ShouldCombineRideStats(1024.f, 768.f, 100.f, false, false), "1024x768 100% combines");
	Check(ShouldCombineRideStats(800.f, 600.f, 100.f, false, false), "800x600 100% combines");

	// Big HUD scale combines even on medium/large screens.
	Check(ShouldCombineRideStats(1920.f, 1080.f, 120.f, false, false), "1920x1080 120% combines");
	Check(ShouldCombineRideStats(1920.f, 1080.f, 125.f, false, false), "1920x1080 125% combines");
	Check(ShouldCombineRideStats(1600.f, 900.f, 120.f, false, false), "1600x900 120% combines");
	Check(ShouldCombineRideStats(1600.f, 900.f, 125.f, false, false), "1600x900 125% combines");

	// Small HUD scale frees space and lets 1280x720 stay separate.
	Check(!ShouldCombineRideStats(1280.f, 720.f, 70.f, false, false), "1280x720 70% separate");
	Check(!ShouldCombineRideStats(1280.f, 720.f, 70.f, false, true), "1280x720 70% exits combined");

	// Hysteresis on the pixel boundary (resize height=720 from 1200 to 1500 and back).
	{
		bool State = false;
		int TransitionsUp = 0;
		// Start wide and shrink slowly by 1 px.
		State = ShouldCombineRideStats(1500.f, 720.f, 100.f, false, false);
		Check(!State, "pixel sweep starts separate");
		int EnterW = 0;
		for (int W = 1500; W >= 1200; --W)
		{
			const bool Next = ShouldCombineRideStats(static_cast<float>(W), 720.f, 100.f, false, State);
			if (Next != State)
			{
				++TransitionsUp;
				EnterW = W;
				State = Next;
			}
		}
		Check(TransitionsUp == 1 && State, "pixel shrink transitions once to combined", EnterW);

		// Widen slowly back up by 1 px.
		int TransitionsDown = 0;
		int ExitW = 0;
		for (int W = 1200; W <= 1500; ++W)
		{
			const bool Next = ShouldCombineRideStats(static_cast<float>(W), 720.f, 100.f, false, State);
			if (Next != State)
			{
				++TransitionsDown;
				ExitW = W;
				State = Next;
			}
		}
		Check(TransitionsDown == 1 && !State, "pixel widen transitions once to separate", ExitW);
		Check(ExitW - EnterW >= 50, "pixel hysteresis band is wide enough to stop flicker", ExitW - EnterW);

		// Oscillating inside the hysteresis band never flips.
		const float MidW = 0.5f * static_cast<float>(EnterW + ExitW);
		Check(ShouldCombineRideStats(MidW, 720.f, 100.f, false, true), "band midpoint stays combined");
		Check(!ShouldCombineRideStats(MidW, 720.f, 100.f, false, false), "band midpoint stays separate");
	}

	// Hysteresis on the canvas-unit boundary (1920x1080 sweeping HudScale from 100% to 125% and back).
	{
		bool State = false;
		int Transitions = 0;
		int EnterScale = 0;
		for (int Hs = 100; Hs <= 125; ++Hs)
		{
			const bool Next = ShouldCombineRideStats(1920.f, 1080.f, static_cast<float>(Hs), false, State);
			if (Next != State)
			{
				++Transitions;
				EnterScale = Hs;
				State = Next;
			}
		}
		Check(Transitions == 1 && State, "scale up transitions once to combined", EnterScale);

		int BackTransitions = 0;
		int ExitScale = 0;
		for (int Hs = 125; Hs >= 100; --Hs)
		{
			const bool Next = ShouldCombineRideStats(1920.f, 1080.f, static_cast<float>(Hs), false, State);
			if (Next != State)
			{
				++BackTransitions;
				ExitScale = Hs;
				State = Next;
			}
		}
		Check(BackTransitions == 1 && !State, "scale down transitions once to separate", ExitScale);
		Check(EnterScale > ExitScale, "scale hysteresis has non-zero gap", EnterScale - ExitScale);
	}

	// Clamping and degenerate inputs.
	Check(!ShouldCombineRideStats(0.f, 720.f, 100.f, false, false), "zero width is safe");
	Check(!ShouldCombineRideStats(1280.f, 0.f, 100.f, false, false), "zero height is safe");
	Check(ShouldCombineRideStats(1920.f, 1080.f, 200.f, false, false) ==
	          ShouldCombineRideStats(1920.f, 1080.f, 125.f, false, false),
	      "HudScale above 125 clamps");
	Check(ShouldCombineRideStats(1280.f, 720.f, 40.f, false, false) ==
	          ShouldCombineRideStats(1280.f, 720.f, 70.f, false, false),
	      "HudScale below 70 clamps");

	const FHudCorridor C1080 = MeasureHudCorridor(1920.f, 1080.f, 100.f, false);
	Check(std::fabs(C1080.LeftEnd - 258.f) < 1e-3f, "1080p LeftEnd matches HUD panels", C1080.LeftEnd);
	Check(std::fabs(C1080.CorridorUnits - 906.22f) < 0.1f, "1080p CorridorUnits matches HUD panels",
	      C1080.CorridorUnits);

	std::printf(Failures ? "%d failed\n" : "all passed\n", Failures);
	return Failures ? 1 : 0;
}
