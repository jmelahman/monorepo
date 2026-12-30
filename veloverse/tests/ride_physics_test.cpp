// Checks RidePhysics.h without the engine: g++ -std=c++20 -I../Veloverse/Source/Veloverse/Public.
// Run with tests/run.sh.
#include "PacerGroup.h"
#include "RidePhysics.h"
#include "RideBeach.h"

#include <cmath>
#include <cstdio>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

// Rides Watts on Grade for Seconds from a standstill, in the pawn's 1/120 s steps.
static double Ride(double Watts, double Grade, double Seconds, double Start = 0.0)
{
	const FRider Rider;
	double Speed = Start;
	for (double T = 0.0; T < Seconds; T += 1.0 / 120.0)
	{
		Speed = Step(Rider, Speed, Watts, Grade, 1.0 / 120.0);
	}
	return Speed;
}

// The same ride with Trainer difficulty Feel (0..1); Feel only gates the ~3 mph floor (<= 0.5).
static double RideWithFloor(double Watts, double Grade, double Feel, double Seconds = 120.0, double Start = 0.0)
{
	const FRider Rider;
	double Speed = Start;
	for (double T = 0.0; T < Seconds; T += 1.0 / 120.0)
	{
		Speed = StepWithFloor(Rider, Speed, Watts, Grade, 1.0 / 120.0, Feel);
	}
	return Speed;
}

