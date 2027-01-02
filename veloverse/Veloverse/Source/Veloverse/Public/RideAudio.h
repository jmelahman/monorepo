// Procedural & real-recording spatial cycling soundscape (wind rush, paved/gravel tire hum,
// freehub coasting ratchet, drivetrain purr, proximity-attenuated & directionally panned
// coastal surf, harbour waves, pine-forest wind, 3D spatialized bird & gull calls, and the wind on the bridges).
#pragma once

#include "CoreMinimal.h"
#include "CaveAudio.h"
#include "InnerSoundAudio.h"
#include "RideBridge.h"
#include "RideFeed.h"
#include "RideSounds.h"
#include "UObject/Object.h"
#include "WaterfallAudio.h"
#include "WorldLifeAudio.h"
#include "RideAudio.generated.h"

class UAudioComponent;
class USoundWaveProcedural;

enum class ERideMusicCue : uint8
{
	RideComplete,
	WorkoutDone,
	PrChime,
};

struct FRideAudioState
{
	Veloverse::WorldLifeAudio::FSnapshot Life;
	bool bResetLife = false;
	bool bLifeActive = false;
	float Speed = 0.f;      // m/s
	float Cadence = 0.f;    // rpm (0 when coasting)
	float Watts = 0.f;
	float AltitudeM = 0.f;
	FVector ListenerPos = FVector::ZeroVector;   // world cm
	FVector ListenerRight = FVector(0.f, 1.f, 0.f);
	FVector ListenerForward = FVector(1.f, 0.f, 0.f);
	bool bOffRoad = false;
	float Sand = 0.f;
	Veloverse::Bridge::EProbe Probe = Veloverse::Bridge::EProbe::Miss; // under the rider
	bool bCoastal = false;       // the stretch has sea sounds
	float SurfBoundary = 0.f;    // Surf::BoundaryGain at the rider's place on the route
	bool bParkOrForest = false;  // fallback if sound_field.bin is missing
	bool bHarbour = false;
	bool bForest = false;        // fallback if sound_field.bin is missing
	bool bMoor = false;
	bool bDesert = false;
	bool bActive = false;        // false while paused or on start menu
	float MasterGain = 0.85f;
	float BikeGain = 1.f;
	float AmbienceGain = 1.f;
	float MusicGain = 0.8f;
	bool bMenuMusic = false;   // the start screen/backdrop loop; off once a ride starts
	bool bMusicAllowed = true; // false for automated stills/tests and bench runs
	bool bInCave = false;
	float Rain = 0.f;            // 0..1 active rainfall intensity
	float Wet = 0.f;             // 0..1 wet road surface (tire spray hiss)
	float BirdLevel = 1.f;       // songbirds by time of day and place: 0 none, 1 a day's, >1 a dawn chorus
	float WoodsBirdLevel = 1.f;  // the same without the town's hush, for woods on a town stretch
	int32 WorkoutStep = -1;      // the running workout's step, -1 with none
	float StepLeft = 0.f;        // seconds left of it
	double RideMetres = 0.0;     // unwrapped distance along the route
	double LapMetres = 0.0;      // the route's length, 0 when it doesn't loop
	int32 SegmentStarts = 0;     // segment timers started so far
	int32 Region = -1;           // Inner Sound's region here (InnerSoundAudio.h)
	int32 DayPart = 0;           // 0 auto, 1 morning, 2 midday, 3 evening, 4 night
	float SunHigh = 30.f;        // sun elevation, degrees
};

UCLASS()
class VELOVERSE_API URideAudio : public UObject
{
	GENERATED_BODY()

public:
	void Start(AActor* Owner);
	void Update(float Dt, FRideAudioState& State);
	void PlayCue(ERideMusicCue Cue);
	void Stop();
	virtual void BeginDestroy() override;

private:
	// The chosen bike and interface sounds' events, checked every frame.
	void UpdateSounds();
	void SynthesizeChunk(int32 NumFrames, TArray<int16>& OutPcm);
	float NextRand();
	float NextPink(float& b0, float& b1, float& b2, float& b3, float& b4, float& b5, float& b6);

	UPROPERTY(Transient) TObjectPtr<USoundWaveProcedural> Wave;
	UPROPERTY(Transient) TObjectPtr<UAudioComponent> Component;
	// Shared with the wave's callback, which can outlive this object.
	TSharedPtr<Veloverse::Feed::THandOver<URideAudio>> Feed;

