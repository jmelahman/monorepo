// The robo riders' race: same rules as the player, a race that reads like one, and no riders overlapping.
//   race_group_test --print SEED [WATTS] [LAPS]   prints that race, the player riding sensibly
//                                              or at a steady WATTS
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC optimize("O2") // some forty whole races: 25 s without
#endif
#include "RaceGroup.h"

#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <functional>
#include <set>
#include <string>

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
constexpr double Dt = 1.0 / 60.0;
constexpr double LapCm = 240000.0; // a 2.4 km lap
constexpr float Lane = 70.f;

// A gentle lap: one rise and one fall of about 2 %.
double Rolling(double DistCm) { return 0.02 * std::sin(6.283185307179586 * DistCm / LapCm); }
double Flat(double) { return 0.0; }

struct FRide
{
	FRaceGroup Race;
	double DistCm = 5000.0, Speed = 0.0;
	FRider Me;
	std::function<double(double)> Grade = Rolling;
	double ClosestM = 99.0; // the least room lengthwise between two riders whose shoulders overlap
	double MaxSideCmS = 0.0;

	explicit FRide(uint32_t Seed, int32_t Laps = 4, float Wkg = 2.5f, int32_t Field = 9)
	{
		FRaceConfig C;
		C.Seed = Seed;
		C.Laps = Laps;
		C.Wkg = Wkg;
		C.Field = Field;
		Race.Init(C, DistCm, LapCm, true, Lane);
	}

	void Step(double Watts)
	{
		std::vector<float> Was;
		for (const FRacer& R : Race.Field())
		{
			Was.push_back(R.OffCm);
		}
		Race.Step(Dt, DistCm, Lane, Watts, Speed, Grade);
		FRider E = Me;
		E.CdA *= 1.0 - Race.PlayerDraft();
		Speed = Race.PlayerSpeedLimit(StepFelt(E, Speed, Watts, Grade(DistCm), Dt, 1.0), Dt);
		DistCm = WrapTrack(DistCm + Speed * Dt * 100.0, LapCm, true);
		const auto& F = Race.Field();
		for (size_t I = 0; I < F.size(); ++I)
		{
			MaxSideCmS = std::max(MaxSideCmS, std::abs(F[I].OffCm - Was[I]) / Dt);
			for (size_t J = I + 1; J < F.size(); ++J)
			{
				if (std::abs(F[I].OffCm - F[J].OffCm) < 45.f)
				{
					ClosestM = std::min(ClosestM, std::abs(std::remainder(F[I].PosM - F[J].PosM, LapCm / 100.0)));
				}
			}
		}
	}

	// The race to its end, the player riding by Watts(this).
	void Run(const std::function<double(const FRide&)>& Watts, double MaxS = 7200.0)
	{
		for (double T = 0.0; T < MaxS && !Race.Over(); T += Dt)
		{
			Step(Watts(*this));
		}
	}
	int32_t Count(ERaceEvent What) const
	{
		int32_t N = 0;
		for (const FRaceNote& E : Race.Notes())
		{
			N += E.What == What;
		}
		return N;
	}
};

std::function<double(const FRide&)> Steady(double Watts)
{
	return [Watts](const FRide&) { return Watts; };
}

// A player who rides the race: takes a wheel, goes over their FTP to hold it while their legs last, and
// sprints. Their legs are the field's middling ones, worked out as the robo riders' are.
std::function<double(const FRide&)> Racing(double Ftp = 200.0, double Store = 18000.0, double Peak = 720.0)
{
	double Left = Store;
	bool bUp = false;
	return [=](const FRide& R) mutable {
		const auto& F = R.Race.Field();
		const FRacer& Me = R.Race.Player();
		double Want = Ftp, Near = 25.0;
		for (const FRacer& X : F)
		{
			const double Ahead = X.PosM - Me.PosM;
			if (!X.bPlayer && !X.bBlown && Ahead > 0.5 && Ahead < Near)
			{
				Near = Ahead;
				const double Pace = X.Speed + std::clamp(0.4 * (Ahead - 3.0), -1.0, 1.5);
				Want = std::clamp(1.1 * Ftp + 180.0 * (Pace - Me.Speed), 40.0, 1.7 * Ftp);
			}
		}
		// Too far back, or on a wheel that is losing the race: round it, not behind it.
		const int32_t Place = R.Race.Position(R.Race.PlayerIdx());
		bUp = Left > 0.3 * Store && Near < 25.0 && Place > (bUp ? 3 : 6);
		if (bUp)
		{
			Want = 1.45 * Ftp;
		}
		if (R.Race.ToGoM(R.Race.PlayerIdx()) < 230.0)
		{
			Want = Peak;
		}
		Want = std::min(Want, Left < 1000.0 ? 0.9 * Ftp : Ftp + Left / 8.0);
		Left = std::min(Store, Left - (Want > Ftp ? Want - Ftp : (Want - Ftp) * (1.0 - Left / Store)) * Dt);
		return Want;
	};
}

