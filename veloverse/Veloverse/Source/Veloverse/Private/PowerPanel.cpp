#include "PowerPanel.h"

#include "RidePawn.h"
#include "RideTrack.h"
#include "Units.h"

using namespace VeloversePaint;
using Veloverse::EPanelStat;

namespace
{
constexpr float PanelHeadHeight = 130.f, PanelRowHeight = 46.f, PanelPad = 16.f;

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
	const bool bLoop = Pawn.Track && Pawn.Track->bClosed;
	for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
	{
		const EPanelStat Stat = Pawn.Profile.Panel[I];
		// A workout's own panel already shows cadence, by its target.
		if (!bEditing && (Stat == EPanelStat::Empty || (At.bWorkout && Stat == EPanelStat::Cadence)))
		{
			continue;
		}
		const FBox2f Box = VeloversePanel::Cell(At, I);
		const float X = Box.Min.X, Y = Box.Min.Y, Room = Box.GetSize().X - 6.f;
		FString Label = UTF8_TO_TCHAR(Veloverse::PanelStatNames[static_cast<int32>(Stat)].Label);
		// A loop has no end, so what's left is what's left of this lap.
		if (bLoop && Stat == EPanelStat::DistanceLeft)
		{
			Label = TEXT("LAP TO GO");
		}
		else if (bLoop && Stat == EPanelStat::ClimbLeft)
		{
			Label = TEXT("LAP CLIMB");
		}
		const FSlateFontInfo LabelFont = P.Font("Bold", 10.f, 0.06f);
		if (Stat == EPanelStat::Empty)
		{
			P.Text(X, Y + 15.f, TEXT("EMPTY"), LabelFont, Hex(0xF4F1EA, 0.4f));
			continue;
		}
		P.Text(X, Y + 15.f, P.Fit(Label, LabelFont, Room), LabelFont, PanelDim);
		FString Number, Unit;
		Format(Stat, Veloverse::PanelValue(Stat, Pawn.PanelTotals, Live), Number, Unit);
		const bool bHeart = Stat == EPanelStat::HeartRate && Live.HeartRate > 0.0;
		const float Wd = P.Text(X, Y + 38.f, Number, P.Font("Bold", 21.f), bHeart ? Hex(0xFF6B6B) : PanelInk);
		if (!Unit.IsEmpty())
		{
			P.Text(X + Wd + 3.f, Y + 38.f, Unit, P.Font("Medium", 12.f), PanelDim);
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
		const bool bPower = Pawn.Reading.bHasPower;
		const int32 Zone = bPower ? Pawn.Zone(Watts) : -1;
		P.Text(X + PanelPad, Y + 25.f, TEXT("POWER"), P.Font("Bold", 12.f, 0.08f), PanelDim);
		if (bPower)
		{
			const FString Badge = FString::Printf(TEXT("Z%d %s"), Zone + 1, PanelZoneNames[Zone]);
			const FSlateFontInfo BadgeFont = P.Font("Bold", 12.f);
			const float BadgeW = P.Width(Badge, BadgeFont) + 14.f;
			P.Round(X + Wide - PanelPad - BadgeW, Y + 11.f, BadgeW, 18.f, 6.f, Hex(PanelZoneHex[Zone]));
			P.Text(X + Wide - PanelPad - 7.f, Y + 25.f, Badge, BadgeFont, PanelBadgeText, EAlign::Right);
		}
		const float Number = P.Text(X + PanelPad, Y + 82.f, bPower ? FString::Printf(TEXT("%.0f"), Watts) : FString(TEXT("–")),
		                            P.Font("Black", 58.f, -0.02f), PanelInk);
		P.Text(X + PanelPad + Number + 4.f, Y + 82.f, TEXT("W"), P.Font("Bold", 22.f), PanelInk);
		const float Wkg = Watts / FMath::Max(Pawn.Profile.WeightKg, 30.f);
		P.Text(X + PanelPad, Y + 101.f, bPower ? FString::Printf(TEXT("%.2f W/kg"), Wkg) : FString(TEXT("– W/kg")),
		       P.Font("Bold", 13.f, 0.04f), PanelDim);
		const float Gap = 3.f, Bar = (Wide - 2.f * PanelPad - 6.f * Gap) / 7.f, Foot = Y + 118.f;
		for (int32 I = 0; I < 7; ++I)
		{
			const float Tall = I == Zone ? 9.f : 5.f;
			P.Round(X + PanelPad + I * (Bar + Gap), Foot - Tall, Bar, Tall, 2.f, I == Zone ? Hex(PanelZoneHex[I]) : Hex(0xF4F1EA, 0.25f));
		}
		P.Rect(X + PanelPad, At.GridY - 1.f, Wide - 2.f * PanelPad, 1.f, Hex(0xF4F1EA, 0.14f));
	}
	PaintStats(P, At, Pawn, Watts, bEditing);
}
} // namespace VeloversePanel
