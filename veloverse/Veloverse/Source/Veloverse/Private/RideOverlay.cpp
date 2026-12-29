#include "RideOverlay.h"

#include "Blueprint/WidgetTree.h"
#include "Components/CanvasPanel.h"
#include "Dock.h"
#include "HudLayout.h"
#include "PowerPanel.h"
#include "RideMenuStyle.h"
#include "RidePawn.h"
#include "RideTrack.h"
#include "SlatePainter.h"
#include "Units.h"

using namespace VeloversePaint;

namespace
{
const FLinearColor Ink = Hex(0xF4F1EA);
const FLinearColor Dim = Hex(0xF4F1EA, 0.72f);
const FLinearColor BadgeText = Hex(0x121212);

const uint32 ZoneHex[7] = {0xA7B0BA, 0x4FA3F7, 0x3CCB7F, 0xF7D046, 0xFF9A3C, 0xF0503C, 0xB86CF5};

// Grade on the profiles: yellow at 0 % to red at 8 % and steeper, mixed in sRGB as the canvas
// did; flat and downhill neutral.
FLinearColor GradeColour(float Grade)
{
	if (Grade < 0.005f)
	{
		return Hex(0xF4F1EA, 0.3f);
	}
	const float T = FMath::Clamp(Grade / 0.08f, 0.f, 1.f);
	auto Mix = [T](int32 A, int32 B) { return static_cast<uint8>(FMath::RoundToInt32(FMath::Lerp(float(A), float(B), T))); };
	return FLinearColor::FromSRGBColor(FColor(Mix(0xF5, 0xE8), Mix(0xC8, 0x45), Mix(0x42, 0x2C)));
}

const TCHAR* GradeWord(float Grade)
{
	return Grade < 0.03f ? TEXT("Gentle") : Grade < 0.05f ? TEXT("Moderate") : TEXT("Steep");
}

FString Clock(float Seconds)
{
	const int32 S = FMath::FloorToInt32(Seconds);
	return FString::Printf(TEXT("%d:%02d:%02d"), S / 3600, S / 60 % 60, S % 60);
}

// A countdown: whole seconds rounded up, as m:ss, or h:mm:ss from an hour.
FString Short(double Seconds)
{
	const int32 S = FMath::Max(0, FMath::CeilToInt32(Seconds - 1e-3));
	return S >= 3600 ? FString::Printf(TEXT("%d:%02d:%02d"), S / 3600, S / 60 % 60, S % 60)
	                 : FString::Printf(TEXT("%d:%02d"), S / 60, S % 60);
}

// Far off in kilometres (or miles), close in metres (or feet) rounded to 50.
FString Km(float Metres)
{
	if (Metres >= (Veloverse::Units::bImperial ? 160.f : 950.f))
	{
		return Veloverse::Units::Distance(Metres);
	}
	const double Close = FMath::Max(50.0, FMath::RoundToDouble(Veloverse::Units::Height(Metres) / 50.0) * 50.0);
	return Veloverse::Units::Number(Close, 0) + TEXT(" ") + Veloverse::Units::HeightUnit();
}
} // namespace

TSharedRef<SWidget> URideOverlay::RebuildWidget()
{
	if (WidgetTree && !WidgetTree->RootWidget)
	{
		WidgetTree->RootWidget = WidgetTree->ConstructWidget<UCanvasPanel>();
	}
	SetVisibility(ESlateVisibility::HitTestInvisible);
	return Super::RebuildWidget();
}

const ARidePawn* URideOverlay::Rider() const
{
	const APlayerController* Player = GetOwningPlayer();
	return Player ? Cast<ARidePawn>(Player->GetPawn()) : nullptr;
}

void URideOverlay::NativeTick(const FGeometry& Geometry, float DeltaTime)
{
	Super::NativeTick(Geometry, DeltaTime);
	const ARidePawn* Pawn = Rider();
	if (!Pawn)
	{
		return;
	}
	if (Pawn->Track && Surveyed.Get() != Pawn->Track)
	{
		Survey(*Pawn->Track);
	}
	if (Pawn->Track && ClimbsOf.Get() != Pawn->Track && Pawn->Segments.UsesTrack(Pawn->Track))
	{
		TakeClimbs(Pawn->Segments);
	}
	Watts += (Pawn->Reading.Watts - Watts) * (1.f - FMath::Exp(-DeltaTime / 0.8f));
	SinceSample = FMath::Min(SinceSample + DeltaTime, 3.f);
	while (SinceSample >= 0.1f)
	{
		SinceSample -= 0.1f;
		PowerSamples.Add(static_cast<float>(Pawn->Reading.Watts));
		if (PowerSamples.Num() > 30)
		{
			PowerSamples.RemoveAt(0);
		}
	}
	float Sum = 0.f;
	for (const float R : PowerSamples)
	{
		Sum += R;
	}
	Watts3 = PowerSamples.Num() ? Sum / PowerSamples.Num() : static_cast<float>(Pawn->Reading.Watts);
	FrameSeconds = FrameSeconds > 0.f ? FrameSeconds + (DeltaTime - FrameSeconds) * (1.f - FMath::Exp(-DeltaTime / 0.5f))
	                                  : DeltaTime;
}

void URideOverlay::Survey(const URideTrack& Track)
{
	Surveyed = &Track;
	LengthM = Track.Length() / 100.f;
	bClosed = Track.bClosed;
	Heights.Reset();
	Grades.Reset();
	Climbs.Reset();
	const int32 N = FMath::FloorToInt32(LengthM / SampleM) + 1;
	for (int32 I = 0; I < N; ++I)
	{
		Heights.Add(Track.Height(FMath::Min(I * SampleM, LengthM) * 100.f) / 100.f);
	}
	if (N < 2)
	{
		return;
	}
	TArray<float> Raw;
	for (int32 I = 0; I < N; ++I)
	{
		const int32 J = FMath::Min(I + 1, N - 1), K = J - 1;
		Raw.Add((Heights[J] - Heights[K]) / SampleM);
	}
	for (int32 I = 0; I < N; ++I)
	{
		float Sum = 0.f;
		int32 Count = 0;
		for (int32 J = FMath::Max(0, I - 2); J <= FMath::Min(N - 1, I + 2); ++J)
		{
			Sum += Raw[J];
			++Count;
		}
		Grades.Add(Sum / Count);
	}
}

// The climbs are the route's segments, the ones timed and kept as bests, so the panel and the
// segment banner agree on where a climb starts and ends.
void URideOverlay::TakeClimbs(const FRideSegments& Segments)
{
	ClimbsOf = Surveyed;
	Climbs.Reset();
	for (int32 I = 0; I < Segments.Num(); ++I)
	{
		const Veloverse::FSegment& S = Segments.Segment(I);
		if (!S.bClimb)
		{
			continue;
		}
		FClimb C;
		C.Start = static_cast<float>(S.Start);
		C.Top = C.Start + static_cast<float>(S.Length(LengthM)); // past LengthM when it wraps the seam
		C.Rise = static_cast<float>(S.Rise);
		for (float M = C.Start; M <= C.Top; M += SampleM)
		{
			C.Steepest = FMath::Max(C.Steepest, GradeAt(M));
		}
		Climbs.Add(C);
	}
	Climbs.Sort([](const FClimb& A, const FClimb& B) { return A.Start < B.Start; });
}

float URideOverlay::HeightAt(float Metres) const
{
	if (Heights.Num() < 2)
	{
		return 0.f;
	}
	Metres = bClosed ? FMath::Fmod(FMath::Fmod(Metres, LengthM) + LengthM, LengthM) : FMath::Clamp(Metres, 0.f, LengthM);
	const float F = Metres / SampleM;
	const int32 I = FMath::Clamp(FMath::FloorToInt32(F), 0, Heights.Num() - 2);
	return FMath::Lerp(Heights[I], Heights[I + 1], FMath::Clamp(F - I, 0.f, 1.f));
}

float URideOverlay::GradeAt(float Metres) const
{
	if (Grades.IsEmpty())
	{
		return 0.f;
	}
	Metres = bClosed ? FMath::Fmod(FMath::Fmod(Metres, LengthM) + LengthM, LengthM) : FMath::Clamp(Metres, 0.f, LengthM);
	return Grades[FMath::Clamp(FMath::RoundToInt32(Metres / SampleM), 0, Grades.Num() - 1)];
}

const URideOverlay::FClimb* URideOverlay::ClimbAt(float Here, bool& bOn, float& Start, float& Top, float Reach) const
{
	bOn = false;
	for (const FClimb& C : Climbs)
	{
		// On it, or on the far side of the seam of one that wraps it.
		const float At = bClosed && Here < C.Start && C.Top > LengthM ? Here + LengthM : Here;
		if (C.Start <= At && At < C.Top)
		{
			bOn = true;
			Start = C.Start;
			Top = C.Top;
			return &C;
		}
	}
	for (const FClimb& C : Climbs)
	{
		if (C.Start > Here)
		{
			Start = C.Start;
			Top = C.Top;
			return C.Start - Here <= Reach ? &C : nullptr;
		}
	}
	if (bClosed && !Climbs.IsEmpty())
	{
		Start = Climbs[0].Start + LengthM;
		Top = Climbs[0].Top + LengthM;
		return Start - Here <= Reach ? &Climbs[0] : nullptr;
	}
	return nullptr;
}

