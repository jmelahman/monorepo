#include "PowerPanel.h"

#include "RidePawn.h"
#include "RideTrack.h"
#include "Units.h"

using namespace VeloversePaint;
using Veloverse::EPanelStat;

namespace
{
constexpr float PanelWide = 220.f, PanelHeadHeight = 88.f, PanelRowHeight = 34.f, PanelPad = 16.f;
constexpr float PanelBadgeWide = 24.f; // right of four digits
constexpr float PanelIconSize = 18.f;
// The icons' column, then the numbers' left edge, from a stat's own left edge.
constexpr float PanelMarkWide = 20.f, PanelNumberX = 24.f;
// The stats reach a little past the big number either side, so the widest fit at full size.
constexpr float PanelGridLeft = 12.f, PanelGridRight = 10.f;

const FLinearColor PanelInk = Hex(0xF4F1EA);
const FLinearColor PanelDim = Hex(0xF4F1EA, 0.72f);
const FLinearColor PanelBadgeText = Hex(0x121212);
const uint32 PanelZoneHex[7] = {0xA7B0BA, 0x4FA3F7, 0x3CCB7F, 0xF7D046, 0xFF9A3C, 0xF0503C, 0xB86CF5};

// An icon on a 24-unit grid as SVG paths: the solid shapes and the strokes.
struct FPanelIconShape
{
	const TCHAR* Solid;
	const TCHAR* Stroke;
	float Weight = 2.4f; // the strokes'
};

FPanelIconShape PanelIconShape(Veloverse::EPanelIcon Icon)
{
	using Veloverse::EPanelIcon;
	switch (Icon)
	{
	case EPanelIcon::Heart:
		return {TEXT("M12 20.5 C5.5 15.5 3 12 3 8.4 A4.8 4.8 0 0 1 12 6.4 A4.8 4.8 0 0 1 21 8.4 C21 12 18.5 15.5 12 20.5 Z"), TEXT("")};
	case EPanelIcon::Cadence: // a turning arrow round the axle
		return {TEXT("M21.4 7.9 L13.2 9.6 L16.6 1.2 Z M9.4 13 A2.6 2.6 0 1 0 14.6 13 A2.6 2.6 0 1 0 9.4 13 Z"),
		        TEXT("M20.4 14.8 A8.6 8.6 0 1 1 14.9 4.9")};
	case EPanelIcon::Power: return {TEXT("M14 2.5 L5 13.5 H11 L10 21.5 L19 10.5 H13 Z"), TEXT("")};
	case EPanelIcon::Best: // a trophy
		return {TEXT("M7 3.5 H17 V9.5 A5 5 0 0 1 7 9.5 Z M10.6 14 H13.4 V17.8 H17 V20.8 H7 V17.8 H10.6 Z"),
		        TEXT("M7 5.5 H3 V7 A3.8 3.8 0 0 0 7 10.8 M17 5.5 H21 V7 A3.8 3.8 0 0 1 17 10.8"), 2.f};
	case EPanelIcon::Load: // rising bars
		return {TEXT(""), TEXT("M5 21 V14.5 M12 21 V9 M19 21 V3.5"), 4.4f};
	case EPanelIcon::Energy: // a battery
		return {TEXT(""), TEXT("M4.5 6 H16.5 A2.5 2.5 0 0 1 19 8.5 V15.5 A2.5 2.5 0 0 1 16.5 18 H4.5 A2.5 2.5 0 0 1 2 15.5 V8.5 A2.5 2.5 0 0 1 4.5 6 Z "
		                       "M22.3 9.5 V14.5 M6 12 H12.5")};
	case EPanelIcon::Calories: // a flame
		return {TEXT("M12.5 2.5 C13.5 6.5 18 9.5 18 15 A6 6 0 0 1 6 15 C6 12 7.5 10.5 8.5 8 C9.3 9.8 10 10.5 10.7 11 C12.2 8.5 12.7 5.5 12.5 2.5 Z"),
		        TEXT("")};
	case EPanelIcon::Speed: return {TEXT(""), TEXT("M5 19 A9.5 9.5 0 1 1 19 19 M12 13.5 L16.5 8.5")};
	case EPanelIcon::Gradient: return {TEXT("M3 19 H21 V7 Z"), TEXT("")};
	case EPanelIcon::Distance: // the finish flag
		return {TEXT("M5.5 4 H19.5 L16.5 8.75 L19.5 13.5 H5.5 Z"), TEXT("M5 3 V22")};
	case EPanelIcon::Climb: return {TEXT("M2.5 19.5 L9 6.5 L13 13.5 L15.5 10 L21.5 19.5 Z"), TEXT("")};
	case EPanelIcon::Clock:
		return {TEXT(""), TEXT("M3 12 A9 9 0 1 0 21 12 A9 9 0 1 0 3 12 Z M12 6.5 V12 L16 14.2")};
	default: return {TEXT(""), TEXT("")};
	}
}

// A stat's number and unit as the panel shows them; a dash where there's nothing to show.
void Format(EPanelStat Stat, std::optional<double> Value, FString& Number, FString& Unit)
{
	namespace U = Veloverse::Units;
	Number = TEXT("–");
	Unit.Reset();
	if (!Value)
	{
		return;
	}
	const double V = *Value;
	auto Show = [&](double Shown, int32 Places, const TCHAR* Of)
	{
		Number = U::Number(Shown, Places);
		Unit = Of;
	};
	switch (Stat)
	{
	case EPanelStat::HeartRate:
	case EPanelStat::AverageHeartRate:
	case EPanelStat::MaxHeartRate: Show(V, 0, TEXT("bpm")); break;
	case EPanelStat::HeartRateZone: Number = FString::Printf(TEXT("Z%.0f"), V); break;
	case EPanelStat::Cadence:
	case EPanelStat::AverageCadence: Show(V, 0, TEXT("rpm")); break;
	case EPanelStat::FtpPercent: Show(V, 0, TEXT("%")); break;
	case EPanelStat::Wkg:
	case EPanelStat::AverageWkg: Show(V, 2, TEXT("W/kg")); break;
	case EPanelStat::Intensity: Show(V, 2, TEXT("")); break;
	case EPanelStat::Tss: Show(V, 0, TEXT("")); break;
	case EPanelStat::Energy: Show(V, 0, TEXT("kJ")); break;
	case EPanelStat::Calories: Show(V, 0, TEXT("kcal")); break;
	case EPanelStat::AverageSpeed:
	case EPanelStat::MaxSpeed: Show(U::Speed(V), 1, U::SpeedUnit()); break;
	case EPanelStat::Gradient:
		Number = FString::Printf(TEXT("%+.1f"), V);
		Unit = TEXT("%");
		break;
	case EPanelStat::DistanceLeft: Show(U::Long(V), 1, U::LongUnit()); break;
	case EPanelStat::ClimbLeft: Show(U::Height(V), 0, U::HeightUnit()); break;
	case EPanelStat::TimeOfDay:
	{
		const int32 S = static_cast<int32>(V);
		Number = FString::Printf(TEXT("%d:%02d"), S / 3600, S / 60 % 60);
		break;
	}
	default: Show(V, 0, TEXT("W")); break; // the power stats
	}
}

void PaintStats(const FPainter& P, const VeloversePanel::FPlace& At, const ARidePawn& Pawn, float Watts,
                bool bEditing)
{
	const Veloverse::FPanelLive Live = Pawn.PanelLive(Watts);
	for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
	{
		const EPanelStat Stat = Pawn.Profile.Panel[I];
		// A workout's own panel already shows cadence, by its target.
		if (!bEditing && (Stat == EPanelStat::Empty || (At.bWorkout && Stat == EPanelStat::Cadence)))
		{
			continue;
		}
		const FBox2f Box = VeloversePanel::Cell(At, I);
		const FVector2f Mid = Box.GetCenter();
		if (Stat == EPanelStat::Empty)
		{
			P.Text(Mid.X, Mid.Y + 3.6f, TEXT("EMPTY"), P.Font("Bold", 10.f, 0.06f), Hex(0xF4F1EA, 0.4f), EAlign::Centre);
			continue;
		}
		VeloversePanel::FShownStat Shown = VeloversePanel::Show(Pawn, Stat, Live);
		const Veloverse::FPanelStatName& Name = Veloverse::PanelStatNames[static_cast<int32>(Stat)];
		if (*Name.Unit)
		{
			Shown.Unit = UTF8_TO_TCHAR(Name.Unit);
		}
		const bool bHeart = Stat == EPanelStat::HeartRate && Live.HeartRate > 0.0;
		VeloversePanel::PaintRow(P, Name.Icon, Shown.Tag, Shown.Number, Shown.Unit, Box.Min.X, Mid.Y, Box.GetSize().X,
		                         20.f, 10.f, bHeart ? Hex(0xFF6B6B) : PanelDim, bHeart ? Hex(0xFF6B6B) : PanelInk);
	}
}
} // namespace

