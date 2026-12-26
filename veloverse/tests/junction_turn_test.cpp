// Checks FJunctionTurnState and FindUpcomingJunctionAt without the engine, including all eight
// built-in routes from tests/data/hub_junctions.txt in both directions. Run with tests/run.sh.
#include "RouteGraph.h"

#include <algorithm>
#include <cmath>
#include <cstdio>
#include <filesystem>
#include <fstream>
#include <optional>
#include <sstream>
#include <string>
#include <vector>

using namespace Veloverse;
namespace fs = std::filesystem;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static FUpcomingJunction MakeSyntheticJunction(const char* NodeId, FLeg InLeg, int DefaultIdx, bool bKnown,
                                               double DistM, bool bReversedOrder = false)
{
	FUpcomingJunction J;
	J.NodeId = NodeId;
	J.NodeName = NodeId;
	J.InLeg = InLeg;
	J.DistToJunctionM = DistM;
	J.bRouteKnown = bKnown;
	FTurnOption A{{10, true}, "LEFT", "Left", -45.0, 0.0, false};
	FTurnOption B{{11, true}, "MID", "Mid", 0.0, 0.0, false};
	FTurnOption C{{12, true}, "RIGHT", "Right", 45.0, 0.0, false};
	if (bReversedOrder)
	{
		J.Options = {C, B, A};
	}
	else
	{
		J.Options = {A, B, C};
	}
	J.DefaultIndex = DefaultIdx;
	if (bKnown && DefaultIdx >= 0 && static_cast<size_t>(DefaultIdx) < J.Options.size())
	{
		J.Options[static_cast<size_t>(DefaultIdx)].bOnRoute = true;
	}
	return J;
}

struct FRouteSpec
{
	std::string Key;
	std::vector<FLeg> Legs;
};

static void ReadDeltaPts(std::istream& In, std::vector<FPoint3>& Out)
{
	size_t M = 0;
	In >> M;
	Out.resize(M);
	if (M == 0)
	{
		return;
	}
	long long Px = 0, Py = 0, Pz = 0;
	In >> Px >> Py >> Pz;
	Out[0] = {static_cast<double>(Px) * 0.1, static_cast<double>(Py) * 0.1, static_cast<double>(Pz) * 0.1};
	for (size_t K = 1; K < M; ++K)
	{
		long long Dx = 0, Dy = 0, Dz = 0;
		In >> Dx >> Dy >> Dz;
		Px += Dx;
		Py += Dy;
		Pz += Dz;
		Out[K] = {static_cast<double>(Px) * 0.1, static_cast<double>(Py) * 0.1, static_cast<double>(Pz) * 0.1};
	}
}

static bool LoadFixture(const fs::path& Path, FRoadNetwork& Net, std::vector<FRouteSpec>& Routes)
{
	std::ifstream In(Path);
	if (!In)
	{
		return false;
	}
	std::string Line;
	while (std::getline(In, Line))
	{
		if (!Line.empty() && Line[0] != '#')
		{
			break;
		}
	}
	std::istringstream Head(Line);
	std::string Tag;
	size_t N = 0;
	Head >> Tag >> N;
	if (Tag != "NODES")
	{
		return false;
	}
	for (size_t I = 0; I < N; ++I)
	{
		std::getline(In, Line);
		std::istringstream Ss(Line);
		FNetNode Nd;
		std::string NamedS, Xs, Ys, Zs;
		std::getline(Ss, Nd.Id, '\t');
		std::getline(Ss, NamedS, '\t');
		std::getline(Ss, Xs, '\t');
		std::getline(Ss, Ys, '\t');
		std::getline(Ss, Zs, '\t');
		std::getline(Ss, Nd.Name);
		Nd.bNamed = std::stoi(NamedS) != 0;
		Nd.At = {std::stod(Xs), std::stod(Ys), std::stod(Zs)};
		Net.Nodes.push_back(std::move(Nd));
	}
	In >> Tag >> N;
	for (size_t I = 0; I < N; ++I)
	{
		FNetRoad R;
		In >> R.A >> R.B;
		ReadDeltaPts(In, R.Points);
		Net.Roads.push_back(std::move(R));
	}
	In >> Tag >> N;
	for (size_t I = 0; I < N; ++I)
	{
		FNetTurn T;
		int Fb = 0, Ta = 0;
		In >> T.Node >> T.From >> Fb >> T.To >> Ta;
		T.bFromB = Fb != 0;
		T.bToA = Ta != 0;
		ReadDeltaPts(In, T.Points);
		Net.Turns.push_back(std::move(T));
	}
	Net.Index();
	In >> Tag >> N;
	for (size_t I = 0; I < N; ++I)
	{
		FRouteSpec Spec;
		size_t M = 0;
		In >> Spec.Key >> M;
		Spec.Legs.resize(M);
		for (size_t K = 0; K < M; ++K)
		{
			int Fwd = 0;
			In >> Spec.Legs[K].Road >> Fwd;
			Spec.Legs[K].bForward = Fwd != 0;
		}
		Routes.push_back(std::move(Spec));
	}
	return true;
}

