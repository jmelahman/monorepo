// Engine-free tests of the other cyclists on the player's road (RoadRiders.h).
#undef NDEBUG
#include "RoadRiders.h"

#include <cassert>
#include <cmath>
#include <cstdio>
#include <map>
#include <vector>

using namespace Veloverse::RoadRiders;

namespace
{
// A 20 km loop, flat or rolling; the straight line is the distance along it, or bent back on itself.
struct FRoad
{
	double PlayerM = 0.0;
	double Hill = 0.0;
	double Bend = 1.0; // straight line per metre of road
	double EdgeOfM = EdgeM;
	double Grade(const FRider&, double M) const { return Hill * std::sin(M / 200.0); }
	double Edge(const FRider&, double) const { return EdgeOfM; }
	double Straight(const FRider& R, double M) const
	{
		return Bend * std::abs(Delta(M, PlayerM, R.TrackLenM, true));
	}
};

FView View(double PlayerM, double Speed)
{
	FView V;
	V.TrackLenM = 20000.0;
	V.PlayerM = std::fmod(PlayerM, V.TrackLenM);
	V.PlayerSpeed = Speed;
	return V;
}

struct FStats
{
	std::vector<double> Meetings; // when each was met
	int Oncoming = 0, Passed = 0, PassedBy = 0;
	int MostVisible = 0;
	double VisibleShare = 0.0;
};

// Rides for Hours, checking every tick that nobody overlaps, appears or vanishes in sight.
FStats Ride(uint32_t Seed, double Speed, double Hours, bool bPacers = false, double Hill = 0.0)
{
	FSimulation Sim(Seed);
	FRoad Road;
	Road.Hill = Hill;
	FStats S;
	std::map<int, double> Was; // id -> metres ahead of the player
	double PlayerM = 0.0;
	const double Dt = 1.0 / 30.0;
	long Seen = 0, Ticks = 0;
	for (double T = 0.0; T < Hours * 3600.0; T += Dt)
	{
		PlayerM += Speed * Dt;
		FView V = View(PlayerM, Speed);
		// The player takes a bend's inside line, and now and then pulls out as if passing.
		V.PlayerLatM = 0.7 + 0.28 * std::sin(T / 7.0) - (std::fmod(T, 41.0) < 6.0 ? 0.9 : 0.0);
		if (bPacers)
		{
			for (int I = 0; I < 5; ++I)
			{
				const double Lat = I % 2 == 0 ? 0.7 : -0.2;
				V.Others.push_back({std::fmod(PlayerM + 4.0 + 2.5 * I, V.TrackLenM), Lat, Speed, 1, 0.0, 0.0});
			}
		}
		Road.PlayerM = V.PlayerM;
		Sim.Step(Dt, V, Road);
		++Ticks;
		int Visible = 0;
		std::map<int, double> Now;
		for (const FRider& R : Sim.Riders())
		{
			const double Ahead = Delta(R.M, V.PlayerM, V.TrackLenM, true);
			Now[R.Id] = Ahead;
			const auto It = Was.find(R.Id);
			if (It == Was.end())
			{
				assert(Ahead > 300.0 || Ahead < -140.0); // appears far ahead or well behind
			}
			else if (It->second > 0.0 && Ahead <= 0.0)
			{
				S.Meetings.push_back(T);
				(R.Dir < 0 ? S.Oncoming : S.Passed)++;
			}
			else if (It->second < 0.0 && Ahead >= 0.0 && R.Dir > 0 && R.Speed > Speed)
			{
				S.Meetings.push_back(T);
				++S.PassedBy;
			}
			Visible += std::abs(Ahead) < 200.0 ? 1 : 0;
			assert(std::abs(R.LatM) <= HardEdgeM + 1e-6);
			// Never through the player, the pacers or each other.
			auto Apart = [&](double M, double Lat)
			{
				const double Along = std::abs(Delta(R.M, M, V.TrackLenM, true));
				assert(Along > 1.6 || std::abs(R.LatM - Lat) > 0.45);
			};
			Apart(V.PlayerM, V.PlayerLatM);
			for (const FOther& O : V.Others)
			{
				Apart(O.M, O.LatM);
			}
			for (const FRider& O : Sim.Riders())
			{
				if (O.Id != R.Id)
				{
					Apart(O.M, O.LatM);
				}
			}
			// Left alone, each keeps to its own side.
			if (std::abs(Ahead) > 120.0 && Sim.Riders().size() == 1)
			{
				assert(R.Dir > 0 ? R.LatM > 1.0 : R.LatM < -0.7);
			}
		}
		for (const auto& [Id, Ahead] : Was)
		{
			if (!Now.count(Id))
			{
				assert(Ahead > 400.0 || Ahead < -200.0); // goes only out of sight
			}
		}
		Was = Now;
		assert(Sim.Riders().size() <= 3);
		S.MostVisible = std::max(S.MostVisible, Visible);
		Seen += Visible > 0 ? 1 : 0;
	}
	S.VisibleShare = static_cast<double>(Seen) / static_cast<double>(Ticks);
	return S;
}

void TestFrequencyAndSpacing()
{
	std::vector<double> Gaps;
	int Oncoming = 0, Passed = 0, PassedBy = 0;
	double Visible = 0.0;
	const int Runs = 6;
	for (int Seed = 1; Seed <= Runs; ++Seed)
	{
		const FStats S = Ride(Seed, 30.0 / 3.6, 1.0);
		for (size_t I = 1; I < S.Meetings.size(); ++I)
		{
			const double Gap = S.Meetings[I] - S.Meetings[I - 1];
			if (Gap > 8.0) // a pair counts once
			{
				Gaps.push_back(Gap);
			}
		}
		Oncoming += S.Oncoming;
		Passed += S.Passed;
		PassedBy += S.PassedBy;
		Visible += S.VisibleShare / Runs;
		assert(S.MostVisible <= 3);
	}
	double Mean = 0.0, Var = 0.0;
	int Usual = 0;
	for (double G : Gaps)
	{
		Mean += G / Gaps.size();
		Usual += G >= 45.0 && G <= 200.0 ? 1 : 0;
	}
	for (double G : Gaps)
	{
		Var += (G - Mean) * (G - Mean) / Gaps.size();
	}
	std::printf("met every %.0f s (sd %.0f, %d%% within 45..200), %d oncoming, %d passed, %d passing, "
	            "someone within 200 m %.0f%% of the time\n",
	            Mean, std::sqrt(Var), static_cast<int>(100 * Usual / Gaps.size()), Oncoming, Passed, PassedBy,
	            100.0 * Visible);
	assert(Mean > 70.0 && Mean < 170.0);
	assert(std::sqrt(Var) > 20.0); // not evenly spaced
	assert(Usual >= static_cast<int>(Gaps.size() * 4 / 5));
	assert(Oncoming > Passed + PassedBy);
	assert(Passed > 0 && PassedBy > 0);
	assert(Visible < 0.45); // usually nobody in sight
}

void TestNobodyOverlaps()
{
	for (int Seed = 1; Seed <= 4; ++Seed)
	{
		Ride(Seed, 30.0 / 3.6, 0.5, true);
		Ride(Seed, 3.0, 0.5, false, 0.08);
		Ride(Seed, 16.0, 0.5, false, 0.08);
		Ride(Seed, 0.0, 0.3, true);
	}
}

void TestStagedPass()
{
	FSimulation Sim(3);
	FRoad Road;
	FView V = View(100.0, 8.0);
	Sim.Stage(V, 30.0, 200.0);
	assert(Sim.Riders().size() == 2);
	double Aside = 0.0;
	for (int I = 0; I < 30 * 20; ++I)
	{
		V.PlayerM += 8.0 / 30.0;
		Road.PlayerM = V.PlayerM;
		Sim.Step(1.0 / 30.0, V, Road);
		for (const FRider& R : Sim.Riders())
		{
			const double Along = std::abs(R.M - V.PlayerM);
			if (Along < 1.9)
			{
				// Each is by on its own side: the slower one kept right, the oncomer in its lane.
				assert(R.Dir > 0 ? R.LatM >= 0.7 + MinSideM : R.LatM <= 0.7 - ClearM + 1e-6);
				Aside = std::max(Aside, R.Dir > 0 ? R.LatM : 0.0);
			}
		}
	}
	assert(Aside > 1.4); // moved over for the player
}

void TestNarrowPath()
{
	// Ridden down the middle of a dirt path: nobody leaves it.
	FSimulation Sim(4);
	FRoad Road;
	Road.EdgeOfM = PathEdgeM;
	FView V = View(100.0, 8.0);
	V.PlayerLatM = 0.0;
	Sim.Stage(V, 30.0, 200.0);
	for (int I = 0; I < 30 * 20; ++I)
	{
		V.PlayerM += 8.0 / 30.0;
		Road.PlayerM = V.PlayerM;
		Sim.Step(1.0 / 30.0, V, Road);
		for (const FRider& R : Sim.Riders())
		{
			assert(I < 30 || std::abs(R.LatM) <= PathEdgeM + HardEdgeM - EdgeM + 1e-6); // eased on
			assert(std::abs(R.M - V.PlayerM) > 1.6 || std::abs(R.LatM) > 0.55);
		}
	}
}

void TestNobodyFromBehindAtTheStart()
{
	// Just setting off, a rider "faster" than a standing player would never catch up.
	for (int Seed = 1; Seed <= 200; ++Seed)
	{
		FSimulation Sim(Seed);
		FRoad Road;
		FView View;
		View.TrackLenM = 9000.0;
		View.PlayerSpeed = 0.5;
		for (int Tick = 0; Tick < 100; ++Tick)
		{
			Sim.Step(0.1, View, Road);
			for (const FRider& R : Sim.Riders())
			{
				assert(R.Dir < 0);
			}
		}
	}
}

void TestRaceHasNobody()
{
	FSimulation Sim(1);
	FRoad Road;
	FView V = View(0.0, 8.0);
	Sim.Stage(V, 30.0, 200.0);
	V.bRace = true;
	for (int I = 0; I < 30 * 900; ++I)
	{
		V.PlayerM = std::fmod(V.PlayerM + 8.0 / 30.0, V.TrackLenM);
		Road.PlayerM = V.PlayerM;
		Sim.Step(1.0 / 30.0, V, Road);
		assert(Sim.Riders().empty());
	}
}

void TestGradeAndLean()
{
	assert(GradeFactor(0.0) == 1.0);
	assert(GradeFactor(0.06) < 0.7 && GradeFactor(-0.06) > 1.3);
	assert(GradeFactor(0.3) >= 0.55 && GradeFactor(-0.3) <= 1.5);
	assert(LeanDeg(8.0, 0.02) > 5.0 && LeanDeg(8.0, -0.02) < -5.0);
	assert(LeanDeg(13.0, 1.0) == 20.0);
}

void TestSwitchbackSpawnsOutOfSight()
{
	// The road folds back: a metre of it is a third of a metre in a straight line.
	FSimulation Sim(5);
	FRoad Road;
	Road.Bend = 0.55;
	double PlayerM = 0.0;
	std::map<int, bool> Known;
	for (int I = 0; I < 30 * 1800; ++I)
	{
		PlayerM += 8.0 / 30.0;
		const FView V = View(PlayerM, 8.0);
		Road.PlayerM = V.PlayerM;
		Sim.Step(1.0 / 30.0, V, Road);
		for (const FRider& R : Sim.Riders())
		{
			if (!Known.count(R.Id) && R.Dir < 0)
			{
				assert(Road.Straight(R, R.M) >= SpawnAheadStraightM - 10.0);
			}
			Known[R.Id] = true;
		}
	}
	assert(!Known.empty());
}

void TestTurnOffAndTeleport()
{
	FSimulation Sim(2);
	FRoad Road;
	FView V = View(100.0, 8.0);
	Sim.Stage(V, 30.0, 200.0);
	// A turn: the slower rider is on the new track, the oncomer is left on the old road.
	Sim.Retrack(9000.0, true,
	            [](const FRider& R, double& Out)
	            {
		            Out = R.M - 50.0;
		            return R.Dir > 0;
	            });
	V = View(50.0, 8.0);
	V.TrackLenM = 9000.0;
	Road.PlayerM = V.PlayerM;
	Sim.Step(1.0 / 30.0, V, Road);
	assert(Sim.Riders().size() == 2);
	assert(!Sim.Riders()[0].bDetached && std::abs(Sim.Riders()[0].M - 80.0) < 1.0);
	assert(Sim.Riders()[1].bDetached && Sim.Riders()[1].TrackLenM == 20000.0);
	// A jump elsewhere starts afresh.
	V.PlayerM = 5000.0;
	Road.PlayerM = V.PlayerM;
	Sim.Step(1.0 / 30.0, V, Road);
	assert(Sim.Riders().empty());
}

void TestCadenceAndCrankTurns()
{
	// Deterministic, uniformly distributed in [60, 90] rpm across rider IDs.
	constexpr int N = 10000;
	int Bins[6] = {};
	double Sum = 0.0, SumSq = 0.0, PhaseSum = 0.0;
	for (int Id = 1; Id <= N; ++Id)
	{
		const double C = CadenceForId(Id);
		const double P = CrankPhaseForId(Id);
		assert(C == CadenceForId(Id));
		assert(P == CrankPhaseForId(Id));
		assert(C >= CadenceMinRpm && C <= CadenceMaxRpm);
		assert(P >= 0.0 && P < 1.0);
		const int Bin = std::min(5, static_cast<int>((C - CadenceMinRpm) / 5.0));
		++Bins[Bin];
		Sum += C;
		SumSq += C * C;
		PhaseSum += P;
	}
	const double Mean = Sum / N;
	const double Sd = std::sqrt(SumSq / N - Mean * Mean);
	const double PhaseMean = PhaseSum / N;
	assert(std::abs(Mean - 75.0) < 0.5);
	assert(std::abs(Sd - 30.0 / std::sqrt(12.0)) < 0.5);
	assert(std::abs(PhaseMean - 0.5) < 0.02);
	for (int Count : Bins)
	{
		assert(Count > 1500 && Count < 1850); // ~1667 expected per 5 rpm bucket
	}

	// Across a 60 s ride, each rider keeps its ID-seeded cadence and integrates CrankTurns over Dt.
	FSimulation Sim(7);
	FRoad Road;
	FView V = View(100.0, 8.0);
	Sim.Stage(V, 30.0, 200.0);
	assert(Sim.Riders().size() == 2);
	const int Id0 = Sim.Riders()[0].Id;
	const int Id1 = Sim.Riders()[1].Id;
	const double Cad0 = CadenceForId(Id0);
	const double Cad1 = CadenceForId(Id1);
	double Last0 = CrankPhaseForId(Id0), Last1 = CrankPhaseForId(Id1);
	assert(std::abs(Sim.Riders()[0].CrankTurns - Last0) < 1e-12);
	assert(std::abs(Sim.Riders()[1].CrankTurns - Last1) < 1e-12);
	double Turns0 = 0.0, Turns1 = 0.0;
	const double Dt = 1.0 / 60.0;
	for (int I = 0; I < 3600; ++I)
	{
		Road.PlayerM = V.PlayerM;
		Sim.Step(Dt, V, Road);
		for (const FRider& R : Sim.Riders())
		{
			assert(R.CadenceRpm == CadenceForId(R.Id));
			assert(R.CadenceRpm >= CadenceMinRpm && R.CadenceRpm <= CadenceMaxRpm);
			assert(R.CrankTurns >= 0.0 && R.CrankTurns < 1.0);
			if (R.Id == Id0)
			{
				Turns0 += std::fmod(R.CrankTurns - Last0 + 1.0, 1.0);
				Last0 = R.CrankTurns;
			}
			else if (R.Id == Id1)
			{
				Turns1 += std::fmod(R.CrankTurns - Last1 + 1.0, 1.0);
				Last1 = R.CrankTurns;
			}
		}
	}
	assert(std::abs(Turns0 - Cad0) < 0.05);
	assert(std::abs(Turns1 - Cad1) < 0.05);

	// Stopped rider at the end of an open route stops spinning the cranks.
	FSimulation StopSim(9);
	FView Open;
	Open.TrackLenM = 2000.0;
	Open.bClosed = false;
	Open.PlayerM = 1995.0;
	Open.PlayerSpeed = 0.0;
	StopSim.Stage(Open, 4.9, -200.0);
	Road.PlayerM = Open.PlayerM;
	for (int I = 0; I < 60; ++I)
	{
		StopSim.Step(Dt, Open, Road);
	}
	const double StoppedPhase = StopSim.Riders()[0].CrankTurns;
	assert(StopSim.Riders()[0].Speed == 0.0);
	for (int I = 0; I < 60; ++I)
	{
		StopSim.Step(Dt, Open, Road);
	}
	assert(StopSim.Riders()[0].CrankTurns == StoppedPhase);
}
} // namespace

int main()
{
	TestFrequencyAndSpacing();
	TestNobodyOverlaps();
	TestStagedPass();
	TestNarrowPath();
	TestNobodyFromBehindAtTheStart();
	TestRaceHasNobody();
	TestGradeAndLean();
	TestSwitchbackSpawnsOutOfSight();
	TestTurnOffAndTeleport();
	TestCadenceAndCrankTurns();
	std::puts("road riders: ok");
}
