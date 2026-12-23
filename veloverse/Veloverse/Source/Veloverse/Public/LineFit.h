// The line a bike rolls along: position and heading from one smooth curve. The route's points are
// 1 m apart and rounded to 1 cm. A curve straight through them shakes sideways a few millimetres
// at every point, and a heading smoothed apart from it doesn't follow, so the rear wheel slid
// sideways under the frame. Plain C++ with no engine types, tested by tests/line_fit_test.cpp.
#pragma once

#include <cmath>

namespace Veloverse
{
struct FLineFit
{
	double X = 0.0, Y = 0.0;   // the position
	double DX = 1.0, DY = 0.0; // the way it runs there, per point
};

// The line at T (0 to 1) past point I. PointAt(J, X, Y) gives point J, which may lie outside the
// route. Each point is first fitted with a quadratic over its four neighbours either side, which
// takes out the rounding and leaves bends in place, then a cubic B-spline joins them.
template <typename FPointAt>
FLineFit FitLine(const FPointAt& PointAt, int I, double T)
{
	constexpr int Reach = 4;
	constexpr double Share[Reach + 1] = {59.0 / 231.0, 54.0 / 231.0, 39.0 / 231.0, 14.0 / 231.0, -21.0 / 231.0};
	const double U = 1.0 - T;
	const double At[4] = {U * U * U / 6.0, (3.0 * T * T * T - 6.0 * T * T + 4.0) / 6.0,
	                      (-3.0 * T * T * T + 3.0 * T * T + 3.0 * T + 1.0) / 6.0, T * T * T / 6.0};
	const double Along[4] = {-U * U / 2.0, (3.0 * T * T - 4.0 * T) / 2.0, (-3.0 * T * T + 2.0 * T + 1.0) / 2.0,
	                         T * T / 2.0};
	FLineFit Fit;
	Fit.DX = 0.0;
	for (int K = 0; K < 4; ++K)
	{
		for (int J = -Reach; J <= Reach; ++J)
		{
			double X = 0.0, Y = 0.0;
			PointAt(I - 1 + K + J, X, Y);
			const double W = Share[J < 0 ? -J : J];
			Fit.X += At[K] * W * X;
			Fit.Y += At[K] * W * Y;
			Fit.DX += Along[K] * W * X;
			Fit.DY += Along[K] * W * Y;
		}
	}
	return Fit;
}
} // namespace Veloverse
