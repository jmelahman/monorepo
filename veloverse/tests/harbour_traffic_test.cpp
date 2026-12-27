#include "HarbourTraffic.h"

#include <cassert>
#include <cmath>
#include <iostream>
#include <vector>

using namespace Veloverse;
using namespace Veloverse::Traffic;

namespace
{
FRoadNetwork MakeHarbourNet()
{
	FRoadNetwork Net;
	Net.Nodes.push_back({"J606_N", "606 North", true, {1000.0, 0.0, 12.0}});
	Net.Nodes.push_back({"URB_E", "East Lakefront", true, {3000.0, 200.0, 3.0}});
	Net.Nodes.push_back({"QUAY", "Harbor Quay", true, {2000.0, 1000.0, 3.0}});
	Net.Nodes.push_back({"LOOP", "Loop", true, {1800.0, 400.0, 10.0}});

	// Elevated 606 deck running 7 m overhead across the avenues.
	FNetRoad Deck;
	Deck.A = "J606_N";
	Deck.B = "URB_E";
	for (int I = 0; I <= 200; ++I)
	{
		const double T = I / 200.0;
		Deck.Points.push_back({1000.0 + 2000.0 * T, 200.0 * T, 10.0});
	}
	// At-grade QUAY-LOOP road cutting perpendicularly through the avenues at A ~ 800..900.
	FNetRoad Side;
	Side.A = "QUAY";
	Side.B = "LOOP";
	for (int I = 0; I <= 100; ++I)
	{
		const double T = I / 100.0;
		Side.Points.push_back({1850.0, 1000.0 - 600.0 * T, 3.0});
	}
	Net.Roads = {Deck, Side};
	Net.Index();
	return Net;
}

void SeedParkedCarsAlongAvenue(FSimulation& Sim, uint64_t SourceKey, double CenterB, double MinA, double MaxA,
                               double StepM = 28.0, double Z = 3.0)
{
	const FGridFrame& F = Sim.GetFrame();
	for (double A = MinA; A <= MaxA; A += StepM)
	{
		const FPoint3 Left = F.ToWorld(A, CenterB - ParkedOffsetM, Z);
		const FPoint3 Right = F.ToWorld(A + 7.0, CenterB + ParkedOffsetM, Z);
		Sim.AddParkedCar(SourceKey, Left.X, Left.Y, Left.Z);
		Sim.AddParkedCar(SourceKey, Right.X, Right.Y, Right.Z);
	}
}

void TestAvenueDiscoveryAndAtGradeSplit()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));

	// One long avenue at B = 600 crossed at-grade by QUAY-LOOP (~A = 800..900).
	SeedParkedCarsAlongAvenue(Sim, 1, 600.0, 100.0, 1500.0, 26.0, 3.0);
	// A short 70 m stub must be ignored.
	SeedParkedCarsAlongAvenue(Sim, 2, 702.0, 200.0, 270.0, 22.0, 3.0);
	Sim.RebuildAvenues();

	assert(Sim.GetAvenues().size() == 2); // split around QUAY-LOOP, stub ignored
	for (const FAvenue& Ave : Sim.GetAvenues())
	{
		assert(std::abs(Ave.CenterB - 600.0) < 0.25);
		assert(Ave.Corridor.Length() >= MinAvenueLenM);
		// Verify no avenue sample passes too close to the at-grade QUAY-LOOP road.
		for (const Lakefront::FSample& S : Ave.Corridor.GetSamples())
		{
			assert(std::abs(S.Pos.X - 1850.0) >= RoadCrossClearM - 4.0);
		}
	}
	assert(!Sim.GetCars().empty());
}

void TestElevatedOverpassDoesNotSplitAvenue()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));

	// Avenue right under the elevated 606 deck (Deck Z = 10 m, Avenue Z = 3 m -> 7 m clearance).
	SeedParkedCarsAlongAvenue(Sim, 1, 100.0, 100.0, 900.0, 28.0, 3.0);
	Sim.RebuildAvenues();

	assert(Sim.GetAvenues().size() == 1);
	assert(Sim.GetAvenues()[0].Corridor.Length() > 750.0);
}