int32 URideOverlay::NativePaint(const FPaintArgs& Args, const FGeometry& Geometry, const FSlateRect& Culling,
                                FSlateWindowElementList& Out, int32 Layer, const FWidgetStyle& Style,
                                bool bParentEnabled) const
{
	Layer = Super::NativePaint(Args, Geometry, Culling, Out, Layer, Style, bParentEnabled);
	const ARidePawn* Pawn = Rider();
	const FVector2f Local = Geometry.GetLocalSize();
	if (!Pawn || !Pawn->bStarted || !Pawn->Track || Heights.Num() < 2 || Local.Y <= 0.f)
	{
		return Layer;
	}
	const URideTrack& Track = *Pawn->Track;
	const float HudMul = FMath::Clamp(Pawn->Profile.HudScale / 100.f, 0.7f, 1.25f) * 0.9f;
	const FPainter P{Geometry, Out, Layer, (Local.Y / 720.f) * HudMul};
	const float W = Local.X / P.S; // the frame's width in canvas units (1280 at 16:9, 100% scale)
	const float H = Local.Y / P.S;
	const float Here = Track.Wrap(static_cast<float>(Pawn->Distance)) / 100.f;
	// The rider's HUD colour, picked on the profile page.
	const FLinearColor Accent = Pawn->Profile.Accent();

	const Veloverse::FDockLayout Dock =
		Veloverse::LayoutDock(W, H, Pawn->bFreeLook ? 0.f : Pawn->Dock.Shown);
	if (Pawn->Profile.bGraphs)
	{
		PaintGraphs(P, W, H);
	}

	// The panels, unless the rider has put them away (H).
	float NoticeTop = 92.f;
	if (Pawn->Profile.bHud)
	{
		// A workout takes the power panel's corner and the road ahead's (see "The workout" below),
		// and hands the normal HUD back as soon as the workout finishes.
		const bool bWorkout = Pawn->Workout.Active() && !Pawn->Workout.Done();
		// Use absolute widget pixels rather than GetLocalSize(), because Unreal's viewport DPI curve
		// scales 1280x720 and 1280x800 up to ~1920x1080/1728x1080 in local Slate units.
		const FVector2f AbsSize = Geometry.GetAbsoluteSize();
		const float RealW = AbsSize.X > 0.f ? AbsSize.X : Local.X;
		const float RealH = AbsSize.Y > 0.f ? AbsSize.Y : Local.Y;
		const Veloverse::FHudCorridor Corridor =
		    Veloverse::MeasureHudCorridor(RealW, RealH, Pawn->Profile.HudScale, bWorkout);
		const bool bCombined = Veloverse::ShouldCombineRideStats(RealW, RealH, Pawn->Profile.HudScale, bWorkout,
		                                                         bRideStatsCombined);
		bRideStatsCombined = bCombined;

		struct FRideStatItem
		{
			const TCHAR* Label;
			FString Value, Unit;
			const TCHAR* Room; // the widest value the column makes room for, so the panel holds its width
		};
		const TArray<FRideStatItem> RideItems = {
		    {TEXT("SPEED"), Veloverse::Units::Number(Veloverse::Units::Speed(Pawn->Speed), 1),
		     Veloverse::Units::SpeedUnit(), TEXT("00.0")},
		    {TEXT("DISTANCE"), Veloverse::Units::Number(Veloverse::Units::Long(Pawn->Ridden() / 100.0), 1),
		     Veloverse::Units::LongUnit(), TEXT("000.0")},
		    {TEXT("CLIMBED"), Veloverse::Units::Number(Veloverse::Units::Height(Pawn->ClimbedMetres), 0),
		     Veloverse::Units::HeightUnit(), TEXT("0000")},
		    {TEXT("DURATION"), Clock(Pawn->Elapsed), TEXT(""), TEXT("0:00:00")},
		};
		constexpr float CombinedStatsH = 94.f;
		// Compact 2x2 block of the four ride numbers inside the top-right panel on small screens.
		auto PaintCombinedStats = [&](float GridX, float GridY, float GridInner, float ColGap)
		{
			const float BaseLabelPx = 10.f, BaseValuePx = 18.f, BaseUnitPx = 11.f;
			const float ColW = (GridInner - ColGap) * 0.5f;
			const FSlateFontInfo BaseLabel = P.Font("Bold", BaseLabelPx, 0.08f);
			const FSlateFontInfo BaseValue = P.Font("Bold", BaseValuePx);
			const FSlateFontInfo BaseUnit = P.Font("Medium", BaseUnitPx);
			for (int32 I = 0; I < RideItems.Num(); ++I)
			{
				const FRideStatItem& Item = RideItems[I];
				const int32 Col = I % 2;
				const int32 Row = I / 2;
				const float CellX = GridX + Col * (ColW + ColGap);
				const float Mid = CellX + ColW * 0.5f;
				const float BaseRoom = FMath::Max(P.DigitsWidth(Item.Room, BaseValue), P.DigitsWidth(Item.Value, BaseValue));
				const float BaseUW = Item.Unit.IsEmpty() ? 0.f : 3.f + P.Width(Item.Unit, BaseUnit);
				const float NeedW = FMath::Max(P.Width(Item.Label, BaseLabel), BaseRoom + BaseUW);
				const float Fit = FMath::Min(1.f, ColW / FMath::Max(NeedW, 1.f));
				const FSlateFontInfo ValueFont = Fit < 0.999f ? P.Font("Bold", BaseValuePx * Fit) : BaseValue;
				const FSlateFontInfo UnitFont = Fit < 0.999f ? P.Font("Medium", BaseUnitPx * Fit) : BaseUnit;
				const float Room = FMath::Max(P.DigitsWidth(Item.Room, ValueFont), P.DigitsWidth(Item.Value, ValueFont));
				const float UW = Item.Unit.IsEmpty() ? 0.f : 3.f * Fit + P.Width(Item.Unit, UnitFont);
				const float RowTop = GridY + Row * 39.f;
				P.Text(Mid, RowTop + 23.f, Item.Label, BaseLabel, Dim, EAlign::Centre);
				const float Left = Mid - (Room + UW) * 0.5f;
				const float VX = Left + Room - P.DigitsWidth(Item.Value, ValueFont);
				P.Digits(VX, RowTop + 42.f, Item.Value, ValueFont, Ink);
				if (!Item.Unit.IsEmpty())
				{
					P.Text(Left + Room + 3.f * Fit, RowTop + 42.f, Item.Unit, UnitFont, Dim);
				}
			}
		};

		// ---- Top left: power and the rider's four stats --------------------------------------------
		// In a workout the stats sit under its block panel.
		VeloversePanel::Paint(P, VeloversePanel::Place(*Pawn), *Pawn, Watts);

		// ---- Top right: the road ahead or this climb, and the loop ---------------------------------
		// The power panel's size, mirrored: its label and badge row, the profile where the watts are,
		// and the stretch bar level with the zone bar. When combined on small screens, the four ride
		// numbers sit in a compact 2x2 block above the profile in the same panel.
		if (!bWorkout)
		{
			const float Wide = 220.f, X = W - 20.f - Wide, Top = 20.f;
			const float ProfTop = bCombined ? (Top + CombinedStatsH) : Top;
			const float Tall = (bCombined ? CombinedStatsH : 0.f) + 130.f;
			const float X0 = X + 16.f, Inner = Wide - 32.f, Right = X0 + Inner;
			bool bOn = false;
			float Start = 0.f, Peak = 0.f;
			const FClimb* Climb = ClimbAt(Here, bOn, Start, Peak, 5000.f);
			const bool bClimbing = Climb && bOn && HeightAt(Peak) - HeightAt(Here) >= 3.f;
			P.Panel(X, Top, Wide, Tall, 14.f);
			if (bCombined)
			{
				PaintCombinedStats(X0, Top, Inner, 12.f);
				P.Rect(X0, Top + CombinedStatsH - 2.f, Inner, 1.f, Hex(0xF4F1EA, 0.12f));
			}
			const FSlateFontInfo Label = P.Font("Bold", 12.f, 0.08f);
			const FSlateFontInfo Strong = P.Font("Bold", 12.f);
			const FSlateFontInfo Soft = P.Font("Medium", 12.f);
			const float Grade = Pawn->Grade;
			P.Text(X0, ProfTop + 25.f, bClimbing ? TEXT("THIS CLIMB") : (Veloverse::Units::bImperial ? TEXT("NEXT 2 MI") : TEXT("NEXT 3 KM")), Label, Dim);
			const FString Badge = FString::Printf(TEXT("%+.1f %%"), Grade * 100.f);
			const float BadgeW = P.DigitsWidth(Badge, Strong) + 14.f;
			P.Round(Right - BadgeW, ProfTop + 11.f, BadgeW, 18.f, 6.f, GradeColour(FMath::Max(Grade, 0.006f)));
			P.Digits(Right - 7.f, ProfTop + 25.f, Badge, Strong, BadgeText, EAlign::Right);

			// The profile: a climb from its foot to past its top, or the next 3 km (2 miles).
			float From, To;
			if (bClimbing)
			{
				const float Long = FMath::Max(Peak - Start, 300.f);
				From = Start - 0.08f * Long;
				To = Peak + 0.25f * Long;
			}
			else
			{
				// 3 km, or 2 miles: the window the label names.
				const float Window = Veloverse::Units::bImperial ? 2.f * static_cast<float>(Veloverse::Units::MetresPerMile) : 3000.f;
				From = Here - 0.05f * Window;
				To = From + Window;
			}
			if (!bClosed)
			{
				const float Span = To - From;
				From = FMath::Clamp(From, 0.f, FMath::Max(LengthM - Span, 0.f));
				To = FMath::Min(From + Span, LengthM);
			}
			{
				const float PX = X0, PY = ProfTop + 36.f, PW = Inner, PH = 52.f;
				constexpr int32 Columns = 96;
				TArray<float> Hs, Gs;
				float Lo = TNumericLimits<float>::Max(), Hi = TNumericLimits<float>::Lowest();
				for (int32 C = 0; C <= Columns; ++C)
				{
					const float M = FMath::Lerp(From, To, float(C) / Columns);
					Hs.Add(HeightAt(M));
					Gs.Add(GradeAt(M));
					Lo = FMath::Min(Lo, Hs.Last());
					Hi = FMath::Max(Hi, Hs.Last());
				}
				const float Span = FMath::Max(Hi - Lo, 20.f);
				// The top third is the distance's own row: the rider's line and dot stay under it.
				auto YOf = [&](float Metres) { return PY + PH * (0.32f + 0.60f * (1.f - (Metres - Lo) / Span)); };
				auto XOf = [&](float Metres) { return PX + PW * (Metres - From) / FMath::Max(To - From, 1.f); };
				const float Col = PW / Columns;
				const float RiderX = XOf(Here < From ? Here + LengthM : Here);
				TArray<FVector2f> Line;
				for (int32 C = 0; C < Columns; ++C)
				{
					const float Cx = PX + C * Col;
					const float Cy = YOf(0.5f * (Hs[C] + Hs[C + 1]));
					P.Rect(Cx, Cy, Col + 0.4f, PY + PH - Cy, GradeColour(Gs[C]));
					if (bClimbing && Cx + Col <= RiderX)
					{
						P.Rect(Cx, Cy, Col + 0.4f, PY + PH - Cy, Hex(0x0E1012, 0.45f));
					}
				}
				for (int32 C = 0; C <= Columns; ++C)
				{
					Line.Add(FVector2f(PX + C * Col, YOf(Hs[C])));
				}
				P.Rect(PX, PY + PH - 1.f, PW, 1.f, Hex(0xF4F1EA, 0.2f));
				P.Lines(MoveTemp(Line), Ink, 2.f);
				if (Climb)
				{
					const float TopX = XOf(Peak);
					if (TopX > PX + 20.f && TopX < PX + PW - 20.f)
					{
						const FString Mark = bClimbing ? Veloverse::Units::Rise(HeightAt(Peak) - HeightAt(Here)) + TEXT(" to go")
						                               : TEXT("+") + Veloverse::Units::Rise(Climb->Rise);
						const FSlateFontInfo MarkFont = P.Font("Bold", 11.f);
						const float Half = P.DigitsWidth(Mark, MarkFont) * 0.5f;
						P.Digits(FMath::Clamp(TopX, PX + Half, PX + PW - Half), PY + 5.f, Mark, MarkFont, Ink, EAlign::Centre);
					}
				}
				if (Pawn->PacerActive())
				{
					const float PacerM = static_cast<float>(Pawn->PacerLeaderMetres());
					const float PacerAdj = (bClosed && PacerM < From) ? (PacerM + LengthM) : PacerM;
					const float PacerX = XOf(PacerAdj);
					if (PacerX >= PX && PacerX <= PX + PW)
					{
						P.Round(PacerX - 4.5f, YOf(HeightAt(PacerM)) - 4.5f, 9.f, 9.f, 4.5f, Accent, Hex(0x141414), 1.5f);
					}
				}
				if (Pawn->Profile.bPrGhost)
				{
					if (const TOptional<FRideSegments::FLive> Seg = Pawn->Segments.Live(Here);
					    Seg && Seg->bOn && Seg->GhostMetres)
					{
						const float GhostM = static_cast<float>(*Seg->GhostMetres);
						const float GhostAdj = (bClosed && GhostM < From) ? (GhostM + LengthM) : GhostM;
						const float GhostX = XOf(GhostAdj);
						if (GhostX >= PX && GhostX <= PX + PW)
						{
							P.Round(GhostX - 4.5f, YOf(HeightAt(GhostM)) - 4.5f, 9.f, 9.f, 4.5f, Hex(0x38D9FF),
							        Hex(0x141414), 1.5f);
						}
					}
				}
				if (RiderX >= PX && RiderX <= PX + PW)
				{
					P.Rect(RiderX - 1.f, PY + 11.f, 2.f, PH - 12.f, FLinearColor::White);
					P.Round(RiderX - 5.f, YOf(HeightAt(Here)) - 5.f, 10.f, 10.f, 5.f, FLinearColor::White, Hex(0x141414), 2.f);
				}
			}

			// The loop: the stretch you're in and the next, over a bar of the stretches with how far round.
			const TArray<FRideStretch>& Stretches = Track.Stretches;
			int32 In = INDEX_NONE;
			for (int32 I = 0; I < Stretches.Num(); ++I)
			{
				In = Stretches[I].Metres <= Here ? I : In;
			}
			const FString Name =
			    In == INDEX_NONE ? FString(TEXT("Loop")) : VeloverseMenu::IslandLabel(Stretches[In].Name, Pawn->CurrentMap());
			std::vector<Veloverse::Maps::FStretchSpan> Spans;
			Spans.reserve(static_cast<size_t>(Stretches.Num()));
			for (const FRideStretch& S : Stretches)
			{
				const FString StretchLabel = VeloverseMenu::IslandLabel(S.Name, Pawn->CurrentMap());
				Spans.push_back({std::string(TCHAR_TO_UTF8(*StretchLabel)), S.Metres});
			}
			const Veloverse::Maps::FNextRegion NextReg =
			    Veloverse::Maps::NextRegionAfter(Spans, In, Here, LengthM, bClosed);
			FString NextName, NextIn;
			if (!NextReg.Label.empty())
			{
				NextName = UTF8_TO_TCHAR(NextReg.Label.c_str());
				NextIn = Km(static_cast<float>(NextReg.Metres));
			}
			const FSlateFontInfo NameFont = P.Font("Bold", 12.f, 0.06f);
			const float Line = ProfTop + 104.f;
			const float NameW = P.Text(X0, Line, Name.ToUpper(), NameFont, Ink);
			if (!NextIn.IsEmpty())
			{
				// As much of "· Greenwood in 23.6 km" as fits.
				const FString Fits[] = {FString::Printf(TEXT("· %s in %s"), *NextName, *NextIn), FString::Printf(TEXT("· %s %s"), *NextName, *NextIn),
				                        FString::Printf(TEXT("· %s"), *NextIn)};
				for (const FString& Next : Fits)
				{
					if (NameW + Space + P.DigitsWidth(Next, Soft) <= Inner || &Next == &Fits[2])
					{
						P.Digits(X0 + NameW + Space, Line, Next, Soft, Dim);
						break;
					}
				}
			}
			const float Gap = 3.f, Foot = ProfTop + 120.f; // the tick stays clear of the names above
			const int32 Parts = FMath::Max(Stretches.Num(), 1);
			const float Usable = Inner - Gap * (Parts - 1);
			float Sx = X0;
			for (int32 I = 0; I < Parts; ++I)
			{
				const float A = Stretches.IsValidIndex(I) ? Stretches[I].Metres : 0.f;
				const float B = Stretches.IsValidIndex(I + 1) ? Stretches[I + 1].Metres : LengthM;
				const float Wd = Usable * FMath::Max(B - A, 0.f) / FMath::Max(LengthM, 1.f);
				const bool bHere = I == In || (In == INDEX_NONE && I == 0);
				// Each stretch in its island's colour, as on the menus' maps (the 1 Dec QA notes); the one
				// you're in taller and full strength.
				const FLinearColor Isle =
				    Stretches.IsValidIndex(I) ? VeloverseMenu::IslandColour(Stretches[I].Name, Pawn->CurrentMap()) : Accent;
				P.Round(Sx, Foot - (bHere ? 9.f : 5.f), Wd, bHere ? 9.f : 5.f, 2.f, WithAlpha(Isle, bHere ? 1.f : 0.7f));
				Sx += Wd + Gap;
			}
			// Where you are along it, a tick through the bar.
			const float Done = Usable * FMath::Clamp(Here / FMath::Max(LengthM, 1.f), 0.f, 1.f) + Gap * FMath::Max(In, 0);
			P.Rect(X0 + Done - 1.f, Foot - 11.f, 2.f, 11.f, FLinearColor::White);
		}

		// ---- Bottom left: Tab · Dock hint in Free Look while HUD is on --------------------------------
		if (!Pawn->Dock.Visible() && Pawn->bFreeLook)
		{
			const FString Hint = TEXT("Tab · Dock");
			const FSlateFontInfo Font = P.Font("Bold", 11.f);
			const float Wide = P.Width(Hint, Font) + 28.f, Tall = 32.f, X = 20.f, Y = Dock.Floor - 20.f - Tall;
			P.Panel(X, Y, Wide, Tall, 16.f);
			P.Text(X + Wide * 0.5f, Y + 20.f, Hint, Font, Ink, EAlign::Centre);
		}

		// ---- The workout ------------------------------------------------------------------------------
		// The block you're in down the left, where the power panel sits, and the whole plan top right,
		// where the road ahead sits (the user's layout, 23 Nov).
		if (bWorkout)
		{
			const Veloverse::FWorkoutPlayer& Player = Pawn->Workout;
			const Veloverse::FWorkout& Plan = Player.Workout();
			const Veloverse::FWorkoutStep* Step = Player.Step();
			const TOptional<double> Target = Pawn->WorkoutTarget();
			const double Scale = 1.0 + Pawn->WorkoutBias;
			const double Total = FMath::Max(Plan.Seconds(), 1.0);
			const bool bDone = Player.Done() || !Step;
			const FSlateFontInfo Label = P.Font("Bold", 11.f, 0.08f);
			const FSlateFontInfo Soft = P.Font("Medium", 12.f);
			const FSlateFontInfo Strong = P.Font("Bold", 12.f);
			const FLinearColor Faint = Hex(0xF4F1EA, 0.12f);
			auto Name = [](const Veloverse::FWorkoutStep& S)
			{ return S.Label.empty() ? FString(TEXT("Ride")) : FString(UTF8_TO_TCHAR(S.Label.c_str())); };
			auto Aim = [&](const Veloverse::FWorkoutStep& S)
			{
				const double A = S.Start * Scale * Pawn->Ftp, B = S.End * Scale * Pawn->Ftp;
				return S.bFree ? FString(TEXT("free")) : FMath::Abs(A - B) < 1.0 ? FString::Printf(TEXT("%.0f W"), A)
				                                                               : FString::Printf(TEXT("%.0f to %.0f W"), A, B);
			};

			// Left: the block (compact 236-unit width; key hints live on the top-right intervals panel).
			{
				const float X = 20.f, Y = 20.f, Wide = 236.f, X0 = X + 16.f, Right = X + Wide - 16.f, Inner = Right - X0;
				P.Panel(X, Y, Wide, bDone ? VeloversePanel::WorkoutDoneTall : VeloversePanel::WorkoutTall, 14.f);
				if (bDone)
				{
					P.Text(X0, Y + 28.f, TEXT("DONE"), Label, Accent);
					P.Text(X0, Y + 58.f, TEXT("Workout done"), P.Font("Bold", 22.f), Ink);
					P.Text(X0, Y + 78.f, P.Fit(TEXT("Ride on, or end from menu"), Soft, Inner), Soft, Dim);
				}
				else
				{
					const FLinearColor ZoneColour = Target ? Hex(ZoneHex[Pawn->Zone(static_cast<float>(*Target))]) : Ink;
					const FString TimeLeftStr = Short(Total - Player.Elapsed());
					const float TimeW = P.DigitsWidth(TimeLeftStr, P.Font("Bold", 22.f));
					P.Text(X0, Y + 30.f, P.Fit(Name(*Step).ToUpper(), P.Font("Black", 12.f, 0.14f), Inner - TimeW - 8.f),
					       P.Font("Black", 12.f, 0.14f), ZoneColour);
					P.Digits(Right, Y + 34.f, TimeLeftStr, P.Font("Bold", 22.f), Ink, EAlign::Right);
					FString Share = Step->bFree ? FString(TEXT("Ride the road"))
					                : FMath::IsNearlyEqual(Step->Start, Step->End)
					                    ? FString::Printf(TEXT("%.0f%% FTP"), Step->Start * Scale * 100.0)
					                    : FString::Printf(TEXT("%.0f to %.0f%% FTP"), Step->Start * Scale * 100.0, Step->End * Scale * 100.0);
					P.Digits(X0, Y + 52.f, Share, Soft, Dim);

					P.Text(X0, Y + 80.f, TEXT("TARGET"), Label, Dim);
					if (Target)
					{
						VeloversePanel::PaintBigPower(P, X0, Right, Y + 134.f, FString::Printf(TEXT("%.0f"), *Target),
						                              Pawn->Zone(static_cast<float>(*Target)));
					}
					else
					{
						P.Text(X0, Y + 126.f, TEXT("Free ride"), P.Font("Bold", 32.f), Ink);
					}

					// You, against it: the last 3 s, green inside 4% either side.
					const double Off = Target && *Target > 1.0 ? Watts3 / *Target - 1.0 : 0.0;
					const bool bOnIt = FMath::Abs(Off) <= 0.04;
					const FLinearColor Yours = !Target ? Ink : bOnIt ? Hex(0x7FD69A) : Off < 0.0 ? Hex(0xF7D046) : Hex(0xFF9A3C);
					// In the same columns as the stats' panel below.
					const VeloversePanel::FPlace Below = VeloversePanel::Place(*Pawn);
					auto Row = [&](int32 Column, Veloverse::EPanelIcon Icon, const TCHAR* Tag, const FString& Number,
					               const FString& Of, const FLinearColor& Colour)
					{
						const FBox2f Cell = VeloversePanel::Cell(Below, Column);
						VeloversePanel::PaintRow(P, Icon, Tag, Number, Of, Cell.Min.X, Y + 160.f, Cell.GetSize().X, 28.f, 12.f, Dim, Colour);
					};
					Row(0, Veloverse::EPanelIcon::Power, TEXT("3S"), FString::Printf(TEXT("%.0f"), Watts3), FString(), Yours);
					Row(1, Veloverse::EPanelIcon::Cadence, TEXT(""),
					    Pawn->Reading.bHasCadence ? FString::Printf(TEXT("%.0f"), Pawn->Reading.CadenceRpm) : FString(TEXT("–")),
					    Step->Cadence > 0.0 ? FString::Printf(TEXT("/%.0f"), Step->Cadence) : FString(), Ink);
					if (Target)
					{
						// The bar spans 10% either side; the band is the middle 40% of it.
						const float BarY = Y + 186.f;
						P.Round(X0, BarY, Inner, 8.f, 4.f, Faint);
						P.Round(X0 + Inner * 0.3f, BarY, Inner * 0.4f, 8.f, 4.f, Hex(0x7FD69A, 0.35f));
						P.Rect(X0 + Inner * 0.5f - 1.f, BarY - 3.f, 2.f, 14.f, Hex(0xF4F1EA, 0.7f));
						const float At = X0 + Inner * FMath::Clamp(0.5f + static_cast<float>(Off) / 0.2f, 0.f, 1.f);
						P.Round(At - 6.f, BarY - 2.f, 12.f, 12.f, 6.f, Yours, Hex(0x080A09, 0.8f), 2.f);
						const FSlateFontInfo Micro = P.Font("Medium", 10.f);
						P.Text(X0, BarY + 21.f, TEXT("Under"), Micro, Dim);
						P.Text(X0 + Inner * 0.5f, BarY + 21.f, TEXT("On target"), Micro, Hex(0x7FD69A), EAlign::Centre);
						P.Text(Right, BarY + 21.f, TEXT("Over"), Micro, Dim, EAlign::Right);
					}
				}
			}

			// Top right: the plan, as blocks as tall as their target and coloured by zone, a cursor at
			// now, the next block with the time left in this one, and the workout key hints below.
			// When combined on small screens, the four ride numbers sit below the plan in the same panel.
			{
				// 370 leaves the HUD's 28-unit gap to the stats panel at 1280 wide.
				const float Wide = FMath::Min(370.f, W * 0.29f), PlanTall = bDone ? 130.f : 158.f;
				const float Tall = PlanTall + (bCombined ? CombinedStatsH + 2.f : 0.f);
				const float X = W - 20.f - Wide, Top = 20.f;
				const float X0 = X + 16.f, Inner = Wide - 32.f, Right = X0 + Inner;
				P.Panel(X, Top, Wide, Tall, 14.f);
				float Cx = Right;
				auto Chip = [&](const FString& Text, const FLinearColor& Fill, const FLinearColor& Colour)
				{
					const float Cw = P.DigitsWidth(Text, Label) + 14.f;
					Cx -= Cw;
					P.Round(Cx, Top + 12.f, Cw, 18.f, 5.f, Fill);
					P.Digits(Cx + 7.f, Top + 25.f, Text, Label, Colour);
					Cx -= 6.f;
				};
				Chip(FString::Printf(TEXT("%.0f%%"), Scale * 100.0), Faint, Ink);
				Chip(Pawn->bErg ? TEXT("ERG") : TEXT("ERG OFF"), Pawn->bErg ? FLinearColor(Accent.R, Accent.G, Accent.B, 0.2f) : Faint,
				     Pawn->bErg ? Accent : Dim);
				P.Text(X0, Top + 26.f, UTF8_TO_TCHAR(Plan.Name.c_str()), P.Font("Bold", 14.f), Ink);

				double Peak = 1.1;
				for (const Veloverse::FWorkoutStep& S : Plan.Steps)
				{
					Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End));
				}
				const float Foot = Top + 96.f, Room = 54.f, Col = 2.f;
				size_t Index = 0;
				double StepStart = 0.0;
				for (float Bx = 0.f; Bx < Inner; Bx += Col)
				{
					const double T = (Bx + Col * 0.5f) / Inner * Total;
					while (Index + 1 < Plan.Steps.size() && T >= StepStart + Plan.Steps[Index].Seconds)
					{
						StepStart += Plan.Steps[Index].Seconds;
						++Index;
					}
					const Veloverse::FWorkoutStep& S = Plan.Steps[Index];
					const double Share = S.bFree ? 0.5 : S.At(T - StepStart);
					const float Bar = FMath::Max(3.f, static_cast<float>(Share / Peak) * Room);
					const bool bPast = T < Player.Elapsed();
					const FLinearColor Colour = S.bFree ? Hex(0xF4F1EA, 0.3f)
					                                    : Hex(ZoneHex[Pawn->Zone(static_cast<float>(Share * Pawn->Ftp))], bPast ? 0.4f : 0.95f);
					P.Rect(X0 + Bx, Foot - Bar, Col, Bar, Colour);
				}
				const float Now = Inner * FMath::Clamp(static_cast<float>(Player.Elapsed() / Total), 0.f, 1.f);
				P.Rect(X0 + Now - 1.f, Foot - Room - 4.f, 2.f, Room + 6.f, FLinearColor::White);

				const float Line = Top + 118.f;
				if (!bDone)
				{
					float Nx = X0 + P.Text(X0, Line, TEXT("NEXT"), Label, Dim) + 8.f;
					if (const Veloverse::FWorkoutStep* Next = Player.NextStep())
					{
						P.Disc(Nx + 4.f, Line - 4.f, 4.f,
						       Next->bFree ? Ink : Hex(ZoneHex[Pawn->Zone(static_cast<float>(Next->Start * Scale * Pawn->Ftp))]));
						Nx += 14.f;
						Nx += P.Text(Nx, Line, Name(*Next), Strong, Ink) + 6.f;
						P.Digits(Nx, Line, Aim(*Next) + TEXT(" · ") + Short(Next->Seconds), Soft, Dim);
					}
					else
					{
						P.Text(Nx, Line, TEXT("The finish"), Strong, Ink);
					}
					P.Digits(Right, Line + 1.f, Short(Player.StepLeft()), P.Font("Bold", 16.f), Ink, EAlign::Right);

					// Workout key hints on one row across the foot of the intervals panel.
					const FSlateFontInfo KeyFont = P.Font("Bold", 11.f);
					float Kx = X0;
					const float Ky = Top + 130.f;
					auto Key = [&](const TCHAR* Cap)
					{
						const float Kw = FMath::Max(18.f, P.Width(Cap, KeyFont) + 10.f);
						P.Round(Kx, Ky, Kw, 18.f, 4.f, Hex(0xF4F1EA, 0.14f));
						P.Text(Kx + Kw * 0.5f, Ky + 13.f, Cap, KeyFont, Ink, EAlign::Centre);
						Kx += Kw + 4.f;
					};
					auto Says = [&](const TCHAR* What)
					{
						Kx += 2.f + P.Text(Kx + 2.f, Ky + 13.f, What, Soft, Dim) + 14.f;
					};
					Key(TEXT("["));
					Key(TEXT("]"));
					Says(TEXT("Intensity"));
					Key(TEXT("N"));
					Says(TEXT("Skip"));
					Key(TEXT("E"));
					Says(Pawn->bErg ? TEXT("ERG off") : TEXT("ERG on"));
				}
				else
				{
					P.Text(X0, Line, TEXT("DONE"), Label, Accent);
				}
				if (bCombined)
				{
					P.Rect(X0, Top + PlanTall, Inner, 1.f, Hex(0xF4F1EA, 0.12f));
					PaintCombinedStats(X0, Top + PlanTall + 2.f, Inner, 16.f);
				}
			}
		}

		// ---- Top middle: the ride so far (when not combined into the top-right panel) ----------------
		const float CenterLeftEnd = Corridor.LeftEnd;
		const float CenterRightStart = Corridor.RightStart;
		const float MaxCenterW = FMath::Max(220.f, Corridor.CorridorUnits);
		float CenterBottom = bCombined ? 12.f : 74.f;
		if (!bCombined)
		{
			const FSlateFontInfo Label = P.Font("Bold", 11.f, 0.08f);
			const FSlateFontInfo Value = P.Font("Bold", 20.f);
			const FSlateFontInfo Unit = P.Font("Medium", 13.f);
			// The font's digits are proportional ("1" is narrower than "0"), so a value measured as it
			// is made the panel breathe as the numbers changed (the user, 14 Nov). FPainter::Digits
			// draws them in equal cells (tabular figures), each column is as wide as its Room,
			// and each value sits right-aligned in that room, so the units stay put too.
			TArray<float> Widths, Rooms;
			for (const FRideStatItem& Item : RideItems)
			{
				Rooms.Add(FMath::Max(P.DigitsWidth(Item.Room, Value), P.DigitsWidth(Item.Value, Value)));
				const float V = Rooms.Last() + (Item.Unit.IsEmpty() ? 0.f : 3.f + P.Width(Item.Unit, Unit));
				Widths.Add(FMath::Max(P.Width(Item.Label, Label), V));
			}
			const float PadX = 22.f, GapX = 28.f;
			auto RowWidth = [&](int32 From, int32 To)
			{
				float Sum = PadX * 2.f + GapX * FMath::Max(To - From - 1, 0);
				for (int32 I = From; I < To; ++I)
				{
					Sum += Widths[I];
				}
				return Sum;
			};
			// Wrap into two balanced rows on narrower screens so it never collides with either side panel.
			const float SingleW = RowWidth(0, RideItems.Num());
			const bool bWrap = SingleW > MaxCenterW && RideItems.Num() >= 4;
			const int32 Split = bWrap ? (RideItems.Num() + 1) / 2 : RideItems.Num();
			const float Row1W = RowWidth(0, Split);
			const float Row2W = bWrap ? RowWidth(Split, RideItems.Num()) : 0.f;
			const float PanelW = FMath::Max(Row1W, Row2W);
			const float RowStep = 48.f;
			const float Tall = bWrap ? (54.f + RowStep) : 54.f;
			const float Y = 20.f;
			CenterBottom = Y + Tall;
			// Prefer true screen centre when it fits cleanly between both side panels; otherwise
			// centre within the corridor between them.
			const float IdealX = (W - PanelW) * 0.5f;
			const float X0 = (IdealX >= CenterLeftEnd && IdealX + PanelW <= CenterRightStart)
			                     ? IdealX
			                     : CenterLeftEnd + (MaxCenterW - PanelW) * 0.5f;
			P.Panel(X0, Y, PanelW, Tall, 12.f);
			auto DrawRow = [&](int32 From, int32 To, float RowW, float RowY)
			{
				float X = X0 + (PanelW - RowW) * 0.5f + PadX;
				for (int32 I = From; I < To; ++I)
				{
					const FRideStatItem& Item = RideItems[I];
					const float Mid = X + Widths[I] * 0.5f;
					P.Text(Mid, RowY + 19.f, Item.Label, Label, Dim, EAlign::Centre);
					const float UW = Item.Unit.IsEmpty() ? 0.f : 3.f + P.Width(Item.Unit, Unit);
					const float Left = Mid - (Rooms[I] + UW) * 0.5f;
					const float VX = Left + Rooms[I] - P.DigitsWidth(Item.Value, Value);
					P.Digits(VX, RowY + 43.f, Item.Value, Value, Ink);
					if (!Item.Unit.IsEmpty())
					{
						P.Text(Left + Rooms[I] + 3.f, RowY + 43.f, Item.Unit, Unit, Ink);
					}
					X += Widths[I] + GapX;
				}
			};
			DrawRow(0, Split, Row1W, Y);
			if (bWrap)
			{
				DrawRow(Split, RideItems.Num(), Row2W, Y + RowStep);
			}
		}

		// ---- Under the ride: the segment -------------------------------------------------------------
		// A climb coming up, the effort on it against the best (the ghost), or for a while after the top,
		// how it went. Hidden during a structured workout so it doesn't clutter the workout HUD.
		float PacerTop = CenterBottom + 8.f;
		if (!bWorkout)
		{
			const FSlateFontInfo Label = P.Font("Bold", 11.f, 0.08f);
			const FSlateFontInfo Name = P.Font("Bold", 16.f);
			const FSlateFontInfo Soft = P.Font("Medium", 13.f);
			const FLinearColor Ahead = Hex(0x3CCB7F), Behind = Hex(0xF0503C), Gold = Hex(0xF7D046);
			const float Wide = FMath::Clamp(MaxCenterW, 240.f, 420.f);
			const float Tall = 50.f;
			const float IdealX = (W - Wide) * 0.5f;
			const float X = (IdealX >= CenterLeftEnd && IdealX + Wide <= CenterRightStart)
			                    ? IdealX
			                    : CenterLeftEnd + (MaxCenterW - Wide) * 0.5f;
			const float Y = CenterBottom + 8.f;
			const float MaxNameW = FMath::Max(80.f, Wide * 0.48f);
			const TArray<FSegmentResult>& Results = Pawn->Segments.Results();
			const FSegmentResult* Recent =
				Results.Num() && Pawn->Elapsed - Results.Last().FinishedAt < 10.0 ? &Results.Last() : nullptr;
			const TOptional<FRideSegments::FLive> Live = Pawn->Segments.Live(Pawn->Distance / 100.0);
			if (Recent || Live)
			{
				PacerTop = Y + Tall + 8.f;
			}
			auto Time = [](double Seconds)
			{
				const int32 S = FMath::FloorToInt32(Seconds);
				return S >= 3600 ? Clock(static_cast<float>(Seconds)) : FString::Printf(TEXT("%d:%02d"), S / 60, S % 60);
			};
			if (Recent)
			{
				P.Panel(X, Y, Wide, Tall, 12.f);
				const bool bPr = Recent->Ranking.Pr(Recent->Effort.Seconds) || Recent->Ranking.Of == 1; // a first time sets the best
				P.Text(X + 16.f, Y + 19.f, bPr ? TEXT("NEW BEST") : TEXT("SEGMENT DONE"), Label, bPr ? Gold : Dim);
				P.Text(X + 16.f, Y + 41.f, P.Fit(Recent->Name, Name, MaxNameW), Name, Ink);
				FString Line = FString::Printf(TEXT("%s · %.0f W"), *Time(Recent->Effort.Seconds), Recent->Effort.AverageWatts);
				if (bPr && Recent->Ranking.PreviousBest)
				{
					Line += FString::Printf(TEXT(" · %.1f s faster"), *Recent->Ranking.PreviousBest - Recent->Effort.Seconds);
				}
				else if (!bPr)
				{
					Line += FString::Printf(TEXT(" · %d of %d"), Recent->Ranking.Rank, Recent->Ranking.Of);
				}
				P.Digits(X + Wide - 16.f, Y + 41.f, Line, Soft, bPr ? Gold : Ink, EAlign::Right);
			}
			else if (Live && Live->bOn)
			{
				P.Panel(X, Y, Wide, Tall, 12.f);
				P.Digits(X + 16.f, Y + 19.f, FString::Printf(TEXT("%s · %s TO GO"), *Live->Name.ToUpper(), *Km(static_cast<float>(Live->ToGo)).ToUpper()),
				         Label, Dim);
				P.Digits(X + 16.f, Y + 41.f, Time(Live->Elapsed), Name, Ink);
				if (Live->Gap)
				{
					const double Gap = *Live->Gap;
					const FString Text = FString::Printf(TEXT("%s%s vs best"), Gap <= 0.0 ? TEXT("-") : TEXT("+"),
					                                     FMath::Abs(Gap) < 60.0
					                                         ? *FString::Printf(TEXT("%.1f s"), FMath::Abs(Gap))
					                                         : *Time(FMath::Abs(Gap)));
					P.Digits(X + Wide - 16.f, Y + 41.f, Text, Name, Gap <= 0.0 ? Ahead : Behind, EAlign::Right);
				}
				else
				{
					P.Text(X + Wide - 16.f, Y + 41.f, TEXT("first time up"), Soft, Dim, EAlign::Right);
				}
				// How far up, a bar along the foot.
				const float Done = FMath::Clamp(static_cast<float>(1.0 - Live->ToGo / FMath::Max(Live->Length, 1.0)), 0.f, 1.f);
				P.Round(X + 12.f, Y + Tall - 5.f, (Wide - 24.f) * Done, 3.f, 1.5f, Accent);
			}
			else if (Live)
			{
				P.Panel(X, Y, Wide, Tall, 12.f);
				P.Digits(X + 16.f, Y + 19.f, FString::Printf(TEXT("SEGMENT IN %s"), *Km(static_cast<float>(Live->ToGo)).ToUpper()), Label, Accent);
				P.Text(X + 16.f, Y + 41.f, P.Fit(Live->Name, Name, MaxNameW), Name, Ink);
				FString Line = FString::Printf(TEXT("%s at %.1f%%"), *Km(static_cast<float>(Live->Length)), Live->Grade * 100.0);
				if (Live->Best)
				{
					Line += FString::Printf(TEXT(" · best %s"), *Time(*Live->Best));
				}
				P.Digits(X + Wide - 16.f, Y + 41.f, Line, Soft, Dim, EAlign::Right);
			}
		}

		// ---- Under telemetry / segment: RoboPacer or race pill (when active) ------------------------
		const bool bRace = Pawn->RaceActive();
		if (bRace || Pawn->PacerActive())
		{
			const double GapM = Pawn->PacerGapM();
			const float LeadIn = Pawn->PacerLeadInSeconds();
			const bool bLeadIn = LeadIn > 0.f;
			const bool bSweet = bRace || bLeadIn || FMath::Abs(GapM) <= 15.0;
			const bool bDraft = !bLeadIn && Pawn->PacerDraft() > 0.08f;
			const FString GapTxt = FMath::Abs(GapM) < 1.0
			                           ? FString(TEXT("ON WHEEL"))
			                           : FString::Printf(TEXT("%+.0f m"), GapM);
			const FString Body = bRace ? Pawn->RaceLine()
			                           : FString::Printf(TEXT("PACER %.1f W/kg  ·  %s"), Pawn->PacerWkg(), *GapTxt);
			const FSlateFontInfo PF = P.Font("Bold", 13.f, 0.06f);
			const FString TagTxt = bLeadIn ? FString::Printf(TEXT("ASSIST %ds"), FMath::CeilToInt(LeadIn))
			                       : Pawn->RaceBell() ? FString(TEXT("LAST LAP"))
			                               : (bDraft ? FString(TEXT("DRAFT")) : FString());
			const float TagW = TagTxt.IsEmpty() ? 0.f : (P.DigitsWidth(TagTxt, P.Font("Bold", 11.f)) + 20.f);
			const float PillW = P.DigitsWidth(Body, PF) + 32.f + (TagW > 0.f ? TagW + 8.f : 0.f);
			const float IdealPx = (W - PillW) * 0.5f;
			const float PillX = (IdealPx >= CenterLeftEnd && IdealPx + PillW <= CenterRightStart)
			                        ? IdealPx
			                        : CenterLeftEnd + (MaxCenterW - PillW) * 0.5f;
			const float PillY = PacerTop;
			P.Panel(PillX, PillY, PillW, 32.f, 10.f);
			if (bSweet)
			{
				P.Round(PillX, PillY, PillW, 32.f, 10.f, FLinearColor(0.f, 0.f, 0.f, 0.f),
				        FLinearColor(Accent.R, Accent.G, Accent.B, 0.65f), 1.5f);
			}
			P.Digits(PillX + 16.f, PillY + 21.f, Body, PF, bSweet ? Ink : Dim);
			if (TagW > 0.f)
			{
				const float Dx = PillX + PillW - 12.f - TagW;
				P.Round(Dx, PillY + 6.f, TagW, 20.f, 6.f, Accent);
				P.Digits(Dx + TagW * 0.5f, PillY + 20.f, TagTxt, P.Font("Bold", 11.f), BadgeText, EAlign::Centre);
			}

			// The result, held up for a while after the line; the pill keeps it.
			const Veloverse::FRaceState Race = bRace ? Pawn->RaceState() : Veloverse::FRaceState();
			if (Race.bFinished && Race.SinceS < 20.0)
			{
				const float CardW = 320.f, CardH = 150.f, CardX = (W - CardW) * 0.5f, CardY = PillY + 44.f;
				const float Mx = CardX + CardW * 0.5f;
				P.Panel(CardX, CardY, CardW, CardH, 14.f);
				P.Text(Mx, CardY + 28.f, TEXT("RACE RESULT"), P.Font("Bold", 11.f, 0.06f), Dim, EAlign::Centre);
				const FString Place = FString::Printf(TEXT("%s of %d"),
				                                      UTF8_TO_TCHAR(Veloverse::RacePlace(Race.Place).c_str()), Race.Of);
				P.Text(Mx, CardY + 70.f, Place, P.Font("Bold", 32.f), Accent, EAlign::Centre);
				P.Text(Mx, CardY + 104.f, UTF8_TO_TCHAR(Veloverse::RaceClock(Race.TimeS).c_str()), P.Font("Bold", 20.f),
				       Ink, EAlign::Centre);
				P.Text(Mx, CardY + 130.f, UTF8_TO_TCHAR(Veloverse::RaceGapLine(Race).c_str()), P.Font("Bold", 13.f), Dim,
				       EAlign::Centre);
			}
		}
		if (bCombined)
		{
			NoticeTop = (bRace || Pawn->PacerActive()) ? (PacerTop + 40.f) : PacerTop;
		}
	}

	// ---- Bottom left: Tab · Dock hint in Free Look even when HUD is hidden, fading out after idle --
	if (!Pawn->Profile.bHud && Pawn->FreeLookHint.Shown > 0.f)
	{
		const float A = Pawn->FreeLookHint.Shown;
		const FString Hint = TEXT("Tab · Dock");
		const FSlateFontInfo Font = P.Font("Bold", 11.f);
		const float Wide = P.Width(Hint, Font) + 28.f, Tall = 32.f, X = 20.f, Y = Dock.Floor - 20.f - Tall;
		P.Round(X, Y, Wide, Tall, 16.f, Hex(0x0E1110, 0.78f * A));
		P.Border(X, Y, Wide, Tall, 16.f, Hex(0xF4F1EA, 0.12f * A));
		P.Text(X + Wide * 0.5f, Y + 20.f, Hint, Font, WithAlpha(Ink, A), EAlign::Centre);
	}

	// ---- Bottom right edge: the map data's credits (ODbL asks for them on screen), HUD or not ----
	if (const Veloverse::FMapDef& Map = Pawn->CurrentMap(); Map.Credits && Map.Credits[0])
	{
		const FString Credits = UTF8_TO_TCHAR(Map.Credits);
		const FSlateFontInfo Font = P.Font("Medium", 9.f);
		const float Wide = P.Width(Credits, Font) + 12.f, X = W - 20.f - Wide;
		P.Panel(X, Dock.Floor - 17.f, Wide, 14.f, 4.f);
		P.Text(X + 6.f, Dock.Floor - 7.f, Credits, Font, Ink);
	}

	// ---- Bottom right: the frame rate, if the rider asked for it (Graphics), with or without the HUD --
	if (Pawn->Profile.bFps && FrameSeconds > 0.f)
	{
		const FString Text = FString::Printf(TEXT("%.0f FPS  ·  %.1f ms"), 1.f / FrameSeconds, FrameSeconds * 1000.f);
		const FSlateFontInfo Font = P.Font("Bold", 11.f);
		const float Wide = P.DigitsWidth(Text, Font) + 28.f, Tall = 32.f, X = W - 20.f - Wide, Y = Dock.Floor - 20.f - Tall;
		P.Panel(X, Y, Wide, Tall, 16.f);
		P.Digits(X + Wide * 0.5f, Y + 20.f, Text, Font, Ink, EAlign::Centre);
	}

	// ---- 1-way route complete celebration toast (continuing free ride) ---------------------------
	if (Pawn->RouteCompleteTimer > 0.f && !ARidePawn::Automated())
	{
		const float A = FMath::Clamp(Pawn->RouteCompleteTimer / 0.8f, 0.f, 1.f);
		const FString Banner = FString::Printf(TEXT("✓  %s Complete"), *Pawn->RouteCompleteTitle);
		const FSlateFontInfo BFont = P.Font("Bold", 13.f);
		const float BW = P.Width(Banner, BFont) + 36.f, BH = 38.f;
		const float BX = (W - BW) * 0.5f, BY = NoticeTop;
		P.Round(BX, BY, BW, BH, 19.f, Hex(0x0E1110, 0.86f * A));
		P.Border(BX, BY, BW, BH, 19.f, WithAlpha(Accent, 0.9f * A));
		P.Text(BX + BW * 0.5f, BY + 24.f, Banner, BFont, WithAlpha(Accent, A), EAlign::Centre);
	}

	// ---- The graphics offer (ARidePawn::TuneGraphics): a card that doesn't stop the ride ----
	if (Pawn->GraphicsOffer >= 0 && Pawn->GraphicsOfferTimer > 0.f && !Pawn->bPaused)
	{
		const float A = FMath::Clamp(Pawn->GraphicsOfferTimer / 0.8f, 0.f, 1.f) *
		                FMath::Clamp((15.f - Pawn->GraphicsOfferTimer) / 0.3f, 0.f, 1.f);
		const bool bDown = Pawn->GraphicsOffer < Pawn->Profile.GraphicsQuality;
		const FString Title = bDown
		    ? FString::Printf(TEXT("Running at %.0f fps on %s"), Pawn->GraphicsOfferFps,
		                      ARidePawn::QualityName(Pawn->Profile.GraphicsQuality))
		    : FString::Printf(TEXT("Your GPU has room: %.0f fps on %s"), Pawn->GraphicsOfferFps,
		                      ARidePawn::QualityName(Pawn->Profile.GraphicsQuality));
		const FString Ask = FString::Printf(TEXT("Switch to %s for a %s ride?"), ARidePawn::QualityName(Pawn->GraphicsOffer),
		                                    bDown ? TEXT("smoother") : TEXT("sharper"));
		const FString Keys = FString::Printf(TEXT("Enter  switch      Backspace  keep %s"),
		                                     ARidePawn::QualityName(Pawn->Profile.GraphicsQuality));
		const FSlateFontInfo TFont = P.Font("Bold", 15.f), SFont = P.Font("Medium", 14.f), KFont = P.Font("Bold", 12.f);
		const float CW = FMath::Max3(P.Width(Title, TFont), P.Width(Ask, SFont), P.Width(Keys, KFont)) + 48.f;
		const float CH = 104.f, CX = (W - CW) * 0.5f;
		const float CY = Pawn->RouteCompleteTimer > 0.f ? NoticeTop + 48.f : NoticeTop;
		P.Round(CX, CY, CW, CH, 16.f, Hex(0x0E1110, 0.9f * A));
		P.Border(CX, CY, CW, CH, 16.f, WithAlpha(Accent, 0.7f * A));
		P.Text(CX + 24.f, CY + 32.f, Title, TFont, WithAlpha(Ink, A));
		P.Text(CX + 24.f, CY + 58.f, Ask, SFont, WithAlpha(Ink, 0.8f * A));
		P.Text(CX + 24.f, CY + 86.f, Keys, KFont, WithAlpha(Accent, A));
		// How long the card stays, as a line along its foot.
		P.Rect(CX + 16.f, CY + CH - 4.f, (CW - 32.f) * (Pawn->GraphicsOfferTimer / 15.f), 2.f, WithAlpha(Accent, 0.5f * A));
	}

	// ---- The note when the graphics change, or the rider keeps them (ARidePawn::AnswerGraphicsOffer) ----
	if (Pawn->GraphicsNoteTimer > 0.f)
	{
		const float A = FMath::Clamp(Pawn->GraphicsNoteTimer / 0.8f, 0.f, 1.f);
		const FSlateFontInfo NFont = P.Font("Bold", 13.f);
		const float NW = P.Width(Pawn->GraphicsNote, NFont) + 36.f, NH = 38.f;
		const float NX = (W - NW) * 0.5f, NY = Pawn->RouteCompleteTimer > 0.f ? NoticeTop + 48.f : NoticeTop;
		P.Round(NX, NY, NW, NH, 19.f, Hex(0x0E1110, 0.86f * A));
		P.Border(NX, NY, NW, NH, 19.f, Hex(0xF4F1EA, 0.12f * A));
		P.Text(NX + NW * 0.5f, NY + 24.f, Pawn->GraphicsNote, NFont, WithAlpha(Ink, A), EAlign::Centre);
	}

	// ---- Junction turn selector: centred above the dock when approaching a multi-way junction ----
	if (Pawn->JunctionTurn.Upcoming.has_value() && !Pawn->bFinished && !ARidePawn::Automated())
	{
		PaintTurnBar(P, W, H, Dock.Shown, Accent);
	}

	// ---- Bottom middle: the dock, over everything ------------------------------------------------
	if (Dock.Shown > 0.f)
	{
		PaintDock(P, Dock, Accent);
	}
	// ---- Route-switch streaming curtain: holds until landscape grass actually settles, then fades out ----
	if (Pawn->RouteLoadTimer > 0.f)
	{
		const float Alpha = Pawn->bRouteLoadSettling ? 1.f : FMath::Clamp(Pawn->RouteLoadTimer / 0.65f, 0.f, 1.f);
		const float T = Pawn->RouteLoadElapsed;
		// Smooth asymptotic fill while grass streams in, snapping cleanly to 100% as it fades out.
		const float Progress = Pawn->bRouteLoadSettling
		    ? FMath::Clamp(0.10f + 0.84f * (1.f - FMath::Exp(-T * 0.55f)), 0.08f, 0.94f)
		    : 1.f;
		P.Rect(0.f, 0.f, W, H, Hex(0x0B0E0D, 0.96f * Alpha));
		const FString Title = Pawn->RouteLoadTitle.IsEmpty() ? FString(TEXT("Loading route")) : Pawn->RouteLoadTitle;
		P.Text(W * 0.5f, H * 0.44f, Title, P.Serif(38.f), WithAlpha(Ink, Alpha), EAlign::Centre);
		const float BarW = 320.f, BarH = 6.f;
		const float BarX = (W - BarW) * 0.5f, BarY = H * 0.44f + 30.f;
		P.Round(BarX, BarY, BarW, BarH, 3.f, Hex(0xF4F1EA, 0.14f * Alpha));
		const float FillW = BarW * Progress;
		P.Round(BarX, BarY, FillW, BarH, 3.f, WithAlpha(Accent, Alpha));
		if (Pawn->bRouteLoadSettling)
		{
			// Subtle travelling shimmer along the active bar so the rider sees live loading progress.
			const float ShimmerW = 64.f;
			const float Phase = FMath::Fmod(T * 1.15f, 1.f);
			const float Sx = BarX + FMath::Max(0.f, FillW - ShimmerW) * Phase;
			P.Round(Sx, BarY, FMath::Min(ShimmerW, FillW), BarH, 3.f, Hex(0xFFFFFF, 0.35f * Alpha));
		}
		const TCHAR* StageText = !Pawn->bRouteLoadSettling     ? TEXT("Ready")
		                       : Pawn->RouteLoadElapsed < 0.7f ? TEXT("Positioning on route...")
		                       : Pawn->RouteLoadLastGrass <= 0 ? TEXT("Loading terrain & foliage...")
		                                                       : TEXT("Growing roadside grass...");
		P.Text(W * 0.5f, BarY + 30.f, StageText, P.Font("Medium", 15.f), WithAlpha(VeloverseMenu::Soft, 0.85f * Alpha), EAlign::Centre);
	}
	return P.Layer;
}

