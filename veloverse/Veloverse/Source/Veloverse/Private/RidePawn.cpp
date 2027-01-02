#include "RidePawn.h"
#include "PowerPanel.h"
#include "Misc/Guid.h"
#include "Misc/App.h"
#include "Misc/ConfigCacheIni.h"
#include "TrainingPlan.h"
#include "UObject/Package.h"
#include "Dom/JsonObject.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"
#include "Serialization/JsonWriter.h"
#include "ProceduralMeshComponent.h"
#include "ChaseCam.h"
#include "RideAudio.h"
#include "RideGameMode.h"
#include "RideWorldLife.h"
#include "WorkshopProvider.h"
#include "GameFramework/GameUserSettings.h"

#include "BleTrainer.h"
#include "BlueZLink.h"
#include "WinBleLink.h"
#include "PhoneLink.h"

#include "Camera/CameraComponent.h"
#include "Components/WorldPartitionStreamingSourceComponent.h"
#include "Components/DirectionalLightComponent.h"
#include "Components/ExponentialHeightFogComponent.h"
#include "Components/SkyAtmosphereComponent.h"
#include "Components/VolumetricCloudComponent.h"
#include "Components/SkyLightComponent.h"
#include "Animation/AnimSequence.h"
#include "Components/PointLightComponent.h"
#include "Components/SceneCaptureComponent2D.h"
#include "Components/SkeletalMeshComponent.h"
#include "Components/SpotLightComponent.h"
#include "Engine/TextureRenderTarget2D.h"
#include "ImageUtils.h"
#include "Components/StaticMeshComponent.h"
#include "Components/HierarchicalInstancedStaticMeshComponent.h"
#include "Materials/MaterialInterface.h"
#include "Components/WidgetComponent.h"
#include "Engine/Canvas.h"
#include "CanvasItem.h"
#include "Engine/TextureRenderTarget2D.h"
#include "Widgets/Layout/SDPIScaler.h"
#include "UObject/UObjectIterator.h"
#include "SceneManagement.h"
#include "SceneView.h"
#include "SceneViewExtension.h"

#include <atomic>
#include "SlatePainter.h"
#include "Units.h"
#include "Engine/DirectionalLight.h"
#include "Engine/Engine.h"
#include "Engine/GameViewportClient.h"
#include "Engine/ExponentialHeightFog.h"
#include "ContentStreaming.h"
#include "Engine/PostProcessVolume.h"
#include "Engine/SkyLight.h"
#include "Engine/SkeletalMesh.h"
#include "Engine/StaticMesh.h"
#include "EngineUtils.h"
#include "GrassReach.h"
#include "LandscapeSubsystem.h"
#include "LandscapeComponent.h"
#include "LandscapeProxy.h"
#include "LandscapeGrassType.h"
#include "Camera/PlayerCameraManager.h"
#include "GameFramework/PlayerController.h"
#include "Kismet/KismetSystemLibrary.h"
#include "Materials/MaterialInstanceDynamic.h"
#include "Materials/MaterialParameterCollection.h"
#include "Materials/MaterialParameterCollectionInstance.h"
#include "HAL/FileManager.h"
#include "HAL/IConsoleManager.h"
#include "Misc/CommandLine.h"
#include "HAL/PlatformProcess.h"
#include "Misc/FileHelper.h"
#include "Misc/PackageName.h"
#include "Misc/Paths.h"
#include "RidePlayerController.h"
#include "RideSky.h"
#include "NightSky.h"
#include "ValleyMist.h"
#include "RideSurf.h"
#include "RideBeach.h"
#include "RiderAnim.h"
#include "RHI.h"
#include "RideStrava.h"
#include "RideTrack.h"
#include "UnrealClient.h"
#include "InputCoreTypes.h"
#include "Units.h"

namespace
{
// Medium's sea takes its rough reflections from Lumen's light probes, and past their last grid from
// the bare sky: a straight line across open water 220 m out. Inner Sound sets this to 0, so both
// sides use the same diffuse light.
constexpr const TCHAR* ProbeRoughness = TEXT("r.Lumen.IrradianceFieldGather.MaxRoughnessToEvaluateRoughSpecular");
// Medium looks its bounce light up this far off the surface: up to 0.75 x this, in light probe cells,
// but the engine only keeps the probes next to the surface itself. From 1.34 the lookup can land on
// eight that are not there, and a rock face seen straight on shows flat black patches (the sea arch
// and the moor tors at DefaultEngine.ini's 1.6). Under that at least one is always there.
constexpr const TCHAR* ProbeBias = TEXT("r.Lumen.IrradianceFieldGather.ProbeOcclusionBias");
constexpr float InnerProbeBias = 1.3f;
constexpr float LookAhead = 600.f; // cm: the camera looks this far up the road
constexpr float GradeSpan = 800.f; // cm over which the camera's pitch follows the grade
// Behind the bike: the camera this far back along the look from a point ChaseAim over the road,
// tipped down. Measured from a Zwift screenshot the user sent (14 Nov): the horizon sits 45% down
// the frame, the rider's helmet 53% and the wheels at the bottom edge, so the camera is just over
// the rider's head (1.8 m), barely tipped (2 degrees), and at the game's 61 degree lens 5.1 m back.
// Before: 4.2 m back aimed at the bike's middle, 9 degrees down; 3 m back at 1.8 m read as over
// the bars, and 6.2 m back at 3 m, 12 degrees down, was a guess at Zwift's from memory.
// The eyes moved 22.8 cm up the bike to the rider's (40.8 cm ahead of the bottom bracket, from 18),
// so the camera stays put over the bike with the aim 22.8 cm further along the same line.
constexpr float ChaseBack = 532.8f;
constexpr float ChaseAim = 162.f;
constexpr float ChaseTilt = -2.f;
constexpr float ChaseGrade = 0.35f; // the share of the road's pitch the camera follows (was 0.5)
const TCHAR* const GrassCollection = TEXT("/Game/Climb/Grass/MPC_Grass.MPC_Grass");

TWeakObjectPtr<ARidePawn> GActiveRidePawn;

struct FPendingShareRecord
{
	uint64 PublishId = 0;
	const ARidePawn* OwnerPawn = nullptr;
	uint64 LocalId = 0;
	Veloverse::WorkshopRules::FRouteKey Key;
	bool bDeletedBeforeReload = false;
};

TArray<FPendingShareRecord> GPendingShares;
uint64 GNextPublishSeq = 1;

Veloverse::WorkshopRules::FRouteKey MakeRouteKey(const FString& MapId, const FString& Title,
                                                 const TArray<FString>& Stops, bool bLoop)
{
	Veloverse::WorkshopRules::FRouteKey Key;
	Key.MapId = TCHAR_TO_UTF8(*MapId);
	Key.Title = TCHAR_TO_UTF8(*Title);
	Key.bLoop = bLoop;
	Key.Stops.reserve(static_cast<std::size_t>(Stops.Num()));
	for (const FString& Stop : Stops)
	{
		Key.Stops.push_back(TCHAR_TO_UTF8(*Stop));
	}
	return Key;
}

bool PatchCustomRouteWorkshopIdOnDisk(const Veloverse::WorkshopRules::FRouteKey& TargetKey, const FString& WorkshopId)
{
	const FString FilePath = ARidePawn::CustomRoutesFile();
	FString Text;
	if (!FFileHelper::LoadFileToString(Text, *FilePath))
	{
		return false;
	}
	TSharedPtr<FJsonObject> Root;
	TArray<TSharedPtr<FJsonValue>> Items;
	bool bWrapped = false;
	const TArray<TSharedPtr<FJsonValue>>* Listed = nullptr;
	if (FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Root) && Root.IsValid() &&
	    Root->TryGetArrayField(TEXT("routes"), Listed))
	{
		Items = *Listed;
		bWrapped = true;
	}
	else if (!FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Items))
	{
		return false;
	}
	const bool bDev = ARidePawn::DevMapsEnabled();
	const bool bInner = ARidePawn::PreviewInnerSoundEnabled();
	bool bUpdated = false;
	for (TSharedPtr<FJsonValue>& Item : Items)
	{
		const TSharedPtr<FJsonObject>* Obj = nullptr;
		if (!Item.IsValid() || !Item->TryGetObject(Obj))
		{
			continue;
		}
		FString Title, World, MapId;
		bool bLoop = false;
		(*Obj)->TryGetStringField(TEXT("title"), Title);
		(*Obj)->TryGetBoolField(TEXT("loop"), bLoop);
		(*Obj)->TryGetStringField(TEXT("world"), World);
		if (!(*Obj)->TryGetStringField(TEXT("map"), MapId) || MapId.IsEmpty())
		{
			const Veloverse::FMapDef* FromWorld = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*World), bDev, bInner);
			MapId = UTF8_TO_TCHAR(FromWorld ? FromWorld->Id : Veloverse::Maps::DefaultMap().Id);
		}
		TArray<FString> Stops;
		const TArray<TSharedPtr<FJsonValue>>* StopsArr = nullptr;
		if ((*Obj)->TryGetArrayField(TEXT("stops"), StopsArr))
		{
			for (const TSharedPtr<FJsonValue>& S : *StopsArr)
			{
				Stops.Add(S->AsString());
			}
		}
		if (Veloverse::WorkshopRules::MatchesRouteKey(MakeRouteKey(MapId, Title, Stops, bLoop), TargetKey))
		{
			if (WorkshopId.IsEmpty())
			{
				(*Obj)->RemoveField(TEXT("workshop_id"));
			}
			else
			{
				(*Obj)->SetStringField(TEXT("workshop_id"), WorkshopId);
			}
			bUpdated = true;
			break;
		}
	}
	if (!bUpdated)
	{
		return false;
	}
	TSharedPtr<FJsonObject> Out = bWrapped ? Root : MakeShared<FJsonObject>();
	if (!bWrapped)
	{
		Out->SetNumberField(TEXT("version"), 1);
	}
	Out->SetArrayField(TEXT("routes"), Items);
	FString OutText;
	FJsonSerializer::Serialize(Out.ToSharedRef(), TJsonWriterFactory<>::Create(&OutText));
	IFileManager::Get().MakeDirectory(*FPaths::GetPath(FilePath), true);
	return FFileHelper::SaveStringToFile(OutText, *FilePath, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
}
// Over the bars: the camera this far behind and below the eyes, in the bike's frame (cm), tipped
// down so the bars, hoods and computer sit in the bottom third with the horizon in the top third
// at the default 61 degree field of view. Nearer the bars, the narrow view can't hold both: the bars
// fall out of the frame's foot or the horizon out of its top. make_bike.py's COCKPIT_CAMERA holds
// the same numbers for its preview. That is for make_bike.py's front end, made for eyes 150 cm up
// and 18 cm ahead of the bottom bracket; over the Blender bike the camera is CockpitCamera.
const FVector CockpitEye(-45.f, 0.f, -38.f);
// Over the Blender bike: the camera in the bike's frame (cm, from the ground under the bottom
// bracket). Tuned to 120 cm with CockpitTilt -5.5 deg so the bottom of the handlebars stays
// visible when level and only the bars + computer remain visible on the steepest grades.
const FVector CockpitCamera(-27.f, 0.f, 120.f);
// The Blender bike's origin is the road under the rider's eyes, with its bottom bracket 40.8 cm
// behind them: the Pedal effort's eye point, (0.408, 0, 1.375) m from the bottom bracket's ground
// (rider/README.md). Before the rider, the eyes were a guess at 18 cm ahead and 150 cm up.
const FVector PartsOrigin(-40.8f, 0.f, 0.f);
// The rear wheel's contact patch, cm along the bike from RoadPos: under the rear hub (bike/README.md).
constexpr float RearContactX = -40.8f - 40.195f;
// The front wheel's contact patch: the rear's plus the 98.8 cm wheelbase (bike/README.md).
constexpr float FrontContactX = RearContactX + 98.8f;
// The rider's eyes and over-the-bars views look this far below the road's grade.
constexpr float CockpitTilt = -5.5f;

// A mesh by path, or none when it isn't in the project: no warning for a bike not yet made.
UStaticMesh* MeshAt(const TCHAR* Path)
{
	const FSoftObjectPath Object(Path);
	if (!FPackageName::DoesPackageExist(Object.GetLongPackageName()))
	{
		return nullptr;
	}
	return Cast<UStaticMesh>(Object.TryLoad());
}

// The rider's weather and time of day in place of the route's, as the coast route's rows set them:
// clear sun, the overcast before its shower, and the shower itself.
void Overrule(FRideWeather& W, float& Azimuth, int32 Weather, int32 TimeOfDay)
{
	if (Veloverse::IsNight(TimeOfDay))
	{
		const Veloverse::FNightLight NL = Veloverse::NightLightFor(Weather, 0.f);
		W.Elevation = NL.MoonElevationDeg;
		Azimuth += NL.AzimuthTurnDeg;
		W.Lux = NL.MoonLux;
		W.Sky = NL.SkyIntensity;
		W.Fog = NL.FogDensity;
		W.Rain = NL.Rain;
		W.Wet = NL.Wet;
		return;
	}
	if (TimeOfDay >= 1 && TimeOfDay <= 3)
	{
		// Morning, Midday, Evening. Morning and evening differ in the air and colour too
		// (DaylightFor); evening sits lower (6.5 deg, 1 Dec: "later and warmer") for deeper golden
		// shadows while staying above the ~3 deg red-atmosphere cutoff.
		static constexpr float Heights[3] = {10.f, 40.f, 6.5f};
		static constexpr float Turns[3] = {-70.f, 0.f, 70.f}; // degrees round from the route's own sun
		W.Elevation = Heights[TimeOfDay - 1];
		Azimuth += Turns[TimeOfDay - 1];
	}
	if (Weather == 1)
	{
		// Keep Midday (40 deg elevation) rich and contrasty rather than blown-out at 90k lux.
		W.Lux = W.Elevation <= 18.f ? 72000.f : 58000.f;
		W.Sky = W.Elevation <= 18.f ? 0.90f : 0.78f;
		W.Fog = W.Elevation <= 18.f ? 0.008f : 0.006f;
		W.Rain = W.Wet = 0.f;
	}
	else if (Weather == 2)
	{
		// An overcast: soft shadows from a sun about twice as strong, against the sky, as the rain's.
		// 25000 lux against a 0.8 sky drew clear-day shadows (out/qa/cloudy1), and 2500 against 2.5
		// still drew them dark and crisp (cloudy2).
		// The cloud deck is lit from above, so its light still follows the sun's height: a midday
		// overcast about twice as bright as one at seven degrees (the user, 27 Nov: brighter, and
		// more by the time of day).
		const float Day = FMath::GetMappedRangeValueClamped(FVector2f(7.f, 40.f), FVector2f(0.8f, 1.5f), W.Elevation);
		W.Lux = 1200.f * Day;
		W.Sky = 3.f * Day;
		W.Fog = 0.025f;
		W.Rain = W.Wet = 0.f;
	}
	else if (Weather == 3)
	{
		// Under rain cloud the light is nearly all sky. The sky light is captured from the atmosphere,
		// which the sun lights, so dimming the sun dims the sky with it and the shadows keep their
		// contrast (out/qa/rain8, rain9): the sky's own multiplier has to carry the shift.
		const float Day = FMath::GetMappedRangeValueClamped(FVector2f(7.f, 40.f), FVector2f(0.95f, 1.5f), W.Elevation);
		W.Lux = 900.f * Day;
		W.Sky = 5.5f * Day;
		W.Fog = 0.035f; // 0.08 swallowed the road past 25 m into a dark wall (Gemini, 27 Nov)
		W.Rain = W.Wet = 1.f;
	}
}

// A clear high sun's light, towards the look picked for the level (oc_climb.LIGHT_LOOK): open shade
// under trees and rock. The camera's grade and a thin sky fill put 23% of a Greenwood midday at
// black, where the level's still had under 1%. ClearNoon blends these in; a low sun, cloud and
// rain keep their own.
constexpr float NoonSkyFill = 2.5f;   // times the sky light: what fills the shade
constexpr float NoonLift = 0.5f;      // stops over CameraLook's exposure bias
constexpr float NoonContrast = 1.04f; // CameraLook's 1.14 sank the shade; 1.0 left the Moor pale
constexpr float NoonVignette = 0.18f; // half CameraLook's

// How far the light is a clear high sun's: 0 at the picked morning and evening (10 and 6.5
// degrees) and under any cloud thick enough to dim the sun by half, 1 at midday.
float ClearNoon(float Elevation, float Cloud)
{
	return FMath::SmoothStep(14.f, 26.f, Elevation) * (1.f - FMath::SmoothStep(0.f, 0.5f, Cloud));
}

// What sets a picked morning apart from an evening besides the sun's place (23 Nov, the user: make
// them distinct). Until then both took the same light from the sun's height alone (12 and 14
// degrees), so only the shadows' side told them apart. A morning is clean air over low mist, a paler
// gold sun and cool blue shadows; an evening is a deep amber sun, warm bounce in the shadows and
// haze through the whole sky with shafts through the trees.
struct FDaylight
{
	float Temperature;    // the sun's colour, K
	FLinearColor SkyTint; // the sky light's colour: the shadows' tint
	float Shafts;         // the sun's volumetric scattering: shafts through the haze and trees
	float Haze;           // the atmosphere's Mie (aerosol) scale, times the level's own
	FColor FogTint;       // the volumetric fog's albedo: the haze's own colour
	float Mist;           // density of a second fog lying low over the sea and the lowlands
};

FDaylight DaylightFor(int32 TimeOfDay, float Elevation)
{
	if (TimeOfDay == 1)
	{
		return {5600.f, FLinearColor(0.84f, 0.92f, 1.0f), 1.6f, 0.75f, FColor(232, 240, 255), 0.06f};
	}
	if (TimeOfDay == 3)
	{
		// Later, warmer golden-hour evening (1 Dec): 3900 K amber sun at 6.5 deg paired with cool
		// dusk sky fill (0.86, 0.90, 1.0) so sunlit faces glow golden while shadows stay cool blue.
		return {3900.f, FLinearColor(0.86f, 0.90f, 1.0f), 3.0f, 1.5f, FColor(255, 224, 192), 0.f};
	}
	if (Veloverse::IsNight(TimeOfDay))
	{
		const Veloverse::FNightLight NL = Veloverse::NightLightFor(0, 0.f);
		return {NL.TemperatureK, FLinearColor(NL.SkyTint[0], NL.SkyTint[1], NL.SkyTint[2]), NL.Shafts, NL.Haze,
		        FColor(NL.FogTint[0], NL.FogTint[1], NL.FogTint[2]), 0.f};
	}
	// The route's own sky and midday: by the sun's height, as before.
	const bool bLow = Elevation <= 16.f;
	return {bLow ? 5100.f : 6200.f, bLow ? FLinearColor(1.0f, 0.95f, 0.90f) : FLinearColor(0.94f, 0.97f, 1.0f),
		Elevation < 18.f ? 2.0f : 1.2f, 1.f, FColor::White, 0.f};
}

FDaylight LerpDaylight(const FDaylight& A, const FDaylight& B, float T)
{
	const float K = FMath::Clamp(T, 0.f, 1.f);
	const FLinearColor FogA = FLinearColor::FromSRGBColor(A.FogTint);
	const FLinearColor FogB = FLinearColor::FromSRGBColor(B.FogTint);
	return {
		FMath::Lerp(A.Temperature, B.Temperature, K),
		FMath::Lerp(A.SkyTint, B.SkyTint, K),
		FMath::Lerp(A.Shafts, B.Shafts, K),
		FMath::Lerp(A.Haze, B.Haze, K),
		FMath::Lerp(FogA, FogB, K).ToFColor(true),
		FMath::Lerp(A.Mist, B.Mist, K),
	};
}
// Sea-level mist defaults live in ValleyMist.h (SeaMistBaseM, SeaMistFalloff, SeaMistDensity);
// Vael mornings smoothly broaden the second fog layer across the valley.

constexpr float SensorWidth = 23.76f;
constexpr float FocalLength = 20.f; // mm: a 61° view; the stills' 16 mm (73°) made the ride look fast
constexpr float PhysicsStep = 1.f / 120.f;
} // namespace

// A camera's look rather than a renderer's: exposed for the highlights, which roll off and lose
// colour as film and sensors do, a touch less saturated than life so the world reads painted
// rather than photographed, shadows lifted a touch and cooled, light warmed, a soft vignette and
// a trace of lens fringing. All of it is in the tonemapper's one pass, so it costs
// nothing a frame. scripts/make_coast_ride.py gives the stills' camera the same.
void ARidePawn::CameraLook(FPostProcessSettings& Look)
{
	Look.bOverride_AutoExposureBias = true;
	// -0.35 EV keeps highlights rich and forest shadows deep rather than pale grey.
	Look.AutoExposureBias = -0.35f;
	Look.bOverride_BloomIntensity = true;
	Look.BloomIntensity = 0.28f;
	Look.bOverride_BloomThreshold = true;
	Look.BloomThreshold = 1.2f;
	Look.bOverride_WhiteTemp = true;
	// 5000 K, as the editor's stills (oc_climb.LIGHT_LOOK): the low sun lit the neutral asphalt
	// brown and the grass chartreuse at 5750 (out/qa/v198_light2, 30 Nov).
	Look.WhiteTemp = 5000.f;
	Look.bOverride_ColorContrast = true;
	Look.ColorContrast = FVector4(1.14f, 1.14f, 1.14f, 1.f);
	Look.bOverride_FilmSlope = true;
	Look.FilmSlope = 0.84f;
	Look.bOverride_FilmToe = true;
	Look.FilmToe = 0.6f;
	Look.bOverride_FilmShoulder = true;
	Look.FilmShoulder = 0.34f;
	Look.bOverride_ColorSaturationHighlights = true;
	Look.ColorSaturationHighlights = FVector4(0.85f, 0.85f, 0.85f, 1.f);
	Look.bOverride_ColorGainHighlights = true;
	Look.ColorGainHighlights = FVector4(1.05f, 1.01f, 0.93f, 1.f);
	Look.bOverride_ColorOffsetShadows = true;
	Look.ColorOffsetShadows = FVector4(0.002f, 0.004f, 0.008f, 0.f);
	Look.bOverride_ColorSaturation = true;
	Look.ColorSaturation = FVector4(0.94f, 0.94f, 0.94f, 1.f);
	Look.bOverride_VignetteIntensity = true;
	Look.VignetteIntensity = 0.36f;
	Look.bOverride_SceneFringeIntensity = true;
	Look.SceneFringeIntensity = 0.25f;
}

const TArray<FString> ARidePawn::TrainerSources = {TEXT("sim"), TEXT("ble")};

bool ARidePawn::Automated()
{
	const TCHAR* Line = FCommandLine::Get();
	float Unused;
	FString Text;
	return FParse::Value(Line, TEXT("RideStart="), Unused) || FParse::Value(Line, TEXT("RideFrom="), Text) ||
	       FParse::Value(Line, TEXT("RideWatts="), Unused) || FParse::Value(Line, TEXT("RideShots="), Text) ||
	       FParse::Value(Line, TEXT("RideClip="), Text) ||
	       (FParse::Param(Line, TEXT("RideNoMenu")) &&
	        !(FParse::Param(Line, TEXT("RideVRBootNoMenu")) && ActiveRideVR()));
}

ARidePawn::ARidePawn()
{
	PrimaryActorTick.bCanEverTick = true;
	Camera = CreateDefaultSubobject<UCameraComponent>(TEXT("Camera"));
	RootComponent = Camera;
	BaseFov = FMath::RadiansToDegrees(2.f * FMath::Atan(SensorWidth / (2.f * FocalLength)));
	Camera->SetFieldOfView(BaseFov);
	Camera->bConstrainAspectRatio = false;
	// The far woods are always loaded and drawn to 3.2 km, but the level streams its ground only
	// close by: across water their trees hung in the sky (26 Dec). Load past them; 3.5 km cost
	// under 1 fps at Medium.
	FStreamingSourceShape FarGround;
	FarGround.bUseGridLoadingRange = false;
	FarGround.Radius = 350000.f;
	UWorldPartitionStreamingSourceComponent* Ground =
		CreateDefaultSubobject<UWorldPartitionStreamingSourceComponent>(TEXT("FarGround"));
	Ground->Shapes.Add(FarGround);
	Ground->Priority = EStreamingSourcePriority::Low;
	FPostProcessSettings& Look = Camera->PostProcessSettings;
	Look.bOverride_AutoExposureMethod = true;
	Look.AutoExposureMethod = AEM_Histogram;
	Look.bOverride_AutoExposureApplyPhysicalCameraExposure = true;
	Look.AutoExposureApplyPhysicalCameraExposure = false;
	Look.bOverride_BloomIntensity = true;
	Look.BloomIntensity = 0.25f;
	Look.bOverride_MotionBlurAmount = true;
	Look.MotionBlurAmount = 0.f;
	CameraLook(Look);

	Rain = CreateDefaultSubobject<UStaticMeshComponent>(TEXT("Rain"));
	Rain->SetupAttachment(Camera);
	// The shells hang level round the rider whichever way the camera looks.
	Rain->SetUsingAbsoluteRotation(true);
	Rain->SetUsingAbsoluteLocation(true); // PlaceRain sets it, round the camera
	Rain->SetUsingAbsoluteScale(true);
	Rain->SetCastShadow(false);
	Rain->bDisallowNanite = true; // M_Rain is BLEND_Additive, which Nanite does not support

	RainParticles = CreateDefaultSubobject<UProceduralMeshComponent>(TEXT("RainParticles"));
	RainParticles->SetupAttachment(Camera);
	RainParticles->SetUsingAbsoluteLocation(true);
	RainParticles->SetUsingAbsoluteRotation(true);
	RainParticles->SetUsingAbsoluteScale(true);
	RainParticles->SetCastShadow(false);
	Rain->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	Rain->SetMobility(EComponentMobility::Movable);

	NightStarsMesh = CreateDefaultSubobject<UProceduralMeshComponent>(TEXT("NightStarsMesh"));
	NightStarsMesh->SetupAttachment(Camera);
	NightStarsMesh->SetUsingAbsoluteLocation(true);
	NightStarsMesh->SetUsingAbsoluteRotation(true);
	NightStarsMesh->SetUsingAbsoluteScale(true);
	NightStarsMesh->SetCastShadow(false);
	NightStarsMesh->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	NightStarsMesh->SetMobility(EComponentMobility::Movable);
	NightStarsMesh->SetVisibility(false);

	AuroraMesh = CreateDefaultSubobject<UProceduralMeshComponent>(TEXT("AuroraMesh"));
	AuroraMesh->SetupAttachment(Camera);
	AuroraMesh->SetUsingAbsoluteLocation(true);
	AuroraMesh->SetUsingAbsoluteRotation(true);
	AuroraMesh->SetUsingAbsoluteScale(true);
	AuroraMesh->SetCastShadow(false);
	AuroraMesh->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	AuroraMesh->SetMobility(EComponentMobility::Movable);
	AuroraMesh->SetVisibility(false);

	// The bike stands on the road, wherever the camera has swung to, so it keeps its own transform.
	Bike = CreateDefaultSubobject<UStaticMeshComponent>(TEXT("Bike"));
	Bike->SetupAttachment(Camera);
	Bike->SetUsingAbsoluteLocation(true);
	Bike->SetUsingAbsoluteRotation(true);
	Bike->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	Bike->SetMobility(EComponentMobility::Movable);

	// Create BikeScreen as a default subobject so UE5's cooker always packages UWidgetComponent's
	// Widget3DPassThrough_Opaque material into standalone builds.
	BikeScreen = CreateDefaultSubobject<UWidgetComponent>(TEXT("BikeScreen"));
	BikeScreen->SetupAttachment(Bike);
	BikeScreen->SetWidgetSpace(EWidgetSpace::World);
	BikeScreen->SetDrawSize(FVector2D(200.f, 280.f));
	BikeScreen->SetBlendMode(EWidgetBlendMode::Opaque);
	BikeScreen->SetTintColorAndOpacity(FLinearColor(2.4f, 2.4f, 2.4f, 1.f));
	BikeScreen->SetTwoSided(true);
	BikeScreen->SetTickMode(ETickMode::Enabled);
	BikeScreen->SetManuallyRedraw(false);
	BikeScreen->SetRedrawTime(0.1f);
	BikeScreen->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	BikeScreen->SetCastShadow(false);
	BikeScreen->SetVisibility(false);
	Bike->SetVisibility(false);
	// The bars sit under and ahead of the eyes, turning with the head.
	Cockpit = CreateDefaultSubobject<UStaticMeshComponent>(TEXT("Cockpit"));
	Cockpit->SetupAttachment(Camera);
	// Place() sets its transform each frame: the mesh's origin is the rider's eyes.
	Cockpit->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	Cockpit->SetCastShadow(false);
	Cockpit->SetMobility(EComponentMobility::Movable);
	Cockpit->SetVisibility(false);

	// The headlight under the out-front computer mount: on with the street lamps (UpdateHeadlight),
	// its brightness scaled to the scene's exposure to stay clearly visible on the road ahead.
	Headlight = CreateDefaultSubobject<USpotLightComponent>(TEXT("Headlight"));
	Headlight->SetupAttachment(Bike);
	Headlight->SetRelativeLocation(PartsOrigin + FVector(62.f, 0.f, 84.f));
	Headlight->SetRelativeRotation(FRotator(-4.2f, 0.f, 0.f));
	Headlight->SetMobility(EComponentMobility::Movable);
	Headlight->SetIntensityUnits(ELightUnits::Candelas);
	Headlight->SetIntensity(0.f);
	Headlight->SetLightColor(FLinearColor(1.0f, 0.94f, 0.84f));
	Headlight->SetInnerConeAngle(9.f);
	Headlight->SetOuterConeAngle(28.f);
	Headlight->SetAttenuationRadius(6000.f);
	Headlight->SetSourceRadius(5.f);
	Headlight->SetVolumetricScatteringIntensity(0.35f);
	Headlight->SetCastShadows(false);
	Headlight->SetVisibility(false);

	// Broad diffuse moon bounce for canyons and dense tree cover. The captured sky
	// alone leaves the road black where the direct moon is occluded (Vael at 33.7 km).
	NightFill = CreateDefaultSubobject<UPointLightComponent>(TEXT("NightFill"));
	NightFill->SetupAttachment(RootComponent);
	NightFill->SetRelativeLocation(FVector(-1400.f, 0.f, 4500.f));
	NightFill->SetMobility(EComponentMobility::Movable);
	NightFill->SetIntensityUnits(ELightUnits::Candelas);
	NightFill->SetIntensity(65000.f);
	NightFill->SetAttenuationRadius(12500.f);
	NightFill->SetLightColor(FLinearColor(0.44f, 0.61f, 1.f));
	NightFill->SetSpecularScale(0.f);
	NightFill->SetVolumetricScatteringIntensity(0.f);
	NightFill->SetCastShadows(false);
	NightFill->SetVisibility(false);

}

void ARidePawn::ResetChoice()
{
	ChosenRoute.Reset();
	ChosenStart = -1.f;
}

bool ARidePawn::DevMapsEnabled()
{
	static const bool bEnabled = FParse::Param(FCommandLine::Get(), TEXT("RideDevMaps"));
	return bEnabled;
}

bool ARidePawn::PreviewInnerSoundEnabled()
{
	static const bool bEnabled = []()
	{
		bool bValue = false;
		return GConfig && GConfig->GetBool(TEXT("Veloverse.Preview"), TEXT("bInnerSound"), bValue, GGameIni) && bValue;
	}();
	return bEnabled;
}

TArray<const Veloverse::FMapDef*> ARidePawn::AvailableMaps()
{
	const bool bDev = DevMapsEnabled();
	const bool bInner = PreviewInnerSoundEnabled();
	TArray<const Veloverse::FMapDef*> Out;
	for (const Veloverse::FMapDef* M : Veloverse::Maps::AvailableMaps(bDev, bInner))
	{
		if (M && M->Level && M->Level[0] && FPackageName::DoesPackageExist(UTF8_TO_TCHAR(M->Level)))
		{
			Out.Add(M);
		}
	}
	if (Out.IsEmpty())
	{
		Out.Add(&Veloverse::Maps::DefaultMap());
	}
	return Out;
}

void ARidePawn::BeginPlay()
{
	Super::BeginPlay();
	SetupRideVR();
	GActiveRidePawn = this;
	// Look up the active map definition by level package (including dev maps already loaded directly
	// so Inner Sound / Central Park always keep their own identity, menu map, audio and save id);
	// small unregistered test levels fall back to <Folder>/Ride/DA_RideTrack.DA_RideTrack.
	const FString LevelPackage = UWorld::RemovePIEPrefix(GetWorld()->GetOutermost()->GetName());
	const Veloverse::FMapDef* FoundMap = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*LevelPackage), true);
	MapDef = FoundMap ? FoundMap : &Veloverse::Maps::DefaultMap();
	const FString Folder = FPackageName::GetLongPackagePath(LevelPackage);
	const FString TrackPath = (FoundMap && FoundMap->TrackAsset && FoundMap->TrackAsset[0])
	                              ? FString(UTF8_TO_TCHAR(FoundMap->TrackAsset))
	                              : Folder + TEXT("/Ride/DA_RideTrack.DA_RideTrack");
	TrackAsset = TSoftObjectPtr<URideTrack>(FSoftObjectPath(TrackPath));
	Track = TrackAsset.LoadSynchronous();
	if (FoundMap && FoundMap->RoadGraphAsset && FoundMap->RoadGraphAsset[0])
	{
		const FString GraphPath = UTF8_TO_TCHAR(FoundMap->RoadGraphAsset);
		RoadGraphSource = GraphPath.Equals(TrackPath, ESearchCase::IgnoreCase)
		                      ? Track.Get()
		                      : LoadObject<URideTrack>(nullptr, *GraphPath);
	}
	else
	{
		RoadGraphSource = Track.Get();
	}
	if (!Track || Track->Length() <= 0.f)
	{
		UE_LOG(LogTemp, Error, TEXT("RIDE no track at %s: run scripts/ride_track.py"), *TrackAsset.ToString());
	}
	else
	{
		Routes.Add(Track);
		if (LevelPackage == TEXT("/Game/World/L_World") || LevelPackage == TEXT("/Game/World_v2/L_World_v2"))
			BuildVaelCave();
		bInnerSound = LevelPackage == TEXT("/Game/World_v2/L_World_v2");
		if (bInnerSound)
		{
			// NS sinter shelf and sightlines. The shared landscape grass map knows nothing
			// about this fault. Key the one local exclusion to this pawn until EndPlay.
			CaveGrassBoxes.Emplace(this);
			ALandscapeProxy::AddExclusionBox(CaveGrassBoxes.Last(),
			    FBox(FVector(-264100, -317300, 2500), FVector(-257700, -314200, 3200)));
			if (IConsoleVariable* Roughness = IConsoleManager::Get().FindConsoleVariable(ProbeRoughness))
			{
				ProbeRoughnessBefore = Roughness->GetFloat(); // L_World keeps its own look
				Roughness->Set(0.f, ECVF_SetByGameSetting);   // -dpcvars still win, for tests
			}
			if (IConsoleVariable* Bias = IConsoleManager::Get().FindConsoleVariable(ProbeBias))
			{
				ProbeBiasBefore = Bias->GetFloat();
				// DefaultEngine.ini sets it, so it takes the same priority; -dpcvars still win.
				Bias->Set(InnerProbeBias, ECVF_SetBySystemSettingsIni);
			}
			// All of the map's ground (11.7 km), or the far islands are bare rings of surf from the
			// summits. About 1.3 ms of 29 in town at Medium. -RideGroundRadius=METRES for benches.
			float GroundRadius = 12000.f;
			FParse::Value(FCommandLine::Get(), TEXT("RideGroundRadius="), GroundRadius);
			if (UWorldPartitionStreamingSourceComponent* Ground =
			        FindComponentByClass<UWorldPartitionStreamingSourceComponent>();
			    Ground && Ground->Shapes.Num() == 1 && GroundRadius > 0.f)
			{
				Ground->Shapes[0].Radius = GroundRadius * 100.f;
				UE_LOG(LogTemp, Display, TEXT("RIDE ground loads to %.0f m"), GroundRadius);
			}
		}
		for (const TSoftObjectPtr<URideTrack>& Other : Track->Routes)
		{
			if (URideTrack* Loaded = Other.LoadSynchronous(); Loaded && Loaded->Length() > 0.f)
			{
				if (Veloverse::Maps::IsRetiredRoute(CurrentMap(), TCHAR_TO_UTF8(*Loaded->Title)))
				{
					continue; // retired so the active built-in routes fit on the Routes page without scrolling
				}
				Routes.Add(Loaded);
			}
		}
		LevelRoutes = Routes.Num();
		LoadCustomRoutes();
		VeloverseWorkshop::InitFromCommandLine();
		if (IWorkshopProvider* Workshop = VeloverseWorkshop::Provider())
		{
			TWeakObjectPtr<ARidePawn> WeakSelf(this);
			Workshop->SetItemsChangedCallback(
			    [WeakSelf]
			    {
				    if (ARidePawn* Self = WeakSelf.Get())
				    {
					    Self->RequestSharedRoutesRefresh();
				    }
			    });
		}
		RefreshSharedRoutes();
		// The route chosen last, kept through "Back to the start", which reloads the level; else
		// -RideRoute=TITLE.
		FString Wanted = ChosenRoute;
		if (Wanted.IsEmpty())
		{
			FParse::Value(FCommandLine::Get(), TEXT("RideRoute="), Wanted);
		}
		// A reversed route is chosen by its own title plus " (Reverse)", as Reversed() names it.
		const FString ReverseTag = TEXT(" (Reverse)");
		const bool bWantReversed = Wanted.EndsWith(ReverseTag, ESearchCase::IgnoreCase);
		const FString WantedBase = bWantReversed ? Wanted.LeftChop(ReverseTag.Len()) : Wanted;
		for (int32 I = 0; I < Routes.Num(); ++I)
		{
			if (!WantedBase.IsEmpty() && Routes[I]->Title.Equals(WantedBase, ESearchCase::IgnoreCase))
			{
				ActiveRouteIndex = I;
				bRouteReversed = bWantReversed;
				ReversedTrack = bWantReversed ? Routes[I]->Reversed(this) : nullptr;
				Track = bWantReversed ? ReversedTrack.Get() : Routes[I].Get();
			}
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE route %s of %d: %.1f km"), *Track->Title, Routes.Num(),
		       Track->Length() / 100000.f);
		if (Track->RainShell)
		{
			Rain->SetStaticMesh(Track->RainShell);
		}
	}
	Bike->SetStaticMesh(MeshAt(BikeMesh));
	Cockpit->SetStaticMesh(MeshAt(CockpitMesh));
	// -RideRainShell keeps the rain shell, the default before the 3D drops, which are still in
	// progress (the user, 5 Dec: "The new rain is WIP").
	static const bool bRainShell = FParse::Param(FCommandLine::Get(), TEXT("RideRainShell"));
	UMaterialInterface* DropMat = bRainShell
		? nullptr
		: LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_RainDrop.M_RainDrop"));
	if (DropMat)
	{
		RainField.Init(RainParticles, DropMat);
		bUseRainParticles = true;
		Rain->SetVisibility(false);
		UE_LOG(LogTemp, Display, TEXT("RIDE 3D rain: active (M_RainDrop)"));
	}
	else
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE 3D rain: M_RainDrop not found, using legacy rain shell"));
	}
	// The profile first: the rider and the bike are made in the look it keeps (RiderShapes.h).
	ReadCommandLine();
	MakeBikeParts();
	MakeRider();
	bStarted = bStarted || VRCamera || Automated();
	if (!bStartGiven)
	{
		// The start chosen before "Back to the start", if this route has it, else the track's own.
		StartMetres = DefaultStart();
		for (const FStart& Each : Starts())
		{
			StartMetres = FMath::IsNearlyEqual(Each.Metres, ChosenStart) ? ChosenStart : StartMetres;
		}
	}
	Distance = StartMetres * 100.0;
	Segments.Reset();
	FindWeather();
	ApplyWeather();
	SetupPacer();
	SetupPrGhost();
	Place();
	PlaceRain(0.f);
}

FString ARidePawn::TrainerName() const { return Trainer ? Trainer->Name() : TEXT("None"); }

int32 ARidePawn::Zone(float Watts) const
{
	static constexpr float Tops[] = {0.55f, 0.75f, 0.90f, 1.05f, 1.20f, 1.50f};
	int32 Z = 0;
	while (Z < 6 && Watts >= Tops[Z] * Ftp)
	{
		++Z;
	}
	return Z;
}

FString ARidePawn::ChosenRoute;
float ARidePawn::ChosenStart = -1.f;

TArray<ARidePawn::FStart> ARidePawn::Starts() const
{
	return StartsFor(Track);
}

TArray<ARidePawn::FStart> ARidePawn::StartsFor(const URideTrack* On) const
{
	if (!On)
	{
		return {};
	}
	if (const TArray<FStart>* Known = StartsCache.Find(FObjectKey(On)))
	{
		return *Known;
	}
	if (StartsCache.Num() > 64)
	{
		StartsCache.Reset(); // reversed and branched tracks are made afresh each time
	}
	return StartsCache.Add(FObjectKey(On), WorkOutStarts(On));
}

TArray<ARidePawn::FStart> ARidePawn::WorkOutStarts(const URideTrack* On) const
{
	TArray<FStart> Out;
	if (!On)
	{
		return Out;
	}
	const float LenM = On->Length() / 100.f;
	auto ElevM = [On](float M) -> float { return On->Point(On->Wrap(M * 100.f), 0.f).Z / 100.f; };

	// Combine named road-graph junctions AND region transitions along the route so riders can
	// start at any named node or region entry, deduplicating entries within 220 m.
	struct FStartHit
	{
		FString Name;
		FString RawName;
		float Metres = 0.f;
		bool bRegion = false;
		bool bMerged = false;
	};
	TArray<FStartHit> Hits;
	const URideTrack* GraphTrack = RoadGraphTrack();
	const TArray<FRideNetNode>* NetNodes =
	    (GraphTrack && !GraphTrack->NetNodes.IsEmpty())
	        ? &GraphTrack->NetNodes
	        : (!On->NetNodes.IsEmpty() ? &On->NetNodes : nullptr);
	if (NetNodes && On->Centre.Num() > 1 && LenM > 50.f)
	{
		constexpr float NearSq = 6500.f * 6500.f; // 65 m in cm
		const int32 StepIdx = FMath::Max(1, FMath::RoundToInt32(1000.f / FMath::Max(On->Step, 1.f)));
		for (const FRideNetNode& Node : *NetNodes)
		{
			if (!Node.bNamed || Node.Name.IsEmpty())
			{
				continue;
			}
			bool bIn = false;
			float BestDistSq = NearSq;
			float BestM = 0.f;
			for (int32 I = 0; I < On->Centre.Num(); I += StepIdx)
			{
				const float DistSq = FVector::DistSquared2D(On->Centre[I], Node.Position);
				if (DistSq <= NearSq)
				{
					if (!bIn || DistSq < BestDistSq)
					{
						bIn = true;
						BestDistSq = DistSq;
						BestM = I * On->Step / 100.f;
					}
				}
				else if (bIn)
				{
					Hits.Add({Node.Name, Node.Name, BestM, false, false});
					bIn = false;
					BestDistSq = NearSq;
				}
			}
			if (bIn)
			{
				Hits.Add({Node.Name, Node.Name, BestM, false, false});
			}
		}
	}
	const TArray<FRideStretch>& Stretches = On->Stretches;
	for (int32 I = 0; I < Stretches.Num(); ++I)
	{
		const FRideStretch& Stretch = Stretches[I];
		if (Stretch.Name.IsEmpty() || (I > 0 && Stretch.Name == Stretches[I - 1].Name))
		{
			continue;
		}
		Hits.Add({Stretch.Name, Stretch.Name, Stretch.Metres, true, false});
	}
	if (!Hits.IsEmpty())
	{
		Hits.Sort([](const FStartHit& A, const FStartHit& B) {
			if (!FMath::IsNearlyEqual(A.Metres, B.Metres, 1.f))
			{
				return A.Metres < B.Metres;
			}
			return A.bRegion && !B.bRegion;
		});
		// Deduplicate close hits (< 220 m) and wrap-around start/end duplicates, merging a
		// coinciding node + region into "Node (Region)" at most once (never stacking).
		TArray<FStartHit> Clean;
		for (const FStartHit& H : Hits)
		{
			if (H.Metres > LenM - 150.f && !Clean.IsEmpty() && Clean[0].Metres < 150.f &&
			    (Clean[0].RawName == H.RawName || Clean[0].Name == H.Name))
			{
				continue;
			}
			if (!Clean.IsEmpty() && FMath::Abs(H.Metres - Clean.Last().Metres) < 220.f)
			{
				if (!Clean.Last().bMerged && H.bRegion != Clean.Last().bRegion)
				{
					const FString& NodeName = H.bRegion ? Clean.Last().RawName : H.RawName;
					const FString& RegName = H.bRegion ? H.RawName : Clean.Last().RawName;
					Clean.Last().Name = NodeName.Contains(RegName)
					                        ? NodeName
					                        : FString::Printf(TEXT("%s (%s)"), *NodeName, *RegName);
					Clean.Last().bRegion = true;
					Clean.Last().bMerged = true;
				}
				continue;
			}
			Clean.Add(H);
		}
		if (!Clean.IsEmpty())
		{
			if (Clean[0].Metres <= 120.f)
			{
				Clean[0].Metres = 0.f;
			}
			else
			{
				Clean.Insert({TEXT("Start"), TEXT("Start"), 0.f, false, false}, 0);
			}
			for (int32 I = 0; I < Clean.Num(); ++I)
			{
				float PickM = Clean[I].Metres;
				if (I > 0 && PickM > 150.f)
				{
					const float PrevM = Out.Last().Metres + 120.f;
					const float NextM = (I + 1 < Clean.Num()) ? Clean[I + 1].Metres - 150.f : LenM - 150.f;
					const float Lo = FMath::Max(PrevM, PickM - 150.f);
					const float Hi = FMath::Min(NextM, PickM + 150.f);
					if (Hi > Lo + 25.f)
					{
						float BestM = PickM, BestScore = TNumericLimits<float>::Max();
						for (float M = FMath::CeilToFloat(Lo / 25.f) * 25.f; M <= Hi; M += 25.f)
						{
							const float GNow = FMath::Abs((ElevM(M + 50.f) - ElevM(M)) / 50.f);
							const float Score = GNow * 200.f + FMath::Abs(M - PickM) * 0.02f;
							if (Score < BestScore)
							{
								BestScore = Score;
								BestM = M;
							}
						}
						PickM = BestM;
					}
				}
				Out.Add({Clean[I].Name, PickM});
			}
			return Out;
		}
	}

	if (Stretches.IsEmpty() || Stretches[0].Metres > 0.f)
	{
		Out.Add({TEXT("Start"), 0.f});
	}
	for (int32 I = 0; I < Stretches.Num(); ++I)
	{
		const FRideStretch& Stretch = Stretches[I];
		if (Stretch.Metres >= LenM)
		{
			continue;
		}
		float PickM = Stretch.Metres;
		// Place region/biome starts at an elevation-neutral spot with a ~250-300 m flat/easy
		// ride-in before the climb begins, rather than mid-climb or right at the base (1 Dec).
		if (I > 0 && Stretch.Metres > 100.f)
		{
			const float PrevM = Out.Num() > 0 ? Out.Last().Metres + 150.f : 100.f;
			const float NextM = (I + 1 < Stretches.Num()) ? Stretches[I + 1].Metres - 250.f : LenM - 250.f;
			const float Lo = FMath::Max(PrevM, Stretch.Metres - 650.f);
			const float Hi = FMath::Min(NextM, Stretch.Metres + 650.f);
			if (Hi > Lo + 50.f)
			{
				float BestM = Stretch.Metres;
				float BestScore = TNumericLimits<float>::Max();
				for (float M = FMath::CeilToFloat(Lo / 25.f) * 25.f; M <= Hi; M += 25.f)
				{
					const float Z0 = ElevM(M);
					const float GNow = (ElevM(M + 50.f) - Z0) / 50.f;
					// Check the full 250 m lead-in so the rider gets a genuine flat/easy spin-up
					// before hitting any steep gradient.
					float LeadMax = 0.f;
					float LeadSum = 0.f;
					for (int32 K = 0; K < 5; ++K)
					{
						const float Gk = (ElevM(M + (K + 1) * 50.f) - ElevM(M + K * 50.f)) / 50.f;
						LeadMax = FMath::Max(LeadMax, FMath::Abs(Gk));
						LeadSum += FMath::Abs(Gk);
					}
					const float LeadAvg = LeadSum / 5.f;
					const float AfterLead = ElevM(M + 700.f) - ElevM(M + 250.f);
					float Score = FMath::Abs(GNow) * 140.f + LeadAvg * 160.f;
					Score += FMath::Max(0.f, LeadMax - 0.022f) * 500.f;
					Score += FMath::Abs(M - Stretch.Metres) * 0.006f;
					// Prefer being ahead of an upcoming climb (starting after the 250 m lead-in)
					// rather than dropping downhill after a crest.
					if (AfterLead < -6.f)
					{
						Score += 6.f;
					}
					else if (AfterLead > 6.f && LeadMax <= 0.025f)
					{
						Score -= 3.5f;
					}
					if (Score < BestScore)
					{
						BestScore = Score;
						BestM = M;
					}
				}
				PickM = BestM;
			}
		}
		Out.Add({Stretch.Name, PickM});
	}
	return Out;
}

int32 ARidePawn::StartIndex() const
{
	return Starts().IndexOfByPredicate([this](const FStart& Each)
	                                   { return FMath::IsNearlyEqual(Each.Metres, StartMetres, 1.f); });
}

void ARidePawn::UseStart(int32 Index)
{
	const TArray<FStart> All = Starts();
	if (!All.IsValidIndex(Index))
	{
		return;
	}
	if (bStarted)
	{
		RiddenBefore = Ridden(); // the ride goes on from there
		if (!Automated())
		{
			bRouteLoadSettling = true;
			RouteLoadElapsed = 0.f;
			RouteLoadStable = 0.f;
			RouteLoadLastGrass = -1;
			RouteLoadTimer = RouteLoadDuration;
			RouteLoadTitle = Track ? Track->Title : FString(TEXT("Loading route"));
		}
	}
	StartMetres = All[Index].Metres;
	ChosenStart = StartMetres;
	Distance = StartMetres * 100.0;
	Segments.Reset(bStarted);
	ResetMotion();
	ApplyWeather();
	SetupPacer();
	Place();
	PlaceRain(0.f);
	// Defer grass.FlushCache until 4 rendered frames after the teleport so UE5's LastFrameCameras
	// points at the new island/route (flushing on the same frame builds grass at the old camera).
	GrassFlushCountdown = 4;
}

float ARidePawn::DefaultStart() const
{
	if (Track && !Track->StartAt.IsEmpty())
	{
		for (const FRideStretch& Stretch : Track->Stretches)
		{
			if (Stretch.Name.Equals(Track->StartAt, ESearchCase::IgnoreCase))
			{
				return Stretch.Metres;
			}
		}
	}
	return 0.f;
}

void ARidePawn::UseRoute(int32 Index, bool bReversed)
{
	if (!Routes.IsValidIndex(Index))
	{
		return;
	}
	if (Index == RouteIndex() && bReversed == bRouteReversed && Track != nullptr && !IsOffRoute())
	{
		return;
	}
	URideTrack* NextTrack = bReversed ? Routes[Index]->Reversed(this) : Routes[Index].Get();
	if (bStarted)
	{
		// Mid-ride: the ride goes on along the new route from its start, its segments and all.
		RiddenBefore = Ridden();
		RideFirstRoute = RideFirstRoute.IsEmpty() ? Track->Title : RideFirstRoute;
		RideRoutes = (RideRoutes.IsEmpty() ? Track->Title : RideRoutes) + TEXT(", then ") + NextTrack->Title;
		bChangedRoute = true;
	}
	ActiveRouteIndex = Index;
	bRouteReversed = bReversed;
	ReversedTrack = bReversed ? NextTrack : nullptr;
	BranchedTrack = nullptr;
	JunctionTurn.Clear();
	TurnHover = -1;
	TurnCooldownMetres = 0.0;
	RouteCompleteTimer = 0.f;
	RouteCompleteTitle.Reset();
	Track = NextTrack;
	ChosenRoute = Track->Title;
	if (!Automated())
	{
		bRouteLoadSettling = true;
		RouteLoadElapsed = 0.f;
		RouteLoadStable = 0.f;
		RouteLoadLastGrass = -1;
		RouteLoadTimer = RouteLoadDuration;
		RouteLoadTitle = Track->Title;
	}
	if (bStarted || !bStartGiven)
	{
		StartMetres = DefaultStart();
		ChosenStart = -1.f;
	}
	Distance = StartMetres * 100.0;
	if (bStarted)
	{
		Segments.Use(*Track, true, CurrentMapId());
	}
	else
	{
		Segments.Reset();
	}
	if (Track->RainShell)
	{
		Rain->SetStaticMesh(Track->RainShell);
	}
	ResetMotion();
	ApplyWeather();
	SetupPacer();
	Place();
	PlaceRain(0.f);
	// Defer grass.FlushCache until 4 rendered frames after the teleport so UE5's LastFrameCameras
	// points at the new island/route (flushing on the same frame builds grass at the old camera).
	GrassFlushCountdown = 4;
}

int64 ARidePawn::CountResidentGrass() const
{
	int64 Total = 0;
	const UWorld* W = GetWorld();
	if (!W)
	{
		return 0;
	}
	for (TObjectIterator<UInstancedStaticMeshComponent> It; It; ++It)
	{
		const UInstancedStaticMeshComponent* Comp = *It;
		if (!Comp || Comp->GetWorld() != W)
		{
			continue;
		}
		const AActor* CompOwner = Comp->GetOwner();
		if (CompOwner && CompOwner->GetClass() && CompOwner->GetClass()->GetName().Contains(TEXT("Landscape")))
		{
			Total += Comp->GetInstanceCount();
		}
	}
	return Total;
}

float ARidePawn::TrackLength() const { return Track ? Track->Length() : 0.f; }

void ARidePawn::ApplyGraphics()
{
	if (UGameUserSettings* V = UGameUserSettings::GetGameUserSettings())
	{
		if (Profile.GraphicsQuality >= 0)
		{
			V->SetOverallScalabilityLevel(FMath::Clamp(Profile.GraphicsQuality, 0, 3));
		}
		static constexpr float Scales[4] = {100.f, 75.f, 67.f, 50.f};
		V->SetResolutionScaleValueEx(Scales[FMath::Clamp(Profile.Upscaling, 0, 3)]);
		// Non-resolution only so reloading the level after a ride does not force
		// the window back into UGameUserSettings's saved FullscreenMode.
		V->ApplyNonResolutionSettings();
		// Flush stale grass cache tiles before new density/reach tiles allocate so switching
		// quality (e.g. High -> Epic) never double-allocates past UE5's 16M GPU-Scene cap.
		if (UWorld* W = GetWorld())
		{
			if (APlayerController* PC = W->GetFirstPlayerController())
			{
				PC->ConsoleCommand(TEXT("grass.FlushCache"));
			}
		}
	}
}

// Offers a preset while the first rides measure the frame rate, once the route has loaded. Stops
// when it settles, when Low can't hold it, when the rider keeps their preset, or when they set the
// graphics themselves (Settings clears bTuneGraphics; its "Graphics suggestions" sets it again).
void ARidePawn::TuneGraphics(float Dt)
{
	if (!(Profile.bTuneGraphics || bTuneTest))
	{
		GraphicsOffer = -1; // the rider set the graphics, or turned the suggestions off, in Settings
		bTunerIdle = true;
		return;
	}
	if (bTunerIdle)
	{
		Tuner.Restart(); // suggestions back on: measure afresh
		bTunerIdle = false;
	}
	if (bRouteLoadSettling || RouteLoadTimer > 0.f || GraphicsOffer >= 0)
	{
		return; // (an offer waits for its answer before the next measurement)
	}
	if (bTuneTest && Automated() && !bTuneSeeded)
	{
		// A test ride starts from its -RideQuality preset, read once: after the tuner sets an
		// upscaling, the engine reads the mix back as custom (-1).
		int32 Start = 3; // RidePlayerController's default for test rides
		FParse::Value(FCommandLine::Get(), TEXT("RideQuality="), Start);
		Profile.GraphicsQuality = FMath::Clamp(Start, 0, 3);
		bTuneSeeded = true;
	}
	const int32 Quality = Profile.GraphicsQuality;
	if (Quality < 0)
	{
		Profile.bTuneGraphics = bTuneTest = false; // custom detail: the rider's own
		return;
	}
	// Medium -> Low drops Lumen GI, so only suggest Low when slow frames fall below 20 fps.
	const double MinFps = (Quality == 1) ? Veloverse::FQualityTuner::LowFloor : Veloverse::FQualityTuner::Floor;
	const Veloverse::ETune Verdict = Tuner.Add(Dt, MinFps);
	if (Verdict == Veloverse::ETune::Hold)
	{
		return;
	}
	const int32 To = Verdict == Veloverse::ETune::Down ? Quality - 1
	                 : Verdict == Veloverse::ETune::Up  ? Quality + 1
	                                                    : Quality;
	UE_LOG(LogTemp, Display, TEXT("RIDE tune: slow frames %.1f fps on %s, %s"), Tuner.SlowFps, QualityName(Quality),
	       Verdict == Veloverse::ETune::Settled ? TEXT("settled")
	       : To < 0 || To > 3                   ? TEXT("no preset further, settled")
	                                            : *FString::Printf(TEXT("offering %s"), QualityName(To)));
	if (Verdict == Veloverse::ETune::Settled || To < 0 || To > 3)
	{
		Profile.bTuneGraphics = bTuneTest = false;
		SaveProfile();
		return;
	}
	GraphicsOffer = To;
	GraphicsOfferFps = static_cast<float>(Tuner.SlowFps);
	GraphicsOfferTimer = 15.f;
	if (Automated())
	{
		AnswerGraphicsOffer(true); // a -RideTune test ride takes every offer, to test the steps
	}
}

const TCHAR* ARidePawn::QualityName(int32 Quality)
{
	static const TCHAR* const Names[4] = {TEXT("Low"), TEXT("Medium"), TEXT("High"), TEXT("Epic")};
	return Names[FMath::Clamp(Quality, 0, 3)];
}

// The rider's answer to the graphics offer, from the HUD card's keys, the pause page or the phone.
// Keeping the preset ends the suggestions; Settings > Graphics turns them back on.
void ARidePawn::AnswerGraphicsOffer(bool bAccept)
{
	if (GraphicsOffer < 0)
	{
		return;
	}
	const int32 To = GraphicsOffer;
	GraphicsOffer = -1;
	GraphicsOfferTimer = 0.f;
	UE_LOG(LogTemp, Display, TEXT("RIDE tune: the rider %s %s"), bAccept ? TEXT("took") : TEXT("declined"), QualityName(To));
	if (!bAccept)
	{
		Profile.bTuneGraphics = bTuneTest = false;
		SaveProfile();
		GraphicsNote = FString::Printf(TEXT("Keeping %s. Graphics suggestions are off (Settings > Graphics)"),
		                               QualityName(Profile.GraphicsQuality));
		GraphicsNoteTimer = 5.5f;
		return;
	}
	Profile.GraphicsQuality = To;
	Profile.Upscaling = Veloverse::UpscalingFor(To);
	ApplyGraphics();
	UGameUserSettings* V = UGameUserSettings::GetGameUserSettings();
	if (V && !Automated())
	{
		V->SaveSettings(); // (a test ride's offers stay in memory, as its profile changes do)
	}
	UseGrassReach();
	SaveProfile();
	Tuner.Restart();
	GraphicsNote = FString::Printf(TEXT("Graphics set to %s"), QualityName(To));
	GraphicsNoteTimer = 4.f;
}

// Over the bars the rider's own arms, and the bottle, come nearer than the engine's 10 cm near plane,
// which would cut them open.
void ARidePawn::CalcCamera(float Dt, FMinimalViewInfo& Out)
{
	if (VRCamera)
	{
		VRCamera->GetCameraView(Dt, Out);
		Out.PostProcessSettings = Camera->PostProcessSettings;
		Out.PostProcessSettings.MotionBlurAmount = 0.f;
		Out.PostProcessSettings.bOverride_MotionBlurAmount = true;
		Out.PostProcessSettings.SceneFringeIntensity = 0.f;
		Out.PostProcessSettings.bOverride_VignetteIntensity = true;
		Out.PostProcessSettings.VignetteIntensity = VRVignetteIntensity();
		return;
	}
	Super::CalcCamera(Dt, Out);
	if (RiderArms && RiderArms->IsVisible())
	{
		Out.PerspectiveNearClipPlane = 3.f;
	}
}

void ARidePawn::Tick(float Dt)
{
	Super::Tick(Dt);
	if (GrassPriorityFrames > 0 && --GrassPriorityFrames == 0)
	{
		SetGrassPriority(0);
	}
	if (GrassWarmupFrames < 2)
	{
		++GrassWarmupFrames;
		if (GrassWarmupFrames == 2)
		{
			// Apply saved graphics quality & upscaling AFTER frame 1 has registered the camera in
			// LastFrameCameras so DefaultScalability.ini cannot restore grass.CullDistanceScale=1
			// on frame 0 and spawn 251M whole-world grass instances during LoadMap.
			if (!VRCamera && !Automated())
			{
				ApplyGraphics();
			}
			// Sync cached LandscapeComponent::NamedGrassTypes order with M_WorldGround so
			// primary turf layers (Grass, Dirt, Heath) build before 143-variety Forest floor.
			if (UWorld* W = GetWorld())
			{
				for (TActorIterator<ALandscapeProxy> It(W); It; ++It)
				{
					if (ALandscapeProxy* P = *It)
					{
						for (ULandscapeComponent* LC : P->LandscapeComponents)
						{
							if (LC)
							{
								LC->UpdateGrassTypes(true);
							}
						}
					}
				}
			}
			UseGrassReach();
		}
	}
	if (GrassFlushCountdown > 0 && !bPaused)
	{
		if (--GrassFlushCountdown == 0 && GEngine && GetWorld())
		{
			UseGrassReach();
			GEngine->Exec(GetWorld(), TEXT("grass.FlushCache"));
		}
	}
	TurnKitPreview(Dt);
	LightBikeScreen(Dt);
	if (bFrameLog)
	{
		LogFrame(Dt); // what the last frame drew, before this one moves anything
	}
	ReadKeys();
	if (!VRCamera)
	{
		PhoneRemote(Dt);
	}
	if (SweepPeriod > 0.f && bStarted)
	{
		LookYawTarget = 80.f * FMath::Sin(2.f * PI * float(Elapsed) / SweepPeriod);
	}
	static IConsoleVariable* ViewScale = IConsoleManager::Get().FindConsoleVariable(TEXT("r.ViewDistanceScale"));
	if (ViewScale && GrassViewScale != FMath::Max(ViewScale->GetFloat(), 0.1f))
	{
		UseGrassReach(); // the view distance changed on the graphics page
	}
	if (!Track || Track->Length() <= 0.f)
	{
		return;
	}
	if (bStarted && !bPaused && !bFinished)
	{
		Ride(Dt);
	}
	else if (Trainer)
	{
		// Paused or done: keep the link polled, but let the legs go: no ERG target, a flat road.
		// Riding again sets the workout's target afresh.
		Trainer->Tick(Dt);
		Reading = Trainer->Read();
		ReleaseTrainer();
	}
	if (VRCamera)
	{
		UpdateVRPanels(Dt);
	}
	Place();
	PlacePacer(Dt);
	LogPacer(Dt);
	LogRace(Dt);
	PlacePrGhost(Dt);
	PlaceRain(Dt);
	Automate(Dt);
	WeatherClock += Dt;
	if (WeatherClock > 0.2f)
	{
		WeatherClock = 0.f;
		ApplyWeather();
	}
}

void ARidePawn::ReleaseTrainer()
{
	if (!Trainer)
	{
		return;
	}
	if (Trainer->TargetPower())
	{
		Trainer->SetTargetPower(TOptional<double>());
	}
	Trainer->SetGrade(0.0);
}

void ARidePawn::EndPlay(const EEndPlayReason::Type Reason)
{
	for (const FWeakObjectPtr& Bay : CaveGrassBoxes)
		ALandscapeProxy::RemoveExclusionBox(Bay);
	CaveGrassBoxes.Reset();
	for (UObject* Key : InnerRoadGrassBoxes)
		ALandscapeProxy::RemoveExclusionBox(Key);
	InnerRoadGrassBoxes.Reset();
	if (ProbeRoughnessBefore)
	{
		IConsoleManager::Get().FindConsoleVariable(ProbeRoughness)->Set(*ProbeRoughnessBefore, ECVF_SetByGameSetting);
		ProbeRoughnessBefore.Reset();
	}
	if (ProbeBiasBefore)
	{
		IConsoleManager::Get().FindConsoleVariable(ProbeBias)->Set(*ProbeBiasBefore, ECVF_SetBySystemSettingsIni);
		ProbeBiasBefore.Reset();
	}
	if (GActiveRidePawn.Get() == this)
	{
		GActiveRidePawn.Reset();
	}
	if (GrassPriorityFrames > 0)
	{
		SetGrassPriority(0);
	}
	if (Audio)
	{
		Audio->Stop();
		Audio = nullptr;
	}
	if (WorldLife)
	{
		WorldLife->Shutdown();
		WorldLife = nullptr;
	}
	if (bStarted && !bRideSaved)
	{
		EndRide();
	}
	// Leaving: the trainer shouldn't hold a workout's watts or a climb after the game has gone.
	if (Trainer)
	{
		ReleaseTrainer();
		Trainer->Tick(0.f); // sends it, if the link isn't holding back (most trainers drop ERG on disconnect too)
	}
	Super::EndPlay(Reason);
}

FString ARidePawn::EndRide()
{
	bFinished = true;
	ReleaseTrainer();
	UE_LOG(LogTemp, Display, TEXT("RIDE trainer released: %s"), Trainer ? *Trainer->Name() : TEXT("none"));
	FlushSharedRoutesRefresh();
	if (bRideSaved)
	{
		return SavedRide;
	}
	bRideSaved = true;
	if (Audio)
	{
		Audio->PlayCue(ERideMusicCue::RideComplete);
	}
	if (!Automated() || FParse::Param(FCommandLine::Get(), TEXT("RideRecord")))
	{
		FRideProfile Used = Profile;
		Used.Ftp = Ftp;
		// What the ride earned first, so its file keeps it for the review.
		const Veloverse::FSummary S = Recorder.Summary(Ftp);
		int32 Prs = 0;
		TArray<FRideClimb> Climbs;
		for (const FSegmentResult& R : Segments.Results())
		{
			const bool bPr = R.Ranking.Pr(R.Effort.Seconds);
			Prs += bPr ? 1 : 0;
			Climbs.Add({R.Name, R.Effort.Seconds, R.Effort.AverageWatts, R.Ranking.Rank, R.Ranking.Of, bPr});
		}
		const Veloverse::FRideXp Earned = Veloverse::RideXp(S.Metres, S.Climbed, Segments.Results().Num(), Prs, Workout.Done());
		const FString Route = bChangedRoute ? RideRoutes : Track ? Track->Title : FString();
		const Veloverse::FMapDef& Map = CurrentMap();
		const FString FirstRoute = bChangedRoute ? RideFirstRoute : Route;
		const FString WorkoutName = Workout.Active() ? FString(UTF8_TO_TCHAR(Workout.Workout().Name.c_str())) : FString();
		SavedRide = Recorder.Save(Route, StartMetres, Used, Climbs, Earned.Total(), CurrentMapId(), Map.OriginLat,
		                          Map.OriginLon, FirstRoute, WorkoutName, RideTraining.Snapshot(Workout));
		Segments.Save(FDateTime::Now().ToIso8601());
		if (!SavedRide.IsEmpty())
		{
			if (!Automated())
			{
				FRideStrava::AutoUpload(SavedRide);
			}
			EarnedXp = Earned;
			XpBefore = Profile.Xp;
			Profile.Xp += EarnedXp.Total();
			Profile.Save();
			UE_LOG(LogTemp, Display, TEXT("RIDE xp +%d, now %lld (level %d)"), EarnedXp.Total(), Profile.Xp,
			       Veloverse::LevelFor(Profile.Xp).Level);
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE saved %s (%d samples)"),
		       SavedRide.IsEmpty() ? TEXT("nothing: too short") : *SavedRide, static_cast<int32>(Recorder.Samples().size()));
	}
	return SavedRide;
}

void ARidePawn::SetProfile(const FRideProfile& Changed)
{
	const bool bLookChanged = Changed.Body != Profile.Body || Changed.Bike != Profile.Bike;
	Profile = Changed;
	Profile.Save();
	Ftp = Profile.Ftp;
	Rider.MassKg = Profile.WeightKg + Profile.BikeKg;
	UseSettings();
	ApplyWeather();
	if (bLookChanged)
	{
		UseLook(true); // the rider and the bike change with the choice, live
	}
	ApplyKit();
}

bool ARidePawn::BareHands() const
{
	using namespace Veloverse::Kit;
	return (Profile.Kit[Gloves] >= 0 ? Profile.Kit[Gloves] : Part(Gloves).Default) == 0;
}

namespace RiderSlots
{
using namespace Veloverse::Kit;
// import_rider.py's slots: the skin and the kit share the body's masks (C1..C6: jersey, accent,
// shorts, socks, hair, skin), the helmet's and shoe's own first channel is the shell and the
// upper, and the brows (M_Hair) are flat. A part left at -1 keeps the instance's own colour.
struct FKitSlot
{
	const TCHAR* Instance;
	const TCHAR* Parameter;
	EPart Part;
};
const FKitSlot KitSlots[] = {
	{TEXT("MI_Rider_Skin"), TEXT("C1"), Jersey}, {TEXT("MI_Rider_Skin"), TEXT("C2"), Accent},
	{TEXT("MI_Rider_Skin"), TEXT("C3"), Shorts}, {TEXT("MI_Rider_Skin"), TEXT("C4"), Socks},
	{TEXT("MI_Rider_Skin"), TEXT("C5"), Hair},   {TEXT("MI_Rider_Skin"), TEXT("C6"), Skin},
	{TEXT("MI_Rider_Skin"), TEXT("C7"), Gloves},
	{TEXT("MI_Rider_Kit"), TEXT("C1"), Jersey},  {TEXT("MI_Rider_Kit"), TEXT("C2"), Accent},
	{TEXT("MI_Rider_Kit"), TEXT("C3"), Shorts},  {TEXT("MI_Rider_Kit"), TEXT("C4"), Socks},
	{TEXT("MI_Rider_Kit"), TEXT("C5"), Hair},    {TEXT("MI_Rider_Kit"), TEXT("C6"), Skin},
	{TEXT("MI_Rider_Kit"), TEXT("C7"), Gloves},
	{TEXT("MI_Rider_Helmet"), TEXT("C1"), Helmet}, {TEXT("MI_Rider_Shoe"), TEXT("C1"), Shoes},
	{TEXT("MI_Rider_Hair"), TEXT("Colour"), Hair},
};
} // namespace RiderSlots

int32 ARidePawn::KitWorn(int32 Which) const
{
	using namespace RiderSlots;
	if (Profile.Kit[Which] >= 0 || Which == Gloves)
	{
		return Profile.Kit[Which] >= 0 ? Profile.Kit[Which] : Part(Which).Default;
	}
	// Not picked: the swatch that is the body's own colour, if there is one. The two bodies came in
	// different kit.
	const USkeletalMesh* Mesh = RiderBody ? RiderBody->GetSkeletalMeshAsset() : nullptr;
	if (!Mesh)
	{
		return Part(Which).Default;
	}
	for (const FSkeletalMaterial& Own : Mesh->GetMaterials())
	{
		const FString Name = Own.MaterialInterface ? Own.MaterialInterface->GetName() : FString();
		for (const FKitSlot& S : KitSlots)
		{
			FLinearColor Colour;
			// The skin's instance carries the kit's channels too, for the cuffs alone.
			if (S.Part != Which || Name != S.Instance || (IsKitPart(Which) && Name == TEXT("MI_Rider_Skin")) ||
			    !Own.MaterialInterface->GetVectorParameterValue(FHashedMaterialParameterInfo(FName(S.Parameter)), Colour))
			{
				continue;
			}
			for (int32 I = 0; I < SwatchCount(Which); ++I)
			{
				const FLinearColor Off = SwatchColour(Which, I) - Colour;
				if (FMath::Abs(Off.R) + FMath::Abs(Off.G) + FMath::Abs(Off.B) < 0.012f)
				{
					return I;
				}
			}
			return -1;
		}
	}
	return Part(Which).Default;
}

void ARidePawn::ApplyKit()
{
	using namespace RiderSlots;
	// The glove's cuff is painted in the accent, so bare hands would keep an orange line round the
	// wrist; the skin slot's accent is that cuff alone. The mitts' knit and seams go with it (Bare).
	const auto Picked = [this](EPart P) { return Profile.Kit[P] >= 0 ? Profile.Kit[P] : Part(P).Default; };
	const bool bBare = BareHands();
	int32 Set = 0;
	for (USkeletalMeshComponent* C : {RiderBody.Get(), RiderArms.Get(), StudioRider.Get()})
	{
		const USkeletalMesh* Mesh = C ? C->GetSkeletalMeshAsset() : nullptr;
		if (!Mesh)
		{
			continue;
		}
		const TArray<FSkeletalMaterial>& Own = Mesh->GetMaterials();
		for (int32 I = 0; I < Own.Num(); ++I)
		{
			const FString Name = Own[I].MaterialInterface ? Own[I].MaterialInterface->GetName() : FString();
			UMaterialInstanceDynamic* Mid = nullptr;
			for (const FKitSlot& S : KitSlots)
			{
				if (Name != S.Instance)
				{
					continue;
				}
				// Back to the instance's own colour: a fresh dynamic instance starts from it.
				if (!Mid)
				{
					C->SetMaterial(I, Own[I].MaterialInterface);
					Mid = C->CreateAndSetMaterialInstanceDynamic(I);
					if (Mid && Name == TEXT("MI_Rider_Skin"))
					{
						Mid->SetScalarParameterValue(TEXT("Bare"), bBare ? 1.f : 0.f);
					}
				}
				const bool bCuff = bBare && S.Part == Accent && Name == TEXT("MI_Rider_Skin");
				if (Mid && (Profile.Kit[S.Part] >= 0 || S.Part == Gloves || bCuff))
				{
					const int32 PickIdx = Picked(S.Part);
					const FLinearColor Col = (bCuff || (S.Part == Gloves && PickIdx == 0))
					                             ? PickColour(Skin, Profile.Kit[Skin])
					                             : PickColour(S.Part, PickIdx);
					Mid->SetVectorParameterValue(S.Parameter, Col);
					++Set;
				}
			}
		}
	}
	if (StudioParts.Num() > 2 && StudioParts[2])
	{
		StudioParts[2]->SetVisibility(Profile.bBikeComputer);
	}
	UE_LOG(LogTemp, Verbose, TEXT("RIDE kit: %d colours set"), Set);
}

void ARidePawn::UseSettings()
{
	Veloverse::Units::bImperial = Profile.bImperial || FParse::Param(FCommandLine::Get(), TEXT("RideImperial"));
	bErg = Profile.bErg;
	// The automated rides and stills keep the lens and the grass they were framed with.
	if (Automated())
	{
		return;
	}
	BaseFov = Profile.Fov;
	if (RiderFov > 0.f)
	{
		RiderFov = BaseFov; // on the start screen's view: the rider's lens comes back with the ride
	}
	else
	{
		const ERideView CurrentView = bStarted && !bOnBackdrop ? View() : ERideView::Eyes;
		const float AppliedFov = CurrentView == ERideView::Steady ? BaseFov : FMath::Clamp(BaseFov + FovBoost, 30.f, 120.f);
		Camera->SetFieldOfView(AppliedFov);
	}
	if (GrassWarmupFrames < 2)
	{
		return; // hold frame-0 grass.CullDistanceScale=0.01 until camera registers in LastFrameCameras
	}
	UseGrassReach();
}

void ARidePawn::SetGrassPriority(int32 FramesToPrioritize)
{
	if (ULandscapeSubsystem* Landscape = GetWorld()->GetSubsystem<ULandscapeSubsystem>())
	{
		Landscape->PrioritizeGrassCreation(FramesToPrioritize > 0);
		GrassPriorityFrames = FramesToPrioritize;
	}
}

void ARidePawn::UseGrassReach()
{
	if (GrassWarmupFrames < 2)
	{
		return; // keep frame-0 grass.CullDistanceScale=0.01 until camera registers in LastFrameCameras
	}
	static IConsoleVariable* ViewScale = IConsoleManager::Get().FindConsoleVariable(TEXT("r.ViewDistanceScale"));
	static IConsoleVariable* Reach = IConsoleManager::Get().FindConsoleVariable(TEXT("grass.CullDistanceScale"));
	static IConsoleVariable* Build = IConsoleManager::Get().FindConsoleVariable(TEXT("grass.GuardBandMultiplier"));
	static IConsoleVariable* Discard = IConsoleManager::Get().FindConsoleVariable(TEXT("grass.GuardBandDiscardMultiplier"));
	static IConsoleVariable* MapBuild = IConsoleManager::Get().FindConsoleVariable(TEXT("grass.GrassMap.GuardBandMultiplier"));
	static IConsoleVariable* MapDiscard = IConsoleManager::Get().FindConsoleVariable(TEXT("grass.GrassMap.GuardBandDiscardMultiplier"));
	if (!ViewScale || !Reach || !Build || !Discard || !MapBuild || !MapDiscard)
	{
		return; // Never expand the cull radius without bounding the generation area.
	}
	GrassViewScale = FMath::Max(ViewScale->GetFloat(), 0.1f);
	const auto Plan = Veloverse::GrassReach(Profile.Grass, GrassViewScale);
	// Landscape uses raw Cull for both instance and weight-map streaming. Compensate
	// those bands before changing Cull, keeping the normal 15% build / 25% discard
	// margins outside the visible radius (and the maps farther out still).
	Build->Set(1.15f * Plan.GuardScale, ECVF_SetByCode);
	Discard->Set(1.25f * Plan.GuardScale, ECVF_SetByCode);
	MapBuild->Set(1.50f * Plan.GuardScale, ECVF_SetByCode);
	MapDiscard->Set(1.60f * Plan.GuardScale, ECVF_SetByCode);
	Reach->Set(Plan.Cull, ECVF_SetByCode);

	// Without priority UE accepts just one completed batch per proxy per frame.
	// Sort nearest first and drain the bounded worker queue while the route fills.
	SetGrassPriority(120);
	// One world-space hand-over for the staggered blade fade and ground canopy.
	if (UMaterialParameterCollection* Collection = LoadObject<UMaterialParameterCollection>(nullptr, GrassCollection))
	{
		if (UMaterialParameterCollectionInstance* Values = GetWorld()->GetParameterCollectionInstance(Collection))
		{
			Values->SetScalarParameterValue(TEXT("Reach"), Plan.Fade);
		}
	}
}

void ARidePawn::ReadCommandLine()
{
	const TCHAR* Line = FCommandLine::Get();
	const bool bUseLaunchStart = ChosenRoute.IsEmpty() && ChosenStart < 0.f;
	bStartGiven = bUseLaunchStart && FParse::Value(Line, TEXT("RideStart="), StartMetres);
	// For stills of the bike from aside: the look swung this far (degrees, + right). Past 45 it
	// stays put, as a free look held away does.
	if (float Yaw = 0.f; FParse::Value(Line, TEXT("RideLookYaw="), Yaw))
	{
		LookYaw = FMath::Clamp(Yaw, -110.f, 110.f);
		LookYawTarget = LookYaw;
	}
	// Hold a downward glance for close-ups of the cockpit, within the mouse-look limits.
	if (float Pitch = 0.f; FParse::Value(Line, TEXT("RideLookPitch="), Pitch))
	{
		LookPitch = FMath::Clamp(Pitch, -45.f, 35.f);
		LookPitchTarget = LookPitch;
	}
	// For stills of the arms over the bars: how far RiderArms tips back (degrees); below 0, no arms.
	if (FParse::Value(Line, TEXT("RideEffort="), PinnedEffort))
	{
		PinnedEffort = FMath::Clamp(PinnedEffort, 0.f, 2.f);
		RiderEffort = PinnedEffort;
	}
	if (FParse::Value(Line, TEXT("RideFreeLook="), SweepPeriod))
	{
		SetFreeLook(true);
	}
	bFrameLog = FParse::Param(Line, TEXT("RideFrameLog"));
	NextGrassSample = FParse::Param(Line, TEXT("RideGrassLog")) ? 0.f : -1.f;
	FParse::Value(Line, TEXT("RideFrameShots="), BurstAt);
	if (FParse::Value(Line, TEXT("RideArmsTilt="), ArmsTilt))
	{
		bArmsTiltGiven = true;
		UE_LOG(LogTemp, Display, TEXT("RIDE arms tilt %.0f"), ArmsTilt);
	}
	FString From;
	if (bUseLaunchStart && FParse::Value(Line, TEXT("RideFrom="), From))
	{
		for (const FStart& Each : Starts())
		{
			if (Each.Name.Equals(From, ESearchCase::IgnoreCase))
			{
				StartMetres = Each.Metres;
				bStartGiven = true;
				break;
			}
		}
		UE_CLOG(!bStartGiven, LogTemp, Warning, TEXT("RIDE no stretch %s to start from"), *From);
	}
	FParse::Value(Line, TEXT("RideProfileAt="), ProfileAt);
	FParse::Value(Line, TEXT("RideSwitchQuality="), SwitchQuality);
	if (FParse::Value(Line, TEXT("RideExec="), ExecCommands, false))
	{
		ExecAt = 30.f;
		FParse::Value(Line, TEXT("RideExecAt="), ExecAt);
	}
	Profile = FRideProfile::Load();
	// For test rides: the time of day (1 morning, 2 midday, 3 evening) without touching the profile.
	FParse::Value(Line, TEXT("RideTimeOfDay="), Profile.TimeOfDay);
	FParse::Value(Line, TEXT("RideWeather="), Profile.Weather);
	// For stills and tests: the HUD's size, and the power panel's four stats by their profile keys.
	FParse::Value(Line, TEXT("RideHudScale="), Profile.HudScale);
	FString PanelKeys;
	if (FParse::Value(Line, TEXT("RidePanel="), PanelKeys, false))
	{
		TArray<FString> Keys;
		PanelKeys.ParseIntoArray(Keys, TEXT(","));
		for (int32 I = 0; I < FMath::Min(Keys.Num(), Veloverse::PanelSlotCount); ++I)
		{
			if (const auto Stat = Veloverse::PanelStatFromKey(TCHAR_TO_UTF8(*Keys[I])))
			{
				Profile.Panel[I] = *Stat;
			}
		}
	}
	Profile.bPanelPower3s |= FParse::Param(Line, TEXT("RidePower3s"));
	// For stills and tests: pin the rider's body and bike without saving either to the profile.
	FParse::Value(Line, TEXT("RideBody="), ShotBody);
	FParse::Value(Line, TEXT("RideBike="), ShotBike);
	UseLook(false);
	bTuneTest = FParse::Param(Line, TEXT("RideTune"));
	Ftp = Profile.Ftp;
	Rider.MassKg = Profile.WeightKg + Profile.BikeKg;
	UseSettings();
	// The rider and its kit are made after this (MakeBikeParts and MakeRider follow): MakeRider
	// applies the kit itself, and UseLook above has already picked the body and bike.
	ApplyKit();
	FParse::Value(Line, TEXT("RideFtp="), Ftp);
	bSway = FParse::Param(Line, TEXT("RideSway"));
	// For captures: the motion level (0 Off, 1 Low, 2 Medium, 3 High) without touching the profile.
	int32 MotionLevel = 0;
	if (FParse::Value(Line, TEXT("RideMotion="), MotionLevel)) { Profile.SetMotionLevel(MotionLevel); }
	Ftp = FMath::Max(Ftp, 50.f);
	// A real trainer by default, in every build (the user, 4 Dec: "default real training"); test
	// rides (-RideWatts, -RideShots, ...) pedal the simulated one. -RideTrainer= picks either.
	FString Source = Automated() ? TrainerSources[0] : FString(TEXT("ble"));
	FParse::Value(Line, TEXT("RideTrainer="), Source);
	UseTrainer(TrainerSources.Contains(Source) ? Source : TrainerSources[0]);
	FString WorkoutName;
	if (FParse::Value(Line, TEXT("RideWorkout="), WorkoutName))
	{
		for (const Veloverse::FWorkout& W : WorkoutLibrary(Ftp))
		{
			if (FString(UTF8_TO_TCHAR(W.Name.c_str())).Contains(WorkoutName))
			{
				StartWorkout(W);
				break;
			}
		}
		if (!Workout.Active())
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE no workout matches %s"), *WorkoutName);
		}
		else
		{
			float SkipSec = 0.f;
			if (FParse::Value(Line, TEXT("RideWorkoutSkip="), SkipSec) && SkipSec > 0.f)
			{
				Workout.Tick(static_cast<double>(SkipSec));
			}
		}
	}
	float Watts = 0.f;
	if (FParse::Value(Line, TEXT("RideWatts="), Watts))
	{
		Legs.Watts = Watts;
	}
	// Stop pedalling after this many ride seconds, to test coasting to a stop.
	FParse::Value(Line, TEXT("RideStopAt="), RideStopAt);
	// -RideStand=FROM,TO: out of the saddle between these ride seconds, seated outside them.
	FString Stands;
	if (FParse::Value(Line, TEXT("RideStand="), Stands, false))
	{
		FString StandFrom, StandTo;
		if (Stands.Split(TEXT(","), &StandFrom, &StandTo))
		{
			RideStand = FVector2f(FCString::Atof(*StandFrom), FCString::Atof(*StandTo));
			UE_LOG(LogTemp, Display, TEXT("RIDE stands from %.1f to %.1f s"), RideStand.X, RideStand.Y);
		}
	}
	// -RideMoments=drink@12,shake-left@20,stop@22: starts these one-off movements (FMoments::Names) at
	// these ride seconds; stop breaks off the one there is, as a sprint would.
	FString Cues;
	if (FParse::Value(Line, TEXT("RideMoments="), Cues, false))
	{
		using FMoments = Veloverse::Rider::FMoments;
		TArray<FString> Parts;
		Cues.ParseIntoArray(Parts, TEXT(","));
		for (const FString& Part : Parts)
		{
			FString Name, At;
			FMomentCue Cue;
			if (Part.Split(TEXT("@"), &Name, &At))
			{
				Cue.At = FCString::Atof(*At);
				Cue.bLeft = Name.RemoveFromEnd(TEXT("-left"));
				Cue.Ask = Name == TEXT("stop") ? -1 : 0;
				for (int32 Kind = FMoments::None + 1; Kind < FMoments::KindCount; ++Kind)
				{
					Cue.Ask = Name == ANSI_TO_TCHAR(FMoments::Names[Kind]) ? 1 + Kind : Cue.Ask;
				}
			}
			if (Cue.Ask == 0)
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE -RideMoments: no movement in \"%s\""), *Part);
				continue;
			}
			MomentCues.Add(Cue);
		}
		MomentCues.StableSort([](const FMomentCue& A, const FMomentCue& B) { return A.At < B.At; });
	}
	FString Shots;
	if (FParse::Value(Line, TEXT("RideShots="), Shots, false))
	{
		TArray<FString> Parts;
		Shots.ParseIntoArray(Parts, TEXT(","));
		for (const FString& Part : Parts)
		{
			ShotTimes.Add(FCString::Atof(*Part));
		}
		ShotTimes.Sort();
	}
	FParse::Value(Line, TEXT("RideView="), ShotView);
	if (!FParse::Value(Line, TEXT("RideShotDir="), ShotDir))
	{
		ShotDir = FPaths::ProjectSavedDir() / TEXT("Ride");
	}
	if (FParse::Value(Line, TEXT("RideClip="), ClipDir))
	{
		FParse::Value(Line, TEXT("RideClipStart="), ClipStart);
		FParse::Value(Line, TEXT("RideClipFrames="), ClipFrames);
		FParse::Value(Line, TEXT("RideClipMenu="), ClipMenu);
		int32 HudFlag = 1;
		if (FParse::Value(Line, TEXT("RideClipHud="), HudFlag))
		{
			bClipHud = (HudFlag != 0);
			Profile.bHud = bClipHud;
		}
		if (!ClipMenu.IsEmpty())
		{
			bClipHud = true;
		}
		FString DroneSpec;
		if (FParse::Value(Line, TEXT("RideDrone="), DroneSpec, false))
		{
			TArray<FString> V;
			DroneSpec.ParseIntoArray(V, TEXT(","));
			if (V.Num() == 12)
			{
				bDrone = true;
				FParse::Value(Line, TEXT("RideDroneDelay="), DroneDelay);
				DroneEye0 = FVector(FCString::Atof(*V[0]), FCString::Atof(*V[1]), FCString::Atof(*V[2])) * 100.f;
				DroneTgt0 = FVector(FCString::Atof(*V[3]), FCString::Atof(*V[4]), FCString::Atof(*V[5])) * 100.f;
				DroneEye1 = FVector(FCString::Atof(*V[6]), FCString::Atof(*V[7]), FCString::Atof(*V[8])) * 100.f;
				DroneTgt1 = FVector(FCString::Atof(*V[9]), FCString::Atof(*V[10]), FCString::Atof(*V[11])) * 100.f;
			}
		}
		FString CineSpec;
		if (FParse::Value(Line, TEXT("RideCine="), CineSpec, false))
		{
			TArray<FString> V;
			CineSpec.ParseIntoArray(V, TEXT(","));
			if (V.Num() >= 5)
			{
				CineMode = V[0].Equals(TEXT("flyby"), ESearchCase::IgnoreCase) ? 2 : 1;
				CineOffset = FVector(FCString::Atof(*V[1]), FCString::Atof(*V[2]), FCString::Atof(*V[3])) * 100.f;
				CineLookZ = FCString::Atof(*V[4]) * 100.f;
				CineFov = V.Num() >= 6 ? FCString::Atof(*V[5]) : 0.f;
			}
		}
	}
	WarnIdleFlags();
}

void ARidePawn::WarnIdleFlags() const
{
	const TCHAR* Line = FCommandLine::Get();
	// Flags that do nothing without another (a trailing = takes a value). scripts/ride_test.sh
	// refuses the same pairs; scripts/test_ride_flags.py keeps the lists alike.
	static const TCHAR* const Needs[][2] = {
		{TEXT("RideMoments="), TEXT("RideSway")},
		{TEXT("RideStand="), TEXT("RideSway")},
		{TEXT("RideClipStart="), TEXT("RideClip=")},
		{TEXT("RideClipFrames="), TEXT("RideClip=")},
		{TEXT("RideClipHud="), TEXT("RideClip=")},
		{TEXT("RideClipMenu="), TEXT("RideClip=")},
		{TEXT("RideCine="), TEXT("RideClip=")},
		{TEXT("RideDrone="), TEXT("RideClip=")},
		{TEXT("RideDroneDelay="), TEXT("RideDrone=")},
		{TEXT("RideExecAt="), TEXT("RideExec=")},
		{TEXT("RideWorkoutSkip="), TEXT("RideWorkout=")},
		{TEXT("RideTourRide="), TEXT("RideTour=")},
		{TEXT("RideTourRoute="), TEXT("RideTour=")},
		{TEXT("RideTourSettle="), TEXT("RideTour=")},
		{TEXT("RideTourKit"), TEXT("RideTour=")},
		{TEXT("RideTourGoal"), TEXT("RideTour=")},
		{TEXT("RideTourDelete"), TEXT("RideTour=")},
		{TEXT("RideTourReview"), TEXT("RideTour=")},
		{TEXT("RideTourCredits"), TEXT("RideTour=")},
		{TEXT("RideTourShared"), TEXT("RideTour=")},
		{TEXT("RideTourRoutesOnly"), TEXT("RideTour=")},
		{TEXT("RideTourEveryRoute"), TEXT("RideTour=")},
		{TEXT("RideTourShareCheck"), TEXT("RideTour=")},
		{TEXT("RideTourWorkshopOffSteam"), TEXT("RideTour=")},
		{TEXT("RideTourPause"), TEXT("RideTour=")},
		{TEXT("RideTourRace"), TEXT("RideTour=")},
		{TEXT("RideFakeWorkshopDelay="), TEXT("RideFakeWorkshop=")},
		{TEXT("RideRaceSeed="), TEXT("RideRace=")},
		{TEXT("RideRaceWkg="), TEXT("RideRace=")},
	};
	const auto Given = [Line](const TCHAR* Flag)
	{
		FString Value;
		return FCString::Strchr(Flag, TEXT('=')) ? FParse::Value(Line, Flag, Value, false) : FParse::Param(Line, Flag);
	};
	for (const auto& Pair : Needs)
	{
		const bool bSwayNeeded = FCString::Strcmp(Pair[1], TEXT("RideSway")) == 0;
		// On screen the body moves without -RideSway.
		if (Given(Pair[0]) && !Given(Pair[1]) && (!bSwayNeeded || Automated()))
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE -%s does nothing without -%s%s"),
			       *FString(Pair[0]).Replace(TEXT("="), TEXT("")), *FString(Pair[1]).Replace(TEXT("="), TEXT("")),
			       bSwayNeeded ? TEXT(" (body motion is off in unattended rides)") : TEXT(""));
		}
	}
	UE_CLOG((Given(TEXT("RideMoments=")) || Given(TEXT("RideStand="))) && Profile.MotionLevel() == 0, LogTemp, Warning,
	        TEXT("RIDE -RideMoments and -RideStand do nothing with Motion off: add -RideMotion=2"));
}

TOptional<double> ARidePawn::WorkoutTarget() const
{
	const std::optional<double> T = Workout.Target(Ftp, WorkoutBias);
	return T ? TOptional<double>(FMath::RoundToDouble(*T)) : TOptional<double>();
}

void ARidePawn::StartWorkout(const Veloverse::FWorkout& Chosen)
{
	RideTraining.ArchiveWorkout(Workout, bStarted);
	RideTraining.SelectPlanSession(std::nullopt, bStarted);
	Workout = Veloverse::FWorkoutPlayer(Chosen);
	WorkoutBias = 0.f;
	bWorkoutDoneShown = false;
	SetupPacer(); // disable RoboPacers during structured workouts
	UE_LOG(LogTemp, Display, TEXT("RIDE workout %hs: %d steps, %.0f min"), Chosen.Name.c_str(),
	       static_cast<int32>(Chosen.Steps.size()), Chosen.Seconds() / 60.0);
}

void ARidePawn::StartPlanWorkout(const Veloverse::FWorkout& Chosen, const FString& PlanId, int32 SessionIndex)
{
	StartWorkout(Chosen);
	if (Profile.ActivePlanId != PlanId)
	{
		return;
	}
	const auto Plans = Veloverse::BuiltInPlans();
	if (const auto* Plan = Veloverse::FindPlan(Plans, TCHAR_TO_UTF8(*PlanId)))
	{
		// Give a legacy enrollment its identity on its first explicit plan ride,
		// leaving the old completion mask alone. No historical ride is linked.
		const bool bNeedsId = Profile.ActivePlanEnrollment.IsEmpty();
		const FString Id = bNeedsId ? FGuid::NewGuid().ToString(EGuidFormats::Digits).ToLower()
		                            : Profile.ActivePlanEnrollment;
		auto Link = Veloverse::MakePlanRide(*Plan, TCHAR_TO_UTF8(*Id), SessionIndex, Chosen.Name);
		if (Link && bNeedsId)
		{
			Profile.ActivePlanEnrollment = Id;
			Profile.Save();
		}
		RideTraining.SelectPlanSession(std::move(Link), bStarted);
	}
}

void ARidePawn::EndWorkout()
{
	RideTraining.ArchiveWorkout(Workout, bStarted);
	RideTraining.SelectPlanSession(std::nullopt, bStarted);
	Workout = Veloverse::FWorkoutPlayer();
	WorkoutBias = 0.f;
	bWorkoutDoneShown = false;
	if (Trainer)
	{
		Trainer->SetTargetPower(TOptional<double>());
	}
	SetupPacer(false);
}

void ARidePawn::FinishRampTestEarly()
{
	if (!Workout.Active() || Workout.Done())
	{
		return;
	}
	Workout.FinishEarly();
	bWorkoutDoneShown = true;
	if (Audio)
	{
		Audio->PlayCue(ERideMusicCue::WorkoutDone);
	}
	CompletePlanWorkout();
	ReleaseTrainer();
	if (ARidePlayerController* Pc = Cast<ARidePlayerController>(GetController()))
	{
		Pc->ShowWorkoutDone();
	}
}

void ARidePawn::CompletePlanWorkout()
{
	if (const auto& WorkoutPlanSession = RideTraining.CurrentPlanSession())
	{
		// Complete precisely the launched session, not another occurrence of the
		// same workout, and never credit a different enrollment after a restart.
		const int32 Index = WorkoutPlanSession->Session - 1;
		if (WorkoutPlanSession->MatchesEnrollment(TCHAR_TO_UTF8(*Profile.ActivePlanId),
		                                          TCHAR_TO_UTF8(*Profile.ActivePlanEnrollment)) &&
		    !Profile.IsPlanSessionDone(Index))
		{
			Profile.SetPlanSessionDone(Index, true);
			Profile.Save();
		}
		return;
	}
	// Preserve the existing checklist behavior for standalone workouts. It is
	// not launch provenance, so it does not add a link to the saved ride.
	if (!Profile.ActivePlanId.IsEmpty())
	{
		const std::vector<Veloverse::FTrainingPlan> Plans = Veloverse::BuiltInPlans();
		if (const Veloverse::FTrainingPlan* Pl =
		        Veloverse::FindPlan(Plans, TCHAR_TO_UTF8(*Profile.ActivePlanId)))
		{
			for (int32 Idx = 0; Idx < static_cast<int32>(Pl->Sessions.size()); ++Idx)
			{
				if (!Profile.IsPlanSessionDone(Idx) && Pl->Sessions[Idx].Workout == Workout.Workout().Name)
				{
					Profile.SetPlanSessionDone(Idx, true);
					Profile.Save();
					break;
				}
			}
		}
	}
}

FString ARidePawn::CustomRoutesFile() { return FRideProfile::Folder() / TEXT("CustomRoutes.json"); }

const Veloverse::FRoadNetwork& ARidePawn::RoadNetwork()
{
	if (!Net)
	{
		const URideTrack* GraphTrack = RoadGraphTrack();
		Net = GraphTrack ? GraphTrack->Network() : Veloverse::FRoadNetwork();
		UE_LOG(LogTemp, Display, TEXT("RIDE road network: %d junctions, %d roads, %d turns"),
		       static_cast<int32>(Net->Nodes.size()), static_cast<int32>(Net->Roads.size()),
		       static_cast<int32>(Net->Turns.size()));
	}
	return *Net;
}

std::optional<Veloverse::FRouteLine> ARidePawn::PlanRoute(const TArray<FString>& Stops, bool bLoop, int32* Stuck)
{
	std::vector<std::string> Ids;
	for (const FString& S : Stops)
	{
		Ids.push_back(TCHAR_TO_UTF8(*S));
	}
	const Veloverse::FRoadNetwork& Roads = RoadNetwork();
	size_t At = 0;
	const std::optional<Veloverse::FRoutePlan> Plan = Roads.Plan(Ids, bLoop, &At);
	if (!Plan)
	{
		if (Stuck)
		{
			// Plan counts repeated stops once; map its index back onto Stops.
			int32 Distinct = -1, Index = 0;
			for (int32 I = 0; I < Stops.Num(); ++I)
			{
				Distinct += (I == 0 || Stops[I] != Stops[I - 1]) ? 1 : 0;
				if (Distinct == static_cast<int32>(At))
				{
					Index = I;
					break;
				}
				Index = I;
			}
			*Stuck = Index;
		}
		return std::nullopt;
	}
	return Roads.Line(*Plan);
}

FString ARidePawn::StopsBlurb(const TArray<FString>& Stops, bool bLoop)
{
	TArray<FString> Names;
	for (const FString& S : Stops)
	{
		const Veloverse::FNetNode* N = RoadNetwork().Node(TCHAR_TO_UTF8(*S));
		const FString Name = N ? FString(UTF8_TO_TCHAR(N->Name.c_str())) : S;
		if (Names.IsEmpty() || Names.Last() != Name)
		{
			Names.Add(Name);
		}
	}
	if (Names.Num() > 1 && bLoop && Names.Last() == Names[0])
	{
		Names.Pop();
	}
	FString Line;
	for (int32 I = 0; I < Names.Num(); ++I)
	{
		Line += (I == 0 ? TEXT("") : I == Names.Num() - 1 ? TEXT(" and ") : TEXT(", ")) + Names[I];
	}
	return Line + (bLoop ? TEXT(", back to the start.") : TEXT(", one way."));
}

int32 ARidePawn::CustomRouteIndexFor(int32 Index) const
{
	if (!Routes.IsValidIndex(Index))
	{
		return INDEX_NONE;
	}
	const URideTrack* Target = Routes[Index].Get();
	for (int32 I = 0; I < CustomRoutes.Num(); ++I)
	{
		if (CustomRoutes[I].Track.Get() == Target)
		{
			return I;
		}
	}
	return INDEX_NONE;
}

int32 ARidePawn::SharedRouteIndexFor(int32 Index) const
{
	if (!Routes.IsValidIndex(Index))
	{
		return INDEX_NONE;
	}
	const URideTrack* Target = Routes[Index].Get();
	for (int32 I = 0; I < SharedRoutes.Num(); ++I)
	{
		if (SharedRoutes[I].Track.Get() == Target)
		{
			return I;
		}
	}
	return INDEX_NONE;
}

bool ARidePawn::IsCustomRoute(int32 Index) const { return CustomRouteIndexFor(Index) != INDEX_NONE; }

bool ARidePawn::IsSharedRoute(int32 Index) const { return SharedRouteIndexFor(Index) != INDEX_NONE; }

int32 ARidePawn::CustomRouteIndexForLocalId(uint64 LocalId) const
{
	if (LocalId == 0)
	{
		return INDEX_NONE;
	}
	for (int32 I = 0; I < CustomRoutes.Num(); ++I)
	{
		if (CustomRoutes[I].LocalId == LocalId)
		{
			return I;
		}
	}
	return INDEX_NONE;
}

bool ARidePawn::IsRouteBeingRidden(const URideTrack* Target) const
{
	if (!Target || !bStarted || bFinished)
	{
		return false;
	}
	if (Track.Get() == Target)
	{
		return true;
	}
	return Routes.IsValidIndex(ActiveRouteIndex) && Routes[ActiveRouteIndex].Get() == Target;
}

bool ARidePawn::IsPublishingCustomRoute(uint64 LocalId) const
{
	const FShareState* State = ShareStates.Find(LocalId);
	return State && State->bBusy;
}

bool ARidePawn::StartSharePublish(uint64 LocalId, const FString& Title, const TArray<uint8>& PreviewPng,
                                  TFunction<void(uint64)> OnStateChanged)
{
	IWorkshopProvider* Workshop = VeloverseWorkshop::Provider();
	const int32 CustomIndex = CustomRouteIndexForLocalId(LocalId);
	if (!Workshop || CustomIndex == INDEX_NONE)
	{
		return false;
	}
	if (!Workshop->IsAvailable())
	{
		const FString Msg = Workshop->UnavailableMessage().IsEmpty()
		                        ? FString(VeloverseWorkshop::StartFromSteamMessage)
		                        : Workshop->UnavailableMessage();
		ShareStates.Add(LocalId, {false, true, false, Msg});
		if (OnStateChanged)
		{
			OnStateChanged(LocalId);
		}
		return false;
	}
	if (IsPublishingCustomRoute(LocalId))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE share refused: route %llu is already publishing"),
		       static_cast<unsigned long long>(LocalId));
		return false;
	}
	const std::string CleanUtf8 = Veloverse::SharedRoute::CleanName(TCHAR_TO_UTF8(*Title));
	if (CleanUtf8.empty())
	{
		ShareStates.Add(LocalId, {false, true, false, TEXT("Enter a name for this route.")});
		if (OnStateChanged)
		{
			OnStateChanged(LocalId);
		}
		return false;
	}
	const FCustomRoute& Cr = CustomRoutes[CustomIndex];
	Veloverse::SharedRoute::FFile File;
	const FString MapId = Cr.MapId.IsEmpty() ? CurrentMapId() : Cr.MapId;
	File.Map = TCHAR_TO_UTF8(*MapId);
	File.Roads = Veloverse::SharedRoute::RoadsVersion;
	File.bLoop = Cr.bLoop;
	for (const FString& S : Cr.Stops)
	{
		File.Stops.push_back(TCHAR_TO_UTF8(*S));
	}
	if (Veloverse::SharedRoute::Write(File).empty())
	{
		ShareStates.Add(LocalId, {false, true, false, TEXT("This route can't be shared right now.")});
		if (OnStateChanged)
		{
			OnStateChanged(LocalId);
		}
		return false;
	}
	FWorkshopPublishRequest Request;
	Request.ExistingId = Cr.WorkshopId;
	Request.Title = UTF8_TO_TCHAR(CleanUtf8.c_str());
	Request.File = MoveTemp(File);
	Request.PreviewPng = PreviewPng;
	const bool bWasUpdate = !Request.ExistingId.IsEmpty();
	const uint64 PublishId = GNextPublishSeq++;
	const Veloverse::WorkshopRules::FRouteKey RouteKey = MakeRouteKey(MapId, Cr.Title, Cr.Stops, Cr.bLoop);
	GPendingShares.Add({PublishId, this, LocalId, RouteKey, false});
	ShareStates.Add(LocalId, {true, false, false, bWasUpdate ? TEXT("Updating route...") : TEXT("Sharing route...")});
	if (OnStateChanged)
	{
		OnStateChanged(LocalId);
	}
	TWeakObjectPtr<ARidePawn> WeakPawn(this);
	Workshop->Publish(
	    Request,
	    [WeakPawn, PublishId, LocalId, bWasUpdate, OnStateChanged](const FWorkshopPublishResult& Result)
	    {
		    bool bDeletedBeforeReload = false;
		    Veloverse::WorkshopRules::FRouteKey SavedKey;
		    const int32 RecIdx = GPendingShares.IndexOfByPredicate(
		        [PublishId](const FPendingShareRecord& Rec) { return Rec.PublishId == PublishId; });
		    if (RecIdx != INDEX_NONE)
		    {
			    bDeletedBeforeReload = GPendingShares[RecIdx].bDeletedBeforeReload;
			    SavedKey = GPendingShares[RecIdx].Key;
			    GPendingShares.RemoveAt(RecIdx);
		    }
		    ARidePawn* Self = WeakPawn.Get();
		    ARidePawn* LivePawn = Self ? Self : GActiveRidePawn.Get();
		    const bool bRiding = LivePawn && LivePawn->bStarted && !LivePawn->bFinished;
		    const bool bClearId = Result.bClearItemId;
		    const bool bPersistId =
		        Veloverse::WorkshopRules::ShouldPersistItemId(bClearId, TCHAR_TO_UTF8(*Result.ItemId));

		    if (Self)
		    {
			    const int32 FoundIdx = Self->CustomRouteIndexForLocalId(LocalId);
			    if (FoundIdx != INDEX_NONE)
			    {
				    if (bClearId)
				    {
					    Self->CustomRoutes[FoundIdx].WorkshopId.Reset();
					    Self->WriteCustomRoutes();
				    }
				    else if (bPersistId)
				    {
					    Self->CustomRoutes[FoundIdx].WorkshopId = Result.ItemId;
					    Self->WriteCustomRoutes();
				    }
				    if (Result.bNeedsLegalAgreement)
				    {
					    const FString Msg = bRiding ? UTF8_TO_TCHAR(Veloverse::WorkshopRules::LegalAfterRideMessage)
					                                : UTF8_TO_TCHAR(Veloverse::WorkshopRules::LegalAgreementMessage);
					    Self->ShareStates.Add(LocalId, {false, true, false, Msg});
				    }
				    else if (Result.bOk)
				    {
					    const FString Msg =
					        bRiding
					            ? UTF8_TO_TCHAR(bWasUpdate ? Veloverse::WorkshopRules::UpdatedAfterRideMessage
					                                       : Veloverse::WorkshopRules::SharedAfterRideMessage)
					            : FString(bWasUpdate ? TEXT("Updated.") : TEXT("Shared to the Workshop."));
					    Self->ShareStates.Add(LocalId, {false, true, true, Msg});
					    UE_LOG(LogTemp, Display, TEXT("RIDE share finished for local_id=%llu -> route '%s' (idx %d)"),
					           static_cast<unsigned long long>(LocalId), *Self->CustomRoutes[FoundIdx].Title, FoundIdx);
				    }
				    else
				    {
					    const FString Err =
					        Result.Error.IsEmpty() ? FString(TEXT("Could not share this route.")) : Result.Error;
					    Self->ShareStates.Add(LocalId, {false, true, false, Err});
				    }
			    }
			    else
			    {
				    Self->ShareStates.Remove(LocalId);
				    UE_LOG(LogTemp, Warning,
				           TEXT("RIDE share finished for deleted local_id=%llu; not assigning item to any other route"),
				           static_cast<unsigned long long>(LocalId));
			    }
			    if (Result.bOk)
			    {
				    Self->RequestSharedRoutesRefresh();
			    }
		    }
		    else if (!bDeletedBeforeReload && (bClearId || bPersistId))
		    {
			    const FString NewId = bClearId ? FString() : Result.ItemId;
			    bool bSavedInMemory = false;
			    if (LivePawn)
			    {
				    for (FCustomRoute& CrEntry : LivePawn->CustomRoutes)
				    {
					    const FString EntryMap = CrEntry.MapId.IsEmpty() ? LivePawn->CurrentMapId() : CrEntry.MapId;
					    if (Veloverse::WorkshopRules::MatchesRouteKey(
					            MakeRouteKey(EntryMap, CrEntry.Title, CrEntry.Stops, CrEntry.bLoop), SavedKey))
					    {
						    CrEntry.WorkshopId = NewId;
						    LivePawn->WriteCustomRoutes();
						    bSavedInMemory = true;
						    UE_LOG(LogTemp, Display,
						           TEXT("RIDE share finished after reload: %s workshop_id=%s on '%s'"),
						           bClearId ? TEXT("cleared") : TEXT("saved"), *NewId, *CrEntry.Title);
						    break;
					    }
				    }
			    }
			    if (!bSavedInMemory)
			    {
				    const bool bPatched = PatchCustomRouteWorkshopIdOnDisk(SavedKey, NewId);
				    UE_LOG(LogTemp, Display,
				           TEXT("RIDE share finished after reload: patched disk workshop_id=%s (clear=%d ok=%d)"),
				           *NewId, bClearId ? 1 : 0, bPatched ? 1 : 0);
			    }
			    if (LivePawn && Result.bOk)
			    {
				    LivePawn->RequestSharedRoutesRefresh();
			    }
		    }
		    if (Veloverse::WorkshopRules::ShouldOpenItemPage(Result.bOk, Result.bNeedsLegalAgreement, bRiding))
		    {
			    if (IWorkshopProvider* W = VeloverseWorkshop::Provider())
			    {
				    if (!Result.ItemId.IsEmpty())
				    {
					    W->OpenItemPage(Result.ItemId);
				    }
				    else if (Result.bNeedsLegalAgreement)
				    {
					    W->OpenItemPage(FString());
				    }
			    }
			    else if (Result.bNeedsLegalAgreement)
			    {
				    FPlatformProcess::LaunchURL(VeloverseWorkshop::TermsUrl, nullptr, nullptr);
			    }
		    }
		    else if (bRiding && (Result.bOk || Result.bNeedsLegalAgreement))
		    {
			    UE_LOG(LogTemp, Display, TEXT("RIDE share finished during ride; not opening item page over active ride"));
		    }
		    if (OnStateChanged)
		    {
			    OnStateChanged(LocalId);
		    }
	    });
	return true;
}

int32 ARidePawn::AddCustomRoute(const FString& Title, const TArray<FString>& Stops, bool bLoop)
{
	const std::optional<Veloverse::FRouteLine> Line = PlanRoute(Stops, bLoop);
	if (!Line || Line->Points.size() < 2 || !Routes.IsValidIndex(0))
	{
		return INDEX_NONE;
	}
	// A title no route has yet.
	FString Name = Title.TrimStartAndEnd().IsEmpty() ? FString(TEXT("My route")) : Title.TrimStartAndEnd();
	const FString Base = Name;
	for (int32 N = 2; Routes.ContainsByPredicate([&](const URideTrack* R) { return R && R->Title == Name; }); ++N)
	{
		Name = FString::Printf(TEXT("%s %d"), *Base, N);
	}
	URideTrack* Made = Routes[0]->Along(this, *Line, bLoop, Name, StopsBlurb(Stops, bLoop));
	Routes.Add(Made);
	CustomRoutes.Add({NextCustomLocalId++, Name, Stops, bLoop,
	                  GetWorld() ? GetWorld()->GetOutermost()->GetName() : FString(), CurrentMapId(), FString(), Made});
	WriteCustomRoutes();
	UE_LOG(LogTemp, Display, TEXT("RIDE saved route %s: %.1f km through %d stops"), *Name, Line->Metres / 1000.0,
	       Stops.Num());
	return Routes.Num() - 1;
}

bool ARidePawn::UpdateCustomRouteByLocalId(uint64 LocalId, const FString& Title, const TArray<FString>& Stops,
                                           bool bLoop)
{
	const int32 Idx = CustomRouteIndexForLocalId(LocalId);
	return Idx != INDEX_NONE && UpdateCustomRoute(Idx, Title, Stops, bLoop);
}

bool ARidePawn::UpdateCustomRoute(int32 CustomIndex, const FString& Title, const TArray<FString>& Stops, bool bLoop)
{
	if (!CustomRoutes.IsValidIndex(CustomIndex) || !Routes.IsValidIndex(0))
	{
		return false;
	}
	FCustomRoute& Cr = CustomRoutes[CustomIndex];
	const URideTrack* OldTrack = Cr.Track.Get();
	if (IsRouteBeingRidden(OldTrack))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE update refused: route %s is currently being ridden"), *Cr.Title);
		return false;
	}
	const std::optional<Veloverse::FRouteLine> Line = PlanRoute(Stops, bLoop);
	if (!Line || Line->Points.size() < 2)
	{
		return false;
	}
	FString Name = Title.TrimStartAndEnd().IsEmpty() ? Cr.Title : Title.TrimStartAndEnd();
	if (Name.IsEmpty())
	{
		Name = TEXT("My route");
	}
	URideTrack* Made = Routes[0]->Along(this, *Line, bLoop, Name, StopsBlurb(Stops, bLoop));
	const int32 RouteIdx = OldTrack ? Routes.IndexOfByKey(OldTrack) : INDEX_NONE;
	if (RouteIdx != INDEX_NONE)
	{
		Routes[RouteIdx] = Made;
		if (Track == OldTrack)
		{
			Track = Made;
		}
	}
	else
	{
		Routes.Add(Made);
	}
	Cr.Title = Name;
	Cr.Stops = Stops;
	Cr.bLoop = bLoop;
	Cr.Track = Made;
	WriteCustomRoutes();
	UE_LOG(LogTemp, Display, TEXT("RIDE updated route %s: %.1f km through %d stops (workshop %s)"), *Name,
	       Line->Metres / 1000.0, Stops.Num(), Cr.WorkshopId.IsEmpty() ? TEXT("none") : *Cr.WorkshopId);
	return true;
}

void ARidePawn::SetCustomRouteWorkshopId(int32 CustomIndex, const FString& WorkshopId)
{
	if (!CustomRoutes.IsValidIndex(CustomIndex))
	{
		return;
	}
	CustomRoutes[CustomIndex].WorkshopId = WorkshopId;
	WriteCustomRoutes();
}

void ARidePawn::DeleteCustomRoute(int32 Index)
{
	if (!IsCustomRoute(Index) || IsRouteBeingRidden(Routes[Index]) || Routes[Index] == Track)
	{
		return;
	}
	URideTrack* Active = Routes.IsValidIndex(ActiveRouteIndex) ? Routes[ActiveRouteIndex].Get() : Track.Get();
	// By its track: routes that can't be ridden here stay in the file but not in Routes.
	const URideTrack* Gone = Routes[Index];
	for (const FCustomRoute& R : CustomRoutes)
	{
		if (R.Track.Get() == Gone)
		{
			ShareStates.Remove(R.LocalId);
			for (FPendingShareRecord& Rec : GPendingShares)
			{
				if (Rec.OwnerPawn == this && Rec.LocalId == R.LocalId)
				{
					Rec.bDeletedBeforeReload = true;
				}
			}
		}
	}
	CustomRoutes.RemoveAll([Gone](const FCustomRoute& R) { return R.Track.Get() == Gone; });
	Routes.RemoveAt(Index);
	ActiveRouteIndex = Active ? Routes.IndexOfByKey(Active) : INDEX_NONE;
	WriteCustomRoutes();
}

void ARidePawn::RequestSharedRoutesRefresh()
{
	if (bStarted && !bFinished)
	{
		bSharedRoutesDirty = true;
		UE_LOG(LogTemp, Display, TEXT("RIDE workshop: refresh deferred until ride ends or menu opens"));
		return;
	}
	RefreshSharedRoutes();
}

void ARidePawn::FlushSharedRoutesRefresh()
{
	if (bSharedRoutesDirty)
	{
		RefreshSharedRoutes();
	}
}

void ARidePawn::RefreshSharedRoutes()
{
	bSharedRoutesDirty = false;
	URideTrack* Active = Routes.IsValidIndex(ActiveRouteIndex) ? Routes[ActiveRouteIndex].Get() : Track.Get();
	// Keep the currently ridden shared track pointer so refreshing never duplicates it in Routes.
	TMap<FString, URideTrack*> KeptActiveTracks;
	for (const FSharedRouteEntry& Old : SharedRoutes)
	{
		if (URideTrack* OldTrack = Old.Track.Get())
		{
			if (OldTrack == Active || OldTrack == Track)
			{
				KeptActiveTracks.Add(Old.ItemId, OldTrack);
			}
			else
			{
				Routes.Remove(OldTrack);
			}
		}
	}
	SharedRoutes.Reset();
	ActiveRouteIndex = Active ? Routes.IndexOfByKey(Active) : INDEX_NONE;

	IWorkshopProvider* Workshop = VeloverseWorkshop::Provider();
	if (!Workshop)
	{
		++SharedRoutesVersion;
		return;
	}
	TArray<FWorkshopItem> Items;
	if (!Workshop->ListItems(Items))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE workshop list failed"));
		++SharedRoutesVersion;
		return;
	}
	std::vector<Veloverse::SharedRoute::FItem> RawItems;
	RawItems.reserve(static_cast<std::size_t>(Items.Num()));
	for (const FWorkshopItem& Item : Items)
	{
		const FTCHARToUTF8 FolderUtf8(*Item.Folder);
		const std::filesystem::path ItemFolder(
		    std::u8string_view(reinterpret_cast<const char8_t*>(FolderUtf8.Get()),
		                       static_cast<std::size_t>(FolderUtf8.Length())));
		RawItems.push_back({ItemFolder, std::string(TCHAR_TO_UTF8(*Item.Title))});
	}
	const FString HereMapId = CurrentMapId();
	const Veloverse::FRoadNetwork* HereRoads = Routes.IsValidIndex(0) ? &RoadNetwork() : nullptr;
	auto RoadsFor = [&](const std::string& MapId) -> const Veloverse::FRoadNetwork*
	{
		if (HereRoads && HereMapId.Equals(UTF8_TO_TCHAR(MapId.c_str()), ESearchCase::IgnoreCase))
		{
			return HereRoads;
		}
		return nullptr;
	};
	const std::vector<Veloverse::SharedRoute::FShared> Loaded = Veloverse::SharedRoute::LoadAll(RawItems, RoadsFor);
	for (std::size_t I = 0; I < Loaded.size(); ++I)
	{
		const Veloverse::SharedRoute::FShared& S = Loaded[I];
		FSharedRouteEntry Entry;
		Entry.ItemId = Items[static_cast<int32>(I)].Id;
		Entry.Name = UTF8_TO_TCHAR(S.Name.c_str());
		Entry.Folder = Items[static_cast<int32>(I)].Folder;
		Entry.Why = S.Why;
		Entry.MapId = UTF8_TO_TCHAR(S.File.Map.c_str());
		Entry.bLoop = S.File.bLoop;
		Entry.Metres = S.Metres;
		Entry.Climb = S.Climb;
		for (const std::string& Stop : S.File.Stops)
		{
			Entry.Stops.Add(UTF8_TO_TCHAR(Stop.c_str()));
		}
		if (S.Why == Veloverse::SharedRoute::EWhy::Ok && Routes.IsValidIndex(0))
		{
			if (URideTrack* const* Kept = KeptActiveTracks.Find(Entry.ItemId); Kept && *Kept)
			{
				Entry.Track = *Kept;
				Routes.AddUnique(*Kept);
				UE_LOG(LogTemp, Display, TEXT("RIDE shared route %s (%s): kept active track"), *Entry.ItemId,
				       *Entry.Name);
			}
			else
			{
				const std::optional<Veloverse::FRouteLine> Line = PlanRoute(Entry.Stops, Entry.bLoop);
				if (Line && Line->Points.size() >= 2)
				{
					URideTrack* Made = Routes[0]->Along(this, *Line, Entry.bLoop, Entry.Name, StopsBlurb(Entry.Stops, Entry.bLoop));
					Routes.AddUnique(Made);
					Entry.Track = Made;
					UE_LOG(LogTemp, Display, TEXT("RIDE shared route %s (%s): Ok %.1f km, %.0f m climb"), *Entry.ItemId,
					       *Entry.Name, Entry.Metres / 1000.0, Entry.Climb);
				}
				else
				{
					Entry.Why = Veloverse::SharedRoute::EWhy::NoLongerFits;
					UE_LOG(LogTemp, Warning, TEXT("RIDE shared route %s (%s): NoLongerFits"), *Entry.ItemId, *Entry.Name);
				}
			}
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE shared route %s (%s): rejected (%d) %s"), *Entry.ItemId, *Entry.Name,
			       static_cast<int32>(S.Why), UTF8_TO_TCHAR(Veloverse::SharedRoute::Message(S.Why)));
		}
		SharedRoutes.Add(MoveTemp(Entry));
	}
	ActiveRouteIndex = Active ? Routes.IndexOfByKey(Active) : INDEX_NONE;
	++SharedRoutesVersion;
}

bool ARidePawn::RemoveSharedRoute(int32 SharedIndex)
{
	if (!SharedRoutes.IsValidIndex(SharedIndex))
	{
		return false;
	}
	IWorkshopProvider* Workshop = VeloverseWorkshop::Provider();
	const FString ItemId = SharedRoutes[SharedIndex].ItemId;
	const bool bUnsubscribed = Workshop ? Workshop->Unsubscribe(ItemId) : false;
	URideTrack* Active = Routes.IsValidIndex(ActiveRouteIndex) ? Routes[ActiveRouteIndex].Get() : Track.Get();
	if (URideTrack* Gone = SharedRoutes[SharedIndex].Track.Get(); Gone && Gone != Active && Gone != Track)
	{
		Routes.Remove(Gone);
	}
	SharedRoutes.RemoveAt(SharedIndex);
	ActiveRouteIndex = Active ? Routes.IndexOfByKey(Active) : INDEX_NONE;
	UE_LOG(LogTemp, Display, TEXT("RIDE shared route %s removed (unsubscribe=%d)"), *ItemId, bUnsubscribed ? 1 : 0);
	return bUnsubscribed;
}

void ARidePawn::LoadCustomRoutes()
{
	FString Text;
	if (!FFileHelper::LoadFileToString(Text, *CustomRoutesFile()))
	{
		return;
	}
	// {"version": 1, "routes": [...]}; the first saves were the bare list.
	TArray<TSharedPtr<FJsonValue>> Items;
	TSharedPtr<FJsonObject> File;
	const TArray<TSharedPtr<FJsonValue>>* Listed = nullptr;
	if (FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), File) && File.IsValid() &&
	    File->TryGetArrayField(TEXT("routes"), Listed))
	{
		Items = *Listed;
	}
	else if (!FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Items))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE can't read %s"), *CustomRoutesFile());
		return;
	}
	const FString Here = GetWorld() ? GetWorld()->GetOutermost()->GetName() : FString();
	const FString HereMapId = CurrentMapId();
	const bool bDev = DevMapsEnabled();
	const bool bInner = PreviewInnerSoundEnabled();
	for (const TSharedPtr<FJsonValue>& Item : Items)
	{
		const TSharedPtr<FJsonObject>* O;
		if (!Item.IsValid() || !Item->TryGetObject(O))
		{
			continue;
		}
		FCustomRoute R;
		R.LocalId = NextCustomLocalId++;
		(*O)->TryGetStringField(TEXT("title"), R.Title);
		(*O)->TryGetBoolField(TEXT("loop"), R.bLoop);
		(*O)->TryGetStringField(TEXT("workshop_id"), R.WorkshopId);
		if (!(*O)->TryGetStringField(TEXT("world"), R.World))
		{
			R.World = Here;
		}
		if (!(*O)->TryGetStringField(TEXT("map"), R.MapId) || R.MapId.IsEmpty())
		{
			const Veloverse::FMapDef* FromWorld = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*R.World), bDev, bInner);
			R.MapId = UTF8_TO_TCHAR(FromWorld ? FromWorld->Id : Veloverse::Maps::DefaultMap().Id);
		}
		const TArray<TSharedPtr<FJsonValue>>* Stops;
		if ((*O)->TryGetArrayField(TEXT("stops"), Stops))
		{
			for (const TSharedPtr<FJsonValue>& S : *Stops)
			{
				R.Stops.Add(S->AsString());
			}
		}
		if (!R.MapId.Equals(HereMapId, ESearchCase::IgnoreCase))
		{
			CustomRoutes.Add(R);
			continue; // belongs to another map; keep it in the file untouched
		}
		const std::optional<Veloverse::FRouteLine> Line = PlanRoute(R.Stops, R.bLoop);
		if (!Line || Line->Points.size() < 2)
		{
			// Kept in the file, for its own level or in case the roads come back; not offered.
			UE_LOG(LogTemp, Warning, TEXT("RIDE route %s has no way through its stops"), *R.Title);
			CustomRoutes.Add(R);
			continue;
		}
		R.Track = Routes[0]->Along(this, *Line, R.bLoop, R.Title, StopsBlurb(R.Stops, R.bLoop));
		Routes.Add(R.Track.Get());
		CustomRoutes.Add(R);
	}
}

void ARidePawn::WriteCustomRoutes() const
{
	TArray<TSharedPtr<FJsonValue>> Items;
	for (const FCustomRoute& R : CustomRoutes)
	{
		TSharedPtr<FJsonObject> O = MakeShared<FJsonObject>();
		O->SetStringField(TEXT("title"), R.Title);
		O->SetBoolField(TEXT("loop"), R.bLoop);
		O->SetStringField(TEXT("world"), R.World);
		O->SetStringField(TEXT("map"), R.MapId.IsEmpty() ? CurrentMapId() : R.MapId);
		if (!R.WorkshopId.IsEmpty())
		{
			O->SetStringField(TEXT("workshop_id"), R.WorkshopId);
		}
		TArray<TSharedPtr<FJsonValue>> Stops;
		for (const FString& S : R.Stops)
		{
			Stops.Add(MakeShared<FJsonValueString>(S));
		}
		O->SetArrayField(TEXT("stops"), Stops);
		Items.Add(MakeShared<FJsonValueObject>(O));
	}
	TSharedPtr<FJsonObject> File = MakeShared<FJsonObject>();
	File->SetNumberField(TEXT("version"), 1);
	File->SetArrayField(TEXT("routes"), Items);
	FString Text;
	FJsonSerializer::Serialize(File.ToSharedRef(), TJsonWriterFactory<>::Create(&Text));
	IFileManager::Get().MakeDirectory(*FPaths::GetPath(CustomRoutesFile()), true);
	FFileHelper::SaveStringToFile(Text, *CustomRoutesFile(), FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
}

FString ARidePawn::WorkoutsFolder() { return FRideProfile::Folder() / TEXT("Workouts"); }

TArray<Veloverse::FWorkout> ARidePawn::WorkoutLibrary(float RiderFtp)
{
	TArray<Veloverse::FWorkout> Out;
	for (Veloverse::FWorkout& W : Veloverse::BuiltInWorkouts())
	{
		Out.Add(MoveTemp(W));
	}
	TArray<FString> Files;
	IFileManager::Get().FindFiles(Files, *(WorkoutsFolder() / TEXT("*")), true, false);
	Files.Sort();
	for (const FString& Name : Files)
	{
		FString Text;
		if (!FFileHelper::LoadFileToString(Text, *(WorkoutsFolder() / Name)))
		{
			continue;
		}
		if (std::optional<Veloverse::FWorkout> W =
		        Veloverse::WorkoutImport::Read(TCHAR_TO_UTF8(*Name), TCHAR_TO_UTF8(*Text), RiderFtp))
		{
			W->SourceFile = TCHAR_TO_UTF8(*Name);
			Out.Add(MoveTemp(*W));
		}
	}
	return Out;
}

void ARidePawn::UseTrainer(const FString& Source)
{
	// Keyboard and Simulated are combined under "sim" (FSimulatedLink wraps FKeyboardTrainer).
	const FString Normalized = (Source == TEXT("keyboard")) ? FString(TEXT("sim")) : Source;
	TrainerSource = Normalized;
	if (Normalized == TEXT("sim"))
	{
		// -RideNoStrap: for stills and tests of the HUD without a heart rate.
		Trainer = MakeUnique<FBleTrainer>(
		    MakeUnique<FSimulatedLink>(&Legs, !FParse::Param(FCommandLine::Get(), TEXT("RideNoStrap"))));
		return;
	}
	if (Normalized == TEXT("phone"))
	{
		Trainer = MakeUnique<FBleTrainer>(MakeUnique<FPhoneLink>());
		return;
	}
	if (Normalized == TEXT("ble"))
	{
#if PLATFORM_WINDOWS
		using FRadioLink = FWinBleLink;
#else
		using FRadioLink = FBlueZLink;
#endif
		Trainer = MakeUnique<FBleTrainer>(
		    MakeUnique<FCompositeBleLink>(MakeUnique<FRadioLink>(), MakeUnique<FPhoneLink>()));
		FString Device;
		if (FParse::Value(FCommandLine::Get(), TEXT("RideBleDevice="), Device))
		{
			Trainer->Pick(Device);
		}
		return;
	}
	// The keyboard trainer reads the legs; this proxy keeps one owner for both cases.
	struct FLegs : ITrainer
	{
		FKeyboardTrainer* Legs;
		explicit FLegs(FKeyboardTrainer* In) : Legs(In) {}
		virtual FString Name() const override
		{
			return Target ? FString::Printf(TEXT("Keyboard, ERG %.0f W"), *Target) : Legs->Name();
		}
		virtual FTrainerReading Read() const override { return Legs->Read(); }
		virtual void SetTargetPower(TOptional<double> Watts) override
		{
			ITrainer::SetTargetPower(Watts);
			Legs->SetTargetPower(Watts);
		}
	};
	Trainer = MakeUnique<FLegs>(&Legs);
}

void ARidePawn::LogFrame(float Dt)
{
	// One line a frame: the view the camera manager used last frame, the camera component, and the
	// bike and rider, all as they stood when that frame was drawn. The bike in the view's frame
	// should move smoothly; a jump that the view doesn't make is the stutter.
	const APlayerController* Player = GetController<APlayerController>();
	if (!Player || !Player->PlayerCameraManager || !Bike)
	{
		return;
	}
	const FMinimalViewInfo View = Player->PlayerCameraManager->GetCameraCacheView();
	const FTransform ViewXf(View.Rotation, View.Location);
	const FVector BikeIn = ViewXf.InverseTransformPosition(Bike->GetComponentLocation());
	const FVector CamIn = ViewXf.InverseTransformPosition(Camera->GetComponentLocation());
	FVector RiderIn = FVector::ZeroVector;
	if (RiderBody && RiderBody->GetNumBones() > 0)
	{
		RiderIn = ViewXf.InverseTransformPosition(RiderBody->GetBoneLocation(TEXT("pelvis")));
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE frame dt=%.4f t=%.4f mouse=%.2f,%.2f aim=%.3f look=%.3f view=%.2f,%.2f,%.2f/%.3f,%.3f cam=%.3f,%.3f,%.3f bike=%.3f,%.3f,%.3f rider=%.3f,%.3f,%.3f"),
	       Dt, Elapsed, RawDx, RawDy, LookYawTarget, LookYaw, View.Location.X, View.Location.Y, View.Location.Z, View.Rotation.Yaw, View.Rotation.Pitch,
	       CamIn.X, CamIn.Y, CamIn.Z, BikeIn.X, BikeIn.Y, BikeIn.Z, RiderIn.X, RiderIn.Y, RiderIn.Z);
}

void ARidePawn::LogGrass()
{
	NextGrassSample = Elapsed + 0.25f;
	const auto Value = [](const TCHAR* Name)
	{
		const IConsoleVariable* Var = IConsoleManager::Get().FindConsoleVariable(Name);
		return Var ? Var->GetFloat() : -1.f;
	};
	const float View = Value(TEXT("r.ViewDistanceScale"));
	const float Cull = Value(TEXT("grass.CullDistanceScale"));
	TSet<uint32> Batches;
	int64 Instances = 0;
	int32 Added = 0;
	double Nearest = DBL_MAX;
	for (TActorIterator<ALandscapeProxy> It(GetWorld()); It; ++It)
	{
		TInlineComponentArray<UHierarchicalInstancedStaticMeshComponent*> Groups(*It);
		for (const auto* Group : Groups)
		{
			// Grass accepts a prebuilt render tree; its CPU instance array can be empty.
			if (!Group->IsRegistered() || Group->InstanceCountToRender <= 0)
			{
				continue;
			}
			Instances += Group->InstanceCountToRender;
			Batches.Add(Group->GetUniqueID());
			if (!LastGrassBatches.Contains(Group->GetUniqueID()))
			{
				++Added;
				const double Dist = FMath::Sqrt(Group->Bounds.GetBox().ComputeSquaredDistanceToPoint(GetActorLocation()));
				Nearest = FMath::Min(Nearest, Dist);
			}
		}
	}
	LastGrassBatches = MoveTemp(Batches);
	UE_LOG(LogTemp, Display, TEXT("RIDE grass t=%.2f view=%.3f cull=%.3f effective=%.3f density=%.3f instances=%lld batches=%d added=%d nearestBoundsM=%.1f"),
	       Elapsed, View, Cull, View * Cull, Value(TEXT("grass.DensityScale")), Instances,
	       LastGrassBatches.Num(), Added, Added ? Nearest / 100.0 : -1.0);
}

void ARidePawn::Automate(float Dt)
{
	// Exercise the same flush and view-distance update as accepting a graphics offer.
	if (SwitchQuality >= 0 && Elapsed >= 8.f)
	{
		GraphicsOffer = FMath::Clamp(SwitchQuality, 0, 3);
		SwitchQuality = -1;
		AnswerGraphicsOffer(true);
	}
	if (NextGrassSample >= 0.f && Elapsed >= NextGrassSample)
	{
		LogGrass();
	}
	LogClock += Dt;
	SlowestFrame = FMath::Max(SlowestFrame, Dt);
	Hitches += Dt > 0.05f ? 1 : 0;
	++Frames;
	if (LogClock >= 5.f)
	{
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE t=%.1f km=%.3f speed=%.1f km/h watts=%.0f grade=%+.1f%% fps=%.1f slowest=%.0fms "
		            "hitches=%d game=%.1fms draw=%.1fms gpu=%.1fms"),
		       Elapsed, Distance / 100000.0, Speed * 3.6f, Reading.Watts, Grade * 100.f, Frames / LogClock,
		       SlowestFrame * 1000.f, Hitches, FPlatformTime::ToMilliseconds(GGameThreadTime),
		       FPlatformTime::ToMilliseconds(GRenderThreadTime),
		       FPlatformTime::ToMilliseconds(RHIGetGPUFrameCycles()));
		LogClock = 0.f;
		SlowestFrame = 0.f;
		Hitches = 0;
		Frames = 0;
	}
	// -RideProfileAt=SECONDS logs one frame's GPU passes (ProfileGPU) there, to see what costs.
	if (ProfileAt >= 0.f && Elapsed >= ProfileAt)
	{
		ProfileAt = -1.f;
		if (APlayerController* Player = GetController<APlayerController>())
		{
			Player->ConsoleCommand(TEXT("ProfileGPU"));
		}
	}
	if (ExecAt >= 0.f && Elapsed >= ExecAt)
	{
		ExecAt = -1.f;
		if (APlayerController* Player = GetController<APlayerController>())
		{
			TArray<FString> Commands;
			ExecCommands.ParseIntoArray(Commands, TEXT("|"));
			for (const FString& Command : Commands)
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE exec: %s"), *Command);
				Player->ConsoleCommand(Command.TrimStartAndEnd());
			}
		}
	}
	if (!ClipMenu.IsEmpty() && !bClipMenuOpened && Elapsed >= FMath::Max(0.5f, ClipStart - 1.5f))
	{
		bClipMenuOpened = true;
		if (ARidePlayerController* PC = GetController<ARidePlayerController>())
		{
			PC->OpenClipMenu(ClipMenu);
		}
	}
	if (ClipFrames > 0 && !ClipDir.IsEmpty() && Elapsed >= ClipStart && ClipFrame < ClipFrames)
	{
		const FString File = ClipDir / FString::Printf(TEXT("f_%05d.png"), ClipFrame++);
		FScreenshotRequest::RequestScreenshot(File, bClipHud, false);
		if (ClipFrame == ClipFrames)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE clip done: %d frames in %s"), ClipFrames, *ClipDir);
			QuitAt = Elapsed + 0.5f;
		}
	}
	if (BurstAt >= 0.f && Elapsed >= BurstAt && BurstLeft > 0)
	{
		const int32 Index = 40 - BurstLeft--;
		FScreenshotRequest::RequestScreenshot(ShotDir / FString::Printf(TEXT("burst_%02d.png"), Index), false, false);
		UE_LOG(LogTemp, Display, TEXT("RIDE burst %02d at t=%.4f"), Index, Elapsed);
		if (BurstLeft == 0 && ShotTimes.IsEmpty())
		{
			QuitAt = Elapsed + 1.f;
		}
	}
	if (NextShot < ShotTimes.Num() && Elapsed >= ShotTimes[NextShot])
	{
		const FString File = ShotDir / FString::Printf(TEXT("ride_%02d.png"), NextShot);
		FScreenshotRequest::RequestScreenshot(File, true, false);
		// The texture pool, for the engine's "TEXTURE STREAMING POOL OVER" warning (the user, 15 Nov).
		// With r.TextureStreaming=0 there is no pool, and asking for its manager asserts.
		int64 PoolSize = 0, Wanted = 0, Over = 0;
		if (IStreamingManager::Get().IsTextureStreamingEnabled())
		{
			const IRenderAssetStreamingManager& Pool = IStreamingManager::Get().GetTextureStreamingManager();
			PoolSize = Pool.GetPoolSize();
			Wanted = Pool.GetRequiredPoolSize();
			Over = Pool.GetMemoryOverBudget();
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE texture streaming is off: no pool to report"));
		}
		// Where it stands (m), to find a still's ground in the world maps.
		const FVector At = GetActorLocation() / 100.0;
		UE_LOG(LogTemp, Display, TEXT("RIDE shot %s at t=%.1f km=%.3f x=%.0f y=%.0f m, texture pool %lld MB, wants %lld, over %lld"), *File,
		       Elapsed, Distance / 100000.0, At.X, At.Y, PoolSize >> 20, Wanted >> 20, Over >> 20);
		if (++NextShot == ShotTimes.Num())
		{
			QuitAt = Elapsed + 2.f;
		}
	}
	if (QuitAt >= 0.f && Elapsed >= QuitAt)
	{
		QuitAt = -1.f;
		if (FParse::Param(FCommandLine::Get(), TEXT("RideLogScatter")))
		{
			ARideGameMode::LogScatterCounts(GetWorld());
		}
		UKismetSystemLibrary::QuitGame(this, GetController<APlayerController>(), EQuitPreference::Quit, false);
	}
}

void ARidePawn::ReadKeys()
{
	APlayerController* Player = GetController<APlayerController>();
	if (!Player)
	{
		return;
	}
	if (VRCamera)
	{
		ReadVRKeys(*Player);
		return;
	}
	const bool Up = Player->IsInputKeyDown(EKeys::Up) || Player->IsInputKeyDown(EKeys::W);
	const bool Down = Player->IsInputKeyDown(EKeys::Down) || Player->IsInputKeyDown(EKeys::S);
	Legs.Direction = (Up ? 1 : 0) - (Down ? 1 : 0);
	const ARidePlayerController* RidePC = Cast<ARidePlayerController>(Player);
	const bool bMenuOpen = RidePC && RidePC->InMenu();
	if (bStarted && !bPaused && !bMenuOpen && !Automated())
	{
		if (JunctionTurn.Upcoming.has_value() && !bFinished)
		{
			if (Player->WasInputKeyJustPressed(EKeys::Left) || Player->WasInputKeyJustPressed(EKeys::A))
			{
				SelectTurnDelta(-1);
			}
			else if (Player->WasInputKeyJustPressed(EKeys::Right) || Player->WasInputKeyJustPressed(EKeys::D))
			{
				SelectTurnDelta(1);
			}
		}
		if (GraphicsOffer >= 0 && GraphicsOfferTimer > 0.f)
		{
			if (Player->WasInputKeyJustPressed(EKeys::Enter))
			{
				AnswerGraphicsOffer(true);
			}
			else if (Player->WasInputKeyJustPressed(EKeys::BackSpace))
			{
				AnswerGraphicsOffer(false);
			}
		}
		Docking(*Player);
	}
	if (!bMenuOpen)
	{
		MouseLook(*Player);
	}
	if (Workout.Active() && !bPaused)
	{
		if (Player->WasInputKeyJustPressed(EKeys::RightBracket))
		{
			WorkoutBias = FMath::Min(WorkoutBias + 0.05f, 0.5f);
		}
		if (Player->WasInputKeyJustPressed(EKeys::LeftBracket))
		{
			WorkoutBias = FMath::Max(WorkoutBias - 0.05f, -0.5f);
		}
		if (Player->WasInputKeyJustPressed(EKeys::N))
		{
			Workout.Skip();
		}
		if (Player->WasInputKeyJustPressed(EKeys::E))
		{
			bErg = !bErg;
			Profile.bErg = bErg;
			Profile.Save();
		}
	}
	const bool bMenuKey = Player->WasInputKeyJustPressed(EKeys::Escape) || Player->WasInputKeyJustPressed(EKeys::P) ||
	                      Player->WasInputKeyJustPressed(EKeys::SpaceBar) ||
	                      Player->WasInputKeyJustPressed(EKeys::Gamepad_Special_Right);
	ARidePlayerController* Rides = Cast<ARidePlayerController>(Player);
	if (bMenuKey && Rides && !Automated())
	{
		Rides->ShowPause();
	}
	else if (Player->WasInputKeyJustPressed(EKeys::Escape))
	{
		UKismetSystemLibrary::QuitGame(this, Player, EQuitPreference::Quit, false);
	}
}

void ARidePawn::MouseLook(APlayerController& Player)
{
	// The mouse as a head: it turns the view up to a little past the shoulder and up or down, and
	// after a couple of seconds' rest the eyes drift back to the road, unless the rider has turned
	// well away from it (more than 45 degrees aside or 25 up or down), to look at something: then
	// the view stays put until the mouse brings it back. Not in a menu, where the mouse is the menu's,
	// and with the dock about only while a button is held (and wasn't pressed on the dock).
	const float Dt = GetWorld() ? GetWorld()->GetDeltaSeconds() : 0.f;
	float Dx = 0.f, Dy = 0.f;
	RawDx = RawDy = 0.f;
	const bool bHeld = Player.IsInputKeyDown(EKeys::LeftMouseButton) || Player.IsInputKeyDown(EKeys::RightMouseButton);
	const bool bLooks = bFreeLook || Automated() || !bStarted || (bHeld && !bPressOnDock);
	if (!bPaused && bLooks)
	{
		Player.GetInputMouseDelta(Dx, Dy);
		RawDx = Dx;
		RawDy = Dy;
		// Clamp synthetic SDL2/Wayland cursor-warp spikes so Free Look never jerks or snaps.
		Dx = FMath::Clamp(Dx, -40.f, 40.f);
		Dy = FMath::Clamp(Dy, -40.f, 40.f);
	}
	if (!FMath::IsNearlyZero(Dx) || !FMath::IsNearlyZero(Dy))
	{
		const float Turn = LookSpeed * Profile.LookSpeed / 100.f;
		LookYawTarget = FMath::Clamp(LookYawTarget + Dx * Turn, -110.f, 110.f);
		LookPitchTarget = FMath::Clamp(LookPitchTarget + Dy * Turn, -45.f, 35.f);
		LookRest = 0.f;
		if (bFreeLook)
		{
			FreeLookHint.Moved();
		}
	}
	else
	{
		LookRest += Dt;
		const bool bAway = FMath::Abs(LookYawTarget) > 45.f || FMath::Abs(LookPitchTarget) > 25.f;
		if (!bFreeLook && LookRest > 2.f && Dt > 0.f && !bAway)
		{
			const float Ease = 1.f - FMath::Exp(-Dt / 0.6f);
			LookYawTarget = FMath::Lerp(LookYawTarget, 0.f, Ease);
			LookPitchTarget = FMath::Lerp(LookPitchTarget, 0.f, Ease);
		}
	}
	// Smooth mouse look with crisp 45 ms time constant to eliminate quantized mouse-tick jitter.
	if (Dt > 0.f)
	{
		const float Smooth = 1.f - FMath::Exp(-Dt / 0.045f);
		LookYaw = FMath::Lerp(LookYaw, LookYawTarget, Smooth);
		LookPitch = FMath::Lerp(LookPitch, LookPitchTarget, Smooth);
	}
	else
	{
		LookYaw = LookYawTarget;
		LookPitch = LookPitchTarget;
	}
}

void ARidePawn::TickPanel()
{
	PanelTotals.SetLap(RiddenBefore / 100.0, Track->bClosed ? Track->Length() / 100.0 : 0.0);
	PanelTotals.Update(Recorder.Samples(), Reading.bHasPower);
	if (ClimbProfileOf.Get() != Track.Get())
	{
		ClimbProfileOf = Track.Get();
		constexpr double Step = 10.0;
		const double Length = Track->Length() / 100.0;
		std::vector<double> Heights;
		for (double At = 0.0; At < Length + Step; At += Step)
		{
			Heights.push_back(Track->Height(static_cast<float>(FMath::Min(At, Length) * 100.0)) / 100.0);
		}
		ClimbProfile.Build(Heights, Step, Length);
	}
}

Veloverse::FPanelLive ARidePawn::PanelLive(float Watts) const
{
	Veloverse::FPanelLive Live;
	Live.Watts = Watts;
	Live.Cadence = Reading.CadenceRpm;
	Live.HeartRate = Reading.HeartRateBpm;
	Live.bHasPower = Reading.bHasPower;
	Live.bHasCadence = Reading.bHasCadence;
	Live.Grade = Grade;
	Live.Ftp = Ftp;
	Live.WeightKg = Profile.WeightKg;
	Live.MaxHeartRate = Profile.MaxHeartRate;
	const FDateTime Now = FDateTime::Now();
	Live.SecondsOfDay = Now.GetHour() * 3600 + Now.GetMinute() * 60 + Now.GetSecond();
	if (Track && ClimbProfileOf.Get() == Track.Get())
	{
		const double Length = Track->Length() / 100.0;
		const double From = Track->Wrap(static_cast<float>(Distance)) / 100.0;
		// To the end of the road, or of this lap, counted from where the ride came onto the loop.
		const double ToGo = Track->bClosed ? Length - FMath::Fmod(FMath::Max(Ridden() - RiddenBefore, 0.0) / 100.0, Length)
		                                   : FMath::Max(Length - From, 0.0);
		Live.ToGo = ToGo;
		Live.ClimbLeft = ClimbProfile.Between(From, From + ToGo);
	}
	return Live;
}

void ARidePawn::Ride(float Dt)
{
	Legs.Tick(Dt);
	if (RideStopAt >= 0.f && Elapsed >= RideStopAt)
	{
		Legs.Watts = 0.0;
	}
	Trainer->Tick(Dt);
	Reading = Trainer->Read();
	Grade = Track->Grade(Track->Wrap(static_cast<float>(Distance)));
	const bool bSlopeFlat = Workout.Active() && !Workout.Done() && WorkoutMode == EWorkoutTrainerMode::Slope;
	Trainer->SetGrade(bSlopeFlat ? 0.f : Grade * Profile.Difficulty / 100.f);
	if (Workout.Active())
	{
		const bool bWasDone = Workout.Done();
		Workout.RideSample(Dt, Reading.Watts, Ftp, WorkoutBias);
		const TOptional<double> Target =
		    (bErg && WorkoutMode == EWorkoutTrainerMode::Erg) ? WorkoutTarget() : TOptional<double>();
		if (Target != Trainer->TargetPower())
		{
			Trainer->SetTargetPower(Target);
		}
		if (!bWasDone && Workout.Done() && !bWorkoutDoneShown)
		{
			bWorkoutDoneShown = true;
			if (Audio)
			{
				Audio->PlayCue(ERideMusicCue::WorkoutDone);
			}
			CompletePlanWorkout();
			ReleaseTrainer();
			if (ARidePlayerController* Pc = Cast<ARidePlayerController>(GetController()))
			{
				Pc->ShowWorkoutDone();
			}
		}
	}
	const float Before = Track->Height(Track->Wrap(static_cast<float>(Distance)));
	// A cover over the paved lane, not a single-track path: keep the lane and trace intact.
	const FVector RoadPoint = Track->Point(Track->Wrap(static_cast<float>(Distance)), 0.f, 0.f);
	const float Sand = CurrentMapId() == TEXT("harbour_isle")
	                       ? Veloverse::Beach::Cover(RoadPoint.X / 100., RoadPoint.Y / 100.)
	                       : 0.f;
	// Fixed substeps, so the speed doesn't depend on the frame rate.
	for (float Left = Dt; Left > 0.f; Left -= PhysicsStep)
	{
		const float H = FMath::Min(Left, PhysicsStep);
		const bool bPacerOn = PacerActive();
		if (bPacerOn && RouteLoadTimer <= 0.f)
		{
			// Pass unshifted lane so PacerGroup doesn't feedback-oscillate against its own PlayerPassOffsetCm.
			const float RoadLane = -Track->KeepLeft;
			const float TrailLane = FMath::Sign(RoadLane) * FMath::Min(FMath::Abs(RoadLane), 65.f);
			const float PlayerLane = FMath::Lerp(RoadLane, TrailLane, TrailLaneBlend) * (1.f - DirtCenterBlend);
			Pacer.Step(H, Track->Length(), Track->bClosed, Distance, PlayerLane, Reading.Watts,
			           [this](double Cm) { return Track->Grade(Track->Wrap(static_cast<float>(Cm))); },
			           Profile.Difficulty / 100.0);
		}
		const bool bRaceOn = Race.Active();
		if (bRaceOn && RouteLoadTimer <= 0.f)
		{
			Race.Step(H, Distance, RideLine(*Track, 0.f), Reading.Watts, Speed,
			          [this](double Cm) { return Track->Grade(Track->Wrap(static_cast<float>(Cm))); },
			          Profile.Difficulty / 100.0);
		}
		Veloverse::FRider EffRider = Rider;
		EffRider.Crr += Sand * Veloverse::Beach::ExtraCrr;
		if (bPacerOn || bRaceOn)
		{
			EffRider.CdA *= (1.0 - static_cast<double>(PacerDraft()));
		}
		Speed = Veloverse::StepWithFloor(EffRider, Speed, Reading.Watts, Grade, H, Profile.Difficulty / 100.0);
		if (bPacerOn && Pacer.LeadInRemaining() > 0.0 && RouteLoadTimer <= 0.f && Reading.Watts > 10.0)
		{
			// 10-second RoboPacer roll-in assist: help match the Lead Pacer's speed once pedalling.
			Speed = FMath::Max(Speed, static_cast<float>(Pacer.LeaderSpeedMs()));
		}
		if (bPacerOn)
		{
			Speed = static_cast<float>(Pacer.PlayerSpeedLimit(Speed, H));
		}
		if (bRaceOn && RouteLoadTimer <= 0.f)
		{
			Speed = static_cast<float>(Race.PlayerSpeedLimit(Speed, H));
		}
		Distance += static_cast<double>(Speed) * 100.0 * H;
	}
	Elapsed += Dt;
	if (!Segments.UsesTrack(Track))
	{
		Segments.Use(*Track, false, CurrentMapId());
	}
	const int32 ResultsBefore = Segments.Results().Num();
	Segments.Tick(Distance / 100.0, Elapsed, Reading.Watts);
	for (int32 I = ResultsBefore; I < Segments.Results().Num(); ++I)
	{
		const FSegmentResult& Result = Segments.Results()[I];
		if (Result.Ranking.Pr(Result.Effort.Seconds) && Audio)
		{
			Audio->PlayCue(ERideMusicCue::PrChime);
		}
	}
	ClimbedMetres += FMath::Max(0.f, Track->Height(Track->Wrap(static_cast<float>(Distance))) - Before) / 100.f;
	Joules += Reading.Watts * Dt;
	ZoneSeconds[Zone(Reading.Watts)] += Dt;
	// Where the rider is, not the camera, which rides behind in the chase view.
	const FVector At = Track->Point(Track->Wrap(static_cast<float>(Distance)), -Track->KeepLeft, 0.f);
	Recorder.Tick(Dt, Ridden() / 100.0, Reading.Watts, Reading.CadenceRpm, Reading.HeartRateBpm, Speed,
	              Track->Height(Track->Wrap(static_cast<float>(Distance))) / 100.0, At.X / 100.0, At.Y / 100.0);
	TickPanel();
	if (RouteCompleteTimer > 0.f)
	{
		RouteCompleteTimer = FMath::Max(0.f, RouteCompleteTimer - Dt);
	}
	if (GraphicsOfferTimer > 0.f && !bPaused)
	{
		GraphicsOfferTimer = FMath::Max(0.f, GraphicsOfferTimer - Dt);
	}
	if (GraphicsNoteTimer > 0.f)
	{
		GraphicsNoteTimer = FMath::Max(0.f, GraphicsNoteTimer - Dt);
	}
	if (!VRCamera && (!Automated() || bTuneTest))
	{
		TuneGraphics(FApp::GetDeltaTime()); // the real frame time, whatever the ride's clock
	}
	if (!Track->bClosed && Distance >= Track->Length() - 400.0 && !Automated() && ContinueAfterFinish())
	{
		// Seamlessly continued past the 1-way finish onto the road network.
	}
	else if (!Track->bClosed && Distance >= Track->Length())
	{
		Distance = static_cast<double>(Track->Length());
		Speed = 0.f;
		JunctionTurn.Clear();
		TurnHover = -1;
		EndRide();
		ARidePlayerController* Rides = GetController<ARidePlayerController>();
		if (Rides && !Automated())
		{
			Rides->ShowSummary();
		}
	}
	else
	{
		UpdateJunctionTurn();
	}
}

void ARidePawn::SelectTurnDelta(int32 Delta)
{
	JunctionTurn.SelectDelta(Delta);
}

void ARidePawn::UpdateJunctionTurn()
{
	if (!bStarted || bPaused || bFinished || !Track || Track->Length() <= 0.f || Automated() ||
	    (Race.Active() && !Race.Player().Finished())) // a race stays on its loop
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const double RiddenM = Ridden() / 100.0;
	if (RiddenM < TurnCooldownMetres)
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const Veloverse::FRoadNetwork& Graph = RoadNetwork();
	if (Graph.Roads.empty())
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const float CurS = Track->Wrap(static_cast<float>(Distance));
	const FVector PosCm = Track->Point(CurS, 0.f, 0.f);
	const FVector Tan =
		Track->Point(Track->Wrap(CurS + 300.f), 0.f, 0.f) - Track->Point(Track->Wrap(CurS - 300.f), 0.f, 0.f);
	// Sample the active route directly just past the junction mouth to identify the route's exit.
	const double TrackLenCm = static_cast<double>(Track->Length());
	const bool bClosedTrack = Track->bClosed;
	auto SampleAheadM = [&](double OffsetM) -> std::optional<Veloverse::FPoint3>
	{
		const double RawCm = Distance + OffsetM * 100.0;
		if (!bClosedTrack && (RawCm < 0.0 || RawCm > TrackLenCm))
		{
			return std::nullopt;
		}
		const float S2 = Track->Wrap(static_cast<float>(RawCm));
		const FVector P2 = Track->Point(S2, 0.f, 0.f);
		return Veloverse::FPoint3{P2.X / 100.0, P2.Y / 100.0, P2.Z / 100.0};
	};
	auto NextJ = Graph.FindUpcomingJunctionAt({PosCm.X / 100.0, PosCm.Y / 100.0, PosCm.Z / 100.0},
	                                          Tan.X, Tan.Y, SampleAheadM, 200.0);
	if (!NextJ.has_value())
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	// A junction the route ahead doesn't match is offered only at a 1-way finish, where the choice
	// is where to ride on (ContinueAfterFinish); elsewhere the track isn't on these roads.
	const bool bNearFinish =
		!Track->bClosed && Track->Length() - Distance <= (NextJ->DistToJunctionM + 60.0) * 100.0;
	if (!NextJ->bRouteKnown && !bNearFinish)
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	JunctionTurn.Update(std::move(*NextJ));

	// Only branch when the rider deliberately picked a different exit and the route exit is certain.
	if (const auto TurnLeg = JunctionTurn.TurnToExecute(6.0))
	{
		ExecuteJunctionTurn(*TurnLeg);
	}
}

void ARidePawn::ExecuteJunctionTurn(Veloverse::FLeg ChosenLeg)
{
	if (!JunctionTurn.Upcoming.has_value() || !Track)
	{
		return;
	}
	const Veloverse::FTurnOption* Chosen = nullptr;
	for (const Veloverse::FTurnOption& Opt : JunctionTurn.Upcoming->Options)
	{
		if (Opt.OutLeg == ChosenLeg)
		{
			Chosen = &Opt;
			break;
		}
	}
	if (!Chosen)
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const Veloverse::FRoadNetwork& Graph = RoadNetwork();
	const auto Plan = Graph.BranchFrom(JunctionTurn.Upcoming->InLeg, Chosen->OutLeg);
	if (!Plan.has_value())
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const Veloverse::FRouteLine Line = Graph.Line(*Plan);
	if (Line.Points.size() < 2)
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	const FString DestName = UTF8_TO_TCHAR(Chosen->DestName.c_str());
	const FString NewTitle = FString::Printf(TEXT("Turn to %s"), *DestName);
	const FString NewBlurb = FString::Printf(TEXT("Turned at %s toward %s"),
	                                         UTF8_TO_TCHAR(JunctionTurn.Upcoming->NodeName.c_str()), *DestName);
	const FVector CurPosCm = Track->Point(Track->Wrap(static_cast<float>(Distance)), 0.f, 0.f);
	URideTrack* NewTrack = Track->Along(this, Line, Plan->bClosed, NewTitle, NewBlurb);
	if (!NewTrack || NewTrack->Length() <= 0.f)
	{
		JunctionTurn.Clear();
		TurnHover = -1;
		return;
	}
	NewTrack->Weather = Track->Weather;
	// Preserve continuous ridden distance and seamlessly splice onto the exact current position.
	RiddenBefore = Ridden();
	const float NewDistCm = NewTrack->Nearest(CurPosCm);
	StartMetres = NewDistCm / 100.f;
	Distance = static_cast<double>(NewDistCm);
	RideFirstRoute = RideFirstRoute.IsEmpty() ? Track->Title : RideFirstRoute;
	RideRoutes = (RideRoutes.IsEmpty() ? Track->Title : RideRoutes) + TEXT(" → ") + DestName;
	bChangedRoute = true;
	// ActiveRouteIndex, bRouteReversed and ChosenRoute keep naming the route left, so the Routes
	// page still shows it and "Back to the start" goes back to it.
	BranchedTrack = NewTrack;
	Track = NewTrack;
	Segments.Use(*Track, true, CurrentMapId());
	if (Race.Active()) // over for the player: the rest are still on the road being left
	{
		Race.Reset();
		for (FRideCyclistVisual& V : PacerVisuals)
		{
			V.Destroy();
		}
		PacerVisuals.Reset();
	}
	TurnCooldownMetres = Ridden() / 100.0 + 35.0;
	JunctionTurn.Clear();
	TurnHover = -1;
	UE_LOG(LogTemp, Display, TEXT("RIDE junction turn: branched toward %s (%.1f km, %s)"), *DestName,
	       Track->Length() / 100000.f, Track->bClosed ? TEXT("loop") : TEXT("open"));
}

bool ARidePawn::ContinueAfterFinish()
{
	if (!Track || Track->Length() <= 0.f || ContinueFailedOn == FObjectKey(Track))
	{
		return false;
	}
	const Veloverse::FRoadNetwork& Graph = RoadNetwork();
	if (Graph.Roads.empty())
	{
		return false;
	}
	const float CurS = FMath::Clamp(static_cast<float>(Distance), 0.f, Track->Length());
	const FVector CurPosCm = Track->Point(CurS, 0.f, 0.f);
	const FVector PrevCm = Track->Point(FMath::Max(0.f, CurS - 600.f), 0.f, 0.f);
	const FVector Tan = CurPosCm - PrevCm;
	const std::optional<Veloverse::FLeg> Preferred = JunctionTurn.FinishPreferred();
	const auto Plan = Graph.ContinueFrom({CurPosCm.X / 100.0, CurPosCm.Y / 100.0, CurPosCm.Z / 100.0},
	                                     Tan.X, Tan.Y, Preferred);
	// Tried once a track: with no way on (a dead end), the ride finishes at the end as usual.
	ContinueFailedOn = FObjectKey(Track);
	if (!Plan.has_value())
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE 1-way finished (%s): no road on from here"), *Track->Title);
		return false;
	}
	const Veloverse::FRouteLine Line = Graph.Line(*Plan);
	if (Line.Points.size() < 2)
	{
		return false;
	}
	const FString FinishedTitle = Track->Title;
	URideTrack* NewTrack = Track->Along(this, Line, Plan->bClosed, TEXT("Free Ride"),
	                                    FString::Printf(TEXT("Continuing after %s"), *FinishedTitle));
	if (!NewTrack || NewTrack->Length() <= 0.f)
	{
		return false;
	}
	NewTrack->Weather = Track->Weather;
	RiddenBefore = Ridden();
	const float NewDistCm = NewTrack->Nearest(CurPosCm);
	StartMetres = NewDistCm / 100.f;
	Distance = static_cast<double>(NewDistCm);
	// Riding on from a free ride's own end is more of the same: no toast, no new name.
	const bool bWasOffRoute = IsOffRoute();
	if (!bWasOffRoute)
	{
		RideFirstRoute = RideFirstRoute.IsEmpty() ? FinishedTitle : RideFirstRoute;
		RideRoutes = (RideRoutes.IsEmpty() ? FinishedTitle : RideRoutes) + TEXT(" + Free Ride");
	}
	bChangedRoute = true;
	// ActiveRouteIndex, bRouteReversed and ChosenRoute keep naming the route left, so the Routes
	// page still shows it and "Back to the start" goes back to it.
	BranchedTrack = NewTrack;
	Track = NewTrack;
	Segments.Use(*Track, true, CurrentMapId());
	TurnCooldownMetres = Ridden() / 100.0 + 35.0;
	JunctionTurn.Clear();
	TurnHover = -1;
	if (!bWasOffRoute)
	{
		RouteCompleteTitle = FinishedTitle;
		RouteCompleteTimer = 5.5f;
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE 1-way finished (%s): continuing seamlessly on road network (%.1f km)"),
	       *FinishedTitle, Track->Length() / 100000.f);
	return true;
}

void ARidePawn::ResetMotion()
{
	bAudioMoving = false;
	bHeadSet = false;
	bFrameYawSet = false;
	Apex = 0.f;
	Motion = 0.f;
	Sway = 0.f;
	RockAmp = 0.f;
	SmoothFtpRatio = 0.f;
	BikeLiftSm = 0.f;
	BikeJudderSm = 0.f;
	Lean = 0.f;
	SteerCurve = 0.f;
	Steer = 0.f;
	RiderMotion = {};
	RiderRide = {};
	Surge = 0.f;
	LastSpeed = -1.f;
	HeadLiftZ = 0.f;
	HeadJudder = 0.f;
	GazeLead = 0.f;
	PostureZ = 0.f;
	FovBoost = 0.f;
	ChasePull = 0.f;
	ChaseDip = 0.f;
	ChaseLift = 0.f;
	ChaseClear = 0.f;
}

// The ride line's height misses the rendered road's crown, camber and bridge decks by a few cm, so
// the tyres sank into the surface in close shots (5 Dec, the user: "the wheels are in the ground").
// Trace the road mesh (or bare landscape) under both contact patches and lift the bike out of
// whichever sinks deeper. Lifts only, at most 15 cm, eased so a seam never makes it hop.
namespace
{
bool IsSoundDeck(const FString& Name)
{
	return Name == TEXT("EastSound") || Name == TEXT("WestSound");
}

// Whether a trace hit what a bike rides on or beside: the bare landscape, a road or a bridge.
bool IsGround(const UPrimitiveComponent* Comp)
{
	if (const UStaticMeshComponent* SMC = Cast<UStaticMeshComponent>(Comp))
	{
		const UStaticMesh* SM = SMC->GetStaticMesh();
		const FString Name = SM ? SM->GetName() : FString();
		return IsSoundDeck(Name) || Name.Contains(TEXT("road"), ESearchCase::IgnoreCase) ||
		       Name.Contains(TEXT("junction"), ESearchCase::IgnoreCase) ||
		       Name.Contains(TEXT("bridge"), ESearchCase::IgnoreCase);
	}
	return Comp && Comp->GetClass()->GetName().Contains(TEXT("Landscape"));
}

bool IsCover(const UPrimitiveComponent* Comp)
{
	const UStaticMeshComponent* SMC = Cast<UStaticMeshComponent>(Comp);
	const UStaticMesh* SM = SMC ? SMC->GetStaticMesh() : nullptr;
	return IsGround(Comp) || (SM && SM->GetName().Contains(TEXT("tunnel"), ESearchCase::IgnoreCase));
}

// Where a bike Lateral cm off the road's middle is, on the line it rolls along (URideTrack::Smooth):
// the road's points are rounded to 1 cm, and a line through them shook the wheels sideways.
FVector RollingPoint(const URideTrack& On, float Where, float Lateral, float& OutYaw)
{
	FVector P;
	On.Smooth(Where, P, OutYaw);
	const float R = FMath::DegreesToRadians(OutYaw);
	return P + FVector(-FMath::Sin(R) * Lateral, FMath::Cos(R) * Lateral, 0.f);
}

// How far a bike at BikeAt must rise for neither tyre to be under the road, bridge or ground
// below it; unset when the traces find none of them.
TOptional<float> TyreLift(const UWorld* W, const AActor* Ignore, const FVector& BikeAt, const FRotator& Frame)
{
	// Trace complex triangles so curved/sloped road and bridge meshes return their exact surface Z
	// instead of their coarse simple bounding hull.
	FCollisionQueryParams Params(SCENE_QUERY_STAT(TyreGround), true, Ignore);
	bool bHit = false;
	float Lift = -1e6f;
	for (const float X : {RearContactX, FrontContactX})
	{
		const FVector Contact = BikeAt + Frame.RotateVector(FVector(X, 0.f, 0.f));
		FHitResult Hit;
		if (!W->LineTraceSingleByChannel(Hit, Contact + FVector(0.f, 0.f, 60.f),
		                                 Contact - FVector(0.f, 0.f, 40.f), ECC_Visibility, Params))
		{
			continue;
		}
		if (IsGround(Hit.GetComponent()))
		{
			bHit = true;
			Lift = FMath::Max(Lift, static_cast<float>(Hit.ImpactPoint.Z - Contact.Z) + 0.5f);
		}
	}
	return bHit ? TOptional<float>(FMath::Clamp(Lift, -15.f, 25.f)) : TOptional<float>();
}
} // namespace

float ARidePawn::GroundTyres(const FVector& BikeAt, float FrameYaw, float TipDeg, float Dt)
{
	UWorld* W = GetWorld();
	if (!W)
	{
		return GroundLiftSm;
	}
	const float Target = TyreLift(W, this, BikeAt, FRotator(TipDeg, FrameYaw, 0.f)).Get(0.f);
	GroundLiftSm = Dt > 0.f ? FMath::Lerp(GroundLiftSm, Target, 1.f - FMath::Exp(-Dt / 0.1f)) : Target;
	return GroundLiftSm;
}

void ARidePawn::Place()
{
	if (!Track || Track->Length() <= 0.f)
	{
		return; // a level without a ride track (the spikes): BeginPlay has logged it
	}
	// Before the ride the start screen looks out from the woods; riding, the camera is the rider's.
	const URideTrack* On = Track;
	double At = Distance;
	const bool bBackdrop = !bStarted && Backdrop(On, At);
	// Entering/leaving the menu need not change the saved time of day.
	const bool bWantFill = bNightLighting && bStarted && !bBackdrop;
	if (NightFill->IsVisible() != bWantFill)
	{
		NightFill->SetVisibility(bWantFill);
		UE_LOG(LogTemp, Display, TEXT("RIDE night fill %s"), bWantFill ? TEXT("on") : TEXT("off"));
	}
	FString Named;
	const bool bBoardView = !FParse::Value(FCommandLine::Get(), TEXT("RideBackdropIn="), Named);
	if (bBackdrop != bOnBackdrop)
	{
		bOnBackdrop = bBackdrop;
		ResetMotion();
		// The start screen's view keeps the game's exposure; -RideBackdropEv= stops it up or down.
		float Ev = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideBackdropEv="), Ev);
		BackdropEv = bBackdrop ? Ev : 0.f;
		FPostProcessSettings Plain;
		CameraLook(Plain);
		Camera->PostProcessSettings.AutoExposureBias = Plain.AutoExposureBias + BackdropEv + CloudLift + VaelLift;
		// The board's stills were taken with the editor's 90-degree lens; riding, the rider's own.
		if (bBackdrop && bBoardView)
		{
			RiderFov = BaseFov > 0.f ? BaseFov : Camera->FieldOfView;
			Camera->SetFieldOfView(90.f);
		}
		else if (RiderFov > 0.f)
		{
			BaseFov = RiderFov;
			Camera->SetFieldOfView(BaseFov);
			RiderFov = 0.f;
		}
	}
	const float S = On->Wrap(static_cast<float>(At));
	const float Dt = GetWorld() ? GetWorld()->GetDeltaSeconds() : 0.f;
	const ERideView Seen = bStarted && !bBackdrop ? View() : ERideView::Eyes;
	// The road's bend here (radians a metre, right positive), from 3 m either side, and ~18 m ahead.
	const auto CurvatureAt = [On](float Where)
	{
		FVector UnusedPos;
		float BeforeYaw = 0.f, AfterYaw = 0.f;
		On->At(On->Wrap(Where - 300.f), UnusedPos, BeforeYaw);
		On->At(On->Wrap(Where + 300.f), UnusedPos, AfterYaw);
		return FMath::DegreesToRadians(FMath::UnwindDegrees(AfterYaw - BeforeYaw)) / 6.f;
	};
	const float Curve = CurvatureAt(S);
	const float AheadCurve = CurvatureAt(On->Wrap(S + 1800.f));
	const bool bMoves = Moves() && !bBackdrop;
	const bool bMotionOn = bMoves && Profile.MotionLevel() > 0;
	float ApexSlope = 0.f;
	if (Dt > 0.f)
	{
		// Into a bend the rider takes a smooth inside line (up to 28 cm), eased by forward travel
		// distance (18 m constant) rather than wall-clock time so slow climbs never crab-walk, and
		// blending current + 12 m ahead curvature smoothly to avoid S-bend snaps. Disabled when
		// Motion is Off so the bike holds its exact lane line.
		const float Soon = CurvatureAt(On->Wrap(S + 1200.f));
		const float Bend = 0.5f * Curve + 0.5f * Soon;
		const float Want = bMotionOn ? FMath::Clamp(Bend * 1800.f, -28.f, 28.f) : 0.f;
		const float Ds = FMath::Max(Speed, 0.f) * Dt * 100.f;
		const float PrevApex = Apex;
		if (Ds > 0.1f)
		{
			Apex = FMath::Lerp(Apex, Want, 1.f - FMath::Exp(-Ds / 1800.f));
			ApexSlope = FMath::Clamp((Apex - PrevApex) / Ds, -0.08f, 0.08f);
		}
		Motion = FMath::Lerp(Motion, bMoves ? 1.f : 0.f, 1.f - FMath::Exp(-Dt / 0.6f));
	}
	const float PassShift = bBackdrop       ? 0.f
	                        : Race.Active() ? Race.PlayerPassOffsetCm()
	                        : Pacer.Active() ? Pacer.PlayerPassOffsetCm()
	                                         : 0.f;
	// Where the bike and the camera are, on the smooth line.
	const auto Rolling = [On](float Where, float Lateral, float& OutYaw)
	{
		return RollingPoint(*On, Where, Lateral, OutYaw);
	};
	float RoadYawUnused = 0.f;
	const FVector RoadPos = Rolling(S, RideLine(*On, S) + PassShift, RoadYawUnused);
	const FVector Eye = RoadPos + FVector(0.f, 0.f, EyeHeight);
	// Project the instantaneous lateral apex velocity onto Ahead so the bike steers along its true
	// curved trajectory (atan(dApex/ds)) instead of sliding sideways parallel to the road tangent.
	const FVector Ahead = On->Point(
	    On->Wrap(S + LookAhead),
	    RideLine(*On, On->Wrap(S + LookAhead)) + PassShift + ApexSlope * FMath::Min(LookAhead, 600.f), EyeHeight);
	const float Yaw = FMath::RadiansToDegrees(FMath::Atan2(Ahead.Y - Eye.Y, Ahead.X - Eye.X));
	const float Rise = On->Height(On->Wrap(S + GradeSpan)) - On->Height(S);
	float Pitch = FMath::RadiansToDegrees(FMath::Atan2(Rise, GradeSpan)) * 0.6f - 3.f;
	if (bBackdrop && bBoardView)
	{
		// The board's still: straight up the road, as its camera was (30 m ahead, 40 cm lower). The
		// road's own heading, not the board's fixed bearing: the v45 roads bend round the land, and
		// the old bearing pointed the start screen off the tarmac.
		const double Run = FVector::Dist2D(Ahead, Eye);
		Pitch = FMath::RadiansToDegrees(FMath::Atan2(Ahead.Z - Eye.Z - 40.0 * Run / 3000.0, Run));
	}
	const float BikeScale = FMath::Clamp(Profile.BikeSway / 100.f, 0.f, 2.f);
	const float HeadScale = FMath::Clamp(Profile.HeadSway / 100.f, 0.f, 2.f);
	float RawPedalBob = 0.f;
	float RawRoadBob = 0.f;
	float RawRoadJudder = 0.f;
	float RawPedalRock = 0.f;
	float RawRoadRoll = 0.f;
	float RawTurn = 0.f;
	float SteerWeave = 0.f;
	if (Dt > 0.f)
	{
		// Pedalling: match actual trainer cadence smoothly (tau = 0.25s), coasting legs to a stop
		// when watts/cadence drop to zero; on keyboard/sim without a cadence sensor, estimate a
		// realistic cadence from watts and grade rather than a fixed 85 RPM.
		// Note: do NOT gate on bMoves (camera-sway flag, false in Dolly/Steady view), or Dolly
		// forces SmoothCadence=0 and triggers the coasting freehub continuously while pedaling.
		const bool bMoving = bStarted && !bOnBackdrop && !bPaused && !bFinished && Speed > 0.3f;
		float TargetRpm = 0.f;
		if (bMoving)
		{
			if (Reading.CadenceRpm > 1.0)
			{
				TargetRpm = FMath::Clamp(static_cast<float>(Reading.CadenceRpm), 0.f, 140.f);
			}
			else if (Reading.Watts >= 10.0)
			{
				const float EffortRpm = FMath::GetMappedRangeValueClamped(
				    FVector2f(80.f, 360.f), FVector2f(72.f, 96.f), static_cast<float>(Reading.Watts));
				const float ClimbDrop = FMath::GetMappedRangeValueClamped(FVector2f(0.03f, 0.11f), FVector2f(0.f, 14.f), Grade);
				TargetRpm = FMath::Clamp(EffortRpm - ClimbDrop, 55.f, 105.f);
			}
		}
		SmoothCadence = FMath::Lerp(SmoothCadence, TargetRpm, 1.f - FMath::Exp(-Dt / 0.25f));
		if (SmoothCadence < 1.f && TargetRpm == 0.f)
		{
			SmoothCadence = 0.f;
		}
		const float Rpm = SmoothCadence;
		if (!Audio)
		{
			Audio = NewObject<URideAudio>(this);
			Audio->Start(this);
		}
		if (Audio)
		{
			FString StretchName;
			if (Track && !Track->Stretches.IsEmpty())
			{
				const double WrapM = FMath::Fmod(FMath::Max(Distance, 0.0), FMath::Max(Track->Length(), 100.0)) / 100.0;
				StretchName = Track->Stretches[0].Name;
				for (const FRideStretch& Stretch : Track->Stretches)
				{
					if (Stretch.Metres <= WrapM)
					{
						StretchName = Stretch.Name;
					}
				}
			}
			FRideAudioState AState;
			AState.Speed = Speed;
			AState.Watts = static_cast<float>(Reading.Watts);
			AState.Cadence = SmoothCadence;
			AState.ListenerPos = Camera ? Camera->GetComponentLocation() : GetActorLocation();
			AState.ListenerRight = Camera ? Camera->GetRightVector() : GetActorRightVector();
			AState.ListenerForward = Camera ? Camera->GetForwardVector() : GetActorForwardVector();
			AState.AltitudeM = GetActorLocation().Z / 100.f;
			// Detect actual road surface (dirt SM_road_path vs paved asphalt/bridge/trail) via a
			// downward line trace instead of guessing from biome name, so painted asphalt approaches
			// in Vael/Moor stay in the right lane with asphalt tire sound.
			enum class ERoadSurfaceKind : uint8
			{
				Asphalt,
				Dirt,
				Trail,
			};
			// What it found also goes to Found, for the wind on the bridges.
			using EProbe = Veloverse::Bridge::EProbe;
			auto ProbeRoadSurface = [&](const FVector& AtCm, ERoadSurfaceKind Fallback,
			                            EProbe* Found = nullptr) -> ERoadSurfaceKind
			{
				UWorld* W = GetWorld();
				if (!W)
				{
					return Fallback;
				}
				FHitResult Hit;
				FCollisionQueryParams Params(SCENE_QUERY_STAT(RoadSurface), true, this);
				const FVector Start(AtCm.X, AtCm.Y, AtCm.Z + 120.f);
				const FVector End(AtCm.X, AtCm.Y, AtCm.Z - 260.f);
				if (W->LineTraceSingleByChannel(Hit, Start, End, ECC_Visibility, Params))
				{
					if (const UStaticMeshComponent* SMC = Cast<UStaticMeshComponent>(Hit.GetComponent()))
					{
						if (const UStaticMesh* SM = SMC->GetStaticMesh())
						{
							const FString MName = SM->GetName();
							if (IsSoundDeck(MName))
							{
								if (Found)
								{
									*Found = EProbe::Bridge;
								}
								return ERoadSurfaceKind::Asphalt;
							}
							if (Found && MName.Contains(TEXT("road"), ESearchCase::IgnoreCase))
							{
								*Found = MName.Contains(TEXT("road_bridge"), ESearchCase::IgnoreCase) ? EProbe::Bridge
								                                                                      : EProbe::Road;
							}
							else if (Found && MName.Contains(TEXT("junction"), ESearchCase::IgnoreCase))
							{
								*Found = EProbe::Road;
							}
							else if (Found && MName.StartsWith(TEXT("feat_bridge_")) &&
							         !MName.EndsWith(TEXT("pylon")))
							{
								*Found = EProbe::Bridge; // the girder, where the deck has no road on it
							}
							if (MName.Contains(TEXT("road_path"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Dirt;
							}
							if (MName.Contains(TEXT("road_trail"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Trail;
							}
							if (MName.Contains(TEXT("road_asphalt"), ESearchCase::IgnoreCase) ||
							    MName.Contains(TEXT("road_bridge"), ESearchCase::IgnoreCase) ||
							    MName.Contains(TEXT("junction"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Asphalt;
							}
						}
						if (const UMaterialInterface* Mat = SMC->GetMaterial(0))
						{
							const FString MatName = Mat->GetName();
							if (MatName.Contains(TEXT("ClimbPath"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Dirt;
							}
							if (MatName.Contains(TEXT("Trail"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Trail;
							}
							if (MatName.Contains(TEXT("Road"), ESearchCase::IgnoreCase))
							{
								return ERoadSurfaceKind::Asphalt;
							}
						}
					}
				}
				return Fallback;
			};
			const Veloverse::FMapDef& Map = CurrentMap();
			const Veloverse::FRegionFlags HereFlags =
			    Veloverse::Maps::RegionFlagsFor(Map, TCHAR_TO_UTF8(*StretchName));
			const ERoadSurfaceKind BiomeFallback =
			    HereFlags.bOffRoadFallback ? ERoadSurfaceKind::Dirt : ERoadSurfaceKind::Asphalt;
			const FVector BikeRoadCm = Track ? Track->Point(Track->Wrap(static_cast<float>(Distance)), 0.f, 0.f) : GetActorLocation();
			const ERoadSurfaceKind HereSurface = ProbeRoadSurface(BikeRoadCm, BiomeFallback, &AState.Probe);
			AState.Sand = CurrentMapId() == TEXT("harbour_isle")
			                  ? Veloverse::Beach::Cover(BikeRoadCm.X / 100., BikeRoadCm.Y / 100.)
			                  : 0.f;
			AState.bOffRoad = (HereSurface == ERoadSurfaceKind::Dirt);
			RoadGrain = HereSurface == ERoadSurfaceKind::Dirt ? 1.f : HereSurface == ERoadSurfaceKind::Trail ? 0.45f : 0.3f + 0.25f * AState.Sand;
			// Anticipate surface transitions 22 m ahead on the actual road mesh so the rider
			// transitions smoothly between asphalt, concrete trail, and centered dirt paths.
			ERoadSurfaceKind AheadSurface = HereSurface;
			if (Track && Track->Length() > 0.f)
			{
				const FVector AheadCm = Track->Point(Track->Wrap(static_cast<float>(Distance) + 2200.f), 0.f, 0.f);
				AheadSurface = ProbeRoadSurface(AheadCm, HereSurface);
			}
			const bool bWantCenter = (AheadSurface == ERoadSurfaceKind::Dirt);
			const bool bWantTrail = (AheadSurface == ERoadSurfaceKind::Trail);
			if (!bFrameYawSet)
			{
				// Snap immediately on spawn, teleport, or route load so rides begin on the right lane line.
				DirtCenterBlend = (HereSurface == ERoadSurfaceKind::Dirt) ? 1.f : 0.f;
				TrailLaneBlend = (HereSurface == ERoadSurfaceKind::Trail) ? 1.f : 0.f;
			}
			else
			{
				const float TravelCm = FMath::Max(Speed, 0.f) * Dt * 100.f;
				if (TravelCm > 0.1f)
				{
					const float Ease = 1.f - FMath::Exp(-TravelCm / 2800.f);
					DirtCenterBlend = FMath::Lerp(DirtCenterBlend, bWantCenter ? 1.f : 0.f, Ease);
					TrailLaneBlend = FMath::Lerp(TrailLaneBlend, bWantTrail ? 1.f : 0.f, Ease);
				}
			}
			AState.bCoastal = HereFlags.bCoastal;
			if (Track)
			{
				TArray<Veloverse::Surf::FStretch, TInlineAllocator<64>> Sea;
				for (const FRideStretch& Stretch : Track->Stretches)
				{
					Sea.Add({Stretch.Metres, Veloverse::Maps::StretchHasSea(Map, TCHAR_TO_UTF8(*Stretch.Name))});
				}
				const double LengthM = Track->Length() / 100.0;
				const double AtM = FMath::Fmod(FMath::Max(Distance / 100.0, 0.0), FMath::Max(LengthM, 1.0));
				AState.SurfBoundary = Veloverse::Surf::BoundaryGain(Sea.GetData(), Sea.Num(), AtM, LengthM, Track->bClosed);
			}
			AState.bParkOrForest = HereFlags.bForest;
			AState.bHarbour = HereFlags.bHarbour;
			AState.bForest = HereFlags.bForest;
			AState.bMoor = HereFlags.bMoor;
			AState.bDesert = HereFlags.bDesert;
			AState.bActive = bStarted && !bPaused && !bFinished;
			AState.MasterGain = Profile.MasterVolume / 100.f;
			AState.BikeGain = Profile.BikeVolume / 100.f;
			AState.AmbienceGain = Profile.AmbienceVolume / 100.f;
			AState.MusicGain = Profile.MusicVolume / 100.f;
			// The menu loop belongs to the start screen (the backdrop view): it fades out when a
			// ride starts, stays silent through pause and summary, and comes back with a fresh pawn
			// on Restart. Automated stills/tests and bench runs play none of it.
			AState.bMenuMusic = !bStarted;
			// -RideMusic lets an automated test ride play the interface sounds.
			AState.bMusicAllowed = !Automated() || FParse::Param(FCommandLine::Get(), TEXT("RideMusic"));
			if (Workout.Active() && !Workout.Done())
			{
				AState.WorkoutStep = static_cast<int32>(Workout.StepIndex());
				AState.StepLeft = static_cast<float>(Workout.StepLeft());
			}
			AState.RideMetres = Distance / 100.0;
			AState.LapMetres = Track->bClosed ? Track->Length() / 100.0 : 0.0;
			AState.SegmentStarts = Segments.Starts();
			AState.Region = Veloverse::InnerAudio::RegionOf(TCHAR_TO_UTF8(*StretchName));
			AState.DayPart = DayPart;
			AState.SunHigh = SunHigh;
			AState.bInCave = CaveCover > 0.f;
			AState.Rain = AState.bInCave ? 0.f : CurrentRain;
			AState.Wet = CurrentWet;
			// Songbirds by the time of day: a chorus in the morning, the day's calls at midday,
			// fewer in the evening and none once the sun is down. The town has no woodland birds
			// except a brief morning chorus from its park trees (the user, 1 Dec: no bird sounds
			// near the city unless it's morning). And by place (the user, 5 Dec: Frostholm should
			// have "the occasional bird or two"): Greenwood's woods are the songbird country; the
			// heath and the mountains hear fewer, and snow country one call every few minutes,
			// with no dawn chorus.
			{
				const float Up = (DayPart == Veloverse::TimeOfDayNight) ? 0.f : FMath::SmoothStep(-2.f, 4.f, SunHigh);
				const bool bSnow = HereFlags.bSnow;
				const float ByTime = DayPart == 1 ? (bSnow ? 1.f : 1.5f) : DayPart == 3 ? 0.5f : 1.f;
				const float Town = AState.bHarbour ? (DayPart == 1 ? 0.35f : 0.f) : 1.f;
				const float Place = HereFlags.BirdLevel;
				AState.BirdLevel = Up * ByTime * Town * Place;
				AState.WoodsBirdLevel = Up * ByTime * Place;
			}
			// The ear follows the camera, but rotating the chase view must not bend engine pitch.
			auto& Ear = AState.Life.Listener;
			const FVector Right = AState.ListenerRight.GetSafeNormal2D();
			const FVector PositionM = AState.ListenerPos * 0.01;
			Ear.PositionM = {PositionM.X, PositionM.Y, PositionM.Z};
			Ear.RightXY = {Right.X, Right.Y, 0};
			Ear.RiderSpeedMps = Speed;
			const FVector Delta = RoadPos - AudioRiderCm;
			AState.bResetLife = AudioWorld.Get() != GetWorld() || AudioTrack.Get() != Track.Get() || !bAudioMoving ||
			                   Delta.Size() > FMath::Max(500.0, 4000.0 * Dt);
			const auto* AudioPC = GetController<ARidePlayerController>();
			AState.bLifeActive = AState.bActive && !bOnBackdrop && !(AudioPC && AudioPC->InMenu()) && !bRouteLoadSettling;
			if (AState.bLifeActive && !AState.bResetLife && Dt > 1.e-4f && Seen == AudioView &&
			    (AState.ListenerPos - AudioCameraCm - Delta).Size() < 200.0)
			{
				const FVector V = Delta * (0.01 / Dt);
				if (V.Size() < 45.0)
					Ear.VelocityMps = {V.X, V.Y, V.Z};
			}
			AudioWorld = GetWorld();
			AudioTrack = Track.Get();
			AudioRiderCm = RoadPos;
			AudioCameraCm = AState.ListenerPos;
			AudioView = Seen;
			bAudioMoving = AState.bLifeActive;

			UpdateHeadlight(Dt, StretchName);
			UpdateLampLights(Dt);
			UpdateNightSky(Dt);
			if (!WorldLife)
			{
				WorldLife = NewObject<URideWorldLife>(this);
				WorldLife->Init(GetWorld(), this, GetActorLocation());
			}
			if (WorldLife)
			{
				TArray<FVector> OtherRiders;
				OtherRiders.Reserve(PacerVisuals.Num());
				for (const FRideCyclistVisual& V : PacerVisuals)
				{
					if (V.Bike && V.Bike->IsVisible())
					{
						OtherRiders.Add(V.Bike->GetComponentLocation());
					}
				}
				FRideRoadView Road;
				Road.Track = Track;
				Road.DistanceCm = Distance;
				Road.SpeedMps = Speed;
				Road.bShow = bStarted && !bOnBackdrop;
				Road.bRace = Race.Active();
				if (Track)
				{
					const float Here = Track->Wrap(static_cast<float>(Distance));
					Road.PlayerLaneCm = RideLine(*Track, Here) + (PacerActive() ? Pacer.PlayerPassOffsetCm() : 0.f);
				}
				if (PacerActive())
				{
					for (const Veloverse::FPacerRider& R : Pacer.All())
					{
						Road.Others.push_back({Track ? Track->Wrap(static_cast<float>(R.DistanceCm)) / 100.0 : 0.0,
						                       R.LaneCm / 100.0, R.Speed, 1, 0.0, 0.0});
					}
				}
				if (Track && PrGhostVisual.Bike && PrGhostVisual.Bike->IsVisible())
				{
					const double GhostM = Track->Nearest(PrGhostVisual.Bike->GetComponentLocation()) / 100.0;
					Road.Others.push_back({GhostM, PrGhostLaneCm(*Track) / 100.0, Speed, 1, 0.0, 0.0});
				}
				Road.IsPath = [&ProbeRoadSurface, BiomeFallback](const FVector& At)
				{ return ProbeRoadSurface(At, BiomeFallback) == ERoadSurfaceKind::Dirt; };
				const bool bGullZone = HereFlags.bCoastal || HereFlags.bHarbour || HereFlags.bSea;
				WorldLife->Tick(Dt, GetActorLocation(), AState.bCoastal, OtherRiders, Road, bGullZone, AState.Life);
			}
			Audio->Update(Dt, AState);
		}
		if (bRouteLoadSettling && !bPaused)
		{
			RouteLoadElapsed += Dt;
			RouteLoadTimer = RouteLoadDuration;
			if (GrassFlushCountdown == 0 && RouteLoadElapsed >= 1.0f)
			{
				const int64 CurGrass = CountResidentGrass();
				if (CurGrass > 0 && CurGrass == RouteLoadLastGrass)
				{
					RouteLoadStable += Dt;
				}
				else
				{
					RouteLoadStable = 0.f;
					RouteLoadLastGrass = CurGrass;
				}
				if (RouteLoadStable >= 0.45f || (CurGrass == 0 && RouteLoadElapsed >= 2.8f) || RouteLoadElapsed >= 8.0f)
				{
					bRouteLoadSettling = false;
					RouteLoadTimer = 0.65f; // smooth fade-out now that foliage has settled
				}
			}
		}
		else if (RouteLoadTimer > 0.f)
		{
			RouteLoadTimer = FMath::Max(0.f, RouteLoadTimer - Dt);
		}
		if (bMoving && Rpm > 1.f)
		{
			Crank = FMath::Fmod(Crank + 2.f * PI * Rpm / 60.f * Dt, 2.f * PI * 100.f);
		}
		else if (bMoving && bMotionOn && TargetRpm <= 0.f && Speed > 4.f)
		{
			// Coasting: the pedals level at speed, or the outside one down through a hard bend.
			Crank = float(Veloverse::Rider::LevelPedals(Crank, Veloverse::Rider::PedalsLevel(RiderMotion), Dt));
			Crank = float(Veloverse::Rider::OutsidePedalDown(Crank, RiderMotion.Turn.X, Dt));
		}
		// Smoothed FTP-relative effort curve (tau = 1.0s) so raw trainer power noise never jitters
		// bike rock: calm in Zone 1-2 for computer focus, ramping through Tempo/VO2, distinct sprint throw.
		const float RawFtpRatio = bMoving ? FMath::Max(static_cast<float>(Reading.Watts), 0.f) / FMath::Max(Ftp, 100.f) : 0.f;
		SmoothFtpRatio = FMath::Lerp(SmoothFtpRatio, RawFtpRatio, 1.f - FMath::Exp(-Dt / 1.0f));
		const float FtpRatio = SmoothFtpRatio;
		const float Effort = bMoving
		    ? (FtpRatio < 0.75f
		           ? FMath::GetMappedRangeValueClamped(FVector2f(0.f, 0.75f), FVector2f(0.12f, 0.32f), FtpRatio)
		           : FMath::GetMappedRangeValueClamped(FVector2f(0.75f, 1.8f), FVector2f(0.32f, 1.65f), FtpRatio))
		    : 0.f;
		// The pedalling and the road's judder at a base of 60% of what they were before 14 Nov, at the
		// user's request; the rider's settings (Rider: Head sway, Bike sway) scale them separately below.
		const float Strength = 0.6f;
		Sway = FMath::Lerp(Sway, Effort * Strength, 1.f - FMath::Exp(-Dt / 0.8f));
		// The rider's effort by W/kg, rider/README.md's blend: Easy to 1.5, Pedal at 3, Hard from 5;
		// eased over a couple of seconds so a surge doesn't snap the back down.
		const float Wkg = bMoving ? static_cast<float>(Reading.Watts) / FMath::Max(Profile.WeightKg, 30.f) : 0.f;
		const float EffortWant = PinnedEffort >= 0.f ? PinnedEffort
		                   : Wkg < 3.f        ? FMath::GetMappedRangeValueClamped(FVector2f(1.5f, 3.f), FVector2f(0.f, 1.f), Wkg)
		                                      : FMath::GetMappedRangeValueClamped(FVector2f(3.f, 5.f), FVector2f(1.f, 2.f), Wkg);
		RiderEffort = PinnedEffort >= 0.f ? EffortWant : FMath::Lerp(RiderEffort, EffortWant, 1.f - FMath::Exp(-Dt / 1.5f));
		// Rhythmic side-to-side bike rock + small, slightly delayed steering wiggle locked to
		// live trainer cadence (Crank), scaled by pedal torque (85 / Rpm, clamped 0.75..1.45).
		const float TorqueScale = (bMoving && Rpm > 20.f)
		    ? FMath::Clamp(85.f / FMath::Clamp(Rpm, 45.f, 110.f), 0.75f, 1.45f)
		    : 1.f;
		// Zone-aware bike rock & handlebar weave:
		// - Zone 1-2 (<=75% FTP): gentle rock (<=0.34 deg at 85 RPM) — calm for computer focus.
		// - Tempo..VO2 (75-125% FTP): progressive rock (0.34-1.55 deg + climb grade).
		// - Sprint (>125% FTP): distinct out-of-saddle throw (up to 4.5 deg rock, +0.6 deg weave).
		const float ZoneRock = FtpRatio < 0.75f
		    ? FMath::GetMappedRangeValueClamped(FVector2f(0.f, 0.75f), FVector2f(0.f, 0.34f), FtpRatio)
		    : FMath::GetMappedRangeValueClamped(FVector2f(0.75f, 1.25f), FVector2f(0.34f, 1.55f), FtpRatio);
		const float SprintBoost = FMath::GetMappedRangeValueClamped(FVector2f(1.25f, 2.10f), FVector2f(0.f, 2.45f), FtpRatio);
		const float GradeRock = (Grade > 0.03f && FtpRatio > 0.05f)
		    ? FMath::GetMappedRangeValueClamped(FVector2f(0.03f, 0.12f), FVector2f(0.f, 0.95f), Grade) *
		      FMath::Clamp(FtpRatio / 0.85f, 0.f, 1.2f)
		    : 0.f;
		const float RockWant = bMoving
		    ? FMath::Clamp((ZoneRock + GradeRock + SprintBoost) * TorqueScale, 0.f, 4.5f)
		    : 0.f;
		const float RockTau = RockWant > RockAmp ? 0.40f : 0.90f;
		RockAmp = FMath::Lerp(RockAmp, RockWant, 1.f - FMath::Exp(-Dt / RockTau));
		// Subtle slow cadence breath (~8% stroke-to-stroke variation, no Perlin jitter).
		// Phase sync: Crank == 0 has the drive-side (right) crank horizontal forward (3 o'clock,
		// peak right-leg downstroke), so -cos(Crank) leans the bike LEFT away from the pushing
		// right leg and RIGHT away from the pushing left leg.
		const float Breath = 0.92f + 0.08f * FMath::Sin(0.11f * Crank);
		const float PushPhase = -FMath::Cos(Crank);
		RawPedalBob = Sway * 0.65f * Breath * FMath::Abs(PushPhase);
		// Out of the saddle the rider throws the bike further (RiderMotion.h), whatever the torque.
		const float Standing = float(RiderMotion.Stand.Up());
		RawPedalRock = FMath::Lerp(RockAmp, float(RiderMotion.StandRock()), Standing) * Breath * PushPhase;
		// Small, slightly delayed (~0.3 rad) steering wiggle damped by speed (gyroscopic stability:
		// visible when grinding uphill at low speed, rock-steady on fast flats & descents).
		const float SpeedDamp = 1.f / (1.f + FMath::Max(Speed, 0.f) / 8.f);
		const float WeaveAmp = FMath::GetMappedRangeValueClamped(FVector2f(0.f, 4.5f), FVector2f(0.f, 0.85f), RockAmp);
		SteerWeave = FMath::Min(BikeScale, 1.f) * WeaveAmp * SpeedDamp * (-FMath::Cos(Crank - 0.30f));
		RawTurn = 0.f;
		// Subtle tarmac texture only (reduced stochastic roll/bob so the cadence rhythm stays clean).
		const float Rough = Motion * FMath::Clamp(Speed / 8.f, 0.f, 1.4f) * Strength;
		const float Fine = FMath::PerlinNoise1D(S / 60.f), Coarse = FMath::PerlinNoise1D(S / 230.f + 17.f);
		RawRoadBob = Rough * (0.14f * Fine + 0.22f * Coarse);
		RawRoadJudder = Rough * (0.06f * FMath::PerlinNoise1D(S / 60.f + 41.f) + 0.04f * Coarse);
		RawRoadRoll = 0.f;
		// Into a bend: full physical bike corner lean atan(v^2 k / g), up to +-13.5 deg.
		const float LeanWant = bMoves ? FMath::Clamp(FMath::RadiansToDegrees(FMath::Atan(Speed * Speed * Curve / 9.81f)), -13.5f, 13.5f) : 0.f;
		Lean = FMath::Lerp(Lean, LeanWant, 1.f - FMath::Exp(-Dt / 0.35f));
		// Head-tube-corrected steering angle: atan(L * cos(phi) * k / sin(73 deg)), tiny at speed.
		const float CosLean = FMath::Cos(FMath::DegreesToRadians(Lean));
		const float Turning = bMoves ? FMath::Clamp(FMath::RadiansToDegrees(FMath::Atan(0.988f * CosLean * Curve / 0.956f)), -20.f, 20.f) : 0.f;
		SteerCurve = FMath::Lerp(SteerCurve, Turning, 1.f - FMath::Exp(-Dt / 0.35f));
		Steer = FMath::Clamp(SteerCurve + SteerWeave, -21.5f, 21.5f);
		if (!bPaused)
		{
			static constexpr double RiderScale[4] = {0.0, 0.6, 1.0, 1.5}; // the Motion setting
			RiderRide.Dt = Dt;
			RiderRide.Scale = bMotionOn ? RiderScale[Profile.MotionLevel()] : 0.0;
			RiderRide.bGlance = Profile.MotionLevel() == 3;
			RiderRide.Crank = Crank;
			RiderRide.Cadence = SmoothCadence;
			RiderRide.Effort = RiderEffort;
			RiderRide.Speed = Speed;
			RiderRide.CurveSoon = CurvatureAt(On->Wrap(S + Speed * float(Veloverse::Rider::LeanLead) * 100.f));
			RiderRide.CurveExit = AheadCurve;
			RiderRide.Rough = RoadGrain * FMath::Clamp(Speed / 8.f, 0.f, 1.f);
			RiderRide.Power = FMath::Max(static_cast<float>(Reading.Watts), 0.f) / FMath::Max(Ftp, 100.f);
			const bool bErgStep = bErg && Workout.Active() && !Workout.Done() && WorkoutMode == EWorkoutTrainerMode::Erg;
			const TOptional<double> Asked = bErgStep ? WorkoutTarget() : TOptional<double>();
			RiderRide.Target = Asked ? *Asked / FMath::Max(Ftp, 100.f) : -1.0;
			RiderRide.Grade = Grade;
			RiderRide.bAero = Veloverse::Shapes::IsAero(Veloverse::Shapes::Bikes[LookBike]);
			RiderRide.Hold = RideStand.X < 0.f ? 0 : Elapsed >= RideStand.X && Elapsed < RideStand.Y ? 1 : -1;
			RiderRide.bBottle = Bottle != nullptr;
			RiderRide.Ask = 0;
			if (!MomentCues.IsEmpty() && Elapsed >= MomentCues[0].At)
			{
				RiderRide.Ask = MomentCues[0].Ask;
				RiderRide.bAskLeft = MomentCues[0].bLeft;
				MomentCues.RemoveAt(0);
			}
			const bool bWasUp = RiderMotion.Stand.bUp;
			const Veloverse::Rider::FMoments& Moments = RiderMotion.Moments;
			const int32 WasDoing = Moments.Now, WasTimes = Moments.Times;
			const bool bWasGoing = Moments.bGoing;
			RiderMotion.Step(RiderRide);
			if (Moments.Times != WasTimes)
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE %s%s at %.1f s: %.2f x FTP, %.1f km/h, %.1f%%"),
				       ANSI_TO_TCHAR(Moments.Names[Moments.Now]), Moments.bLeft ? TEXT(" left") : TEXT(""), Elapsed,
				       RiderRide.Power, Speed * 3.6f, Grade * 100.f);
			}
			else if (WasDoing != Moments.None && (Moments.Now == Moments.None || (bWasGoing && !Moments.bGoing)))
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE %s %s at %.1f s"), ANSI_TO_TCHAR(Moments.Names[WasDoing]),
				       Moments.Now == Moments.None ? TEXT("over") : TEXT("ending"), Elapsed);
			}
			if (RiderMotion.Stand.bUp != bWasUp)
			{
				static const TCHAR* const Why[5] = {TEXT("seated"), TEXT("sprint"), TEXT("climb"), TEXT("stretch"), TEXT("coast")};
				UE_LOG(LogTemp, Display, TEXT("RIDE %s at %.1f s (%s): %.2f x FTP, %.0f rpm, %.1f%%"),
				       RiderMotion.Stand.bUp ? TEXT("stands") : TEXT("sits"), Elapsed, Why[RiderMotion.Stand.Why],
				       RiderRide.Power, SmoothCadence, Grade * 100.f);
			}
		}
		// A surge tips the head back a little and easing off lets it drop, about half a degree
		// for each m/s gained a second, up to a degree and a half.
		const float Gain = (LastSpeed >= 0.f && !bPaused && Dt > 1e-4f) ? (Speed - LastSpeed) / Dt : 0.f;
		LastSpeed = Speed;
		Surge = FMath::Lerp(Surge, bMoves ? FMath::Clamp(Gain * 0.5f, -1.5f, 1.5f) : 0.f, 1.f - FMath::Exp(-Dt / 0.5f));
		// Low-pass neck suspension (tau = 0.12s) on head vertical lift and road pitch judder.
		const float NeckEase = 1.f - FMath::Exp(-Dt / 0.12f);
		HeadLiftZ = FMath::Lerp(HeadLiftZ, HeadScale * (RawPedalBob + RawRoadBob), NeckEase);
		HeadJudder = FMath::Lerp(HeadJudder, HeadScale * RawRoadJudder, NeckEase);
		// Cockpit anticipatory gaze into upcoming apex (~18 m ahead, +-5.5 deg at 100%, tau = 0.4s)
		// and smooth aero tuck / climb posture (-4 cm tucked, +2 cm on steep climbs, tau = 1.2s).
		const bool bCockpitActive = bMoves && Seen == ERideView::Cockpit;
		const float GazeSpeedScale = FMath::GetMappedRangeValueClamped(FVector2f(1.5f, 5.f), FVector2f(0.f, 1.f), Speed);
		const float GazeWant = bCockpitActive
		    ? FMath::Clamp(HeadScale * FMath::Clamp(AheadCurve * 200.f, -5.5f, 5.5f) * GazeSpeedScale, -8.f, 8.f)
		    : 0.f;
		GazeLead = FMath::Lerp(GazeLead, GazeWant, 1.f - FMath::Exp(-Dt / 0.4f));
		const float AeroSpeed = FMath::GetMappedRangeValueClamped(FVector2f(11.f, 16.f), FVector2f(0.f, 1.f), Speed);
		const float AeroEffort = (Grade < 0.03f && Speed > 6.f)
		    ? FMath::GetMappedRangeValueClamped(FVector2f(1.2f, 2.f), FVector2f(0.f, 0.85f), RiderEffort)
		    : 0.f;
		const float Tuck = FMath::Max(AeroSpeed, AeroEffort);
		const float ClimbUp = Grade > 0.06f
		    ? FMath::GetMappedRangeValueClamped(FVector2f(0.06f, 0.12f), FVector2f(0.f, 1.f), Grade)
		    : 0.f;
		const float PostureWant = bCockpitActive ? (-4.f * Tuck * (1.f - ClimbUp) + 2.f * ClimbUp) : 0.f;
		PostureZ = FMath::Lerp(PostureZ, PostureWant, 1.f - FMath::Exp(-Dt / 1.2f));
		// Auto-lift head gaze when climbing in Over the bars (Cockpit) and Eyes views so the rider
		// looks up the grade instead of down at the tarmac (+0 deg at <=2% to +3.5 deg at >=14%,
		// keeping only the handlebars + computer visible at the bottom edge on the steepest climbs).
		const bool bClimbGazeView = Seen == ERideView::Cockpit || Seen == ERideView::Eyes;
		const float ClimbPitchWant = (bClimbGazeView && Grade > 0.02f)
		    ? FMath::GetMappedRangeValueClamped(FVector2f(0.02f, 0.14f), FVector2f(0.f, 3.5f), Grade)
		    : 0.f;
		ClimbPitch = FMath::Lerp(ClimbPitch, ClimbPitchWant, 1.f - FMath::Exp(-Dt / 0.8f));
		// Speed sense, tau = 0.8 s, scaled by the Motion setting (the user, 1 Dec: "combine it with
		// the motion option"): 0 at <=4 m/s (14 km/h) to 1 at >=16 m/s (58 km/h); none at Off,
		// half at Low, 1.5x at High. Over the bars the view widens, +10 deg at Medium (8 before the
		// user's "increase the longitudinal pan/FOV ... a little", 1 Dec; 6.5 from 7 m/s before that).
		// Behind, the camera mostly drops back, as one that can't quite keep up, and widens less
		// (the user: "it may not even be FOV but just longitudinal distance"), and on a descent it
		// rises and looks down the hill, never more than in full (ChaseCam.h).
		static constexpr float FovScale[4] = {0.f, 0.5f, 1.f, 1.5f};
		const float MotionShare = bMoves ? FovScale[Profile.MotionLevel()] : 0.f;
		const float SpeedSense = bMoves
		    ? FMath::GetMappedRangeValueClamped(FVector2f(4.f, 16.f), FVector2f(0.f, 1.f), Speed)
		        * FovScale[Profile.MotionLevel()]
		    : 0.f;
		const bool bBehind = Seen == ERideView::Chase;
		const Veloverse::Chase::FSpeed BySpeed = Veloverse::Chase::WithSpeed(Speed);
		const float SpeedPull = static_cast<float>(BySpeed.Pull) * MotionShare;
		const float DownShare = FMath::Min(MotionShare, 1.f);
		const Veloverse::Chase::FDescent Down = Veloverse::Chase::OnDescent(
		    -FMath::RadiansToDegrees(FMath::Atan(Grade)), Speed, ChaseBack + SpeedPull);
		const float FovWant = Seen == ERideView::Cockpit ? 10.f * SpeedSense
		    : Seen == ERideView::Chase ? static_cast<float>(BySpeed.Widen) * MotionShare : 0.f;
		const float ViewEase = 1.f - FMath::Exp(-Dt / 0.8f);
		ChasePull = FMath::Lerp(ChasePull, bBehind ? SpeedPull + static_cast<float>(Down.Pull) * DownShare : 0.f, ViewEase);
		ChaseDip = FMath::Lerp(ChaseDip, bBehind ? static_cast<float>(Down.Tilt) * DownShare : 0.f, ViewEase);
		ChaseLift = FMath::Lerp(ChaseLift, bBehind ? static_cast<float>(Down.Lift) * DownShare : 0.f, ViewEase);
		FovBoost = Seen == ERideView::Steady ? 0.f : FMath::Lerp(FovBoost, FovWant, 1.f - FMath::Exp(-Dt / 0.8f));
	}
	else
	{
		LastSpeed = Speed;
	}
	const FRotator Road(Pitch, Yaw, 0.f);
	if (!bHeadSet || Dt <= 0.f)
	{
		Head = Road;
		ChaseYaw = Road.Yaw;
		bHeadSet = true;
	}
	else
	{
		// A tenth of a second's lag: enough to round the kinks off, too little to swing wide on a
		// bend. Frame-rate independent, so a slow frame doesn't jerk the view.
		const float Ease = 1.f - FMath::Exp(-Dt / 0.1f);
		Head = FMath::Lerp(Head, Head + (Road - Head).GetNormalized(), Ease);
		Head.Normalize();
		if (bMotionOn)
		{
			const float ChaseEase = 1.f - FMath::Exp(-Dt / 0.25f);
			ChaseYaw = FMath::UnwindDegrees(ChaseYaw + FMath::UnwindDegrees(Head.Yaw - ChaseYaw) * ChaseEase);
		}
		else
		{
			ChaseYaw = Head.Yaw;
		}
	}
	if (!bBackdrop)
	{
		const float AppliedFov = Seen == ERideView::Steady ? BaseFov : FMath::Clamp(BaseFov + FovBoost, 30.f, 120.f);
		if (!FMath::IsNearlyEqual(Camera->FieldOfView, AppliedFov, 1e-4f))
		{
			Camera->SetFieldOfView(AppliedFov);
		}
	}
	// Over the bars rides the Blender bike when it's imported, else make_bike.py's front end.
	const bool bParts = BikeParts.Num() > 0;
	const bool bShowBike = Seen == ERideView::Chase || (Seen == ERideView::Cockpit && bParts);
	Cockpit->SetVisibility(Seen == ERideView::Cockpit && !bParts);
	Bike->SetVisibility(bShowBike, true);
	const bool bShowComputer = bShowBike && Profile.bBikeComputer;
	if (BikeParts.Num() > 2 && BikeParts[2])
	{
		BikeParts[2]->SetVisibility(bShowComputer);
	}
	if (BikeScreen)
	{
		BikeScreen->SetVisibility(bShowComputer && (Seen == ERideView::Cockpit || VRCamera != nullptr));
	}
	if (Headlight)
	{
		Headlight->SetVisibility(HeadlightAlpha > 0.01f);
	}
	if (VRCamera)
	{
		Bike->SetCastShadow(false);
		for (UStaticMeshComponent* Part : BikeParts)
		{
			if (Part)
			{
				Part->SetCastShadow(false);
			}
		}
		if (BottleCage) BottleCage->SetCastShadow(false);
		if (Bottle) Bottle->SetCastShadow(false);
		if (Cockpit) Cockpit->SetCastShadow(false);
	}
	if (RiderBody)
	{
		// Over the bars the camera is in the rider's back: the body only throws its shadow there.
		RiderBody->SetVisibility(!VRCamera && Seen == ERideView::Chase);
		RiderBody->SetCastHiddenShadow(!VRCamera && Seen == ERideView::Cockpit && bParts);
		if (VRCamera)
		{
			RiderBody->SetCastShadow(false);
		}
	}
	if (RiderArms)
	{
		RiderArms->SetVisibility(Seen == ERideView::Cockpit && bParts && ArmsTilt >= 0.f);
		if (VRCamera)
		{
			RiderArms->SetCastShadow(false);
		}
	}
	if (bDrone && !VRCamera)
	{
		if (Bike) Bike->SetVisibility(false, true);
		if (Cockpit) Cockpit->SetVisibility(false);
		if (RiderBody) RiderBody->SetVisibility(false);
		if (RiderArms) RiderArms->SetVisibility(false);
		if (BikeScreen) BikeScreen->SetVisibility(false);
		const float Fps = FApp::GetFixedDeltaTime() > 1e-4 ? static_cast<float>(1.0 / FApp::GetFixedDeltaTime()) : 30.f;
		const float DelayFrames = FMath::Max(0.f, DroneDelay) * Fps;
		const float MoveSpan = FMath::Max(1.f, static_cast<float>(ClipFrames - 1) - DelayFrames);
		const float RawU = (Elapsed < ClipStart + DroneDelay)
		                       ? 0.f
		                       : FMath::Clamp((static_cast<float>(ClipFrame) - DelayFrames) / MoveSpan, 0.f, 1.f);
		// Gentle ease-in-out cubic so camera moves feel like a real cinema drone/dolly.
		const float U = RawU * RawU * (3.f - 2.f * RawU);
		const FVector DEye = FMath::Lerp(DroneEye0, DroneEye1, U);
		const FVector DTgt = FMath::Lerp(DroneTgt0, DroneTgt1, U);
		const FRotator DRot = (DTgt - DEye).Rotation();
		SetActorLocationAndRotation(DEye, FRotator(DRot.Pitch, DRot.Yaw, 0.f));
		return;
	}
	if (Seen == ERideView::Steady)
	{
		// Dolly/Trolley stays rock-steady along the smooth road spline with level horizon (Roll = 0)
		// and zero BikeSway, pedal rock, cornering roll, road judder, pedal bob, or surge.
		const FRotator SteadyRot(FMath::Clamp(Head.Pitch + LookPitch, -89.f, 89.f), Head.Yaw + LookYaw, 0.f);
		SetActorLocationAndRotation(Eye, SteadyRot);
		Bike->SetWorldLocationAndRotation(RoadPos, Head.Quaternion());
		return;
	}
	// Bike chassis physics (scaled by Profile.BikeSway / 100.f), low-passed (tau = 0.05s) so 17 Hz
	// road noise doesn't buzz the handlebars against the neck-damped camera.
	const float BodyEase = Dt > 0.f ? (1.f - FMath::Exp(-Dt / 0.05f)) : 1.f;
	// Keep the bike's tires planted on the road (subtle surface texture only; no vertical pedal bounce).
	BikeLiftSm = FMath::Lerp(BikeLiftSm, BikeScale * RawRoadBob, BodyEase);
	BikeJudderSm = FMath::Lerp(BikeJudderSm, BikeScale * RawRoadJudder, BodyEase);
	const float BikeLiftZ = BikeLiftSm;
	const float BikeJudder = BikeJudderSm;
	const float BikeLean = BikeScale * Lean;
	const float RockMost = 5.f + 5.f * float(RiderMotion.Stand.Up());
	const float BikeRock = FMath::Clamp(BikeScale * (RawPedalRock + RawRoadRoll), -RockMost, RockMost);
	const float BikeRoll = FMath::Clamp(BikeLean + BikeRock, -22.f, 22.f);
	if (!bPaused)
	{
		RiderRide.BikeRoll = BikeRoll;
		RiderRide.Rock = BikeRock;
	}
	// Head transfer function (scaled by Profile.HeadSway / 100.f): vestibular horizon stabilization
	// (~27% of bike roll, capped at +-3.5 deg) + neck-filtered vertical lift/judder + surge.
	const float HeadSurgePitch = HeadScale * Surge;
	const float HeadTurn = HeadScale * RawTurn;
	const float SurgeNorm = FMath::Clamp(Surge / 1.5f, -1.f, 1.f);
	const float HeadSurgeOffset = -HeadScale * 2.5f * SurgeNorm;
	const float ChaseSurgeOffset = -18.f * SurgeNorm;
	// The head rolls no further out of the saddle: half the rock, as the bike rocks twice as far.
	const float HeadRock = 1.f - 0.5f * float(RiderMotion.Stand.Up());
	const float RawHeadRollSrc = Seen == ERideView::Eyes ? (Lean + HeadRock * RawPedalRock + RawRoadRoll)
	                                                     : BikeRoll - (1.f - HeadRock) * BikeRock;
	const float HeadRoll = FMath::Clamp(HeadScale * 0.27f * RawHeadRollSrc, -3.5f, 3.5f);
	const FVector ForwardRoad = FRotator(0.f, Head.Yaw, 0.f).Vector();
	const FVector RightRoad = FVector(-ForwardRoad.Y, ForwardRoad.X, 0.f);
	// True road grade pitch at the bike so the front wheel never dips into the tarmac.
	const float Tip = FMath::RadiansToDegrees(FMath::Atan2(On->Height(On->Wrap(S + 100.f)) - On->Height(On->Wrap(S - 100.f)), 200.f));
	// The frame points the way its rear wheel rolls: the heading of the same smooth line the rear
	// contact patch is on, plus the angle of the shift across the lane. They come from one curve and
	// nothing lags, so the rear wheel neither slides sideways nor drags round a bend. (It was a
	// heading over 10 m, eased, above a contact patch that shook with the road's points.)
	const float SRear = On->Wrap(S + RearContactX);
	float RearRoadYaw = 0.f;
	const FVector RearTrack = Rolling(SRear, RideLine(*On, SRear) + PassShift, RearRoadYaw);
	const float FrameYaw = FRotator::NormalizeAxis(RearRoadYaw + FMath::RadiansToDegrees(FMath::Atan(ApexSlope)));
	// The view over the bars turns with the frame, eased: what is left of the rounding in the
	// heading, about 0.03 degrees, is nothing on the bike but a pixel of shake across the whole view.
	const float FrameTurn = FRotator::NormalizeAxis(FrameYaw - SmoothFrameYaw);
	const float VRPoseDt = bFrameYawSet ? Dt : 0.f; // snap after spawn/route changes
	SmoothFrameYaw = bFrameYawSet && Dt > 0.f
	    ? FRotator::NormalizeAxis(SmoothFrameYaw + FrameTurn * (1.f - FMath::Exp(-Dt / 0.08f)))
	    : FrameYaw;
	bFrameYawSet = true;
	FVector BikeAt = RearTrack - FRotator(0.f, FrameYaw, 0.f).RotateVector(FVector(RearContactX, 0.f, 0.f));
	// Road mesh top sits 2 cm below Track->Centre on asphalt (road_mesh.section) and an extra
	// 2 cm lower on dirt paths (make_world_level.PATH_SINK): ground the tires flush so the bike's
	// shadow never detaches on dirt or tarmac.
	const float SurfaceDropCm = 2.0f + 2.0f * DirtCenterBlend;
	BikeAt.Z = RoadPos.Z - SurfaceDropCm;
	const float TyreLift = GroundTyres(BikeAt, FrameYaw, Tip, Dt);
	if (VRCamera)
	{
		PlaceRideVR(RoadPos, BikeAt, SmoothFrameYaw, Tip, BikeRoll, TyreLift, VRPoseDt);
		return;
	}
	BikeAt.Z += TyreLift;
	if (Seen != ERideView::Chase)
	{
		const FQuat BikeQuat = FRotator(Tip + BikeJudder, FrameYaw, BikeRoll).Quaternion();
		// Suppress high-frequency head judder, gaze lead, turn, and roll during Free Look so
		// mouse panning stays silky smooth and never fights the user's aim.
		const float FreeScale = bFreeLook ? 0.f : 1.f;
		const float ViewGaze = (Seen == ERideView::Cockpit && !bFreeLook) ? GazeLead : 0.f;
		// Over the bars, anchor camera yaw to the frame's + ViewGaze so the bars never look crabbed
		// relative to the road ahead in tight bends.
		const float ViewBaseYaw = (Seen == ERideView::Cockpit && bParts) ? SmoothFrameYaw : Head.Yaw;
		const FQuat HeadQuat =
		    FRotator(Head.Pitch + FreeScale * (ClimbPitch + HeadSurgePitch + HeadJudder),
		             ViewBaseYaw + ViewGaze + FreeScale * HeadTurn, FreeScale * HeadRoll)
		        .Quaternion();
		// Out of the saddle the eye rises, moves ahead and looks a little further down.
		const Veloverse::Rider::FOffsets Stood =
		    Seen == ERideView::Cockpit ? RiderMotion.Offsets(RiderRide) : Veloverse::Rider::FOffsets();
		const FQuat CamQuat =
		    HeadQuat * FRotator(LookPitch + CockpitTilt - float(Stood.EyeTip), LookYaw + float(Stood.EyeYaw), 0.f).Quaternion();
		if (Seen == ERideView::Cockpit && bParts)
		{
			// Bike leans, rocks, bounces, and judders on the road under BikeSway; camera stays
			// horizon-stabilized, neck-damped (tau = 0.12s), and looks ahead into corners.
			// Move the Camera (RootComponent) BEFORE Bike so UpdateChildTransforms never re-dirties
			// Bike/BikeParts after PoseBike() on the same frame.
			// The bike hangs forward from its rear contact patch on the ridden line (BikeAt above),
			// so the back no longer swings out as it did when it yawed about RoadPos (1 Dec QA).
			const FVector CameraInBike = PartsOrigin + CockpitCamera + FVector(Stood.Eye.X, Stood.Eye.Y, Stood.Eye.Z + PostureZ);
			// The eye rides the bike's corner lean but not its pedal rock: rocking about the tyre
			// swung the eye ~7 cm sideways each stroke, which read as nauseating lateral sway (the
			// user, 1 Dec). The bars and frame still rock beneath the view.
			const FQuat EyeFrame = FRotator(Tip + BikeJudder, FrameYaw, FMath::Clamp(BikeLean, -22.f, 22.f)).Quaternion();
			const FVector CamPos = BikeAt + EyeFrame.RotateVector(CameraInBike) +
			                       FVector(0.f, 0.f, HeadLiftZ) + ForwardRoad * (FreeScale * HeadSurgeOffset);
			SetActorLocationAndRotation(CamPos, CamQuat.Rotator());
			Bike->SetWorldLocationAndRotation(BikeAt + FVector(0.f, 0.f, BikeLiftZ), BikeQuat);
			PoseBike();
			return;
		}
		if (Seen == ERideView::Cockpit)
		{
			// Legacy SM_Cockpit fallback: mesh origin is at the rider's eyes, placed in the bike's
			// leaning/rocking frame while the camera applies horizon stabilization and neck suspension.
			const FVector BikeOriginWorld = Eye + FVector(0.f, 0.f, BikeLiftZ);
			const FVector CamPos = Eye + FVector(0.f, 0.f, HeadLiftZ + PostureZ) +
			                       BikeQuat.RotateVector(CockpitEye) + ForwardRoad * HeadSurgeOffset;
			SetActorLocationAndRotation(CamPos, CamQuat.Rotator());
			Cockpit->SetRelativeLocationAndRotation(CamQuat.Inverse().RotateVector(BikeOriginWorld - CamPos),
			                                        CamQuat.Inverse() * BikeQuat);
			return;
		}
		// First-person eyes without bike geometry, looking CockpitTilt below road grade.
		const FVector CamPos = Eye + FVector(0.f, 0.f, HeadLiftZ) + ForwardRoad * HeadSurgeOffset;
		SetActorLocationAndRotation(CamPos, CamQuat.Rotator());
		Bike->SetWorldLocationAndRotation(RoadPos + FVector(0.f, 0.f, BikeLiftZ), BikeQuat);
		return;
	}
	// Behind: the bike on the road under the rider, leaning into the bend and tipped with the grade,
	// while the chase camera uses spring-damped yaw lag (tau = 0.25s), smooth Aim without vertical
	// road judder, subtle lateral Lean offset, and longitudinal surge lag.
	const float ChaseBaseYaw = bFreeLook ? Head.Yaw : ChaseYaw;
	const FRotator ChaseLook(Head.Pitch * ChaseGrade + LookPitch + ChaseTilt - ChaseDip, ChaseBaseYaw + LookYaw, 0.f);
	const FVector Aim = RoadPos + FVector(0.f, 0.f, ChaseAim + ChaseLift) +
	                    RightRoad * (bFreeLook ? 0.f : FMath::Clamp(BikeLean * 1.5f, -25.f, 25.f));
	FVector Back = Aim - ChaseLook.Vector() * (ChaseBack + ChasePull) + ForwardRoad * (bFreeLook ? 0.f : ChaseSurgeOffset);
	// Off a bank or a hump behind the bike: eased up to a clear height, and never lower than the least.
	float GroundOver = -1e6f; // the ground over the camera; far below when there is none near
	FHitResult Under;
	FCollisionQueryParams UnderParams(SCENE_QUERY_STAT(ChaseGround), true, this);
	if (GetWorld()->LineTraceSingleByChannel(Under, Back + FVector(0.f, 0.f, 120.f), Back - FVector(0.f, 0.f, 150.f),
	                                         ECC_Visibility, UnderParams) &&
	    IsGround(Under.GetComponent()))
	{
		GroundOver = static_cast<float>(Under.ImpactPoint.Z - Back.Z);
	}
	const float ClearWant = FMath::Max(GroundOver + static_cast<float>(Veloverse::Chase::Clear), 0.f);
	ChaseClear = Dt > 0.f ? FMath::Lerp(ChaseClear, ClearWant, 1.f - FMath::Exp(-Dt / 0.25f)) : ClearWant;
	Back.Z += FMath::Max3(ChaseClear, GroundOver + static_cast<float>(Veloverse::Chase::ClearLeast), 0.f);
	// Free look can swing the full chase boom sideways into either haunch.
	// Sweep this component directly: the ground trace ignores the pawn owner.
	if (CaveShell.IsValid())
	{
		FHitResult Wall;
		if (CaveShell->SweepComponent(Wall, Aim, Back, FQuat::Identity, FCollisionShape::MakeSphere(35.f), true))
			Back = Wall.Location;
	}
	SetActorLocationAndRotation(Back, ChaseLook);
	// GroundTyres() already places BikeAt.Z flush (+0.5 cm) on the complex road/bridge triangle.
	Bike->SetWorldLocationAndRotation(BikeAt, FRotator(Tip + BikeJudder, FrameYaw, BikeRoll));
	PoseBike();
	if (CineMode != 0)
	{
		FVector CamPos;
		if (CineMode == 2)
		{
			if (!bCineAnchored && Elapsed >= FMath::Max(0.2f, ClipStart - 0.1f))
			{
				bCineAnchored = true;
				CineAnchor = RoadPos + ForwardRoad * CineOffset.X + RightRoad * CineOffset.Y +
				             FVector(0.f, 0.f, CineOffset.Z);
			}
			CamPos = bCineAnchored
			             ? CineAnchor
			             : (RoadPos + ForwardRoad * CineOffset.X + RightRoad * CineOffset.Y +
			                FVector(0.f, 0.f, CineOffset.Z));
		}
		else
		{
			CamPos = RoadPos + ForwardRoad * CineOffset.X + RightRoad * CineOffset.Y +
			         FVector(0.f, 0.f, CineOffset.Z);
		}
		const FVector Tgt = RoadPos + FVector(0.f, 0.f, CineLookZ);
		const FRotator CRot = (Tgt - CamPos).Rotation();
		SetActorLocationAndRotation(CamPos, FRotator(CRot.Pitch, CRot.Yaw, 0.f));
		if (CineFov > 10.f && Camera)
		{
			Camera->SetFieldOfView(CineFov);
		}
	}
}

namespace
{
// The Blender bike's parts, as bike/README.md names them, and the pivots its moving ones turn
// about, in cm in the bike's frame: the ground under the bottom bracket, +X ahead, the drive side +Y.
enum EBikePart { BikeFrame, BikeFork, BikeComputer, BikeWheelFront, BikeWheelRear, BikeCranks, BikePedalL, BikePedalR, BikeChain, PartCount };
const TCHAR* const BikePartNames[PartCount] = {
	TEXT("Frame"), TEXT("Fork"), TEXT("Computer"), TEXT("WheelFront"), TEXT("WheelRear"),
	TEXT("Cranks"), TEXT("PedalL"), TEXT("PedalR"), TEXT("Chain")};

} // namespace

// The player's view's last auto-exposure (scene luminance to display), read on the game thread as
// each frame's views are set up. Scene captures (the Kit studio) are skipped.
class FExposureWatch : public FSceneViewExtensionBase
{
public:
	explicit FExposureWatch(const FAutoRegister& Register) : FSceneViewExtensionBase(Register) {}
	virtual void SetupView(FSceneViewFamily&, FSceneView& View) override
	{
		if (!View.bIsSceneCapture && View.State)
		{
			const float E = View.State->GetLastEyeAdaptationExposure();
			if (E > 0.f)
			{
				Exposure.store(E, std::memory_order_relaxed);
			}
		}
	}
	float Get() const { return Exposure.load(std::memory_order_relaxed); }

private:
	std::atomic<float> Exposure{0.f};
};

namespace
{

// World-space live GPS cycling computer display rendered onto BikeScreen (200x280 Slate widget).
class SBikeComputerWidget : public SCompoundWidget
{
public:
	SLATE_BEGIN_ARGS(SBikeComputerWidget) {}
		SLATE_ARGUMENT(TWeakObjectPtr<ARidePawn>, Pawn)
	SLATE_END_ARGS()

	void Construct(const FArguments& Args) { PawnPtr = Args._Pawn; }
	virtual FVector2D ComputeDesiredSize(float) const override { return FVector2D(200.f, 280.f); }

	virtual int32 OnPaint(const FPaintArgs&, const FGeometry& Geo, const FSlateRect&, FSlateWindowElementList& Out,
	                      int32 Layer, const FWidgetStyle&, bool) const override
	{
		const ARidePawn* R = PawnPtr.Get();
		if (!R)
		{
			return Layer;
		}
		namespace U = Veloverse::Units;
		using VeloversePaint::EAlign;
		using VeloversePaint::FPainter;
		using VeloversePaint::Hex;
		const FPainter P(Geo, Out, Layer, 1.f);
		constexpr float W = 200.f, H = 280.f;
		Sample(*R);
		const FLinearColor Bg(0.0015f, 0.002f, 0.003f, 1.f);
		const FLinearColor Card(0.006f, 0.008f, 0.012f, 1.f);
		const FLinearColor Ink(0.95f, 0.96f, 0.98f, 1.f);
		const FLinearColor Muted(0.55f, 0.60f, 0.68f, 1.f);
		const int32 ZoneIdx = Shown.Zone;
		static constexpr uint32 ZoneHex[7] = {0x94A3B8, 0x38BDF8, 0x34D399, 0xFBBF24, 0xFB923C, 0xF87171, 0xC084FC};
		const FLinearColor ZoneCol = Hex(ZoneHex[ZoneIdx]);

		P.Rect(0.f, 0.f, W, H, Bg);

		// Structured workout head-unit screens (in-block and 5-second next-block countdown).
		if (R->Workout.Active() && !R->Workout.Done())
		{
			const Veloverse::FWorkoutPlayer& Player = R->Workout;
			const Veloverse::FWorkout& Plan = Player.Workout();
			const Veloverse::FWorkoutStep* Step = Player.Step();
			if (Step)
			{
				const Veloverse::FWorkoutStep* Next = Player.NextStep();
				const double Scale = 1.0 + R->WorkoutBias;
				const double Left = Player.StepLeft();
				const TOptional<double> Target = R->WorkoutTarget();
				auto StepName = [](const Veloverse::FWorkoutStep& S)
				{ return S.Label.empty() ? FString(TEXT("BLOCK")) : FString(UTF8_TO_TCHAR(S.Label.c_str())).ToUpper(); };
				auto StepCol = [&](const Veloverse::FWorkoutStep& S)
				{
					if (S.bFree)
					{
						return Ink;
					}
					const int32 Z = FMath::Clamp(R->Zone(static_cast<float>(S.Start * Scale * R->Ftp)), 0, 6);
					return Hex(ZoneHex[Z]);
				};
				auto FmtClock = [](double Sec)
				{
					const int32 S = FMath::Max(0, FMath::CeilToInt(Sec));
					return FString::Printf(TEXT("%d:%02d"), S / 60, S % 60);
				};
				const FLinearColor DivCol(1.f, 1.f, 1.f, 0.14f);

				// 5-second countdown screen before the next block begins.
				if (Next && Left <= 5.0)
				{
					const FLinearColor NextCol = StepCol(*Next);
					P.Border(2.f, 2.f, W - 4.f, H - 4.f, 12.f, NextCol, 4.f);
					P.Text(14.f, 28.f, StepName(*Step), P.Font("Bold", 12.f, 0.10f), Muted);
					P.Digits(W - 14.f, 28.f, FmtClock(Left), P.Font("Bold", 13.f), NextCol, EAlign::Right);
					P.Rect(12.f, 38.f, W - 24.f, 1.f, DivCol);

					P.Text(W * 0.5f, 66.f, FString::Printf(TEXT("NEXT · %s IN"), *StepName(*Next)),
					       P.Font("Bold", 11.f, 0.12f), Muted, EAlign::Centre);
					const int32 SecLeft = FMath::Clamp(FMath::CeilToInt(Left), 1, 5);
					P.Digits(W * 0.5f, 162.f, FString::Printf(TEXT("%d"), SecLeft), P.Font("Black", 96.f), NextCol,
					         EAlign::Centre);

					P.Rect(12.f, 194.f, W - 24.f, 1.f, DivCol);
					P.Rect(W * 0.5f, 202.f, 1.f, 66.f, DivCol);
					const FString NextTgt = Next->bFree
					                            ? FString(TEXT("FREE"))
					                            : FString::Printf(TEXT("%.0f"), Next->Start * Scale * R->Ftp);
					P.Text(W * 0.25f, 218.f, TEXT("TARGET"), P.Font("Bold", 10.f, 0.12f), Muted, EAlign::Centre);
					P.Digits(W * 0.25f, 254.f, NextTgt, P.Font("Bold", 30.f), Ink, EAlign::Centre);
					P.Text(W * 0.75f, 218.f, TEXT("FOR"), P.Font("Bold", 10.f, 0.12f), Muted, EAlign::Centre);
					P.Digits(W * 0.75f, 254.f, FmtClock(Next->Seconds), P.Font("Bold", 30.f), Ink, EAlign::Centre);
					return Layer + 10;
				}

				// Standard in-block workout screen.
				const FLinearColor CurCol = StepCol(*Step);
				const FLinearColor DarkInk(0.02f, 0.03f, 0.04f, 1.f);
				P.Rect(0.f, 0.f, W, 36.f, CurCol);
				P.Text(12.f, 24.f, StepName(*Step), P.Font("Black", 12.f, 0.10f), DarkInk);
				P.Digits(W - 12.f, 24.f, FmtClock(Left), P.Font("Black", 13.f), DarkInk, EAlign::Right);

				P.Text(W * 0.5f, 58.f, TEXT("TARGET"), P.Font("Bold", 11.f, 0.14f), Muted, EAlign::Centre);
				const FString TgtStr = Target ? FString::Printf(TEXT("%.0f"), *Target) : FString(TEXT("FREE"));
				P.Digits(W * 0.5f, 126.f, TgtStr, P.Font("Black", Target ? 68.f : 42.f, -0.02f), Ink, EAlign::Centre);

				P.Rect(12.f, 144.f, W - 24.f, 1.f, DivCol);
				const double Off = (Target && *Target > 1.0 && Shown.bPower) ? Shown.Watts / static_cast<double>(*Target) - 1.0 : 0.0;
				const FLinearColor WattsCol = !Target                        ? Ink
				                              : FMath::Abs(Off) <= 0.04      ? Hex(0x7FD69A)
				                              : Off < 0.0                    ? Hex(0xF7D046)
				                                                             : Hex(0xFF9A3C);
				// Power and cadence against the block, then the rider's own stats in one row (three fit;
				// cadence is already above).
				P.Rect(W * 0.5f, 150.f, 1.f, 42.f, DivCol);
				P.Text(W * 0.25f, 160.f, PowerLabel(*R), P.Font("Bold", 10.f, 0.12f), Muted, EAlign::Centre);
				P.Digits(W * 0.25f, 189.f, PowerText(), P.Font("Bold", 30.f), WattsCol, EAlign::Centre);
				P.Text(W * 0.75f, 160.f, TEXT("RPM"), P.Font("Bold", 10.f, 0.12f), Muted, EAlign::Centre);
				P.Digits(W * 0.75f, 189.f, FString::Printf(TEXT("%d"), Shown.Rpm), P.Font("Bold", 30.f), Ink,
				         EAlign::Centre);
				P.Rect(12.f, 197.f, W - 24.f, 1.f, DivCol);
				TArray<int32, TInlineAllocator<4>> Picked;
				for (int32 I = 0; I < Veloverse::PanelSlotCount && Picked.Num() < 3; ++I)
				{
					const Veloverse::EPanelStat Stat = R->Profile.Panel[I];
					if (Stat != Veloverse::EPanelStat::Empty && Stat != Veloverse::EPanelStat::Cadence)
					{
						Picked.Add(I);
					}
				}
				for (int32 I = 0; I < Picked.Num(); ++I)
				{
					const VeloversePanel::FShownStat& Stat = Shown.Stats[Picked[I]];
					const float Mid = W * (I + 0.5f) / Picked.Num();
					const FSlateFontInfo LabelFont = P.Font("Bold", 9.f, 0.04f);
					P.Text(Mid, 209.f, P.Fit(Stat.Label, LabelFont, W / Picked.Num() - 4.f), LabelFont, Muted,
					       EAlign::Centre);
					P.Digits(Mid, 229.f, Stat.Number, P.Font("Bold", 20.f), StatColour(R->Profile.Panel[Picked[I]], Ink),
					         EAlign::Centre);
				}
				P.Rect(12.f, 236.f, W - 24.f, 1.f, DivCol);

				// Mini zone-coloured workout profile across the bottom with white playhead.
				const double Total = FMath::Max(Plan.Seconds(), 1.0);
				double Peak = 1.1;
				for (const Veloverse::FWorkoutStep& S : Plan.Steps)
				{
					Peak = FMath::Max(Peak, FMath::Max(S.Start, S.End));
				}
				const float Px0 = 12.f, Pw = W - 24.f, Foot = H - 10.f, Room = 24.f, Col = 2.f;
				size_t SIdx = 0;
				double StepStart = 0.0;
				for (float Bx = 0.f; Bx < Pw; Bx += Col)
				{
					const double T = (Bx + Col * 0.5f) / Pw * Total;
					while (SIdx + 1 < Plan.Steps.size() && T >= StepStart + Plan.Steps[SIdx].Seconds)
					{
						StepStart += Plan.Steps[SIdx].Seconds;
						++SIdx;
					}
					const Veloverse::FWorkoutStep& S = Plan.Steps[SIdx];
					const double Share = S.bFree ? 0.5 : S.At(T - StepStart);
					const float Bar = FMath::Max(3.f, static_cast<float>(Share / Peak) * Room);
					const bool bPast = T < Player.Elapsed();
					const int32 Z = FMath::Clamp(R->Zone(static_cast<float>(Share * R->Ftp)), 0, 6);
					const FLinearColor BarCol = S.bFree ? FLinearColor(0.95f, 0.94f, 0.92f, 0.3f)
					                                    : Hex(ZoneHex[Z], bPast ? 0.35f : 0.95f);
					P.Rect(Px0 + Bx, Foot - Bar, Col, Bar, BarCol);
				}
				const float PlayX = Px0 + Pw * FMath::Clamp(static_cast<float>(Player.Elapsed() / Total), 0.f, 1.f);
				P.Rect(PlayX - 1.f, Foot - Room - 2.f, 2.f, Room + 4.f, FLinearColor::White);
				return Layer + 10;
			}
		}

		// Top accent bar & elapsed ride clock
		P.Rect(0.f, 0.f, W, 6.f, ZoneCol);
		const int32 Sec = FMath::Max(0, FMath::FloorToInt(R->Elapsed));
		const FString TimeStr = FString::Printf(TEXT("%d:%02d:%02d"), Sec / 3600, (Sec / 60) % 60, Sec % 60);
		P.Text(12.f, 26.f, TEXT("VELOVERSE"), P.Font("Bold", 11.f, 0.14f), Muted);
		P.Digits(W - 12.f, 26.f, TimeStr, P.Font("Bold", 12.f), Ink, EAlign::Right);
		P.Rect(10.f, 34.f, W - 20.f, 1.f, FLinearColor(1.f, 1.f, 1.f, 0.10f));

		// Primary Power block + 7-segment zone bar
		P.Text(12.f, 50.f, PowerLabel(*R), P.Font("Bold", 12.f, 0.14f), Muted);
		if (Shown.bPower)
		{
			P.Digits(W - 12.f, 50.f, FString::Printf(TEXT("Z%d"), ZoneIdx + 1), P.Font("Bold", 13.f), ZoneCol,
			         EAlign::Right);
		}
		P.Digits(W * 0.5f, 108.f, PowerText() + TEXT(" W"), P.Font("Bold", 48.f), Ink, EAlign::Centre);
		const float BarW = (W - 24.f - 6.f * 4.f) / 7.f;
		for (int32 I = 0; I < 7; ++I)
		{
			const FLinearColor C = I == ZoneIdx && Shown.bPower ? ZoneCol : FLinearColor(0.18f, 0.21f, 0.26f, 1.f);
			P.Round(12.f + I * (BarW + 4.f), 120.f, BarW, 8.f, 3.f, C);
		}

		// The rider's four stats, where the power panel has them.
		for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
		{
			const Veloverse::EPanelStat Stat = R->Profile.Panel[I];
			const float X = 10.f + (I % 2) * 94.f, Y = 138.f + (I / 2) * 70.f, Mid = X + 43.f;
			P.Round(X, Y, 86.f, 64.f, 8.f, Card);
			if (Stat == Veloverse::EPanelStat::Empty)
			{
				continue;
			}
			const VeloversePanel::FShownStat& Value = Shown.Stats[I];
			const FSlateFontInfo LabelFont = P.Font("Bold", 11.f, 0.04f);
			const FSlateFontInfo NumberFont = P.Font("Bold", 24.f), UnitFont = P.Font("Medium", 10.f);
			P.Text(Mid, Y + 19.f, P.Fit(Value.Label, LabelFont, 80.f), LabelFont, Muted, EAlign::Centre);
			const float NumberW = P.DigitsWidth(Value.Number, NumberFont);
			const float UnitW = Value.Unit.IsEmpty() ? 0.f : 2.f + P.Width(Value.Unit, UnitFont);
			const float Left = Mid - (NumberW + UnitW) * 0.5f;
			P.Digits(Left, Y + 50.f, Value.Number, NumberFont, StatColour(Stat, Ink));
			if (!Value.Unit.IsEmpty())
			{
				P.Text(Left + NumberW + 2.f, Y + 50.f, Value.Unit, UnitFont, Muted);
			}
		}
		return Layer + 10;
	}

private:
	// What the screen shows, held for a second as a head unit's are: numbers that change at every
	// redraw smear under the temporal AA on so small a screen. The power and stats are the rider's
	// choices for the power panel (PowerPanel.h), and the zone follows the power shown.
	struct FShown
	{
		int32 Watts = 0, Rpm = 0, Zone = 0;
		bool bPower = false;
		VeloversePanel::FShownStat Stats[Veloverse::PanelSlotCount];
	};
	void Sample(const ARidePawn& R) const
	{
		const double Now = FPlatformTime::Seconds();
		if (Now - ShownAt < 1.0)
		{
			return;
		}
		ShownAt = Now;
		const Veloverse::FPanelLive Live = R.PanelLive(static_cast<float>(R.Reading.Watts));
		const std::optional<double> Power = Veloverse::PanelPower(R.PanelTotals, Live, R.Profile.bPanelPower3s);
		Shown.bPower = Power.has_value();
		Shown.Watts = FMath::RoundToInt32(Power.value_or(0.0));
		Shown.Zone = FMath::Clamp(R.Zone(static_cast<float>(Power.value_or(0.0))), 0, 6);
		Shown.Rpm = FMath::RoundToInt(R.Reading.CadenceRpm);
		for (int32 I = 0; I < Veloverse::PanelSlotCount; ++I)
		{
			Shown.Stats[I] = VeloversePanel::Show(R, R.Profile.Panel[I], Live);
		}
	}
	FString PowerText() const { return Shown.bPower ? FString::FromInt(Shown.Watts) : FString(TEXT("–")); }
	static const TCHAR* PowerLabel(const ARidePawn& R) { return R.Profile.bPanelPower3s ? TEXT("3 S POWER") : TEXT("POWER"); }
	static FLinearColor StatColour(Veloverse::EPanelStat Stat, const FLinearColor& Ink)
	{
		return Stat == Veloverse::EPanelStat::HeartRate ? VeloversePaint::Hex(0xFF6B6B) : Ink;
	}

	TWeakObjectPtr<ARidePawn> PawnPtr;
	mutable FShown Shown;
	mutable double ShownAt = -10.0;
};
const FVector FrontHub(58.63f, 0.f, 33.9f);
const FVector RearHub(-40.195f, 0.f, 33.9f);
const FVector BottomBracket(0.f, 0.f, 26.9f);
// The fork, bars and front wheel steer about the head tube's axis, through its centre
// (bike/README.md's Fork pivot and axis: 73 degrees from the ground, up and back).
const FVector HeadTube(41.193f, 0.f, 76.228f);
const FVector SteerAxis(-0.2924f, 0.f, 0.9563f);
constexpr float WheelRadius = 33.9f; // to the tyre's tread
constexpr float CrankLength = 17.25f; // to the pedal's axle
constexpr float RiderLoop = FRideCyclistVisual::PedalLoopSec; // s: rider/README.md's Pedal, 60 frames at 30 fps a revolution

// Matches rider/build_rider.py's ANKLING curve (toe-down positive, in radians about +Y):
// phi is angle past top dead centre in the direction of travel (90 deg = forward at Crank 0).
float SolePitchRad(float CrankRad, bool bRight)
{
	const float Phi = HALF_PI + CrankRad + (bRight ? 0.f : PI);
	const float Deg = 5.f - 2.f * FMath::Cos(Phi) - 10.f * FMath::Sin(Phi) + 1.f * FMath::Cos(2.f * Phi);
	return FMath::DegreesToRadians(Deg);
}

// Positions the cranks and clipless pedals for CrankRad, tilting each pedal about its own spindle
// to match the rider's shoe ankling so the cleat stays flush on the pedal body all round the stroke.
// HeelUp is how much higher a standing rider's heels are, in degrees.
void PosePedals(const TArray<TObjectPtr<UStaticMeshComponent>>& Parts, const FVector& Origin, float CrankRad, float HeelUp = 0.f)
{
	const FQuat CrankRot(FVector::YAxisVector, CrankRad);
	Parts[BikeCranks]->SetRelativeLocationAndRotation(
		Origin + BottomBracket - CrankRot.RotateVector(BottomBracket), CrankRot);
	const auto PlacePedal = [&](int32 Part, float SignX, bool bRight)
	{
		const FVector Arm(SignX * CrankLength, 0.f, 0.f);
		const FVector Spindle0 = BottomBracket + Arm;
		const FVector Spindle = BottomBracket + CrankRot.RotateVector(Arm);
		const FQuat Tilt(FVector::YAxisVector, SolePitchRad(CrankRad, bRight) + FMath::DegreesToRadians(HeelUp));
		Parts[Part]->SetRelativeLocationAndRotation(Origin + Spindle - Tilt.RotateVector(Spindle0), Tilt);
	};
	PlacePedal(BikePedalR, 1.f, true);
	PlacePedal(BikePedalL, -1.f, false);
}

// Evaluates a rider skeletal mesh synchronously right now so its bones match this exact frame's
// Crank angle with zero 1-frame tick-order lag, even during framerate hitches.
void SyncRiderPose(USkeletalMeshComponent* Mesh, float TimeSec, float EffortVal, const FRiderLayer& Layer = {})
{
	if (!Mesh)
	{
		return;
	}
	if (URiderAnim* Anim = Cast<URiderAnim>(Mesh->GetAnimInstance()))
	{
		Anim->Time = TimeSec;
		Anim->LoopLength = RiderLoop;
		Anim->Effort = EffortVal;
		Anim->Layer = Layer;
	}
	Mesh->TickAnimation(0.f, false);
	Mesh->RefreshBoneTransforms();
	Mesh->FinalizeBoneTransform();
	Mesh->MarkRenderTransformDirty();
	Mesh->MarkRenderDynamicDataDirty();
}
} // namespace

void ARidePawn::UseLook(bool bLiveRepoint)
{
	namespace S = Veloverse::Shapes;
	const FString BodyKey = ShotBody.IsEmpty() ? Profile.Body : ShotBody;
	const FString BikeKey = ShotBike.IsEmpty() ? Profile.Bike : ShotBike;
	int32 BodyIdx = S::BodyIndex(TCHAR_TO_UTF8(*BodyKey));
	int32 BikeIdx = S::BikeIndex(TCHAR_TO_UTF8(*BikeKey));
	auto MeshPath = [](int32 BI) { return FString(UTF8_TO_TCHAR(S::Bodies[BI].Mesh)); };
	// Everything falls back towards today's look: a body or takes that aren't there, an unknown
	// key. The bike itself is never gated here: the one the profile names is the one the rider
	// is already using, and using it is never locked (BikeUnlocked's Riding); -RideBike names a
	// bike for stills, and the stills show the bike they name. Each step is logged, and the last
	// one (male, Road Midnight, its own fit) is what the game has shipped with, so a ride always
	// has a rider on a bike.
	auto PartsThere = [](const char* Folder)
	{
		for (const TCHAR* Name : BikePartNames)
		{
			if (!MeshAt(*FString::Printf(TEXT("%s/SM_Bike_%s.SM_Bike_%s"), UTF8_TO_TCHAR(Folder), Name, Name)))
			{
				return false;
			}
		}
		return true;
	};
	if (!PartsThere(S::Bikes[BikeIdx].Folder))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE look: no bike parts at %s, riding Road Midnight"),
		       UTF8_TO_TCHAR(S::Bikes[BikeIdx].Folder));
		BikeIdx = 0;
	}
	if (!Cast<USkeletalMesh>(FSoftObjectPath(MeshPath(BodyIdx)).TryLoad()))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE look: no body mesh at %s, riding the male body"),
		       *MeshPath(BodyIdx));
		BodyIdx = 0;
	}
	auto TakesThere = [](const char* Folder, TArray<FString>* Out)
	{
		Out->Reset();
		static const TCHAR* Names[4] = {
			TEXT("A_Rider_Pedal_Easy"), TEXT("A_Rider_Pedal"), TEXT("A_Rider_Pedal_Hard"), TEXT("A_Rider_Cockpit")};
		for (const TCHAR* Name : Names)
		{
			const FString Path = *FString::Printf(TEXT("%s/%s.%s"), UTF8_TO_TCHAR(Folder), Name, Name);
			if (!Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
			{
				return false;
			}
			Out->Add(Path);
		}
		return true;
	};
	TArray<FString> Takes;
	if (!TakesThere(S::Bikes[BikeIdx].Takes[BodyIdx], &Takes))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE look: no %s takes at %s, trying the male body's"),
		       UTF8_TO_TCHAR(S::Bodies[BodyIdx].Name), UTF8_TO_TCHAR(S::Bikes[BikeIdx].Takes[BodyIdx]));
		BodyIdx = 0;
		if (!TakesThere(S::Bikes[BikeIdx].Takes[BodyIdx], &Takes))
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE look: no takes at %s either, riding Road Midnight's"),
			       UTF8_TO_TCHAR(S::Bikes[BikeIdx].Takes[BodyIdx]));
			BikeIdx = 0;
			TakesThere(S::Bikes[0].Takes[BodyIdx], &Takes);
		}
	}
	if (BodyIdx == LookBody && BikeIdx == LookBike && !LookBikeFolder.IsEmpty())
	{
		return; // the resolved look didn't change: nothing to re-point
	}
	LookBody = BodyIdx;
	LookBike = BikeIdx;
	LookBodyMesh = MeshPath(BodyIdx);
	LookTakes[0] = Takes[0];
	LookTakes[1] = Takes[1];
	LookTakes[2] = Takes[2];
	LookCockpit = Takes[3];
	LookBikeFolder = FString(UTF8_TO_TCHAR(S::Bikes[BikeIdx].Folder));
	LookScreen = FVector(S::Bikes[BikeIdx].Screen[0], S::Bikes[BikeIdx].Screen[1],
	                      S::Bikes[BikeIdx].Screen[2]);
	UE_LOG(LogTemp, Display, TEXT("RIDE look: %s body, %s bike, takes %s"),
	       UTF8_TO_TCHAR(S::Bodies[BodyIdx].Name), UTF8_TO_TCHAR(S::Bikes[BikeIdx].Name),
	       UTF8_TO_TCHAR(S::Bikes[BikeIdx].Takes[BodyIdx]));
	if (!bLiveRepoint)
	{
		return; // the components aren't made yet: MakeBikeParts and MakeRider take it from here
	}
	// Re-point what is already on screen: the ride's rider and parts, and the Kit preview's.
	USkeletalMesh* Mesh = Cast<USkeletalMesh>(FSoftObjectPath(LookBodyMesh).TryLoad());
	TArray<UAnimSequence*> Plays;
	for (const FString& Path : LookTakes)
	{
		if (UAnimSequence* Take = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
		{
			Plays.Add(Take);
		}
	}
	UAnimSequence* CockpitTake = Cast<UAnimSequence>(FSoftObjectPath(LookCockpit).TryLoad());
	if (Mesh && Plays.Num() == 3 && RiderBody && RiderArms)
	{
		RiderBody->SetSkeletalMesh(Mesh);
		RiderArms->SetSkeletalMesh(Mesh);
		if (VRCamera)
		{
			RiderBody->SetCastShadow(false);
			RiderBody->SetCastHiddenShadow(false);
			RiderArms->SetCastShadow(false);
		}
		ApplyRideVRHeadMask();
		RiderPedal = Plays[1];
		bArmsCockpit = CockpitTake != nullptr;
		if (bArmsCockpit && !bArmsTiltGiven)
		{
			ArmsTilt = 0.f;
		}
		if (URiderAnim* Anim = Cast<URiderAnim>(RiderBody->GetAnimInstance()))
		{
			Anim->Takes = Plays;
			Anim->Other = CockpitTake;
		}
		if (URiderAnim* Anim = Cast<URiderAnim>(RiderArms->GetAnimInstance()))
		{
			Anim->Takes = bArmsCockpit ? TArray<UAnimSequence*>{CockpitTake} : Plays;
			Anim->Other = Plays[1];
		}
		if (StudioRider)
		{
			StudioRider->SetSkeletalMesh(Mesh);
			if (URiderAnim* Anim = Cast<URiderAnim>(StudioRider->GetAnimInstance()))
			{
				Anim->Takes = Plays;
			}
		}
	}
	else
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE look: %s didn't load, keeping the rider as is"), *LookBodyMesh);
	}
	for (int32 Part = 0; Part < PartCount && Part < BikeParts.Num(); ++Part)
	{
		BikeParts[Part]->SetStaticMesh(
			MeshAt(*FString::Printf(TEXT("%s/SM_Bike_%s.SM_Bike_%s"), *LookBikeFolder, BikePartNames[Part], BikePartNames[Part])));
		if (VRCamera)
		{
			BikeParts[Part]->SetCastShadow(false);
			BikeParts[Part]->bCastContactShadow = false;
		}
		if (StudioParts.IsValidIndex(Part) && StudioParts[Part])
		{
			StudioParts[Part]->SetStaticMesh(BikeParts[Part]->GetStaticMesh());
		}
	}
	if (BikeScreen && BikeParts.IsValidIndex(BikeComputer) && BikeParts[BikeComputer])
	{
		BikeScreen->SetRelativeLocation(LookScreen);
	}
	ApplyKit(); // the new mesh needs its tint materials set again
}

void ARidePawn::MakeBikeParts()
{
	if (VRCamera)
	{
		Bike->SetCastShadow(false);
		if (Cockpit) Cockpit->SetCastShadow(false);
	}
	TArray<UStaticMesh*> Meshes;
	for (const TCHAR* Name : BikePartNames)
	{
		UStaticMesh* Mesh = MeshAt(*FString::Printf(TEXT("%s/SM_Bike_%s.SM_Bike_%s"), *LookBikeFolder, Name, Name));
		if (!Mesh)
		{
			return; // not imported yet: SM_Bike, if it's there
		}
		Meshes.Add(Mesh);
	}
	for (int32 Part = 0; Part < PartCount; ++Part)
	{
		UStaticMeshComponent* C = NewObject<UStaticMeshComponent>(this, *FString::Printf(TEXT("Bike%s"), BikePartNames[Part]));
		C->SetMobility(EComponentMobility::Movable);
		C->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		C->bCastContactShadow = !VRCamera;
		if (VRCamera)
		{
			C->SetCastShadow(false);
		}
		C->SetStaticMesh(Meshes[Part]);
		C->SetupAttachment(Bike);
		C->SetRelativeLocation(PartsOrigin);
		C->SetVisibility(false);
		C->RegisterComponent();
		BikeParts.Add(C);
	}
	Bike->SetStaticMesh(nullptr);
	const auto Carry = [this](const TCHAR* Name, const TCHAR* Path) -> UStaticMeshComponent*
	{
		UStaticMesh* Mesh = MeshAt(Path);
		if (!Mesh)
		{
			return nullptr; // not imported yet: the rider doesn't drink
		}
		UStaticMeshComponent* C = NewObject<UStaticMeshComponent>(this, Name);
		C->SetMobility(EComponentMobility::Movable);
		C->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		C->bCastContactShadow = !VRCamera;
		if (VRCamera)
		{
			C->SetCastShadow(false);
		}
		C->SetStaticMesh(Mesh);
		C->SetupAttachment(Bike);
		C->SetVisibility(false);
		C->RegisterComponent();
		return C;
	};
	BottleCage = Carry(TEXT("BottleCage"), TEXT("/Game/Rider/Bottle/SM_Cage.SM_Cage"));
	Bottle = Carry(TEXT("Bottle"), TEXT("/Game/Rider/Bottle/SM_Bottle.SM_Bottle"));
	PlaceBottle();
	// Mount the constructor-created BikeScreen flush onto SM_Bike_Computer (v90 28-deg GPS_SCREEN in cm).
	if (BikeScreen && BikeParts.IsValidIndex(BikeComputer) && BikeParts[BikeComputer])
	{
		BikeScreen->AttachToComponent(BikeParts[BikeComputer], FAttachmentTransformRules::KeepRelativeTransform);
		BikeScreen->SetRelativeLocation(LookScreen);
		BikeScreen->SetRelativeRotation(
			FRotationMatrix::MakeFromXZ(FVector(-0.54464f, 0.f, 0.83867f), FVector(0.83867f, 0.f, 0.54464f)).Rotator());
		// Drawn at twice its layout size, so the native-resolution copy over it (DrawBikeScreen)
		// has the detail to stay sharp; the quad keeps its size.
		BikeScreen->SetDrawSize(FVector2D(200.f, 280.f) * BikeScreenDpi);
		BikeScreen->SetRelativeScale3D(FVector(0.0255f / BikeScreenDpi));
		BikeScreen->SetTickWhenOffscreen(true);
		BikeScreen->SetSlateWidget(
			SNew(SDPIScaler).DPIScale(BikeScreenDpi)[SNew(SBikeComputerWidget).Pawn(this)]);
		BikeScreen->RequestRedraw();
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE bike: %d parts"), BikeParts.Num());
}

bool ARidePawn::HasBike() const
{
	return BikeParts.Num() == PartCount || (Bike && Bike->GetStaticMesh());
}

// In its cage, or in the hand of the rider that's shown: called once they're posed.
void ARidePawn::PlaceBottle()
{
	namespace R = Veloverse::Rider;
	const auto Place = [](UStaticMeshComponent* C, const R::FBone& At, const FTransform& From)
	{
		if (C)
		{
			const FTransform To = FTransform(FQuat(At.Rot.X, At.Rot.Y, At.Rot.Z, At.Rot.W), FVector(At.At.X, At.At.Y, At.At.Z)) * From;
			C->SetRelativeLocationAndRotation(To.GetLocation(), To.GetRotation());
		}
	};
	const FTransform Parts(PartsOrigin);
	Place(BottleCage, R::InCage(), Parts);
	const USkeletalMeshComponent* Shown = RiderArms && RiderArms->GetVisibleFlag() && bArmsCockpit ? RiderArms : RiderBody;
	const int32 Hand = Shown ? Shown->GetBoneIndex(TEXT("hand_r")) : INDEX_NONE;
	const TArray<FTransform>* Bones = Shown ? &Shown->GetComponentSpaceTransforms() : nullptr;
	if (!RiderMotion.Moments.HasBottle() || !Bones || !Bones->IsValidIndex(Hand))
	{
		Place(Bottle, R::InCage(), Parts);
		return;
	}
	const FVector At = (*Bones)[Hand].GetTranslation();
	const FQuat Turn = (*Bones)[Hand].GetRotation();
	Place(Bottle, R::InHand({{At.X, At.Y, At.Z}, {Turn.X, Turn.Y, Turn.Z, Turn.W}}),
	      FTransform(Shown->GetRelativeRotation(), Shown->GetRelativeLocation()));
}

void ARidePawn::PoseBike()
{
	if (BikeParts.Num() != PartCount)
	{
		return;
	}
	// Each part's mesh is in the bike's frame, so turning it by R about a pivot P puts it at
	// P - R(P). A positive turn about +Y carries the top forward, as the wheels roll and the cranks
	// go round.
	const auto Turn = [this](int32 Part, const FVector& Pivot, float Angle)
	{
		const FQuat R(FVector::YAxisVector, Angle);
		BikeParts[Part]->SetRelativeLocationAndRotation(PartsOrigin + Pivot - R.RotateVector(Pivot), R);
	};
	const double Round = 2.0 * PI * WheelRadius;
	const float Spin = float(FMath::Fmod(Distance, Round) / WheelRadius);
	// Steered: the wheel spins about its hub, then turns with the fork about the head tube.
	const FQuat Steered(SteerAxis.GetSafeNormal(), FMath::DegreesToRadians(Steer));
	const FVector ForkLoc = PartsOrigin + HeadTube - Steered.RotateVector(HeadTube);
	BikeParts[BikeFork]->SetRelativeLocationAndRotation(ForkLoc, Steered);
	BikeParts[BikeComputer]->SetRelativeLocationAndRotation(ForkLoc, Steered);
	const FQuat Rolled(FVector::YAxisVector, Spin);
	BikeParts[BikeWheelFront]->SetRelativeLocationAndRotation(
		PartsOrigin + HeadTube + Steered.RotateVector(FrontHub - Rolled.RotateVector(FrontHub) - HeadTube), Steered * Rolled);
	Turn(BikeWheelRear, RearHub, Spin);
	const Veloverse::Rider::FOffsets Offsets = RiderMotion.Offsets(RiderRide);
	PosePedals(BikeParts, PartsOrigin, Crank, float(Veloverse::Rider::StandHeel * Offsets.Stand));
	if (RiderBody && RiderPedal)
	{
		// One revolution is frames 0-59 at 30 fps, frame 0 with the drive-side crank ahead as at
		// Crank 0, and turning the same way (rider/README.md). RiderAnim wraps [59..60] back to 0.
		const float Turned = FMath::Fmod(FMath::Fmod(Crank, 2.f * PI) + 2.f * PI, 2.f * PI) / (2.f * PI);
		const float At = Turned * RiderLoop;
		// The takes' pelvis rolls with the stroke (Easy +-0.9 deg, Pedal +-1.5, Hard +-2.7), so the
		// Motion level caps the effort blend as it scales the bike's own roll: Off rides Easy, Low
		// at most Pedal. Each take is a whole fit, so the hands and feet stay on the bike.
		static constexpr float EffortCap[4] = {0.f, 1.f, 2.f, 2.f};
		const float Effort = FMath::Min(RiderEffort, EffortCap[Profile.MotionLevel()]);
		// Over the takes, the rider's own movement, with the hands on the bars as they steer. With
		// neither (Off, Steady and stills, going straight) the takes play as they are.
		const bool bAero = Veloverse::Shapes::IsAero(Veloverse::Shapes::Bikes[LookBike]);
		FRiderLayer Layer;
		Layer.Offsets = Offsets;
		Layer.Steer = Steer;
		Layer.bBare = BareHands();
		Layer.Tune = bAero ? Veloverse::Rider::AeroTune : Veloverse::Rider::RoadTune;
		Layer.bOn = Layer.Offsets.bActive || !FMath::IsNearlyZero(Steer, 1e-3f);
		SyncRiderPose(RiderBody, At, Effort, Layer);
		if (RiderArms)
		{
			// Over the bars the arms hold one pose: the take's elbows swing with the stroke while the
			// bars, carried with the camera, stay put, and the hands read as shaking on them (15 Nov).
			// RiderMotion.h moves the shoulders and elbows instead, about hands locked to the bars.
			FRiderLayer Over = Layer;
			Over.bOn = bArmsCockpit && ArmsTilt == 0.f && Layer.Offsets.bActive;
			if (bArmsCockpit)
			{
				Over.Tune = bAero ? Veloverse::Rider::AeroCockpitTune : Veloverse::Rider::CockpitTune;
			}
			SyncRiderPose(RiderArms, bArmsCockpit ? 0.f : At, bArmsCockpit ? 0.f : Effort, Over);
		}
		if (RiderArms && bArmsCockpit && ArmsTilt == 0.f && Layer.Offsets.bActive)
		{
			RiderArms->SetRelativeLocationAndRotation(PartsOrigin, FQuat::Identity); // the layer steers the hands
		}
		else if (RiderArms && bArmsCockpit && ArmsTilt == 0.f)
		{
			// The hands grip the drops, so they turn with the fork about the head tube, as the bars do.
			RiderArms->SetRelativeLocationAndRotation(PartsOrigin + HeadTube - Steered.RotateVector(HeadTube), Steered);
		}
		else if (RiderArms && RiderArms->IsVisible() && ArmsTilt != 0.f)
		{
			// Tipped back about the knuckles, which hold the hoods all round the loop; the turn's
			// top goes back, so it is negative in this frame.
			const FVector Grip = 0.5f * (RiderBody->GetBoneLocation(TEXT("middle_01_l"), EBoneSpaces::ComponentSpace) +
			                             RiderBody->GetBoneLocation(TEXT("middle_01_r"), EBoneSpaces::ComponentSpace));
			const FQuat R(FVector::YAxisVector, -FMath::DegreesToRadians(ArmsTilt));
			RiderArms->SetRelativeLocationAndRotation(PartsOrigin + Grip - R.RotateVector(Grip), R);
		}
	}
	PlaceBottle();
}

void ARidePawn::MakeRider()
{
	USkeletalMesh* Mesh = Cast<USkeletalMesh>(FSoftObjectPath(LookBodyMesh).TryLoad());
	TArray<UAnimSequence*> Takes;
	for (const FString& Path : LookTakes)
	{
		if (UAnimSequence* Take = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
		{
			Takes.Add(Take);
		}
	}
	UAnimSequence* Loop = Takes.IsValidIndex(1) ? Takes[1] : nullptr;
	if (BikeParts.Num() != PartCount || !Mesh || !Loop)
	{
		return; // not imported yet, or no bike to sit on
	}
	// Both copies play the efforts through URiderAnim; PoseBike sets its time and effort.
	auto Animate = [this](USkeletalMeshComponent* C, const TArray<UAnimSequence*>& Plays, UAnimSequence* Other)
	{
		C->SetAnimationMode(EAnimationMode::AnimationBlueprint);
		C->SetAnimInstanceClass(URiderAnim::StaticClass());
		C->bEnableUpdateRateOptimizations = false;
		C->AddTickPrerequisiteActor(this);
		C->RegisterComponent();
		if (URiderAnim* Anim = Cast<URiderAnim>(C->GetAnimInstance()))
		{
			Anim->Takes = Plays;
			Anim->Other = Other;
		}
	};
	UAnimSequence* Arms = Cast<UAnimSequence>(FSoftObjectPath(LookCockpit).TryLoad());
	RiderBody = NewObject<USkeletalMeshComponent>(this, TEXT("RiderBody"));
	RiderBody->SetMobility(EComponentMobility::Movable);
	RiderBody->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	RiderBody->SetSkeletalMesh(Mesh);
	RiderBody->SetupAttachment(Bike);
	RiderBody->SetRelativeLocation(PartsOrigin); // its origin is the bike's: the ground under the BB
	RiderBody->SetVisibility(false);
	if (VRCamera)
	{
		RiderBody->SetCastShadow(false);
		RiderBody->SetCastHiddenShadow(false);
	}
	Animate(RiderBody, Takes, Arms);
	// Hidden over the bars, it still poses for its shadow and for RiderArms' grip.
	RiderBody->VisibilityBasedAnimTickOption = EVisibilityBasedAnimTickOption::AlwaysTickPoseAndRefreshBones;
	RiderPedal = Loop;
	RiderArms = NewObject<USkeletalMeshComponent>(this, TEXT("RiderArms"));
	RiderArms->SetMobility(EComponentMobility::Movable);
	RiderArms->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	RiderArms->SetSkeletalMesh(Mesh);
	RiderArms->SetupAttachment(Bike);
	RiderArms->SetRelativeLocation(PartsOrigin);
	RiderArms->SetVisibility(false);
	RiderArms->SetCastShadow(false); // folded or tipped back, its shadow would be wrong: RiderBody casts
	bArmsCockpit = Arms != nullptr;
	if (bArmsCockpit && !bArmsTiltGiven)
	{
		ArmsTilt = 0.f; // Cockpit's shoulders are already out of the frame
	}
	Animate(RiderArms, bArmsCockpit ? TArray<UAnimSequence*>{Arms} : Takes, Loop);
	for (const TCHAR* Bone : {TEXT("neck_01"), TEXT("thigh_l"), TEXT("thigh_r")})
	{
		RiderArms->HideBoneByName(Bone, EPhysBodyOp::PBO_None); // and all below it
	}
	ApplyRideVRHeadMask();
	if (VRCamera)
	{
		int32 BikeShadowParts = 0;
		for (const UStaticMeshComponent* Part : BikeParts)
		{
			BikeShadowParts += Part && Part->CastShadow ? 1 : 0;
		}
		UE_LOG(LogTemp, Display,
		       TEXT("RideVR: shadows disabled (rider %d/%d, arms %d, bike %d, cockpit %d, bottle %d/%d, partsCast %d/%d)"),
		       RiderBody->CastShadow ? 1 : 0, RiderBody->bCastHiddenShadow ? 1 : 0,
		       RiderArms->CastShadow ? 1 : 0, Bike && Bike->CastShadow ? 1 : 0,
		       Cockpit && Cockpit->CastShadow ? 1 : 0,
		       BottleCage && BottleCage->CastShadow ? 1 : 0, Bottle && Bottle->CastShadow ? 1 : 0,
		       BikeShadowParts, BikeParts.Num());
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE rider: %d bones, %d takes, Pedal %.3f s, arms %s, tilt %.0f"),
	       Mesh->GetRefSkeleton().GetNum(), Takes.Num(), Loop->GetPlayLength(),
	       bArmsCockpit ? TEXT("Cockpit") : TEXT("Pedal"), ArmsTilt);
	ApplyKit();
}

void FRideCyclistVisual::Destroy()
{
	KitMids.Reset();
	if (Rider)
	{
		Rider->DestroyComponent();
	}
	for (TObjectPtr<UStaticMeshComponent>& Part : Parts)
	{
		if (Part)
		{
			Part->DestroyComponent();
		}
	}
	if (Bike)
	{
		Bike->DestroyComponent();
	}
	*this = {};
}

void FRideCyclistVisual::Roll(double DistanceCm, float PedalPhase, float Effort)
{
	if (Parts.Num() == PartCount)
	{
		const double Round = 2.0 * PI * WheelRadius;
		const float Spin = static_cast<float>(FMath::Fmod(FMath::Max(0.0, DistanceCm), Round) / WheelRadius);
		const auto TurnPart = [&](int32 Part, const FVector& Pivot, float Angle)
		{
			const FQuat Rot(FVector::YAxisVector, Angle);
			Parts[Part]->SetRelativeLocationAndRotation(PartsOrigin + Pivot - Rot.RotateVector(Pivot), Rot);
		};
		TurnPart(BikeWheelFront, FrontHub, Spin);
		TurnPart(BikeWheelRear, RearHub, Spin);
		const float CrankRad = (PedalPhase / FMath::Max(RiderLoop, 0.01f)) * 2.f * PI;
		PosePedals(Parts, PartsOrigin, CrankRad);
	}
	if (Rider)
	{
		SyncRiderPose(Rider, PedalPhase, Effort);
	}
}

FRideCyclistVisual ARidePawn::CreateCyclist(FLinearColor JerseyCol, FLinearColor AccentCol)
{
	TArray<UStaticMesh*> PartMeshes;
	for (const TCHAR* Name : BikePartNames)
	{
		if (UStaticMesh* PM = MeshAt(*FString::Printf(TEXT("/Game/Rider/Bike/SM_Bike_%s.SM_Bike_%s"), Name, Name)))
		{
			PartMeshes.Add(PM);
		}
	}
	const bool bUseParts = PartMeshes.Num() == PartCount;
	UStaticMesh* BMesh = bUseParts ? nullptr : MeshAt(BikeMesh);
	USkeletalMesh* RMesh = Cast<USkeletalMesh>(FSoftObjectPath(RiderMesh).TryLoad());
	TArray<UAnimSequence*> Takes;
	for (const TCHAR* Path : RiderTakes)
	{
		if (UAnimSequence* Seq = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
		{
			Takes.Add(Seq);
		}
	}
	// Legacy SM_Bike has its bottom bracket at X = -18 cm; animated SM_Bike_* parts use PartsOrigin.
	static const FVector LegacyBikeRiderOffset(-18.f, 0.f, 0.f);
	FRideCyclistVisual V;
	V.Bike = NewObject<UStaticMeshComponent>(this);
	V.Bike->SetMobility(EComponentMobility::Movable);
	V.Bike->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	V.Bike->SetStaticMesh(BMesh);
	V.Bike->SetUsingAbsoluteLocation(true);
	V.Bike->SetUsingAbsoluteRotation(true);
	V.Bike->SetUsingAbsoluteScale(true);
	V.Bike->RegisterComponent();

	if (bUseParts)
	{
		V.Parts.Reserve(PartCount);
		for (int32 Part = 0; Part < PartCount; ++Part)
		{
			UStaticMeshComponent* C = NewObject<UStaticMeshComponent>(this);
			C->SetMobility(EComponentMobility::Movable);
			C->SetCollisionEnabled(ECollisionEnabled::NoCollision);
			C->SetStaticMesh(PartMeshes[Part]);
			C->SetupAttachment(V.Bike);
			C->SetRelativeLocation(PartsOrigin);
			C->RegisterComponent();
			V.Parts.Add(C);
		}
	}

	if (RMesh)
	{
		V.Rider = NewObject<USkeletalMeshComponent>(this);
		V.Rider->SetMobility(EComponentMobility::Movable);
		V.Rider->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		V.Rider->SetSkeletalMesh(RMesh);
		V.Rider->SetupAttachment(V.Bike);
		V.Rider->SetRelativeLocation(bUseParts ? PartsOrigin : LegacyBikeRiderOffset);
		if (Takes.Num() > 0)
		{
			V.Rider->SetAnimationMode(EAnimationMode::AnimationBlueprint);
			V.Rider->SetAnimInstanceClass(URiderAnim::StaticClass());
			V.Rider->bEnableUpdateRateOptimizations = false;
			V.Rider->AddTickPrerequisiteActor(this);
		}
		// RegisterComponent() creates the AnimInstance; configure Takes afterwards!
		V.Rider->RegisterComponent();
		if (Takes.Num() > 0)
		{
			if (URiderAnim* Anim = Cast<URiderAnim>(V.Rider->GetAnimInstance()))
			{
				Anim->Takes = Takes;
			}
		}
		const int32 NumMats = V.Rider->GetNumMaterials();
		for (int32 M = 0; M < NumMats; ++M)
		{
			if (UMaterialInterface* Base = V.Rider->GetMaterial(M))
			{
				const FString MatName = Base->GetName();
				if (MatName.Contains(TEXT("MI_Rider_Kit")) || MatName.Contains(TEXT("MI_Rider_Body")))
				{
					if (UMaterialInstanceDynamic* Dyn = V.Rider->CreateDynamicMaterialInstance(M, Base))
					{
						Dyn->SetVectorParameterValue(TEXT("C1"), JerseyCol);
						Dyn->SetVectorParameterValue(TEXT("C2"), AccentCol);
					}
				}
			}
		}
	}
	return V;
}

FRideCyclistVisual ARidePawn::CreateAmbientCyclist(const FRideCyclistLook& Look)
{
	namespace S = Veloverse::Shapes;
	const int32 BodyIdx = FMath::Clamp(Look.BodyIdx, 0, static_cast<int32>(S::BodyCount) - 1);
	const int32 BikeIdx = FMath::Clamp(Look.BikeIdx, 0, static_cast<int32>(S::BikeCount) - 1);

	auto LoadParts = [](const char* Folder, TArray<UStaticMesh*>& OutParts)
	{
		OutParts.Reset();
		for (const TCHAR* Name : BikePartNames)
		{
			if (UStaticMesh* PM = MeshAt(*FString::Printf(TEXT("%s/SM_Bike_%s.SM_Bike_%s"), UTF8_TO_TCHAR(Folder), Name, Name)))
			{
				OutParts.Add(PM);
			}
		}
		return OutParts.Num() == PartCount;
	};
	TArray<UStaticMesh*> PartMeshes;
	int32 UseBike = BikeIdx;
	if (!LoadParts(S::Bikes[UseBike].Folder, PartMeshes))
	{
		UseBike = 0;
		LoadParts(S::Bikes[0].Folder, PartMeshes);
	}
	const bool bUseParts = PartMeshes.Num() == PartCount;
	UStaticMesh* BMesh = bUseParts ? nullptr : MeshAt(BikeMesh);

	int32 UseBody = BodyIdx;
	USkeletalMesh* RMesh = Cast<USkeletalMesh>(FSoftObjectPath(UTF8_TO_TCHAR(S::Bodies[UseBody].Mesh)).TryLoad());
	if (!RMesh)
	{
		UseBody = 0;
		RMesh = Cast<USkeletalMesh>(FSoftObjectPath(RiderMesh).TryLoad());
	}

	auto LoadTakes = [](const char* Folder, TArray<UAnimSequence*>& OutTakes)
	{
		OutTakes.Reset();
		static const TCHAR* Names[3] = {TEXT("A_Rider_Pedal_Easy"), TEXT("A_Rider_Pedal"), TEXT("A_Rider_Pedal_Hard")};
		for (const TCHAR* Name : Names)
		{
			const FString Path = FString::Printf(TEXT("%s/%s.%s"), UTF8_TO_TCHAR(Folder), Name, Name);
			if (UAnimSequence* Seq = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
			{
				OutTakes.Add(Seq);
			}
		}
		return OutTakes.Num() > 0;
	};
	TArray<UAnimSequence*> Takes;
	if (!LoadTakes(S::Bikes[UseBike].Takes[UseBody], Takes))
	{
		LoadTakes(S::Bikes[0].Takes[UseBody], Takes);
	}
	if (Takes.IsEmpty())
	{
		for (const TCHAR* Path : RiderTakes)
		{
			if (UAnimSequence* Seq = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
			{
				Takes.Add(Seq);
			}
		}
	}

	static const FVector LegacyBikeRiderOffset(-18.f, 0.f, 0.f);
	FRideCyclistVisual V;
	V.Bike = NewObject<UStaticMeshComponent>(this);
	V.Bike->SetMobility(EComponentMobility::Movable);
	V.Bike->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	V.Bike->SetStaticMesh(BMesh);
	V.Bike->SetUsingAbsoluteLocation(true);
	V.Bike->SetUsingAbsoluteRotation(true);
	V.Bike->SetUsingAbsoluteScale(true);
	V.Bike->RegisterComponent();

	if (bUseParts)
	{
		V.Parts.Reserve(PartCount);
		for (int32 Part = 0; Part < PartCount; ++Part)
		{
			UStaticMeshComponent* C = NewObject<UStaticMeshComponent>(this);
			C->SetMobility(EComponentMobility::Movable);
			C->SetCollisionEnabled(ECollisionEnabled::NoCollision);
			C->SetStaticMesh(PartMeshes[Part]);
			C->SetupAttachment(V.Bike);
			C->SetRelativeLocation(PartsOrigin);
			C->RegisterComponent();
			V.Parts.Add(C);
		}
	}

	if (RMesh)
	{
		V.Rider = NewObject<USkeletalMeshComponent>(this);
		V.Rider->SetMobility(EComponentMobility::Movable);
		V.Rider->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		V.Rider->SetSkeletalMesh(RMesh);
		V.Rider->SetupAttachment(V.Bike);
		V.Rider->SetRelativeLocation(bUseParts ? PartsOrigin : LegacyBikeRiderOffset);
		if (Takes.Num() > 0)
		{
			V.Rider->SetAnimationMode(EAnimationMode::AnimationBlueprint);
			V.Rider->SetAnimInstanceClass(URiderAnim::StaticClass());
			V.Rider->bEnableUpdateRateOptimizations = true;
			V.Rider->VisibilityBasedAnimTickOption = EVisibilityBasedAnimTickOption::OnlyTickPoseWhenRendered;
			V.Rider->AddTickPrerequisiteActor(this);
		}
		V.Rider->RegisterComponent();
		if (Takes.Num() > 0)
		{
			if (URiderAnim* Anim = Cast<URiderAnim>(V.Rider->GetAnimInstance()))
			{
				Anim->Takes = Takes;
			}
		}
		const int32 NumMats = V.Rider->GetNumMaterials();
		V.KitMids.SetNum(NumMats);
		for (int32 M = 0; M < NumMats; ++M)
		{
			if (UMaterialInterface* Base = V.Rider->GetMaterial(M))
			{
				const FString MatName = Base->GetName();
				if (MatName.StartsWith(TEXT("MI_Rider_")))
				{
					V.KitMids[M] = V.Rider->CreateDynamicMaterialInstance(M, Base);
				}
			}
		}
		ApplyCyclistKit(V, Look);
	}
	return V;
}

void ARidePawn::ApplyCyclistKit(FRideCyclistVisual& Visual, const FRideCyclistLook& Look) const
{
	if (!Visual.Rider)
	{
		return;
	}
	using namespace RiderSlots;
	const USkeletalMesh* Mesh = Visual.Rider->GetSkeletalMeshAsset();
	if (!Mesh)
	{
		return;
	}
	const auto Pick = [&Look](EPart P) -> FLinearColor
	{
		const int32 Raw = [P, &Look]()
		{
			switch (P)
			{
			case Skin: return Look.SkinIdx;
			case Hair: return Look.HairIdx;
			case Jersey: return Look.JerseyIdx;
			case Accent: return Look.AccentIdx;
			case Shorts: return Look.ShortsIdx;
			case Socks: return Look.SocksIdx;
			case Helmet: return Look.HelmetIdx;
			case Shoes: return Look.ShoesIdx;
			case Gloves: return Look.GlovesIdx;
			default: return 0;
			}
		}();
		const FPart& Info = Part(P);
		const int32 Idx = Info.Swatches.Num() > 0 ? FMath::Clamp(Raw, 0, Info.Swatches.Num() - 1) : 0;
		return Info.Swatches[Idx].Colour;
	};
	const bool bBare = Look.GlovesIdx == 0;
	const FLinearColor SkinCol = Pick(Skin);
	const TArray<FSkeletalMaterial>& Own = Mesh->GetMaterials();
	for (int32 I = 0; I < Own.Num(); ++I)
	{
		UMaterialInstanceDynamic* Mid = Visual.KitMids.IsValidIndex(I) ? Visual.KitMids[I].Get() : nullptr;
		if (!Mid || !Own[I].MaterialInterface)
		{
			continue;
		}
		const FString Name = Own[I].MaterialInterface->GetName();
		if (Name == TEXT("MI_Rider_Skin"))
		{
			Mid->SetScalarParameterValue(TEXT("Bare"), bBare ? 1.f : 0.f);
		}
		for (const FKitSlot& S : KitSlots)
		{
			if (Name != S.Instance)
			{
				continue;
			}
			const bool bCuff = bBare && S.Part == Accent && Name == TEXT("MI_Rider_Skin");
			const FLinearColor Col = (bCuff || (S.Part == Gloves && bBare)) ? SkinCol : Pick(S.Part);
			Mid->SetVectorParameterValue(S.Parameter, Col);
		}
	}
}

void ARidePawn::SetupPacer(bool bWithLeadIn)
{
	// Destroy any previous pacer visual components cleanly.
	for (FRideCyclistVisual& V : PacerVisuals)
	{
		V.Destroy();
	}
	PacerVisuals.Reset();
	// -RidePacer=MODE puts pacers on an automated ride too, for stills and clips of them.
	int32 Mode = Automated() ? 0 : Profile.PacerMode;
	FParse::Value(FCommandLine::Get(), TEXT("RidePacer="), Mode);
	Race.Reset();
	// -RideRace= races whatever the menu says, at the pacer's W/kg unless -RideRaceWkg=; -RidePacer=
	// asks for pacers instead.
	int32 RaceLaps = 0;
	float RaceWkg = Profile.PacerWkg;
	if (!FParse::Value(FCommandLine::Get(), TEXT("RideRace="), RaceLaps) && Profile.bRace && !Automated() &&
	    !FParse::Value(FCommandLine::Get(), TEXT("RidePacer="), Mode))
	{
		RaceLaps = Profile.RaceLaps;
		RaceWkg = RaceFieldWkg();
	}
	if (Profile.bRace && !Automated())
	{
		Mode = 0;
		FParse::Value(FCommandLine::Get(), TEXT("RidePacer="), Mode);
	}
	if (Track && RaceLaps > 0 && !(Workout.Active() && !Workout.Done()) && SetupRace(RaceLaps, RaceWkg))
	{
		Pacer.Reset();
		return;
	}
	if (!Track || Mode <= 0 || (Workout.Active() && !Workout.Done()))
	{
		Pacer.Reset();
		return;
	}
	Veloverse::FPacerConfig Cfg;
	Cfg.Mode = Mode;
	Cfg.TargetWkg = Profile.PacerWkg;
	Cfg.bDynamic = Profile.bPacerDynamic;
	FParse::Value(FCommandLine::Get(), TEXT("RidePacerAhead="), Cfg.LeadAheadM);
	FParse::Value(FCommandLine::Get(), TEXT("RidePacerOut="), Cfg.LeadOutCm);
	const double StartGrade = Track->Grade(Track->Wrap(static_cast<float>(Distance)));
	Pacer.Init(Cfg, Distance, Track->Length(), Track->bClosed, StartGrade, bWithLeadIn, Profile.Difficulty / 100.0,
	           -Track->KeepLeft);

	const std::vector<Veloverse::FPacerRider>& All = Pacer.All();
	PacerVisuals.Reserve(static_cast<int32>(All.size()));
	for (size_t I = 0; I < All.size(); ++I)
	{
		const Veloverse::FPacerRider& R = All[I];
		const FLinearColor JerseyCol =
		    R.bLeader ? Profile.Accent()
		              : Veloverse::Kit::Jerseys[R.JerseyIdx % std::size(Veloverse::Kit::Jerseys)].Colour;
		const FLinearColor AccentCol = R.bLeader ? FLinearColor(0.95f, 0.95f, 0.95f, 1.f) : Profile.Accent();
		PacerVisuals.Add(CreateCyclist(JerseyCol, AccentCol));
	}
	PlacePacer();
	UE_LOG(LogTemp, Display, TEXT("RIDE pacer: mode %d, %d riders @ %.1f W/kg (%s)"), Cfg.Mode,
	       PacerVisuals.Num(), Cfg.TargetWkg, Cfg.bDynamic ? TEXT("dynamic") : TEXT("steady"));
}

// -RideRace=LAPS, with -RideRaceSeed=N for the same race again and -RideRaceWkg= for the field's
// strength (else the pacer's setting).
bool ARidePawn::SetupRace(int32 Laps, float Wkg)
{
	Veloverse::FRaceConfig Cfg;
	Cfg.Laps = Laps;
	Cfg.RiderKg = Rider.MassKg - Cfg.BikeKg;
	Cfg.Wkg = Wkg;
	FParse::Value(FCommandLine::Get(), TEXT("RideRaceWkg="), Cfg.Wkg);
	Cfg.Seed = FPlatformTime::Cycles();
	FParse::Value(FCommandLine::Get(), TEXT("RideRaceSeed="), Cfg.Seed);
	Race.Init(Cfg, Distance, Track->Length(), Track->bClosed, RideLine(*Track, 0.f));
	RaceTold = 0;
	RaceLogS = 0.f;
	if (!Race.Active())
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE race: this route has no laps, so there is no race"));
		return false;
	}
	if (bStarted)
	{
		Speed = 0.f; // everybody starts from standing, a race picked on the move too
	}
	for (const Veloverse::FPacerRider& R : Race.All())
	{
		PacerVisuals.Add(CreateCyclist(
		    Veloverse::Kit::Jerseys[R.JerseyIdx % std::size(Veloverse::Kit::Jerseys)].Colour, Profile.Accent()));
	}
	PlacePacer();
	UE_LOG(LogTemp, Display, TEXT("RIDE race: %d laps of %.0f m, %d riders @ %.1f W/kg, seed %u"), Laps,
	       Track->Length() / 100.f, PacerVisuals.Num(), Cfg.Wkg, Cfg.Seed);
	return true;
}

FString ARidePawn::RaceLine() const
{
	return UTF8_TO_TCHAR(Veloverse::RaceLineText(RaceState()).c_str());
}

// The race as it happens; with -RidePacerLog also, once a second, how near any two bikes are as drawn.
void ARidePawn::LogRace(float Dt)
{
	if (!Race.Active())
	{
		return;
	}
	for (; RaceTold < Race.Notes().size(); ++RaceTold)
	{
		const Veloverse::FRaceNote& E = Race.Notes()[RaceTold];
		UE_LOG(LogTemp, Display, TEXT("RIDE race: %.1f s  %hs"), E.Time, Race.Said(E).c_str());
	}
	static const bool bLog = FParse::Param(FCommandLine::Get(), TEXT("RidePacerLog"));
	RaceLogS += Dt;
	if (!bLog || !bStarted || bPaused || RaceLogS < 1.f)
	{
		return;
	}
	RaceLogS = 0.f;
	TArray<const UStaticMeshComponent*> Bikes{Bike};
	for (const FRideCyclistVisual& V : PacerVisuals)
	{
		Bikes.Add(V.Bike);
	}
	double Nearest = 1e9, Beside = 1e9; // along the road for those in line, sideways for those abreast
	for (const UStaticMeshComponent* A : Bikes)
	{
		for (const UStaticMeshComponent* B : Bikes)
		{
			if (A == B || !A || !B)
			{
				continue;
			}
			const FVector Off = A->GetComponentTransform().InverseTransformPositionNoScale(B->GetComponentLocation());
			if (FMath::Abs(Off.Y) < 45.0)
			{
				Nearest = FMath::Min(Nearest, FMath::Abs(Off.X) / 100.0);
			}
			if (FMath::Abs(Off.X) < 100.0 * Veloverse::FRaceGroup::BikeM)
			{
				Beside = FMath::Min(Beside, FMath::Abs(Off.Y));
			}
		}
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE racelog: %.0f s, %s, me %.1f m/s %.0f W draft %.2f pass %.0f cm, nearest in line %.2f m, abreast %.0f cm"),
	       Race.Time(), *RaceLine(), Speed, Reading.Watts, Race.PlayerDraft(), Race.PlayerPassOffsetCm(), Nearest,
	       Beside < 1e8 ? Beside : -1.0);
}

void ARidePawn::PlacePacer(float Dt)
{
	if (!Track || PacerVisuals.IsEmpty())
	{
		return;
	}
	const bool bShow = bStarted && !bOnBackdrop && (Race.Active() || PacerActive());
	const std::vector<Veloverse::FPacerRider>& All = RoboRiders();
	const int32 Count = FMath::Min(PacerVisuals.Num(), static_cast<int32>(All.size()));
	for (int32 I = 0; I < Count; ++I)
	{
		const Veloverse::FPacerRider& R = All[I];
		FRideCyclistVisual& V = PacerVisuals[I];
		if (V.Bike)
		{
			V.Bike->SetVisibility(bShow, true);
			if (!bShow)
			{
				continue;
			}
			// Stood on its two contact patches, then held on the road mesh as the player's bike is.
			const float SRear = Track->Wrap(static_cast<float>(R.DistanceCm) + RearContactX);
			const float SFront = Track->Wrap(static_cast<float>(R.DistanceCm) + FrontContactX);
			float RearYaw = 0.f, FrontYaw = 0.f;
			const FVector Rear = RollingPoint(*Track, SRear, R.LaneCm, RearYaw);
			const FVector Front = RollingPoint(*Track, SFront, R.LaneCm, FrontYaw);
			// As the player's: the frame points the way its rear wheel rolls.
			const FRotator Frame((Front - Rear).Rotation().Pitch, RearYaw, 0.f);
			FVector Pos = Rear - Frame.RotateVector(FVector(RearContactX, 0.f, 0.f));
			Pos.Z -= 2.f; // the road mesh's top, under the centreline
			const float Lift = TyreLift(GetWorld(), this, Pos, Frame).Get(0.f);
			V.LiftCm = Dt > 0.f ? FMath::Lerp(V.LiftCm, Lift, 1.f - FMath::Exp(-Dt / 0.1f)) : Lift;
			Pos.Z += V.LiftCm;
			V.Bike->SetWorldLocationAndRotation(Pos, Frame);

			const float Effort = FMath::GetMappedRangeValueClamped(FVector2f(1.5f, 4.5f), FVector2f(0.f, 2.f),
			                                                       static_cast<float>(R.Watts / 75.0));
			V.Roll(R.DistanceCm, R.CrankTurns * RiderLoop, Effort);
		}
	}
}

void ARidePawn::PlaceAmbientCyclist(FRideCyclistVisual& V, const URideTrack& On, double DistanceCm, float LaneCm,
                                    int32 Dir, float LeanDeg, float Dt)
{
	// As PlacePacer, either way along the road.
	float RearYaw = 0.f, FrontYaw = 0.f;
	const FVector Rear = RollingPoint(On, On.Wrap(static_cast<float>(DistanceCm) + Dir * RearContactX), LaneCm, RearYaw);
	const FVector Front =
	    RollingPoint(On, On.Wrap(static_cast<float>(DistanceCm) + Dir * FrontContactX), LaneCm, FrontYaw);
	const FRotator Frame((Front - Rear).Rotation().Pitch, RearYaw + (Dir < 0 ? 180.f : 0.f), LeanDeg);
	FVector Pos = Rear - Frame.RotateVector(FVector(RearContactX, 0.f, 0.f));
	Pos.Z -= 2.f;
	const float Lift = TyreLift(GetWorld(), this, Pos, Frame).Get(0.f);
	V.LiftCm = Dt > 0.f ? FMath::Lerp(V.LiftCm, Lift, 1.f - FMath::Exp(-Dt / 0.1f)) : Lift;
	Pos.Z += V.LiftCm;
	V.Bike->SetWorldLocationAndRotation(Pos, Frame);
}

// -RidePacerLog: once a second, the lead pacer's crank speed and how far its tyres are off the
// road, both read back from the parts as drawn.
void ARidePawn::LogPacer(float Dt)
{
	static const bool bLog = FParse::Param(FCommandLine::Get(), TEXT("RidePacerLog"));
	if (!bLog || Dt <= 0.f || bPaused || !PacerActive() || PacerVisuals.IsEmpty() || PacerVisuals[0].Parts.Num() != PartCount)
	{
		return;
	}
	FRideCyclistVisual& V = PacerVisuals[0];
	const FVector Arm = V.Parts[BikeCranks]->GetRelativeRotation().Quaternion().GetForwardVector();
	const float Angle = static_cast<float>(FMath::Atan2(-Arm.Z, Arm.X));
	V.CrankTurned += FMath::FindDeltaAngleRadians(V.CrankSeen, Angle) / (2.f * PI);
	V.CrankSeen = Angle;
	PacerLogS += Dt;
	if (PacerLogS < 1.f)
	{
		return;
	}
	float Off[2] = {0.f, 0.f};
	const FVector Hubs[2] = {RearHub, FrontHub};
	const int32 Wheels[2] = {BikeWheelRear, BikeWheelFront};
	FCollisionQueryParams Params(SCENE_QUERY_STAT(PacerTyre), true, this);
	for (int32 I = 0; I < 2; ++I)
	{
		const FVector Hub = V.Parts[Wheels[I]]->GetComponentTransform().TransformPosition(Hubs[I]);
		const FVector Down = -V.Bike->GetUpVector();
		FHitResult Hit;
		if (GetWorld()->LineTraceSingleByChannel(Hit, Hub, Hub + Down * 100.f, ECC_Visibility, Params))
		{
			Off[I] = Hit.Distance - WheelRadius;
		}
	}
	const Veloverse::FPacerRider& R = Pacer.All()[0];
	UE_LOG(LogTemp, Display, TEXT("RIDE pacerlog: at %.0f m, grade %.1f%%, %.1f rpm drawn, tyres off road rear %.1f front %.1f cm, gap %.1f m, pass %.0f cm, me %.1f m/s"),
	       R.DistanceCm / 100.0, 100.f * Track->Grade(Track->Wrap(static_cast<float>(R.DistanceCm))),
	       60.0 * V.CrankTurned / PacerLogS, Off[0], Off[1], Pacer.LeaderGapM(), Pacer.PlayerPassOffsetCm(), Speed);
	V.CrankTurned = 0.0;
	PacerLogS = 0.f;
}

void ARidePawn::SetupPrGhost()
{
	if (PrGhostVisual.Rider)
	{
		PrGhostVisual.Rider->DestroyComponent();
		PrGhostVisual.Rider = nullptr;
	}
	if (PrGhostVisual.Bike)
	{
		PrGhostVisual.Bike->DestroyComponent();
		PrGhostVisual.Bike = nullptr;
	}
	if (Automated())
	{
		return;
	}
	UStaticMesh* BMesh = MeshAt(BikeMesh);
	USkeletalMesh* RMesh = Cast<USkeletalMesh>(FSoftObjectPath(RiderMesh).TryLoad());
	PrGhostVisual.Bike = NewObject<UStaticMeshComponent>(this);
	PrGhostVisual.Bike->SetMobility(EComponentMobility::Movable);
	PrGhostVisual.Bike->SetCollisionEnabled(ECollisionEnabled::NoCollision);
	PrGhostVisual.Bike->SetCastShadow(false);
	PrGhostVisual.Bike->SetStaticMesh(BMesh);
	PrGhostVisual.Bike->SetUsingAbsoluteLocation(true);
	PrGhostVisual.Bike->SetUsingAbsoluteRotation(true);
	PrGhostVisual.Bike->SetUsingAbsoluteScale(true);
	PrGhostVisual.Bike->SetVisibility(false, true);
	PrGhostVisual.Bike->RegisterComponent();

	const FLinearColor HoloCyan(0.18f, 0.85f, 1.0f, 1.f);
	const FLinearColor HoloAccent(0.75f, 0.96f, 1.0f, 1.f);
	const FLinearColor HoloDeep(0.08f, 0.45f, 0.65f, 1.f);
	for (int32 M = 0; M < PrGhostVisual.Bike->GetNumMaterials(); ++M)
	{
		if (UMaterialInterface* Base = PrGhostVisual.Bike->GetMaterial(M))
		{
			if (UMaterialInstanceDynamic* Dyn = PrGhostVisual.Bike->CreateDynamicMaterialInstance(M, Base))
			{
				Dyn->SetVectorParameterValue(TEXT("Colour"), HoloCyan);
				Dyn->SetVectorParameterValue(TEXT("BaseColor"), HoloCyan);
			}
		}
	}
	TArray<UAnimSequence*> GhostTakes;
	for (const TCHAR* Path : RiderTakes)
	{
		if (UAnimSequence* Seq = Cast<UAnimSequence>(FSoftObjectPath(Path).TryLoad()))
		{
			GhostTakes.Add(Seq);
		}
	}
	static const FVector LegacyBikeRiderOffset(-18.f, 0.f, 0.f);
	if (RMesh)
	{
		PrGhostVisual.Rider = NewObject<USkeletalMeshComponent>(this);
		PrGhostVisual.Rider->SetMobility(EComponentMobility::Movable);
		PrGhostVisual.Rider->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		PrGhostVisual.Rider->SetCastShadow(false);
		PrGhostVisual.Rider->SetSkeletalMesh(RMesh);
		PrGhostVisual.Rider->SetupAttachment(PrGhostVisual.Bike);
		PrGhostVisual.Rider->SetRelativeLocation(LegacyBikeRiderOffset);
		if (GhostTakes.Num() > 0)
		{
			PrGhostVisual.Rider->SetAnimationMode(EAnimationMode::AnimationBlueprint);
			PrGhostVisual.Rider->SetAnimInstanceClass(URiderAnim::StaticClass());
			PrGhostVisual.Rider->bEnableUpdateRateOptimizations = false;
			PrGhostVisual.Rider->AddTickPrerequisiteActor(this);
		}
		PrGhostVisual.Rider->SetVisibility(false);
		PrGhostVisual.Rider->RegisterComponent();
		if (GhostTakes.Num() > 0)
		{
			if (URiderAnim* Anim = Cast<URiderAnim>(PrGhostVisual.Rider->GetAnimInstance()))
			{
				Anim->Takes = GhostTakes;
			}
		}
		for (int32 M = 0; M < PrGhostVisual.Rider->GetNumMaterials(); ++M)
		{
			if (UMaterialInterface* Base = PrGhostVisual.Rider->GetMaterial(M))
			{
				if (UMaterialInstanceDynamic* Dyn = PrGhostVisual.Rider->CreateDynamicMaterialInstance(M, Base))
				{
					Dyn->SetVectorParameterValue(TEXT("C1"), HoloCyan);
					Dyn->SetVectorParameterValue(TEXT("C2"), HoloAccent);
					Dyn->SetVectorParameterValue(TEXT("C3"), HoloDeep);
					Dyn->SetVectorParameterValue(TEXT("C4"), HoloAccent);
					Dyn->SetVectorParameterValue(TEXT("C5"), HoloDeep);
					Dyn->SetVectorParameterValue(TEXT("C6"), HoloCyan);
					Dyn->SetVectorParameterValue(TEXT("C7"), HoloAccent);
					Dyn->SetVectorParameterValue(TEXT("Colour"), HoloCyan);
				}
			}
		}
	}
}

float ARidePawn::PrGhostLaneCm(const URideTrack& On)
{
	return FMath::Clamp(-On.KeepLeft + (On.KeepLeft < 0.f ? 52.f : -52.f), -135.f, 135.f);
}

void ARidePawn::PlacePrGhost(float Dt)
{
	if (!Track || !PrGhostVisual.Bike)
	{
		return;
	}
	TOptional<FRideSegments::FLive> Seg;
	if (Profile.bPrGhost && bStarted && !bOnBackdrop && !bFinished)
	{
		Seg = Segments.Live(Distance / 100.0);
	}
	const bool bShow = Seg.IsSet() && Seg->bOn && Seg->GhostMetres.IsSet();
	PrGhostVisual.Bike->SetVisibility(bShow, true);
	if (!bShow)
	{
		return;
	}
	// Offset outward from the player's lane on L_World (KeepLeft < 0) so the ghost stays clear of
	// left-lane Pacer riders, and clamp safely inside the road edges for any track.
	const float GhostLaneCm = PrGhostLaneCm(*Track);
	const float S = Track->Wrap(static_cast<float>(*Seg->GhostMetres * 100.0));
	const float S1 = Track->bClosed ? S : FMath::Min(S, FMath::Max(Track->Length() - 250.f, 0.f));
	const float S2 = Track->Wrap(S1 + 250.f);
	const FVector Pos = Track->Point(S, GhostLaneCm, 0.f);
	const FVector P1 = Track->Point(S1, GhostLaneCm, 0.f);
	const FVector Next = Track->Point(S2, GhostLaneCm, 0.f);
	const FVector Dir = Next - P1;
	const float Yaw = FMath::RadiansToDegrees(FMath::Atan2(Dir.Y, Dir.X));
	const float Horiz = FMath::Max(static_cast<float>(Dir.Size2D()), 1.f);
	const float Pitch = FMath::RadiansToDegrees(FMath::Atan2(Dir.Z, Horiz));
	PrGhostVisual.Bike->SetWorldLocationAndRotation(Pos, FRotator(Pitch, Yaw, 0.f));
	if (PrGhostVisual.Rider)
	{
		if (!bPaused && Dt > 0.f)
		{
			GhostPedalPhase += Dt * RiderLoop * 80.f / 60.f; // 80 rpm: a ghost keeps no cadence
		}
		const float Effort = FMath::GetMappedRangeValueClamped(FVector2f(1.5f, 4.5f), FVector2f(0.f, 2.f),
		                                                       static_cast<float>(Seg->GhostWatts / 75.0));
		SyncRiderPose(PrGhostVisual.Rider, GhostPedalPhase, Effort);
	}
}

namespace
{
// The Kit page's studio, in cm: 3 km above the world's origin, clear of the land, the weather and
// every light in the level. Its meshes and lights share lighting channel 1 alone, so the sun (on 0)
// doesn't reach them, and the capture leaves out the sky, the fog and the sky's light.
const FVector StudioAt(0.f, 0.f, 300000.f);
// The turntable turns about the middle of the wheelbase, 9 cm ahead of the bottom bracket.
const FVector StudioOrigin(-9.f, 0.f, 0.f);
// Where the lights point, and which way the camera looks: from the non-drive side at yaw 0, a little
// down.
const FVector StudioAim(0.f, 0.f, 62.f);
const FVector StudioAhead = FVector(0.f, 440.f, -100.f).GetSafeNormal();
constexpr float StudioFov = 20.f; // the frame's height, in degrees: a long lens, for true shapes close up
constexpr float StudioSpin = 24.f; // degrees a second: a turn in 15 s
// The backdrop stands this far behind what the camera looks at, and its light this far before it.
constexpr float StudioBehind = 320.f, StudioWashOff = 774.f;

// Each view (EKitView): the point it looks at from the bike's origin, or from a bone of the rider's
// so it follows the body and the bike's reach; how much of the studio the frame takes in, at least,
// high and wide, in cm; and the turntable's yaw as it opens, the drive side toward the camera.
struct FKitView
{
	const TCHAR* Bone;
	FVector At;
	float Tall, Wide, Yaw;
};
const FKitView KitViews[] = {
	{nullptr, FVector(9.f, 0.f, 78.f), 200.f, 190.f, 214.f},    // Whole
	{TEXT("head"), FVector(0.f, 0.f, 6.f), 54.f, 46.f, 214.f}, // Head
	{TEXT("spine_03"), FVector(16.f, 0.f, 2.f), 100.f, 92.f, 214.f}, // Torso
	{TEXT("pelvis"), FVector(14.f, 0.f, -18.f), 80.f, 72.f, 208.f}, // Legs
	{nullptr, FVector(0.f, 0.f, 38.f), 82.f, 74.f, 204.f},      // Socks
	{nullptr, FVector(2.f, 0.f, 28.f), 66.f, 60.f, 204.f},      // Shoes
	{TEXT("hand_r"), FVector(4.f, 0.f, 0.f), 46.f, 42.f, 222.f}, // Hands
	{nullptr, FVector(9.f, 0.f, 62.f), 184.f, 186.f, 208.f},    // Bike
	{TEXT("spine_03"), FVector(6.f, 0.f, -20.f), 136.f, 116.f, 214.f}, // Rider
};
} // namespace

const FSlateBrush* ARidePawn::KitPreview(float Radius, EKitView View, FIntPoint Pixels) const
{
	StudioAsked = FPlatformTime::Seconds();
	StudioWants = View;
	StudioPixels = FIntPoint(FMath::Clamp(Pixels.X, 64, 4096), FMath::Clamp(Pixels.Y, 64, 4096));
	if (!StudioTarget)
	{
		return nullptr;
	}
	StudioBrush.OutlineSettings.CornerRadii = FVector4(Radius, Radius, Radius, Radius);
	return &StudioBrush;
}

void ARidePawn::TurnKit(float Degrees)
{
	StudioTurnTo += Degrees;
	StudioHold = 4.f;
}

void ARidePawn::MakeKitPreview()
{
	const URiderAnim* Riding = RiderBody ? Cast<URiderAnim>(RiderBody->GetAnimInstance()) : nullptr;
	if (BikeParts.Num() != PartCount || !Riding)
	{
		return;
	}
	auto InStudio = [](UPrimitiveComponent* C)
	{
		C->SetMobility(EComponentMobility::Movable);
		C->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		C->SetVisibleInSceneCaptureOnly(true);
		C->SetLightingChannels(false, true, false);
	};
	Studio = NewObject<USceneComponent>(this, TEXT("Studio"));
	Studio->SetMobility(EComponentMobility::Movable);
	Studio->SetupAttachment(GetRootComponent());
	Studio->SetUsingAbsoluteLocation(true);
	Studio->SetUsingAbsoluteRotation(true);
	Studio->SetUsingAbsoluteScale(true);
	Studio->RegisterComponent();
	Studio->SetWorldLocationAndRotation(StudioAt, FRotator::ZeroRotator);
	Turntable = NewObject<USceneComponent>(this, TEXT("Turntable"));
	Turntable->SetMobility(EComponentMobility::Movable);
	Turntable->SetupAttachment(Studio);
	Turntable->RegisterComponent();
	StudioCapture = NewObject<USceneCaptureComponent2D>(this, TEXT("StudioCapture"));
	for (int32 Part = 0; Part < PartCount; ++Part)
	{
		UStaticMeshComponent* C = NewObject<UStaticMeshComponent>(this, *FString::Printf(TEXT("Studio%s"), BikePartNames[Part]));
		InStudio(C);
		C->SetStaticMesh(BikeParts[Part]->GetStaticMesh());
		C->SetupAttachment(Turntable);
		C->SetRelativeLocation(StudioOrigin);
		C->RegisterComponent();
		StudioParts.Add(C);
		StudioCapture->ShowOnlyComponent(C);
	}
	StudioRider = NewObject<USkeletalMeshComponent>(this, TEXT("StudioRider"));
	InStudio(StudioRider);
	StudioRider->SetSkeletalMesh(RiderBody->GetSkeletalMeshAsset());
	StudioRider->SetupAttachment(Turntable);
	StudioRider->SetRelativeLocation(StudioOrigin);
	StudioRider->VisibilityBasedAnimTickOption = EVisibilityBasedAnimTickOption::AlwaysTickPoseAndRefreshBones;
	StudioRider->bEnableUpdateRateOptimizations = false;
	StudioRider->AddTickPrerequisiteActor(this);
	StudioRider->SetAnimationMode(EAnimationMode::AnimationBlueprint);
	StudioRider->SetAnimInstanceClass(URiderAnim::StaticClass());
	StudioRider->RegisterComponent();
	if (URiderAnim* Anim = Cast<URiderAnim>(StudioRider->GetAnimInstance()))
	{
		Anim->Takes = Riding->Takes;
		Anim->Effort = 1.f; // Pedal, the default
	}
	StudioCapture->ShowOnlyComponent(StudioRider);
	// Three-point light, on channel 1 only: a warm key high on the camera's left, a cool rim from
	// behind for the outline, and soft fills from the front/right, before a grey backdrop (below).
	// Candelas, for the capture's fixed exposure (StudioCapture's look, below). None throws a shadow:
	// the key's broke into ragged specks on the legs, close up.
	auto Light = [this](ULocalLightComponent* L, const FVector& At, float Candelas, const FLinearColor& Colour, bool bShadow)
	{
		L->SetMobility(EComponentMobility::Movable);
		L->SetupAttachment(Studio);
		L->SetRelativeLocationAndRotation(At, (StudioAim - At).Rotation());
		L->SetIntensityUnits(ELightUnits::Candelas);
		L->SetIntensity(Candelas);
		L->SetLightColor(Colour);
		L->SetAttenuationRadius(1200.f);
		L->SetCastShadows(bShadow);
		L->SetLightingChannels(false, true, false);
		L->SetVisibility(false);
		L->RegisterComponent();
		StudioLights.Add(L);
	};
	auto Spot = [this](const TCHAR* Name, float Inner, float Outer)
	{
		USpotLightComponent* L = NewObject<USpotLightComponent>(this, Name);
		L->SetInnerConeAngle(Inner);
		L->SetOuterConeAngle(Outer);
		L->SetSourceRadius(30.f);
		L->SetSoftSourceRadius(60.f);
		return L;
	};
	Light(Spot(TEXT("StudioKey"), 20.f, 40.f), FVector(-260.f, -300.f, 330.f), 45.f, FLinearColor(1.f, 0.95f, 0.88f), false);
	Light(Spot(TEXT("StudioRim"), 20.f, 40.f), FVector(240.f, 300.f, 270.f), 70.f, FLinearColor(0.82f, 0.9f, 1.f), false);
	UPointLightComponent* Fill = NewObject<UPointLightComponent>(this, TEXT("StudioFill"));
	Fill->SetSourceRadius(60.f);
	Light(Fill, FVector(300.f, -360.f, 110.f), 26.f, FLinearColor(0.95f, 0.96f, 1.f), false);
	UPointLightComponent* FrontFill = NewObject<UPointLightComponent>(this, TEXT("StudioFrontFill"));
	FrontFill->SetSourceRadius(50.f);
	Light(FrontFill, FVector(280.f, 220.f, 160.f), 22.f, FLinearColor(1.f, 0.96f, 0.92f), false);
	// A neutral grey backdrop (the user, 30 Nov: "make the Kit preview background like gray or
	// something more neutral"; it was the capture's pure black): a plane square to the camera,
	// 3.2 m behind the rider and wide enough to fill the frame as the turntable turns. It's on
	// lighting channel 2 with its own shadowless light from the camera, so the rider's lights
	// neither reach it nor throw shadows on it, and it falls off gently toward the corners.
	if (UStaticMesh* PlaneMesh = LoadObject<UStaticMesh>(nullptr, TEXT("/Engine/BasicShapes/Plane.Plane")))
	{
		StudioBackdrop = NewObject<UStaticMeshComponent>(this, TEXT("StudioBackdrop"));
		StudioBackdrop->SetStaticMesh(PlaneMesh);
		StudioBackdrop->SetMobility(EComponentMobility::Movable);
		StudioBackdrop->SetCollisionEnabled(ECollisionEnabled::NoCollision);
		StudioBackdrop->SetVisibleInSceneCaptureOnly(true);
		StudioBackdrop->SetCastShadow(false);
		StudioBackdrop->SetLightingChannels(false, false, true);
		StudioBackdrop->SetupAttachment(Studio);
		StudioBackdrop->SetRelativeLocationAndRotation(StudioAim + StudioAhead * StudioBehind, FRotationMatrix::MakeFromZ(-StudioAhead).Rotator());
		StudioBackdrop->SetRelativeScale3D(FVector(14.f, 14.f, 1.f));
		if (UMaterialInterface* Base = LoadObject<UMaterialInterface>(nullptr, TEXT("/Engine/BasicShapes/BasicShapeMaterial.BasicShapeMaterial")))
		{
			UMaterialInstanceDynamic* Grey = UMaterialInstanceDynamic::Create(Base, this);
			Grey->SetVectorParameterValue(TEXT("Color"), FLinearColor(0.32f, 0.32f, 0.32f));
			StudioBackdrop->SetMaterial(0, Grey);
		}
		StudioBackdrop->RegisterComponent();
		StudioCapture->ShowOnlyComponent(StudioBackdrop);
		UPointLightComponent* Wash = NewObject<UPointLightComponent>(this, TEXT("StudioBackdropWash"));
		Wash->SetSourceRadius(100.f);
		Light(Wash, StudioAim + StudioAhead * (StudioBehind - StudioWashOff) + FVector(0.f, 0.f, 60.f), 90.f, FLinearColor(1.f, 1.f, 1.f), false);
		Wash->SetAttenuationRadius(2400.f);
		Wash->SetLightingChannels(false, false, true);
		StudioWash = Wash;
	}

	StudioTarget = NewObject<UTextureRenderTarget2D>(this, TEXT("StudioTarget"));
	StudioTarget->RenderTargetFormat = RTF_RGBA8; // linear: the menu encodes it as it draws
	StudioTarget->ClearColor = FLinearColor::Black;
	StudioTarget->InitAutoFormat(StudioPixels.X, StudioPixels.Y);
	StudioTarget->UpdateResourceImmediate(true);
	StudioCapture->SetupAttachment(Studio);
	StudioCapture->SetRelativeRotation(StudioAhead.Rotation()); // AimKitPreview places it
	StudioCapture->TextureTarget = StudioTarget;
	StudioCapture->CaptureSource = ESceneCaptureSource::SCS_FinalColorLDR;
	StudioCapture->PrimitiveRenderMode = ESceneCapturePrimitiveRenderMode::PRM_UseShowOnlyList;
	StudioCapture->bCaptureEveryFrame = false;
	StudioCapture->bCaptureOnMovement = false;
	StudioCapture->bAlwaysPersistRenderingState = true; // keeps the temporal AA's history between frames
	StudioCapture->PostProcessBlendWeight = 1.f;
	StudioCapture->RegisterComponent();
	// After registering: OnRegister resets show flags to the class defaults, which let the world's
	// sky, fog and atmosphere wash out the Kit page's turntable preview.
	StudioLook(0);

	StudioBrush.SetResourceObject(StudioTarget);
	StudioBrush.ImageSize = FVector2D(StudioPixels);
	StudioBrush.DrawAs = ESlateBrushDrawType::RoundedBox;
	StudioBrush.OutlineSettings.RoundingType = ESlateBrushRoundingType::FixedRadius;
	StudioBrush.OutlineSettings.Width = 0.f;
	StudioBrush.TintColor = FSlateColor(FLinearColor::White);
	ApplyKit();
	UE_LOG(LogTemp, Display, TEXT("RIDE kit preview: %d parts, %d lights, %dx%d"), StudioParts.Num(), StudioLights.Num(), StudioPixels.X, StudioPixels.Y);
}

// The capture's show flags and grade. 0 is the Kit page's; -RideKitDump steps through the others
// to compare, each the engine's own look at another exposure lift.
void ARidePawn::StudioLook(int32 Variant)
{
	FEngineShowFlags& Show = StudioCapture->ShowFlags;
	Show = FEngineShowFlags(ESFIM_Game);
	Show.SetFog(false);
	Show.SetVolumetricFog(false);
	Show.SetAtmosphere(false);
	Show.SetCloud(false);
	Show.SetMotionBlur(false);
	Show.SetBloom(false);
	Show.SetSkyLighting(false);
	Show.SetGlobalIllumination(false);
	// Fixed histogram exposure (Min=Max=1.0 EV100, then the lift) with SkyLighting, GI, and Bloom
	// disabled so the 72k-lux outdoor sky can never blow out the Kit studio preview.
	static const float Lifts[] = {1.6f, 1.2f, 2.f, 2.4f};
	FPostProcessSettings& Look = StudioCapture->PostProcessSettings;
	Look = FPostProcessSettings();
	Look.bOverride_VignetteIntensity = true;
	Look.VignetteIntensity = 0.f;
	Look.bOverride_BloomIntensity = true;
	Look.BloomIntensity = 0.f;
	// The level's own grade reaches every capture, and turned navy bright blue and the grey backdrop
	// cold: the picture a rider chooses colours by goes back to the engine's neutral one.
	Look.bOverride_WhiteTemp = Look.bOverride_WhiteTint = true;
	Look.bOverride_ColorSaturation = Look.bOverride_ColorContrast = Look.bOverride_ColorGamma = true;
	Look.bOverride_ColorGain = Look.bOverride_ColorOffset = true;
	Look.bOverride_ColorSaturationShadows = Look.bOverride_ColorSaturationMidtones = Look.bOverride_ColorSaturationHighlights = true;
	Look.bOverride_ColorContrastShadows = Look.bOverride_ColorContrastMidtones = Look.bOverride_ColorContrastHighlights = true;
	Look.bOverride_ColorGammaShadows = Look.bOverride_ColorGammaMidtones = Look.bOverride_ColorGammaHighlights = true;
	Look.bOverride_ColorGainShadows = Look.bOverride_ColorGainMidtones = Look.bOverride_ColorGainHighlights = true;
	Look.bOverride_ColorOffsetShadows = Look.bOverride_ColorOffsetMidtones = Look.bOverride_ColorOffsetHighlights = true;
	Look.bOverride_FilmSlope = Look.bOverride_FilmToe = Look.bOverride_FilmShoulder = true;
	Look.bOverride_FilmBlackClip = Look.bOverride_FilmWhiteClip = true;
	Look.bOverride_SceneColorTint = Look.bOverride_ColorGradingIntensity = Look.bOverride_FilmGrainIntensity = true;
	Look.ColorGradingIntensity = 0.f;
	Look.FilmGrainIntensity = 0.f;
	Look.bOverride_AutoExposureMethod = true;
	Look.AutoExposureMethod = AEM_Histogram;
	Look.bOverride_AutoExposureMinBrightness = true;
	Look.bOverride_AutoExposureMaxBrightness = true;
	Look.AutoExposureMinBrightness = 1.0f;
	Look.AutoExposureMaxBrightness = 1.0f;
	Look.bOverride_AutoExposureBias = true;
	Look.AutoExposureBias = Lifts[FMath::Clamp(Variant, 0, 3)];
	Look.bOverride_AutoExposureSpeedUp = true;
	Look.AutoExposureSpeedUp = 20.f;
	Look.bOverride_AutoExposureSpeedDown = true;
	Look.AutoExposureSpeedDown = 20.f;
}

void ARidePawn::TurnKitPreview(float Dt)
{
	// -RideKitDump runs the studio from the start, menu or not, to dump its picture.
	static const bool bDumping = FString(FCommandLine::Get()).Contains(TEXT("RideKitDump="));
	const bool bWant = bDumping || (StudioAsked >= 0.0 && FPlatformTime::Seconds() - StudioAsked < 0.25);
	if (bWant && !Studio)
	{
		MakeKitPreview();
	}
	if (!Studio || !StudioCapture)
	{
		return;
	}
	if (bWant != bStudioOn)
	{
		bStudioOn = bWant;
		StudioCapture->bCaptureEveryFrame = bWant;
		for (ULocalLightComponent* L : StudioLights)
		{
			L->SetVisibility(bWant);
		}
		StudioRider->VisibilityBasedAnimTickOption = bWant ? EVisibilityBasedAnimTickOption::AlwaysTickPoseAndRefreshBones
		                                                   : EVisibilityBasedAnimTickOption::OnlyTickPoseWhenRendered;
		StudioTall = 0.f; // opens on the page's view, with no move from the last one
		StudioOpenFor = 0.f;
	}
	if (!bWant)
	{
		return;
	}
	// -RideKitDump=<file.png>: the capture's own picture in each StudioLook, two seconds apart, for checking its
	// light and exposure apart from the menu's drawing of it (linear, so darker than the page shows); -RideKitDumpView=<number> takes an EKitView.
	StudioRunFor += Dt;
	if (int32 View = 0; bDumping && FParse::Value(FCommandLine::Get(), TEXT("RideKitDumpView="), View))
	{
		StudioWants = static_cast<EKitView>(FMath::Clamp(View, 0, static_cast<int32>(EKitView::Rider)));
		StudioHold = 4.f; // held at the view's own angle
	}
	FString Dump;
	if (StudioDumps < 4 && StudioRunFor > 2.f * (StudioDumps + 1) && FParse::Value(FCommandLine::Get(), TEXT("RideKitDump="), Dump))
	{
		Dump = FPaths::GetBaseFilename(Dump, false) + FString::Printf(TEXT("_%d.png"), StudioDumps);
		FImage Picture;
		if (FImageUtils::GetRenderTargetImage(StudioTarget, Picture))
		{
			FLinearColor Sum(0.f, 0.f, 0.f, 0.f);
			const TArrayView64<FColor> Pixels = Picture.AsBGRA8();
			for (const FColor& Px : Pixels)
			{
				Sum += FLinearColor(Px.R, Px.G, Px.B, Px.A) / 255.f;
			}
			Sum /= FMath::Max<int64>(Pixels.Num(), 1);
			const bool bSaved = FImageUtils::SaveImageByExtension(*Dump, Picture);
			UE_LOG(LogTemp, Display, TEXT("RIDE kit dump %d: mean %.3f %.3f %.3f alpha %.3f, %s %s"), StudioDumps, Sum.R, Sum.G, Sum.B, Sum.A,
			       bSaved ? TEXT("saved") : TEXT("not saved"), *Dump);
		}
		else
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE kit dump: no picture (resource %d)"), StudioTarget->GetResource() != nullptr);
		}
		if (++StudioDumps < 4)
		{
			StudioLook(StudioDumps);
		}
	}
	// A slow turn, and an easy 60 rpm: the rider's loop and the cranks in step, as PoseBike keeps them.
	AimKitPreview(Dt);
	StudioCrank = FMath::Fmod(StudioCrank + 2.f * PI * Dt, 2.f * PI);
	const auto Turn = [this](int32 Part, const FVector& Pivot, float Angle)
	{
		const FQuat R(FVector::YAxisVector, Angle);
		StudioParts[Part]->SetRelativeLocationAndRotation(StudioOrigin + Pivot - R.RotateVector(Pivot), R);
	};
	PosePedals(StudioParts, StudioOrigin, StudioCrank);
	Turn(BikeWheelRear, RearHub, StudioCrank * 2.6f); // 50 x 19: the wheel turns with the cranks
	FRiderLayer Layer;
	Layer.bBare = BareHands();
	SyncRiderPose(StudioRider, StudioCrank / (2.f * PI) * RiderLoop, 1.f, Layer);
}

// The turntable and the camera, easing to the view the page asked for.
void ARidePawn::AimKitPreview(float Dt)
{
	if (StudioTarget->SizeX != StudioPixels.X || StudioTarget->SizeY != StudioPixels.Y)
	{
		StudioTarget->ResizeTarget(StudioPixels.X, StudioPixels.Y);
		StudioBrush.ImageSize = FVector2D(StudioPixels);
	}
	const FKitView& View = KitViews[static_cast<int32>(StudioWants)];
	const bool bCut = StudioTall <= 0.f;
	StudioOpenFor += Dt;
	if (bCut || StudioWants != StudioView)
	{
		// Turn the short way to the view's best side, and let it be looked at before turning on.
		StudioView = StudioWants;
		StudioTurnTo = StudioTurn + FMath::FindDeltaAngleDegrees(StudioTurn, View.Yaw);
		StudioHold = 3.f;
	}
	StudioHold -= Dt;
	if (StudioHold < 0.f)
	{
		StudioTurnTo += StudioSpin * Dt * FMath::Min(-StudioHold, 1.f); // up to speed over a second
	}
	StudioTurn = bCut ? StudioTurnTo : FMath::Lerp(StudioTurn, StudioTurnTo, 1.f - FMath::Exp(-Dt / 0.16f));
	if (FMath::Abs(StudioTurnTo) > 720.f)
	{
		const float Turns = 360.f * FMath::TruncToFloat(StudioTurnTo / 360.f);
		StudioTurnTo -= Turns;
		StudioTurn -= Turns;
	}

	// A bone is taken from where the last pose left it, on the turntable. It sways with the pedalling,
	// so the camera follows it slowly, except as the page opens and the first poses come in.
	FVector Centre = StudioOrigin + View.At;
	if (View.Bone && StudioRider->GetBoneIndex(View.Bone) != INDEX_NONE)
	{
		Centre = Turntable->GetComponentTransform().InverseTransformPosition(StudioRider->GetBoneLocation(View.Bone)) + View.At;
		if (StudioWants != EKitView::Hands)
		{
			Centre.Y = StudioOrigin.Y;
		}
	}
	const float Aspect = static_cast<float>(StudioPixels.X) / StudioPixels.Y;
	const float Tall = FMath::Max(View.Tall, View.Wide / Aspect);
	const float Move = bCut || StudioOpenFor < 0.4f ? 1.f : 1.f - FMath::Exp(-Dt / 0.22f);
	StudioCentre = FMath::Lerp(StudioCentre, Centre, Move);
	StudioTall = FMath::Lerp(StudioTall, Tall, Move);

	const FRotator Turned(0.f, StudioTurn, 0.f);
	Turntable->SetRelativeRotation(Turned);
	const FVector Aim = Turned.RotateVector(StudioCentre);
	const float HalfTan = FMath::Tan(FMath::DegreesToRadians(StudioFov * 0.5f));
	StudioCapture->SetRelativeLocation(Aim - StudioAhead * (StudioTall * 0.5f / HalfTan));
	StudioCapture->FOVAngle = FMath::RadiansToDegrees(2.f * FMath::Atan(HalfTan * Aspect)); // across the frame
	if (StudioBackdrop)
	{
		StudioBackdrop->SetRelativeLocation(Aim + StudioAhead * StudioBehind);
	}
	if (StudioWash)
	{
		StudioWash->SetRelativeLocation(Aim + StudioAhead * (StudioBehind - StudioWashOff) + FVector(0.f, 0.f, 60.f));
	}
}

// A bike's two tyres for the spray. Share 0-1 scales what they throw.
static void AddTyres(std::vector<Veloverse::Spray::FWheel>& Out, const FTransform& At, const FQuat& Fork, float SpeedMs, float Share)
{
	if (Share <= 0.01f || SpeedMs <= Veloverse::Spray::OnsetMs)
	{
		return;
	}
	const auto Of = [](const FVector& V)
	{
		return Veloverse::Spray::FVec{static_cast<float>(V.X), static_cast<float>(V.Y), static_cast<float>(V.Z)};
	};
	for (const bool bFront : {false, true})
	{
		const FVector& Hub = bFront ? FrontHub : RearHub;
		const FQuat Turn = At.GetRotation() * (bFront ? Fork : FQuat::Identity);
		Veloverse::Spray::FWheel W;
		W.Contact = Of(At.TransformPosition(PartsOrigin + FVector(Hub.X, 0.f, 0.f)));
		W.Fwd = Of(Turn.GetForwardVector());
		W.Right = Of(Turn.GetRightVector());
		W.Up = Of(Turn.GetUpVector());
		W.SpeedMs = SpeedMs;
		W.Share = Share * (bFront ? Veloverse::Spray::FrontShare : 1.f);
		W.bFront = bFront;
		Out.push_back(W);
	}
}

// Stop spray as soon as we detect a roof. Trees don't count; they drip.
bool ARidePawn::Sheltered(float Dt)
{
	ShelterClock -= Dt;
	if (ShelterClock <= 0.f && Bike)
	{
		ShelterClock = 0.25f;
		const FVector From = Bike->GetComponentLocation() + FVector(0.f, 0.f, 250.f);
		FHitResult Over;
		FCollisionQueryParams Params(SCENE_QUERY_STAT(RideShelter), true, this);
		const bool bWas = bShelter;
		bShelter = GetWorld()->LineTraceSingleByChannel(Over, From, From + FVector(0.f, 0.f, 1500.f), ECC_Visibility, Params) &&
		           IsCover(Over.GetComponent());
		if (bShelter != bWas)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE spray: %s cover at %.0f m"), bShelter ? TEXT("under") : TEXT("out of"), Distance / 100.0);
		}
	}
	return bShelter;
}

void ARidePawn::PlaceRain(float Dt)
{
	const UCameraComponent* Eye = VRCamera ? VRCamera : Camera;
	const float Depth = CaveDepth(Eye->GetComponentLocation());
	const bool bCovered = Depth > 0.f;
	const bool bChanged = bCovered != (CaveCover > 0.f);
	CaveCover = FMath::Clamp(Depth / 12.f, 0.f, 1.f);
	if (bChanged)
	{
		if (Fog.IsValid())
			Fog->SetVisibility(!bCovered);
		UE_LOG(LogTemp, Display, TEXT("RIDE Lantern Cut: %s at %.1f m"),
		       bCovered ? TEXT("covered") : TEXT("outside"), Distance / 100.0);
		ApplyWeather();
	}
	if (bCovered)
	{
		Rain->SetVisibility(false);
		RainParticles->SetVisibility(false);
		return;
	}
	if (bUseRainParticles)
	{
		Rain->SetVisibility(false);
		const UCameraComponent* ActiveCam = VRCamera ? VRCamera : Camera;
		const FVector CamPos = ActiveCam->GetComponentLocation();
		const FVector CamFwd = ActiveCam->GetForwardVector();
		const FVector FwdRoad = FRotator(0.f, Head.Yaw, 0.f).Vector();
		const FVector BikeVel = (bStarted && !bOnBackdrop) ? (FwdRoad * (Speed * 100.f)) : FVector::ZeroVector;
		const FVector RoadAt = Bike ? Bike->GetComponentLocation() : (CamPos - FVector(0.f, 0.f, 150.f));
		std::vector<Veloverse::Spray::FWheel> Tyres;
		const bool bRolling = bStarted && !bOnBackdrop;
		if (bRolling && CurrentWet > 0.01f && Bike && Bike->IsVisible() && !Sheltered(Dt))
		{
			const FQuat Fork = BikeParts.IsValidIndex(BikeFork) && BikeParts[BikeFork]
			                       ? BikeParts[BikeFork]->GetRelativeRotation().Quaternion()
			                       : FQuat::Identity;
			AddTyres(Tyres, Bike->GetComponentTransform(), Fork, Speed, 1.f);
			if (Race.Active() || PacerActive())
			{
				const auto& Pacers = RoboRiders();
				for (int32 I = 0; I < PacerVisuals.Num() && I < static_cast<int32>(Pacers.size()); ++I)
				{
					const UStaticMeshComponent* On = PacerVisuals[I].Bike;
					if (On && On->IsVisible())
					{
						// Fewer drops for the far ones, which are a pixel each.
						const float Away = static_cast<float>(FVector::Dist(On->GetComponentLocation(), CamPos));
						const float Share = FMath::GetMappedRangeValueClamped(FVector2f(600.f, 5000.f), FVector2f(0.8f, 0.f), Away);
						AddTyres(Tyres, On->GetComponentTransform(), FQuat::Identity, static_cast<float>(Pacers[I].Speed), Share);
					}
				}
			}
		}
		const FVector ToSun = SunAim.Pitch < 360.f ? -SunAim.Vector() : FVector::UpVector;
		RainField.Update(Dt, CamPos, CamFwd, BikeVel, RoadAt, FMath::Max(CurrentRain, PassSnow),
		                 PassSnow > 0.f ? 1.f : CurrentSnow, CurrentWet, Tyres,
		                 bPaused ? 0.f : Dt, ToSun, VRCamera != nullptr);
		return;
	}
	// Legacy fallback if M_RainDrop has not been generated yet.
	const float MaxTilt = CurrentSnow > 0.5f ? 28.f : 55.f;
	const float Want = bStarted && !bOnBackdrop ? FMath::RadiansToDegrees(FMath::Atan(Speed / 7.f)) : 0.f;
	RainTilt = Dt > 0.f ? FMath::FInterpTo(RainTilt, FMath::Min(Want, MaxTilt), Dt, 2.f) : 0.f;
	if (!Rain->IsVisible())
	{
		return;
	}
	// The streaks fall down the shells, so tipping their tops forward along the road slants the rain
	// at the rider (and a little crosswind from the left). The shells stretch along their length by
	// 1 / cos(tilt), the drops' speed past the rider, so the streaks lengthen as it rises; and they
	// slide forward up their axis 10 sin(tilt) m, or the 14 m shell's top rim (15 m up) would come
	// into view ahead (a sweep of the view's rays, 0-55 degrees).
	const float T = FMath::DegreesToRadians(RainTilt);
	const FRotator Slant(-RainTilt, Head.Yaw, 4.f);
	Rain->SetWorldLocationAndRotation(Camera->GetComponentLocation() + Slant.RotateVector(FVector(0.f, 0.f, 1000.f * FMath::Sin(T))), Slant);
	Rain->SetWorldScale3D(FVector(1.f, 1.f, 1.f / FMath::Cos(T)));
}

bool ARidePawn::Moves() const
{
	// Tests and stills ride steady, so they compare frame to frame, unless they ask for the motion.
	// Steady (Dolly/Trolley) always stays minimal-motion.
	return !VRCamera && View() != ERideView::Steady && (!Automated() || bSway);
}

float ARidePawn::RideLine(const URideTrack& On, float S) const
{
	// Hold the lane line cleanly on straights (no sinusoidal/Perlin lateral drift — handlebar
	// rock already gives natural motion) while keeping smooth inside-line Apex shifts in bends.
	// On concrete trails (M_Trail), the 45 cm rubber shoulder starts at 130 cm from centre, so
	// TrailLaneBlend centres the rider at 65 cm (equidistant between centreline and shoulder).
	const float RoadLane = -On.KeepLeft;
	const float TrailLane = FMath::Sign(RoadLane) * FMath::Min(FMath::Abs(RoadLane), 65.f);
	const float BaseLane = FMath::Lerp(RoadLane, TrailLane, TrailLaneBlend) * (1.f - DirtCenterBlend);
	if (Race.Active())
	{
		// Nearer the centre, so the bunch's outermost column is still on the road (1.75 m to its edge),
		// and never across it, which would swap the bunch's side: not centred on dirt either.
		const float Side = RoadLane < 0.f ? -1.f : 1.f;
		const float Room = 170.f - Veloverse::FRaceGroup::ColumnCm[0];
		return Side * FMath::Clamp(Side * (FMath::Lerp(RoadLane, TrailLane, TrailLaneBlend) + Apex), 10.f, Room);
	}
	return BaseLane + Apex;
}

TArray<ERideView> ARidePawn::Views() const
{
	TArray<ERideView> All;
	if (BikeParts.Num() > 0 || (Cockpit && Cockpit->GetStaticMesh()))
	{
		All.Add(ERideView::Cockpit);
	}
	All.Add(ERideView::Eyes);
	All.Add(ERideView::Steady);
	if (HasBike())
	{
		All.Add(ERideView::Chase);
	}
	return All;
}

ERideView ARidePawn::View() const
{
	if (VRCamera)
	{
		return ERideView::Cockpit;
	}
	const ERideView Wanted = static_cast<ERideView>(FMath::Clamp(Profile.View, 0, 3));
	if (Automated())
	{
		const ERideView Shot = static_cast<ERideView>(FMath::Clamp(ShotView, 0, 3));
		return Views().Contains(Shot) ? Shot : ERideView::Eyes;
	}
	return Views().Contains(Wanted) ? Wanted : ERideView::Eyes;
}

void ARidePawn::CycleView()
{
	const TArray<ERideView> All = Views();
	const int32 Next = (All.IndexOfByKey(View()) + 1) % All.Num();
	Profile.View = static_cast<int32>(All[Next]);
	SaveProfile();
}

void ARidePawn::SetFreeLook(bool bOn)
{
	bFreeLook = bOn;
	bPressOnDock = false;
	DockHover = -1;
	if (bOn)
	{
		Dock.Hide();
		FreeLookHint.Moved();
	}
	else
	{
		Dock.Moved();
		FreeLookHint.Hide();
	}
	if (ARidePlayerController* Rides = GetController<ARidePlayerController>())
	{
		Rides->RideInput();
	}
}

void ARidePawn::PressDock(Veloverse::EDock Button)
{
	using Veloverse::EDock;
	ARidePlayerController* Rides = GetController<ARidePlayerController>();
	switch (Button)
	{
	case EDock::View: CycleView(); break;
	case EDock::Motion:
		Profile.SetMotionLevel((Profile.MotionLevel() + 1) % 4);
		Profile.Save();
		break;
	case EDock::Graphs:
		Profile.bGraphs = !Profile.bGraphs;
		Profile.Save();
		break;
	case EDock::Hud:
		Profile.bHud = !Profile.bHud;
		Profile.Save();
		break;
	case EDock::Time: NextTimeOfDay(); break;
	case EDock::Weather: NextWeather(); break;
	case EDock::Route:
		if (Rides)
		{
			Rides->ShowRoutes();
		}
		break;
	case EDock::Look: SetFreeLook(true); break;
	case EDock::Pause:
		if (Rides)
		{
			Rides->ShowPause();
		}
		break;
	default: break;
	}
}

void ARidePawn::PhoneRemote(float Dt)
{
	namespace U = Veloverse::Units;
	for (const FString& Cmd : Veloverse::PhoneBridge::TakeCommands())
	{
		PhoneCommand(Cmd);
	}
	PhoneStateTimer -= Dt;
	if (PhoneStateTimer > 0.f || !Veloverse::PhoneBridge::Watching())
	{
		return;
	}
	PhoneStateTimer = 0.2f;
	auto Quote = [](const FString& In)
	{
		return TEXT("\"") + In.Replace(TEXT("\\"), TEXT("\\\\")).Replace(TEXT("\""), TEXT("\\\"")) + TEXT("\"");
	};
	TArray<FString> Fields;
	Fields.Add(FString::Printf(TEXT("\"on\":%s,\"paused\":%s,\"done\":%s"), bStarted ? TEXT("true") : TEXT("false"),
	                           bPaused ? TEXT("true") : TEXT("false"), bFinished ? TEXT("true") : TEXT("false")));
	Fields.Add(FString::Printf(TEXT("\"t\":%.1f,\"w\":%.0f,\"rpm\":%.0f,\"hr\":%.0f,\"ftp\":%.0f"), Elapsed,
	                           Reading.Watts, Reading.CadenceRpm, FMath::Max(0.0, Reading.HeartRateBpm), Ftp));
	Fields.Add(FString::Printf(TEXT("\"imp\":%s,\"spd\":%.1f,\"grade\":%.1f,\"dist\":%.2f"),
	                           U::bImperial ? TEXT("true") : TEXT("false"), U::Speed(Speed), Grade * 100.f,
	                           U::Long(Ridden() / 100.0)));
	Fields.Add(FString::Printf(TEXT("\"view\":%d,\"hud\":%s,\"diff\":%.0f"), static_cast<int32>(View()),
	                           Profile.bHud ? TEXT("true") : TEXT("false"), Profile.Difficulty));
	if (GraphicsOffer >= 0)
	{
		Fields.Add(FString::Printf(TEXT("\"gfx\":{\"from\":\"%s\",\"to\":\"%s\",\"fps\":%.0f}"),
		                           QualityName(Profile.GraphicsQuality), QualityName(GraphicsOffer), GraphicsOfferFps));
	}
	if (Track && Track->Length() > 0.f)
	{
		// The route, how far along it the rider is, and its height profile for the phone's strip.
		const float Len = Track->Length();
		const float Along = FMath::Fmod(static_cast<float>(FMath::Max(Distance, 0.0)), Len);
		TArray<FString> Heights;
		for (int32 I = 0; I < 64; ++I)
		{
			Heights.Add(FString::Printf(TEXT("%.0f"), Track->Height(Len * I / 63.f) / 100.f));
		}
		Fields.Add(FString::Printf(TEXT("\"route\":%d,\"title\":%s,\"len\":%.2f,\"at\":%.4f,\"profile\":[%s]"),
		                           RouteIndex(), *Quote(Track->Title), U::Long(Len / 100.0), Along / Len,
		                           *FString::Join(Heights, TEXT(","))));
	}
	TArray<FString> Titles;
	for (const URideTrack* R : Routes)
	{
		Titles.Add(Quote(R ? R->Title : FString()));
	}
	Fields.Add(FString::Printf(TEXT("\"routes\":[%s]"), *FString::Join(Titles, TEXT(","))));
	if (Workout.Active() && !Workout.Done())
	{
		const Veloverse::FWorkout& Plan = Workout.Workout();
		TArray<FString> Steps;
		for (const Veloverse::FWorkoutStep& S : Plan.Steps)
		{
			Steps.Add(FString::Printf(TEXT("[%.0f,%.3f,%.3f,%d,%s]"), S.Seconds, S.Start, S.End, S.bFree ? 1 : 0,
			                          *Quote(UTF8_TO_TCHAR(S.Label.c_str()))));
		}
		const TOptional<double> Target = WorkoutTarget();
		Fields.Add(FString::Printf(TEXT("\"wo\":{\"name\":%s,\"i\":%d,\"left\":%.1f,\"in\":%.1f,\"tgt\":%.0f,\"bias\":%.2f,"
		                                "\"erg\":%s,\"steps\":[%s]}"),
		                           *Quote(UTF8_TO_TCHAR(Plan.Name.c_str())), static_cast<int32>(Workout.StepIndex()),
		                           Workout.StepLeft(), Workout.InStep(), Target ? *Target : -1.0, WorkoutBias,
		                           bErg ? TEXT("true") : TEXT("false"), *FString::Join(Steps, TEXT(","))));
	}
	Veloverse::PhoneBridge::PublishState(TEXT("{") + FString::Join(Fields, TEXT(",")) + TEXT("}"));
}

// A command from the phone's bike computer: the same as the dock's button or the key.
void ARidePawn::PhoneCommand(const FString& Cmd)
{
	ARidePlayerController* Rides = GetController<ARidePlayerController>();
	FString Name, Arg;
	if (!Cmd.Split(TEXT(":"), &Name, &Arg))
	{
		Name = Cmd;
	}
	const int32 N = FCString::Atoi(*Arg);
	UE_LOG(LogTemp, Display, TEXT("PHONE: %s"), *Cmd);
	if (Name == TEXT("pause") && Rides && bStarted && !bPaused && !bFinished)
	{
		Rides->ShowPause();
	}
	else if (Name == TEXT("resume") && Rides && bStarted && bPaused && !bFinished)
	{
		Rides->Resume();
	}
	else if (Name == TEXT("view"))
	{
		CycleView();
	}
	else if (Name == TEXT("hud"))
	{
		Profile.bHud = !Profile.bHud;
		SaveProfile();
	}
	else if (Name == TEXT("diff"))
	{
		Profile.Difficulty = FMath::Clamp(Profile.Difficulty + N, 0.f, 100.f);
		SaveProfile();
	}
	else if (Name == TEXT("gfx"))
	{
		AnswerGraphicsOffer(N == 1);
	}
	else if (Name == TEXT("route") && Routes.IsValidIndex(N) && bStarted && !bFinished && N != RouteIndex())
	{
		UseRoute(N);
		UseStart(0);
		if (bPaused && Rides)
		{
			Rides->Resume();
		}
	}
	else if (Workout.Active() && !Workout.Done())
	{
		if (Name == TEXT("skip"))
		{
			Workout.Skip();
		}
		else if (Name == TEXT("bias"))
		{
			WorkoutBias = FMath::Clamp(WorkoutBias + N / 100.f, -0.5f, 0.5f);
		}
		else if (Name == TEXT("erg"))
		{
			bErg = !bErg;
			Profile.bErg = bErg;
			SaveProfile();
		}
	}
}

void ARidePawn::SaveProfile() const
{
	// Test rides share the player's profile file, so the settings they change stay in memory.
	if (!Automated())
	{
		Profile.Save();
	}
}

void ARidePawn::NextTimeOfDay()
{
	Profile.TimeOfDay = (Profile.TimeOfDay + 1) % Veloverse::TimeOfDayCount;
	Profile.Save();
	ApplyWeather();
}

void ARidePawn::NextWeather()
{
	// The HUD's weather pill steps through the pause menu's choices: auto, then clear, overcast
	// and rain, and round to auto again.
	Profile.Weather = (Profile.Weather + 1) % 4;
	Profile.Save();
	ApplyWeather();
}

void ARidePawn::Docking(APlayerController& Player)
{
	using Veloverse::EDock;
	// The keys work with the dock up or away, and in free look.
	if (Player.WasInputKeyJustPressed(EKeys::Tab))
	{
		SetFreeLook(!bFreeLook);
		return;
	}
	const TPair<FKey, EDock> Keys[] = {{EKeys::V, EDock::View}, {EKeys::M, EDock::Motion}, {EKeys::G, EDock::Graphs},
		{EKeys::H, EDock::Hud}, {EKeys::T, EDock::Time}, {EKeys::C, EDock::Weather}, {EKeys::R, EDock::Route}};
	for (const TPair<FKey, EDock>& Key : Keys)
	{
		if (Player.WasInputKeyJustPressed(Key.Key))
		{
			PressDock(Key.Value);
			return;
		}
	}
	const float Dt = GetWorld() ? GetWorld()->GetDeltaSeconds() : 0.f;
	FreeLookHint.Tick(Dt, false);
	if (bFreeLook)
	{
		DockHover = -1;
		Dock.Tick(Dt, false);
		return;
	}
	// The pointer in the HUD's frame: 720 tall, as wide as the screen's shape makes it.
	FVector2D Size(0.0, 0.0);
	if (GEngine && GEngine->GameViewport)
	{
		GEngine->GameViewport->GetViewportSize(Size);
	}
	float Mx = 0.f, My = 0.f;
	const bool bOnScreen = Size.Y > 0.0 && Player.GetMousePosition(Mx, My);
	const float HudMul = FMath::Clamp(Profile.HudScale / 100.f, 0.7f, 1.25f) * 0.9f;
	const float K = bOnScreen ? 720.f / (static_cast<float>(Size.Y) * HudMul) : 0.f;
	const FVector2f Now(Mx * K, My * K);
	if (bOnScreen && MouseAt.X >= 0.f && FVector2f::Distance(Now, MouseAt) > 0.5f)
	{
		Dock.Moved();
	}
	MouseAt = bOnScreen ? Now : FVector2f(-1.f, -1.f);
	const Veloverse::FDockLayout L =
		Veloverse::LayoutDock(static_cast<float>(Size.X) * K, 720.f / HudMul, Dock.Shown);
	DockHover = bOnScreen ? L.Hit(Now.X, Now.Y) : -1;
	const Veloverse::FTurnBarLayout TurnLayout =
		(JunctionTurn.Upcoming.has_value() && !bFinished)
			? Veloverse::LayoutTurnBar(static_cast<float>(Size.X) * K, 720.f / HudMul,
			                           static_cast<int>(JunctionTurn.Upcoming->Options.size()), Dock.Shown, Profile.bGraphs)
			: Veloverse::FTurnBarLayout{};
	TurnHover = (bOnScreen && TurnLayout.Count > 0) ? TurnLayout.Hit(Now.X, Now.Y) : -1;
	const bool bHeld = Player.IsInputKeyDown(EKeys::LeftMouseButton) || Player.IsInputKeyDown(EKeys::RightMouseButton);
	if (Player.WasInputKeyJustPressed(EKeys::LeftMouseButton) || Player.WasInputKeyJustPressed(EKeys::RightMouseButton))
	{
		bPressOnDock = DockHover >= 0 || TurnHover >= 0;
		if (Player.WasInputKeyJustPressed(EKeys::LeftMouseButton))
		{
			if (TurnHover >= 0 && JunctionTurn.Upcoming.has_value())
			{
				JunctionTurn.SelectIndex(TurnHover);
			}
			else if (DockHover >= 0)
			{
				PressDock(static_cast<EDock>(DockHover));
			}
		}
	}
	else if (!bHeld)
	{
		bPressOnDock = false;
	}
	Dock.Tick(Dt, DockHover >= 0 || TurnHover >= 0 || bPressOnDock);
	// The cursor goes with the dock (or turn bar), and while a drag turns the head.
	const bool bDragging = bHeld && !bPressOnDock;
	Player.CurrentMouseCursor = (Dock.Visible() || TurnHover >= 0) && !bDragging ? EMouseCursor::Default : EMouseCursor::None;
}

bool ARidePawn::Backdrop(const URideTrack*& On, double& At) const
{
	// The design board's backdrop: the pine valley near the top of Vael, where its camera stood
	// (the world's "ride_02_vael" view, in metres), on whichever route passes within 50 m of it.
	// -RideBackdropIn=NAME and -RideBackdrop=METRES look from a way into a named stretch instead.
	TArray<const URideTrack*> Order = {Track.Get()};
	for (const URideTrack* Each : Routes)
	{
		Order.AddUnique(Each);
	}
	FString In;
	float Into = 0.f;
	FParse::Value(FCommandLine::Get(), TEXT("RideBackdrop="), Into);
	if (!FParse::Value(FCommandLine::Get(), TEXT("RideBackdropIn="), In))
	{
		for (const Veloverse::FMapBackdropSpot& Spot : CurrentMap().BackdropSpots)
		{
			const FVector Where(Spot.XCm, Spot.YCm, 0.0);
			for (const URideTrack* Each : Order)
			{
				if (!Each || Each->Length() <= 0.f)
				{
					continue;
				}
				const float S = Each->Nearest(Where);
				if (FVector::Dist2D(Each->Point(S, 0.f), Where) < Spot.RadiusCm)
				{
					On = Each;
					At = S + Into * 100.0;
					return true;
				}
			}
		}
		return false;
	}
	for (const URideTrack* Each : Order)
	{
		for (const FRideStretch& Stretch : Each ? Each->Stretches : TArray<FRideStretch>())
		{
			if (Stretch.Name.Equals(In, ESearchCase::IgnoreCase))
			{
				On = Each;
				At = (Stretch.Metres + Into) * 100.0;
				return true;
			}
		}
	}
	return false;
}

void ARidePawn::FindWeather()
{
	for (TActorIterator<ADirectionalLight> It(GetWorld()); It && !Sun.IsValid(); ++It)
	{
		Sun = Cast<UDirectionalLightComponent>(It->GetLightComponent());
	}
	for (TActorIterator<ASkyLight> It(GetWorld()); It && !SkyLight.IsValid(); ++It)
	{
		SkyLight = It->GetLightComponent();
	}
	for (TActorIterator<AExponentialHeightFog> It(GetWorld()); It && !Fog.IsValid(); ++It)
	{
		Fog = It->GetComponent();
	}
	for (TActorIterator<ASkyAtmosphere> It(GetWorld()); It && !Atmosphere.IsValid(); ++It)
	{
		Atmosphere = It->GetComponent();
		if (Atmosphere.IsValid())
		{
			Rayleigh = Atmosphere->RayleighScatteringScale;
			Mie = Atmosphere->MieScatteringScale;
			Absorption = Atmosphere->OtherAbsorptionScale;
			UE_LOG(LogTemp, Display, TEXT("WEATHER atmosphere rayleigh %.4f mie %.4f"), Rayleigh, Mie);
		}
	}
	for (TActorIterator<APostProcessVolume> It(GetWorld()); It && !Post.IsValid(); ++It)
	{
		Post = *It;
	}
}

void ARidePawn::ApplyWeather()
{
	// The automated stills keep the level's light, which is what they review, unless their profile
	// names a time of day or a weather: then they ride the rider's sky, so QA can see the evening
	// or the rain a rider picks.
	// Pin the live Auto cycle for stills without advancing the ride or particle clock.
	static float AutoDaySeconds = 0.f;
	static const bool bPinAuto = FParse::Value(FCommandLine::Get(), TEXT("RideAutoDaySeconds="), AutoDaySeconds);
	const bool bLevelCapture = Automated() && !bPinAuto;
	const bool bQaSky = Veloverse::KeepsLevelSky(bLevelCapture, RideTimeOfDay(), RideWeather());
	const bool bAutoDay = !bLevelCapture && RideTimeOfDay() == 0;
	const bool bOwn = bQaSky || (RideWeather() == 0 && RideTimeOfDay() == 0 && !bAutoDay);
	if (!Track || (Track->Weather.Num() == 0 && bQaSky))
	{
		return;
	}
	FRideWeather W;
	float Azimuth = Track->SunAzimuth;
	if (Track->Weather.Num() > 0)
	{
		W = Track->WeatherAt(Track->Wrap(static_cast<float>(Distance)) / 100.f);
	}
	else
	{
		// Live gameplay with no weather rows: default to cinematic Golden Hour instead of flat 34° / 90k lux.
		W.Elevation = 14.f;
		W.Lux = 72000.f;
		W.Fog = 0.008f;
		W.Sky = 0.95f;
		Azimuth = 110.f;
	}
	const auto DayBlend = Veloverse::RideDayBlend(bAutoDay, RideTimeOfDay(), bPinAuto ? AutoDaySeconds : Elapsed);
	const int32 EffectiveDayPart = DayBlend.DayPart;
	bool bHasBlendedDaylight = false;
	FDaylight BlendedDaylight = {};
	if (bAutoDay)
	{
		// Dynamic daylight progression in Auto mode: starts in bright, sculpted late morning
		// (25 deg) for a strong first impression, rises to midday (40 deg at ~20 min), descends
		// into warm golden-hour sunset (11 deg at ~55 min), and wraps smoothly on longer rides.
		// Blend FDaylight continuously so temperature, sky tint, fog, and mist never pop.
		const FDaylight Morning = DaylightFor(1, 25.f);
		const FDaylight Midday = DaylightFor(2, 40.f);
		const FDaylight Evening = DaylightFor(3, 11.f);
		const FDaylight LateMorning = LerpDaylight(Morning, Midday, 0.35f);
		const float T = DayBlend.T;
		if (DayBlend.From == 1)
		{
			W.Elevation = FMath::Lerp(25.f, 40.f, T);
			Azimuth += FMath::Lerp(-35.f, 0.f, T);
			BlendedDaylight = LerpDaylight(LateMorning, Midday, T);
		}
		else if (DayBlend.From == 2)
		{
			W.Elevation = FMath::Lerp(40.f, 11.f, T);
			Azimuth += FMath::Lerp(0.f, 65.f, T);
			BlendedDaylight = LerpDaylight(Midday, Evening, T);
		}
		else
		{
			W.Elevation = FMath::Lerp(11.f, 25.f, T);
			Azimuth += FMath::Lerp(65.f, -35.f, T);
			BlendedDaylight = LerpDaylight(Evening, LateMorning, T);
		}
		bHasBlendedDaylight = true;
		if (RideWeather() != 0)
		{
			Overrule(W, Azimuth, RideWeather(), 0);
		}
	}
	else if (!bOwn)
	{
		Overrule(W, Azimuth, RideWeather(), RideTimeOfDay());
	}
	// A trailer shot's own sun: -RideSunYaw= sets the light's yaw outright (the sun sits opposite,
	// at yaw - 180), so a capture can set the sun behind a skyline or over a bay.
	static float SunYaw = TNumericLimits<float>::Max();
	static const bool bSunYaw = FParse::Value(FCommandLine::Get(), TEXT("RideSunYaw="), SunYaw);
	if (bSunYaw)
	{
		Azimuth = SunYaw;
	}
	// And its height in degrees, so an evening shot in a wood can lift the sun over the canopy and
	// keep the evening's colour (the trailer's opening, 5 Dec: at 6.5 deg the bike read as black).
	static float SunPitch = 0.f;
	static const bool bSunPitch = FParse::Value(FCommandLine::Get(), TEXT("RideSunPitch="), SunPitch);
	if (bSunPitch)
	{
		W.Elevation = SunPitch;
	}
	SunHigh = W.Elevation;
	// Lumen's cached lighting holds EV N-12 to N+8 unclipped, N the ini's 6 (DefaultEngine.ini).
	// Frostholm's snow under a clear midday sun metered EV 14.9, and the engine printed its red
	// clipping warning over the ride (p4_midday vael_15000, 5 Dec). A sun of 20000 lux or more
	// takes 8 (EV -4 to 16); overcast, rain and dusk keep the ini's range and its dark end.
	static IConsoleVariable* PreExposure =
		IConsoleManager::Get().FindConsoleVariable(TEXT("r.EyeAdaptation.CachedLightingPreExposure"));
	static const float IniPreExposure = PreExposure ? PreExposure->GetFloat() : 6.f;
	if (PreExposure)
	{
		PreExposure->Set(W.Lux >= 20000.f ? FMath::Max(IniPreExposure, 8.f) : IniPreExposure, ECVF_SetByCode);
	}
	DayPart = bOwn ? 0 : EffectiveDayPart;
	// Rain and overcast keep the plain light: no mist or amber under cloud.
	const FDaylight D = (bHasBlendedDaylight && !bOwn && RideWeather() < 2)
	                        ? BlendedDaylight
	                        : DaylightFor(bOwn || RideWeather() >= 2 ? 0 : EffectiveDayPart, W.Elevation);
	bool bInSnowRegion = false;
	float AuroraRegion = 0.f;
	if (Track && !Track->Stretches.IsEmpty())
	{
		const double LenM = FMath::Max(Track->Length() / 100.0, 1.0);
		const double WrapM = FMath::Fmod(FMath::Fmod(Distance / 100.0, LenM) + LenM, LenM);
		FString StretchName = Track->Stretches[0].Name;
		for (const FRideStretch& Stretch : Track->Stretches)
		{
			if (Stretch.Metres <= WrapM)
			{
				StretchName = Stretch.Name;
			}
		}
		bInSnowRegion = Veloverse::Maps::RegionFlagsFor(CurrentMap(), TCHAR_TO_UTF8(*StretchName)).bSnow;
		if (bInSnowRegion && Veloverse::IsNight(RideTimeOfDay()))
		{
			AuroraRegion = Veloverse::AuroraRegionWeight(
			    Track->Stretches, WrapM, LenM, CurrentMap().Id, [this](const FRideStretch& Row) {
				    return Veloverse::Maps::RegionFlagsFor(CurrentMap(), TCHAR_TO_UTF8(*Row.Name)).bSnow;
			    });
		}
	}
	CurrentSnow = (W.Rain > 0.001f && bInSnowRegion) ? 1.f : 0.f;
	const float EffWet = FMath::Lerp(CurrentSnow > 0.5f ? W.Wet * 0.25f : W.Wet, 0.75f, CaveCover);
	if (Track->Collection)
	{
		if (UMaterialParameterCollectionInstance* Values = GetWorld()->GetParameterCollectionInstance(Track->Collection))
		{
			Values->SetScalarParameterValue(TEXT("Rain"), CaveCover > 0.f ? 0.f : W.Rain);
			Values->SetScalarParameterValue(TEXT("Wet"), EffWet);
			Values->SetScalarParameterValue(TEXT("Snow"), CurrentSnow);
		}
	}
	CurrentRain = W.Rain;
	CurrentWet = EffWet;
	// Legacy rain shells only draw if 3D RainParticles is not active.
	Rain->SetVisibility(CaveCover == 0.f && !bUseRainParticles && W.Rain > 0.001f);
	const bool bNight = !bOwn && Veloverse::IsNight(RideTimeOfDay());
	const float Cloud =
	    Veloverse::CloudCoverFor(bOwn ? 0 : RideTimeOfDay(), RideWeather(), W.Lux, W.Elevation);
	const float Thick = FMath::Pow(Cloud, 1.5f);
	const float Noon = bNight ? 0.f : ClearNoon(W.Elevation, Cloud);
	const FVector RiderPos = Track->Point(Track->Wrap(static_cast<float>(Distance)), 0.f);
	CurrentClearNight = bNight ? Veloverse::ClearNightSkyFactor(RideTimeOfDay(), Cloud) : 0.f;
	CurrentAurora = CurrentClearNight * AuroraRegion;
	// Vael's high wooded pass is in deep terrain shadow. Restore diffuse light
	// smoothly with altitude, without raising the headlight exposure on pacers.
	const float Pass = bNight
	    ? Veloverse::VaelMistWeight(RiderPos.X, RiderPos.Y, CurrentMap().Id)
	          * FMath::SmoothStep(150.f, 350.f, static_cast<float>(RiderPos.Z * 0.01))
	    : 0.f;
	if (bNight)
	{
		// Clouds dim the moon but open exposure. Keep the pass fill in weather,
		// scaled down accordingly. Lift the shadowed navy jersey against snow.
		const float Base = FMath::Lerp(65000.f, 165000.f, AuroraRegion);
		const float Peak = FMath::Lerp(450000.f, 300000.f, Cloud);
		NightFill->SetIntensity(FMath::Lerp(Base, Peak, Pass));
	}
	// The authored daytime cloud layer still catches the moon on a clear night.
	// Hide only a visible layer, and restore it when entering weather or returning to day.
	if (CurrentClearNight > 0.f && !HiddenNightCloud.IsValid())
	{
		for (TActorIterator<AVolumetricCloud> It(GetWorld()); It; ++It)
		{
			if (!It->IsHidden())
			{
				HiddenNightCloud = *It;
				It->SetActorHiddenInGame(true);
				break;
			}
		}
	}
	else if (CurrentClearNight == 0.f && HiddenNightCloud.IsValid())
	{
		HiddenNightCloud->SetActorHiddenInGame(false);
		HiddenNightCloud.Reset();
	}
	if (bNight != bNightLighting)
	{
		bNightLighting = bNight;
		if (auto* Collection = LoadObject<UMaterialParameterCollection>(
		        nullptr, TEXT("/Game/Coast/Materials/MPC_Night.MPC_Night")))
		{
			if (auto* Values = GetWorld()->GetParameterCollectionInstance(Collection))
			{
				Values->SetScalarParameterValue(TEXT("Night"), bNight ? 1.f : 0.f);
			}
		}
	}
	const Veloverse::FNightLight NightL = Veloverse::NightLightFor(RideWeather(), CurrentAurora);
	const FDaylight EffD = bNight
	                           ? FDaylight{NightL.TemperatureK,
	                                       FLinearColor(NightL.SkyTint[0], NightL.SkyTint[1], NightL.SkyTint[2]),
	                                       NightL.Shafts, NightL.Haze,
	                                       FColor(NightL.FogTint[0], NightL.FogTint[1], NightL.FogTint[2]), 0.f}
	                           : D;
	if (Sun.IsValid())
	{
		// The dynamic shell is not in Lumen’s baked distance field. Keep
		// exterior bounce out of the deep cut, fading before each mouth.
		Sun->SetIntensity(W.Lux * (1.f - CaveCover));
		SunLux = W.Lux;
		Sun->SetVolumetricScatteringIntensity(EffD.Shafts);
		Sun->SetUseTemperature(true);
		Sun->SetTemperature(EffD.Temperature);
		// Cloud hides the sun's disc and spreads its light: widen the source as the light falls
		// below a clear day's, so a rain sky's shadows go soft and faint instead of sharp.
		if (SunAngle < 0.f)
		{
			SunAngle = Sun->LightSourceAngle;
			UE_LOG(LogTemp, Display, TEXT("WEATHER first apply: sun %s lux %.0f angle %.2f sky %.2f fog %.3f rain %.1f"),
				*Sun->GetName(), W.Lux, SunAngle, W.Sky, W.Fog, W.Rain);
		}
		Sun->SetLightSourceAngle(FMath::Lerp(SunAngle, 12.f, Thick));
		// Turned only on a real change: a sun that turns at all is a moving light to the virtual
		// shadow maps, which then redraw their pages each frame at the moving light's coarser
		// resolution. The route's rows ease the sun's height along it; steps of a quarter degree
		// shift a bike's shadow by millimetres.
		const FRotator Aim(-W.Elevation, Azimuth, 0.f);
		if (!Aim.Equals(SunAim, 0.25f))
		{
			Sun->GetOwner()->SetActorRotation(Aim);
			SunAim = Aim;
			UE_LOG(LogTemp, Display, TEXT("RIDE sun turned to %.1f high, %.0f round"), W.Elevation, Azimuth);
		}
	}
	// The street and trail lamps (MPC_Grass "Lamps", climb_world's lamp glass): lit while the sun
	// is low, so on a morning (10 degrees) and an evening (13) but not at midday (40), and half lit
	// under a thick cloud. Always full on at night.
	{
		const float Low = 1.f - FMath::SmoothStep(16.f, 24.f, W.Elevation);
		const float Lamps = bNight ? 1.f : FMath::Max(Low, 0.5f * Thick);
		if (!FMath::IsNearlyEqual(Lamps, LampsSet, 0.01f))
		{
			if (UMaterialParameterCollection* Collection = LoadObject<UMaterialParameterCollection>(nullptr, GrassCollection))
			{
				if (UMaterialParameterCollectionInstance* Values = GetWorld()->GetParameterCollectionInstance(Collection))
				{
					Values->SetScalarParameterValue(TEXT("Lamps"), Lamps);
					LampsSet = Lamps;
					UE_LOG(LogTemp, Display, TEXT("RIDE lamps %.2f at a sun %.1f high"), Lamps, W.Elevation);
				}
			}
		}
	}
	// An overcast sky is grey-white to the zenith, not blue: thin Rayleigh scattering and thicken haze
	// under cloud, while deepening clear/golden-hour sky luminance so it never washes pale white.
	if (Atmosphere.IsValid())
	{
		// Only on a change: this runs five times a second and each set re-sends the atmosphere.
		const float R = Rayleigh * FMath::Lerp(1.f, 0.05f, Thick); // 0.15 left a violet cast (out/qa/cloudy7)
		const float M = Mie * EffD.Haze * FMath::Lerp(1.f, 2.5f, Thick);
		if (!FMath::IsNearlyEqual(R, Atmosphere->RayleighScatteringScale, 1e-5f)
			|| !FMath::IsNearlyEqual(M, Atmosphere->MieScatteringScale, 1e-5f))
		{
			Atmosphere->SetRayleighScatteringScale(R);
			Atmosphere->SetMieScatteringScale(M);
			Atmosphere->SetOtherAbsorptionScale(Absorption * FMath::Lerp(1.f, 0.05f, Thick));
		}
		const FLinearColor SkyLum =
		    bNight
		        ? FLinearColor(NightL.SkyLuminance[0], NightL.SkyLuminance[1], NightL.SkyLuminance[2], 1.f)
		        : FMath::Lerp(FLinearColor(0.72f, 0.72f, 0.75f, 1.f), FLinearColor(1.f, 1.f, 1.f, 1.f), Thick);
		if (!Atmosphere->SkyLuminanceFactor.Equals(SkyLum, 1e-4f))
		{
			Atmosphere->SetSkyLuminanceFactor(SkyLum);
		}
	}
	if (SkyLight.IsValid())
	{
		float SkyMul = 1.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideSkyMul="), SkyMul);
		SkyMul *= 1.f - CaveCover;
		if (bNight)
		{
			SkyLight->SetIntensity(NightL.SkyIntensity * NightL.SkyFill * SkyMul);
			SkyLight->SetLightColor(EffD.SkyTint);
		}
		else
		{
			// At low sun (morning/evening, <=18 deg) under clear sky, the sky dome is dimmer while the
			// 72k lux sun holds auto-exposure high, crushing deep forest shade to near-black. Boost sky
			// fill smoothly at low sun so shaded riders and woods stay readable without flattening midday.
			const float LowSunClear = (1.f - Cloud) * (1.f - FMath::SmoothStep(10.f, 22.f, W.Elevation));
			const float LowSunTarget = EffectiveDayPart == 1 ? 2.65f : 2.15f;
			SkyLight->SetIntensity(W.Sky * FMath::Lerp(1.f, LowSunTarget, LowSunClear)
				* FMath::Lerp(1.f, NoonSkyFill, Noon) * SkyMul);
			SkyLight->SetLightColor(EffD.SkyTint);
		}
	}
	// For captures: thin (or thicken) the haze and the low mist, e.g. so peaks against a low sun
	// keep their shape (the teaser's bridge, 5 Dec). -RideValleyMist=0 keeps sea-level mist
	// everywhere (for paired before/after benchmarks).
	static float FogMul = 1.f;
	static const bool bFogMul = FParse::Value(FCommandLine::Get(), TEXT("RideFogMul="), FogMul);
	(void)bFogMul;
	static int32 ValleyMistOpt = 1;
	static const bool bValleyMistOpt = FParse::Value(FCommandLine::Get(), TEXT("RideValleyMist="), ValleyMistOpt);
	(void)bValleyMistOpt;
	// Keep Vael in the control for paired Frostholm captures.
	static const bool bFrost = !FParse::Param(FCommandLine::Get(), TEXT("RideNoFrostMist"));
	// The moon also has positive elevation; only daylight can drive mist and snow.
	const float MistAmount = bNight ? 0.f : D.Mist * FMath::SmoothStep(0.f, 5.f, W.Elevation);
	const float Frost = !bNight && bFrost && ValleyMistOpt != 0
	    ? Veloverse::FrostholmWeight(RiderPos.X, RiderPos.Y, CurrentMap().Id) : 0.f;
	const float Flurry = Frost > 0.f && W.Rain == 0.f
	    ? Veloverse::PassFlurry(Frost, Veloverse::MorningMistFraction(MistAmount, Cloud), RiderPos.Z * 0.01f, Elapsed)
	    : 0.f;
	PassSnow = 0.18f * Flurry;
	if (Fog.IsValid())
	{
		// A passing veil in the primary haze, not a second layer above the skyline.
		Fog->SetFogDensity((bNight ? NightL.FogDensity : W.Fog + 0.012f * Flurry) * FogMul);
		Fog->SetVolumetricFog(true);
		Fog->SetStartDistance(0.f);
		Fog->SetFogHeightFalloff(0.02f);
		Fog->SetVolumetricFogAlbedo(EffD.FogTint);
		if (bInnerSound)
		{
			// The fog takes the sky's average colour, a deep blue, and is opaque at the horizon: a navy
			// band between the sea and a pale sky. Tint it to the clear sky's own horizon. Under cloud
			// and at night the average already is the horizon's colour.
			static const FLinearColor ClearHorizon = []
			{
				FVector Tint(7.5f, 5.6f, 3.5f);
				FString Arg;
				TArray<FString> Parts;
				// For captures: -RideFogTint=R,G,B
				if (FParse::Value(FCommandLine::Get(), TEXT("RideFogTint="), Arg, false)
					&& Arg.ParseIntoArray(Parts, TEXT(",")) == 3)
				{
					Tint = FVector(FCString::Atof(*Parts[0]), FCString::Atof(*Parts[1]), FCString::Atof(*Parts[2]));
				}
				return FLinearColor(Tint);
			}();
			const FLinearColor Ambient = FMath::Lerp(ClearHorizon, FLinearColor::White, bNight ? 1.f : Thick);
			if (!Fog->SkyAtmosphereAmbientContributionColorScale.Equals(Ambient, 1e-3f))
			{
				Fog->SetSkyAtmosphereAmbientContributionColorScale(Ambient);
			}
		}
		const Veloverse::FHeightFogLayer MistLayer = Veloverse::MistLayerFor(
		    RiderPos.X, RiderPos.Y, CurrentMap().Id, MistAmount, Cloud, ValleyMistOpt != 0, bFrost);
		// The second fog's height is from the fog actor's.
		const float MistDensity = MistLayer.Density * FogMul;
		const float MistOffset = MistLayer.BaseCm - Fog->GetComponentLocation().Z;
		if (!FMath::IsNearlyEqual(Fog->SecondFogData.FogDensity, MistDensity, 1e-4f)
			|| !FMath::IsNearlyEqual(Fog->SecondFogData.FogHeightFalloff, MistLayer.HeightFalloff, 1e-4f)
			|| !FMath::IsNearlyEqual(Fog->SecondFogData.FogHeightOffset, MistOffset, 1.f))
		{
			const bool bLogMist = !FMath::IsNearlyEqual(Fog->SecondFogData.FogDensity, MistDensity, 0.004f)
				|| !FMath::IsNearlyEqual(Fog->SecondFogData.FogHeightFalloff, MistLayer.HeightFalloff, 0.04f)
				|| !FMath::IsNearlyEqual(Fog->SecondFogData.FogHeightOffset, MistOffset, 500.f);
			FExponentialHeightFogData Mist;
			Mist.FogDensity = MistDensity;
			Mist.FogHeightFalloff = MistLayer.HeightFalloff;
			Mist.FogHeightOffset = MistOffset;
			Fog->SetSecondFogData(Mist);
			if (bLogMist)
			{
				UE_LOG(LogTemp, Display,
					TEXT("WEATHER daylight %d: sun %.0f K, haze %.2f, mist %.3f falloff %.3f base %.0f cm (fog at Z %.0f cm)"),
					RideTimeOfDay(), EffD.Temperature, EffD.Haze, MistDensity, MistLayer.HeightFalloff,
					MistLayer.BaseCm, Fog->GetComponentLocation().Z);
			}
		}
	}
	if (Post.IsValid())
	{
		// Exposure stays within a few stops of what the light calls for, with tighter min brightness
		// so shaded forests keep deep contrast instead of lifting to flat grey.
		const float Ev = FMath::Log2((W.Lux + 8000.f * W.Sky) / 2.5f);
		Post->Settings.bOverride_AutoExposureMinBrightness = true;
		Post->Settings.bOverride_AutoExposureMaxBrightness = true;
		if (bNight)
		{
			Post->Settings.AutoExposureMinBrightness = Ev - NightL.ExposureMinBelowEv;
			Post->Settings.AutoExposureMaxBrightness = Ev + NightL.ExposureMaxAboveEv;
		}
		else
		{
			// Under cloud the sky term over-reads the light by stops (8000 lux a unit of a grey sky), and
			// the floor held a rain morning near black with the headlight on (Gemini, 27 Nov): let the
			// exposure open up to three stops further as the cloud thickens.
			Post->Settings.AutoExposureMinBrightness = Ev - 2.6f - 4.5f * Thick;
			Post->Settings.AutoExposureMaxBrightness = Ev + 0.5f;
		}
		// Meter the lanterns rather than the exterior sun/moon. Open the
		// histogram limits over the first twelve metres in either direction.
		auto& PP = Post->Settings;
		PP.AutoExposureMinBrightness = FMath::Lerp(PP.AutoExposureMinBrightness, 5.8f, CaveCover);
		PP.AutoExposureMaxBrightness = FMath::Lerp(PP.AutoExposureMaxBrightness, 7.f, CaveCover);
	}
	// A cloud sky is a white dome filling the top of the frame, and the histogram exposed for it left
	// the land dim. Open up under cloud, most at midday and least at a low sun, so an overcast noon
	// reads bright and its morning and evening keep their gloom. -RideCloudLift= sets the midday stop.
	{
		float CloudNoon = 1.0f;
		FParse::Value(FCommandLine::Get(), TEXT("RideCloudLift="), CloudNoon);
		const float ByDay = FMath::GetMappedRangeValueClamped(FVector2f(7.f, 40.f), FVector2f(0.75f, 1.f), W.Elevation);
		// Low-sun clear sky: +0.75 EV keeps sunlit morning asphalt unclipped while sky fill opens shade.
		float Eve = 0.75f;
		const bool bOverrideLift = FParse::Value(FCommandLine::Get(), TEXT("RideEveningLift="), Eve);
		// Keep explicit capture overrides absolute, including the original 1.20 EV preview.
		const float LocalLift = (bNight || bOverrideLift) ? 0.f : Veloverse::VaelMorningLift(
		    RiderPos.X, RiderPos.Y, CurrentMap().Id, MistAmount, Cloud, DayBlend.MorningEnvelope);
		const float LowSunFrac = 1.f - FMath::SmoothStep(10.f, 22.f, W.Elevation);
		const bool bLowSun = !bOwn && RideWeather() < 2 && LowSunFrac > 0.01f;
		float NightBiasExtra = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideNightBias="), NightBiasExtra);
		const float OutsideLift = bNight ? (NightL.ExposureBiasOffset + NightBiasExtra + 0.65f * Pass)
		                          : (CloudNoon * ByDay * Cloud + (bLowSun ? Eve * LowSunFrac : 0.f) + NoonLift * Noon);
		const float Lift = FMath::Lerp(OutsideLift, 0.7f, CaveCover);
		FPostProcessSettings Plain;
		CameraLook(Plain);
		const float Vignette = bNight ? 0.28f : FMath::Lerp(Plain.VignetteIntensity, NoonVignette, Noon);
		const float Contrast =
		    bNight ? 1.06f : FMath::Lerp(static_cast<float>(Plain.ColorContrast.X), NoonContrast, Noon);
		if (Camera && (LocalLift != VaelLift || !FMath::IsNearlyEqual(Lift, CloudLift, 0.01f)
			|| !FMath::IsNearlyEqual(Vignette, Camera->PostProcessSettings.VignetteIntensity, 0.002f)
			|| !FMath::IsNearlyEqual(Contrast, static_cast<float>(Camera->PostProcessSettings.ColorContrast.X), 0.002f)))
		{
			CloudLift = Lift;
			VaelLift = LocalLift;
			Camera->PostProcessSettings.AutoExposureBias = Plain.AutoExposureBias + BackdropEv + CloudLift + VaelLift;
			Camera->PostProcessSettings.ColorContrast = FVector4(Contrast, Contrast, Contrast, 1.f);
			Camera->PostProcessSettings.VignetteIntensity = Vignette;
			UE_LOG(LogTemp, Display, TEXT("WEATHER cloud, evening, noon and night lift %.2f stops (cloud %.2f, sun %.0f deg, aurora %.2f)"), Lift + VaelLift, Cloud, W.Elevation, CurrentAurora);
		}
	}
	// The bike computer's fallback brightness, by the light, until the view's exposure is known
	// (LightBikeScreen).
	BikeScreenGain = FMath::Max(25.f, (W.Lux + 8000.f * W.Sky) * 0.055f);
}

void ARidePawn::InitExposureWatch()
{
	if (!ExposureWatch.IsValid())
	{
		ExposureWatch = FSceneViewExtensions::NewExtension<FExposureWatch>();
	}
}

// The bike computer is unlit, so the view's auto-exposure scaled it: by the weather's light alone,
// the screen glared when the exposure opened up in a wood's shade (up to 3.8 stops) and dimmed in
// open sun. Its gain now undoes the exposure, so its white sits at one brightness on the display,
// as a backlit screen looks to an eye that has adapted to the scene.
void ARidePawn::LightBikeScreen(float Dt)
{
	if (!BikeScreen || !BikeScreen->IsVisible())
	{
		return;
	}
	InitExposureWatch();
	// The white the screen's Ink lands on before tone mapping: a clear, not glaring, panel.
	constexpr float ScreenWhite = 0.7f;
	const float Exposure = ExposureWatch->Get();
	const float Want = Exposure > 0.f ? FMath::Clamp(ScreenWhite / Exposure, 0.01f, 1.0e6f) : BikeScreenGain;
	const float Gain = Exposure > 0.f ? FMath::FInterpTo(ShownScreenGain, Want, Dt, 8.f) : Want;
	ShownScreenGain = Gain;
	BikeScreen->SetTintColorAndOpacity(FLinearColor(Gain, Gain, Gain, 1.f));
}

void ARidePawn::DrawBikeScreen(UCanvas* Canvas) const
{
	// The screen in the scene is drawn at the screen percentage and upscaled with the world, which
	// blurs its small text (the user, 1 Dec: "if its slightly blurry its much harder to read").
	// So its render target is drawn again over it by the HUD at the display's own resolution,
	// on the quad's projected corners. LightBikeScreen holds the scene copy at one brightness on
	// the display; this copy is past the tone mapper, so it takes that brightness directly.
	if (!Canvas || !BikeScreen || !BikeScreen->IsVisible())
	{
		return;
	}
	UTextureRenderTarget2D* Target = BikeScreen->GetRenderTarget();
	if (!Target || !Target->GetResource())
	{
		return;
	}
	// The quad's corners in the component's space, as FWidget3DSceneProxy builds it: U runs to
	// -Y and V to -Z about the pivot.
	const FVector2D Size = BikeScreen->GetCurrentDrawSize();
	const FVector2D Pivot = BikeScreen->GetPivot();
	const FTransform& ToWorld = BikeScreen->GetComponentTransform();
	FVector2D Corner[4];
	const FVector2D Uv[4] = {{0, 0}, {1, 0}, {1, 1}, {0, 1}};
	for (int32 K = 0; K < 4; ++K)
	{
		const FVector Local(0.f, Size.X * (Pivot.X - Uv[K].X), Size.Y * (Pivot.Y - Uv[K].Y));
		const FVector OnScreen = Canvas->Project(ToWorld.TransformPosition(Local));
		if (OnScreen.Z <= 0.f)
		{
			return; // behind the camera
		}
		Corner[K] = FVector2D(OnScreen.X, OnScreen.Y);
	}
	constexpr float Shown = 0.85f;
	const FLinearColor Tint(Shown, Shown, Shown, 1.f);
	TArray<FCanvasUVTri> Tris;
	const int32 Fan[2][3] = {{0, 1, 2}, {0, 2, 3}};
	for (const auto& F : Fan)
	{
		FCanvasUVTri& Tri = Tris.AddDefaulted_GetRef();
		Tri.V0_Pos = Corner[F[0]], Tri.V0_UV = Uv[F[0]], Tri.V0_Color = Tint;
		Tri.V1_Pos = Corner[F[1]], Tri.V1_UV = Uv[F[1]], Tri.V1_Color = Tint;
		Tri.V2_Pos = Corner[F[2]], Tri.V2_UV = Uv[F[2]], Tri.V2_Color = Tint;
	}
	FCanvasTriangleItem Item(Tris, Target->GetResource());
	Item.BlendMode = SE_BLEND_Opaque;
	Canvas->DrawItem(Item);
}

void ARidePawn::UpdateHeadlight(float Dt, const FString& StretchName)
{
	if (!Headlight)
	{
		return;
	}
	InitExposureWatch();
	const float Exposure = ExposureWatch->Get();
	const float SceneLum = Exposure > 1e-6f ? (1.f / Exposure) : (BikeScreenGain / 0.055f);
	// Switch the bike headlight on only in genuine low light (evening, night, overcast/rain, or sun < 10 deg)
	// — never in bright midday tree shade where L_World's non-physical sun has low SceneLum.
	const bool bNight = Veloverse::IsNight(RideTimeOfDay());
	const bool bLowLight = (RideTimeOfDay() == 3) || bNight || (RideWeather() >= 2) || (SunHigh < 10.f);
	const bool bWantLight = !bOnBackdrop && (bLowLight || CaveCover > 0.f);
	const float TargetAlpha = bWantLight ? 1.f : 0.f;
	if (bWantLight != bHeadlightWanted)
	{
		bHeadlightWanted = bWantLight;
		UE_LOG(LogTemp, Display, TEXT("RIDE headlight %s: lamps %.2f, sun %.1f, scene %.0f%s"),
		       bWantLight ? TEXT("on") : TEXT("off"), LampsSet, SunHigh, SceneLum,
		       bOnBackdrop ? TEXT(", on the start screen") : TEXT(""));
	}
	if (bNight != bHeadlightNightApplied)
	{
		bHeadlightNightApplied = bNight;
		// Aim slightly lower at night (StVZO-like cutoff) so the beam reads on asphalt ahead
		// without burning pacer riders' jerseys bright white right in front of the wheel.
		Headlight->SetRelativeRotation(FRotator(bNight ? -5.4f : -4.2f, 0.f, 0.f));
		Headlight->SetInnerConeAngle(bNight ? 10.f : 9.f);
		Headlight->SetOuterConeAngle(bNight ? 25.f : 28.f);
		Headlight->SetAttenuationRadius(bNight ? 6500.f : 6000.f);
	}
	HeadlightAlpha = FMath::Lerp(HeadlightAlpha, TargetAlpha, 1.f - FMath::Exp(-Dt / 0.5f));
	// Match the scene's lighting unit scale: night uses balanced candelas relative to moonlight
	// and street lamps; daytime evening uses physical lux scaling; L_World's default non-physical
	// sun (~6 lux) only needs ~280 cd to avoid blowing out foreground tarmac.
	const float BaseCandelas = bNight
	                               ? Veloverse::NightHeadlightCandelas(RideWeather())
	                               : ((SunLux > 1000.f) ? FMath::Clamp(SunLux * 4.5f, 120000.f, 360000.f) : 280.f);
	const float PeakCandelas = FMath::Max(0.f, FMath::Lerp(bLowLight ? BaseCandelas : 18000.f,
		                                                    18000.f, CaveCover) * HeadlightGain);
	Headlight->SetIntensity(PeakCandelas * HeadlightAlpha);
	Headlight->SetVisibility(HeadlightAlpha > 0.01f);
	// What it actually ran at, once it's fully up: k2's gains 1, 2 and 4 (1 Dec) shot identical frames.
	if (HeadlightAlpha > 0.99f && !bHeadlightLevelLogged)
	{
		bHeadlightLevelLogged = true;
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE headlight level: %.0f cd (gain %.2f x sun %.0f lux), set %.0f, units %d, radius %.0f cm"),
		       PeakCandelas, HeadlightGain, SunLux, Headlight->Intensity, (int32)Headlight->IntensityUnits,
		       Headlight->AttenuationRadius);
	}
}

float ARidePawn::CurrentExposureInverse() const
{
	if (ExposureWatch.IsValid())
	{
		const float Exposure = ExposureWatch->Get();
		if (Exposure > 1e-6f)
		{
			return FMath::Clamp(1.f / Exposure, 1.f, 1.0e6f);
		}
	}
	return FMath::Clamp(BikeScreenGain / 0.7f, 1.f, 1.0e6f);
}

// Both bridge actors are always loaded. Share the ten nearest-lamp lights with town;
// only the tightly bounded, shadowless architectural washes need dedicated spots.
void ARidePawn::AddBridgeLights(UStaticMeshComponent* Deck, bool bWest)
{
	const FTransform Frame = Deck->GetComponentTransform();
	auto Wash = [&](FVector Source, FVector Aim)
	{
		USpotLightComponent* L = NewObject<USpotLightComponent>(this);
		L->SetMobility(EComponentMobility::Movable);
		L->SetWorldLocation(Frame.TransformPosition(Source * 100.0));
		L->SetWorldRotation(Frame.TransformVector(Aim - Source).Rotation());
		L->SetIntensityUnits(ELightUnits::Candelas);
		L->SetLightColor(FLinearColor(1.f, 0.48f, 0.21f));
		L->SetInnerConeAngle(6.f);
		L->SetOuterConeAngle(bWest ? 27.f : 42.f);
		L->SetAttenuationRadius(bWest ? 3600.f : 1900.f);
		L->SetCastShadows(false);
		L->SetVolumetricScatteringIntensity(0.f);
		L->SetVisibility(false);
		L->RegisterComponent();
		BridgeWashes.Add(L);
	};
	const int Extent = bWest ? 600 : 60;
	for (int X = -Extent; X <= Extent; X += bWest ? 30 : 24)
	{
		for (int S : {-1, 1})
		{
			if (bWest && FMath::Abs(X) == 330)
			{
				for (int Face : {-1, 1})
				{
					for (double Z : {0., 30., 62.})
					{
						// Graze both faces of the outer corner, not just the portal.
						Wash(FVector(X + Face * 6.5, S * 10, Z), FVector(X + Face * 3, S * 7, Z + 14));
					}
				}
				continue;
			}
			if (!bWest)
			{
				Wash(FVector(X, S * 5.1, -1.69), FVector(X, S * 3.29, -8));
			}
			// Read the grade from the actual asphalt, not a second copy of the profile.
			const FVector At = Frame.TransformPosition(FVector(X * 100, 0, 0));
			FHitResult Hit;
			if (Deck->LineTraceComponent(Hit, At + FVector(0, 0, 300), At - FVector(0, 0, 1400),
			                             FCollisionQueryParams(SCENE_QUERY_STAT(BridgeLamp), true)))
			{
				LampBulbs.Add(Hit.ImpactPoint + Frame.TransformVector(FVector(0, S * (bWest ? 254 : 264), bWest ? 347 : 403)));
			}
		}
	}
}

void ARidePawn::UpdateLampLights(float Dt)
{
	// The lamps' bulbs: the trail's swan necks (M_TrailGlow) and the city's iron lamps
	// (M_LampBulb), instances in the level's feature and trail groups. Retry every 5 s if none
	// were streamed in yet (e.g. starting outside Harbor and riding into town).
	if (!bTownLampsFound && (LampScanTimer -= Dt) <= 0.f)
	{
		LampScanTimer = 5.f;
		const bool bFindBridges = BridgeWashes.IsEmpty();
		for (TActorIterator<AActor> It(GetWorld()); It; ++It)
		{
			if (UStaticMeshComponent* Deck = Cast<UStaticMeshComponent>(It->GetRootComponent()))
			{
				const UStaticMesh* Mesh = Deck->GetStaticMesh();
				if (bFindBridges && Mesh && IsSoundDeck(Mesh->GetName()))
				{
					AddBridgeLights(Deck, Mesh->GetName() == TEXT("WestSound"));
				}
			}
			TInlineComponentArray<UInstancedStaticMeshComponent*> Groups(*It);
			for (UInstancedStaticMeshComponent* Group : Groups)
			{
				const UMaterialInterface* Glass = Group ? Group->GetMaterial(0) : nullptr;
				const FString Name = Glass ? Glass->GetName() : FString();
				if (!Name.Contains(TEXT("M_TrailGlow")) && !Name.Contains(TEXT("M_LampBulb")))
				{
					continue;
				}
				const UStaticMesh* Mesh = Group->GetStaticMesh();
				const FVector LocalCenter = Mesh ? Mesh->GetBoundingBox().GetCenter() : FVector::ZeroVector;
				for (int32 I = 0; I < Group->GetInstanceCount(); ++I)
				{
					FTransform T;
					if (Group->GetInstanceTransform(I, T, true))
					{
						LampBulbs.Add(T.TransformPosition(LocalCenter));
						bTownLampsFound = true;
					}
				}
			}
		}
	}
	if (LampLights.IsEmpty() && !LampBulbs.IsEmpty())
	{
		LampPickTimer = 0.f;
		FParse::Value(FCommandLine::Get(), TEXT("RideLampCd="), LampCandelas);
		FParse::Value(FCommandLine::Get(), TEXT("RideHeadlightGain="), HeadlightGain);
		constexpr int32 Lights = 10;
		for (int32 I = 0; I < Lights && LampBulbs.Num() > 0; ++I)
		{
			USpotLightComponent* L = NewObject<USpotLightComponent>(this);
			L->SetMobility(EComponentMobility::Movable);
			L->SetupAttachment(RootComponent);
			L->SetUsingAbsoluteLocation(true);
			L->SetUsingAbsoluteRotation(true);
			L->SetIntensityUnits(ELightUnits::Candelas);
			L->SetIntensity(0.f);
			// Warm, as the glass: an old sodium-ish white, not the headlight's cool LED.
			L->SetLightColor(FLinearColor(1.0f, 0.78f, 0.52f));
			L->SetInnerConeAngle(38.f);
			L->SetOuterConeAngle(76.f);
			L->SetAttenuationRadius(3200.f);
			L->SetSourceRadius(12.f);
			L->SetVolumetricScatteringIntensity(1.2f); // a glow in the rain and haze under each lamp
			L->SetCastShadows(false);
			L->SetVisibility(false);
			L->SetWorldRotation(FRotator(-90.f, 0.f, 0.f));
			L->RegisterComponent();
			LampLights.Add(L);
			LampLightOf.Add(INDEX_NONE);
			LampLightAlpha.Add(0.f);
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE lamp lights: %d bulbs, %d lights at %.0f cd"), LampBulbs.Num(),
		       LampLights.Num(), LampCandelas);
	}
	if (LampLights.Num() == 0)
	{
		return;
	}
	const float On = bOnBackdrop ? 0.f : FMath::Clamp(LampsSet, 0.f, 1.f);
	for (USpotLightComponent* L : BridgeWashes)
	{
		const bool bTower = L->AttenuationRadius > 2000.f;
		const float WashDistance = FVector::Dist(GetActorLocation(), L->GetComponentLocation());
		const float Fade = 1.f - FMath::SmoothStep(140000.f, 180000.f, WashDistance);
		const float Gain = Veloverse::IsNight(RideTimeOfDay()) ? 0.36f : 1.f;
		L->SetIntensity((bTower ? 180000.f : 18000.f) * Gain * On * Fade);
		L->SetVisibility(On * Fade > 0.01f);
	}
	// The nearest lamps within 90 m, picked four times a second. A light keeps its lamp while it
	// stays among them, and a lamp fades in from 90 m to 60 m, so a swap at the edge doesn't pop.
	constexpr float Reach = 9000.f, Full = 6000.f;
	const FVector Here = GetActorLocation();
	LampPickTimer -= Dt;
	if (On > 0.f && LampPickTimer <= 0.f)
	{
		LampPickTimer = 0.25f;
		TArray<TPair<float, int32>> Near;
		for (int32 I = 0; I < LampBulbs.Num(); ++I)
		{
			const float D2 = FVector::DistSquared(LampBulbs[I], Here);
			if (D2 < Reach * Reach)
			{
				Near.Emplace(D2, I);
			}
		}
		Near.Sort([](const TPair<float, int32>& A, const TPair<float, int32>& B) { return A.Key < B.Key; });
		Near.SetNum(FMath::Min(Near.Num(), LampLights.Num()));
		TSet<int32> Wanted;
		for (const TPair<float, int32>& N : Near)
		{
			Wanted.Add(N.Value);
		}
		for (int32 L = 0; L < LampLights.Num(); ++L)
		{
			if (LampLightOf[L] != INDEX_NONE && !Wanted.Remove(LampLightOf[L]))
			{
				LampLightOf[L] = INDEX_NONE;
			}
		}
		for (int32 L = 0; L < LampLights.Num() && Wanted.Num() > 0; ++L)
		{
			if (LampLightOf[L] == INDEX_NONE)
			{
				const int32 Lamp = *Wanted.CreateConstIterator();
				Wanted.Remove(Lamp);
				LampLightOf[L] = Lamp;
				LampLightAlpha[L] = 0.f;
				// Just under the glass, so the head doesn't catch the brightest of its own light.
				LampLights[L]->SetWorldLocation(LampBulbs[Lamp] - FVector(0.f, 0.f, 25.f));
			}
		}
	}
	for (int32 L = 0; L < LampLights.Num(); ++L)
	{
		const int32 Lamp = LampLightOf[L];
		const float Edge = Lamp == INDEX_NONE ? 0.f
			: 1.f - FMath::SmoothStep(float(Full), float(Reach), float(FVector::Dist(LampBulbs[Lamp], Here)));
		LampLightAlpha[L] = FMath::Lerp(LampLightAlpha[L], Lamp == INDEX_NONE ? 0.f : 1.f, 1.f - FMath::Exp(-Dt / 0.4f));
		const float A = On * Edge * LampLightAlpha[L];
		// The daylight lamps would wash out the rider at the night exposure.
		const float Gain = Veloverse::IsNight(RideTimeOfDay()) ? 0.36f : 1.f;
		LampLights[L]->SetIntensity(LampCandelas * Gain * A);
		LampLights[L]->SetVisibility(A > 0.01f);
	}
}

void ARidePawn::BuildNightStars()
{
	if (bNightStarsBuilt || !NightStarsMesh)
	{
		return;
	}
	UMaterialInterface* BaseMat =
	    LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_NightStars.M_NightStars"));
	if (!BaseMat)
	{
		BaseMat = LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_RainDrop.M_RainDrop"));
		if (!bNightStarsWarned)
		{
			bNightStarsWarned = true;
			UE_LOG(LogTemp, Warning, TEXT("RIDE night stars: M_NightStars not found, falling back to M_RainDrop"));
		}
	}
	if (!BaseMat)
	{
		return;
	}
	StarsMid = UMaterialInstanceDynamic::Create(BaseMat, this);
	NightStarsMesh->SetMaterial(0, StarsMid);

	const std::vector<Veloverse::FStarSpec> Stars = Veloverse::GenerateStarSky(1800, 20261228ULL);
	constexpr float RadiusCm = 2500000.f; // 25 km sky dome, behind terrain and aurora curtains
	TArray<FVector> Verts;
	TArray<int32> Tris;
	TArray<FVector> Normals;
	TArray<FVector2D> UVs;
	TArray<FLinearColor> Colors;
	Verts.Reserve(static_cast<int32>(Stars.size()) * 4);
	Tris.Reserve(static_cast<int32>(Stars.size()) * 6);
	Normals.Reserve(static_cast<int32>(Stars.size()) * 4);
	UVs.Reserve(static_cast<int32>(Stars.size()) * 4);
	Colors.Reserve(static_cast<int32>(Stars.size()) * 4);

	for (int32 I = 0; I < static_cast<int32>(Stars.size()); ++I)
	{
		const Veloverse::FStarSpec& S = Stars[I];
		const FVector Dir(S.Dir[0], S.Dir[1], S.Dir[2]);
		const FVector UpRef = FMath::Abs(Dir.Z) > 0.9f ? FVector::XAxisVector : FVector::ZAxisVector;
		const FVector Right = FVector::CrossProduct(UpRef, Dir).GetSafeNormal();
		const FVector Up = FVector::CrossProduct(Dir, Right).GetSafeNormal();
		const FVector Center = Dir * RadiusCm;
		const float HalfSize = RadiusCm * S.AngularRadiusRad * 1.08f;
		const FVector R = Right * HalfSize;
		const FVector U = Up * HalfSize;
		const int32 V = Verts.Num();
		Verts.Add(Center - R - U);
		Verts.Add(Center + R - U);
		Verts.Add(Center + R + U);
		Verts.Add(Center - R + U);
		const FVector N = -Dir;
		Normals.Add(N);
		Normals.Add(N);
		Normals.Add(N);
		Normals.Add(N);
		UVs.Add(FVector2D(0.f, 0.f));
		UVs.Add(FVector2D(1.f, 0.f));
		UVs.Add(FVector2D(1.f, 1.f));
		UVs.Add(FVector2D(0.f, 1.f));
		const FLinearColor Col(S.Color[0], S.Color[1], S.Color[2], S.TwinklePhase);
		Colors.Add(Col);
		Colors.Add(Col);
		Colors.Add(Col);
		Colors.Add(Col);
		Tris.Add(V + 0);
		Tris.Add(V + 1);
		Tris.Add(V + 2);
		Tris.Add(V + 0);
		Tris.Add(V + 2);
		Tris.Add(V + 3);
	}
	NightStarsMesh->CreateMeshSection_LinearColor(0, Verts, Tris, Normals, UVs, Colors,
	                                              TArray<FProcMeshTangent>(), false);
	NightStarsMesh->BoundsScale = 100.f;
	bNightStarsBuilt = true;
	UE_LOG(LogTemp, Display, TEXT("RIDE night stars: built %d stars (%s)"), static_cast<int32>(Stars.size()),
	       *BaseMat->GetName());
}

void ARidePawn::BuildAuroraCurtains()
{
	if (bAuroraBuilt || !AuroraMesh)
	{
		return;
	}
	UMaterialInterface* BaseMat =
	    LoadObject<UMaterialInterface>(nullptr, TEXT("/Game/Coast/Materials/M_NightAurora.M_NightAurora"));
	if (!BaseMat)
	{
		if (!bAuroraWarned)
		{
			bAuroraWarned = true;
			UE_LOG(LogTemp, Warning, TEXT("RIDE aurora: M_NightAurora not found (run scripts/rebuild_night_mats.py)"));
		}
		return;
	}
	AuroraMid = UMaterialInstanceDynamic::Create(BaseMat, this);
	AuroraMesh->SetMaterial(0, AuroraMid);

	const auto Curtains = Veloverse::DefaultAuroraCurtains();
	std::vector<Veloverse::FAuroraRibbonVert> SrcVerts;
	std::vector<std::uint32_t> SrcTris;
	for (const Veloverse::FAuroraRibbonSpec& Spec : Curtains)
	{
		Veloverse::AppendAuroraRibbon(Spec, SrcVerts, SrcTris);
	}
	TArray<FVector> Verts;
	TArray<int32> Tris;
	TArray<FVector> Normals;
	TArray<FVector2D> UVs;
	TArray<FLinearColor> Colors;
	Verts.Reserve(static_cast<int32>(SrcVerts.size()));
	Normals.Reserve(static_cast<int32>(SrcVerts.size()));
	UVs.Reserve(static_cast<int32>(SrcVerts.size()));
	Colors.Reserve(static_cast<int32>(SrcVerts.size()));
	Tris.Reserve(static_cast<int32>(SrcTris.size()));

	for (const Veloverse::FAuroraRibbonVert& V : SrcVerts)
	{
		Verts.Add(FVector(V.PosM[0] * 100.f, V.PosM[1] * 100.f, V.PosM[2] * 100.f));
		Normals.Add(FVector(0.f, 1.f, 0.f));
		UVs.Add(FVector2D(V.U, V.V));
		Colors.Add(FLinearColor(V.Curtain, 1.f, 1.f, 1.f));
	}
	for (std::uint32_t Idx : SrcTris)
	{
		Tris.Add(static_cast<int32>(Idx));
	}
	AuroraMesh->CreateMeshSection_LinearColor(0, Verts, Tris, Normals, UVs, Colors,
	                                          TArray<FProcMeshTangent>(), false);
	AuroraMesh->BoundsScale = 100.f;
	bAuroraBuilt = true;
	UE_LOG(LogTemp, Display, TEXT("RIDE aurora: built %d ribbons (%d verts, %d tris)"),
	       static_cast<int32>(Curtains.size()), Verts.Num(), Tris.Num() / 3);
}

void ARidePawn::UpdateNightSky(float Dt)
{
	if (!NightStarsMesh || !AuroraMesh || !Camera)
	{
		return;
	}
	static int32 DisableAurora = 0;
	static const bool bDisableAurora = FParse::Value(FCommandLine::Get(), TEXT("RideNoAurora="), DisableAurora);
	(void)bDisableAurora;
	static float AuroraGain = 1.f;
	static const bool bAuroraGain = FParse::Value(FCommandLine::Get(), TEXT("RideAuroraGain="), AuroraGain);
	(void)bAuroraGain;
	static float StarGain = 0.8f;
	static const bool bStarGain = FParse::Value(FCommandLine::Get(), TEXT("RideStarGain="), StarGain);
	(void)bStarGain;

	const float StarsTarget = (CaveCover == 0.f && CurrentClearNight > 0.005f) ? CurrentClearNight * StarGain : 0.f;
	const float AuroraTarget = (CaveCover == 0.f && DisableAurora == 0 && CurrentAurora > 0.005f) ? CurrentAurora * AuroraGain : 0.f;
	if (StarsTarget <= 0.005f && AuroraTarget <= 0.005f)
	{
		if (NightStarsMesh->IsVisible())
		{
			NightStarsMesh->SetVisibility(false);
		}
		if (AuroraMesh->IsVisible())
		{
			AuroraMesh->SetVisibility(false);
		}
		StarsAlphaSet = 0.f;
		AuroraAlphaSet = 0.f;
		return;
	}
	NightSkyClock += FMath::Clamp(Dt, 0.f, 0.08f);
	const FVector CamLoc = Camera->GetComponentLocation();
	if (StarsTarget > 0.005f)
	{
		if (!bNightStarsBuilt)
		{
			BuildNightStars();
		}
		if (bNightStarsBuilt)
		{
			NightStarsMesh->SetWorldLocationAndRotation(CamLoc, FRotator::ZeroRotator);
			if (StarsMid)
			{
				StarsMid->SetScalarParameterValue(TEXT("Time"), NightSkyClock);
				if (!FMath::IsNearlyEqual(StarsAlphaSet, StarsTarget, 0.005f))
				{
					StarsMid->SetScalarParameterValue(TEXT("Opacity"), StarsTarget);
					StarsAlphaSet = StarsTarget;
				}
			}
			if (!NightStarsMesh->IsVisible())
			{
				NightStarsMesh->SetVisibility(true);
			}
		}
	}
	else if (NightStarsMesh->IsVisible())
	{
		NightStarsMesh->SetVisibility(false);
		StarsAlphaSet = 0.f;
	}

	if (AuroraTarget > 0.005f)
	{
		if (!bAuroraBuilt)
		{
			BuildAuroraCurtains();
		}
		if (bAuroraBuilt)
		{
			// Anchor curtains behind the northern mountains at the rider's XY and >= 0 altitude.
			AuroraMesh->SetWorldLocationAndRotation(FVector(CamLoc.X, CamLoc.Y, FMath::Max(0.0, CamLoc.Z)),
			                                        FRotator::ZeroRotator);
			if (AuroraMid)
			{
				AuroraMid->SetScalarParameterValue(TEXT("Time"), NightSkyClock);
				if (!FMath::IsNearlyEqual(AuroraAlphaSet, AuroraTarget, 0.005f))
				{
					AuroraMid->SetScalarParameterValue(TEXT("Opacity"), AuroraTarget);
					AuroraAlphaSet = AuroraTarget;
				}
			}
			if (!AuroraMesh->IsVisible())
			{
				AuroraMesh->SetVisibility(true);
			}
		}
	}
	else if (AuroraMesh->IsVisible())
	{
		AuroraMesh->SetVisibility(false);
		AuroraAlphaSet = 0.f;
	}
}
