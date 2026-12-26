// The rider's movement in plain C++: vectors and turns, the skeleton's bones, the followers that ease
// signals, and what the ride tells the rider each frame. RiderMotion.h explains the frame and units.
#pragma once

#include <algorithm>
#include <cmath>
#include <cstdint>

namespace Veloverse::Rider
{
inline constexpr double Pi = 3.14159265358979323846;
inline constexpr double Rad = Pi / 180.0;

struct FVec
{
	double X = 0.0, Y = 0.0, Z = 0.0;
	FVec operator+(const FVec& B) const { return {X + B.X, Y + B.Y, Z + B.Z}; }
	FVec operator-(const FVec& B) const { return {X - B.X, Y - B.Y, Z - B.Z}; }
	FVec operator*(double S) const { return {X * S, Y * S, Z * S}; }
};

inline double Dot(const FVec& A, const FVec& B) { return A.X * B.X + A.Y * B.Y + A.Z * B.Z; }
inline FVec Cross(const FVec& A, const FVec& B)
{
	return {A.Y * B.Z - A.Z * B.Y, A.Z * B.X - A.X * B.Z, A.X * B.Y - A.Y * B.X};
}
inline double Length(const FVec& A) { return std::sqrt(Dot(A, A)); }
inline FVec Unit(const FVec& A, const FVec& Else)
{
	const double L = Length(A);
	return L > 1e-9 ? A * (1.0 / L) : Else;
}
inline FVec Lerp(const FVec& A, const FVec& B, double T) { return A + (B - A) * T; }

struct FRot
{
	double X = 0.0, Y = 0.0, Z = 0.0, W = 1.0;
	FRot operator*(const FRot& B) const // B first, then this
	{
		return {W * B.X + X * B.W + Y * B.Z - Z * B.Y, W * B.Y - X * B.Z + Y * B.W + Z * B.X,
		        W * B.Z + X * B.Y - Y * B.X + Z * B.W, W * B.W - X * B.X - Y * B.Y - Z * B.Z};
	}
	FRot Inverse() const { return {-X, -Y, -Z, W}; }
	FVec operator*(const FVec& V) const
	{
		const FVec Q{X, Y, Z};
		const FVec T = Cross(Q, V) * 2.0;
		return V + T * W + Cross(Q, T);
	}
	FRot Normal() const
	{
		const double L = std::sqrt(X * X + Y * Y + Z * Z + W * W);
		return L > 1e-12 ? FRot{X / L, Y / L, Z / L, W / L} : FRot{};
	}
};

inline FRot About(const FVec& UnitAxis, double Radians)
{
	const double S = std::sin(Radians * 0.5);
	return {UnitAxis.X * S, UnitAxis.Y * S, UnitAxis.Z * S, std::cos(Radians * 0.5)};
}
inline FRot Mix(const FRot& A, const FRot& B, double T)
{
	const double Sign = A.X * B.X + A.Y * B.Y + A.Z * B.Z + A.W * B.W < 0.0 ? -T : T;
	const double Keep = 1.0 - T;
	return FRot{A.X * Keep + B.X * Sign, A.Y * Keep + B.Y * Sign, A.Z * Keep + B.Z * Sign,
	            A.W * Keep + B.W * Sign}.Normal();
}
// The shortest turn from one unit direction to another.
inline FRot Between(const FVec& From, const FVec& To)
{
	const FVec C = Cross(From, To);
	return FRot{C.X, C.Y, C.Z, 1.0 + Dot(From, To)}.Normal();
}

// A small turn of the body: right shoulder down, chest forward, facing right.
struct FTurn
{
	double Roll = 0.0, Pitch = 0.0, Yaw = 0.0;
	FTurn operator+(const FTurn& B) const { return {Roll + B.Roll, Pitch + B.Pitch, Yaw + B.Yaw}; }
	FTurn operator*(double S) const { return {Roll * S, Pitch * S, Yaw * S}; }
	FRot Rot() const
	{
		const FVec V{-Roll * Rad, Pitch * Rad, Yaw * Rad};
		const double Angle = Length(V);
		return Angle > 1e-12 ? About(V * (1.0 / Angle), Angle) : FRot{};
	}
};

// The bones the layer moves, parents first. Fingers and toes follow the hand and the foot.
enum EBone : int
{
	Pelvis, Spine1, Spine2, Spine3, Neck, Head,
	ClavicleL, UpperArmL, LowerArmL, HandL,
	ClavicleR, UpperArmR, LowerArmR, HandR,
	ThighL, CalfL, FootL,
	ThighR, CalfR, FootR,
	BoneCount
};
inline constexpr const char* BoneNames[BoneCount] = {
	"pelvis", "spine_01", "spine_02", "spine_03", "neck_01", "head",
	"clavicle_l", "upperarm_l", "lowerarm_l", "hand_l",
	"clavicle_r", "upperarm_r", "lowerarm_r", "hand_r",
	"thigh_l", "calf_l", "foot_l",
	"thigh_r", "calf_r", "foot_r",
};
inline constexpr int BoneParents[BoneCount] = {
	-1, Pelvis, Spine1, Spine2, Spine3, Neck,
	Spine3, ClavicleL, UpperArmL, LowerArmL,
	Spine3, ClavicleR, UpperArmR, LowerArmR,
	Pelvis, ThighL, CalfL,
	Pelvis, ThighR, CalfR,
};

struct FBone
{
	FVec At;
	FRot Rot;
};
struct FPose
{
	FBone Bones[BoneCount];
	FBone& operator[](int I) { return Bones[I]; }
	const FBone& operator[](int I) const { return Bones[I]; }
};

// Where the hands and feet belong, left then right, with the bars straight. Mixed from the two
// takes' own hands and feet: blending a chain of joints instead lets them drift some millimetres.
struct FContacts
{
	FBone Hand[2], Foot[2];
};
inline FContacts ContactsOf(const FPose& P) { return {{P[HandL], P[HandR]}, {P[FootL], P[FootR]}}; }
inline FContacts Mix(const FContacts& A, const FContacts& B, double T)
{
	FContacts Out;
	for (int S = 0; S < 2; ++S)
	{
		Out.Hand[S] = {Lerp(A.Hand[S].At, B.Hand[S].At, T), Mix(A.Hand[S].Rot, B.Hand[S].Rot, T)};
		Out.Foot[S] = {Lerp(A.Foot[S].At, B.Foot[S].At, T), Mix(A.Foot[S].Rot, B.Foot[S].Rot, T)};
	}
	return Out;
}

// The head tube the bars turn about (RidePawn.cpp's HeadTube and SteerAxis).
inline constexpr FVec SteerPivot{41.193, 0.0, 76.228};
inline FRot Steered(double Degrees) { return About(Unit({-0.2924, 0.0, 0.9563}, {0.0, 0.0, 1.0}), Degrees * Rad); }

// ---- The ride's signals, eased ----

// A critically damped follower: no jump in speed when the target steps, no overshoot. The step is
// exact, so the result doesn't depend on the frame rate.
inline double SmoothStep(double T)
{
	T = std::clamp(T, 0.0, 1.0);
	return T * T * (3.0 - 2.0 * T);
}

struct FFollow
{
	double X = 0.0, V = 0.0;
	void Step(double To, double Rate, double Dt)
	{
		const double Off = X - To, C = V + Rate * Off, E = std::exp(-Rate * Dt);
		X = To + (Off + C * Dt) * E;
		V = (V - Rate * C * Dt) * E;
	}
};

// Smooth noise in about -1..1 with one new random value a unit of T, so it never repeats.
inline double Noise(double T, std::uint32_t Channel, std::uint32_t Seed)
{
	const double Cell = std::floor(T), F = T - Cell;
	const auto At = [Channel, Seed](std::int64_t I)
	{
		std::uint64_t H = static_cast<std::uint64_t>(I) * 0x9E3779B97F4A7C15ull ^
		                  (static_cast<std::uint64_t>(Seed) << 32 | Channel) * 0xD6E8FEB86659FD93ull;
		H = (H ^ (H >> 30)) * 0xBF58476D1CE4E5B9ull;
		H = (H ^ (H >> 27)) * 0x94D049BB133111EBull;
		return static_cast<double>((H ^ (H >> 31)) >> 11) * (2.0 / 9007199254740992.0) - 1.0;
	};
	const double Ease = F * F * F * (F * (F * 6.0 - 15.0) + 10.0);
	const std::int64_t I = static_cast<std::int64_t>(Cell);
	return At(I) * (1.0 - Ease) + At(I + 1) * Ease;
}

// Four equal lags in a row: a move that starts and ends with no jump in speed or acceleration, even
// turned back half way. Seconds is about how long it takes, end to end.
struct FMove
{
	FFollow First, Second;
	void Step(double To, double Seconds, double Dt)
	{
		// Second follows First's path within the step, not its end, or the result would hang on the
		// frame rate: short steps keep the difference under a hundredth.
		const double Rate = 8.0 / std::max(Seconds, 0.1);
		const int Parts = std::max(1, int(std::ceil(Dt * 240.0 - 1e-6)));
		for (int I = 0; I < Parts; ++I)
		{
			const double Before = First.X;
			First.Step(To, Rate, Dt / Parts);
			Second.Step(0.5 * (Before + First.X), Rate, Dt / Parts);
		}
	}
	double At() const { return std::clamp(Second.X, 0.0, 1.0); }
};

// What the ride is doing this frame.
struct FInput
{
	double Dt = 0.0;       // s; 0 holds everything (paused)
	double Scale = 0.0;    // the Motion setting: 0 Off, 1 Medium
	double Crank = 0.0;    // radians, 0 with the right pedal ahead
	double Cadence = 0.0;  // rpm, 0 coasting
	double Effort = 0.0;   // 0 easy .. 2 hard
	double Speed = 0.0;    // m/s
	double CurveSoon = 0.0; // the road's bend LeanLead s ahead, radians a metre, right positive
	double CurveExit = 0.0; // and further on, where the rider looks
	double BikeRoll = 0.0; // degrees the bike leans, all told
	double Rough = 0.0;    // the road under the tyres, 0 smooth .. 1 dirt at speed
	double Rock = 0.0;     // the part of BikeRoll that is the pedals rocking the bike, degrees
	double Power = 0.0;    // measured, as a share of FTP
	double Target = -1.0;  // what an ERG workout step asks for, as a share of FTP; below 0, no step
	double Grade = 0.0;    // the road's slope, 0.08 for 8%
	bool bAero = false;    // hands on aero extensions, so they go to the base bar before standing
	int Hold = 0;          // captures: 1 stands and -1 sits, whatever the ride is doing
	bool bBottle = true;   // there is a bottle to drink from
	bool bGlance = false;  // the rider may glance over the shoulder by itself (Motion High)
	int Ask = 0;           // captures: 1 + an FMoments::EKind to start now, -1 to break it off
	bool bAskLeft = false; // and whether on the left
};
} // namespace Veloverse::Rider
