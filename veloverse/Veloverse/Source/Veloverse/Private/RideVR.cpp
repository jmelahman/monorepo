#include "RidePawn.h"
#include "RideVR.h"

#include "Camera/CameraComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Engine/Engine.h"
#include "GameFramework/PlayerController.h"
#include "GameFramework/WorldSettings.h"
#include "IHeadMountedDisplay.h"
#include "ISpectatorScreenController.h"
#include "IXRTrackingSystem.h"
#include "Misc/CommandLine.h"
#include "Misc/Parse.h"
#include "StereoRendering.h"

void ARidePawn::SetupRideVR()
{
	if (!FParse::Param(FCommandLine::Get(), TEXT("RideVR")) ||
	    FParse::Param(FCommandLine::Get(), TEXT("nohmd")))
	{
		return;
	}

	IXRTrackingSystem* XR = GEngine->XRSystem.Get();
	if (!XR || !GEngine->StereoRenderingDevice || !GEngine->StereoRenderingDevice->IsStereoEnabled())
	{
		UE_LOG(LogTemp, Warning, TEXT("RideVR: no active stereo device; staying on the desktop"));
		return;
	}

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
	UE_LOG(LogTemp, Display, TEXT("RideVR: stereo cockpit active (100 uu/m, local tracking); face the bars and press F8 to centre"));
}

void ARidePawn::UpdateRideVR(APlayerController& Player)
{
	// The first valid pose can be while the rider is looking at the desktop or putting the
	// headset on. Never use it, or a pose from a later frame after a failed F8, as seated forward.
	if (!Player.WasInputKeyJustPressed(EKeys::F8) || !GEngine->XRSystem.IsValid())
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

void ARidePawn::PlaceRideVR(const FVector& RoadPos, const FVector& BikeAt, float Yaw, float RoadPitch)
{
	const FRotator Level(0.f, Yaw, 0.f);
	const FRotator Frame(RoadPitch, Yaw, 0.f);
	if (BikeParts.Num() > 0)
	{
		// Both the bike mesh and the rig look along +X. Offset the eye back from the
		// bottom bracket along that axis, not sideways. Keep tyre grounding out of head height.
		FVector SmoothBike = BikeAt;
		SmoothBike.Z = RoadPos.Z;
		SetActorLocationAndRotation(SmoothBike + Level.RotateVector(
		    FVector(-40.8f + Veloverse::VR::SeatEyeBack, 0.f, Veloverse::VR::SeatEyeHeight)), Level);
		Bike->SetWorldLocationAndRotation(BikeAt, Frame);
		PoseBike();
	}
	else
	{
		// The legacy handlebar mesh's origin is the flat eyes, not the bottom bracket.
		SetActorLocationAndRotation(RoadPos + Level.RotateVector(
		    FVector(-45.f, 0.f, Veloverse::VR::SeatEyeHeight)), Level);
		Cockpit->SetWorldLocationAndRotation(RoadPos + FVector(0.f, 0.f, EyeHeight), Frame);
	}
}