	FRideAudioState Cur;
	float SmoothSpeed = 0.f;
	float SmoothWind = 0.f;
	float SmoothCoast = 0.f;
	float SmoothPedal = 0.f;
	float SmoothSurf = 0.f;
	float SmoothSurfPan = 0.f;
	float SmoothSurfFocus = 0.5f;
	float SmoothSurfDist = 250.f;
	float SmoothBirds = 0.f;
	float SmoothOffRoad = 0.f;
	float SmoothSand = 0.f;
	float SandBed = 0.f;
	Veloverse::FCaveAudio Cave;
	std::optional<Veloverse::WorldLifeAudio::FVec3> PoolM;
	Veloverse::WorldLifeAudio::FWaterfall Falls;
	// Inner Sound's recordings, made only for that world; null elsewhere.
	std::unique_ptr<Veloverse::InnerAudio::FMixer> Inner;
	std::array<bool, Veloverse::InnerAudio::LoopCount> InnerHeard{}; // for -RideLifeAudioLog
	void LoadInner(const FString& Dir, const FString& Credits);
	void AimInner(float Ocean, float Trees); // feed lock held
	float SmoothCave = 0.f;
	float SmoothRain = 0.f;
	float SmoothWet = 0.f;
	float SmoothHarbour = 0.f;
	float SmoothForest = 0.f;
	float SmoothForestPan = 0.f;
	float SmoothMoor = 0.f;
	float SmoothDesert = 0.f;

	// The wind on the bridges (RideBridge.h).
	Veloverse::Bridge::FDeck Deck;
	Veloverse::Bridge::FFade BridgeFade;
	Veloverse::Bridge::FGusts Gusts;
	float SmoothBridgePlace = 0.f;
	double NextBridgeLogSec = 0.0;

	// Seamless 44.1 kHz stereo WAV loops loaded from Content/Audio/.
	struct FWavLoop
	{
		TArray<float> Samples; // interleaved L, R in [-1, 1]
		int32 Frames = 0;
		double Pos = 0.0;
		bool Loaded() const { return Frames > 1; }
		void Sample(double Rate, float& OutL, float& OutR)
		{
			if (Frames <= 1)
			{
				OutL = OutR = 0.f;
				return;
			}
			const int32 I0 = static_cast<int32>(Pos) % Frames;
			const int32 I1 = (I0 + 1) % Frames;
			const float Frac = static_cast<float>(Pos - FMath::FloorToDouble(Pos));
			OutL = FMath::Lerp(Samples[I0 * 2], Samples[I1 * 2], Frac);
			OutR = FMath::Lerp(Samples[I0 * 2 + 1], Samples[I1 * 2 + 1], Frac);
			Pos += Rate;
			if (Pos >= static_cast<double>(Frames))
			{
				Pos = FMath::Fmod(Pos, static_cast<double>(Frames));
			}
		}
		void SampleAt(double At, float& OutL, float& OutR) const
		{
			if (Frames <= 1)
			{
				OutL = OutR = 0.f;
				return;
			}
			const int32 I0 = FMath::Clamp(static_cast<int32>(At), 0, Frames - 1);
			const int32 I1 = FMath::Min(I0 + 1, Frames - 1);
			const float Frac = static_cast<float>(At - static_cast<double>(I0));
			OutL = FMath::Lerp(Samples[I0 * 2], Samples[I1 * 2], Frac);
			OutR = FMath::Lerp(Samples[I0 * 2 + 1], Samples[I1 * 2 + 1], Frac);
		}
	};

	// Mono 44.1 kHz samples for spatial calls and independently phased spot loops.
	struct FWavOneShot
	{
		TArray<float> Samples; // mono [-1, 1]
		int32 Frames = 0;
		bool Loaded() const { return Frames > 1; }
		float SampleAt(double Pos) const
		{
			if (Frames <= 1 || Pos < 0.0 || Pos >= static_cast<double>(Frames - 1))
			{
				return 0.f;
			}
			const int32 I0 = static_cast<int32>(Pos);
			const float Frac = static_cast<float>(Pos - static_cast<double>(I0));
			return FMath::Lerp(Samples[I0], Samples[I0 + 1], Frac);
		}
	};

	struct FActiveVoice
	{
		const FWavOneShot* Clip = nullptr;
		double Pos = 0.0;
		double Rate = 1.0;
		uint64 Id = 0;
		Veloverse::WorldLifeAudio::FVec3 SourceM;
		Veloverse::WorldLifeAudio::FSpatial Target;
		float GainL = 0.f, GainR = 0.f;
		float TargetL = 0.f, TargetR = 0.f;
		float LpAlpha = 1.f;
		void Aim();
		void Mix(float Sample, float& Left, float& Right);
		void Log(const TCHAR* Event, const Veloverse::WorldLifeAudio::FListener& Ear) const;
		float LpState = 0.f;
		bool Active() const { return Clip != nullptr && Pos < static_cast<double>(Clip->Frames - 1); }
	};

	// Compact 2D world spatial sound field (Content/Audio/sound_field.bin).
	struct FSoundField
	{
		int32 Width = 0;
		int32 Height = 0;
		float OriginXCm = 0.f;
		float OriginYCm = 0.f;
		float ExtentCm = 1.f;
		TArray<uint8> Data; // 6 bytes per texel: [OceanDist, OceanDirX, OceanDirY, ForestProx, ForestDirX, ForestDirY]
		bool Loaded() const { return Width > 1 && Height > 1 && Data.Num() == Width * Height * 6; }
		void Sample(const FVector& WorldCm, float& OutOceanDistM, FVector2D& OutOceanDir,
		            float& OutForestProx, FVector2D& OutForestDir) const;
	};

