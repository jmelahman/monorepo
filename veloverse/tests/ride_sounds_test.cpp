// Which bike loop plays and how loud, when the spindown starts and when the countdown ticks.
#include "RideSounds.h"

#include <cstdio>
#include <cstdlib>

using namespace Veloverse::Sounds;

#define CHECK(X)                                                            \
	do                                                                      \
	{                                                                       \
		if (!(X))                                                           \
		{                                                                   \
			std::fprintf(stderr, "FAILED line %d: %s\n", __LINE__, #X);     \
			std::exit(1);                                                   \
		}                                                                   \
	} while (0)

int main()
{
	// Under load: the pedal loop alone, louder with power, faster with cadence.
	const FBikeTargets Easy = BikeTargets(7.f, 70.f, 100.f, true);
	const FBikeTargets Hard = BikeTargets(9.f, 95.f, 300.f, true);
	CHECK(Easy.bPedaling && !Easy.bCoasting && Easy.Coast == 0.f);
	CHECK(Hard.Pedal > Easy.Pedal && Hard.PedalRate > Easy.PedalRate);
	CHECK(BikeTargets(9.f, 200.f, 2000.f, true).Pedal <= 1.4f);
	CHECK(BikeTargets(9.f, 200.f, 2000.f, true).PedalRate <= 1.2f);

	// Coasting: the coast and ticking loops alone.
	const FBikeTargets Coast = BikeTargets(8.f, 0.f, 0.f, true);
	CHECK(Coast.bCoasting && !Coast.bPedaling && Coast.Coast == 1.f && Coast.Pedal == 0.f);
	CHECK(BikeTargets(1.f, 0.f, 0.f, true).Coast == 0.f);
	// Paused or on the menu: nothing.
	const FBikeTargets Paused = BikeTargets(8.f, 80.f, 200.f, false);
	CHECK(Paused.Pedal == 0.f && Paused.Coast == 0.f);

	// Rolling to a stop fires once.
	{
		FSpindown S;
		int Fired = 0;
		for (float V = 8.f; V > 0.f; V -= 0.1f)
		{
			Fired += S.Update(V, 0.f, true);
		}
		CHECK(Fired == 1);
		CHECK(!S.Update(0.f, 0.f, true));
	}
	// Never rolled fast enough, still pedalling, paused, or jumped: no spindown.
	{
		FSpindown S;
		CHECK(!S.Update(2.5f, 0.f, true) && !S.Update(1.9f, 0.f, true));
		CHECK(!S.Update(5.f, 0.f, true) && !S.Update(2.5f, 60.f, true) && !S.Update(1.9f, 60.f, true));
		// ...but stopping the legs below the threshold still counts.
		CHECK(S.Update(1.5f, 0.f, true));
		CHECK(!S.Update(5.f, 0.f, true) && !S.Update(0.f, 0.f, false) && !S.Update(0.f, 0.f, true));
		CHECK(!S.Update(9.f, 0.f, true) && !S.Update(0.f, 0.f, true));
	}

	// The countdown ticks 5..1, once each, over many frames a second.
	{
		FCountdown C;
		int Ticks = 0, Expect = 5;
		for (double Left = 8.0; Left > 0.0; Left -= 1.0 / 60.0)
		{
			if (const int Second = C.Update(0, Left))
			{
				CHECK(Second == Expect--);
				++Ticks;
			}
		}
		CHECK(Ticks == 5);
		// The next step ticks again, a short one from its own length.
		CHECK(C.Update(1, 3.0) == 3 && C.Update(1, 2.9) == 0 && C.Update(1, 2.0) == 2);
		CHECK(C.Update(2, 30.0) == 0);
		C.Reset();
		CHECK(C.Update(1, 2.0) == 2);
	}

	// The pedal loop's gain stops rising in a sprint.
	CHECK(PedalLoopGain(0.f) == 0.f && PedalLoopGain(1.f) == PedalGain);
	CHECK(PedalLoopGain(1.4f) == PedalLoopGain(1.2f));

	// Lap line and segment starts.
	{
		FLapStart L;
		CHECK(!L.Update(990.0, 1000.0, 0).bLap);
		CHECK(!L.Update(999.0, 1000.0, 0).bLap);
		CHECK(L.Update(1001.0, 1000.0, 0).bLap);
		CHECK(!L.Update(1010.0, 1000.0, 0).bLap);
		CHECK(L.Update(1020.0, 1000.0, 1).bSegment);
		CHECK(!L.Update(1030.0, 1000.0, 1).bSegment);
		// A jump over the line, a new route or one that doesn't loop: no lap.
		CHECK(!L.Update(2500.0, 1000.0, 1).bLap);
		CHECK(!L.Update(2999.0, 1000.0, 1).bLap && !L.Update(3001.0, 1500.0, 1).bLap);
		CHECK(!L.Update(99.0, 0.0, 1).bLap && !L.Update(101.0, 0.0, 1).bLap);
	}

	std::puts("ride sounds: ok");
	return 0;
}
