// The menu's pages, painted from the design canvas's boards in a 1920x1080 frame (wider screens
// widen it: C.W). RideMenu.cpp keeps the state they show and runs what their hits do.
#include <algorithm>

#include "Algo/Reverse.h"
#include "GameFramework/GameUserSettings.h"
#include "HAL/FileManager.h"
#include "HAL/IConsoleManager.h"
#include "HAL/PlatformProcess.h"
#include "HAL/PlatformTime.h"
#include "Kismet/KismetSystemLibrary.h"
#include "Misc/FileHelper.h"
#include "Misc/Paths.h"
#include "Progress.h"
#include "RideMenu.h"
#include "SoundCredits.h"
#include "RideMenuStyle.h"
#include "RideStrava.h"
#include "TrainingPlan.h"
#include "RidePawn.h"
#include "RidePlayerController.h"
#include "RideTrack.h"
#include "ScreenResolutions.h"
#include "SharedRoute.h"
#include "Trainer.h"
#include "Units.h"
#include "WorkshopProvider.h"

using namespace VeloverseMenu;
namespace U = Veloverse::Units;

namespace
{
using FStops = TArray<TPair<float, FLinearColor>>;

// A small capital label, as the boards letter their names.
float Label(const FPainter& P, float X, float Y, const FString& Text, const FLinearColor& Colour = Muted,
            EAlign Align = EAlign::Left, float Px = 13.f)
{
	return P.Text(X, Y, Text.ToUpper(), P.Font("Bold", Px, 0.14f), Colour, Align);
}

// An island's name on a map, on a dark pill so it reads over snow, forest and route lines alike
// (Gemini, 28 Nov: Frostholm vanished on its own snow).
void MapLabel(const FPainter& P, float X, float Y, const FString& Text)
{
	const FSlateFontInfo F = P.Font("Bold", 13.f, 0.18f);
	const FString Up = Text.ToUpper();
	const float W = P.Width(Up, F);
	P.Round(X - W * 0.5f - 8.f, Y - 12.f, W + 16.f, 24.f, 6.f, WithAlpha(Night, 0.62f));
	P.Text(X, Mid(Y, 13.f), Up, F, InkA(0.9f), EAlign::Centre);
}

// A number, its unit after it smaller, and its name under it.
void Stat(const FPainter& P, float X, float Y, const FString& Value, const FString& Unit, const FString& Name,
          float Px = 40.f)
{
	const float Wd = P.Text(X, Y, Value, P.Font("Bold", Px), Ink);
	if (!Unit.IsEmpty())
	{
		P.Text(X + Wd + 6.f, Y, Unit, P.Font("Medium", Px * 0.42f), Muted);
	}
	Label(P, X, Y + 28.f, Name);
}

// A smooth line through points in X order: a monotone cubic (Fritsch-Carlson), so it never
// overshoots between them the way a plain spline would, sampled every Step px. Power curves only
// fall with duration, and drawn as straight segments they read as a stack of lines.
TArray<FVector2f> Smooth(const TArray<FVector2f>& Pts, float Step = 3.f)
{
	const int32 N = Pts.Num();
	if (N < 3)
	{
		return Pts;
	}
	TArray<float> D, M;
	D.SetNum(N - 1);
	M.SetNum(N);
	for (int32 I = 0; I < N - 1; ++I)
	{
		D[I] = (Pts[I + 1].Y - Pts[I].Y) / FMath::Max(Pts[I + 1].X - Pts[I].X, 1e-3f);
	}
	M[0] = D[0];
	M[N - 1] = D[N - 2];
	for (int32 I = 1; I < N - 1; ++I)
	{
		M[I] = D[I - 1] * D[I] <= 0.f ? 0.f : (D[I - 1] + D[I]) * 0.5f;
	}
	for (int32 I = 0; I < N - 1; ++I)
	{
		if (FMath::IsNearlyZero(D[I]))
		{
			M[I] = M[I + 1] = 0.f;
			continue;
		}
		const float A = M[I] / D[I], B = M[I + 1] / D[I], R = A * A + B * B;
		if (R > 9.f)
		{
			const float T = 3.f / FMath::Sqrt(R);
			M[I] = T * A * D[I];
			M[I + 1] = T * B * D[I];
		}
	}
	TArray<FVector2f> Out;
	for (int32 I = 0; I < N - 1; ++I)
	{
		const FVector2f P0 = Pts[I], P1 = Pts[I + 1];
		const float H = FMath::Max(P1.X - P0.X, 1e-3f);
		const int32 Steps = FMath::Max(1, FMath::CeilToInt32(H / Step));
		for (int32 K = 0; K < Steps; ++K)
		{
			const float T = K / static_cast<float>(Steps), T2 = T * T, T3 = T2 * T;
			const float Y = (2 * T3 - 3 * T2 + 1) * P0.Y + (T3 - 2 * T2 + T) * H * M[I] + (-2 * T3 + 3 * T2) * P1.Y +
			                (T3 - T2) * H * M[I + 1];
			Out.Add(FVector2f(P0.X + T * H, Y));
		}
	}
	Out.Add(Pts.Last());
	return Out;
}

// Values evenly across X..X+Wd, Lo at the bottom of the box and Hi at its top.
template <typename T>
TArray<FVector2f> Plot(const T& Values, int32 N, float X, float Y, float Wd, float H, double Lo, double Hi,
                       int32 From = 0, int32 To = -1)
{
	TArray<FVector2f> Out;
	To = To < 0 ? N - 1 : FMath::Min(To, N - 1);
	const double Span = FMath::Max(Hi - Lo, 1e-6);
	for (int32 I = FMath::Max(From, 0); I <= To; ++I)
	{
		const float Share = N > 1 ? static_cast<float>(I) / (N - 1) : 0.f;
		const float V = static_cast<float>((FMath::Clamp(static_cast<double>(Values[I]), Lo, Hi) - Lo) / Span);
		Out.Add(FVector2f(X + Wd * Share, Y + H * (1.f - V)));
	}
	return Out;
}

// The span of a trace's non-zero values.
void Range(const std::vector<double>& V, double& Lo, double& Hi)
{
	Lo = TNumericLimits<double>::Max();
	Hi = 0.0;
	for (const double X : V)
	{
		if (X > 0.0)
		{
			Lo = FMath::Min(Lo, X);
			Hi = FMath::Max(Hi, X);
		}
	}
	if (Hi <= 0.0)
	{
		Lo = 0.0;
	}
}

// The trainer as the start page and pause dialog name it, and whether power is coming from it.
FString TrainerStatus(const ARidePawn* Pawn, bool& bLive)
{
	bLive = false;
	const ITrainer* T = Pawn ? Pawn->CurrentTrainer() : nullptr;
	if (!T)
	{
		return TEXT("No trainer");
	}
	if (Pawn->TrainerSource == TEXT("keyboard"))
	{
		bLive = true;
		return TEXT("Keyboard");
	}
	for (const FSensor& S : T->Sensors())
	{
		if (S.bInUse && S.bConnected && S.Kind != FSensor::EKind::Heart)
		{
			bLive = true;
			return S.Name;
		}
	}
	const FString Problem = T->Problem();
	return Problem.IsEmpty() ? TEXT("Looking for a trainer") : Problem;
}

FString Hours(double Seconds)
{
	const int64 Minutes = FMath::FloorToInt64(Seconds / 60.0);
	return FString::Printf(TEXT("%lldh %02lldm"), Minutes / 60, Minutes % 60);
}

// The world dimmed under a page.
void Shade(const FPainter& P, float W, float Alpha) { P.Rect(0.f, 0.f, W, 1080.f, WithAlpha(Night, Alpha)); }

const TCHAR* const QualityNames[5] = {TEXT("Low"), TEXT("Medium"), TEXT("High"), TEXT("Epic"), TEXT("Cinematic")};

TArray<FString> Qualities()
{
	TArray<FString> Out;
	for (const TCHAR* Q : QualityNames)
	{
		Out.Add(Q);
	}
	return Out;
}

UGameUserSettings* Video() { return UGameUserSettings::GetGameUserSettings(); }
void Apply()
{
	Video()->ApplySettings(false);
	Video()->SaveSettings();
}

// The rider's numbers, on Settings -> Rider and the first run's welcome alike.
struct FRiderSlide
{
	const TCHAR* Key;
	const TCHAR* Name;
	const TCHAR* Hint;
	float Lo, Hi, Step;
	float FRideProfile::*Field; // or nullptr: the max heart rate, an int
	bool bTenths;               // shown to 0.1, else whole
	const TCHAR* Unit;
	bool bMass; // kilograms, shown and stepped in pounds under imperial
};
const FRiderSlide RiderSlides[] = {
	{TEXT("weight"), TEXT("Weight"), TEXT("Sets how hard the climbs feel"), 40.f, 150.f, 0.5f,
	 &FRideProfile::WeightKg, true, TEXT("kg"), true},
	{TEXT("ftp"), TEXT("FTP"), TEXT("The power you can hold for an hour"), 100.f, 450.f, 5.f, &FRideProfile::Ftp, false,
	 TEXT("W"), false},
	{TEXT("maxhr"), TEXT("Max heart rate"), TEXT("Sets the heart-rate zones"), 150.f, 215.f, 1.f, nullptr, false,
	 TEXT("bpm"), false},
	{TEXT("bike"), TEXT("Bike"), TEXT("The bike's weight"), 6.f, 20.f, 0.5f, &FRideProfile::BikeKg, true, TEXT("kg"),
	 true},
};
// The welcome asks for the first three; a hint for a rider who doesn't know the number. The FTP's
// is written in PaintSetUp, from the weight above it.
const TCHAR* const SetUpHints[] = {
	TEXT("Without the bike. Sets how hard the climbs feel"),
	TEXT(""),
	TEXT("Sets your heart-rate zones. If unsure, 220 minus your age"),
};
} // namespace

// ---- Shared --------------------------------------------------------------------------------------

void URideMenu::PaintHeader(FPaintContext& C, const FString& Title) const
{
	URideMenu* M = &C.Menu;
	C.BackButton([M] { M->GoBack(); });
	C.P.Text(140.f, Mid(74.f, 44.f), Title, C.P.Serif(44.f), Ink);
}

// ---- Start ---------------------------------------------------------------------------------------

void URideMenu::PaintStart(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	// The world stays bright on the right; the menu's side is shaded to read over it.
	FStops Across;
	Across.Emplace(0.f, WithAlpha(Night, 0.94f));
	Across.Emplace(0.3f, WithAlpha(Night, 0.78f));
	Across.Emplace(0.58f, WithAlpha(Night, 0.15f));
	Across.Emplace(0.7f, WithAlpha(Night, 0.f));
	Across.Emplace(1.f, WithAlpha(Night, 0.f));
	P.Gradient(0.f, 0.f, C.W, 1080.f, Across, true);
	FStops Down;
	Down.Emplace(0.f, WithAlpha(Night, 0.f));
	Down.Emplace(1.f, WithAlpha(Night, 0.7f));
	P.Gradient(0.f, 820.f, C.W, 260.f, Down, false);

	// Top right: the trainer and the rider's level, each a way in to its page.
	float Right = C.W - 64.f;
	if (Pawn)
	{
		const Veloverse::FLevel Level = Veloverse::LevelFor(Pawn->Profile.Xp);
		const FString Text = FString::Printf(TEXT("Level %d"), Level.Level);
		const float Wd = P.Width(Text, P.Font("Bold", 16.f)) + 40.f + 96.f;
		Right -= Wd;
		P.Round(Right, 48.f, Wd, 44.f, 22.f, WithAlpha(Night, 0.55f + 0.25f * C.Lift(TEXT("level"))));
		P.Border(Right, 48.f, Wd, 44.f, 22.f, InkA(0.16f));
		const float Tw = P.Text(Right + 20.f, Mid(70.f, 16.f), Text, P.Font("Bold", 16.f), Ink);
		P.Round(Right + 32.f + Tw, 67.f, 80.f, 6.f, 3.f, InkA(0.16f));
		P.Round(Right + 32.f + Tw, 67.f, FMath::Max(80.f * static_cast<float>(Level.Fraction()), 6.f), 6.f, 3.f,
		        C.Accent);
		C.Ring(TEXT("level"), Right, 48.f, Wd, 44.f, 22.f);
		C.Hit(TEXT("level"), Right, 48.f, Wd, 44.f).OnClick = [M]
		{
			M->Tab = ERideSettingsTab::Rider;
			M->Show(ERideMenuPage::Settings);
		};
		Right -= 12.f;
	}
	{
		bool bLive = false;
		const FString Status = TrainerStatus(Pawn, bLive);
		const float Wd = P.Width(Status, P.Font("Bold", 16.f)) + 76.f;
		Right -= Wd;
		P.Round(Right, 48.f, Wd, 44.f, 22.f, WithAlpha(Night, 0.55f + 0.25f * C.Lift(TEXT("trainer"))));
		P.Border(Right, 48.f, Wd, 44.f, 22.f, InkA(0.16f));
		P.Icon(Icons::Bluetooth, Right + 16.f, 60.f, 20.f, bLive ? Sky : Muted);
		P.Text(Right + 44.f, Mid(70.f, 16.f), Status, P.Font("Bold", 16.f), Ink);
		C.Ring(TEXT("trainer"), Right, 48.f, Wd, 44.f, 22.f);
		C.Hit(TEXT("trainer"), Right, 48.f, Wd, 44.f).OnClick = [M] { M->Show(ERideMenuPage::Sensors); };
	}

	// The title.
	P.Text(114.f, 238.f, TEXT("Veloverse"), P.Serif(104.f), Ink);

	// Ride: the route as it's set, from where it starts.
	const FRouteSurvey* Route = Pawn ? SurveyOf(Pawn->Track) : nullptr;
	{
		const FString Key = TEXT("ride");
		const float L = C.Lift(Key); // brightens, and its arrow leans on
		P.Round(120.f, 292.f, 560.f, 84.f, 14.f, C.Accent * (1.f + 0.12f * L));
		P.Text(150.f, 330.f, TEXT("Ride"), P.Serif(30.f), C.OnAccent);
		if (Route)
		{
			const FString Dist = Thousands(U::Long(Route->Km * 1000.0), 1) + TEXT(" ") + U::LongUnit();
			P.Text(150.f, 358.f,
			       P.Fit(FString::Printf(TEXT("Continue: %s · %s"), *Route->Title, *Dist), P.Font("Medium", 16.f),
			             430.f),
			       P.Font("Medium", 16.f), WithAlpha(C.OnAccent, 0.8f));
		}
		P.Icon(Icons::Arrow, 618.f + 6.f * L, 318.f, 32.f, C.OnAccent, 2.4f);
		C.Ring(Key, 120.f, 292.f, 560.f, 84.f, 14.f);
		C.Hit(Key, 120.f, 292.f, 560.f, 84.f).OnClick = [M] { M->StartRide(); };
	}

	// Active Training Plan quick-launch card (to the right of the primary menu on wide screens).
	if (Pawn && !Pawn->Profile.ActivePlanId.IsEmpty() && C.W >= 1220.f)
	{
		const std::vector<Veloverse::FTrainingPlan> Plans = Veloverse::BuiltInPlans();
		if (const Veloverse::FTrainingPlan* Pl =
		        Veloverse::FindPlan(Plans, TCHAR_TO_UTF8(*Pawn->Profile.ActivePlanId)))
		{
			const int32 TotalS = static_cast<int32>(Pl->Sessions.size());
			const int32 DoneS = Pawn->Profile.PlanCompletedCount(TotalS);
			const int32 NextIdx = Pawn->Profile.NextPlanSession(TotalS);
			const float Px = 724.f, Py = 292.f, Pw = FMath::Min(440.f, C.W - Px - 64.f), Ph = 148.f;
			P.Round(Px, Py, Pw, Ph, 14.f, WithAlpha(Night, 0.72f));
			P.Border(Px, Py, Pw, Ph, 14.f, WithAlpha(C.Accent, 0.35f));
			Label(P, Px + 22.f, Py + 26.f,
			      NextIdx < TotalS ? TEXT("Up next in your plan") : TEXT("Training plan complete"), C.Accent);
			const FString PTitle = UTF8_TO_TCHAR(Pl->Title.c_str());
			if (NextIdx < TotalS)
			{
				const Veloverse::FPlanSession& Next = Pl->Sessions[NextIdx];
				const FString WkName = UTF8_TO_TCHAR(Next.Workout.c_str());
				P.Text(Px + 22.f, Py + 56.f, P.Fit(WkName, P.Font("Bold", 22.f), Pw - 44.f), P.Font("Bold", 22.f), Ink);
				P.Text(Px + 22.f, Py + 80.f,
				       P.Fit(FString::Printf(TEXT("%s · Week %d · %d of %d done"), *PTitle, Next.Week, DoneS, TotalS),
				             P.Font("Medium", 14.f), Pw - 44.f),
				       P.Font("Medium", 14.f), Muted);
				const std::string TargetName = Next.Workout;
				const FString PlanId = UTF8_TO_TCHAR(Pl->Id.c_str());
				C.Button(TEXT("start_plan_wk"), Px + 22.f, Py + 96.f, Pw - 44.f, 38.f, TEXT("Start next workout"),
				         EButton::Outline,
				         [M, TargetName, PlanId, NextIdx]
				         {
					         ARidePawn* R = M->Rider();
					         if (!R)
					         {
						         return;
					         }
					         M->ReadWorkouts(R->Ftp);
					         for (const Veloverse::FWorkout& W : M->Workouts)
					         {
						         if (W.Name == TargetName)
						         {
							         R->WorkoutMode = ARidePawn::EWorkoutTrainerMode::Erg;
							         R->bErg = true;
							         R->Profile.bErg = true;
							         R->StartPlanWorkout(W, PlanId, NextIdx);
							         R->WorkoutBias = 0.f;
							         M->StartRide();
							         return;
						         }
					         }
					         M->WorkoutFilter = 7;
					         M->Show(ERideMenuPage::Workouts);
				         },
				         Icons::Workout, 15.f, false, 10.f);
			}
			else
			{
				P.Text(Px + 22.f, Py + 58.f, P.Fit(PTitle, P.Font("Bold", 22.f), Pw - 44.f), P.Font("Bold", 22.f), Ink);
				P.Text(Px + 22.f, Py + 84.f, FString::Printf(TEXT("All %d sessions completed"), TotalS),
				       P.Font("Medium", 14.f), Soft);
				C.Button(TEXT("pick_new_plan"), Px + 22.f, Py + 98.f, Pw - 44.f, 36.f, TEXT("Browse training plans"),
				         EButton::Outline,
				         [M]
				         {
					         M->WorkoutFilter = 7;
					         M->Show(ERideMenuPage::Workouts);
				         },
				         nullptr, 14.f, false, 10.f);
			}
		}
	}

	// The list under it. The trainer and sensors open from the chip at the top right, which shows
	// what's connected, so they aren't listed again here; workouts will have a page of their own.
	struct FItem
	{
		const TCHAR* Key;
		const TCHAR* Icon;
		FString Label, Value;
		TFunction<void()> Click;
	};
	const TArray<FItem> Items = {
		{TEXT("routes"), Icons::Route, TEXT("Choose a route"),
		 Route ? FString::Printf(TEXT("Now: %s"), *Route->Title) : FString::Printf(TEXT("%d routes"), Surveys.Num()),
		 [M] { M->Show(ERideMenuPage::Routes); }},
		{TEXT("workouts"), Icons::Workout, TEXT("Workouts"),
		 FString::Printf(TEXT("%d structured workouts · ERG, slope & free"), Workouts.Num()),
		 [M] { M->Show(ERideMenuPage::Workouts); }},
		{TEXT("rides"), Icons::Pulse, TEXT("Ride history"),
		 History.Num() == 0 ? TEXT("No saved rides yet")
		                    : FString::Printf(TEXT("%d saved %s"), History.Num(),
		                                      History.Num() == 1 ? TEXT("ride") : TEXT("rides")),
		 [M]
		 {
			 M->bFromStats = false;
			 M->ReadHistory();
			 M->ReviewRide(0);
			 M->Show(ERideMenuPage::Summary);
		 }},
		{TEXT("stats"), Icons::Stats, TEXT("Stats"),
		 Thousands(U::Long(Totals[0].Km * 1000.0), 0) + TEXT(" ") + U::LongUnit() + TEXT(" this week"),
		 [M] { M->Show(ERideMenuPage::Stats); }},
		{TEXT("kit"), Icons::Kit, TEXT("Kit"), TEXT("Outfits, helmet, bike and rider"),
		 [M] { M->Show(ERideMenuPage::Kit); }},
		{TEXT("settings"), Icons::Gear, TEXT("Settings"), TEXT("Rider, graphics, units"),
		 [M] { M->Show(ERideMenuPage::Settings); }},
		{TEXT("quit"), Icons::Leave, TEXT("Quit"), TEXT("Exit to desktop"), [M] { M->Controller()->Quit(); }},
	};
	constexpr float CardH = 58.f;
	float Y = 398.f;
	// The rider's own goal is progress, like the level: under the pills at the top right, or first
	// in the list on a screen too narrow for both.
	{
		constexpr float GoalW = 410.f;
		const float GoalX = C.W - 64.f - GoalW;
		if (GoalX >= 680.f + 44.f)
		{
			PaintGoalCard(C, GoalX, 104.f, GoalW);
		}
		else if (Pawn)
		{
			Y += PaintGoalCard(C, 120.f, Y, 560.f) + 8.f;
		}
	}
	for (const FItem& Item : Items)
	{
		// A card each, as the board has them: the icon, the name with a line under it, a chevron.
		const float L = C.Lift(Item.Key); // lights up, and its chevron leans on
		P.Round(120.f, Y, 560.f, CardH, 12.f, WithAlpha(Night, 0.42f + 0.2f * L));
		P.Border(120.f, Y, 560.f, CardH, 12.f, InkA(0.1f + 0.1f * L));
		P.Icon(Item.Icon, 144.f, Y + 15.f, 28.f, C.Accent, 1.8f);
		P.Text(192.f, Mid(Y + 20.f, 20.f), Item.Label, P.Font("Medium", 20.f), Ink);
		const FSlateFontInfo F = P.Font("Medium", 14.f);
		P.Text(192.f, Mid(Y + 42.f, 14.f), P.Fit(Item.Value, F, 400.f), F, Soft);
		P.Icon(Icons::Chevron, 680.f - 24.f - 20.f + 4.f * L, Y + 19.f, 20.f, InkA(0.4f + 0.6f * L), 2.f);
		C.Ring(Item.Key, 120.f, Y, 560.f, CardH, 12.f);
		C.Hit(Item.Key, 120.f, Y, 560.f, CardH).OnClick = Item.Click;
		Y += 66.f;
	}

	// The last ride, to look back at: its name and three numbers, as the board has it.
	if (History.Num() > 0)
	{
		const FRideEntry& E = History[0];
		const float Wd = 420.f, Ht = 214.f, X = C.W - 64.f - Wd, Top = 1080.f - 64.f - Ht;
		const FString Key = TEXT("last");
		const float L = C.Lift(Key);
		C.Panel(X, Top, Wd, Ht, 16.f, 0.78f + 0.12f * L);
		Label(P, X + 28.f, Top + 38.f, TEXT("Last ride · ") + RideDay(E.Started));
		P.Text(X + 28.f, Top + 80.f, P.Fit(E.Route.IsEmpty() ? FString(TEXT("Ride")) : E.Route, P.Serif(28.f), Wd - 56.f),
		       P.Serif(28.f), Ink);
		const FString Values[3] = {Thousands(U::Long(E.Summary.Metres), 1), Clock(E.Summary.Seconds, false),
		                           E.Summary.AverageWatts > 0.0 ? FString::Printf(TEXT("%.0f"), E.Summary.AverageWatts)
		                                                        : FString(TEXT("–"))};
		const FString Under[3] = {U::LongUnit(), TEXT("moving"), TEXT("avg W")};
		const float Cw = (Wd - 56.f) / 3.f;
		for (int32 I = 0; I < 3; ++I)
		{
			P.Text(X + 28.f + I * Cw, Top + 126.f, Values[I], P.Font("Bold", 24.f), Ink);
			P.Text(X + 28.f + I * Cw, Top + 148.f, Under[I], P.Font("Medium", 13.f), Muted);
		}
		P.Rect(X + 28.f, Top + 166.f, Wd - 56.f, 1.f, InkA(0.08f));
		P.Text(X + 28.f, Top + 194.f, TEXT("Review the ride"), P.Font("Bold", 16.f), C.Accent);
		P.Icon(Icons::Arrow, X + 28.f + P.Width(TEXT("Review the ride"), P.Font("Bold", 16.f)) + 8.f + 4.f * L, Top + 179.f, 20.f,
		       C.Accent);
		C.Ring(Key, X, Top, Wd, Ht, 16.f);
		C.Hit(Key, X, Top, Wd, Ht).OnClick = [M]
		{
			M->bFromStats = false;
			M->ReviewRide(0);
			M->Show(ERideMenuPage::Summary);
		};
	}
	P.Text(120.f, 1040.f, TEXT("Veloverse ") + Version, P.Font("Medium", 14.f), WithAlpha(Muted, 0.7f));
}

// ---- Choosing a route ----------------------------------------------------------------------------

const URideTrack* URideMenu::PreviewTrack(const ARidePawn* Pawn, int32 Chosen)
{
	if (!Pawn)
	{
		return nullptr;
	}
	const URideTrack* Base = Pawn->Routes.IsValidIndex(Chosen) ? Pawn->Routes[Chosen].Get() : Pawn->Track.Get();
	if (!bPendingReverse || !Base)
	{
		return Base;
	}
	if (PreviewReversedFor != Chosen || !PreviewReversedTrack)
	{
		PreviewReversedTrack = Base->Reversed(this);
		PreviewReversedFor = Chosen;
	}
	return PreviewReversedTrack;
}

void URideMenu::PaintRoutes(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.62f);
	PaintHeader(C, TEXT("Choose a route"));
	if (!Pawn)
	{
		return;
	}
	const int32 TrackChosen =
	    PendingRouteTrack.IsValid() ? Pawn->Routes.IndexOfByKey(PendingRouteTrack.Get()) : INDEX_NONE;
	const int32 InitialChosen = PendingRouteTrack.IsValid()
	                                ? (TrackChosen != INDEX_NONE ? TrackChosen : Pawn->RouteIndex())
	                                : ((PendingRoute != INDEX_NONE && Pawn->Routes.IsValidIndex(PendingRoute))
	                                       ? PendingRoute
	                                       : Pawn->RouteIndex());
	const bool bWorkshop = VeloverseWorkshop::Provider() != nullptr;

	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 640.f);
	const float ListW = FMath::Clamp(TotalW * 0.31f, 340.f, 600.f);
	const float ColGapMain = FMath::Clamp(TotalW * 0.03f, 24.f, 56.f);
	const float DetailX = Margin + ListW + ColGapMain;
	const float DetailW = FMath::Max(RightEdge - DetailX, 320.f);

	// Top right: map picker (only when >1 map is available and no ride is in progress), optional
	// Find routes button (only when a Workshop provider is active), and Make a route.
	float TopRightX = RightEdge;
	if (const URideTrack* Net = Pawn->RoadGraphTrack(); Net && !Net->NetNodes.IsEmpty())
	{
		const float Mw = C.ButtonWidth(TEXT("Make a route"), 15.f, true, 16.f);
		C.Button(TEXT("route_make"), RightEdge - Mw, 48.f, Mw, 42.f, TEXT("Make a route"), EButton::Outline,
		         [M]
		         {
			         M->EditingCustomLocalId = 0;
			         M->bReturnToShare = false;
			         M->OpenRouteBuilder();
		         },
		         Icons::Route, 15.f, false, 12.f);
		TopRightX = RightEdge - Mw - 16.f;
	}
	if (VeloverseWorkshop::Provider())
	{
		const float Bw = C.ButtonWidth(TEXT("Find routes"), 15.f, true, 16.f);
		C.Button(TEXT("route_browse"), TopRightX - Bw, 48.f, Bw, 42.f, TEXT("Find routes"), EButton::Outline,
		         [M]
		         {
			         if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
			         {
				         if (!W->IsAvailable())
				         {
					         M->SetIoStatus(W->UnavailableMessage(), 8.f);
					         UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse: %s"), *W->UnavailableMessage());
					         return;
				         }
				         W->Browse();
			         }
		         },
		         Icons::Globe, 15.f, false, 12.f);
		TopRightX -= Bw + 16.f;
	}
	if (!IoStatus.IsEmpty())
	{
		P.Text(RightEdge, 110.f, IoStatus, P.Font("Bold", 15.f), C.Accent, EAlign::Right);
	}
	if (!Pawn->bStarted || Pawn->bFinished)
	{
		const TArray<const Veloverse::FMapDef*> Maps = ARidePawn::AvailableMaps();
		if (Maps.Num() > 1)
		{
			TArray<FString> MapLabelsList;
			TArray<FString> MapIds;
			int32 ActiveMapIdx = 0;
			const FString ActiveId = Pawn->CurrentMapId();
			for (int32 I = 0; I < Maps.Num(); ++I)
			{
				const FString Id = UTF8_TO_TCHAR(Maps[I]->Id);
				MapIds.Add(Id);
				const FString Label = (Id.Equals(TEXT("inner_sound"), ESearchCase::IgnoreCase) && !ARidePawn::DevMapsEnabled())
				                          ? FString(TEXT("Inner Sound (Preview)"))
				                          : FString(UTF8_TO_TCHAR(Maps[I]->DisplayName));
				MapLabelsList.Add(Label);
				if (Id.Equals(ActiveId, ESearchCase::IgnoreCase))
				{
					ActiveMapIdx = I;
				}
			}
			const float PickerW = C.SegmentedWidth(MapLabelsList, 14.f, 96.f);
			C.Segmented(TEXT("route_map"), TopRightX - PickerW, 48.f, MapLabelsList, ActiveMapIdx,
			            [M, MapIds](int32 Pick)
			            {
				            if (MapIds.IsValidIndex(Pick) && M->Controller())
				            {
					            M->Controller()->SwitchMap(MapIds[Pick]);
				            }
			            },
			            32.f, 14.f, 96.f);
		}
	}

	// The list, sorted from shortest to longest so quick rides sit at the top.
	// Without a workshop provider there are only two tabs (Routes, My routes), unchanged from before.
	TArray<int32> Order;
	Order.Reserve(Pawn->Routes.Num());
	int32 FirstOf[2] = {INDEX_NONE, INDEX_NONE};
	int32 Mine = 0;
	for (int32 I = 0; I < Pawn->Routes.Num(); ++I)
	{
		if (!SurveyOf(Pawn->Routes[I]) || Pawn->IsSharedRoute(I))
		{
			continue;
		}
		Order.Add(I);
	}
	Order.Sort([this, Pawn](int32 A, int32 B)
	           {
		           const FRouteSurvey* SA = SurveyOf(Pawn->Routes[A]);
		           const FRouteSurvey* SB = SurveyOf(Pawn->Routes[B]);
		           return (SA ? SA->Km : 0.f) < (SB ? SB->Km : 0.f);
	           });
	for (const int32 I : Order)
	{
		const int32 T = Pawn->IsCustomRoute(I) ? 1 : 0;
		Mine += T;
		FirstOf[T] = FirstOf[T] == INDEX_NONE ? I : FirstOf[T];
	}
	const int32 SharedCount = bWorkshop ? Pawn->SharedRoutes.Num() : 0;
	const int32 ListTab = FMath::Clamp(RouteTab, 0, bWorkshop ? 2 : 1);
	if (ListTab != 2)
	{
		Order.RemoveAll([Pawn, ListTab](int32 I) { return (Pawn->IsCustomRoute(I) ? 1 : 0) != ListTab; });
	}
	TArray<int32> SharedOrder;
	if (bWorkshop)
	{
		SharedOrder.Reserve(SharedCount);
		for (int32 I = 0; I < SharedCount; ++I)
		{
			SharedOrder.Add(I);
		}
		SharedOrder.Sort([Pawn](int32 A, int32 B)
		                 {
			                 const auto& SA = Pawn->SharedRoutes[A];
			                 const auto& SB = Pawn->SharedRoutes[B];
			                 const bool bOkA = SA.Why == Veloverse::SharedRoute::EWhy::Ok;
			                 const bool bOkB = SB.Why == Veloverse::SharedRoute::EWhy::Ok;
			                 if (bOkA != bOkB)
			                 {
				                 return bOkA;
			                 }
			                 return bOkA ? (SA.Metres < SB.Metres) : (SA.Name < SB.Name);
		                 });
	}
	{
		TArray<FString> Tabs = {TEXT("Routes"),
		                        Mine > 0 ? FString::Printf(TEXT("My routes (%d)"), Mine) : FString(TEXT("My routes"))};
		if (bWorkshop)
		{
			Tabs.Add(SharedCount > 0 ? FString::Printf(TEXT("Shared (%d)"), SharedCount) : FString(TEXT("Shared")));
		}
		const int32 First0 = FirstOf[0], First1 = FirstOf[1];
		const int32 FirstShared = SharedOrder.IsEmpty() ? INDEX_NONE : SharedOrder[0];
		const float TabMinW = bWorkshop ? (ListW - 10.f) / 3.f : (ListW - 10.f) * 0.5f;
		const float TabPx = bWorkshop ? 15.f : 16.f;
		C.Segmented(TEXT("route_tab"), Margin, 136.f, Tabs, ListTab,
		            [M, First0, First1, FirstShared](int32 Pick)
		            {
			            if (M->RouteTab == Pick)
			            {
				            return;
			            }
			            M->RouteTab = Pick;
			            M->RouteListScroll = 0.f;
			            M->RouteListScrollFor = INDEX_NONE;
			            ARidePawn* R = M->Rider();
			            if (Pick == 2)
			            {
				            if (FirstShared != INDEX_NONE)
				            {
					            M->SelectPendingShared(FirstShared);
				            }
				            else
				            {
					            M->ClearPendingShared();
					            M->ClearPendingRoute();
				            }
				            return;
			            }
			            M->ClearPendingShared();
			            const int32 First = Pick == 0 ? First0 : First1;
			            if (First != INDEX_NONE && R && !R->bFinished)
			            {
				            M->SetPendingRoute(First);
				            M->PendingStart = 0;
			            }
		            },
		            44.f, TabPx, TabMinW);
	}
	int32 SelectedShared = INDEX_NONE;
	int32 Chosen = InitialChosen;
	if (ListTab == 2)
	{
		if (!PendingSharedItemId.IsEmpty())
		{
			SelectedShared = Pawn->SharedRoutes.IndexOfByPredicate(
			    [&](const ARidePawn::FSharedRouteEntry& E) { return E.ItemId == PendingSharedItemId; });
		}
		else
		{
			SelectedShared = SharedOrder.IsEmpty() ? INDEX_NONE : SharedOrder[0];
		}
		if (SelectedShared != INDEX_NONE)
		{
			const URideTrack* Tr = Pawn->SharedRoutes[SelectedShared].Track.Get();
			Chosen = Tr ? Pawn->Routes.IndexOfByKey(Tr) : INDEX_NONE;
		}
		else
		{
			Chosen = INDEX_NONE;
		}
	}
	const float MiniW = FMath::Clamp(ListW * 0.28f, 96.f, 170.f);
	const float MiniX = Margin + ListW - 24.f - MiniW;
	const float TextMaxW = FMath::Max(120.f, MiniX - (Margin + 24.f) - 14.f);
	// Sized so 8 cards (8 * 106 - 10 = 838 px) fill the 844 px sidebar cleanly and align with the
	// bottom of the right-hand elevation profile without overflowing (the user, 1 Dec).
	const float ListTop = 200.f, ListBottom = 1044.f, ListH = ListBottom - ListTop;
	const float CardH = 96.f, RowStep = 106.f;
	const int32 ListCount = ListTab == 2 ? SharedOrder.Num() : Order.Num();
	RouteListScrollMax = FMath::Max(0.f, ListCount * RowStep - (RowStep - CardH) - ListH);
	if (ListTab != 2 && Chosen != RouteListScrollFor)
	{
		RouteListScrollFor = Chosen;
		const int32 Row = Order.IndexOfByKey(Chosen);
		if (Row != INDEX_NONE)
		{
			const float RowTop = Row * RowStep, RowBottom = RowTop + CardH;
			if (RowTop < RouteListScroll)
			{
				RouteListScroll = RowTop;
			}
			else if (RowBottom > RouteListScroll + ListH)
			{
				RouteListScroll = RowBottom - ListH;
			}
		}
	}
	else if (ListTab == 2 && SelectedShared != RouteListScrollFor)
	{
		RouteListScrollFor = SelectedShared;
		const int32 Row = SharedOrder.IndexOfByKey(SelectedShared);
		if (Row != INDEX_NONE)
		{
			const float RowTop = Row * RowStep, RowBottom = RowTop + CardH;
			if (RowTop < RouteListScroll)
			{
				RouteListScroll = RowTop;
			}
			else if (RowBottom > RouteListScroll + ListH)
			{
				RouteListScroll = RowBottom - ListH;
			}
		}
	}
	const float ScrollY = FMath::Clamp(RouteListScroll, 0.f, RouteListScrollMax);
	RouteListScroll = ScrollY;
	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f((ListW + 4.f) * P.S, ListH * P.S),
	                        FSlateLayoutTransform(FVector2f((Margin - 2.f) * P.S, ListTop * P.S)))));
	float Y = ListTop - ScrollY;
	auto DrawMiniElevation = [&](const FRouteSurvey* S, bool bOn)
	{
		if (!S || S->Heights.Num() <= 1)
		{
			return;
		}
		float Lo = TNumericLimits<float>::Max(), Hi = 0.f;
		for (const float H : S->Heights)
		{
			Lo = FMath::Min(Lo, H);
			Hi = FMath::Max(Hi, H);
		}
		// Keep a 150 m minimum Y-span on mini-plots so flat harbor routes visibly read flat
		// beside rolling hills and 500 m alpine cols instead of auto-scaling to full height.
		const float HiPlot = FMath::Max(Hi, Lo + 150.f);
		const int32 N = S->Heights.Num();
		if (S->Islands.Num() > 0)
		{
			for (int32 K = 0; K < S->Islands.Num(); ++K)
			{
				const float From = S->Islands[K].Key;
				const float To = K + 1 < S->Islands.Num() ? S->Islands[K + 1].Key : 1.f;
				const FLinearColor Col = IslandColour(S->Islands[K].Value, CurrentMap());
				const TArray<FVector2f> Span = Plot(S->Heights, N, MiniX, Y + 22.f, MiniW, 52.f, Lo, HiPlot,
				                                    FMath::FloorToInt32(From * (N - 1)), FMath::CeilToInt32(To * (N - 1)));
				P.Area(Span, Y + 74.f, WithAlpha(Col, bOn ? 0.42f : 0.28f));
				P.Lines(Span, WithAlpha(Col, bOn ? 1.f : 0.85f), 1.8f);
			}
		}
		else
		{
			const TArray<FVector2f> Line = Plot(S->Heights, N, MiniX, Y + 22.f, MiniW, 52.f, Lo, HiPlot);
			P.Area(Line, Y + 74.f, bOn ? WithAlpha(C.Accent, 0.22f) : InkA(0.08f));
			P.Lines(Line, bOn ? C.Accent : InkA(0.5f), 1.6f);
		}
	};
	if (ListTab == 2)
	{
		for (const int32 SI : SharedOrder)
		{
			if (Y + CardH < ListTop || Y > ListBottom)
			{
				Y += RowStep;
				continue;
			}
			const ARidePawn::FSharedRouteEntry& Entry = Pawn->SharedRoutes[SI];
			const bool bOk = Entry.Why == Veloverse::SharedRoute::EWhy::Ok && Entry.Track.IsValid();
			const FString Key = FString::Printf(TEXT("shared%d"), SI);
			const bool bOn = SI == SelectedShared;
			const float L = C.Lift(Key);
			P.Round(Margin, Y, ListW, CardH, 12.f,
			        bOn ? (bOk ? WithAlpha(C.Accent, 0.12f) : InkA(0.08f))
			            : WithAlpha(Night, bOk ? (0.55f + 0.2f * L) : (0.34f + 0.12f * L)));
			P.Border(Margin, Y, ListW, CardH, 12.f,
			         bOn ? (bOk ? WithAlpha(C.Accent, 0.7f) : InkA(0.32f))
			             : InkA((bOk ? 0.1f : 0.05f) + 0.12f * L));
			const float MaxW = bOk ? TextMaxW : (ListW - 48.f);
			P.Text(Margin + 22.f, Y + 38.f, P.Fit(Entry.Name, P.Font("Bold", 20.f), MaxW), P.Font("Bold", 20.f),
			       bOk ? Ink : Muted);
			const FString Sub =
			    bOk ? FString::Printf(TEXT("%s · %s %s climbing%s"), *U::Distance(Entry.Metres),
			                          *Thousands(U::Height(Entry.Climb)), U::HeightUnit(),
			                          Entry.bLoop ? TEXT("") : TEXT(" · one way"))
			        : FString(UTF8_TO_TCHAR(Veloverse::SharedRoute::Message(Entry.Why)));
			P.Text(Margin + 22.f, Y + 66.f, P.Fit(Sub, P.Font("Medium", 15.f), MaxW), P.Font("Medium", 15.f),
			       bOk ? Muted : Faint);
			if (bOk)
			{
				DrawMiniElevation(SurveyOf(Entry.Track.Get()), bOn);
			}
			C.Ring(Key, Margin, Y, ListW, CardH, 12.f);
			const float HitTop = FMath::Max(Y, ListTop), HitBottom = FMath::Min(Y + CardH, ListBottom);
			C.Hit(Key, Margin, HitTop, ListW, HitBottom - HitTop).OnClick = [M, SI] { M->SelectPendingShared(SI); };
			Y += RowStep;
		}
	}
	else
	{
		for (const int32 I : Order)
		{
			if (Y + CardH < ListTop || Y > ListBottom)
			{
				Y += RowStep;
				continue;
			}
			const FRouteSurvey* S = SurveyOf(Pawn->Routes[I]);
			const FString Key = FString::Printf(TEXT("route%d"), I);
			const bool bOn = I == Chosen;
			const float L = C.Lift(Key);
			P.Round(Margin, Y, ListW, CardH, 12.f,
			        bOn ? WithAlpha(C.Accent, 0.12f) : WithAlpha(Night, 0.55f + 0.2f * L));
			P.Border(Margin, Y, ListW, CardH, 12.f, bOn ? WithAlpha(C.Accent, 0.7f) : InkA(0.1f + 0.14f * L));
			P.Text(Margin + 22.f, Y + 38.f, P.Fit(S->Title, P.Font("Bold", 20.f), TextMaxW), P.Font("Bold", 20.f), Ink);
			const auto& CardGrades = bOn && bPendingReverse ? S->Reverse : S->Forward;
			const FString Dist = U::Distance(S->Km * 1000.0);
			const FString Gain = Thousands(U::Height(CardGrades.Climb));
			const bool bInnerSound = std::string_view(CurrentMap().Id) == "inner_sound";
			const FString Sub = bInnerSound && !S->bClosed
			    ? FString::Printf(TEXT("%s · +%s %s · one way"), *Dist, *Gain, U::HeightUnit())
			    : FString::Printf(TEXT("%s · %s %s climbing%s"), *Dist, *Gain, U::HeightUnit(),
			                      S->bClosed ? TEXT("") : TEXT(" · one way"));
			P.Text(Margin + 22.f, Y + 66.f, P.Fit(Sub, P.Font("Medium", 15.f), TextMaxW), P.Font("Medium", 15.f), Muted);
			DrawMiniElevation(S, bOn);
			C.Ring(Key, Margin, Y, ListW, CardH, 12.f);
			// Only the part of a row inside the list takes clicks.
			const float HitTop = FMath::Max(Y, ListTop), HitBottom = FMath::Min(Y + CardH, ListBottom);
			C.Hit(Key, Margin, HitTop, ListW, HitBottom - HitTop).OnClick = [M, I]
			{
				if (ARidePawn* R = M->Rider(); R && !R->bFinished)
				{
					M->SetPendingRoute(I); // stage preview; only switches when pressing Confirm
					M->PendingStart = 0;
				}
			};
			Y += RowStep;
		}
	}
	P.Out.PopClip();
	if (ListTab == 2 && SharedOrder.IsEmpty())
	{
		IWorkshopProvider* Workshop = VeloverseWorkshop::Provider();
		const bool bSteamReady = Workshop && Workshop->IsAvailable();
		P.Text(Margin + 24.f, ListTop + 48.f, TEXT("No shared routes yet"), P.Font("Bold", 20.f), Ink);
		P.Wrap(Margin + 24.f, ListTop + 82.f, ListW - 48.f, 24.f,
		       bSteamReady ? FString(TEXT("Subscribe to routes in the Workshop to ride them here."))
		                   : (Workshop ? Workshop->UnavailableMessage()
		                               : FString(VeloverseWorkshop::StartFromSteamMessage)),
		       P.Font("Medium", 16.f), Muted, 3);
		if (Workshop)
		{
			const float Bw = C.ButtonWidth(TEXT("Find routes"), 16.f, true, 20.f);
			C.Button(TEXT("shared_find_empty"), Margin + 24.f, ListTop + 150.f, Bw, 46.f, TEXT("Find routes"),
			         EButton::Outline,
			         [M]
			         {
				         if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
				         {
					         if (!W->IsAvailable())
					         {
						         M->SetIoStatus(W->UnavailableMessage(), 8.f);
						         UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse: %s"), *W->UnavailableMessage());
						         return;
					         }
					         W->Browse();
				         }
			         },
			         Icons::Globe, 16.f);
		}
	}
	else if (ListTab != 2 && Order.IsEmpty())
	{
		P.Text(Margin + 24.f, ListTop + 48.f, TEXT("No routes of your own yet"), P.Font("Bold", 20.f), Ink);
		P.Wrap(Margin + 24.f, ListTop + 82.f, ListW - 48.f, 24.f,
		       TEXT("Pick junctions on the map to build a route."), P.Font("Medium", 16.f),
		       Muted, 3);
		if (const URideTrack* Net = Pawn->RoadGraphTrack(); Net && !Net->NetNodes.IsEmpty())
		{
			const float Bw = C.ButtonWidth(TEXT("Make a route"), 16.f, true, 20.f);
			C.Button(TEXT("route_make_empty"), Margin + 24.f, ListTop + 150.f, Bw, 46.f, TEXT("Make a route"),
			         EButton::Outline,
			         [M]
			         {
				         M->EditingCustomLocalId = 0;
				         M->bReturnToShare = false;
				         M->OpenRouteBuilder();
			         },
			         Icons::Route, 16.f);
		}
	}
	if (RouteListScrollMax > 1.f)
	{
		const float TrackX = Margin + ListW + 8.f, TrackH = ListH - 12.f;
		const float ThumbH = FMath::Max(32.f, TrackH * (ListH / (ListH + RouteListScrollMax)));
		const float ThumbY = ListTop + 6.f + (TrackH - ThumbH) * (ScrollY / RouteListScrollMax);
		P.Round(TrackX, ListTop + 6.f, 4.f, TrackH, 2.f, InkA(0.10f));
		P.Round(TrackX, ThumbY, 4.f, ThumbH, 2.f, InkA(0.36f));
	}
	// Under the list: a route of the rider's own, through junctions picked on the map.
	// (Make a route sits in the header beside Time of day so it stays visible above the scroll fold.)

	if (ListTab == 2 && SelectedShared != INDEX_NONE &&
	    (Pawn->SharedRoutes[SelectedShared].Why != Veloverse::SharedRoute::EWhy::Ok ||
	     !Pawn->SharedRoutes[SelectedShared].Track.IsValid()))
	{
		PaintSharedDetail(C, SelectedShared, DetailX, DetailW, RightEdge);
		return;
	}
	if (ListTab == 2 && SelectedShared == INDEX_NONE)
	{
		return;
	}

	const FRouteSurvey* S = Pawn->Routes.IsValidIndex(Chosen) ? SurveyOf(Pawn->Routes[Chosen]) : nullptr;
	if (!S)
	{
		return;
	}

	// The route's islands, as shares of it.
	TArray<TPair<FString, float>> Shares;
	for (int32 I = 0; I < S->Islands.Num(); ++I)
	{
		const float End = I + 1 < S->Islands.Num() ? S->Islands[I + 1].Key : 1.f;
		const FString& Name = S->Islands[I].Value;
		TPair<FString, float>* Found = Shares.FindByPredicate([&](const TPair<FString, float>& X) { return X.Key == Name; });
		if (Found)
		{
			Found->Value += End - S->Islands[I].Key;
		}
		else
		{
			Shares.Emplace(Name, End - S->Islands[I].Key);
		}
	}
	// Accent title with the route's description underneath (restored per user request, 1 Dec),
	// keeping the tall 156 px elevation profile intact below the map.
	const float TitleSz = FMath::Clamp(DetailW * 0.056f, 40.f, 64.f);
	P.Text(DetailX - 4.f, 186.f, P.Fit(S->Title, P.Serif(TitleSz), DetailW), P.Serif(TitleSz), C.Accent);
	const auto& Grades = bPendingReverse ? S->Reverse : S->Forward;
	const FString& Blurb = M->PreviewTrack(Pawn, Chosen)->Blurb;
	if (!Blurb.IsEmpty())
	{
		P.Wrap(DetailX, 224.f, FMath::Min(1100.f, DetailW), 24.f, Blurb, P.Font("Medium", 17.f), Soft, 2);
	}

	// The map: every route faint, this one in its islands' colours.
	const float ColGapDetail = FMath::Clamp(DetailW * 0.035f, 20.f, 40.f);
	const float MapX = DetailX, MapY = 264.f;
	const float MapMaxW = FMath::Clamp((DetailW - ColGapDetail) * 0.49f, 220.f, 567.f);
	const float K = FMath::Min(MapMaxW / FMath::Max(MapWidth, 1.f), 484.f / FMath::Max(MapHeight, 1.f));
	const float Mw = MapTexture ? MapWidth * K : MapMaxW;
	const float Mh = MapTexture ? MapHeight * K : 484.f;
	if (MapTexture)
	{
		MapBrush.OutlineSettings = FSlateBrushOutlineSettings(16.f * P.S);
		MapBrush.OutlineSettings.RoundingType = ESlateBrushRoundingType::FixedRadius;
		P.Image(MapX, MapY, Mw, Mh, &MapBrush);
		P.Border(MapX, MapY, Mw, Mh, 16.f, InkA(0.14f));
	}
	else
	{
		C.Panel(MapX, MapY, Mw, Mh);
		P.Text(MapX + Mw * 0.5f, MapY + Mh * 0.5f + 6.f, TEXT("No map yet"), P.Font("Medium", 16.f), Muted, EAlign::Centre);
	}
	auto ToMap = [&](const TArray<FVector2f>& Points)
	{
		TArray<FVector2f> Out;
		for (const FVector2f& Pt : Points)
		{
			Out.Add(FVector2f(MapX + Pt.X * K, MapY + Pt.Y * K));
		}
		return Out;
	};
	if (MapTexture && MapScale > 0.f)
	{
		for (const FRouteSurvey& Other : Surveys)
		{
			if (&Other != S)
			{
				P.Lines(ToMap(Other.Map), InkA(0.22f), 1.4f);
			}
		}
		const TArray<FVector2f> Road = ToMap(S->Map);
		P.Lines(Road, WithAlpha(Night, 0.85f), 6.9f);
		// The road a stretch at a time, each in its island's colour.
		int32 Island = 0;
		TArray<FVector2f> Run;
		for (int32 I = 0; I < Road.Num(); ++I)
		{
			const float Share = Road.Num() > 1 ? static_cast<float>(I) / (Road.Num() - 1) : 0.f;
			Run.Add(Road[I]);
			if (Island + 1 < S->Islands.Num() && S->Islands[Island + 1].Key <= Share)
			{
				P.Lines(Run, IslandColour(S->Islands[Island].Value, CurrentMap()), 3.7f);
				Run = {Road[I]};
				++Island;
			}
		}
		if (S->Islands.IsValidIndex(Island))
		{
			P.Lines(Run, IslandColour(S->Islands[Island].Value, CurrentMap()), 3.7f);
		}
		else
		{
			P.Lines(Run, C.Accent, 3.7f);
		}
		// Where it starts (follows the staged PendingStart on the previewed route).
		// The map draws the route forward, so a reversed start is mirrored onto it.
		const URideTrack* MapTrack = M->PreviewTrack(Pawn, Chosen);
		const TArray<ARidePawn::FStart> Places = Pawn->StartsFor(MapTrack);
		const int32 MapStartIdx = Places.Num() > 0 ? FMath::Clamp(PendingStart, 0, Places.Num() - 1) : 0;
		const float Length = MapTrack ? MapTrack->Length() : 0.f;
		bool bHasStartAt = false;
		FVector2f StartAt(0.f, 0.f);
		int32 StartFrom = 0;
		if (Road.Num() > 0 && Length > 0.f)
		{
			const float StartM = Places.IsValidIndex(MapStartIdx) ? Places[MapStartIdx].Metres : 0.f;
			const float Along = FMath::Clamp(StartM * 100.f / Length, 0.f, 1.f);
			const float Share = bPendingReverse ? 1.f - Along : Along;
			StartFrom = FMath::RoundToInt32(Share * (Road.Num() - 1));
			StartAt = Road[StartFrom];
			bHasStartAt = true;
		}
		for (const TPair<FString, FVector2f>& L : MapLabels)
		{
			FVector2f At(MapX + L.Value.X * K, MapY + L.Value.Y * K);
			const FString LabelText = IslandLabel(L.Key, CurrentMap());
			if (bHasStartAt)
			{
				const float Half = P.Width(LabelText.ToUpper(), P.Font("Bold", 13.f, 0.18f)) * 0.5f + 8.f;
				if (FMath::Abs(StartAt.X - At.X) < Half + 24.f && FMath::Abs(StartAt.Y - (At.Y + 8.f)) < 28.f)
				{
					At.Y = StartAt.Y - 34.f;
				}
			}
			MapLabel(P, At.X, At.Y, LabelText);
		}
		if (bHasStartAt)
		{
			const int32 From = StartFrom;
			const FVector2f At = StartAt;
			// The way round: an arrowhead a little along the road from the start.
			const int32 Ahead = FMath::Max(Road.Num() / 30, 2) * (bPendingReverse ? -1 : 1);
			const int32 To = ((From + Ahead) % Road.Num() + Road.Num()) % Road.Num();
			const FVector2f Along = (Road[To] - At).GetSafeNormal();
			if (!Along.IsNearlyZero())
			{
				const FVector2f Side(-Along.Y, Along.X);
				const FVector2f Tip = Road[To] + Along * 7.f;
				const TArray<FVector2f> Head = {Tip - Along * 11.f + Side * 8.f, Tip, Tip - Along * 11.f - Side * 8.f};
				P.Lines(Head, WithAlpha(Night, 0.85f), 6.f);
				P.Lines(Head, Ink, 2.6f);
			}
			P.Disc(At.X, At.Y, 10.f, Ink);
			P.Disc(At.X, At.Y, 6.5f, C.Accent);
			const FString Where = Places.IsValidIndex(MapStartIdx) ? Places[MapStartIdx].Name
			                                                       : FString(UTF8_TO_TCHAR(CurrentMap().DefaultRegion));
			const FString Text = (Where + TEXT(" · start")).ToUpper();
			const FSlateFontInfo F = P.Font("Bold", 13.f, 0.14f);
			const float Tw = P.Width(Text, F);
			const bool bLeft = At.X + 22.f + Tw > MapX + Mw - 12.f;
			const float Lx = bLeft ? At.X - 22.f - Tw : At.X + 22.f;
			P.Round(Lx - 8.f, At.Y - 13.f, Tw + 16.f, 26.f, 6.f, WithAlpha(Night, 0.78f));
			P.Text(Lx, Mid(At.Y, 13.f), Text, F, Ink);
		}
		// A scale.
		float Km = 5.f; // or miles
		const float PerUnit = U::bImperial ? static_cast<float>(U::MetresPerMile) * 100.f : 100000.f;
		float Bar = Km * PerUnit * MapScale * K;
		if (Bar > 200.f)
		{
			Km = 1.f;
			Bar /= 5.f;
		}
		const float Bx = MapX + 24.f, By = MapY + Mh - 28.f;
		P.Lines({FVector2f(Bx, By - 6.f), FVector2f(Bx, By), FVector2f(Bx + Bar, By), FVector2f(Bx + Bar, By - 6.f)}, Ink,
		        1.6f);
		P.Text(Bx + Bar + 10.f, Mid(By - 3.f, 13.f), U::Number(Km, 0) + TEXT(" ") + U::LongUnit(), P.Font("Bold", 13.f), Ink);
	}

	// Beside the map: the numbers, the islands, where to start and the way in.
	const float Dx = MapX + Mw + ColGapDetail, Dw = FMath::Max(RightEdge - Dx, 220.f);
	const float StatSz = FMath::Clamp(Dw * 0.068f, 24.f, 38.f);
	Stat(P, Dx, 304.f, U::Number(U::Long(S->Km * 1000.0), 1), U::LongUnit(), TEXT("Distance"), StatSz);
	Stat(P, Dx + Dw * 0.25f, 304.f, Thousands(U::Height(Grades.Climb)), U::HeightUnit(), TEXT("Climbing"), StatSz);
	Stat(P, Dx + Dw * 0.50f, 304.f, Thousands(U::Height(S->Highest)), U::HeightUnit(), TEXT("Highest"), StatSz);
	Stat(P, Dx + Dw * 0.75f, 304.f, FString::Printf(TEXT("%.1f"), Grades.MaxGrade), TEXT("%"), TEXT("Max 100 m"), StatSz);
	Label(P, Dx, 378.f, TEXT("Regions")); // "Regions", not "Islands" (the user, 30 Nov)
	float Bx = Dx;
	for (const TPair<FString, float>& Share : Shares)
	{
		const float Wd = Dw * Share.Value;
		const float Seg = FMath::Max(Wd - 3.f, 2.f);
		P.Round(Bx, 392.f, Seg, 12.f, FMath::Min(6.f, Seg * 0.5f), IslandColour(Share.Key, CurrentMap()));
		Bx += Wd;
	}
	const float LegendMaxW = FMath::Max(60.f, Dw * 0.5f - 72.f);
	for (int32 I = 0; I < Shares.Num(); ++I)
	{
		const float Lx = Dx + (I % 2) * Dw * 0.5f, Ly = 436.f + (I / 2) * 26.f;
		P.Disc(Lx + 6.f, Ly - 5.f, 6.f, IslandColour(Shares[I].Key, CurrentMap()));
		const FString LabelTxt = P.Fit(IslandLabel(Shares[I].Key, CurrentMap()), P.Font("Medium", 16.f), LegendMaxW);
		const float Nw = P.Text(Lx + 20.f, Ly, LabelTxt, P.Font("Medium", 16.f), Soft);
		P.Text(Lx + 26.f + Nw, Ly, FString::Printf(TEXT("%.0f%%"), Shares[I].Value * 100.f), P.Font("Bold", 16.f),
		       Muted);
	}

	const TArray<ARidePawn::FStart> Starts = Pawn->StartsFor(M->PreviewTrack(Pawn, Chosen));
	const int32 StartAt = Starts.Num() > 0 ? FMath::Clamp(PendingStart, 0, Starts.Num() - 1) : 0;
	{
		Label(P, Dx, 520.f, TEXT("Start at"));
		const float RevW = 122.f;
		const float StartW = FMath::Max(120.f, Dw - RevW - 8.f);
		if (Starts.Num() > 0)
		{
			const FString Key = TEXT("startat");
			const float SL = C.Lift(Key);
			P.Round(Dx, 532.f, StartW, 48.f, 12.f, InkA(0.06f + 0.04f * SL));
			P.Border(Dx, 532.f, StartW, 48.f, 12.f, InkA(0.14f + 0.1f * SL));
			P.Icon(Icons::ChevronLeft, Dx + 14.f, 544.f, 24.f, Ink);
			P.Icon(Icons::Chevron, Dx + StartW - 38.f, 544.f, 24.f, Ink);
			const ARidePawn::FStart& Start = Starts[StartAt];
			P.Text(Dx + StartW * 0.5f, Mid(556.f, 17.f),
			       P.Fit(FString::Printf(TEXT("%s · %s"), *Start.Name, *U::Distance(Start.Metres)), P.Font("Bold", 17.f),
			             StartW - 84.f),
			       P.Font("Bold", 17.f), Ink, EAlign::Centre);
			const int32 NumStarts = Starts.Num();
			auto Step = [M, NumStarts](int32 By)
			{
				if (NumStarts > 0)
				{
					M->PendingStart = ((M->PendingStart + By) % NumStarts + NumStarts) % NumStarts;
				}
			};
			C.Ring(Key, Dx, 532.f, StartW, 48.f, 12.f);
			FHit& H = C.Hit(Key, Dx, 532.f, StartW, 48.f);
			H.OnClick = [Step] { Step(1); };
			H.OnLeft = [Step] { Step(-1); };
			H.OnRight = [Step] { Step(1); };
			C.Hit(TEXT("startprev"), Dx, 532.f, 56.f, 48.f).OnClick = [Step] { Step(-1); };
		}
		// Reverse route direction toggle button.
		const float RevX = Dx + StartW + 8.f;
		const FString RevKey = TEXT("route_reverse");
		const float RL = C.Lift(RevKey);
		const bool bRev = bPendingReverse;
		P.Round(RevX, 532.f, RevW, 48.f, 12.f, bRev ? WithAlpha(C.Accent, 0.18f) : InkA(0.06f + 0.04f * RL));
		P.Border(RevX, 532.f, RevW, 48.f, 12.f, bRev ? WithAlpha(C.Accent, 0.55f) : InkA(0.14f + 0.1f * RL));
		P.Text(RevX + RevW * 0.5f, Mid(556.f, 16.f), bRev ? TEXT("Reverse ✓") : TEXT("Reverse"),
		       P.Font("Bold", 16.f), bRev ? C.Accent : Ink, EAlign::Centre);
		C.Ring(RevKey, RevX, 532.f, RevW, 48.f, 12.f);
		// Flipping keeps the same place to start at where the other way has it, else its start.
		C.Hit(RevKey, RevX, 532.f, RevW, 48.f).OnClick = [M, Chosen]
		{
			const ARidePawn* R = M->Rider();
			const TArray<ARidePawn::FStart> Was = R ? R->StartsFor(M->PreviewTrack(R, Chosen)) : TArray<ARidePawn::FStart>();
			const FString Place = Was.IsValidIndex(M->PendingStart) && M->PendingStart > 0 ? Was[M->PendingStart].Name : FString();
			M->bPendingReverse = !M->bPendingReverse;
			M->PendingStart = 0;
			if (R && !Place.IsEmpty())
			{
				const TArray<ARidePawn::FStart> Now = R->StartsFor(M->PreviewTrack(R, Chosen));
				M->PendingStart = FMath::Max(0, Now.IndexOfByPredicate([&Place](const ARidePawn::FStart& S) { return S.Name == Place; }));
			}
		};
	}
	// Who to ride with (Solo / 1 Pacer / Group (5) / Race): a pacer's W/kg and Steady/Dynamic, or a
	// race's laps and field. A race needs a loop.
	{
		static const TCHAR* const PacerModes[4] = {TEXT("Solo"), TEXT("1 Pacer"), TEXT("Group (5)"), TEXT("Race")};
		const URideTrack* Road = M->PreviewTrack(Pawn, Chosen);
		const bool bLoop = Road && Veloverse::RaceOffered(Road->bClosed, Road->Length());
		const bool bSameRoad = Chosen == Pawn->RouteIndex() && bPendingReverse == Pawn->bRouteReversed;
		auto Saved = [](const ARidePawn& R)
		{ return Veloverse::FRaceChoice{{R.Profile.PacerMode, R.Profile.bRace}, R.Profile.RaceLaps, R.Profile.RaceWkg}; };
		const Veloverse::FRaceChoice Choice = M->PendingCompany.Get(Saved(*Pawn));
		const int32 PacerModeVal = Veloverse::CompanyShown(Choice.Company, bLoop);
		Label(P, Dx, 606.f, TEXT("Ride with"));
		if (!bLoop)
		{
			P.Text(Dx + Dw, 606.f, TEXT("Racing needs a looped route"), P.Font("Regular", 12.f), Soft, EAlign::Right);
		}
		const float RowY = 618.f, RowH = 48.f;
		const float ModeW = PacerModeVal > 0 ? FMath::RoundToFloat(Dw * 0.40f) : Dw;
		const FString ModeKey = TEXT("pacer_mode");
		const float ML = C.Lift(ModeKey);
		P.Round(Dx, RowY, ModeW, RowH, 12.f, PacerModeVal > 0 ? WithAlpha(C.Accent, 0.16f) : InkA(0.06f + 0.04f * ML));
		P.Border(Dx, RowY, ModeW, RowH, 12.f, PacerModeVal > 0 ? WithAlpha(C.Accent, 0.45f) : InkA(0.14f + 0.1f * ML));
		// A stepper like Start at's: "Solo" alone in a box read as a field, not a choice.
		const FLinearColor ModeInk = PacerModeVal > 0 ? C.Accent : Ink;
		P.Icon(Icons::ChevronLeft, Dx + 14.f, RowY + 12.f, 24.f, ModeInk);
		P.Icon(Icons::Chevron, Dx + ModeW - 38.f, RowY + 12.f, 24.f, ModeInk);
		P.Text(Dx + ModeW * 0.5f, Mid(RowY + RowH * 0.5f, 16.f), PacerModes[PacerModeVal], P.Font("Bold", 16.f), ModeInk,
		       EAlign::Centre);
		// Writes a change to the profile and sets it up, or holds it for Confirm (AppliesAtOnce). The
		// road being previewed may not be the one under the wheels: then a race waits for Confirm too.
		auto Choose = [M, Saved, bSameRoad](TFunction<void(Veloverse::FRaceChoice&, const ARidePawn&)> Change)
		{
			ARidePawn* R = M->Rider();
			if (!R)
			{
				return;
			}
			const Veloverse::FRaceChoice Was = M->PendingCompany.Get(Saved(*R));
			Veloverse::FRaceChoice Now = Was;
			Change(Now, *R);
			if (!Veloverse::AppliesAtOnce(R->bStarted, R->RaceActive(), Saved(*R).Company, Now.Company))
			{
				M->PendingCompany = Now;
				return;
			}
			M->PendingCompany.Reset();
			R->Profile.PacerMode = Now.Company.PacerMode;
			R->Profile.bRace = Now.Company.bRace;
			R->Profile.RaceLaps = Now.Laps;
			R->Profile.RaceWkg = Now.Wkg;
			R->Profile.Save();
			if (bSameRoad || !Now.Company.bRace)
			{
				R->SetupPacer(!R->bStarted);
			}
		};
		auto StepMode = [Choose, bLoop](int32 By)
		{
			Choose([By, bLoop](Veloverse::FRaceChoice& C, const ARidePawn&)
			       { C.Company = Veloverse::StepCompany(C.Company, By, bLoop); });
		};
		C.Ring(ModeKey, Dx, RowY, ModeW, RowH, 12.f);
		FHit& ModeHit = C.Hit(ModeKey, Dx, RowY, ModeW, RowH);
		ModeHit.OnClick = [StepMode] { StepMode(1); };
		ModeHit.OnLeft = [StepMode] { StepMode(-1); };
		ModeHit.OnRight = [StepMode] { StepMode(1); };
		C.Hit(TEXT("pacer_prev"), Dx, RowY, 56.f, RowH).OnClick = [StepMode] { StepMode(-1); };
		if (PacerModeVal == Veloverse::CompanyRace)
		{
			const float LapsX = Dx + ModeW + 8.f;
			const float BoxW = FMath::RoundToFloat((Dw - ModeW - 16.f) * 0.5f);
			auto Box = [&C, &P, RowY, RowH](const TCHAR* Key, const TCHAR* DownKey, float X, float W, const FString& Value,
			                                TFunction<void(int32)> Step)
			{
				P.Round(X, RowY, W, RowH, 12.f, InkA(0.06f + 0.04f * C.Lift(Key)));
				P.Border(X, RowY, W, RowH, 12.f, InkA(0.14f));
				P.Text(X + 18.f, Mid(RowY + RowH * 0.5f, 20.f), TEXT("-"), P.Font("Bold", 20.f), Ink, EAlign::Centre);
				P.Text(X + W - 18.f, Mid(RowY + RowH * 0.5f, 20.f), TEXT("+"), P.Font("Bold", 20.f), Ink, EAlign::Centre);
				P.Text(X + W * 0.5f, Mid(RowY + RowH * 0.5f, 16.f), Value, P.Font("Bold", 16.f), Ink, EAlign::Centre);
				C.Ring(Key, X, RowY, W, RowH, 12.f);
				FHit& Hit = C.Hit(Key, X, RowY, W, RowH);
				Hit.OnClick = [Step] { Step(1); };
				Hit.OnLeft = [Step] { Step(-1); };
				Hit.OnRight = [Step] { Step(1); };
				C.Hit(DownKey, X, RowY, W * 0.4f, RowH).OnClick = [Step] { Step(-1); };
			};
			Box(TEXT("race_laps"), TEXT("race_laps_dn"), LapsX, BoxW,
			    FString::Printf(TEXT("%d %s"), Choice.Laps, Choice.Laps == 1 ? TEXT("lap") : TEXT("laps")),
			    [Choose](int32 By)
			    {
				    Choose([By](Veloverse::FRaceChoice& C, const ARidePawn&)
				           { C.Laps = Veloverse::StepRaceLaps(C.Laps, By); });
			    });
			Box(TEXT("race_wkg"), TEXT("race_wkg_dn"), LapsX + BoxW + 8.f, BoxW,
			    FString::Printf(TEXT("%.1f W/kg"), Veloverse::RaceWkg(Choice.Wkg, Pawn->Ftp, Pawn->Profile.WeightKg)),
			    [Choose](int32 By)
			    {
				    Choose(
				        [By](Veloverse::FRaceChoice& C, const ARidePawn& R)
				        {
					        C.Wkg = Veloverse::RoundRaceWkg(
					            Veloverse::RaceWkg(C.Wkg, R.Ftp, R.Profile.WeightKg) + 0.1f * By);
				        });
			    });
		}
		else if (PacerModeVal > 0)
		{
			const float WkgX = Dx + ModeW + 8.f;
			const float WkgW = FMath::RoundToFloat(Dw * 0.36f);
			P.Round(WkgX, RowY, WkgW, RowH, 12.f, InkA(0.06f));
			P.Border(WkgX, RowY, WkgW, RowH, 12.f, InkA(0.14f));
			P.Text(WkgX + 18.f, Mid(RowY + RowH * 0.5f, 20.f), TEXT("-"), P.Font("Bold", 20.f), Ink, EAlign::Centre);
			P.Text(WkgX + WkgW - 18.f, Mid(RowY + RowH * 0.5f, 20.f), TEXT("+"), P.Font("Bold", 20.f), Ink, EAlign::Centre);
			P.Text(WkgX + WkgW * 0.5f, Mid(RowY + RowH * 0.5f, 16.f),
			       FString::Printf(TEXT("%.1f W/kg"), Pawn->Profile.PacerWkg), P.Font("Bold", 16.f), Ink, EAlign::Centre);
			auto StepWkg = [M](float By)
			{
				if (ARidePawn* R = M->Rider())
				{
					R->Profile.PacerWkg = FMath::RoundToFloat(FMath::Clamp(R->Profile.PacerWkg + By, 1.0f, 4.5f) * 10.f) / 10.f;
					R->Profile.Save();
					const Veloverse::FCompany Running{R->Profile.PacerMode, R->Profile.bRace};
					const Veloverse::FCompany Chosen = M->PendingCompany.Get({Running}).Company;
					if (Veloverse::AppliesAtOnce(R->bStarted, R->RaceActive(), Running, Chosen))
					{
						R->SetupPacer(!R->bStarted);
					}
				}
			};
			C.Hit(TEXT("pacer_wkg_dn"), WkgX, RowY, WkgW * 0.45f, RowH).OnClick = [StepWkg] { StepWkg(-0.1f); };
			C.Hit(TEXT("pacer_wkg_up"), WkgX + WkgW * 0.55f, RowY, WkgW * 0.45f, RowH).OnClick = [StepWkg] { StepWkg(0.1f); };

			const float DynX = WkgX + WkgW + 8.f;
			const float DynW = FMath::Max(64.f, Dx + Dw - DynX);
			const FString DynKey = TEXT("pacer_dyn");
			const float DL = C.Lift(DynKey);
			P.Round(DynX, RowY, DynW, RowH, 12.f, InkA(0.06f + 0.04f * DL));
			P.Border(DynX, RowY, DynW, RowH, 12.f, InkA(0.14f + 0.1f * DL));
			P.Text(DynX + DynW * 0.5f, Mid(RowY + RowH * 0.5f, 14.f),
			       Pawn->Profile.bPacerDynamic ? TEXT("Dynamic") : TEXT("Steady"), P.Font("Bold", 14.f), Soft, EAlign::Centre);
			C.Ring(DynKey, DynX, RowY, DynW, RowH, 12.f);
			C.Hit(DynKey, DynX, RowY, DynW, RowH).OnClick = [M]
			{
				if (ARidePawn* R = M->Rider())
				{
					R->Profile.bPacerDynamic = !R->Profile.bPacerDynamic;
					R->Profile.Save();
					const Veloverse::FCompany Running{R->Profile.PacerMode, R->Profile.bRace};
					const Veloverse::FCompany Chosen = M->PendingCompany.Get({Running}).Company;
					if (Veloverse::AppliesAtOnce(R->bStarted, R->RaceActive(), Running, Chosen))
					{
						R->SetupPacer(!R->bStarted);
					}
				}
			};
		}
	}
	const bool bRiding = Pawn->bStarted;
	const bool bSharedTab = ListTab == 2 && SelectedShared != INDEX_NONE;
	const FString StartLabel = bRiding ? TEXT("Confirm") : (bSharedTab ? TEXT("Ride") : TEXT("Start ride"));
	C.Button(TEXT("start"), Dx, 686.f, Dw, 68.f, StartLabel, EButton::Primary,
	         [M, bRiding, Chosen, StartAt]
	         {
		         if (ARidePawn* R = M->Rider(); R && !R->bFinished)
		         {
			         // What the page held back goes into the profile first: a route change sets up from it.
			         bool bCompanyChanged = false;
			         if (M->PendingCompany.IsSet())
			         {
				         const Veloverse::FRaceChoice Next = M->PendingCompany.GetValue();
				         bCompanyChanged = Veloverse::ChoiceChanged(
				             {{R->Profile.PacerMode, R->Profile.bRace}, R->Profile.RaceLaps, R->Profile.RaceWkg},
				             Next, R->Ftp, R->Profile.WeightKg);
				         R->Profile.PacerMode = Next.Company.PacerMode;
				         R->Profile.bRace = Next.Company.bRace;
				         R->Profile.RaceLaps = Next.Laps;
				         R->Profile.RaceWkg = Next.Wkg;
				         R->Profile.Save();
				         M->PendingCompany.Reset();
			         }
			         // Off the route after a turn, StartIndex() is into the free ride's own starts, so
			         // only picking a start (other than the first) takes the rider back onto the route.
			         const bool bStartChanged = R->IsOffRoute() ? StartAt != 0 : StartAt != R->StartIndex();
			         const bool bChanged = Chosen != R->RouteIndex() || M->bPendingReverse != R->bRouteReversed ||
			                               (R->IsOffRoute() && bStartChanged);
			         if (bChanged)
			         {
				         R->UseRoute(Chosen, M->bPendingReverse);
			         }
			         if (bChanged || bStartChanged)
			         {
				         R->UseStart(StartAt);
			         }
			         // Confirm also lines up the next race once the last is over.
			         const bool bRaceAgain = R->Profile.bRace && (!R->RaceActive() || R->RaceState().bFinished);
			         if (!bRiding || bChanged || bStartChanged || bRaceAgain || bCompanyChanged)
			         {
				         R->SetupPacer();
			         }
		         }
		         bRiding ? M->Controller()->Resume() : M->StartRide();
	         },
	         nullptr, 28.f, true, 14.f);
	if (bSharedTab)
	{
		const float SubW = (Dw - 20.f) / 3.f;
		const ARidePawn::FSharedRouteEntry& Entry = Pawn->SharedRoutes[SelectedShared];
		const FString ItemId = Entry.ItemId;
		C.Button(TEXT("shared_copy"), Dx, 764.f, SubW, 42.f, TEXT("Edit copy"), EButton::Quiet,
		         [M, SelectedShared]
		         {
			         ARidePawn* R = M->Rider();
			         if (R && R->SharedRoutes.IsValidIndex(SelectedShared))
			         {
				         const ARidePawn::FSharedRouteEntry& Sr = R->SharedRoutes[SelectedShared];
				         M->EditingCustomLocalId = 0;
				         M->bReturnToShare = false;
				         M->RouteStops = Sr.Stops;
				         M->bRouteLoop = Sr.bLoop;
				         M->RouteName = Sr.Name + TEXT(" (copy)");
				         M->OpenRouteBuilder();
				         M->PlanDraftRoute();
			         }
		         },
		         nullptr, 15.f);
		C.Button(TEXT("shared_open"), Dx + SubW + 10.f, 764.f, SubW, 42.f, TEXT("Open page"), EButton::Quiet,
		         [ItemId]
		         {
			         if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
			         {
				         W->OpenItemPage(ItemId);
			         }
		         },
		         nullptr, 15.f);
		C.Button(TEXT("shared_remove"), Dx + 2.f * (SubW + 10.f), 764.f, SubW, 42.f, TEXT("Remove"), EButton::Quiet,
		         [M, SelectedShared]
		         {
			         M->SelectPendingShared(SelectedShared);
			         M->RemoveSelectedShared();
		         },
		         nullptr, 15.f);
	}
	else
	{
		// A route of the rider's own can be copied into the builder, shared (when a provider is active),
		// or deleted (unless being ridden).
		const int32 CustomIdx = Pawn->CustomRouteIndexFor(Chosen);
		const bool bCustom = CustomIdx != INDEX_NONE;
		const bool bCanShare = bCustom && bWorkshop;
		const bool bDeletable = bCustom && Chosen != Pawn->RouteIndex();
		if (bCanShare)
		{
			struct FRowBtn
			{
				const TCHAR* Key;
				const TCHAR* Label;
				const TCHAR* Icon;
				TFunction<void()> Click;
				float Want = 0.f;
			};
			TArray<FRowBtn> Row;
			Row.Add({TEXT("check"), TEXT("Check trainer"), Icons::Signal,
			         [M] { M->Show(ERideMenuPage::Sensors); }, C.ButtonWidth(TEXT("Check trainer"), 15.f, true, 14.f)});
			Row.Add({TEXT("route_copy"), TEXT("Edit copy"), nullptr,
			         [M, CustomIdx]
			         {
				         ARidePawn* R = M->Rider();
				         if (R && R->CustomRoutes.IsValidIndex(CustomIdx))
				         {
					         const ARidePawn::FCustomRoute& Cr = R->CustomRoutes[CustomIdx];
					         M->EditingCustomLocalId = 0;
					         M->bReturnToShare = false;
					         M->RouteStops = Cr.Stops;
					         M->bRouteLoop = Cr.bLoop;
					         M->RouteName = Cr.Title + TEXT(" (copy)");
					         M->OpenRouteBuilder();
					         M->PlanDraftRoute();
				         }
			         },
			         C.ButtonWidth(TEXT("Edit copy"), 15.f, false, 14.f)});
			Row.Add({TEXT("route_share"), TEXT("Share"), nullptr,
			         [M, CustomIdx] { M->OpenSharePage(CustomIdx); }, C.ButtonWidth(TEXT("Share"), 15.f, false, 14.f)});
			if (bDeletable)
			{
				Row.Add({TEXT("route_delete"), TEXT("Delete"), nullptr,
				         [M, Chosen]
				         {
					         ARidePawn* R = M->Rider();
					         if (R && R->Routes.IsValidIndex(Chosen))
					         {
						         const URideTrack* Gone = R->Routes[Chosen];
						         R->DeleteCustomRoute(Chosen);
						         M->Surveys.RemoveAll([Gone](const FRouteSurvey& X) { return X.Track.Get() == Gone; });
						         M->ClearPendingRoute();
						         M->PendingStart = 0;
					         }
				         },
				         C.ButtonWidth(TEXT("Delete"), 15.f, false, 14.f)});
			}
			const float Gaps = 10.f * (Row.Num() - 1);
			float Sum = 0.f;
			for (const FRowBtn& B : Row)
			{
				Sum += B.Want;
			}
			const float Avail = FMath::Max(Dw - Gaps, 100.f);
			const float Extra = FMath::Max(0.f, (Avail - Sum) / Row.Num());
			const float FitScale = Sum > Avail ? (Avail / Sum) : 1.f;
			float SubX = Dx;
			for (FRowBtn& B : Row)
			{
				const float Wd = Sum > Avail ? (B.Want * FitScale) : (B.Want + Extra);
				C.Button(B.Key, SubX, 764.f, Wd, 42.f, B.Label, EButton::Quiet, MoveTemp(B.Click), B.Icon, 15.f);
				SubX += Wd + 10.f;
			}
		}
		else
		{
			const int32 Btns = 1 + (bCustom ? 1 : 0) + (bDeletable ? 1 : 0);
			const float SubW = (Dw - 10.f * (Btns - 1)) / Btns;
			float SubX = Dx;
			C.Button(TEXT("check"), SubX, 764.f, SubW, 42.f, TEXT("Check trainer"), EButton::Quiet,
			         [M] { M->Show(ERideMenuPage::Sensors); }, Icons::Signal, 15.f);
			SubX += SubW + 10.f;
			if (bCustom)
			{
				C.Button(TEXT("route_copy"), SubX, 764.f, SubW, 42.f, TEXT("Edit copy"), EButton::Quiet,
				         [M, Chosen]
				         {
					         ARidePawn* R = M->Rider();
					         if (R && R->Routes.IsValidIndex(Chosen))
					         {
						         const URideTrack* Tr = R->Routes[Chosen];
						         for (const ARidePawn::FCustomRoute& Cr : R->CustomRoutes)
						         {
							         if (Cr.Track.Get() == Tr)
							         {
								         M->EditingCustomLocalId = 0;
								         M->bReturnToShare = false;
								         M->RouteStops = Cr.Stops;
								         M->bRouteLoop = Cr.bLoop;
								         M->RouteName = Cr.Title + TEXT(" (copy)");
								         M->OpenRouteBuilder();
								         M->PlanDraftRoute();
								         return;
							         }
						         }
					         }
				         },
				         nullptr, 15.f);
				SubX += SubW + 10.f;
			}
			if (bDeletable)
			{
				C.Button(TEXT("route_delete"), SubX, 764.f, SubW, 42.f, TEXT("Delete"), EButton::Quiet,
				         [M, Chosen]
				         {
					         ARidePawn* R = M->Rider();
					         if (R && R->Routes.IsValidIndex(Chosen))
					         {
						         const URideTrack* Gone = R->Routes[Chosen];
						         R->DeleteCustomRoute(Chosen);
						         M->Surveys.RemoveAll([Gone](const FRouteSurvey& X) { return X.Track.Get() == Gone; });
						         M->ClearPendingRoute();
						         M->PendingStart = 0;
					         }
				         },
				         nullptr, 15.f);
			}
		}
	}

	// The climb, along the route, under it in the islands' colours.
	const float Ex = DetailX + 76.f, Ew = FMath::Max(RightEdge - Ex, 200.f), Ey = 852.f, Eh = 156.f;
	if (S->Heights.Num() > 1)
	{
		float Lo = TNumericLimits<float>::Max(), Hi = 0.f;
		for (const float H : S->Heights)
		{
			Lo = FMath::Min(Lo, H);
			Hi = FMath::Max(Hi, H);
		}
		// Round the axis in the units it's labelled in (50 m / 100 ft) with a minimum span of
		// 100 m / 300 ft so flat loops don't look as steep as alpine climbs at a glance.
		const float Per = static_cast<float>(U::Height(1.0)), Round = U::bImperial ? 100.f : 50.f;
		const float MinSpan = U::bImperial ? 300.f : 100.f;
		const float ShownLo = FMath::FloorToFloat(Lo * Per / Round) * Round;
		const float ShownHi = FMath::Max(FMath::CeilToFloat(Hi * Per / Round) * Round, ShownLo + MinSpan);
		Lo = ShownLo / Per;
		Hi = ShownHi / Per;
		const int32 N = S->Heights.Num();
		for (int32 I = 0; I < S->Islands.Num(); ++I)
		{
			const float From = S->Islands[I].Key, To = I + 1 < S->Islands.Num() ? S->Islands[I + 1].Key : 1.f;
			const TArray<FVector2f> Span = Plot(S->Heights, N, Ex, Ey, Ew, Eh, Lo, Hi,
			                                    FMath::FloorToInt32(From * (N - 1)), FMath::CeilToInt32(To * (N - 1)));
			P.Area(Span, Ey + Eh, WithAlpha(IslandColour(S->Islands[I].Value, CurrentMap()), 0.38f));
		}
		P.Lines(Plot(S->Heights, N, Ex, Ey, Ew, Eh, Lo, Hi), Ink, 2.f);
		P.Lines({FVector2f(Ex, Ey + Eh), FVector2f(Ex + Ew, Ey + Eh)}, InkA(0.2f), 1.f);
		P.Text(Ex - 14.f, Mid(Ey, 13.f), Thousands(ShownHi) + TEXT(" ") + U::HeightUnit(), P.Font("Medium", 13.f), Muted,
		       EAlign::Right);
		P.Text(Ex - 14.f, Mid(Ey + Eh, 13.f), Thousands(ShownLo) + TEXT(" ") + U::HeightUnit(), P.Font("Medium", 13.f),
		       Muted, EAlign::Right);
		for (int32 Q = 0; Q <= 4; ++Q)
		{
			P.Text(Ex + Ew * Q / 4.f, Ey + Eh + 28.f, U::Distance(S->Km * 1000.0 * Q / 4.0, 0),
			       P.Font("Medium", 13.f), Muted, Q == 0 ? EAlign::Left : Q == 4 ? EAlign::Right : EAlign::Centre);
		}
		// The profile is drawn forward too; a reversed start is mirrored onto it.
		const URideTrack* ProfTrack = M->PreviewTrack(Pawn, Chosen);
		const TArray<ARidePawn::FStart> ProfPlaces = Pawn->StartsFor(ProfTrack);
		const int32 ProfStartIdx = ProfPlaces.Num() > 0 ? FMath::Clamp(PendingStart, 0, ProfPlaces.Num() - 1) : 0;
		const float Length = ProfTrack ? ProfTrack->Length() : 0.f;
		if (Length > 0.f)
		{
			const float StartM = ProfPlaces.IsValidIndex(ProfStartIdx) ? ProfPlaces[ProfStartIdx].Metres : Pawn->StartMetres;
			const float Along = FMath::Clamp(StartM * 100.f / Length, 0.f, 1.f);
			const float Sx = Ex + Ew * (bPendingReverse ? 1.f - Along : Along);
			P.Dashed({FVector2f(Sx, Ey - 8.f), FVector2f(Sx, Ey + Eh)}, C.Accent, 1.6f, 4.f, 4.f);
			P.Disc(Sx, Ey - 8.f, 5.f, C.Accent);
		}
	}
	Label(P, Ex, Ey - 16.f, TEXT("Elevation"));
	if (Grades.AvgClimbGrade > 0.1f)
	{
		P.Text(RightEdge, Ey - 16.f,
		       FString::Printf(TEXT("100 m · AVG CLIMB %.1f%% · MAX %.1f%%"), Grades.AvgClimbGrade, Grades.MaxGrade),
		       P.Font("Bold", 13.f, 0.12f), Muted, EAlign::Right);
	}
}

// ---- Trainer and sensors -------------------------------------------------------------------------

void URideMenu::PaintSensors(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.6f);
	PaintHeader(C, TEXT("Trainer and sensors"));
	const ITrainer* T = Pawn ? Pawn->CurrentTrainer() : nullptr;

	const float Wd = 880.f, X = (C.W - Wd) * 0.5f;
	float Y = 200.f;
	const TArray<FSensor> Sensors = T ? T->Sensors() : TArray<FSensor>();
	const bool bKeyboard = Pawn && Pawn->TrainerSource == TEXT("keyboard");

	// The devices: one panel, a header that says it's looking, a row a device.
	const int32 Rows = bKeyboard ? 1 : FMath::Max(FMath::Min(Sensors.Num(), 5), 1);
	const float Ph = 24.f + 38.f + Rows * 76.f + 16.f;
	C.Panel(X, Y, Wd, Ph, 16.f);
	{
		const float Hy = Y + 24.f + 14.f;
		P.Icon(Icons::Bluetooth, X + 32.f, Hy - 10.f, 20.f, Sky);
		// With no Bluetooth to look with, it says so instead.
		const FString Problem = T && !bKeyboard ? T->Problem() : FString();
		const FString Doing = bKeyboard           ? FString(TEXT("Riding with the keyboard"))
		                      : Problem.IsEmpty() ? FString(TEXT("Looking for devices"))
		                                          : Problem;
		const float Hw = P.Text(X + 64.f, Mid(Hy, 16.f), Doing, P.Font("Medium", 16.f), Problem.IsEmpty() ? Muted : Ink);
		if (!bKeyboard && Problem.IsEmpty())
		{
			// A ping: a dot and a ring growing out of it.
			const float Phase = FMath::Fmod(static_cast<float>(C.Time) / 1.6f, 1.f);
			const float Dx = X + 64.f + Hw + 16.f;
			P.Disc(Dx, Hy, 4.f * (0.6f + 1.6f * Phase), WithAlpha(Sky, 0.9f * (1.f - Phase)));
			P.Disc(Dx, Hy, 4.f, Sky);
		}
	}
	float Ry = Y + 24.f + 38.f;
	auto Tile = [&](const TCHAR* Icon, const FLinearColor& Colour)
	{
		P.Round(X + 32.f, Ry + 14.f, 48.f, 48.f, 12.f, InkA(0.07f));
		P.Icon(Icon, X + 44.f, Ry + 26.f, 24.f, Colour);
	};
	if (bKeyboard)
	{
		P.Rect(X + 32.f, Ry, Wd - 64.f, 1.f, InkA(0.08f));
		Tile(Icons::Trainer, Ink);
		P.Text(X + 100.f, Ry + 34.f, TEXT("Keyboard"), P.Font("Bold", 19.f), Ink);
		P.Text(X + 100.f, Ry + 56.f, TEXT("Hold W or Up to push harder, S or Down to ease off"), P.Font("Medium", 14.f),
		       Muted);
	}
	else if (Sensors.Num() == 0)
	{
		P.Rect(X + 32.f, Ry, Wd - 64.f, 1.f, InkA(0.08f));
		Tile(Icons::Trainer, Muted);
		P.Text(X + 100.f, Ry + 34.f, TEXT("Nothing found yet"), P.Font("Bold", 19.f), Ink);
		P.Text(X + 100.f, Ry + 56.f, TEXT("Pedal to wake your trainer and put on your heart-rate strap"),
		       P.Font("Medium", 14.f), Muted);
	}
	for (int32 I = 0; !bKeyboard && I < FMath::Min(Sensors.Num(), 5); ++I)
	{
		const FSensor& S = Sensors[I];
		const bool bStrap = S.Kind == FSensor::EKind::Heart;
		const TCHAR* Icon = bStrap ? Icons::HeartIcon : S.Kind == FSensor::EKind::Power ? Icons::Bolt : Icons::Trainer;
		const TCHAR* Kind = bStrap ? TEXT("Heart rate") : S.Kind == FSensor::EKind::Power ? TEXT("Power meter")
		                                                                                    : TEXT("Smart trainer");
		P.Rect(X + 32.f, Ry, Wd - 64.f, 1.f, InkA(0.08f));
		Tile(Icon, S.bInUse ? Ink : Muted);
		const float Bx = X + Wd - 32.f - 120.f, By = Ry + 16.f;
		const bool bPhoneBridge = S.Name.StartsWith(TEXT("Phone bridge: "));
		const float HelpW = bPhoneBridge ? C.ButtonWidth(TEXT("Phone help"), 16.f, false, 16.f) : 0.f;
		const float HelpX = Bx - 12.f - HelpW;
		const float NameW = bPhoneBridge ? HelpX - (X + 100.f) - 16.f : Wd - 300.f;
		P.Text(X + 100.f, Ry + 34.f, P.Fit(S.Name, P.Font("Bold", 19.f), NameW), P.Font("Bold", 19.f), Ink);
		const float Kw = P.Text(X + 100.f, Ry + 56.f, Kind, P.Font("Medium", 14.f), Muted);
		if (S.bInUse && !S.bConnected)
		{
			P.Text(X + 100.f + Kw, Ry + 56.f, TEXT(" · connecting"), P.Font("Medium", 14.f), Muted);
		}
		if (bPhoneBridge)
		{
			C.Button(TEXT("phone_help"), HelpX, By, HelpW, 44.f, TEXT("Phone help"), EButton::Quiet,
			         [] { FPlatformProcess::LaunchURL(PhoneHelpUrl, nullptr, nullptr); }, nullptr, 16.f, false, 10.f);
		}
		const FString Key = FString::Printf(TEXT("use%d"), I);
		if (S.bInUse)
		{
			// In use: clickable outline in green — clicking disconnects the sensor.
			const FSlateFontInfo F = P.Font("Bold", 16.f);
			const float Lw = P.Width(TEXT("In use"), F) + 28.f;
			C.Button(
			    Key, Bx, By, 120.f, 44.f, TEXT(""), EButton::Quiet,
			    [M, bStrap]
			    {
				    ARidePawn* R = M->Rider();
				    if (ITrainer* Tr = R ? R->CurrentTrainer() : nullptr)
				    {
					    bStrap ? Tr->PickStrap(TEXT("-")) : Tr->Pick(TEXT("-"));
				    }
			    },
			    nullptr, 16.f, false, 10.f);
			P.Border(Bx, By, 120.f, 44.f, 10.f, WithAlpha(Ok, 0.5f));
			P.Icon(Icons::Check, Bx + (120.f - Lw) * 0.5f, By + 12.f, 20.f, Ok);
			P.Text(Bx + (120.f - Lw) * 0.5f + 28.f, Mid(By + 22.f, 16.f), TEXT("In use"), F, Ok);
		}
		else
		{
			const FString Name = S.Name;
			C.Button(Key, Bx, By, 120.f, 44.f, TEXT("Use"), EButton::Primary,
			         [M, Name, bStrap]
			         {
				         ARidePawn* R = M->Rider();
				         if (ITrainer* Tr = R ? R->CurrentTrainer() : nullptr)
				         {
					         bStrap ? Tr->PickStrap(Name) : Tr->Pick(Name);
				         }
			         },
			         nullptr, 16.f, false, 10.f);
		}
		Ry += 76.f;
	}
	Y += Ph + 28.f;

	// What's coming in now: three cards side by side.
	const FTrainerReading Reading = Pawn ? Pawn->Reading : FTrainerReading();
	struct FCard
	{
		const TCHAR* Icon;
		const TCHAR* Name;
		double Value;
		const TCHAR* Unit;
		FLinearColor Colour;
	};
	const FCard Cards[3] = {{Icons::Bolt, TEXT("Power"), Reading.Watts, TEXT("W"), C.Accent},
	                        {Icons::Cadence, TEXT("Cadence"), Reading.CadenceRpm, TEXT("rpm"), Sky},
	                        {Icons::HeartIcon, TEXT("Heart rate"), Reading.HeartRateBpm, TEXT("bpm"), Heart}};
	const float Cw = (Wd - 24.f) / 3.f, Ch = 96.f;
	for (int32 I = 0; I < 3; ++I)
	{
		const float Cx = X + I * (Cw + 12.f);
		const bool bOn = Cards[I].Value > 0.0;
		C.Panel(Cx, Y, Cw, Ch, 16.f);
		P.Disc(Cx + 48.f, Y + Ch * 0.5f, 24.f, InkA(bOn ? 0.08f : 0.04f));
		P.Icon(Cards[I].Icon, Cx + 36.f, Y + Ch * 0.5f - 12.f, 24.f, bOn ? Cards[I].Colour : InkA(0.4f));
		P.Text(Cx + 90.f, Y + 36.f, Cards[I].Name, P.Font("Medium", 14.f), Muted);
		const FString Value = bOn ? FString::Printf(TEXT("%.0f"), Cards[I].Value) : FString(TEXT("–"));
		const float Vw = P.Text(Cx + 90.f, Y + 76.f, Value, P.Font("Bold", 38.f), Ink);
		P.Text(Cx + 96.f + Vw, Y + 76.f, Cards[I].Unit, P.Font("Medium", 16.f), Soft);
	}
	Y += Ch + 28.f;

	// What it works with, and the way on.
	const bool bBefore = Pawn && !Pawn->bStarted;
	const FString Cta = bBefore ? TEXT("Choose a route") : TEXT("Back");
	const float Bw = C.ButtonWidth(Cta, 26.f, bBefore, 36.f) + 24.f;
	P.Text(X, Mid(Y + 34.f, 14.f), TEXT("Smart trainers (FTMS), power meters and heart-rate straps."),
	       P.Font("Medium", 14.f), Muted);
	C.Button(TEXT("routes"), X + Wd - Bw, Y, Bw, 68.f, Cta, EButton::Primary,
	         [M, bBefore] { bBefore ? M->Show(ERideMenuPage::Routes) : M->GoBack(); },
	         bBefore ? Icons::Arrow : nullptr, 26.f, true, 14.f, true);

#if !UE_BUILD_SHIPPING
	// The simulated trainer, for testing without one: a quiet link at the foot of the page, not a
	// switch at its top (the user, 4 Dec: "make the simulated trainer a little harder to find").
	if (Pawn)
	{
		const bool bSim = Pawn->TrainerSource == ARidePawn::TrainerSources[0];
		const FString Link = bSim ? TEXT("Simulated trainer on · use Bluetooth")
		                          : TEXT("No trainer? Ride a simulated one");
		const FSlateFontInfo F = P.Font("Medium", 13.f);
		const float Lw = P.Width(Link, F) + 8.f, Ly = Y + 96.f;
		const float L = C.Lift(TEXT("sim_link"));
		// Faint at rest, like the other secondary text: 32% ink was too faint (Gemini's QA, 5 Dec).
		P.Text(X, Mid(Ly + 12.f, 13.f), Link, F, bSim ? Soft : Faint * (1.f - L) + Ink * L);
		C.Hit(TEXT("sim_link"), X - 4.f, Ly, Lw, 24.f).OnClick = [M, bSim]
		{
			if (ARidePawn* R = M->Rider())
			{
				R->UseTrainer(ARidePawn::TrainerSources[bSim ? 1 : 0]);
			}
		};
	}
#endif
}

// ---- Settings ------------------------------------------------------------------------------------

void URideMenu::PaintSettings(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.6f);
	PaintHeader(C, TEXT("Settings"));

	// The tabs.
	C.Panel(64.f, 150.f, 320.f, 866.f);
	constexpr int32 Tabs = static_cast<int32>(ERideSettingsTab::Count);
	const TCHAR* Names[Tabs] = {TEXT("Graphics"), TEXT("Detail"), TEXT("Ride"), TEXT("Power panel"), TEXT("Sounds"), TEXT("Rider"), TEXT("Kit"), TEXT("Strava"), TEXT("Credits")};
	const TCHAR* TabIcons[Tabs] = {Icons::Screen, Icons::Sliders, Icons::Bike, Icons::Bolt, Icons::Signal, Icons::Rider, Icons::Kit, Icons::Pulse, Icons::HeartIcon};
	const FLinearColor TabInk = FMath::Lerp(C.Accent, FLinearColor::White, 0.45f);
	for (int32 I = 0; I < Tabs; ++I)
	{
		const FString Key = FString::Printf(TEXT("tab%d"), I);
		const float Y = 166.f + I * 64.f;
		const bool bOn = static_cast<int32>(Tab) == I;
		const float L = C.Lift(Key);
		if (bOn || L > 0.001f)
		{
			P.Round(80.f, Y, 288.f, 60.f, 12.f, bOn ? WithAlpha(C.Accent, 0.14f) : InkA(0.07f * L));
		}
		P.Icon(TabIcons[I], 100.f, Y + 19.f, 22.f, bOn ? TabInk : Soft);
		P.Text(140.f, Mid(Y + 30.f, 19.f), Names[I], P.Font("Bold", 19.f), bOn ? TabInk : Ink);
		C.Ring(Key, 80.f, Y, 288.f, 60.f, 12.f);
		FHit& H = C.Hit(Key, 80.f, Y, 288.f, 60.f);
		H.OnClick = [M, I] { M->SetTab(static_cast<ERideSettingsTab>(I)); };
	}

	// The section.
	const float Sx = 416.f, Sw = C.W - 64.f - Sx;
	C.Panel(Sx, 150.f, Sw, 866.f);
	const float Left = Sx + 48.f, Right = Sx + Sw - 48.f;
	const float InnerW = FMath::Max(Right - Left, 320.f);
	// Scale sliders horizontally with the section width so narrow viewports never collide with labels.
	const float SliderW = FMath::Clamp(InnerW * 0.44f, 240.f, 560.f);
	P.Text(Left, 222.f, Names[static_cast<int32>(Tab)], P.Serif(36.f), Ink);
	float Y = 250.f;
	// A setting's name and hint, cut to the room the control on its right leaves (a slider unless
	// said otherwise).
	auto Row = [&](const FString& Name, const FString& Hint, float ControlW = 0.f)
	{
		const float TextMaxW = FMath::Max(140.f, InnerW - (ControlW > 0.f ? ControlW : SliderW) - 36.f);
		const float Cy = Y + 46.f;
		P.Text(Left, Cy - 4.f, P.Fit(Name, P.Font("Bold", 20.f), TextMaxW), P.Font("Bold", 20.f), Ink);
		P.Text(Left, Cy + 22.f, P.Fit(Hint, P.Font("Medium", 15.f), TextMaxW), P.Font("Medium", 15.f), Muted);
		P.Rect(Left, Y + 92.f, Right - Left, 1.f, InkA(0.08f));
		Y += 92.f;
		return Cy;
	};
	// A row whose control is a segmented choice, which is as wide as its options.
	auto Choice = [&](const FString& Key, const FString& Name, const FString& Hint, const TArray<FString>& Options,
	                  int32 Chosen, TFunction<void(int32)> Pick)
	{
		const float Wd = C.SegmentedWidth(Options, 15.f, 96.f);
		const float Cy = Row(Name, Hint, Wd);
		C.Segmented(Key, Right - Wd, Cy - 26.f, Options, Chosen, MoveTemp(Pick), 42.f, 15.f, 96.f);
	};
	UGameUserSettings* V = Video();
	// A change to the rider's profile, saved and ridden with at once.
	auto Edit = [M](auto Change)
	{
		if (ARidePawn* R = M->Rider())
		{
			FRideProfile Changed = R->Profile;
			Change(Changed);
			R->SetProfile(Changed);
		}
	};
	// A slider over one of the profile's numbers, Lo..Hi in Step, shown with Unit.
	auto Slide = [&](const FString& Key, float Cy, float FRideProfile::*Field, float Lo, float Hi, float Step,
	                 const TCHAR* Unit)
	{
		const float Value = Pawn->Profile.*Field;
		auto Write = [Edit, Field, Lo, Hi, Step](float NewValue)
		{
			NewValue = FMath::Clamp(FMath::RoundToFloat(NewValue / Step) * Step, Lo, Hi);
			Edit([Field, NewValue](FRideProfile& Pr)
			     {
				     Pr.*Field = NewValue;
				     // The Detail tab's grass reach is the rider's own graphics setting too.
				     Pr.bTuneGraphics = Pr.bTuneGraphics && Field != &FRideProfile::Grass;
			     });
		};
		C.Slider(Key, Right - SliderW, Cy, SliderW, (Value - Lo) / (Hi - Lo), FString::Printf(TEXT("%.0f%s"), Value, Unit),
		         [Write, Lo, Hi](float Share) { Write(FMath::Lerp(Lo, Hi, Share)); },
		         [Write, Value, Step](int32 By) { Write(Value + By * Step); });
	};

	if (Tab == ERideSettingsTab::Graphics && V)
	{
		const int32 Overall = V->GetOverallScalabilityLevel();
		Choice(TEXT("overall"), TEXT("Quality"), Overall < 0 ? TEXT("Custom, set in Detail") : TEXT("Sets every detail setting at once"),
		       Qualities(), Overall,
		       [Edit](int32 I)
		       {
			       Video()->SetOverallScalabilityLevel(I);
			       Apply();
			       Edit([I](FRideProfile& Pr)
			            {
				            Pr.GraphicsQuality = I;
				            Pr.bTuneGraphics = false; // the rider's choice from now on
			            });
		       });
		// TSR's presets: the share of the screen's pixels it renders before sharpening them back up.
		static const int32 Scales[4] = {100, 75, 67, 50};
		float Normalized = 1.f, Percent = 100.f, Min = 0.f, Max = 100.f;
		V->GetResolutionScaleInformationEx(Normalized, Percent, Min, Max);
		int32 ScaleAt = 0;
		for (int32 I = 0; I < 4; ++I)
		{
			ScaleAt = FMath::Abs(Percent - Scales[I]) < FMath::Abs(Percent - Scales[ScaleAt]) ? I : ScaleAt;
		}
		Choice(TEXT("scale"),
		       TEXT("Upscaling"),
		           ScaleAt == 0 ? FString(TEXT("Full resolution. Sharpest, but the slowest"))
		                        : FString::Printf(TEXT("Renders at %d%% resolution and upscales with TSR"),
		                                          Scales[ScaleAt]),
		       {TEXT("Off"), TEXT("Quality"), TEXT("Balanced"), TEXT("Performance")}, ScaleAt,
		       [Edit](int32 I)
		       {
			       Video()->SetResolutionScaleValueEx(Scales[I]);
			       Apply();
			       Edit([I](FRideProfile& Pr)
			            {
				            Pr.Upscaling = I;
				            Pr.bTuneGraphics = false;
			            });
		       });
		static const float Caps[5] = {30.f, 60.f, 90.f, 120.f, 0.f};
		const float Cap = V->GetFrameRateLimit();
		int32 CapAt = 4;
		for (int32 I = 0; I < 5; ++I)
		{
			CapAt = FMath::IsNearlyEqual(Cap, Caps[I], 0.5f) ? I : CapAt;
		}
		Choice(TEXT("cap"), TEXT("Frame rate cap"), TEXT("Caps the frame rate to keep it steady"),
		       {TEXT("30"), TEXT("60"), TEXT("90"), TEXT("120"), TEXT("None")}, CapAt,
		       [Edit](int32 I)
		       {
			       Video()->SetFrameRateLimit(Caps[I]);
			       Apply();
			       Edit([](FRideProfile& Pr) { Pr.bTuneGraphics = false; });
		       });
		Choice(TEXT("vsync"), TEXT("VSync"), TEXT("No tearing, a little more latency"), {TEXT("Off"), TEXT("On")},
		       V->IsVSyncEnabled() ? 1 : 0,
		       [Edit](int32 I)
		       {
			       Video()->SetVSyncEnabled(I == 1);
			       Apply();
			       Edit([](FRideProfile& Pr) { Pr.bTuneGraphics = false; });
		       });
		static const EWindowMode::Type Modes[3] = {EWindowMode::Fullscreen, EWindowMode::WindowedFullscreen,
		                                           EWindowMode::Windowed};
		const int32 ModeAt = FMath::Max(0, static_cast<int32>(
			std::find(std::begin(Modes), std::end(Modes), V->GetFullscreenMode()) - std::begin(Modes)) % 3);
		Choice(TEXT("window"), TEXT("Display"), TEXT("Borderless switches apps fastest"),
		       {TEXT("Fullscreen"), TEXT("Borderless"), TEXT("Windowed")}, ModeAt,
		       [Edit](int32 I)
		       {
			       Video()->SetFullscreenMode(Modes[I]);
			       Apply();
			       Edit([](FRideProfile& Pr) { Pr.bTuneGraphics = false; });
		       });
		// Query OS-supported fullscreen resolutions (cached briefly so painting doesn't poll the driver every frame).
		static TArray<FIntPoint> CachedSupportedRes;
		static double NextResQueryTime = -1.0;
		const double NowSec = FPlatformTime::Seconds();
		if (NextResQueryTime < 0.0 || NowSec >= NextResQueryTime)
		{
			CachedSupportedRes.Reset();
			UKismetSystemLibrary::GetSupportedFullscreenResolutions(CachedSupportedRes);
			NextResQueryTime = NowSec + 5.0;
		}
		std::vector<Veloverse::ScreenResolutions::FRes> SupportedRes;
		SupportedRes.reserve(CachedSupportedRes.Num());
		for (const FIntPoint& R : CachedSupportedRes)
		{
			SupportedRes.push_back({R.X, R.Y});
		}
		const FIntPoint CurrentRes = V->GetScreenResolution();
		const FIntPoint DesktopRes = V->GetDesktopResolution();
		const auto ResList = Veloverse::ScreenResolutions::BuildList(
		    SupportedRes, {CurrentRes.X, CurrentRes.Y}, {DesktopRes.X, DesktopRes.Y});
		TArray<FString> ResLabels;
		ResLabels.Reserve(static_cast<int32>(ResList.size()));
		for (const auto& R : ResList)
		{
			ResLabels.Add(FString::Printf(TEXT("%d\u00D7%d"), R.X, R.Y));
		}
		const int32 ResCount = ResLabels.Num();
		const int32 ResAt = Veloverse::ScreenResolutions::FindIndex(ResList, {CurrentRes.X, CurrentRes.Y});
		const FString ResHint =
		    V->GetFullscreenMode() == EWindowMode::WindowedFullscreen
		        ? TEXT("Applies in Fullscreen and Windowed (Borderless uses desktop)")
		        : TEXT("Output screen or window resolution");
		auto ApplyRes = [Edit, ResList](int32 I)
		{
			const int32 Clamped = FMath::Clamp(I, 0, static_cast<int32>(ResList.size()) - 1);
			const auto Chosen = ResList[Clamped];
			Video()->SetScreenResolution(FIntPoint(Chosen.X, Chosen.Y));
			Apply();
			Edit([](FRideProfile& Pr) { Pr.bTuneGraphics = false; });
		};
		if (C.SegmentedWidth(ResLabels, 15.f, 96.f) <= InnerW * 0.58f)
		{
			Choice(TEXT("res"), TEXT("Resolution"), ResHint, ResLabels, ResAt, ApplyRes);
		}
		else
		{
			// Many monitor modes won't fit in a segmented strip: use a compact chevron stepper.
			const float StepperW = 280.f, StepperH = 52.f, BtnW = 48.f;
			const float Cy = Row(TEXT("Resolution"), ResHint, StepperW);
			const float StepperX = Right - StepperW, StepperY = Cy - 26.f;
			const bool bCanPrev = ResAt > 0;
			const bool bCanNext = ResAt + 1 < ResCount;
			P.Round(StepperX, StepperY, StepperW, StepperH, 12.f, InkA(0.03f));
			P.Border(StepperX, StepperY, StepperW, StepperH, 12.f, InkA(0.12f));
			if (bCanPrev)
			{
				const float Lp = C.Lift(TEXT("res_prev"));
				if (Lp > 0.001f)
				{
					P.Round(StepperX + 5.f, StepperY + 5.f, BtnW - 5.f, StepperH - 10.f, 8.f, InkA(0.1f * Lp));
				}
			}
			if (bCanNext)
			{
				const float Ln = C.Lift(TEXT("res_next"));
				if (Ln > 0.001f)
				{
					P.Round(StepperX + StepperW - BtnW, StepperY + 5.f, BtnW - 5.f, StepperH - 10.f, 8.f,
					        InkA(0.1f * Ln));
				}
			}
			P.Icon(Icons::ChevronLeft, StepperX + 16.f, StepperY + 16.f, 20.f, bCanPrev ? Ink : InkA(0.3f));
			P.Icon(Icons::Chevron, StepperX + StepperW - 36.f, StepperY + 16.f, 20.f, bCanNext ? Ink : InkA(0.3f));
			P.Text(StepperX + StepperW * 0.5f, Mid(StepperY + StepperH * 0.5f, 15.f), ResLabels[ResAt],
			       P.Font("Bold", 15.f), Ink, EAlign::Centre);
			C.Ring(TEXT("res"), StepperX, StepperY, StepperW, StepperH, 12.f);
			auto StepRes = [ApplyRes, ResAt, ResCount](int32 Delta)
			{
				const int32 Next = Veloverse::ScreenResolutions::StepIndex(ResAt, Delta, ResCount);
				if (Next != ResAt)
				{
					ApplyRes(Next);
				}
			};
			FHit& MainHit = C.Hit(TEXT("res"), StepperX, StepperY, StepperW, StepperH);
			MainHit.OnLeft = [StepRes] { StepRes(-1); };
			MainHit.OnRight = [StepRes] { StepRes(1); };
			MainHit.OnClick = [ApplyRes, ResAt, ResCount]
			{ ApplyRes(ResAt + 1 < ResCount ? ResAt + 1 : 0); };
			if (bCanPrev)
			{
				C.Hit(TEXT("res_prev"), StepperX, StepperY, BtnW, StepperH).OnClick = [StepRes] { StepRes(-1); };
			}
			if (bCanNext)
			{
				C.Hit(TEXT("res_next"), StepperX + StepperW - BtnW, StepperY, BtnW, StepperH).OnClick =
				    [StepRes] { StepRes(1); };
			}
		}
		Choice(TEXT("fps"), TEXT("Frame rate counter"), TEXT("Shows FPS in the corner while you ride"),
		       {TEXT("Off"), TEXT("On")}, Pawn->Profile.bFps ? 1 : 0,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bFps = I == 1; }); });
		Choice(TEXT("suggest"), TEXT("Graphics suggestions"), TEXT("Offers a preset that suits your frame rate as you ride"),
		       {TEXT("Off"), TEXT("On")}, Pawn->Profile.bTuneGraphics ? 1 : 0,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bTuneGraphics = I == 1; }); });
	}
	else if (Tab == ERideSettingsTab::Detail && V)
	{
		struct FGroup
		{
			const TCHAR* Key;
			const TCHAR* Name;
			const TCHAR* Hint;
			int32 (UGameUserSettings::*Get)() const;
			void (UGameUserSettings::*Set)(int32);
		};
		static const FGroup Groups[6] = {
			{TEXT("view"), TEXT("View distance"), TEXT("How far away trees and rocks are drawn"),
			 &UGameUserSettings::GetViewDistanceQuality, &UGameUserSettings::SetViewDistanceQuality},
			{TEXT("shadows"), TEXT("Shadows"), TEXT("Their sharpness and draw distance"), &UGameUserSettings::GetShadowQuality,
			 &UGameUserSettings::SetShadowQuality},
			{TEXT("gi"), TEXT("Lighting"), TEXT("Light bounced from the ground and leaves"),
			 &UGameUserSettings::GetGlobalIlluminationQuality, &UGameUserSettings::SetGlobalIlluminationQuality},
			{TEXT("reflect"), TEXT("Reflections"), TEXT("Water and wet roads"), &UGameUserSettings::GetReflectionQuality,
			 &UGameUserSettings::SetReflectionQuality},
			{TEXT("foliage"), TEXT("Foliage"), TEXT("How thick the grass and plants grow"),
			 &UGameUserSettings::GetFoliageQuality, &UGameUserSettings::SetFoliageQuality},
			{TEXT("effects"), TEXT("Effects"), TEXT("Rain, mist and dust"), &UGameUserSettings::GetVisualEffectQuality,
			 &UGameUserSettings::SetVisualEffectQuality},
		};
		for (const FGroup& G : Groups)
		{
			const auto Set = G.Set;
			Choice(G.Key, G.Name, G.Hint, Qualities(), (V->*G.Get)(),
			       [Set, Edit](int32 I)
			       {
				       (Video()->*Set)(I);
				       Apply();
				       Edit([](FRideProfile& Pr) { Pr.bTuneGraphics = false; });
			       });
		}
		if (Pawn)
		{
			Slide(TEXT("grass"), Row(TEXT("Grass reach"), TEXT("How far away grass is drawn")),
			      &FRideProfile::Grass, 20.f, 160.f, 5.f, TEXT("%"));
		}
	}
	else if (Tab == ERideSettingsTab::Ride && Pawn)
	{
		Choice(TEXT("units"), TEXT("Units"), TEXT("Distance, speed and climbing"),
		       {TEXT("Metric"), TEXT("Imperial")}, U::bImperial ? 1 : 0,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bImperial = I == 1; }); });
		Slide(TEXT("difficulty"),
		      Row(TEXT("Trainer difficulty"), TEXT("Resistance feel only (3 mph floor at 50% or less)")),
		      &FRideProfile::Difficulty, 0.f, 100.f, 5.f, TEXT("%"));
		Choice(TEXT("erg"), TEXT("ERG in workouts"), TEXT("The trainer holds each step's power. Press E to toggle mid-ride"),
		       {TEXT("On"), TEXT("Off")}, Pawn->bErg ? 0 : 1,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bErg = I == 0; }); });
		Choice(TEXT("prghost"), TEXT("Climb PR ghost"), TEXT("Race a ghost of your personal best on timed climbs"),
		       {TEXT("On"), TEXT("Off")}, Pawn->Profile.bPrGhost ? 0 : 1,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bPrGhost = I == 0; }); });
		Slide(TEXT("fov"), Row(TEXT("Field of view"), TEXT("How wide your view is. Wider feels faster")),
		      &FRideProfile::Fov, 45.f, 100.f, 1.f, TEXT("°"));
		Slide(TEXT("look"), Row(TEXT("Look speed"), TEXT("How fast the mouse turns your head")),
		      &FRideProfile::LookSpeed, 25.f, 400.f, 25.f, TEXT("%"));
		Slide(TEXT("hudscale"), Row(TEXT("HUD scale"), TEXT("Scales the on-screen gauges, climb profile and dock")),
		      &FRideProfile::HudScale, 70.f, 125.f, 5.f, TEXT("%"));
		Choice(TEXT("bikecomputer"), TEXT("Bike computer"), TEXT("Out-front GPS head unit with live ride telemetry"),
		       {TEXT("On"), TEXT("Off")}, Pawn->Profile.bBikeComputer ? 0 : 1,
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.bBikeComputer = I == 0; }); });
	}
	else if (Tab == ERideSettingsTab::Panel && Pawn)
	{
		PaintPanelSettings(C, Left, Right, Y);
	}
	else if (Tab == ERideSettingsTab::Sounds && Pawn)
	{
		Slide(TEXT("mastervol"), Row(TEXT("Master volume"), TEXT("Overall ride volume")),
		      &FRideProfile::MasterVolume, 0.f, 100.f, 5.f, TEXT("%"));
		Slide(TEXT("musicvol"), Row(TEXT("Music"), TEXT("Menu music and ride cues")),
		      &FRideProfile::MusicVolume, 0.f, 100.f, 5.f, TEXT("%"));
		Slide(TEXT("bikevol"),
		      Row(TEXT("Bike & wind"), TEXT("Wind, tires, freehub and chain")),
		      &FRideProfile::BikeVolume, 0.f, 100.f, 5.f, TEXT("%"));
		Slide(TEXT("ambvol"),
		      Row(TEXT("Nature ambience"), TEXT("Rain, ocean surf and birds")),
		      &FRideProfile::AmbienceVolume, 0.f, 100.f, 5.f, TEXT("%"));
	}
	else if (Tab == ERideSettingsTab::Rider && Pawn)
	{
		for (int32 I = 0; I < UE_ARRAY_COUNT(RiderSlides); ++I)
		{
			PaintRiderSlider(C, I, Right - SliderW, Row(RiderSlides[I].Name, RiderSlides[I].Hint), SliderW);
		}
		Choice(TEXT("motion"), TEXT("Motion"), TEXT("Camera sway, bike lean and speed zoom"),
		       {TEXT("Off"), TEXT("Low"), TEXT("Medium"), TEXT("High")}, Pawn->Profile.MotionLevel(),
		       [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.SetMotionLevel(I); }); });
		// The HUD's colour: any of them, from the start.
		const auto& Themes = Veloverse::Themes();
		const float Cy = Row(TEXT("HUD color"), TEXT("Accent color for the HUD and menus"), Themes.size() * 52.f);
		float X = Right - Themes.size() * 52.f + 8.f;
		for (const Veloverse::FTheme& Theme : Themes)
		{
			const FString Name = UTF8_TO_TCHAR(Theme.Name);
			const FString Key = TEXT("theme") + Name;
			const bool bOn = Pawn->Profile.Theme == Name;
			const FLinearColor Colour = Hex(Theme.Rgb, 1.f);
			if (bOn)
			{
				P.Border(X - 5.f, Cy - 27.f, 54.f, 54.f, 27.f, Ink, 2.f);
			}
			P.Disc(X + 22.f, Cy, 20.f, Colour);
			C.Ring(Key, X - 2.f, Cy - 24.f, 48.f, 48.f, 24.f);
			C.Hit(Key, X - 2.f, Cy - 24.f, 48.f, 48.f).OnClick = [Edit, Name] { Edit([Name](FRideProfile& Pr) { Pr.Theme = Name; }); };
			if (C.Hot(Key) || bOn)
			{
				P.Text(X + 22.f, Cy + 44.f, Name,
				       P.Font("Medium", 13.f), Muted, EAlign::Centre);
			}
			X += 52.f;
		}
	}
	else if (Tab == ERideSettingsTab::Strava)
	{
		PaintStravaSettings(C, Left, Right, Y);
	}
	else if (Tab == ERideSettingsTab::Credits)
	{
		static const TCHAR* GithubUrl = TEXT("https://github.com/veloverse/veloverse");

		P.Text(Left, Y + 18.f, P.Fit(TEXT("An open-world indoor cycling simulator with smart-trainer control and structured workouts."), P.Font("Medium", 17.f), InnerW),
		       P.Font("Medium", 17.f), Soft);
		Y += 32.f;

		// Quick links to the website and the repository.
		const float BtnGap = 14.f;
		const float DocsW = C.ButtonWidth(TEXT("Veloverse website"), 16.f, true, 22.f);
		const float GhW = C.ButtonWidth(TEXT("GitHub repository"), 16.f, true, 22.f);
		C.Button(TEXT("cred_docs"), Left, Y, DocsW, 44.f, TEXT("Veloverse website"), EButton::Primary,
		         [] { FPlatformProcess::LaunchURL(DocsUrl, nullptr, nullptr); }, Icons::Globe, 16.f, false, 12.f);
		C.Button(TEXT("cred_github"), Left + DocsW + BtnGap, Y, GhW, 44.f, TEXT("GitHub repository"), EButton::Outline,
		         [] { FPlatformProcess::LaunchURL(GithubUrl, nullptr, nullptr); }, Icons::Arrow, 16.f, false, 12.f);
		Y += 52.f;

		// Two columns from here: what the game is built with, then everything that asks to be named.
		const float ColGap = 32.f;
		const float ColW = (InnerW - ColGap) * 0.5f;
		// Below 1080 lines a long bold title draws up to 4% wider than it measures, so the author
		// after it keeps that much clear.
		const float Drawn = 1.05f;
		auto Cell = [&](int32 I, float RowH, const FString& Title, const FString& Tail, const FString& Detail)
		{
			const float X = Left + (I % 2) * (ColW + ColGap);
			const float Top = Y + (I / 2) * RowH;
			const FSlateFontInfo TitleFont = P.Font("Bold", 16.f);
			const FSlateFontInfo DetailFont = P.Font("Medium", 14.f);
			const float TailW = Tail.IsEmpty() ? 0.f : P.Width(Tail, DetailFont) + 8.f;
			const float TitleW = P.Text(X, Top + 17.f, P.Fit(Title, TitleFont, (ColW - TailW) / Drawn), TitleFont, Ink);
			P.Text(X + TitleW * Drawn + 8.f, Top + 17.f, Tail, DetailFont, Soft);
			P.Text(X, Top + 35.f, P.Fit(Detail, DetailFont, ColW), DetailFont, Muted);
		};
		auto Heading = [&](const TCHAR* Text)
		{
			P.Rect(Left, Y + 4.f, InnerW, 1.f, InkA(0.08f));
			P.Text(Left, Y + 24.f, Text, P.Font("Bold", 19.f), C.Accent);
			Y += 32.f;
		};

		const TCHAR* Built[][2] = {
		    {TEXT("Engine & Rendering"), TEXT("Unreal Engine 5 (Nanite, Lumen, Virtual Shadow Maps, TSR)")},
		    {TEXT("Environment & Foliage"), TEXT("Quixel Megascans and Fab creators; Poly Haven (CC0)")},
		    {TEXT("People & Clothing"), TEXT("MakeHuman and its community's asset packs (CC0)")},
		    {TEXT("Typography & Icons"), TEXT("Fraunces, Source Serif 4, Inter (OFL 1.1); Lucide (ISC)")},
		    {TEXT("Cycling Standards"), TEXT("Bluetooth FTMS / CPS / CSC / HRS, Garmin FIT, GPX, Zwift ZWO")},
		};
		for (int32 I = 0; I < UE_ARRAY_COUNT(Built); ++I)
		{
			Cell(I, 42.f, Built[I][0], FString(), Built[I][1]);
		}
		// The open data a map is built from, in the grid's last cell. A dev map's ships in the package
		// too, so it is named whether or not the map is offered.
		int32 Named = UE_ARRAY_COUNT(Built);
		for (const Veloverse::FMapDef* Map : Veloverse::Maps::AvailableMaps(true))
		{
			FString Sources = UTF8_TO_TCHAR(Map->Credits);
			if (!Sources.IsEmpty())
			{
				Sources.RemoveFromStart(TEXT("Map data: "));
				Cell(Named++, 42.f, TEXT("Map data"), FString(), Sources);
			}
		}
		Y += 42.f * ((Named + 1) / 2);

		auto Credit = [&](int32 I, const FRideCredit& Cr)
		{
			Cell(I, 41.f, Cr.Title, Cr.Author,
			     FString::Printf(TEXT("%s \u00b7 %s \u00b7 %s"), Cr.Licence, Cr.Changes, Cr.Link));
		};
		Heading(TEXT("Sound & music"));
		int32 N = 0;
		for (const FRideCredit& Cr : RideSoundCredits)
		{
			Credit(N++, Cr);
		}
		Credit(N++, RideSunoCredit);
		Y += 41.f * ((N + 1) / 2);

		Heading(TEXT("3D models"));
		for (int32 I = 0; I < UE_ARRAY_COUNT(RideModelCredits); ++I)
		{
			// The whole width each: a Fab listing's address is too long for a column.
			const FRideCredit& Cr = RideModelCredits[I];
			const FSlateFontInfo TitleFont = P.Font("Bold", 16.f);
			const FSlateFontInfo DetailFont = P.Font("Medium", 14.f);
			const float TitleW = P.Text(Left, Y + 17.f, Cr.Title, TitleFont, Ink);
			P.Text(Left + TitleW * Drawn + 8.f, Y + 17.f, Cr.Author, DetailFont, Soft);
			P.Text(Left, Y + 35.f, FString::Printf(TEXT("%s \u00b7 %s \u00b7 %s"), Cr.Licence, Cr.Changes, Cr.Link),
			       DetailFont, Muted);
			Y += 42.f;
		}
		P.Text(Left, Y + 16.f, TEXT("Licences: creativecommons.org/licenses/by/4.0 \u00b7 creativecommons.org/publicdomain/zero/1.0"),
		       P.Font("Medium", 13.f), Muted);
		Y += 24.f;
		P.Rect(Left, Y + 4.f, InnerW, 1.f, InkA(0.08f));
		const FSlateFontInfo NoticeFont = P.Font("Medium", 13.f);
		float NoticeY = Y + 22.f;
		NoticeY += 18.f * P.Wrap(Left, NoticeY, InnerW, 18.f, RideEngineNotice, NoticeFont, Muted);
		P.Wrap(Left, NoticeY, InnerW, 18.f, RideEngineCopyright, NoticeFont, Muted);
	}
}

// ---- Stats ---------------------------------------------------------------------------------------

void URideMenu::PaintStats(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.66f);
	if (bStatsAdvanced && PaintChartEditor(C)) return;
	PaintHeader(C, TEXT("Stats"));
	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 640.f);
	const float Gap = 24.f;

	// Top right: Overview | Advanced mode switch + Period selector.
	const TArray<FString> Periods = {TEXT("Week"), TEXT("Month"), TEXT("Year"), TEXT("All time")};
	const float MinSeg = FMath::Clamp(C.W * 0.045f, 70.f, 88.f);
	const float Sw = C.SegmentedWidth(Periods, 16.f, MinSeg);
	const float PeriodX = RightEdge - Sw;
	C.Segmented(TEXT("period"), PeriodX, 48.f, Periods, Period, [M](int32 I) { M->Period = I; }, 44.f, 16.f, MinSeg);
	const TArray<FString> Views = {TEXT("Overview"), TEXT("Advanced")};
	const float ViewMin = FMath::Clamp(C.W * 0.055f, 84.f, 108.f);
	const float ViewW = C.SegmentedWidth(Views, 16.f, ViewMin);
	const float ViewX = PeriodX - 16.f - ViewW;
	C.Segmented(TEXT("stats_view"), ViewX, 48.f, Views, bStatsAdvanced ? 1 : 0,
	            [M](int32 I)
	            {
		            M->bStatsAdvanced = (I == 1);
		            M->StatsScroll = 0.f;
	            },
	            44.f, 16.f, ViewMin);
	const float ImpW = C.ButtonWidth(TEXT("Import rides"), 15.f, true, 18.f);
	const float ImpX = ViewX - 16.f - ImpW;
	// As tall as the Segmented plates beside it (44 + 10), so the three line up (the user, 30 Nov:
	// it sat 5 px high).
	C.Button(TEXT("stats_import"), ImpX, 48.f, ImpW, 54.f, TEXT("Import rides"), EButton::Outline,
	         [M]
	         {
		         if (const ARidePawn* R = M->Rider())
		         {
			         int32 Skipped = 0;
			         const int32 Added = FRideRecorder::ImportRides(R->Profile, Skipped);
			         if (Added > 0)
			         {
				         M->ReadHistory();
				         M->WorkOutStats();
				         M->SetIoStatus(FString::Printf(TEXT("Imported %d %s"), Added, Added == 1 ? TEXT("ride") : TEXT("rides")));
			         }
			         else
			         {
				         FPlatformProcess::ExploreFolder(*FRideRecorder::ImportFolder());
				         M->SetIoStatus(TEXT("Drop Zwift / Garmin .fit or .gpx files into Import/ then click again"));
			         }
		         }
	         },
	         Icons::Download, 15.f, false, 10.f);
	if (!IoStatus.IsEmpty())
	{
		P.Text(RightEdge, 110.f, IoStatus, P.Font("Bold", 13.f), C.Accent, EAlign::Right);
	}
	if (Pawn)
	{
		const Veloverse::FLevel Level = Veloverse::LevelFor(Pawn->Profile.Xp);
		const float Lx = 140.f + P.Width(TEXT("Stats"), P.Serif(44.f)) + 28.f;
		const float BarW = FMath::Clamp(ImpX - 28.f - Lx, 120.f, 240.f);
		if (ImpX - 28.f - Lx >= 120.f)
		{
			// Centred on the header's line (y 75), with the title and the controls at the right.
			P.Text(Lx, 72.f, FString::Printf(TEXT("Level %d"), Level.Level), P.Font("Bold", 15.f), Ink);
			P.Text(Lx + BarW, 72.f,
			       Level.Needed > 0 ? FString::Printf(TEXT("%s / %s XP"), *Thousands(Level.Into), *Thousands(Level.Needed))
			                        : FString(TEXT("Top level")),
			       P.Font("Medium", 15.f), Muted, EAlign::Right);
			P.Round(Lx, 84.f, BarW, 6.f, 3.f, InkA(0.14f));
			P.Round(Lx, 84.f, FMath::Max(BarW * static_cast<float>(Level.Fraction()), 6.f), 6.f, 3.f, C.Accent);
		}
	}

	// Scrollable viewport for all stats cards.
	const float ScrollTop = 122.f;
	const float ScrollBottom = 1044.f;
	const float ScrollH = ScrollBottom - ScrollTop;
	const float ScrollY = FMath::Clamp(StatsScroll, 0.f, FMath::Max(StatsScrollMax, 0.f));
	StatsScroll = ScrollY;

	if (bStatsAdvanced)
	{
		PaintStatsAdvanced(C, Margin, RightEdge, TotalW, ScrollTop, ScrollBottom, ScrollH, ScrollY);
		return;
	}

	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f((TotalW + 24.f) * P.S, ScrollH * P.S),
	                        FSlateLayoutTransform(FVector2f((Margin - 8.f) * P.S, ScrollTop * P.S)))));

	float CurY = 132.f - ScrollY;

	// The period's totals: 1x6 on wide screens, 2x3 on narrow screens.
	{
		const FTotals& T = Totals[FMath::Clamp(Period, 0, 3)];
		const bool bWrapTotals = TotalW < 1100.f;
		const int32 Cols = bWrapTotals ? 3 : 6;
		const float RowHt = 104.f;
		const float Ht = bWrapTotals ? (RowHt * 2.f) : 112.f;
		const float Cw = TotalW / static_cast<float>(Cols);
		const float NumSz = FMath::Clamp(Cw * 0.145f, 26.f, 38.f);
		C.Panel(Margin, CurY, TotalW, Ht, 16.f);
		struct FTotal
		{
			const TCHAR* Name;
			FString Value, Unit;
		};
		const FTotal Row[6] = {
			{T.Rides == 1 ? TEXT("Ride") : TEXT("Rides"), Thousands(T.Rides), FString()},
			{TEXT("Distance"), Thousands(U::Long(T.Km * 1000.0), 1), U::LongUnit()},
			{TEXT("Riding time"), Hours(T.Seconds), FString()},
			{TEXT("Climbing"), Thousands(U::Height(T.Climbed)), U::HeightUnit()},
			{TEXT("Energy"), Thousands(T.Kj), TEXT("kJ")},
			{TEXT("Training stress"), Thousands(T.Tss), TEXT("TSS")},
		};
		for (int32 I = 0; I < 6; ++I)
		{
			const int32 Col = I % Cols;
			const int32 RowIdx = I / Cols;
			const float Cx = Margin + Col * Cw;
			const float Ry = CurY + RowIdx * RowHt;
			if (Col > 0)
			{
				P.Rect(Cx, Ry + 1.f, 1.f, (bWrapTotals ? RowHt : Ht) - 2.f, InkA(0.08f));
			}
			if (bWrapTotals && RowIdx == 1 && Col == 0)
			{
				P.Rect(Margin + 1.f, Ry, TotalW - 2.f, 1.f, InkA(0.08f));
			}
			P.Text(Cx + 28.f, Ry + 40.f, P.Fit(Row[I].Name, P.Font("Medium", 15.f), Cw - 44.f), P.Font("Medium", 15.f),
			       Muted);
			const float Vw = P.Text(Cx + 28.f, Ry + 84.f, Row[I].Value, P.Font("Bold", NumSz), Ink);
			if (!Row[I].Unit.IsEmpty())
			{
				P.Text(Cx + 34.f + Vw, Ry + 84.f, Row[I].Unit, P.Font("Medium", 17.f), Soft);
			}
		}
		CurY += Ht + Gap;
	}

	// Row 1: Distance by week + Power curve (side-by-side when TotalW >= 1160, else stacked).
	const float ChartH = 372.f;
	const bool bSideCharts = TotalW >= 1160.f;
	const float DistX = Margin;
	const float DistY = CurY;
	const float DistW = bSideCharts ? FMath::RoundToFloat((TotalW - Gap) * 0.50f) : TotalW;
	const float CurveX = bSideCharts ? (DistX + DistW + Gap) : Margin;
	const float CurveY = bSideCharts ? CurY : (CurY + ChartH + Gap);
	const float CurveW = bSideCharts ? (TotalW - Gap - DistW) : TotalW;

	// Twelve weeks of distance, against an axis in round numbers.
	C.Panel(DistX, DistY, DistW, ChartH);
	P.Text(DistX + 28.f, DistY + 42.f, TEXT("Distance by week"), P.Font("Bold", 20.f), Ink);
	if (WeekKm.Num() == 12)
	{
		const float Vw = P.Text(DistX + DistW - 28.f, DistY + 40.f,
		                        Thousands(U::Long(WeekKm.Last() * 1000.0), 0) + TEXT(" ") + U::LongUnit(),
		                        P.Font("Bold", 15.f), Ink, EAlign::Right);
		P.Text(DistX + DistW - 36.f - Vw, DistY + 40.f, TEXT("Last 12 weeks · this week"), P.Font("Medium", 15.f), Muted,
		       EAlign::Right);
		TArray<double> Shown;
		double Most = 0.0;
		for (const double Km : WeekKm)
		{
			Shown.Add(U::Long(Km * 1000.0));
			Most = FMath::Max(Most, Shown.Last());
		}
		double Step = 5.0;
		for (double StepScale = 1.0;; StepScale *= 10.0)
		{
			bool bFound = false;
			for (const double BaseStep : {5.0, 10.0, 20.0, 25.0})
			{
				Step = BaseStep * StepScale;
				if (Step * 3.0 >= Most)
				{
					bFound = true;
					break;
				}
			}
			if (bFound || StepScale >= 1e9)
			{
				break;
			}
		}
		const double Top = Step * 3.0;
		const float Gx = DistX + 76.f, Gw = FMath::Max(DistW - 104.f, 160.f), Base = DistY + 312.f, Ch = 192.f;
		for (int32 G = 0; G <= 3; ++G)
		{
			const float Gy = Base - Ch * G / 3.f;
			P.Rect(Gx, Gy, Gw, 1.f, InkA(G == 0 ? 0.2f : 0.07f));
			P.Text(Gx - 12.f, Mid(Gy, 13.f), Thousands(Step * G), P.Font("Medium", 13.f), Muted, EAlign::Right);
		}
		const float BarGap = FMath::Clamp(Gw * 0.017f, 6.f, 14.f), Bw = (Gw - 11.f * BarGap) / 12.f;
		for (int32 I = 0; I < 12; ++I)
		{
			const float H = FMath::Min(static_cast<float>(Shown[I] / Top) * Ch, Ch);
			const float Bx = Gx + I * (Bw + BarGap);
			if (Shown[I] > 0.0)
			{
				P.Round(Bx, Base - FMath::Max(H, 3.f), Bw, FMath::Max(H, 3.f), 4.f, I == 11 ? C.Accent : InkA(0.32f));
				P.Text(Bx + Bw * 0.5f, Base - H - 8.f, Thousands(Shown[I]), P.Font("Medium", 13.f), Soft,
				       EAlign::Centre);
			}
			if (I % 2 == 1 && WeekStarts.IsValidIndex(I))
			{
				P.Text(Bx + Bw * 0.5f, Base + 28.f,
				       FString::Printf(TEXT("%d %s"), WeekStarts[I].GetDay(), MonthName(WeekStarts[I].GetMonth())),
				       P.Font("Medium", 13.f), Muted, EAlign::Centre);
			}
		}
	}

	// The power curve: the last 90 days, and every ride dashed under it.
	C.Panel(CurveX, CurveY, CurveW, ChartH);
	P.Text(CurveX + 28.f, CurveY + 42.f, TEXT("Power curve"), P.Font("Bold", 20.f), Ink);
	{
		const FSlateFontInfo F = P.Font("Medium", 14.f);
		const float Aw = P.Text(CurveX + CurveW - 28.f, CurveY + 40.f, TEXT("All time"), F, Soft, EAlign::Right);
		const float Ax = CurveX + CurveW - 28.f - Aw - 8.f;
		P.Dashed({FVector2f(Ax - 18.f, CurveY + 35.f), FVector2f(Ax, CurveY + 35.f)}, Muted, 2.f, 4.f, 3.f);
		const float Rw = P.Text(Ax - 38.f, CurveY + 40.f, TEXT("Last 90 days"), F, Soft, EAlign::Right);
		P.Rect(Ax - 38.f - Rw - 26.f, CurveY + 34.f, 18.f, 3.f, C.Accent);
	}
	double Top = 100.0;
	for (int32 I = 1; I <= 10; ++I)
	{
		Top = FMath::Max(Top, CurveAll[I]);
	}
	Top = FMath::CeilToDouble(Top / 150.0) * 150.0;
	const float Cx0 = CurveX + 78.f, CwP = FMath::Max(CurveW - 132.f, 160.f), Base = CurveY + 316.f, Ch = 220.f;
	auto CurveXOf = [&](double Seconds)
	{ return Cx0 + static_cast<float>(FMath::Loge(Seconds / 5.0) / FMath::Loge(720.0)) * CwP; };
	for (int32 G = 0; G <= 3; ++G)
	{
		const float Gy = Base - Ch * G / 3.f;
		P.Rect(Cx0, Gy, CwP, 1.f, InkA(G == 0 ? 0.2f : 0.08f));
		P.Text(Cx0 - 10.f, Mid(Gy, 13.f), FString::Printf(TEXT("%.0f W"), Top * G / 3.0), P.Font("Medium", 13.f), Muted,
		       EAlign::Right);
	}
	const int32 Ticks[5] = {5, 60, 300, 1200, 3600};
	const TCHAR* TickNames[5] = {TEXT("5 s"), TEXT("1 min"), TEXT("5 min"), TEXT("20 min"), TEXT("1 hr")};
	for (int32 I = 0; I < 5; ++I)
	{
		P.Text(CurveXOf(Ticks[I]), Base + 26.f, TickNames[I], P.Font("Medium", 13.f), Muted, EAlign::Centre);
	}
	auto CurveLine = [&](const Veloverse::FCurve& Curve)
	{
		TArray<FVector2f> Out;
		for (int32 I = 1; I <= 10; ++I)
		{
			if (Curve[I] > 0.0)
			{
				Out.Add(FVector2f(CurveXOf(Veloverse::CurveDurations[I]), Base - static_cast<float>(Curve[I] / Top) * Ch));
			}
		}
		return Smooth(Out);
	};
	P.Dashed(CurveLine(CurveAll), Muted, 2.f, 6.f, 4.f);
	const TArray<FVector2f> Recent = CurveLine(Curve90);
	P.Area(Recent, Base, WithAlpha(C.Accent, 0.12f));
	P.Lines(Recent, C.Accent, 2.5f);
	if (Pawn && Pawn->Ftp > 0.f)
	{
		const float Fy = Base - static_cast<float>(Pawn->Ftp / Top) * Ch;
		if (Fy > Base - Ch)
		{
			P.Dashed({FVector2f(Cx0, Fy), FVector2f(Cx0 + CwP, Fy)}, InkA(0.3f), 1.f, 5.f, 5.f);
			P.Text(Cx0 + CwP + 8.f, Mid(Fy, 13.f), TEXT("FTP"), P.Font("Bold", 13.f), Muted);
		}
	}
	// The twenty minutes picked out, as FTP is read from them.
	if (Curve90[8] > 0.0)
	{
		const float Tx = CurveXOf(1200.0), Ty = Base - static_cast<float>(Curve90[8] / Top) * Ch;
		P.Disc(Tx, Ty, 8.f, Night);
		P.Disc(Tx, Ty, 5.5f, C.Accent);
		P.Text(Tx + 14.f, Ty - 12.f, FString::Printf(TEXT("20 min · %.0f W"), Curve90[8]), P.Font("Bold", 15.f), Ink);
	}

	// Row 2: Fitness & form, Islands ridden, Climb bests (3-col >= 1420, 2+1 >= 960, 1-col < 960).
	const float BotY0 = CurveY + ChartH + Gap;
	const float BotH = 352.f;
	float FitX = Margin, FitY = BotY0, FitW = TotalW;
	float IslX = Margin, IslY = BotY0, IslW = TotalW;
	float ClmX = Margin, ClmY = BotY0, ClmW = TotalW;
	float ContentBottomUnscrolled = 0.f;
	if (TotalW >= 1420.f)
	{
		FitW = FMath::RoundToFloat((TotalW - 2.f * Gap) * 0.39f);
		IslW = FMath::RoundToFloat((TotalW - 2.f * Gap) * 0.26f);
		ClmW = TotalW - 2.f * Gap - FitW - IslW;
		FitX = Margin;
		IslX = FitX + FitW + Gap;
		ClmX = IslX + IslW + Gap;
		ContentBottomUnscrolled = (BotY0 + ScrollY) + BotH + 16.f;
	}
	else if (TotalW >= 960.f)
	{
		FitW = FMath::RoundToFloat((TotalW - Gap) * 0.56f);
		IslW = TotalW - Gap - FitW;
		FitX = Margin;
		IslX = FitX + FitW + Gap;
		ClmX = Margin;
		ClmY = BotY0 + BotH + Gap;
		ClmW = TotalW;
		ContentBottomUnscrolled = (ClmY + ScrollY) + BotH + 16.f;
	}
	else
	{
		FitX = IslX = ClmX = Margin;
		FitW = IslW = ClmW = TotalW;
		IslY = BotY0 + BotH + Gap;
		ClmY = IslY + BotH + Gap;
		ContentBottomUnscrolled = (ClmY + ScrollY) + BotH + 16.f;
	}

	// Fitness, fatigue and form: the three numbers, then the 90 days.
	C.Panel(FitX, FitY, FitW, BotH);
	P.Text(FitX + 28.f, FitY + 42.f, TEXT("Fitness and form"), P.Font("Bold", 20.f), Ink);
	P.Text(FitX + FitW - 28.f, FitY + 40.f, TEXT("Last 90 days, from training load"), P.Font("Medium", 14.f), Muted,
	       EAlign::Right);
	if (Load.Fitness.size() > 1)
	{
		const double Form = Load.Form();
		const FString Numbers[3] = {FString::Printf(TEXT("%.0f"), Load.Fitness.back()),
		                            FString::Printf(TEXT("%.0f"), Load.Fatigue.back()), FString::Printf(TEXT("%+.0f"), Form)};
		const FString Names[3] = {TEXT("Fitness"), TEXT("Fatigue"),
		                          FString(TEXT("Form: ")) + UTF8_TO_TCHAR(Veloverse::FormWord(Form))};
		const FLinearColor Colours[3] = {Sky, Fatigue, Ink};
		float Nx = FitX + 28.f;
		for (int32 I = 0; I < 3; ++I)
		{
			const float Vw = P.Text(Nx, FitY + 90.f, Numbers[I], P.Font("Bold", 30.f), Colours[I]);
			const float Lw = P.Text(Nx, FitY + 112.f, Names[I], P.Font("Medium", 14.f), Muted);
			Nx += FMath::Max(Vw, Lw) + 32.f;
		}
		double Most = 20.0, Busiest = 1.0;
		for (size_t I = 0; I < Load.Fitness.size(); ++I)
		{
			Most = FMath::Max(Most, FMath::Max(Load.Fitness[I], Load.Fatigue[I]));
		}
		for (const double Tss : DayTss)
		{
			Busiest = FMath::Max(Busiest, Tss);
		}
		Most *= 1.1;
		const float Fx = FitX + 28.f, Fw = FMath::Max(FitW - 56.f, 160.f), Fy = FitY + 132.f, Fh = 172.f;
		const int32 N = DayTss.Num();
		for (int32 I = 0; I < N; ++I)
		{
			if (DayTss[I] > 0.0)
			{
				const float H = FMath::Max(static_cast<float>(DayTss[I] / Busiest) * Fh * 0.5f, 2.f);
				P.Rect(Fx + Fw * I / FMath::Max(N - 1, 1) - 2.f, Fy + Fh - H, 4.f, H, InkA(0.16f));
			}
		}
		const int32 Days = static_cast<int32>(Load.Fitness.size());
		P.Lines(Plot(Load.Fatigue, Days, Fx, Fy, Fw, Fh, 0.0, Most), Fatigue, 2.f);
		P.Lines(Plot(Load.Fitness, Days, Fx, Fy, Fw, Fh, 0.0, Most), Sky, 2.6f);
		P.Rect(Fx, Fy + Fh, Fw, 1.f, InkA(0.2f));
		P.Text(Fx, Fy + Fh + 24.f, TEXT("90 days ago"), P.Font("Medium", 13.f), Muted);
		P.Text(Fx + Fw, Fy + Fh + 24.f, TEXT("Today"), P.Font("Medium", 13.f), Muted, EAlign::Right);
	}

	// The islands ridden, every ride's distance shared between them.
	C.Panel(IslX, IslY, IslW, BotH);
	P.Text(IslX + 28.f, IslY + 42.f, TEXT("Regions ridden"), P.Font("Bold", 20.f), Ink);
	const float IslBarW = FMath::Max(IslW - 56.f, 120.f);
	double IslandMost = 1e-3;
	for (const TPair<FString, double>& I : IslandKm)
	{
		IslandMost = FMath::Max(IslandMost, I.Value);
	}
	const float RowH = IslandKm.Num() > 5 ? 36.f : 42.f;
	for (int32 I = 0; I < IslandKm.Num(); ++I)
	{
		const float Iy = IslY + 74.f + I * RowH;
		const bool bElsewhere = IslandKm[I].Key == TEXT("Elsewhere");
		const FLinearColor Colour = bElsewhere ? InkA(0.4f) : IslandColour(IslandKm[I].Key, CurrentMap());
		const double Shown = U::Long(IslandKm[I].Value * 1000.0);
		P.Text(IslX + 28.f, Iy, IslandLabel(IslandKm[I].Key, CurrentMap()), P.Font("Medium", 15.f), bElsewhere ? Soft : Ink);
		P.Text(IslX + IslW - 28.f, Iy, Thousands(Shown, Shown < 9.95 ? 1 : 0) + TEXT(" ") + U::LongUnit(),
		       P.Font("Medium", 15.f), Soft, EAlign::Right);
		P.Round(IslX + 28.f, Iy + 8.f, IslBarW, 8.f, 4.f, InkA(0.08f));
		if (IslandKm[I].Value > 0.0)
		{
			P.Round(IslX + 28.f, Iy + 8.f,
			        FMath::Max(IslBarW * static_cast<float>(IslandKm[I].Value / IslandMost), 8.f), 8.f, 4.f, Colour);
		}
	}
	{
		P.Rect(IslX + 28.f, IslY + 302.f, IslBarW, 1.f, InkA(0.08f));
		const float Rw = P.Text(IslX + 28.f, IslY + 332.f, TEXT("Routes completed"), P.Font("Medium", 15.f), Ink);
		P.Text(IslX + 34.f + Rw, IslY + 332.f, FString::Printf(TEXT("%d of %d"), RoutesRidden, Surveys.Num()),
		       P.Font("Bold", 15.f), Ink);
		const float DotStep = FMath::Min(20.f, FMath::Max((IslBarW - Rw - 90.f) / FMath::Max(Surveys.Num(), 1), 12.f));
		float Dx = IslX + IslW - 28.f - Surveys.Num() * DotStep + 6.f;
		for (const FRouteSurvey& S : Surveys)
		{
			P.Disc(Dx + 7.f, IslY + 327.f, 6.f, RiddenRoutes.Contains(S.Title) ? C.Accent : InkA(0.14f));
			Dx += DotStep;
		}
	}

	// The climbs' best times, as a table.
	const float Br = ClmX + ClmW - 28.f;
	C.Panel(ClmX, ClmY, ClmW, BotH);
	P.Text(ClmX + 28.f, ClmY + 42.f, TEXT("Climb bests"), P.Font("Bold", 20.f), Ink);
	P.Text(Br, ClmY + 40.f, TEXT("Timed climbs"), P.Font("Medium", 14.f), Muted, EAlign::Right);
	const float ColTries = Br, ColW = Br - 70.f, ColBest = ColW - 76.f;
	if (ClimbBests.Num() == 0)
	{
		P.Wrap(ClmX + 28.f, ClmY + 88.f, ClmW - 56.f, 24.f, TEXT("Ride a route with a climb to set a time."),
		       P.Font("Medium", 16.f), Muted);
	}
	else
	{
		const FSlateFontInfo Head = P.Font("Medium", 13.f);
		P.Text(ClmX + 28.f, ClmY + 78.f, TEXT("Climb"), Head, Muted);
		P.Text(ColBest, ClmY + 78.f, TEXT("Best"), Head, Muted, EAlign::Right);
		P.Text(ColW, ClmY + 78.f, TEXT("W"), Head, Muted, EAlign::Right);
		P.Text(ColTries, ClmY + 78.f, TEXT("Tries"), Head, Muted, EAlign::Right);
	}
	for (int32 I = 0; I < FMath::Min(ClimbBests.Num(), 5); ++I)
	{
		const FClimbBest& B = ClimbBests[I];
		const float Ry = ClmY + 88.f + I * 46.f, Cy = Ry + 23.f;
		P.Rect(ClmX + 28.f, Ry, ClmW - 56.f, 1.f, InkA(0.08f));
		P.Round(ClmX + 28.f, Cy - 5.f, 10.f, 10.f, 3.f,
		        IslandColour(B.Name, CurrentMap()) == Muted ? C.Accent : IslandColour(B.Name, CurrentMap()));
		const FSlateFontInfo F = P.Font("Medium", 16.f);
		const FSlateFontInfo Badge = P.Font("Bold", 12.f);
		const float BadgeW = B.bRecent ? P.Width(TEXT("New best"), Badge) + 14.f : 0.f;
		const float Room = FMath::Max(60.f, ColBest - 64.f - (ClmX + 48.f) - (B.bRecent ? BadgeW + 10.f : 0.f));
		const float Nw = P.Text(ClmX + 48.f, Mid(Cy, 16.f), P.Fit(B.Name, F, Room), F, Ink);
		if (B.bRecent)
		{
			P.Round(ClmX + 58.f + Nw, Cy - 10.f, BadgeW, 20.f, 6.f, C.Accent);
			P.Text(ClmX + 65.f + Nw, Mid(Cy, 12.f), TEXT("New best"), Badge, C.OnAccent);
		}
		P.Text(ColBest, Mid(Cy, 16.f), Clock(B.Seconds, false), P.Font("Bold", 16.f), Ink, EAlign::Right);
		P.Text(ColW, Mid(Cy, 16.f), B.Watts > 0.0 ? FString::Printf(TEXT("%.0f"), B.Watts) : FString(TEXT("–")), F,
		       Soft, EAlign::Right);
		P.Text(ColTries, Mid(Cy, 16.f), FString::FromInt(B.Tries), F, Soft, EAlign::Right);
	}
	if (History.Num() == 0)
	{
		P.Text(DistX + DistW * 0.5f, DistY + ChartH * 0.52f, TEXT("No rides yet. Finish one to start the charts."),
		       P.Font("Medium", 17.f), Muted, EAlign::Centre);
	}

	StatsScrollMax = FMath::Max(0.f, ContentBottomUnscrolled - ScrollBottom);
	P.Out.PopClip();

	// Thin scrollbar indicator on the right edge when content overflows vertically.
	if (StatsScrollMax > 1.f)
	{
		const float TrackX = RightEdge + 10.f;
		const float TrackH = ScrollH - 16.f;
		const float TotalContentH = ScrollH + StatsScrollMax;
		const float ThumbH = FMath::Max(36.f, TrackH * (ScrollH / TotalContentH));
		const float ThumbY = ScrollTop + 8.f + (TrackH - ThumbH) * (ScrollY / StatsScrollMax);
		P.Round(TrackX, ScrollTop + 8.f, 4.f, TrackH, 2.f, InkA(0.10f));
		P.Round(TrackX, ThumbY, 4.f, ThumbH, 2.f, InkA(0.38f));
	}
}

// ---- Pause ---------------------------------------------------------------------------------------

static TAutoConsoleVariable<int32> CVarPauseWorldTop(
    TEXT("vv.PauseWorldSettingsTop"), 0,
    TEXT("1 puts the pause menu's weather and time of day at the top of the card; 0 (default) puts them in their own strip below it."),
    ECVF_Default);

void URideMenu::PaintPause(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	// The HUD, power panel included, stays under this shade: the menu is what's in front.
	Shade(P, C.W, 0.72f);
	const bool bFinished = Pawn && Pawn->bFinished;
	const bool bShowEnv = !bFinished && Pawn;
	const bool bRampActive = !bFinished && Pawn && Pawn->Workout.Active() && !Pawn->Workout.Done() && Pawn->Workout.Workout().bRampTest;
	const float Wd = 640.f, X = (C.W - Wd) * 0.5f;
	const int32 Buttons = bFinished ? 5 : (bRampActive ? 7 : 6);
	const int32 Offer = Pawn ? Pawn->GraphicsOffer : -1; // the graphics suggestion, still unanswered
	// World settings (weather, time of day) sit in a strip of their own below the card, or with
	// vv.PauseWorldSettingsTop 1 at the top of it, above the actions.
	const bool bEnvTop = bShowEnv && CVarPauseWorldTop.GetValueOnGameThread() != 0;
	const bool bEnvStrip = bShowEnv && !bEnvTop;
	// Strip: 20 pad, WORLD label (12) and 12, two 44-tall controls 12 apart, 20 pad. Worst case (graphics
	// offer showing and the ramp test's extra button): card 826 + 16 + strip 164 = 1006 of 1080.
	constexpr float SegH = 34.f, StripPad = 20.f, StripGap = 16.f;
	constexpr float StripH = StripPad * 2.f + 12.f + 12.f + 2.f * (SegH + 10.f) + 12.f;
	const float H = 196.f + Buttons * 70.f + 24.f + (Offer >= 0 ? 116.f : 0.f) + (bEnvTop ? 142.f : 0.f);
	const float Y = (1080.f - H - (bEnvStrip ? StripH + StripGap : 0.f)) * 0.5f;
	C.Panel(X, Y, Wd, H, 20.f, 0.88f);
	P.Text(X + 40.f, Y + 84.f, bFinished ? TEXT("Finished") : TEXT("Paused"), P.Serif(56.f), Ink);
	if (Pawn)
	{
		const float Km = static_cast<float>(Pawn->Ridden() / 100000.0);
		const float Route = Pawn->Track ? Pawn->Track->Length() / 100000.f : 0.f;
		const float Kmh = Pawn->Elapsed > 0.f ? Km / (Pawn->Elapsed / 3600.f) : 0.f;
		P.Wrap(X + 40.f, Y + 126.f, Wd - 80.f, 24.f,
		       FString::Printf(TEXT("%s of %s in %s, averaging %s %s"), *U::Number(U::Long(Km * 1000.0), 2),
		                       *U::Distance(Route * 1000.0), *Clock(Pawn->Elapsed, false),
		                       *U::Number(U::Speed(Kmh / 3.6), 1), U::SpeedUnit()),
		       P.Font("Medium", 18.f), Soft, 2);
	}
	float By = Y + 180.f;
	auto Add = [&](const TCHAR* Key, const TCHAR* Text, EButton Style, TFunction<void()> Click, const TCHAR* Icon)
	{
		C.Button(Key, X + 40.f, By, Wd - 80.f, 58.f, Text, Style, MoveTemp(Click), Icon);
		By += 70.f;
	};
	// Same words as the ride toolbar (RideOverlay.cpp) and the same saved profile settings.
	auto Edit = [M](auto Change)
	{
		if (ARidePawn* R = M->Rider())
		{
			FRideProfile Changed = R->Profile;
			Change(Changed);
			R->SetProfile(Changed);
		}
	};
	const TArray<FString> WeatherOpts = {TEXT("Auto"), TEXT("Clear"), TEXT("Overcast"), TEXT("Rain")};
	const TArray<FString> TimeOpts = {TEXT("Auto"), TEXT("Morning"), TEXT("Midday"), TEXT("Evening"), TEXT("Night")};
	auto WeatherPick = [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.Weather = I; }); };
	auto TimePick = [Edit](int32 I) { Edit([I](FRideProfile& Pr) { Pr.TimeOfDay = I; }); };
	if (bEnvTop)
	{
		const float Right = X + Wd - 40.f;
		auto EnvRow = [&](const TCHAR* Key, const TCHAR* Label, const TArray<FString>& Options, int32 Chosen,
		                  TFunction<void(int32)> Pick)
		{
			const float SegW = C.SegmentedWidth(Options, 14.f, 72.f);
			P.Text(X + 40.f, Mid(By + 22.f, 16.f), Label, P.Font("Bold", 16.f), Ink);
			C.Segmented(Key, Right - SegW, By, Options, FMath::Clamp(Chosen, 0, Options.Num() - 1), MoveTemp(Pick),
			            34.f, 14.f, 72.f);
		};
		P.Rect(X + 40.f, By + 2.f, Wd - 80.f, 1.f, InkA(0.08f));
		By += 16.f;
		EnvRow(TEXT("pause_weather"), TEXT("Weather"), WeatherOpts, Pawn->Profile.Weather, WeatherPick);
		By += 54.f;
		EnvRow(TEXT("pause_time"), TEXT("Time of day"), TimeOpts, Pawn->Profile.TimeOfDay, TimePick);
		By += 44.f;
		P.Rect(X + 40.f, By + 13.f, Wd - 80.f, 1.f, InkA(0.08f));
		By += 28.f;
	}
	if (Offer >= 0)
	{
		const int32 Now = Pawn->Profile.GraphicsQuality;
		P.Text(X + 40.f, By + 18.f,
		       FString::Printf(TEXT("Graphics: %.0f fps on %s. Switch to %s?"), Pawn->GraphicsOfferFps,
		                       ARidePawn::QualityName(Now), ARidePawn::QualityName(Offer)),
		       P.Font("Bold", 17.f), Ink);
		const float Half = (Wd - 80.f - 12.f) * 0.5f;
		auto Answer = [M](bool bAccept)
		{
			return [M, bAccept]
			{
				if (ARidePawn* R = M->Rider())
				{
					R->AnswerGraphicsOffer(bAccept);
				}
			};
		};
		C.Button(TEXT("gfx_yes"), X + 40.f, By + 40.f, Half, 58.f,
		         FString::Printf(TEXT("Switch to %s"), ARidePawn::QualityName(Offer)), EButton::Outline, Answer(true),
		         Icons::Gear);
		C.Button(TEXT("gfx_no"), X + 40.f + Half + 12.f, By + 40.f, Half, 58.f,
		         FString::Printf(TEXT("Keep %s"), ARidePawn::QualityName(Now)), EButton::Outline, Answer(false), nullptr);
		By += 116.f;
	}
	if (bFinished)
	{
		Add(TEXT("review"), TEXT("Review the ride"), EButton::Primary, [M] { M->Controller()->EndRide(); }, Icons::Stats);
	}
	else
	{
		Add(TEXT("resume"), TEXT("Resume"), EButton::Primary, [M] { M->Controller()->Resume(); }, nullptr);
		if (bRampActive)
		{
			Add(TEXT("ramp_done"), TEXT("End ramp test & calculate FTP"), EButton::Outline,
			    [M]
			    {
				    if (ARidePawn* R = M->Rider())
				    {
					    R->FinishRampTestEarly();
				    }
			    },
			    Icons::Bolt);
		}
		Add(TEXT("end"), TEXT("End and save"), EButton::Outline, [M] { M->Controller()->EndRide(); }, Icons::Stats);
	}
	// A trainer that drops out mid-ride, or a strap put on late, is found again from here.
	Add(TEXT("trainer"), TEXT("Trainer and sensors"), EButton::Outline, [M] { M->Show(ERideMenuPage::Sensors); },
	    Icons::Bluetooth);
	Add(TEXT("settings"), TEXT("Settings"), EButton::Outline, [M] { M->Show(ERideMenuPage::Settings); }, Icons::Gear);
	// Restarting reloads the level, so an unfinished ride is dropped: say so.
	Add(TEXT("home"), bFinished ? TEXT("Back to the start") : TEXT("Leave without saving"), EButton::Outline,
	    [M] { M->Controller()->Restart(); }, Icons::Exit);
	Add(TEXT("quit"), bFinished ? TEXT("Quit") : TEXT("Quit without saving"), EButton::Outline,
	    [M] { M->Controller()->Quit(); }, Icons::Leave);
	if (bEnvStrip)
	{
		// Last, so Tab reaches it after the pause actions, and below the card, so it reads as the world's
		// own settings and not a pause action. Weather over Time of day, so Down steps between them.
		// The strip pads 20 all round and insets 40 like the buttons above. A segmented control draws
		// SegH + 10 tall (its track), so labels centre on that, and 12 apart keeps the two clear.
		const FSlateFontInfo LabelFont = P.Font("Bold", 15.f);
		const float Sy = Y + H + StripGap;
		C.Panel(X, Sy, Wd, StripH, 16.f, 0.6f);
		Label(P, X + 40.f, Sy + StripPad + 6.f, TEXT("World"), Muted, EAlign::Left, 12.f);
		const float Right = X + Wd - 40.f;
		auto Row = [&](const TCHAR* Key, const TCHAR* Name, const TArray<FString>& Options, int32 Chosen,
		               TFunction<void(int32)> Pick, float Ry)
		{
			const float SegW = C.SegmentedWidth(Options, 14.f, 72.f);
			P.Text(X + 40.f, Mid(Ry + (SegH + 10.f) * 0.5f, 15.f), Name, LabelFont, Soft);
			C.Segmented(Key, Right - SegW, Ry, Options, FMath::Clamp(Chosen, 0, Options.Num() - 1), MoveTemp(Pick),
			            SegH, 14.f, 72.f, true);
		};
		const float First = Sy + StripPad + 12.f + 12.f;
		Row(TEXT("pause_weather"), TEXT("Weather"), WeatherOpts, Pawn->Profile.Weather, WeatherPick, First);
		Row(TEXT("pause_time"), TEXT("Time of day"), TimeOpts, Pawn->Profile.TimeOfDay, TimePick,
		    First + SegH + 10.f + 12.f);
	}
}

// ---- A ride's review -----------------------------------------------------------------------------

void URideMenu::PaintReview(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.7f);
	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const bool bAfterRide = Pawn && Pawn->bStarted;

	if (!bAfterRide)
	{
		PaintHeader(C, TEXT("Ride history"));
	}

	// The rides, newest first.
	const float ListTop = bAfterRide ? 48.f : 128.f;
	const float ListH = bAfterRide ? 984.f : 904.f;
	C.Panel(48.f, ListTop, 300.f, ListH);
	P.Text(72.f, ListTop + 42.f, TEXT("Past rides"), P.Font("Bold", 18.f), Ink);
	if (History.Num() == 0)
	{
		P.Wrap(72.f, ListTop + 82.f, 252.f, 22.f, TEXT("No rides saved yet. Rides over 30 seconds are kept."),
		       P.Font("Medium", 15.f), Muted);
	}
	const int32 Shown = bAfterRide ? 12 : 11;
	for (int32 I = RidesFirst; I < FMath::Min(History.Num(), RidesFirst + Shown); ++I)
	{
		const FRideEntry& E = History[I];
		const float Ry = ListTop + 60.f + (I - RidesFirst) * 72.f;
		const FString Key = FString::Printf(TEXT("ride%d"), I);
		const bool bOn = Review.Entry == I;
		const float L = C.Lift(Key);
		if (bOn || L > 0.001f)
		{
			P.Round(60.f, Ry, 276.f, 66.f, 10.f, bOn ? WithAlpha(C.Accent, 0.14f) : InkA(0.07f * L));
		}
		P.Text(76.f, Ry + 28.f, RideDay(E.Started), P.Font("Bold", 16.f),
		       bOn ? FMath::Lerp(C.Accent, FLinearColor::White, 0.45f) : Ink);
		P.Text(76.f, Ry + 52.f,
		       P.Fit(FString::Printf(TEXT("%s · %s"), E.Route.IsEmpty() ? TEXT("Ride") : *E.Route,
		                             *U::Distance(E.Summary.Metres)),
		             P.Font("Medium", 14.f), 248.f),
		       P.Font("Medium", 14.f), Muted);
		C.Ring(Key, 60.f, Ry, 276.f, 66.f, 10.f);
		C.Hit(Key, 60.f, Ry, 276.f, 66.f).OnClick = [M, I] { M->ReviewRide(I); };
	}
	if (History.Num() > Shown)
	{
		P.Text(198.f, 1010.f,
		       FString::Printf(TEXT("%d to %d of %d"), RidesFirst + 1, FMath::Min(History.Num(), RidesFirst + Shown),
		                       History.Num()),
		       P.Font("Medium", 13.f), Muted, EAlign::Centre);
	}

	// The heading and the ways out.
	const float X0 = 396.f;
	float Bx = RightEdge;
	auto RightButton = [&](const TCHAR* Key, const FString& Text, EButton Style, TFunction<void()> Click,
	                       const TCHAR* Icon)
	{
		const float Bw = C.ButtonWidth(Text, 15.f, Icon != nullptr, 18.f);
		Bx -= Bw;
		C.Button(Key, Bx, 48.f, Bw, 44.f, Text, Style, MoveTemp(Click), Icon, 15.f, false, 10.f);
		Bx -= 12.f;
	};
	if (bAfterRide)
	{
		RightButton(TEXT("home"), TEXT("Back to the start"), EButton::Primary, [M] { M->Controller()->Restart(); },
		            nullptr);
		RightButton(TEXT("another"), TEXT("Ride another route"), EButton::Outline,
		            [M]
		            {
			            URideMenu::bRoutesNext = true;
			            M->Controller()->Restart();
		            },
		            Icons::Route);
	}
	RightButton(TEXT("folder"), TEXT("Open rides folder"), EButton::Outline,
	            [] { FPlatformProcess::ExploreFolder(*FRideRecorder::RidesFolder()); }, Icons::Download);
	if (!bAfterRide)
	{
		RightButton(TEXT("import_rides"), TEXT("Import Zwift / FIT"), EButton::Outline,
		            [M]
		            {
			            if (const ARidePawn* R = M->Rider())
			            {
				            int32 Skipped = 0;
				            const int32 Added = FRideRecorder::ImportRides(R->Profile, Skipped);
				            if (Added > 0)
				            {
					            M->ReadHistory();
					            M->WorkOutStats();
					            if (M->History.Num() > 0)
					            {
						            M->ReviewRide(0);
					            }
					            M->SetIoStatus(FString::Printf(TEXT("Imported %d %s"), Added, Added == 1 ? TEXT("ride") : TEXT("rides")));
				            }
				            else
				            {
					            FPlatformProcess::ExploreFolder(*FRideRecorder::ImportFolder());
					            M->SetIoStatus(TEXT("Drop .fit or .gpx files into Import/ then click Import again"));
				            }
			            }
		            },
		            Icons::Download);
	}
	const FString ActiveRideFile = !Review.Saved.IsEmpty()
	                                   ? Review.Saved
	                                   : (History.IsValidIndex(Review.Entry) ? History[Review.Entry].File : FString());
	FString StravaStatus;
	if (Review.bValid && !ActiveRideFile.IsEmpty())
	{
		const FString RideFileCopy = ActiveRideFile;
		const FString RideTitleCopy = Review.Route;
		const FDateTime RideStartCopy = Review.Started;
		const Veloverse::FMapDef& RideMap = Veloverse::Maps::FindOrDefault(TCHAR_TO_UTF8(*Review.MapId));
		const double OriginLat = RideMap.OriginLat;
		const double OriginLon = RideMap.OriginLon;
		RightButton(TEXT("export_gpx"), TEXT("Export .gpx"), EButton::Outline,
		            [M, RideFileCopy, RideTitleCopy, RideStartCopy, OriginLat, OriginLon]
		            {
			            const FString Out =
			                FRideRecorder::ExportGpx(RideFileCopy, RideTitleCopy, RideStartCopy, OriginLat, OriginLon);
			            if (!Out.IsEmpty())
			            {
				            FPlatformProcess::ExploreFolder(*FPaths::GetPath(Out));
				            M->SetIoStatus(TEXT("Exported .gpx to Rides folder"));
			            }
			            else
			            {
				            M->SetIoStatus(TEXT("Could not export .gpx for this ride"));
			            }
		            },
		            nullptr);
		const FRideStrava::FRideState Strava = FRideStrava::Ride(RideFileCopy);
		const bool bStravaSignedIn = FRideStrava::Account().bConnected;
		const TCHAR* StravaLabel = Strava.State == FRideStrava::ERide::Busy         ? TEXT("Uploading...")
		                           : Strava.State == FRideStrava::ERide::Uploaded   ? TEXT("View on Strava")
		                           : Strava.State == FRideStrava::ERide::Processing ? TEXT("Check Strava")
		                           : Strava.State == FRideStrava::ERide::Failed && bStravaSignedIn
		                               ? TEXT("Retry upload")
		                               : TEXT("Upload to Strava");
		RightButton(TEXT("strava_up"), StravaLabel, EButton::Outline,
		            [Strava, bStravaSignedIn, RideFileCopy]
		            {
			            if (Strava.State == FRideStrava::ERide::Uploaded)
			            {
				            FPlatformProcess::LaunchURL(*Strava.Url, nullptr, nullptr);
			            }
			            else if (bStravaSignedIn)
			            {
				            FRideStrava::Upload(RideFileCopy);
			            }
			            else
			            {
				            FRideStrava::OpenManualUpload(RideFileCopy);
			            }
		            },
		            Icons::Arrow);
		if (Strava.State == FRideStrava::ERide::Failed && bStravaSignedIn)
		{
			RightButton(TEXT("strava_manual"), TEXT("Upload by hand"), EButton::Outline,
			            [RideFileCopy] { FRideStrava::OpenManualUpload(RideFileCopy); }, nullptr);
		}
		if (!bAfterRide)
		{
			const int32 EntryCopy = Review.Entry;
			RightButton(TEXT("delete_ride"), TEXT("Delete ride"), EButton::Outline,
			            [M, EntryCopy, RideFileCopy] { M->AskDeleteRide(EntryCopy, RideFileCopy); }, nullptr);
		}
		StravaStatus = Strava.Message;
	}
	const FString& Status = IoStatus.IsEmpty() ? StravaStatus : IoStatus;
	if (!Status.IsEmpty())
	{
		P.Text(RightEdge, 118.f, Status, P.Font("Bold", 13.f), C.Accent, EAlign::Right);
	}
	if (!Review.bValid)
	{
		P.Text(X0, bAfterRide ? 140.f : 172.f, TEXT("No ride to show"), P.Serif(56.f), Ink);
		return;
	}
	const Veloverse::FSummary& S = Review.Summary;
	FString Kicker = RideDay(Review.Started);
	if (!Review.Islands.IsEmpty())
	{
		Kicker += TEXT(" · ") + Review.Islands;
	}
	// Align the title's cap-top inline with the left sidebar top (ListTop = 128 -> baseline ~172
	// for 56 px Serif), leaving clean clearance below the Y=48..92 header buttons (the user, 1 Dec).
	const float TitleRoom = FMath::Max(RightEdge - X0 - (bAfterRide ? 340.f : 24.f), 260.f);
	float TitleSize = 56.f;
	while (TitleSize > 36.f && P.Width(Review.Route, P.Serif(TitleSize)) > TitleRoom)
	{
		TitleSize -= 4.f;
	}
	const float TitleY = bAfterRide ? 140.f : (ListTop + TitleSize * 0.78f);
	const float Tw = P.Text(X0, TitleY, P.Fit(Review.Route, P.Serif(TitleSize), TitleRoom), P.Serif(TitleSize), Ink);
	FString Saved;
	if (Review.bJustRidden)
	{
		Saved = Pawn && Pawn->bRideSaved && !Review.Saved.IsEmpty() ? TEXT("Saved to your rides")
			: S.Seconds < FRideRecorder::MinSeconds                ? TEXT("Not saved (under 30 seconds)")
			                                                        : TEXT("Not saved.");
	}
	if (Review.Xp > 0)
	{
		Saved += FString::Printf(TEXT("%s+%d XP"), Saved.IsEmpty() ? TEXT("") : TEXT(" · "), Review.Xp);
	}
	if (bAfterRide)
	{
		P.Text(X0, 80.f, P.Fit(Kicker.ToUpper(), P.Font("Bold", 14.f, 0.2f), Bx - X0 - 24.f), P.Font("Bold", 14.f, 0.2f),
		       C.Accent);
		P.Text(X0 + Tw + 20.f, TitleY - 4.f, Saved, P.Font("Medium", 16.f), Muted);
	}
	else
	{
		// Time, regions and XP as clean subtext under the route title in body text colour (the user, 1 Dec).
		const float MetaRoom = FMath::Max(RightEdge - X0, 220.f);
		const FString Meta = Saved.IsEmpty() ? Kicker : Kicker + TEXT(" · ") + Saved;
		P.Text(X0, TitleY + 28.f, P.Fit(Meta, P.Font("Medium", 16.f), MetaRoom), P.Font("Medium", 16.f), Soft);
	}

	// Scrollable right-hand detail viewport (totals, traces, power zones, HR/cadence, best efforts).
	const float DetailW = FMath::Max(RightEdge - X0, 420.f);
	// In the history the date and XP line sits under the title (baseline ~200): the totals start
	// 32 px lower than they used to, so the viewport's top no longer clips their figures (the user,
	// 4 Dec: "the top bar is clipped by the timestamp + xp element").
	const float HistoryDrop = bAfterRide ? 0.f : 32.f;
	const float ScrollTop = bAfterRide ? 176.f : 222.f;
	const float ScrollBottom = 1044.f;
	const float ScrollH = ScrollBottom - ScrollTop;
	const float ScrollY = FMath::Clamp(ReviewScroll, 0.f, FMath::Max(ReviewScrollMax, 0.f));
	ReviewScroll = ScrollY;
	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f((DetailW + 24.f) * P.S, ScrollH * P.S),
	                        FSlateLayoutTransform(FVector2f((X0 - 8.f) * P.S, ScrollTop * P.S)))));

	// The totals (1x8 on wide screens, 2x4 on narrow screens).
	struct FTotal
	{
		FString Value, Unit;
		const TCHAR* Name;
	};
	const double ReviewDist = U::Long(S.Metres);
	const int32 DistPlaces = Veloverse::ReviewDistancePlaces(ReviewDist);
	const FTotal Row[8] = {
		{Thousands(ReviewDist, DistPlaces), U::LongUnit(), TEXT("Distance")},
		{Clock(S.Seconds, false), FString(), TEXT("Time")},
		{U::Number(U::Speed(S.AverageSpeed), 1), U::SpeedUnit(), TEXT("Average speed")},
		{Thousands(U::Height(S.Climbed)), U::HeightUnit(), TEXT("Climbing")},
		{S.AverageWatts > 0.0 ? FString::Printf(TEXT("%.0f"), S.AverageWatts) : FString(TEXT("–")), TEXT("W"),
		 TEXT("Average power")},
		{S.NormalizedWatts > 0.0 ? FString::Printf(TEXT("%.0f"), S.NormalizedWatts) : FString(TEXT("–")), TEXT("W"),
		 TEXT("Normalized")},
		{Thousands(S.Kilojoules), TEXT("kJ"), TEXT("Energy")},
		{Thousands(S.Tss), FString(), TEXT("Training stress")},
	};
	const bool bWrapTotals = DetailW < 1040.f;
	const int32 TotalCols = bWrapTotals ? 4 : 8;
	const float Tcw = DetailW / static_cast<float>(TotalCols);
	float StatSz = FMath::Clamp(Tcw * 0.22f, 24.f, 34.f);
	// Shrink the whole row together if any cell would crowd its neighbour.
	const float MaxCellW = FMath::Max(Tcw - 24.f, 40.f);
	while (StatSz > 20.f)
	{
		bool bFits = true;
		for (int32 I = 0; I < 8; ++I)
		{
			const float Wd = P.Width(Row[I].Value, P.Font("Bold", StatSz)) +
			                 (Row[I].Unit.IsEmpty() ? 0.f : 6.f + P.Width(Row[I].Unit, P.Font("Medium", StatSz * 0.42f)));
			if (Wd > MaxCellW)
			{
				bFits = false;
				break;
			}
		}
		if (bFits)
		{
			break;
		}
		StatSz -= 1.f;
	}
	float CurY = (bAfterRide ? 214.f : 234.f) + HistoryDrop - ScrollY;

	// FTP auto-detection banner on newly finished rides when 95% of 20-min best exceeds current FTP by >= 3 W.
	float FtpBannerShift = 0.f;
	if (Review.bJustRidden && Pawn && S.Best[3] > 0.0)
	{
		const float EstFtp = FMath::Clamp(FMath::RoundToFloat(static_cast<float>(S.Best[3] * 0.95)), 50.f, 600.f);
		if (EstFtp >= Pawn->Ftp + 3.f)
		{
			const float By = 180.f - ScrollY;
			P.Round(X0, By, DetailW, 52.f, 10.f, WithAlpha(C.Accent, 0.14f));
			P.Border(X0, By, DetailW, 52.f, 10.f, WithAlpha(C.Accent, 0.55f));
			const FString FtpMsg = FString::Printf(TEXT("New estimated FTP: %.0f W (+%.0f W from 20-min best)"),
			                                       EstFtp, EstFtp - Pawn->Ftp);
			P.Text(X0 + 20.f, Mid(By + 26.f, 16.f), P.Fit(FtpMsg, P.Font("Bold", 16.f), DetailW - 210.f),
			       P.Font("Bold", 16.f), Ink);
			if (By >= ScrollTop - 4.f && By + 52.f <= ScrollBottom + 4.f)
			{
				C.Button(TEXT("rev_update_ftp"), X0 + DetailW - 172.f, By + 7.f, 160.f, 38.f, TEXT("Update FTP"),
				         EButton::Primary,
				         [M, EstFtp]
				         {
					         if (ARidePawn* R = M->Rider())
					         {
						         FRideProfile Updated = R->Profile;
						         Updated.Ftp = EstFtp;
						         R->SetProfile(Updated);
						         M->Review.Ftp = EstFtp;
						         M->SetIoStatus(FString::Printf(TEXT("FTP updated to %.0f W"), EstFtp));
					         }
				         },
				         Icons::Check, 14.f, false, 8.f);
			}
			FtpBannerShift = 66.f;
		}
	}
	// What the ride earned beyond its numbers: the level it reached, what it unlocked
	// (RideRewards.h) and one line for the rider's goal (RideGoal.h). Told here, on this ride's
	// own summary.
	float RewardsShift = 0.f;
	const bool bNews = Review.Unlocks.Num() > 0 || Review.LevelAfter > Review.LevelBefore;
	const bool bGoal = !Review.GoalLine.IsEmpty();
	if (Review.bJustRidden && (bNews || bGoal))
	{
		const bool bTry = Review.Unlocks.Num() > 0;
		const float HeaderH = 46.f;
		// A single unlock still leaves room for the 40 px "Try it on" button.
		const float UnlockH = bTry ? FMath::Max(Review.Unlocks.Num() * 24.f + 8.f, 52.f) : 0.f;
		const float By = 176.f + FtpBannerShift - ScrollY;
		const float Bh = HeaderH + UnlockH + (bGoal ? 40.f : 0.f) + 6.f;
		P.Round(X0, By, DetailW, Bh, 12.f, WithAlpha(C.Accent, 0.12f));
		P.Border(X0, By, DetailW, Bh, 12.f, WithAlpha(C.Accent, 0.4f));
		Label(P, X0 + 20.f, By + 26.f, bNews ? FString(TEXT("This ride")) : Review.GoalName);
		if (Review.LevelAfter > Review.LevelBefore)
		{
			P.Text(X0 + DetailW - 20.f, By + 26.f, FString::Printf(TEXT("Level %d"), Review.LevelAfter),
			       P.Font("Bold", 15.f), C.Accent, EAlign::Right);
		}
		// The bikes the ride's XP reached. The button tries the first on, straight away.
		const float Bw = bTry ? C.ButtonWidth(TEXT("Try it on"), 15.f, true, 18.f) : 0.f;
		if (bTry)
		{
			const FReview::FRewardNote& Note = Review.Unlocks[0];
			C.Button(TEXT("rev_try_on"), X0 + DetailW - Bw - 14.f, By + HeaderH, Bw, 40.f, TEXT("Try it on"),
			         EButton::Primary,
			         [M, Note]
			         {
				         if (ARidePawn* R = M->Rider())
				         {
					         FRideProfile Changed = R->Profile;
					         Changed.Bike = Note.Key;
					         R->SetProfile(Changed);
					         M->SetIoStatus(FString::Printf(TEXT("You're on the %s now"), *Note.Name));
				         }
			         },
			         Icons::Check, 15.f, false, 8.f);
		}
		const float TextMaxW = bTry ? FMath::Max(DetailW - Bw - 58.f, 0.f) : (DetailW - 40.f);
		float LineY = By + HeaderH + (Review.Unlocks.Num() == 1 ? 20.f : 12.f);
		for (const FReview::FRewardNote& Note : Review.Unlocks)
		{
			P.Text(X0 + 20.f, Mid(LineY, 15.f),
			       P.Fit(FString::Printf(TEXT("Unlocked: %s — a new bike"), *Note.Name), P.Font("Medium", 15.f),
			             TextMaxW),
			       P.Font("Medium", 15.f), Ink);
			LineY += 24.f;
		}
		if (bGoal)
		{
			LineY = By + HeaderH + UnlockH + 12.f;
			P.Icon(Review.bGoalReached ? Icons::Check : Icons::Trainer, X0 + 22.f, LineY - 7.5f, 15.f,
			       Review.bGoalReached ? C.Accent : Muted);
			P.Text(X0 + 44.f, Mid(LineY, 15.f), Review.GoalLine, P.Font("Medium", 15.f), Ink);
			if (Review.bGoalReached)
			{
				P.Text(X0 + DetailW - 20.f, Mid(LineY, 14.f),
				       Review.bReachedByRide ? FString(TEXT("Goal reached with this ride!"))
				                             : FString(TEXT("Goal reached")),
				       P.Font("Bold", 14.f), C.Accent, EAlign::Right);
			}
			P.Round(X0 + 20.f, LineY + 16.f, DetailW - 40.f, 3.f, 1.5f, InkA(0.14f));
			if (Review.GoalShare > 0.f)
			{
				P.Round(X0 + 20.f, LineY + 16.f, FMath::Max((DetailW - 40.f) * Review.GoalShare, 6.f), 3.f, 1.5f,
				        Review.bGoalReached ? C.Accent : WithAlpha(C.Accent, 0.6f));
			}
		}
		RewardsShift = Bh + 14.f;
	}
	CurY += FtpBannerShift + RewardsShift;
	for (int32 I = 0; I < 8; ++I)
	{
		const int32 Col = I % TotalCols;
		const int32 RowIdx = I / TotalCols;
		Stat(P, X0 + Col * Tcw, CurY + RowIdx * 76.f, Row[I].Value, Row[I].Unit, Row[I].Name, StatSz);
	}
	const float TracesTop = (bWrapTotals ? 364.f : 288.f) + FtpBannerShift + RewardsShift + HistoryDrop - ScrollY;

	// The traces along the ride.
	const float Tx = X0, Tw2 = DetailW;
	C.Panel(Tx, TracesTop, Tw2, 408.f);
	const Veloverse::FTraces& Tr = Review.Traces;
	const float Gx = Tx + 194.f, Gw = FMath::Max(Tx + Tw2 - 24.f - Gx, 160.f);
	struct FTrace
	{
		const TCHAR* Name;
		const std::vector<double>* Values;
		FLinearColor Colour;
		float Top, H;
		const TCHAR* Unit;
		double Average, Max;
	};
	const FTrace Traces[4] = {
		{TEXT("Power"), &Tr.Watts, C.Accent, TracesTop + 16.f, 96.f, TEXT("W"), S.AverageWatts, S.MaxWatts},
		{TEXT("Heart rate"), &Tr.HeartRate, Heart, TracesTop + 124.f, 88.f, TEXT("bpm"), S.AverageHeartRate, S.MaxHeartRate},
		{TEXT("Cadence"), &Tr.Cadence, Sky, TracesTop + 224.f, 88.f, TEXT("rpm"), S.AverageCadence, 0.0},
		{TEXT("Elevation"), &Tr.Elevation, Soft, TracesTop + 324.f, 64.f, U::HeightUnit(), 0.0, 0.0},
	};
	for (int32 I = 0; I < 4; ++I)
	{
		const FTrace& T = Traces[I];
		const std::vector<double>& V = *T.Values;
		Label(P, Tx + 24.f, T.Top + 18.f, T.Name, T.Colour);
		double Lo = 0.0, Hi = 0.0;
		Range(V, Lo, Hi);
		const bool bAny = Hi > 0.0 && V.size() > 1;
		if (I == 3)
		{
			const double Climbed = S.Climbed;
			P.Text(Tx + 24.f, T.Top + 52.f, U::Number(U::Height(Lo), 0) + TEXT(" to ") + U::Rise(Hi), P.Font("Bold", 20.f), Ink);
			P.Text(Tx + 24.f, T.Top + 72.f, FString::Printf(TEXT("%s %s up"), *Thousands(U::Height(Climbed)), U::HeightUnit()),
			       P.Font("Medium", 13.f), Muted);
		}
		else if (T.Average > 0.0)
		{
			const float Vw = P.Text(Tx + 24.f, T.Top + 54.f, FString::Printf(TEXT("%.0f"), T.Average),
			                        P.Font("Bold", 28.f), Ink);
			P.Text(Tx + 30.f + Vw, T.Top + 54.f, T.Unit, P.Font("Medium", 14.f), Muted);
			if (T.Max > 0.0)
			{
				P.Text(Tx + 24.f, T.Top + 76.f, FString::Printf(TEXT("average, max %.0f"), T.Max),
				       P.Font("Medium", 13.f), Muted);
			}
			else
			{
				P.Text(Tx + 24.f, T.Top + 76.f, TEXT("average"), P.Font("Medium", 13.f), Muted);
			}
		}
		else
		{
			P.Text(Tx + 24.f, T.Top + 54.f, TEXT("–"), P.Font("Bold", 28.f), Muted);
		}
		P.Rect(Gx, T.Top + T.H, Gw, 1.f, InkA(0.1f));
		if (!bAny)
		{
			P.Text(Gx + 12.f, Mid(T.Top + T.H * 0.5f, 15.f),
			       I == 1 ? TEXT("No heart-rate strap on this ride") : TEXT("Nothing recorded"), P.Font("Medium", 15.f),
			       Muted);
			continue;
		}
		const int32 N = static_cast<int32>(V.size());
		if (I == 1)
		{
			Lo = FMath::Max(Lo - 10.0, 0.0);
		}
		else if (I == 3)
		{
			Hi = FMath::Max(Hi, Lo + 20.0);
		}
		else
		{
			// From zero, and never so short a scale that an easy ride looks flat out: power reaches
			// at least FTP, cadence at least 100 rpm.
			Lo = 0.0;
			Hi = FMath::Max(Hi, I == 0 ? static_cast<double>(Review.Ftp) : 100.0);
		}
		Hi *= I == 3 ? 1.0 : 1.05;
		if (I == 3 && Review.IslandSpans.Num() > 0)
		{
			for (int32 Sp = 0; Sp < Review.IslandSpans.Num(); ++Sp)
			{
				const float From = Review.IslandSpans[Sp].Key;
				const float To = Sp + 1 < Review.IslandSpans.Num() ? Review.IslandSpans[Sp + 1].Key : 1.f;
				P.Area(Plot(V, N, Gx, T.Top, Gw, T.H, Lo, Hi, FMath::FloorToInt32(From * (N - 1)),
				            FMath::CeilToInt32(To * (N - 1))),
				       T.Top + T.H, WithAlpha(IslandColour(Review.IslandSpans[Sp].Value, CurrentMap()), 0.38f));
			}
		}
		else
		{
			P.Area(Plot(V, N, Gx, T.Top, Gw, T.H, Lo, Hi), T.Top + T.H, WithAlpha(T.Colour, 0.18f));
		}
		P.Lines(Plot(V, N, Gx, T.Top, Gw, T.H, Lo, Hi), T.Colour, 1.5f);
		if (I == 0 && T.Average > 0.0)
		{
			const float Ay = T.Top + T.H * (1.f - static_cast<float>(T.Average / Hi));
			P.Dashed({FVector2f(Gx, Ay), FVector2f(Gx + Gw, Ay)}, InkA(0.4f), 1.f, 5.f, 5.f);
		}
	}
	// The distance under the traces: the start, each quarter and the end, finer on a short ride.
	// A ride that never moved gets the start alone, not five "0.00 km" ticks.
	const int32 Places = U::Long(Tr.Metres) < 2.0 ? 2 : 1;
	for (int32 Q = 0; Q <= (Tr.Metres >= 10.0 ? 4 : 0); ++Q)
	{
		P.Text(Gx + Gw * Q / 4.f, TracesTop + 402.f, U::Distance(Tr.Metres * Q / 4.0, Q == 0 ? 0 : Places),
		       P.Font("Medium", 12.f), Muted, Q == 0 ? EAlign::Left : Q == 4 ? EAlign::Right : EAlign::Centre);
	}

	// Bottom zone cards: 3-column on wide/standard screens (>= 1000), 2+1 with Power zones &
	// Power curve adjacent on Row 1 (>= 780), or 1-column stacked on narrow screens (< 780).
	const float CardGap = 20.f;
	const float CardH = 316.f;
	const float Row1Y = TracesTop + 428.f;
	float Px = X0, Py = Row1Y, Pw = 520.f;
	float Hx = X0 + 540.f, Hy = Row1Y, Hw = 420.f;
	float Ex = Hx + Hw + CardGap, Ey0 = Row1Y, Ew = FMath::Max(RightEdge - Ex, 300.f);
	float ContentBottomUnscrolled = 0.f;
	if (DetailW >= 1000.f)
	{
		Pw = FMath::RoundToFloat((DetailW - 2.f * CardGap) * 0.36f);
		Ew = FMath::RoundToFloat((DetailW - 2.f * CardGap) * 0.33f);
		Hw = DetailW - 2.f * CardGap - Pw - Ew;
		Px = X0;
		Ex = Px + Pw + CardGap;
		Hx = Ex + Ew + CardGap;
		ContentBottomUnscrolled = (Row1Y + ScrollY) + CardH + 12.f;
	}
	else if (DetailW >= 780.f)
	{
		Pw = FMath::RoundToFloat((DetailW - CardGap) * 0.52f);
		Ew = DetailW - CardGap - Pw;
		Px = X0;
		Ex = Px + Pw + CardGap;
		Hx = X0;
		Hy = Row1Y + CardH + CardGap;
		Hw = DetailW;
		ContentBottomUnscrolled = (Hy + ScrollY) + CardH + 12.f;
	}
	else
	{
		Pw = Hw = Ew = DetailW;
		Px = Hx = Ex = X0;
		Ey0 = Row1Y + CardH + CardGap;
		Hy = Ey0 + CardH + CardGap;
		ContentBottomUnscrolled = (Hy + ScrollY) + CardH + 12.f;
	}
	ReviewScrollMax = FMath::Max(0.f, ContentBottomUnscrolled - ScrollBottom);

	// Time in each power zone.
	C.Panel(Px, Py, Pw, CardH);
	P.Text(Px + 24.f, Py + 36.f, TEXT("Power zones"), P.Font("Bold", 18.f), Ink);
	P.Text(Px + Pw - 24.f, Py + 36.f, FString::Printf(TEXT("FTP %.0f W"), Review.Ftp), P.Font("Medium", 14.f), Muted,
	       EAlign::Right);
	double ZoneMost = 1.0, ZoneAll = 0.0;
	for (const double Z : S.ZoneSeconds)
	{
		ZoneMost = FMath::Max(ZoneMost, Z);
		ZoneAll += Z;
	}
	// Time at 0 W counts as Z1 (coasting), but a ride with no power at all (no trainer, no meter)
	// would read as 100% recovery: say so instead of drawing it.
	const bool bNoPower = S.MaxWatts <= 0.0;
	if (bNoPower)
	{
		P.Text(Px + 24.f, Py + 76.f, TEXT("No power recorded on this ride."), P.Font("Medium", 14.f), Muted);
	}
	const bool bCompactZones = Pw < 400.f;
	const float BarX = Px + (bCompactZones ? 142.f : 156.f);
	const float BarW = FMath::Max(50.f, Pw - (bCompactZones ? 142.f + 122.f : 156.f + 136.f));
	for (int32 Z = 0; Z < (bNoPower ? 0 : 7); ++Z)
	{
		const float Zy = Py + 68.f + Z * 32.f;
		const FLinearColor Colour = Hex(ZoneHex[Z]);
		P.Text(Px + 24.f, Mid(Zy, 14.f), FString::Printf(TEXT("Z%d"), Z + 1), P.Font("Bold", 14.f), Colour);
		P.Text(Px + (bCompactZones ? 50.f : 56.f), Mid(Zy, 14.f),
		       P.Fit(ZoneNames[Z], P.Font("Medium", 14.f), bCompactZones ? 86.f : 94.f), P.Font("Medium", 14.f), Soft);
		P.Round(BarX, Zy - 8.f, BarW, 16.f, 4.f, InkA(0.05f));
		if (S.ZoneSeconds[Z] > 0.0)
		{
			P.Round(BarX, Zy - 8.f, FMath::Max(BarW * static_cast<float>(S.ZoneSeconds[Z] / ZoneMost), 4.f), 16.f,
			        4.f, Colour);
		}
		P.Text(Px + Pw - (bCompactZones ? 68.f : 76.f), Mid(Zy, 14.f), Clock(S.ZoneSeconds[Z], false),
		       P.Font("Bold", 14.f), Ink, EAlign::Right);
		P.Text(Px + Pw - 24.f, Mid(Zy, 14.f),
		       FString::Printf(TEXT("%.0f%%"), ZoneAll > 0.0 ? S.ZoneSeconds[Z] / ZoneAll * 100.0 : 0.0),
		       P.Font("Medium", 14.f), Muted, EAlign::Right);
	}

	// Heart-rate zones and cadence.
	C.Panel(Hx, Hy, Hw, CardH);
	P.Text(Hx + 24.f, Hy + 36.f, TEXT("Heart-rate zones"), P.Font("Bold", 18.f), Ink);
	double HeartAll = 0.0;
	for (const double Hs : Review.HeartSeconds)
	{
		HeartAll += Hs;
	}
	if (HeartAll <= 0.0)
	{
		P.Text(Hx + 24.f, Hy + 74.f, TEXT("No heart-rate strap on this ride"), P.Font("Medium", 15.f), Muted);
	}
	else
	{
		P.Text(Hx + Hw - 24.f, Hy + 36.f, FString::Printf(TEXT("max %d"), Review.MaxHeartRate), P.Font("Medium", 14.f),
		       Muted, EAlign::Right);
		float Sx = Hx + 24.f;
		const float Bar = Hw - 48.f;
		for (int32 Z = 0; Z < 5; ++Z)
		{
			const float Wd = Bar * static_cast<float>(Review.HeartSeconds[Z] / HeartAll);
			if (Wd > 0.5f)
			{
				P.Rect(Sx, Hy + 54.f, FMath::Max(Wd - 2.f, 1.f), 14.f, Hex(HeartHex[Z]));
			}
			Sx += Wd;
		}
		const float HrColW = (Hw - 48.f) / 3.f;
		for (int32 Z = 0; Z < 5; ++Z)
		{
			const float Lx = Hx + 24.f + (Z % 3) * HrColW, Ly = Hy + 96.f + (Z / 3) * 24.f;
			P.Disc(Lx + 5.f, Ly - 5.f, 5.f, Hex(HeartHex[Z]));
			const FString Txt =
			    FString::Printf(TEXT("%s %.0f%%"), HeartNames[Z], Review.HeartSeconds[Z] / HeartAll * 100.0);
			P.Text(Lx + 16.f, Ly, P.Fit(Txt, P.Font("Medium", 13.f), HrColW - 20.f), P.Font("Medium", 13.f), Soft);
		}
	}
	P.Text(Hx + 24.f, Hy + 164.f, TEXT("Cadence"), P.Font("Bold", 18.f), Ink);
	const Veloverse::FCadenceBands& Cad = Review.Cadence;
	const int32 Peak = Cad.Peak();
	if (Peak >= 0)
	{
		P.Text(Hx + Hw - 24.f, Hy + 164.f,
		       FString::Printf(TEXT("Mostly %.0f to %.0f rpm"), Cad.Low(Peak), Cad.Low(Peak) + 5.0),
		       P.Font("Medium", 14.f), Muted, EAlign::Right);
		double Most = 1.0;
		for (const double Sec : Cad.Seconds)
		{
			Most = FMath::Max(Most, Sec);
		}
		const float Cw2 = (Hw - 48.f) / Cad.Count();
		for (int32 B = 0; B < Cad.Count(); ++B)
		{
			const float H = static_cast<float>(Cad.Seconds[B] / Most) * 76.f;
			const float Cx = Hx + 24.f + B * Cw2;
			if (H > 0.f)
			{
				P.Round(Cx, Hy + 260.f - H, Cw2 - 4.f, H, 3.f, B == Peak ? Sky : WithAlpha(Sky, 0.35f));
			}
			if (B % 2 == 0)
			{
				P.Text(Cx + (Cw2 - 4.f) * 0.5f, Hy + 282.f, FString::Printf(TEXT("%.0f"), Cad.Low(B)),
				       P.Font("Medium", 12.f), Muted, EAlign::Centre);
			}
		}
	}
	else
	{
		P.Text(Hx + 24.f, Hy + 200.f, TEXT("No pedaling recorded"), P.Font("Medium", 15.f), Muted);
	}

	// Power curve (replacing Best efforts list) above the climbs.
	C.Panel(Ex, Ey0, Ew, CardH);
	P.Text(Ex + 24.f, Ey0 + 36.f, TEXT("Power curve"), P.Font("Bold", 18.f), Ink);
	{
		const int32 Ticks[5] = {5, 60, 300, 1200, 3600};
		const TCHAR* TickNames[5] = {TEXT("5 s"), TEXT("1 m"), TEXT("5 m"), TEXT("20 m"), TEXT("1 h")};
		double Top = FMath::Max(150.0, static_cast<double>(Pawn ? Pawn->Ftp * 1.25f : 300.f));
		bool bAny = false;
		for (int32 I = 0; I < 5; ++I)
		{
			if (S.Best[I] > 0.0)
			{
				bAny = true;
				Top = FMath::Max(Top, S.Best[I]);
			}
		}
		Top = FMath::CeilToDouble(Top / 100.0) * 100.0;
		const float Cx0 = Ex + 58.f, CwP = FMath::Max(Ew - 84.f, 140.f), Base = Ey0 + 166.f, Ch = 104.f;
		auto CurveXOf = [&](double Sec)
		{ return Cx0 + static_cast<float>(FMath::Loge(Sec / 5.0) / FMath::Loge(720.0)) * CwP; };
		for (int32 G = 0; G <= 2; ++G)
		{
			const float Gy = Base - Ch * G / 2.f;
			P.Rect(Cx0, Gy, CwP, 1.f, InkA(G == 0 ? 0.2f : 0.08f));
			P.Text(Cx0 - 8.f, Mid(Gy, 11.f), FString::Printf(TEXT("%.0f"), Top * G / 2.0), P.Font("Medium", 11.f),
			       Muted, EAlign::Right);
		}
		for (int32 I = 0; I < 5; ++I)
		{
			P.Text(CurveXOf(Ticks[I]), Base + 18.f, TickNames[I], P.Font("Medium", 11.f), Muted, EAlign::Centre);
		}
		if (Pawn && Pawn->Ftp > 0.f)
		{
			const float Fy = Base - static_cast<float>(Pawn->Ftp / Top) * Ch;
			if (Fy > Base - Ch)
			{
				P.Dashed({FVector2f(Cx0, Fy), FVector2f(Cx0 + CwP, Fy)}, InkA(0.28f), 1.f, 4.f, 4.f);
			}
		}
		TArray<FVector2f> Pts;
		for (const FVector2D& D : Review.Curve)
		{
			Pts.Add(FVector2f(CurveXOf(D.X), Base - static_cast<float>(FMath::Min(D.Y / Top, 1.0)) * Ch));
		}
		for (int32 I = 0; I < 5 && Review.Curve.Num() == 0; ++I) // a ride with no samples on disk
		{
			if (S.Best[I] > 0.0)
			{
				Pts.Add(FVector2f(CurveXOf(Ticks[I]), Base - static_cast<float>(S.Best[I] / Top) * Ch));
			}
		}
		Pts = Smooth(Pts);
		if (Pts.Num() >= 2)
		{
			P.Area(Pts, Base, WithAlpha(C.Accent, 0.16f));
			P.Lines(Pts, C.Accent, 2.4f);
		}
		for (int32 I = 0; I < 5; ++I)
		{
			if (S.Best[I] > 0.0)
			{
				const FVector2f Pt(CurveXOf(Ticks[I]), Base - static_cast<float>(S.Best[I] / Top) * Ch);
				const bool bPr = !Review.BestNote[I].IsEmpty();
				P.Disc(Pt.X, Pt.Y, bPr ? 4.5f : 3.2f, bPr ? C.Accent : Ink);
				// The end points' labels lean inward, clear of the axis ticks (Gemini, h9za: 180W over 200).
				const float Lx = I == 0 ? Pt.X + 6.f : I == 4 ? Pt.X - 6.f : Pt.X;
				P.Text(Lx, Pt.Y - 12.f, FString::Printf(TEXT("%.0fW"), S.Best[I]), P.Font("Bold", 11.f),
				       bPr ? C.Accent : Soft, I == 0 ? EAlign::Left : I == 4 ? EAlign::Right : EAlign::Centre);
			}
		}
		if (!bAny)
		{
			P.Text(Cx0 + CwP * 0.5f, Base - Ch * 0.5f, TEXT("Ride 5 s+ for power curve"), P.Font("Medium", 13.f),
			       Muted, EAlign::Centre);
		}
	}
	P.Text(Ex + 24.f, Ey0 + 214.f, TEXT("Climbs"), P.Font("Bold", 16.f), Ink);
	if (Review.Climbs.Num() == 0)
	{
		P.Text(Ex + 24.f, Ey0 + 242.f, TEXT("None on this ride"), P.Font("Medium", 14.f), Muted);
	}
	for (int32 I = 0; I < FMath::Min(Review.Climbs.Num(), 3); ++I)
	{
		const FRideClimb& Cl = Review.Climbs[I];
		const float Cy = Ey0 + 242.f + I * 24.f;
		const FString Place = Cl.bPr ? FString(TEXT("PR")) : Cl.Of <= 1 ? FString(TEXT("first time"))
		                                                                  : FString::Printf(TEXT("%d of %d"), Cl.Rank, Cl.Of);
		P.Text(Ex + 24.f, Cy, P.Fit(Cl.Name, P.Font("Medium", 14.f), FMath::Max(80.f, Ew - 200.f)),
		       P.Font("Medium", 14.f), Soft);
		P.Text(Ex + Ew - 90.f, Cy, Clock(Cl.Seconds, false), P.Font("Bold", 14.f), Ink, EAlign::Right);
		P.Text(Ex + Ew - 24.f, Cy, Place, P.Font("Bold", 13.f), Cl.bPr ? C.Accent : Muted, EAlign::Right);
	}

	P.Out.PopClip();

	// Thin scrollbar indicator on the right edge when content overflows vertically.
	if (ReviewScrollMax > 1.f)
	{
		const float TrackX = RightEdge + 10.f;
		const float TrackH = ScrollH - 16.f;
		const float TotalContentH = ScrollH + ReviewScrollMax;
		const float ThumbH = FMath::Max(36.f, TrackH * (ScrollH / TotalContentH));
		const float ThumbY = ScrollTop + 8.f + (TrackH - ThumbH) * (ScrollY / ReviewScrollMax);
		P.Round(TrackX, ScrollTop + 8.f, 4.f, TrackH, 2.f, InkA(0.10f));
		P.Round(TrackX, ThumbY, 4.f, ThumbH, 2.f, InkA(0.38f));
	}
}

// ---- Workouts library ----------------------------------------------------------------------------

namespace
{
void PaintWorkoutBlocks(const FPainter& P, const Veloverse::FWorkout& W, float Ftp, float Bias, float X, float Y,
                        float Wd, float H, float Alpha = 0.92f)
{
	const double Total = FMath::Max(W.Seconds(), 1.0);
	const double Scale = 1.0 + Bias;
	double Peak = 1.15;
	for (const Veloverse::FWorkoutStep& S : W.Steps)
	{
		if (!S.bFree)
		{
			Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End) * Scale);
		}
	}
	Peak = FMath::Max(Peak, 1.25);
	// A step at a time: a flat one as a single block, a ramp in columns a pixel wide. The chart used
	// 160 columns across, so ramps came out as staircases ("very jagged", the 1 Dec QA notes).
	double StepStart = 0.0;
	for (const Veloverse::FWorkoutStep& S : W.Steps)
	{
		const float L = static_cast<float>(StepStart / Total) * Wd;
		StepStart += S.Seconds;
		const float R = FMath::Min(static_cast<float>(StepStart / Total) * Wd, Wd);
		if (R - L <= 0.01f)
		{
			continue;
		}
		const bool bFlat = S.bFree || FMath::IsNearlyEqual(S.Start, S.End);
		const float Col = bFlat ? R - L : 1.f;
		for (float Bx = L; Bx < R; Bx += Col)
		{
			const float Cw = FMath::Min(Col, R - Bx);
			const double Along = (Bx + Cw * 0.5f - L) / (R - L) * S.Seconds;
			const double Share = S.bFree ? 0.5 : S.At(Along) * Scale;
			const float BarH = FMath::Max(3.f, static_cast<float>(Share / Peak) * H);
			const int32 Z = Veloverse::PowerZone(Share * Ftp, Ftp);
			const FLinearColor ColBar = S.bFree ? InkA(0.28f) : Hex(ZoneHex[FMath::Clamp(Z, 0, 6)], Alpha);
			P.Rect(X + Bx, Y + H - BarH, Cw, BarH, ColBar);
		}
	}
}
} // namespace

TArray<int32> URideMenu::FilteredWorkouts() const
{
	TArray<int32> Filtered;
	for (int32 I = 0; I < Workouts.Num(); ++I)
	{
		if (WorkoutFilter == 0 || static_cast<int32>(Workouts[I].Category) == WorkoutFilter - 1)
		{
			Filtered.Add(I);
		}
	}
	return Filtered;
}

void URideMenu::PaintWorkouts(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.68f);
	PaintHeader(C, TEXT("Workouts"));
	if (!Pawn)
	{
		return;
	}

	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 720.f);

	// Top right: FTP, Make a workout and Import, all one Outline button (a frosted pill and a
	// frosted bordered button beside it read as three kinds: the user, 1 Dec QA notes).
	{
		const FString ImportLabel = TEXT("Import .zwo, .erg, .mrc");
		const float ImportW = C.ButtonWidth(ImportLabel, 15.f, true, 18.f);
		const float ImportX = RightEdge - ImportW;
		C.Button(TEXT("wk_import"), ImportX, 48.f, ImportW, 44.f, ImportLabel, EButton::Outline,
		         [M, Pawn]
		         {
			         const FString Dir = ARidePawn::WorkoutsFolder();
			         IFileManager::Get().MakeDirectory(*Dir, true);
			         FPlatformProcess::ExploreFolder(*Dir);
			         M->ReadWorkouts(Pawn->Ftp);
		         },
		         Icons::Download, 15.f, false, 10.f);

		const FString MakeLabel = TEXT("Make a workout");
		const float MakeW = C.ButtonWidth(MakeLabel, 15.f, false, 22.f);
		const float MakeX = ImportX - 12.f - MakeW;
		C.Button(TEXT("wk_make"), MakeX, 48.f, MakeW, 44.f, MakeLabel, EButton::Outline, [M] { M->OpenBuilder(nullptr); },
		         nullptr, 15.f, false, 10.f);

		// It opens the rider settings, where FTP is set: a chevron after it says it goes somewhere.
		const FString FtpText = FString::Printf(TEXT("FTP %.0f W"), Pawn->Ftp);
		const float FtpW = C.ButtonWidth(FtpText, 15.f, true, 18.f);
		const float FtpX = MakeX - 12.f - FtpW;
		C.Button(TEXT("wk_ftp"), FtpX, 48.f, FtpW, 44.f, FtpText, EButton::Outline,
		         [M]
		         {
			         M->Tab = ERideSettingsTab::Rider;
			         M->Show(ERideMenuPage::Settings);
		         },
		         Icons::Chevron, 15.f, false, 10.f, true);
	}

	// Category filter pills (including Training plans at index 7).
	static const TCHAR* const FilterNames[8] = {TEXT("All"),        TEXT("Endurance"),     TEXT("Sweet spot"),
	                                            TEXT("Threshold"),  TEXT("VO2 & sprints"), TEXT("Tests"),
	                                            TEXT("Recovery"),   TEXT("Training plans")};
	float Fx = Margin;
	for (int32 I = 0; I < 8; ++I)
	{
		const bool bOn = WorkoutFilter == I;
		const FString Key = FString::Printf(TEXT("wk_cat%d"), I);
		const float Pw = P.Width(FilterNames[I], P.Font("Bold", 14.f)) + 30.f;
		const float L = C.Lift(Key);
		P.Round(Fx, 120.f, Pw, 36.f, 18.f, bOn ? C.Accent : InkA(0.07f + 0.06f * L));
		if (!bOn)
		{
			P.Border(Fx, 120.f, Pw, 36.f, 18.f, InkA(0.14f));
		}
		P.Text(Fx + Pw * 0.5f, Mid(138.f, 14.f), FilterNames[I], P.Font("Bold", 14.f), bOn ? C.OnAccent : Ink,
		       EAlign::Centre);
		C.Ring(Key, Fx, 120.f, Pw, 36.f, 18.f);
		C.Hit(Key, Fx, 120.f, Pw, 36.f).OnClick = [M, I]
		{
			M->WorkoutFilter = I;
			M->WorkoutListScroll = 0.f;
		};
		Fx += Pw + 10.f;
	}

	const float BodyTop = 176.f;
	const float BodyBottom = 1036.f;
	const float BodyH = BodyBottom - BodyTop;
	const float ListW = FMath::Clamp(TotalW * 0.32f, 340.f, 520.f);
	const float ColGap = FMath::Clamp(TotalW * 0.025f, 20.f, 40.f);
	const float DetailX = Margin + ListW + ColGap;
	const float DetailW = FMath::Max(RightEdge - DetailX, 380.f);

	// ---- Training plans tab (WorkoutFilter == 7) ------------------------------------------------
	if (WorkoutFilter == 7)
	{
		const std::vector<Veloverse::FTrainingPlan> Plans = Veloverse::BuiltInPlans();
		const int32 PlanIdx = FMath::Clamp(PlanSelected, 0, FMath::Max(0, static_cast<int32>(Plans.size()) - 1));
		const float CardH = 124.f, CardGap = 14.f;
		for (int32 I = 0; I < static_cast<int32>(Plans.size()); ++I)
		{
			const Veloverse::FTrainingPlan& Pl = Plans[I];
			const float Cy = BodyTop + I * (CardH + CardGap);
			const bool bSel = I == PlanIdx;
			const bool bActive = Pawn->Profile.ActivePlanId == UTF8_TO_TCHAR(Pl.Id.c_str());
			const FString Key = FString::Printf(TEXT("plan_row%d"), I);
			const float L = C.Lift(Key);
			P.Round(Margin, Cy, ListW, CardH, 12.f, bSel ? WithAlpha(C.Accent, 0.14f) : InkA(0.05f + 0.05f * L));
			P.Border(Margin, Cy, ListW, CardH, 12.f, bSel ? C.Accent : InkA(0.12f), bSel ? 2.f : 1.f);
			P.Text(Margin + 20.f, Cy + 34.f, P.Fit(UTF8_TO_TCHAR(Pl.Title.c_str()), P.Font("Bold", 19.f), ListW - 40.f),
			       P.Font("Bold", 19.f), Ink);
			const FString Meta = FString::Printf(TEXT("%d weeks · %d sessions"), Pl.Weeks,
			                                     static_cast<int32>(Pl.Sessions.size()));
			P.Text(Margin + 20.f, Cy + 60.f, Meta, P.Font("Medium", 14.f), Muted);
			if (bActive)
			{
				const int32 DoneS = Pawn->Profile.PlanCompletedCount(static_cast<int32>(Pl.Sessions.size()));
				P.Text(Margin + 20.f, Cy + 92.f,
				       FString::Printf(TEXT("ACTIVE · %d of %d done"), DoneS, static_cast<int32>(Pl.Sessions.size())),
				       P.Font("Bold", 13.f), C.Accent);
			}
			C.Ring(Key, Margin, Cy, ListW, CardH, 12.f);
			C.Hit(Key, Margin, Cy, ListW, CardH).OnClick = [M, I] { M->PlanSelected = I; };
		}
		if (PlanIdx < static_cast<int32>(Plans.size()))
		{
			const Veloverse::FTrainingPlan& Pl = Plans[PlanIdx];
			const FString PlId = UTF8_TO_TCHAR(Pl.Id.c_str());
			const bool bEnrolled = Pawn->Profile.ActivePlanId == PlId;
			const int32 TotalS = static_cast<int32>(Pl.Sessions.size());
			const int32 DoneS = bEnrolled ? Pawn->Profile.PlanCompletedCount(TotalS) : 0;
			const int32 NextIdx = bEnrolled ? Pawn->Profile.NextPlanSession(TotalS) : 0;

			C.Panel(DetailX, BodyTop, DetailW, BodyH);
			const float Dx = DetailX + 32.f, Dw = DetailW - 64.f;
			P.Text(Dx, BodyTop + 46.f, UTF8_TO_TCHAR(Pl.Title.c_str()), P.Serif(32.f), Ink);
			P.Wrap(Dx, BodyTop + 78.f, Dw, 22.f, UTF8_TO_TCHAR(Pl.Subtitle.c_str()), P.Font("Medium", 15.f), Soft, 2);
			// Progress bar.
			const float BarY = BodyTop + 124.f;
			P.Round(Dx, BarY, Dw, 10.f, 5.f, InkA(0.08f));
			if (DoneS > 0 && TotalS > 0)
			{
				P.Round(Dx, BarY, FMath::Max(Dw * static_cast<float>(DoneS) / TotalS, 10.f), 10.f, 5.f, C.Accent);
			}
			P.Text(Dx, BarY + 28.f,
			       bEnrolled ? FString::Printf(TEXT("%d of %d done · click a session to ride or check it off"),
			                                   DoneS, TotalS)
			                 : FString::Printf(TEXT("%d weeks · %d structured sessions"), Pl.Weeks, TotalS),
			       P.Font("Bold", 14.f), bEnrolled ? C.Accent : Muted);

			// Action buttons: Enroll / Start next workout / Leave plan.
			const float BtnY = BodyTop + 168.f;
			if (!bEnrolled)
			{
				C.Button(TEXT("plan_enroll"), Dx, BtnY, 240.f, 48.f, TEXT("Start this plan"), EButton::Primary,
				         [M, PlId]
				         {
					         if (ARidePawn* R = M->Rider())
					         {
						         R->Profile.EnrollInPlan(PlId);
						         R->Profile.Save();
					         }
				         },
				         Icons::Workout, 16.f, false, 12.f);
			}
			else
			{
				if (NextIdx < TotalS)
				{
					const std::string NextWk = Pl.Sessions[NextIdx].Workout;
					C.Button(TEXT("plan_ride_next"), Dx, BtnY, 260.f, 48.f, TEXT("Ride next workout"), EButton::Primary,
					         [M, NextWk, PlId, NextIdx]
					         {
						         ARidePawn* R = M->Rider();
						         if (!R)
						         {
							         return;
						         }
						         if (M->Workouts.IsEmpty())
						         {
							         M->ReadWorkouts(R->Ftp);
						         }
						         for (const Veloverse::FWorkout& W : M->Workouts)
						         {
							         if (W.Name == NextWk)
							         {
								         R->WorkoutMode = ARidePawn::EWorkoutTrainerMode::Erg;
								         R->bErg = true;
								         if (!R->Profile.bErg)
								         {
									         R->Profile.bErg = true;
									         R->Profile.Save();
								         }
								         R->StartPlanWorkout(W, PlId, NextIdx);
								         R->WorkoutBias = 0.f;
								         M->StartRide();
								         return;
							         }
						         }
					         },
					         Icons::Workout, 16.f, false, 12.f);
					C.Button(TEXT("plan_mark_done"), Dx + 272.f, BtnY, 150.f, 48.f, TEXT("Mark next done"), EButton::Outline,
					         [M, NextIdx]
					         {
						         if (ARidePawn* R = M->Rider())
						         {
							         R->Profile.SetPlanSessionDone(NextIdx, true);
							         R->Profile.Save();
						         }
					         },
					         nullptr, 15.f, false, 12.f);
				}
				C.Button(TEXT("plan_leave"), Dx + Dw - 140.f, BtnY, 140.f, 48.f, TEXT("Leave plan"), EButton::Outline,
				         [M]
				         {
					         if (ARidePawn* R = M->Rider())
					         {
						         R->Profile.LeavePlan();
						         R->Profile.Save();
					         }
				         },
				         nullptr, 14.f, false, 12.f);
			}

			// Two-column interactive session checklist (supports riding or toggling any session out of order).
			const float ListTop = BodyTop + 236.f;
			const int32 PerCol = (TotalS + 1) / 2;
			const float ColW = (Dw - 24.f) * 0.5f;
			const float RowH = FMath::Min(56.f, (BodyBottom - ListTop - 24.f) / FMath::Max(PerCol, 1));
			for (int32 S = 0; S < TotalS; ++S)
			{
				const Veloverse::FPlanSession& Ses = Pl.Sessions[S];
				const int32 Col = S / PerCol;
				const int32 Row = S % PerCol;
				const float Sx = Dx + Col * (ColW + 24.f);
				const float Sy = ListTop + Row * RowH;
				const bool bDone = bEnrolled && Pawn->Profile.IsPlanSessionDone(S);
				const bool bNext = bEnrolled && S == NextIdx;
				const FString RowKey = FString::Printf(TEXT("plan_ses%d"), S);
				const FString ChkKey = FString::Printf(TEXT("plan_chk%d"), S);
				const float Lr = C.Lift(RowKey);
				const float Lc = bEnrolled ? C.Lift(ChkKey) : 0.f;
				P.Round(Sx, Sy, ColW, RowH - 6.f, 8.f,
				        bNext ? WithAlpha(C.Accent, 0.14f + 0.05f * Lr)
				              : bDone ? InkA(0.03f + 0.04f * Lr) : InkA(0.05f + 0.05f * Lr));
				if (bNext)
				{
					P.Border(Sx, Sy, ColW, RowH - 6.f, 8.f, WithAlpha(C.Accent, 0.5f));
				}
				P.Disc(Sx + 18.f, Sy + (RowH - 6.f) * 0.5f, 9.f + 1.5f * Lc,
				       bDone ? Hex(0x3CCB7F) : bNext ? C.Accent : InkA(0.14f + 0.12f * Lc));
				P.Text(Sx + 18.f, Mid(Sy + (RowH - 6.f) * 0.5f, 11.f),
				       bDone ? TEXT("✓") : FString::FromInt(S + 1), P.Font("Bold", 11.f),
				       (bDone || bNext) ? C.OnAccent : Muted, EAlign::Centre);
				P.Text(Sx + 36.f, Sy + 19.f,
				       P.Fit(FString::Printf(TEXT("W%d · %s"), Ses.Week, UTF8_TO_TCHAR(Ses.Workout.c_str())),
				             P.Font("Bold", 14.f), ColW - 44.f),
				       P.Font("Bold", 14.f), bDone ? Muted : Ink);
				P.Text(Sx + 36.f, Sy + 37.f, P.Fit(UTF8_TO_TCHAR(Ses.Note.c_str()), P.Font("Medium", 12.f), ColW - 44.f),
				       P.Font("Medium", 12.f), Muted);
				// Clicking the circle toggles completion out of order (when enrolled); clicking the row rides it.
				if (bEnrolled)
				{
					C.Ring(ChkKey, Sx, Sy, 34.f, RowH - 6.f, 8.f);
					C.Hit(ChkKey, Sx, Sy, 34.f, RowH - 6.f).OnClick = [M, S, bDone]
					{
						if (ARidePawn* R = M->Rider())
						{
							R->Profile.SetPlanSessionDone(S, !bDone);
							R->Profile.Save();
						}
					};
				}
				const std::string SesWk = Ses.Workout;
				C.Ring(RowKey, Sx + (bEnrolled ? 34.f : 0.f), Sy, ColW - (bEnrolled ? 34.f : 0.f), RowH - 6.f, 8.f);
				C.Hit(RowKey, Sx + (bEnrolled ? 34.f : 0.f), Sy, ColW - (bEnrolled ? 34.f : 0.f), RowH - 6.f).OnClick =
				    [M, SesWk, PlId, bEnrolled, S]
				{
					ARidePawn* R = M->Rider();
					if (!R)
					{
						return;
					}
					if (!bEnrolled)
					{
						R->Profile.EnrollInPlan(PlId);
						R->Profile.Save();
					}
					if (M->Workouts.IsEmpty())
					{
						M->ReadWorkouts(R->Ftp);
					}
					for (const Veloverse::FWorkout& W : M->Workouts)
					{
						if (W.Name == SesWk)
						{
							R->WorkoutMode = ARidePawn::EWorkoutTrainerMode::Erg;
							R->bErg = true;
							if (!R->Profile.bErg)
							{
								R->Profile.bErg = true;
								R->Profile.Save();
							}
							R->StartPlanWorkout(W, PlId, S);
							R->WorkoutBias = 0.f;
							M->StartRide();
							return;
						}
					}
				};
			}
		}
		return;
	}

	const TArray<int32> Filtered = FilteredWorkouts();
	const int32 SelIdx = Filtered.Contains(WorkoutSelected) ? WorkoutSelected :
	                     Filtered.IsEmpty() ? INDEX_NONE : Filtered[0];

	// Scroll the focused row into view for keyboard/controller users.
	constexpr float CardH = WorkoutCardH, RowH = CardH + WorkoutCardGap;
	const float ContentH = Filtered.Num() * RowH;
	WorkoutListScrollMax = FMath::Max(0.f, ContentH - BodyH);
	if (Focus != WorkoutScrollFocus)
	{
		const int32 Row = Filtered.IndexOfByPredicate([&](int32 I) { return Focus == FString::Printf(TEXT("wk_item%d"), I); });
		if (Row != INDEX_NONE)
		{
			WorkoutListScroll = FMath::Clamp(WorkoutListScroll, Row * RowH + CardH - BodyH, Row * RowH);
		}
		WorkoutScrollFocus = Focus;
	}
	const float ScrollY = FMath::Clamp(WorkoutListScroll, 0.f, WorkoutListScrollMax);
	WorkoutListScroll = ScrollY;

	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f(ListW * P.S, BodyH * P.S),
	                        FSlateLayoutTransform(FVector2f(Margin * P.S, BodyTop * P.S)))));
	for (int32 Row = 0; Row < Filtered.Num(); ++Row)
	{
		const int32 Idx = Filtered[Row];
		const Veloverse::FWorkout& W = Workouts[Idx];
		const float Cy = BodyTop + Row * RowH - ScrollY;
		const FString Key = FString::Printf(TEXT("wk_item%d"), Idx);
		auto& Hit = C.Hit(Key, Margin, Cy, ListW, CardH);
		Hit.ClipTop = BodyTop;
		Hit.ClipBottom = BodyBottom;
		Hit.Section = 0;
		Hit.OnClick = [M, Idx] { M->WorkoutSelected = Idx; };
		if (Cy + CardH <= BodyTop || Cy >= BodyBottom)
		{
			continue;
		}
		const bool bSel = Idx == SelIdx;
		const float L = C.Lift(Key);
		P.Round(Margin, Cy, ListW, CardH, 12.f,
		        bSel ? WithAlpha(Night, 0.88f) : WithAlpha(Night, 0.56f + 0.14f * L));
		P.Border(Margin, Cy, ListW, CardH, 12.f, bSel ? C.Accent : InkA(0.10f + 0.10f * L), bSel ? 2.f : 1.f);

		const FString Name = UTF8_TO_TCHAR(W.Name.c_str());
		P.Text(Margin + 18.f, Cy + 28.f, P.Fit(Name, P.Font("Bold", 18.f), ListW - 36.f), P.Font("Bold", 18.f), Ink);
		const FString Meta = FString::Printf(TEXT("%.0f min  ·  %.0f TSS  ·  IF %.2f"), W.Seconds() / 60.0, W.Tss(),
		                                     W.IntensityFactor());
		P.Text(Margin + 18.f, Cy + 50.f, Meta, P.Font("Medium", 13.f), Muted);
		PaintWorkoutBlocks(P, W, Pawn->Ftp, 0.f, Margin + 18.f, Cy + 64.f, ListW - 36.f, 34.f, bSel ? 0.95f : 0.72f);

		C.Ring(Key, Margin, Cy, ListW, CardH, 12.f);
	}
	P.Out.PopClip();

	if (WorkoutListScrollMax > 1.f)
	{
		const float TrackX = Margin + ListW + 6.f;
		const float TrackH = BodyH - 12.f;
		const float ThumbH = FMath::Max(32.f, TrackH * (BodyH / (BodyH + WorkoutListScrollMax)));
		const float ThumbY = BodyTop + 6.f + (TrackH - ThumbH) * (ScrollY / WorkoutListScrollMax);
		P.Round(TrackX, BodyTop + 6.f, 4.f, TrackH, 2.f, InkA(0.10f));
		P.Round(TrackX, ThumbY, 4.f, ThumbH, 2.f, InkA(0.36f));
	}

	// Right column: selected workout detail panel.
	C.Panel(DetailX, BodyTop, DetailW, BodyH, 16.f, 0.80f);
	if (!Workouts.IsValidIndex(SelIdx))
	{
		P.Text(DetailX + DetailW * 0.5f, BodyTop + BodyH * 0.5f, TEXT("No workouts in this category."),
		       P.Font("Medium", 18.f), Muted, EAlign::Centre);
		return;
	}
	const Veloverse::FWorkout& Sel = Workouts[SelIdx];
	const float Dx0 = DetailX + 36.f, DInner = DetailW - 72.f, DRight = Dx0 + DInner;
	const double BiasScale = 1.0 + WorkoutBiasChoice;

	// Header: category kicker, title, description.
	Label(P, Dx0, BodyTop + 38.f, UTF8_TO_TCHAR(Veloverse::WorkoutCategoryName(Sel.Category)), C.Accent);
	{
		const float EditW = C.ButtonWidth(TEXT("Edit a copy"), 14.f, false, 18.f);
		C.Button(TEXT("wk_edit"), DRight - EditW, BodyTop + 20.f, EditW, 38.f, TEXT("Edit a copy"), EButton::Outline,
		         [M, SelIdx]
		         {
			         if (M->Workouts.IsValidIndex(SelIdx))
			         {
				         const Veloverse::FWorkout From = M->Workouts[SelIdx];
				         M->OpenBuilder(&From);
			         }
		         },
		         nullptr, 14.f, false, 10.f);
		const float ExpW = C.ButtonWidth(TEXT("Export .zwo"), 14.f, false, 18.f);
		C.Button(TEXT("wk_export_zwo"), DRight - EditW - 10.f - ExpW, BodyTop + 20.f, ExpW, 38.f, TEXT("Export .zwo"),
		         EButton::Outline,
		         [M, SelIdx]
		         {
			         if (!M->Workouts.IsValidIndex(SelIdx))
			         {
				         return;
			         }
			         const Veloverse::FWorkout& Wk = M->Workouts[SelIdx];
			         const FString Dir = ARidePawn::WorkoutsFolder();
			         IFileManager::Get().MakeDirectory(*Dir, true);
			         const FString Stem = UTF8_TO_TCHAR(Veloverse::WorkoutDraft::FileStem(Wk.Name).c_str());
			         FString OutPath = Dir / Stem + TEXT(".zwo");
			         for (int32 N = 2; IFileManager::Get().FileExists(*OutPath); ++N)
			         {
				         OutPath = Dir / FString::Printf(TEXT("%s %d.zwo"), *Stem, N);
			         }
			         const std::string EscName = Veloverse::WorkoutDraft::Escape(Wk.Name);
			         const std::string EscDesc = Veloverse::WorkoutDraft::Escape(Wk.Description);
			         FString Xml = FString::Printf(
			             TEXT("<workout_file>\n  <author>Veloverse</author>\n  <name>%s</name>\n"
			                  "  <description>%s</description>\n  <sportType>bike</sportType>\n  <workout>\n"),
			             UTF8_TO_TCHAR(EscName.c_str()), UTF8_TO_TCHAR(EscDesc.c_str()));
			         for (size_t Si = 0; Si < Wk.Steps.size(); ++Si)
			         {
				         const Veloverse::FWorkoutStep& St = Wk.Steps[Si];
				         const int32 Sec = FMath::Max(1, FMath::RoundToInt(St.Seconds));
				         const FString CadAttr = St.Cadence > 0.0
				                                     ? FString::Printf(TEXT(" Cadence=\"%d\""), FMath::RoundToInt(St.Cadence))
				                                     : FString();
				         if (St.bFree)
				         {
					         Xml += FString::Printf(TEXT("    <FreeRide Duration=\"%d\"%s/>\n"), Sec, *CadAttr);
				         }
				         else if (FMath::Abs(St.Start - St.End) < 0.005)
				         {
					         Xml += FString::Printf(TEXT("    <SteadyState Duration=\"%d\" Power=\"%.3f\"%s/>\n"),
					                                Sec, St.Start, *CadAttr);
				         }
				         else if (Si == 0 && St.Start < St.End)
				         {
					         Xml += FString::Printf(TEXT("    <Warmup Duration=\"%d\" PowerLow=\"%.3f\" PowerHigh=\"%.3f\"%s/>\n"),
					                                Sec, St.Start, St.End, *CadAttr);
				         }
				         else if (Si + 1 == Wk.Steps.size() && St.Start > St.End)
				         {
					         Xml += FString::Printf(TEXT("    <Cooldown Duration=\"%d\" PowerLow=\"%.3f\" PowerHigh=\"%.3f\"%s/>\n"),
					                                Sec, St.Start, St.End, *CadAttr);
				         }
				         else
				         {
					         Xml += FString::Printf(TEXT("    <Ramp Duration=\"%d\" PowerLow=\"%.3f\" PowerHigh=\"%.3f\"%s/>\n"),
					                                Sec, St.Start, St.End, *CadAttr);
				         }
			         }
			         Xml += TEXT("  </workout>\n</workout_file>\n");
			         if (FFileHelper::SaveStringToFile(Xml, *OutPath, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM))
			         {
				         FPlatformProcess::ExploreFolder(*Dir);
				         M->SetIoStatus(FString::Printf(TEXT("Exported %s"), *FPaths::GetCleanFilename(OutPath)));
			         }
		         },
		         nullptr, 14.f, false, 10.f);
		if (!Sel.SourceFile.empty() && !IsRidingWorkout(Sel.SourceFile))
		{
			const FString DeleteLabel = TEXT("Delete workout");
			const float DeleteW = C.ButtonWidth(DeleteLabel, 14.f, false, 18.f);
			C.Button(TEXT("delete_workout"), DRight - EditW - ExpW - DeleteW - 20.f, BodyTop + 20.f,
			         DeleteW, 38.f, DeleteLabel, EButton::Outline,
			         [M, SelIdx]
			         {
				         if (M->Workouts.IsValidIndex(SelIdx))
				         {
					         M->AskDeleteWorkout(M->Workouts[SelIdx]);
				         }
			         },
			         nullptr, 14.f, false, 10.f);
		}
		if (!IoStatus.IsEmpty())
		{
			P.Text(DRight, BodyTop + 74.f, P.Fit(IoStatus, P.Font("Bold", 13.f), DInner),
			       P.Font("Bold", 13.f), C.Accent, EAlign::Right);
		}
	}
	P.Text(Dx0, BodyTop + 86.f, P.Fit(UTF8_TO_TCHAR(Sel.Name.c_str()), P.Serif(42.f), DInner), P.Serif(42.f), Ink);
	P.Wrap(Dx0, BodyTop + 118.f, DInner, 24.f, UTF8_TO_TCHAR(Sel.Description.c_str()), P.Font("Medium", 16.f), Soft, 2);

	// Large zone-coloured block profile chart + dashed FTP line + time ticks.
	const float ChartY = BodyTop + 174.f, ChartH = 220.f;
	P.Round(Dx0, ChartY, DInner, ChartH + 34.f, 12.f, InkA(0.04f));
	const float PlotX = Dx0 + 18.f, PlotW = DInner - 36.f, PlotY = ChartY + 18.f, PlotH = ChartH - 18.f;
	PaintWorkoutBlocks(P, Sel, Pawn->Ftp, WorkoutBiasChoice, PlotX, PlotY, PlotW, PlotH, 0.94f);
	// Dashed FTP line.
	double Peak = 1.25;
	for (const Veloverse::FWorkoutStep& S : Sel.Steps)
	{
		if (!S.bFree)
		{
			Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End) * BiasScale);
		}
	}
	const float FtpY = PlotY + PlotH - static_cast<float>(1.0 / Peak) * PlotH;
	P.Dashed({FVector2f(PlotX, FtpY), FVector2f(PlotX + PlotW, FtpY)}, InkA(0.42f), 1.5f, 6.f, 5.f);
	P.Text(PlotX + PlotW, FtpY - 6.f, FString::Printf(TEXT("FTP %.0f W"), Pawn->Ftp), P.Font("Bold", 12.f), Muted,
	       EAlign::Right);
	// Time ticks.
	const double TotalMin = Sel.Seconds() / 60.0;
	const int32 TickStep = TotalMin <= 35.0 ? 5 : TotalMin <= 70.0 ? 15 : 30;
	for (int32 Tm = 0; Tm <= FMath::CeilToInt(TotalMin); Tm += TickStep)
	{
		const float Tx = PlotX + PlotW * FMath::Clamp(static_cast<float>(Tm / FMath::Max(TotalMin, 1.0)), 0.f, 1.f);
		P.Text(Tx, PlotY + PlotH + 22.f, FString::Printf(TEXT("%dm"), Tm), P.Font("Medium", 12.f), Muted,
		       Tm == 0 ? EAlign::Left : (Tm >= TotalMin - 1.0 ? EAlign::Right : EAlign::Centre));
	}

	// 4-stat strip: TIME, TSS, IF, TOP TARGET.
	const float StatY = ChartY + ChartH + 66.f;
	const float StatColW = DInner / 4.f;
	const double TopW = Sel.PeakShare() * BiasScale * Pawn->Ftp;
	const double ScaledIf = Sel.IntensityFactor() * BiasScale;
	const double ScaledTss = Sel.Seconds() * ScaledIf * ScaledIf / 3600.0 * 100.0;
	Stat(P, Dx0 + StatColW * 0.f, StatY, FString::Printf(TEXT("%.0f"), Sel.Seconds() / 60.0), TEXT("min"), TEXT("Time"),
	     32.f);
	Stat(P, Dx0 + StatColW * 1.f, StatY, FString::Printf(TEXT("%.0f"), ScaledTss), TEXT(""), TEXT("TSS"), 32.f);
	Stat(P, Dx0 + StatColW * 2.f, StatY, FString::Printf(TEXT("%.2f"), ScaledIf), TEXT(""), TEXT("IF"), 32.f);
	Stat(P, Dx0 + StatColW * 3.f, StatY, TopW > 1.0 ? FString::Printf(TEXT("%.0f"), TopW) : TEXT("Free"),
	     TopW > 1.0 ? TEXT("W") : TEXT(""), TEXT("Top target"), 32.f);

	// 3 trainer mode cards: ERG, Slope, Terrain-matched.
	const float ModeY = StatY + 56.f;
	Label(P, Dx0, ModeY, TEXT("Trainer mode"));
	static const TCHAR* const ModeTitles[3] = {TEXT("ERG"), TEXT("Slope"), TEXT("Terrain-matched")};
	static const TCHAR* const ModeDesc[3] = {TEXT("The trainer holds each block's target power."),
	                                         TEXT("Flat 0% resistance; shift gears to hit each target."),
	                                         TEXT("Road gradients stay on; targets show on the HUD.")};
	const float ModeCardGap = 14.f;
	const float ModeCardW = (DInner - 2.f * ModeCardGap) / 3.f;
	const float ModeCardH = 104.f;
	for (int32 I = 0; I < 3; ++I)
	{
		const float Mx = Dx0 + I * (ModeCardW + ModeCardGap);
		const float My = ModeY + 14.f;
		const bool bOn = WorkoutModeChoice == I;
		const FString Key = FString::Printf(TEXT("wk_mode%d"), I);
		const float L = C.Lift(Key);
		P.Round(Mx, My, ModeCardW, ModeCardH, 12.f, bOn ? WithAlpha(C.Accent, 0.14f) : InkA(0.05f + 0.05f * L));
		P.Border(Mx, My, ModeCardW, ModeCardH, 12.f, bOn ? C.Accent : InkA(0.14f), bOn ? 2.f : 1.f);
		P.Text(Mx + 16.f, My + 30.f, ModeTitles[I], P.Font("Bold", 17.f), bOn ? C.Accent : Ink);
		P.Wrap(Mx + 16.f, My + 54.f, ModeCardW - 40.f, 18.f, ModeDesc[I], P.Font("Medium", 13.f), Soft, 2);
		C.Ring(Key, Mx, My, ModeCardW, ModeCardH, 12.f);
		C.Hit(Key, Mx, My, ModeCardW, ModeCardH).OnClick = [M, I] { M->WorkoutModeChoice = I; };
	}

	// Bottom action bar: Intensity stepper, Route picker pill, Start workout CTA.
	const float FootY = BodyBottom - 84.f;
	P.Rect(Dx0, FootY - 18.f, DInner, 1.f, InkA(0.08f));

	// - 100% INTENSITY + stepper
	const float StepH = 54.f;
	const float BtnW = 46.f;
	const float MidW = 108.f;
	P.Round(Dx0, FootY, BtnW + MidW + BtnW, StepH, 10.f, InkA(0.06f));
	P.Border(Dx0, FootY, BtnW + MidW + BtnW, StepH, 10.f, InkA(0.14f));
	{
		const float Lm = C.Lift(TEXT("wk_minus"));
		P.Round(Dx0, FootY, BtnW, StepH, 10.f, InkA(0.06f * Lm));
		P.Text(Dx0 + BtnW * 0.5f, Mid(FootY + StepH * 0.5f, 22.f), TEXT("−"), P.Font("Bold", 22.f), Ink, EAlign::Centre);
		C.Ring(TEXT("wk_minus"), Dx0, FootY, BtnW, StepH, 10.f);
		C.Hit(TEXT("wk_minus"), Dx0, FootY, BtnW, StepH).OnClick = [M]
		{ M->WorkoutBiasChoice = FMath::Max(-0.50f, M->WorkoutBiasChoice - 0.05f); };

		P.Text(Dx0 + BtnW + MidW * 0.5f, FootY + 26.f, FString::Printf(TEXT("%.0f%%"), BiasScale * 100.0),
		       P.Font("Bold", 18.f), Ink, EAlign::Centre);
		P.Text(Dx0 + BtnW + MidW * 0.5f, FootY + 44.f, TEXT("INTENSITY"), P.Font("Bold", 10.f, 0.12f), Muted,
		       EAlign::Centre);

		const float Px = Dx0 + BtnW + MidW;
		const float Lp = C.Lift(TEXT("wk_plus"));
		P.Round(Px, FootY, BtnW, StepH, 10.f, InkA(0.06f * Lp));
		P.Text(Px + BtnW * 0.5f, Mid(FootY + StepH * 0.5f, 22.f), TEXT("+"), P.Font("Bold", 22.f), Ink, EAlign::Centre);
		C.Ring(TEXT("wk_plus"), Px, FootY, BtnW, StepH, 10.f);
		C.Hit(TEXT("wk_plus"), Px, FootY, BtnW, StepH).OnClick = [M]
		{ M->WorkoutBiasChoice = FMath::Min(0.50f, M->WorkoutBiasChoice + 0.05f); };
	}

	// Route picker pill (cycles through available routes).
	const float RouteX = Dx0 + BtnW + MidW + BtnW + 14.f;
	const float StartW = 240.f;
	const float RouteW = FMath::Max(160.f, DRight - StartW - 14.f - RouteX);
	const FRouteSurvey* CurRoute = SurveyOf(Pawn->Track);
	const FString RouteLabel = CurRoute ? CurRoute->Title : FString(UTF8_TO_TCHAR(CurrentMap().DisplayName));
	{
		const float Lr = C.Lift(TEXT("wk_route"));
		P.Round(RouteX, FootY, RouteW, StepH, 10.f, InkA(0.06f + 0.06f * Lr));
		P.Border(RouteX, FootY, RouteW, StepH, 10.f, InkA(0.14f));
		P.Icon(Icons::Route, RouteX + 14.f, FootY + 17.f, 20.f, C.Accent);
		P.Text(RouteX + 42.f, FootY + 22.f, TEXT("ROUTE"), P.Font("Bold", 10.f, 0.12f), Muted);
		P.Text(RouteX + 42.f, FootY + 42.f, P.Fit(RouteLabel, P.Font("Bold", 15.f), RouteW - 84.f), P.Font("Bold", 15.f),
		       Ink);
		// A chevron: a click moves on to the next route (Gemini, 28 Nov: it read as a fixed label).
		P.Icon(Icons::Chevron, RouteX + RouteW - 32.f + 3.f * Lr, FootY + StepH * 0.5f - 9.f, 18.f,
		       InkA(0.45f + 0.55f * Lr));
		C.Ring(TEXT("wk_route"), RouteX, FootY, RouteW, StepH, 10.f);
		C.Hit(TEXT("wk_route"), RouteX, FootY, RouteW, StepH).OnClick = [Pawn]
		{
			if (Pawn->Routes.Num() > 1)
			{
				const int32 Next = (Pawn->RouteIndex() + 1) % Pawn->Routes.Num();
				Pawn->UseRoute(Next);
			}
		};
	}

	// Primary Start workout button.
	C.Button(TEXT("wk_start"), DRight - StartW, FootY, StartW, StepH, TEXT("Start workout"), EButton::Primary,
	         [M, Pawn, SelIdx]
	         {
		         if (M->Workouts.IsValidIndex(SelIdx))
		         {
			         Pawn->WorkoutMode = static_cast<ARidePawn::EWorkoutTrainerMode>(M->WorkoutModeChoice);
			         Pawn->bErg = (Pawn->WorkoutMode == ARidePawn::EWorkoutTrainerMode::Erg);
			         Pawn->Profile.bErg = Pawn->bErg;
			         Pawn->StartWorkout(M->Workouts[SelIdx]);
			         Pawn->WorkoutBias = M->WorkoutBiasChoice;
			         M->StartRide();
		         }
	         },
	         Icons::Arrow);
}

// ---- Finish workout summary ----------------------------------------------------------------------

void URideMenu::PaintWorkoutDone(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.78f);
	if (!Pawn)
	{
		return;
	}

	const Veloverse::FWorkoutPlayer& Player = Pawn->Workout;
	const Veloverse::FWorkout& Plan = Player.Workout();
	const Veloverse::FSummary LiveSummary = Pawn->Recorder.Summary(Pawn->Ftp);
	const double Compliance = Player.OverallCompliance() * 100.0;

	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 760.f);

	// Header: kicker, Serif title, subtitle.
	Label(P, Margin, 56.f, TEXT("Workout · Done"), C.Accent);
	const FString Title = Plan.Name.empty() ? FString(TEXT("Workout complete")) : FString(UTF8_TO_TCHAR(Plan.Name.c_str()));
	P.Text(Margin, 114.f, P.Fit(Title, P.Serif(54.f), TotalW), P.Serif(54.f), Ink);
	static const TCHAR* const ModeLabels[3] = {TEXT("ERG mode"), TEXT("Slope mode"), TEXT("Terrain-matched")};
	const int32 MIdx = FMath::Clamp(static_cast<int32>(Pawn->WorkoutMode), 0, 2);
	P.Text(Margin, 148.f,
	       FString::Printf(TEXT("%s  ·  %.0f%% on target  ·  %s"),
	                       UTF8_TO_TCHAR(Veloverse::WorkoutCategoryName(Plan.Category)), Compliance, ModeLabels[MIdx]),
	       P.Font("Medium", 17.f), Soft);

	// Two columns below header.
	const float TopY = 180.f;
	const float FootY = 964.f;
	const float BodyH = FootY - TopY - 24.f;
	const float LeftW = FMath::RoundToFloat(TotalW * 0.56f);
	const float Gap = 28.f;
	const float RightX = Margin + LeftW + Gap;
	const float RightW = TotalW - LeftW - Gap;

	// Left column: 6-stat strip + target vs actual overlay chart.
	C.Panel(Margin, TopY, LeftW, 184.f, 14.f, 0.80f);
	{
		const float Sx0 = Margin + 28.f, Sw = (LeftW - 56.f) / 3.f;
		const float R1 = TopY + 58.f, R2 = TopY + 138.f;
		const double PlannedTss = Plan.Tss();
		const int32 XpEarned = FMath::Max(100, FMath::RoundToInt(LiveSummary.Metres / 100.0 + LiveSummary.Climbed + 100.0));
		Stat(P, Sx0 + Sw * 0.f, R1, Clock(LiveSummary.Seconds > 0.0 ? LiveSummary.Seconds : Plan.Seconds(), false),
		     TEXT(""), TEXT("Time"), 30.f);
		Stat(P, Sx0 + Sw * 1.f, R1, FString::Printf(TEXT("%.0f"), LiveSummary.Tss),
		     FString::Printf(TEXT("/ %.0f"), PlannedTss), TEXT("TSS"), 30.f);
		Stat(P, Sx0 + Sw * 2.f, R1, FString::Printf(TEXT("%.0f"), LiveSummary.NormalizedWatts),
		     FString::Printf(TEXT("W · IF %.2f"), LiveSummary.Intensity), TEXT("Normalized"), 30.f);
		Stat(P, Sx0 + Sw * 0.f, R2,
		     LiveSummary.AverageHeartRate > 0.0 ? FString::Printf(TEXT("%.0f"), LiveSummary.AverageHeartRate)
		                                        : TEXT("–"),
		     LiveSummary.AverageHeartRate > 0.0 ? TEXT("bpm") : TEXT(""), TEXT("Avg heart"), 30.f);
		Stat(P, Sx0 + Sw * 1.f, R2, FString::Printf(TEXT("%.0f"), LiveSummary.Kilojoules), TEXT("kJ"), TEXT("Work"),
		     30.f);
		Stat(P, Sx0 + Sw * 2.f, R2, FString::Printf(TEXT("+%d"), XpEarned), TEXT("XP"), TEXT("Earned"), 30.f);
	}

	// Target blocks + white 10 s actual power trace overlay.
	const float ChartY = TopY + 204.f;
	const float ChartH = BodyH - 204.f;
	C.Panel(Margin, ChartY, LeftW, ChartH, 14.f, 0.80f);
	P.Text(Margin + 28.f, ChartY + 38.f, TEXT("Target vs actual power"), P.Font("Bold", 19.f), Ink);
	P.Text(Margin + LeftW - 28.f, ChartY + 36.f, TEXT("10 s average"), P.Font("Medium", 13.f), Muted, EAlign::Right);
	const float PlotX = Margin + 28.f, PlotW = LeftW - 56.f, PlotY = ChartY + 62.f, PlotH = ChartH - 102.f;
	PaintWorkoutBlocks(P, Plan, Pawn->Ftp, Pawn->WorkoutBias, PlotX, PlotY, PlotW, PlotH, 0.42f);
	// Compute shared vertical scale for FTP line & actual trace.
	double Peak = 1.25;
	const double BiasScale = 1.0 + Pawn->WorkoutBias;
	for (const Veloverse::FWorkoutStep& S : Plan.Steps)
	{
		if (!S.bFree)
		{
			Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End) * BiasScale);
		}
	}
	const float FtpY = PlotY + PlotH - static_cast<float>(1.0 / Peak) * PlotH;
	P.Dashed({FVector2f(PlotX, FtpY), FVector2f(PlotX + PlotW, FtpY)}, InkA(0.35f), 1.5f, 6.f, 5.f);
	P.Text(PlotX + PlotW, FtpY - 6.f, FString::Printf(TEXT("FTP %.0f W"), Pawn->Ftp), P.Font("Bold", 12.f), Muted,
	       EAlign::Right);
	// White actual power trace overlaid.
	const std::vector<double>& Trace = Player.ActualTrace10s();
	if (Trace.size() >= 2)
	{
		const double PeakW = Peak * FMath::Max(Pawn->Ftp, 1.f);
		TArray<FVector2f> Pts;
		Pts.Reserve(static_cast<int32>(Trace.size()));
		for (size_t I = 0; I < Trace.size(); ++I)
		{
			const float Share = static_cast<float>(I) / static_cast<float>(Trace.size() - 1);
			const float V = FMath::Clamp(static_cast<float>(Trace[I] / PeakW), 0.f, 1.f);
			Pts.Add(FVector2f(PlotX + PlotW * Share, PlotY + PlotH * (1.f - V)));
		}
		P.Lines(Pts, FLinearColor::White, 2.4f);
	}
	P.Rect(PlotX, PlotY + PlotH, PlotW, 1.f, InkA(0.18f));
	P.Text(PlotX, PlotY + PlotH + 22.f, TEXT("0m"), P.Font("Medium", 12.f), Muted);
	P.Text(PlotX + PlotW, PlotY + PlotH + 22.f, FString::Printf(TEXT("%.0fm"), Plan.Seconds() / 60.0),
	       P.Font("Medium", 12.f), Muted, EAlign::Right);

	// Right column: per-block compliance table + coaching insight / Ramp test FTP update.
	C.Panel(RightX, TopY, RightW, BodyH, 14.f, 0.80f);
	const float Rx0 = RightX + 28.f, RInner = RightW - 56.f, RRight = Rx0 + RInner;
	P.Text(Rx0, TopY + 38.f, TEXT("Block compliance"), P.Font("Bold", 19.f), Ink);
	const float ColTarget = Rx0 + RInner * 0.44f;
	const float ColYours = Rx0 + RInner * 0.62f;
	const float ColBar = Rx0 + RInner * 0.72f;
	const float BarW = RRight - ColBar - 44.f;
	const FSlateFontInfo HeadF = P.Font("Bold", 11.f, 0.10f);
	P.Text(Rx0, TopY + 68.f, TEXT("BLOCK"), HeadF, Muted);
	P.Text(ColTarget, TopY + 68.f, TEXT("TARGET"), HeadF, Muted, EAlign::Right);
	P.Text(ColYours, TopY + 68.f, TEXT("YOURS"), HeadF, Muted, EAlign::Right);
	P.Text(RRight, TopY + 68.f, TEXT("ON TARGET"), HeadF, Muted, EAlign::Right);
	P.Rect(Rx0, TopY + 78.f, RInner, 1.f, InkA(0.10f));

	const float InsightH = Plan.bRampTest ? 132.f : 86.f;
	const float TableTop = TopY + 84.f;
	const float TableBottom = TopY + BodyH - InsightH - 16.f;
	const float TableH = FMath::Max(120.f, TableBottom - TableTop);
	const float RowH = 42.f;
	const std::vector<Veloverse::FWorkoutBlockStat>& Stats = Player.BlockStats();
	const int32 NumRows = static_cast<int32>(FMath::Min(Plan.Steps.size(), Stats.size()));
	WorkoutDoneScrollMax = FMath::Max(0.f, NumRows * RowH - TableH);
	const float ScrollY = FMath::Clamp(WorkoutDoneScroll, 0.f, WorkoutDoneScrollMax);
	WorkoutDoneScroll = ScrollY;

	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f(RInner * P.S, TableH * P.S),
	                        FSlateLayoutTransform(FVector2f(Rx0 * P.S, TableTop * P.S)))));
	for (int32 I = 0; I < NumRows; ++I)
	{
		const float Ry = TableTop + I * RowH - ScrollY;
		if (Ry + RowH < TableTop || Ry > TableBottom)
		{
			continue;
		}
		const Veloverse::FWorkoutStep& S = Plan.Steps[I];
		const Veloverse::FWorkoutBlockStat& B = Stats[I];
		const float Cy = Ry + RowH * 0.5f;
		const FString BName = S.Label.empty() ? FString::Printf(TEXT("Block %d"), I + 1)
		                                      : FString(UTF8_TO_TCHAR(S.Label.c_str()));
		const double Pct = B.Compliance() * 100.0;
		const FLinearColor BarCol = Pct >= 85.0 ? Ok : Hex(0xF7D046);
		P.Text(Rx0, Mid(Cy, 15.f), P.Fit(BName, P.Font("Medium", 15.f), ColTarget - Rx0 - 64.f), P.Font("Medium", 15.f),
		       Ink);
		P.Text(ColTarget, Mid(Cy, 15.f), S.bFree ? TEXT("Free") : FString::Printf(TEXT("%.0f W"), B.TargetAvg()),
		       P.Font("Medium", 15.f), Soft, EAlign::Right);
		P.Text(ColYours, Mid(Cy, 15.f), B.Seconds > 0.5 ? FString::Printf(TEXT("%.0f W"), B.ActualAvg()) : TEXT("–"),
		       P.Font("Bold", 15.f), Ink, EAlign::Right);
		if (BarW > 24.f)
		{
			P.Round(ColBar, Cy - 4.f, BarW, 8.f, 4.f, InkA(0.10f));
			P.Round(ColBar, Cy - 4.f, FMath::Max(4.f, BarW * static_cast<float>(B.Compliance())), 8.f, 4.f, BarCol);
		}
		P.Text(RRight, Mid(Cy, 14.f), FString::Printf(TEXT("%.0f%%"), Pct), P.Font("Bold", 14.f), BarCol,
		       EAlign::Right);
		P.Rect(Rx0, Ry + RowH - 1.f, RInner, 1.f, InkA(0.06f));
	}
	P.Out.PopClip();

	// Coaching insight / Ramp test estimated FTP box.
	const float InsY = TableBottom + 10.f;
	P.Round(Rx0, InsY, RInner, InsightH - 10.f, 10.f, InkA(0.05f));
	if (Plan.bRampTest && LiveSummary.Best[1] > 1.0)
	{
		const float NewFtp = FMath::RoundToFloat(static_cast<float>(LiveSummary.Best[1] * 0.75));
		P.Text(Rx0 + 16.f, InsY + 28.f, FString::Printf(TEXT("Estimated FTP: %.0f W (75%% of best 1 min)"), NewFtp),
		       P.Font("Bold", 16.f), C.Accent);
		P.Text(Rx0 + 16.f, InsY + 52.f, FString::Printf(TEXT("Current FTP is %.0f W."), Pawn->Ftp),
		       P.Font("Medium", 14.f), Soft);
		C.Button(TEXT("wk_apply_ftp"), Rx0 + 16.f, InsY + 66.f, 220.f, 40.f,
		         FString::Printf(TEXT("Update FTP to %.0f W"), NewFtp), EButton::Primary,
		         [Pawn, NewFtp]
		         {
			         FRideProfile Pr = Pawn->Profile;
			         Pr.Ftp = NewFtp;
			         Pawn->SetProfile(Pr);
		         });
	}
	else
	{
		const FString Note =
		    Compliance >= 90.0
		        ? FString::Printf(TEXT("%.0f%% on target. Well paced across the session."), Compliance)
		    : Compliance >= 75.0
		        ? FString::Printf(TEXT("%.0f%% on target. Hold a steady cadence on the hard blocks."),
		                          Compliance)
		        : FString::Printf(TEXT("%.0f%% on target. If blocks felt too hard, lower intensity 5%% next time."),
		                          Compliance);
		P.Wrap(Rx0 + 16.f, InsY + 26.f, RInner - 32.f, 22.f, Note, P.Font("Medium", 15.f), Soft, 2);
	}

	// Footer actions: Keep riding, Review the ride, Finish.
	const float BtnH = 54.f;
	C.Button(TEXT("wk_keep"), Margin, FootY, 220.f, BtnH, TEXT("Keep riding"), EButton::Outline,
	         [M, Pawn]
	         {
		         Pawn->EndWorkout();
		         M->Controller()->Resume();
	         });
	C.Button(TEXT("wk_review"), Margin + 236.f, FootY, 240.f, BtnH, TEXT("Review the ride"), EButton::Primary,
	         [M] { M->Controller()->EndRide(); }, Icons::Stats);
	C.Button(TEXT("wk_finish"), RightEdge - 200.f, FootY, 200.f, BtnH, TEXT("Finish"), EButton::Outline,
	         [M, Pawn]
	         {
		         Pawn->EndRide();
		         M->Controller()->Restart();
	         },
	         Icons::Exit);
}

// ---- Advanced statistics -------------------------------------------------------------------------

void URideMenu::PaintStatsAdvanced(FPaintContext& C, float Margin, float RightEdge, float TotalW, float ScrollTop,
                                   float ScrollBottom, float ScrollH, float ScrollY) const
{
	const FPainter& P = C.P;
	const ARidePawn* Pawn = C.Pawn;
	const float Gap = 24.f;
	const float WeightKg = Pawn && Pawn->Profile.WeightKg > 20.f ? Pawn->Profile.WeightKg : 80.f;

	P.Out.PushClip(FSlateClippingZone(
	    P.G.ToPaintGeometry(FVector2f((TotalW + 24.f) * P.S, ScrollH * P.S),
	                        FSlateLayoutTransform(FVector2f((Margin - 8.f) * P.S, ScrollTop * P.S)))));

	float CurY = 132.f - ScrollY;
	FString HoverTip;
	FVector2f HoverAt = FVector2f::ZeroVector;

	// Top KPI strip: Pw:Hr Decoupling, Efficiency Factor, Variability Index, CTL Ramp Rate.
	{
		const bool bWrap = TotalW < 1040.f;
		const int32 Cols = bWrap ? 2 : 4;
		const float RowHt = 104.f;
		const float Ht = bWrap ? RowHt * 2.f : 112.f;
		const float Cw = TotalW / static_cast<float>(Cols);
		const float NumSz = FMath::Clamp(Cw * 0.145f, 26.f, 38.f);
		C.Panel(Margin, CurY, TotalW, Ht, 16.f);

		struct FKpi
		{
			FString Title, Val, Tip;
			FLinearColor Col;
		};
		const FLinearColor DriftCol = AdvDecouplingCount == 0        ? Muted
		                              : AdvAvgDecoupling < 5.0       ? Ok
		                              : AdvAvgDecoupling < 8.0       ? Hex(0xF7D046)
		                                                             : Heart;
		const FString DriftTip = AdvDecouplingCount == 0
		                             ? TEXT("Needs HR ride >= 10 min · compares 1st vs 2nd half NP ÷ HR")
		                             : (AdvAvgDecoupling < 5.0
		                                    ? FString::Printf(TEXT("< 5%% strong aerobic base (%d rides) · 1st vs 2nd half NP ÷ HR"), AdvDecouplingCount)
		                                : AdvAvgDecoupling < 8.0
		                                    ? FString::Printf(TEXT("Moderate drift (%d rides) · 1st vs 2nd half NP ÷ HR"), AdvDecouplingCount)
		                                    : FString::Printf(TEXT("High drift · build Z2 (%d rides) · 1st vs 2nd half NP ÷ HR"), AdvDecouplingCount));
		const FString ViTip = AdvAvgVi <= 0.0   ? TEXT("NP ÷ Avg power (1.00 = perfectly steady)")
		                      : AdvAvgVi < 1.06 ? TEXT("Steady pacing (TT / ERG) · NP ÷ Avg power")
		                      : AdvAvgVi < 1.13 ? TEXT("Rolling / variable pacing · NP ÷ Avg power")
		                                        : TEXT("Surgy / stochastic pacing · NP ÷ Avg power");
		const FLinearColor RampCol = AdvRampRate > 7.0    ? Heart
		                             : AdvRampRate >= 2.0 ? Ok
		                             : AdvRampRate < -3.0 ? Sky
		                                                  : Ink;
		const FString RampTip = AdvRampRate > 7.0    ? TEXT("High ramp · watch fatigue (weekly CTL change)")
		                        : AdvRampRate >= 2.0 ? TEXT("Productive fitness build (weekly CTL change)")
		                        : AdvRampRate < -3.0 ? TEXT("Tapering / recovering (weekly CTL change)")
		                                             : TEXT("Maintaining fitness (weekly CTL change)");

		const FKpi Kpis[4] = {
			{TEXT("Heart-rate drift (Pw:Hr)"),
			 AdvDecouplingCount > 0 ? FString::Printf(TEXT("%+.1f%%"), AdvAvgDecoupling) : TEXT("–"), DriftTip,
			 DriftCol},
			{TEXT("Efficiency factor (EF)"),
			 AdvAvgEf > 0.0 ? FString::Printf(TEXT("%.2f"), AdvAvgEf) : TEXT("–"),
			 AdvBestEf > 0.0 ? FString::Printf(TEXT("NP ÷ Avg HR · 90d best %.2f (rising = fitter)"), AdvBestEf)
			                 : TEXT("NP ÷ Avg HR (90d · rising = fitter)"),
			 Sky},
			{TEXT("Variability index (VI)"),
			 AdvAvgVi > 0.0 ? FString::Printf(TEXT("%.2f"), AdvAvgVi) : TEXT("–"), ViTip, Ink},
			{TEXT("Fitness ramp rate"), FString::Printf(TEXT("%+.1f /wk"), AdvRampRate), RampTip, RampCol},
		};
		for (int32 I = 0; I < 4; ++I)
		{
			const int32 Col = I % Cols;
			const int32 RowIdx = I / Cols;
			const float Cx = Margin + Col * Cw;
			const float Ry = CurY + RowIdx * RowHt;
			const float CellH = bWrap ? RowHt : Ht;
			if (Col > 0)
			{
				P.Rect(Cx, Ry + 1.f, 1.f, CellH - 2.f, InkA(0.08f));
			}
			if (bWrap && RowIdx == 1 && Col == 0)
			{
				P.Rect(Margin + 1.f, Ry, TotalW - 2.f, 1.f, InkA(0.08f));
			}
			const FString Key = FString::Printf(TEXT("adv_kpi%d"), I);
			C.Hit(Key, Cx, Ry, Cw, CellH);
			if (C.Lift(Key) > 0.01f)
			{
				HoverTip = Kpis[I].Tip;
				HoverAt = FVector2f(Cx + Cw * 0.5f, Ry + CellH + 8.f);
			}
			P.Text(Cx + 28.f, Ry + 40.f, P.Fit(Kpis[I].Title, P.Font("Medium", 15.f), Cw - 44.f),
			       P.Font("Medium", 15.f), Muted);
			P.Text(Cx + 28.f, Ry + 84.f, Kpis[I].Val, P.Font("Bold", NumSz), Kpis[I].Col);
		}
		CurY += Ht + Gap;
	}

	// Row 1: Pw:Hr Heart-Rate Drift chart + Efficiency Factor trend (side-by-side >= 1160, else stacked).
	const float Row1H = 372.f;
	const bool bSide = TotalW >= 1160.f;
	const float LeftW = bSide ? FMath::RoundToFloat((TotalW - Gap) * 0.50f) : TotalW;
	const float RightX = bSide ? (Margin + LeftW + Gap) : Margin;
	const float RightY = bSide ? CurY : (CurY + Row1H + Gap);
	const float RightW = bSide ? (TotalW - Gap - LeftW) : TotalW;

	// Card 1A: Aerobic Decoupling (Pw:Hr / Heart-Rate Drift).
	{
		C.Panel(Margin, CurY, LeftW, Row1H);
		P.Text(Margin + 28.f, CurY + 40.f, TEXT("Aerobic decoupling · Pw:Hr"), P.Font("Bold", 20.f), Ink);
		P.Text(Margin + LeftW - 28.f, CurY + 38.f, TEXT("Last 90 days · < 5% target"), P.Font("Medium", 13.f), Muted,
		       EAlign::Right);

		TArray<const FAdvRide*> DriftRides;
		for (const FAdvRide& Ar : AdvRides90)
		{
			if (Ar.bHasDecoupling)
			{
				DriftRides.Add(&Ar);
			}
		}
		const float Gx = Margin + 68.f, Gw = FMath::Max(LeftW - 98.f, 160.f), Gy = CurY + 76.f, Gh = 238.f;
		if (DriftRides.Num() == 0)
		{
			P.Text(Margin + LeftW * 0.5f, CurY + Row1H * 0.58f,
			       TEXT("Ride 10+ min with a heart-rate monitor to measure Pw:Hr drift."), P.Font("Medium", 15.f),
			       Muted, EAlign::Centre);
		}
		else
		{
			constexpr double Lo = -4.0, Hi = 16.0;
			auto YOf = [&](double Pct)
			{ return Gy + Gh - static_cast<float>((FMath::Clamp(Pct, Lo, Hi) - Lo) / (Hi - Lo)) * Gh; };
			for (const double Tick : {0.0, 5.0, 10.0, 15.0})
			{
				const float Ty = YOf(Tick);
				if (FMath::IsNearlyEqual(Tick, 5.0))
				{
					P.Dashed({FVector2f(Gx, Ty), FVector2f(Gx + Gw, Ty)}, WithAlpha(Ok, 0.55f), 1.5f, 6.f, 5.f);
				}
				else
				{
					P.Rect(Gx, Ty, Gw, 1.f, InkA(Tick == 0.0 ? 0.22f : 0.08f));
				}
				P.Text(Gx - 10.f, Mid(Ty, 12.f), FString::Printf(TEXT("%.0f%%"), Tick), P.Font("Medium", 12.f),
				       FMath::IsNearlyEqual(Tick, 5.0) ? Ok : Muted, EAlign::Right);
			}
			const float ZeroY = YOf(0.0);
			const int32 N = DriftRides.Num();
			const float BarW = FMath::Clamp(Gw / FMath::Max(N, 1) * 0.55f, 6.f, 26.f);
			for (int32 I = 0; I < N; ++I)
			{
				const double D = DriftRides[I]->Decoupling;
				const float Cx = N == 1 ? (Gx + Gw * 0.5f) : (Gx + Gw * I / static_cast<float>(N - 1));
				const float Vy = YOf(D);
				const FLinearColor Col = D < 5.0 ? Ok : D < 8.0 ? Hex(0xF7D046) : Heart;
				const float TopY = FMath::Min(Vy, ZeroY);
				const float Bh = FMath::Max(3.f, FMath::Abs(Vy - ZeroY));
				P.Round(Cx - BarW * 0.5f, TopY, BarW, Bh, 4.f, WithAlpha(Col, 0.85f));
			}
			const FAdvRide* Last = DriftRides.Last();
			P.Text(Gx, Gy + Gh + 26.f,
			       FString::Printf(TEXT("Latest: %+.1f%% on %s"), Last->Decoupling,
			                       Last->Route.IsEmpty() ? TEXT("Ride") : *Last->Route),
			       P.Font("Bold", 13.f), Ink);
		}
	}

	// Card 1B: Efficiency Factor (EF = NP / AvgHR) Trend.
	{
		C.Panel(RightX, RightY, RightW, Row1H);
		P.Text(RightX + 28.f, RightY + 40.f, TEXT("Efficiency factor · EF"), P.Font("Bold", 20.f), Ink);
		P.Text(RightX + RightW - 28.f, RightY + 38.f, TEXT("NP ÷ Avg HR · rising = fitter"), P.Font("Medium", 13.f),
		       Muted, EAlign::Right);

		TArray<const FAdvRide*> EfRides;
		double MinEf = 10.0, MaxEf = 0.0;
		for (const FAdvRide& Ar : AdvRides90)
		{
			if (Ar.Ef > 0.2)
			{
				EfRides.Add(&Ar);
				MinEf = FMath::Min(MinEf, Ar.Ef);
				MaxEf = FMath::Max(MaxEf, Ar.Ef);
			}
		}
		const float Gx = RightX + 68.f, Gw = FMath::Max(RightW - 98.f, 160.f), Gy = RightY + 76.f, Gh = 238.f;
		if (EfRides.Num() == 0)
		{
			P.Text(RightX + RightW * 0.5f, RightY + Row1H * 0.58f,
			       TEXT("Pair a heart-rate monitor to track Efficiency Factor."), P.Font("Medium", 15.f), Muted,
			       EAlign::Centre);
		}
		else
		{
			const double Lo = FMath::Max(0.5, FMath::FloorToDouble((MinEf - 0.15) * 5.0) / 5.0);
			const double Hi = FMath::Max(Lo + 0.6, FMath::CeilToDouble((MaxEf + 0.15) * 5.0) / 5.0);
			for (int32 G = 0; G <= 3; ++G)
			{
				const float Ty = Gy + Gh - Gh * G / 3.f;
				const double V = Lo + (Hi - Lo) * G / 3.0;
				P.Rect(Gx, Ty, Gw, 1.f, InkA(G == 0 ? 0.20f : 0.08f));
				P.Text(Gx - 10.f, Mid(Ty, 12.f), FString::Printf(TEXT("%.2f"), V), P.Font("Medium", 12.f), Muted,
				       EAlign::Right);
			}
			TArray<FVector2f> Pts;
			for (int32 I = 0; I < EfRides.Num(); ++I)
			{
				const float Fx = EfRides.Num() == 1 ? (Gx + Gw * 0.5f) : (Gx + Gw * I / static_cast<float>(EfRides.Num() - 1));
				const float Fy = Gy + Gh - static_cast<float>((EfRides[I]->Ef - Lo) / (Hi - Lo)) * Gh;
				Pts.Add(FVector2f(Fx, Fy));
			}
			if (Pts.Num() >= 2)
			{
				P.Area(Pts, Gy + Gh, WithAlpha(Sky, 0.12f));
				P.Lines(Pts, Sky, 2.5f);
			}
			for (const FVector2f& Pt : Pts)
			{
				P.Disc(Pt.X, Pt.Y, 4.5f, Sky);
			}
			P.Text(Gx, Gy + Gh + 26.f,
			       FString::Printf(TEXT("Latest: %.2f  ·  90d avg: %.2f"), EfRides.Last()->Ef, AdvAvgEf),
			       P.Font("Bold", 13.f), Ink);
		}
	}

	// Row 2: W/kg Peak Power Profile + 3-Zone Polarized/Pyramidal Distribution.
	const float Row2Y = RightY + Row1H + Gap;
	const float Row2H = 352.f;
	const float R2RightY = bSide ? Row2Y : (Row2Y + Row2H + Gap);

	// Card 2A: W/kg Power Profile & Rider Phenotype.
	{
		C.Panel(Margin, Row2Y, LeftW, Row2H);
		P.Text(Margin + 28.f, Row2Y + 40.f, TEXT("W/kg power profile"), P.Font("Bold", 20.f), Ink);
		// Infer rider phenotype from 90-day W/kg ratios vs benchmark ceilings.
		const double W5s = Curve90[1] / WeightKg;
		const double W1m = Curve90[4] / WeightKg;
		const double W5m = Curve90[6] / WeightKg;
		const double W20m = Curve90[8] / WeightKg;
		const double W1h = Curve90[10] / WeightKg;
		const double Scores[5] = {W5s / 20.0, W1m / 9.5, W5m / 6.0, W20m / 5.0, W1h / 4.5};
		const TCHAR* Phenotype = TEXT("All-Rounder");
		if (W5s > 0.0 || W20m > 0.0)
		{
			int32 BestI = 0;
			for (int32 I = 1; I < 5; ++I)
			{
				if (Scores[I] > Scores[BestI]) BestI = I;
			}
			static const TCHAR* const Types[5] = {TEXT("Sprinter"), TEXT("Puncheur"), TEXT("VO2 Specialist"),
			                                      TEXT("Climber / TT"), TEXT("Endurance")};
			Phenotype = Types[BestI];
		}
		P.Text(Margin + LeftW - 28.f, Row2Y + 38.f,
		       FString::Printf(TEXT("%.0f kg · %s"), WeightKg, Phenotype), P.Font("Bold", 14.f), C.Accent,
		       EAlign::Right);

		struct FProfRow
		{
			const TCHAR* Label;
			const TCHAR* Short;
			double Wkg, Watts, Ceiling;
		};
		const FProfRow Rows[5] = {
			{TEXT("5 s · Sprint"), TEXT("5s Sprint"), W5s, Curve90[1], 20.0},
			{TEXT("1 min · Anaerobic"), TEXT("1m"), W1m, Curve90[4], 9.5},
			{TEXT("5 min · VO2 max"), TEXT("5m"), W5m, Curve90[6], 6.0},
			{TEXT("20 min · Threshold"), TEXT("20m"), W20m, Curve90[8], 5.0},
			{TEXT("1 hr · Endurance"), TEXT("1h"), W1h, Curve90[10], 4.5},
		};

		// 5-axis radar / spider web on the left, crisp W/kg & Watt breakdown on the right.
		const bool bShowList = LeftW >= 540.f;
		const float RadarW = bShowList ? FMath::Clamp(LeftW * 0.44f, 240.f, 360.f) : LeftW;
		const FVector2f Ctr(Margin + RadarW * 0.5f + 8.f, Row2Y + 206.f);
		const float Rad = FMath::Min(104.f, RadarW * 0.34f);

		auto AxisDir = [](int32 I) -> FVector2f
		{
			// Start straight up (-90 deg) for 5s Sprint, then clockwise around the pentagon.
			const float Ang = FMath::DegreesToRadians(-90.f + I * 72.f);
			return FVector2f(FMath::Cos(Ang), FMath::Sin(Ang));
		};

		// Concentric pentagon web rings at 25 / 50 / 75 / 100%.
		for (int32 Ring = 1; Ring <= 4; ++Ring)
		{
			const float R = Rad * (Ring / 4.f);
			TArray<FVector2f> RingPts;
			RingPts.Reserve(6);
			for (int32 I = 0; I <= 5; ++I)
			{
				RingPts.Add(Ctr + AxisDir(I % 5) * R);
			}
			P.Lines(RingPts, InkA(Ring == 4 ? 0.22f : 0.09f), Ring == 4 ? 1.4f : 1.f);
		}
		// Radial spokes and vertex labels.
		for (int32 I = 0; I < 5; ++I)
		{
			const FVector2f Dir = AxisDir(I);
			P.Lines({Ctr, Ctr + Dir * Rad}, InkA(0.11f), 1.f);
			const FVector2f Lbl = Ctr + Dir * (Rad + (I == 0 ? 18.f : 22.f));
			const EAlign Al = FMath::Abs(Dir.X) < 0.25f ? EAlign::Centre : (Dir.X > 0.f ? EAlign::Left : EAlign::Right);
			const float Ly = I == 0 ? (Lbl.Y + 3.f) : (Lbl.Y + 6.f);
			P.Text(Lbl.X, Ly, Rows[I].Short, P.Font("Medium", 12.f), Muted, Al);
		}

		// Filled rider spider polygon + crisp outline + domain-colored dots.
		TArray<FVector2f> Poly;
		Poly.Reserve(5);
		bool bAnyData = false;
		for (int32 I = 0; I < 5; ++I)
		{
			if (Rows[I].Wkg > 0.0)
			{
				bAnyData = true;
			}
			const float Share = Rows[I].Wkg > 0.0
			                        ? FMath::Clamp(static_cast<float>(Rows[I].Wkg / Rows[I].Ceiling), 0.08f, 1.f)
			                        : 0.06f;
			Poly.Add(Ctr + AxisDir(I) * (Rad * Share));
		}
		if (bAnyData)
		{
			P.Polygon(Poly, WithAlpha(C.Accent, 0.24f), 1.5f);
			TArray<FVector2f> Loop = Poly;
			Loop.Add(Poly[0]);
			P.Lines(Loop, C.Accent, 2.5f);
			for (int32 I = 0; I < 5; ++I)
			{
				const FLinearColor Col = Hex(ZoneHex[FMath::Clamp(6 - I, 1, 6)]);
				P.Disc(Poly[I].X, Poly[I].Y, 5.f, Col);
			}
		}

		if (bShowList)
		{
			const float ListX = Margin + RadarW + 18.f;
			const float ListRight = Margin + LeftW - 28.f;
			for (int32 I = 0; I < 5; ++I)
			{
				const float Ry = Row2Y + 96.f + I * 48.f;
				const FLinearColor Col = Hex(ZoneHex[FMath::Clamp(6 - I, 1, 6)]);
				P.Disc(ListX + 5.f, Ry - 5.f, 4.5f, Col);
				P.Text(ListX + 18.f, Ry, Rows[I].Label, P.Font("Medium", 14.f), Ink);
				const FString ValStr = Rows[I].Watts > 0.0
				                           ? FString::Printf(TEXT("%.2f W/kg  (%.0f W)"), Rows[I].Wkg, Rows[I].Watts)
				                           : FString(TEXT("–"));
				P.Text(ListRight, Ry, ValStr, P.Font("Bold", 14.f), Rows[I].Watts > 0.0 ? Ink : Muted, EAlign::Right);
				if (I < 4)
				{
					P.Rect(ListX, Ry + 17.f, ListRight - ListX, 1.f, InkA(0.07f));
				}
			}
		}
	}

	// Card 2B: 3-Zone Physiological Training Distribution (Polarized vs Pyramidal).
	{
		C.Panel(RightX, R2RightY, RightW, Row2H);
		P.Text(RightX + 28.f, R2RightY + 40.f, TEXT("3-zone intensity distribution"), P.Font("Bold", 20.f), Ink);
		const std::array<double, 7>& Zs = PeriodZones[FMath::Clamp(Period, 0, 3)];
		const double Easy = Zs[0] + Zs[1];                 // Coggan Z1-Z2
		const double Mod = Zs[2] + Zs[3];                  // Coggan Z3-Z4
		const double Hard = Zs[4] + Zs[5] + Zs[6];         // Coggan Z5-Z7
		const double Sum = Easy + Mod + Hard;
		const double P1 = Sum > 0.0 ? Easy / Sum * 100.0 : 0.0;
		const double P2 = Sum > 0.0 ? Mod / Sum * 100.0 : 0.0;
		const double P3 = Sum > 0.0 ? Hard / Sum * 100.0 : 0.0;
		const TCHAR* Model = Sum <= 0.0             ? TEXT("No data")
		                     : (P1 >= 72.0 && P3 > P2) ? TEXT("Polarized")
		                     : (P1 >= 60.0 && P2 >= P3) ? TEXT("Pyramidal")
		                     : (P2 >= 40.0)             ? TEXT("Threshold-focused")
		                                                : TEXT("Mixed");
		P.Text(RightX + RightW - 28.f, R2RightY + 38.f, Model, P.Font("Bold", 15.f), C.Accent, EAlign::Right);

		const float Bx = RightX + 28.f, Bw = FMath::Max(RightW - 56.f, 160.f), By = R2RightY + 80.f;
		if (Sum <= 0.0)
		{
			P.Text(RightX + RightW * 0.5f, R2RightY + Row2H * 0.54f,
			       TEXT("Ride in this period to see your intensity distribution."), P.Font("Medium", 15.f), Muted,
			       EAlign::Centre);
		}
		else
		{
			// Stacked 3-zone horizontal bar.
			const float W1 = Bw * static_cast<float>(Easy / Sum);
			const float W2 = Bw * static_cast<float>(Mod / Sum);
			const float W3 = FMath::Max(0.f, Bw - W1 - W2);
			P.Round(Bx, By, Bw, 26.f, 8.f, InkA(0.08f));
			if (W1 > 1.f) P.Rect(Bx, By, W1, 26.f, Hex(ZoneHex[1]));
			if (W2 > 1.f) P.Rect(Bx + W1, By, W2, 26.f, Hex(ZoneHex[3]));
			if (W3 > 1.f) P.Rect(Bx + W1 + W2, By, W3, 26.f, Hex(ZoneHex[5]));

			struct FTriRow
			{
				const TCHAR* Name;
				const TCHAR* Desc;
				double Pct, Sec;
				FLinearColor Col;
			};
			const FTriRow Tri[3] = {
				{TEXT("Low · Aerobic (Z1–Z2)"), TEXT("Endurance base & recovery · target ~75–80%"), P1, Easy, Hex(ZoneHex[1])},
				{TEXT("Moderate · Tempo/Threshold (Z3–Z4)"), TEXT("Sweet spot & sustained climbs · target ~5–15%"), P2, Mod, Hex(ZoneHex[3])},
				{TEXT("High · VO2 & Sprint (Z5–Z7)"), TEXT("Hard intervals & surges · target ~10–20%"), P3, Hard, Hex(ZoneHex[5])},
			};
			for (int32 I = 0; I < 3; ++I)
			{
				const float Ry = R2RightY + 132.f + I * 55.f;
				P.Round(Bx, Ry - 10.f, 12.f, 12.f, 3.f, Tri[I].Col);
				P.Text(Bx + 22.f, Ry, Tri[I].Name, P.Font("Bold", 15.f), Ink);
				P.Text(Bx + 22.f, Ry + 20.f, P.Fit(Tri[I].Desc, P.Font("Medium", 13.f), Bw - 130.f),
				       P.Font("Medium", 13.f), Muted);
				P.Text(Bx + Bw, Ry, FString::Printf(TEXT("%.0f%%  ·  %s"), Tri[I].Pct, *Hours(Tri[I].Sec)),
				       P.Font("Bold", 15.f), Ink, EAlign::Right);
			}
			P.Rect(Bx, R2RightY + 296.f, Bw, 1.f, InkA(0.08f));
			P.Text(Bx, R2RightY + 322.f,
			       FString::Printf(TEXT("90-day average Intensity Factor (IF): %.2f"), AdvAvgIf),
			       P.Font("Medium", 14.f), Soft);
		}
	}

	if (!HoverTip.IsEmpty())
	{
		const FSlateFontInfo Tf = P.Font("Medium", 13.f);
		const float Tw = P.Width(HoverTip, Tf) + 24.f;
		const float Tx = FMath::Clamp(HoverAt.X - Tw * 0.5f, Margin, RightEdge - Tw);
		const float Ty = HoverAt.Y;
		P.Round(Tx, Ty, Tw, 30.f, 8.f, WithAlpha(Night, 0.94f));
		P.Text(Tx + 12.f, Mid(Ty + 15.f, 13.f), HoverTip, Tf, Ink);
	}

	const float ContentBottomUnscrolled = PaintCustomCharts(
	    C, Margin, TotalW, (R2RightY + ScrollY) + Row2H + 12.f, ScrollY, ScrollTop, ScrollBottom);
	StatsScrollMax = FMath::Max(0.f, ContentBottomUnscrolled - ScrollBottom);
	P.Out.PopClip();

	if (StatsScrollMax > 1.f)
	{
		const float TrackX = RightEdge + 10.f;
		const float TrackH = ScrollH - 16.f;
		const float TotalContentH = ScrollH + StatsScrollMax;
		const float ThumbH = FMath::Max(36.f, TrackH * (ScrollH / TotalContentH));
		const float ThumbY = ScrollTop + 8.f + (TrackH - ThumbH) * (ScrollY / StatsScrollMax);
		P.Round(TrackX, ScrollTop + 8.f, 4.f, TrackH, 2.f, InkA(0.10f));
		P.Round(TrackX, ThumbY, 4.f, ThumbH, 2.f, InkA(0.38f));
	}
}

// ---- Workout builder -----------------------------------------------------------------------------

namespace
{
// A block in a line: "10:00 · 45% to 70%", "4 x 5:00 at 100%, 3:00 at 55%".
FString BlockSummary(const Veloverse::FDraftBlock& B)
{
	using Veloverse::EDraftKind;
	switch (B.Kind)
	{
	case EDraftKind::Steady: return FString::Printf(TEXT("%s at %.0f%%"), *Clock(B.Seconds, false), B.Power * 100.0);
	case EDraftKind::Free: return FString::Printf(TEXT("%s, no target"), *Clock(B.Seconds, false));
	case EDraftKind::Intervals:
		return B.OffSeconds > 0.0
			? FString::Printf(TEXT("%d x %s at %.0f%%, %s at %.0f%%"), B.Repeats, *Clock(B.OnSeconds, false), B.Power * 100.0,
			                  *Clock(B.OffSeconds, false), B.Power2 * 100.0)
			: FString::Printf(TEXT("%d x %s at %.0f%%"), B.Repeats, *Clock(B.OnSeconds, false), B.Power * 100.0);
	default:
		return FString::Printf(TEXT("%s, %.0f%% to %.0f%%"), *Clock(B.Seconds, false), B.Power * 100.0, B.Power2 * 100.0);
	}
}

// The next value along: durations step finer when they're short.
double StepTime(double Seconds, int32 Dir, double Lo, double Hi)
{
	const double Up = Dir > 0 ? Seconds : Seconds - 1.0;
	const double Step = Up < 60.0 ? 5.0 : Up < 300.0 ? 15.0 : Up < 1800.0 ? 60.0 : 300.0;
	const double Next = Dir > 0 ? FMath::FloorToDouble(Seconds / Step) * Step + Step
	                            : FMath::CeilToDouble(Seconds / Step) * Step - Step;
	return FMath::Clamp(Next, Lo, Hi);
}

double StepShare(double Share, int32 Dir)
{
	return FMath::Clamp(FMath::RoundToDouble(Share * 20.0 + Dir) / 20.0, 0.2, 3.0);
}

FLinearColor BlockColour(const Veloverse::FDraftBlock& B, float Ftp)
{
	if (B.Kind == Veloverse::EDraftKind::Free)
	{
		return InkA(0.4f);
	}
	// Intervals by their work; a ramp by its middle, the colour most of it is drawn in (Gemini, 28 Nov:
	// a 45-75% warm-up was striped Z3 green, its top's colour, though the chart drew it grey and blue).
	const bool bRamp = B.Kind == Veloverse::EDraftKind::WarmUp || B.Kind == Veloverse::EDraftKind::CoolDown;
	const double Share = bRamp ? 0.5 * (B.Power + B.Power2)
	                           : FMath::Max(B.Power, B.Kind == Veloverse::EDraftKind::Intervals ? 0.0 : B.Power2);
	return Hex(ZoneHex[FMath::Clamp(Veloverse::PowerZone(Share * Ftp, Ftp), 0, 6)]);
}
} // namespace

void URideMenu::PaintWorkoutBuilder(FPaintContext& C) const
{
	using namespace Veloverse;
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	const ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.72f);
	PaintHeader(C, TEXT("Make a workout"));
	if (!Pawn)
	{
		return;
	}
	const float Ftp = Pawn->Ftp;
	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	const float TotalW = FMath::Max(RightEdge - Margin, 720.f);
	const FWorkout W = WorkoutDraft::Expand(TCHAR_TO_UTF8(*DraftTitle()), Draft);
	const int32 Count = static_cast<int32>(Draft.size());
	const int32 Sel = FMath::Clamp(DraftSelected, 0, FMath::Max(Count - 1, 0));

	// Top right: save, or leave with the draft kept.
	{
		const float SaveW = 220.f;
		C.Button(TEXT("wb_save"), RightEdge - SaveW, 50.f, SaveW, 48.f, TEXT("Save workout"), EButton::Primary,
		         [M] { M->SaveDraft(); }, Icons::Check, 17.f);
		const float CancelW = C.ButtonWidth(TEXT("Cancel"), 17.f, false);
		C.Button(TEXT("wb_cancel"), RightEdge - SaveW - 12.f - CancelW, 50.f, CancelW, 48.f, TEXT("Cancel"),
		         EButton::Outline, [M] { M->GoBack(); }, nullptr, 17.f);
	}

	// The name, typed in its field; left empty, the blocks suggest one.
	const float NameY = 124.f, NameH = 64.f;
	const float NameW = FMath::Min(TotalW * 0.46f, 760.f);
	{
		const bool bOn = bDraftNaming;
		const float L = C.Lift(TEXT("wb_name"));
		P.Round(Margin, NameY, NameW, NameH, 12.f, InkA(bOn ? 0.10f : 0.05f + 0.05f * L));
		P.Border(Margin, NameY, NameW, NameH, 12.f, bOn ? C.Accent : InkA(0.16f + 0.08f * L), bOn ? 2.f : 1.f);
		Label(P, Margin + 18.f, NameY + 22.f, bOn ? TEXT("Type a name, then press Enter") : TEXT("Name"),
		      bOn ? C.Accent : Muted, EAlign::Left, 11.f);
		const FSlateFontInfo F = P.Font("Bold", 21.f);
		const bool bTyped = !DraftName.IsEmpty();
		const FString Shown = bTyped ? DraftName : DraftTitle();
		const float Tw = P.Text(Margin + 18.f, NameY + 48.f, P.Fit(Shown, F, NameW - 48.f), F, bTyped ? Ink : Faint);
		if (bOn && FMath::Fmod(C.Time, 1.0) < 0.6)
		{
			P.Rect(Margin + 18.f + (bTyped ? Tw : 0.f) + 2.f, NameY + 30.f, 2.f, 24.f, C.Accent);
		}
		C.Ring(TEXT("wb_name"), Margin, NameY, NameW, NameH, 12.f);
		C.Hit(TEXT("wb_name"), Margin, NameY, NameW, NameH).OnClick = [M] { M->bDraftNaming = !M->bDraftNaming; };
	}

	// What it adds up to.
	{
		const float Sx = Margin + NameW + 48.f;
		const float Col = FMath::Max((RightEdge - Sx) / 4.f, 120.f);
		const double Top = W.PeakShare() * Ftp;
		Stat(P, Sx, NameY + 34.f, Clock(W.Seconds(), false), TEXT(""), TEXT("Time"), 32.f);
		Stat(P, Sx + Col, NameY + 34.f, FString::Printf(TEXT("%.0f"), W.Tss()), TEXT(""), TEXT("TSS"), 32.f);
		Stat(P, Sx + 2.f * Col, NameY + 34.f, FString::Printf(TEXT("%.2f"), W.IntensityFactor()), TEXT(""), TEXT("IF"),
		     32.f);
		Stat(P, Sx + 3.f * Col, NameY + 34.f, Top > 1.0 ? FString::Printf(TEXT("%.0f"), Top) : TEXT("Free"),
		     Top > 1.0 ? TEXT("W") : TEXT(""), TEXT("Top target"), 32.f);
	}

	// The profile, each block a column to click; the one being edited is outlined.
	const float ChartY = 220.f, ChartH = 210.f;
	P.Round(Margin, ChartY, TotalW, ChartH + 30.f, 14.f, InkA(0.04f));
	const float PlotX = Margin + 18.f, PlotW = TotalW - 36.f, PlotY = ChartY + 16.f, PlotH = ChartH - 16.f;
	if (!W.Steps.empty())
	{
		PaintWorkoutBlocks(P, W, Ftp, 0.f, PlotX, PlotY, PlotW, PlotH, 0.94f);
		// The FTP line, scaled as the blocks are, so a block's height reads against the rider's own
		// threshold (Gemini, 28 Nov: the builder never said what 100% was).
		double Peak = 1.25;
		for (const Veloverse::FWorkoutStep& S : W.Steps)
		{
			if (!S.bFree)
			{
				Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End));
			}
		}
		const float FtpY = PlotY + PlotH - static_cast<float>(1.0 / Peak) * PlotH;
		P.Dashed({FVector2f(PlotX, FtpY), FVector2f(PlotX + PlotW, FtpY)}, InkA(0.42f), 1.5f, 6.f, 5.f);
		P.Text(PlotX + PlotW, FtpY - 6.f, FString::Printf(TEXT("FTP %.0f W"), Ftp), P.Font("Bold", 12.f), Muted,
		       EAlign::Right);
	}
	else
	{
		P.Text(PlotX + PlotW * 0.5f, PlotY + PlotH * 0.5f, TEXT("Add a block to start."), P.Font("Medium", 18.f), Muted,
		       EAlign::Centre);
	}
	{
		const double Total = FMath::Max(W.Seconds(), 1.0);
		double At = 0.0;
		for (int32 I = 0; I < Count; ++I)
		{
			const double Len = Draft[I].Length();
			const float X0 = PlotX + PlotW * static_cast<float>(At / Total);
			const float Bw = FMath::Max(PlotW * static_cast<float>(Len / Total), 6.f);
			At += Len;
			const FString Key = FString::Printf(TEXT("wb_col%d"), I);
			const float L = C.Lift(Key);
			if (I == Sel)
			{
				P.Round(X0 - 2.f, PlotY - 6.f, Bw + 4.f, PlotH + 12.f, 6.f, WithAlpha(C.Accent, 0.10f));
				P.Border(X0 - 2.f, PlotY - 6.f, Bw + 4.f, PlotH + 12.f, 6.f, C.Accent, 2.f);
			}
			else if (L > 0.01f)
			{
				P.Round(X0, PlotY - 4.f, Bw, PlotH + 8.f, 6.f, InkA(0.06f * L));
			}
			C.Hit(Key, X0, PlotY - 6.f, Bw, PlotH + 12.f).OnClick = [M, I] { M->DraftSelected = I; };
		}
		const double TotalMin = W.Seconds() / 60.0;
		const int32 TickStep = TotalMin <= 35.0 ? 5 : TotalMin <= 70.0 ? 10 : TotalMin <= 150.0 ? 15 : 30;
		for (int32 Tm = 0; Tm <= FMath::FloorToInt(TotalMin); Tm += TickStep)
		{
			const float Tx = PlotX + PlotW * static_cast<float>(Tm / FMath::Max(TotalMin, 1.0));
			P.Text(Tx, PlotY + PlotH + 22.f, FString::Printf(TEXT("%dm"), Tm), P.Font("Medium", 12.f), Muted,
			       Tm == 0 ? EAlign::Left : EAlign::Centre);
		}
	}

	// Left: the blocks in order, and the ones to add.
	const float BodyTop = ChartY + ChartH + 58.f, BodyBottom = 1036.f;
	const float ListW = FMath::Clamp(TotalW * 0.36f, 380.f, 620.f);
	const float AddH = 2.f * 44.f + 10.f + 34.f;
	const float RowsBottom = BodyBottom - AddH - 18.f;
	const float RowGap = 8.f;
	const float RowH = Count > 0 ? FMath::Min(64.f, (RowsBottom - BodyTop - RowGap * (Count - 1)) / Count) : 64.f;
	for (int32 I = 0; I < Count; ++I)
	{
		const FDraftBlock& B = Draft[I];
		const float Ry = BodyTop + I * (RowH + RowGap);
		const FString Key = FString::Printf(TEXT("wb_row%d"), I);
		const bool bSel = I == Sel;
		const float L = C.Lift(Key);
		P.Round(Margin, Ry, ListW, RowH, 10.f, bSel ? WithAlpha(Night, 0.9f) : WithAlpha(Night, 0.55f + 0.15f * L));
		P.Border(Margin, Ry, ListW, RowH, 10.f, bSel ? C.Accent : InkA(0.10f + 0.10f * L), bSel ? 2.f : 1.f);
		P.Round(Margin + 14.f, Ry + RowH * 0.5f - 14.f, 6.f, 28.f, 3.f, BlockColour(B, Ftp));
		const bool bTall = RowH >= 52.f;
		P.Text(Margin + 34.f, bTall ? Ry + RowH * 0.5f - 3.f : Mid(Ry + RowH * 0.5f, 16.f),
		       UTF8_TO_TCHAR(WorkoutDraft::KindName(B.Kind)), P.Font("Bold", 16.f), Ink);
		const FString Sum = BlockSummary(B);
		if (bTall)
		{
			P.Text(Margin + 34.f, Ry + RowH * 0.5f + 17.f, P.Fit(Sum, P.Font("Medium", 13.f), ListW - 140.f),
			       P.Font("Medium", 13.f), Muted);
		}
		else
		{
			P.Text(Margin + 150.f, Mid(Ry + RowH * 0.5f, 13.f), P.Fit(Sum, P.Font("Medium", 13.f), ListW - 250.f),
			       P.Font("Medium", 13.f), Muted);
		}
		P.Text(Margin + ListW - 18.f, Mid(Ry + RowH * 0.5f, 14.f), Clock(B.Length(), false), P.Font("Bold", 14.f), Soft,
		       EAlign::Right);
		C.Ring(Key, Margin, Ry, ListW, RowH, 10.f);
		C.Hit(Key, Margin, Ry, ListW, RowH).OnClick = [M, I] { M->DraftSelected = I; };
	}
	{
		const float Ay = BodyBottom - AddH;
		Label(P, Margin, Ay + 14.f, TEXT("Add after this block"));
		static const EDraftKind Kinds[6] = {EDraftKind::WarmUp, EDraftKind::Steady, EDraftKind::Intervals,
		                                    EDraftKind::Ramp,   EDraftKind::Free,   EDraftKind::CoolDown};
		const float Gap = 10.f, Pw = (ListW - 2.f * Gap) / 3.f;
		for (int32 K = 0; K < 6; ++K)
		{
			const float Px = Margin + (K % 3) * (Pw + Gap), Py = Ay + 34.f + (K / 3) * (44.f + Gap);
			const FString Key = FString::Printf(TEXT("wb_add%d"), K);
			const EDraftKind Kind = Kinds[K];
			const bool bFull = Count >= 12;
			C.Button(Key, Px, Py, Pw, 44.f, FString(TEXT("+ ")) + UTF8_TO_TCHAR(WorkoutDraft::KindName(Kind)),
			         EButton::Outline,
			         [M, Kind, Sel, bFull]
			         {
				         if (bFull)
				         {
					         return;
				         }
				         const int32 At = M->Draft.empty() ? 0 : Sel + 1;
				         M->Draft.insert(M->Draft.begin() + At, WorkoutDraft::Make(Kind));
				         M->DraftSelected = At;
			         },
			         nullptr, 15.f, false, 10.f);
		}
	}

	// Right: the block being edited.
	const float Ex = Margin + ListW + 36.f, Ew = RightEdge - Ex;
	C.Panel(Ex, BodyTop, Ew, BodyBottom - BodyTop, 16.f, 0.80f);
	if (Count == 0)
	{
		P.Text(Ex + Ew * 0.5f, (BodyTop + BodyBottom) * 0.5f, TEXT("Add a warm-up, intervals and a cool-down."),
		       P.Font("Medium", 17.f), Muted, EAlign::Centre);
		return;
	}
	const FDraftBlock& B = Draft[Sel];
	const float X0 = Ex + 32.f, Inner = Ew - 64.f;
	Label(P, X0, BodyTop + 34.f, FString::Printf(TEXT("Block %d of %d"), Sel + 1, Count), C.Accent);
	P.Text(X0, BodyTop + 76.f, UTF8_TO_TCHAR(WorkoutDraft::KindName(B.Kind)), P.Serif(34.f), Ink);

	// The kind, changed in place: the block keeps its length.
	{
		static const EDraftKind Kinds[6] = {EDraftKind::WarmUp, EDraftKind::Steady, EDraftKind::Intervals,
		                                    EDraftKind::Ramp,   EDraftKind::Free,   EDraftKind::CoolDown};
		float Kx = X0;
		const float Ky = BodyTop + 100.f;
		for (int32 K = 0; K < 6; ++K)
		{
			const EDraftKind Kind = Kinds[K];
			const FString Name = UTF8_TO_TCHAR(WorkoutDraft::KindName(Kind));
			const float Kw = P.Width(Name, P.Font("Bold", 14.f)) + 28.f;
			const bool bOn = B.Kind == Kind;
			const FString Key = FString::Printf(TEXT("wb_kind%d"), K);
			const float L = C.Lift(Key);
			P.Round(Kx, Ky, Kw, 36.f, 18.f, bOn ? C.Accent : InkA(0.07f + 0.06f * L));
			P.Text(Kx + Kw * 0.5f, Mid(Ky + 18.f, 14.f), Name, P.Font("Bold", 14.f), bOn ? C.OnAccent : Ink,
			       EAlign::Centre);
			C.Ring(Key, Kx, Ky, Kw, 36.f, 18.f);
			C.Hit(Key, Kx, Ky, Kw, 36.f).OnClick = [M, Sel, Kind]
			{
				FDraftBlock& Now = M->Draft[Sel];
				if (Now.Kind == Kind)
				{
					return;
				}
				FDraftBlock Next = WorkoutDraft::Make(Kind);
				if (Kind != EDraftKind::Intervals && Now.Kind != EDraftKind::Intervals)
				{
					Next.Seconds = Now.Seconds;
				}
				Now = Next;
			};
			Kx += Kw + 8.f;
		}
	}

	// Its values, each a stepper: click - and +, or focus it and press left and right.
	struct FRow
	{
		const TCHAR* Name;
		FString Value;
		FString Note;
		TFunction<void(FDraftBlock&, int32)> Step;
	};
	TArray<FRow> Rows;
	auto TimeRow = [&](const TCHAR* Name, double FDraftBlock::*Field, double Lo, double Hi)
	{
		Rows.Add({Name, Clock(B.*Field, false), FString(),
		          [Field, Lo, Hi](FDraftBlock& D, int32 Dir) { D.*Field = StepTime(D.*Field, Dir, Lo, Hi); }});
	};
	auto ShareRow = [&](const TCHAR* Name, double FDraftBlock::*Field)
	{
		Rows.Add({Name, FString::Printf(TEXT("%.0f%%"), B.*Field * 100.0), Watts(B.*Field * Ftp),
		          [Field](FDraftBlock& D, int32 Dir) { D.*Field = StepShare(D.*Field, Dir); }});
	};
	switch (B.Kind)
	{
	case EDraftKind::Steady:
		TimeRow(TEXT("Duration"), &FDraftBlock::Seconds, 30.0, 4.0 * 3600.0);
		ShareRow(TEXT("Power"), &FDraftBlock::Power);
		break;
	case EDraftKind::Free: TimeRow(TEXT("Duration"), &FDraftBlock::Seconds, 30.0, 4.0 * 3600.0); break;
	case EDraftKind::Intervals:
		Rows.Add({TEXT("Repeats"), FString::Printf(TEXT("%d"), B.Repeats), FString(),
		          [](FDraftBlock& D, int32 Dir) { D.Repeats = FMath::Clamp(D.Repeats + Dir, 1, 30); }});
		TimeRow(TEXT("On for"), &FDraftBlock::OnSeconds, 5.0, 3600.0);
		ShareRow(TEXT("On at"), &FDraftBlock::Power);
		TimeRow(TEXT("Rest for"), &FDraftBlock::OffSeconds, 0.0, 3600.0);
		ShareRow(TEXT("Rest at"), &FDraftBlock::Power2);
		break;
	default:
		TimeRow(TEXT("Duration"), &FDraftBlock::Seconds, 30.0, 4.0 * 3600.0);
		ShareRow(TEXT("From"), &FDraftBlock::Power);
		ShareRow(TEXT("To"), &FDraftBlock::Power2);
		break;
	}
	const float RowsY = BodyTop + 162.f, StepRowH = 62.f;
	const float BoxW = 260.f, BtnW = 54.f, BoxH = 50.f;
	const float BoxX = X0 + FMath::Min(Inner * 0.34f, 220.f);
	for (int32 R = 0; R < Rows.Num(); ++R)
	{
		const FRow& Row = Rows[R];
		const float Ry = RowsY + R * StepRowH;
		P.Text(X0, Mid(Ry + BoxH * 0.5f, 16.f), Row.Name, P.Font("Medium", 16.f), Soft);
		P.Round(BoxX, Ry, BoxW, BoxH, 10.f, InkA(0.06f));
		P.Border(BoxX, Ry, BoxW, BoxH, 10.f, InkA(0.14f));
		const FString Key = FString::Printf(TEXT("wb_val%d"), R);
		const TFunction<void(FDraftBlock&, int32)> Step = Row.Step;
		auto Do = [M, Sel, Step](int32 Dir)
		{
			if (M->Draft.size() > static_cast<size_t>(Sel))
			{
				Step(M->Draft[Sel], Dir);
			}
		};
		for (int32 Side = 0; Side < 2; ++Side)
		{
			const float Bx = Side == 0 ? BoxX : BoxX + BoxW - BtnW;
			const FString BKey = Key + (Side == 0 ? TEXT("_m") : TEXT("_p"));
			const float Lb = C.Lift(BKey);
			P.Round(Bx, Ry, BtnW, BoxH, 10.f, InkA(0.07f * Lb));
			P.Text(Bx + BtnW * 0.5f, Mid(Ry + BoxH * 0.5f, 22.f), Side == 0 ? TEXT("−") : TEXT("+"), P.Font("Bold", 22.f),
			       Ink, EAlign::Centre);
			const int32 Dir = Side == 0 ? -1 : 1;
			C.Hit(BKey, Bx, Ry, BtnW, BoxH).OnClick = [Do, Dir] { Do(Dir); };
		}
		// The value itself takes the keys: left and right step it.
		FHit& H = C.Hit(Key, BoxX + BtnW, Ry, BoxW - 2.f * BtnW, BoxH);
		H.OnLeft = [Do] { Do(-1); };
		H.OnRight = [Do] { Do(1); };
		H.OnClick = [Do] { Do(1); };
		C.Ring(Key, BoxX, Ry, BoxW, BoxH, 10.f);
		P.Text(BoxX + BoxW * 0.5f, Mid(Ry + BoxH * 0.5f, 20.f), Row.Value, P.Font("Bold", 20.f), Ink, EAlign::Centre);
		if (!Row.Note.IsEmpty())
		{
			P.Text(BoxX + BoxW + 18.f, Mid(Ry + BoxH * 0.5f, 15.f), Row.Note, P.Font("Medium", 15.f), Muted);
		}
	}

	// Where it sits: earlier, later, a copy, or gone.
	{
		const float Fy = BodyBottom - 32.f - 48.f;
		P.Rect(X0, Fy - 20.f, Inner, 1.f, InkA(0.08f));
		float Bx = X0;
		auto Act = [&](const TCHAR* Key, const TCHAR* Text, bool bEnabled, TFunction<void()> Fn)
		{
			const float Bw = C.ButtonWidth(Text, 15.f, false, 20.f);
			if (bEnabled)
			{
				C.Button(Key, Bx, Fy, Bw, 48.f, Text, EButton::Outline, MoveTemp(Fn), nullptr, 15.f, false, 10.f);
			}
			else
			{
				// Disabled, it keeps a dim outline so it reads as the same kind of button (Gemini, h9za).
				P.Round(Bx, Fy, Bw, 48.f, 10.f, InkA(0.03f));
				P.Border(Bx, Fy, Bw, 48.f, 10.f, InkA(0.14f));
				P.Text(Bx + Bw * 0.5f, Mid(Fy + 24.f, 15.f), Text, P.Font("Medium", 15.f), InkA(0.3f), EAlign::Centre);
			}
			Bx += Bw + 10.f;
		};
		Act(TEXT("wb_earlier"), TEXT("Move earlier"), Sel > 0, [M, Sel]
		    {
			    std::swap(M->Draft[Sel], M->Draft[Sel - 1]);
			    M->DraftSelected = Sel - 1;
		    });
		Act(TEXT("wb_later"), TEXT("Move later"), Sel + 1 < Count, [M, Sel]
		    {
			    std::swap(M->Draft[Sel], M->Draft[Sel + 1]);
			    M->DraftSelected = Sel + 1;
		    });
		Act(TEXT("wb_copy"), TEXT("Duplicate"), Count < 12, [M, Sel]
		    {
			    M->Draft.insert(M->Draft.begin() + Sel + 1, M->Draft[Sel]);
			    M->DraftSelected = Sel + 1;
		    });
		// Remove in the warning red, so it isn't taken for Cancel (Gemini, 28 Nov).
		const float RemoveW = C.ButtonWidth(TEXT("Remove"), 15.f, false, 20.f);
		const float Rx = X0 + Inner - RemoveW;
		const float Lr = C.Lift(TEXT("wb_remove"));
		const FLinearColor Danger = Hex(0xF0503C);
		P.Round(Rx, Fy, RemoveW, 48.f, 10.f, WithAlpha(Danger, 0.06f + 0.12f * Lr));
		P.Border(Rx, Fy, RemoveW, 48.f, 10.f, WithAlpha(Danger, 0.45f + 0.4f * Lr));
		P.Text(Rx + RemoveW * 0.5f, Mid(Fy + 24.f, 15.f), TEXT("Remove"), P.Font("Bold", 15.f), Danger, EAlign::Centre);
		C.Ring(TEXT("wb_remove"), Rx, Fy, RemoveW, 48.f, 10.f);
		C.Hit(TEXT("wb_remove"), Rx, Fy, RemoveW, 48.f).OnClick = [M, Sel]
		{
			M->Draft.erase(M->Draft.begin() + Sel);
			M->DraftSelected = FMath::Max(0, Sel - 1);
		};
	}
}

// ---- The route builder ---------------------------------------------------------------------------

// The rider's own route: junctions picked on the map in order, the way through them planned over
// real turns only, and its distance, climb and profile shown as it grows.
void URideMenu::PaintRouteBuilder(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	ARidePawn* Pawn = C.Pawn;
	Shade(P, C.W, 0.72f);
	PaintHeader(C, TEXT("Make a route"));
	const URideTrack* Net = Pawn ? Pawn->RoadGraphTrack() : nullptr;
	if (!Net)
	{
		return;
	}
	const FRoutePreview& R = RoutePreview;
	const float Margin = FMath::Clamp(C.W * 0.033f, 32.f, 64.f);
	const float RightEdge = C.W - Margin;
	auto NameOf = [Pawn](const FString& Id)
	{
		const Veloverse::FNetNode* N = Pawn->RoadNetwork().Node(TCHAR_TO_UTF8(*Id));
		return N ? FString(UTF8_TO_TCHAR(N->Name.c_str())) : Id;
	};

	// Top right: save & ride, save, or leave with the stops kept.
	{
		const bool bCan = R.bOk;
		const float RideW = 196.f;
		const float SaveW = 148.f;
		if (bCan)
		{
			C.Button(TEXT("rb_save_ride"), RightEdge - RideW, 50.f, RideW, 48.f, TEXT("Save & ride"), EButton::Primary,
			         [M] { M->SaveRouteDraft(true); }, Icons::Arrow, 17.f);
			C.Button(TEXT("rb_save"), RightEdge - RideW - 12.f - SaveW, 50.f, SaveW, 48.f, TEXT("Save"),
			         EButton::Outline, [M] { M->SaveRouteDraft(false); }, Icons::Check, 17.f);
		}
		else
		{
			// Nothing to save yet: plates with no hit, dimmed as the workout builder's are.
			// The primary stays a dim amber and the secondary a dim outline, so the pair keeps its order
			// (Gemini, h9za: both read as the same flat grey box).
			auto Dim = [&](float Bx, float Bw, const TCHAR* Text, bool bPrimary)
			{
				P.Round(Bx, 50.f, Bw, 48.f, 12.f, bPrimary ? WithAlpha(C.Accent, 0.22f) : InkA(0.03f));
				P.Border(Bx, 50.f, Bw, 48.f, 12.f, bPrimary ? WithAlpha(C.Accent, 0.35f) : InkA(0.14f));
				P.Text(Bx + Bw * 0.5f, Mid(74.f, 17.f), Text, P.Font(bPrimary ? "Bold" : "Medium", 17.f),
				       InkA(bPrimary ? 0.45f : 0.3f), EAlign::Centre);
			};
			Dim(RightEdge - RideW, RideW, TEXT("Save & ride"), true);
			Dim(RightEdge - RideW - 12.f - SaveW, SaveW, TEXT("Save"), false);
		}
		const float CancelW = C.ButtonWidth(TEXT("Cancel"), 17.f, false);
		C.Button(TEXT("rb_cancel"), RightEdge - RideW - 12.f - SaveW - 12.f - CancelW, 50.f, CancelW, 48.f,
		         TEXT("Cancel"), EButton::Outline, [M] { M->GoBack(); }, nullptr, 17.f);
	}

	// Left: the map, every road faint, the route over it, and a pin at each junction.
	const float MapX = Margin, MapY = 124.f;
	const float MapMaxH = 1036.f - MapY;
	const float MapMaxW = FMath::Clamp((RightEdge - Margin) * 0.52f, 480.f, 980.f);
	const float K = FMath::Min(MapMaxW / FMath::Max(MapWidth, 1.f), MapMaxH / FMath::Max(MapHeight, 1.f));
	const float Mw = MapTexture ? MapWidth * K : MapMaxW;
	const float Mh = MapTexture ? MapHeight * K : MapMaxH;
	auto Px = [&](const FVector2f& Pt) { return FVector2f(MapX + Pt.X * K, MapY + Pt.Y * K); };
	auto ToPx = [&](const TArray<FVector2f>& Points)
	{
		TArray<FVector2f> Out;
		Out.Reserve(Points.Num());
		for (const FVector2f& Pt : Points)
		{
			Out.Add(Px(Pt));
		}
		return Out;
	};
	if (MapTexture)
	{
		MapBrush.OutlineSettings = FSlateBrushOutlineSettings(16.f * P.S);
		MapBrush.OutlineSettings.RoundingType = ESlateBrushRoundingType::FixedRadius;
		P.Image(MapX, MapY, Mw, Mh, &MapBrush);
		P.Border(MapX, MapY, Mw, Mh, 16.f, InkA(0.14f));
	}
	else
	{
		C.Panel(MapX, MapY, Mw, Mh);
	}
	if (Net->NetNodes.IsEmpty())
	{
		P.Text(MapX + Mw * 0.5f, MapY + Mh * 0.5f, TEXT("This world has no roads for routes yet."),
		       P.Font("Medium", 18.f), Muted, EAlign::Centre);
		return;
	}
	for (const TArray<FVector2f>& Road : NetMap)
	{
		const TArray<FVector2f> Line = ToPx(Road);
		P.Lines(Line, WithAlpha(Night, 0.55f), 5.f);
		P.Lines(Line, InkA(0.42f), 2.f);
	}
	if (R.bOk && R.Map.Num() > 1)
	{
		const TArray<FVector2f> Road = ToPx(R.Map);
		P.Lines(Road, WithAlpha(Night, 0.85f), 7.5f);
		int32 Island = 0;
		TArray<FVector2f> Run;
		for (int32 I = 0; I < Road.Num(); ++I)
		{
			const float Share = static_cast<float>(I) / (Road.Num() - 1);
			Run.Add(Road[I]);
			if (Island + 1 < R.Islands.Num() && R.Islands[Island + 1].Key <= Share)
			{
				P.Lines(Run, IslandColour(R.Islands[Island].Value, CurrentMap()), 4.f);
				Run = {Road[I]};
				++Island;
			}
		}
		P.Lines(Run, R.Islands.IsValidIndex(Island) ? IslandColour(R.Islands[Island].Value, CurrentMap()) : C.Accent, 4.f);
		// Which way round: direction chevrons spaced along the route so loop direction is clear.
		for (const float Share : {0.15f, 0.40f, 0.65f, 0.85f})
		{
			const int32 To = FMath::Clamp(FMath::RoundToInt(Share * (Road.Num() - 1)), 2, Road.Num() - 1);
			const FVector2f Along = (Road[To] - Road[To - 1]).GetSafeNormal();
			if (!Along.IsNearlyZero())
			{
				const FVector2f Side(-Along.Y, Along.X), Tip = Road[To] + Along * 5.f;
				const TArray<FVector2f> Head = {Tip - Along * 10.f + Side * 7.f, Tip,
				                                Tip - Along * 10.f - Side * 7.f};
				P.Lines(Head, WithAlpha(Night, 0.85f), 5.5f);
				P.Lines(Head, Ink, 2.4f);
			}
		}
	}
	// The island names, shadowed so they read on snow and forest alike, and lifted clear of any pin
	// they would sit on (Gemini, 28 Nov: a dot over "HARBOUR", Vael and Greenwood faint).
	for (const TPair<FString, FVector2f>& L : MapLabels)
	{
		FVector2f At(MapX + L.Value.X * K, MapY + L.Value.Y * K);
		const FString LabelText = IslandLabel(L.Key, CurrentMap());
		const FString Text = LabelText.ToUpper();
		const FSlateFontInfo F = P.Font("Bold", 13.f, 0.18f);
		const float Half = P.Width(Text, F) * 0.5f + 6.f;
		for (const FRideNetNode& N : Net->NetNodes)
		{
			const FVector2f Pin = Px(OnMap(N.Position));
			if (N.bNamed && FMath::Abs(Pin.X - At.X) < Half + 12.f && FMath::Abs(Pin.Y - (At.Y + 8.f)) < 22.f)
			{
				At.Y = Pin.Y - 34.f;
			}
		}
		MapLabel(P, At.X, At.Y, LabelText);
	}
	// A scale, as on the routes page.
	{
		float Units = 5.f; // km or miles
		const float PerUnit = U::bImperial ? static_cast<float>(U::MetresPerMile) * 100.f : 100000.f;
		float Bar = Units * PerUnit * MapScale * K;
		if (Bar > 260.f)
		{
			Units = 1.f;
			Bar /= 5.f;
		}
		if (Bar > 4.f)
		{
			const float Bx = MapX + 24.f, By = MapY + Mh - 28.f;
			const TArray<FVector2f> Tick = {FVector2f(Bx, By - 6.f), FVector2f(Bx, By), FVector2f(Bx + Bar, By),
			                                FVector2f(Bx + Bar, By - 6.f)};
			P.Lines(Tick, WithAlpha(Night, 0.8f), 4.f);
			P.Lines(Tick, Ink, 1.6f);
			const FString Text = U::Number(Units, 0) + TEXT(" ") + U::LongUnit();
			P.Text(Bx + Bar + 11.f, Mid(By - 3.f, 13.f) + 1.f, Text, P.Font("Bold", 13.f), WithAlpha(Night, 0.8f));
			P.Text(Bx + Bar + 10.f, Mid(By - 3.f, 13.f), Text, P.Font("Bold", 13.f), Ink);
		}
	}
	// The pins: a junction to add; the last stop again takes it off. Stops show their number.
	const FString LastStop = RouteStops.IsEmpty() ? FString() : RouteStops.Last();
	FString HotId, HotName;
	FVector2f HotAt = FVector2f::ZeroVector;
	for (int32 I = 0; I < Net->NetNodes.Num(); ++I)
	{
		const FRideNetNode& N = Net->NetNodes[I];
		if (!N.bNamed)
		{
			continue;
		}
		const FVector2f At = Px(OnMap(N.Position));
		const FString Key = FString::Printf(TEXT("rb_pin%d"), I);
		const float L = C.Lift(Key);
		const int32 First = RouteStops.IndexOfByKey(N.Id);
		const bool bStop = First != INDEX_NONE;
		const bool bStuck = R.Stuck != INDEX_NONE && RouteStops.IsValidIndex(R.Stuck) && RouteStops[R.Stuck] == N.Id;
		const float Rad = (bStop ? 13.f : 8.f) + 3.f * L;
		P.Disc(At.X, At.Y, Rad + 3.f, WithAlpha(Night, 0.85f));
		P.Disc(At.X, At.Y, Rad, bStuck ? Hex(0xF0503C) : bStop ? C.Accent : Ink);
		if (bStop)
		{
			P.Text(At.X, Mid(At.Y, 13.f), FString::FromInt(First + 1), P.Font("Bold", 13.f), C.OnAccent, EAlign::Centre);
		}
		if (L > 0.01f)
		{
			HotId = N.Id;
			HotName = N.Name;
			HotAt = At;
		}
		C.Ring(Key, At.X - 18.f, At.Y - 18.f, 36.f, 36.f, 18.f);
		const FString Id = N.Id;
		C.Hit(Key, At.X - 18.f, At.Y - 18.f, 36.f, 36.f).OnClick = [M, Id, LastStop]
		{
			if (Id == LastStop)
			{
				M->RouteStops.Pop();
			}
			else if (M->RouteStops.Num() > 1 && Id == M->RouteStops[0])
			{
				M->bRouteLoop = true; // back to the start closes it, as on any route map
			}
			else if (M->RouteStops.Num() < 12)
			{
				M->RouteStops.Add(Id);
			}
			M->PlanDraftRoute();
		};
	}
	// Cached hover ghost preview: dashed leg + delta distance/climb when hovering a candidate pin.
	if (HotId != HoverPinId)
	{
		HoverPinId = HotId;
		bHoverValid = false;
		HoverMap.Reset();
		HoverDeltaKm = 0.f;
		HoverDeltaClimb = 0.f;
		if (!HotId.IsEmpty() && RouteStops.Num() >= 1 && RouteStops.Num() < 12 && HotId != LastStop)
		{
			const bool bClosing = RouteStops.Num() > 1 && HotId == RouteStops[0];
			TArray<FString> Cand = RouteStops;
			if (!bClosing)
			{
				Cand.Add(HotId);
			}
			const bool bCandLoop = bClosing ? true : bRouteLoop;
			if (const std::optional<Veloverse::FRouteLine> Line = Pawn->PlanRoute(Cand, bCandLoop))
			{
				if (Line->Points.size() >= 2)
				{
					bHoverValid = true;
					const float NewKm = static_cast<float>(Line->Metres / 1000.0);
					const float NewClimb = static_cast<float>(Line->Climb);
					HoverDeltaKm = R.bOk ? FMath::Max(0.f, NewKm - R.Km) : NewKm;
					HoverDeltaClimb = R.bOk ? FMath::Max(0.f, NewClimb - R.Climb) : NewClimb;
					const int32 Np = static_cast<int32>(Line->Points.size());
					for (int32 I = 0; I < Np; I += 30)
					{
						const Veloverse::FPoint3& Pt = Line->Points[I];
						HoverMap.Add(OnMap(FVector(Pt.X * 100.0, Pt.Y * 100.0, 0.0)));
					}
					const Veloverse::FPoint3& Last = Line->Points.back();
					HoverMap.Add(OnMap(FVector(Last.X * 100.0, Last.Y * 100.0, 0.0)));
				}
			}
		}
	}
	if (bHoverValid && HoverMap.Num() >= 2)
	{
		TArray<FVector2f> Ghost;
		Ghost.Reserve(HoverMap.Num());
		for (const FVector2f& Pt : HoverMap)
		{
			Ghost.Add(Px(Pt));
		}
		P.Dashed(Ghost, WithAlpha(C.Accent, 0.72f), 2.8f, 8.f, 6.f);
	}
	// The hovered pin's name (plus +km / +m preview when adding a stop), in a tag beside it.
	if (!HotName.IsEmpty())
	{
		FString Text = HotName.ToUpper();
		if (bHoverValid && HoverDeltaKm > 0.05f)
		{
			Text += FString::Printf(TEXT(" · +%s · +%s"), *U::Distance(HoverDeltaKm * 1000.0, 1),
			                        *U::Rise(HoverDeltaClimb));
		}
		const FSlateFontInfo F = P.Font("Bold", 13.f, 0.14f);
		const float Tw = P.Width(Text, F);
		const bool bLeft = HotAt.X + 24.f + Tw > MapX + Mw - 12.f;
		const float Lx = bLeft ? HotAt.X - 24.f - Tw : HotAt.X + 24.f;
		P.Round(Lx - 8.f, HotAt.Y - 13.f, Tw + 16.f, 26.f, 6.f, WithAlpha(Night, 0.88f));
		P.Text(Lx, Mid(HotAt.Y, 13.f), Text, F, Ink);
	}

	// Right: the name, the way round, what it adds up to, the stops and the climb.
	const float Ex = MapX + Mw + 40.f, Ew = FMath::Max(RightEdge - Ex, 360.f);
	float Y = MapY;
	{
		const float NameH = 64.f;
		const bool bOn = bRouteNaming;
		const float L = C.Lift(TEXT("rb_name"));
		P.Round(Ex, Y, Ew, NameH, 12.f, InkA(bOn ? 0.10f : 0.05f + 0.05f * L));
		P.Border(Ex, Y, Ew, NameH, 12.f, bOn ? C.Accent : InkA(0.16f + 0.08f * L), bOn ? 2.f : 1.f);
		Label(P, Ex + 18.f, Y + 22.f, bOn ? TEXT("Type a name, then press Enter") : TEXT("Name"), bOn ? C.Accent : Muted,
		      EAlign::Left, 11.f);
		const FSlateFontInfo F = P.Font("Bold", 21.f);
		const bool bTyped = !RouteName.IsEmpty();
		const FString Shown = bTyped ? RouteName : RouteTitle();
		const float Tw = P.Text(Ex + 18.f, Y + 48.f, P.Fit(Shown, F, Ew - 48.f), F, bTyped ? Ink : Faint);
		if (bOn && FMath::Fmod(C.Time, 1.0) < 0.6)
		{
			P.Rect(Ex + 18.f + (bTyped ? Tw : 0.f) + 2.f, Y + 30.f, 2.f, 24.f, C.Accent);
		}
		C.Ring(TEXT("rb_name"), Ex, Y, Ew, NameH, 12.f);
		C.Hit(TEXT("rb_name"), Ex, Y, Ew, NameH).OnClick = [M] { M->bRouteNaming = !M->bRouteNaming; };
		Y += NameH + 24.f;
	}
	C.Segmented(TEXT("rb_loop"), Ex, Y, {TEXT("Loop"), TEXT("One way")}, bRouteLoop ? 0 : 1,
	            [M](int32 I)
	            {
		            M->bRouteLoop = I == 0;
		            M->PlanDraftRoute();
	            },
	            42.f, 15.f, 120.f);
	Y += 52.f + 44.f;
	{
		const float Col = Ew / 4.f;
		const bool bShow = R.bOk;
		float MaxGradePct = 0.f;
		double EstSec = 0.0;
		if (bShow)
		{
			if (R.Heights.Num() > 1 && R.Km > 0.01)
			{
				const double StepM = (R.Km * 1000.0) / (R.Heights.Num() - 1);
				const int32 Span = FMath::Max(1, FMath::RoundToInt(80.0 / FMath::Max(StepM, 1.0)));
				for (int32 I = Span; I < R.Heights.Num(); ++I)
				{
					const double Grade = (R.Heights[I] - R.Heights[I - Span]) / (Span * StepM) * 100.0;
					MaxGradePct = FMath::Max(MaxGradePct, static_cast<float>(Grade));
				}
			}
			// Ridden at 75% of FTP with the game's own physics, 80 m at a time, so the estimate is
			// what the ride will take here; downhills are held to 60 km/h.
			const double Watts = 0.75 * FMath::Clamp(static_cast<double>(Pawn->Ftp), 100.0, 500.0);
			const int32 N = R.Heights.Num();
			const double Total = R.Km * 1000.0;
			if (N > 1 && Total > 1.0)
			{
				const double StepM = Total / (N - 1);
				const int32 Span = FMath::Max(1, FMath::RoundToInt(80.0 / FMath::Max(StepM, 1.0)));
				Veloverse::FRider EstRider;
				EstRider.MassKg = Pawn->Profile.WeightKg + Pawn->Profile.BikeKg;
				for (int32 I = 0; I < N - 1; I += Span)
				{
					const int32 J = FMath::Min(I + Span, N - 1);
					const double Run = (J - I) * StepM;
					const double Grade = (R.Heights[J] - R.Heights[I]) / FMath::Max(Run, 1.0);
					const double V = FMath::Min(
					    Veloverse::SteadySpeedWithFloor(EstRider, Watts, Grade, Pawn->Profile.Difficulty / 100.0),
					    60.0 / 3.6);
					EstSec += Run / FMath::Max(V, 1.0);
				}
			}
		}
		Stat(P, Ex, Y, bShow ? U::Number(U::Long(R.Km * 1000.0), 1) : FString(TEXT("-")),
		     bShow ? U::LongUnit() : TEXT(""), TEXT("Distance"), 30.f);
		Stat(P, Ex + Col, Y, bShow ? Thousands(U::Height(R.Climb)) : FString(TEXT("-")),
		     bShow ? U::HeightUnit() : TEXT(""), TEXT("Climbing"), 30.f);
		Stat(P, Ex + 2.f * Col, Y, bShow ? FString::Printf(TEXT("%.1f"), MaxGradePct) : FString(TEXT("-")),
		     bShow ? TEXT("%") : TEXT(""), TEXT("Max grade"), 30.f);
		// Hours and minutes: seconds on an estimate are false precision (Gemini, 28 Nov).
		const int32 EstMin = FMath::RoundToInt32(EstSec / 60.0);
		Stat(P, Ex + 3.f * Col, Y, bShow ? FString::Printf(TEXT("%d:%02d"), EstMin / 60, EstMin % 60) : FString(TEXT("-")),
		     TEXT(""), TEXT("Est. time"), 30.f);
		Y += 54.f;
	}

	// The stops in order, each with a way to move it up or take it off. Reverse, Undo and Clear sit in
	// the list's own header (Gemini, 28 Nov: above the profile they read as chart controls).
	const float ProfileH = 150.f, ProfileTop = 1036.f - ProfileH;
	const float ListTop = Y + 20.f, ListBottom = ProfileTop - 64.f;
	Label(P, Ex, ListTop, TEXT("Stops, in order"));
	const float RowsTop = ListTop + 20.f;
	const int32 Count = RouteStops.Num();
	if (Count > 0)
	{
		const float By = ListTop - 24.f, Bh = 32.f;
		float RightBtn = Ex + Ew;
		const float Bw = C.ButtonWidth(TEXT("Clear"), 15.f, false, 16.f);
		RightBtn -= Bw;
		C.Button(TEXT("rb_clear"), RightBtn, By, Bw, Bh, TEXT("Clear"), EButton::Outline,
		         [M]
		         {
			         M->RouteStops.Reset();
			         M->PlanDraftRoute();
		         },
		         nullptr, 15.f, false, 8.f);
		const float Uw = C.ButtonWidth(TEXT("Undo"), 15.f, false, 16.f);
		RightBtn -= 4.f + Uw;
		C.Button(TEXT("rb_undo"), RightBtn, By, Uw, Bh, TEXT("Undo"), EButton::Outline,
		         [M]
		         {
			         if (!M->RouteStops.IsEmpty())
			         {
				         M->RouteStops.Pop();
				         M->PlanDraftRoute();
			         }
		         },
		         nullptr, 15.f, false, 8.f);
		// The other way round: the climbs come the other way.
		if (Count > 1)
		{
			const float Rw = C.ButtonWidth(TEXT("Reverse"), 15.f, false, 16.f);
			RightBtn -= 4.f + Rw;
			C.Button(TEXT("rb_reverse"), RightBtn, By, Rw, Bh, TEXT("Reverse"), EButton::Outline,
			         [M]
			         {
				         if (M->bRouteLoop)
				         {
					         // Same start: reverse the stops after it.
					         Algo::Reverse(M->RouteStops.GetData() + 1, M->RouteStops.Num() - 1);
				         }
				         else
				         {
					         Algo::Reverse(M->RouteStops);
				         }
				         M->PlanDraftRoute();
			         },
			         nullptr, 15.f, false, 8.f);
		}
	}
	else
	{
		P.Wrap(Ex, RowsTop + 34.f, Ew, 26.f,
		       TEXT("Click junctions in the order you'll ride them. Two or more "
		                   "make a route; a loop returns to the start."),
		       P.Font("Medium", 17.f), Soft, 3);
	}
	// A loop's way home gets a row of its own, so the stops' distances add up to the total.
	const bool bHomeRow = bRouteLoop && R.bOk && Count >= 2;
	const int32 Rows = Count + (bHomeRow ? 1 : 0);
	const float RowGap = 6.f;
	const float RowH = Rows > 0 ? FMath::Clamp((ListBottom - RowsTop - RowGap * (Rows - 1)) / Rows, 30.f, 48.f) : 48.f;
	// A small square button at the right of a row.
	auto RowButton = [&](const FString& Key, float Bx, float Ry, const TCHAR* Glyph, TFunction<void()> Click)
	{
		const float L = C.Lift(Key);
		P.Round(Bx, Ry + RowH * 0.5f - 16.f, 32.f, 32.f, 8.f, InkA(0.08f + 0.12f * L));
		const FLinearColor Tone = L > 0.01f ? Ink : Soft;
		if (Glyph)
		{
			P.Text(Bx + 16.f, Mid(Ry + RowH * 0.5f, 18.f), Glyph, P.Font("Bold", 18.f), Tone, EAlign::Centre);
		}
		else
		{
			// An up chevron, drawn: the UI font has no arrows.
			const float Cy = Ry + RowH * 0.5f;
			P.Lines({FVector2f(Bx + 10.f, Cy + 3.f), FVector2f(Bx + 16.f, Cy - 3.f), FVector2f(Bx + 22.f, Cy + 3.f)}, Tone,
			        2.f);
		}
		C.Ring(Key, Bx, Ry + RowH * 0.5f - 16.f, 32.f, 32.f, 8.f);
		C.Hit(Key, Bx, Ry + RowH * 0.5f - 16.f, 32.f, 32.f).OnClick = MoveTemp(Click);
	};
	for (int32 I = 0; I < Count; ++I)
	{
		const float Ry = RowsTop + I * (RowH + RowGap);
		const bool bStuck = I == R.Stuck;
		P.Round(Ex, Ry, Ew, RowH, 10.f, WithAlpha(Night, 0.6f));
		P.Border(Ex, Ry, Ew, RowH, 10.f, bStuck ? Hex(0xF0503C) : InkA(0.10f));
		P.Disc(Ex + 24.f, Ry + RowH * 0.5f, 12.f, bStuck ? Hex(0xF0503C) : C.Accent);
		P.Text(Ex + 24.f, Mid(Ry + RowH * 0.5f, 13.f), FString::FromInt(I + 1), P.Font("Bold", 13.f), C.OnAccent,
		       EAlign::Centre);
		P.Text(Ex + 48.f, Mid(Ry + RowH * 0.5f, 17.f), P.Fit(NameOf(RouteStops[I]), P.Font("Bold", 17.f), Ew - 240.f),
		       P.Font("Bold", 17.f), Ink);
		if (R.bOk && R.StopShares.IsValidIndex(I))
		{
			P.Text(Ex + Ew - 96.f, Mid(Ry + RowH * 0.5f, 14.f), U::Distance(R.StopShares[I] * R.Km * 1000.0),
			       P.Font("Medium", 14.f), Muted, EAlign::Right);
		}
		// Up a place: swap with the stop before it.
		if (I > 0)
		{
			RowButton(FString::Printf(TEXT("rb_up%d"), I), Ex + Ew - 84.f, Ry, nullptr, [M, I]
			          {
				          if (M->RouteStops.IsValidIndex(I) && I > 0)
				          {
					          M->RouteStops.Swap(I, I - 1);
					          M->PlanDraftRoute();
				          }
			          });
		}
		RowButton(FString::Printf(TEXT("rb_del%d"), I), Ex + Ew - 44.f, Ry, TEXT("\u00D7"), [M, I]
		          {
			          if (M->RouteStops.IsValidIndex(I))
			          {
				          M->RouteStops.RemoveAt(I);
				          M->PlanDraftRoute();
			          }
		          });
	}
	if (bHomeRow)
	{
		const float Ry = RowsTop + Count * (RowH + RowGap);
		P.Round(Ex, Ry, Ew, RowH, 10.f, WithAlpha(Night, 0.3f));
		P.Border(Ex, Ry, Ew, RowH, 10.f, InkA(0.06f));
		P.Border(Ex + 12.f, Ry + RowH * 0.5f - 12.f, 24.f, 24.f, 12.f, InkA(0.45f));
		P.Text(Ex + 24.f, Mid(Ry + RowH * 0.5f, 13.f), TEXT("1"), P.Font("Bold", 13.f), Muted, EAlign::Centre);
		P.Text(Ex + 48.f, Mid(Ry + RowH * 0.5f, 17.f),
		       P.Fit(TEXT("Back to ") + NameOf(RouteStops[0]), P.Font("Medium", 17.f), Ew - 240.f),
		       P.Font("Medium", 17.f), Soft);
		P.Text(Ex + Ew - 96.f, Mid(Ry + RowH * 0.5f, 14.f), U::Distance(R.Km * 1000.0), P.Font("Medium", 14.f), Muted,
		       EAlign::Right);
	}
	// Why it can't be ridden yet.
	if (R.Stuck != INDEX_NONE && RouteStops.IsValidIndex(R.Stuck))
	{
		const FString Why = R.bNoWayHome ? TEXT("No road connects the last stop to the first. Try one way.")
		                          : FString::Printf(TEXT("No road to %s from the previous stop."),
		                                            *NameOf(RouteStops[R.Stuck]));
		P.Text(Ex, ListBottom + 26.f, P.Fit(Why, P.Font("Medium", 16.f), Ew), P.Font("Medium", 16.f), Hex(0xF0503C));
	}

	// The climb along it, in its islands' colours.
	Label(P, Ex, ProfileTop - 14.f, TEXT("Elevation"));
	const float Py = ProfileTop + 4.f, Ph = ProfileH - 34.f;
	if (R.bOk && R.Heights.Num() > 1)
	{
		float Lo = TNumericLimits<float>::Max(), Hi = 0.f;
		for (const float H : R.Heights)
		{
			Lo = FMath::Min(Lo, H);
			Hi = FMath::Max(Hi, H);
		}
		Hi = FMath::Max(Hi, Lo + 20.f);
		Label(P, Ex + Ew, ProfileTop - 14.f,
		      FString::Printf(TEXT("%s to %s %s"), *Thousands(U::Height(Lo)), *Thousands(U::Height(Hi)), U::HeightUnit()),
		      Muted, EAlign::Right);
		const int32 N = R.Heights.Num();
		for (int32 I = 0; I < R.Islands.Num(); ++I)
		{
			const float From = R.Islands[I].Key, To = I + 1 < R.Islands.Num() ? R.Islands[I + 1].Key : 1.f;
			const TArray<FVector2f> Span = Plot(R.Heights, N, Ex, Py, Ew, Ph, Lo, Hi, FMath::FloorToInt32(From * (N - 1)),
			                                    FMath::CeilToInt32(To * (N - 1)));
			P.Area(Span, Py + Ph, WithAlpha(IslandColour(R.Islands[I].Value, CurrentMap()), 0.38f));
		}
		// Grade-coloured elevation outline so steeper climbs pop immediately on the profile.
		const TArray<FVector2f> Curve = Plot(R.Heights, N, Ex, Py, Ew, Ph, Lo, Hi);
		const double StepM = (R.Km * 1000.0) / FMath::Max(N - 1, 1);
		for (int32 I = 1; I < Curve.Num(); ++I)
		{
			const double Grade = (R.Heights[I] - R.Heights[I - 1]) / FMath::Max(StepM, 1.0) * 100.0;
			const FLinearColor Col = Grade >= 9.0   ? Hex(0xF0503C)
			                         : Grade >= 6.0 ? Hex(0xFF9A3C)
			                         : Grade >= 3.0 ? Hex(0xF7D046)
			                                        : Ink;
			P.Lines({Curve[I - 1], Curve[I]}, Col, 2.5f);
		}
		for (int32 I = 0; I < R.StopShares.Num(); ++I)
		{
			const float Sx = Ex + Ew * R.StopShares[I];
			P.Dashed({FVector2f(Sx, Py - 2.f), FVector2f(Sx, Py + Ph)}, InkA(0.35f), 1.2f, 4.f, 4.f);
			// Place every stop badge cleanly above the dashed line so stop 1 at 0 km stays visible
			// and never collides with the distance axis labels below.
			const float Bx = FMath::Clamp(Sx, Ex + 10.f, Ex + Ew - 10.f);
			P.Disc(Bx, Py - 8.f, 9.f, C.Accent);
			P.Text(Bx, Mid(Py - 8.f, 11.f), FString::FromInt(I + 1), P.Font("Bold", 11.f), C.OnAccent, EAlign::Centre);
		}
		P.Lines({FVector2f(Ex, Py + Ph), FVector2f(Ex + Ew, Py + Ph)}, InkA(0.2f), 1.f);
		P.Text(Ex, Py + Ph + 24.f, U::Distance(0.0, 0), P.Font("Medium", 13.f), Muted);
		P.Text(Ex + Ew, Py + Ph + 24.f, U::Distance(R.Km * 1000.0, 0), P.Font("Medium", 13.f), Muted, EAlign::Right);
	}
	else
	{
		P.Round(Ex, Py, Ew, Ph, 10.f, InkA(0.04f));
		P.Text(Ex + Ew * 0.5f, Mid(Py + Ph * 0.5f, 15.f), TEXT("Pick two or more stops to see the climb."), P.Font("Medium", 15.f), Muted,
		       EAlign::Centre);
	}
}

void URideMenu::PaintFirstLaunchQuality(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	Shade(P, C.W, 0.72f);

	const float Wd = 660.f, H = 316.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	C.Panel(X, Y, Wd, H, 20.f, 0.94f);

	const float T = FirstLaunchClock;
	const bool bDone = T >= 1.4f;
	if (!bDone)
	{
		const float Frac = FMath::Clamp(T / 1.4f, 0.f, 1.f);
		const float Smooth = 1.f - FMath::Pow(1.f - Frac, 3.f);
		P.Text(X + 44.f, Y + 86.f, TEXT("Tuning graphics for your hardware"), P.Serif(36.f), Ink);
		P.Text(X + 44.f, Y + 126.f, P.Fit(FirstLaunchGpu, P.Font("Medium", 17.f), Wd - 88.f),
		       P.Font("Medium", 17.f), Soft);
		const float BarY = Y + 184.f, BarW = Wd - 88.f;
		P.Round(X + 44.f, BarY, BarW, 10.f, 5.f, InkA(0.12f));
		P.Round(X + 44.f, BarY, FMath::Max(16.f, BarW * Smooth), 10.f, 5.f, C.Accent);
		P.Text(X + 44.f, Y + 228.f,
		       Frac < 0.55f ? TEXT("Checking GPU and video memory...")
		                    : TEXT("Choosing quality and upscaling preset..."),
		       P.Font("Medium", 15.f), Muted);
		return;
	}

	const TCHAR* Preset = QualityNames[FMath::Clamp(FirstLaunchLevel, 0, 3)];
	P.Text(X + 44.f, Y + 84.f, FString::Printf(TEXT("Graphics set to %s"), Preset), P.Serif(40.f), Ink);
	const FString Body = FString::Printf(
	    TEXT("A first guess for %s. Your first ride checks the frame rate and adjusts it to stay smooth."),
	    *FirstLaunchGpu);
	P.Wrap(X + 44.f, Y + 128.f, Wd - 88.f, 26.f, Body, P.Font("Medium", 17.f), Soft, 4);

	const float By = Y + H - 84.f;
	const float Gap = 14.f, BtnW = (Wd - 88.f - Gap) * 0.5f;
	C.Button(TEXT("fl_continue"), X + 44.f, By, BtnW, 52.f, TEXT("Continue"), EButton::Primary,
	         [M] { M->bFirstLaunchQuality = false; });
	C.Button(TEXT("fl_graphics"), X + 44.f + BtnW + Gap, By, BtnW, 52.f, TEXT("Graphics settings"), EButton::Outline,
	         [M]
	         {
		         M->bFirstLaunchQuality = false;
		         M->SetTab(ERideSettingsTab::Graphics);
		         M->Show(ERideMenuPage::Settings);
	         },
	         Icons::Gear);
}

void URideMenu::PaintRiderSlider(FPaintContext& C, int32 Which, float X, float Cy, float Wd) const
{
	const ARidePawn* Pawn = C.Pawn;
	if (!Pawn)
	{
		return;
	}
	URideMenu* M = &C.Menu;
	const FRiderSlide* Sp = &RiderSlides[Which];
	const float Value = Sp->Field ? Pawn->Profile.*(Sp->Field) : static_cast<float>(Pawn->Profile.MaxHeartRate);
	// Under imperial a weight steps by a pound and is kept in kilograms.
	const bool bPounds = Sp->bMass && U::bImperial;
	auto Write = [M, Sp, bPounds](float NewValue)
	{
		NewValue = bPounds ? static_cast<float>(U::Kilos(FMath::RoundToFloat(static_cast<float>(U::Mass(NewValue)))))
		                   : FMath::RoundToFloat(NewValue / Sp->Step) * Sp->Step;
		NewValue = FMath::Clamp(NewValue, Sp->Lo, Sp->Hi);
		if (ARidePawn* R = M->Rider())
		{
			FRideProfile Changed = R->Profile;
			if (Sp->Field == &FRideProfile::Ftp)
			{
				Veloverse::ChooseFtp(NewValue, Changed.Ftp, Changed.bFtpChosen);
			}
			else if (Sp->Field == &FRideProfile::WeightKg)
			{
				Changed.Ftp = Veloverse::FtpAfterWeightChange(
				    NewValue, Changed.Ftp, Changed.bFtpChosen, Changed.bSetUp);
				Changed.WeightKg = NewValue;
			}
			else if (Sp->Field)
			{
				Changed.*(Sp->Field) = NewValue;
			}
			else
			{
				Changed.MaxHeartRate = FMath::RoundToInt32(NewValue);
			}
			R->SetProfile(Changed);
		}
	};
	C.Slider(Sp->Key, X, Cy, Wd, (Value - Sp->Lo) / (Sp->Hi - Sp->Lo),
	         bPounds       ? FString::Printf(TEXT("%.0f %s"), U::Mass(Value), U::MassUnit())
	         : Sp->bTenths ? FString::Printf(TEXT("%.1f %s"), Value, Sp->Unit)
	                       : FString::Printf(TEXT("%.0f %s"), Value, Sp->Unit),
	         [Write, Sp](float Share) { Write(FMath::Lerp(Sp->Lo, Sp->Hi, Share)); },
	         [Write, Sp, Value, bPounds](int32 By)
	         { Write(bPounds ? static_cast<float>(U::Kilos(U::Mass(Value) + By)) : Value + By * Sp->Step); });
}

// The first run's welcome: the three numbers the climbs, zones and workouts are set from, over
// the start screen until the rider carries on. They're saved as they move.
void URideMenu::PaintSetUp(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	Shade(P, C.W, 0.72f);

	constexpr float Wd = 840.f, RowH = 100.f, SliderW = 340.f;
	constexpr float H = 236.f + 3.f * RowH + 104.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	const float Left = X + 48.f, Right = X + Wd - 48.f;
	C.Panel(X, Y, Wd, H, 20.f, 0.94f);

	P.Text(Left, Y + 50.f, TEXT("BEFORE YOUR FIRST RIDE"), P.Font("Bold", 14.f), C.Accent);
	P.Text(Left, Y + 104.f, TEXT("Welcome to Veloverse"), P.Serif(44.f), Ink);
	// Units first, so the weight below reads in the rider's own (kg or lb).
	{
		const TArray<FString> Units = {TEXT("Metric"), TEXT("Imperial")};
		const float UnitsW = C.SegmentedWidth(Units, 15.f, 96.f);
		C.Segmented(TEXT("su_units"), Right - UnitsW, Y + 66.f, Units, U::bImperial ? 1 : 0,
		            [M](int32 I)
		            {
			            if (ARidePawn* R = M->Rider())
			            {
				            FRideProfile Changed = R->Profile;
				            Changed.bImperial = I == 1;
				            R->SetProfile(Changed);
			            }
		            },
		            42.f, 15.f, 96.f);
	}
	P.Wrap(Left, Y + 148.f, Right - Left, 26.f,
	       TEXT("Three numbers to fit the ride to you. Change them anytime in Settings."),
	       P.Font("Medium", 17.f), Soft, 2);

	float Ry = Y + 220.f;
	for (int32 I = 0; I < 3; ++I)
	{
		const float Cy = Ry + RowH * 0.5f;
		const float TextW = Right - Left - SliderW - 32.f;
		P.Text(Left, Cy - 16.f, RiderSlides[I].Name, P.Font("Bold", 20.f), Ink);
		FString Hint = SetUpHints[I];
		if (RiderSlides[I].Field == &FRideProfile::Ftp)
		{
			const ARidePawn* R = M->Rider();
			const float Kg = R && R->Profile.WeightKg > 20.f ? R->Profile.WeightKg : 80.f;
			Hint = FString::Printf(
			    TEXT("The power you can hold for an hour. If you don't know, %d W is a rough estimate"),
			    FMath::RoundToInt(Veloverse::SuggestedFtp(Kg)));
		}
		P.Wrap(Left, Cy + 10.f, TextW, 20.f, Hint, P.Font("Medium", 15.f), Muted, 2);
		PaintRiderSlider(C, I, Right - SliderW, Cy, SliderW);
		if (I < 2)
		{
			P.Rect(Left, Ry + RowH, Right - Left, 1.f, InkA(0.08f));
		}
		Ry += RowH;
	}

	C.Button(TEXT("su_done"), Right - 260.f, Y + H - 84.f, 260.f, 56.f, TEXT("Start riding"), EButton::Primary,
	         [M] { M->FinishSetUp(); }, Icons::Check);
}

// ---- No trainer ---------------------------------------------------------------------------------

void URideMenu::StartRide()
{
	const ARidePawn* Pawn = Rider();
	bool bLive = false;
	TrainerStatus(Pawn, bLive);
	// The simulated trainer is chosen on purpose, and sends no sensors to count as live.
	const bool bSim = Pawn && Pawn->TrainerSource == ARidePawn::TrainerSources[0];
	if (Pawn && !Pawn->bStarted && !bLive && !bSim && !bNoTrainerWaived)
	{
		bNoTrainer = true;
		Focus = TEXT("nt_pair");
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	bNoTrainer = false;
	Controller()->Ride();
}

void URideMenu::PaintNoTrainer(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	Shade(P, C.W, 0.72f);

	constexpr float Wd = 660.f, H = 330.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	C.Panel(X, Y, Wd, H, 20.f, 0.94f);

	bool bLive = false;
	const FString Status = TrainerStatus(C.Pawn, bLive);
	P.Text(X + 44.f, Y + 84.f, bLive ? TEXT("Trainer connected") : TEXT("No trainer connected"), P.Serif(40.f),
	       Ink);
	P.Wrap(X + 44.f, Y + 128.f, Wd - 88.f, 26.f,
	       bLive ? TEXT("You're ready to ride.")
	             : TEXT("Pedal to wake a trainer you've paired before, or pair a new one. You can also "
	                    "ride now and connect it later."),
	       P.Font("Medium", 17.f), Soft, 3);
	P.Icon(Icons::Bluetooth, X + 44.f, Y + 198.f, 20.f, bLive ? Sky : Muted);
	// Searching, the dots count up so the line reads as live.
	const FString Live =
	    bLive ? Status : Status + FString::ChrN(1 + static_cast<int32>(FPlatformTime::Seconds() * 2.0) % 3, TEXT('.'));
	P.Text(X + 72.f, Mid(Y + 208.f, 16.f), P.Fit(Live, P.Font("Bold", 16.f), Wd - 116.f), P.Font("Bold", 16.f), Ink);

	// A pressed-by-mistake way out, besides Esc.
	{
		const FSlateFontInfo F = P.Font("Medium", 15.f);
		const float Cw = P.Width(TEXT("Cancel"), F) + 24.f, Cx = X + Wd - 28.f - Cw, Cy = Y + 24.f;
		const float L = C.Lift(TEXT("nt_cancel"));
		P.Text(Cx + 12.f, Mid(Cy + 18.f, 15.f), TEXT("Cancel"), F, L > 0.f ? Ink : Muted);
		C.Ring(TEXT("nt_cancel"), Cx, Cy, Cw, 36.f, 18.f);
		C.Hit(TEXT("nt_cancel"), Cx, Cy, Cw, 36.f).OnClick = [M]
		{
			M->bNoTrainer = false;
			M->Focus = M->DefaultFocus();
		};
	}

	const float By = Y + H - 84.f;
	const float Gap = 14.f, BtnW = (Wd - 88.f - Gap) * 0.5f;
	if (bLive)
	{
		C.Button(TEXT("nt_pair"), X + 44.f, By, BtnW, 52.f, TEXT("Ride"), EButton::Primary,
		         [M] { M->StartRide(); }, Icons::Arrow);
	}
	else
	{
		C.Button(TEXT("nt_pair"), X + 44.f, By, BtnW, 52.f, TEXT("Pair a trainer"), EButton::Primary,
		         [M]
		         {
			         M->bNoTrainer = false;
			         M->Show(ERideMenuPage::Sensors);
		         });
	}
	C.Button(TEXT("nt_anyway"), X + 44.f + BtnW + Gap, By, BtnW, 52.f, bLive ? TEXT("Back") : TEXT("Ride anyway"),
	         EButton::Outline,
	         [M, bLive]
	         {
		         M->bNoTrainer = false;
		         if (!bLive)
		         {
			         M->bNoTrainerWaived = true;
			         M->StartRide();
		         }
	         });
}

void URideMenu::PaintDeleteConfirm(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	Shade(P, C.W, 0.72f);

	constexpr float Wd = 660.f, H = 330.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	C.Panel(X, Y, Wd, H, 20.f, 0.94f);

	const bool bWorkout = Current == ERideMenuPage::Workouts;
	P.Text(X + 44.f, Y + 82.f, bWorkout ? TEXT("Delete this workout?") : TEXT("Delete this ride?"), P.Serif(40.f), Ink);
	FString Meta = PendingDeleteName;
	if (!PendingDeleteWhen.IsEmpty())
	{
		Meta += Meta.IsEmpty() ? PendingDeleteWhen : TEXT(" · ") + PendingDeleteWhen;
	}
	if (!PendingDeleteDistance.IsEmpty())
	{
		Meta += Meta.IsEmpty() ? PendingDeleteDistance : TEXT(" · ") + PendingDeleteDistance;
	}
	if (!Meta.IsEmpty())
	{
		P.Text(X + 44.f, Y + 118.f, P.Fit(Meta, P.Font("Bold", 16.f), Wd - 88.f), P.Font("Bold", 16.f), Muted);
	}
	P.Wrap(X + 44.f, Y + 154.f, Wd - 88.f, 26.f,
	       bWorkout ? TEXT("This can't be undone. Past rides keep this workout's name.")
	                : TEXT("This can't be undone. XP and level, climb records and rides already uploaded to Strava stay."),
	       P.Font("Medium", 17.f), Soft, 3);

	const float By = Y + H - 84.f;
	const float Gap = 14.f, BtnW = (Wd - 88.f - Gap) * 0.5f;
	C.Button(TEXT("del_cancel"), X + 44.f, By, BtnW, 52.f, TEXT("Cancel"), EButton::Primary,
	         [M] { M->CancelDelete(); });
	C.Button(TEXT("del_confirm"), X + 44.f + BtnW + Gap, By, BtnW, 52.f, bWorkout ? TEXT("Delete workout") : TEXT("Delete ride"),
	         EButton::Outline, [M] { M->ConfirmDelete(); });
}
