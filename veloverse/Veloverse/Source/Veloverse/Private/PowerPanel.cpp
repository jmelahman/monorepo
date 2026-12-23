#include "PowerPanel.h"

#include "RidePawn.h"
#include "RideTrack.h"
#include "Units.h"

using namespace VeloversePaint;
using Veloverse::EPanelStat;

namespace
{
constexpr float PanelHeadHeight = 108.f, PanelRowHeight = 46.f, PanelPad = 16.f;
constexpr float PanelZoneColumn = 54.f;

const FLinearColor PanelInk = Hex(0xF4F1EA);
const FLinearColor PanelDim = Hex(0xF4F1EA, 0.72f);
const FLinearColor PanelBadgeText = Hex(0x121212);
const uint32 PanelZoneHex[7] = {0xA7B0BA, 0x4FA3F7, 0x3CCB7F, 0xF7D046, 0xFF9A3C, 0xF0503C, 0xB86CF5};
const TCHAR* PanelZoneNames[7] = {TEXT("Recovery"),  TEXT("Endurance"), TEXT("Tempo"), TEXT("Threshold"),
                             TEXT("VO2 max"),   TEXT("Anaerobic"), TEXT("Sprint")};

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
		const float Mid = Box.GetCenter().X, Y = Box.Min.Y, Room = Box.GetSize().X - 6.f;
		const FSlateFontInfo LabelFont = P.Font("Bold", 10.f, 0.06f);
		if (Stat == EPanelStat::Empty)
		{
			P.Text(Mid, Y + 15.f, TEXT("EMPTY"), LabelFont, Hex(0xF4F1EA, 0.4f), EAlign::Centre);
			continue;
		}
		const VeloversePanel::FShownStat Shown = VeloversePanel::Show(Pawn, Stat, Live);
		P.Text(Mid, Y + 15.f, P.Fit(Shown.Label, LabelFont, Room), LabelFont, PanelDim, EAlign::Centre);
		const bool bHeart = Stat == EPanelStat::HeartRate && Live.HeartRate > 0.0;
		const FSlateFontInfo NumberFont = P.Font("Bold", 21.f), UnitFont = P.Font("Medium", 12.f);
		const float NumberW = P.Width(Shown.Number, NumberFont);
		const float UnitW = Shown.Unit.IsEmpty() ? 0.f : 3.f + P.Width(Shown.Unit, UnitFont);
		const float X = Mid - (NumberW + UnitW) * 0.5f;
		P.Text(X, Y + 38.f, Shown.Number, NumberFont, bHeart ? Hex(0xFF6B6B) : PanelInk);
		if (!Shown.Unit.IsEmpty())
		{
			P.Text(X + NumberW + 3.f, Y + 38.f, Shown.Unit, UnitFont, PanelDim);
		}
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
	At.Height = PanelHeadHeight + 2.f * PanelRowHeight + 6.f;
	return At;
}

FPlace Place(const ARidePawn& Pawn)
{
	if (!Pawn.Workout.Active() || Pawn.Workout.Done())
	{
		return Normal(20.f, 20.f);
	}
	// Under the workout's block panel (RideOverlay.cpp), which is 244 tall, or 96 once done.
	FPlace At;
	At.bWorkout = true;
	At.Wide = 236.f;
	At.Y = At.Y + (Pawn.Workout.Step() ? 244.f : 96.f) + 10.f;
	At.GridY = At.Y + 4.f;
	At.Height = 2.f * PanelRowHeight + 10.f;
	return At;
}

FShownStat Show(const ARidePawn& Pawn, EPanelStat Stat, const Veloverse::FPanelLive& Live)
{
	FShownStat Shown;
	Shown.Label = UTF8_TO_TCHAR(Veloverse::PanelStatNames[static_cast<int32>(Stat)].Label);
	// A loop has no end, so what's left is what's left of this lap.
	const bool bLoop = Pawn.Track && Pawn.Track->bClosed;
	if (bLoop && Stat == EPanelStat::DistanceLeft)
	{
		Shown.Label = TEXT("LAP TO GO");
	}
	else if (bLoop && Stat == EPanelStat::ClimbLeft)
	{
		Shown.Label = TEXT("LAP CLIMB");
	}
	Format(Stat, Veloverse::PanelValue(Stat, Pawn.PanelTotals, Live), Shown.Number, Shown.Unit);
	return Shown;
}

FBox2f BigNumber(const FPlace& At)
{
	return FBox2f(FVector2f(At.X + PanelPad, At.Y + 22.f), FVector2f(At.X + At.Wide - PanelPad, At.Y + 76.f));
}

FBox2f Cell(const FPlace& At, int32 Slot)
{
	const float Wd = (At.Wide - 2.f * PanelPad) * 0.5f;
	const FVector2f Min(At.X + PanelPad + (Slot % 2) * Wd, At.GridY + (Slot / 2) * PanelRowHeight);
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
		// The number on the left, the zone on the right: its badge over its name, in a column wide
		// enough for the longest, so neither moves the other.
		const float Left = X + PanelPad, Right = X + Wide - PanelPad, Line = Y + 68.f;
		if (Power)
		{
			const FString Badge = FString::Printf(TEXT("Z%d"), Zone + 1);
			const FSlateFontInfo BadgeFont = P.Font("Bold", 12.f);
			const float BadgeW = P.Width(Badge, BadgeFont) + 14.f;
			P.Round(Right - BadgeW, Line - 32.f, BadgeW, 18.f, 6.f, Hex(PanelZoneHex[Zone]));
			P.Text(Right - BadgeW * 0.5f, Line - 18.f, Badge, BadgeFont, PanelBadgeText, EAlign::Centre);
			P.Text(Right, Line, PanelZoneNames[Zone], P.Font("Bold", 10.f), PanelDim, EAlign::Right);
		}
		const FString Number = Power ? FString::Printf(TEXT("%.0f"), *Power) : FString(TEXT("–"));
		const FSlateFontInfo UnitFont = P.Font("Bold", 20.f);
		// Four digits are set smaller to fit, sized as eights so the size holds as they change.
		const float Room = Right - Left - PanelZoneColumn - 4.f - 4.f - P.Width(TEXT("W"), UnitFont);
		const float Widest = P.Width(FString::ChrN(Number.Len(), TEXT('8')), P.Font("Black", 52.f, -0.02f));
		const FSlateFontInfo NumberFont = P.Font("Black", 52.f * FMath::Min(1.f, Room / Widest), -0.02f);
		const float NumberW = P.Width(Number, NumberFont);
		P.Text(Left, Line, Number, NumberFont, PanelInk);
		P.Text(Left + NumberW + 4.f, Line, TEXT("W"), UnitFont, PanelInk);
		if (b3s)
		{
			// Which power this is, over the unit.
			P.Text(Left + NumberW + 5.f, Line - 22.f, TEXT("3 S"), P.Font("Bold", 11.f, 0.06f), PanelDim);
		}
		const float Gap = 3.f, Bar = (Wide - 2.f * PanelPad - 6.f * Gap) / 7.f, Foot = Y + 100.f;
		for (int32 I = 0; I < 7; ++I)
		{
			const float Tall = I == Zone ? 9.f : 5.f;
			P.Round(X + PanelPad + I * (Bar + Gap), Foot - Tall, Bar, Tall, 2.f, I == Zone ? Hex(PanelZoneHex[I]) : Hex(0xF4F1EA, 0.25f));
		}
	}
	PaintStats(P, At, Pawn, Watts, bEditing);
}
} // namespace VeloversePanel
