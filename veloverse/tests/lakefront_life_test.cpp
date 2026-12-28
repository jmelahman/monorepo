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
			if (A.GroupSize > 1 && A.Dir > 0)
			{
				bSawPairFwd = true;
			}
			if (A.GroupSize > 1 && A.Dir < 0)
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
					    Agents[I].Dir == Agents[J].Dir && Agents[I].Rank == 0 && Agents[J].Rank == 0;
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

void TestStandingStabilityAcrossStreaming()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(1)));

	// Source 10 is an earlier cell; source 20 holds later benches.
	for (double S : {80.0, 126.0, 172.0})
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 10, B.X, B.Y, 1.55, 0.50));
	}
	for (double S : {320.0, 366.0, 412.0, 458.0, 504.0, 550.0, 596.0})
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 20, B.X, B.Y, 1.55, 0.50));
	}
	Sim.RebuildStandingAgents();

	auto SnapshotFarStanding = [&]()
	{
		std::vector<FAgent> Out;
		for (const FAgent& A : Sim.GetAgents())
		{
			if (A.Kind == EAgentKind::Standing && A.S > 250.0)
			{
				Out.push_back(A);
			}
		}
		std::sort(Out.begin(), Out.end(), [](const FAgent& A, const FAgent& B) { return A.Id < B.Id; });
		return Out;
	};

	const std::vector<FAgent> Before = SnapshotFarStanding();
	assert(!Before.empty());

	// Stream out earlier cell 10 and confirm every surviving spectator keeps id, place, yaw and outfit.
	Sim.RemovePropsFromSource(10);
	const std::vector<FAgent> AfterRemove = SnapshotFarStanding();
	assert(AfterRemove.size() == Before.size());
	for (size_t I = 0; I < Before.size(); ++I)
	{
		assert(AfterRemove[I].Id == Before[I].Id);
		assert(std::abs(AfterRemove[I].S - Before[I].S) < 1e-6);
		assert(std::abs(AfterRemove[I].CurrentOffsetM - Before[I].CurrentOffsetM) < 1e-6);
		assert(std::abs(AfterRemove[I].LookYawDeg - Before[I].LookYawDeg) < 1e-6);
		assert(AfterRemove[I].OutfitIdx == Before[I].OutfitIdx);
	}

	// Stream cell 10 back in and confirm again.
	for (double S : {80.0, 126.0, 172.0})
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 10, B.X, B.Y, 1.55, 0.50));
	}
	Sim.RebuildStandingAgents();
	const std::vector<FAgent> AfterReadd = SnapshotFarStanding();
	assert(AfterReadd.size() == Before.size());
	for (size_t I = 0; I < Before.size(); ++I)
	{
		assert(AfterReadd[I].Id == Before[I].Id);
		assert(std::abs(AfterReadd[I].S - Before[I].S) < 1e-6);
		assert(std::abs(AfterReadd[I].CurrentOffsetM - Before[I].CurrentOffsetM) < 1e-6);
		assert(std::abs(AfterReadd[I].LookYawDeg - Before[I].LookYawDeg) < 1e-6);
		assert(AfterReadd[I].OutfitIdx == Before[I].OutfitIdx);
	}
}

void TestFarBenchGetsStandingAgent()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(0))); // Low tier (previously capped at 3)

	// Place benches across the full ~2000 m corridor; far benches near the end must still be populated.
	for (double S = 60.0; S < C.Length() - 60.0; S += 46.0)
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 50, B.X, B.Y, 1.55, 0.50));
	}
	Sim.RebuildStandingAgents();

	int FarCount = 0;
	for (const FAgent& A : Sim.GetAgents())
	{
		if (A.Kind == EAgentKind::Standing && A.S > C.Length() * 0.7)
		{
			++FarCount;
		}
	}
	assert(Sim.GetStandingSpots().size() > 8);
	assert(FarCount >= 2);
}