// True road-grade climbing speed across 0%, 50%, 55%, and 100% difficulty, with the ~3 mph
// anti-stall floor active only when Feel <= 0.5 while pedalling on flat or uphill.
static void AntiStallAndRealClimbs()
{
	const FRider Rider;
	const double FloorMph = EasyClimbSpeed * 3600.0 / 1609.344;
	const double FloorKmh = EasyClimbSpeed * 3.6;
	Check(std::abs(FloorMph - 3.0) < 1e-6, "anti-stall floor is 3.0 mph", FloorMph);

	struct FCase
	{
		double Feel, Grade, Watts, Kmh; // settled speed from standstill; 0 is stopped
	};
	const FCase Cases[] = {
		// <= 50%: true road grade above floor, ~3 mph anti-stall floor below it
		{0.0, 0.05, 80.0, 5.4},
		{0.0, 0.10, 80.0, FloorKmh},
		{0.0, 0.15, 80.0, FloorKmh},
		{0.0, 0.04, 130.0, 10.09},
		{0.0, 0.06, 130.0, 7.40},
		{0.0, 0.08, 130.0, 5.80},
		{0.0, 0.10, 130.0, FloorKmh},
		{0.0, 0.05, 300.0, 17.7},
		{0.0, 0.10, 300.0, 10.7},
		{0.0, 0.15, 300.0, 7.5},
		{0.5, 0.05, 80.0, 5.4},
		{0.5, 0.10, 80.0, FloorKmh},
		{0.5, 0.15, 80.0, FloorKmh},
		{0.5, 0.04, 130.0, 10.09},
		{0.5, 0.06, 130.0, 7.40},
		{0.5, 0.08, 130.0, 5.80},
		{0.5, 0.10, 130.0, FloorKmh},
		{0.5, 0.05, 300.0, 17.7},
		{0.5, 0.10, 300.0, 10.7},
		{0.5, 0.15, 300.0, 7.5},
		// > 50%: true road grade with NO anti-stall floor (can stall to 0)
		{0.55, 0.05, 80.0, 5.4},
		{0.55, 0.10, 80.0, 0.0},
		{0.55, 0.15, 80.0, 0.0},
		{0.55, 0.04, 130.0, 10.09},
		{0.55, 0.06, 130.0, 7.40},
		{0.55, 0.08, 130.0, 5.80},
		{0.55, 0.10, 130.0, 4.76},
		{0.55, 0.05, 300.0, 17.7},
		{0.55, 0.10, 300.0, 10.7},
		{0.55, 0.15, 300.0, 7.5},
		{1.0, 0.05, 80.0, 5.4},
		{1.0, 0.10, 80.0, 0.0},
		{1.0, 0.15, 80.0, 0.0},
		{1.0, 0.04, 130.0, 10.09},
		{1.0, 0.06, 130.0, 7.40},
		{1.0, 0.08, 130.0, 5.80},
		{1.0, 0.10, 130.0, 4.76},
		{1.0, 0.05, 300.0, 17.7},
		{1.0, 0.10, 300.0, 10.7},
		{1.0, 0.15, 300.0, 7.5},
	};
	for (const FCase& C : Cases)
	{
		const double Kmh = RideWithFloor(C.Watts, C.Grade, C.Feel) * 3.6;
		char What[96];
		std::snprintf(What, sizeof(What), "%.0f%% difficulty, %.0f W up %.0f%%: %.2f km/h", C.Feel * 100.0, C.Watts,
		              C.Grade * 100.0, C.Kmh);
		Check(C.Kmh == 0.0 ? Kmh == 0.0 : std::abs(Kmh - C.Kmh) < 0.15, What, Kmh);
		Check(C.Kmh == 0.0 || std::abs(SteadySpeedWithFloor(Rider, C.Watts, C.Grade, C.Feel) * 3.6 - Kmh) < 0.2,
		      "  the estimate agrees", SteadySpeedWithFloor(Rider, C.Watts, C.Grade, C.Feel) * 3.6);
	}
	// Above the floor, speed is bit-for-bit identical across 0%, 50%, 55%, and 100% difficulty.
	for (const double Grade : {0.0, 0.04, 0.06, 0.08})
	{
		const double Ref = RideWithFloor(130.0, Grade, 1.0, 120.0, 2.0);
		for (const double Feel : {0.0, 0.5, 0.55})
		{
			const double Got = RideWithFloor(130.0, Grade, Feel, 120.0, 2.0);
			Check(std::abs(Got - Ref) < 1e-9, "above floor, difficulty never changes speed", Got * 3.6);
		}
	}
	// Floor gating at the 50% boundary: 0.5 holds ~3 mph; 0.55 and 1.0 come to a stop.
	const double Floor50 = RideWithFloor(120.0, 0.15, 0.5, 60.0, 5.0) * 3.6;
	Check(std::abs(Floor50 - FloorKmh) < 0.05, "50%: 120 W up 15% holds ~3 mph", Floor50);
	const double Stop55 = RideWithFloor(120.0, 0.15, 0.55, 60.0, 5.0);
	Check(Stop55 == 0.0, "55%: 120 W up 15% stops", Stop55);
	const double Stop100 = RideWithFloor(120.0, 0.15, 1.0, 60.0, 5.0);
	Check(Stop100 == 0.0, "100%: 120 W up 15% stops", Stop100);
	// Very low power holds ~3 mph at <= 50%, and stops above 50%; zero power always stops.
	for (const double Feel : {0.0, 0.5})
	{
		const double Tiny = RideWithFloor(1.0, 0.30, Feel) * 3.6;
		Check(std::abs(Tiny - FloorKmh) < 0.05, "<=50%: 1 W up 30% holds ~3 mph", Tiny);
		const double Flat = RideWithFloor(1.0, 0.0, Feel) * 3.6;
		Check(std::abs(Flat - FloorKmh) < 0.05, "<=50%: 1 W on the flat holds ~3 mph", Flat);
		const double Idle = RideWithFloor(0.0, 0.10, Feel, 60.0, 5.0);
		Check(Idle == 0.0, "<=50%: 0 W uphill still comes to a stop", Idle);
	}
	for (const double Feel : {0.55, 1.0})
	{
		const double Tiny = RideWithFloor(1.0, 0.30, Feel);
		Check(Tiny == 0.0, ">50%: 1 W up 30% stops", Tiny);
		const double Idle = RideWithFloor(0.0, 0.15, Feel, 60.0, 5.0);
		Check(Idle == 0.0, ">50%: 0 W up 15% stops", Idle);
	}
	// Gentle pickup from standstill when floor is active.
	const double First = RideWithFloor(100.0, 0.15, 0.5, 1.0);
	Check(First > 0.5 && First < 1.3 * EasyClimbPickup, "50%: the first second is gentle", First);
	// Downhill and coasting are always pure physics regardless of difficulty.
	for (const double Feel : {0.0, 0.5, 0.55, 1.0})
	{
		const double Down = RideWithFloor(100.0, -0.08, Feel);
		Check(std::abs(Down - Ride(100.0, -0.08, 120.0)) < 1e-9, "downhill is the real physics", Down * 3.6);
		const double DownCoast = RideWithFloor(0.0, -0.05, Feel);
		Check(std::abs(DownCoast - Ride(0.0, -0.05, 120.0)) < 1e-9, "coasting downhill is the real physics",
		      DownCoast * 3.6);
	}
}

