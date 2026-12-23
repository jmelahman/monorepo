// The pacer's legs and the passing and draft rule (PacerGroup.h).
#include "PacerGroup.h"

#include <cstdio>
#include <cstdlib>

using namespace Veloverse;

#define CHECK(x)                                                                                   \
	do                                                                                             \
	{                                                                                              \
		if (!(x))                                                                                  \
		{                                                                                          \
			std::printf("FAIL line %d: %s\n", __LINE__, #x);                                       \
			std::exit(1);                                                                          \
		}                                                                                          \
	} while (0)

namespace
{
constexpr double PassedM = 3.0; // this far behind the player, the pacer is passed
constexpr double Len = 2000000.0; // 20 km, cm
constexpr double H = 1.0 / 60.0;
constexpr float Lane = 70.f;

// A player ridden against the pack the way ARidePawn::Tick does it.
struct FRide
{
	FPacerGroup Pacer;
	FRider Me; // 90 kg, the default rider
	double Dist = 100000.0;
	double Speed = 7.0;
	double Grade = 0.0;
	double Feel = 1.0; // Climb difficulty
	double Time = 0.0;
	int Changes = 0; // pulled out or tucked in

	explicit FRide(int Mode = 1, double InFeel = 1.0) : Feel(InFeel)
	{
		FPacerConfig Cfg;
		Cfg.Mode = Mode;
		Cfg.TargetWkg = 2.0f; // 150 W
		Pacer.Init(Cfg, Dist, Len, true, 0.0, false, Feel, Lane);
	}

	double PacerW() const { return Pacer.All()[0].Watts; }
	double Gap() const { return Pacer.LeaderGapM(); }

	void Tick(double Watts)
	{
		const bool bWas = Pacer.PlayerPassing();
		Pacer.Step(H, Len, true, Dist, Lane, Watts, [this](double) { return Grade; }, Feel);
		Changes += bWas != Pacer.PlayerPassing();
		FRider Eff = Me;
		Eff.CdA *= 1.0 - static_cast<double>(Pacer.PlayerDraft());
		Speed = Pacer.PlayerSpeedLimit(StepFelt(Eff, Speed, Watts, Grade, H, Feel), H);
		Dist += Speed * H * 100.0;
		Time += H;
	}

	// At Effort times the pacer's power for Seconds.
	void Hold(double Effort, double Seconds)
	{
		for (double T = 0.0; T < Seconds; T += H)
		{
			Tick(PacerW() * Effort);
		}
	}
};

void CrankTurnsAtCadence()
{
	FRide R;
	double Turns = 0.0;
	float Last = R.Pacer.All()[0].CrankTurns;
	for (int I = 0; I < 3600; ++I)
	{
		R.Tick(150.0);
		const float Now = R.Pacer.All()[0].CrankTurns;
		Turns += std::fmod(Now - Last + 1.f, 1.f);
		Last = Now;
	}
	std::printf("flat: %.1f rpm\n", Turns);
	CHECK(Turns > 77.0 && Turns < 83.0); // a minute's turns
}

void SettlesAtThePacersPower()
{
	for (const int Mode : {1, 2, 3})
	{
		FRide R(Mode);
		R.Hold(1.0, 120.0);
		CHECK(R.Changes == 0);
		CHECK(R.Gap() > 0.0); // never got past the lead pacer
		if (Mode == 1)
		{
			CHECK(R.Gap() > 2.0 && R.Gap() < 3.2);
			CHECK(R.Pacer.PlayerDraft() > 0.15f);
			CHECK(std::abs(R.Pacer.PlayerPassOffsetCm()) < 1.f);
		}
	}
	// Coming up from well behind with a bit in hand, and on a descent: the same place.
	for (const double Grade : {0.0, -0.05, 0.05})
	{
		FRide R;
		R.Grade = Grade;
		R.Dist -= 2000.0;
		R.Speed = 9.0;
		R.Hold(1.05, 180.0);
		CHECK(R.Changes == 0);
		CHECK(R.Gap() > 0.0 && R.Gap() < 4.0 + (Grade > 0.0 ? 100.0 : 0.0));
	}
}

void PassesWithARealEffort()
{
	FRide R;
	R.Hold(1.0, 60.0);
	R.Hold(1.15, 4.0);
	CHECK(R.Pacer.PlayerPassing());
	CHECK(std::abs(R.Pacer.PlayerPassOffsetCm()) > 80.f);
	CHECK(R.Pacer.PlayerDraft() < 0.03f);
	CHECK(R.Gap() > 0.0); // not past yet: it takes a while
	const double Start = R.Time - 4.0;
	while (R.Gap() > -3.6 && R.Time < Start + 90.0)
	{
		R.Hold(1.15, H);
	}
	std::printf("pass at 1.15x: %.1f s\n", R.Time - Start);
	CHECK(R.Gap() <= -3.6);
	CHECK(R.Time - Start > 6.0 && R.Time - Start < 45.0);
	R.Hold(1.15, 10.0);
	CHECK(!R.Pacer.PlayerPassing() && std::abs(R.Pacer.PlayerPassOffsetCm()) < 2.f);
	CHECK(R.Changes == 2);
}

// A pack is longer to get by, but the passing line stays open all the way past it.
void PassesAGroup()
{
	FRide R(2);
	R.Hold(1.0, 60.0);
	const double Start = R.Time;
	while (R.Gap() > -3.6 && R.Time < Start + 150.0)
	{
		R.Hold(1.15, H);
	}
	CHECK(R.Gap() <= -3.6);
}

void FailsToPass()
{
	FRide R;
	R.Hold(1.0, 60.0);
	R.Hold(1.20, 5.0);
	CHECK(R.Pacer.PlayerPassing() && R.Gap() > 0.0);
	R.Hold(1.0, 40.0);
	CHECK(!R.Pacer.PlayerPassing());
	CHECK(std::abs(R.Pacer.PlayerPassOffsetCm()) < 2.f);
	CHECK(R.Gap() > 2.0 && R.Gap() < 3.2); // back in the shelter
	CHECK(R.Changes == 2);
	// A short dig is not enough to pull out.
	R.Hold(1.2, 0.5);
	R.Hold(1.0, 20.0);
	CHECK(R.Changes == 2);
}

void NeverWeaves()
{
	// Power hovering on either threshold, and swinging across both every second.
	for (const double Centre : {FPacerGroup::TuckEffort, FPacerGroup::PassEffort})
	{
		FRide R;
		R.Hold(1.0, 30.0);
		for (int I = 0; I < 3600; ++I)
		{
			R.Tick(R.PacerW() * (Centre + 0.025 * std::sin(I * 0.21)));
		}
		CHECK(R.Changes <= 2);
	}
	// The unevenness of a real power meter: a fifth either way, more than once a second.
	FRide R;
	R.Hold(1.0, 30.0);
	for (int I = 0; I < 3600; ++I)
	{
		R.Tick(R.PacerW() * (1.07 + 0.2 * std::sin(I * H * 2.0 * 3.14159 * 1.4)));
	}
	CHECK(R.Changes <= 2);
}
// Below full Climb difficulty both ride a gentler hill, with a floor speed under it. Passing still
// takes the effort: the pacer's own power doesn't get by, and more does.
void PassingTakesEffortOnAnEasyClimb()
{
	for (const double Feel : {0.0, 0.25, 0.5})
	{
		for (const double Grade : {0.06, 0.12})
		{
			FRide Level(1, Feel);
			Level.Grade = Grade;
			Level.Hold(1.0, 180.0);
			CHECK(Level.Changes == 0);
			CHECK(Level.Gap() > 0.0);

			FRide Hard(1, Feel);
			Hard.Grade = Grade;
			Hard.Hold(1.0, 30.0);
			const double From = Hard.Time;
			while (Hard.Gap() > -PassedM && Hard.Time - From < 180.0)
			{
				Hard.Tick(Hard.PacerW() * 1.15);
			}
			std::printf("climb %.0f%% at difficulty %.0f%%: pass at 1.15x in %.1f s\n", Grade * 100.0,
			            Feel * 100.0, Hard.Time - From);
			CHECK(Hard.Gap() <= -PassedM);
			CHECK(Hard.Time - From > 6.0);
		}
	}
}
} // namespace

int main()
{
	PassingTakesEffortOnAnEasyClimb();
	CrankTurnsAtCadence();
	SettlesAtThePacersPower();
	PassesWithARealEffort();
	PassesAGroup();
	FailsToPass();
	NeverWeaves();
	std::printf("pacer_group_test: ok\n");
}
