// The menus' palette and controls, shared by RideMenu.cpp (state and input) and RideMenuPages.cpp
// (the pages): the design canvas's colours, and buttons, choices and sliders that paint
// themselves and add their hit boxes.
#pragma once

#include "CoreMinimal.h"
#include "MapDef.h"
#include "NumberFormat.h"
#include "RideMenu.h"
#include "SlatePainter.h"

namespace VeloverseMenu
{
using namespace VeloversePaint;

inline constexpr const TCHAR* DocsUrl = TEXT("https://veloverse.app/");
inline constexpr const TCHAR* StravaHelpUrl = TEXT("https://veloverse.app/strava.html");
inline constexpr const TCHAR* PhoneHelpUrl = TEXT("https://veloverse.app/phone.html");

inline const FLinearColor Ink = Hex(0xF3EEE4);
inline const FLinearColor Muted = Hex(0xBDB6A8);
inline const FLinearColor Soft = Hex(0xD6D0C4);
inline const FLinearColor Faint = Hex(0xA9A294);
inline const FLinearColor Night = Hex(0x080A09); // the shade over the world
inline const FLinearColor Ok = Hex(0x7FD69A);
inline const FLinearColor Sky = Hex(0x7CD0FF);
inline const FLinearColor Heart = Hex(0xF0503C);
inline const FLinearColor Fatigue = Hex(0xC99AF7);

inline FLinearColor InkA(float Alpha) { return WithAlpha(Ink, Alpha); }

inline const uint32 ZoneHex[7] = {0xA7B0BA, 0x4FA3F7, 0x3CCB7F, 0xF7D046, 0xFF9A3C, 0xF0503C, 0xB86CF5};
inline const TCHAR* const ZoneNames[7] = {TEXT("Recovery"), TEXT("Endurance"), TEXT("Tempo"), TEXT("Threshold"),
                                          TEXT("VO2 max"),  TEXT("Anaerobic"), TEXT("Sprint")};
inline const uint32 HeartHex[5] = {0xA7B0BA, 0x4FA3F7, 0x3CCB7F, 0xFF9A3C, 0xF0503C};
inline const TCHAR* const HeartNames[5] = {TEXT("Z1 Easy"), TEXT("Z2 Steady"), TEXT("Z3 Moderate"), TEXT("Z4 Hard"),
                                           TEXT("Z5 Max")};

// Region colours and display labels come from the active map definition (MapDef.h).
inline FLinearColor IslandColour(const FString& Name, const Veloverse::FMapDef& Map = Veloverse::Maps::DefaultMap())
{
	const uint32 Fallback = 0xBDB6A8; // Muted
	const uint32 Colour = Veloverse::Maps::RegionColourHex(Map, TCHAR_TO_UTF8(*Name), Fallback);
	return Colour == Fallback ? Muted : Hex(Colour);
}
inline FString IslandLabel(const FString& Name, const Veloverse::FMapDef& Map = Veloverse::Maps::DefaultMap())
{
	const std::string Out = Veloverse::Maps::RegionLabel(Map, TCHAR_TO_UTF8(*Name));
	return UTF8_TO_TCHAR(Out.c_str());
}

// The design's icons: Lucide's (lucide.dev, ISC; Fonts/Lucide.ttf, lucide-static 0.460.0), each a
// glyph of its icon font. Drawn as text, they are anti-aliased and joined cleanly at any size and
// alpha; the old stroked paths notched at the corners whenever they faded (the dock).
namespace Icons
{
inline const TCHAR* Back = TEXT("\uE04C"); // arrow-left
inline const TCHAR* Arrow = TEXT("\uE04D"); // arrow-right
inline const TCHAR* Chevron = TEXT("\uE073"); // chevron-right
inline const TCHAR* ChevronLeft = TEXT("\uE072"); // chevron-left
inline const TCHAR* Route = TEXT("\uE543"); // route
inline const TCHAR* Stats = TEXT("\uE2A3"); // chart-column
inline const TCHAR* Workout = TEXT("\uE1E0"); // timer
inline const TCHAR* Signal = TEXT("\uE146"); // radio
inline const TCHAR* Gear = TEXT("\uE158"); // settings
inline const TCHAR* Leave = TEXT("\uE144"); // power
inline const TCHAR* Exit = TEXT("\uE112"); // log-out (door with exit arrow)
inline const TCHAR* Bluetooth = TEXT("\uE060"); // bluetooth
inline const TCHAR* Trainer = TEXT("\uE4E6"); // circle-gauge
inline const TCHAR* HeartIcon = TEXT("\uE0F5"); // heart
inline const TCHAR* Bolt = TEXT("\uE1B4"); // zap
inline const TCHAR* Cadence = TEXT("\uE14D"); // rotate-cw
inline const TCHAR* Check = TEXT("\uE070"); // check
inline const TCHAR* Download = TEXT("\uE0B6"); // download
inline const TCHAR* Screen = TEXT("\uE121"); // monitor
inline const TCHAR* Sliders = TEXT("\uE29A"); // sliders-horizontal
inline const TCHAR* Bike = TEXT("\uE1D2"); // bike
inline const TCHAR* Rider = TEXT("\uE19F"); // user
inline const TCHAR* Kit = TEXT("\uE1CA"); // shirt
inline const TCHAR* Globe = TEXT("\uE0EB"); // globe
inline const TCHAR* Lock = TEXT("\uE10F"); // lock
inline const TCHAR* Eye = TEXT("\uE0BE"); // eye
inline const TCHAR* Pulse = TEXT("\uE038"); // activity
inline const TCHAR* Hud = TEXT("\uE130"); // panels-top-left
inline const TCHAR* Move = TEXT("\uE53B"); // scan-eye
inline const TCHAR* Pause = TEXT("\uE132"); // pause
inline const TCHAR* Sun = TEXT("\uE17C"); // sun
inline const TCHAR* Cloud = TEXT("\uE08C"); // cloud
inline const TCHAR* CloudRain = TEXT("\uE092"); // cloud-rain
} // namespace Icons

// "1,140" or "1,924.5"
inline FString Thousands(double Value, int32 Places = 0)
{
	return UTF8_TO_TCHAR(Veloverse::FormatThousands(Value, Places).c_str());
}

// 1:02:03, or 4:05 under an hour.
inline FString Clock(double Seconds, bool bAlwaysHours = true)
{
	const int64 S = FMath::FloorToInt64(FMath::Max(Seconds, 0.0));
	if (!bAlwaysHours && S < 3600)
	{
		return FString::Printf(TEXT("%lld:%02lld"), S / 60, S % 60);
	}
	return FString::Printf(TEXT("%lld:%02lld:%02lld"), S / 3600, S / 60 % 60, S % 60);
}

// "212 W", or a dash for a ride too short to have it.
inline FString Watts(double W) { return W > 0.0 ? FString::Printf(TEXT("%.0f W"), W) : FString(TEXT("–")); }

inline const TCHAR* MonthName(int32 Month)
{
	static const TCHAR* Months[] = {TEXT("Jan"), TEXT("Feb"), TEXT("Mar"), TEXT("Apr"), TEXT("May"), TEXT("Jun"),
	                                TEXT("Jul"), TEXT("Aug"), TEXT("Sep"), TEXT("Oct"), TEXT("Nov"), TEXT("Dec")};
	return Months[FMath::Clamp(Month, 1, 12) - 1];
}

inline const TCHAR* DayName(const FDateTime& When)
{
	static const TCHAR* Days[] = {TEXT("Monday"), TEXT("Tuesday"), TEXT("Wednesday"), TEXT("Thursday"),
	                              TEXT("Friday"), TEXT("Saturday"), TEXT("Sunday")};
	return Days[static_cast<int32>(When.GetDayOfWeek())];
}

// "Today 18:20", "Yesterday 07:05", "Tue 11 Nov".
inline FString RideDay(const FDateTime& When)
{
	const FDateTime Today = FDateTime::Now().GetDate();
	if (When.GetDate() == Today)
	{
		return TEXT("Today ") + When.ToString(TEXT("%H:%M"));
	}
	if (When.GetDate() == Today - FTimespan::FromDays(1.0))
	{
		return TEXT("Yesterday ") + When.ToString(TEXT("%H:%M"));
	}
	return FString::Printf(TEXT("%.3s %d %s"), DayName(When), When.GetDay(), MonthName(When.GetMonth()));
}

// A baseline that centres text of size Px on Y.
inline float Mid(float Y, float Px) { return Y + 0.36f * Px; }

// Dark text on a light accent, light on a dark one.
inline FLinearColor TextOn(const FLinearColor& Fill)
{
	return Fill.GetLuminance() > 0.3f ? Hex(0x17130A) : Ink;
}

enum class EButton : uint8
{
	Primary, // filled with the accent
	Outline,
	Quiet, // no edge until hovered
};
} // namespace VeloverseMenu

