// What riding earns: levels open bikes. Every kit colourway, the starter bike, both rider bodies
// and every HUD colour (Progress.h) are open from the start, and none of it touches a ride's speed.
// Plain C++, tested in tests/ride_rewards_test.cpp. (The rider's own goal is RideGoal.h.)
#pragma once

#include "Progress.h"

#include <algorithm>
#include <cstring>
#include <vector>

namespace Veloverse
{
// ---- The rewards: bikes and kit colourways -------------------------------------------------

// A bike (RiderShapes.h's Bikes carry the same Key, so this table is the one source of the
// levels) or a kit colourway. A bike opens at its rider level; every kit is level 1, open from
// the start.
struct FReward
{
	const char* Key;     // the profile's "bike" key, or a kit's
	const char* Name;    // what the Kit page and the ride summary call it
	bool bBike;          // true: a bike shape (RiderShapes.h); false: a kit
	int Level;           // the rider level (Progress.h) that opens it
	unsigned Colours[6]; // a kit's sRGB (0xRRGGBB): jersey, accent, shorts, socks, helmet, shoes
};

// An ordinary ride earns 200-400 XP (the real rides behind the numbers: 204, 279, 386, 352 and
// 360 for 9-15 km; 723, 746 and 720 for the big 29-36 km days), so level 2's 500 XP is one big
// ride or two ordinary ones: Road Coral arrives within the first ride or two (the user, 21 Dec),
// and the rest spread over the early levels — 3 at four ordinary rides, 5 at nine, 7 at fifteen,
// 10 at twenty-seven, 13 at forty-two, 16 at sixty.
inline const std::vector<FReward>& Rewards()
{
	static const std::vector<FReward> All = {
		// Bikes, in RiderShapes.h's order. Road Midnight is the one bike an older build had, and
		// it stays open: a profile from before this change rode nothing else.
		{"road_midnight", "Road Midnight", true, 1, {0, 0, 0, 0, 0, 0}},
		{"road_coral", "Road Coral", true, 2, {0, 0, 0, 0, 0, 0}},
		{"endurance_jade", "Endurance Jade", true, 3, {0, 0, 0, 0, 0, 0}},
		{"gravel_ochre", "Gravel Ochre", true, 5, {0, 0, 0, 0, 0, 0}},
		{"endurance_pearl", "Endurance Pearl", true, 7, {0, 0, 0, 0, 0, 0}},
		{"gravel_sage", "Gravel Sage", true, 10, {0, 0, 0, 0, 0, 0}},
		{"tt_ion", "TT Ion", true, 13, {0, 0, 0, 0, 0, 0}},
		{"tt_orchid", "TT Orchid", true, 16, {0, 0, 0, 0, 0, 0}},
		// Kits. The Kit page applies a kit's Colours by appending each to its part's swatches
		// (RiderKit.h), so a saved swatch pick keeps its index: keep this order.
		{"tide", "Tide", false, 1, {0x0E7490, 0xF8FAFC, 0x1E293B, 0xF8FAFC, 0xF8FAFC, 0x0E7490}},
		{"meadow", "Meadow", false, 1, {0x4D7C0F, 0xD9F99D, 0x1F2937, 0xECFCCB, 0x4D7C0F, 0x1F2937}},
		{"dusk", "Dusk", false, 1, {0x5B21B6, 0xF97316, 0x111827, 0x111827, 0x111827, 0xF97316}},
		{"coast", "Coast", false, 1, {0x38BDF8, 0xFEF3C7, 0x0C4A6E, 0xFFFFFF, 0xFFFFFF, 0x38BDF8}},
		{"polka", "Polka", false, 1, {0xF9FAFB, 0xDC2626, 0xFFFFFF, 0xF9FAFB, 0xF9FAFB, 0xDC2626}},
		{"summit", "Summit", false, 1, {0xDC2626, 0xFFFFFF, 0x111827, 0xFFFFFF, 0xDC2626, 0x111827}},
		{"crit", "Crit", false, 1, {0x111827, 0xFACC15, 0x111827, 0xFACC15, 0x111827, 0xFACC15}},
	};
	return All;
}

// The reward a key names, or null when the key isn't one: a pick from an older build, or a key
// that arrives later. Both stay usable — nothing outside this table is ever held back.
inline const FReward* RewardOf(const char* Key)
{
	if (Key == nullptr)
	{
		return nullptr;
	}
	for (const FReward& R : Rewards())
	{
		if (std::strcmp(R.Key, Key) == 0)
		{
			return &R;
		}
	}
	return nullptr;
}

// What a rider can use now: whatever their level has reached. Kits are all level 1; both bodies
// are RiderShapes.h's and always open there.
inline bool IsUnlocked(const FReward& Reward, long long Xp)
{
	return LevelFor(Xp).Level >= Reward.Level;
}

// The bikes a ride opened: those whose level the ride's XP reached (one open before is not
// announced again). In Rewards()' order, so the first is the one the summary's "Try it on"
// reaches for.
inline std::vector<const FReward*> NewlyUnlocked(long long XpBefore, long long XpAfter)
{
	std::vector<const FReward*> Out;
	const int From = LevelFor(XpBefore).Level, To = LevelFor(XpAfter).Level;
	for (const FReward& R : Rewards())
	{
		if (R.Level > From && R.Level <= To)
		{
			Out.push_back(&R);
		}
	}
	return Out;
}
} // namespace Veloverse
