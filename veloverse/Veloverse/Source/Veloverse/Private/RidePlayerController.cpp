#include "RidePlayerController.h"
#include "Framework/Application/SlateApplication.h"

#include "Engine/Engine.h"
#include "Engine/GameViewportClient.h"
#include "GameFramework/GameUserSettings.h"
#include "HAL/FileManager.h"
#include "HAL/IConsoleManager.h"
#include "Misc/FileHelper.h"
#include "Kismet/GameplayStatics.h"
#include "Kismet/KismetSystemLibrary.h"
#include "Misc/CommandLine.h"
#include "Misc/ConfigCacheIni.h"
#include "DynamicRHI.h"
#include "RHIGlobals.h"
#include "RHIStats.h"
#include "TimerManager.h"
#include "UnrealClient.h"
#include "RideMenu.h"
#include "WorkshopProvider.h"
#include "MapDef.h"
#include "RidePawn.h"
#include "RiderKit.h"
#include "RideTrack.h"
#include "RideVR.h"
#include "Scalability.h"

ARidePawn* ARidePlayerController::Rider() const { return Cast<ARidePawn>(GetPawn()); }

void ARidePlayerController::OnPossess(APawn* InPawn)
{
	Super::OnPossess(InPawn);
	if (!IsLocalController())
	{
		return;
	}
	// One-shot automated map switch test hook (-RideSwitchTo=<map_id>), using the same path as the
	// Routes page picker.
	static bool bDidSwitchTo = false;
	FString SwitchTo;
	if (!bDidSwitchTo && !bRestarting && FParse::Value(FCommandLine::Get(), TEXT("RideSwitchTo="), SwitchTo))
	{
		bDidSwitchTo = true;
		if (SwitchMap(SwitchTo))
		{
			return;
		}
	}
	// Remember the last selected map on launch (once per session, when booting on the default map).
	static bool bCheckedLastMap = false;
	if (!bCheckedLastMap && !bRestarting)
	{
		bCheckedLastMap = true;
		FString TourTmp;
		const bool bAllowLastMap = (!ARidePawn::ActiveRideVR() && !ARidePawn::Automated() &&
		                            (!FParse::Value(FCommandLine::Get(), TEXT("RideTour="), TourTmp) ||
		                             FParse::Param(FCommandLine::Get(), TEXT("RideCheckLastMap"))));
		if (bAllowLastMap && GetWorld())
		{
			// ARidePawn::BeginPlay() has not run yet during OnPossess, so read the saved profile
			// and active level directly instead of RiderPawn->Profile / CurrentMapId().
			const FRideProfile SavedProfile = FRideProfile::Load();
			const FString HerePkg = UWorld::RemovePIEPrefix(GetWorld()->GetOutermost()->GetName());
			const Veloverse::FMapDef* HereMap = Veloverse::Maps::FindByLevel(
			    TCHAR_TO_UTF8(*HerePkg), ARidePawn::DevMapsEnabled(), ARidePawn::PreviewInnerSoundEnabled());
			const bool bOnDefault = HereMap == &Veloverse::Maps::DefaultMap();
			if (bOnDefault && !SavedProfile.LastMap.IsEmpty())
			{
				const FString HereId = UTF8_TO_TCHAR(HereMap->Id);
				const TArray<const Veloverse::FMapDef*> Available = ARidePawn::AvailableMaps();
				const std::vector<const Veloverse::FMapDef*> SpanVec(Available.GetData(),
				                                                     Available.GetData() + Available.Num());
				const Veloverse::FMapDef& Wanted =
				    Veloverse::Maps::ResolveLastMap(TCHAR_TO_UTF8(*SavedProfile.LastMap), SpanVec);
				const FString WantedId = UTF8_TO_TCHAR(Wanted.Id);
				if (!WantedId.Equals(HereId, ESearchCase::IgnoreCase))
				{
					UE_LOG(LogTemp, Display, TEXT("RIDE last_map: %s -> loading %s"),
					       *SavedProfile.LastMap, UTF8_TO_TCHAR(Wanted.Level));
					if (SwitchMap(WantedId))
					{
						return;
					}
				}
				if (!SavedProfile.LastMap.Equals(WantedId, ESearchCase::IgnoreCase))
				{
					UE_LOG(LogTemp, Display, TEXT("RIDE last_map: %s unavailable, staying on %s"),
					       *SavedProfile.LastMap, *WantedId);
				}
			}
		}
	}
	if (ARidePawn::ActiveRideVR() || ARidePawn::Automated())
	{
		// Use Low's shorter view/foliage distances in VR, Epic for flat captures. Do not
		// save either preset. -RideQuality=0..4 can override the preset (4 is Cinematic).
		const TCHAR* Line = FCommandLine::Get();
		const bool bVR = Veloverse::VR::Requested(FParse::Param(Line, TEXT("RideVR")),
		                                         FParse::Param(Line, TEXT("nohmd")),
		                                         !GIsEditor && !IsRunningCommandlet() && !IsRunningDedicatedServer());
		int32 Quality = bVR ? 0 : 3;
		FParse::Value(FCommandLine::Get(), TEXT("RideQuality="), Quality);
		Scalability::FQualityLevels Levels;
		Levels.SetFromSingleQualityLevel(FMath::Clamp(Quality, 0, 4));
		Scalability::SetQualityLevels(Levels);
		// -RideCVars=name=value,name=value: console variables over the preset, for A/B stills. Set
		// here, after the preset, as -dpcvars and -ExecCmds didn't survive it in a package.
		FString CVars;
		if (FParse::Value(FCommandLine::Get(), TEXT("RideCVars="), CVars, false))
		{
			TArray<FString> Pairs;
			CVars.ParseIntoArray(Pairs, TEXT(","));
			for (const FString& Pair : Pairs)
			{
				FString Name, Value;
				IConsoleVariable* Var = Pair.Split(TEXT("="), &Name, &Value)
					? IConsoleManager::Get().FindConsoleVariable(*Name.TrimStartAndEnd()) : nullptr;
				if (Var)
				{
					Var->Set(*Value.TrimStartAndEnd(), ECVF_SetByConsole);
				}
				UE_LOG(LogTemp, Display, TEXT("RIDE cvar %s: %s"), *Pair, Var ? *Var->GetString() : TEXT("no such variable"));
			}
		}
		if (ARidePawn::ActiveRideVR())
		{
			FInputModeGameOnly Mode;
			SetShowMouseCursor(false);
			SetInputMode(Mode);
		}
		return;
	}
	ShowStart();
	if (bRestarting)
	{
		return;
	}
	UseCursor();
	DetectQualityOnFirstLaunch();
	if (FParse::Value(FCommandLine::Get(), TEXT("RideTour="), TourDir))
	{
		FParse::Value(FCommandLine::Get(), TEXT("RideTourRide="), TourRide);
		FParse::Value(FCommandLine::Get(), TEXT("RideTourRoute="), TourRoute);
		const bool bCharts = FParse::Value(FCommandLine::Get(), TEXT("RideTourCharts="), ChartTourBatch);
		const bool bEveryRoute = FParse::Param(FCommandLine::Get(), TEXT("RideTourEveryRoute"));
		const float Interval = bEveryRoute || (bCharts && !ChartTourBatch.StartsWith(TEXT("bench"))) ? .8f : 2.f;
		GetWorldTimerManager().SetTimer(TourTimer, this, &ARidePlayerController::Tour, Interval, true);
	}
}

void ARidePlayerController::UseCursor()
{
	// Our arrow, in the HUD's off-white with a dark edge, for the system's: a hardware cursor, so it
	// moves at the mouse's rate however low the frame rate. Content/Menu/Cursors/Arrow.png and
	// Arrow@2x.png (Veloverse/Cursors, staged by scripts/package_snapshot.sh); the engine picks the
	// size nearest the screen's scale. Without them the system's arrow stays.
	UGameViewportClient* Viewport = GEngine ? GEngine->GameViewport : nullptr;
	const bool bSet = Viewport && Viewport->SetHardwareCursor(EMouseCursor::Default, TEXT("Menu/Cursors/Arrow"), FVector2D(1.5 / 24.0, 1.5 / 24.0));
	UE_LOG(LogTemp, Display, TEXT("RIDE cursor: %s"), bSet ? TEXT("ours") : TEXT("the system's"));
}

bool ARidePlayerController::TourChangeRoute()
{
	ARidePawn* RiderPawn = Rider();
	if (TourRoute < 0 || TourChange > 2 || !RiderPawn || RiderPawn->Elapsed < TourRide * 0.5f)
	{
		return false;
	}
	if (TourChange == 0)
	{
		ShowRoutes(); // as the dock's Change route
	}
	else if (TourChange == 1)
	{
		const FString File = TourDir / TEXT("menu_8_change.png");
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	}
	else
	{
		const FString Was = RiderPawn->Track ? RiderPawn->Track->Title : FString();
		RiderPawn->UseRoute(TourRoute);
		Resume();
		UE_LOG(LogTemp, Display, TEXT("RIDE tour changed route at %.0f s: %s to %s (%s)"), RiderPawn->Elapsed, *Was,
		       RiderPawn->Track ? *RiderPawn->Track->Title : TEXT("none"), *RiderPawn->RideRoutes);
	}
	++TourChange;
	return true;
}

