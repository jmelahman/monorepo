// The menus: the start screen, choosing a route, the trainer and sensors, the settings, the stats,
// the rider's kit (RideMenuKit.cpp),
// the pause dialog and a ride's review. One UMG widget painted in code from the design canvas's
// boards (a 1920x1080 frame scaled to the screen's height), so it needs no Blueprint asset.
// ARidePlayerController opens and closes it.
//
// Everything that can be clicked is a hit box, rebuilt as each frame is painted: the mouse hovers
// and clicks them, and the arrow keys or a gamepad's d-pad move a focus ring between them, Enter
// or A presses, and Left and Right step a choice or a slider. Esc, P or Start goes back.
#pragma once

#include "CoreMinimal.h"
#include "Blueprint/UserWidget.h"
#include "KitSections.h"
#include "MapDef.h"
#include "RaceMenu.h"
#include "RideRecord.h"
#include "RouteGrades.h"
#include "Styling/SlateBrush.h"
#include "Workout.h"
#include "RideMenu.generated.h"

class ARidePawn;
class ARidePlayerController;
class UBackgroundBlur;
class URideTrack;
class UTexture2D;

enum class ERideMenuPage : uint8
{
	Start,
	Routes,
	Workouts,
	Sensors,
	Settings,
	Stats,
	Pause,
	Summary,     // a ride's review: the one just ended, or any saved one
	WorkoutDone, // structured workout completion summary
	WorkoutBuilder, // making a workout of your own, saved as a .zwo
	RouteBuilder,   // making a route of your own through the junctions on the map
	ShareRoute,     // sharing one of the rider's own routes to Workshop
	Kit,            // what the rider wears and rides, one list, a section a part, beside a large preview
};

enum class ERideSettingsTab : uint8
{
	Graphics,
	Detail,
	Ride,
	Panel, // the power panel's stats
	Sounds,
	Rider,
	Kit, // a way to the Kit page, not a tab of its own
	Strava,
	Credits,
	Count,
};

// The Kit page's sections, in the order they come down its one list and its sidebar. A new part
// (glasses, headwear) is an entry here and its tiles in RideMenuKit.cpp: the sidebar has room for
// three more.
enum class ERideKitTab : uint8
{
	Rider, // body, skin and hair
	Bike,
	Outfits, // whole colourways, jersey to shoes
	Helmet,
	Jersey, // and its accent
	Bibs,
	Socks,
	Shoes,
	Gloves,
	Count,
};

namespace VeloversePanel
{
struct FPlace;
}

struct FCustomChartMenu;