struct URideMenu::FPaintContext
{
	const VeloversePaint::FPainter& P;
	URideMenu& Menu; // for the hits' actions
	ARidePawn* Pawn;
	float W; // the frame's width: 1920 at 16:9
	FLinearColor Accent, OnAccent;
	double Time; // seconds, for what pulses
	float Dt = 0.f; // seconds since the last paint, for what eases

	// How far Key has come towards hovered (bOn), 0 to 1: eased out over about 150 ms, quick to
	// start and gentle to settle. Once per hit per frame. The keys' focus moves without easing,
	// so stepping through the menu with them never lags.
	float Lift(const FString& Key, bool bOn) const
	{
		float& Value = Menu.Lifts.FindOrAdd(Key);
		Value = Menu.bKeys ? (bOn ? 1.f : 0.f) : FMath::Lerp(Value, bOn ? 1.f : 0.f, 1.f - FMath::Exp(-Dt / 0.05f));
		return Value;
	}
	float Lift(const FString& Key) const { return Lift(Key, Hot(Key)); }

	FHit& Hit(const FString& Key, float X, float Y, float Wd, float H) const
	{
		FHit& Out = Menu.Hits.AddDefaulted_GetRef();
		Out.Key = Key;
		Out.X = X;
		Out.Y = Y;
		Out.W = Wd;
		Out.H = H;
		return Out;
	}
	bool Hot(const FString& Key) const { return Menu.Hover == Key || (Menu.bKeys && Menu.Focus == Key); }
	// The keys' focus, drawn round what they'd press.
	void Ring(const FString& Key, float X, float Y, float Wd, float H, float R) const
	{
		if (Menu.bKeys && Menu.Focus == Key)
		{
			P.Border(X - 4.f, Y - 4.f, Wd + 8.f, H + 8.f, R + 4.f, VeloverseMenu::Ink, 2.f);
		}
	}

