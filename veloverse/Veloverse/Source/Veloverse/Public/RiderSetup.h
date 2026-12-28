// The first-run power suggestion and the rider's explicit override, independent of UI and saving.
#pragma once

#include <algorithm>
#include <cmath>

namespace Veloverse
{
// A conservative 2.2 W/kg, rounded to the slider's 5 W steps.
inline float SuggestedFtp(float WeightKg)
{
	return std::clamp(std::round(2.2f * WeightKg / 5.f) * 5.f, 160.f, 200.f);
}

// Older unfinished profiles only stored the number, not whether the rider chose it.
inline bool RestoreFtpChoice(float WeightKg, float Ftp, bool bFtpChosen)
{
	return bFtpChosen || Ftp != SuggestedFtp(WeightKg);
}

inline void ChooseFtp(float ChosenFtp, float& Ftp, bool& bFtpChosen)
{
	Ftp = ChosenFtp;
	bFtpChosen = true;
}

inline float FtpAfterWeightChange(float NewWeightKg, float Ftp, bool bFtpChosen, bool bSetUp)
{
	return bSetUp || bFtpChosen ? Ftp : SuggestedFtp(NewWeightKg);
}
} // namespace Veloverse