void URideOverlay::PaintGraphs(const FPainter& P, float W, float H) const
{
	// Up to ten minutes across the whole foot of the screen, behind the dock: power as a line in the
	// colour of each moment's zone, heart rate as a red one on its own scale. Lines only, no labels
	// or backing; a faint dark under-stroke keeps them readable over bright ground. The ride starts
	// at the left and runs right; past ten minutes the oldest scrolls off the left (the user, 15 Nov).
	const ARidePawn* Pawn = Rider();
	const std::vector<Veloverse::FSample>& Samples = Pawn->Recorder.Samples();
	if (Samples.size() < 2)
	{
		return;
	}
	constexpr double Window = 600.0;
	const float PlotTop = H - Veloverse::FDockLayout::GraphsTall + 18.f, PlotFoot = H - 6.f, PlotTall = PlotFoot - PlotTop;
	const double Now = Samples.back().Seconds;
	double Peak = Pawn->Ftp * 1.5, HrLo = 1e9, HrHi = 0.0;
	size_t First = Samples.size();
	while (First > 0 && Now - Samples[First - 1].Seconds < Window)
	{
		--First;
		const Veloverse::FSample& S = Samples[First];
		Peak = FMath::Max(Peak, S.Watts);
		if (S.HeartRate > 0.0)
		{
			HrLo = FMath::Min(HrLo, S.HeartRate);
			HrHi = FMath::Max(HrHi, S.HeartRate);
		}
	}
	const double Start = FMath::Max(Samples.front().Seconds, Now - Window);
	auto XAt = [&](double Seconds) { return static_cast<float>((Seconds - Start) / Window) * W; };
	auto Stroke = [&](const TArray<FVector2f>& Line, const FLinearColor& Colour)
	{
		if (Line.Num() > 1)
		{
			P.Lines(Line, Hex(0x080A09, 0.35f), 3.f);
			P.Lines(Line, Colour, 1.5f);
		}
	};
	// Power, in runs of one zone: each step takes the zone of the sample it ends at, and a run
	// shares its first point with the last one's end, so the line stays unbroken.
	auto PowerAt = [&](const Veloverse::FSample& S)
	{ return FVector2f(XAt(S.Seconds), PlotFoot - PlotTall * static_cast<float>(FMath::Clamp(S.Watts / Peak, 0.0, 1.0))); };
	TArray<FVector2f> Run;
	int32 RunZone = -1;
	for (size_t I = First; I < Samples.size(); ++I)
	{
		const Veloverse::FSample& S = Samples[I];
		const int32 Zone = Pawn->Zone(static_cast<float>(S.Watts));
		if (Zone != RunZone && Run.Num() > 0)
		{
			const FVector2f Joint = Run.Last();
			if (Run.Num() > 1)
			{
				Stroke(Run, Hex(ZoneHex[RunZone]));
			}
			Run.Reset();
			Run.Add(Joint);
		}
		RunZone = Zone;
		Run.Add(PowerAt(S));
	}
	if (RunZone >= 0)
	{
		Stroke(Run, Hex(ZoneHex[RunZone]));
	}
	if (HrHi > 0.0)
	{
		// Its own scale, from a little under the lowest to a little over the highest.
		const double Lo = FMath::Max(40.0, HrLo - 10.0), Hi = FMath::Max(HrHi + 10.0, Lo + 40.0);
		TArray<FVector2f> Heart;
		for (size_t I = First; I < Samples.size(); ++I)
		{
			const Veloverse::FSample& S = Samples[I];
			if (S.HeartRate > 0.0)
			{
				Heart.Add({XAt(S.Seconds), PlotFoot - PlotTall * static_cast<float>((S.HeartRate - Lo) / (Hi - Lo))});
			}
		}
		Stroke(Heart, VeloverseMenu::Heart);
	}
}

