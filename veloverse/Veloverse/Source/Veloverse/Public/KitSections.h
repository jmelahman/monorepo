// The Kit page is one long list, a section a part: which section its sidebar marks, when the
// preview changes its view, and how a click scrolls there. Plain C++ with no engine types, tested
// by tests/kit_sections_test.cpp; RideMenuKit.cpp draws it.
#pragma once

#include <algorithm>
#include <cmath>
#include <vector>

namespace Veloverse::KitSections
{
// Distances are frame units down the list; a section's top is where its heading starts.

// A section is being looked at once its top is this near the top of the list. Less than the
// shortest section is tall, so that a section scrolled to its heading is the one marked.
inline constexpr float Lead = 160.f;
// How long the marked section holds still before the preview turns to it, in seconds.
inline constexpr float Settle = 0.25f;

// The last section whose top has reached the lead line. Tops ascend; the first is 0.
inline int Marked(const float* Tops, int Count, float Scroll)
{
	int At = 0;
	for (int I = 1; I < Count; ++I)
	{
		if (Tops[I] - Scroll <= Lead)
		{
			At = I;
		}
	}
	return At;
}

// The room left under the last section, so that even a short one scrolls up to its heading.
inline float EndSpace(float ViewHeight, float LastHeight)
{
	return std::max(0.f, ViewHeight - LastHeight);
}

// One frame of a smooth scroll from Scroll towards To: quick to start, gentle to arrive, and
// exactly To once it is within a unit.
inline float Approach(float Scroll, float To, float Dt)
{
	const float Next = Scroll + (To - Scroll) * (1.f - std::exp(-Dt / 0.1f));
	return std::abs(To - Next) < 1.f ? To : Next;
}

// The section the preview shows: the marked one, once it has stayed marked for a while, and never
// while a click is still scrolling to its section.
struct FSettled
{
	int Shown = 0, Wanted = 0;
	float For = 0.f;