std::string Said(const FRaceGroup& G, const FRaceNote& E)
{
	const auto& F = G.Field();
	const char* Who = F[E.Rider].Name;
	const char* Other = E.Other >= 0 ? F[E.Other].Name : "";
	char B[160];
	switch (E.What)
	{
	case ERaceEvent::Start: return "They're off";
	case ERaceEvent::Lead: std::snprintf(B, sizeof B, "%s takes the front from %s", Who, Other); break;
	case ERaceEvent::Attack: std::snprintf(B, sizeof B, "%s ATTACKS", Who); break;
	case ERaceEvent::Bridge: std::snprintf(B, sizeof B, "%s bridges across to %s", Who, Other); break;
	case ERaceEvent::Caught: std::snprintf(B, sizeof B, "%s is caught", Who); break;
	case ERaceEvent::Dropped: std::snprintf(B, sizeof B, "%s is dropped", Who); break;
	case ERaceEvent::Rejoin: std::snprintf(B, sizeof B, "%s gets back on", Who); break;
	case ERaceEvent::Lap: std::snprintf(B, sizeof B, "--- lap %d, %s leads ---", E.N, Who); break;
	case ERaceEvent::Bell: std::snprintf(B, sizeof B, "--- BELL: last lap, %s leads ---", Who); break;
	case ERaceEvent::Sprint: std::snprintf(B, sizeof B, "%s opens the sprint, %d m to go", Who, E.N); break;
	case ERaceEvent::Finish: std::snprintf(B, sizeof B, "%2d. %s", E.N, Who); break;
	case ERaceEvent::Over: return "All in";
	}
	return B;
}

void PrintRace(uint32_t Seed, double Watts, int32_t Laps)
{
	FRide R(Seed, Laps);
	const auto& F = R.Race.Field();
	const auto Ride = Watts > 0.0 ? Steady(Watts) : Racing();
	std::printf("Seed %u: %d laps of %.1f km, field at 2.5 W/kg, you %s\n", Seed, Laps, LapCm / 1e5,
	            Watts > 0.0 ? "at a steady power" : "racing on an FTP of 200 W");
	for (const FRacer& X : F)
	{
		if (!X.bPlayer)
		{
			std::printf("  %-9s %-9s FTP %3.0f W  peak %4.0f W  store %4.1f kJ\n", X.Name, FRaceGroup::HabitName(X.Habit),
			            X.FtpW, X.PeakW, X.JouleMax / 1000.0);
		}
	}
	size_t Told = 0;
	double Next = 60.0;
	auto Tell = [&] {
		for (; Told < R.Race.Notes().size(); ++Told)
		{
			const FRaceNote& E = R.Race.Notes()[Told];
			std::printf("%2d:%04.1f  %s", static_cast<int>(E.Time / 60), std::fmod(E.Time, 60.0),
			            Said(R.Race, E).c_str());
			if (E.What == ERaceEvent::Finish)
			{
				std::printf("  +%.1f s", F[E.Rider].FinishS - F[R.Race.Result()[0]].FinishS);
			}
			std::printf("\n");
		}
	};
	while (!R.Race.Over() && R.Race.Time() < 7200.0)
	{
		R.Step(Ride(R));
		Tell();
		if (R.Race.Time() >= Next && R.Race.Result().empty())
		{
			Next += 60.0;
			std::vector<int32_t> By(F.size());
			for (size_t I = 0; I < F.size(); ++I)
			{
				By[R.Race.Position(static_cast<int32_t>(I)) - 1] = static_cast<int32_t>(I);
			}
			std::printf("       [%.0f km/h]", F[By[0]].Speed * 3.6);
			for (size_t K = 0; K < By.size(); ++K)
			{
				const double Gap = K ? F[By[K - 1]].PosM - F[By[K]].PosM : 0.0;
				if (Gap > FRaceGroup::GroupGapM)
				{
					std::printf("  --%.0fm-- ", Gap);
				}
				std::printf(" %s", F[By[K]].Name);
			}
			std::printf("\n");
		}
	}
	std::printf("closest wheel to wheel %.2f m\n", R.ClosestM);
}

