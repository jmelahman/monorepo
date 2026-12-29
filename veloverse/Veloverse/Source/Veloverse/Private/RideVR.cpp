#include "RidePawn.h"
#include "RideVR.h"
#include "RideVRSettings.h"

#include "Camera/CameraComponent.h"
#include "Components/SkeletalMeshComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Components/WidgetComponent.h"
#include "Engine/Engine.h"
#include "HAL/IConsoleManager.h"
#include "HAL/PlatformTime.h"
#include "GameFramework/WorldSettings.h"
#include "IHeadMountedDisplay.h"
#include "ISpectatorScreenController.h"
#include "IXRTrackingSystem.h"
#include "Misc/CommandLine.h"
#include "Misc/DefaultValueHelper.h"
#include "Misc/Parse.h"
#include "StereoRendering.h"

bool ARidePawn::ActiveRideVR()
{
	const TCHAR* Line = FCommandLine::Get();
	return Veloverse::VR::Requested(FParse::Param(Line, TEXT("RideVR")), FParse::Param(Line, TEXT("nohmd")),
	                                !GIsEditor && !IsRunningCommandlet() && !IsRunningDedicatedServer()) &&
	       GEngine && GEngine->XRSystem && GEngine->StereoRenderingDevice &&
	       GEngine->StereoRenderingDevice->IsStereoEnabled();
}

void ARidePawn::SetupRideVR()
{
	const TCHAR* Line = FCommandLine::Get();
	if (!FParse::Param(Line, TEXT("RideVR")) || FParse::Param(Line, TEXT("nohmd")))
	{
		return;
	}
	if (!ActiveRideVR())
	{
		UE_LOG(LogTemp, Warning, TEXT("RideVR: no active stereo device; staying on the desktop"));
		return;
	}

	IXRTrackingSystem* XR = GEngine->XRSystem.Get();

	GetWorld()->GetWorldSettings()->WorldToMeters = Veloverse::VR::WorldUnitsPerMetre;
	XR->SetTrackingOrigin(EHMDTrackingOrigin::Local); // seated, not floor height
	if (IHeadMountedDisplay* HMD = XR->GetHMDDevice())
	{
		HMD->SetPixelDensity(1.f); // one pixel per runtime-recommended eye texel
		if (FParse::Param(FCommandLine::Get(), TEXT("RideVRMirrorEyes")))
		{
			if (ISpectatorScreenController* Mirror = HMD->GetSpectatorScreenController())
			{
				Mirror->SetSpectatorScreenMode(ESpectatorScreenMode::Undistorted);
			}
		}
	}

	VRCamera = NewObject<UCameraComponent>(this, TEXT("RideVRCamera"));
	// Camera is the pawn root: PlaceRideVR moves it as the yaw-only tracking rig.
	// Only the child receives the HMD pose; controller rotation must not drive either.
	bUseControllerRotationPitch = bUseControllerRotationYaw = bUseControllerRotationRoll = false;
	VRCamera->SetupAttachment(Camera);
	VRCamera->bUsePawnControlRotation = false;
	VRCamera->bLockToHmd = true;
	VRCamera->RegisterComponent();
	Camera->Deactivate();
	VRSettings = Veloverse::VR::LoadSettings();
	FString Arg;
	if (FParse::Value(Line, TEXT("-RideVRScale="), Arg, false))
	{
		VRSettings.RenderScale = Veloverse::VR::ParseRenderScale(TCHAR_TO_UTF8(*Arg), VRSettings.RenderScale);
	}
	if (FParse::Value(Line, TEXT("-RideVREyeOffset="), Arg, false))
	{
		FString Forward;
		FString Up;
		float X;
		float Z;
		if (Arg.Split(TEXT(","), &Forward, &Up) &&
		    FDefaultValueHelper::ParseFloat(Forward, X) && FDefaultValueHelper::ParseFloat(Up, Z) &&
		    FMath::IsFinite(X) && FMath::IsFinite(Z))
		{
			VRSettings.ForwardCm = X;
			VRSettings.UpCm = Z;
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RideVR: expected -RideVREyeOffset=X,Z in cm; keeping saved seat"));
		}
	}
	ApplyVRSettings(TEXT("launch"), false);
	InitExposureWatch();
	SetupVRPanels();
	UE_LOG(LogTemp, Display, TEXT("RideVR: stereo cockpit active (100 uu/m, local tracking); face the bars and press F8 to centre"));
}

