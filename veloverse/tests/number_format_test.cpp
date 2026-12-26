// Checks NumberFormat.h without the engine. Run with tests/run.sh.
#include "NumberFormat.h"

#include <cstdio>
#include <string>

using Veloverse::FormatDistance;
using Veloverse::FormatThousands;
using Veloverse::ReviewDistancePlaces;

static int Failures = 0;

static void Check(const std::string& Got, const char* Want, const char* What)
{
	const bool Ok = Got == Want;
	std::printf("%s %s (got \"%s\", want \"%s\")\n", Ok ? "ok  " : "FAIL", What, Got.c_str(), Want);
	Failures += Ok ? 0 : 1;
}

int main()
{
	Check(FormatThousands(0), "0", "zero integer");
	Check(FormatThousands(0, 1), "0.0", "zero 1 place");
	Check(FormatThousands(42.3, 1), "42.3", "small decimal");
	Check(FormatThousands(999.9, 1), "999.9", "just below thousand");
	Check(FormatThousands(999.96, 1), "1,000.0", "rounds across thousand");
	Check(FormatThousands(1000), "1,000", "exact thousand");
	Check(FormatThousands(1140), "1,140", "four-digit integer");
	Check(FormatThousands(1924.5, 1), "1,924.5", "stats distance with comma");
	Check(FormatThousands(1234567.89, 2), "1,234,567.89", "millions with two decimals");
	Check(FormatThousands(-0.01, 1), "0.0", "no negative zero");
	Check(FormatThousands(-1234.5, 1), "-1,234.5", "negative with comma");
	Check(FormatThousands(-1500), "-1,500", "negative integer with comma");
	// Metric distances below and above 1,000 km.
	Check(FormatDistance(0.0, false), "0.0 km", "zero km");
	Check(FormatDistance(42300.0, false), "42.3 km", "normal ride km");
	Check(FormatDistance(999940.0, false), "999.9 km", "just below 1,000 km");
	Check(FormatDistance(999960.0, false), "1,000.0 km", "rounds across 1,000 km");
	Check(FormatDistance(1000000.0, false, 0), "1,000 km", "exact 1,000 km integer");
	Check(FormatDistance(1924500.0, false), "1,924.5 km", "long ride km with comma");
	Check(FormatDistance(1924500.0, false, 2), "1,924.50 km", "long ride km 2 places");
	// Imperial distances below and above 1,000 mi.
	Check(FormatDistance(0.0, true), "0.0 mi", "zero mi");
	Check(FormatDistance(42300.0, true), "26.3 mi", "normal ride mi");
	Check(FormatDistance(1609000.0, true), "999.8 mi", "just below 1,000 mi");
	Check(FormatDistance(1609280.0, true), "1,000.0 mi", "rounds across 1,000 mi");
	Check(FormatDistance(1609344.0, true, 0), "1,000 mi", "exact 1,000 mi integer");
	Check(FormatDistance(1924500.0, true), "1,195.8 mi", "long ride mi with comma");
	Check(FormatDistance(1924500.0, true, 2), "1,195.83 mi", "long ride mi 2 places");
	// Review summary decimal places.
	Check(std::to_string(ReviewDistancePlaces(42.3)), "2", "normal review uses 2 places");
	Check(std::to_string(ReviewDistancePlaces(999.99)), "2", "just below 1,000 uses 2 places");
	Check(std::to_string(ReviewDistancePlaces(999.995)), "1", "rounds to 1,000 uses 1 place");
	Check(std::to_string(ReviewDistancePlaces(1000.0)), "1", "exact 1,000 uses 1 place");
	Check(std::to_string(ReviewDistancePlaces(1924.5)), "1", "long ride uses 1 place");
	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
