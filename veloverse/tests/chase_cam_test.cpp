// The camera behind the bike: further back with speed, and on a descent high enough to see the
// road ahead over the rider with the bike still in the frame.
#include "ChaseCam.h"

#include <cstdio>
#include <cstdlib>

using namespace Veloverse::Chase;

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
struct FSeen
{
	double OverRoad;  // cm from the camera down to the road under it
	double Wheels;    // the rear tyre's foot: 0 the frame's middle, 1 its bottom edge
	double RoadAgain; // m ahead of the rider where the road shows over the helmet
};

// RidePawn.cpp's sums on an even slope: Grade is rise over run, Scale the descent's share.
FSeen See(double Kmh, double Grade, double Scale)
{
	const double Speed = Kmh / 3.6, Slope = std::atan(Grade) / Radians;
	const FSpeed S = WithSpeed(Speed);
	const FDescent D = OnDescent(-Slope * Scale, Speed, 532.8 + S.Pull);
	const double Look = ((Slope * 0.6 - 3.0) * 0.35 - 2.0 - D.Tilt) * Radians;
	const double Back = (532.8 + S.Pull + D.Pull) * std::cos(Look);
	const double Up = 162.0 - (532.8 + S.Pull + D.Pull) * std::sin(Look) + D.Lift;
	const double Half = std::tan((61.0 + S.Widen) / 2.0 * Radians) * 9.0 / 16.0;
	FSeen Out;
	Out.OverRoad = Up + Back * Grade;
	Out.Wheels = std::tan(std::atan2(Up + 81.0 * Grade, Back - 81.0) + Look) / Half;
	Out.RoadAgain = 1e9;
	for (int M = 1; M < 400; ++M)
	{
		if ((Up - M * 100.0 * Grade) / (Back + M * 100.0) < (Up - 155.0) / Back)
		{
			Out.RoadAgain = M;
			break;
		}
	}
	return Out;
}
} // namespace

int main()
{
	// Further back and wider all the way up, most of it from 35 to 70 km/h, and never in a jump.
	FSpeed Last = WithSpeed(0.0);
	CHECK(Last.Pull == 0.0 && Last.Widen == 0.0);
	for (double Kmh = 0.5; Kmh < 100.0; Kmh += 0.5)
	{
		const FSpeed S = WithSpeed(Kmh / 3.6);
		CHECK(S.Pull >= Last.Pull && S.Pull - Last.Pull < 8.0);
		CHECK(S.Widen >= Last.Widen && S.Widen - Last.Widen < 0.25);
		Last = S;
	}
	CHECK(WithSpeed(70.0 / 3.6).Pull - WithSpeed(35.0 / 3.6).Pull > 280.0);
	CHECK(WithSpeed(70.0 / 3.6).Widen - WithSpeed(35.0 / 3.6).Widen > 8.0);

	// Flat and uphill, the descent does nothing.
	for (const double Dip : {0.0, -5.0})
	{
		const FDescent D = OnDescent(Dip, 15.0, 700.0);
		CHECK(D.Tilt == 0.0 && D.Pull == 0.0 && D.Lift == 0.0);
	}

	// Without it a steep descent hides the road behind the rider; with it the road shows close by,
	// the camera is higher over the road than on the flat, and the bike is still in the frame.
	CHECK(See(70.0, -0.12, 0.0).OverRoad < 155.0);
	CHECK(See(70.0, -0.12, 0.0).RoadAgain > 100.0);
	for (const double Kmh : {20.0, 35.0, 50.0, 70.0})
	{
		for (const double Grade : {-0.05, -0.08, -0.12, -0.16})
		{
			const FSeen S = See(Kmh, Grade, 1.0);
			std::printf("%3.0f km/h %4.0f%%: %3.0f cm over the road, wheels %.2f, road from %2.0f m\n", Kmh,
			            Grade * 100.0, S.OverRoad, S.Wheels, S.RoadAgain);
			CHECK(S.OverRoad > See(Kmh, 0.0, 1.0).OverRoad - 1.0);
			CHECK(S.OverRoad < 320.0);
			CHECK(S.RoadAgain <= See(20.0, 0.0, 1.0).RoadAgain + 2.0); // as soon as on the flat
			CHECK(S.Wheels < 1.08);
		}
	}
	std::puts("chase cam ok");
}
