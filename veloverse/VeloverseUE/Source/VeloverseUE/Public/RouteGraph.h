// The world's roads as a graph, for routes the rider makes: each road between two junctions a
// metre apart, and every way across each junction as the built-in rides take it (written by
// make_world_level.py's network_export into routes.json, and from there onto DA_RideTrack).
// A route is a list of stops; between each two the shortest way that only takes real turns (never
// back the way it came), and a loop closes through a real turn too. Plain C++ with no engine
// types, in metres, tested by tests/route_graph_test.cpp.
#pragma once

#include <algorithm>
#include <cmath>
#include <map>
#include <optional>
#include <queue>
#include <string>
#include <tuple>
#include <utility>
#include <vector>

namespace Veloverse
{
struct FPoint3
{
	double X = 0.0, Y = 0.0, Z = 0.0;
};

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
	std::vector<size_t> StopLegs; // the first leg out of each stop
};

struct FRouteLine
{
	std::vector<FPoint3> Points; // a metre apart; a closed one runs from its last back to its first
	std::vector<std::pair<std::string, double>> Stretches; // (island, metres from the start)
	std::vector<double> StopMetres;                          // where each stop is along it
	double Metres = 0.0;
	double Climb = 0.0;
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
	}

	const FNetNode* Node(const std::string& Id) const
	{
		const auto It = NodeAt.find(Id);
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
			const double M = Roads[L.Road].Metres();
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
				if (!Turn(L, Next))
				{
					continue;
				}
				const double To = M + Roads[Next.Road].Metres();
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

	// A route through the stops in order, and back to the first if bLoop. Repeated stops in a row
	// count once. None if a stop is unknown or there's no way through.
	std::optional<FRoutePlan> Plan(std::vector<std::string> Stops, bool bLoop) const
	{
		Stops.erase(std::unique(Stops.begin(), Stops.end()), Stops.end());
		if (bLoop && Stops.size() > 1 && Stops.front() == Stops.back())
		{
			Stops.pop_back();
		}
		if (Stops.size() < 2)
		{
			return std::nullopt;
		}
		for (const std::string& S : Stops)
		{
			if (!Node(S))
			{
				return std::nullopt;
			}
		}
		FRoutePlan Route;
		Route.bClosed = bLoop;
		for (size_t I = 1; I < Stops.size(); ++I)
		{
			const std::optional<FLeg> After = Route.Legs.empty() ? std::nullopt : std::optional<FLeg>(Route.Legs.back());
			const auto Way = Path(Stops[I - 1], Stops[I], After);
			if (!Way)
			{
				return std::nullopt;
			}
			Route.StopLegs.push_back(Route.Legs.size());
			Route.Legs.insert(Route.Legs.end(), Way->begin(), Way->end());
		}
		if (bLoop)
		{
			const auto Way = Path(Stops.back(), Stops.front(), Route.Legs.back(), Route.Legs.front());
			if (!Way)
			{
				return std::nullopt;
			}
			Route.StopLegs.push_back(Route.Legs.size());
			Route.Legs.insert(Route.Legs.end(), Way->begin(), Way->end());
		}
		return Route;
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
						Island.push_back(Island.back());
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
			Out.StopMetres.push_back(Leg < LegStart.size() ? S[LegStart[Leg]] : 0.0);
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

private:
	std::map<std::tuple<int, bool, int, bool>, size_t> TurnAt;
	std::map<std::string, size_t> NodeAt;
	std::map<std::string, std::vector<FLeg>> Leaving;
};
} // namespace Veloverse