void TestNoLateralSnapAfterRebuild()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(1)));

	const FPoint3 Rider = C.PointAt(1000.0, 0.0);
	for (int Step = 0; Step < 20; ++Step)
	{
		Sim.Tick(0.1, Rider);
	}

	// Snapshot active walkers, stream in a dense row of benches right across the promenade,
	// rebuild standing spots, and verify no existing walker snaps sideways (> 2 m/s).
	auto WalkerOffsets = [&]()
	{
		std::vector<std::pair<int, double>> Out;
		for (const FAgent& A : Sim.GetAgents())
		{
			if (A.Kind == EAgentKind::Walker)
			{
				Out.push_back({A.Id, A.CurrentOffsetM});
			}
		}
		return Out;
	};

	const auto BeforeRebuild = WalkerOffsets();
	for (double S = 100.0; S < C.Length() - 100.0; S += 40.0)
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		Sim.AddProp(EPropKind::Bench, 77, B.X, B.Y, 1.55, 0.50);
	}
	Sim.RebuildStandingAgents();
	const auto ImmediatelyAfter = WalkerOffsets();
	assert(ImmediatelyAfter.size() == BeforeRebuild.size());
	for (size_t I = 0; I < BeforeRebuild.size(); ++I)
	{
		assert(ImmediatelyAfter[I].first == BeforeRebuild[I].first);
		assert(std::abs(ImmediatelyAfter[I].second - BeforeRebuild[I].second) < 1e-9);
	}

	// Advance one 0.1 s step: every non-partner walker moves at most 2.0 m/s sideways (<= 0.20 m/step).
	const double Dt = 0.1;
	Sim.Tick(Dt, Rider);
	const auto AfterTick = WalkerOffsets();
	for (size_t I = 0; I < BeforeRebuild.size(); ++I)
	{
		const FAgent& A = Sim.GetAgents()[I];
		if (A.Kind == EAgentKind::Walker && A.Rank == 0)
		{
			assert(std::abs(AfterTick[I].second - BeforeRebuild[I].second) <= 2.0 * Dt + 1e-6);
		}
	}

	// Removing an unknown source must not trigger any change.
	const auto BeforeNoop = WalkerOffsets();
	Sim.RemovePropsFromSource(99999);
	assert(WalkerOffsets() == BeforeNoop);
}

