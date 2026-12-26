// The rider's own goal in the menus (RideGoal.h): the start screen's card, the editor it opens,
// and what the ride summary says.
#include "RideMenu.h"

#include "RideMenuStyle.h"
#include "RidePawn.h"
#include "Units.h"

using namespace VeloverseMenu;
namespace U = Veloverse::Units;

namespace
{
// A saved ride's Started is the rider's wall clock, as Now() is, so these are RideGoal.h's wall
// seconds.
long long WallNow() { return FDateTime::Now().ToUnixTimestamp(); }

Veloverse::FGoalRide GoalRideOf(const FRideEntry& E)
{
	return {E.Started.ToUnixTimestamp(), E.Summary.Seconds, E.Summary.Metres};
}

FString GoalText(const std::string& Text) { return UTF8_TO_TCHAR(Text.c_str()); }

const TCHAR* GoalName(const Veloverse::FRideGoal& Goal)
{
	return Goal.Period == Veloverse::EGoalPeriod::Month ? TEXT("Monthly goal") : TEXT("Weekly goal");
}
} // namespace

// The goal against the saved rides; Skip leaves one ride out.
std::vector<Veloverse::FGoalRide> URideMenu::GoalRides(const FString* Skip) const
{
	std::vector<Veloverse::FGoalRide> Out;
	Out.reserve(History.Num());
	for (const FRideEntry& E : History)
	{
		if (!Skip || E.File != *Skip)
		{
			Out.push_back(GoalRideOf(E));
		}
	}
	return Out;
}

// What the summary of the ride that just ended says of the goal. Kept is the ride's place in
// History, or INDEX_NONE when it was too short to save: then it counts for nothing.
void URideMenu::ReviewGoal(int32 Kept)
{
	const ARidePawn* Pawn = Rider();
	if (!Pawn || !Pawn->Profile.Goal.On())
	{
		return;
	}
	const Veloverse::FRideGoal& Goal = Pawn->Profile.Goal;
	const long long At = Kept != INDEX_NONE ? History[Kept].Started.ToUnixTimestamp() : WallNow();
	const double Done = Veloverse::GoalDone(Goal, GoalRides(), At);
	Review.GoalName = GoalName(Goal);
	Review.GoalLine = GoalText(Veloverse::GoalLine(Goal, Done, U::bImperial));
	Review.GoalShare = Veloverse::GoalShare(Goal, Done);
	Review.bGoalReached = Veloverse::GoalReached(Goal, Done);
	Review.bReachedByRide =
	    Kept != INDEX_NONE &&
	    Veloverse::GoalReachedBy(Goal, GoalRides(&History[Kept].File), GoalRideOf(History[Kept]));
}

// The start screen's card, on the same plate as the pills over it: where the rider is, or a short
// way to set one. Pressing it either way opens the editor.
float URideMenu::PaintGoalCard(FPaintContext& C, float X, float Y, float Wd) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	if (!C.Pawn)
	{
		return 0.f;
	}
	const Veloverse::FRideGoal& Goal = C.Pawn->Profile.Goal;
	const bool bOn = Goal.On();
	const FString Key = TEXT("goal");
	const float H = bOn ? 92.f : 58.f;
	const float L = C.Lift(Key);
	P.Round(X, Y, Wd, H, 12.f, WithAlpha(Night, 0.55f + 0.25f * L));
	P.Border(X, Y, Wd, H, 12.f, InkA(0.16f));
	P.Icon(Icons::Chevron, X + Wd - 44.f + 4.f * L, Y + 19.f, 20.f, InkA(0.4f + 0.6f * L), 2.f);
	if (!bOn)
	{
		P.Icon(Icons::Trainer, X + 24.f, Y + 15.f, 28.f, C.Accent, 1.8f);
		P.Text(X + 72.f, Mid(Y + 20.f, 20.f), TEXT("Set a goal"), P.Font("Medium", 20.f), Ink);
		P.Text(X + 72.f, Mid(Y + 42.f, 14.f), TEXT("Time or distance, each week or month"), P.Font("Medium", 14.f),
		       Soft);
	}
	else
	{
		const double Done = Veloverse::GoalDone(Goal, GoalRides(), WallNow());
		const bool bReached = Veloverse::GoalReached(Goal, Done);
		P.Text(X + 24.f, Y + 24.f, FString(GoalName(Goal)).ToUpper(), P.Font("Bold", 13.f, 0.14f), Muted);
		if (bReached)
		{
			const FSlateFontInfo F = P.Font("Bold", 14.f);
			const float Right = X + Wd - 56.f;
			P.Text(Right, Mid(Y + 24.f, 14.f), TEXT("Reached"), F, C.Accent, EAlign::Right);
			P.Icon(Icons::Check, Right - P.Width(TEXT("Reached"), F) - 22.f, Y + 16.f, 16.f, C.Accent);
		}
		// Only the longest, such as "29 h 59 min of 29 h 30 min this week", is too wide and gets smaller.
		const float Bar = Wd - 48.f;
		const FString Line = GoalText(Veloverse::GoalLine(Goal, Done, U::bImperial));
		const float Px = 22.f * FMath::Min(1.f, Bar / FMath::Max(P.Width(Line, P.Font("Medium", 22.f)), 1.f));
		P.Text(X + 24.f, Mid(Y + 54.f, Px), Line, P.Font("Medium", Px), Ink);
		P.Round(X + 24.f, Y + 74.f, Bar, 4.f, 2.f, InkA(0.14f));
		if (Done > 0.0)
		{
			P.Round(X + 24.f, Y + 74.f, FMath::Max(Bar * Veloverse::GoalShare(Goal, Done), 6.f), 4.f, 2.f,
			        bReached ? C.Accent : WithAlpha(C.Accent, 0.6f));
		}
	}
	C.Ring(Key, X, Y, Wd, H, 12.f);
	C.Hit(Key, X, Y, Wd, H).OnClick = [M] { M->OpenGoalEditor(); };
	return H;
}

