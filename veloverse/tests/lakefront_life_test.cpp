#include "LakefrontLife.h"

#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>

using namespace Veloverse;
using namespace Veloverse::Lakefront;

namespace
{
// Builds a gently curving lakefront road network: URB_E -> QUAY -> URB_W + side road QUAY -> LOOP.
FRoadNetwork MakeLakefrontNet(bool bReverseEast = false)
{
	FRoadNetwork Net;
	Net.Nodes.push_back({"URB_E", "East Lakefront", true, {2000.0, 0.0, 3.0}});
	Net.Nodes.push_back({"QUAY", "Harbor Quay", true, {1000.0, 40.0, 3.0}});
	Net.Nodes.push_back({"URB_W", "West Lakefront", true, {0.0, 120.0, 3.0}});
	Net.Nodes.push_back({"LOOP", "Loop", true, {1000.0, -400.0, 12.0}});

	FNetRoad East;
	East.A = bReverseEast ? "QUAY" : "URB_E";
	East.B = bReverseEast ? "URB_E" : "QUAY";
	for (int I = 0; I <= 400; ++I)
	{
		const double T = I / 400.0;
		const double X = 2000.0 - 985.0 * T;
		const double Y = 40.0 * T + 18.0 * std::sin(T * 3.14159265358979323846);
		East.Points.push_back({X, Y, 2.94});
	}
	if (bReverseEast)
	{
		std::reverse(East.Points.begin(), East.Points.end());
	}

	FNetRoad West;
	West.A = "QUAY";
	West.B = "URB_W";
	for (int I = 0; I <= 400; ++I)
	{
		const double T = I / 400.0;
		const double X = 985.0 - 985.0 * T;
		const double Y = 42.0 + 78.0 * T - 16.0 * std::sin(T * 3.14159265358979323846);
		West.Points.push_back({X, Y, 2.94});
	}

	FNetRoad Side;
	Side.A = "QUAY";
	Side.B = "LOOP";
	for (int I = 0; I <= 100; ++I)
	{
		Side.Points.push_back({1000.0, 40.0 - 4.4 * I, 2.94 + 0.09 * I});
	}

	Net.Roads = {Side, West, East};

	FNetTurn Conn;
	Conn.Node = "QUAY";
	Conn.From = 2; // East
	Conn.bFromB = !bReverseEast;
	Conn.To = 1; // West
	Conn.bToA = true;
	Conn.Points.push_back({1005.0, 40.8, 2.94});
	Conn.Points.push_back({995.0, 41.4, 2.94});
	Net.Turns.push_back(Conn);
	Net.Index();
	return Net;
}

void TestStitchingAndEmptyNetwork()
{
	FRoadNetwork Empty;
	assert(ExtractStitchedPath(Empty).empty());

	FRoadNetwork NonLake;
	FNetRoad Mountain;
	Mountain.A = "PASS";
	Mountain.B = "FJORD_N";
	for (int I = 0; I < 100; ++I)
	{
		Mountain.Points.push_back({static_cast<double>(I), 0.0, 500.0});
	}
	NonLake.Roads.push_back(Mountain);
	assert(ExtractStitchedPath(NonLake).empty());

	for (bool bRev : {false, true})
	{
		const FRoadNetwork Net = MakeLakefrontNet(bRev);
		const std::vector<FPoint3> Stitched = ExtractStitchedPath(Net);
		assert(Stitched.size() > 750);
		// Canonical order: URB_E (X ~2000) -> QUAY (X ~1000) -> URB_W (X ~0).
		assert(Stitched.front().X > 1950.0);
		assert(Stitched.back().X < 50.0);
		// No seam gap anywhere along the stitched path (including across QUAY).
		for (size_t I = 1; I < Stitched.size(); ++I)
		{
			const double Step = DistXY(Stitched[I - 1], Stitched[I]);
			assert(Step > 0.0 && Step < 15.0);
		}
	}
}

void TestCorridorProjectionAndWaterSide()
{
	const FRoadNetwork Net = MakeLakefrontNet();
	for (double Side : {-1.0, 1.0})
	{
		FCorridor C;
		assert(C.Build(ExtractStitchedPath(Net)));
		C.SetWaterSide(Side);
		assert(C.Length() > 1900.0 && C.Length() < 2200.0);

		for (double S : {80.0, 450.0, 1000.0, 1550.0, 1900.0})
		{
			const double Off = 4.68;
			const FPoint3 P = C.PointAt(S, Off);
			double GotS = 0.0, GotOff = 0.0;
			assert(C.Project(P.X, P.Y, GotS, GotOff, 12.0));
			assert(std::abs(GotS - S) < 0.25);
			assert(std::abs(GotOff - Off) < 0.15);

			// Slab height defaults to road NetPoint.Z + 4 cm.
			const FSample Sample = C.SampleAt(S);
			assert(std::abs(P.Z - (Sample.Pos.Z + SlabOffsetAboveNetM)) < 1e-6);

			// WaterYawDeg points strictly along (P - RoadP).
			const double YawRad = C.WaterYawDeg(S) * (3.14159265358979323846 / 180.0);
			const double Dx = P.X - Sample.Pos.X;
			const double Dy = P.Y - Sample.Pos.Y;
			const double Dot = (Dx * std::cos(YawRad) + Dy * std::sin(YawRad)) / std::hypot(Dx, Dy);
			assert(Dot > 0.999);
		}
	}
}

void TestQualityTiers()
{
	const FQualityConfig Low = QualityConfig(0);
	const FQualityConfig Med = QualityConfig(1);
	const FQualityConfig High = QualityConfig(2);
	assert(Low.MaxVisibleWalkers < Med.MaxVisibleWalkers);
	assert(Med.MaxVisibleWalkers < High.MaxVisibleWalkers);
	assert(Low.MaxVisibleCyclists < Med.MaxVisibleCyclists);
	assert(Med.MaxVisibleCyclists < High.MaxVisibleCyclists);
	assert(Low.MaxStanding < Med.MaxStanding);
	assert(Low.CullEnterM < Med.CullEnterM && Med.CullEnterM < High.CullEnterM);
	assert(Low.ShadowDistM == 0.0 && Med.ShadowDistM > 0.0);
	assert(Low.CullExitM > Low.CullEnterM);
	assert(Med.CullExitM > Med.CullEnterM);
}

void TestClearanceVarietyAndNoOverlap()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);

	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(1)));

	// Populate realistic lakefront props matching make_features.py & trail.json.
	for (double S = 40.0; S < C.Length() - 40.0; S += 36.0)
	{
		const FPoint3 Lamp = C.PointAt(S, 2.50);
		assert(Sim.AddProp(EPropKind::Lamp, 1, Lamp.X, Lamp.Y, 0.35, 0.35));
	}
	for (double S = 60.0; S < C.Length() - 60.0; S += 46.0)
	{
		const FPoint3 Bench = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 2, Bench.X, Bench.Y, 1.55, 0.50));
		const FPoint3 Bin = C.PointAt(S + 2.1, 3.80);
		assert(Sim.AddProp(EPropKind::Trashcan, 2, Bin.X, Bin.Y, 0.40, 0.40));
	}
	for (double S : {320.0, 960.0, 1540.0})
	{
		const FPoint3 B1 = C.PointAt(S - 1.6, 3.00);
		const FPoint3 B2 = C.PointAt(S + 1.6, 3.00);
		assert(Sim.AddProp(EPropKind::Bollard, 3, B1.X, B1.Y, 0.40, 0.40));
		assert(Sim.AddProp(EPropKind::Bollard, 3, B2.X, B2.Y, 0.40, 0.40));
	}
	// Off-path inland bench must be ignored.
	const FPoint3 Inland = C.PointAt(200.0, -4.0);
	assert(!Sim.AddProp(EPropKind::Bench, 4, Inland.X, Inland.Y, 1.55, 0.50));

	Sim.RebuildStandingAgents();

	bool bSawPairFwd = false, bSawPairRev = false, bSawStanding = false;
	bool bSawBikeFwd = false, bSawBikeRev = false;
	double MinWalkPace = 1e9, MaxWalkPace = 0.0;
	double MinBikeSpeed = 1e9, MaxBikeSpeed = 0.0;
	int OutfitMask = 0;

	for (const FAgent& A : Sim.GetAgents())
	{
		if (A.Kind == EAgentKind::Walker)
		{
			OutfitMask |= (1 << A.OutfitIdx);
			MinWalkPace = std::min(MinWalkPace, A.BaseSpeedMps);
			MaxWalkPace = std::max(MaxWalkPace, A.BaseSpeedMps);
			if (A.bPair && A.Dir > 0)
			{
				bSawPairFwd = true;
			}
			if (A.bPair && A.Dir < 0)
			{
				bSawPairRev = true;
			}
		}
		else if (A.Kind == EAgentKind::Standing)
		{
			bSawStanding = true;
			OutfitMask |= (1 << A.OutfitIdx);
		}
		else if (A.Kind == EAgentKind::Cyclist)
		{
			MinBikeSpeed = std::min(MinBikeSpeed, A.BaseSpeedMps);
			MaxBikeSpeed = std::max(MaxBikeSpeed, A.BaseSpeedMps);
			if (A.Dir > 0)
			{
				bSawBikeFwd = true;
			}
			if (A.Dir < 0)
			{
				bSawBikeRev = true;
			}
		}
	}
	assert(bSawPairFwd && bSawPairRev && bSawStanding);
	assert(bSawBikeFwd && bSawBikeRev);
	assert(OutfitMask == 0b1111); // all 4 walker outfits used
	assert(MaxWalkPace - MinWalkPace > 0.25);
	assert(MaxBikeSpeed - MinBikeSpeed > 1.5);

	// Place rider near the middle so we test full movement, folding, bypassing & speed matching.
	const FPoint3 Rider = C.PointAt(1000.0, 0.0);
	std::vector<double> PrevDist(Sim.GetAgents().size(), -1.0);
	const double Dt = 0.1;
	for (int Step = 0; Step < 2500; ++Step)
	{
		Sim.Tick(Dt, Rider);
		if (Step % 5 != 0)
		{
			continue;
		}
		const auto& Agents = Sim.GetAgents();
		const auto& Props = Sim.GetProps();
		for (size_t I = 0; I < Agents.size(); ++I)
		{
			const FAgent& A = Agents[I];
			// Monotonic wheel/crank distance for cyclists.
			if (A.Kind == EAgentKind::Cyclist)
			{
				assert(A.DistanceM >= PrevDist[I]);
				PrevDist[I] = A.DistanceM;
			}
			// Must stay strictly on promenade and clear of road (1.75 m) and drop (7.40 m).
			assert(A.CurrentOffsetM >= RoadClearMinM - 1e-6);
			assert(A.CurrentOffsetM <= EdgeClearMaxM + 1e-6);

			// Clear of every bench, trash can, lamp and bollard.
			for (const FPropObstacle& P : Props)
			{
				if (std::abs(A.S - P.S) < (P.HalfAlongM + 0.10) &&
				    std::abs(A.CurrentOffsetM - P.OffsetM) < (P.HalfAcrossM + 0.02))
				{
					// Only allow brief lateral ramp transition if partner starts near a newly streamed prop;
					// steady-state must never overlap.
					if (Step > 30)
					{
						std::cerr << "Prop overlap at step " << Step << " kind=" << static_cast<int>(A.Kind)
						          << " S=" << A.S << " off=" << A.CurrentOffsetM << " propKind="
						          << static_cast<int>(P.Kind) << " pS=" << P.S << " pOff=" << P.OffsetM
						          << " fold=" << A.Fold << "\n";
						assert(false);
					}
				}
			}
		}

		// Pairwise agent clearance check after initial ramp-in.
		if (Step > 30)
		{
			for (size_t I = 0; I < Agents.size(); ++I)
			{
				const FPoint3 Pi = C.PointAt(Agents[I].S, Agents[I].CurrentOffsetM);
				for (size_t J = I + 1; J < Agents.size(); ++J)
				{
					const FPoint3 Pj = C.PointAt(Agents[J].S, Agents[J].CurrentOffsetM);
					const double D = DistXY(Pi, Pj);
					const bool bAnyBike = Agents[I].Kind == EAgentKind::Cyclist || Agents[J].Kind == EAgentKind::Cyclist;
					const bool bSameLaneWalk =
					    Agents[I].Kind == EAgentKind::Walker && Agents[J].Kind == EAgentKind::Walker &&
					    Agents[I].Dir == Agents[J].Dir && !Agents[I].bPartner && !Agents[J].bPartner;
					if (bAnyBike)
					{
						// Bikes stay > 0.70 m clear laterally from opposite lane and > 1.5 m along same lane.
						assert(D > 0.70);
					}
					else if (bSameLaneWalk)
					{
						assert(D > 0.80);
					}
					else
					{
						// Walkers/pairs/standing keep > 0.50 m centre-to-centre.
						assert(D > 0.50);
					}
				}
			}
		}
	}

	// Verify streaming source removal cleanly removes that source's standing spots & props.
	const size_t PropsBefore = Sim.GetProps().size();
	Sim.RemovePropsFromSource(2);
	assert(Sim.GetProps().size() < PropsBefore);
	assert(Sim.GetStandingSpots().empty());
}