namespace VeloversePanel
{
FPlace Normal(float X, float Y)
{
	FPlace At;
	At.X = X;
	At.Y = Y;
	At.GridY = Y + PanelHeadHeight;
	At.Height = PanelHeadHeight + 2.f * PanelRowHeight + 9.f;
	return At;
}

FPlace Place(const ARidePawn& Pawn)
{
	if (!Pawn.Workout.Active() || Pawn.Workout.Done())
	{
		return Normal(20.f, 20.f);
	}
	// Under the workout's block panel (RideOverlay.cpp).
	FPlace At;
	At.bWorkout = true;
	At.Wide = 236.f;
	At.Y = At.Y + (Pawn.Workout.Step() ? WorkoutTall : WorkoutDoneTall) + 10.f;
	At.GridY = At.Y + 6.f;
	At.Height = 2.f * PanelRowHeight + 12.f;
	return At;
}

FShownStat Show(const ARidePawn& Pawn, EPanelStat Stat, const Veloverse::FPanelLive& Live)
{
	FShownStat Shown;
	Shown.Label = UTF8_TO_TCHAR(Veloverse::PanelStatNames[static_cast<int32>(Stat)].Label);
	Shown.Tag = UTF8_TO_TCHAR(Veloverse::PanelStatNames[static_cast<int32>(Stat)].Tag);
	// A loop has no end, so what's left is what's left of this lap.
	const bool bLoop = Pawn.Track && Pawn.Track->bClosed;
	if (bLoop && Stat == EPanelStat::DistanceLeft)
	{
		Shown.Label = TEXT("LAP TO GO");
		Shown.Tag = TEXT("LAP");
	}
	else if (bLoop && Stat == EPanelStat::ClimbLeft)
	{
		Shown.Tag = TEXT("LEFT"); // "LAP" read as climbed this lap; the label says CLIMB LEFT
	}
	Format(Stat, Veloverse::PanelValue(Stat, Pawn.PanelTotals, Live), Shown.Number, Shown.Unit);
	return Shown;
}

void PaintIcon(const FPainter& P, Veloverse::EPanelIcon Icon, float X, float Y, float Size, const FLinearColor& Tint)
{
	// Solid, dimmed towards black instead: where a see-through fill and edge overlap would show.
	const FLinearColor Colour(Tint.R * Tint.A, Tint.G * Tint.A, Tint.B * Tint.A, 1.f);
	const FPanelIconShape Shape = PanelIconShape(Icon);
	const float Scale = Size / 24.f;
	auto Stroke = [&](TArray<FVector2f> Run, float Weight)
	{
		if (Run.Num() > 2 && Run[0].Equals(Run.Last(), 0.01f))
		{
			const FVector2f Next = Run[1];
			Run.Add(Next); // over its own start, so the corner there joins
		}
		P.Lines(MoveTemp(Run), Colour, Weight * Scale);
	};
	for (const TArray<FVector2f>& Run : FPainter::Path(Shape.Solid, X, Y, Scale))
	{
		// Filled in half-pixel rows, with a smooth line round the stepped edge.
		P.Polygon(Run, Colour, 0.5f / FMath::Max(P.S, 0.1f));
		Stroke(Run, 1.6f);
	}
	for (const TArray<FVector2f>& Run : FPainter::Path(Shape.Stroke, X, Y, Scale))
	{
		Stroke(Run, Shape.Weight);
	}
}

void PaintRow(const FPainter& P, Veloverse::EPanelIcon Icon, const FString& Tag, const FString& Number,
              const FString& Unit, float X, float MidY, float Wide, float NumberPx, float UnitPx,
              const FLinearColor& MarkColour, const FLinearColor& NumberColour)
{
	// The icon and its tag, as one block with its middle at MidY.
	const float IconX = X + (PanelMarkWide - PanelIconSize) * 0.5f, TagTall = Tag.IsEmpty() ? 0.f : 8.f;
	const float Top = MidY - (PanelIconSize + TagTall) * 0.5f;
	PaintIcon(P, Icon, IconX, Top, PanelIconSize, MarkColour);
	P.Text(X + PanelMarkWide * 0.5f, Top + PanelIconSize + TagTall, Tag, P.Font("Bold", 8.f, 0.02f), MarkColour,
	       EAlign::Centre);

	const float Gap = 2.f;
	auto Measure = [&](float Scale)
	{
		return P.DigitsWidth(Number, P.Font("Bold", NumberPx * Scale)) +
		       (Unit.IsEmpty() ? 0.f : Gap + P.Width(Unit, P.Font("Medium", UnitPx * Scale)));
	};
	// Only a rare value, such as 12.34 w/kg, is too wide and gets smaller.
	const float Scale = FMath::Min(1.f, (Wide - PanelNumberX - 2.f) / FMath::Max(Measure(1.f), 1.f));
	const float Line = MidY + 0.364f * NumberPx * Scale; // half the digits' height
	const float NumberW = P.Digits(X + PanelNumberX, Line, Number, P.Font("Bold", NumberPx * Scale), NumberColour);
	P.Text(X + PanelNumberX + NumberW + Gap, Line, Unit, P.Font("Medium", UnitPx * Scale), PanelDim);
}

void PaintBigPower(const FPainter& P, float X, float Right, float Line, const FString& Number, int32 Zone,
                   const TCHAR* Tag)
{
	// Sized on four equal digit cells, tightened slightly (0.95) so '1' does not look loose while
	// leaving clear space between '00' (Inter Black ink is ~91% of its widest advance).
	constexpr float BigPowerCell = 0.95f;
	const FSlateFontInfo Trial = P.Font("Black", 60.f);
	const float Widest = FMath::Max(1.f, 4.f * P.DigitCell(Trial, BigPowerCell));
	const float Px = 60.f * (PanelWide - 2.f * PanelPad - PanelBadgeWide - 3.f) / Widest;
	const float UnitX = X + P.Digits(X, Line, Number, P.Font("Black", Px), PanelInk, EAlign::Left, BigPowerCell) + 4.f;
	const float UnitW = P.Text(UnitX, Line, TEXT("W"), P.Font("Bold", 19.f), PanelInk);
	if (Tag)
	{
		P.Text(UnitX + UnitW * 0.5f, Line - 17.5f, Tag, P.Font("Bold", 10.f, 0.04f), PanelDim, EAlign::Centre);
	}
	if (Zone >= 0)
	{
		// Level with the digits' tops, or a little over them to leave the tag room when four digits put it there.
		const float Top = Line - 0.727f * Px - (Tag ? 5.5f : 0.f);
		P.Round(Right - PanelBadgeWide, Top, PanelBadgeWide, 16.f, 5.f, Hex(PanelZoneHex[Zone]));
		P.Text(Right - PanelBadgeWide * 0.5f, Top + 12.2f, FString::Printf(TEXT("Z%d"), Zone + 1), P.Font("Bold", 12.f), PanelBadgeText, EAlign::Centre);
	}
}

FBox2f BigNumber(const FPlace& At)
{
	return FBox2f(FVector2f(At.X + PanelPad, At.Y + 10.f), FVector2f(At.X + At.Wide - PanelPad, At.Y + 68.f));
}

FBox2f Cell(const FPlace& At, int32 Slot)
{
	const float Wd = (At.Wide - PanelGridLeft - PanelGridRight) * 0.5f;
	const FVector2f Min(At.X + PanelGridLeft + (Slot % 2) * Wd, At.GridY + (Slot / 2) * PanelRowHeight);
	return FBox2f(Min, Min + FVector2f(Wd, PanelRowHeight));
}

void Paint(const FPainter& P, const FPlace& At, const ARidePawn& Pawn, float Watts, bool bEditing)
{
	const float X = At.X, Y = At.Y, Wide = At.Wide;
	P.Panel(X, Y, Wide, At.Height, 14.f);
	if (!At.bWorkout)
	{
		const bool b3s = Pawn.Profile.bPanelPower3s;
		const std::optional<double> Power = Veloverse::PanelPower(Pawn.PanelTotals, Pawn.PanelLive(Watts), b3s);
		const int32 Zone = Power ? Pawn.Zone(static_cast<float>(*Power)) : -1;
		PaintBigPower(P, X + PanelPad, X + Wide - PanelPad, Y + 62.f,
		              Power ? FString::Printf(TEXT("%.0f"), *Power) : FString(TEXT("–")), Zone, b3s ? TEXT("3S") : nullptr);
		const float Gap = 3.f, Bar = (Wide - 2.f * PanelPad - 6.f * Gap) / 7.f, Foot = Y + 82.f;
		for (int32 I = 0; I < 7; ++I)
		{
			const float Tall = I == Zone ? 9.f : 5.f;
			P.Round(X + PanelPad + I * (Bar + Gap), Foot - Tall, Bar, Tall, 2.f, I == Zone ? Hex(PanelZoneHex[I]) : Hex(0xF4F1EA, 0.25f));
		}
	}
	PaintStats(P, At, Pawn, Watts, bEditing);
}
} // namespace VeloversePanel