UCLASS()
class VELOVERSE_API URideMenu : public UUserWidget
{
	GENERATED_BODY()

public:
	const FString& Focused() const { return Focus; } // for the tour's log
	void Show(ERideMenuPage Page);
	int32 FindLocalChartForTour(const char* Name) const;
	bool PlaceChartForTour(int32 Id);
	bool ChartReadyForTour(int32 Id) const;
	void ScrollStatsForTour(float Offset);
	void FocusChartForTour(int32 Id);
	bool DriveChartEditorForTour(FStringView Step);
	void SetTab(ERideSettingsTab Tab);
	void SetKitTab(ERideKitTab Now); // scrolls the Kit page to that section
	void ScrollKit(float By); // down the options, in frame units
	void ClickHit(const FString& Key) { Press(Key); } // as a click on it does (the tours)
	FString KitState() const; // for the tour's log
	FString RouteState(); // the Routes page's title, way and grades, for the same
	void PickPanelSlot(int32 Slot); // the chooser for a slot of the power panel
	void SetStatsAdvanced(bool bAdv) { bStatsAdvanced = bAdv; }
	void SetStatsPeriod(int32 P) { Period = FMath::Clamp(P, 0, 3); } // week, month, year, all time
	void ReviewLatestRide()
	{
		ReadHistory();
		if (History.Num() > 0)
		{
			ReviewRide(0);
		}
	}
	// The workout builder, new (a warm up, intervals and a cool down) or as a copy of From.
	void OpenBuilder(const Veloverse::FWorkout* From);
	// The route builder, with the stops picked last time.
	void OpenRouteBuilder();
	// The route builder through these stops, as a loop (the menu tour).
	void OpenRouteBuilder(const TArray<FString>& Stops)
	{
		EditingCustomLocalId = 0;
		bReturnToShare = false;
		RouteStops = Stops;
		bRouteLoop = true;
		OpenRouteBuilder();
	}
	// Editing an existing custom route in place (preserves its WorkshopId and LocalId).
	void OpenCustomRouteEditor(uint64 LocalId, bool bFromShare = false);
	// Opening the Share page for a custom route (no-op without a workshop provider).
	void OpenSharePage(int32 CustomIndex);
	void OpenSharePageForId(uint64 LocalId);
	// Route tour helpers (for -RideTourShared).
	void SetRouteTab(int32 Tab);
	void SelectPendingRoute(int32 RouteIndex);
	void SelectPendingShared(int32 SharedIndex);
	void SetPendingRoute(int32 RouteIndex);
	void ClearPendingRoute();
	void ClearPendingShared();
	void ReconcilePendingSelection(const ARidePawn* Pawn);
	int32 SelectedSharedIndex() const { return PendingShared; }
	const FString& SelectedSharedItemId() const { return PendingSharedItemId; }
	int32 SelectedRouteIndex() const { return PendingRoute; }
	void SetShareName(const FString& Name) { ShareName = Name; }
	bool SubmitShare();
	void RefreshSharedList();
	bool RideSelectedShared();
	bool RemoveSelectedShared();
	void SetIoStatus(const FString& Msg, float Seconds = 6.f)
	{
		IoStatus = Msg;
		IoStatusTimer = Seconds;
	}
	const Veloverse::FWorkout* TourWorkout() const { return Workouts.Num() > 1 ? &Workouts[1] : nullptr; }
	void SetDemoCycleWorkouts(bool bOn) { bDemoCycleWorkouts = bOn; DemoCycleClock = 0.f; }
	void ShowFirstLaunchQuality(const FString& GpuName, int32 Level);
	// Starts the ride, or first warns that no trainer is sending power (once a session).
	void StartRide();
	int32 HistoryCount() const { return History.Num(); }
	bool DeleteConfirmOpen() const { return bConfirmDelete; }
	void RefreshRideHistory()
	{
		ReadHistory();
		WorkOutStats();
		ReviewRide(0);
	}
	static void OpenRoutesNext() { bRoutesNext = true; }
	ERideMenuPage Page() const { return Current; }

	// The frame's painter and what a page needs while it paints; defined in RideMenu.cpp.
	struct FPaintContext;

protected:
	virtual void NativeOnInitialized() override;
	virtual TSharedRef<SWidget> RebuildWidget() override;
	virtual void NativeTick(const FGeometry& Geometry, float DeltaTime) override;
	virtual void NativeDestruct() override;
	virtual int32 NativePaint(const FPaintArgs& Args, const FGeometry& Geometry, const FSlateRect& Culling,
	                          FSlateWindowElementList& Out, int32 Layer, const FWidgetStyle& Style,
	                          bool bParentEnabled) const override;
	virtual FReply NativeOnKeyDown(const FGeometry& Geometry, const FKeyEvent& Event) override;
	virtual FReply NativeOnKeyChar(const FGeometry& Geometry, const FCharacterEvent& Event) override;
	virtual FReply NativeOnMouseButtonDown(const FGeometry& Geometry, const FPointerEvent& Event) override;
	virtual FReply NativeOnMouseButtonUp(const FGeometry& Geometry, const FPointerEvent& Event) override;
	virtual FReply NativeOnMouseMove(const FGeometry& Geometry, const FPointerEvent& Event) override;
	virtual FReply NativeOnMouseWheel(const FGeometry& Geometry, const FPointerEvent& Event) override;
private:
	// Something to click, in frame units, from the last frame painted.
	struct FHit
	{
		FString Key; // stable from frame to frame, so hover and focus follow it
		float X = 0.f, Y = 0.f, W = 0.f, H = 0.f;
		TFunction<void()> OnClick;
		TFunction<void()> OnLeft, OnRight; // a choice's previous and next
		TFunction<void(float)> OnDrag;     // a slider: the share of its width the pointer is at
		// A scrolled list's window: the part of the hit outside it is out of the mouse's reach, while
		// the keys can still move to it and bring it into view.
		float ClipTop = -1e9f, ClipBottom = 1e9f;
		int32 Section = INDEX_NONE; // the Kit list's section it is in
		bool Contains(FVector2f P) const
		{
			return P.X >= X && P.X < X + W && P.Y >= FMath::Max(Y, ClipTop) && P.Y < FMath::Min(Y + H, ClipBottom);
		}
	};
	mutable TArray<FHit> Hits;
	mutable float Scale = 1.f;               // Slate units a frame unit, from the last paint
	mutable float PixelScale = 1.f;          // screen pixels a Slate unit: the engine's own scaling by screen size
	FVector2f Mouse = FVector2f(-1.f, -1.f); // in frame units
	FString Focus;                           // the hit the keys move, ringed once they've been used
	bool bKeys = false;
	FString Dragging;
	mutable FString Hover; // the hit under the mouse, found as the frame paints
	// How far each hit has eased towards hovered, 0 to 1 (FPaintContext::Lift), and when the menu
	// last painted, for the step.
	mutable TMap<FString, float> Lifts;
	mutable double LiftClock = 0.0;

