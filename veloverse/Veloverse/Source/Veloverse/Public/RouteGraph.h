// The world's roads as a graph, for routes the rider makes: each road between two junctions a
// metre apart, and every way across each junction as the built-in rides take it (written by
// make_world_level.py's network_export into routes.json, and from there onto DA_RideTrack).
// A route is a list of stops, ridden in order by the shortest way overall that only takes real
// turns (never back the way it came); a loop closes through a real turn too. Plain C++ with no engine
// types, in metres, tested by tests/route_graph_test.cpp.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>
#include <map>
#include <optional>
#include <queue>
#include <string>
#include <tuple>
#include <unordered_map>
#include <utility>
#include <vector>

namespace Veloverse
{
struct FPoint3
{
	double X = 0.0, Y = 0.0, Z = 0.0;
};

// The unnamed forks, as worlds built before 26 Dec 2026 called them (the number was a road's place in
// make_chain's list) and by the fixed names road_network.py gives them now. Saved and shared
// routes may hold either, and so may the built world until its next rebuild.
inline constexpr std::pair<const char*, const char*> ForkRenames[] = {
    {"URB_W_6", "URB_W_FORK"},
    {"GW_N_23", "GW_N_FORK"},
};

// The fixed name for a junction id, to write into anything that outlives a world.
inline std::string FixedForkId(const std::string& Id)
{
	for (const auto& [Old, Fixed] : ForkRenames)
	{
		if (Id == Old)
		{
			return Fixed;
		}
	}
	return Id;
}

struct FNetNode
{
	std::string Id, Name;
	bool bNamed = true; // false for a fork the roads were split at
	FPoint3 At;
};

struct FNetRoad
{
	std::string A, B;
	std::vector<FPoint3> Points;      // from A's mouth to B's, a metre apart
	std::vector<std::string> Islands; // the biome every IslandEvery metres from A

	double Metres() const
	{
		double M = 0.0;
		for (size_t I = 1; I < Points.size(); ++I)
		{
			M += std::hypot(Points[I].X - Points[I - 1].X, Points[I].Y - Points[I - 1].Y);
		}
		return M;
	}
};

// The way across Node from road From (arriving at its B end if bFromB, else its A end) into road
// To (leaving from its A end if bToA). Points are the connector between the mouths, ends excluded:
// none at a plain bend.
struct FNetTurn
{
	std::string Node;
	int From = 0;
	bool bFromB = true;
	int To = 0;
	bool bToA = true;
	std::vector<FPoint3> Points;
};

// A road ridden one way: forward is A to B.
struct FLeg
{
	int Road = 0;
	bool bForward = true;
	bool operator==(const FLeg& O) const { return Road == O.Road && bForward == O.bForward; }
};

struct FRoutePlan
{
	std::vector<FLeg> Legs;
	bool bClosed = false;
	std::vector<size_t> StopLegs; // the first leg out of each stop; Legs.size() for an open one's finish
};

struct FRouteLine
{
	std::vector<FPoint3> Points; // a metre apart; a closed one runs from its last back to its first
	std::vector<std::pair<std::string, double>> Stretches; // (island, metres from the start)
	std::vector<double> StopMetres;                          // where each stop is along it
	double Metres = 0.0;
	double Climb = 0.0;
};

struct FTurnOption
{
	FLeg OutLeg;
	std::string DestId;
	std::string DestName;
	double AngleDeg = 0.0; // signed in UE XY: negative = left, ~0 = straight, positive = right
	double GradePct = 0.0; // average grade (%) over the first ~120 m of OutLeg
	bool bOnRoute = false;
};

struct FUpcomingJunction
{
	std::string NodeId;
	std::string NodeName;
	FLeg InLeg;
	double DistToJunctionM = 0.0;
	std::vector<FTurnOption> Options; // sorted left-to-right (AngleDeg ascending)
	int DefaultIndex = 0;      // the option the route takes, else the straightest
	bool bRouteKnown = false;  // whether the route ahead runs along one of the options
};

// Tracks the approaching junction and the rider's deliberate exit choice (stored as the exit's
// FLeg, never as an index into Options). Without an explicit choice, the ride stays on the route.
struct FJunctionTurnState
{
	std::optional<FUpcomingJunction> Upcoming;
	std::optional<FLeg> ChosenLeg;

	void Clear()
	{
		Upcoming.reset();
		ChosenLeg.reset();
	}

	void Update(FUpcomingJunction Next)
	{
		const bool bSame = Upcoming.has_value() && Upcoming->NodeId == Next.NodeId &&
		                   Upcoming->InLeg == Next.InLeg;
		if (!bSame)
		{
			ChosenLeg.reset();
		}
		else if (ChosenLeg.has_value())
		{
			const bool bStillPresent = std::any_of(Next.Options.begin(), Next.Options.end(),
			                                       [&](const FTurnOption& O) { return O.OutLeg == *ChosenLeg; });
			const bool bBackOnRoute =
				Next.bRouteKnown && Next.DefaultIndex >= 0 &&
				static_cast<size_t>(Next.DefaultIndex) < Next.Options.size() &&
				Next.Options[static_cast<size_t>(Next.DefaultIndex)].OutLeg == *ChosenLeg;
			if (!bStillPresent || bBackOnRoute)
			{
				ChosenLeg.reset();
			}
		}
		Upcoming = std::move(Next);
	}

	// The option index that is highlighted on the picker and will be ridden.
	int SelectedIndex() const
	{
		if (!Upcoming.has_value() || Upcoming->Options.empty())
		{
			return -1;
		}
		if (ChosenLeg.has_value())
		{
			for (size_t I = 0; I < Upcoming->Options.size(); ++I)
			{
				if (Upcoming->Options[I].OutLeg == *ChosenLeg)
				{
					return static_cast<int>(I);
				}
			}
		}
		return Upcoming->DefaultIndex;
	}

	// Explicit rider selection by option index (click or key/controller step). Selecting the
	// route's own exit clears ChosenLeg so the ride stays on the route.
	void SelectIndex(int Index)
	{
		if (!Upcoming.has_value() || Index < 0 || static_cast<size_t>(Index) >= Upcoming->Options.size())
		{
			return;
		}
		if (Upcoming->bRouteKnown && Index == Upcoming->DefaultIndex)
		{
			ChosenLeg.reset();
		}
		else
		{
			ChosenLeg = Upcoming->Options[static_cast<size_t>(Index)].OutLeg;
		}
	}

