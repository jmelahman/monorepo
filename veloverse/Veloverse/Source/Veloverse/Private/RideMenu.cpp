// The menu's state and input, and the numbers its pages draw: each route's survey, the island map,
// the stats from the saved rides, and a ride's review. RideMenuPages.cpp paints the pages.
#include "RideMenu.h"
#include "WorkoutDelete.h"

#include "Blueprint/WidgetTree.h"
#include "Components/BackgroundBlur.h"
#include "ContentStreaming.h"
#include "Dom/JsonObject.h"
#include "Engine/GameViewportClient.h"
#include "HAL/IConsoleManager.h"
#include "Engine/Texture2D.h"
#include "Engine/World.h"
#include "Framework/Application/SlateApplication.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformProcess.h"
#include "ImageUtils.h"
#include "Misc/ConfigCacheIni.h"
#include "Misc/FileHelper.h"
#include "Misc/PackageName.h"
#include "Misc/Paths.h"
#include "RHI.h"
#include "RideMenuStyle.h"
#include "RidePawn.h"
#include "RidePlayerController.h"
#include "RideTrack.h"
#include "WorkshopProvider.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"
#include "ShaderPipelineCache.h"
#include "Units.h"
#include "UnrealClient.h"
#include "WorldPartition/WorldPartitionSubsystem.h"

using namespace VeloverseMenu;

bool URideMenu::bRoutesNext = false;

// ---- Lifecycle -----------------------------------------------------------------------------------

void URideMenu::NativeOnInitialized()
{
	Super::NativeOnInitialized();
	SetIsFocusable(true);
	SetVisibility(ESlateVisibility::Visible); // the clicks land on the menu itself
	if (!GConfig->GetString(TEXT("/Script/EngineSettings.GeneralProjectSettings"), TEXT("ProjectVersion"), Version,
	                        GGameIni) ||
	    Version.IsEmpty())
	{
		Version = TEXT("dev");
	}
	ReadMap();
}

TSharedRef<SWidget> URideMenu::RebuildWidget()
{
	// The world blurred behind the pages: the only widget, so NativePaint draws everything else.
	if (WidgetTree && !WidgetTree->RootWidget)
	{
		Blur = WidgetTree->ConstructWidget<UBackgroundBlur>(UBackgroundBlur::StaticClass(), TEXT("Blur"));
		Blur->SetBlurStrength(0.f);
		WidgetTree->RootWidget = Blur;
	}
	return Super::RebuildWidget();
}

ARidePlayerController* URideMenu::Controller() const { return Cast<ARidePlayerController>(GetOwningPlayer()); }

const Veloverse::FMapDef& URideMenu::CurrentMap() const
{
	const ARidePawn* Pawn = Rider();
	return Pawn ? Pawn->CurrentMap() : Veloverse::Maps::DefaultMap();
}

ARidePawn* URideMenu::Rider() const
{
	const ARidePlayerController* Player = Controller();
	return Player ? Player->Rider() : nullptr;
}

void URideMenu::NativeTick(const FGeometry& Geometry, float DeltaTime)
{
	Super::NativeTick(Geometry, DeltaTime);
	TickCustomCharts(DeltaTime);
	Freeze(DeltaTime);
	MakeKitTiles();
	if (Dragging != TEXT("kitview"))
	{
		KitDragShare = NotDragging; // the next drag starts from wherever it's picked up
	}
	// What the menu costs, every 10 s: the frame and the GPU's share of it.
	CostClock += DeltaTime;
	++CostFrames;
	CostGpu += FPlatformTime::ToMilliseconds(RHIGetGPUFrameCycles());
	if (CostClock >= 10.f)
	{
		const ARidePawn* Pawn = Rider();
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE menu frame %.1f ms, gpu %.1f ms, %s (wanted %d, started %d, backdrop %d, settled %.0f s, quiet %.0f s, "
		            "streaming %d, compiling %u, asked %d)"),
		       1000.f * CostClock / CostFrames, CostGpu / CostFrames, bFrozen ? TEXT("still") : TEXT("live"),
		       StillWanted(), Pawn && Pawn->bStarted, Pawn && Pawn->bOnBackdrop, SettleClock, QuietClock,
		       IStreamingManager::Get().GetNumWantingResources(), FShaderPipelineCache::NumPrecompilesRemaining(),
		       bStillAsked);
		CostClock = CostGpu = 0.f;
		CostFrames = 0;
	}
	if (bDemoCycleWorkouts && Current == ERideMenuPage::Workouts && Workouts.Num() >= 4)
	{
		// Lock directly to ARidePawn's captured clip frame so frame 0 always starts at the top
		// option (Sweet spot 3x10) and holds ~1.0 s per workout at both 30 fps and 60 fps.
		if (const ARidePawn* Pawn = Rider())
		{
			const int32 Total = FMath::Max(1, Pawn->ClipFrameTotal());
			const float Frac = static_cast<float>(Pawn->ClipFrameIndex()) / static_cast<float>(Total);
			WorkoutSelected = FMath::Clamp(static_cast<int32>(Frac * 2.5f), 0, 2);
		}
	}
	if (bNoTrainer)
	{
		Invalidate(EInvalidateWidgetReason::Paint); // its status follows the trainer's search
	}
	if (bFirstLaunchQuality)
	{
		FirstLaunchClock += DeltaTime;
		if (FirstLaunchClock < 2.2f)
		{
			Invalidate(EInvalidateWidgetReason::Paint);
		}
	}
	if (IoStatusTimer > 0.f)
	{
		IoStatusTimer = FMath::Max(0.f, IoStatusTimer - DeltaTime);
		if (IoStatusTimer <= 0.f)
		{
			IoStatus.Reset();
		}
	}
	RefreshClock += DeltaTime;
	if (RefreshClock < 0.25f)
	{
		return;
	}
	RefreshClock = 0.f;
	// The menu can open before the rider has read its routes and trainer, so it keeps catching up.
	if (ARidePawn* Pawn = Rider())
	{
		if (Pawn->Ftp != WorkoutsFtp)
		{
			ReadWorkouts(Pawn->Ftp);
		}
		if (LoadedMapId != UTF8_TO_TCHAR(CurrentMap().Id))
		{
			NetMap.Reset();
			ReadMap();
		}
		if (Surveys.Num() != Pawn->Routes.Num() && (Current == ERideMenuPage::Start || Current == ERideMenuPage::Routes))
		{
			SurveyRoutes();
		}
		if (Pawn->SharedRoutesVersion != SeenSharedRoutesVersion)
		{
			SeenSharedRoutesVersion = Pawn->SharedRoutesVersion;
			SurveyRoutes();
			ReconcilePendingSelection(Pawn);
			if (Current == ERideMenuPage::Routes || Current == ERideMenuPage::ShareRoute)
			{
				Invalidate(EInvalidateWidgetReason::Paint);
			}
		}
	}
}

