// The line a bike rolls along: it runs smooth over points rounded to 1 cm, and its heading is the
// way it goes.
#include "LineFit.h"

#include <algorithm>
#include <cstdio>
#include <cstdlib>

using namespace Veloverse;

#define CHECK(X)                                                            \
	do                                                                      \
	{                                                                       \
		if (!(X))                                                           \
		{                                                                   \
			std::fprintf(stderr, "FAILED line %d: %s\n", __LINE__, #X);     \
			std::exit(1);                                                   \
		}                                                                   \
	} while (0)

namespace
{
constexpr double Degrees = 57.29577951308232;

// Points 100 cm apart round a bend of RadiusCm, rounded to a centimetre as routes.json's are.
auto Bend(double RadiusCm)
{
	return [RadiusCm](int I, double& X, double& Y)
	{
		const double A = I * 100.0 / RadiusCm + 0.3;
		X = std::round(RadiusCm * std::sin(A));
		Y = std::round(RadiusCm * (1.0 - std::cos(A)));
	};
}

// The most the line strays from the bend, in cm, and its heading from the way it goes, in degrees.
void Ride(double RadiusCm, double& Off, double& Slip)
{
	const auto Points = Bend(RadiusCm);
	Off = Slip = 0.0;
	for (int Step = 0; Step < 2000; ++Step)
	{
		const double S = Step * 0.05;
		const int I = int(S);
		const FLineFit Here = FitLine(Points, I, S - I);
		Off = std::max(Off, std::abs(std::hypot(Here.X, Here.Y - RadiusCm) - RadiusCm));
		const double Next = S + 0.01;
		const FLineFit Then = FitLine(Points, int(Next), Next - int(Next));
		const double Way = std::atan2(Then.Y - Here.Y, Then.X - Here.X) - std::atan2(Here.DY, Here.DX);
		Slip = std::max(Slip, std::abs(std::remainder(Way, 2.0 * 3.14159265358979323846)) * Degrees);
	}
}
} // namespace

int main()
{
	double Off = 0.0, Slip = 0.0;
	// A nearly straight road: the rounding's half centimetre is gone and the wheel never slips.
	Ride(200000.0, Off, Slip);
	CHECK(Off < 0.45);
	CHECK(Slip < 0.02);
	// An ordinary bend, and the tightest hairpin: it stays on its line.
	Ride(3000.0, Off, Slip);
	CHECK(Off < 1.5);
	CHECK(Slip < 0.05);
	Ride(1000.0, Off, Slip);
	CHECK(Off < 3.0);

	// Exact points on a straight come back exactly.
	const FLineFit Straight = FitLine([](int I, double& X, double& Y) { X = 100.0 * I; Y = 50.0 * I; }, 7, 0.25);
	CHECK(std::abs(Straight.X - 725.0) < 1e-6 && std::abs(Straight.Y - 362.5) < 1e-6);
	CHECK(std::abs(Straight.DX - 100.0) < 1e-6 && std::abs(Straight.DY - 50.0) < 1e-6);
	std::puts("line fit ok");
}
