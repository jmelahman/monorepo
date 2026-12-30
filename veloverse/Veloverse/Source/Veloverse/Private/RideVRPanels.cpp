#include "RidePawn.h"
#include "RideVRSettings.h"

#include "Components/WidgetComponent.h"
#include "GameFramework/PlayerController.h"
#include "Kismet/KismetSystemLibrary.h"
#include "NightSky.h"
#include "RideTrack.h"
#include "Styling/CoreStyle.h"
#include "Widgets/Layout/SBorder.h"
#include "Widgets/SBoxPanel.h"
#include "Widgets/Text/STextBlock.h"

namespace
{
enum class EVRRow : int32
{
	Scale, Forward, Height, Damping, Horizon, Vignette, Hud, Motion, Recenter, Route, Day, Weather,
	Trainer, Save, Reset, Quit, Count
};

constexpr const TCHAR* Labels[] = {
	TEXT("Render scale"), TEXT("Eye forward"), TEXT("Eye up"), TEXT("Bike damping"), TEXT("Horizon"),
	TEXT("Turn vignette"), TEXT("Ride HUD"), TEXT("Motion"), TEXT("Recenter"), TEXT("Route"), TEXT("Time of day"),
	TEXT("Weather"), TEXT("Trainer"), TEXT("Save VR settings"), TEXT("Reset to defaults"), TEXT("Quit ride")
};
constexpr int32 RowCount = static_cast<int32>(EVRRow::Count);
static_assert(UE_ARRAY_COUNT(Labels) == RowCount);
constexpr const TCHAR* Motions[] = {TEXT("Off"), TEXT("Low"), TEXT("Medium"), TEXT("High")};
constexpr const TCHAR* Days[] = {TEXT("Auto"), TEXT("Morning"), TEXT("Midday"), TEXT("Evening"), TEXT("Night")};
static_assert(UE_ARRAY_COUNT(Days) == Veloverse::TimeOfDayCount);
constexpr const TCHAR* Weathers[] = {TEXT("Auto"), TEXT("Clear"), TEXT("Overcast"), TEXT("Rain")};
const FLinearColor PanelColor(0.012f, 0.023f, 0.032f);
const FLinearColor SelectedColor(0.035f, 0.16f, 0.20f);
const FLinearColor Accent(0.39f, 0.86f, 0.92f);

TSharedRef<STextBlock> Text(const TCHAR* Label, int32 Size, FLinearColor Color = FLinearColor::White)
{
	return SNew(STextBlock)
	    .Text(FText::FromString(Label))
	    .Font(FCoreStyle::GetDefaultFontStyle(TEXT("Bold"), Size))
	    .ColorAndOpacity(Color);
}

bool Pressed(const APlayerController& Player, const FKey& Keyboard, const FKey& Pad)
{
	return Player.WasInputKeyJustPressed(Keyboard) || Player.WasInputKeyJustPressed(Pad);
}

int32 Cycle(int32 Value, int32 Delta, int32 Count)
{
	return (FMath::Clamp(Value, 0, Count - 1) + Count + Delta) % Count;
}
}

