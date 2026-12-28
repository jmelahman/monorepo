#include "RideBirds.h"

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
	namespace Birds = Veloverse::Birds;

	Check(Birds::Woods(1.f, 1200.f) == 1.f, "the forest inland of the roundabout");
	Check(Birds::Woods(0.3f, 1200.f) == 0.f, "a downtown street");
	Check(Birds::Woods(1.f, 150.f) == 0.f, "trees by the harbour");

	Check(Birds::Level(true, 0.f, 1.f, 1.f) == 1.f, "no town hush in the woods");
	Check(Birds::Level(true, 0.f, 1.f, 0.f) == 0.f, "the town is quiet");
	Check(Birds::Level(false, 0.35f, 1.f, 1.f) == 0.35f, "other places keep their own level");
	Check(Birds::Level(true, 0.f, 0.f, 1.f) == 0.f, "none at night");

	Check(Birds::Gap(Birds::Forest, 1.f, 0.f) == 3.5f && Birds::Gap(Birds::Forest, 1.f, 1.f) == 9.f,
	      "a call every 3.5 to 9 s by day");
	Check(Birds::Gap(Birds::Forest, 0.5f, 0.f) == 7.f, "half as many in the evening");
	Check(Birds::Gap(Birds::Sparse, 1.f, 0.f) == 20.f, "sparse elsewhere");

	for (int Last = 0; Last < 6; ++Last)
	{
		for (unsigned R = 0; R < 60; ++R)
		{
			const int P = Birds::Pick(6, Last, R);
			Check(P >= 0 && P < 6 && P != Last, "never the same call twice running");
		}
	}
	Check(Birds::Pick(1, 0, 7u) == 0, "one recording repeats");

	std::printf("ride_birds: ok\n");
	return 0;
}