	void SelectDelta(int Delta)
	{
		if (!Upcoming.has_value() || Upcoming->Options.empty())
		{
			return;
		}
		const int N = static_cast<int>(Upcoming->Options.size());
		SelectIndex(std::clamp(SelectedIndex() + Delta, 0, N - 1));
	}

	// Returns the chosen exit leg only when the route's exit is certain, the rider explicitly
	// chose a different exit, and the rider is within TriggerDistM of the junction mouth.
	std::optional<FLeg> TurnToExecute(double TriggerDistM = 6.0) const
	{
		if (!Upcoming.has_value() || !Upcoming->bRouteKnown || !ChosenLeg.has_value() ||
		    Upcoming->DistToJunctionM > TriggerDistM)
		{
			return std::nullopt;
		}
		if (Upcoming->DefaultIndex < 0 ||
		    static_cast<size_t>(Upcoming->DefaultIndex) >= Upcoming->Options.size())
		{
			return std::nullopt;
		}
		if (*ChosenLeg == Upcoming->Options[static_cast<size_t>(Upcoming->DefaultIndex)].OutLeg)
		{
			return std::nullopt;
		}
		const bool bValid = std::any_of(Upcoming->Options.begin(), Upcoming->Options.end(),
		                                [&](const FTurnOption& O) { return O.OutLeg == *ChosenLeg; });
		return bValid ? ChosenLeg : std::nullopt;
	}

	// Preferred exit when continuing past the end of a 1-way route.
	std::optional<FLeg> FinishPreferred() const
	{
		if (!Upcoming.has_value() || Upcoming->Options.empty())
		{
			return std::nullopt;
		}
		if (ChosenLeg.has_value())
		{
			const bool bValid = std::any_of(Upcoming->Options.begin(), Upcoming->Options.end(),
			                                [&](const FTurnOption& O) { return O.OutLeg == *ChosenLeg; });
			if (bValid)
			{
				return ChosenLeg;
			}
		}
		const int Def = Upcoming->DefaultIndex;
		if (Def >= 0 && static_cast<size_t>(Def) < Upcoming->Options.size())
		{
			return Upcoming->Options[static_cast<size_t>(Def)].OutLeg;
		}
		return std::nullopt;
	}
};

class FRoadNetwork
{
public:
	static constexpr double IslandEvery = 50.0;
	static constexpr double MinStretch = 3000.0; // as make_world_level's MIN_STRETCH

	std::vector<FNetNode> Nodes;
	std::vector<FNetRoad> Roads;
	std::vector<FNetTurn> Turns;

	// Call after filling the lists.
	void Index()
	{
		RoadMetres.clear();
		for (const FNetRoad& R : Roads)
		{
			RoadMetres.push_back(R.Metres());
		}
		TurnMetres.clear();
		for (const FNetTurn& T : Turns)
		{
			TurnMetres.push_back(ConnectorMetres(T));
		}
		TurnAt.clear();
		NodeAt.clear();
		for (size_t I = 0; I < Turns.size(); ++I)
		{
			const FNetTurn& T = Turns[I];
			TurnAt[{T.From, T.bFromB, T.To, T.bToA}] = I;
		}
		for (size_t I = 0; I < Nodes.size(); ++I)
		{
			NodeAt[Nodes[I].Id] = I;
		}
		Leaving.clear();
		for (size_t R = 0; R < Roads.size(); ++R)
		{
			Leaving[Roads[R].A].push_back({static_cast<int>(R), true});
			Leaving[Roads[R].B].push_back({static_cast<int>(R), false});
		}
		// Map any degree-2 base node (e.g. MOOR_E, MOOR_S, BIGSUR, GW_W, GW_N, VAEL_W) to its
		// true degree-3+ split junction (<Base>_FORK, or <Base>_<digits> in older worlds) so loops and custom
		// routes turn cleanly at the actual 3-way split instead of hitting a dead-end stub.
		// A base with more than one such split takes the nearest, so a saved stop means the same
		// junction whatever order graph.json lists them in.
		SplitAlias.clear();
		std::map<std::string, double> AliasDist;
		for (const FNetNode& N : Nodes)
		{
			const auto Pos = N.Id.rfind('_');
			if (Pos == std::string::npos || Pos == 0 || Pos + 1 >= N.Id.size())
			{
				continue;
			}
			size_t K = Pos + 1;
			if (N.Id.compare(K, 4, "FORK") == 0)
			{
				K += 4;
			}
			while (K < N.Id.size() && N.Id[K] >= '0' && N.Id[K] <= '9')
			{
				++K;
			}
			if (K != N.Id.size())
			{
				continue;
			}
			const std::string Base = N.Id.substr(0, Pos);
			if (NodeAt.count(Base) && From(Base).size() == 2 && From(N.Id).size() >= 3)
			{
				const FPoint3& B = Nodes[NodeAt[Base]].At;
				const double D = std::hypot(N.At.X - B.X, N.At.Y - B.Y);
				const auto Was = AliasDist.find(Base);
				if (Was == AliasDist.end() || D < Was->second || (D == Was->second && N.Id < SplitAlias[Base]))
				{
					SplitAlias[Base] = N.Id;
					AliasDist[Base] = D;
				}
			}
		}
		// Every road point in a grid, to find the road under the rider without a full scan.
		Grid.clear();
		for (size_t R = 0; R < Roads.size(); ++R)
		{
			const auto& Pts = Roads[R].Points;
			for (size_t I = 0; I < Pts.size(); ++I)
			{
				Grid[CellKey(Cell(Pts[I].X), Cell(Pts[I].Y))].push_back({static_cast<int>(R), I});
			}
		}
	}

	// A road point near the rider: the way along its road that runs with the heading, and which point.
	struct FRoadHit
	{
		FLeg Leg;
		size_t Index = 0;
	};