void ARidePawn::SetupVRPanels()
{
	const auto MakePanel = [this](const TCHAR* Name, int32 Width, int32 HeightPx, float CmPerPixel)
	{
		UWidgetComponent* Panel = NewObject<UWidgetComponent>(this, FName(Name));
		Panel->SetupAttachment(GetRootComponent()); // never to the HMD-locked camera
		Panel->SetWidgetSpace(EWidgetSpace::World);
		Panel->SetDrawSize(FVector2D(Width, HeightPx));
		Panel->SetBlendMode(EWidgetBlendMode::Opaque);
		Panel->SetTwoSided(true);
		Panel->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		Panel->SetGenerateOverlapEvents(false);
		Panel->SetCastShadow(false);
		Panel->SetWindowFocusable(false);
		Panel->SetManuallyRedraw(true);
		Panel->SetTickWhenOffscreen(true); // allow a requested redraw after visibility changes, even before the next eye draw
		Panel->SetBackgroundColor(PanelColor);
		Panel->SetRelativeScale3D(FVector(CmPerPixel));
		Panel->SetVisibility(false);
		Panel->RegisterComponent();
		return Panel;
	};

	VRHud = MakePanel(TEXT("RideVRHud"), 416, 160, 0.088f);
	VRHudText = Text(TEXT(""), 24);
	VRHud->SetSlateWidget(SNew(SBorder).BorderImage(FCoreStyle::Get().GetBrush("WhiteBrush"))
	    .BorderBackgroundColor(PanelColor).Padding(FMargin(16, 8))
	    [
		    SNew(SVerticalBox)
		    + SVerticalBox::Slot().AutoHeight()[Text(TEXT("VELOVERSE   /   RIDE"), 18, Accent)]
		    + SVerticalBox::Slot().AutoHeight()[VRHudText.ToSharedRef()]
	    ]);

	VRMenu = MakePanel(TEXT("RideVRMenu"), 720, 850, 0.100f);
	const TSharedRef<SVerticalBox> Rows = SNew(SVerticalBox);
	Rows->AddSlot().AutoHeight().Padding(8, 0, 8, 6)[Text(TEXT("VR COMFORT & QUICK MENU"), 32, Accent)];
	Rows->AddSlot().AutoHeight().Padding(8, 0, 8, 8)
	    [Text(TEXT("Arrows / D-pad   |   Enter / A   |   Esc / B"), 22)];
	for (int32 Index = 0; Index < RowCount; ++Index)
	{
		const TSharedRef<STextBlock> Value = Text(TEXT(""), 25);
		Value->SetClipping(EWidgetClipping::ClipToBounds);
		const TSharedRef<SBorder> Row = SNew(SBorder)
		    .BorderImage(FCoreStyle::Get().GetBrush("WhiteBrush"))
		    .Padding(FMargin(8, 0))
		    [
			    SNew(SHorizontalBox)
			    + SHorizontalBox::Slot().FillWidth(0.43f)[Text(Labels[Index], 25)]
			    + SHorizontalBox::Slot().FillWidth(0.57f)[Value]
		    ];
		Rows->AddSlot().AutoHeight()[Row];
		VRMenuRows.Add(Row);
		VRMenuValues.Add(Value);
	}
	VRMenuStatus = Text(TEXT(""), 19, Accent);
	Rows->AddSlot().AutoHeight().Padding(8, 6, 0, 0)[VRMenuStatus.ToSharedRef()];
	VRMenu->SetSlateWidget(SNew(SBorder).BorderImage(FCoreStyle::Get().GetBrush("WhiteBrush"))
	    .BorderBackgroundColor(PanelColor).Padding(12)[Rows]);
	UE_LOG(LogTemp, Display, TEXT("RideVR: world-space HUD and comfort menu created; Esc/Tab/M or Start opens the menu"));
}

void ARidePawn::PlaceVRPanels(const FVector& NeutralEye, float Yaw)
{
	const FRotator Level(0.f, Yaw, 0.f);
	// Both panels use the neutral seat, so an eye adjustment or a head turn moves the viewer,
	// not the panel. The paused menu sits farther ahead than the ride HUD.
	const auto Place = [&](UWidgetComponent* Panel, FVector Offset, float Pitch, float SideYaw = 0.f)
	{
		if (Panel && Panel->IsVisible())
		{
			Panel->SetWorldLocationAndRotation(NeutralEye + Level.RotateVector(Offset),
			                                   FRotator(Pitch, Yaw + 180.f + SideYaw, 0.f));
		}
	};
	// The raised TT extensions occupy the centre. Keep the HUD to their right, facing the seat.
	if (Veloverse::Shapes::IsAero(Veloverse::Shapes::Bikes[LookBike]))
	{
		Place(VRHud, FVector(95.f, 48.f, -16.f), 9.f, 27.f);
	}
	else
	{
		Place(VRHud, FVector(87.f, 0.f, -19.f), 20.f);
	}
	Place(VRMenu, FVector(125.f, 0.f, -2.f), 2.f);
}