void ARidePlayerController::DetectQualityOnFirstLaunch()
{
	// The first launch picks the graphics quality from the GPU, so a laptop doesn't start on Epic: an
	// integrated GPU starts on Medium, a dedicated one by its memory. The first rides then tune it to
	// the frame rate they measure (ARidePawn::TuneGraphics). Not the engine's hardware benchmark:
	// its GPU test lost the device (VK_ERROR_DEVICE_LOST) on an AMD Phoenix iGPU under RADV and took the
	// game down before the menu. A rider who has saved their own settings keeps them, and the choice is
	// saved, so it runs once.
	UGameUserSettings* Settings = UGameUserSettings::GetGameUserSettings();
	int32 Saved = 0;
	if (!Settings || GConfig->GetInt(TEXT("ScalabilityGroups"), TEXT("sg.ShadowQuality"), Saved, GGameUserSettingsIni))
	{
		return;
	}
	FTextureMemoryStats Memory;
	RHIGetTextureMemoryStats(Memory);
	const double Gb = double(Memory.DedicatedVideoMemory) / (1024.0 * 1024.0 * 1024.0);
	const int32 Level = GRHIDeviceIsIntegrated ? 1 : Gb < 5.0 ? 1 : Gb < 9.0 ? 2 : 3;
	Settings->SetOverallScalabilityLevel(Level);
	Settings->ApplyNonResolutionSettings();
	Settings->SaveSettings();
	if (ARidePawn* RiderPawn = Rider())
	{
		RiderPawn->Profile.GraphicsQuality = Level;
		RiderPawn->Profile.Upscaling = Veloverse::UpscalingFor(Level);
		RiderPawn->Profile.bTuneGraphics = true;
		RiderPawn->Profile.Save();
	}
	FString TourTmp;
	if (Menu && !FParse::Value(FCommandLine::Get(), TEXT("RideTour="), TourTmp))
	{
		Menu->ShowFirstLaunchQuality(GRHIAdapterName, Level);
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE quality detected: %s, %s, %.1f GB, overall %d"), *GRHIAdapterName,
	       GRHIDeviceIsIntegrated ? TEXT("integrated") : TEXT("dedicated"), Gb, Level);
}

