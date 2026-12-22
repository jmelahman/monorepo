#include "RideSky.h"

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

int main()
{
	using Veloverse::KeepsLevelSky;
	Check(KeepsLevelSky(true, 0, 0), "a plain automated ride keeps the level's light");
	Check(!KeepsLevelSky(true, 0, 3), "-RideWeather alone applies");
	Check(!KeepsLevelSky(true, 3, 0), "-RideTimeOfDay alone applies");
	Check(!KeepsLevelSky(true, 2, 1), "both apply");
	Check(!KeepsLevelSky(false, 0, 0), "a player's ride has its own sky");
	std::printf("ride_sky: ok\n");
}