	FString SoundFieldRelPath;
	FSoundField SoundField;
	FWavLoop BedHarbour, BedCoast, BedForest, BedMoor, BedDesert, BedRain;
	FWavLoop BedBridge;
	FWavLoop TireAsphalt, TireGravel;
	FWavLoop MenuMusic;
	FWavLoop CueRideComplete, CueWorkoutDone, CuePr;
	// Bike loops and interface one-shots (docs/audio/sound-effects.md). A loop's Pos only moves
	// while it is heard, so it picks up where it left off; a one-shot's position is -1 when idle.
	FWavLoop LoopPedal, LoopCoast, LoopTicking, ShotSpindown, ShotTick, ShotLap;
	double SpindownPos = -1.0;
	double TickPos = -1.0;
	double LapPos = -1.0;
	float SpindownLevel = 0.f;
	float SmoothPedalRate = 1.f;
	float SmoothTickingRate = 1.f;
	bool bWasPedaling = false;
	bool bWasCoasting = false;
	Veloverse::Sounds::FSpindown Spindown;
	Veloverse::Sounds::FCountdown Countdown;
	Veloverse::Sounds::FLapStart LapStart;
	const FWavLoop* ActiveCue = nullptr;
	double CuePos = 0.0;
	float MenuMusicLevel = 0.f;
	static constexpr int32 WoodCalls = 6;
	FWavOneShot BirdWood[WoodCalls];
	struct FFamily
	{
		TArray<const FWavOneShot*> Clips;
		int32 Last = -1;
	};
	FFamily Families[5];
	FWavOneShot Stock[3][3];
	FWavOneShot CarRoll, HullLap;
	struct FTrackedCall
	{
		Veloverse::WorldLifeAudio::FCallEmitter Emitter;
		double SeenSec;
	};
	TMap<uint64, FTrackedCall> Tracked;
	Veloverse::WorldLifeAudio::FCallScheduler Scheduler;
	double RegionalReadySec = 0;
	TMap<FIntPoint, FVector> CanopyCm; // game thread only
	void GatherCanopy(FRideAudioState& State);
	void ResetLife();
	void UpdateLife(float ForestProx, float OceanM);
	void UpdateLoops(const Veloverse::WorldLifeAudio::FLoopSource* Sources, int32 Count,
	                 const FWavOneShot& Clip, FActiveVoice* Slots, int32 Budget);
	FActiveVoice Rolls[2], Lap;
	void MixLoop(FActiveVoice& Voice, float& Left, float& Right);
	// -RideSurfLog: what each part added to the mix since the last line (sums of squares).
	double WindSq = 0.0, BikeSq = 0.0, BirdSq = 0.0;
	int64 SqFrames = 0;
	FWavOneShot BirdGull[2];
	static constexpr int32 MaxVoices = Veloverse::WorldLifeAudio::FCallScheduler::MaxVoices;
	FActiveVoice Voices[MaxVoices];

	void LoadLoops();
	static bool LoadWavFile(const FString& Path, FWavLoop& Out);
	static bool LoadMonoWavFile(const FString& Path, FWavOneShot& Out);
	static bool LoadSoundField(const FString& Path, FSoundField& Out);

	// Deterministic fast PRNG & stereo pink-noise filter states
	uint32 Rng = 0x5A17C391u;
	float PinkL[7] = {};
	float PinkR[7] = {};

	// 2-pole SVF & air-absorption filter states
	float WindLpL = 0.f, WindBpL = 0.f;
	float WindLpR = 0.f, WindBpR = 0.f;
	float TireLp = 0.f, TireBp = 0.f;
	float SurfLpL = 0.f, SurfLpR = 0.f;
	float FoamBpL = 0.f, FoamBpR = 0.f;
	float WaterAirLpL = 0.f, WaterAirLpR = 0.f;
	float GravelBp = 0.f, GravelBed = 0.f, GravelEnv = 0.f;
	float RainLpL = 0.f, RainBpL = 0.f;
	float RainLpR = 0.f, RainBpR = 0.f;
	float DropL = 0.f, DropR = 0.f;

	// Freehub ratchet, drivetrain, and fallback birdsong oscillators
	double TimeSec = 0.0;
	double NextSurfLogSec = 0.0;
	double FreehubPhase = 0.0;
	float FreehubEnv = 0.f;
	double FreehubOsc1 = 0.0;
	double FreehubOsc2 = 0.0;
	double ChainPhase = 0.0;

	// Fallback synthetic birdsong motif state (unused when real WAV bird one-shots are loaded)
	float NextBirdSec = 2.8f;
	float BirdTime = 0.f;
	float BirdDur = 0.f;
	float BirdBaseHz = 2800.f;
	float BirdSweepHz = 700.f;
	float BirdPan = 0.5f;
	int32 BirdNotesLeft = 0;
	double BirdPhase = 0.0;

	TArray<int16> ScratchPcm;
};
