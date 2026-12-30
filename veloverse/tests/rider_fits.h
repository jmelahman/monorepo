// The real skeletons and takes (tests/data/rider_takes.inc, from rider/dump_takes.py) and the
// measures the RiderMotion.h tests share: contact errors and joint angles.
#pragma once

#include "RiderMotion.h"

#include "data/rider_takes.inc"

#include <chrono>
#include <cstdio>
#include <cstring>
#include <vector>

using namespace Veloverse::Rider;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.4f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

constexpr int Fits = int(sizeof(FitNames) / sizeof(FitNames[0]));
static bool IsAero(int Fit) { return std::strstr(FitNames[Fit], "_tt") != nullptr; }

// The dump's bones, in dump_takes.py's order.
constexpr int Dumped[BoneCount] = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 15, 16, 17, 18, 11, 12, 13, 20, 21, 22};

// Bind rotations of hand against forearm and upper arm against clavicle, left and right in every fit.
[[maybe_unused]] constexpr FRot HandAtRest[2] = {{-0.10288, 0.42168, 0.00709, 0.90086}, {-0.10288, -0.42168, -0.00709, 0.90086}};
[[maybe_unused]] constexpr FRot UpperAtRest[2] = {{0.02088, 0.01197, 0.34147, 0.93959}, {0.02088, -0.01197, -0.34147, 0.93959}};

static FPose Take(int Fit, int Which, int Frame)
{
	FPose P;
	for (int I = 0; I < BoneCount; ++I)
	{
		const float* R = Takes[Fit][Which][Frame % TakeFrames][Dumped[I]];
		P[I] = {{R[0], R[1], R[2]}, FRot{R[3], R[4], R[5], R[6]}.Normal()};
	}
	return P;
}

// Mixes two takes as Unreal does, each bone against its parent, so the ends drift as they do there.
[[maybe_unused]] static FPose Blend(const FPose& A, const FPose& B, double T)
{
	FPose Out;
	const auto Local = [](const FPose& P, int I) -> FBone
	{
		const int Up = BoneParents[I];
		if (Up < 0)
		{
			return P[I];
		}
		const FRot Inv = P[Up].Rot.Inverse();
		return {Inv * (P[I].At - P[Up].At), Inv * P[I].Rot};
	};
	for (int I = 0; I < BoneCount; ++I)
	{
		const FBone X = Local(A, I), Y = Local(B, I);
		const FBone L{Lerp(X.At, Y.At, T), Mix(X.Rot, Y.Rot, T)};
		const int Up = BoneParents[I];
		Out[I] = Up < 0 ? L : FBone{Out[Up].At + Out[Up].Rot * L.At, (Out[Up].Rot * L.Rot).Normal()};
	}
	return Out;
}

static double AngleBetween(const FRot& A, const FRot& B)
{
	const FRot D = A.Inverse() * B;
	return 2.0 * std::atan2(Length({D.X, D.Y, D.Z}), std::abs(D.W)) / Rad;
}

static double Bent(const FPose& P, int Upper)
{
	return BendOf(Length(P[Upper + 1].At - P[Upper].At), Length(P[Upper + 2].At - P[Upper + 1].At),
	              Length(P[Upper + 2].At - P[Upper].At));
}

struct FWorst
{
	double Hand = 0.0, Knuckle = 0.0, Foot = 0.0, FootTurn = 0.0, Stretch = 0.0;
	double ElbowMin = 180.0, ElbowMax = 0.0, KneeMin = 180.0, KneeMax = 0.0;
	double Wrist = 0.0, HeadTurn = 0.0, Collar = 0.0, Saddle = 0.0;
};

[[maybe_unused]] static void Measure(FWorst& W, const FPose& Was, const FPose& P, const FContacts& On, double Steer)
{
	const FRot Bars = Steered(Steer);
	for (int S = 0; S < 2; ++S)
	{
		const int Upper = S ? UpperArmR : UpperArmL, Thigh = S ? ThighR : ThighL;
		const int Hand = Upper + 2, Foot = Thigh + 2;
		const FVec Goal = SteerPivot + Bars * (On.Hand[S].At - SteerPivot);
		W.Hand = std::max(W.Hand, Length(P[Hand].At - Goal));
		// The knuckles, 8 cm down the hand, are what hold the bar.
		const FVec Fore = Unit(Was[Hand].At - Was[Hand - 1].At, {1, 0, 0}) * 8.0;
		const FVec Tip = P[Hand].At + P[Hand].Rot * (On.Hand[S].Rot.Inverse() * Fore);
		W.Knuckle = std::max(W.Knuckle, Length(Tip - (Goal + Bars * Fore)));
		W.Foot = std::max(W.Foot, Length(P[Foot].At - On.Foot[S].At));
		W.FootTurn = std::max(W.FootTurn, AngleBetween(P[Foot].Rot, On.Foot[S].Rot));
		W.ElbowMin = std::min(W.ElbowMin, Bent(P, Upper));
		W.ElbowMax = std::max(W.ElbowMax, Bent(P, Upper));
		W.KneeMin = std::min(W.KneeMin, Bent(P, Thigh));
		W.KneeMax = std::max(W.KneeMax, Bent(P, Thigh));
		W.Wrist = std::max(W.Wrist, AngleBetween(P[Hand - 1].Rot.Inverse() * P[Hand].Rot,
		                                         Was[Hand - 1].Rot.Inverse() * Was[Hand].Rot));
		const int Collar = Upper - 1;
		W.Collar = std::max(W.Collar, AngleBetween(P[Spine3].Rot.Inverse() * P[Collar].Rot,
		                                           Was[Spine3].Rot.Inverse() * Was[Collar].Rot));
	}
	W.HeadTurn = std::max(W.HeadTurn, AngleBetween(P[Spine3].Rot.Inverse() * P[Head].Rot,
	                                               Was[Spine3].Rot.Inverse() * Was[Head].Rot));
	W.Saddle = std::max(W.Saddle, Length(P[Pelvis].At - Was[Pelvis].At));
	for (int I = 1; I < BoneCount; ++I)
	{
		W.Stretch = std::max(W.Stretch, std::abs(Length(P[I].At - P[BoneParents[I]].At) -
		                                         Length(Was[I].At - Was[BoneParents[I]].At)));
	}
}

// How far the higher shoulder is below the middle of the over-the-bars view, degrees. The camera is
// at CockpitCamera (-27, 0, 120) in the rider's frame and looks CockpitTilt, 5.5 degrees, down
// (RidePawn.cpp); standing moves and tips it. The frame's lower edge is about 22 degrees down.
[[maybe_unused]] static double ShouldersBelowView(const FPose& P, const FVec& Eye = {}, double Tip = 0.0)
{
	double Least = 180.0;
	for (int J : {UpperArmL, UpperArmR})
	{
		const FVec To = P[J].At - (FVec{-27.0, 0.0, 120.0} + Eye);
		Least = std::min(Least, std::atan2(-To.Z, To.X) / Rad - 5.5 - Tip);
	}
	return Least;
}