void TestLaneKeepingAndBends()
{
	// Gently curving 900 m avenue corridor.
	std::vector<FPoint3> Curve;
	for (int I = 0; I <= 450; ++I)
	{
		const double X = static_cast<double>(I) * 2.0;
		const double Y = 35.0 * std::sin(X / 220.0);
		Curve.push_back({X, Y, 3.0 + 0.005 * X});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Curve, 4.0));
	Corr.SetWaterSide(1.0);

	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));
	const FPoint3 FarRider{450.0, 120.0, 3.0};
	for (int Step = 0; Step < 200; ++Step)
	{
		Sim.Tick(0.1, FarRider);
		for (const FCar& C : Sim.GetCars())
		{
			// Exact right-hand lane keeping: +LaneOffsetM for Dir=+1, -LaneOffsetM for Dir=-1.
			const double WantOff = (C.Dir >= 0 ? 1.0 : -1.0) * LaneOffsetM;
			assert(std::abs(C.LaneOffsetM - WantOff) < 1e-6);

			const FCarPose Pose = Sim.PoseOf(C);
			double GotS = 0.0, GotOff = 0.0;
			assert(Sim.GetAvenues()[0].Corridor.Project(Pose.Pos.X, Pose.Pos.Y, GotS, GotOff, 12.0));
			assert(std::abs(GotOff - WantOff) < 0.25);

			// Heading aligns closely with the curve tangent in Dir.
			const double WantYaw = Sim.GetAvenues()[0].Corridor.TangentYawDeg(GotS, C.Dir);
			assert(std::abs(NormalizeDeg(Pose.YawDeg - WantYaw)) < 1.0);
			// Pitch follows the gentle 0.5% uphill grade (~+0.29 deg in +S, -0.29 deg in -S).
			assert(std::abs(Pose.PitchDeg - (C.Dir >= 0 ? 0.286 : -0.286)) < 0.2);
			assert(C.DistanceM > 0.0);
		}
	}
	// Wheel travel distance must strictly increase for moving cars.
	for (const FCar& C : Sim.GetCars())
	{
		assert(C.DistanceM > 100.0);
	}
}

void TestCarSpacingNeverOverlaps()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 200; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(2))); // denser pool

	// Place a slow obstacle right in front of the +S lane to force bunching.
	const FPoint3 Obs = Corr.PointAt(380.0, LaneOffsetM);
	Sim.AddProp(9, Obs.X, Obs.Y, Obs.Z, 1.0, 1.0);
	Sim.MutableAvenues()[0].Obstacles.push_back({380.0, LaneOffsetM, 1.0, 1.0, false});

	const FPoint3 FarRider{250.0, 60.0, 3.0};
	for (int Step = 0; Step < 400; ++Step)
	{
		Sim.Tick(0.1, FarRider);
		const std::vector<FCar>& Cars = Sim.GetCars();
		for (size_t I = 0; I < Cars.size(); ++I)
		{
			for (size_t J = I + 1; J < Cars.size(); ++J)
			{
				if (Cars[I].AvenueIdx == Cars[J].AvenueIdx && Cars[I].Dir == Cars[J].Dir)
				{
					const double Gap = std::abs(Cars[I].S - Cars[J].S);
					assert(Gap >= CarHardGapM - 0.05);
				}
			}
			// Never overlap parked/blocking obstacle in lane.
			if (Cars[I].Dir > 0 && Cars[I].S < 380.0)
			{
				assert(380.0 - Cars[I].S >= CarHalfLengthM + 1.0 + 0.9);
			}
		}
	}
}

void TestRiderAndPacerClearance()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 200; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0});
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));

	// Stand the rider directly in the +S lane and a pacer directly in the -S lane.
	const FPoint3 Rider = Corr.PointAt(250.0, LaneOffsetM);
	const FPoint3 Pacer = Corr.PointAt(250.0, -LaneOffsetM);
	const std::vector<FPoint3> Pacers = {Pacer};

	bool bSawRiderStop = false;
	for (int Step = 0; Step < 400; ++Step)
	{
		Sim.Tick(0.1, Rider, Pacers);
		for (const FCar& C : Sim.GetCars())
		{
			const FPoint3 P = Sim.PoseOf(C).Pos;
			const double Dr = DistXY(P, Rider);
			const double Dp = DistXY(P, Pacer);
			if (C.bStoppedForRider)
			{
				bSawRiderStop = true;
			}
			// If a car approached from behind (S < 250 for +S, S > 250 for -S), it must stop well clear.
			assert(Dr >= 4.0 || std::abs(C.S - 250.0) > 6.5);
			assert(Dp >= 4.0 || std::abs(C.S - 250.0) > 6.5);
			if (C.Dir > 0 && C.S < 250.0 && 250.0 - C.S < RiderStopGapM - 1.5)
			{
				assert(C.EffectiveSpeedMps < 0.05);
			}
			if (C.Dir < 0 && C.S > 250.0 && C.S - 250.0 < RiderStopGapM - 1.5)
			{
				assert(C.EffectiveSpeedMps < 0.05);
			}
		}
	}
	assert(bSawRiderStop);
}