	// Each route's numbers and lines, read once per track.
	struct FRouteSurvey
	{
		TWeakObjectPtr<const URideTrack> Track;
		FString Title;
		float Km = 0.f, Highest = 0.f;
		Veloverse::FRouteGrades Forward, Reverse;
		TArray<float> Heights;                 // metres, evenly along the route
		TArray<TPair<float, FString>> Islands; // where each island's stretch starts, as shares of the route
		TArray<FVector2f> Map;                 // the road in map pixels
		bool bClosed = true;
	};
	TArray<FRouteSurvey> Surveys;
	const FRouteSurvey* SurveyOf(const URideTrack* Track) const;
	void SurveyRoutes();

	// The active map's definition (falls back to Maps::DefaultMap() before a pawn exists).
	const Veloverse::FMapDef& CurrentMap() const;

	// The island map from Content/<Map.MenuMapJson> (scripts/make_menu_map.py).
	UPROPERTY(Transient) TObjectPtr<UTexture2D> MapTexture;
	mutable FSlateBrush MapBrush;
	FString LoadedMapId;
	float MapScale = 0.f, MapX0 = 0.f, MapY0 = 0.f, MapWidth = 1232.f, MapHeight = 1130.f;
	TMap<FString, FVector2f> MapLabels;
	void ReadMap();

	UPROPERTY(Transient) TObjectPtr<UBackgroundBlur> Blur;
	float BlurWanted = 0.f;

	// The start screen's still. Before the ride the camera doesn't move, so once the world behind the
	// menu has settled one frame of it is kept, sharp and blurred, and the world stops drawing until
	// the ride or the settings (whose changes show behind them). -RideMenuFreeze=0 keeps it live.
	UPROPERTY(Transient) TObjectPtr<UTexture2D> Still;
	UPROPERTY(Transient) TObjectPtr<UTexture2D> StillSoft;
	mutable FSlateBrush StillBrush, StillSoftBrush;
	FIntPoint StillSize = FIntPoint::ZeroValue;
	float SettleClock = 0.f, QuietClock = 0.f, CostClock = 0.f, CostGpu = 0.f;
	int32 CostFrames = 0;
	float CapBefore = 0.f; // t.MaxFPS before the still
	bool bFrozen = false, bStillAsked = false;
	FDelegateHandle StillShot;
	bool StillWanted() const;
	void Freeze(float DeltaTime);
	void Thaw();
	void TookStill(int32 W, int32 H, const TArray<FColor>& Pixels);
	void ApplyBlur();

	// The saved rides, newest first, read as the stats or a review opens.
	TArray<FRideEntry> History;
	void ReadHistory();

	// The stats page, worked out from History.
	int32 Period = 1; // this week, month, year, all time
	struct FTotals
	{
		int32 Rides = 0;
		double Km = 0.0, Seconds = 0.0, Climbed = 0.0, Kj = 0.0, Tss = 0.0;
	};
	FTotals Totals[4];
	TArray<double> WeekKm; // the last 12 weeks, this one last
	TArray<FDateTime> WeekStarts;
	Veloverse::FCurve CurveAll = {}, Curve90 = {};
	Veloverse::FLoad Load;  // a day at a time, the last 90 days
	TArray<double> DayTss;  // and their load
	TArray<TPair<FString, double>> IslandKm; // the five islands, then "Elsewhere" for rides off the routes
	int32 RoutesRidden = 0;
	TSet<FString> RiddenRoutes; // by title
	struct FClimbBest
	{
		FString Name;
		double Seconds = 0.0, Watts = 0.0;
		int32 Tries = 0;
		bool bRecent = false; // a PR in the last week
	};
	TArray<FClimbBest> ClimbBests;