	// The road under a rider at Pos heading along unit (FwdX, FwdY): of the centre points within
	// MaxDist across, no more than MaxRise above or below, whose road runs within acos(MinDot) of
	// the heading either way, the nearest counting height too. Height keeps a deck and the road
	// under it apart.
	std::optional<FRoadHit> RoadUnder(FPoint3 Pos, double FwdX, double FwdY, double MaxDist, double MinDot,
	                                  double MaxRise = 8.0) const
	{
		std::optional<FRoadHit> Best;
		double BestScore = INFINITY;
		const int64_t Reach = static_cast<int64_t>(std::ceil(MaxDist / CellSize));
		const int64_t Cx = Cell(Pos.X), Cy = Cell(Pos.Y);
		for (int64_t Gx = Cx - Reach; Gx <= Cx + Reach; ++Gx)
		{
			for (int64_t Gy = Cy - Reach; Gy <= Cy + Reach; ++Gy)
			{
				const auto It = Grid.find(CellKey(Gx, Gy));
				if (It == Grid.end())
				{
					continue;
				}
				for (const auto& [R, I] : It->second)
				{
					const auto& Pts = Roads[static_cast<size_t>(R)].Points;
					const double D = std::hypot(Pts[I].X - Pos.X, Pts[I].Y - Pos.Y);
					const double Rise = std::abs(Pts[I].Z - Pos.Z);
					const double Score = std::hypot(D, Rise);
					if (D >= MaxDist || Rise > MaxRise || Score >= BestScore || Pts.size() < 2)
					{
						continue;
					}
					const size_t I0 = I > 3 ? I - 3 : 0;
					const size_t I1 = std::min(Pts.size() - 1, I + 3);
					const double Tx = Pts[I1].X - Pts[I0].X;
					const double Ty = Pts[I1].Y - Pts[I0].Y;
					const double TLen = std::hypot(Tx, Ty);
					if (TLen < 1e-6)
					{
						continue;
					}
					const double Dot = (Tx * FwdX + Ty * FwdY) / TLen;
					if (std::abs(Dot) > MinDot)
					{
						BestScore = Score;
						Best = FRoadHit{{R, Dot > 0.0}, I};
					}
				}
			}
		}
		return Best;
	}

	// The id this network routes by, for a stop saved by any name it has had.
	std::string CanonicalId(const std::string& Id) const
	{
		const FNetNode* N = Node(Id);
		const std::string& Here = N ? N->Id : Id;
		const auto It = SplitAlias.find(Here);
		return It == SplitAlias.end() ? Here : It->second;
	}

	// A junction by id, a fork by its old or its fixed name.
	const FNetNode* Node(const std::string& Id) const
	{
		auto It = NodeAt.find(Id);
		for (const auto& [Old, Fixed] : ForkRenames)
		{
			if (It == NodeAt.end() && (Id == Old || Id == Fixed))
			{
				It = NodeAt.find(Id == Old ? Fixed : Old);
			}
		}
		return It == NodeAt.end() ? nullptr : &Nodes[It->second];
	}
	const std::string& StartOf(FLeg L) const { return L.bForward ? Roads[L.Road].A : Roads[L.Road].B; }
	const std::string& EndOf(FLeg L) const { return L.bForward ? Roads[L.Road].B : Roads[L.Road].A; }

	// The way from leg In into leg Next across the junction between them, if there's one.
	const FNetTurn* Turn(FLeg In, FLeg Next) const
	{
		const auto It = TurnAt.find({In.Road, In.bForward, Next.Road, Next.bForward});
		return It == TurnAt.end() ? nullptr : &Turns[It->second];
	}

	// The legs leaving a junction.
	std::vector<FLeg> From(const std::string& Id) const
	{
		const auto It = Leaving.find(Id);
		return It == Leaving.end() ? std::vector<FLeg>() : It->second;
	}

	// The shortest way from junction A to B. After, the leg the rider arrives at A on, rules out
	// leaving A by anything but a turn from it; Into, the leg to go on along from B, rules out
	// arriving at B by anything that can't turn into it.
	std::optional<std::vector<FLeg>> Path(const std::string& A, const std::string& B,
	                                      std::optional<FLeg> After = std::nullopt,
	                                      std::optional<FLeg> Into = std::nullopt) const
	{
		using FItem = std::pair<double, int>; // metres, state (road * 2 + forward)
		std::priority_queue<FItem, std::vector<FItem>, std::greater<>> Queue;
		std::vector<double> Best(Roads.size() * 2, INFINITY);
		std::vector<int> Back(Roads.size() * 2, -1);
		auto State = [](FLeg L) { return L.Road * 2 + (L.bForward ? 1 : 0); };
		auto LegOf = [](int S) { return FLeg{S / 2, (S & 1) != 0}; };
		for (const FLeg L : From(A))
		{
			if (After && !Turn(*After, L))
			{
				continue;
			}
			const double M = RoadMetres[L.Road];
			if (M < Best[State(L)])
			{
				Best[State(L)] = M;
				Queue.push({M, State(L)});
			}
		}
		while (!Queue.empty())
		{
			const auto [M, S] = Queue.top();
			Queue.pop();
			if (M > Best[S])
			{
				continue;
			}
			const FLeg L = LegOf(S);
			if (EndOf(L) == B && (!Into || Turn(L, *Into)))
			{
				std::vector<FLeg> Way;
				for (int At = S; At >= 0; At = Back[At])
				{
					Way.push_back(LegOf(At));
				}
				std::reverse(Way.begin(), Way.end());
				return Way;
			}
			for (const FLeg Next : From(EndOf(L)))
			{
				const FNetTurn* T = Turn(L, Next);
				if (!T)
				{
					continue;
				}
				const double To = M + TurnMetres[static_cast<size_t>(T - Turns.data())] + RoadMetres[Next.Road];
				if (To < Best[State(Next)])
				{
					Best[State(Next)] = To;
					Back[State(Next)] = S;
					Queue.push({To, State(Next)});
				}
			}
		}
		return std::nullopt;
	}

