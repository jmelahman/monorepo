// Which sky a ride is under. Engine-free, so tests/ride_sky_test.cpp covers it.
#pragma once

namespace Veloverse
{

// Whether an automated ride keeps the level's own light: only when it asked for neither a time of
// day nor a weather (0 is neither). Either one alone is enough.
inline bool KeepsLevelSky(bool bAutomated, int TimeOfDay, int Weather)
{
	return bAutomated && TimeOfDay == 0 && Weather == 0;
}

} // namespace Veloverse