	// Advanced cycling analytics (last 90 days & per-period zone distribution).
	struct FAdvRide
	{
		FDateTime Date;
		FString Route;
		double Seconds = 0.0;
		double Ef = 0.0;          // Efficiency Factor: NP / AvgHR
		double Vi = 0.0;          // Variability Index: NP / AvgW
		double If = 0.0;          // Intensity Factor: NP / FTP
		double Decoupling = 0.0;  // Aerobic Decoupling (Pw:Hr heart-rate drift %)
		bool bHasDecoupling = false;
	};
	TArray<FAdvRide> AdvRides90; // chronological (oldest -> newest) for charts
	double AdvAvgDecoupling = 0.0;
	int32 AdvDecouplingCount = 0;
	double AdvAvgEf = 0.0, AdvBestEf = 0.0;
	double AdvAvgVi = 0.0, AdvAvgIf = 0.0;
	double AdvRampRate = 0.0; // CTL delta over the last 7 days
	std::array<std::array<double, 7>, 4> PeriodZones = {}; // 7 Coggan zones per Period (0..3)
	void WorkOutStats();

	// The review: one ride, drawn from its samples.
	struct FReview
	{
		bool bValid = false;
		bool bJustRidden = false; // the ride that just ended, rather than one from the list
		int32 Entry = -1;         // its History index, if it was kept
		FString MapId, Route, Islands, Saved;
		FDateTime Started;
		float Ftp = 250.f;
		int32 MaxHeartRate = 190;
		int32 Xp = 0;
		Veloverse::FSummary Summary;
		Veloverse::FTraces Traces;
		TArray<FVector2D> Curve; // (seconds, best average watts) at log-spaced durations, for the chart
		TArray<TPair<float, FString>> IslandSpans; // where each island starts, as shares of the ride
		std::array<double, 5> HeartSeconds = {};
		Veloverse::FCadenceBands Cadence;
		TArray<FRideClimb> Climbs;
		FString BestNote[5];
		// What the ride earned beyond its numbers (RideRewards.h), announced once, on this ride's
		// own summary: the bikes it opened, and where it leaves the rider's goal (RideGoal.h).
		struct FRewardNote
		{
			FString Key, Name; // Rewards()' key and the name the announcement calls it
		};
		TArray<FRewardNote> Unlocks;
		int32 LevelBefore = 0, LevelAfter = 0; // the ride's levels; LevelAfter > LevelBefore is the level-up
		FString GoalName, GoalLine; // empty with the goal off
		float GoalShare = 0.f;
		bool bGoalReached = false, bReachedByRide = false;
	};
	FReview Review;
	int32 RidesFirst = 0;                // the review's ride list, scrolled
	mutable float ReviewScroll = 0.f;    // vertical scroll of the right-hand review pane
	mutable float ReviewScrollMax = 0.f; // max scroll computed during PaintReview
	mutable float StatsScroll = 0.f;     // vertical scroll of the stats page
	mutable float StatsScrollMax = 0.f;  // max scroll computed during PaintStats
	void ReviewRide(int32 Entry);
	void ReviewJustRidden();
	void FillReview(const std::vector<Veloverse::FSample>& Samples);

	ERideMenuPage Current = ERideMenuPage::Start;
	ERideMenuPage Back = ERideMenuPage::Start; // where the sub-pages return to
	ERideSettingsTab Tab = ERideSettingsTab::Graphics;