// ---- Setting it -----------------------------------------------------------------------------------

void URideMenu::OpenGoalEditor()
{
	if (const ARidePawn* Pawn = Rider())
	{
		bGoalEditor = true;
		Focus = FString::Printf(TEXT("goal_period%d"), static_cast<int32>(Pawn->Profile.Goal.Period));
	}
}

void URideMenu::CloseGoalEditor()
{
	bGoalEditor = false;
	Dragging.Reset();
	Focus = TEXT("goal");
}

// Saved as it changes, like the settings. A goal turned on has a target to start from.
void URideMenu::SetGoal(const Veloverse::FRideGoal& Goal)
{
	if (ARidePawn* Pawn = Rider())
	{
		FRideProfile Changed = Pawn->Profile;
		Changed.Goal = Goal;
		Veloverse::FillGoalTarget(Changed.Goal, U::bImperial);
		Pawn->SetProfile(Changed);
	}
}

void URideMenu::PaintGoalEditor(FPaintContext& C) const
{
	const FPainter& P = C.P;
	URideMenu* M = &C.Menu;
	if (!C.Pawn)
	{
		return;
	}
	P.Rect(0.f, 0.f, C.W, 1080.f, WithAlpha(Night, 0.72f));
	constexpr float Wd = 640.f, H = 440.f;
	const float X = (C.W - Wd) * 0.5f, Y = (1080.f - H) * 0.5f;
	const float Left = X + 44.f, Inner = Wd - 88.f;
	C.Panel(X, Y, Wd, H, 20.f, 0.94f);
	P.Text(Left, Y + 74.f, TEXT("Your goal"), P.Serif(40.f), Ink);

	const Veloverse::FRideGoal Goal = C.Pawn->Profile.Goal;
	C.Segmented(TEXT("goal_period"), Left, Y + 108.f, {TEXT("Off"), TEXT("Weekly"), TEXT("Monthly")},
	            static_cast<int32>(Goal.Period),
	            [M, Goal](int32 I)
	            {
		            Veloverse::FRideGoal Changed = Goal;
		            Changed.Period = static_cast<Veloverse::EGoalPeriod>(I);
		            M->SetGoal(Changed);
	            });
	if (Goal.Period == Veloverse::EGoalPeriod::Off)
	{
		P.Text(Left, Mid(Y + 220.f, 17.f), TEXT("No goal. Choose weekly or monthly to set one."),
		       P.Font("Medium", 17.f), Soft);
	}
	else
	{
		C.Segmented(TEXT("goal_measure"), Left, Y + 180.f, {TEXT("Time"), TEXT("Distance")},
		            static_cast<int32>(Goal.Measure),
		            [M, Goal](int32 I)
		            {
			            Veloverse::FRideGoal Changed = Goal;
			            Changed.Measure = static_cast<Veloverse::EGoalMeasure>(I);
			            M->SetGoal(Changed);
		            });
		const bool bImperial = U::bImperial;
		const Veloverse::FGoalRange Range = Veloverse::GoalRange(Goal.Period, Goal.Measure, bImperial);
		// A time always reads in hours and minutes, up to "120 h 00 min", and needs more room.
		const bool bTime = Goal.Measure == Veloverse::EGoalMeasure::Time;
		const float Share =
		    static_cast<float>((Veloverse::GoalSliderValue(Goal, bImperial) - Range.Lo) / (Range.Hi - Range.Lo));
		C.Slider(
		    TEXT("goal_value"), Left, Y + 278.f, Inner, Share, GoalText(Veloverse::GoalSliderText(Goal, bImperial)),
		    [M, Goal, Range, bImperial](float At)
		    {
			    Veloverse::FRideGoal Changed = Goal;
			    Veloverse::SetGoalValue(Changed, FMath::Lerp<double>(Range.Lo, Range.Hi, At), bImperial);
			    M->SetGoal(Changed);
		    },
		    [M, Goal, bImperial](int32 By)
		    {
			    Veloverse::FRideGoal Changed = Goal;
			    Veloverse::StepGoalValue(Changed, By, bImperial);
			    M->SetGoal(Changed);
		    },
		    bTime ? 150.f : 0.f);
		const double Done = Veloverse::GoalDone(Goal, GoalRides(), WallNow());
		const FString Line = GoalText(Veloverse::GoalLine(Goal, Done, bImperial, true));
		if (bTime)
		{
			P.Digits(Left, Mid(Y + 318.f, 15.f), Line, P.Font("Medium", 15.f), Muted);
		}
		else
		{
			P.Text(Left, Mid(Y + 318.f, 15.f), Line, P.Font("Medium", 15.f), Muted);
		}
	}
	C.Button(TEXT("goal_done"), X + Wd - 44.f - 200.f, Y + H - 80.f, 200.f, 52.f, TEXT("Done"), EButton::Primary,
	         [M] { M->CloseGoalEditor(); }, Icons::Check);
}