	// A panel as the boards draw them: a dark glass with a faint edge.
	void Panel(float X, float Y, float Wd, float H, float R = 16.f, float Alpha = 0.8f) const
	{
		P.Round(X, Y, Wd, H, R, VeloversePaint::Hex(0x0A0C0B, Alpha));
		P.Border(X, Y, Wd, H, R, VeloverseMenu::InkA(0.14f));
	}

	float ButtonWidth(const FString& Label, float Px, bool bIcon, float Pad = 28.f) const
	{
		return P.Width(Label, P.Font("Bold", Px)) + 2.f * Pad + (bIcon ? 30.f : 0.f);
	}

	// Draws a button's own icon in a square: its corner, size and colour.
	using FMark = TFunction<void(float X, float Y, float Size, const FLinearColor& Colour)>;

	void Button(const FString& Key, float X, float Y, float Wd, float H, const FString& Label,
	            VeloverseMenu::EButton Style, TFunction<void()> Click, const TCHAR* Icon = nullptr, float Px = 19.f,
	            bool bSerif = false, float R = 12.f, bool bIconAfter = false, const FMark& Mark = nullptr) const
	{
		using namespace VeloverseMenu;
		// Hovered, the button's plate grows 4% about its middle as it brightens. The words and icon
		// keep their size and place: scaling the font re-rasterised it every frame of the ease, so
		// the label swelled and shifted. The hit stays put, so the edge can't flicker under the pointer.
		Hit(Key, X, Y, Wd, H).OnClick = MoveTemp(Click);
		const float L = Lift(Key);
		const float Grow = 1.f + 0.04f * L;
		const float Gw = Wd * Grow, Gh = H * Grow, Gr = R * Grow;
		const float Gx = X - (Gw - Wd) * 0.5f, Gy = Y - (Gh - H) * 0.5f;
		FLinearColor Fg = Ink;
		switch (Style)
		{
		case EButton::Primary:
			P.Round(Gx, Gy, Gw, Gh, Gr, Accent * (1.f + 0.12f * L));
			Fg = OnAccent;
			break;
		case EButton::Outline:
			P.Round(Gx, Gy, Gw, Gh, Gr, InkA(0.1f * L));
			P.Border(Gx, Gy, Gw, Gh, Gr, InkA(0.28f + 0.14f * L));
			break;
		case EButton::Quiet:
			P.Round(Gx, Gy, Gw, Gh, Gr, InkA(0.1f * L));
			break;
		}
		const FSlateFontInfo F = bSerif ? P.Serif(Px) : P.Font(Style == EButton::Primary ? "Bold" : "Medium", Px);
		const float TextW = P.Width(Label, F);
		if (Mark)
		{
			// A choice with its own icon: that and the words from the left, so a list of them lines
			// up, and the way on at the right.
			const float MarkPx = 24.f, In = 18.f;
			Mark(X + In, Y + (H - MarkPx) * 0.5f, MarkPx, Fg);
			P.Text(X + In + MarkPx + 12.f, Mid(Y + H * 0.5f, Px), Label, F, Fg);
			if (Icon)
			{
				P.Icon(Icon, X + Wd - In - 22.f + 3.f * L, Y + (H - 22.f) * 0.5f, 22.f, Fg, 2.2f);
			}
			Ring(Key, Gx, Gy, Gw, Gh, Gr);
			return;
		}
		const float IconW = Icon ? 30.f : 0.f;
		const float Left = FMath::RoundToFloat(X + (Wd - TextW - IconW) * 0.5f);
		if (Icon)
		{
			// Before the words, or after them for a way on; an arrow after them leans on 3 px.
			const float IconPx = 22.f;
			P.Icon(Icon, bIconAfter ? Left + TextW + 8.f + 3.f * L : Left, Y + (H - IconPx) * 0.5f, IconPx, Fg, 2.2f);
		}
		P.Text(bIconAfter ? Left : Left + IconW, Mid(Y + H * 0.5f, Px), Label, F, Fg);
		Ring(Key, Gx, Gy, Gw, Gh, Gr);
	}