void URideOverlay::PaintDock(const FPainter& P, const Veloverse::FDockLayout& L, const FLinearColor& Accent) const
{
	using Veloverse::EDock;
	namespace Icons = VeloverseMenu::Icons;
	const ARidePawn* Pawn = Rider();
	const float A = L.Shown;
	P.Round(L.Panel.X, L.Panel.Y, L.Panel.W, L.Panel.H, 16.f, Hex(0x0E1110, 0.78f * A));
	P.Border(L.Panel.X, L.Panel.Y, L.Panel.W, L.Panel.H, 16.f, Hex(0xF4F1EA, 0.12f * A));
	const TArray<ERideView> Views = Pawn->Views();
	const TCHAR* ViewNames[] = {TEXT("Eyes"), TEXT("Over the bars"), TEXT("Behind"), TEXT("Dolly")};
	const TCHAR* MotionNames[] = {TEXT("Off"), TEXT("Low"), TEXT("Medium"), TEXT("High")};
	const TCHAR* TimeNames[] = {TEXT("Auto"), TEXT("Morning"), TEXT("Midday"), TEXT("Evening"), TEXT("Night")};
	const TCHAR* WeatherNames[] = {TEXT("Auto"), TEXT("Clear"), TEXT("Overcast"), TEXT("Rain")};
	const int32 MotionLvl = Pawn->Profile.MotionLevel();
	const int32 TimeIdx = FMath::Clamp(Pawn->Profile.TimeOfDay, 0, 4);
	const int32 WeatherIdx = FMath::Clamp(ARidePawn::Automated() ? 0 : Pawn->Profile.Weather, 0, 3);
	const bool bRain = WeatherIdx == 3 || (WeatherIdx == 0 && Pawn->CurrentRain > 0.3f);
	struct FButton
	{
		const TCHAR* Icon;
		FString Name;
		const TCHAR* Key;
		bool bOn, bDim;
	};
	const FButton Buttons[Veloverse::DockCount] = {
		{Icons::Eye, FString::Printf(TEXT("View: %s"), ViewNames[static_cast<int32>(Pawn->View())]), TEXT("V"), false, Views.Num() < 2},
		{Icons::Bike, FString::Printf(TEXT("Motion: %s"), MotionNames[MotionLvl]), TEXT("M"), MotionLvl > 0, false},
		{Icons::Pulse, TEXT("Graphs"), TEXT("G"), Pawn->Profile.bGraphs, false},
		{Icons::Hud, TEXT("HUD"), TEXT("H"), Pawn->Profile.bHud, false},
		{Icons::Sun, FString::Printf(TEXT("Daytime: %s"), TimeNames[TimeIdx]), TEXT("T"), TimeIdx > 0, false},
		{bRain ? Icons::CloudRain : Icons::Cloud, FString::Printf(TEXT("Weather: %s"), WeatherNames[WeatherIdx]), TEXT("C"), WeatherIdx > 0, false},
		{Icons::Route, TEXT("Change route"), TEXT("R"), false, false},
		{Icons::Move, TEXT("Free look"), TEXT("Tab"), Pawn->bFreeLook, false},
		{Icons::Pause, TEXT("Pause"), TEXT("Esc"), false, false},
	};
	for (int32 I = 0; I < Veloverse::DockCount; ++I)
	{
		const Veloverse::FDockBox& B = L.Buttons[I];
		const FButton& Each = Buttons[I];
		const bool bHover = Pawn->DockHover == I;
		if (Each.bOn || bHover)
		{
			const FLinearColor Fill = Each.bOn ? WithAlpha(Accent, (bHover ? 0.3f : 0.2f) * A) : Hex(0xF4F1EA, 0.12f * A);
			P.Round(B.X, B.Y, B.W, B.H, 12.f, Fill);
		}
		const FLinearColor Colour =
			Each.bOn ? WithAlpha(Accent, A) : Hex(0xF4F1EA, (Each.bDim ? 0.35f : bHover ? 1.f : 0.82f) * A);
		P.Icon(Each.Icon, B.X + (B.W - 22.f) * 0.5f, B.Y + (B.H - 22.f) * 0.5f, 22.f, Colour);
	}
	// The hovered button's name and key, over it.
	if (L.Shown >= 0.6f && Pawn->DockHover >= 0 && Pawn->DockHover < Veloverse::DockCount)
	{
		const FButton& Each = Buttons[Pawn->DockHover];
		const Veloverse::FDockBox& B = L.Buttons[Pawn->DockHover];
		const FSlateFontInfo Font = P.Font("Bold", 12.f), KeyFont = P.Font("Bold", 10.f);
		const float NameW = P.Width(Each.Name, Font), KeyW = P.Width(Each.Key, KeyFont) + 10.f;
		const float Wide = 12.f + NameW + 8.f + KeyW + 8.f, Tall = 28.f;
		const float X = B.X + B.W * 0.5f - Wide * 0.5f; // the dock is centred, so this stays on screen
		const float Y = L.Panel.Y - 8.f - Tall;
		P.Round(X, Y, Wide, Tall, 8.f, Hex(0x0E1110, 0.9f * A));
		P.Text(X + 12.f, Y + 18.5f, Each.Name, Font, Hex(0xF4F1EA, A));
		P.Round(X + 12.f + NameW + 8.f, Y + 6.f, KeyW, 16.f, 4.f, Hex(0xF4F1EA, 0.16f * A));
		P.Text(X + 12.f + NameW + 8.f + KeyW * 0.5f, Y + 18.f, Each.Key, KeyFont, Hex(0xF4F1EA, 0.85f * A), EAlign::Centre);
	}
}