void ARidePawn::ApplyRideVRHeadMask()
{
	if (!VRCamera || !RiderArms)
	{
		return;
	}
	// The cockpit copy contains the full rider mesh, even with the folded cockpit take.
	// Reapply after a mesh swap; hide head skin by bone and rigid headgear by material slot.
	RiderArms->HideBoneByName(TEXT("neck_01"), EPhysBodyOp::PBO_None);
	RiderArms->HideBoneByName(TEXT("head"), EPhysBodyOp::PBO_None);
	const TArray<FName> Slots = RiderArms->GetMaterialSlotNames();
	int32 Hidden = 0;
	for (int32 Index = 0; Index < Slots.Num(); ++Index)
	{
		const FString Name = Slots[Index].ToString();
		if (Name.StartsWith(TEXT("M_Helmet")) || Name.StartsWith(TEXT("M_Strap")) ||
		    Name.StartsWith(TEXT("M_Lens")) || Name.StartsWith(TEXT("M_Hair")))
		{
			for (int32 LOD = 0; LOD < RiderArms->GetNumLODs(); ++LOD)
			{
				// This is the slot index, not a section index that needs LOD remapping.
				RiderArms->ShowMaterialSection(Index, INDEX_NONE, false, LOD);
			}
			++Hidden;
		}
	}
	UE_LOG(LogTemp, Display, TEXT("RideVR: cockpit head masked (%d headgear slots)"), Hidden);
}

void ARidePawn::ApplyVRSettings(const TCHAR* Reason, bool bLive)
{
	VRSettings.Clamp();
	IConsoleVariable* Scale = IConsoleManager::Get().FindConsoleVariable(TEXT("r.ScreenPercentage"));
	if (Scale)
	{
		// Boot sets the scene scale at command-line priority; the menu can still change it.
		Scale->Set(VRSettings.RenderScale, bLive ? ECVF_SetByConsole : ECVF_SetByCommandline);
	}
	UE_LOG(LogTemp, Display, TEXT("RideVR: %s: r.ScreenPercentage=%d, eye offset forward %.1f cm, up %.1f cm; damping %.2f s; horizon %s; vignette %.2f; HUD %s"),
	       Reason, Scale ? Scale->GetInt() : -1, VRSettings.ForwardCm, VRSettings.UpCm, VRSettings.BikeDamping,
	       VRSettings.bHorizonLock ? TEXT("level") : TEXT("follow"), VRSettings.Vignette,
	       VRSettings.bShowHud ? TEXT("on") : TEXT("off"));
}

void ARidePawn::RecenterRideVR()
{
	// Never take the first pose automatically, or keep trying after a failed F8.
	if (!GEngine->XRSystem.IsValid())
	{
		return;
	}
	IXRTrackingSystem& XR = *GEngine->XRSystem;
	FQuat Orientation;
	FVector Position;
	if (!XR.GetCurrentPose(IXRTrackingSystem::HMDDeviceId, Orientation, Position))
	{
		UE_LOG(LogTemp, Warning, TEXT("RideVR: no valid head pose; face the bars and press F8 again when tracking"));
		return;
	}
	// OpenXR zeros LOCAL position and yaw, preserving pitch/roll. Zero is relative to
	// the seated rig; passing the bike's world yaw here would apply that turn twice.
	XR.ResetOrientationAndPosition(0.f);
	UE_LOG(LogTemp, Display, TEXT("RideVR: seated origin recentred (previous local yaw %.1f degrees)"),
	       Orientation.Rotator().Yaw);
}