	// A route through the stops in order, and back to the first if bLoop: the shortest one overall,
	// so a stop is never come into by a way that can't go on to the next. Repeated stops in a row
	// count once. None if a stop is unknown or there's no way through; then Stuck, if given, is the
	// first stop it can't get on to (the last for a loop that can't close).
	std::optional<FRoutePlan> Plan(std::vector<std::string> Stops, bool bLoop, size_t* Stuck = nullptr) const
	{
		for (std::string& S : Stops)
		{
			S = CanonicalId(S);
		}
		Stops.erase(std::unique(Stops.begin(), Stops.end()), Stops.end());
		if (bLoop && Stops.size() > 1 && Stops.front() == Stops.back())
		{
			Stops.pop_back();
		}
		if (Stuck)
		{
			*Stuck = 0;
		}
		if (Stops.size() < 2)
		{
			return std::nullopt;
		}
		for (size_t I = 0; I < Stops.size(); ++I)
		{
			if (!Node(Stops[I]))
			{
				if (Stuck)
				{
					*Stuck = I;
				}
				return std::nullopt;
			}
		}
		// A loop is ridden back to its first stop and must turn into the leg it set out on, so try
		// each way out of the start.
		std::vector<std::string> Targets = Stops;
		if (bLoop)
		{
			Targets.push_back(Stops.front());
		}
		std::optional<FRoutePlan> Best;
		double BestMetres = INFINITY;
		size_t Reached = 1;
		for (const FLeg First : From(Stops.front()))
		{
			double Metres = 0.0;
			size_t Got = 1;
			auto Legs = Search(Targets, First, bLoop ? std::optional<FLeg>(First) : std::nullopt, Metres, Got);
			Reached = std::max(Reached, Got);
			if (Legs && Metres < BestMetres)
			{
				BestMetres = Metres;
				FRoutePlan Route;
				Route.bClosed = bLoop;
				Route.Legs = std::move(*Legs);
				// Each stop's first leg out, found by riding the legs.
				size_t Next = 1;
				Route.StopLegs.push_back(0);
				for (size_t I = 0; I < Route.Legs.size() && Next < Targets.size(); ++I)
				{
					if (EndOf(Route.Legs[I]) == Targets[Next])
					{
						Route.StopLegs.push_back(I + 1);
						++Next;
					}
				}
				if (bLoop)
				{
					Route.StopLegs.pop_back(); // the finish is the start
				}
				Best = std::move(Route);
			}
		}
		if (!Best && Stuck)
		{
			*Stuck = std::min(Reached, Stops.size() - 1);
		}
		return Best;
	}

	// The plan's road a metre apart, its islands as stretches and where each stop falls.
	FRouteLine Line(const FRoutePlan& Route) const
	{
		FRouteLine Out;
		std::vector<FPoint3> Src;
		std::vector<int> Island; // per source point, an index into Names
		std::vector<std::string> Names;
		std::vector<size_t> LegStart;
		auto NameIndex = [&](const std::string& N)
		{
			const auto It = std::find(Names.begin(), Names.end(), N);
			if (It != Names.end())
			{
				return static_cast<int>(It - Names.begin());
			}
			Names.push_back(N);
			return static_cast<int>(Names.size() - 1);
		};
		const size_t N = Route.Legs.size();
		for (size_t I = 0; I < N; ++I)
		{
			const FLeg L = Route.Legs[I];
			const FNetRoad& R = Roads[L.Road];
			LegStart.push_back(Src.size());
			const size_t Count = R.Points.size();
			for (size_t K = 0; K < Count; ++K)
			{
				const size_t At = L.bForward ? K : Count - 1 - K;
				Src.push_back(R.Points[At]);
				const size_t Slot = R.Islands.empty()
					? 0
					: std::min(static_cast<size_t>(static_cast<double>(At) / IslandEvery), R.Islands.size() - 1);
				Island.push_back(R.Islands.empty() ? NameIndex("") : NameIndex(R.Islands[Slot]));
			}
			if (I + 1 < N || Route.bClosed)
			{
				if (const FNetTurn* T = Turn(L, Route.Legs[(I + 1) % N]))
				{
					for (const FPoint3& P : T->Points)
					{
						Src.push_back(P);
						Island.push_back(Island.empty() ? NameIndex("") : Island.back());
					}
				}
			}
		}
		if (Src.empty())
		{
			return Out;
		}
		// Along the ground, the closed one back to its first point.
		std::vector<FPoint3> Run = Src;
		if (Route.bClosed)
		{
			Run.push_back(Src.front());
		}
		std::vector<double> S(Run.size(), 0.0);
		for (size_t I = 1; I < Run.size(); ++I)
		{
			S[I] = S[I - 1] + std::hypot(Run[I].X - Run[I - 1].X, Run[I].Y - Run[I - 1].Y);
		}
		const double Total = S.back();
		std::vector<int> Labels;
		size_t J = 0;
		for (double T = 0.0; Route.bClosed ? T < Total - 0.5 : T <= Total + 1e-9; T += 1.0)
		{
			while (J + 2 < Run.size() && S[J + 1] <= T)
			{
				++J;
			}
			const double Span = S[J + 1] - S[J];
			const double F = Span > 0.0 ? std::clamp((T - S[J]) / Span, 0.0, 1.0) : 0.0;
			const FPoint3 &P0 = Run[J], &P1 = Run[J + 1];
			Out.Points.push_back({P0.X + (P1.X - P0.X) * F, P0.Y + (P1.Y - P0.Y) * F, P0.Z + (P1.Z - P0.Z) * F});
			Labels.push_back(Island[std::min(F > 0.5 ? J + 1 : J, Src.size() - 1)]);
		}
		Out.Metres = Route.bClosed ? Total : S.back();
		for (size_t I = 10; I < Out.Points.size(); I += 10)
		{
			Out.Climb += std::max(0.0, Out.Points[I].Z - Out.Points[I - 10].Z);
		}
		for (const size_t Leg : Route.StopLegs)
		{
			Out.StopMetres.push_back(Leg < LegStart.size() ? S[LegStart[Leg]] : Out.Metres);
		}
		// The islands in runs, the short ones folded into the longer neighbour.
		std::vector<std::pair<int, double>> Runs;
		for (const int L : Labels)
		{
			if (!Runs.empty() && Runs.back().first == L)
			{
				Runs.back().second += 1.0;
			}
			else
			{
				Runs.push_back({L, 1.0});
			}
		}
		while (Runs.size() > 1)
		{
			size_t Short = 0;
			for (size_t I = 1; I < Runs.size(); ++I)
			{
				Short = Runs[I].second < Runs[Short].second ? I : Short;
			}
			if (Runs[Short].second >= MinStretch)
			{
				break;
			}
			const size_t Prev = Short > 0 ? Short - 1 : Short + 1;
			const size_t Next = Short + 1 < Runs.size() ? Short + 1 : Short - 1;
			const size_t Into = Runs[Prev].second >= Runs[Next].second ? Prev : Next;
			Runs[Into].second += Runs[Short].second;
			Runs.erase(Runs.begin() + static_cast<long>(Short));
			std::vector<std::pair<int, double>> Merged;
			for (const auto& R : Runs)
			{
				if (!Merged.empty() && Merged.back().first == R.first)
				{
					Merged.back().second += R.second;
				}
				else
				{
					Merged.push_back(R);
				}
			}
			Runs = Merged;
		}
		double At = 0.0;
		for (const auto& [L, M] : Runs)
		{
			Out.Stretches.push_back({Names[static_cast<size_t>(L)], At});
			At += M;
		}
		return Out;
	}