void TestWrapChecksBothEnds()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	FSimulation Sim;
	assert(Sim.Init(C, QualityConfig(1)));

	// Place the rider near the MinS destination end while agents reach MaxS (far from the rider).
	// No agent may wrap into the rider's cull distance at MinS.
	const double SafeDist = QualityConfig(1).CullExitM + 10.0;
	const FPoint3 RiderNearStart = C.PointAt(EndMarginM + 5.0, 0.0);
	for (int Step = 0; Step < 2500; ++Step)
	{
		const std::vector<FAgent> Before = Sim.GetAgents();
		Sim.Tick(0.1, RiderNearStart);
		const std::vector<FAgent>& After = Sim.GetAgents();
		for (size_t I = 0; I < Before.size(); ++I)
		{
			if (Before[I].Kind == EAgentKind::Standing || Before[I].Rank > 0)
			{
				continue;
			}
			const double BeforeD = DistXY(C.PointAt(Before[I].S, Before[I].CurrentOffsetM), RiderNearStart);
			const double AfterD = DistXY(C.PointAt(After[I].S, After[I].CurrentOffsetM), RiderNearStart);
			if (BeforeD > SafeDist)
			{
				// Never teleport directly inside the rider's safe radius from far away.
				assert(AfterD > SafeDist - 2.0);
			}
		}
	}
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
		if (A.Kind == EAgentKind::Walker && A.Rank == 0)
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
			if (Before[I].Kind == EAgentKind::Standing || Before[I].Rank > 0)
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
void TestNeighbouringWalkersDressDifferently()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);

	for (int Quality : {0, 1, 2})
	{
		FSimulation Sim;
		assert(Sim.Init(C, QualityConfig(Quality)));
		std::vector<std::pair<int, int>> Before; // {agent id, outfit} of the last frame
		std::vector<int> Active;
		// Ride the whole path, the walkers moving, dressing whoever is in view.
		for (double S = 30.0; S < C.Length() - 30.0; S += 3.0)
		{
			const FPoint3 Rider = C.PointAt(S, 0.0);
			Sim.Tick(0.5, Rider);
			const std::vector<int> Chosen = Sim.SelectVisible(EAgentKind::Walker, Rider, Active,
			                                                  QualityConfig(Quality).MaxVisibleWalkers, true);
			const std::vector<int> Outfit = Sim.DressVisible(Chosen, 4);
			assert(Outfit.size() == Chosen.size());

			std::vector<std::pair<int, int>> Now;
			std::vector<bool> Newcomer;
			Active.clear();
			for (size_t I = 0; I < Chosen.size(); ++I)
			{
				const FAgent& A = Sim.GetAgents()[Chosen[I]];
				assert(Outfit[I] >= 0 && Outfit[I] < 4);
				bool bNew = true;
				for (const auto& W : Before)
				{
					if (W.first == A.Id)
					{
						assert(W.second == Outfit[I]); // nobody changes while in view
						bNew = false;
					}
				}
				Now.push_back({A.Id, Outfit[I]});
				Newcomer.push_back(bNew);
				Active.push_back(A.Id);
			}
			Before = Now;

			for (size_t I = 0; I < Chosen.size(); ++I)
			{
				const FAgent& A = Sim.GetAgents()[Chosen[I]];
				// At most four within 8 m: a newcomer among them has an outfit to itself.
				int Near = 0;
				bool bShared = false;
				for (size_t J = 0; J < Chosen.size(); ++J)
				{
					const FAgent& B = Sim.GetAgents()[Chosen[J]];
					if (J == I)
					{
						continue;
					}
					if (B.GroupId == A.GroupId)
					{
						assert(Outfit[I] != Outfit[J]);
					}
					if (std::abs(A.S - B.S) < 8.0)
					{
						++Near;
						bShared |= Outfit[I] == Outfit[J];
					}
				}
				assert(!(Newcomer[I] && Near < 4 && bShared));
			}
		}
	}
}

// Fills the promenade with benches (long axis along the path) as the level does.
void AddBenches(FSimulation& Sim, const FCorridor& C)
{
	for (double S = 60.0; S < C.Length() - 60.0; S += 46.0)
	{
		const FPoint3 B = C.PointAt(S, 3.80);
		assert(Sim.AddProp(EPropKind::Bench, 5, B.X, B.Y, 1.55, 0.50, B.Z, C.TangentYawDeg(S, 1)));
	}
	Sim.RebuildStandingAgents();
}

// A long ride: no group over three, and no two groups heading the same way (or two sets of
// stationary people) closer than GroupGapM along the path. Oncoming walkers and people going past
// someone seated or standing meet only for a moment, so they are not held apart.
void TestLongRideGroupsStayApart()
{
	FCorridor C;
	assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
	C.SetWaterSide(-1.0);
	for (int Quality : {0, 1, 2})
	{
		FSimulation Sim;
		assert(Sim.Init(C, QualityConfig(Quality)));
		AddBenches(Sim, C);
		double Closest = 1e9;
		int Largest = 0, MostSeatedInView = 0, Seen[4] = {0, 0, 0, 0};
		double RiderS = 30.0, RiderDir = 1.0;
		// 40 minutes at 7 m/s, up and down the corridor.
		for (int Step = 0; Step < 24000; ++Step)
		{
			RiderS += 0.7 * RiderDir;
			if (RiderS > C.Length() - 30.0 || RiderS < 30.0)
			{
				RiderDir = -RiderDir;
			}
			Sim.Tick(0.1, C.PointAt(RiderS, 0.0));
			const auto& Agents = Sim.GetAgents();
			int Seated = 0;
			for (size_t I = 0; I < Agents.size(); ++I)
			{
				const FAgent& A = Agents[I];
				if (A.Kind == EAgentKind::Cyclist)
				{
					continue;
				}
				if (A.Kind == EAgentKind::Sitting && std::abs(A.S - RiderS) < 70.0)
				{
					++Seated;
				}
				int Size = 0;
				for (size_t J = 0; J < Agents.size(); ++J)
				{
					const FAgent& B = Agents[J];
					if (B.Kind == EAgentKind::Cyclist)
					{
						continue;
					}
					if (B.GroupId == A.GroupId)
					{
						++Size;
						continue;
					}
					const bool bBothWalk = A.Kind == EAgentKind::Walker && B.Kind == EAgentKind::Walker;
					const bool bBothStill = A.Kind != EAgentKind::Walker && B.Kind != EAgentKind::Walker;
					if ((bBothWalk && A.Dir == B.Dir) || bBothStill)
					{
						Closest = std::min(Closest, std::abs(A.S - B.S));
					}
				}
				Largest = std::max(Largest, Size);
				++Seen[std::min(Size, 3)];
			}
			MostSeatedInView = std::max(MostSeatedInView, Seated);
		}
		std::cout << "  quality " << Quality << ": closest groups " << Closest << " m, largest group " << Largest
		          << ", walker-samples by size 1/2/3 " << Seen[1] << "/" << Seen[2] << "/" << Seen[3]
		          << ", most seated within 70 m " << MostSeatedInView << "\n";
		assert(Largest <= MaxGroupSize);
		assert(Closest >= GroupGapM);
		assert(Seen[1] > 0 && Seen[2] > 0);
		assert(MostSeatedInView >= 1 && MostSeatedInView <= 2);
	}
}

