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

	// A loop through A and C: out by the diagonal, home by D or B, and the line closes at A.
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
			Check(L.StopMetres.size() == 2 && Near(L.StopMetres[0], 0.0, 1e-9) &&
			          Near(L.StopMetres[1], 2000.0 * std::sqrt(2.0), 2.0),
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

	std::printf(Failures ? "%d FAILED\n" : "all passed\n", Failures);
	return Failures ? 1 : 0;
}