static FPoint3 SampleWrap(const std::vector<FPoint3>& Pts, double S)
{
	const double L = static_cast<double>(Pts.size());
	S = std::fmod(std::fmod(S, L) + L, L);
	const size_t I = std::min(static_cast<size_t>(std::floor(S)), Pts.size() - 1);
	const double T = S - static_cast<double>(I);
	const FPoint3& A = Pts[I];
	const FPoint3& B = Pts[(I + 1) % Pts.size()];
	return {A.X + (B.X - A.X) * T, A.Y + (B.Y - A.Y) * T, A.Z + (B.Z - A.Z) * T};
}

static void TestStateMachine()
{
	// 1. Default flip mid-approach with NO choice made never leaves the route.
	{
		FJunctionTurnState St;
		St.Update(MakeSyntheticJunction("J", {0, true}, 0, true, 194.0));
		Check(St.SelectedIndex() == 0 && !St.ChosenLeg.has_value(),
		      "no choice follows initial default", static_cast<double>(St.SelectedIndex()));
		St.Update(MakeSyntheticJunction("J", {0, true}, 2, true, 189.0));
		Check(St.SelectedIndex() == 2 && !St.ChosenLeg.has_value(),
		      "no choice follows corrected default when default flips", static_cast<double>(St.SelectedIndex()));
		St.Update(MakeSyntheticJunction("J", {0, true}, 2, true, 5.0));
		Check(!St.TurnToExecute(6.0).has_value(), "no choice never executes a turn at 5 m", 0.0);
	}

	// 2. Deliberate choice stored as FLeg survives option reordering and executes the chosen leg.
	{
		FJunctionTurnState St;
		St.Update(MakeSyntheticJunction("J", {0, true}, 1, true, 150.0, false));
		St.SelectDelta(-1); // picks LEFT = {10, true} at index 0
		Check(St.SelectedIndex() == 0 && St.ChosenLeg.has_value() && *St.ChosenLeg == FLeg{10, true},
		      "SelectDelta(-1) stores LEFT FLeg", static_cast<double>(St.SelectedIndex()));
		// Options reorder: LEFT moves from index 0 to index 2; default MID stays at index 1.
		St.Update(MakeSyntheticJunction("J", {0, true}, 1, true, 5.0, true));
		const auto Exec = St.TurnToExecute(6.0);
		Check(St.SelectedIndex() == 2 && Exec.has_value() && *Exec == FLeg{10, true},
		      "chosen FLeg survives option reorder and highlight matches execution",
		      static_cast<double>(St.SelectedIndex()));
	}

	// 3. Selecting back to the route's own exit cancels the turn.
	{
		FJunctionTurnState St;
		St.Update(MakeSyntheticJunction("J", {0, true}, 1, true, 100.0));
		St.SelectDelta(1); // RIGHT
		Check(St.ChosenLeg.has_value() && *St.ChosenLeg == FLeg{12, true}, "SelectDelta(+1) picks RIGHT", 0.0);
		St.SelectDelta(-1); // back to MID (default)
		Check(!St.ChosenLeg.has_value() && St.SelectedIndex() == 1,
		      "SelectDelta back to default cancels choice", static_cast<double>(St.SelectedIndex()));
		St.SelectIndex(0); // click LEFT
		Check(St.ChosenLeg.has_value() && *St.ChosenLeg == FLeg{10, true}, "SelectIndex clicks LEFT", 0.0);
		St.SelectIndex(1); // click back to MID (default)
		Check(!St.ChosenLeg.has_value() && St.SelectedIndex() == 1,
		      "SelectIndex back to default cancels choice", static_cast<double>(St.SelectedIndex()));
	}

	// 4. Unknown route never executes a branch even if the rider clicked an option.
	{
		FJunctionTurnState St;
		St.Update(MakeSyntheticJunction("J", {0, true}, 1, false, 5.0));
		St.SelectIndex(0);
		Check(!St.TurnToExecute(6.0).has_value(), "unknown route never leaves the route", 0.0);
		// FinishPreferred still honours the rider's choice at a 1-way finish.
		const auto Pref = St.FinishPreferred();
		Check(Pref.has_value() && *Pref == FLeg{10, true},
		      "FinishPreferred keeps rider choice at 1-way finish", 0.0);
	}

	// 5. Route change (Clear) or moving to the next junction clears any previous choice.
	{
		FJunctionTurnState St;
		St.Update(MakeSyntheticJunction("J1", {0, true}, 1, true, 80.0));
		St.SelectIndex(0);
		St.Clear();
		St.Update(MakeSyntheticJunction("J1", {0, true}, 1, true, 5.0));
		Check(!St.ChosenLeg.has_value() && !St.TurnToExecute(6.0).has_value(),
		      "Clear before junction forgets prior choice", 0.0);

		St.Update(MakeSyntheticJunction("J1", {0, true}, 1, true, 50.0));
		St.SelectIndex(0);
		St.Update(MakeSyntheticJunction("J2", {2, true}, 1, true, 5.0));
		Check(!St.ChosenLeg.has_value() && !St.TurnToExecute(6.0).has_value(),
		      "advancing to next junction clears prior choice", 0.0);
	}
}

