#pragma once

namespace Veloverse::InnerRoadGrass
{
// A fitted road or turn needs at least one segment. Never form First + Count
// until the generated range is known to fit in the point array.
constexpr bool ValidRange(int First, int Count, int NumPoints)
{
	return First >= 0 && Count >= 2 && First <= NumPoints && Count <= NumPoints - First;
}

// Inclusive ends: adjacent boxes share one sample, even for a short final bay.
constexpr int BayEnd(int Begin, int Last)
{
	return Last - Begin < 5 ? Last : Begin + 5;
}
}