	// The round back button at the top left of every page but the start.
	void BackButton(TFunction<void()> Click) const
	{
		using namespace VeloverseMenu;
		const FString Key = TEXT("back");
		const float L = Lift(Key);
		const float Rad = 26.f * (1.f + 0.08f * L); // grows about its middle; the arrow stays put (the user, 15 Nov)
		P.Round(90.f - Rad, 74.f - Rad, 2.f * Rad, 2.f * Rad, Rad, InkA(0.12f * L));
		P.Border(90.f - Rad, 74.f - Rad, 2.f * Rad, 2.f * Rad, Rad, InkA(0.22f + 0.14f * L));
		P.Icon(Icons::Back, 78.f, 62.f, 24.f, Ink);
		Ring(Key, 64.f, 48.f, 52.f, 52.f, 26.f);
		Hit(Key, 64.f, 48.f, 52.f, 52.f).OnClick = MoveTemp(Click);
	}

	// A choice of a few, side by side, the chosen one filled: returns its width.
	float SegmentedWidth(const TArray<FString>& Options, float Px = 16.f, float MinW = 112.f) const
	{
		float Wd = 10.f;
		for (const FString& O : Options)
		{
			Wd += FMath::Max(MinW, P.Width(O, P.Font("Bold", Px)) + 36.f);
		}
		return Wd;
	}
	float Segmented(const FString& Key, float X, float Y, const TArray<FString>& Options, int32 Chosen,
	                TFunction<void(int32)> Pick, float H = 48.f, float Px = 16.f, float MinW = 112.f,
	                bool bQuiet = false) const
	{
		using namespace VeloverseMenu;
		// bQuiet: the chosen one is a tint and an outline with bright text, not a solid chip.
		const float Wd = SegmentedWidth(Options, Px, MinW);
		// A dark track with a hairline, like the cards; a lighter slab read as a blue-grey tab (Gemini, h9za).
		P.Round(X, Y, Wd, H + 10.f, 12.f, InkA(0.03f));
		P.Border(X, Y, Wd, H + 10.f, 12.f, InkA(0.12f));
		float At = X + 5.f;
		const TSharedRef<TFunction<void(int32)>> Shared = MakeShared<TFunction<void(int32)>>(MoveTemp(Pick));
		const int32 Count = Options.Num();
		for (int32 I = 0; I < Count; ++I)
		{
			const FString Each = Key + FString::FromInt(I);
			const FSlateFontInfo F = P.Font("Bold", Px);
			const float Bw = FMath::Max(MinW, P.Width(Options[I], F) + 36.f);
			const bool bOn = I == Chosen;
			const float L = Lift(Each);
			if (bOn)
			{
				if (bQuiet)
				{
					P.Round(At, Y + 5.f, Bw, H, 8.f, WithAlpha(Accent, 0.16f));
					P.Border(At, Y + 5.f, Bw, H, 8.f, WithAlpha(Accent, 0.75f));
				}
				else
				{
					P.Round(At, Y + 5.f, Bw, H, 8.f, Accent);
				}
			}
			else if (L > 0.001f)
			{
				P.Round(At, Y + 5.f, Bw, H, 8.f, InkA(0.1f * L));
			}
			P.Text(At + Bw * 0.5f, Mid(Y + 5.f + H * 0.5f, Px), Options[I], F, bOn && !bQuiet ? OnAccent : Ink, EAlign::Centre);
			Ring(Each, At, Y + 5.f, Bw, H, 8.f);
			FHit& Out = Hit(Each, At, Y + 5.f, Bw, H);
			Out.OnClick = [Shared, I] { (*Shared)(I); };
			const int32 From = Chosen >= 0 ? Chosen : I;
			const int32 LeftTo = FMath::Max(From - 1, 0);
			const int32 RightTo = FMath::Min(From + 1, Count - 1);
			URideMenu* M = &Menu;
			Out.OnLeft = [M, Key, Shared, LeftTo]
			{
				M->Focus = Key + FString::FromInt(LeftTo);
				(*Shared)(LeftTo);
			};
			Out.OnRight = [M, Key, Shared, RightTo]
			{
				M->Focus = Key + FString::FromInt(RightTo);
				(*Shared)(RightTo);
			};
			At += Bw;
		}
		return Wd;
	}

