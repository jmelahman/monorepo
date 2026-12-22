// The power panel: the big live power, W/kg and zone, then the rider's four stats (PanelStats.h).
// The ride's HUD paints it, and so do the pause and settings pages, where a stat can be clicked to
// change it.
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
// The panel at its usual size, as the settings preview it.
FPlace Normal(float X, float Y);

// Slot I's cell.
FBox2f Cell(const FPlace& At, int32 Slot);

// Watts: the power as shown (the HUD eases it). Editing shows every slot, so each can be clicked.
void Paint(const VeloversePaint::FPainter& P, const FPlace& At, const ARidePawn& Pawn, float Watts,
           bool bEditing = false);
} // namespace VeloversePanel
