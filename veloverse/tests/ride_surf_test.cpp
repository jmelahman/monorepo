#include "RideSurf.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>

static void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::printf("FAIL: %s\n", What);
		std::exit(1);
	}
}

static bool Near(float Gain, float Db)
{
	return std::fabs(20.f * std::log10(Gain) - Db) < 0.1f;
}

int main()
{
	namespace Surf = Veloverse::Surf;

	// Distance, on open ground at sea level.
	Check(Surf::Gain(0.f, 0.f, 0.f) == 1.f, "full at the water's edge");
	Check(Surf::Gain(40.f, 0.f, 0.f) == 1.f, "full on the open shore");
	Check(Near(Surf::Gain(50.f, 0.f, 0.f), -1.9f), "50 m");
	Check(Near(Surf::Gain(100.f, 0.f, 0.f), -8.0f), "100 m");
	Check(Near(Surf::Gain(150.f, 0.f, 0.f), -13.6f), "150 m");
	Check(Surf::Gain(220.f, 0.f, 0.f) == 0.f, "silent at 220 m");
	Check(Surf::Gain(510.f, 0.f, 0.f) == 0.f, "and beyond");

	// Height counts in the distance, and cliffs take the rest.
	Check(Surf::Gain(30.f, 23.f, 0.f) < Surf::Gain(30.f, 0.f, 0.f), "quieter up a cliff");
	Check(Surf::Gain(0.f, 75.f, 0.f) == 0.f, "none from 75 m up");
	Check(Surf::Gain(0.f, -3.f, 0.f) == 1.f, "below sea level is sea level");

	// Trees.
	Check(Surf::Gain(20.f, 0.f, 0.15f) == 1.f, "open ground keeps it all");
	Check(Surf::Gain(20.f, 0.f, 0.45f) < 0.7f, "a wood's edge takes some");
	Check(Near(Surf::Gain(20.f, 0.f, 0.75f), -12.f), "deep woods take 12 dB");
	Check(Surf::Gain(20.f, 0.f, 1.f) == Surf::Gain(20.f, 0.f, 0.75f), "and no more");

	// Never a jump, and never louder further off or among more trees.
	for (int M = 0; M < 300; ++M)
	{
		const float Here = Surf::DistanceGain(static_cast<float>(M));
		const float Next = Surf::DistanceGain(static_cast<float>(M + 1));
		Check(Next <= Here && Here - Next < 0.04f, "smooth with distance");
	}
	for (int P = 0; P < 100; ++P)
	{
		const float Here = Surf::TreeGain(P / 100.f);
		const float Next = Surf::TreeGain((P + 1) / 100.f);
		Check(Next <= Here && Here - Next < 0.03f, "smooth with trees");
	}

	// The boundary: coast to 1000 m, woods to 2000 m, coast to 3000 m.
	const Surf::FStretch Route[] = {{0.0, true}, {1000.0, false}, {2000.0, true}};
	auto At = [&](double M, bool bLoop) { return Surf::BoundaryGain(Route, 3, M, 3000.0, bLoop); };
	Check(At(500.0, false) == 1.f, "full well inside the coast");
	Check(At(750.0, false) == 1.f, "the fade starts 250 m out");
	Check(std::fabs(At(875.0, false) - 0.5f) < 0.001f, "half way");
	Check(At(1000.0, false) == 0.f && At(1500.0, false) == 0.f, "none in the woods");
	Check(At(2000.0, false) == 0.f && At(2250.0, false) == 1.f, "and back the same way");
	Check(At(10.0, false) == 1.f && At(2990.0, false) == 1.f, "an open route's ends are not boundaries");
	for (int M = 0; M < 3000; ++M)
	{
		Check(std::fabs(At(M + 1, true) - At(M, true)) < 0.01f, "no step along a loop");
	}

	// A loop whose last stretch is woods: the start is a boundary too.
	const Surf::FStretch Wrap[] = {{0.0, true}, {1000.0, false}};
	Check(Surf::BoundaryGain(Wrap, 2, 0.0, 2000.0, true) == 0.f, "wraps to the woods behind");
	Check(Surf::BoundaryGain(Wrap, 2, 125.0, 2000.0, true) == 0.5f, "and fades in from them");

	// A route that starts in the woods, and one that is all coast or has no stretches.
	const Surf::FStretch Woods[] = {{50.0, false}, {1000.0, true}};
	Check(Surf::BoundaryGain(Woods, 2, 10.0, 3000.0, false) == 0.f, "the first stretch covers the start");
	Check(Surf::BoundaryGain(Route, 1, 10.0, 3000.0, true) == 1.f, "all coast");
	Check(Surf::BoundaryGain(nullptr, 0, 10.0, 3000.0, true) == 1.f, "no stretches");

	std::printf("ride_surf: ok\n");
}
