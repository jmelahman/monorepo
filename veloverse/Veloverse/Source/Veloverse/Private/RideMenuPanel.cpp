// The power panel in the menus (PowerPanel.h): Settings > Power panel with its chooser, and the
// panel as it rides over the pause page.
#include "RideMenu.h"

#include "PowerPanel.h"
#include "RideMenuStyle.h"
#include "RidePawn.h"

using namespace VeloverseMenu;

namespace
{
const TCHAR* const PanelSlotNames[Veloverse::PanelSlotCount] = {TEXT("Top left"), TEXT("Top right"),
                                                                TEXT("Bottom left"), TEXT("Bottom right")};

FString PanelStatTitle(Veloverse::EPanelStat Stat)
{
	return UTF8_TO_TCHAR(Veloverse::PanelStatNames[static_cast<int32>(Stat)].Name);
}

// The panel's icon for the stat, for a button to draw beside its name.
auto PanelStatMark(const FPainter& P, Veloverse::EPanelStat Stat)
{
	return [&P, Stat](float X, float Y, float Size, const FLinearColor& Colour)
	{ VeloversePanel::PaintIcon(P, Veloverse::PanelStatNames[static_cast<int32>(Stat)].Icon, X, Y, Size, Colour); };
}
} // namespace

void URideMenu::SetPanelSlot(int32 Which, int32 Stat)
{
	if (ARidePawn* Pawn = Rider())
	{
		FRideProfile Changed = Pawn->Profile;
		Changed.Panel[Which] = static_cast<Veloverse::EPanelStat>(
		    (Stat + Veloverse::PanelStatCount) % Veloverse::PanelStatCount);
		Pawn->SetProfile(Changed);
	}
}

void URideMenu::SetPanelPower3s(bool b3s)
{
	if (ARidePawn* Pawn = Rider())
	{
		FRideProfile Changed = Pawn->Profile;
		Changed.bPanelPower3s = b3s;
		Pawn->SetProfile(Changed);
	}
}

void URideMenu::PickPanelSlot(int32 Which)
{
	if (const ARidePawn* Pawn = Rider())
	{
		PickingSlot = Which;
		PickedFrom = Focus;
		Focus = FString::Printf(TEXT("pk%d"), static_cast<int32>(Pawn->Profile.Panel[Which]));
	}
}

void URideMenu::ClosePanelPicker()
{
	PickingSlot = INDEX_NONE;
	Focus = PickedFrom;
}

// The settings preview: the panel at K frame units to a HUD unit, its corner At.X, At.Y, with the
// power and each stat a button.
void URideMenu::PaintEditablePanel(FPaintContext& C, const VeloversePanel::FPlace& At, float K) const
{
	URideMenu* M = &C.Menu;
	FPainter Hud{C.P.G, C.P.Out, C.P.Layer, C.P.S * K};
	const float Watts = static_cast<float>(C.Pawn->Reading.Watts);
	VeloversePanel::Paint(Hud, At, *C.Pawn, Watts, true);
	for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
	{
		const FString Key = FString::Printf(TEXT("panel%d"), I);
		const FBox2f Cell = VeloversePanel::Cell(At, I);
		const FVector2f Min = Cell.Min, Size = Cell.GetSize();
		const float L = C.Lift(Key);
		if (L > 0.001f)
		{
			Hud.Round(Min.X + 1.f, Min.Y + 1.f, Size.X - 2.f, Size.Y - 2.f, 7.f, InkA(0.13f * L));
		}
		C.P.Layer = Hud.Layer;
		C.Ring(Key, (Min.X + 1.f) * K, (Min.Y + 1.f) * K, (Size.X - 2.f) * K, (Size.Y - 2.f) * K, 7.f * K);
		Hud.Layer = C.P.Layer;
		FHit& H = C.Hit(Key, Min.X * K, Min.Y * K, Size.X * K, Size.Y * K);
		H.OnClick = [M, I] { M->PickPanelSlot(I); };
	}
	const FBox2f Big = VeloversePanel::BigNumber(At);
	const FVector2f Min = Big.Min, Size = Big.GetSize();
	const float L = C.Lift(TEXT("panel_big"));
	if (L > 0.001f)
	{
		Hud.Round(Min.X, Min.Y, Size.X, Size.Y, 7.f, InkA(0.13f * L));
	}
	C.P.Layer = Hud.Layer;
	C.Ring(TEXT("panel_big"), Min.X * K, Min.Y * K, Size.X * K, Size.Y * K, 7.f * K);
	Hud.Layer = C.P.Layer;
	FHit& H = C.Hit(TEXT("panel_big"), Min.X * K, Min.Y * K, Size.X * K, Size.Y * K);
	const bool b3s = C.Pawn->Profile.bPanelPower3s;
	H.OnClick = [M, b3s] { M->SetPanelPower3s(!b3s); };
	C.P.Layer = Hud.Layer;
}

