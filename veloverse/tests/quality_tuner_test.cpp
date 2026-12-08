// Checks QualityTuner.h without the engine. Run with tests/run.sh.
#include "QualityTuner.h"

#include <cstdio>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

// Rides Seconds at a steady Fps, every tenth frame at SlowFps; returns the first verdict that isn't
// Hold, or Hold.
static ETune Ride(FQualityTuner& T, double Seconds, double Fps, double SlowFps = 0.0,
                  double MinFps = FQualityTuner::Floor)
{
	SlowFps = SlowFps > 0.0 ? SlowFps : Fps;
	double Ridden = 0.0;
	for (int I = 0; Ridden < Seconds; ++I)
	{
		const double Dt = 1.0 / (I % 10 == 9 ? SlowFps : Fps);
		Ridden += Dt;
		const ETune V = T.Add(Dt, MinFps);
		if (V != ETune::Hold)
		{
			return V;
		}
	}
	return ETune::Hold;
}

int main()
{
	Check(UpscalingFor(0) == 3 && UpscalingFor(1) == 2 && UpscalingFor(2) == 1 && UpscalingFor(3) == 1,
	      "Low upscales most");

	FQualityTuner Slow;
	Check(Ride(Slow, 39.0, 20.0) == ETune::Hold, "no verdict before the grace and a window");
	Check(Ride(Slow, 2.0, 20.0) == ETune::Down, "20 fps steps down", Slow.SlowFps);

	FQualityTuner Stutter;
	Check(Ride(Stutter, 45.0, 40.0, 22.0) == ETune::Down, "40 fps with 22 fps slow frames steps down",
	      Stutter.SlowFps);

	FQualityTuner Fine;
	Check(Ride(Fine, 41.0, 26.0) == ETune::Hold, "26 fps holds (above 25 fps floor)", Fine.SlowFps);
	Check(Ride(Fine, 6 * 30.0, 33.0) == ETune::Settled, "three minutes at 33 fps settle", Fine.Good);

	FQualityTuner MedLow;
	Check(Ride(MedLow, 41.0, 22.0, 0.0, FQualityTuner::LowFloor) == ETune::Hold,
	      "22 fps holds on Medium (above 20 fps Low floor)", MedLow.SlowFps);
	Check(Ride(MedLow, 41.0, 18.0, 0.0, FQualityTuner::LowFloor) == ETune::Down,
	      "18 fps steps down from Medium to Low", MedLow.SlowFps);

	FQualityTuner Fast;
	Check(Ride(Fast, 45.0, 90.0) == ETune::Up, "90 fps steps up", Fast.SlowFps);
	Check(Ride(Fast, 45.0, 24.0) == ETune::Down, "then 24 fps steps back down");
	Check(!Fast.bMayRise, "and won't rise again");
	Check(Ride(Fast, 45.0, 90.0) == ETune::Hold, "so 90 fps now holds");

	FQualityTuner Hitch;
	Hitch.Add(5.0); // a load
	Check(Ride(Hitch, 41.0, 33.0) == ETune::Hold, "a 5 s hitch is ignored", Hitch.SlowFps);

	std::printf("%s\n", Failures ? "FAILED" : "all passed");
	return Failures ? 1 : 0;
}
