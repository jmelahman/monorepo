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
	VRCamera->SetupAttachment(Camera);
	VRCamera->bLockToHmd = true;
	VRCamera->RegisterComponent();
	Camera->Deactivate();
	UE_LOG(LogTemp, Display, TEXT("RideVR: stereo cockpit active (100 uu/m, local tracking); F8 recentres"));
}

void ARidePawn::UpdateRideVR(APlayerController& Player)
{
	bVRCentrePending |= Player.WasInputKeyJustPressed(EKeys::F8);
	if (!bVRCentrePending || !GEngine->XRSystem.IsValid())
	{
		return;
	}
	IXRTrackingSystem& XR = *GEngine->XRSystem;
	FQuat Orientation;
	FVector Position;
	if (Veloverse::VR::ShouldRecenter(bVRCentrePending, XR.GetCurrentPose(IXRTrackingSystem::HMDDeviceId,
	                                                                   Orientation, Position)))
	{
		// In LOCAL space OpenXR zeros XYZ and yaw, not pitch and roll: only the rider tips their head.
		XR.ResetOrientationAndPosition(0.f);
		bVRCentrePending = false;
		UE_LOG(LogTemp, Display, TEXT("RideVR: seated origin recentred"));
	}
}

void ARidePawn::PlaceRideVR(const FVector& RoadPos, const FVector& BikeAt, float Yaw, float RoadPitch)
{
	const FRotator Level(0.f, Yaw, 0.f);
	const FRotator Frame(RoadPitch, Yaw, 0.f);
	if (BikeParts.Num() > 0)
	{
		// BikeAt includes tyre grounding corrections; the head follows only the smooth road.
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
