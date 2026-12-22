#include "RiderAnim.h"

#include "AnimationRuntime.h"
#include "Animation/AnimNodeBase.h"
#include "Animation/AnimSequence.h"
#include "Animation/AttributesRuntime.h"

namespace R = Veloverse::Rider;

FRiderAnimProxy::FRiderAnimProxy() : FRiderAnimProxy(nullptr) {}

FRiderAnimProxy::FRiderAnimProxy(UAnimInstance* Instance) : FAnimInstanceProxy(Instance)
{
	for (FCompactPoseBoneIndex& Bone : Bones)
	{
		Bone = FCompactPoseBoneIndex(INDEX_NONE);
	}
}

// Looked up again only when the mesh, its level of detail or its bones change.
bool FRiderAnimProxy::FindBones(const FBoneContainer& Container)
{
	if (BonesSerial == Container.GetSerialNumber() && BonesSerial != 0)
	{
		return bBonesFound;
	}
	BonesSerial = Container.GetSerialNumber();
	bBonesFound = true;
	for (int32 I = 0; I < R::BoneCount; ++I)
	{
		const int32 Pose = Container.GetPoseBoneIndexForBoneName(FName(R::BoneNames[I]));
		Bones[I] = Pose == INDEX_NONE ? FCompactPoseBoneIndex(INDEX_NONE)
		                              : Container.MakeCompactPoseIndex(FMeshPoseBoneIndex(Pose));
		// Each bone has to hang straight off the one RiderMotion.h says it does.
		const int32 Up = R::BoneParents[I];
		bBonesFound = bBonesFound && Bones[I] != INDEX_NONE &&
		              (Up < 0 || Container.GetParentBoneIndex(Bones[I]) == Bones[Up]);
	}
	if (!bBonesFound)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE rider: the skeleton lacks the movement layer's bones, riding the takes alone"));
	}
	return bBonesFound;
}

void FRiderAnimProxy::PreUpdate(UAnimInstance* Instance, float DeltaSeconds)
{
	FAnimInstanceProxy::PreUpdate(Instance, DeltaSeconds);
	const URiderAnim* Rider = CastChecked<URiderAnim>(Instance);
	Takes.Reset();
	for (const UAnimSequence* Take : Rider->Takes)
	{
		if (Take)
		{
			Takes.Add(Take);
		}
	}
	Time = Rider->Time;
	LoopLength = Rider->LoopLength;
	Effort = Rider->Effort;
	Layer = Rider->Layer;
}

