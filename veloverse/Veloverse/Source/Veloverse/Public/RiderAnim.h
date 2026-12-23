#pragma once

#include "Animation/AnimInstance.h"
#include "Animation/AnimInstanceProxy.h"
#include "CoreMinimal.h"
#include "RiderMotion.h"
#include "RiderAnim.generated.h"

class UAnimSequence;

// The rider's own movement over the takes (RiderMotion.h). Off by default: the pacers, the PR ghost
// and the Kit preview ride the takes as they are, but for bBare.
struct FRiderLayer
{
	bool bOn = false;
	Veloverse::Rider::FOffsets Offsets;
	Veloverse::Rider::FTune Tune;
	float Steer = 0.f; // degrees the bars are turned, right positive: the hands go with them
	bool bBare = false; // no gloves: the forearms roll with the hands, whether the layer is on or not
};

// The rider's three pedal efforts (rider/README.md: Pedal_Easy, Pedal, Pedal_Hard) blended on the
// worker thread, so the rider needs no Anim Blueprint. The takes share the crank timing, so all are
// sampled at one Time and the two either side of Effort are mixed.
USTRUCT()
struct FRiderAnimProxy : public FAnimInstanceProxy
{
	GENERATED_BODY()

	FRiderAnimProxy();
	explicit FRiderAnimProxy(UAnimInstance* Instance);

	virtual void PreUpdate(UAnimInstance* Instance, float DeltaSeconds) override;
	virtual bool Evaluate(FPoseContext& Output) override;

	TArray<const UAnimSequence*, TInlineAllocator<3>> Takes;
	float Time = 0.f;
	float LoopLength = 2.f;
	float Effort = 1.f;
	const UAnimSequence* Other = nullptr;
	FRiderLayer Layer;

private:
	static constexpr int32 FingerBones = 15; // three to each finger and thumb
	bool FindBones(const FBoneContainer& Container);
	void PoseFingers(const Veloverse::Rider::FHands& Hands, const FCompactPose& OtherPose, FCompactPose& Pose) const;
	FCompactPoseBoneIndex Fingers[2][FingerBones];
	FCompactPoseBoneIndex Bones[Veloverse::Rider::BoneCount]; // the layer's bones in this pose
	uint16 BonesSerial = 0;                                  // the bone container they were found in
	bool bBonesFound = false;
};

UCLASS(Transient, NotBlueprintable)
class VELOVERSE_API URiderAnim : public UAnimInstance
{
	GENERATED_BODY()

public:
	// Easiest first. Effort is an index into them: 0 Easy, 1 Pedal, 2 Hard, fractions between.
	UPROPERTY(Transient) TArray<TObjectPtr<UAnimSequence>> Takes;
	// The take whose hands hold the bars' other grip (the drops for the hoods' and the hoods for the
	// drops'), for the rider's changes of grip. None: they stay on their own.
	UPROPERTY(Transient) TObjectPtr<UAnimSequence> Other;
	float Time = 0.f;       // seconds into the loop [0, LoopLength)
	float LoopLength = 2.f; // full revolution duration (60 frames at 30 fps)
	float Effort = 1.f;
	FRiderLayer Layer;

protected:
	virtual FAnimInstanceProxy* CreateAnimInstanceProxy() override { return new FRiderAnimProxy(this); }
	virtual void DestroyAnimInstanceProxy(FAnimInstanceProxy* Proxy) override { delete static_cast<FRiderAnimProxy*>(Proxy); }
};
