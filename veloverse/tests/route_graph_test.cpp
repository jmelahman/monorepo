// Checks RouteGraph.h without the engine. Run with tests/run.sh.
#include "RouteGraph.h"

#include <cstdio>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static bool Near(double A, double B, double Tol) { return std::abs(A - B) <= Tol; }

// A straight road a metre apart, rising Rise over it, each of its first Split metres in island
// First and the rest in Second.
static FNetRoad Straight(const char* A, const char* B, FPoint3 P, FPoint3 Q, double Rise = 0.0,
                         const char* First = "Coast", const char* Second = nullptr, double Split = 0.0)
{
	FNetRoad R{A, B, {}, {}};
	const double Len = std::hypot(Q.X - P.X, Q.Y - P.Y);
	const int N = static_cast<int>(std::round(Len));
	for (int K = 0; K <= N; ++K)
	{
		const double F = static_cast<double>(K) / N;
		R.Points.push_back({P.X + (Q.X - P.X) * F, P.Y + (Q.Y - P.Y) * F, P.Z + Rise * F});
	}
	for (double M = 0.0; M <= Len; M += FRoadNetwork::IslandEvery)
	{
		R.Islands.push_back(Second && M >= Split ? Second : First);
	}
	return R;
}

// Every way across each junction but straight back, as network_export writes them.
static void AllTurns(FRoadNetwork& Net)
{
	Net.Turns.clear();
	for (const FNetNode& N : Net.Nodes)
	{
		std::vector<std::pair<int, bool>> Ends; // (road, at its B end)
		for (size_t R = 0; R < Net.Roads.size(); ++R)
		{
			if (Net.Roads[R].A == N.Id)
			{
				Ends.push_back({static_cast<int>(R), false});
			}
			if (Net.Roads[R].B == N.Id)
			{
				Ends.push_back({static_cast<int>(R), true});
			}
		}
		for (const auto& [I, IB] : Ends)
		{
			for (const auto& [J, JB] : Ends)
			{
				if (I != J || IB != JB)
				{
					Net.Turns.push_back({N.Id, I, IB, J, !JB, {}});
				}
			}
		}
	}
	Net.Index();
}