	// The Kit page (RideMenuKit.cpp).
	ERideMenuPage KitBack = ERideMenuPage::Start; // the start screen or Settings, whichever opened it
	ERideKitTab KitTab = ERideKitTab::Rider; // the section marked in the sidebar
	mutable float KitScroll = 0.f, KitScrollMax = 0.f;
	mutable FString KitScrollFocus; // the focused tile the list last scrolled to show
	// The section a click is scrolling to, marked until it gets there or the rider scrolls.
	int32 KitJump = INDEX_NONE;
	bool bKitByFocus = false; // the keys last moved down the list, so their tile's section is marked
	float KitTops[static_cast<int32>(ERideKitTab::Count)] = {}; // each section's top, from the last paint
	Veloverse::KitSections::FSettled KitSettled; // the section the preview shows
	float KitPaintMs = 0.f;                      // what drawing the page costs, eased
	TSet<FString> KitInView;                     // the tiles on screen, whose pictures are made first
	static constexpr float NotDragging = -1e6f;
	float KitDragShare = NotDragging; // where across the preview the pointer last dragged it
	// The tiles' pictures: photographs of each part in black and in white (Content/Menu/Kit, baked by
	// scripts/bake_kit_tiles.py), mixed to each option's colour as the page opens, a few a tick and
	// those on screen first, at the size they're drawn. None are kept once the page closes.
	struct FKitPlan
	{
		FString Key;  // the tile's
		FString Base; // the picture its colours are laid over
		TArray<TPair<FString, FLinearColor>> Layers; // each a picture, less the base, times the colour
		bool bTall = false; // an outfit, body or bike: its name goes under the picture, not over it
	};
	TArray<FKitPlan> KitPlan; // still to make
	UPROPERTY(Transient) TMap<FString, TObjectPtr<UTexture2D>> KitPictures;
	TMap<FString, TArray<FLinearColor>> KitSources; // the photographs in hand, at the tiles' size
	int32 KitPlannedPx = 0; // the tile width KitPictures was made for: 0 before any
	int32 KitPlannedSkin = -1; // bare hands take the skin worn
	void PlanKitTiles(int32 WidthPx, int32 Skin);
	void PlanBareHand(int32 Skin, int32 At);
	void MakeKitTiles();
	void DropKitTiles();
	void PaintKit(FPaintContext& C) const;
	int32 PendingRoute = INDEX_NONE; // staged route selection in Routes page; applied only on Confirm
	TWeakObjectPtr<const URideTrack> PendingRouteTrack; // stable identity across route list refreshes
	int32 PendingStart = 0;          // staged Start At index in Routes page; applied only on Confirm
	bool bPendingReverse = false;    // staged reverse-direction toggle in Routes page
	TOptional<Veloverse::FRaceChoice> PendingCompany; // Routes page choices waiting for Confirm
	UPROPERTY(Transient) TObjectPtr<class URideTrack> PreviewReversedTrack;
	int32 PreviewReversedFor = INDEX_NONE;
	// The track the Routes page previews: Routes[Chosen], reversed if bPendingReverse. PendingStart
	// indexes its StartsFor list.
	const class URideTrack* PreviewTrack(const class ARidePawn* Pawn, int32 Chosen);
	int32 RouteTab = 0;              // Routes page: 0 the world's routes, 1 the rider's own, 2 shared
	int32 PendingShared = INDEX_NONE; // selected index into Pawn->SharedRoutes when RouteTab == 2
	FString PendingSharedItemId;      // stable Workshop item id across SharedRoutes refreshes
	uint64 EditingCustomLocalId = 0;  // non-zero when RouteBuilder edits an existing custom route
	bool bReturnToShare = false;
	// Share page (RideMenuShared.cpp). Publish state lives on ARidePawn::ShareStates keyed by LocalId.
	uint64 ShareCustomLocalId = 0;
	FString ShareName;
	bool bShareNaming = false;
	TArray<uint8> SharePreviewPng;
	UPROPERTY(Transient) TObjectPtr<UTexture2D> SharePreviewTexture;
	mutable FSlateBrush SharePreviewBrush;
	void BuildSharePreview(const URideTrack* Track);
	void PaintShareRoute(FPaintContext& C) const;
	void PaintSharedDetail(FPaintContext& C, int32 SharedIdx, float DetailX, float DetailW, float RightEdge) const;
	TArray<Veloverse::FWorkout> Workouts; // the library, for the workouts page
	float WorkoutsFtp = -1.f;             // the FTP the library was read with (files in watts need it)
	int32 WorkoutFilter = 0;              // 0 All, 1..6 EWorkoutCategory + 1, 7 Training plans
	int32 WorkoutSelected = 0;            // index into Workouts
	int32 PlanSelected = 0;               // index into BuiltInPlans()
	int32 WorkoutModeChoice = 0;          // 0 ERG, 1 Slope, 2 Terrain-matched
	float WorkoutBiasChoice = 0.f;        // -0.50 .. +0.50
	mutable float RouteListScroll = 0.f;          // vertical scroll of the routes list
	mutable float RouteListScrollMax = 0.f;
	mutable int32 RouteListScrollFor = INDEX_NONE; // the chosen route it last scrolled to show
	static constexpr float WorkoutCardH = 112.f;
	static constexpr float WorkoutCardGap = 12.f;
	TArray<int32> FilteredWorkouts() const;
	mutable FString WorkoutScrollFocus;
	mutable float WorkoutListScroll = 0.f;
	mutable float WorkoutListScrollMax = 0.f;
	mutable float WorkoutDoneScroll = 0.f;
	mutable float WorkoutDoneScrollMax = 0.f;
	std::vector<Veloverse::FDraftBlock> Draft; // the workout builder's blocks
	FString DraftName;                         // empty: the builder suggests one
	int32 DraftSelected = 0;                   // the block being edited
	bool bDraftNaming = false;                 // keys type into the name
	// The route builder: the junctions to ride through, in order, and what they make.
	TArray<FString> RouteStops;
	bool bRouteLoop = true;
	FString RouteName;
	bool bRouteNaming = false;
	struct FRoutePreview
	{
		bool bOk = false; // a way through every stop
		float Km = 0.f, Climb = 0.f, Highest = 0.f, MaxGrade = 0.f, AvgClimbGrade = 0.f;
		TArray<float> Heights;                   // 240 columns along it
		TArray<TPair<float, FString>> Islands;   // (share along it, island)
		TArray<FVector2f> Map;                   // on the map, every 25 m
		TArray<float> StopShares;                // where each stop comes, as shares
		int32 Stuck = INDEX_NONE;                // the first stop there's no way on to
		bool bNoWayHome = false;                 // a loop that rides one way but can't close
	};
	FRoutePreview RoutePreview;
	TArray<TArray<FVector2f>> NetMap; // every road on the map, faint under the route
	// Cached hover ghost preview on the route builder map (recomputed only when the hovered pin changes).
	mutable FString HoverPinId;
	mutable bool bHoverValid = false;
	mutable float HoverDeltaKm = 0.f, HoverDeltaClimb = 0.f;
	mutable TArray<FVector2f> HoverMap;
	void PlanDraftRoute();
	FString RouteTitle() const;
	void SaveRouteDraft(bool bStartRide = false);
	FVector2f OnMap(const FVector& Cm) const;
	// The text the keys type into, if a name field is open.
	FString* Typing();
	bool bStatsAdvanced = false;          // Overview vs Advanced tab on Stats page
	bool bDemoCycleWorkouts = false;      // trailer capture: cycle selected workout live
	float DemoCycleClock = 0.f;
	float RefreshClock = 0.f;
	uint32 SeenSharedRoutesVersion = 0;
	bool bFromStats = false; // the review was opened from the stats page
	FString IoStatus;        // transient feedback banner for import / export / Strava upload / Workshop notice
	float IoStatusTimer = 0.f;
	FString Version;
	static bool bRoutesNext; // "Ride another route": the next start screen opens on the routes