void ARidePawn::UpdateVRPanels(float Dt)
{
	if (!VRHud)
	{
		return;
	}
	const bool bShow = VRSettings.bShowHud && !bVRMenuOpen;
	if (VRHud->IsVisible() != bShow)
	{
		VRHud->SetVisibility(bShow);
		VRHudClock = 0.f;
	}
	// The render targets are emissive in the scene, not drawn after the tonemapper.
	// Reuse the bike computer's view exposure; without compensation, sunlight makes white text black.
	UWidgetComponent* Visible = bVRMenuOpen ? VRMenu.Get() : bShow ? VRHud.Get() : nullptr;
	if (Visible)
	{
		const float Want = 0.7f * CurrentExposureInverse();
		VRPanelGain = VRPanelGain > 0.f ? FMath::FInterpTo(VRPanelGain, Want, Dt, 8.f) : Want;
		Visible->SetTintColorAndOpacity(FLinearColor(VRPanelGain, VRPanelGain, VRPanelGain, 1.f));
	}
	if (!bShow || (VRHudClock -= Dt) > 0.f)
	{
		return;
	}
	VRHudClock = 0.25f;
	const auto ReadingValue = [](bool bAvailable, double Value)
	{
		return bAvailable ? FString::Printf(TEXT("%.0f"), Value) : FString(TEXT("--"));
	};
	const FString Watts = ReadingValue(Reading.bHasPower, Reading.Watts);
	const FString Hr = ReadingValue(Reading.HeartRateBpm > 0.0, Reading.HeartRateBpm);
	const FString Rpm = ReadingValue(Reading.bHasCadence, Reading.CadenceRpm);
	VRHudText->SetText(FText::FromString(FString::Printf(
	    TEXT("%.1f km/h    %s W\n%s bpm    %s rpm\n%+.1f%% grade    %.2f km"),
	    Speed * 3.6f, *Watts, *Hr, *Rpm, Grade * 100.f, FMath::Max(0.0, Ridden()) / 100000.0)));
	VRHud->RequestRedraw();
}

void ARidePawn::OpenRideVRMenu()
{
	if (!VRMenu || bVRMenuOpen)
	{
		return;
	}
	bVRMenuOpen = true;
	bVRWasPaused = bPaused;
	bPaused = true;
	bVRConfirmQuit = false;
	VRSelectedRow = static_cast<int32>(EVRRow::Scale);
	VRRouteChoice = RouteIndex();
	VRMenuStatus->SetText(FText::FromString(bFinished ? TEXT("Ride complete") : TEXT("Ride paused  /  F8 to recenter")));
	VRMenu->SetVisibility(true);
	RefreshVRMenu();
	UE_LOG(LogTemp, Display, TEXT("RideVR: comfort menu opened"));
}

void ARidePawn::CloseRideVRMenu()
{
	bVRMenuOpen = false;
	bPaused = bVRWasPaused;
	VRMenu->SetVisibility(false);
	UE_LOG(LogTemp, Display, TEXT("RideVR: comfort menu closed"));
}