void ARidePawn::PlaceRideVR(const FVector& RoadPos, const FVector& BikeAt, float Yaw, float RoadPitch,
                           float BikeRoll, float TyreLift, float Dt)
{
	const float Blend = Veloverse::VR::BikePoseBlend(Dt, VRSettings.BikeDamping);
	const float TargetRoll = Veloverse::VR::BikeRollTarget(Profile.MotionLevel(), BikeRoll);
	VRBikePitch = FMath::Lerp(VRBikePitch, RoadPitch, Blend);
	VRBikeRoll = FMath::Lerp(VRBikeRoll, TargetRoll, Blend);
	VRRigPitch = FMath::Lerp(VRRigPitch, Veloverse::VR::HorizonPitch(VRSettings.bHorizonLock, VRBikePitch), Blend);
	const float Turn = Veloverse::VR::TurnVignette(FRotator::NormalizeAxis(Yaw - VRLastYaw), Dt);
	VRTurnWeight = FMath::Lerp(VRTurnWeight, Turn, Veloverse::VR::BikePoseBlend(Dt));
	VRLastYaw = Yaw;
	const FRotator Level(0.f, Yaw, 0.f);
	const FRotator Frame(VRBikePitch, Yaw, VRBikeRoll);
	FVector NeutralEye;
	if (BikeParts.Num() > 0)
	{
		// Give the bike and rig the same filtered tyre height anchor.
		VRBikeLift = FMath::Lerp(VRBikeLift, float(BikeAt.Z - RoadPos.Z) + TyreLift, Blend);
		FVector Anchor = BikeAt;
		Anchor.Z = RoadPos.Z + VRBikeLift;
		NeutralEye = Anchor + Level.RotateVector(
		    FVector(-40.8f + Veloverse::VR::SeatEyeBack, 0.f, Veloverse::VR::SeatEyeHeight));
		SetActorLocationAndRotation(NeutralEye + Level.RotateVector(FVector(VRSettings.ForwardCm, 0.f, VRSettings.UpCm)),
		                            FRotator(VRRigPitch, Yaw, 0.f));
		Bike->SetWorldLocationAndRotation(Anchor, Frame);
		PoseBike();
	}
	else
	{
		// The legacy handlebar mesh's origin is the flat eyes, not the bottom bracket.
		NeutralEye = RoadPos + Level.RotateVector(FVector(-45.f, 0.f, Veloverse::VR::SeatEyeHeight));
		SetActorLocationAndRotation(NeutralEye + Level.RotateVector(FVector(VRSettings.ForwardCm, 0.f, VRSettings.UpCm)),
		                            FRotator(VRRigPitch, Yaw, 0.f));
		Cockpit->SetWorldLocationAndRotation(RoadPos + FVector(0.f, 0.f, Veloverse::VR::SeatEyeHeight), Frame);
	}
	PlaceVRPanels(NeutralEye, Yaw);
	if (FParse::Param(FCommandLine::Get(), TEXT("RideVRLogPose")))
	{
		static double NextLog = 0.0;
		const double Now = FPlatformTime::Seconds();
		if (Dt == 0.f || Now >= NextLog)
		{
			NextLog = Now + 0.5;
			const float ActorRoll = GetActorRotation().Roll;
			const float BikeWorldRoll = BikeParts.Num() > 0 ? Bike->GetComponentRotation().Roll
			                                                : Cockpit->GetComponentRotation().Roll;
			const float HudRoll = VRHud && VRHud->IsVisible() ? VRHud->GetComponentRotation().Roll : 0.f;
			const float MenuRoll = VRMenu && VRMenu->IsVisible() ? VRMenu->GetComponentRotation().Roll : 0.f;
			UE_LOG(LogTemp, Display,
			       TEXT("RideVR: pose motion=%d s=%.1f yaw=%.2f inRoll=%.2f vrBikeRoll=%.2f bikeRoll=%.2f actorRoll=%.2f hudRoll=%.2f menuRoll=%.2f"),
			       Profile.MotionLevel(), Distance / 100.0, Yaw, BikeRoll, VRBikeRoll, BikeWorldRoll, ActorRoll,
			       HudRoll, MenuRoll);
		}
	}
}