namespace
{
// Evaluates a single 60-frame take (frames 0..59, PlayLength ~1.967s) smoothly across the full
// LoopLength (2.0s) by blending frame 59 back into frame 0 over the closing 1/60th of a turn.
void SampleLooping(const UAnimSequence* Take, float Time, float LoopLength, FAnimationPoseData& Out)
{
	const float PlayLen = Take->GetPlayLength();
	const float Wrapped = LoopLength > 0.f ? FMath::Fmod(FMath::Fmod(Time, LoopLength) + LoopLength, LoopLength) : 0.f;
	if (Wrapped <= PlayLen || LoopLength <= PlayLen + 1e-4f)
	{
		Take->GetAnimationPose(Out, FAnimExtractContext(static_cast<double>(FMath::Clamp(Wrapped, 0.f, PlayLen)), true));
		return;
	}
	const float Alpha = FMath::Clamp((Wrapped - PlayLen) / (LoopLength - PlayLen), 0.f, 1.f);
	Take->GetAnimationPose(Out, FAnimExtractContext(static_cast<double>(PlayLen), true));
	FCompactPose WrapPose;
	FBlendedCurve WrapCurve;
	UE::Anim::FStackAttributeContainer WrapAttrs;
	WrapPose.SetBoneContainer(&Out.GetPose().GetBoneContainer());
	WrapCurve.InitFrom(Out.GetCurve());
	FAnimationPoseData First = {WrapPose, WrapCurve, WrapAttrs};
	Take->GetAnimationPose(First, FAnimExtractContext(0.0, true));
	FAnimationRuntime::BlendTwoPosesTogetherInPlace(Out, First, 1.f - Alpha);
}

FTransform ToUnreal(const R::FBone& B, const FVector& Scale)
{
	return FTransform(FQuat(B.Rot.X, B.Rot.Y, B.Rot.Z, B.Rot.W), FVector(B.At.X, B.At.Y, B.At.Z), Scale);
}

// What the pelvis hangs from: the skeleton's root, which the takes never move.
FTransform RootOf(const FCompactPose& Pose, FCompactPoseBoneIndex Pelvis)
{
	FTransform Root = FTransform::Identity;
	for (FCompactPoseBoneIndex Up = Pose.GetParentBoneIndex(Pelvis); Up != INDEX_NONE; Up = Pose.GetParentBoneIndex(Up))
	{
		Root = Root * Pose[Up];
	}
	return Root;
}

// The layer's bones in the mesh's component space.
void Gather(const FCompactPose& Pose, const FCompactPoseBoneIndex* Bones, R::FPose& Out)
{
	FTransform Space[R::BoneCount];
	const FTransform Root = RootOf(Pose, Bones[0]);
	for (int32 I = 0; I < R::BoneCount; ++I)
	{
		Space[I] = Pose[Bones[I]] * (R::BoneParents[I] < 0 ? Root : Space[R::BoneParents[I]]);
		const FVector At = Space[I].GetTranslation();
		const FQuat Turn = Space[I].GetRotation();
		Out[I] = {{At.X, At.Y, At.Z}, {Turn.X, Turn.Y, Turn.Z, Turn.W}};
	}
}

// Writes them back against their parents. The fingers and toes keep their own local transforms, so
// they go with the hands and feet. The layer has no scales, but the FBX's root does (it is in
// metres, times 100), so each bone's own is carried through: without it the body grew 100 times.
void Scatter(const R::FPose& From, const FCompactPoseBoneIndex* Bones, FCompactPose& Pose)
{
	const FTransform Root = RootOf(Pose, Bones[0]);
	FTransform Space[R::BoneCount];
	for (int32 I = 0; I < R::BoneCount; ++I)
	{
		const FTransform& Up = R::BoneParents[I] < 0 ? Root : Space[R::BoneParents[I]];
		const FVector Scale = Pose[Bones[I]].GetScale3D();
		Space[I] = ToUnreal(From[I], Scale * Up.GetScale3D());
		FTransform Local = Space[I].GetRelativeTransform(Up);
		Local.SetScale3D(Scale);
		Local.NormalizeRotation();
		Pose[Bones[I]] = Local;
	}
}
} // namespace

bool FRiderAnimProxy::Evaluate(FPoseContext& Output)
{
	if (Takes.IsEmpty())
	{
		Output.ResetToRefPose();
		return true;
	}
	const int32 Last = Takes.Num() - 1;
	const float At = FMath::Clamp(Effort, 0.f, float(Last));
	const int32 Low = FMath::Min(FMath::FloorToInt32(At), FMath::Max(Last - 1, 0));
	const float High = At - float(Low); // the weight of the next effort up
	FAnimationPoseData Out(Output);
	SampleLooping(Takes[Low], Time, LoopLength, Out);
	const bool bLayer = Layer.bOn && FindBones(Output.Pose.GetBoneContainer());
	R::FPose Rider;
	R::FContacts On;
	if (bLayer)
	{
		Gather(Output.Pose, Bones, Rider);
		On = R::ContactsOf(Rider);
	}
	if (Low != Last && High >= 0.01f)
	{
		FCompactPose Pose;
		FBlendedCurve Curve;
		UE::Anim::FStackAttributeContainer Attributes;
		Pose.SetBoneContainer(&Output.Pose.GetBoneContainer());
		Curve.InitFrom(Output.Curve);
		FAnimationPoseData Next = {Pose, Curve, Attributes};
		SampleLooping(Takes[Low + 1], Time, LoopLength, Next);
		if (bLayer)
		{
			// Each take holds the bars and pedals; blending their joints doesn't quite. Mix where
			// the two put the hands and feet, and let the layer put the blend's there.
			Gather(Pose, Bones, Rider);
			On = R::Mix(On, R::ContactsOf(Rider), High);
		}
		FAnimationRuntime::BlendTwoPosesTogetherInPlace(Out, Next, 1.f - High);
		if (bLayer)
		{
			Gather(Output.Pose, Bones, Rider);
		}
	}
	if (bLayer)
	{
		R::Solve(Rider, On, Layer.Offsets, Layer.Steer, Layer.Tune);
		Scatter(Rider, Bones, Output.Pose);
	}
	return true;
}