	ARidePlayerController* Controller() const;
	ARidePawn* Rider() const;
	void GoBack();
	void LeaveRider();
	bool NeedsSetUp() const; // the welcome hasn't been done: FTP, weight and max heart rate
	void FinishSetUp();
	void ReadWorkouts(float RiderFtp);
	void StepWorkout(int32 Step);
	FString DraftTitle() const;
	void SaveDraft();
	FString DefaultFocus() const;
	void MoveFocus(FVector2f Direction);
	const FHit* Find(const FString& Key) const;
	FVector2f ToFrame(const FGeometry& Geometry, FVector2D Screen) const;
	void Press(const FString& Key);

	void PaintStart(FPaintContext& C) const;
	void PaintRoutes(FPaintContext& C) const;
	void PaintWorkouts(FPaintContext& C) const;
	void PaintSensors(FPaintContext& C) const;
	void PaintSettings(FPaintContext& C) const;
	void PaintStats(FPaintContext& C) const;
	mutable TSharedPtr<FCustomChartMenu> CustomCharts;
	double ChartsOpened = 0;
	mutable float ChartsTop = -1;
	float PaintCustomCharts(FPaintContext& C, float X, float W, float Start, float Scroll, float Top, float Bottom) const;
	void TickCustomCharts(float DeltaTime);
	int32 ChartBenchFrames = 0;
	double ChartBenchSeconds = 0, ChartBenchPeak = 0;
	bool CustomChartKey(const FKeyEvent& Event);
	bool CustomChartChar(TCHAR Character);
	bool ChartNameTyping() const;
	bool CustomChartWheel(float Wheel);
	FCustomChartMenu& ChartMenu();
	void ChartFocus(const FString& Key);
	void OpenChartArrange();
	void BackChartEditor();
	void FinishChartAction();
	bool PaintChartEditor(FPaintContext& C) const;
	float* ChartEditorScroll() const;
	void PaintStatsAdvanced(FPaintContext& C, float Margin, float RightEdge, float TotalW, float ScrollTop,
	                        float ScrollBottom, float ScrollH, float ScrollY) const;
	void PaintPause(FPaintContext& C) const;
	// Settings > Strava (RideMenuStrava.cpp), and what's typed into its boxes: 1 the id, 2 the secret.
	void PaintStravaSettings(FPaintContext& C, float Left, float Right, float Y) const;
	void PasteText(FString& Into) const;
	FString StravaId, StravaSecret;
	int32 StravaField = 0;
	void PaintReview(FPaintContext& C) const;
	void PaintWorkoutDone(FPaintContext& C) const;
	void PaintWorkoutBuilder(FPaintContext& C) const;
	void PaintRouteBuilder(FPaintContext& C) const;
	void PaintFirstLaunchQuality(FPaintContext& C) const;
	void PaintSetUp(FPaintContext& C) const; // the first run's welcome: FTP, weight, max heart rate
	// One of the rider's sliders (RiderSlides: weight, FTP, max heart rate, bike) at X..X+Wd.
	void PaintRiderSlider(FPaintContext& C, int32 Which, float X, float Cy, float Wd) const;