void URideMenu::PaintPanelSettings(FPaintContext& C, float Left, float Right, float Y) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	if (!C.Pawn)
	{
		return;
	}
	// The preview on the right, at about the size it rides at; the pickers have the rest.
	const float K = 1.5f, PreviewW = 220.f * K;
	const VeloversePanel::FPlace At = VeloversePanel::Normal((Right - PreviewW) / K, (Y + 30.f) / K);
	const float RowRight = Right - PreviewW - 48.f, ButtonW = FMath::Clamp((RowRight - Left) * 0.6f, 220.f, 340.f);
	P.Text(Left, Y + 22.f, P.Fit(TEXT("Your power panel and bike computer. Click a stat to change it."),
	                             P.Font("Medium", 16.f), RowRight - Left),
	       P.Font("Medium", 16.f), Muted);
	float RowY = Y + 40.f;
	const TArray<FString> Powers = {TEXT("Live"), TEXT("3 s average")};
	P.Text(Left, Mid(RowY + 40.f, 20.f), TEXT("Power"), P.Font("Bold", 20.f), Ink);
	C.Segmented(TEXT("pbig"), RowRight - C.SegmentedWidth(Powers, 15.f, 96.f), RowY + 19.f, Powers,
	            C.Pawn->Profile.bPanelPower3s ? 1 : 0, [M](int32 I) { M->SetPanelPower3s(I == 1); }, 42.f, 15.f,
	            96.f);
	P.Rect(Left, RowY + 80.f, RowRight - Left, 1.f, InkA(0.08f));
	RowY += 80.f;
	for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
	{
		const FString Key = FString::Printf(TEXT("pslot%d"), I);
		const int32 Stat = static_cast<int32>(C.Pawn->Profile.Panel[I]);
		P.Text(Left, Mid(RowY + 40.f, 20.f), PanelSlotNames[I], P.Font("Bold", 20.f), Ink);
		C.Button(Key, RowRight - ButtonW, RowY + 14.f, ButtonW, 52.f, PanelStatTitle(C.Pawn->Profile.Panel[I]),
		         EButton::Outline, [M, I] { M->PickPanelSlot(I); }, Icons::Chevron, 18.f, false, 12.f, true,
		         PanelStatMark(P, C.Pawn->Profile.Panel[I]));
		FHit& H = M->Hits.Last(); // the button's own
		H.OnLeft = [M, I, Stat] { M->SetPanelSlot(I, Stat - 1); };
		H.OnRight = [M, I, Stat] { M->SetPanelSlot(I, Stat + 1); };
		P.Rect(Left, RowY + 80.f, RowRight - Left, 1.f, InkA(0.08f));
		RowY += 80.f;
	}
	const float ResetW = C.ButtonWidth(TEXT("Reset to defaults"), 17.f, false);
	C.Button(TEXT("panel_reset"), Left, RowY + 28.f, ResetW, 50.f, TEXT("Reset to defaults"), EButton::Outline,
	         [M]
	         {
		         if (ARidePawn* R = M->Rider())
		         {
			         FRideProfile Changed = R->Profile;
			         Changed.Panel = Veloverse::DefaultPanelSlots;
			         Changed.bPanelPower3s = false;
			         R->SetProfile(Changed);
		         }
	         },
	         nullptr, 17.f);
	PaintEditablePanel(C, At, K);
}

// Paused: the HUD's own panel as it rides, lifted out of the shade where it sits.
void URideMenu::PaintPausePanel(FPaintContext& C) const
{
	if (!C.Pawn || !C.Pawn->bStarted || !C.Pawn->Profile.bHud)
	{
		return;
	}
	// HUD units (720 tall, times the rider's scale, RideOverlay.cpp) in the menu's 1080.
	const float K = 1.5f * FMath::Clamp(C.Pawn->Profile.HudScale / 100.f, 0.7f, 1.25f) * 0.9f;
	FPainter Hud{C.P.G, C.P.Out, C.P.Layer, C.P.S * K};
	VeloversePanel::Paint(Hud, VeloversePanel::Place(*C.Pawn), *C.Pawn, static_cast<float>(C.Pawn->Reading.Watts));
	C.P.Layer = Hud.Layer;
}

void URideMenu::PaintPanelPicker(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	if (!C.Pawn)
	{
		return;
	}
	P.Rect(0.f, 0.f, C.W, 1080.f, WithAlpha(Night, 0.72f));
	constexpr int32 Columns = 4;
	constexpr int32 Rows = (Veloverse::PanelStatCount + Columns - 1) / Columns;
	constexpr float CellW = 260.f, CellH = 52.f, Gap = 8.f;
	constexpr float Wd = Columns * CellW + (Columns - 1) * Gap + 80.f;
	constexpr float H = Rows * CellH + (Rows - 1) * Gap + 150.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	const int32 Which = PickingSlot;
	C.Panel(X, Y, Wd, H, 20.f, 0.96f);
	P.Text(X + 40.f, Y + 72.f, FString::Printf(TEXT("%s stat"), PanelSlotNames[Which]), P.Serif(36.f), Ink);
	const float CancelW = C.ButtonWidth(TEXT("Cancel"), 16.f, false, 20.f);
	C.Button(TEXT("pk_cancel"), X + Wd - 40.f - CancelW, Y + 36.f, CancelW, 44.f, TEXT("Cancel"), EButton::Outline,
	         [M] { M->ClosePanelPicker(); }, nullptr, 16.f);
	for (int32 I = 0; I < Veloverse::PanelStatCount; ++I)
	{
		const bool bChosen = static_cast<int32>(C.Pawn->Profile.Panel[Which]) == I;
		C.Button(FString::Printf(TEXT("pk%d"), I), X + 40.f + (I % Columns) * (CellW + Gap),
		         Y + 110.f + (I / Columns) * (CellH + Gap), CellW, CellH,
		         PanelStatTitle(static_cast<Veloverse::EPanelStat>(I)), bChosen ? EButton::Primary : EButton::Outline,
		         [M, Which, I]
		         {
			         M->SetPanelSlot(Which, I);
			         M->ClosePanelPicker();
		         },
		         nullptr, 17.f, false, 12.f, false, PanelStatMark(P, static_cast<Veloverse::EPanelStat>(I)));
	}
}
