// The race as the menu offers it and as the ride shows it (RaceMenu.h).
#include "RaceMenu.h"

#include <cstdio>
#include <cstdlib>

using namespace Veloverse;

#define CHECK(Cond)                                                                                                    \
	do                                                                                                                 \
	{                                                                                                                  \
		if (!(Cond))                                                                                                   \
		{                                                                                                              \
			std::printf("FAILED %s:%d  %s\n", __FILE__, __LINE__, #Cond);                                              \
			std::exit(1);                                                                                              \
		}                                                                                                              \
	} while (0)

namespace
{
void Choices()
{
	// The field starts level with the rider, within the stepper's range.
	CHECK(RaceWkg(0.f, 225.f, 75.f) == 3.0f);
	CHECK(RaceWkg(0.f, 50.f, 90.f) == MinRaceWkg);
	CHECK(RaceWkg(0.f, 500.f, 60.f) == MaxRaceWkg);
	CHECK(RaceWkg(2.2f, 225.f, 75.f) == 2.2f);
	CHECK(StepRaceLaps(1, -1) == 1);
	CHECK(StepRaceLaps(3, 1) == 4);
	CHECK(StepRaceLaps(20, 1) == 20);

	CHECK(RaceOffered(true, 240000.0));
	CHECK(!RaceOffered(false, 240000.0));
	CHECK(!RaceOffered(true, 10000.0));

	// Solo, one pacer, a group, a race, and round again; never a pacer and a race together.
	FCompany C;
	for (int32_t Want = 1; Want <= 4; ++Want)
	{
		C = StepCompany(C, 1, true);
		CHECK(CompanyShown(C, true) == Want % 4);
		CHECK(!(C.bRace && C.PacerMode != 0));
	}
	C = StepCompany(FCompany{}, -1, true);
	CHECK(C.bRace && C.PacerMode == 0);
	CHECK(StepCompany(C, 1, true).bRace == false);
	// A road with no laps never offers it, and a saved race shows there as solo.
	CHECK(CompanyShown(C, false) == 0);
	CHECK(CompanyShown(StepCompany(FCompany{2, false}, 1, false), false) == 0);
	CHECK(StepCompany(C, 1, false).PacerMode == 1 && !StepCompany(C, 1, false).bRace);
}

// Under way, a race is only changed by Confirm.
void Changes()
{
	const FCompany Solo{}, Pacer{1, false}, Race{0, true};
	CHECK(AppliesAtOnce(false, false, Solo, Race) && AppliesAtOnce(false, true, Race, Solo));
	CHECK(AppliesAtOnce(true, false, Solo, Pacer));
	CHECK(!AppliesAtOnce(true, false, Pacer, Race));
	CHECK(!AppliesAtOnce(true, true, Race, Solo)); // stepping past "Race"
	CHECK(!AppliesAtOnce(true, true, Race, Race)); // laps and W/kg
	CHECK(!AppliesAtOnce(true, true, Solo, Pacer)); // a launch option's race

	const FRaceChoice Running{Race, 3, 0.f};
	CHECK(!ChoiceChanged(Running, Running, 225.f, 75.f));
	CHECK(!ChoiceChanged(Running, {Race, 3, 3.0f}, 225.f, 75.f)); // the same field, spelt out
	CHECK(ChoiceChanged(Running, {Race, 4, 0.f}, 225.f, 75.f));
	CHECK(ChoiceChanged(Running, {Race, 3, 3.1f}, 225.f, 75.f));
	CHECK(ChoiceChanged(Running, {Solo, 3, 0.f}, 225.f, 75.f));
	CHECK(!ChoiceChanged({Pacer, 3, 0.f}, {Pacer, 5, 2.f}, 225.f, 75.f));
}

void Lines()
{
	CHECK(RaceClock(247.4) == "4:07");
	CHECK(RaceClock(3723.0) == "1:02:03");
	CHECK(RacePlace(1) == "1st" && RacePlace(2) == "2nd" && RacePlace(3) == "3rd" && RacePlace(4) == "4th");
	CHECK(RacePlace(11) == "11th" && RacePlace(12) == "12th" && RacePlace(13) == "13th");

	FRaceState S;
	S.Of = 10;
	S.LapsToGo = 3;
	CHECK(RaceLineText(S) == "PEDAL TO START  \xc2\xb7  3 LAPS TO GO");
	S.bStarted = true;
	S.Place = 4;
	S.AheadM = 6.2;
	S.BehindM = 11.0;
	CHECK(RaceLineText(S) == "4th of 10  \xc2\xb7  3 LAPS TO GO  \xc2\xb7  AHEAD 6 m  \xc2\xb7  BEHIND 11 m");
	S.Place = 1;
	S.LapsToGo = 1;
	S.AheadM = -1.0;
	S.BehindM = -1.0;
	CHECK(RaceLineText(S) == "1st of 10  \xc2\xb7  1 LAP TO GO  \xc2\xb7  LEADING");
	S.bFinished = true;
	S.TimeS = 600.0;
	CHECK(RaceLineText(S) == "FINISHED  \xc2\xb7  1st of 10  \xc2\xb7  10:00  \xc2\xb7  You won");
	S.Place = 2;
	S.GapS = 3.44;
	S.Winner = "Bolt";
	CHECK(RaceGapLine(S) == "3.4 s behind Bolt");
}

// A whole race, watched from the grid to the result.
void AWholeRace()
{
	FRaceConfig Cfg;
	Cfg.Laps = 2;
	Cfg.Field = 5;
	Cfg.Wkg = 2.5f;
	FRaceGroup Race;
	CHECK(RaceStateOf(Race).Of == 1);
	Race.Init(Cfg, 0.0, 240000.0, true);
	FRaceState S = RaceStateOf(Race);
	CHECK(!S.bStarted && !S.bFinished && !S.bLastLap);
	CHECK(S.Of == 6 && S.Lap == 1 && S.Laps == 2 && S.LapsToGo == 2);

	constexpr double Dt = 1.0 / 30.0;
	double Cm = 0.0, Speed = 0.0;
	bool bSawLast = false;
	for (int32_t I = 0; I < 30 * 3600 && !RaceStateOf(Race).bFinished; ++I)
	{
		Race.Step(Dt, Cm, 70.f, 260.0, Speed, [](double) { return 0.0; });
		Speed = Race.PlayerSpeedLimit(Speed + (10.0 - Speed) * Dt * 0.2, Dt);
		Cm += Speed * 100.0 * Dt;
		S = RaceStateOf(Race);
		if (S.bLastLap)
		{
			bSawLast = true;
			CHECK(S.LapsToGo == 1 && S.Lap == 2);
		}
		if (S.bStarted && !S.bFinished)
		{
			// Ahead and behind are the riders either side: nobody still racing is nearer.
			const double Me = Race.Player().PosM;
			for (int32_t R = 0; R < Race.PlayerIdx(); ++R)
			{
				const FRacer& Other = Race.Field()[R];
				if (!Other.Finished())
				{
					const double Gap = Other.PosM - Me;
					CHECK(Gap >= 0.0 ? S.AheadM >= 0.0 && S.AheadM <= Gap : S.BehindM >= 0.0 && S.BehindM <= -Gap);
				}
			}
		}
	}
	CHECK(bSawLast && S.bFinished && !S.bLastLap);
	CHECK(S.TimeS > 300.0 && S.GapS >= 0.0 && S.SinceS >= 0.0);
	CHECK(S.Winner.empty() == (S.Place == 1));
	if (!S.Winner.empty())
	{
		CHECK(S.GapS > 0.0);
	}
}
}

// Dropped by the whole field: with everyone ahead home there is nobody to lead or to chase.
void TheSlowRider()
{
	FRaceConfig Cfg;
	Cfg.Laps = 1;
	Cfg.Field = 5;
	Cfg.Wkg = 3.0f;
	FRaceGroup Race;
	Race.Init(Cfg, 0.0, 240000.0, true);

	constexpr double Dt = 1.0 / 30.0;
	double Cm = 0.0, Speed = 0.0;
	bool bSawAllHome = false;
	for (int32_t I = 0; I < 30 * 3600 && !RaceStateOf(Race).bFinished; ++I)
	{
		Race.Step(Dt, Cm, 70.f, 80.0, Speed, [](double) { return 0.0; });
		Speed = Race.PlayerSpeedLimit(Speed + (3.0 - Speed) * Dt * 0.2, Dt);
		Cm += Speed * 100.0 * Dt;
		const FRaceState S = RaceStateOf(Race);
		if (S.bStarted && !S.bFinished && S.Place > 1 && S.AheadM < 0.0)
		{
			bSawAllHome = true;
			CHECK(RaceLineText(S).find("LEADING") == std::string::npos);
			CHECK(RaceLineText(S).find("AHEAD") == std::string::npos);
		}
	}
	CHECK(bSawAllHome);
}

int main()
{
	Choices();
	Changes();
	Lines();
	AWholeRace();
	TheSlowRider();
	std::puts("race menu: ok");
	return 0;
}
