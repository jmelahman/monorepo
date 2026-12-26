// The power panel: the big power number (live or 3 s) across its width with its zone top right, then the
// rider's four stats (PanelStats.h), each right of its icon. The bike computer shows the same choices. The ride's HUD paints it, and so do the
// pause page, as it rides, and the settings page, where the power or a stat can be clicked to change it.
#pragma once

#include "PanelStats.h"
#include "SlatePainter.h"

class ARidePawn;

namespace VeloversePanel
{
// Where the panel is on the HUD, in its canvas units. A workout has its own panel in the corner,
// with the four stats in a second one under it.
struct FPlace
{
	float X = 20.f, Y = 20.f, Wide = 220.f, Height = 0.f;
	float GridY = 0.f; // the top of the stats
	bool bWorkout = false;
};
FPlace Place(const ARidePawn& Pawn);
// How tall a workout's own panel is (RideOverlay.cpp), and once it's done.
constexpr float WorkoutTall = 224.f, WorkoutDoneTall = 96.f;
// The panel at its usual size, as the settings preview it.
FPlace Normal(float X, float Y);

// A stat as it's shown: its label and its icon's tag on this road, and its number and unit, a dash
// without a value.
struct FShownStat
{
	FString Label, Tag, Number, Unit;
};
FShownStat Show(const ARidePawn& Pawn, Veloverse::EPanelStat Stat, const Veloverse::FPanelLive& Live);

// A stat's icon filling a Size square at X, Y, drawn as shapes so it's sharp at any scale.
void PaintIcon(const VeloversePaint::FPainter& P, Veloverse::EPanelIcon Icon, float X, float Y, float Size,
               const FLinearColor& Tint);

// A stat in one row from X, its middle at MidY: the icon with its tag under it, then the number and
// unit, made smaller if they'd pass Wide. Numbers start at the same place whatever the icon or tag.
void PaintRow(const VeloversePaint::FPainter& P, Veloverse::EPanelIcon Icon, const FString& Tag, const FString& Number,
              const FString& Unit, float X, float MidY, float Wide, float NumberPx, float UnitPx,
              const FLinearColor& MarkColour, const FLinearColor& NumberColour);

// The big number from X on the baseline Line, one size for any digits, with the W straight
// after it and the tag over the W. The zone's badge (none below 0) ends at Right, clear of both under four digits.
void PaintBigPower(const VeloversePaint::FPainter& P, float X, float Right, float Line, const FString& Number,
                   int32 Zone, const TCHAR* Tag = nullptr);

// The big number's area, which switches it when clicked in the settings preview.
FBox2f BigNumber(const FPlace& At);

// Slot I's cell.
FBox2f Cell(const FPlace& At, int32 Slot);

// Watts: the power as shown (the HUD eases it). Editing shows every slot, so each can be clicked.
void Paint(const VeloversePaint::FPainter& P, const FPlace& At, const ARidePawn& Pawn, float Watts,
           bool bEditing = false);
} // namespace VeloversePanel