// -RideTourKit: the Kit page as it opens, each section reached from the sidebar, the list wheeled to
// its middle and end, a helmet picked and the next section walked into with the arrow keys, a
// shoulder button's jump, and the setting that used to sit among the kit.
void ARidePlayerController::KitTour()
{
	const TCHAR* Shots[] = {TEXT("start"), TEXT("rider"), TEXT("bike"), TEXT("outfits"), TEXT("helmet"), TEXT("jersey"),
		TEXT("bibs"), TEXT("socks"), TEXT("shoes"), TEXT("gloves"), TEXT("rider_female"), TEXT("wheel_middle"),
		TEXT("wheel_end"), TEXT("keys"), TEXT("shoulder"), TEXT("settings_ride")};
	const int32 Page = TourStep / 2;
	if (TourStep % 2 == 0)
	{
		float Settle = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
		if (Page == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
		{
			return;
		}
		if (Page < UE_ARRAY_COUNT(Shots))
		{
			const FString File = TourDir / FString::Printf(TEXT("kit_%02d_%s.png"), Page, Shots[Page]);
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
			UE_LOG(LogTemp, Display, TEXT("RIDE kit at shot %d: %s"), Page, *Menu->KitState());
		}
		++TourStep;
		return;
	}
	// The keys go to the page as it was last painted, so each has a step to itself.
	static const FKey Keys[] = {EKeys::Right, EKeys::Right, EKeys::Right, EKeys::Enter, EKeys::Down, EKeys::Down,
		EKeys::Down, EKeys::Down, EKeys::Down};
	auto PressKey = [](const FKey& Key)
	{
		FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
	};
	if (Page == 12 && TourKeys < static_cast<int32>(UE_ARRAY_COUNT(Keys)))
	{
		if (TourKeys < 0)
		{
			if (ARidePawn* R = Rider())
			{
				FRideProfile Changed = R->Profile;
				Changed.Body = TEXT("male");
				R->SetProfile(Changed);
			}
			Menu->SetKitTab(ERideKitTab::Helmet);
		}
		else
		{
			const ARidePawn* R = Rider();
			// What the last key did, then the next.
			UE_LOG(LogTemp, Display, TEXT("RIDE kit before key %s: helmet %d, %s"), *Keys[TourKeys].ToString(),
			       R ? R->Profile.Kit[Veloverse::Kit::Helmet] : -2, *Menu->KitState());
			PressKey(Keys[TourKeys]);
		}
		++TourKeys;
		return;
	}
	++TourStep;
	auto Dress = [this](const TCHAR* Body)
	{
		if (ARidePawn* R = Rider())
		{
			FRideProfile Changed = R->Profile;
			Changed.Body = Body;
			R->SetProfile(Changed);
		}
	};
	switch (Page)
	{
	case 0: Open(ERideMenuPage::Kit); break; // it opens at the top, on Rider
	// The sidebar's entries, clicked, down to the last.
	case 1:
	case 2:
	case 3:
	case 4:
	case 5:
	case 6:
	case 7:
	case 8: Menu->ClickHit(FString::Printf(TEXT("kittab%d"), Page)); break;
	case 9: Dress(TEXT("female")); Menu->ClickHit(TEXT("kittab0")); break;
	case 10: Menu->ScrollKit(2600.f); break; // the wheel, to the middle
	case 11: Menu->ScrollKit(100000.f); break; // and to the end
	case 12: break; // the keys, above
	case 13: PressKey(EKeys::Gamepad_RightShoulder); break;
	case 14: Open(ERideMenuPage::Settings); Menu->SetTab(ERideSettingsTab::Ride); break;
	default: Quit(); break;
	}
}

// -RideTourGoal: the start screen's goal card with no goal, under way and reached, its editor, and
// the summary of the ride that reaches it. Everything but the ride itself is done with a
// controller's buttons, and the log says where the focus went. The profile's one saved ride this
// week (scripts/goal_stills.sh) sets the numbers: 42 km, and 30 s short of three hours.
void ARidePlayerController::GoalTour()
{
	static const TCHAR* const Steps[] = {TEXT("shot card_off"),
		// The first key only shows the focus, on Ride. Then to the card, back, and by way of the pills.
		TEXT("Down"), TEXT("Right"), TEXT("Left"), TEXT("Right"), TEXT("Up"), TEXT("Down"),
		TEXT("shot card_off_focus"), TEXT("A"), TEXT("shot editor_off"),
		TEXT("Right"), TEXT("Down"), TEXT("Down"), TEXT("Right"), TEXT("shot editor_distance_stepped"),
		TEXT("Left"), TEXT("shot editor_distance"), TEXT("Down"), TEXT("A"), TEXT("shot card_progress"),
		TEXT("A"), TEXT("Down"), TEXT("Left"), TEXT("shot editor_time"),
		// On the slider, in half hours from 3 h: the value at 1 h, 6 h 30 and 12 h, then back.
		TEXT("Down"), TEXT("Left*4"), TEXT("shot editor_time_0100"), TEXT("Right*11"), TEXT("shot editor_time_0630"),
		TEXT("Right*11"), TEXT("shot editor_time_1200"), TEXT("Left*18"), TEXT("B"), TEXT("shot card_nearly"),
		TEXT("ride"), TEXT("end"), TEXT("shot summary"), TEXT("start"), TEXT("shot card_reached")};
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	if (TourStep >= UE_ARRAY_COUNT(Steps))
	{
		Quit();
		return;
	}
	const FString Step = Steps[TourStep];
	if (Step == TEXT("ride"))
	{
		// Starts the ride, then waits on this step until there is enough of it.
		const ARidePawn* RiderPawn = Rider();
		if (InMenu() && RiderPawn && !RiderPawn->bStarted)
		{
			Ride();
		}
		if (RiderPawn && RiderPawn->Elapsed < TourRide)
		{
			return;
		}
	}
	else if (Step == TEXT("end"))
	{
		EndRide();
	}
	else if (Step == TEXT("start"))
	{
		Restart();
	}
	else if (Step.StartsWith(TEXT("shot ")))
	{
		const FString File = TourDir / FString::Printf(TEXT("goal_%s.png"), *Step.RightChop(5));
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	}
	else
	{
		// "Left*4" is four presses, one a tick: the slider steps from the value it was last painted with.
		FString Button = Step, Times;
		Step.Split(TEXT("*"), &Button, &Times);
		const FKey Key = Button == TEXT("A")       ? EKeys::Gamepad_FaceButton_Bottom
		                 : Button == TEXT("B")     ? EKeys::Gamepad_FaceButton_Right
		                 : Button == TEXT("Down")  ? EKeys::Gamepad_DPad_Down
		                 : Button == TEXT("Up")    ? EKeys::Gamepad_DPad_Up
		                 : Button == TEXT("Left")  ? EKeys::Gamepad_DPad_Left
		                                           : EKeys::Gamepad_DPad_Right;
		FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		const ARidePawn* RiderPawn = Rider();
		const Veloverse::FRideGoal Goal = RiderPawn ? RiderPawn->Profile.Goal : Veloverse::FRideGoal();
		UE_LOG(LogTemp, Display, TEXT("RIDE goal key %s: focus %s, period %d measure %d minutes %d metres %.0f"),
		       *Step, *Menu->Focused(), static_cast<int32>(Goal.Period), static_cast<int32>(Goal.Measure),
		       Goal.Minutes(), Goal.Metres());
		static int32 Pressed = 0;
		if (++Pressed < FCString::Atoi(*Times))
		{
			return;
		}
		Pressed = 0;
	}
	++TourStep;
}

// -RideTourDelete: Start screen with thousands commas, Stats with this week the best, Ride history's
// Delete ride button, the confirm dialog (Cancel default, tested with controller A), the list after
// deleting one ride, the empty list after deleting the last ride, and the empty start screen.
void ARidePlayerController::DeleteTour()
{
	auto SendKey = [](const FKey& Key)
	{
		FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
	};
	auto Shot = [this](const TCHAR* Name)
	{
		const FString File = TourDir / FString::Printf(TEXT("delete_%s.png"), Name);
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	};
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	if (!Menu)
	{
		Quit();
		return;
	}
	switch (TourStep)
	{
	case 0: Shot(TEXT("start_thousands")); break;
	case 1: Menu->Show(ERideMenuPage::Stats); break;
	case 2: Shot(TEXT("stats_best")); break;
	case 3:
		Menu->RefreshRideHistory();
		Menu->Show(ERideMenuPage::Summary);
		break;
	case 4: Shot(TEXT("button")); break;
	case 5: SendKey(EKeys::Gamepad_DPad_Down); break; // turn on keyboard/controller focus ring
	case 6: Menu->ClickHit(TEXT("delete_ride")); break;
	case 7:
		UE_LOG(LogTemp, Display, TEXT("RIDE delete confirm: open=%d focus=%s history=%d"), Menu->DeleteConfirmOpen(),
		       *Menu->Focused(), Menu->HistoryCount());
		Shot(TEXT("confirm"));
		break;
	case 8: SendKey(EKeys::Gamepad_FaceButton_Bottom); break; // default choice is Cancel
	case 9:
		UE_LOG(LogTemp, Display, TEXT("RIDE delete after cancel: open=%d focus=%s history=%d"),
		       Menu->DeleteConfirmOpen(), *Menu->Focused(), Menu->HistoryCount());
		Menu->ClickHit(TEXT("delete_ride"));
		break;
	case 10: SendKey(EKeys::Gamepad_DPad_Right); break; // focus Delete ride
	case 11:
		UE_LOG(LogTemp, Display, TEXT("RIDE delete confirm focused: open=%d focus=%s history=%d"),
		       Menu->DeleteConfirmOpen(), *Menu->Focused(), Menu->HistoryCount());
		SendKey(EKeys::Gamepad_FaceButton_Bottom);
		break;
	case 12:
		UE_LOG(LogTemp, Display, TEXT("RIDE delete after first: open=%d focus=%s history=%d"),
		       Menu->DeleteConfirmOpen(), *Menu->Focused(), Menu->HistoryCount());
		Shot(TEXT("after"));
		break;
	case 13: Menu->ClickHit(TEXT("delete_ride")); break;
	case 14: SendKey(EKeys::Gamepad_DPad_Right); break;
	case 15: SendKey(EKeys::Gamepad_FaceButton_Bottom); break;
	case 16:
		UE_LOG(LogTemp, Display, TEXT("RIDE delete after last: open=%d focus=%s history=%d"),
		       Menu->DeleteConfirmOpen(), *Menu->Focused(), Menu->HistoryCount());
		Shot(TEXT("empty"));
		break;
	case 17: SendKey(EKeys::Gamepad_FaceButton_Right); break; // back to Start
	case 18: Shot(TEXT("empty_start")); break;
	default: Quit(); return;
	}
	++TourStep;
}

// -RideTourReview: Ride history review page for the newest demo ride, saved as review.png.
void ARidePlayerController::ReviewTour()
{
	auto Shot = [this](const TCHAR* Name)
	{
		const FString File = TourDir / FString::Printf(TEXT("%s.png"), Name);
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	};
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	if (!Menu)
	{
		Quit();
		return;
	}
	switch (TourStep)
	{
	case 0:
		Menu->RefreshRideHistory();
		Menu->Show(ERideMenuPage::Summary);
		break;
	case 1: break; // let the menu paint and build its hits
	case 2: Shot(TEXT("review")); break;
	default: Quit(); return;
	}
	++TourStep;
}

// -RideTourPause: Settings (without World), then a short ride, the pause menu (Resume keeps the
// first focus), and stepping Weather and Time of day with controller keys.
void ARidePlayerController::PauseTour()
{
	static const TCHAR* const Steps[] = {
		TEXT("settings"),
		TEXT("shot settings"),
		TEXT("ride"),
		TEXT("pause"),
		TEXT("shot default"),
		// First directional press reveals focus on resume; then end, trainer, settings, home, quit,
		// and on to the world strip below the card: pause_weather.
		TEXT("Down"), TEXT("Down"), TEXT("Down"), TEXT("Down"), TEXT("Down"), TEXT("Down"), TEXT("Down"),
		TEXT("Right"), TEXT("Right"), TEXT("Right"), // Auto -> Clear -> Overcast -> Rain
		TEXT("wait"),
		TEXT("shot weather"),
		TEXT("Down"), // pause_time
		TEXT("Right"), TEXT("Right"), TEXT("Right"), // Auto -> Morning -> Midday -> Evening
		TEXT("wait"),
		TEXT("shot changed"),
		TEXT("quit")};
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	if (TourStep >= UE_ARRAY_COUNT(Steps))
	{
		Quit();
		return;
	}
	const FString Step = Steps[TourStep];
	if (Step == TEXT("settings"))
	{
		Open(ERideMenuPage::Settings);
		Menu->SetTab(ERideSettingsTab::Graphics);
	}
	else if (Step == TEXT("ride"))
	{
		const ARidePawn* RiderPawn = Rider();
		if (InMenu() && RiderPawn && !RiderPawn->bStarted)
		{
			Ride();
		}
		if (RiderPawn && RiderPawn->Elapsed < TourRide)
		{
			return;
		}
	}
	else if (Step == TEXT("pause"))
	{
		ShowPause();
		UE_LOG(LogTemp, Display, TEXT("RIDE pause opened: focus %s"), *Menu->Focused());
	}
	else if (Step == TEXT("wait"))
	{
		// One extra timer interval for the live blurred sky/rain behind the card to settle.
	}
	else if (Step == TEXT("quit"))
	{
		Quit();
	}
	else if (Step.StartsWith(TEXT("shot ")))
	{
		const FString File = TourDir / FString::Printf(TEXT("pause_%s.png"), *Step.RightChop(5));
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	}
	else
	{
		const FKey Key = Step == TEXT("Down") ? EKeys::Gamepad_DPad_Down
		                 : Step == TEXT("Up") ? EKeys::Gamepad_DPad_Up
		                 : Step == TEXT("Left") ? EKeys::Gamepad_DPad_Left
		                                        : EKeys::Gamepad_DPad_Right;
		FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		const ARidePawn* RiderPawn = Rider();
		UE_LOG(LogTemp, Display, TEXT("RIDE pause key %s: focus %s, weather %d, time %d"),
		       *Step, *Menu->Focused(), RiderPawn ? RiderPawn->Profile.Weather : -1,
		       RiderPawn ? RiderPawn->Profile.TimeOfDay : -1);
	}
	++TourStep;
}

// -RideTourRace: a race chosen on the route page, its stills, a pause, a second race and the end of
// the ride. The stretches between the stills run four times over.
void ARidePlayerController::RaceTour()
{
	ARidePawn* RiderPawn = Rider();
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (!RiderPawn || (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle))
	{
		return;
	}
	const Veloverse::FRaceState Race = RiderPawn->RaceState();
	const double Done = Race.LengthM > 0.0 ? Race.DoneM / Race.LengthM : 0.0;
	auto Shot = [this](const TCHAR* Name)
	{
		const FString File = TourDir / FString::Printf(TEXT("race_%s.png"), Name);
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	};
	auto Click = [this](const TCHAR* Key)
	{
		Menu->ClickHit(Key);
		UE_LOG(LogTemp, Display, TEXT("RIDE race tour: clicked %s"), Key);
	};
	// Fast forward until the race gets there; the still waits a step at the ride's own speed.
	auto RideUntil = [this](bool bThere)
	{
		UGameplayStatics::SetGlobalTimeDilation(this, bThere ? 1.f : 4.f);
		return bThere;
	};
	switch (TourStep)
	{
	case 0:
	{
		Open(ERideMenuPage::Routes);
		int32 Loop = TourRoute, Road = INDEX_NONE;
		for (int32 I = 0; I < RiderPawn->Routes.Num(); ++I)
		{
			const URideTrack* Track = RiderPawn->Routes[I];
			if (!Veloverse::RaceOffered(Track->bClosed, Track->Length()))
			{
				Road = I;
			}
			else if (TourRoute < 0 && (Loop < 0 || Track->Length() < RiderPawn->Routes[Loop]->Length()))
			{
				Loop = I;
			}
		}
		TourRoute = Loop;
		TourChange = Road;
		Menu->SetPendingRoute(Road != INDEX_NONE ? Road : Loop);
		break;
	}
	case 1:
		if (TourChange != INDEX_NONE)
		{
			Shot(TEXT("no_loop"));
		}
		break;
	case 2: Menu->SetPendingRoute(TourRoute); break;
	case 3: Click(TEXT("pacer_prev")); break; // back from Solo: Race
	case 4: Click(TEXT("race_laps_dn")); break;
	case 5: Shot(TEXT("choice")); break;
	case 6: Click(TEXT("start")); break;
	case 7:
		if (RiderPawn->RouteLoadTimer > 0.f)
		{
			return; // the loading curtain
		}
		Shot(TEXT("grid"));
		break;
	case 8:
		if (!RideUntil(Done > 0.3))
		{
			return;
		}
		break;
	case 9: Shot(TEXT("mid")); break;
	case 10:
		ShowPause();
		UE_LOG(LogTemp, Display, TEXT("RIDE race tour: paused at %.0f m"), Race.DoneM);
		break;
	case 11: Shot(TEXT("paused")); break;
	case 12:
		UE_LOG(LogTemp, Display, TEXT("RIDE race tour: resumed at %.0f m"), Race.DoneM);
		Click(TEXT("resume"));
		break;
	case 13:
		if (!RideUntil(Race.bLastLap && Done > 0.7))
		{
			return;
		}
		break;
	case 14: Shot(TEXT("last_lap")); break;
	case 15:
		if (!RideUntil(Race.bFinished))
		{
			return;
		}
		break;
	case 16: Shot(TEXT("result")); break;
	case 17: ShowRoutes(); break;
	case 18: Click(TEXT("start")); break; // Confirm: the next race
	case 19: Shot(TEXT("second")); break;
	case 20: ShowPause(); break;
	case 21: Click(TEXT("end")); break;
	case 22: Shot(TEXT("summary")); break;
	default: Quit(); break;
	}
	++TourStep;
}

void ARidePlayerController::SharedTour()
{
	ARidePawn* RiderPawn = Rider();
	if (!RiderPawn)
	{
		return;
	}
	static const bool bHostileOnly = FParse::Param(FCommandLine::Get(), TEXT("RideTourSharedHostile"));
	static const bool bEmptyOnly = FParse::Param(FCommandLine::Get(), TEXT("RideTourSharedEmpty"));
	static const bool bShareCheck = FParse::Param(FCommandLine::Get(), TEXT("RideTourShareCheck"));
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	if (bShareCheck)
	{
		static uint64 CoastalLocalId = 0;
		static uint64 ExtraLocalId = 0;
		static int32 WaitTicks = 0;
		auto ShotShare = [&](const TCHAR* Name)
		{
			const FString File = TourDir / Name;
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		};
		switch (TourStep)
		{
		case 0:
		{
			ExtraLocalId = 0;
			CoastalLocalId = 0;
			for (const ARidePawn::FCustomRoute& Cr : RiderPawn->CustomRoutes)
			{
				if (Cr.Title == TEXT("First Extra Route"))
				{
					ExtraLocalId = Cr.LocalId;
				}
				else if (Cr.Title == TEXT("My Coastal Loop"))
				{
					CoastalLocalId = Cr.LocalId;
				}
			}
			UE_LOG(LogTemp, Display, TEXT("RIDE share_check setup count=%d extra_id=%llu coastal_id=%llu"),
			       RiderPawn->CustomRoutes.Num(), static_cast<unsigned long long>(ExtraLocalId),
			       static_cast<unsigned long long>(CoastalLocalId));
			Open(ERideMenuPage::Routes);
			Menu->SetRouteTab(1);
			Menu->OpenSharePageForId(CoastalLocalId);
			break;
		}
		case 1: ShotShare(TEXT("share_page.png")); break;
		case 2:
		{
			const bool bFirst = Menu->SubmitShare();
			const bool bSecond = Menu->SubmitShare(); // must be refused while publishing
			const bool bBusyAfterFirst = RiderPawn->IsPublishingCustomRoute(CoastalLocalId);
			// Open another route's share page and return: must not bleed busy state or clear it.
			bool bExtraBusy = false;
			if (ExtraLocalId != 0)
			{
				Menu->OpenSharePageForId(ExtraLocalId);
				bExtraBusy = RiderPawn->IsPublishingCustomRoute(ExtraLocalId);
				Menu->OpenSharePageForId(CoastalLocalId);
			}
			const bool bBusyAfterReopen = RiderPawn->IsPublishingCustomRoute(CoastalLocalId);
			// Delete the route sitting before Coastal in CustomRoutes while publish is in flight!
			bool bDeletedExtra = false;
			const int32 ExtraIdx = RiderPawn->CustomRouteIndexForLocalId(ExtraLocalId);
			if (ExtraIdx != INDEX_NONE && RiderPawn->CustomRoutes[ExtraIdx].Track.IsValid())
			{
				const int32 RouteIdx = RiderPawn->Routes.IndexOfByKey(RiderPawn->CustomRoutes[ExtraIdx].Track.Get());
				if (RouteIdx != INDEX_NONE)
				{
					RiderPawn->DeleteCustomRoute(RouteIdx);
					bDeletedExtra = (RiderPawn->CustomRouteIndexForLocalId(ExtraLocalId) == INDEX_NONE);
				}
			}
			UE_LOG(LogTemp, Display,
			       TEXT("RIDE share_async_guards first=%d second=%d busy1=%d extra_busy=%d busy_reopen=%d deleted_extra=%d count_now=%d"),
			       bFirst ? 1 : 0, bSecond ? 1 : 0, bBusyAfterFirst ? 1 : 0, bExtraBusy ? 1 : 0,
			       bBusyAfterReopen ? 1 : 0, bDeletedExtra ? 1 : 0, RiderPawn->CustomRoutes.Num());
			WaitTicks = 0;
			break;
		}
		case 3:
			if (RiderPawn->IsPublishingCustomRoute(CoastalLocalId) && ++WaitTicks < 100)
			{
				return;
			}
			{
				const int32 Idx = RiderPawn->CustomRouteIndexForLocalId(CoastalLocalId);
				const FString WId = Idx != INDEX_NONE ? RiderPawn->CustomRoutes[Idx].WorkshopId : FString();
				const FString Title = Idx != INDEX_NONE ? RiderPawn->CustomRoutes[Idx].Title : FString();
				UE_LOG(LogTemp, Display, TEXT("RIDE share_async_done idx=%d title=%s workshop_id=%s count=%d"),
				       Idx, *Title, *WId, RiderPawn->CustomRoutes.Num());
			}
			break;
		case 4: ShotShare(TEXT("share_done.png")); break;
		case 5:
			Menu->SetShareName(TEXT("Harbor Shared Updated"));
			Menu->SubmitShare();
			WaitTicks = 0;
			break;
		case 6:
			if (RiderPawn->IsPublishingCustomRoute(CoastalLocalId) && ++WaitTicks < 100)
			{
				return;
			}
			{
				const int32 Idx = RiderPawn->CustomRouteIndexForLocalId(CoastalLocalId);
				const FString WId = Idx != INDEX_NONE ? RiderPawn->CustomRoutes[Idx].WorkshopId : FString();
				UE_LOG(LogTemp, Display, TEXT("RIDE share_update_done idx=%d workshop_id=%s"), Idx, *WId);
			}
			break;
		case 7: ShotShare(TEXT("share_updated.png")); break;
		case 8:
		{
			const int32 Idx = RiderPawn->CustomRouteIndexForLocalId(CoastalLocalId);
			if (Idx != INDEX_NONE && RiderPawn->CustomRoutes[Idx].Track.IsValid())
			{
				URideTrack* ActiveTr = RiderPawn->CustomRoutes[Idx].Track.Get();
				const int32 RouteIdx = RiderPawn->Routes.IndexOfByKey(ActiveTr);
				RiderPawn->UseRoute(RouteIdx, false);
				Ride();
				const bool bUpdated = RiderPawn->UpdateCustomRouteByLocalId(
				    CoastalLocalId, TEXT("Should Fail"), {TEXT("QUAY"), TEXT("J606_N")}, false);
				const bool bSameTrack = (RiderPawn->Track.Get() == ActiveTr);
				UE_LOG(LogTemp, Display, TEXT("RIDE midride_edit_refused updated=%d same_track=%d"),
				       bUpdated ? 1 : 0, bSameTrack ? 1 : 0);
			}
			break;
		}
		default: Quit(); return;
		}
		++TourStep;
		return;
	}
	if (bHostileOnly)
	{
		static constexpr const TCHAR* WhyNames[] = {
		    TEXT("Ok"),       TEXT("NeedsMap"),     TEXT("NoLongerFits"), TEXT("NoFolder"),
		    TEXT("NoFile"),   TEXT("ExtraFile"),    TEXT("NotRegular"),   TEXT("TooBig"),
		    TEXT("Unreadable"), TEXT("NotJson"),    TEXT("Escape"),       TEXT("UnknownField"),
		    TEXT("RepeatedField"), TEXT("MissingField"), TEXT("WrongType"), TEXT("TooDeep"),
		    TEXT("BadVersion"), TEXT("BadMap"),     TEXT("StopCount"),    TEXT("BadStop")};
		for (const ARidePawn::FSharedRouteEntry& E : RiderPawn->SharedRoutes)
		{
			const int32 W = static_cast<int32>(E.Why);
			const TCHAR* WName = (W >= 0 && W < UE_ARRAY_COUNT(WhyNames)) ? WhyNames[W] : TEXT("Unknown");
			UE_LOG(LogTemp, Display, TEXT("RIDE hostile_check id=%s why=%s metres=%.1f climb=%.1f name=%s"),
			       *E.ItemId, WName, E.Metres, E.Climb, *E.Name);
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE hostile_check done count=%d"), RiderPawn->SharedRoutes.Num());
		Quit();
		return;
	}
	if (bEmptyOnly)
	{
		if (TourStep == 0)
		{
			Open(ERideMenuPage::Routes);
			Menu->SetRouteTab(2);
		}
		else if (TourStep == 1)
		{
			const FString File = TourDir / TEXT("shared_empty.png");
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		}
		else
		{
			Quit();
		}
		++TourStep;
		return;
	}
	auto Shot = [&](const TCHAR* Name)
	{
		const FString File = TourDir / Name;
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	};
	auto FindShared = [&](Veloverse::SharedRoute::EWhy Want, const TCHAR* SkipId = nullptr) -> int32
	{
		for (int32 I = 0; I < RiderPawn->SharedRoutes.Num(); ++I)
		{
			if (RiderPawn->SharedRoutes[I].Why == Want &&
			    (!SkipId || !RiderPawn->SharedRoutes[I].ItemId.Equals(SkipId)))
			{
				return I;
			}
		}
		return INDEX_NONE;
	};
	static FString SelectedIdBefore;
	static int32 SelectedIdxBefore = INDEX_NONE;
	static int32 RouteIdxBefore = INDEX_NONE;
	switch (TourStep)
	{
	case 0:
		Open(ERideMenuPage::Routes);
		Menu->SetRouteTab(1);
		if (RiderPawn->CustomRoutes.Num() > 0 && RiderPawn->CustomRoutes[0].Track.IsValid())
		{
			Menu->SelectPendingRoute(RiderPawn->Routes.IndexOfByKey(RiderPawn->CustomRoutes[0].Track.Get()));
		}
		break;
	case 1: Shot(TEXT("my_routes.png")); break;
	case 2:
		if (RiderPawn->CustomRoutes.Num() > 0)
		{
			Menu->OpenSharePage(0);
		}
		break;
	case 3: Shot(TEXT("share_page.png")); break;
	case 4:
		if (RiderPawn->CustomRoutes.Num() > 0)
		{
			Menu->SubmitShare();
			UE_LOG(LogTemp, Display, TEXT("RIDE share_after_first workshop_id=%s"),
			       *RiderPawn->CustomRoutes[0].WorkshopId);
		}
		break;
	case 5: Shot(TEXT("share_done.png")); break;
	case 6:
		if (RiderPawn->CustomRoutes.Num() > 0)
		{
			Menu->SetShareName(TEXT("Harbor Shared Updated"));
			Menu->SubmitShare();
			UE_LOG(LogTemp, Display, TEXT("RIDE share_after_update workshop_id=%s"),
			       *RiderPawn->CustomRoutes[0].WorkshopId);
		}
		break;
	case 7: Shot(TEXT("share_updated.png")); break;
	case 8:
		Open(ERideMenuPage::Routes);
		Menu->SetRouteTab(2);
		if (const int32 Idx = FindShared(Veloverse::SharedRoute::EWhy::Ok); Idx != INDEX_NONE)
		{
			Menu->SelectPendingShared(Idx);
		}
		break;
	case 9:
	{
		Shot(TEXT("shared_good.png"));
		// Demonstrate review bug 2: insert a new item that sorts BEFORE the selected item and refresh.
		SelectedIdBefore = Menu->SelectedSharedItemId();
		SelectedIdxBefore = Menu->SelectedSharedIndex();
		RouteIdxBefore = Menu->SelectedRouteIndex();
		FString FakeDir;
		if (FParse::Value(FCommandLine::Get(), TEXT("RideFakeWorkshop="), FakeDir) && !FakeDir.IsEmpty())
		{
			const FString NewItemDir = FakeDir / TEXT("items/01");
			const FString NewTitleFile = FakeDir / TEXT("titles/01.txt");
			IFileManager::Get().MakeDirectory(*NewItemDir, true);
			IFileManager::Get().MakeDirectory(*(FakeDir / TEXT("titles")), true);
			FFileHelper::SaveStringToFile(
			    TEXT("{\"format\":1,\"map\":\"harbour_isle\",\"roads\":1,\"loop\":true,\"stops\":[\"QUAY\",\"J606_N\"]}"),
			    *(NewItemDir / TEXT("route.json")), FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
			FFileHelper::SaveStringToFile(TEXT("Alpha Inserted First"), *NewTitleFile,
			                              FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
			RiderPawn->RequestSharedRoutesRefresh();
		}
		break;
	}
	case 10:
	{
		Menu->ReconcilePendingSelection(RiderPawn);
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE shared_selection_preserved id_before=%s id_after=%s idx_before=%d idx_after=%d route_before=%d route_after=%d"),
		       *SelectedIdBefore, *Menu->SelectedSharedItemId(), SelectedIdxBefore, Menu->SelectedSharedIndex(),
		       RouteIdxBefore, Menu->SelectedRouteIndex());
		if (const int32 Idx = FindShared(Veloverse::SharedRoute::EWhy::NeedsMap); Idx != INDEX_NONE)
		{
			Menu->SelectPendingShared(Idx);
		}
		break;
	}
	case 11: Shot(TEXT("shared_wrong_map.png")); break;
	case 12:
		if (const int32 Idx = FindShared(Veloverse::SharedRoute::EWhy::NoLongerFits); Idx != INDEX_NONE)
		{
			Menu->SelectPendingShared(Idx);
		}
		break;
	case 13: Shot(TEXT("shared_no_fit.png")); break;
	case 14:
		if (const int32 Idx = FindShared(Veloverse::SharedRoute::EWhy::Ok); Idx != INDEX_NONE)
		{
			Menu->SelectPendingShared(Idx);
			const bool bStarted = Menu->RideSelectedShared();
			UE_LOG(LogTemp, Display, TEXT("RIDE shared_ride_started=%d title=%s"), bStarted ? 1 : 0,
			       RiderPawn->Track ? *RiderPawn->Track->Title : TEXT("none"));
		}
		break;
	case 15:
	{
		if (RiderPawn->Elapsed < TourRide)
		{
			return;
		}
		// Demonstrate review bug 3: refresh mid-ride defers, and flushing keeps active track unique in Routes.
		RiderPawn->RequestSharedRoutesRefresh();
		const bool bDirty = RiderPawn->bSharedRoutesDirty;
		RiderPawn->FlushSharedRoutesRefresh();
		int32 ActiveTrackCount = 0;
		for (const TObjectPtr<URideTrack>& Tr : RiderPawn->Routes)
		{
			if (Tr.Get() == RiderPawn->Track.Get())
			{
				++ActiveTrackCount;
			}
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE shared_midride_refresh dirty=%d active_track_count=%d"), bDirty ? 1 : 0,
		       ActiveTrackCount);
		UE_LOG(LogTemp, Display, TEXT("RIDE shared_ridden elapsed=%.1f dist_m=%.1f speed=%.1f title=%s"),
		       RiderPawn->Elapsed, RiderPawn->Distance / 100.0, RiderPawn->Speed,
		       RiderPawn->Track ? *RiderPawn->Track->Title : TEXT("none"));
		Shot(TEXT("shared_ridden.png"));
		break;
	}
	case 16:
		Open(ERideMenuPage::Routes);
		Menu->SetRouteTab(2);
		if (const int32 Idx = FindShared(Veloverse::SharedRoute::EWhy::NoLongerFits); Idx != INDEX_NONE)
		{
			const FString RemovedId = RiderPawn->SharedRoutes[Idx].ItemId;
			UE_LOG(LogTemp, Display, TEXT("RIDE shared_remove_before=%d removing=%s"),
			       RiderPawn->SharedRoutes.Num(), *RemovedId);
			Menu->SelectPendingShared(Idx);
			Menu->RemoveSelectedShared();
			const int32 AfterRemove = RiderPawn->SharedRoutes.Num();
			// Demonstrate review bug 1: refresh right after remove must not bring the item back.
			Menu->RefreshSharedList();
			const bool bPresent = RiderPawn->SharedRoutes.ContainsByPredicate(
			    [&](const ARidePawn::FSharedRouteEntry& E) { return E.ItemId == RemovedId; });
			UE_LOG(LogTemp, Display, TEXT("RIDE shared_remove_after=%d after_refresh=%d removed_present=%d"),
			       AfterRemove, RiderPawn->SharedRoutes.Num(), bPresent ? 1 : 0);
		}
		break;
	case 17: Shot(TEXT("shared_after_remove.png")); break;
	default: Quit(); return;
	}
	++TourStep;
}

// Exercise the shared modal with Escape and controller input, using the demo workout fixture.
void ARidePlayerController::DeleteWorkoutTour()
{
	const auto SendKey = [](const FKey& Key)
	{
		FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
		FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(Key, FModifierKeysState(), 0, false, 0, 0));
	};
	const auto Shot = [this](const TCHAR* Name)
	{
		const FString File = TourDir / Name;
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
	};
	ARidePawn* Ride = Rider();
	if (!Menu || !Ride)
	{
		Quit();
		return;
	}
	float Settle = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
	if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
	{
		return;
	}
	switch (TourStep)
	{
	case 0:
		Ride->bStarted = true; // pause with the chase camera as the background
		Menu->Show(ERideMenuPage::Workouts);
		break;
	case 1: Menu->ClickHit(TEXT("wk_cat1")); break; // Endurance: fixture plus the built-in
	case 2:
	{
		const auto Library = ARidePawn::WorkoutLibrary(Ride->Ftp);
		const int32 Demo = Library.IndexOfByPredicate([](const Veloverse::FWorkout& W) { return W.SourceFile == "demo.zwo"; });
		if (!Library.IsValidIndex(Demo))
		{
			Quit();
			return;
		}
		Menu->ClickHit(FString::Printf(TEXT("wk_item%d"), Demo));
		Ride->StartWorkout(Library[Demo]);
		break;
	}
	case 3: Menu->ClickHit(TEXT("delete_workout")); break; // unavailable while riding it
	case 4:
		UE_LOG(LogTemp, Display, TEXT("RIDE workout delete blocked while riding: %d"),
		       !Menu->DeleteConfirmOpen());
		Ride->EndWorkout();
		break;
	case 5: Shot(TEXT("workout-list.png")); break;
	case 6: Menu->ClickHit(TEXT("delete_workout")); break;
	case 7:
		UE_LOG(LogTemp, Display, TEXT("RIDE workout delete Cancel focused: %d"),
		       Menu->DeleteConfirmOpen() && Menu->Focused() == TEXT("del_cancel"));
		Shot(TEXT("workout-confirm.png"));
		break;
	case 8: SendKey(EKeys::Escape); break;
	case 9:
		UE_LOG(LogTemp, Display, TEXT("RIDE workout delete Escape closed modal: %d"), !Menu->DeleteConfirmOpen());
		Menu->ClickHit(TEXT("delete_workout"));
		break;
	case 10: SendKey(EKeys::Gamepad_FaceButton_Bottom); break; // Cancel by default
	case 11:
		UE_LOG(LogTemp, Display, TEXT("RIDE workout delete controller Cancel closed modal: %d"), !Menu->DeleteConfirmOpen());
		Menu->ClickHit(TEXT("delete_workout"));
		break;
	case 12: SendKey(EKeys::Gamepad_DPad_Right); break;
	case 13:
	{
		// Queue the same workout without starting the ride; confirming must unpick it.
		for (const auto& W : ARidePawn::WorkoutLibrary(Ride->Ftp))
		{
			if (W.SourceFile == "demo.zwo")
			{
				Ride->StartWorkout(W);
				break;
			}
		}
		Ride->bStarted = false;
		SendKey(EKeys::Gamepad_FaceButton_Bottom);
		Ride->bStarted = true;
		UE_LOG(LogTemp, Display, TEXT("RIDE workout delete cleared queued workout: %d"), !Ride->Workout.Active());
		break;
	}
	case 14: Shot(TEXT("workout-after.png")); break;
	default:
		Ride->bStarted = false; // this was a menu tour, not a ride to save
		Quit();
		return;
	}
	++TourStep;
}

// Reuses the normal Stats card paint, input and scrolling; no bespoke screenshots.
void ARidePlayerController::ChartTour()
{
	if (!Menu) { Quit(); return; }
	float Settle = 0.f;
	const TCHAR* Args = FCommandLine::Get();
	FParse::Value(Args,TEXT("RideTourSettle="),Settle);
	if (GetWorld()->GetRealTimeSeconds() < Settle) return;
	const FString& Batch = ChartTourBatch;
	if (Batch.StartsWith(TEXT("bench")))
	{
		const bool Enabled = Batch == TEXT("bench_on");
		if (TourStep == 0)
		{
			IConsoleManager::Get().FindConsoleVariable(TEXT("ride.StatsCharts"))->Set(Enabled ? 1 : 0);
			Menu->Show(ERideMenuPage::Stats);
			Menu->SetStatsAdvanced(true);
			Menu->ScrollStatsForTour(0);
			UE_LOG(LogTemp, Display, TEXT("RIDE Stats bench %s stationary"), *Batch);
		}
		else if (TourStep == 7)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE Stats bench %s scroll"), *Batch);
		}
		else if (TourStep >= 21) { Quit(); return; }
		++TourStep;
		return;
	}
	if (Batch.StartsWith(TEXT("builder_")))
	{
		if (TourStep == 0)
		{
			Menu->Show(ERideMenuPage::Stats);
			Menu->SetStatsAdvanced(true);
			++TourStep;
			return;
		}
		static constexpr const TCHAR* Review[] = {
		    TEXT("place"),TEXT("@normal"),TEXT("arrange"),TEXT("@edit-graphs"),TEXT("hidden"),TEXT("@hidden-graphs"),
		    TEXT("back"),TEXT("add"),TEXT("zones"),TEXT("@start-from"),TEXT("new"),TEXT("mouse-build"),
		    TEXT("tab-metric"),TEXT("keyboard-metric"),TEXT("controller-option"),TEXT("controller-list-back"),TEXT("metric"),TEXT("training"),
		    TEXT("group"),TEXT("each-ride"),TEXT("filter"),TEXT("workouts"),TEXT("metric"),TEXT("@builder-list"),
		    TEXT("list-back"),TEXT("@builder"),TEXT("cancel"),TEXT("discard"),TEXT("zones"),TEXT("use"),
		    TEXT("@partly-editable"),TEXT("cancel"),TEXT("bad"),TEXT("use"),TEXT("@broken-file"),
		    TEXT("file-back"),TEXT("reserved"),TEXT("use"),TEXT("@reserved-name"),
		    TEXT("file-back"),TEXT("cancel"),TEXT("delete-fixture"),TEXT("@delete-confirmation")
		};
		static constexpr const TCHAR* Create[] = {
		    TEXT("place"),TEXT("normal"),TEXT("arrange"),TEXT("add"),TEXT("mouse-build"),
		    TEXT("tab-metric"),TEXT("keyboard-metric"),TEXT("controller-option"),TEXT("controller-list-back"),
		    TEXT("metric"),TEXT("training"),TEXT("group"),TEXT("each-ride"),TEXT("save-and-leave"),TEXT("return-to-stats"),
		    TEXT("scroll-arrange-top"),TEXT("move-created"),TEXT("persisted-order"),TEXT("moved-focus")
		};
		static constexpr const TCHAR* Resume[] = {
		    TEXT("place"),TEXT("normal"),TEXT("arrange"),TEXT("persisted-order"),
		    TEXT("edit-created"),TEXT("type-name"),TEXT("end-typing"),TEXT("escape-discard"),TEXT("discard"),TEXT("returned-to-card"),
		    TEXT("hide-created"),TEXT("check-hidden"),TEXT("undo-hide"),TEXT("persisted-order"),
		    TEXT("hide-created"),TEXT("check-hidden"),TEXT("hidden"),TEXT("restore-created"),TEXT("check-appended"),
		    TEXT("back"),TEXT("hide-created"),TEXT("check-hidden"),TEXT("hidden"),TEXT("delete-created"),
		    TEXT("delete-confirmation"),TEXT("keep-created"),TEXT("delete-created"),TEXT("delete-confirmation"),
		    TEXT("select-delete"),TEXT("delete"),TEXT("check-deleted")
		};
		static constexpr const TCHAR* Live[] = {
		    TEXT("place"),TEXT("normal"),TEXT("arrange"),TEXT("edit-fixture"),TEXT("preview-ready"),
		    TEXT("select-name"),TEXT("long-name"),TEXT("@long-name-selected"),
		    TEXT("type-name"),TEXT("end-typing"),TEXT("outside-edit"),TEXT("@outside-changed"),
		    TEXT("review-change"),TEXT("close-change"),TEXT("outside-delete"),TEXT("@outside-missing"),
		    TEXT("copy-and-leave"),TEXT("return-to-stats")
		};
		static constexpr const TCHAR* Empty[] = {
		    TEXT("place"),TEXT("@empty-stats"),TEXT("arrange"),TEXT("@empty-arrange"),
		    TEXT("add"),TEXT("mouse-build"),TEXT("@empty-preview")
		};
		static constexpr const TCHAR* NoMatches[] = {
		    TEXT("place"),TEXT("normal"),TEXT("arrange"),TEXT("add"),TEXT("mouse-build"),
		    TEXT("filter"),TEXT("workouts"),TEXT("@no-matches")
		};
		static constexpr const TCHAR* Bench[] = {
		    TEXT("place"),TEXT("normal"),TEXT("arrange"),TEXT("add"),TEXT("mouse-build"),
		    TEXT("group"),TEXT("each-ride"),TEXT("range"),TEXT("all-time"),
		    TEXT("preview-ready"),TEXT("rapid-preview"),TEXT("latest-preview"),
		    TEXT("bench-start"),TEXT("bench-done"),TEXT("@builder")
		};
		TArrayView<const TCHAR* const> Steps(Review);
		if (Batch==TEXT("builder_create")) Steps=MakeArrayView(Create);
		else if (Batch==TEXT("builder_resume")) Steps=MakeArrayView(Resume);
		else if (Batch.StartsWith(TEXT("builder_live_"))) Steps=MakeArrayView(Live);
		else if (Batch.StartsWith(TEXT("builder_empty_"))) Steps=MakeArrayView(Empty);
		else if (Batch.StartsWith(TEXT("builder_nomatch_"))) Steps=MakeArrayView(NoMatches);
		else if (Batch.StartsWith(TEXT("builder_bench_"))) Steps=MakeArrayView(Bench);
		const int Limit=Steps.Num();
		if (TourStep>Limit)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE graph tour %s passed"), *Batch);
			Quit();
			return;
		}
		FStringView Step(Steps[TourStep-1]);
		const bool Shot=Step[0]==TEXT('@');
		if (Shot) Step.RightChopInline(1);
		const double Now = GetWorld()->GetRealTimeSeconds();
		if (!Menu->DriveChartEditorForTour(Step))
		{
			if (ChartStepAt > 0. && Now-ChartStepAt > 25.)
			{
				UE_LOG(LogTemp, Error, TEXT("RIDE graph tour %s timed out at %s"), *Batch, *FString(Step));
				Quit();
			}
			else if (ChartStepAt == 0.) ChartStepAt=Now;
			return;
		}
		ChartStepAt = Now;
		UE_LOG(LogTemp, Display, TEXT("RIDE graph tour step %s"), *FString(Step));
		if (Shot)
		{
			const FString File=TourDir/(FString(Step)+TEXT(".png"));
			FScreenshotRequest::RequestScreenshot(File,true,false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		}
		++TourStep;
		return;
	}

	if (TourStep == 0)
	{
		Menu->Show(ERideMenuPage::Stats);
		Menu->SetStatsAdvanced(true);
		++TourStep;
		return;
	}
	const bool Fixture = Batch == TEXT("empty") || Batch == TEXT("single") || Batch == TEXT("broken");
	const int32 Count = Fixture ? 1 : Batch == TEXT("small") ? 8 : 9;
	const int32 Shot = (TourStep-1)/3;
	if (Shot >= Count) { Quit(); return; }
	const int32 Phase = (TourStep-1)%3;
	const bool Tooltip = !Fixture && Shot == 8;
	const int32 Id = Batch == TEXT("broken") ? Menu->FindLocalChartForTour("broken.chart.json") :
	                 Tooltip ? 1 : Shot == 7 ? 16 : 2*Shot;
	if (Id == INDEX_NONE)
	{
		Menu->PlaceChartForTour(0); // Make the first cards visible to start discovery.
		return;
	}
	if (Phase == 0)
	{
		if (!Menu->PlaceChartForTour(Id)) return;
	}
	else if (Phase == 1)
	{
		if (!Menu->ChartReadyForTour(Id))
		{
			// Local files are discovered when the first built-in cards become visible.
			// Its destination may be below the original scroll extent.
			Menu->PlaceChartForTour(Id);
			return;
		}
		if (Tooltip)
		{
			Menu->FocusChartForTour(Id);
			FSlateApplication::Get().ProcessKeyDownEvent(FKeyEvent(EKeys::Enter,FModifierKeysState(),0,false,0,0));
			FSlateApplication::Get().ProcessKeyUpEvent(FKeyEvent(EKeys::Enter,FModifierKeysState(),0,false,0,0));
		}
	}
	else
	{
		const FString Stem = Fixture ? Batch : Tooltip ? TEXT("keyboard-tooltip") : FString::Printf(TEXT("row-%02d"),Shot + 1);
		const FString File = TourDir/(Stem + TEXT(".png"));
		FScreenshotRequest::RequestScreenshot(File,true,false);
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"),*File);
	}
	++TourStep;
}

// -RideTourEveryRoute: each route picked by its card, reversed and confirmed, then turned round again,
// with a still of both pages; the last is left reversed, ended and restarted. The log's "RIDE every
// route" lines say what each page promised and what the rider got, and end in a count of mismatches.
void ARidePlayerController::EveryRouteTour()
{
	ARidePawn* R = Rider();
	if (!R || (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < 20.f))
	{
		return;
	}
	constexpr int32 Steps = 11;
	const int32 Total = R->Routes.Num(), Route = TourStep / Steps, Step = TourStep % Steps;
	++TourStep;
	auto Shot = [&](const TCHAR* Way)
	{
		const FString File = TourDir / FString::Printf(TEXT("route_%02d_%s.png"), Route, Way);
		FScreenshotRequest::RequestScreenshot(File, true, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE every route %d page %s: %s"), Route, Way, *Menu->RouteState());
	};
	auto Check = [&](int32 Index, bool bReversed, const TCHAR* When)
	{
		const FString Want = R->Routes[Index]->Title + (bReversed ? TEXT(" (Reverse)") : TEXT(""));
		const bool bOk = R->Track && R->Track->Title == Want && R->RouteIndex() == Index && R->bRouteReversed == bReversed;
		TourKeys += bOk ? 0 : 1;
		UE_LOG(LogTemp, Display, TEXT("RIDE every route %d %s: %s, riding %s, %.1f km"), Index, When, bOk ? TEXT("ok") : TEXT("WRONG"),
		       R->Track ? *R->Track->Title : TEXT("none"), R->Track ? R->Track->Length() / 100000.f : 0.f);
	};
	if (Route >= Total)
	{
		switch (Step)
		{
		case 0: EndRide(); break;
		case 1: Restart(); break;
		case 2: Check(Total - 1, true, TEXT("restarted")); break;
		case 3: FScreenshotRequest::RequestScreenshot(TourDir / TEXT("restarted.png"), true, false); break;
		case 5:
			UE_LOG(LogTemp, Display, TEXT("RIDE every route: %d routes, %d wrong"), Total, TourKeys);
			Quit();
			break;
		default: break;
		}
		return;
	}
	const bool bLast = Route == Total - 1;
	switch (Step)
	{
	case 0:
		TourKeys = FMath::Max(TourKeys, 0);
		ShowRoutes();
		Menu->SetPendingRoute(Route); // scrolls its card into view
		break;
	case 1: Menu->ClickHit(FString::Printf(TEXT("route%d"), Route)); break;
	case 2: Shot(TEXT("forward")); break;
	case 3: Menu->ClickHit(TEXT("start")); break;
	case 4: Check(Route, false, TEXT("forward")); break;
	case 5: ShowRoutes(); break;
	case 6: Menu->ClickHit(TEXT("route_reverse")); break;
	case 7: Shot(TEXT("reverse")); break;
	case 8: Menu->ClickHit(TEXT("start")); break;
	case 9:
		Check(Route, true, TEXT("reverse"));
		if (!bLast)
		{
			ShowRoutes();
		}
		break;
	default:
		if (!bLast)
		{
			Menu->ClickHit(TEXT("route_reverse")); // forward again for the next card
			Menu->ClickHit(TEXT("start"));
		}
		break;
	}
}

void ARidePlayerController::Tour()
{
	if (!ChartTourBatch.IsEmpty())
	{
		ChartTour();
		return;
	}
	if (FParse::Param(FCommandLine::Get(), TEXT("RideTourDeleteWorkout")))
	{
		DeleteWorkoutTour();
		return;
	}
	// -RideTourSetup takes just the welcome on an unfinished profile; -RideTourCredits also visits Credits.
	static const bool bSetupOnly = FParse::Param(FCommandLine::Get(), TEXT("RideTourSetup"));
	// -RideTourStrava extends the start/credits tour with the disconnected setup panel on a fresh profile.
	static const bool bStrava = FParse::Param(FCommandLine::Get(), TEXT("RideTourStrava"));
	if (bSetupOnly || bStrava || FParse::Param(FCommandLine::Get(), TEXT("RideTourCredits")))
	{
		float Settle = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
		if (GetWorld()->GetRealTimeSeconds() < Settle)
		{
			return;
		}
		if (bSetupOnly && TourStep > 0)
		{
			Quit();
		}
		else if (TourStep == 1)
		{
			Open(ERideMenuPage::Settings);
			Menu->SetTab(ERideSettingsTab::Credits);
		}
		else if (bStrava && TourStep == 5)
		{
			Menu->SetTab(ERideSettingsTab::Strava);
		}
		else if (TourStep == 0 || TourStep == 3 || (bStrava && TourStep == 7))
		{
			const FString File = TourDir / (bSetupOnly ? TEXT("setup.png") : TourStep == 0 ? TEXT("start.png") :
			                                TourStep == 3 ? TEXT("credits.png") : TEXT("strava.png"));
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		}
		else if (TourStep > (bStrava ? 8 : 4))
		{
			Quit();
		}
		++TourStep;
		return;
	}
	static const bool bRace = FParse::Param(FCommandLine::Get(), TEXT("RideTourRace"));
	if (bRace)
	{
		RaceTour();
		return;
	}
	static const bool bKit = FParse::Param(FCommandLine::Get(), TEXT("RideTourKit"));
	if (bKit)
	{
		KitTour();
		return;
	}
	static const bool bGoal = FParse::Param(FCommandLine::Get(), TEXT("RideTourGoal"));
	if (bGoal)
	{
		GoalTour();
		return;
	}
	static const bool bDelete = FParse::Param(FCommandLine::Get(), TEXT("RideTourDelete"));
	if (bDelete)
	{
		DeleteTour();
		return;
	}
	static const bool bReview = FParse::Param(FCommandLine::Get(), TEXT("RideTourReview"));
	if (bReview)
	{
		ReviewTour();
		return;
	}
	static const bool bPause = FParse::Param(FCommandLine::Get(), TEXT("RideTourPause"));
	if (bPause)
	{
		PauseTour();
		return;
	}
	static const bool bShared = FParse::Param(FCommandLine::Get(), TEXT("RideTourShared"));
	if (bShared)
	{
		SharedTour();
		return;
	}
	static const bool bWorkshopOffSteam = FParse::Param(FCommandLine::Get(), TEXT("RideTourWorkshopOffSteam"));
	if (bWorkshopOffSteam)
	{
		float Settle = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
		if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
		{
			return;
		}
		auto ShotOff = [&](const TCHAR* Name)
		{
			const FString File = TourDir / Name;
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		};
		ARidePawn* RiderPawn = Rider();
		IWorkshopProvider* W = VeloverseWorkshop::Provider();
		switch (TourStep)
		{
		case 0:
			UE_LOG(LogTemp, Display, TEXT("RIDE workshop_off_steam: provider=%s available=%d msg=%s"),
			       W ? *W->Name() : TEXT("none"), (W && W->IsAvailable()) ? 1 : 0,
			       W ? *W->UnavailableMessage() : TEXT(""));
			Open(ERideMenuPage::Routes);
			if (W && !W->IsAvailable())
			{
				Menu->SetIoStatus(W->UnavailableMessage(), 12.f);
				UE_LOG(LogTemp, Display, TEXT("RIDE workshop browse: %s"), *W->UnavailableMessage());
			}
			break;
		case 1: ShotOff(TEXT("routes_steam_closed.png")); break;
		case 2:
			Open(ERideMenuPage::Routes);
			Menu->SetRouteTab(2);
			break;
		case 3: ShotOff(TEXT("shared_steam_closed.png")); break;
		case 4:
			if (RiderPawn && RiderPawn->CustomRoutes.Num() > 0)
			{
				Menu->OpenSharePage(0);
			}
			break;
		case 5: ShotOff(TEXT("share_steam_closed.png")); break;
		case 6: Ride(); break;
		case 7:
			if (RiderPawn && RiderPawn->Elapsed < TourRide)
			{
				return;
			}
			if (RiderPawn)
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE workshop_off_steam_ridden elapsed=%.1f dist_m=%.1f speed=%.1f"),
				       RiderPawn->Elapsed, RiderPawn->Distance / 100.0, RiderPawn->Speed);
			}
			ShotOff(TEXT("workshop_off_steam_ridden.png"));
			break;
		default: Quit(); return;
		}
		++TourStep;
		return;
	}
	static const bool bEveryRoute = FParse::Param(FCommandLine::Get(), TEXT("RideTourEveryRoute"));
	if (bEveryRoute)
	{
		EveryRouteTour();
		return;
	}
	static const bool bRoutesOnly = FParse::Param(FCommandLine::Get(), TEXT("RideTourRoutesOnly"));
	if (bRoutesOnly)
	{
		float Settle = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
		if (TourStep == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
		{
			return;
		}
		if (TourStep == 0)
		{
			Open(ERideMenuPage::Routes);
			UE_LOG(LogTemp, Display, TEXT("RIDE routes_only: workshop=%d"), VeloverseWorkshop::Provider() ? 1 : 0);
		}
		else if (TourStep == 1)
		{
			const FString File = TourDir / TEXT("routes_no_flag.png");
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		}
		else
		{
			Quit();
		}
		++TourStep;
		return;
	}
	// Every other step screenshots the page, which lands a frame or two later, and the next moves on.
	const TCHAR* Shots[] = {TEXT("start"), TEXT("routes"), TEXT("sensors"), TEXT("graphics"), TEXT("detail"),
		TEXT("riding"), TEXT("rider"), TEXT("stats"), TEXT("ride"), TEXT("pause"), TEXT("summary"),
		TEXT("kit"), TEXT("workouts"), TEXT("builder"), TEXT("builder_copy"), TEXT("route_builder"), TEXT("route_planned"), TEXT("restarted"), TEXT("no_trainer"), TEXT("power_panel"), TEXT("power_picker")}; // new ones last, so the earlier shots keep their numbers
	constexpr int32 Riding = 8;
	const int32 Page = TourStep / 2;
	if (TourStep % 2 == 0)
	{
		// The ride is shot near its end, once there's some of it to summarize.
		const ARidePawn* RiderPawn = Rider();
		if (Page == Riding && RiderPawn && RiderPawn->Elapsed < TourRide)
		{
			TourChangeRoute();
			return;
		}
		// The start page waits for the world's light and textures to settle, as a rider would see it.
		float Settle = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideTourSettle="), Settle);
		if (Page == 0 && GetWorld()->GetRealTimeSeconds() < Settle)
		{
			return;
		}
		++TourStep;
		if (Page < UE_ARRAY_COUNT(Shots))
		{
			const FString File = TourDir / FString::Printf(TEXT("menu_%d_%s.png"), Page, Shots[Page]);
			FScreenshotRequest::RequestScreenshot(File, true, false);
			UE_LOG(LogTemp, Display, TEXT("RIDE shot %s"), *File);
		}
		return;
	}
	++TourStep;
	switch (Page)
	{
	case 0: Open(ERideMenuPage::Routes); break;
	case 1: Open(ERideMenuPage::Sensors); break;
	case 2: Open(ERideMenuPage::Settings); Menu->SetTab(ERideSettingsTab::Graphics); break;
	case 3: Menu->SetTab(ERideSettingsTab::Detail); break;
	case 4: Menu->SetTab(ERideSettingsTab::Ride); break;
	case 5: Menu->SetTab(ERideSettingsTab::Rider); break;
	case 6: Open(ERideMenuPage::Stats); break;
	case 7: Ride(); break;
	case 8: ShowPause(); break;
	case 9: EndRide(); break;
	case 10: Open(ERideMenuPage::Kit); break;
	case 11: Open(ERideMenuPage::Workouts); break;
	case 12: Menu->OpenBuilder(nullptr); break;
	case 13: Menu->OpenBuilder(Menu->TourWorkout()); break;
	case 14: Menu->OpenRouteBuilder(TArray<FString>()); break;
	case 15:
	{
		// Three junctions across the map, the quay first if there is one.
		TArray<FString> Stops;
		if (const ARidePawn* RiderPawn = Rider(); RiderPawn && RiderPawn->RoadGraphTrack())
		{
			TArray<FString> Named;
			for (const FRideNetNode& N : RiderPawn->RoadGraphTrack()->NetNodes)
			{
				if (N.bNamed)
				{
					Named.Add(N.Id);
				}
			}
			for (const char* WantUtf8 : RiderPawn->CurrentMap().TourStops)
			{
				const FString Want = UTF8_TO_TCHAR(WantUtf8);
				if (Named.Contains(Want))
				{
					Stops.Add(Want);
				}
			}
			for (int32 I = 0; Stops.Num() < 3 && I < Named.Num(); I += FMath::Max(Named.Num() / 3, 1))
			{
				Stops.AddUnique(Named[I]);
			}
		}
		Menu->OpenRouteBuilder(Stops);
		break;
	}
	case 16: Restart(); break; // "Back to the start", timed in the log, then the start page again
	case 17: Menu->StartRide(); break; // a fresh profile has no trainer: the warning
	case 18: Open(ERideMenuPage::Settings); Menu->SetTab(ERideSettingsTab::Panel); break;
	case 19: Menu->PickPanelSlot(0); break;
	default: Quit(); break;
	}
}

bool ARidePlayerController::InMenu() const { return Menu && Menu->IsInViewport(); }

void ARidePlayerController::Open(ERideMenuPage Page)
{
	if (ARidePawn* RiderPawn = Rider(); RiderPawn && RiderPawn->HasRideVR())
	{
		if (Page == ERideMenuPage::Pause || Page == ERideMenuPage::Summary)
		{
			RiderPawn->OpenRideVRMenu();
		}
		return; // Never put a focus-grabbing desktop menu over a stereo ride.
	}
	if (!Menu)
	{
		Menu = CreateWidget<URideMenu>(this, URideMenu::StaticClass());
	}
	if (!Menu->IsInViewport())
	{
		Menu->AddToViewport(10);
	}
	Menu->Show(Page);
	if (ARidePawn* RiderPawn = Rider())
	{
		// Keep an active ride running in the background while browsing "Change route",
		// but stay paused on pre-ride Choose a route so Elapsed/Pacer lead-in don't tick on the menu.
		RiderPawn->bPaused = !RiderPawn->bStarted || (Page != ERideMenuPage::Routes);
	}
	CurrentMouseCursor = EMouseCursor::Default;
	SetShowMouseCursor(true);
	FInputModeUIOnly Mode;
	Mode.SetWidgetToFocus(Menu->TakeWidget());
	Mode.SetLockMouseToViewportBehavior(EMouseLockMode::DoNotLock);
	SetInputMode(Mode);
}

void ARidePlayerController::OpenClipMenu(const FString& Name)
{
	if (Name.Equals(TEXT("workouts"), ESearchCase::IgnoreCase))
	{
		Open(ERideMenuPage::Workouts);
		if (Menu)
		{
			Menu->SetDemoCycleWorkouts(true);
		}
	}
	else if (Name.Equals(TEXT("routes"), ESearchCase::IgnoreCase))
	{
		Open(ERideMenuPage::Routes);
	}
	else if (Name.Equals(TEXT("stats_adv"), ESearchCase::IgnoreCase))
	{
		Open(ERideMenuPage::Stats);
		if (Menu)
		{
			Menu->SetStatsAdvanced(true);
			// The year, not this month: the demo history may end before the month began.
			Menu->SetStatsPeriod(2);
		}
	}
	else if (Name.Equals(TEXT("stats"), ESearchCase::IgnoreCase))
	{
		Open(ERideMenuPage::Stats);
		if (Menu)
		{
			Menu->SetStatsAdvanced(false);
			Menu->SetStatsPeriod(2);
		}
	}
	else if (Name.Equals(TEXT("summary"), ESearchCase::IgnoreCase))
	{
		Open(ERideMenuPage::Summary);
		if (Menu)
		{
			Menu->ReviewLatestRide();
		}
	}
	if (ARidePawn* RiderPawn = Rider())
	{
		RiderPawn->bPaused = false;
	}
	SetShowMouseCursor(false);
}

void ARidePlayerController::Close()
{
	if (Menu)
	{
		Menu->RemoveFromParent();
	}
	if (ARidePawn* RiderPawn = Rider())
	{
		RiderPawn->bPaused = false;
	}
	RideInput();
}

void ARidePlayerController::RideInput()
{
	UGameViewportClient* Viewport = GetWorld() ? GetWorld()->GetGameViewport() : nullptr;
	const ARidePawn* RiderPawn = Rider();
	if (!RiderPawn || !RiderPawn->bStarted || RiderPawn->bFreeLook || ARidePawn::Automated())
	{
		if (Viewport)
		{
			Viewport->SetMouseCaptureMode(EMouseCaptureMode::CapturePermanently_IncludingInitialMouseDown);
		}
		SetShowMouseCursor(false);
		FInputModeGameOnly Mode;
		Mode.SetConsumeCaptureMouseDown(false);
		SetInputMode(Mode);
		if (FSlateApplication::IsInitialized())
		{
			FSlateApplication::Get().SetAllUserFocusToGameViewport();
		}
		return;
	}
	// The cursor stays free for the dock, while click-and-drag outside the dock still turns the head.
	if (Viewport)
	{
		Viewport->SetMouseCaptureMode(EMouseCaptureMode::CaptureDuringMouseDown);
	}
	CurrentMouseCursor = EMouseCursor::Default;
	SetShowMouseCursor(true);
	FInputModeGameAndUI Mode;
	Mode.SetLockMouseToViewportBehavior(EMouseLockMode::DoNotLock);
	Mode.SetHideCursorDuringCapture(false);
	SetInputMode(Mode);
}

void ARidePlayerController::ShowStart() { Open(ERideMenuPage::Start); }

void ARidePlayerController::ShowPause() { Open(ERideMenuPage::Pause); }

void ARidePlayerController::ShowRoutes() { Open(ERideMenuPage::Routes); }

void ARidePlayerController::Ride()
{
	if (ARidePawn* RiderPawn = Rider())
	{
		if (!RiderPawn->bStarted && !ARidePawn::Automated())
		{
			RiderPawn->RouteLoadTimer = ARidePawn::RouteLoadDuration;
			RiderPawn->RouteLoadTitle = RiderPawn->Track ? RiderPawn->Track->Title : FString(TEXT("Loading route"));
		}
		RiderPawn->bStarted = true;
	}
	Close();
	if (ARidePawn* RiderPawn = Rider())
	{
		RiderPawn->Dock.Moved(); // shown at the off, so the rider learns it's there
	}
}

void ARidePlayerController::Resume() { Close(); }

void ARidePlayerController::EndRide()
{
	if (ARidePawn* RiderPawn = Rider())
	{
		RiderPawn->EndRide();
	}
	ShowSummary();
}

void ARidePlayerController::ShowSummary() { Open(ERideMenuPage::Summary); }

void ARidePlayerController::ShowWorkoutDone() { Open(ERideMenuPage::WorkoutDone); }

void ARidePlayerController::Restart()
{
	// The ride lives on the pawn (its components, recorder, trainer link, audio and world life), so a
	// new pawn is a new ride, and the world, its grass and its streamed textures stay loaded. The old
	// one saved its ride in EndRide and releases the trainer in EndPlay. A new pawn places itself at
	// the chosen route's start in BeginPlay, as at launch; ChosenRoute and ChosenStart are static.
	ARidePawn* Old = Rider();
	UWorld* World = GetWorld();
	const double Began = FPlatformTime::Seconds();
	ARidePawn* Fresh = nullptr;
	if (Old && World)
	{
		UClass* Class = Old->GetClass();
		const FTransform Where = Old->GetActorTransform();
		UnPossess();
		Old->Destroy();
		FActorSpawnParameters Params;
		Params.SpawnCollisionHandlingOverride = ESpawnActorCollisionHandlingMethod::AlwaysSpawn;
		Fresh = World->SpawnActor<ARidePawn>(Class, Where, Params);
	}
	if (!Fresh)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE restart: no new pawn, reloading the level"));
		UGameplayStatics::OpenLevel(this, FName(*UGameplayStatics::GetCurrentLevelName(this)));
		return;
	}
	bRestarting = true;
	Possess(Fresh);
	bRestarting = false;
	UE_LOG(LogTemp, Display, TEXT("RIDE restart: a new ride in %.2f s, no reload"), FPlatformTime::Seconds() - Began);
}

