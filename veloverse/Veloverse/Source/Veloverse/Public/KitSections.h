// The Kit page is one long list, a section a part: which section its sidebar marks, when the
// preview changes its view, and how a click scrolls there. Plain C++ with no engine types, tested
// by tests/kit_sections_test.cpp; RideMenuKit.cpp draws it.
#pragma once

#include <algorithm>
#include <cmath>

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
} // namespace Veloverse::KitSections