void TestOutOfSightWrapOnly()
{
	std::vector<FPoint3> Line;
	for (int I = 0; I <= 240; ++I)
	{
		Line.push_back({static_cast<double>(I) * 2.5, 0.0, 3.0}); // 600 m avenue
	}
	Lakefront::FCorridor Corr;
	assert(Corr.Build(Line, 4.0));
	FSimulation Sim;
	assert(Sim.InitWithCorridor(Corr, QualityConfig(1)));

	// Case 1: rider stands near the end of the avenue (S = 580 m). Cars must NOT teleport in sight.
	const FPoint3 NearEnd = Corr.PointAt(580.0, 35.0);
	std::vector<double> PrevS;
	PrevS.reserve(Sim.GetCars().size());
	for (const FCar& C : Sim.GetCars())
	{
		PrevS.push_back(C.S);
	}
	for (int Step = 0; Step < 250; ++Step)
	{
		Sim.Tick(0.1, NearEnd);
		for (size_t I = 0; I < Sim.GetCars().size(); ++I)
		{
			const double Jump = std::abs(Sim.GetCars()[I].S - PrevS[I]);
			assert(Jump < 3.0); // smooth motion or hold — never pop near rider!
			PrevS[I] = Sim.GetCars()[I].S;
		}
	}

	// Case 2: rider far from both ends (400 m away). Cars wrap cleanly when reaching MaxS/MinS.
	const FPoint3 FarAway{300.0, 400.0, 3.0};
	bool bSawWrap = false;
	for (int Step = 0; Step < 600; ++Step)
	{
		Sim.Tick(0.1, FarAway);
		for (size_t I = 0; I < Sim.GetCars().size(); ++I)
		{
			if (std::abs(Sim.GetCars()[I].S - PrevS[I]) > 200.0)
			{
				bSawWrap = true;
			}
			PrevS[I] = Sim.GetCars()[I].S;
		}
	}
	assert(bSawWrap);
}

void TestQualityTiers()
{
	const FQualityConfig Low = QualityConfig(0);
	const FQualityConfig Med = QualityConfig(1);
	const FQualityConfig High = QualityConfig(2);
	assert(Low.MaxVisibleCars < Med.MaxVisibleCars);
	assert(Med.MaxVisibleCars < High.MaxVisibleCars);
	assert(Low.CarStrideM > Med.CarStrideM && Med.CarStrideM > High.CarStrideM);
	assert(Low.ShadowDistM == 0.0 && Med.ShadowDistM > 0.0);
	assert(Low.CullExitM > Low.CullEnterM && Med.CullExitM > Med.CullEnterM);
}

void TestCrossSlopeUsesUpperCurbHeight()
{
	const FRoadNetwork Net = MakeHarbourNet();
	FSimulation Sim;
	assert(Sim.Init(Net, QualityConfig(1)));
	const FGridFrame& F = Sim.GetFrame();
	// South curb (-9.8 m) at Z = 10.6 m, north curb (+9.8 m) at Z = 10.0 m.
	// Flat city street slab sits at the higher curb (10.6 m), not the 10.3 m average.
	for (double A = 100.0; A <= 500.0; A += 30.0)
	{
		const FPoint3 High = F.ToWorld(A, 300.0 - ParkedOffsetM, 10.6);
		const FPoint3 Low = F.ToWorld(A + 10.0, 300.0 + ParkedOffsetM, 10.0);
		Sim.AddParkedCar(1, High.X, High.Y, High.Z);
		Sim.AddParkedCar(1, Low.X, Low.Y, Low.Z);
	}
	Sim.RebuildAvenues();
	assert(Sim.GetAvenues().size() == 1);
	for (const Lakefront::FSample& S : Sim.GetAvenues()[0].Corridor.GetSamples())
	{
		assert(std::abs(S.SurfaceZ - 10.6) < 0.02);
	}
}
} // namespace

int main()
{
	TestAvenueDiscoveryAndAtGradeSplit();
	TestElevatedOverpassDoesNotSplitAvenue();
	TestLaneKeepingAndBends();
	TestCarSpacingNeverOverlaps();
	TestRiderAndPacerClearance();
	TestOutOfSightWrapOnly();
	TestQualityTiers();
	TestCrossSlopeUsesUpperCurbHeight();
	std::cout << "harbour_traffic_test: all passed\n";
	return 0;
}