	// Finds an upcoming multi-way junction within MaxDistM ahead of (PosM, FwdX/FwdY).
	// SampleAheadM(OffsetM) returns std::optional<FPoint3> along the active route at OffsetM metres
	// ahead of PosM (std::nullopt past the end of an open route). Matches each exit by aligning its
	// mouth just past the junction and comparing multiple points along the exit in 3D, so wide
	// roundabouts, reversed routes, and close exits never confuse the active route's own turn.
	template <typename SampleFn>
	std::optional<FUpcomingJunction> FindUpcomingJunctionAt(FPoint3 PosM, double FwdX, double FwdY,
	                                                        SampleFn&& SampleAheadM,
	                                                        double MaxDistM = 200.0) const
	{
		auto Built = BuildUpcomingJunction(PosM, FwdX, FwdY, MaxDistM);
		if (!Built.has_value())
		{
			return std::nullopt;
		}
		FUpcomingJunction& Out = *Built;
		// Compute maximum connector length at this node so reversed routes around a roundabout
		// still find the exit mouth inside the search window.
		double NodeMaxConn = 20.0;
		for (size_t I = 0; I < Turns.size(); ++I)
		{
			if (Turns[I].Node == Out.NodeId)
			{
				NodeMaxConn = std::max(NodeMaxConn, TurnMetres[I]);
			}
		}
		const double SearchHi = Out.DistToJunctionM + NodeMaxConn + 15.0;
		const double SearchLo = std::max(0.0, Out.DistToJunctionM - 5.0);

		std::vector<double> RouteErrs(Out.Options.size(), INFINITY);
		for (size_t OptIdx = 0; OptIdx < Out.Options.size(); ++OptIdx)
		{
			const FLeg Next = Out.Options[OptIdx].OutLeg;
			const auto& NPts = Roads[Next.Road].Points;
			const FPoint3& Mouth = Next.bForward ? NPts.front() : NPts.back();
			// Find where the route just past the junction passes closest to Next's mouth.
			bool bFoundMouth = false;
			double BestMouthOff = Out.DistToJunctionM;
			double BestMouthD = INFINITY;
			for (double O = SearchLo; O <= SearchHi; O += 2.0)
			{
				const std::optional<FPoint3> TP = SampleAheadM(O);
				if (!TP.has_value())
				{
					continue;
				}
				const double Dx = TP->X - Mouth.X, Dy = TP->Y - Mouth.Y, Dz = TP->Z - Mouth.Z;
				const double D3 = std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz);
				if (D3 < BestMouthD)
				{
					BestMouthD = D3;
					BestMouthOff = O;
					bFoundMouth = true;
				}
			}
			if (!bFoundMouth)
			{
				continue;
			}
			// Refine within +-2 m at 0.5 m resolution.
			const double RefLo = std::max(0.0, BestMouthOff - 2.0);
			const double RefHi = BestMouthOff + 2.0;
			for (double O = RefLo; O <= RefHi; O += 0.5)
			{
				const std::optional<FPoint3> TP = SampleAheadM(O);
				if (!TP.has_value())
				{
					continue;
				}
				const double Dx = TP->X - Mouth.X, Dy = TP->Y - Mouth.Y, Dz = TP->Z - Mouth.Z;
				const double D3 = std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz);
				if (D3 < BestMouthD)
				{
					BestMouthD = D3;
					BestMouthOff = O;
				}
			}
			// Compare multiple points along Next (handles short connectors too).
			const double RdLen = static_cast<double>(NPts.size() - 1);
			std::vector<double> Ds;
			for (double D : {5.0, 15.0, 25.0, 40.0, 60.0, 90.0})
			{
				if (D <= RdLen)
				{
					Ds.push_back(D);
				}
			}
			if (Ds.empty() && RdLen >= 1.0)
			{
				Ds.push_back(RdLen * 0.5);
			}
			if (RdLen > 1.0 && Ds.back() < std::min(RdLen, 25.0))
			{
				Ds.push_back(RdLen);
			}
			double Sum = 0.0;
			int Cnt = 0;
			for (double D : Ds)
			{
				const std::optional<FPoint3> TP = SampleAheadM(BestMouthOff + D);
				if (!TP.has_value())
				{
					continue;
				}
				const size_t Step = std::min(static_cast<size_t>(std::round(D)), NPts.size() - 1);
				const size_t Idx = Next.bForward ? Step : NPts.size() - 1 - Step;
				const FPoint3& RP = NPts[Idx];
				const double Dx = TP->X - RP.X, Dy = TP->Y - RP.Y, Dz = TP->Z - RP.Z;
				Sum += std::sqrt(Dx * Dx + Dy * Dy + Dz * Dz);
				++Cnt;
			}
			if (Cnt > 0)
			{
				RouteErrs[OptIdx] = Sum / Cnt;
			}
		}

