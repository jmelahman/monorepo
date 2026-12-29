// Checks ScreenResolutions.h without the engine: fallback, dedupe, sorting, and stepping.
#include "ScreenResolutions.h"

#include <cstdio>
#include <cstdlib>
#include <vector>

using namespace Veloverse::ScreenResolutions;

#define CHECK(X)                                                        \
	do                                                                  \
	{                                                                   \
		if (!(X))                                                       \
		{                                                               \
			std::fprintf(stderr, "FAILED line %d: %s\n", __LINE__, #X); \
			std::exit(1);                                               \
		}                                                               \
	} while (0)

int main()
{
	// Empty supported list falls back to the 5 standard resolutions and includes current/desktop.
	{
		const auto List = BuildList({}, {1920, 1080}, {1920, 1080});
		CHECK(List.size() == 5);
		CHECK((List[0] == FRes{1280, 720}));
		CHECK((List[1] == FRes{1600, 900}));
		CHECK((List[2] == FRes{1920, 1080}));
		CHECK((List[3] == FRes{2560, 1440}));
		CHECK((List[4] == FRes{3840, 2160}));
		CHECK(FindIndex(List, {1920, 1080}) == 2);
	}

	// Custom current and desktop resolutions are always included, sorted ascending, and deduplicated.
	{
		const auto List = BuildList({}, {1440, 900}, {3440, 1440});
		CHECK(List.size() == 7);
		CHECK((List[0] == FRes{1280, 720}));
		CHECK((List[1] == FRes{1440, 900}));
		CHECK((List[2] == FRes{1600, 900}));
		CHECK((List[3] == FRes{1920, 1080}));
		CHECK((List[4] == FRes{2560, 1440}));
		CHECK((List[5] == FRes{3440, 1440}));
		CHECK((List[6] == FRes{3840, 2160}));
		CHECK(FindIndex(List, {1440, 900}) == 1);
		CHECK(FindIndex(List, {3440, 1440}) == 5);
	}

	// Non-empty supported list is filtered, deduplicated, and sorted ascending by (X, Y).
	{
		const std::vector<FRes> Supported = {
			{2560, 1440}, {0, 0}, {-100, 720}, {1280, 1024}, {1280, 720}, {2560, 1440}, {1920, 1080},
		};
		const auto List = BuildList(Supported, {1280, 720}, {1920, 1200});
		CHECK(List.size() == 5);
		CHECK((List[0] == FRes{1280, 720}));
		CHECK((List[1] == FRes{1280, 1024}));
		CHECK((List[2] == FRes{1920, 1080}));
		CHECK((List[3] == FRes{1920, 1200}));
		CHECK((List[4] == FRes{2560, 1440}));
	}

	// All-invalid supported list falls back to the standard list.
	{
		const auto List = BuildList({{0, 720}, {1920, -1}}, {0, 0}, {0, 0});
		CHECK(List.size() == 5);
		CHECK((List[0] == FRes{1280, 720}));
		CHECK((List[4] == FRes{3840, 2160}));
	}

	// FindIndex picks closest match when target isn't in the list, and 0 for empty list.
	{
		CHECK(FindIndex({}, {1920, 1080}) == 0);
		const auto List = StandardResolutions();
		CHECK(FindIndex(List, {1900, 1080}) == 2);
		CHECK(FindIndex(List, {640, 480}) == 0);
		CHECK(FindIndex(List, {5120, 2880}) == 4);
	}

	// StepIndex clamps cleanly to valid bounds.
	CHECK(StepIndex(0, -1, 5) == 0);
	CHECK(StepIndex(0, 1, 5) == 1);
	CHECK(StepIndex(4, 1, 5) == 4);
	CHECK(StepIndex(4, -1, 5) == 3);
	CHECK(StepIndex(0, 1, 0) == 0);

	std::puts("ok   screen resolutions");
	return 0;
}