void TestGrid()
{
	FRaceGroup G;
	CHECK(!G.Active());
	G.Init({}, 0.0, LapCm, false); // no laps on an open route
	CHECK(!G.Active());

	FRide R(1);
	CHECK(R.Race.Active() && !R.Race.Started() && R.Race.All().size() == 9 && R.Race.Field().size() == 10);
	for (int32_t I = 0; I < 600; ++I)
	{
		R.Step(0.0);
	}
	CHECK(!R.Race.Started() && R.Race.Time() == 0.0); // they wait for the player
	for (const FRacer& X : R.Race.Field())
	{
		CHECK(X.PosM < 0.0 && X.Speed == 0.0);
	}
	CHECK(R.ClosestM > FRaceGroup::BikeM);
	R.Step(150.0);
	CHECK(R.Race.Started());
}

// No rider has more than its own legs, bike and shelter give it, wherever the player is: its speed never
// rises by more than the player's own step would give for its watts, and its store pays for every joule.
void TestSameRules()
{
	FRide R(2, 2);
	const auto Ride = Racing();
	double BlownS = 0.0, ShelterRef = 0.0, OpenRef = 0.0, ShelterN = 0.0, OpenN = 0.0, Lowest = 1.0;
	while (!R.Race.Over())
	{
		const std::vector<FRacer> Was = R.Race.Field();
		std::vector<double> Slope;
		for (const FPacerRider& X : R.Race.All())
		{
			Slope.push_back(R.Grade(X.DistanceCm));
		}
		R.Step(Ride(R));
		for (size_t I = 0; I < R.Race.All().size(); ++I)
		{
			const FRacer &A = Was[I], &B = R.Race.Field()[I];
			if (!R.Race.Started() || R.Race.Time() < 0.1)
			{
				continue;
			}
			FRider Bike; // the player's, with this rider's shelter
			Bike.CdA *= 1.0 - B.Draft;
			CHECK(B.Speed <= StepFelt(Bike, A.Speed, B.Watts, Slope[I], Dt, 1.0) + 1e-9);
			CHECK(std::abs((B.PosM - A.PosM) - B.Speed * Dt) < 1e-9);
			CHECK(B.Draft >= 0.0 && B.Draft <= 0.28);

			const double Over = B.Watts - B.FtpW;
			const double Fill = std::min(A.Joules - (Over > 0.0 ? Over : Over * (1.0 - A.Joules / A.JouleMax)) * Dt, B.JouleMax);
			CHECK(std::abs(B.Joules - std::max(Fill, 0.0)) < 1e-6);
			CHECK(B.Watts <= B.PeakW + 1e-6);
			Lowest = std::min(Lowest, B.Fresh());
			BlownS += B.bBlown ? Dt : 0.0;

			// What the shelter saves: the watts of those on a wheel and of those in the wind.
			if (R.Race.Time() > 60.0 && !B.Finished() && B.Mood == ERaceMood::Sit && B.Draft > 0.17)
			{
				ShelterRef += B.Watts / B.FtpW;
				ShelterN += 1.0;
			}
			if (R.Race.Time() > 60.0 && !B.Finished() && B.Mood == ERaceMood::Pull && B.Draft < 0.02)
			{
				OpenRef += B.Watts / B.FtpW;
				OpenN += 1.0;
			}
		}
	}
	CHECK(ShelterN > 1000.0 && OpenN > 1000.0);
	std::printf("on a wheel %.0f %% of FTP, on the front %.0f %%; blown for %.0f rider-seconds\n",
	            100.0 * ShelterRef / ShelterN, 100.0 * OpenRef / OpenN, BlownS);
	CHECK(ShelterRef / ShelterN < 0.93 * OpenRef / OpenN);
	CHECK(BlownS > 0.0 && Lowest < 0.05); // someone rode themselves empty
}