	// A slider over Wd with its value written after it; Set takes the share along the track.
	// FixedBox, when given, is the room kept for the value, whose digits are then fixed-width.
	void Slider(const FString& Key, float X, float Cy, float Wd, float Share, const FString& Value,
	            TFunction<void(float)> Set, TFunction<void(int32)> Step, float FixedBox = 0.f) const
	{
		using namespace VeloverseMenu;
		const float Track = Wd - (FixedBox > 0.f ? FixedBox : 106.f);
		Share = FMath::Clamp(Share, 0.f, 1.f);
		const bool bHot = Hot(Key) || Menu.Dragging == Key;
		P.Round(X, Cy - 3.f, Track, 6.f, 3.f, InkA(0.14f));
		P.Round(X, Cy - 3.f, FMath::Max(Track * Share, 6.f), 6.f, 3.f, Accent);
		P.Disc(X + Track * Share, Cy, 10.f + 3.f * Lift(Key, bHot), Ink);
		if (FixedBox > 0.f)
		{
			P.Digits(X + Wd, Mid(Cy, 18.f), Value, P.Font("Bold", 18.f), Ink, EAlign::Right);
		}
		else
		{
			P.Text(X + Wd, Mid(Cy, 18.f), Value, P.Font("Bold", 18.f), Ink, EAlign::Right);
		}
		Ring(Key, X - 12.f, Cy - 20.f, Track + 24.f, 40.f, 20.f);
		FHit& Out = Hit(Key, X - 12.f, Cy - 20.f, Track + 24.f, 40.f);
		const TSharedRef<TFunction<void(int32)>> Shared = MakeShared<TFunction<void(int32)>>(MoveTemp(Step));
		Out.OnDrag = [Set = MoveTemp(Set), Track](float At)
		{ Set(FMath::Clamp((At * (Track + 24.f) - 12.f) / Track, 0.f, 1.f)); };
		Out.OnLeft = [Shared] { (*Shared)(-1); };
		Out.OnRight = [Shared] { (*Shared)(1); };
	}
};