void URideOverlay::PaintTurnBar(const FPainter& P, float W, float H, float DockShown,
                                const FLinearColor& Accent) const
{
	const ARidePawn* Pawn = Rider();
	if (!Pawn || !Pawn->JunctionTurn.Upcoming.has_value())
	{
		return;
	}
	const Veloverse::FUpcomingJunction& J = *Pawn->JunctionTurn.Upcoming;
	const Veloverse::FTurnBarLayout T =
		Veloverse::LayoutTurnBar(W, H, static_cast<int>(J.Options.size()), DockShown, Pawn->Profile.bGraphs);
	if (T.Count <= 0)
	{
		return;
	}
	// Outer frosted card
	P.Round(T.Panel.X, T.Panel.Y, T.Panel.W, T.Panel.H, 16.f, Hex(0x0E1110, 0.84f));
	P.Border(T.Panel.X, T.Panel.Y, T.Panel.W, T.Panel.H, 16.f, Hex(0xF4F1EA, 0.16f));

	// Header: "<Junction Name> · <Dist> m" on left, "← / →  turn" hint on right
	const FSlateFontInfo HeadFont = P.Font("Bold", 11.f);
	const FSlateFontInfo HintFont = P.Font("Regular", 10.f);
	const FString JName = UTF8_TO_TCHAR(J.NodeName.c_str());
	const int32 DistM = FMath::Max(0, FMath::RoundToInt(J.DistToJunctionM));
	const FString Head = FString::Printf(TEXT("%s  ·  %d m"), *JName.ToUpper(), DistM);
	const float HeaderY = T.Panel.Y + Veloverse::FTurnBarLayout::Pad + 14.f;
	P.Digits(T.Panel.X + Veloverse::FTurnBarLayout::Pad + 4.f, HeaderY, Head, HeadFont, Hex(0xF4F1EA, 0.90f));
	P.Text(T.Panel.X + T.Panel.W - Veloverse::FTurnBarLayout::Pad - 4.f, HeaderY, TEXT("← / →  or click"), HintFont,
	       Hex(0xF4F1EA, 0.52f), EAlign::Right);

	// Turn option pills (sorted left-to-right by AngleDeg)
	const FSlateFontInfo DirFont = P.Font("Bold", 12.f);
	const FSlateFontInfo SubFont = P.Font("Regular", 10.f);
	for (int32 I = 0; I < T.Count; ++I)
	{
		const Veloverse::FTurnOption& Opt = J.Options[I];
		const Veloverse::FDockBox& Box = T.Pills[I];
		const bool bSel = Pawn->SelectedTurnIndex() == I;
		const bool bHover = Pawn->TurnHover == I;

		const FLinearColor Fill = bSel    ? WithAlpha(Accent, 0.28f)
		                        : bHover  ? Hex(0xF4F1EA, 0.14f)
		                                  : Hex(0xF4F1EA, 0.06f);
		const FLinearColor Edge = bSel    ? WithAlpha(Accent, 0.92f)
		                        : bHover  ? Hex(0xF4F1EA, 0.35f)
		                                  : Hex(0xF4F1EA, 0.12f);
		P.Round(Box.X, Box.Y, Box.W, Box.H, 10.f, Fill);
		P.Border(Box.X, Box.Y, Box.W, Box.H, 10.f, Edge);

		const TCHAR* Arrow = Opt.AngleDeg < -20.0 ? TEXT("←") : Opt.AngleDeg > 20.0 ? TEXT("→") : TEXT("↑");
		FString Dest = UTF8_TO_TCHAR(Opt.DestName.c_str());
		if (Dest.Len() > 14)
		{
			Dest = Dest.Left(13) + TEXT("…");
		}
		const FString Line1 = FString::Printf(TEXT("%s  %s"), Arrow, *Dest);
		const FLinearColor MainCol = bSel ? WithAlpha(Accent, 1.f) : Hex(0xF4F1EA, 0.92f);
		P.Text(Box.X + Box.W * 0.5f, Box.Y + 19.f, Line1, DirFont, MainCol, EAlign::Centre);

		FString Sub;
		if (Opt.bOnRoute)
		{
			Sub = FMath::Abs(Opt.GradePct) >= 1.5
				? FString::Printf(TEXT("Route · %+.0f%%"), Opt.GradePct)
				: FString(TEXT("On route"));
		}
		else
		{
			Sub = FMath::Abs(Opt.GradePct) >= 1.5
				? FString::Printf(TEXT("Turn · %+.0f%%"), Opt.GradePct)
				: FString(TEXT("Turn off"));
		}
		P.Digits(Box.X + Box.W * 0.5f, Box.Y + 35.f, Sub, SubFont, Hex(0xF4F1EA, bSel ? 0.85f : 0.58f), EAlign::Centre);
	}
}