// How far the pacers get up a 15% road in a minute.
static double PacerMetres(double Feel)
{
	FPacerGroup Pacers;
	FPacerConfig Cfg;
	Cfg.Mode = 1;
	Cfg.TargetWkg = 1.0f;
	Cfg.bDynamic = false;
	Pacers.Init(Cfg, 0.0, 1000000.0, false, 0.15, false, Feel);
	for (int I = 0; I < 60 * 120; ++I)
	{
		Pacers.Step(1.0 / 120.0, 1000000.0, false, 0.0, 0.f, 0.0, [](double) { return 0.15; }, Feel);
	}
	return Pacers.LeaderDistCm() / 100.0 - 3.5; // it starts 3.5 m ahead
}

int main()
{
	FRider Packed;
	Packed.Crr += Beach::ExtraCrr * Beach::Cover(920, 4612);
	Check(Step(Packed, 8., 220., 0., 0.1) < Step(FRider{}, 8., 220., 0., 0.1), "packed sand drag", Packed.Crr);
	Check(Beach::Cover(972, 4492) == 0.5f && Beach::Cover(856, 4708) == 0.5f &&
	          Beach::Cover(972, 4426) == 0.f && Beach::Cover(500, 4600) == 0.f,
	      "sand fades both ways, not on other roads", Beach::Cover(972, 4492));
	const FRider Rider;
	// 220 W on the flat holds a touring pace, about 28 km/h sat up.
	const double Flat = SteadySpeed(Rider, 220.0, 0.0) * 3.6;
	Check(Flat > 26.0 && Flat < 29.0, "220 W on the flat is 26..29 km/h", Flat);
	// A 6% climb at 250 W with 90 kg is about 13.5 km/h.
	const double Climb = SteadySpeed(Rider, 250.0, 0.06) * 3.6;
	Check(Climb > 13.0 && Climb < 17.0, "250 W up 6% is 13..17 km/h", Climb);
	// Riding long enough settles on the steady speed.
	const double Settled = Ride(200.0, 0.0, 120.0);
	Check(std::abs(Settled - SteadySpeed(Rider, 200.0, 0.0)) < 0.05, "riding settles on the steady speed", Settled);
	// More power is never slower.
	Check(SteadySpeed(Rider, 300.0, 0.02) > SteadySpeed(Rider, 200.0, 0.02), "more power, more speed",
	      SteadySpeed(Rider, 300.0, 0.02));
	// Freewheeling down 5% runs on to a terminal speed well above walking pace.
	const double Coast = Ride(0.0, -0.05, 120.0) * 3.6;
	Check(Coast > 30.0 && Coast < 70.0, "coasting down 5% is 30..70 km/h", Coast);
	// Stopping pedalling on a steep climb stops the rider; they never roll back.
	const double Stalled = Ride(0.0, 0.12, 30.0, 4.0);
	Check(Stalled == 0.0, "no power up 12% comes to a stop, not backwards", Stalled);
	// A standing start doesn't blow up.
	const double FirstStep = Step(Rider, 0.0, 400.0, 0.0, 1.0 / 120.0);
	Check(std::isfinite(FirstStep) && FirstStep > 0.0 && FirstStep < 0.1, "a standing start is gentle", FirstStep);
	// Resistance is all rolling at a standstill on the flat.
	Check(std::abs(Resistance(Rider, 0.0, 0.0) - Rider.MassKg * Gravity * Rider.Crr) < 1e-9,
	      "standing on the flat only rolls", Resistance(Rider, 0.0, 0.0));
	AntiStallAndRealClimbs();
	// Pacers follow the same rule as the player: ~3 mph floor at <= 50%, stalls above 50%.
	Check(PacerMetres(0.0) > 75.0 && PacerMetres(0.0) < 95.0, "0%: a 75 W pacer up 15% holds ~3 mph",
	      PacerMetres(0.0));
	Check(PacerMetres(0.5) > 75.0 && PacerMetres(0.5) < 95.0, "50%: a 75 W pacer up 15% holds ~3 mph",
	      PacerMetres(0.5));
	Check(PacerMetres(0.55) < 10.0, "55%: a 75 W pacer can't ride 15%", PacerMetres(0.55));
	Check(PacerMetres(1.0) < 10.0, "100%: a 75 W pacer can't ride 15%", PacerMetres(1.0));
	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