void TestCullingHysteresisAndPrediction()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(0))); // Low: MaxVisibleWalkers=6, Enter=95, Exit=112

	const FPoint3 Rider = C.PointAt(1000.0, 0.0);
	const std::vector<int> Vis = Sim.SelectVisible(EAgentKind::Walker, Rider, {}, 6, true);
	assert(static_cast<int>(Vis.size()) <= 6);
	double PrevD = -1.0;
	for (int Idx : Vis)
	{
		const FPoint3 P = C.PointAt(Sim.GetAgents()[Idx].S, Sim.GetAgents()[Idx].CurrentOffsetM);
		const double D = DistXY(P, Rider);
		assert(D <= QualityConfig(0).CullEnterM + 1e-6);
		assert(D >= PrevD); // sorted nearest-first
		PrevD = D;
	}

	// PredictWalkerPose should advance along the agent's travel direction smoothly.
	for (const FAgent& A : Sim.GetAgents())
	{
		if (A.Kind == EAgentKind::Walker && !A.bPartner)
		{
			const FWorldPose Now = Sim.PoseOf(A);
			const FWorldPose Next = Sim.PredictWalkerPose(A, 0.5);
			const double StepDist = DistXY(Now.Pos, Next.Pos);
			assert(StepDist > 0.25 && StepDist < 1.2);
			break;
		}
	}
}