// The player goes from the bunch on the flat: it is an attack like any other, someone answers it, and
// someone gets across.
void TestPlayerAttack()
{
	int32_t Seen = 0, Answered = 0, Across = 0;
	for (uint32_t Seed = 1; Seed <= 6; ++Seed)
	{
		FRide R(Seed, 2);
		R.Grade = Flat;
		const auto Ride = Racing();
		const int32_t Me = R.Race.PlayerIdx();
		bool bAnswered = false;
		while (R.Race.Time() < 170.0)
		{
			const double T = R.Race.Time();
			R.Step(T < 60.0 ? Ride(R) : T < 85.0 ? 480.0 : 225.0);
			for (const FRacer& X : R.Race.Field())
			{
				bAnswered = bAnswered || (X.Mood == ERaceMood::Chase && X.Target == Me);
			}
		}
		bool bSeen = false, bAcross = false;
		for (const FRaceNote& E : R.Race.Notes())
		{
			bSeen = bSeen || (E.What == ERaceEvent::Attack && E.Rider == Me);
			bAcross = bAcross || (E.What == ERaceEvent::Bridge && E.Other == Me);
		}
		Seen += bSeen;
		Answered += bAnswered;
		Across += bAcross;
	}
	std::printf("the player's attack: seen %d, answered %d, bridged to %d of 6\n", Seen, Answered, Across);
	CHECK(Seen >= 4 && Answered >= 3 && Across >= 1);
}

// Whole races: each reads like one and none has riders in each other.
void TestRaces()
{
	std::set<int32_t> Winners, WinnerHabits;
	int32_t Leads = 0, Attacks = 0, Bridges = 0, Drops = 0;
	double Places = 0.0;
	constexpr int32_t N = 10;
	for (uint32_t Seed = 1; Seed <= N; ++Seed)
	{
		FRide R(Seed, 3);
		const auto Ride = Racing();
		const auto& F = R.Race.Field();
		double LastKick = 0.0;
		while (!R.Race.Over() && R.Race.Time() < 3600.0)
		{
			R.Step(Ride(R));
			if (R.Race.Result().empty())
			{
				LastKick = 0.0;
				for (const FRacer& X : F)
				{
					LastKick = std::max(LastKick, X.bPlayer ? 0.0 : X.Speed);
				}
			}
		}
		CHECK(R.Race.Over() && R.ClosestM > FRaceGroup::BikeM - 0.05 && R.MaxSideCmS < 65.1);

		// Everyone in once, in the order they crossed the line.
		const std::vector<int32_t> Order = R.Race.Result();
		CHECK(Order.size() == F.size() && std::set<int32_t>(Order.begin(), Order.end()).size() == F.size());
		for (size_t P = 0; P < Order.size(); ++P)
		{
			CHECK(F[Order[P]].Place == static_cast<int32_t>(P) + 1 && F[Order[P]].PosM >= R.Race.LengthM());
			CHECK(R.Race.Position(Order[P]) == F[Order[P]].Place);
			CHECK(P == 0 || F[Order[P]].FinishS >= F[Order[P - 1]].FinishS);
		}

		// The sprint: opened near the line, and faster than the race was.
		const double Mean = R.Race.LengthM() / F[Order[0]].FinishS;
		CHECK(R.Count(ERaceEvent::Sprint) == 1 && R.Count(ERaceEvent::Bell) == 1 && R.Count(ERaceEvent::Lap) == 1);
		for (const FRaceNote& E : R.Race.Notes())
		{
			CHECK(E.What != ERaceEvent::Sprint || (E.N > 50 && E.N < 650));
		}
		CHECK(LastKick > 1.15 * Mean);

		// A dropped rider who doesn't get back on is behind the winner by more than a sprint.
		for (size_t I = 0; I < F.size(); ++I)
		{
			CHECK(!F[I].bDropped || F[I].FinishS > F[Order[0]].FinishS + 3.0);
		}
		Winners.insert(Order[0]);
		WinnerHabits.insert(static_cast<int32_t>(F[Order[0]].Habit));
		Leads += R.Count(ERaceEvent::Lead);
		Attacks += R.Count(ERaceEvent::Attack);
		Bridges += R.Count(ERaceEvent::Bridge);
		Drops += R.Count(ERaceEvent::Dropped);
		Places += R.Race.Player().Place;
	}
	std::printf("%d races: %zu winners, %d lead changes, %d attacks, %d bridged, %d dropped, you %.1f on average\n", N,
	            Winners.size(), Leads, Attacks, Bridges, Drops, Places / N);
	CHECK(Winners.size() >= 4 && WinnerHabits.size() >= 2);
	CHECK(Leads >= 5 * N && Attacks >= 2 * N && Bridges >= N && Drops >= N);
	CHECK(Places / N > 3.0 && Places / N < 9.0); // the field's middling legs: neither first nor last
}