	void PaintNoTrainer(FPaintContext& C) const; // StartRide's warning
	bool bNoTrainer = false;       // the warning is up
	bool bNoTrainerWaived = false; // "Ride anyway" was chosen this session

	// Shared confirmation for saved rides and custom workouts.
	void AskDeleteRide(int32 Entry, const FString& File);
	void AskDeleteWorkout(const Veloverse::FWorkout& Workout);
	bool IsRidingWorkout(const std::string& SourceFile) const;
	bool ConfirmDeleteWorkout();
	void OpenDeleteConfirm();
	void ClearDeleteConfirm();
	void CancelDelete();
	bool ConfirmDelete();
	void PaintDeleteConfirm(FPaintContext& C) const;
	bool bConfirmDelete = false;
	int32 PendingDeleteEntry = INDEX_NONE;
	FString PendingDeleteFile, PendingDeleteName, PendingDeleteWhen, PendingDeleteDistance;

	// The rider's goal (RideMenuGoal.cpp). bGoalEditor: the editor is up, over the start screen.
	bool bGoalEditor = false;
	std::vector<Veloverse::FGoalRide> GoalRides(const FString* Skip = nullptr) const; // from History
	void ReviewGoal(int32 Kept);
	float PaintGoalCard(FPaintContext& C, float X, float Y, float Wd) const; // returns its height
	void PaintGoalEditor(FPaintContext& C) const;
	void OpenGoalEditor();
	void CloseGoalEditor();
	void SetGoal(const Veloverse::FRideGoal& Goal);

	// The power panel's stats (RideMenuPanel.cpp). PickingSlot: the slot the chooser is up for.
	int32 PickingSlot = INDEX_NONE;
	FString PickedFrom; // the focus to go back to
	void ClosePanelPicker();
	void SetPanelSlot(int32 Slot, int32 Stat);
	void SetPanelPower3s(bool b3s);
	void PaintEditablePanel(FPaintContext& C, const VeloversePanel::FPlace& At, float K) const;
	void PaintPanelSettings(FPaintContext& C, float Left, float Right, float Y) const;
	void PaintPanelPicker(FPaintContext& C) const;

	bool bFirstLaunchQuality = false;
	FString FirstLaunchGpu;
	int32 FirstLaunchLevel = 2;
	float FirstLaunchClock = 0.f;
	void PaintHeader(FPaintContext& C, const FString& Title) const;
};