void ARidePawn::RefreshVRMenu()
{
	const auto Set = [this](EVRRow Row, const FString& Value)
	{
		VRMenuValues[static_cast<int32>(Row)]->SetText(FText::FromString(Value));
	};
	Set(EVRRow::Scale, FString::Printf(TEXT("%d%%"), VRSettings.RenderScale));
	Set(EVRRow::Forward, FString::Printf(TEXT("%+.1f cm"), VRSettings.ForwardCm));
	Set(EVRRow::Height, FString::Printf(TEXT("%+.1f cm"), VRSettings.UpCm));
	Set(EVRRow::Damping, FString::Printf(TEXT("%.2f s"), VRSettings.BikeDamping));
	Set(EVRRow::Horizon, VRSettings.bHorizonLock ? TEXT("Level") : TEXT("Gentle road pitch"));
	Set(EVRRow::Vignette, FString::Printf(TEXT("%.0f%%  (preview)"), VRSettings.Vignette * 100.f));
	Set(EVRRow::Hud, VRSettings.bShowHud ? TEXT("On") : TEXT("Off"));
	Set(EVRRow::Motion, Motions[FMath::Clamp(Profile.MotionLevel(), 0, int32(UE_ARRAY_COUNT(Motions)) - 1)]);
	Set(EVRRow::Recenter, TEXT("Enter / F8"));
	Set(EVRRow::Route, Routes.IsValidIndex(VRRouteChoice) && Routes[VRRouteChoice]
	    ? FString::Printf(TEXT("%d/%d  %s"), VRRouteChoice + 1, Routes.Num(), *Routes[VRRouteChoice]->Title)
	    : TEXT("Unavailable"));
	Set(EVRRow::Day, Days[FMath::Clamp(RideTimeOfDay(), 0, int32(UE_ARRAY_COUNT(Days)) - 1)]);
	Set(EVRRow::Weather, Weathers[FMath::Clamp(RideWeather(), 0, int32(UE_ARRAY_COUNT(Weathers)) - 1)]);
	Set(EVRRow::Trainer, TrainerSource == TEXT("sim") ? TEXT("Sim  (Up/Down or LB/RB)") : TEXT("Bluetooth"));
	Set(EVRRow::Save, TEXT("Enter"));
	Set(EVRRow::Reset, TEXT("Enter  (unsaved)"));
	Set(EVRRow::Quit, bVRConfirmQuit ? TEXT("Enter again to quit") : TEXT("Enter"));
	for (int32 Index = 0; Index < VRMenuRows.Num(); ++Index)
	{
		VRMenuRows[Index]->SetBorderBackgroundColor(Index == VRSelectedRow ? SelectedColor : PanelColor);
	}
	VRMenu->RequestRedraw();
}

float ARidePawn::VRVignetteIntensity() const
{
	const float Weight = bVRMenuOpen && VRSelectedRow == static_cast<int32>(EVRRow::Vignette) ? 1.f : VRTurnWeight;
	return VRSettings.Vignette * Weight;
}

void ARidePawn::AdjustVRMenu(int32 Direction, bool bActivate)
{
	const bool bConfirming = bVRConfirmQuit;
	bVRConfirmQuit = false;
	const auto Status = [this](const TCHAR* Message) { VRMenuStatus->SetText(FText::FromString(Message)); };
	switch (static_cast<EVRRow>(VRSelectedRow))
	{
	case EVRRow::Scale: VRSettings.RenderScale += Direction * 5; break;
	case EVRRow::Forward: VRSettings.ForwardCm += Direction; break;
	case EVRRow::Height: VRSettings.UpCm += Direction; break;
	case EVRRow::Damping: VRSettings.BikeDamping += Direction * 0.05f; break;
	case EVRRow::Horizon: VRSettings.bHorizonLock = !VRSettings.bHorizonLock; break;
	case EVRRow::Vignette: VRSettings.Vignette += Direction * 0.1f; break;
	case EVRRow::Hud: VRSettings.bShowHud = !VRSettings.bShowHud; break;
	case EVRRow::Motion:
		Profile.SetMotionLevel(Cycle(Profile.MotionLevel(), Direction, UE_ARRAY_COUNT(Motions)));
		SaveProfile();
		Status(TEXT("Motion level saved"));
		break;
	case EVRRow::Recenter:
		if (bActivate) RecenterRideVR();
		break;
	case EVRRow::Route:
		if (bActivate)
		{
			if (!bFinished && Routes.IsValidIndex(VRRouteChoice) && Routes[VRRouteChoice])
			{
				if (VRRouteChoice != RouteIndex() || IsOffRoute())
				{
					UseRoute(VRRouteChoice);
				}
				CloseRideVRMenu();
				return;
			}
			Status(bFinished ? TEXT("Ride complete  /  quit to start another") : TEXT("No route available"));
		}
		else if (!Routes.IsEmpty())
		{
			VRRouteChoice = Cycle(VRRouteChoice, Direction, Routes.Num());
			Status(TEXT("Enter to switch route"));
		}
		break;
	case EVRRow::Day:
		VRTime = Cycle(RideTimeOfDay(), Direction, UE_ARRAY_COUNT(Days));
		ApplyWeather();
		Status(TEXT("Time of day changed for this ride"));
		break;
	case EVRRow::Weather:
		VRWeather = Cycle(RideWeather(), Direction, UE_ARRAY_COUNT(Weathers));
		ApplyWeather();
		Status(TEXT("Weather changed for this ride"));
		break;
	case EVRRow::Trainer:
		if (bActivate)
		{
			if (Trainer)
			{
				ReleaseTrainer();
				Trainer->Tick(0.f);
			}
			UseTrainer(TrainerSource == TEXT("sim") ? TEXT("ble") : TEXT("sim"));
			Status(TEXT("Trainer changed for this ride"));
		}
		break;
	case EVRRow::Save:
		if (bActivate)
		{
			Status(Veloverse::VR::SaveSettings(VRSettings) ? TEXT("VR settings saved") : TEXT("Could not save VR settings"));
		}
		break;
	case EVRRow::Reset:
		if (bActivate)
		{
			VRSettings = {};
			ApplyVRSettings(TEXT("reset"));
			Status(TEXT("Defaults restored  /  Save to keep"));
		}
		break;
	case EVRRow::Quit:
		if (bActivate && bConfirming)
		{
			EndRide();
			UKismetSystemLibrary::QuitGame(this, GetController<APlayerController>(), EQuitPreference::Quit, false);
			return;
		}
		bVRConfirmQuit = bActivate;
		break;
	default: break;
	}
	if (VRSelectedRow <= static_cast<int32>(EVRRow::Hud))
	{
		ApplyVRSettings(TEXT("live"));
		Status(TEXT("Previewing changes  /  Save to keep"));
	}
	RefreshVRMenu();
}