void TestEndBounceNearRider()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(1)));

	// Stand right at the outer URB_W end: arriving agents should bounce, never teleport away.
	const FPoint3 RiderAtEnd = C.PointAt(C.Length() - EndMarginM, 0.0);
	for (int Step = 0; Step < 200; ++Step)
	{
		const std::vector<FAgent> Before = Sim.GetAgents();
		Sim.Tick(0.1, RiderAtEnd);
		const std::vector<FAgent>& After = Sim.GetAgents();
		for (size_t I = 0; I < Before.size(); ++I)
		{
			if (Before[I].Kind == EAgentKind::Standing || Before[I].bPartner)
			{
				continue;
			}
			const FPoint3 P = C.PointAt(Before[I].S, Before[I].CurrentOffsetM);
			if (DistXY(P, RiderAtEnd) < 80.0)
			{
				assert(std::abs(After[I].S - Before[I].S) < 2.0);
			}
		}
	}
}
} // namespace

int main()
{
	TestStitchingAndEmptyNetwork();
	TestCorridorProjectionAndWaterSide();
	TestQualityTiers();
	TestClearanceVarietyAndNoOverlap();
	TestCullingHysteresisAndPrediction();
	TestEndBounceNearRider();
	std::cout << "lakefront_life_test: ok\n";
	return 0;
}