void URideMenu::Show(ERideMenuPage Page)
{
	ARidePawn* Pawn = Rider();
	// "Ride another route" reloads the level; its start screen opens on the routes.
	if (Page == ERideMenuPage::Start && bRoutesNext)
	{
		bRoutesNext = false;
		Page = ERideMenuPage::Routes;
	}
	if ((Page == ERideMenuPage::Settings || Page == ERideMenuPage::Sensors) && Page != Current &&
	    Current != ERideMenuPage::Settings && Current != ERideMenuPage::Sensors)
	{
		// Back from the Kit page that Settings opened, Settings still returns to where it came from.
		if (Current != ERideMenuPage::Kit)
		{
			Back = Current;
		}
		else if (KitBack != ERideMenuPage::Settings)
		{
			Back = KitBack;
		}
	}
	if (Page == ERideMenuPage::Kit && Current != ERideMenuPage::Kit)
	{
		KitBack = Current == ERideMenuPage::Settings ? ERideMenuPage::Settings : ERideMenuPage::Start;
		KitScroll = 0.f;
		KitTab = ERideKitTab::Rider;
		KitJump = INDEX_NONE;
		bKitByFocus = false;
		KitSettled = {};
		KitScrollFocus.Reset();
		FMemory::Memzero(KitTops);
	}
	if (Page == ERideMenuPage::Summary && Current != ERideMenuPage::Summary && Pawn && Pawn->bStarted)
	{
		ReviewJustRidden(); // a ride's own end; reviews from the stats are loaded before they show
	}
	if (Page == ERideMenuPage::Stats || Page == ERideMenuPage::Start)
	{
		ReadHistory();
		SurveyRoutes();
		WorkOutStats();
	}
	if (Page == ERideMenuPage::Routes)
	{
		if (Pawn)
		{
			Pawn->FlushSharedRoutesRefresh();
			SeenSharedRoutesVersion = Pawn->SharedRoutesVersion;
		}
		SurveyRoutes();
		SetPendingRoute(Pawn ? Pawn->RouteIndex() : INDEX_NONE);
		PendingStart = Pawn && !Pawn->IsOffRoute() ? FMath::Max(0, Pawn->StartIndex()) : 0;
		bPendingReverse = Pawn ? Pawn->bRouteReversed : false;
		PendingCompany.Reset();
		PreviewReversedTrack = nullptr;
		PreviewReversedFor = INDEX_NONE;
		RouteListScrollFor = INDEX_NONE; // open on the chosen route
		if (Pawn && Pawn->IsSharedRoute(Pawn->RouteIndex()) && VeloverseWorkshop::Provider())
		{
			RouteTab = 2;
			SelectPendingShared(Pawn->SharedRouteIndexFor(Pawn->RouteIndex()));
		}
		else
		{
			RouteTab = Pawn && Pawn->IsCustomRoute(Pawn->RouteIndex()) ? 1 : 0;
			ClearPendingShared();
		}
	}
	if (Page == ERideMenuPage::Workouts)
	{
		SurveyRoutes();
		if (Pawn)
		{
			ReadWorkouts(Pawn->Ftp);
			WorkoutModeChoice = static_cast<int32>(Pawn->WorkoutMode);
			WorkoutBiasChoice = Pawn->WorkoutBias;
		}
		WorkoutListScroll = 0.f;
		WorkoutScrollFocus.Reset();
	}
	if (Page == ERideMenuPage::WorkoutDone)
	{
		WorkoutDoneScroll = 0.f;
	}
	bDraftNaming = false;
	bRouteNaming = false;
	bShareNaming = false;
	StravaField = 0;
	StravaSecret.Reset();
	PickingSlot = INDEX_NONE;
	bGoalEditor = false;
	bNoTrainer = false; // a warning goes with the page it was on
	ClearDeleteConfirm();
	if (Pawn && Pawn->bStarted)
	{
		Pawn->bPaused = (Page != ERideMenuPage::Routes);
	}
	Current = Page;
	Hover.Reset();
	Dragging.Reset();
	Focus = DefaultFocus();
	TakeWidget(); // builds the blur on first use
	BlurWanted = Page == ERideMenuPage::Start ? 0.f : Page == ERideMenuPage::Pause ? 8.f : 18.f;
	ApplyBlur();
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::SetTab(ERideSettingsTab Now)
{
	if (Now == ERideSettingsTab::Kit)
	{
		Show(ERideMenuPage::Kit);
		return;
	}
	Tab = Now;
	PickingSlot = INDEX_NONE;
	StravaField = 0;
	StravaSecret.Reset();
	Focus = DefaultFocus();
}

// The keys' first stop on each page.
FString URideMenu::DefaultFocus() const
{
	switch (Current)
	{
	case ERideMenuPage::Start: return NeedsSetUp() ? TEXT("weight") : TEXT("ride");
	case ERideMenuPage::Routes: return TEXT("start");
	case ERideMenuPage::Workouts: return TEXT("wk_start");
	case ERideMenuPage::Sensors: return TEXT("routes");
	case ERideMenuPage::Settings:
		return FString::Printf(TEXT("tab%d"), static_cast<int32>(Tab));
	case ERideMenuPage::Kit: return FString::Printf(TEXT("kittab%d"), static_cast<int32>(KitTab));
	case ERideMenuPage::Stats: return TEXT("back");
	case ERideMenuPage::Pause:
	{
		const ARidePawn* Pawn = Rider();
		return Pawn && Pawn->bFinished ? TEXT("review") : TEXT("resume");
	}
	case ERideMenuPage::Summary: return TEXT("home");
	case ERideMenuPage::WorkoutDone: return TEXT("wk_keep");
	case ERideMenuPage::WorkoutBuilder: return TEXT("wb_save");
	case ERideMenuPage::RouteBuilder: return RouteStops.IsEmpty() ? TEXT("rb_name") : TEXT("rb_save");
	case ERideMenuPage::ShareRoute: return TEXT("share_submit");
	}
	return FString();
}

void URideMenu::GoBack()
{
	if (bConfirmDelete)
	{
		CancelDelete();
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	if (bGoalEditor)
	{
		CloseGoalEditor();
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	if (PickingSlot != INDEX_NONE)
	{
		ClosePanelPicker();
		Invalidate(EInvalidateWidgetReason::Paint);
		return;
	}
	switch (Current)
	{
	case ERideMenuPage::Start: break;
	case ERideMenuPage::Routes:
		// Picked from the dock mid-ride: back is back to the road.
		if (const ARidePawn* Pawn = Rider(); Pawn && Pawn->bStarted && !Pawn->bFinished)
		{
			Controller()->Resume();
			break;
		}
		Show(ERideMenuPage::Start);
		break;
	case ERideMenuPage::Workouts: Show(ERideMenuPage::Start); break;
	case ERideMenuPage::Stats: Show(ERideMenuPage::Start); break;
	case ERideMenuPage::Sensors: Show(Back); break;
	case ERideMenuPage::Kit: Show(KitBack); break;
	case ERideMenuPage::Settings:
		if (Tab == ERideSettingsTab::Rider)
		{
			LeaveRider();
		}
		else
		{
			Show(Back);
		}
		break;
	case ERideMenuPage::Pause:
		if (const ARidePawn* Pawn = Rider(); Pawn && !Pawn->bFinished)
		{
			Controller()->Resume();
		}
		break;
	case ERideMenuPage::Summary:
		if (bFromStats)
		{
			Show(ERideMenuPage::Stats);
		}
		else if (const ARidePawn* Pawn = Rider(); Pawn && Pawn->bStarted)
		{
			Controller()->Restart();
		}
		else
		{
			Show(ERideMenuPage::Start);
		}
		break;
	case ERideMenuPage::WorkoutDone:
		if (ARidePawn* Pawn = Rider())
		{
			Pawn->EndWorkout();
		}
		Controller()->Resume();
		break;
	case ERideMenuPage::WorkoutBuilder: Show(ERideMenuPage::Workouts); break; // the draft is kept for next time
	case ERideMenuPage::RouteBuilder:
		if (bReturnToShare && ShareCustomLocalId != 0)
		{
			const uint64 BackId = ShareCustomLocalId;
			EditingCustomLocalId = 0;
			bReturnToShare = false;
			OpenSharePageForId(BackId);
		}
		else
		{
			EditingCustomLocalId = 0;
			bReturnToShare = false;
			Show(ERideMenuPage::Routes); // and so are the stops
		}
		break;
	case ERideMenuPage::ShareRoute:
		Show(ERideMenuPage::Routes);
		RouteTab = 1;
		if (const ARidePawn* Pawn = Rider())
		{
			const int32 Idx = Pawn->CustomRouteIndexForLocalId(ShareCustomLocalId);
			if (Idx != INDEX_NONE)
			{
				const URideTrack* Tr = Pawn->CustomRoutes[Idx].Track.Get();
				SetPendingRoute(Tr ? Pawn->Routes.IndexOfByKey(Tr) : PendingRoute);
			}
		}
		break;
	}
}

void URideMenu::LeaveRider()
{
	Show(Back);
}

bool URideMenu::NeedsSetUp() const
{
	const ARidePawn* Pawn = Rider();
	return Pawn ? !Pawn->Profile.bSetUp : !FRideProfile::Saved();
}

// The welcome is done: the rider's values as they stand are kept, and it won't show again.
void URideMenu::FinishSetUp()
{
	if (ARidePawn* Pawn = Rider(); Pawn && !Pawn->Profile.bSetUp)
	{
		FRideProfile Changed = Pawn->Profile;
		Changed.bSetUp = true;
		Pawn->SetProfile(Changed);
		UE_LOG(LogTemp, Display, TEXT("RIDE first run: set up at FTP %.0f W, %.1f kg, max HR %d"), Changed.Ftp,
		       Changed.WeightKg, Changed.MaxHeartRate);
	}
	Focus = DefaultFocus(); // the start screen's, now the welcome has gone
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::ReadWorkouts(float RiderFtp)
{
	WorkoutsFtp = RiderFtp;
	Workouts = ARidePawn::WorkoutLibrary(RiderFtp);
}

void URideMenu::OpenBuilder(const Veloverse::FWorkout* From)
{
	using namespace Veloverse;
	if (From)
	{
		Draft = WorkoutDraft::FromWorkout(*From);
		DraftName = UTF8_TO_TCHAR(From->Name.c_str()) + FString(TEXT(" (mine)"));
	}
	else if (Draft.empty())
	{
		Draft = {WorkoutDraft::Make(EDraftKind::WarmUp), WorkoutDraft::Make(EDraftKind::Intervals),
		         WorkoutDraft::Make(EDraftKind::CoolDown)};
		DraftName.Reset();
	}
	DraftSelected = FMath::Clamp(DraftSelected, 0, FMath::Max(static_cast<int32>(Draft.size()) - 1, 0));
	if (From)
	{
		DraftSelected = 0;
	}
	Show(ERideMenuPage::WorkoutBuilder);
}

FString* URideMenu::Typing()
{
	if (Current == ERideMenuPage::WorkoutBuilder && bDraftNaming)
	{
		return &DraftName;
	}
	if (Current == ERideMenuPage::RouteBuilder && bRouteNaming)
	{
		return &RouteName;
	}
	if (Current == ERideMenuPage::ShareRoute && bShareNaming)
	{
		return &ShareName;
	}
	if (Current == ERideMenuPage::Settings && Tab == ERideSettingsTab::Strava && StravaField != 0)
	{
		return StravaField == 1 ? &StravaId : &StravaSecret;
	}
	return nullptr;
}

FVector2f URideMenu::OnMap(const FVector& Cm) const
{
	return MapScale > 0.f ? FVector2f(Cm.X * MapScale + MapX0, Cm.Y * MapScale + MapY0)
	                      : FVector2f(Cm.X / 100.f, Cm.Y / 100.f);
}

void URideMenu::OpenRouteBuilder()
{
	ARidePawn* Pawn = Rider();
	const URideTrack* Net = Pawn ? Pawn->RoadGraphTrack() : nullptr;
	if (!Net)
	{
		return;
	}
	if (NetMap.IsEmpty())
	{
		for (const FRideNetRoad& Road : Net->NetRoads)
		{
			TArray<FVector2f>& Line = NetMap.AddDefaulted_GetRef();
			for (int32 I = Road.First; I < Road.First + Road.Count; I += 25)
			{
				Line.Add(OnMap(Net->NetPoints[I]));
			}
			if (Road.Count > 0)
			{
				Line.Add(OnMap(Net->NetPoints[Road.First + Road.Count - 1]));
			}
		}
	}
	// Stops the network no longer has (a level rebuilt since) are dropped.
	RouteStops.RemoveAll([Pawn](const FString& Id) { return !Pawn->RoadNetwork().Node(TCHAR_TO_UTF8(*Id)); });
	PlanDraftRoute();
	Show(ERideMenuPage::RouteBuilder);
}

void URideMenu::PlanDraftRoute()
{
	RoutePreview = FRoutePreview();
	HoverPinId.Reset();
	bHoverValid = false;
	HoverMap.Reset();
	ARidePawn* Pawn = Rider();
	if (!Pawn || RouteStops.Num() < 2)
	{
		return;
	}
	// If there's no way, the first stop it can't get on to, so the page can say which.
	int32 Stuck = INDEX_NONE;
	const std::optional<Veloverse::FRouteLine> Line = Pawn->PlanRoute(RouteStops, bRouteLoop, &Stuck);
	if (!Line || Line->Points.size() < 2)
	{
		RoutePreview.Stuck = Stuck >= 1 ? Stuck : RouteStops.Num() - 1;
		RoutePreview.bNoWayHome = bRouteLoop && Pawn->PlanRoute(RouteStops, false).has_value();
		return;
	}
	FRoutePreview& R = RoutePreview;
	R.bOk = true;
	R.Km = static_cast<float>(Line->Metres / 1000.0);
	R.Climb = static_cast<float>(Line->Climb);
	const int32 N = static_cast<int32>(Line->Points.size());
	constexpr int32 Columns = 240;
	for (int32 I = 0; I < Columns; ++I)
	{
		const float H = static_cast<float>(Line->Points[FMath::Min(N - 1, I * (N - 1) / (Columns - 1))].Z);
		R.Heights.Add(H);
		R.Highest = FMath::Max(R.Highest, H);
	}
	for (const auto& [Name, Metres] : Line->Stretches)
	{
		const Veloverse::FMapDef& Map = CurrentMap();
		const FString Island = UTF8_TO_TCHAR(Name.c_str());
		const FString Shown = IslandColour(Island, Map) == Muted ? FString(UTF8_TO_TCHAR(Map.FallbackRegion)) : Island;
		if (R.Islands.IsEmpty() || R.Islands.Last().Value != Shown)
		{
			R.Islands.Add({FMath::Clamp(static_cast<float>(Metres / FMath::Max(Line->Metres, 1.0)), 0.f, 1.f), Shown});
		}
	}
	if (!R.Islands.IsEmpty())
	{
		R.Islands[0].Key = 0.f;
	}
	for (int32 I = 0; I < N; I += 25)
	{
		const Veloverse::FPoint3& Pt = Line->Points[I];
		R.Map.Add(OnMap(FVector(Pt.X * 100.0, Pt.Y * 100.0, 0.0)));
	}
	const Veloverse::FPoint3& Last = bRouteLoop ? Line->Points[0] : Line->Points[N - 1];
	R.Map.Add(OnMap(FVector(Last.X * 100.0, Last.Y * 100.0, 0.0)));
	for (const double At : Line->StopMetres)
	{
		R.StopShares.Add(static_cast<float>(At / FMath::Max(Line->Metres, 1.0)));
	}
}

// The name typed, or one from the stops: "Harbour Quay loop", or "Harbour Quay to Vael Bridgehead".
FString URideMenu::RouteTitle() const
{
	const FString Typed = RouteName.TrimStartAndEnd();
	if (!Typed.IsEmpty())
	{
		return Typed;
	}
	ARidePawn* Pawn = Rider();
	auto NameOf = [Pawn](const FString& Id)
	{
		const Veloverse::FNetNode* N = Pawn ? Pawn->RoadNetwork().Node(TCHAR_TO_UTF8(*Id)) : nullptr;
		return N ? FString(UTF8_TO_TCHAR(N->Name.c_str())) : Id;
	};
	if (RouteStops.IsEmpty())
	{
		return TEXT("My route");
	}
	if (RouteStops.Num() < 2)
	{
		return NameOf(RouteStops[0]) + (bRouteLoop ? TEXT(" loop") : TEXT(""));
	}
	if (bRouteLoop)
	{
		return NameOf(RouteStops[0]) + TEXT(" loop");
	}
	return NameOf(RouteStops[0]) + TEXT(" to ") + NameOf(RouteStops.Last());
}

void URideMenu::SaveRouteDraft(bool bStartRide)
{
	ARidePawn* Pawn = Rider();
	if (!Pawn || !RoutePreview.bOk)
	{
		return;
	}
	int32 Index = INDEX_NONE;
	const uint64 EditedLocalId = EditingCustomLocalId;
	const bool bBackToShare = bReturnToShare;
	EditingCustomLocalId = 0;
	bReturnToShare = false;
	if (EditedLocalId != 0)
	{
		const int32 FoundIdx = Pawn->CustomRouteIndexForLocalId(EditedLocalId);
		if (FoundIdx != INDEX_NONE && Pawn->IsRouteBeingRidden(Pawn->CustomRoutes[FoundIdx].Track.Get()))
		{
			Pawn->ShareStates.Add(
			    EditedLocalId, {false, true, false, TEXT("Finish or change route before editing this route.")});
			SetIoStatus(TEXT("Finish or change route before editing this route."));
			if (bBackToShare && VeloverseWorkshop::Provider())
			{
				OpenSharePageForId(EditedLocalId);
			}
			else
			{
				Show(ERideMenuPage::Routes);
				RouteTab = 1;
			}
			return;
		}
		if (Pawn->UpdateCustomRouteByLocalId(EditedLocalId, RouteTitle(), RouteStops, bRouteLoop))
		{
			const int32 UpdatedIdx = Pawn->CustomRouteIndexForLocalId(EditedLocalId);
			const URideTrack* Updated =
			    UpdatedIdx != INDEX_NONE ? Pawn->CustomRoutes[UpdatedIdx].Track.Get() : nullptr;
			Index = Updated ? Pawn->Routes.IndexOfByKey(Updated) : INDEX_NONE;
		}
	}
	else
	{
		Index = Pawn->AddCustomRoute(RouteTitle(), RouteStops, bRouteLoop);
	}
	if (Index == INDEX_NONE)
	{
		return;
	}
	SurveyRoutes();
	RouteStops.Reset();
	RouteName.Reset();
	RoutePreview = FRoutePreview();
	SetPendingRoute(Index);
	PendingStart = 0;
	if (bBackToShare && EditedLocalId != 0 && VeloverseWorkshop::Provider())
	{
		OpenSharePageForId(EditedLocalId);
		return;
	}
	if (bStartRide && !Pawn->bFinished && Controller())
	{
		Pawn->UseRoute(Index);
		Pawn->UseStart(0);
		Pawn->bStarted ? Controller()->Resume() : StartRide();
		return;
	}
	// Opening the page stages the route being ridden: stage the new one, on its tab, after it.
	Show(ERideMenuPage::Routes);
	SetPendingRoute(Index);
	PendingStart = 0;
	RouteTab = 1;
}

// The name typed, or one the blocks suggest: "4 x 5 min at 100%", or "45 min endurance".
FString URideMenu::DraftTitle() const
{
	using namespace Veloverse;
	const FString Typed = DraftName.TrimStartAndEnd();
	if (!Typed.IsEmpty())
	{
		return Typed;
	}
	for (const FDraftBlock& B : Draft)
	{
		if (B.Kind == EDraftKind::Intervals)
		{
			const FString On = B.OnSeconds < 60.0 ? FString::Printf(TEXT("%.0f s"), B.OnSeconds)
			                                       : FString::Printf(TEXT("%.0f min"), B.OnSeconds / 60.0);
			return FString::Printf(TEXT("%d x %s at %.0f%%"), B.Repeats, *On, B.Power * 100.0);
		}
	}
	const FWorkout W = WorkoutDraft::Expand("", Draft);
	return FString::Printf(TEXT("%.0f min %s"), W.Seconds() / 60.0,
	                       W.PeakShare() <= 0.6 ? TEXT("recovery") : W.PeakShare() < 0.8 ? TEXT("endurance") : TEXT("tempo"));
}

// Saved beside the imported workouts, so it's in the library from now on (and in other apps).
void URideMenu::SaveDraft()
{
	using namespace Veloverse;
	ARidePawn* Pawn = Rider();
	if (Draft.empty() || !Pawn)
	{
		return;
	}
	const FString Title = DraftTitle();
	const std::string Name = TCHAR_TO_UTF8(*Title);
	const FString Dir = ARidePawn::WorkoutsFolder();
	IFileManager::Get().MakeDirectory(*Dir, true);
	const FString Stem = UTF8_TO_TCHAR(WorkoutDraft::FileStem(Name).c_str());
	FString Path = Dir / Stem + TEXT(".zwo");
	for (int32 N = 2; IFileManager::Get().FileExists(*Path); ++N)
	{
		Path = Dir / FString::Printf(TEXT("%s %d.zwo"), *Stem, N);
	}
	const std::string Xml = WorkoutDraft::Zwo(Name, "Made in Veloverse's workout builder.", Draft);
	if (!FFileHelper::SaveStringToFile(UTF8_TO_TCHAR(Xml.c_str()), *Path, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't save the workout to %s"), *Path);
		return;
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE saved workout %s"), *Path);
	Draft.clear();
	DraftName.Reset();
	DraftSelected = 0;
	Show(ERideMenuPage::Workouts); // reads the library again
	WorkoutFilter = 0;
	const int32 At = Workouts.IndexOfByPredicate([&](const FWorkout& W) { return W.Name == Name; });
	WorkoutSelected = At == INDEX_NONE ? WorkoutSelected : At;
	Focus = TEXT("wk_start");
}

// Steps the start page's workout through none and the library.
void URideMenu::StepWorkout(int32 Step)
{
	ARidePawn* Pawn = Rider();
	if (!Pawn)
	{
		return;
	}
	int32 At = -1;
	if (Pawn->Workout.Active())
	{
		At = Workouts.IndexOfByPredicate([&](const Veloverse::FWorkout& W)
		                                 { return W.Name == Pawn->Workout.Workout().Name; });
	}
	const int32 Count = Workouts.Num() + 1;
	const int32 Next = ((At + 1 + Step) % Count + Count) % Count - 1;
	if (Next < 0)
	{
		Pawn->EndWorkout();
	}
	else
	{
		Pawn->StartWorkout(Workouts[Next]);
	}
}

// ---- Input ---------------------------------------------------------------------------------------

const URideMenu::FHit* URideMenu::Find(const FString& Key) const
{
	return Hits.FindByPredicate([&](const FHit& H) { return H.Key == Key; });
}

FVector2f URideMenu::ToFrame(const FGeometry& Geometry, FVector2D Screen) const
{
	return FVector2f(Geometry.AbsoluteToLocal(Screen)) / FMath::Max(Scale, 0.01f);
}

void URideMenu::Press(const FString& Key)
{
	if (const FHit* H = Find(Key); H && H->OnClick)
	{
		const TFunction<void()> Click = H->OnClick; // the hits are rebuilt if the click changes the page
		Click();
		Invalidate(EInvalidateWidgetReason::Paint);
	}
}

// The nearest hit that way: straight on counts for more than off to the side.
void URideMenu::MoveFocus(FVector2f Direction)
{
	const FHit* From = Find(Focus);
	if (!From)
	{
		Focus = DefaultFocus();
		if (!Find(Focus) && Hits.Num() > 0)
		{
			Focus = Hits[0].Key;
		}
		return;
	}
	const FVector2f Centre(From->X + From->W * 0.5f, From->Y + From->H * 0.5f);
	const FHit* Best = nullptr;
	const bool bKit = Current == ERideMenuPage::Kit;
	const bool bWorkouts = Current == ERideMenuPage::Workouts;
	const bool bInList = From->Section != INDEX_NONE;
	const bool bSidebar = From->Key.StartsWith(TEXT("kittab"));
	// A list tile out of the window.
	const auto Hidden = [](const FHit& H) { return H.Y + H.H <= H.ClipTop || H.Y >= H.ClipBottom; };
	if ((bKit || bWorkouts) && bInList && Direction.Y != 0.f)
	{
		// Up and down go a row at a time, on into the next section, never past a short row.
		float Nearest = TNumericLimits<float>::Max(), Off = Nearest;
		for (const FHit& H : Hits)
		{
			const float Ahead = (H.Y - From->Y) * Direction.Y;
			if (H.Section == INDEX_NONE || Ahead < 1.f)
			{
				continue;
			}
			const float Across = FMath::Abs(H.X - From->X);
			if (Ahead < Nearest - 1.f || (Ahead < Nearest + 1.f && Across < Off))
			{
				Nearest = FMath::Min(Nearest, Ahead);
				Off = Across;
				Best = &H;
			}
		}
		if (Best || Direction.Y > 0.f)
		{
			Focus = Best ? Best->Key : Focus;
			return;
		}
	}
	if (bKit && bSidebar && Direction.X > 0.f)
	{
		// Into the marked section, at its first tile in view.
		if (const FHit* First = Hits.FindByPredicate([&](const FHit& H)
		                                             { return H.Section == static_cast<int32>(KitTab) && !Hidden(H); }))
		{
			Focus = First->Key;
			return;
		}
	}
	float BestScore = TNumericLimits<float>::Max();
	for (const FHit& H : Hits)
	{
		if (H.Key == From->Key || (!H.OnClick && !H.OnDrag))
		{
			continue;
		}
		// From outside the list only what's in view can be reached, and the sidebar's up and down
		// stay in the sidebar.
		if ((bKit || bWorkouts) && H.Section != INDEX_NONE &&
		    ((!bInList && (Hidden(H) || (bSidebar && Direction.Y != 0.f))) || (bInList && Direction.Y != 0.f)))
		{
			continue;
		}
		// The gap between the boxes along the way, and the offset across it.
		const float Ahead = Direction.X != 0.f
			? (Direction.X > 0.f ? H.X - (From->X + From->W) : From->X - (H.X + H.W))
			: (Direction.Y > 0.f ? H.Y - (From->Y + From->H) : From->Y - (H.Y + H.H));
		if (Ahead < -FMath::Min(From->W, From->H) * 0.5f)
		{
			continue;
		}
		const FVector2f Other(H.X + H.W * 0.5f, H.Y + H.H * 0.5f);
		const float Across = Direction.X != 0.f ? FMath::Abs(Other.Y - Centre.Y) : FMath::Abs(Other.X - Centre.X);
		const float Score = FMath::Max(Ahead, 0.f) + 2.f * Across;
		if (Score < BestScore)
		{
			BestScore = Score;
			Best = &H;
		}
	}
	if (Best)
	{
		// Out of the list to the sidebar lands on the section being looked at.
		Focus = bKit && bInList && Best->Key.StartsWith(TEXT("kittab"))
		            ? FString::Printf(TEXT("kittab%d"), static_cast<int32>(KitTab))
		            : Best->Key;
	}
}

FReply URideMenu::NativeOnKeyDown(const FGeometry& Geometry, const FKeyEvent& Event)
{
	const FKey Key = Event.GetKey();
	if (bFirstLaunchQuality)
	{
		if (FirstLaunchClock >= 1.4f && (Key == EKeys::Enter || Key == EKeys::SpaceBar || Key == EKeys::Escape ||
		                                 Key == EKeys::Gamepad_FaceButton_Bottom || Key == EKeys::Gamepad_FaceButton_Right))
		{
			bFirstLaunchQuality = false;
			Invalidate(EInvalidateWidgetReason::Paint);
		}
		return FReply::Handled();
	}
	if (bNoTrainer && (Key == EKeys::Escape || Key == EKeys::Gamepad_FaceButton_Right))
	{
		bNoTrainer = false;
		Focus = DefaultFocus();
		Invalidate(EInvalidateWidgetReason::Paint);
		return FReply::Handled();
	}
	if (FString* Text = Typing())
	{
		// Typing the name: the letters come as characters, and these keys edit or leave it.
		if (Key == EKeys::BackSpace)
		{
			Text->LeftChopInline(1);
		}
		else if (Key == EKeys::Escape || Key == EKeys::Enter || Key == EKeys::Tab || Key == EKeys::Up ||
		         Key == EKeys::Down || Key == EKeys::Gamepad_FaceButton_Right)
		{
			bDraftNaming = false;
			bRouteNaming = false;
			bShareNaming = false;
			StravaField = 0;
			if (Key != EKeys::Escape && Key != EKeys::Enter && Key != EKeys::Gamepad_FaceButton_Right)
			{
				return NativeOnKeyDown(Geometry, Event);
			}
		}
		else if (Key == EKeys::V && Event.IsControlDown())
		{
			PasteText(*Text);
		}
		else
		{
			return FReply::Unhandled();
		}
		Invalidate(EInvalidateWidgetReason::Paint);
		return FReply::Handled();
	}
	if (CustomChartKey(Event)) return FReply::Handled();
	if (ChartNameTyping()) return FReply::Unhandled();
	if (Key == EKeys::Escape || Key == EKeys::P || Key == EKeys::Gamepad_Special_Right ||
	    Key == EKeys::Gamepad_FaceButton_Right || Key == EKeys::BackSpace)
	{
		GoBack();
		return FReply::Handled();
	}
	const bool bUp = Key == EKeys::Up || Key == EKeys::Gamepad_DPad_Up || Key == EKeys::Gamepad_LeftStick_Up;
	const bool bDown = Key == EKeys::Down || Key == EKeys::Gamepad_DPad_Down || Key == EKeys::Gamepad_LeftStick_Down;
	const bool bLeft = Key == EKeys::Left || Key == EKeys::Gamepad_DPad_Left || Key == EKeys::Gamepad_LeftStick_Left;
	const bool bRight =
		Key == EKeys::Right || Key == EKeys::Gamepad_DPad_Right || Key == EKeys::Gamepad_LeftStick_Right;
	const bool bPress = Key == EKeys::Enter || Key == EKeys::SpaceBar || Key == EKeys::Gamepad_FaceButton_Bottom;
	// The Kit page's previous and next section.
	const bool bBefore = Key == EKeys::PageUp || Key == EKeys::Gamepad_LeftShoulder;
	const bool bAfter = Key == EKeys::PageDown || Key == EKeys::Gamepad_RightShoulder;
	if (Current == ERideMenuPage::Kit && (bBefore || bAfter))
	{
		bKeys = true;
		SetKitTab(static_cast<ERideKitTab>(FMath::Clamp(static_cast<int32>(KitTab) + (bAfter ? 1 : -1), 0,
		                                                static_cast<int32>(ERideKitTab::Count) - 1)));
		return FReply::Handled();
	}
	if (!bUp && !bDown && !bLeft && !bRight && !bPress && Key != EKeys::Tab)
	{
		return Super::NativeOnKeyDown(Geometry, Event);
	}
	const bool bFirst = !bKeys;
	bKeys = true;
	if (!Find(Focus))
	{
		Focus = DefaultFocus();
		if (!Find(Focus) && Hits.Num() > 0)
		{
			Focus = Hits[0].Key;
		}
		if (!bPress)
		{
			return FReply::Handled(); // the first press shows where the focus is
		}
	}
	if (bFirst && !bPress)
	{
		return FReply::Handled();
	}
	const FHit* At = Find(Focus);
	if (bPress)
	{
		Press(Focus);
	}
	else if (Key == EKeys::Tab && !Hits.IsEmpty())
	{
		const int32 I = Hits.IndexOfByPredicate([&](const FHit& H) { return H.Key == Focus; });
		const int32 Step = Event.IsShiftDown() ? -1 : 1;
		Focus = Hits[(I + Step + Hits.Num()) % Hits.Num()].Key;
	}
	else if (bLeft && At && At->OnLeft)
	{
		const TFunction<void()> Left = At->OnLeft;
		Left();
	}
	else if (bRight && At && At->OnRight)
	{
		const TFunction<void()> Right = At->OnRight;
		Right();
	}
	else
	{
		MoveFocus(FVector2f(bLeft ? -1.f : bRight ? 1.f : 0.f, bUp ? -1.f : bDown ? 1.f : 0.f));
	}
	Invalidate(EInvalidateWidgetReason::Paint);
	return FReply::Handled();
}

FReply URideMenu::NativeOnKeyChar(const FGeometry& Geometry, const FCharacterEvent& Event)
{
	if (CustomChartChar(Event.GetCharacter())) return FReply::Handled();
	FString* Text = Typing();
	if (!Text)
	{
		return Super::NativeOnKeyChar(Geometry, Event);
	}
	const TCHAR Ch = Event.GetCharacter();
	if (Ch >= 32 && Ch != 127 && Text->Len() < 48)
	{
		Text->AppendChar(Ch);
		Invalidate(EInvalidateWidgetReason::Paint);
	}
	return FReply::Handled();
}

FReply URideMenu::NativeOnMouseButtonDown(const FGeometry& Geometry, const FPointerEvent& Event)
{
	if (Event.GetEffectingButton() != EKeys::LeftMouseButton)
	{
		return FReply::Handled();
	}
	Mouse = ToFrame(Geometry, Event.GetScreenSpacePosition());
	bKeys = false;
	for (int32 I = Hits.Num() - 1; I >= 0; --I)
	{
		const FHit& H = Hits[I];
		if (!H.Contains(Mouse))
		{
			continue;
		}
		Focus = H.Key;
		KitScrollFocus = H.Key; // what the mouse picked is in view already: don't scroll to it
		if (H.OnDrag)
		{
			Dragging = H.Key;
			const TFunction<void(float)> Drag = H.OnDrag;
			Drag((Mouse.X - H.X) / FMath::Max(H.W, 1.f));
			return FReply::Handled().CaptureMouse(TakeWidget());
		}
		if (H.OnClick)
		{
			Press(H.Key);
			return FReply::Handled();
		}
	}
	return FReply::Handled();
}

FReply URideMenu::NativeOnMouseButtonUp(const FGeometry& Geometry, const FPointerEvent& Event)
{
	if (!Dragging.IsEmpty())
	{
		Dragging.Reset();
		return FReply::Handled().ReleaseMouseCapture();
	}
	return FReply::Handled();
}

FReply URideMenu::NativeOnMouseMove(const FGeometry& Geometry, const FPointerEvent& Event)
{
	Mouse = ToFrame(Geometry, Event.GetScreenSpacePosition());
	if (!Dragging.IsEmpty())
	{
		if (const FHit* H = Find(Dragging); H && H->OnDrag)
		{
			const TFunction<void(float)> Drag = H->OnDrag;
			Drag((Mouse.X - H->X) / FMath::Max(H->W, 1.f));
		}
	}
	if (bKeys && Event.GetCursorDelta().SizeSquared() > 4.f)
	{
		bKeys = false; // the mouse is back in charge
	}
	return FReply::Handled();
}

FReply URideMenu::NativeOnMouseWheel(const FGeometry& Geometry, const FPointerEvent& Event)
{
	if (CustomChartWheel(Event.GetWheelDelta())) return FReply::Handled();
	if (bConfirmDelete)
	{
		return FReply::Handled();
	}
	if (Current == ERideMenuPage::Summary)
	{
		const FVector2f At = ToFrame(Geometry, Event.GetScreenSpacePosition());
		if (At.X < 368.f)
		{
			RidesFirst = FMath::Clamp(RidesFirst - FMath::RoundToInt32(Event.GetWheelDelta()), 0,
			                          FMath::Max(History.Num() - 1, 0));
		}
		else if (ReviewScrollMax > 0.f)
		{
			ReviewScroll = FMath::Clamp(ReviewScroll - Event.GetWheelDelta() * 72.f, 0.f, ReviewScrollMax);
		}
	}
	else if (Current == ERideMenuPage::Stats && StatsScrollMax > 0.f)
	{
		StatsScroll = FMath::Clamp(StatsScroll - Event.GetWheelDelta() * 72.f, 0.f, StatsScrollMax);
	}
	else if (Current == ERideMenuPage::Routes && RouteListScrollMax > 0.f)
	{
		RouteListScroll = FMath::Clamp(RouteListScroll - Event.GetWheelDelta() * 72.f, 0.f, RouteListScrollMax);
	}
	else if (Current == ERideMenuPage::Workouts && WorkoutListScrollMax > 0.f)
	{
		WorkoutListScroll = FMath::Clamp(WorkoutListScroll - Event.GetWheelDelta() * 72.f, 0.f, WorkoutListScrollMax);
	}
	else if (Current == ERideMenuPage::WorkoutDone && WorkoutDoneScrollMax > 0.f)
	{
		WorkoutDoneScroll = FMath::Clamp(WorkoutDoneScroll - Event.GetWheelDelta() * 72.f, 0.f, WorkoutDoneScrollMax);
	}
	else if (Current == ERideMenuPage::Kit)
	{
		ScrollKit(-Event.GetWheelDelta() * 72.f);
	}
	return FReply::Handled();
}

int32 URideMenu::NativePaint(const FPaintArgs& Args, const FGeometry& Geometry, const FSlateRect& Culling,
                             FSlateWindowElementList& Out, int32 Layer, const FWidgetStyle& Style,
                             bool bParentEnabled) const
{
	Layer = Super::NativePaint(Args, Geometry, Culling, Out, Layer, Style, bParentEnabled);
	const FVector2f Local = FVector2f(Geometry.GetLocalSize());
	if (Local.Y < 1.f)
	{
		return Layer;
	}
	Scale = Local.Y / 1080.f;
	PixelScale = Geometry.Scale;
	// What the mouse is over, from the last frame's hits; this frame's are made as it paints.
	Hover.Reset();
	for (int32 I = Hits.Num() - 1; I >= 0; --I)
	{
		if (Hits[I].Contains(Mouse) && (Hits[I].OnClick || Hits[I].OnDrag))
		{
			Hover = Hits[I].Key;
			break;
		}
	}
	Hits.Reset();
	const double Now = FPlatformTime::Seconds();
	const float Dt = FMath::Clamp(static_cast<float>(Now - LiftClock), 0.f, 0.1f);
	LiftClock = Now;
	for (auto It = Lifts.CreateIterator(); It; ++It)
	{
		if (It.Value() < 0.001f && It.Key() != Hover)
		{
			It.RemoveCurrent(); // settled: a hit with no entry is at rest
		}
	}
	const FPainter P{Geometry, Out, Layer, Scale};
	if (bFrozen)
	{
		P.Image(0.f, 0.f, Local.X / Scale, 1080.f, BlurWanted > 0.f ? &StillSoftBrush : &StillBrush);
	}
	ARidePawn* Pawn = Rider();
	const FLinearColor Accent = Pawn ? Pawn->Profile.Accent() : Hex(0xFFAD50);
	FPaintContext C{P, *const_cast<URideMenu*>(this), Pawn, Local.X / Scale, Accent, TextOn(Accent),
	                Now, Dt};
	switch (Current)
	{
	case ERideMenuPage::Start: PaintStart(C); break;
	case ERideMenuPage::Routes: PaintRoutes(C); break;
	case ERideMenuPage::Workouts: PaintWorkouts(C); break;
	case ERideMenuPage::Sensors: PaintSensors(C); break;
	case ERideMenuPage::Settings: PaintSettings(C); break;
	case ERideMenuPage::Stats: PaintStats(C); break;
	case ERideMenuPage::Pause: PaintPause(C); break;
	case ERideMenuPage::Summary: PaintReview(C); break;
	case ERideMenuPage::WorkoutDone: PaintWorkoutDone(C); break;
	case ERideMenuPage::WorkoutBuilder: PaintWorkoutBuilder(C); break;
	case ERideMenuPage::RouteBuilder: PaintRouteBuilder(C); break;
	case ERideMenuPage::ShareRoute: PaintShareRoute(C); break;
	case ERideMenuPage::Kit: PaintKit(C); break;
	}
	if (bNoTrainer)
	{
		Hits.Reset();
		PaintNoTrainer(C);
	}
	else if (bConfirmDelete)
	{
		Hits.Reset();
		PaintDeleteConfirm(C);
	}
	else if (PickingSlot != INDEX_NONE)
	{
		Hits.Reset();
		PaintPanelPicker(C);
	}
	else if (bGoalEditor)
	{
		Hits.Reset();
		PaintGoalEditor(C);
	}
	else if (bFirstLaunchQuality && Current == ERideMenuPage::Start)
	{
		Hits.Reset();
		PaintFirstLaunchQuality(C);
	}
	// A first run's welcome, over the start screen (after the graphics prompt) until it's done.
	else if (Current == ERideMenuPage::Start && NeedsSetUp())
	{
		Hits.Reset();
		PaintSetUp(C);
	}
	return P.Layer;
}

void URideMenu::ShowFirstLaunchQuality(const FString& GpuName, int32 Level)
{
	bFirstLaunchQuality = true;
	FirstLaunchGpu = GpuName.IsEmpty() ? TEXT("your GPU") : GpuName;
	FirstLaunchLevel = FMath::Clamp(Level, 0, 3);
	FirstLaunchClock = 0.f;
	Invalidate(EInvalidateWidgetReason::Paint);
}

// ---- The start screen's still -------------------------------------------------------------------

namespace
{
constexpr float StillBlur = 18.f; // the blur of every frozen page but the start's

UTexture2D* MakeStill(int32 W, int32 H, const TArray<FColor>& Pixels)
{
	const TConstArrayView64<uint8> Bytes(reinterpret_cast<const uint8*>(Pixels.GetData()), Pixels.Num() * sizeof(FColor));
	UTexture2D* Texture = UTexture2D::CreateTransient(W, H, PF_B8G8R8A8, NAME_None, Bytes);
	if (Texture)
	{
		Texture->SRGB = true; // the frame as it was shown, tone mapped
		Texture->Filter = TF_Bilinear;
		Texture->LODGroup = TEXTUREGROUP_UI;
		Texture->UpdateResource();
	}
	return Texture;
}

// One pass of a box blur Radius wide along a row or column of Count values, Stride apart.
void BoxPass(TArray<FVector3f>& Px, int32 First, int32 Count, int32 Stride, int32 Radius, TArray<FVector3f>& Line)
{
	Line.SetNumUninitialized(Count, EAllowShrinking::No);
	for (int32 I = 0; I < Count; ++I)
	{
		Line[I] = Px[First + I * Stride];
	}
	const float Inv = 1.f / (2 * Radius + 1);
	FVector3f Sum = FVector3f::ZeroVector;
	for (int32 I = -Radius; I <= Radius; ++I)
	{
		Sum += Line[FMath::Clamp(I, 0, Count - 1)];
	}
	for (int32 I = 0; I < Count; ++I)
	{
		Px[First + I * Stride] = Sum * Inv;
		Sum += Line[FMath::Min(I + Radius + 1, Count - 1)] - Line[FMath::Max(I - Radius, 0)];
	}
}

// The frame at a quarter size, box-blurred three times each way: close to Slate's BackgroundBlur at
// Strength, whose sigma is Strength pixels on a 1080-line screen.
TArray<FColor> Soften(int32 W, int32 H, const TArray<FColor>& In, float Strength, int32& OutW, int32& OutH)
{
	OutW = FMath::Max(W / 4, 1);
	OutH = FMath::Max(H / 4, 1);
	TArray<FVector3f> Px;
	Px.SetNumZeroed(OutW * OutH);
	for (int32 Y = 0; Y < OutH * 4 && Y < H; ++Y)
	{
		for (int32 X = 0; X < OutW * 4 && X < W; ++X)
		{
			const FColor& C = In[Y * W + X];
			Px[(Y / 4) * OutW + X / 4] += FVector3f(C.R, C.G, C.B) / 16.f;
		}
	}
	const float Sigma = Strength * H / 1080.f / 4.f;
	const int32 Radius = FMath::Max(1, FMath::RoundToInt32((FMath::Sqrt(4.f * Sigma * Sigma + 1.f) - 1.f) * 0.5f));
	TArray<FVector3f> Line;
	for (int32 Pass = 0; Pass < 3; ++Pass)
	{
		for (int32 Y = 0; Y < OutH; ++Y)
		{
			BoxPass(Px, Y * OutW, OutW, 1, Radius, Line);
		}
		for (int32 X = 0; X < OutW; ++X)
		{
			BoxPass(Px, X, OutH, OutW, Radius, Line);
		}
	}
	TArray<FColor> Out;
	Out.SetNumUninitialized(Px.Num());
	for (int32 I = 0; I < Px.Num(); ++I)
	{
		Out[I] = FColor(FMath::Clamp(FMath::RoundToInt32(Px[I].X), 0, 255), FMath::Clamp(FMath::RoundToInt32(Px[I].Y), 0, 255),
		                 FMath::Clamp(FMath::RoundToInt32(Px[I].Z), 0, 255), 255);
	}
	return Out;
}
} // namespace

void URideMenu::NativeDestruct()
{
	Thaw(); // the ride, or a level change: the world draws again
	DropKitTiles();
	Super::NativeDestruct();
}

bool URideMenu::StillWanted() const
{
	int32 On = 1;
	FParse::Value(FCommandLine::Get(), TEXT("RideMenuFreeze="), On);
	const ARidePawn* Pawn = Rider();
	// Paused before the ride the camera stands still, on the backdrop or at the route's start. The
	// settings show their changes in the world, and the kit's preview is drawn along with it.
	return On != 0 && IsInViewport() && Pawn && !Pawn->bStarted && Current != ERideMenuPage::Settings &&
	       Current != ERideMenuPage::Kit;
}

void URideMenu::ApplyBlur()
{
	if (Blur)
	{
		Blur->SetBlurStrength(bFrozen ? 0.f : BlurWanted); // a frozen page paints its blurred still
	}
}

void URideMenu::Freeze(float DeltaTime)
{
	UWorld* World = GetWorld();
	UGameViewportClient* View = World ? World->GetGameViewport() : nullptr;
	if (!View || !View->Viewport)
	{
		return;
	}
	if (!StillWanted() || (bFrozen && View->Viewport->GetSizeXY() != StillSize))
	{
		Thaw(); // a resized window takes a new still once it settles
		return;
	}
	if (bFrozen || bStillAsked)
	{
		return;
	}
	// Settled: nothing streaming in or compiling for 3 s, after at least 4 s here and at most 40.
	SettleClock += DeltaTime;
	UWorldPartitionSubsystem* Partition = World->GetSubsystem<UWorldPartitionSubsystem>();
	const bool bBusy = IStreamingManager::Get().GetNumWantingResources() > 0 ||
	                   FShaderPipelineCache::NumPrecompilesRemaining() > 0 ||
	                   (Partition && !Partition->IsAllStreamingCompleted());
	QuietClock = bBusy ? 0.f : QuietClock + DeltaTime;
	if (SettleClock < 4.f || (QuietClock < 3.f && SettleClock < 40.f) || FScreenshotRequest::IsScreenshotRequested())
	{
		return;
	}
	// The world without the menu, from the viewport: with the delegate bound nothing is saved.
	bStillAsked = true;
	StillShot = UGameViewportClient::OnScreenshotCaptured().AddUObject(this, &URideMenu::TookStill);
	FScreenshotRequest::RequestScreenshot(FString(), false, false);
}

void URideMenu::TookStill(int32 W, int32 H, const TArray<FColor>& Pixels)
{
	UGameViewportClient::OnScreenshotCaptured().Remove(StillShot);
	bStillAsked = false;
	UWorld* World = GetWorld();
	UGameViewportClient* View = World ? World->GetGameViewport() : nullptr;
	if (!View || !StillWanted() || W <= 0 || H <= 0 || Pixels.Num() != W * H)
	{
		SettleClock = QuietClock = 0.f;
		return;
	}
	int32 SoftW, SoftH;
	const TArray<FColor> Blurred = Soften(W, H, Pixels, StillBlur, SoftW, SoftH);
	Still = MakeStill(W, H, Pixels);
	StillSoft = MakeStill(SoftW, SoftH, Blurred);
	if (!Still || !StillSoft)
	{
		return;
	}
	StillBrush.SetResourceObject(Still);
	StillBrush.ImageSize = FVector2D(W, H);
	StillSoftBrush.SetResourceObject(StillSoft);
	StillSoftBrush.ImageSize = FVector2D(SoftW, SoftH);
	StillSize = FIntPoint(W, H);
	bFrozen = true;
	View->bDisableWorldRendering = true;
	// With nothing but the menu to draw the frame rate would run to hundreds: 60 is plenty.
	if (IConsoleVariable* Cap = IConsoleManager::Get().FindConsoleVariable(TEXT("t.MaxFPS")))
	{
		CapBefore = Cap->GetFloat();
		Cap->Set(60.f, ECVF_SetByCode);
	}
	ApplyBlur();
	UE_LOG(LogTemp, Display, TEXT("RIDE menu still %dx%d after %.1f s: the world stops drawing"), W, H, SettleClock);
}

void URideMenu::Thaw()
{
	SettleClock = QuietClock = 0.f;
	if (!bFrozen)
	{
		return;
	}
	bFrozen = false;
	if (UGameViewportClient* View = GetWorld() ? GetWorld()->GetGameViewport() : nullptr)
	{
		View->bDisableWorldRendering = false;
	}
	if (IConsoleVariable* Cap = IConsoleManager::Get().FindConsoleVariable(TEXT("t.MaxFPS")))
	{
		Cap->Set(CapBefore, ECVF_SetByCode);
	}
	StillBrush.SetResourceObject(nullptr);
	StillSoftBrush.SetResourceObject(nullptr);
	Still = nullptr;
	StillSoft = nullptr;
	ApplyBlur();
	UE_LOG(LogTemp, Display, TEXT("RIDE menu still dropped: the world draws again"));
}

// ---- The routes ----------------------------------------------------------------------------------

void URideMenu::ReadMap()
{
	const Veloverse::FMapDef& Map = CurrentMap();
	LoadedMapId = UTF8_TO_TCHAR(Map.Id);
	MapLabels.Reset();
	MapTexture = nullptr;
	MapScale = 0.f;
	const FString ContentDir = FPaths::ProjectContentDir();
	if (!Map.MenuMapJson || !Map.MenuMapJson[0] || !Map.MenuMapImage || !Map.MenuMapImage[0])
	{
		return;
	}
	const FString JsonPath = ContentDir / UTF8_TO_TCHAR(Map.MenuMapJson);
	const FString ImagePath = ContentDir / UTF8_TO_TCHAR(Map.MenuMapImage);
	FString Json;
	TSharedPtr<FJsonObject> Meta;
	if (!FFileHelper::LoadFileToString(Json, *JsonPath) ||
	    !FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Json), Meta) || !Meta)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE menu: no map at %s (scripts/make_menu_map.py)"), *JsonPath);
		return;
	}
	MapWidth = Meta->GetNumberField(TEXT("width"));
	MapHeight = Meta->GetNumberField(TEXT("height"));
	MapScale = Meta->GetNumberField(TEXT("scale"));
	MapX0 = Meta->GetNumberField(TEXT("x0"));
	MapY0 = Meta->GetNumberField(TEXT("y0"));
	if (const TSharedPtr<FJsonObject>* Labels; Meta->TryGetObjectField(TEXT("labels"), Labels))
	{
		for (const auto& Label : (*Labels)->Values)
		{
			const TArray<TSharedPtr<FJsonValue>>& At = Label.Value->AsArray();
			if (At.Num() == 2)
			{
				MapLabels.Add(FString(*Label.Key), FVector2f(static_cast<float>(At[0]->AsNumber()), static_cast<float>(At[1]->AsNumber())));
			}
		}
	}
	MapTexture = FImageUtils::ImportFileAsTexture2D(ImagePath);
	if (MapTexture)
	{
		MapBrush.SetResourceObject(MapTexture);
		MapBrush.ImageSize = FVector2D(MapWidth, MapHeight);
		MapBrush.DrawAs = ESlateBrushDrawType::RoundedBox;
	}
}

const URideMenu::FRouteSurvey* URideMenu::SurveyOf(const URideTrack* Track) const
{
	return Surveys.FindByPredicate([&](const FRouteSurvey& S) { return S.Track.Get() == Track; });
}

FString URideMenu::RouteState()
{
	const ARidePawn* Pawn = Rider();
	const URideTrack* Road = Pawn && Pawn->Routes.IsValidIndex(PendingRoute) ? Pawn->Routes[PendingRoute].Get() : nullptr;
	const FRouteSurvey* S = Road ? SurveyOf(Road) : nullptr;
	if (!S)
	{
		return TEXT("no route");
	}
	const auto& G = bPendingReverse ? S->Reverse : S->Forward;
	return FString::Printf(TEXT("%s%s, %.1f km, climbs %.0f m, steepest %.1f%%, average climb %.1f%%: %s"), *S->Title,
	                       bPendingReverse ? TEXT(" reversed") : TEXT(""), S->Km, G.Climb, G.MaxGrade, G.AvgClimbGrade,
	                       *PreviewTrack(Pawn, PendingRoute)->Blurb);
}

// Each route's length, climbing, profile, islands and line on the map, worked out once.
void URideMenu::SurveyRoutes()
{
	const ARidePawn* Pawn = Rider();
	if (!Pawn)
	{
		return;
	}
	Surveys.RemoveAll([&](const FRouteSurvey& S) { return !S.Track.IsValid(); });
	for (const URideTrack* Track : Pawn->Routes)
	{
		if (!Track || SurveyOf(Track) || Track->Centre.Num() < 2)
		{
			continue;
		}
		FRouteSurvey& S = Surveys.AddDefaulted_GetRef();
		S.Track = Track;
		S.Title = Track->Title.IsEmpty()
			? FPackageName::GetShortName(
				  FPackageName::GetLongPackagePath(Track->GetOutermost()->GetName()).LeftChop(5 /* "/Ride" */))
			: Track->Title;
		S.bClosed = Track->bClosed;
		const float Length = Track->Length();
		S.Km = Length / 100000.f;
		const auto Height = [Track](float At) { return Track->Height(At); };
		S.Forward = Veloverse::SurveyGrades(Length, Height, false);
		S.Reverse = Veloverse::SurveyGrades(Length, Height, true);
		constexpr int32 Columns = 240;
		for (int32 I = 0; I < Columns; ++I)
		{
			const float H = Track->Height(Length * I / (Columns - 1.f)) / 100.f;
			S.Heights.Add(H);
			S.Highest = FMath::Max(S.Highest, H);
		}
		for (const FRideStretch& Stretch : Track->Stretches)
		{
			const Veloverse::FMapDef& Map = CurrentMap();
			const FString Island =
			    IslandColour(Stretch.Name, Map) == Muted ? FString(UTF8_TO_TCHAR(Map.FallbackRegion)) : Stretch.Name;
			if (S.Islands.Num() == 0 || S.Islands.Last().Value != Island)
			{
				S.Islands.Add({FMath::Clamp(Stretch.Metres * 100.f / Length, 0.f, 1.f), Island});
			}
		}
		if (S.Islands.Num() > 0)
		{
			S.Islands[0].Key = 0.f;
		}
		// The road on the map, a point every 50 m, in the map's pixels (or world metres without one).
		const int32 Every = FMath::Max(1, FMath::RoundToInt32(5000.f / Track->Step));
		for (int32 I = 0; I < Track->Centre.Num(); I += Every)
		{
			const FVector& C = Track->Centre[I];
			S.Map.Add(MapScale > 0.f ? FVector2f(C.X * MapScale + MapX0, C.Y * MapScale + MapY0)
			                         : FVector2f(C.X / 100.f, C.Y / 100.f));
		}
		if (S.bClosed && S.Map.Num() > 0)
		{
			S.Map.Add(FVector2f(S.Map[0])); // a copy: Add() may move the array it reads from
		}
	}
	// The routes' order, as the pawn lists them.
	Surveys.Sort([&](const FRouteSurvey& A, const FRouteSurvey& B)
	             { return Pawn->Routes.IndexOfByKey(A.Track.Get()) < Pawn->Routes.IndexOfByKey(B.Track.Get()); });
}

// ---- The stats -----------------------------------------------------------------------------------

void URideMenu::ReadHistory() { History = FRideRecorder::History(); }

void URideMenu::WorkOutStats()
{
	const FDateTime Now = FDateTime::Now();
	const FDateTime Today = Now.GetDate();
	const FDateTime Monday = Today - FTimespan::FromDays(static_cast<int32>(Today.GetDayOfWeek()));
	const FDateTime From[4] = {Monday, FDateTime(Today.GetYear(), Today.GetMonth(), 1), FDateTime(Today.GetYear(), 1, 1),
	                           FDateTime::MinValue()};
	for (FTotals& T : Totals)
	{
		T = FTotals();
	}
	WeekStarts.Reset();
	WeekKm.Init(0.0, 12);
	for (int32 I = 0; I < 12; ++I)
	{
		WeekStarts.Add(Monday - FTimespan::FromDays(7 * (11 - I)));
	}
	// The load needs months before the chart's 90 days to have built up.
	constexpr int32 LoadDays = 90, Lead = 180;
	std::vector<double> Daily(LoadDays + Lead, 0.0);
	CurveAll = {};
	Curve90 = {};
	TMap<FString, double> Islands;
	TSet<FString> Ridden;
	TMap<FString, FClimbBest> Climbs;
	AdvRides90.Reset();
	for (auto& Z : PeriodZones)
	{
		Z = {};
	}
	int32 BackfillCount = 0;
	for (const FRideEntry& E : History)
	{
		const double Km = E.Summary.Metres / 1000.0;
		for (int32 P = 0; P < 4; ++P)
		{
			if (E.Started >= From[P])
			{
				FTotals& T = Totals[P];
				++T.Rides;
				T.Km += Km;
				T.Seconds += E.Summary.Seconds;
				T.Climbed += E.Summary.Climbed;
				T.Kj += E.Summary.Kilojoules;
				T.Tss += E.Summary.Tss;
				for (int32 Z = 0; Z < 7; ++Z)
				{
					PeriodZones[P][Z] += E.Summary.ZoneSeconds[Z];
				}
			}
		}
		const int32 DaysAgoAdv = (Today - E.Started.GetDate()).GetDays();
		if (DaysAgoAdv >= 0 && DaysAgoAdv < 90 && E.Summary.Seconds >= 300.0)
		{
			FAdvRide Ar;
			Ar.Date = E.Started;
			Ar.Route = E.Route;
			Ar.Seconds = E.Summary.Seconds;
			Ar.Ef = E.Summary.EfficiencyFactor;
			Ar.Vi = E.Summary.VariabilityIndex;
			Ar.If = E.Summary.Intensity;
			Ar.Decoupling = E.Summary.AerobicDecoupling;
			Ar.bHasDecoupling = E.Summary.bHasDecoupling;
			// Backfill Pw:Hr decoupling for older saved rides with HR (capped to 24 rides).
			if (!Ar.bHasDecoupling && E.Summary.AverageHeartRate > 30.0 && E.Summary.Seconds >= 600.0 &&
			    BackfillCount < 24)
			{
				++BackfillCount;
				const std::vector<Veloverse::FSample> Samples = FRideRecorder::LoadSamples(E.File);
				if (!Samples.empty())
				{
					const Veloverse::FSummary Re = Veloverse::Summarize(Samples, E.Ftp > 0.f ? E.Ftp : 250.f);
					Ar.Decoupling = Re.AerobicDecoupling;
					Ar.bHasDecoupling = Re.bHasDecoupling;
					if (Ar.Ef <= 0.0)
					{
						Ar.Ef = Re.EfficiencyFactor;
					}
					if (Ar.Vi <= 0.0)
					{
						Ar.Vi = Re.VariabilityIndex;
					}
				}
			}
			AdvRides90.Add(MoveTemp(Ar));
		}
		for (int32 W = 11; W >= 0; --W)
		{
			if (E.Started >= WeekStarts[W])
			{
				if (E.Started < WeekStarts[W] + FTimespan::FromDays(7))
				{
					WeekKm[W] += Km;
				}
				break;
			}
		}
		const int32 DaysAgo = (Today - E.Started.GetDate()).GetDays();
		if (DaysAgo >= 0 && DaysAgo < static_cast<int32>(Daily.size()))
		{
			Daily[Daily.size() - 1 - DaysAgo] += E.Summary.Tss;
		}
		CurveAll = Veloverse::Best(CurveAll, E.Curve);
		if (DaysAgo < 90)
		{
			Curve90 = Veloverse::Best(Curve90, E.Curve);
		}
		// The island kilometres: the ride's distance shared out as its route's stretches are.
		const FString ActiveMapId = UTF8_TO_TCHAR(CurrentMap().Id);
		if (E.MapId == ActiveMapId)
		{
			if (const FRouteSurvey* S =
			        Surveys.FindByPredicate([&](const FRouteSurvey& R) { return R.Title == E.Route; }))
			{
				// Count a route as completed once a single ride covers at least 98% of its length.
				if (S->Km > 0.f && Km >= S->Km * 0.98)
				{
					Ridden.Add(S->Title);
				}
				for (int32 I = 0; I < S->Islands.Num(); ++I)
				{
					const float End = I + 1 < S->Islands.Num() ? S->Islands[I + 1].Key : 1.f;
					Islands.FindOrAdd(S->Islands[I].Value) += Km * (End - S->Islands[I].Key);
				}
			}
		}
		for (const FRideClimb& Climb : E.Climbs)
		{
			FClimbBest& Best = Climbs.FindOrAdd(Climb.Name);
			Best.Name = Climb.Name;
			++Best.Tries;
			if (Best.Seconds <= 0.0 || Climb.Seconds < Best.Seconds)
			{
				Best.Seconds = Climb.Seconds;
				Best.Watts = Climb.Watts;
				Best.bRecent = Climb.bPr && DaysAgo < 7;
			}
		}
	}
	Load = Veloverse::TrainingLoad(Daily);
	Load.Fitness.erase(Load.Fitness.begin(), Load.Fitness.begin() + Lead);
	Load.Fatigue.erase(Load.Fatigue.begin(), Load.Fatigue.begin() + Lead);
	DayTss.Reset();
	for (int32 I = Lead; I < static_cast<int32>(Daily.size()); ++I)
	{
		DayTss.Add(Daily[I]);
	}
	IslandKm.Reset();
	for (const Veloverse::FMapRegion& Region : CurrentMap().Regions)
	{
		if (Region.bListed)
		{
			const FString Name = UTF8_TO_TCHAR(Region.Name);
			IslandKm.Add({Name, Islands.FindRef(Name)});
		}
	}
	// What the routes don't account for, so the rows add up to the total.
	double Shared = 0.0;
	for (const TPair<FString, double>& I : IslandKm)
	{
		Shared += I.Value;
	}
	if (Totals[3].Km - Shared > 0.05)
	{
		IslandKm.Add({TEXT("Elsewhere"), Totals[3].Km - Shared});
	}
	RoutesRidden = Ridden.Num();
	RiddenRoutes = Ridden;
	Climbs.GenerateValueArray(ClimbBests);
	ClimbBests.Sort([](const FClimbBest& A, const FClimbBest& B) { return A.Seconds > B.Seconds; });

	// Aggregate 90-day advanced metrics (oldest -> newest for trend charts).
	AdvRides90.Sort([](const FAdvRide& A, const FAdvRide& B) { return A.Date < B.Date; });
	AdvAvgDecoupling = 0.0;
	AdvDecouplingCount = 0;
	AdvAvgEf = 0.0;
	AdvBestEf = 0.0;
	int32 EfCount = 0;
	AdvAvgVi = 0.0;
	int32 ViCount = 0;
	AdvAvgIf = 0.0;
	int32 IfCount = 0;
	for (const FAdvRide& Ar : AdvRides90)
	{
		if (Ar.bHasDecoupling)
		{
			AdvAvgDecoupling += Ar.Decoupling;
			++AdvDecouplingCount;
		}
		if (Ar.Ef > 0.0)
		{
			AdvAvgEf += Ar.Ef;
			AdvBestEf = FMath::Max(AdvBestEf, Ar.Ef);
			++EfCount;
		}
		if (Ar.Vi > 0.5)
		{
			AdvAvgVi += Ar.Vi;
			++ViCount;
		}
		if (Ar.If > 0.0)
		{
			AdvAvgIf += Ar.If;
			++IfCount;
		}
	}
	if (AdvDecouplingCount > 0) AdvAvgDecoupling /= AdvDecouplingCount;
	if (EfCount > 0) AdvAvgEf /= EfCount;
	if (ViCount > 0) AdvAvgVi /= ViCount;
	if (IfCount > 0) AdvAvgIf /= IfCount;
	AdvRampRate = Load.Fitness.size() >= 8
	                  ? Load.Fitness.back() - Load.Fitness[Load.Fitness.size() - 8]
	                  : 0.0;
}

// ---- A ride's review -----------------------------------------------------------------------------

void URideMenu::ReviewRide(int32 Entry)
{
	if (!History.IsValidIndex(Entry))
	{
		Review = FReview();
		ReviewScroll = 0.f;
		ReviewScrollMax = 0.f;
		RidesFirst = 0;
		return;
	}
	const FRideEntry& E = History[Entry];
	Review = FReview();
	ReviewScroll = 0.f;
	Review.bValid = true;
	Review.Entry = Entry;
	Review.MapId = E.MapId;
	Review.Route = E.Route.IsEmpty() ? FString(TEXT("Ride")) : E.Route;
	Review.Started = E.Started;
	Review.Ftp = E.Ftp > 0.f ? E.Ftp : 250.f;
	Review.MaxHeartRate = E.MaxHeartRate;
	Review.Xp = E.Xp;
	Review.Climbs = E.Climbs;
	Review.Saved = E.File;
	const Veloverse::FMapDef& Map = CurrentMap();
	if (E.MapId == UTF8_TO_TCHAR(Map.Id))
	{
		if (const FRouteSurvey* S = Surveys.FindByPredicate([&](const FRouteSurvey& R) { return R.Title == E.Route; }))
		{
			TArray<FString> Names;
			for (const TPair<float, FString>& Island : S->Islands)
			{
				Names.AddUnique(IslandLabel(Island.Value, Map));
			}
			Review.Islands = FString::Join(Names, TEXT(" · "));
		}
	}
	FillReview(FRideRecorder::LoadSamples(E.File));
	Review.Summary = E.Summary.Seconds > 0.0 ? E.Summary : Review.Summary;
	// Each ride takes its place in the list, so the one shown stays in view.
	const int32 Shown = 12;
	if (Entry < RidesFirst || Entry >= RidesFirst + Shown)
	{
		RidesFirst = FMath::Max(0, Entry - Shown / 2);
	}
}

void URideMenu::AskDeleteRide(int32 Entry, const FString& File)
{
	if (!Review.bValid || File.IsEmpty())
	{
		return;
	}
	PendingDeleteEntry = Entry;
	PendingDeleteFile = File;
	PendingDeleteName = Review.Route;
	PendingDeleteWhen = Review.Started.GetTicks() > 0 ? Review.Started.ToString(TEXT("%Y-%m-%d %H:%M")) : FString();
	PendingDeleteDistance =
	    FString::Printf(TEXT("%s %s"), *VeloverseMenu::Thousands(Veloverse::Units::Long(Review.Summary.Metres), 1),
	                    Veloverse::Units::LongUnit());
	OpenDeleteConfirm();
}

bool URideMenu::IsRidingWorkout(const std::string& SourceFile) const
{
	const ARidePawn* Pawn = Rider();
	return Pawn && Pawn->bStarted && !Pawn->bFinished && Pawn->Workout.Active() &&
	       Pawn->Workout.Workout().SourceFile == SourceFile;
}

void URideMenu::AskDeleteWorkout(const Veloverse::FWorkout& Workout)
{
	if (Workout.SourceFile.empty() || IsRidingWorkout(Workout.SourceFile))
	{
		return;
	}
	PendingDeleteFile = UTF8_TO_TCHAR(Workout.SourceFile.c_str());
	PendingDeleteName = UTF8_TO_TCHAR(Workout.Name.c_str());
	OpenDeleteConfirm();
}

void URideMenu::OpenDeleteConfirm()
{
	bConfirmDelete = true;
	Hits.Reset(); // no underlying actions remain available before the modal is painted
	Hover.Reset();
	Focus = TEXT("del_cancel");
	bKeys = true; // visibly focus the safe choice, including after opening with the mouse
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::ClearDeleteConfirm()
{
	bConfirmDelete = false;
	PendingDeleteEntry = INDEX_NONE;
	PendingDeleteFile.Reset();
	PendingDeleteName.Reset();
	PendingDeleteWhen.Reset();
	PendingDeleteDistance.Reset();
}

void URideMenu::CancelDelete()
{
	ClearDeleteConfirm();
	Hits.Reset();
	Focus = Current == ERideMenuPage::Workouts ? TEXT("delete_workout") : TEXT("delete_ride");
	Invalidate(EInvalidateWidgetReason::Paint);
}

bool URideMenu::ConfirmDelete()
{
	if (!bConfirmDelete || PendingDeleteFile.IsEmpty())
	{
		CancelDelete();
		return false;
	}
	if (Current == ERideMenuPage::Workouts)
	{
		return ConfirmDeleteWorkout();
	}
	const FString TargetFile = PendingDeleteFile;
	const int32 OldEntry = PendingDeleteEntry;
	FString Error;
	const bool bDeleted = FRideRecorder::DeleteRide(TargetFile, Error);
	CancelDelete();
	if (!bDeleted)
	{
		Focus = TEXT("delete_ride");
		SetIoStatus(Error.IsEmpty() ? TEXT("Couldn't delete this ride. It's still in your history.")
		                            : FString::Printf(TEXT("Couldn't delete this ride: %s"), *Error),
		            8.f);
		Invalidate(EInvalidateWidgetReason::Paint);
		return false;
	}
	ReadHistory();
	WorkOutStats();
	if (History.Num() > 0)
	{
		const int32 Next = FMath::Clamp(OldEntry >= 0 ? OldEntry : 0, 0, History.Num() - 1);
		RidesFirst = FMath::Clamp(RidesFirst, 0, FMath::Max(History.Num() - 1, 0));
		ReviewRide(Next);
		Focus = FString::Printf(TEXT("ride%d"), Next);
	}
	else
	{
		Review = FReview();
		ReviewScroll = 0.f;
		ReviewScrollMax = 0.f;
		RidesFirst = 0;
		Focus = TEXT("back");
	}
	SetIoStatus(TEXT("Ride deleted"), 5.f);
	Invalidate(EInvalidateWidgetReason::Paint);
	return true;
}

bool URideMenu::ConfirmDeleteWorkout()
{
	ARidePawn* Pawn = Rider();
	const std::string SourceFile = TCHAR_TO_UTF8(*PendingDeleteFile);
	CancelDelete();
	if (!Pawn || IsRidingWorkout(SourceFile))
	{
		SetIoStatus(TEXT("Can't delete the workout you're riding."), 8.f);
		return false;
	}
	const FTCHARToUTF8 Dir(*FRideProfile::Folder());
	const auto ProfileDir = std::filesystem::path(
	    std::u8string_view(reinterpret_cast<const char8_t*>(Dir.Get()), static_cast<std::size_t>(Dir.Length())));
	if (const char* Error = Veloverse::DeleteWorkoutFile(ProfileDir, SourceFile))
	{
		SetIoStatus(FString::Printf(TEXT("Couldn't delete this workout: %s"), UTF8_TO_TCHAR(Error)), 8.f);
		return false;
	}

	if (Pawn->Workout.Active() && Pawn->Workout.Workout().SourceFile == SourceFile)
	{
		Pawn->EndWorkout(); // clear the queued workout, without touching any saved rides
	}
	const auto OldList = FilteredWorkouts();
	const int32 OldRow = OldList.IndexOfByPredicate([&](int32 I) { return Workouts[I].SourceFile == SourceFile; });
	ReadWorkouts(Pawn->Ftp);
	auto List = FilteredWorkouts();
	if (List.IsEmpty())
	{
		WorkoutFilter = 0;
		List = FilteredWorkouts();
	}
	const int32 Row = List.IsEmpty() ? INDEX_NONE : FMath::Clamp(OldRow, 0, List.Num() - 1);
	WorkoutSelected = Row == INDEX_NONE ? INDEX_NONE : List[Row];
	Focus = Row == INDEX_NONE ? FString(TEXT("back")) : FString::Printf(TEXT("wk_item%d"), WorkoutSelected);
	WorkoutScrollFocus.Reset(); // bring the new selection into view on the next paint
	SetIoStatus(TEXT("Workout deleted"), 5.f);
	return true;
}

void URideMenu::ReviewJustRidden()
{
	ARidePawn* Pawn = Rider();
	if (!Pawn)
	{
		return;
	}
	bFromStats = false;
	ReadHistory();
	SurveyRoutes();
	const int32 Kept = Pawn->SavedRide.IsEmpty()
		? INDEX_NONE
		: History.IndexOfByPredicate([&](const FRideEntry& E) { return E.File == Pawn->SavedRide; });
	if (Kept != INDEX_NONE)
	{
		ReviewRide(Kept);
	}
	else
	{
		Review = FReview();
		Review.bValid = true;
		Review.Started = FDateTime::Now();
		Review.Ftp = Pawn->Ftp;
		Review.MaxHeartRate = Pawn->Profile.MaxHeartRate;
		FillReview(Pawn->Recorder.Samples());
		for (const FSegmentResult& R : Pawn->Segments.Results())
		{
			FRideClimb& Climb = Review.Climbs.AddDefaulted_GetRef();
			Climb.Name = R.Name;
			Climb.Seconds = R.Effort.Seconds;
			Climb.Watts = R.Effort.AverageWatts;
			Climb.Rank = R.Ranking.Rank;
			Climb.Of = R.Ranking.Of;
			Climb.bPr = R.Ranking.Pr(R.Effort.Seconds);
		}
	}
	Review.bJustRidden = true;
	Review.MapId = Pawn->CurrentMapId();
	Review.Saved = Pawn->SavedRide;
	Review.Xp = Pawn->EarnedXp.Total();
	// What the ride opened, worked out while its summary is the first thing in front of the
	// rider: the bikes its XP reached (RidePawn keeps the XP from before), and the goal it moved
	// along. Both are told here only: an older ride's review keeps its numbers to itself.
	Review.LevelBefore = Veloverse::LevelFor(Pawn->XpBefore).Level;
	Review.LevelAfter = Veloverse::LevelFor(Pawn->Profile.Xp).Level;
	for (const Veloverse::FReward* R : Veloverse::NewlyUnlocked(Pawn->XpBefore, Pawn->Profile.Xp))
	{
		Review.Unlocks.Add({UTF8_TO_TCHAR(R->Key), UTF8_TO_TCHAR(R->Name)});
	}
	ReviewGoal(Kept);
	// A ride that changed route partway has no one route's islands to show.
	const FRouteSurvey* S = Pawn->bChangedRoute ? nullptr : SurveyOf(Pawn->Track);
	if (S)
	{
		Review.Route = S->Title;
	}
	else if (Pawn->bChangedRoute)
	{
		Review.Route = Pawn->RideRoutes;
	}
	// Where the ride crossed each island: its metres along the route from where it started.
	const double RouteM = Pawn->Track ? Pawn->Track->Length() / 100.0 : 0.0;
	const double RideM = Review.Summary.Metres;
	if (S && S->Islands.Num() > 0 && RouteM > 0.0 && RideM > 0.0)
	{
		TArray<FString> Names;
		for (int32 I = 0; I <= 200; ++I)
		{
			double M = Pawn->StartMetres + RideM * I / 200.0;
			M = S->bClosed ? FMath::Fmod(M, RouteM) : FMath::Min(M, RouteM);
			const float Share = static_cast<float>(M / RouteM);
			int32 Island = 0;
			while (Island + 1 < S->Islands.Num() && S->Islands[Island + 1].Key <= Share)
			{
				++Island;
			}
			const FString& Name = S->Islands[Island].Value;
			if (Review.IslandSpans.Num() == 0 || Review.IslandSpans.Last().Value != Name)
			{
				Review.IslandSpans.Add({I / 200.f, Name});
			}
			Names.AddUnique(IslandLabel(Name, CurrentMap()));
		}
		Review.Islands = FString::Join(Names, TEXT(" · "));
	}
}

// The traces, zones, histogram and best-effort notes from a ride's samples.
void URideMenu::FillReview(const std::vector<Veloverse::FSample>& Samples)
{
	Review.Summary = Veloverse::Summarize(Samples, Review.Ftp);
	Review.Traces = Veloverse::Traces(Samples, 240);
	Review.HeartSeconds = Veloverse::HeartZoneSeconds(Samples, Review.MaxHeartRate);
	Review.Cadence = Veloverse::CadenceHistogram(Samples, 60.0, 110.0, 5.0);
	// The chart's curve: 40 durations a step apart in log time from 5 s to an hour (or the ride),
	// so it bends as the efforts do instead of joining five dots with straight lines (the user, 4 Dec:
	// "the power curve is linear").
	// The chart's dots (5 s, 1, 5, 20 and 60 min) are among the durations, so the line meets them.
	Review.Curve.Reset();
	const int32 Longest = FMath::Min(3600, static_cast<int32>(Samples.size()));
	TArray<int32> Durations = {5, 60, 300, 1200, 3600};
	for (int32 I = 0; I <= 40; ++I)
	{
		Durations.AddUnique(FMath::RoundToInt32(5.0 * FMath::Pow(720.0, I / 40.0)));
	}
	Durations.Sort();
	for (const int32 Sec : Durations)
	{
		if (Sec <= Longest)
		{
			Review.Curve.Add(FVector2D(Sec, Veloverse::BestAverage(Samples, static_cast<std::size_t>(Sec))));
		}
	}
	// Against the rides before it: a best ever, or the best in 90 days.
	const Veloverse::FCurve Curve = Veloverse::PowerCurve(Samples);
	Veloverse::FCurve Ever = {}, Recent = {};
	for (int32 I = 0; I < History.Num(); ++I)
	{
		const FRideEntry& E = History[I];
		if (I == Review.Entry || E.Started >= Review.Started)
		{
			continue;
		}
		Ever = Veloverse::Best(Ever, E.Curve);
		if ((Review.Started - E.Started).GetTotalDays() < 90.0)
		{
			Recent = Veloverse::Best(Recent, E.Curve);
		}
	}
	const int32 Index[5] = {1, 4, 6, 8, 10}; // 5 s, 1 min, 5 min, 20 min, 1 hr in CurveDurations
	const bool bOthers = History.Num() > (Review.Entry >= 0 ? 1 : 0);
	for (int32 I = 0; I < 5; ++I)
	{
		const double W = Curve[Index[I]];
		Review.BestNote[I] = !bOthers || W <= 0.0 ? FString()
			: W > Ever[Index[I]]                  ? FString(TEXT("Best ever"))
			: W > Recent[Index[I]]                ? FString(TEXT("Best in 90 days"))
			                                      : FString();
	}
}