void ARidePawn::ReadVRKeys(APlayerController& Player)
{
	if (Player.WasInputKeyJustPressed(EKeys::F8))
	{
		RecenterRideVR();
	}
	if (Pressed(Player, EKeys::Escape, EKeys::Gamepad_Special_Right) ||
	    Player.WasInputKeyJustPressed(EKeys::Tab) || Player.WasInputKeyJustPressed(EKeys::M))
	{
		Legs.Direction = 0;
		if (bVRMenuOpen) CloseRideVRMenu();
		else OpenRideVRMenu();
		return;
	}
	if (bVRMenuOpen)
	{
		Legs.Direction = 0;
		if (Player.WasInputKeyJustPressed(EKeys::Gamepad_FaceButton_Right))
		{
			CloseRideVRMenu();
			return;
		}
		const int32 Step = int32(Pressed(Player, EKeys::Down, EKeys::Gamepad_DPad_Down)) -
		                   int32(Pressed(Player, EKeys::Up, EKeys::Gamepad_DPad_Up));
		if (Step)
		{
			VRSelectedRow = Cycle(VRSelectedRow, Step, RowCount);
			bVRConfirmQuit = false;
			RefreshVRMenu();
		}
		else if (Pressed(Player, EKeys::Enter, EKeys::Gamepad_FaceButton_Bottom))
		{
			AdjustVRMenu(1, true);
		}
		else if (Pressed(Player, EKeys::Left, EKeys::Gamepad_DPad_Left))
		{
			AdjustVRMenu(-1, false);
		}
		else if (Pressed(Player, EKeys::Right, EKeys::Gamepad_DPad_Right))
		{
			AdjustVRMenu(1, false);
		}
		return;
	}

	const bool bMore = Player.IsInputKeyDown(EKeys::Up) || Player.IsInputKeyDown(EKeys::W) ||
	                   Player.IsInputKeyDown(EKeys::Gamepad_RightShoulder);
	const bool bLess = Player.IsInputKeyDown(EKeys::Down) || Player.IsInputKeyDown(EKeys::S) ||
	                   Player.IsInputKeyDown(EKeys::Gamepad_LeftShoulder);
	Legs.Direction = int32(bMore) - int32(bLess);
	if (bStarted && !bFinished && !bPaused && JunctionTurn.Upcoming.has_value())
	{
		if (Pressed(Player, EKeys::Left, EKeys::Gamepad_DPad_Left) || Player.WasInputKeyJustPressed(EKeys::A))
		{
			SelectTurnDelta(-1);
		}
		else if (Pressed(Player, EKeys::Right, EKeys::Gamepad_DPad_Right) || Player.WasInputKeyJustPressed(EKeys::D))
		{
			SelectTurnDelta(1);
		}
	}
}