static void TestAllEightRoutes(const FRoadNetwork& Net, const std::vector<FRouteSpec>& Routes)
{
	int TotalJunctionPasses = 0;
	int UnwantedTurns = 0;
	int DefaultFlips = 0;
	int HighlightMismatches = 0;
	int DeliberateTurnFailures = 0;
	int CancelFailures = 0;
	int OldCodeUnwantedTurns = 0;

	for (const FRouteSpec& Spec : Routes)
	{
		FRoutePlan Plan;
		Plan.bClosed = true;
		Plan.Legs = Spec.Legs;
		const FRouteLine FwdLine = Net.Line(Plan);
		const std::vector<FPoint3> RevPts(FwdLine.Points.rbegin(), FwdLine.Points.rend());

		for (int Dir = 0; Dir < 2; ++Dir)
		{
			const std::vector<FPoint3>& Pts = Dir == 0 ? FwdLine.Points : RevPts;
			const double Len = static_cast<double>(Pts.size());

			for (double StepM : {1.0, 1.111})
			{
				FJunctionTurnState St;
				std::string LastNode;
				FLeg LastIn{-1, false};
				int LastDef = -1;
				// Track the exact old code (AheadM + latch SelectedTurn on first seen) to confirm regression.
				std::optional<FUpcomingJunction> OldUp;
				int OldSel = 0;
				bool bOldFired = false;

				// Track deliberate-turn test once per junction on step == 1.0 m.
				std::string LastDelibNode;
				bool bDelibTested = false;

				for (double S = 0.0; S < Len; S += StepM)
				{
					const FPoint3 Pos = SampleWrap(Pts, S);
					const FPoint3 PPrev = SampleWrap(Pts, S - 3.0);
					const FPoint3 PNext = SampleWrap(Pts, S + 3.0);
					const double FwdX = PNext.X - PPrev.X, FwdY = PNext.Y - PPrev.Y;

					// New path: exact junction-relative sampler + FJunctionTurnState.
					auto SampleAheadM = [&](double OffsetM) -> std::optional<FPoint3>
					{
						return SampleWrap(Pts, S + OffsetM);
					};
					auto NextJ = Net.FindUpcomingJunctionAt(Pos, FwdX, FwdY, SampleAheadM, 200.0);
					if (!NextJ.has_value() || !NextJ->bRouteKnown)
					{
						St.Clear();
						LastNode.clear();
						LastDef = -1;
						LastDelibNode.clear();
						bDelibTested = false;
					}
					else
					{
						const bool bSameJ = (LastNode == NextJ->NodeId && LastIn == NextJ->InLeg);
						if (!bSameJ)
						{
							++TotalJunctionPasses;
							LastNode = NextJ->NodeId;
							LastIn = NextJ->InLeg;
							LastDef = NextJ->DefaultIndex;
						}
						else if (LastDef != NextJ->DefaultIndex)
						{
							++DefaultFlips;
							std::printf("  FLIP %s %s step=%.3f s=%.1f node=%s dist=%.1f %d->%d\n",
							            Spec.Key.c_str(), Dir == 0 ? "FWD" : "REV", StepM, S,
							            NextJ->NodeId.c_str(), NextJ->DistToJunctionM, LastDef, NextJ->DefaultIndex);
							LastDef = NextJ->DefaultIndex;
						}

						St.Update(*NextJ);
						if (St.SelectedIndex() != NextJ->DefaultIndex)
						{
							++HighlightMismatches;
						}
						if (St.TurnToExecute(6.0).has_value())
						{
							++UnwantedTurns;
							std::printf("  UNWANTED %s %s step=%.3f s=%.1f node=%s dist=%.1f\n",
							            Spec.Key.c_str(), Dir == 0 ? "FWD" : "REV", StepM, S,
							            NextJ->NodeId.c_str(), NextJ->DistToJunctionM);
						}

						// Deliberate turn test: at every junction (on 1.0 m pass), verify one deliberate
						// off-route turn branches cleanly AND choosing back cancels it.
						if (StepM == 1.0 && NextJ->DistToJunctionM <= 6.0 &&
						    (LastDelibNode != NextJ->NodeId || !bDelibTested))
						{
							LastDelibNode = NextJ->NodeId;
							bDelibTested = true;
							const int Def = NextJ->DefaultIndex;
							const int Delta = (Def + 1 < static_cast<int>(NextJ->Options.size())) ? 1 : -1;
							const FLeg WantLeg = NextJ->Options[static_cast<size_t>(Def + Delta)].OutLeg;

							FJunctionTurnState Delib;
							Delib.Update(*NextJ);
							Delib.SelectDelta(Delta);
							const auto Exec = Delib.TurnToExecute(6.0);
							const bool bBranchOk = Exec.has_value() && *Exec == WantLeg &&
							                       Delib.SelectedIndex() == Def + Delta &&
							                       Net.BranchFrom(NextJ->InLeg, *Exec).has_value();
							if (!bBranchOk)
							{
								++DeliberateTurnFailures;
								std::printf("  DELIB_FAIL %s %s node=%s def=%d want=%d\n",
								            Spec.Key.c_str(), Dir == 0 ? "FWD" : "REV",
								            NextJ->NodeId.c_str(), Def, Def + Delta);
							}
							// Choosing back to the route's own exit cancels the turn.
							Delib.SelectDelta(-Delta);
							if (Delib.TurnToExecute(6.0).has_value() || Delib.SelectedIndex() != Def)
							{
								++CancelFailures;
							}
						}
					}

					// Old-code regression check: simulate the exact pre-fix logic (sparse AheadM
					// against one 35 m probe per exit with no separation margin, latching an index).
					if (StepM == 1.0 && NextJ.has_value())
					{
						std::vector<FPoint3> Ahead;
						for (double Off : {25.0, 45.0, 70.0, 100.0, 140.0, 190.0, 240.0})
						{
							Ahead.push_back(SampleWrap(Pts, S + Off));
						}
						std::vector<double> ProbeD;
						for (const FTurnOption& O : NextJ->Options)
						{
							const auto& NPts = Net.Roads[static_cast<size_t>(O.OutLeg.Road)].Points;
							const size_t SIdx = std::min<size_t>(35, NPts.size() - 1);
							const FPoint3& Probe = O.OutLeg.bForward ? NPts[SIdx] : NPts[NPts.size() - 1 - SIdx];
							double MinD = INFINITY;
							for (const FPoint3& A : Ahead)
							{
								MinD = std::min(MinD, std::hypot(A.X - Probe.X, A.Y - Probe.Y));
							}
							ProbeD.push_back(MinD);
						}
						size_t BestOld = 0;
						for (size_t K = 1; K < ProbeD.size(); ++K)
						{
							if (ProbeD[K] < ProbeD[BestOld])
							{
								BestOld = K;
							}
						}
						const bool bOldKnown = ProbeD[BestOld] < 35.0;
						if (!bOldKnown)
						{
							OldUp.reset();
							OldSel = 0;
							bOldFired = false;
						}
						else
						{
							const bool bSameOld = OldUp.has_value() && OldUp->NodeId == NextJ->NodeId &&
							                      OldUp->InLeg == NextJ->InLeg &&
							                      OldUp->Options.size() == NextJ->Options.size();
							if (!bSameOld)
							{
								OldSel = static_cast<int>(BestOld);
								bOldFired = false;
							}
							OldUp = *NextJ;
							if (OldUp->DistToJunctionM <= 6.0 && OldSel != static_cast<int>(BestOld) && !bOldFired)
							{
								bOldFired = true;
								++OldCodeUnwantedTurns;
							}
						}
					}
				}
			}
		}
	}

	Check(TotalJunctionPasses >= 100, "walked all 8 routes both ways across all junctions",
	      static_cast<double>(TotalJunctionPasses));
	Check(UnwantedTurns == 0, "no choice made never leaves any of the 8 routes (both ways, 1.0m & 1.111m)",
	      static_cast<double>(UnwantedTurns));
	Check(DefaultFlips == 0, "junction-relative matcher never flips default on approach",
	      static_cast<double>(DefaultFlips));
	Check(HighlightMismatches == 0, "highlighted exit always equals route default when no choice made",
	      static_cast<double>(HighlightMismatches));
	Check(DeliberateTurnFailures == 0, "one deliberate turn at every junction branches onto chosen leg",
	      static_cast<double>(DeliberateTurnFailures));
	Check(CancelFailures == 0, "selecting back to the route's exit cancels deliberate turn",
	      static_cast<double>(CancelFailures));
	Check(OldCodeUnwantedTurns > 0, "old AheadM+latched-index logic still reproduces unwanted turns on fixture",
	      static_cast<double>(OldCodeUnwantedTurns));
}

int main()
{
	TestStateMachine();

	FRoadNetwork Net;
	std::vector<FRouteSpec> Routes;
	const fs::path Fixture = fs::path(__FILE__).parent_path() / "data" / "hub_junctions.txt";
	Check(LoadFixture(Fixture, Net, Routes) && Routes.size() == 8,
	      "loaded hub_junctions.txt with 8 routes", static_cast<double>(Routes.size()));
	if (Routes.size() == 8)
	{
		TestAllEightRoutes(Net, Routes);
	}

	std::printf(Failures ? "%d FAILED\n" : "all passed\n", Failures);
	return Failures ? 1 : 0;
}