bool ARidePlayerController::SwitchMap(const FString& MapId)
{
	ARidePawn* RiderPawn = Rider();
	if (!RiderPawn)
	{
		return false;
	}
	// Disallow switching while a ride is actively in progress so progress is never discarded.
	if (RiderPawn->bStarted && !RiderPawn->bFinished)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE switch map ignored while riding"));
		return false;
	}
	const TArray<const Veloverse::FMapDef*> Available = ARidePawn::AvailableMaps();
	const Veloverse::FMapDef* Target = nullptr;
	for (const Veloverse::FMapDef* M : Available)
	{
		if (M && MapId.Equals(UTF8_TO_TCHAR(M->Id), ESearchCase::IgnoreCase))
		{
			Target = M;
			break;
		}
	}
	if (!Target)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE switch map: unknown or unavailable map '%s'"), *MapId);
		return false;
	}
	// Resolve the active map from the world package because OnPossess can call SwitchMap before
	// ARidePawn::BeginPlay() initializes MapDef.
	FString HereId = RiderPawn->CurrentMapId();
	if (UWorld* World = GetWorld())
	{
		const FString HerePkg = UWorld::RemovePIEPrefix(World->GetOutermost()->GetName());
		if (const Veloverse::FMapDef* HereMap = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*HerePkg), true))
		{
			HereId = UTF8_TO_TCHAR(HereMap->Id);
		}
	}
	const FString TargetId = UTF8_TO_TCHAR(Target->Id);
	if (TargetId.Equals(HereId, ESearchCase::IgnoreCase))
	{
		return false;
	}
	// Load the saved profile from disk so calling SwitchMap from OnPossess before BeginPlay never
	// overwrites profile.json with default FRideProfile values.
	FRideProfile Changed = FRideProfile::Load();
	Changed.LastMap = TargetId;
	Changed.Save();
	RiderPawn->Profile.LastMap = TargetId;
	ARidePawn::ResetChoice();
	URideMenu::OpenRoutesNext();
	UE_LOG(LogTemp, Display, TEXT("RIDE switch map: %s -> %s (%s)"), *HereId, *TargetId,
	       UTF8_TO_TCHAR(Target->Level));
	UGameplayStatics::OpenLevel(this, FName(UTF8_TO_TCHAR(Target->Level)));
	return true;
}

void ARidePlayerController::Quit() { UKismetSystemLibrary::QuitGame(this, this, EQuitPreference::Quit, false); }
