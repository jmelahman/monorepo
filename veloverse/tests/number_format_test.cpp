// Checks NumberFormat.h without the engine. Run with tests/run.sh.
#include "NumberFormat.h"

#include <cstdio>
#include <string>

using Veloverse::FormatThousands;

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
	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