		size_t BestRoute = 0;
		for (size_t I = 1; I < RouteErrs.size(); ++I)
		{
			if (RouteErrs[I] < RouteErrs[BestRoute])
			{
				BestRoute = I;
			}
		}
		double SecondErr = INFINITY;
		for (size_t I = 0; I < RouteErrs.size(); ++I)
		{
			if (I != BestRoute)
			{
				SecondErr = std::min(SecondErr, RouteErrs[I]);
			}
		}
		// Only mark the route known when the winning exit matches closely AND clearly beats the runner-up.
		Out.bRouteKnown = RouteErrs[BestRoute] < 8.0 && (SecondErr - RouteErrs[BestRoute]) >= 4.0;
		if (Out.bRouteKnown)
		{
			Out.Options[BestRoute].bOnRoute = true;
		}
		FinalizeUpcomingJunction(Out);
		return Built;
	}

	// Finds an upcoming multi-way junction within MaxDistM ahead of (PosM, FwdX/FwdY).
	// AheadM holds upcoming points from the active track to identify which outgoing turn matches
	// the rider's current route. Prefer FindUpcomingJunctionAt when a track sampler is available.
	std::optional<FUpcomingJunction> FindUpcomingJunction(FPoint3 PosM, double FwdX, double FwdY,
	                                                      const std::vector<FPoint3>& AheadM,
	                                                      double MaxDistM = 200.0) const
	{
		auto Built = BuildUpcomingJunction(PosM, FwdX, FwdY, MaxDistM);
		if (!Built.has_value())
		{
			return std::nullopt;
		}
		FUpcomingJunction& Out = *Built;
		std::vector<double> RouteDists;
		RouteDists.reserve(Out.Options.size());
		for (const FTurnOption& Opt : Out.Options)
		{
			const auto& NPts = Roads[Opt.OutLeg.Road].Points;
			const size_t N = NPts.size();
			const size_t SIdx = std::min<size_t>(35, N - 1);
			const FPoint3& Probe = Opt.OutLeg.bForward ? NPts[SIdx] : NPts[N - 1 - SIdx];
			double MinD = INFINITY;
			for (const FPoint3& A : AheadM)
			{
				MinD = std::min(MinD, std::hypot(A.X - Probe.X, A.Y - Probe.Y));
			}
			RouteDists.push_back(MinD);
		}
		size_t BestRoute = 0;
		for (size_t I = 1; I < RouteDists.size(); ++I)
		{
			if (RouteDists[I] < RouteDists[BestRoute])
			{
				BestRoute = I;
			}
		}
		double SecondD = INFINITY;
		for (size_t I = 0; I < RouteDists.size(); ++I)
		{
			if (I != BestRoute)
			{
				SecondD = std::min(SecondD, RouteDists[I]);
			}
		}
		Out.bRouteKnown = RouteDists[BestRoute] < 35.0 && (SecondD - RouteDists[BestRoute]) >= 4.0;
		if (Out.bRouteKnown)
		{
			Out.Options[BestRoute].bOnRoute = true;
		}
		FinalizeUpcomingJunction(Out);
		return Built;
	}

	// Builds a seamless continuing route plan starting with [InLeg, ChosenLeg, ...] that loops back
	// smoothly into InLeg so the rider can branch at any junction without teleporting.
	std::optional<FRoutePlan> BranchFrom(FLeg InLeg, FLeg ChosenLeg) const
	{
		if (!Turn(InLeg, ChosenLeg))
		{
			return std::nullopt;
		}
		const std::vector<std::string> Targets = {StartOf(ChosenLeg), StartOf(InLeg)};
		double Metres = 0.0;
		size_t Got = 0;
		if (auto Tail = Search(Targets, ChosenLeg, InLeg, Metres, Got))
		{
			FRoutePlan Plan;
			Plan.bClosed = true;
			Plan.Legs.reserve(1 + Tail->size());
			Plan.Legs.push_back(InLeg);
			Plan.Legs.insert(Plan.Legs.end(), Tail->begin(), Tail->end());
			return Plan;
		}
		// No way back round into InLeg: ride on from ChosenLeg, taking the straightest turn onto a
		// road not yet ridden at each junction, until the roads run out or it's OpenRunMetres long.
		// The rider still gets the turn picker on the way, and ContinueFrom carries on past its end.
		FRoutePlan Open;
		Open.bClosed = false;
		Open.Legs = {InLeg, ChosenLeg};
		std::vector<bool> Ridden(Roads.size(), false);
		Ridden[static_cast<size_t>(InLeg.Road)] = Ridden[static_cast<size_t>(ChosenLeg.Road)] = true;
		double Run = RoadMetres[static_cast<size_t>(ChosenLeg.Road)];
		while (Run < OpenRunMetres)
		{
			const auto Next = Straightest(Open.Legs.back(), &Ridden);
			if (!Next)
			{
				break;
			}
			Ridden[static_cast<size_t>(Next->Road)] = true;
			Run += RoadMetres[static_cast<size_t>(Next->Road)];
			Open.Legs.push_back(*Next);
		}
		return Open;
	}

	static constexpr double OpenRunMetres = 10000.0;

	// The turn out of leg In that goes on straightest, skipping roads marked in Skip.
	std::optional<FLeg> Straightest(FLeg In, const std::vector<bool>* Skip = nullptr) const
	{
		const auto& IPts = Roads[static_cast<size_t>(In.Road)].Points;
		if (IPts.size() < 2)
		{
			return std::nullopt;
		}
		const size_t ISpan = std::min<size_t>(20, IPts.size() - 1);
		const FPoint3& A = In.bForward ? IPts[IPts.size() - 1 - ISpan] : IPts[ISpan];
		const FPoint3& B = In.bForward ? IPts.back() : IPts.front();
		const double ILen = std::max(1e-3, std::hypot(B.X - A.X, B.Y - A.Y));
		const double FwdX = (B.X - A.X) / ILen, FwdY = (B.Y - A.Y) / ILen;
		std::optional<FLeg> Best;
		double BestDot = -2.0;
		for (const FLeg Next : From(EndOf(In)))
		{
			if (!Turn(In, Next) || (Skip && (*Skip)[static_cast<size_t>(Next.Road)]))
			{
				continue;
			}
			const auto& NPts = Roads[static_cast<size_t>(Next.Road)].Points;
			if (NPts.size() < 2)
			{
				continue;
			}
			const size_t Span = std::min<size_t>(30, NPts.size() - 1);
			const FPoint3& P0 = Next.bForward ? NPts.front() : NPts.back();
			const FPoint3& P1 = Next.bForward ? NPts[Span] : NPts[NPts.size() - 1 - Span];
			const double Len = std::hypot(P1.X - P0.X, P1.Y - P0.Y);
			const double Dot = Len > 1e-3 ? ((P1.X - P0.X) * FwdX + (P1.Y - P0.Y) * FwdY) / Len : 0.0;
			if (Dot > BestDot)
			{
				BestDot = Dot;
				Best = Next;
			}
		}
		return Best;
	}

	// Continues riding past the end of a 1-way route at (PosM, FwdX/FwdY) by taking PreferredOut
	// (if valid) or the straightest valid outgoing leg from the finish junction, returning a
	// seamless loop plan via BranchFrom().
	std::optional<FRoutePlan> ContinueFrom(FPoint3 PosM, double FwdX, double FwdY,
	                                       std::optional<FLeg> PreferredOut = std::nullopt) const
	{
		const double FwdLen = std::hypot(FwdX, FwdY);
		if (Roads.empty() || FwdLen < 1e-6)
		{
			return std::nullopt;
		}
		FwdX /= FwdLen;
		FwdY /= FwdLen;

		const auto Hit = RoadUnder(PosM, FwdX, FwdY, 25.0, 0.4);
		if (!Hit)
		{
			return std::nullopt;
		}
		const FLeg InLeg = Hit->Leg;
		if (PreferredOut && Turn(InLeg, *PreferredOut))
		{
			return BranchFrom(InLeg, *PreferredOut);
		}
		const auto Next = Straightest(InLeg);
		return Next ? BranchFrom(InLeg, *Next) : std::nullopt;
	}

