// Switch point and corridor geometry for combining the top-centre ride numbers into the top-right
// panel on small screens, narrow windows, or with a large HUD scale. Plain C++ with no engine types
// so tests/hud_layout_test.cpp checks it without Unreal.
#pragma once

#include <algorithm>

namespace Veloverse
{
struct FHudCorridor
{
	float Scale = 1.f;         // screen pixels per HUD canvas unit
	float CanvasW = 0.f;       // viewport width in HUD canvas units
	float CanvasH = 0.f;       // viewport height in HUD canvas units
	float LeftEnd = 0.f;       // left edge of the corridor between the top panels
	float RightStart = 0.f;    // right edge of the corridor between the top panels
	float CorridorUnits = 0.f; // free width between top-left and top-right panels (canvas units)
	float CorridorPx = 0.f;    // free width between top-left and top-right panels (screen pixels)
};

namespace HudLayout
{
constexpr float Edge = 20.f;
constexpr float Gap = 18.f;
constexpr float LeftPanelW = 220.f;
constexpr float RightPanelW = 220.f;
constexpr float WorkoutLeftW = 236.f;
constexpr float WorkoutRightMaxW = 370.f;
constexpr float WorkoutRightShare = 0.29f;

constexpr float RefHeight = 720.f;
constexpr float BaseMul = 0.9f;
constexpr float MinHudMul = 0.7f;
constexpr float MaxHudMul = 1.25f;

// Enter/exit thresholds for combining the top-centre stats into the top-right panel.
// Two continuous measures of the actual free space after HudScale is applied (no resolution list):
// - CorridorUnits catches narrow aspect ratios and large HUD scales on medium/large screens
//   (e.g. 1920x1080 at 120-125% HUD scale or 4:3 windows).
// - CorridorPx catches physically small screens (e.g. Steam Deck 1280x800 and 1280x720 at 100%).
// Separate enter/exit values form a hysteresis band so resizing across the boundary never flickers.
constexpr float CombineEnterUnits = 696.f;
constexpr float CombineExitUnits = 736.f;
constexpr float CombineEnterPx = 850.f;
constexpr float CombineExitPx = 910.f;
} // namespace HudLayout

inline float HudScaleFactor(float LocalH, float HudScalePct)
{
	const float HudMul = std::clamp(HudScalePct / 100.f, HudLayout::MinHudMul, HudLayout::MaxHudMul) * HudLayout::BaseMul;
	return (LocalH / HudLayout::RefHeight) * HudMul;
}

inline FHudCorridor MeasureHudCorridor(float LocalW, float LocalH, float HudScalePct, bool bWorkout)
{
	FHudCorridor C;
	if (LocalW <= 0.f || LocalH <= 0.f)
	{
		return C;
	}
	C.Scale = HudScaleFactor(LocalH, HudScalePct);
	C.CanvasW = LocalW / C.Scale;
	C.CanvasH = LocalH / C.Scale;
	const float LeftW = bWorkout ? HudLayout::WorkoutLeftW : HudLayout::LeftPanelW;
	const float RightW = bWorkout ? std::min(HudLayout::WorkoutRightMaxW, C.CanvasW * HudLayout::WorkoutRightShare)
	                              : HudLayout::RightPanelW;
	C.LeftEnd = HudLayout::Edge + LeftW + HudLayout::Gap;
	C.RightStart = C.CanvasW - HudLayout::Edge - RightW - HudLayout::Gap;
	C.CorridorUnits = std::max(0.f, C.RightStart - C.LeftEnd);
	C.CorridorPx = C.CorridorUnits * C.Scale;
	return C;
}

inline bool ShouldCombineRideStats(float LocalW, float LocalH, float HudScalePct, bool bWorkout, bool bWasCombined)
{
	if (LocalW <= 0.f || LocalH <= 0.f)
	{
		return false;
	}
	const FHudCorridor C = MeasureHudCorridor(LocalW, LocalH, HudScalePct, bWorkout);
	const float LimitUnits = bWasCombined ? HudLayout::CombineExitUnits : HudLayout::CombineEnterUnits;
	const float LimitPx = bWasCombined ? HudLayout::CombineExitPx : HudLayout::CombineEnterPx;
	return C.CorridorUnits < LimitUnits || C.CorridorPx < LimitPx;
}
} // namespace Veloverse
