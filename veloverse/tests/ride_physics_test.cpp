// Checks RidePhysics.h without the engine: g++ -std=c++20 -I../Veloverse/Source/Veloverse/Public.
// Run with tests/run.sh.
#include "PacerGroup.h"
#include "RidePhysics.h"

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

// The same ride with the Climb difficulty at Feel (0..1).
static double RideFelt(double Watts, double Grade, double Feel, double Seconds = 120.0, double Start = 0.0)
{
	const FRider Rider;
	double Speed = Start;
	for (double T = 0.0; T < Seconds; T += 1.0 / 120.0)
	{
		Speed = StepFelt(Rider, Speed, Watts, Grade, 1.0 / 120.0, Feel);
	}
	return Speed;
}

// Climb difficulty at 0, 50 and 100% on 5, 10 and 15%, at a low and a high power.
static void ClimbDifficulty()
{
	const FRider Rider;
	struct FCase
	{
		double Feel, Grade, Watts, Kmh; // the speed it settles on, from a standstill; 0 is stopped
	};
	const FCase Cases[] = {
		{0.0, 0.05, 80.0, 18.0},  {0.0, 0.10, 80.0, 18.0},  {0.0, 0.15, 80.0, 18.0},
		{0.0, 0.05, 300.0, 31.6}, {0.0, 0.10, 300.0, 31.6}, {0.0, 0.15, 300.0, 31.6},
		{0.5, 0.05, 80.0, 9.0},   {0.5, 0.10, 80.0, 6.0},   {0.5, 0.15, 80.0, 6.0},
		{0.5, 0.05, 300.0, 23.9}, {0.5, 0.10, 300.0, 17.7}, {0.5, 0.15, 300.0, 13.5},
		{1.0, 0.05, 80.0, 5.4},   {1.0, 0.10, 80.0, 0.0},   {1.0, 0.15, 80.0, 0.0},
		{1.0, 0.05, 300.0, 17.7}, {1.0, 0.10, 300.0, 10.7}, {1.0, 0.15, 300.0, 7.5},
	};
	for (const FCase& C : Cases)
	{
		const double Kmh = RideFelt(C.Watts, C.Grade, C.Feel) * 3.6;
		char What[96];
		std::snprintf(What, sizeof(What), "%.0f%% difficulty, %.0f W up %.0f%%: %.1f km/h", C.Feel * 100.0, C.Watts,
		              C.Grade * 100.0, C.Kmh);
		Check(C.Kmh == 0.0 ? Kmh == 0.0 : std::abs(Kmh - C.Kmh) < 0.15, What, Kmh);
		Check(std::abs(SteadyFeltSpeed(Rider, C.Watts, C.Grade, C.Feel) * 3.6 - Kmh) < 0.2 || C.Kmh == 0.0,
		      "  the estimate agrees", SteadyFeltSpeed(Rider, C.Watts, C.Grade, C.Feel) * 3.6);
	}
	// At 100% too little power brings a moving bike to a stop.
	const double Stop = RideFelt(120.0, 0.15, 1.0, 60.0, 5.0);
	Check(Stop == 0.0, "100%: 120 W up 15% stops", Stop);
	// At 0% any power at all climbs any gradient, comfortably; no power doesn't.
	const double Tiny = RideFelt(1.0, 0.30, 0.0) * 3.6;
	Check(std::abs(Tiny - 12.0) < 0.1, "0%: 1 W up 30% holds 12 km/h", Tiny);
	const double Flat = RideFelt(1.0, 0.0, 0.0) * 3.6;
	Check(std::abs(Flat - 12.0) < 0.1, "0%: and on the flat", Flat);
	const double Idle = RideFelt(0.0, 0.10, 0.0, 60.0, 5.0);
	Check(Idle == 0.0, "0%: not pedalling still comes to a stop", Idle);
	// It sets off at a gentle pace rather than jumping to the floor.
	const double First = RideFelt(100.0, 0.15, 0.0, 1.0);
	Check(First > 0.5 && First < 1.3 * EasyClimbPickup, "0%: the first second is gentle", First);
	// Smooth: a harder setting is never faster, and no step of 1% changes much.
	for (const double Watts : {20.0, 80.0, 300.0})
	{
		double Last = SteadyFeltSpeed(Rider, Watts, 0.10, 0.0), Worst = 0.0;
		bool Falls = true;
		for (int Pct = 1; Pct <= 99; ++Pct)
		{
			const double Now = SteadyFeltSpeed(Rider, Watts, 0.10, Pct / 100.0);
			Falls = Falls && Now <= Last + 1e-9;
			Worst = std::max(Worst, Last - Now);
			Last = Now;
		}
		Check(Falls && Worst < 0.3, "harder is never faster, and changes gently (m/s a step)", Worst);
	}
	// Downhill is real whatever the setting.
	for (const double Feel : {0.0, 0.5, 1.0})
	{
		const double Down = RideFelt(100.0, -0.08, Feel);
		Check(std::abs(Down - Ride(100.0, -0.08, 120.0)) < 1e-9, "downhill is the real physics", Down * 3.6);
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
	ClimbDifficulty();
	// Pacers follow the same rule as the player.
	Check(PacerMetres(1.0) < 10.0, "100%: a 75 W pacer can't ride 15%", PacerMetres(1.0));
	Check(PacerMetres(0.0) > 190.0, "0%: it climbs it", PacerMetres(0.0));
	std::printf("%s\n", Failures ? "FAILED" : "passed");
	return Failures ? 1 : 0;
}