int main()
{
	// A 2 km square, A B C D, with a diagonal from A to C; the climb is all up B to C.
	FRoadNetwork Net;
	Net.Nodes = {{"A", "Quay", true, {0, 0, 0}},
	             {"B", "Mill", true, {2000, 0, 0}},
	             {"C", "Pass", true, {2000, 2000, 100}},
	             {"D", "Moor", true, {0, 2000, 0}}};
	Net.Roads = {Straight("A", "B", {0, 0, 0}, {2000, 0, 0}),
	             Straight("B", "C", {2000, 0, 0}, {2000, 2000, 0}, 100.0, "Coast", "Vael", 1000.0),
	             Straight("C", "D", {2000, 2000, 100}, {0, 2000, 100}, -100.0, "Vael"),
	             Straight("D", "A", {0, 2000, 0}, {0, 0, 0}),
	             Straight("A", "C", {0, 0, 0}, {2000, 2000, 0}, 100.0)};
	AllTurns(Net);
	Check(Net.Turns.size() == 3 * 2 + 2 * 1 + 3 * 2 + 2 * 1, "every junction's turns", double(Net.Turns.size()));

	const auto Diag = Net.Path("A", "C");
	Check(Diag && Diag->size() == 1 && (*Diag)[0] == FLeg{4, true}, "A to C takes the diagonal", Diag ? double(Diag->size()) : -1.0);
	const auto Back = Net.Path("C", "A", FLeg{4, true});
	Check(Back && Back->size() == 2 && !((*Back)[0] == FLeg{4, false}), "C to A after the diagonal won't go back along it",
	      Back ? double(Back->size()) : -1.0);

	// Take away the turn from D's road into the diagonal: arriving from D, A to C goes round by B.
	{
		FRoadNetwork Cut = Net;
		Cut.Turns.erase(std::remove_if(Cut.Turns.begin(), Cut.Turns.end(),
		                               [](const FNetTurn& T) { return T.Node == "A" && T.From == 3 && T.To == 4; }),
		                Cut.Turns.end());
		Cut.Index();
		const auto Round = Cut.Path("A", "C", FLeg{3, true});
		Check(Round && Round->size() == 2 && (*Round)[0] == FLeg{0, true} && (*Round)[1] == FLeg{1, true},
		      "with no turn into the diagonal it goes by B", Round ? double(Round->size()) : -1.0);
	}

	// A loop through A and C: the diagonal one way, by D or B the other, and the line closes at A.
	{
		const auto Plan = Net.Plan({"A", "C"}, true);
		Check(Plan && Plan->bClosed && Plan->Legs.size() == 3, "the A, C loop has three roads", Plan ? double(Plan->Legs.size()) : -1.0);
		if (Plan)
		{
			const FRouteLine L = Net.Line(*Plan);
			const double Want = 2000.0 * std::sqrt(2.0) + 4000.0;
			Check(Near(L.Metres, Want, 2.0), "its length", L.Metres);
			Check(Near(static_cast<double>(L.Points.size()), Want, 2.0), "a point a metre", double(L.Points.size()));
			Check(Near(L.Climb, 100.0, 1.0), "it climbs the diagonal's 100 m", L.Climb);
			// Either way round is as long: out by the diagonal, or by B and home down it.
			Check(L.StopMetres.size() == 2 && Near(L.StopMetres[0], 0.0, 1e-9) &&
			          (Near(L.StopMetres[1], 2000.0 * std::sqrt(2.0), 2.0) || Near(L.StopMetres[1], 4000.0, 2.0)),
			      "the stops are where the roads change", L.StopMetres.size() > 1 ? L.StopMetres[1] : -1.0);
		}
	}

	// An out-and-back the long way: A to B to C to D, open.
	{
		const auto Plan = Net.Plan({"A", "B", "C", "D"}, false);
		Check(Plan && !Plan->bClosed && Plan->Legs.size() == 3, "A, B, C, D rides three roads", Plan ? double(Plan->Legs.size()) : -1.0);
		if (Plan)
		{
			const FRouteLine L = Net.Line(*Plan);
			Check(Near(L.Metres, 6000.0, 1.0) && Near(L.Points.back().X, 0.0, 1e-6) && Near(L.Points.back().Y, 2000.0, 1e-6),
			      "it ends at D", L.Metres);
			// Coast for 3 km, Vael for 3 km: B to C is half Coast, half Vael, then all of C to D.
			Check(L.Stretches.size() == 2 && L.Stretches[0].first == "Coast" && L.Stretches[1].first == "Vael" &&
			          Near(L.Stretches[1].second, 3000.0, 60.0),
			      "its islands in order", L.Stretches.size() > 1 ? L.Stretches[1].second : -1.0);
		}
	}

	// Repeated stops count once; an unknown stop, or one stop, makes no route.
	{
		const auto Plan = Net.Plan({"A", "A", "B", "B"}, false);
		Check(Plan && Plan->Legs.size() == 1, "repeated stops count once", Plan ? double(Plan->Legs.size()) : -1.0);
		Check(!Net.Plan({"A", "Nowhere"}, false), "an unknown stop", 0.0);
		Check(!Net.Plan({"A"}, true), "a single stop", 0.0);
		Check(Net.Plan({"A", "C", "A"}, true).has_value(), "a loop given back to its start", 0.0);
	}

	// A dead end: one road, no way to turn, so no loop.
	{
		FRoadNetwork Spur;
		Spur.Nodes = {{"A", "A", true, {0, 0, 0}}, {"B", "B", true, {500, 0, 0}}};
		Spur.Roads = {Straight("A", "B", {0, 0, 0}, {500, 0, 0})};
		AllTurns(Spur);
		Check(Spur.Plan({"A", "B"}, false).has_value(), "the spur one way", 0.0);
		Check(!Spur.Plan({"A", "B"}, true), "no loop on a spur", 0.0);
	}

	// A turn's connector is ridden: a dog-leg at B whose two roads leave a 10 m gap.
	{
		FRoadNetwork Dog;
		Dog.Nodes = {{"A", "A", true, {0, 0, 0}}, {"B", "B", true, {105, 0, 0}}, {"C", "C", true, {110, 100, 0}}};
		Dog.Roads = {Straight("A", "B", {0, 0, 0}, {100, 0, 0}), Straight("B", "C", {110, 0, 0}, {110, 100, 0})};
		Dog.Turns = {{"B", 0, true, 1, true, {{102.5, 0, 0}, {105, 0, 0}, {107.5, 0, 0}}}};
		Dog.Index();
		const auto Plan = Dog.Plan({"A", "C"}, false);
		const FRouteLine L = Plan ? Dog.Line(*Plan) : FRouteLine();
		Check(Plan && Near(L.Metres, 210.0, 1e-6), "the connector's 10 m is in the line", L.Metres);
	}

	// A trap: the short way into B (straight from A) has no turn on to C; only the way round by X
	// does. Planning each stop on its own would take the short way and get stuck at B.
	{
		FRoadNetwork Trap;
		Trap.Nodes = {{"A", "A", true, {0, 0, 0}}, {"X", "X", true, {50, 80, 0}}, {"B", "B", true, {100, 0, 0}},
		              {"C", "C", true, {200, 0, 0}}};
		Trap.Roads = {Straight("A", "B", {0, 0, 0}, {100, 0, 0}), Straight("A", "X", {0, 0, 0}, {50, 80, 0}),
		              Straight("X", "B", {50, 80, 0}, {100, 0, 0}), Straight("B", "C", {100, 0, 0}, {200, 0, 0})};
		Trap.Turns = {{"X", 1, true, 2, true, {}}, {"B", 2, true, 3, true, {}}};
		Trap.Index();
		const auto Plan = Trap.Plan({"A", "B", "C"}, false);
		Check(Plan && Plan->Legs.size() == 3 && Plan->Legs[0] == FLeg{1, true}, "it goes round by X to get on to C",
		      Plan ? double(Plan->Legs.size()) : -1.0);
		if (Plan)
		{
			const FRouteLine L = Trap.Line(*Plan);
			Check(L.StopMetres.size() == 3 && Near(L.StopMetres[1], 2.0 * std::hypot(50.0, 80.0), 2.0) &&
			          Near(L.StopMetres[2], L.Metres, 1e-9),
			      "an open route's stops end at its finish", L.StopMetres.size() > 2 ? L.StopMetres[2] : -1.0);
		}
		size_t Stuck = 0;
		Check(!Trap.Plan({"A", "C", "B"}, false, &Stuck) && Stuck == 2, "C is a dead end, so it's stuck at B",
		      double(Stuck));
		Check(!Trap.Plan({"A", "Nowhere"}, false, &Stuck) && Stuck == 1, "stuck at an unknown stop", double(Stuck));
	}

	// A loop that must not set out the shortest way: A to B is shortest by road 0, but only road 1
	// leads back round into it; the loop out by 1 and home by 0 closes.
	{
		FRoadNetwork Ring;
		Ring.Nodes = {{"A", "A", true, {0, 0, 0}}, {"B", "B", true, {100, 0, 0}}};
		Ring.Roads = {Straight("A", "B", {0, 0, 0}, {100, 0, 0}), Straight("A", "B", {0, 0, 0}, {100, 0, 0})};
		Ring.Roads[1].Points.insert(Ring.Roads[1].Points.begin() + 50, {50, 30, 0}); // a little longer
		// Only up road 1 and back down road 0, and round at A from 0 into 1.
		Ring.Turns = {{"B", 1, true, 0, false, {}}, {"A", 0, false, 1, true, {}}};
		Ring.Index();
		const auto Plan = Ring.Plan({"A", "B"}, true);
		Check(Plan && Plan->Legs.size() == 2 && Plan->Legs[0] == FLeg{1, true} && Plan->Legs[1] == FLeg{0, false},
		      "the loop sets out the way it can close", Plan ? double(Plan->Legs.size()) : -1.0);
	}

	// A turn's connector counts in the choice: two ways A to B, the shorter by road with a long
	// detour across its junction.
	{
		FRoadNetwork Det;
		Det.Nodes = {{"A", "A", true, {0, 0, 0}}, {"M", "M", true, {50, 0, 0}}, {"N", "N", true, {50, 10, 0}},
		             {"B", "B", true, {100, 0, 0}}};
		Det.Roads = {Straight("A", "M", {0, 0, 0}, {50, 0, 0}), Straight("M", "B", {50, 0, 0}, {100, 0, 0}),
		             Straight("A", "N", {0, 0, 0}, {50, 10, 0}), Straight("N", "B", {50, 10, 0}, {100, 0, 0})};
		Det.Turns = {{"M", 0, true, 1, true, {{50, 200, 0}}}, {"N", 2, true, 3, true, {}}};
		Det.Index();
		const auto Way = Det.Path("A", "B");
		Check(Way && Way->size() == 2 && (*Way)[0] == FLeg{2, true}, "a long connector is avoided",
		      Way ? double(Way->size()) : -1.0);
	}

	// A degree-2 base node (MOOR_E) aliases to its degree-3 split junction (MOOR_E_17) so a loop
	// MOOR_E -> MOOR_C -> MOOR_N closes directly at the 3-way split without detouring via MOOR_S.
	{
		FRoadNetwork Moor;
		Moor.Nodes = {
		    {"MOOR_E", "East Moor", true, {0, 0, 0}},
		    {"MOOR_E_17", "East Moor", false, {36, 0, 0}},
		    {"MOOR_C", "Moor Crossroads", true, {4000, 0, 0}},
		    {"MOOR_N", "East Bridgehead", true, {2000, 3000, 0}},
		    {"MOOR_S", "South Moor", true, {2000, -3000, 0}},
		};
		Moor.Roads = {
		    Straight("MOOR_S", "MOOR_E", {2000, -3000, 0}, {0, 0, 0}),          // 0
		    Straight("MOOR_E", "MOOR_E_17", {0, 0, 0}, {36, 0, 0}),             // 1
		    Straight("MOOR_E_17", "MOOR_C", {36, 0, 0}, {4000, 0, 0}),          // 2
		    Straight("MOOR_C", "MOOR_N", {4000, 0, 0}, {2000, 3000, 0}),        // 3
		    Straight("MOOR_N", "MOOR_E_17", {2000, 3000, 0}, {36, 0, 0}),       // 4
		    Straight("MOOR_C", "MOOR_S", {4000, 0, 0}, {2000, -3000, 0}),       // 5
		};
		Moor.Turns = {
		    {"MOOR_E", 0, true, 1, true, {}},      {"MOOR_E", 1, false, 0, false, {}},
		    {"MOOR_E_17", 1, true, 2, true, {}},   {"MOOR_E_17", 1, true, 4, false, {}},
		    {"MOOR_E_17", 2, false, 1, false, {}}, {"MOOR_E_17", 2, false, 4, false, {}},
		    {"MOOR_E_17", 4, true, 1, false, {}},  {"MOOR_E_17", 4, true, 2, true, {}},
		    {"MOOR_C", 2, true, 3, true, {}},      {"MOOR_C", 2, true, 5, true, {}},
		    {"MOOR_C", 3, false, 2, false, {}},    {"MOOR_C", 3, false, 5, true, {}},
		    {"MOOR_C", 5, false, 2, false, {}},    {"MOOR_C", 5, false, 3, true, {}},
		    {"MOOR_N", 3, true, 4, true, {}},      {"MOOR_N", 4, false, 3, false, {}},
		    {"MOOR_S", 5, true, 0, true, {}},      {"MOOR_S", 0, false, 5, false, {}},
		};
		Moor.Index();
		const auto Plan = Moor.Plan({"MOOR_E", "MOOR_C", "MOOR_N"}, true);
		Check(Plan && Plan->Legs.size() == 3 && Plan->Legs[0] == FLeg{2, true} && Plan->Legs[1] == FLeg{3, true} &&
		          Plan->Legs[2] == FLeg{4, true},
		      "split junction loop skips South Moor detour", Plan ? double(Plan->Legs.size()) : -1.0);

		// Approaching MOOR_C along road 2 (MOOR_E_17 -> MOOR_C, heading +X) within 150 m:
		// road 5 goes to South Moor (Y = -3000, left in UE XY: AngleDeg < 0) and
		// road 3 goes to East Bridgehead (Y = +3000, right in UE XY: AngleDeg > 0).
		const std::vector<FPoint3> AheadToNorth = {{3980, 30, 0}, {3950, 75, 0}, {3900, 150, 0}};
		const auto Up = Moor.FindUpcomingJunction({3900, 0, 0}, 1.0, 0.0, AheadToNorth, 200.0);
		Check(Up.has_value() && Up->NodeId == "MOOR_C" && Up->Options.size() == 2 && Near(Up->DistToJunctionM, 100.0, 3.0),
		      "upcoming junction detects MOOR_C at ~100 m with 2 turns", Up ? Up->DistToJunctionM : -1.0);
		if (Up && Up->Options.size() == 2)
		{
			Check(Up->Options[0].DestId == "MOOR_S" && Up->Options[0].AngleDeg < 0.0 &&
			          Up->Options[1].DestId == "MOOR_N" && Up->Options[1].AngleDeg > 0.0 && Up->DefaultIndex == 1,
			      "turn options sorted left-to-right with active route marked default", double(Up->DefaultIndex));
			// Branching left onto South Moor (Options[0]) builds a valid closed loop starting [InLeg, ChosenLeg, ...].
			const auto Br = Moor.BranchFrom(Up->InLeg, Up->Options[0].OutLeg);
			Check(Br.has_value() && Br->bClosed && Br->Legs.size() >= 3 && Br->Legs[0] == Up->InLeg &&
			          Br->Legs[1] == Up->Options[0].OutLeg,
			      "BranchFrom builds a closed loop onto chosen turn", Br ? double(Br->Legs.size()) : -1.0);
		}
		// Continuing past the end of a 1-way route arriving at MOOR_C along road 2 builds a closed continuation.
		const auto Cont = Moor.ContinueFrom({3995, 0, 0}, 1.0, 0.0);
		Check(Cont.has_value() && Cont->bClosed && Cont->Legs.size() >= 3 && Cont->Legs[0] == FLeg{2, true},
		      "ContinueFrom seamlessly continues past a 1-way route finish", Cont ? double(Cont->Legs.size()) : -1.0);
	}

	// A road W -> J forks at J to N and S; a deck runs 5 m to its side and 12 m above it, J2 a
	// junction at the deck's end. A rider on the deck, 2 m off its centre (so nearer the low road
	// across), must find the deck, not the fork below.
	{
		FRoadNetwork Deck;
		Deck.Nodes = {{"W", "West", true, {-500, 0, 0}},     {"J", "Fork", true, {0, 0, 0}},
		              {"N", "North", true, {0, 800, 0}},      {"S", "South", true, {0, -800, 0}},
		              {"U", "Deck West", true, {-600, 5, 12}}, {"J2", "Deck End", true, {1500, 5, 12}},
		              {"V1", "Deck North", true, {1500, 800, 12}}, {"V2", "Deck South", true, {1500, -800, 12}}};
		Deck.Roads = {Straight("W", "J", {-500, 0, 0}, {0, 0, 0}),          // 0
		              Straight("J", "N", {0, 0, 0}, {0, 800, 0}),           // 1
		              Straight("J", "S", {0, 0, 0}, {0, -800, 0}),          // 2
		              Straight("U", "J2", {-600, 5, 12}, {1500, 5, 12}),    // 3
		              Straight("J2", "V1", {1500, 5, 12}, {1500, 800, 12}), // 4
		              Straight("J2", "V2", {1500, 5, 12}, {1500, -800, 12})};
		AllTurns(Deck);
		const std::vector<FPoint3> Ahead = {{-125, 5, 12}, {-100, 5, 12}, {-50, 5, 12}};
		const auto Up = Deck.FindUpcomingJunction({-150, 3, 12}, 1.0, 0.0, Ahead, 200.0);
		Check(!Up.has_value(), "a fork under a deck isn't offered to a rider on it", Up ? Up->DistToJunctionM : -1.0);
		const auto Low = Deck.FindUpcomingJunction({-150, 1, 0}, 1.0, 0.0, Ahead, 200.0);
		Check(Low.has_value() && Low->NodeId == "J", "the rider on the road below gets the fork",
		      Low ? Low->DistToJunctionM : -1.0);
		// The route ahead runs along the deck, so none of the fork's options is on route: none is
		// marked, and the default is the straightest.
		if (Low)
		{
			bool bAny = false;
			for (const FTurnOption& O : Low->Options)
			{
				bAny = bAny || O.bOnRoute;
			}
			Check(!Low->bRouteKnown && !bAny, "an unmatched route marks no option on route", double(Low->DefaultIndex));
		}
	}

	// W -> J forks to K, which runs on to a dead end L, and to M, which is a dead end itself: no
	// way leads back round. Branching to K rides on to L instead of stopping at K.
	{
		FRoadNetwork Spur;
		Spur.Nodes = {{"W", "West", true, {-500, 0, 0}}, {"J", "Fork", true, {0, 0, 0}},
		              {"K", "Bend", true, {600, 300, 0}},  {"L", "Cove", true, {1600, 300, 0}},
		              {"M", "Point", true, {600, -300, 0}}, {"K2", "Cliff", true, {600, 1300, 0}}};
		Spur.Roads = {Straight("W", "J", {-500, 0, 0}, {0, 0, 0}),        // 0
		              Straight("J", "K", {0, 0, 0}, {600, 300, 0}),       // 1
		              Straight("K", "L", {600, 300, 0}, {1600, 300, 0}),  // 2
		              Straight("J", "M", {0, 0, 0}, {600, -300, 0}),      // 3
		              Straight("K", "K2", {600, 300, 0}, {600, 1300, 0})}; // 4
		AllTurns(Spur);
		const auto Br = Spur.BranchFrom({0, true}, {1, true});
		Check(Br && !Br->bClosed && Br->Legs.size() == 3 && Br->Legs[2] == FLeg{2, true},
		      "a branch with no way back rides on along the straightest road", Br ? double(Br->Legs.size()) : -1.0);
		// At the dead end there's nothing to continue on to.
		const auto End = Spur.ContinueFrom({1598, 300, 0}, 1.0, 0.0);
		Check(!End.has_value(), "ContinueFrom stops at a dead end", End ? double(End->Legs.size()) : -1.0);
	}

	// A degree-2 base with two splits named after it takes the nearer, whatever the order.
	{
		for (const bool bFarFirst : {true, false})
		{
			FRoadNetwork Alias;
			const FNetNode Far{"E_9", "", false, {900, 0, 0}};
			const FNetNode Close{"E_17", "", false, {40, 0, 0}};
			Alias.Nodes = {{"E", "East", true, {0, 0, 0}}, bFarFirst ? Far : Close, bFarFirst ? Close : Far,
			               {"A", "A", true, {40, 500, 0}}, {"B", "B", true, {900, 500, 0}},
			               {"C", "C", true, {900, -500, 0}}};
			Alias.Roads = {Straight("E", "E_17", {0, 0, 0}, {40, 0, 0}),
			               Straight("E", "E_9", {0, 0, 0}, {900, 0, 0}),
			               Straight("E_17", "A", {40, 0, 0}, {40, 500, 0}),
			               Straight("E_17", "C", {40, 0, 0}, {900, -500, 0}),
			               Straight("E_9", "B", {900, 0, 0}, {900, 500, 0}),
			               Straight("E_9", "C", {900, 0, 0}, {900, -500, 0})};
			AllTurns(Alias);
			Check(Alias.CanonicalId("E") == "E_17", bFarFirst ? "a split alias takes the nearer (far listed first)"
			                                                  : "a split alias takes the nearer (near listed first)",
			      0.0);
		}
	}

	// The fixed fork names alias the same way.
	for (const char* Fork : {"E_FORK", "E_FORK2"})
	{
		FRoadNetwork Alias;
		Alias.Nodes = {{"E", "East", true, {0, 0, 0}}, {Fork, "", false, {40, 0, 0}},
		               {"A", "A", true, {40, 500, 0}}, {"B", "B", true, {-500, 0, 0}},
		               {"C", "C", true, {900, -500, 0}}};
		Alias.Roads = {Straight("E", Fork, {0, 0, 0}, {40, 0, 0}), Straight("E", "B", {0, 0, 0}, {-500, 0, 0}),
		               Straight(Fork, "A", {40, 0, 0}, {40, 500, 0}),
		               Straight(Fork, "C", {40, 0, 0}, {900, -500, 0})};
		AllTurns(Alias);
		Check(Alias.CanonicalId("E") == Fork, "a base aliases to its _FORK split", 0.0);
	}

	std::printf(Failures ? "%d FAILED\n" : "all passed\n", Failures);
	return Failures ? 1 : 0;
}