private:
	std::optional<FUpcomingJunction> BuildUpcomingJunction(FPoint3 PosM, double FwdX, double FwdY,
	                                                       double MaxDistM) const
	{
		const double FwdLen = std::hypot(FwdX, FwdY);
		if (Roads.empty() || FwdLen < 1e-6)
		{
			return std::nullopt;
		}
		FwdX /= FwdLen;
		FwdY /= FwdLen;

		const auto Hit = RoadUnder(PosM, FwdX, FwdY, 20.0, 0.45);
		if (!Hit)
		{
			return std::nullopt;
		}
		const int BestRoad = Hit->Leg.Road;
		const bool bBestFwd = Hit->Leg.bForward;
		const size_t BestIdx = Hit->Index;

		const FLeg InLeg{BestRoad, bBestFwd};
		const auto& InPts = Roads[BestRoad].Points;
		double RemM = 0.0;
		if (bBestFwd)
		{
			for (size_t I = BestIdx + 1; I < InPts.size(); ++I)
			{
				RemM += std::hypot(InPts[I].X - InPts[I - 1].X, InPts[I].Y - InPts[I - 1].Y);
			}
		}
		else
		{
			for (size_t I = BestIdx; I > 0; --I)
			{
				RemM += std::hypot(InPts[I].X - InPts[I - 1].X, InPts[I].Y - InPts[I - 1].Y);
			}
		}
		if (RemM > MaxDistM)
		{
			return std::nullopt;
		}

		// Incoming tangent over the last ~20 m of InLeg.
		double InTx = FwdX, InTy = FwdY;
		const FPoint3& EndPt = bBestFwd ? InPts.back() : InPts.front();
		{
			const size_t N = InPts.size();
			const size_t Span = std::min<size_t>(20, N - 1);
			const FPoint3& A = bBestFwd ? InPts[N - 1 - Span] : InPts[Span];
			const double Len = std::hypot(EndPt.X - A.X, EndPt.Y - A.Y);
			if (Len > 1e-3)
			{
				InTx = (EndPt.X - A.X) / Len;
				InTy = (EndPt.Y - A.Y) / Len;
			}
		}
		// Already past the junction mouth into the connector: no longer approaching it.
		if (RemM <= 0.5)
		{
			const double Overshoot = (PosM.X - EndPt.X) * InTx + (PosM.Y - EndPt.Y) * InTy;
			if (Overshoot > 3.0)
			{
				return std::nullopt;
			}
		}

		const std::string NodeId = EndOf(InLeg);
		std::vector<FLeg> OutLegs;
		for (const FLeg Next : From(NodeId))
		{
			if (Turn(InLeg, Next) != nullptr)
			{
				OutLegs.push_back(Next);
			}
		}
		if (OutLegs.size() < 2)
		{
			return std::nullopt;
		}

		auto ResolveDest = [&](FLeg Leg) -> std::pair<std::string, std::string>
		{
			FLeg Cur = Leg;
			for (int Hop = 0; Hop < 4; ++Hop)
			{
				const std::string Id = EndOf(Cur);
				const FNetNode* Nd = Node(Id);
				if (Nd && Nd->bNamed && !Nd->Name.empty())
				{
					return {Id, Nd->Name};
				}
				// Walk through unnamed split nodes along the first valid continuation.
				bool bMoved = false;
				for (const FLeg Cand : From(Id))
				{
					if (Turn(Cur, Cand) != nullptr)
					{
						Cur = Cand;
						bMoved = true;
						break;
					}
				}
				if (!bMoved)
				{
					return {Id, Nd && !Nd->Name.empty() ? Nd->Name : Id};
				}
			}
			const std::string Id = EndOf(Cur);
			const FNetNode* Nd = Node(Id);
			return {Id, Nd && !Nd->Name.empty() ? Nd->Name : Id};
		};

		FUpcomingJunction Out;
		Out.NodeId = NodeId;
		const FNetNode* JNode = Node(NodeId);
		Out.NodeName = (JNode && !JNode->Name.empty()) ? JNode->Name : NodeId;
		Out.InLeg = InLeg;
		Out.DistToJunctionM = RemM;

		constexpr double RadToDeg = 180.0 / 3.14159265358979323846;
		for (const FLeg Next : OutLegs)
		{
			const auto& NPts = Roads[Next.Road].Points;
			if (NPts.size() < 2)
			{
				continue;
			}
			const size_t N = NPts.size();
			const size_t Span = std::min<size_t>(30, N - 1);
			const FPoint3& P0 = Next.bForward ? NPts[0] : NPts[N - 1];
			const FPoint3& P1 = Next.bForward ? NPts[Span] : NPts[N - 1 - Span];
			double OutTx = P1.X - P0.X;
			double OutTy = P1.Y - P0.Y;
			const double OutLen = std::hypot(OutTx, OutTy);
			double Angle = 0.0;
			if (OutLen > 1e-3)
			{
				OutTx /= OutLen;
				OutTy /= OutLen;
				const double Cross = InTx * OutTy - InTy * OutTx;
				const double Dot = InTx * OutTx + InTy * OutTy;
				Angle = std::atan2(Cross, Dot) * RadToDeg;
			}
			const size_t GSpan = std::min<size_t>(120, N - 1);
			const FPoint3& PG = Next.bForward ? NPts[GSpan] : NPts[N - 1 - GSpan];
			const double GHoriz = std::max(1.0, std::hypot(PG.X - P0.X, PG.Y - P0.Y));
			const double GradePct = 100.0 * (PG.Z - P0.Z) / GHoriz;

			auto [DestId, DestName] = ResolveDest(Next);
			FTurnOption Opt;
			Opt.OutLeg = Next;
			Opt.DestId = std::move(DestId);
			Opt.DestName = std::move(DestName);
			Opt.AngleDeg = Angle;
			Opt.GradePct = GradePct;
			Out.Options.push_back(std::move(Opt));
		}
		if (Out.Options.size() < 2)
		{
			return std::nullopt;
		}
		return Out;
	}

	static void FinalizeUpcomingJunction(FUpcomingJunction& Out)
	{
		// Sort left-to-right (most negative AngleDeg first).
		std::sort(Out.Options.begin(), Out.Options.end(),
		          [](const FTurnOption& A, const FTurnOption& B) { return A.AngleDeg < B.AngleDeg; });
		Out.DefaultIndex = 0;
		for (size_t I = 0; I < Out.Options.size(); ++I)
		{
			const bool bBetter =
				Out.bRouteKnown
					? Out.Options[I].bOnRoute
					: std::abs(Out.Options[I].AngleDeg) <
						  std::abs(Out.Options[static_cast<size_t>(Out.DefaultIndex)].AngleDeg);
			if (bBetter)
			{
				Out.DefaultIndex = static_cast<int>(I);
			}
		}
	}

	// From the end of the road the turn comes off, along its connector, to the mouth of the next.
	double ConnectorMetres(const FNetTurn& T) const
	{
		if (T.Points.empty() || T.From < 0 || T.To < 0 || static_cast<size_t>(T.From) >= Roads.size() ||
		    static_cast<size_t>(T.To) >= Roads.size() || Roads[T.From].Points.empty() || Roads[T.To].Points.empty())
		{
			return 0.0;
		}
		const FNetRoad &In = Roads[T.From], &Out = Roads[T.To];
		std::vector<FPoint3> Run;
		Run.push_back(T.bFromB ? In.Points.back() : In.Points.front());
		Run.insert(Run.end(), T.Points.begin(), T.Points.end());
		Run.push_back(T.bToA ? Out.Points.front() : Out.Points.back());
		double M = 0.0;
		for (size_t I = 1; I < Run.size(); ++I)
		{
			M += std::hypot(Run[I].X - Run[I - 1].X, Run[I].Y - Run[I - 1].Y);
		}
		return M;
	}

	// Dijkstra over (targets reached, leg): from leg First out of Targets[0] through every target
	// in order, and into Into at the end if given. Got is the most targets any way reached.
	std::optional<std::vector<FLeg>> Search(const std::vector<std::string>& Targets, FLeg First,
	                                        std::optional<FLeg> Into, double& Metres, size_t& Got) const
	{
		const size_t Legs = Roads.size() * 2, N = Targets.size();
		auto LegOf = [](size_t S) { return FLeg{static_cast<int>(S / 2), (S & 1) != 0}; };
		auto LegState = [](FLeg L) { return static_cast<size_t>(L.Road) * 2 + (L.bForward ? 1 : 0); };
		// After riding a leg, how many targets are reached: its end may be the next one.
		auto Advance = [&](size_t K, FLeg L) { return K < N && EndOf(L) == Targets[K] ? K + 1 : K; };
		std::vector<double> Best(Legs * (N + 1), INFINITY);
		std::vector<size_t> Back(Legs * (N + 1), SIZE_MAX);
		using FItem = std::pair<double, size_t>;
		std::priority_queue<FItem, std::vector<FItem>, std::greater<>> Queue;
		const size_t Start = Advance(1, First) * Legs + LegState(First);
		Best[Start] = RoadMetres[First.Road];
		Queue.push({Best[Start], Start});
		Got = 1;
		while (!Queue.empty())
		{
			const auto [M, S] = Queue.top();
			Queue.pop();
			if (M > Best[S])
			{
				continue;
			}
			const size_t K = S / Legs;
			const FLeg L = LegOf(S % Legs);
			Got = std::max(Got, K);
			// Done at the last target, and for a loop only by a way that turns into its first leg;
			// one that can't rides on round and comes back to it.
			if (K == N && EndOf(L) == Targets.back() && (!Into || Turn(L, *Into)))
			{
				Metres = M;
				if (Into)
				{
					const FNetTurn* T = Turn(L, *Into);
					Metres += TurnMetres[static_cast<size_t>(T - Turns.data())];
				}
				std::vector<FLeg> Way;
				for (size_t At = S; At != SIZE_MAX; At = Back[At])
				{
					Way.push_back(LegOf(At % Legs));
				}
				std::reverse(Way.begin(), Way.end());
				return Way;
			}
			for (const FLeg Next : From(EndOf(L)))
			{
				const FNetTurn* T = Turn(L, Next);
				if (!T)
				{
					continue;
				}
				const size_t To = Advance(K, Next) * Legs + LegState(Next);
				const double D = M + TurnMetres[static_cast<size_t>(T - Turns.data())] + RoadMetres[Next.Road];
				if (D < Best[To])
				{
					Best[To] = D;
					Back[To] = S;
					Queue.push({D, To});
				}
			}
		}
		return std::nullopt;
	}

	std::vector<double> RoadMetres, TurnMetres;
	std::map<std::tuple<int, bool, int, bool>, size_t> TurnAt;
	std::map<std::string, size_t> NodeAt;
	std::map<std::string, std::vector<FLeg>> Leaving;
	std::map<std::string, std::string> SplitAlias;

	static constexpr double CellSize = 25.0;
	static int64_t Cell(double M) { return static_cast<int64_t>(std::floor(M / CellSize)); }
	static int64_t CellKey(int64_t X, int64_t Y) { return (X << 32) ^ (Y & 0xffffffffLL); }
	std::unordered_map<int64_t, std::vector<std::pair<int, size_t>>> Grid;
};
} // namespace Veloverse
