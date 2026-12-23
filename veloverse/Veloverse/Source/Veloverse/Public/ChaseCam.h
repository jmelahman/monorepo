// Where the camera behind the bike goes with speed and on a descent. Plain C++ with no engine
// types, tested by tests/chase_cam_test.cpp; RidePawn.cpp eases these in and places the camera.
#pragma once

#include <algorithm>
#include <cmath>

namespace Veloverse
{
namespace Chase
{
inline constexpr double Radians = 3.14159265358979323846 / 180.0;

inline double Ramp(double X, double From, double To)
{
	return std::clamp((X - From) / (To - From), 0.0, 1.0);
}

// At Motion Medium. With speed the camera drops back and the view widens: a little from 14 to
// 58 km/h, then clearly more from 35 to 70 (the user, 22 Dec: it "doesn't zoom out enough").
struct FSpeed
{
	double Pull = 0.0;  // cm further back
	double Widen = 0.0; // degrees of field of view
};

inline FSpeed WithSpeed(double Speed)
{
	const double Early = Ramp(Speed, 4.0, 16.0);
	const double Late = Ramp(Speed * 3.6, 35.0, 70.0);
	const double Fast = Late * Late * (3.0 - 2.0 * Late);
	return {160.0 * Early + 220.0 * Fast, 3.5 * Early + 7.0 * Fast};
}

// On a descent the road behind the bike is higher, so a camera at a fixed height over the bike
// comes down on it: at -12% and 70 km/h it was 1.33 m over the road, below the rider's helmet, and
// the road ahead never showed over the rider. This keeps its height over the road, adds some, and
// looks further down the hill. Dip is how far the road tips down, in degrees (0 on a climb).
struct FDescent
{
	double Tilt = 0.0; // degrees further down
	double Pull = 0.0; // cm further back, so the wheels stay in the frame under a higher camera
	double Lift = 0.0; // cm up
};

inline constexpr double TiltShare = 0.29;  // of the dip, on top of what the look already follows
inline constexpr double FollowShare = 0.5; // of the dip the look follows then, all told

// Back is how far the camera is behind its aim, this pull aside.
inline FDescent OnDescent(double Dip, double Speed, double Back)
{
	Dip = std::max(Dip, 0.0);
	const double Steep = Ramp(Dip, 1.0, 5.0);
	FDescent D;
	D.Tilt = TiltShare * Dip;
	D.Pull = 110.0 * Steep;
	D.Lift = (Back + D.Pull) * (std::tan(Dip * Radians) - std::sin(FollowShare * Dip * Radians)) +
	         50.0 * Steep * Ramp(Speed, 4.0, 16.0);
	return D;
}

inline constexpr double Clear = 110.0;    // cm the camera keeps over the ground under it, eased
inline constexpr double ClearLeast = 45.0; // and at once
} // namespace Chase
} // namespace Veloverse
