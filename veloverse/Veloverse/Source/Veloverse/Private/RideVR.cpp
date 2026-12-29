#include "RidePawn.h"
#include "RideVR.h"

#include "Camera/CameraComponent.h"
#include "Components/SkeletalMeshComponent.h"
#include "Components/StaticMeshComponent.h"
#include "Engine/Engine.h"
#include "GameFramework/PlayerController.h"
#include "GameFramework/WorldSettings.h"
#include "IHeadMountedDisplay.h"
#include "ISpectatorScreenController.h"
#include "IXRTrackingSystem.h"
#include "Misc/CommandLine.h"
#include "Misc/DefaultValueHelper.h"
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
	FString EyeOffset, Forward, Up;
	if (FParse::Value(FCommandLine::Get(), TEXT("-RideVREyeOffset="), EyeOffset, false))
	{
		float X, Z;
		if (EyeOffset.Split(TEXT(","), &Forward, &Up) &&
		    FDefaultValueHelper::ParseFloat(Forward, X) && FDefaultValueHelper::ParseFloat(Up, Z) &&
		    FMath::IsFinite(X) && FMath::IsFinite(Z))
		{
			VREyeOffset = FVector2D(Veloverse::VR::ClampEyeOffset(X), Veloverse::VR::ClampEyeOffset(Z));
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RideVR: expected -RideVREyeOffset=X,Z in cm; using default seat"));
		}
	}
	UE_LOG(LogTemp, Display, TEXT("RideVR: eye offset forward %.1f cm, up %.1f cm"), VREyeOffset.X, VREyeOffset.Y);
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

void ARidePawn::PlaceRideVR(const FVector& RoadPos, const FVector& BikeAt, float Yaw, float RoadPitch,
                           float TyreLift, float Dt)
{
	const float Blend = Veloverse::VR::BikePoseBlend(Dt);
	VRBikePitch = FMath::Lerp(VRBikePitch, RoadPitch, Blend);
	const FRotator Level(0.f, Yaw, 0.f);
	const FRotator Frame(VRBikePitch, Yaw, 0.f);
	const float VREyeHeight = Veloverse::VR::SeatEyeHeight + VREyeOffset.Y;
	if (BikeParts.Num() > 0)
	{
		// The bike and yaw-only rig travel together. Filter tyre corrections before giving
		// both the same vertical anchor, so uneven contact samples don't shake the bars.
		VRBikeLift = FMath::Lerp(VRBikeLift, float(BikeAt.Z - RoadPos.Z) + TyreLift, Blend);
		FVector Anchor = BikeAt;
		Anchor.Z = RoadPos.Z + VRBikeLift;
		SetActorLocationAndRotation(Anchor + Level.RotateVector(
		    FVector(-40.8f + Veloverse::VR::SeatEyeBack + VREyeOffset.X, 0.f, VREyeHeight)), Level);
		Bike->SetWorldLocationAndRotation(Anchor, Frame);
		PoseBike();
	}
	else
	{
		// The legacy handlebar mesh's origin is the flat eyes, not the bottom bracket.
		SetActorLocationAndRotation(RoadPos + Level.RotateVector(
		    FVector(-45.f + VREyeOffset.X, 0.f, VREyeHeight)), Level);
		Cockpit->SetWorldLocationAndRotation(RoadPos + FVector(0.f, 0.f, Veloverse::VR::SeatEyeHeight), Frame);
	}
}