	int Tick(int Mark, bool bJumping, float Dt)
	{
		For = Mark == Wanted ? For + Dt : 0.f;
		Wanted = Mark;
		if (!bJumping && For >= Settle)
		{
			Shown = Wanted;
		}
		return Shown;
	}
};

// The first of the tiles 0..At that looks the same as tile At (Same(J, At): colour and name), which
// is the one drawn for it; At itself when nothing before it does.
template <typename FSame>
int DrawnAs(int At, FSame Same)
{
	for (int J = 0; J < At; ++J)
	{
		if (Same(J, At))
		{
			return J;
		}
	}
	return At;
}

// Linear RGB triple in [0, 1] used for engine-free swatch colour comparison.
struct FLinearRgb
{
	float R = 0.f, G = 0.f, B = 0.f;
};

// Maximum CIEDE2000 distance at which a reward kit swatch is treated as a duplicate of a base
// palette swatch or an earlier kept kit swatch. Chosen from the actual palette gap across all 6
// kit parts: duplicates lie in [0.00, 9.83], while the closest distinct kit colours start at 11.13.
inline constexpr float SwatchMatchDeltaE = 10.f;

// CIEDE2000 perceptual colour difference between two linear sRGB colours (D65 white point).
inline float DeltaE2000(FLinearRgb A, FLinearRgb B)
{
	auto ToLab = [](FLinearRgb C, double& L, double& OutA, double& OutB)
	{
		const double R = std::clamp(static_cast<double>(C.R), 0.0, 1.0);
		const double G = std::clamp(static_cast<double>(C.G), 0.0, 1.0);
		const double Bl = std::clamp(static_cast<double>(C.B), 0.0, 1.0);
		const double X = (R * 0.4124564 + G * 0.3575761 + Bl * 0.1804375) / 0.95047;
		const double Y = (R * 0.2126729 + G * 0.7151522 + Bl * 0.0721750);
		const double Z = (R * 0.0193339 + G * 0.1191920 + Bl * 0.9503041) / 1.08883;
		auto F = [](double T) { return T > 0.008856 ? std::cbrt(T) : 7.787 * T + 16.0 / 116.0; };
		const double Fx = F(X), Fy = F(Y), Fz = F(Z);
		L = 116.0 * Fy - 16.0;
		OutA = 500.0 * (Fx - Fy);
		OutB = 200.0 * (Fy - Fz);
	};
	constexpr double Rad = 3.14159265358979323846 / 180.0;
	constexpr double Deg = 180.0 / 3.14159265358979323846;
	constexpr double Pow25_7 = 6103515625.0; // 25^7
	double L1 = 0.0, A1 = 0.0, B1 = 0.0, L2 = 0.0, A2 = 0.0, B2 = 0.0;
	ToLab(A, L1, A1, B1);
	ToLab(B, L2, A2, B2);
	const double C1 = std::hypot(A1, B1), C2 = std::hypot(A2, B2);
	const double CBar = 0.5 * (C1 + C2);
	const double CBar7 = std::pow(CBar, 7.0);
	const double G = 0.5 * (1.0 - std::sqrt(CBar7 / (CBar7 + Pow25_7)));
	const double A1p = (1.0 + G) * A1, A2p = (1.0 + G) * A2;
	const double C1p = std::hypot(A1p, B1), C2p = std::hypot(A2p, B2);
	auto Hue = [](double Ap, double Bp)
	{
		if (Ap == 0.0 && Bp == 0.0)
		{
			return 0.0;
		}
		const double H = std::atan2(Bp, Ap) * Deg;
		return H < 0.0 ? H + 360.0 : H;
	};
	const double H1p = Hue(A1p, B1), H2p = Hue(A2p, B2);
	const double DLp = L2 - L1;
	const double DCp = C2p - C1p;
	double Dhp = 0.0;
	if (C1p * C2p != 0.0)
	{
		if (std::abs(H2p - H1p) <= 180.0)
		{
			Dhp = H2p - H1p;
		}
		else if (H2p - H1p > 180.0)
		{
			Dhp = H2p - H1p - 360.0;
		}
		else
		{
			Dhp = H2p - H1p + 360.0;
		}
	}
	const double DHp = 2.0 * std::sqrt(C1p * C2p) * std::sin(0.5 * Dhp * Rad);
	const double LpBar = 0.5 * (L1 + L2);
	const double CpBar = 0.5 * (C1p + C2p);
	double HpBar = H1p + H2p;
	if (C1p * C2p != 0.0)
	{
		if (std::abs(H1p - H2p) <= 180.0)
		{
			HpBar = 0.5 * (H1p + H2p);
		}
		else if (H1p + H2p < 360.0)
		{
			HpBar = 0.5 * (H1p + H2p + 360.0);
		}
		else
		{
			HpBar = 0.5 * (H1p + H2p - 360.0);
		}
	}
	const double T = 1.0 - 0.17 * std::cos((HpBar - 30.0) * Rad) + 0.24 * std::cos(2.0 * HpBar * Rad) +
	                 0.32 * std::cos((3.0 * HpBar + 6.0) * Rad) - 0.20 * std::cos((4.0 * HpBar - 63.0) * Rad);
	const double DTheta = 30.0 * std::exp(-std::pow((HpBar - 275.0) / 25.0, 2.0));
	const double CpBar7 = std::pow(CpBar, 7.0);
	const double Rc = 2.0 * std::sqrt(CpBar7 / (CpBar7 + Pow25_7));
	const double Lp50 = LpBar - 50.0;
	const double Sl = 1.0 + (0.015 * Lp50 * Lp50) / std::sqrt(20.0 + Lp50 * Lp50);
	const double Sc = 1.0 + 0.045 * CpBar;
	const double Sh = 1.0 + 0.015 * CpBar * T;
	const double Rt = -std::sin(2.0 * DTheta * Rad) * Rc;
	const double TermL = DLp / Sl, TermC = DCp / Sc, TermH = DHp / Sh;
	return static_cast<float>(std::sqrt(TermL * TermL + TermC * TermC + TermH * TermH + Rt * TermC * TermH));
}

// The canonical index for swatch At in a part whose base palette occupies [0, BaseCount) and whose
// appended reward kit swatches occupy [BaseCount, TotalCount). Base swatches stay canonical and are
// never collapsed against each other. Each kit swatch maps to the closest base swatch within
// Threshold; failing that, to the closest earlier kept kit swatch within Threshold (avoiding
// transitive chaining); failing that, it is kept as canonical itself.
template <typename FColour>
int CanonicalSwatch(int At, int BaseCount, int TotalCount, FColour Colour, float Threshold = SwatchMatchDeltaE)
{
	if (At < 0 || At >= TotalCount || At < BaseCount)
	{
		return At;
	}
	auto MatchBase = [&](int Idx) -> int
	{
		const FLinearRgb Target = Colour(Idx);
		int Best = -1;
		float BestDist = Threshold;
		for (int J = 0; J < BaseCount; ++J)
		{
			const float D = DeltaE2000(Colour(J), Target);
			if (D <= BestDist)
			{
				BestDist = D;
				Best = J;
			}
		}
		return Best;
	};
	std::vector<int> KeptKits;
	for (int K = BaseCount; K <= At; ++K)
	{
		const int Base = MatchBase(K);
		if (Base >= 0)
		{
			if (K == At)
			{
				return Base;
			}
			continue;
		}
		const FLinearRgb Target = Colour(K);
		int Best = -1;
		float BestDist = Threshold;
		for (const int Kept : KeptKits)
		{
			const float D = DeltaE2000(Colour(Kept), Target);
			if (D <= BestDist)
			{
				BestDist = D;
				Best = Kept;
			}
		}
		if (Best >= 0)
		{
			if (K == At)
			{
				return Best;
			}
			continue;
		}
		KeptKits.push_back(K);
		if (K == At)
		{
			return K;
		}
	}
	return At;
}
} // namespace Veloverse::KitSections
