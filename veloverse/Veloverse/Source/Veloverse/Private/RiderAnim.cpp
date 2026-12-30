#include "RiderAnim.h"

#include "AnimationRuntime.h"
#include "Animation/AnimNodeBase.h"
#include "Animation/AnimSequence.h"
#include "Animation/AttributesRuntime.h"

namespace R = Veloverse::Rider;

namespace
{
const TCHAR* const FingerNames[5] = {TEXT("thumb"), TEXT("index"), TEXT("middle"), TEXT("ring"), TEXT("pinky")};

// The right hand's fingers round the bottle's waist, each bone against its parent, in FingerNames'
// order. Closed in Blender on bike/build_bottle.py's bottle standing at RiderMoments.h's AxisInHand
// and HoldInHand, each finger bent until its skin met it. The bodies' hands are alike: one serves both.
const FQuat4f BottleFist[15] = {
	{-0.5802f, -0.6561f, 0.2649f, 0.4035f}, // thumb_01
	{-0.2185f, 0.0846f, -0.1175f, 0.9650f}, // thumb_02
	{-0.3417f, -0.0487f, -0.0634f, 0.9364f}, // thumb_03
	{-0.3605f, -0.4199f, -0.1221f, 0.8239f}, // index_01
	{-0.2023f, -0.0006f, 0.0064f, 0.9793f}, // index_02
	{-0.2274f, -0.0031f, 0.0165f, 0.9737f}, // index_03
	{-0.3795f, -0.3111f, -0.2571f, 0.8325f}, // middle_01
	{-0.1848f, -0.0032f, 0.0377f, 0.9820f}, // middle_02
	{-0.3037f, 0.0030f, -0.0053f, 0.9527f}, // middle_03
	{-0.3088f, -0.2738f, -0.3140f, 0.8550f}, // ring_01
	{-0.1502f, -0.0167f, 0.0453f, 0.9875f}, // ring_02
	{-0.2611f, 0.0201f, -0.0232f, 0.9648f}, // ring_03
	{-0.1374f, -0.2341f, -0.3149f, 0.9095f}, // pinky_01
	{-0.1344f, -0.0015f, 0.0241f, 0.9906f}, // pinky_02
	{-0.1401f, 0.0169f, -0.0096f, 0.9899f}, // pinky_03
};
} // namespace

FRiderAnimProxy::FRiderAnimProxy() : FRiderAnimProxy(nullptr) {}

FRiderAnimProxy::FRiderAnimProxy(UAnimInstance* Instance) : FAnimInstanceProxy(Instance)
{
	for (FCompactPoseBoneIndex& Bone : Bones)
	{
		Bone = FCompactPoseBoneIndex(INDEX_NONE);
	}
	for (int32 I = 0; I < 2 * FingerBones; ++I)
	{
		Fingers[I / FingerBones][I % FingerBones] = FCompactPoseBoneIndex(INDEX_NONE);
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
	for (int32 I = 0; I < 2 * FingerBones; ++I)
	{
		// A finger dropped at a lower level of detail is left alone.
		const int32 Of = I % FingerBones;
		const FString Name = FString::Printf(TEXT("%s_%02d_%s"), FingerNames[Of / 3], Of % 3 + 1, I < FingerBones ? TEXT("l") : TEXT("r"));
		const int32 Pose = Container.GetPoseBoneIndexForBoneName(FName(*Name));
		Fingers[I / FingerBones][Of] = Pose == INDEX_NONE ? FCompactPoseBoneIndex(INDEX_NONE)
		                                                  : Container.MakeCompactPoseIndex(FMeshPoseBoneIndex(Pose));
	}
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
	Other = Rider->Other;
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

// Off the take's grip the fingers go toward the other take's, close on the bottle or open out.
void FRiderAnimProxy::PoseFingers(const R::FHands& Hands, const FCompactPose& OtherPose, FCompactPose& Pose) const
{
	for (int32 S = 0; S < 2; ++S)
	{
		const R::FFingers& Do = Hands.Of[S];
		if (Do.Other <= 0.0 && Do.Bottle <= 0.0 && Do.Open <= 0.0)
		{
			continue;
		}
		for (int32 I = 0; I < FingerBones; ++I)
		{
			const FCompactPoseBoneIndex Bone = Fingers[S][I];
			if (Bone == INDEX_NONE)
			{
				continue;
			}
			FQuat Turn = FQuat::Slerp(Pose[Bone].GetRotation(), OtherPose[Bone].GetRotation(), Do.Other);
			if (S == 1) // the bottle is the right hand's
			{
				Turn = FQuat::Slerp(Turn, FQuat(BottleFist[I]).GetNormalized(), Do.Bottle);
			}
			Pose[Bone].SetRotation(FQuat::Slerp(Turn, Pose.GetRefPose(Bone).GetRotation(), Do.Open).GetNormalized());
		}
	}
}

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
	const bool bCockpit = Layer.Tune.bOver;
	const bool bRoll = Layer.bBare || bCockpit;
	const bool bBones = (Layer.bOn || bRoll) && FindBones(Output.Pose.GetBoneContainer());
	const bool bLayer = Layer.bOn && bBones;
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
	// The cockpit has one fixed take. Even with motion disabled (including VR), its
	// shoulder and wrist weights need the roll correction, gloves or not.
	const auto Rest = [&](int32 Bone)
	{
		const FQuat Q = Output.Pose.GetBoneContainer().GetRefPoseTransform(Bones[Bone]).GetRotation();
		return R::FRot{Q.X, Q.Y, Q.Z, Q.W};
	};
	if (bBones && !bLayer)
	{
		Gather(Output.Pose, Bones, Rider);
	}
	if (bBones && bCockpit)
	{
		R::SettleShoulders(Rider, {Rest(R::UpperArmL), Rest(R::UpperArmR)}, Layer.Tune);
	}
	if (bLayer)
	{
		const R::FAct& Act = Layer.Offsets.Act;
		if (Other && (Act.U[0] > 0.0 || Act.U[1] > 0.0 || Act.Sit > 0.0))
		{
			FCompactPose Pose;
			FBlendedCurve Curve;
			UE::Anim::FStackAttributeContainer Attributes;
			Pose.SetBoneContainer(&Output.Pose.GetBoneContainer());
			Curve.InitFrom(Output.Curve);
			FAnimationPoseData There = {Pose, Curve, Attributes};
			Other->GetAnimationPose(There, FAnimExtractContext(0.0, true));
			R::FPose Holds;
			Gather(Pose, Bones, Holds);
			const R::FContacts OtherGrip = R::ContactsOf(Holds);
			const R::FHands Hands = R::Solve(Rider, On, Layer.Offsets, Layer.Steer, Layer.Tune, &OtherGrip);
			PoseFingers(Hands, Pose, Output.Pose);
		}
		else
		{
			R::Solve(Rider, On, Layer.Offsets, Layer.Steer, Layer.Tune);
		}
	}
	if (bRoll && bBones)
	{
		double Drop[2];
		for (int32 S = 0; S < 2; ++S)
		{
			Drop[S] = Layer.Tune.BareDrop * (bLayer ? R::OnRest(Layer.Offsets, S) : 1.0);
		}
		R::RollForearms(Rider, {Rest(R::HandL), Rest(R::HandR)}, Drop, bCockpit);
	}
	if (bBones)
	{
		Scatter(Rider, Bones, Output.Pose);
	}
	return true;
}