void TestSeatedFaceTheWaterAndStayPut()
{
	for (double Side : {-1.0, 1.0})
	{
		FCorridor C;
		assert(C.Build(ExtractStitchedPath(MakeLakefrontNet())));
		C.SetWaterSide(Side);
		FSimulation Sim;
		assert(Sim.Init(C, QualityConfig(1)));
		AddBenches(Sim, C);
		std::vector<std::pair<int, double>> Seated;
		for (const FAgent& A : Sim.GetAgents())
		{
			if (A.Kind == EAgentKind::Sitting)
			{
				assert(std::abs(NormalizeDeg(Sim.PoseOf(A).YawDeg - C.WaterYawDeg(A.S))) < 10.0);
				assert(A.OutfitIdx == 0 || A.OutfitIdx == 3); // jacket or jumper: no skirt or coat
				// Feet on the slab, wherever the bench's own pivot (here 0) is.
				assert(Sim.PoseOf(A).Pos.Z == C.PointAt(A.S, A.CurrentOffsetM).Z);
				Seated.push_back({A.Id, A.S});
			}
		}
		// Nor does dressing the people in view put a skirt or coat on a seat.
		std::vector<int> All(Sim.GetAgents().size());
		for (size_t I = 0; I < All.size(); ++I)
		{
			All[I] = static_cast<int>(I);
		}
		const std::vector<int> Dressed = Sim.DressVisible(All, 4);
		for (size_t I = 0; I < All.size(); ++I)
		{
			if (Sim.GetAgents()[I].Kind == EAgentKind::Sitting)
			{
				assert(Dressed[I] == 0 || Dressed[I] == 3);
			}
		}
		Sim.RebuildStandingAgents();
		size_t Same = 0;
		for (const FAgent& A : Sim.GetAgents())
		{
			for (const auto& Was : Seated)
			{
				Same += A.Id == Was.first && A.S == Was.second;
			}
		}
		assert(Same == Seated.size());
	}
}
} // namespace

int main()
{
	TestLongRideGroupsStayApart();
	TestSeatedFaceTheWaterAndStayPut();
	TestStitchingAndEmptyNetwork();
	TestCorridorProjectionAndWaterSide();
	TestQualityTiers();
	TestClearanceVarietyAndNoOverlap();
	TestStandingStabilityAcrossStreaming();
	TestFarBenchGetsStandingAgent();
	TestNoLateralSnapAfterRebuild();
	TestWrapChecksBothEnds();
	TestCullingHysteresisAndPrediction();
	TestEndBounceNearRider();
	TestNeighbouringWalkersDressDifferently();
	std::cout << "lakefront_life_test: ok\n";
	return 0;
}