// The W/kg sets the race: against the same legs a stronger field is harder and a weaker one easier.
void TestStrength()
{
	double Easy = 0.0, Hard = 0.0;
	for (uint32_t Seed = 1; Seed <= 4; ++Seed)
	{
		for (const bool bHard : {false, true})
		{
			FRide R(Seed, 2, bHard ? 3.0f : 2.1f);
			R.Run(Racing());
			(bHard ? Hard : Easy) += R.Race.Player().Place / 4.0;
			CHECK(R.ClosestM > FRaceGroup::BikeM - 0.05);
		}
	}
	std::printf("at 2.5 W/kg: placed %.1f in a 2.1 W/kg field, %.1f in a 3.0 one\n", Easy, Hard);
	CHECK(Easy < 4.0 && Hard > 7.0);
}

void TestReplay()
{
	FRide A(7, 2), B(7, 2), C(8, 2);
	A.Run(Racing());
	B.Run(Racing());
	C.Run(Racing());
	CHECK(A.Race.Result() == B.Race.Result() && A.Race.Notes().size() == B.Race.Notes().size());
	for (size_t I = 0; I < A.Race.Notes().size(); ++I)
	{
		const FRaceNote &X = A.Race.Notes()[I], &Y = B.Race.Notes()[I];
		CHECK(X.Time == Y.Time && X.What == Y.What && X.Rider == Y.Rider && X.Other == Y.Other && X.N == Y.N);
	}
	CHECK(A.Race.Notes().size() != C.Race.Notes().size() || A.Race.Notes()[3].Time != C.Race.Notes()[3].Time);
}

// Riding no sensible person would do, and what the overlay asks for.
void TestOddRides()
{
	FRide Surge(3, 1, 2.5f, 12);
	Surge.Run([](const FRide& R) { return std::fmod(R.Race.Time(), 97.0) < 9.0 ? 900.0 : 170.0; });
	FRide Stop(4, 1);
	Stop.Run([](const FRide& R) { return std::fmod(R.Race.Time(), 40.0) < 20.0 && R.Race.Time() > 20.0 ? 0.0 : 400.0; });
	CHECK(Surge.Race.Over() && Stop.Race.Over());
	CHECK(Surge.ClosestM > FRaceGroup::BikeM - 0.1 && Stop.ClosestM > FRaceGroup::BikeM - 0.1);

	FRide R(5, 2);
	const auto Ride = Racing();
	const int32_t Me = R.Race.PlayerIdx();
	int32_t LapWas = 1;
	while (!R.Race.Player().Finished())
	{
		R.Step(Ride(R));
		CHECK(R.Race.Lap(Me) >= LapWas && R.Race.Lap(Me) <= 2);
		LapWas = R.Race.Lap(Me);
		CHECK(R.Race.LastLap(Me) == (LapWas == 2));
		std::set<int32_t> Positions;
		for (int32_t I = 0; I <= Me; ++I)
		{
			Positions.insert(R.Race.Position(I));
		}
		CHECK(Positions.size() == 10 && *Positions.begin() == 1 && *Positions.rbegin() == 10);
		CHECK(R.Race.GapToFrontM(Me) >= 0.0);
		CHECK(R.Race.GapBehindM(Me) < 0.0 || R.Race.GapBehindM(Me) > FRaceGroup::GroupGapM);
	}
	CHECK(LapWas == 2);
}
} // namespace

int main(int Argc, char** Argv)
{
	if (Argc > 2 && std::strcmp(Argv[1], "--print") == 0)
	{
		PrintRace(static_cast<uint32_t>(std::atoi(Argv[2])), Argc > 3 ? std::atof(Argv[3]) : 0.0,
		          Argc > 4 ? std::atoi(Argv[4]) : 4);
		return 0;
	}
	TestGrid();
	TestSameRules();
	TestPlayerAttack();
	TestRaces();
	TestStrength();
	TestReplay();
	TestOddRides();
	std::printf("race_group_test: ok\n");
	return 0;
}
