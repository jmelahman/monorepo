#include "RideAudio.h"
#include "MapDef.h"
#include "RideBirds.h"
#include "RideSurf.h"

#include "Components/AudioComponent.h"
#include "Engine/World.h"
#include "Misc/CommandLine.h"
#include "Misc/ConfigCacheIni.h"
#include "Misc/FileHelper.h"
#include "Misc/Parse.h"
#include "Misc/Paths.h"
#include "Sound/SoundWaveProcedural.h"

namespace Life = Veloverse::WorldLifeAudio;

namespace
{
constexpr int32 SampleRate = Life::FWaterfall::Rate;
constexpr int32 OutChannels = 2;
constexpr float InvSampleRate = 1.f / static_cast<float>(SampleRate);
constexpr float TwoPi = 6.28318530718f;
constexpr float MaxOceanDistM = 510.f;

inline float SmoothStep01(float Edge0, float Edge1, float X)
{
	const float T = FMath::Clamp((X - Edge0) / (Edge1 - Edge0), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

// Focus in [0..1] collapses stereo width toward directional mono and pans with constant power.
inline void ApplyDirectionalPan(float InL, float InR, float Pan, float Focus, float& OutL, float& OutR)
{
	const float Mono = 0.5f * (InL + InR);
	const float Blend = FMath::Clamp(Focus, 0.f, 1.f);
	const float SrcL = FMath::Lerp(InL, Mono, Blend * 0.72f);
	const float SrcR = FMath::Lerp(InR, Mono, Blend * 0.72f);
	const float Angle = (0.5f + 0.5f * FMath::Clamp(Pan, -1.f, 1.f) * Blend) * (PI * 0.5f);
	const float GainL = FMath::Cos(Angle) * 1.41421356f;
	const float GainR = FMath::Sin(Angle) * 1.41421356f;
	OutL = SrcL * GainL;
	OutR = SrcR * GainR;
}
}

void URideAudio::Start(AActor* Owner)
{
	if (!Owner || Component)
	{
		return;
	}
	FVector Pool;
	const FString Level = UWorld::RemovePIEPrefix(Owner->GetWorld()->GetOutermost()->GetName());
	const Veloverse::FMapDef* MapDef = Veloverse::Maps::FindByLevel(TCHAR_TO_UTF8(*Level), true);
	SoundFieldRelPath = (MapDef && MapDef->SoundField && MapDef->SoundField[0])
	                        ? FString(UTF8_TO_TCHAR(MapDef->SoundField))
	                        : FString();
	const TCHAR* Section = Level == TEXT("/Game/World_v2/L_World_v2") ? TEXT("Veloverse.InnerSound")
	                     : Level == TEXT("/Game/World/L_World") ? TEXT("Veloverse.VaelFalls") : nullptr;
	if (Section && GConfig && GConfig->GetVector(Section, TEXT("PlungePoolM"), Pool, GGameIni) &&
	    !Pool.ContainsNaN())
		PoolM = Life::FVec3{Pool.X, Pool.Y, Pool.Z};
	Wave = NewObject<USoundWaveProcedural>(this);
	Wave->SetSampleRate(SampleRate);
	Wave->NumChannels = OutChannels;
	Wave->Duration = INDEFINITELY_LOOPING_DURATION;
	Wave->SoundGroup = SOUNDGROUP_Default;
	Wave->bLooping = false;

	Component = NewObject<UAudioComponent>(Owner);
	Component->bAutoActivate = false;
	Component->bAllowSpatialization = false;
	Component->bIsUISound = true;
	Component->SetSound(Wave);
	Component->RegisterComponent();

	if (Level == TEXT("/Game/World_v2/L_World_v2"))
		Inner = std::make_unique<Veloverse::InnerAudio::FMixer>();

	// The mixer asks for the sound as it plays it, on its own thread, so a slow frame can't leave a
	// gap (RideFeed.h). Everything that thread reads is loaded before it starts.
	LoadLoops();
	Feed = MakeShared<Veloverse::Feed::THandOver<URideAudio>>(this);
	Wave->OnSoundWaveProceduralUnderflow.BindLambda(
	    [Shared = Feed](USoundWaveProcedural* Sink, int32 SamplesShort)
	    {
		    Shared->Pull(SamplesShort, OutChannels, [Sink](URideAudio& Self, int Frames)
		    {
			    // The sound's delay behind the ride is about this much, plus the device's buffer.
			    static bool bSaid = false;
			    if (!bSaid)
			    {
				    bSaid = true;
				    UE_LOG(LogTemp, Display, TEXT("RIDE audio: the mixer asks for %d frames (%.1f ms) at a time"),
				           Frames, Frames * 1000.f * InvSampleRate);
			    }
			    Self.SynthesizeChunk(Frames, Self.ScratchPcm);
			    Sink->QueueAudio(reinterpret_cast<const uint8*>(Self.ScratchPcm.GetData()),
			                     Self.ScratchPcm.Num() * static_cast<int32>(sizeof(int16)));
		    });
	    });
	Component->Play();
}

bool URideAudio::LoadWavFile(const FString& Path, FWavLoop& Out)
{
	TArray<uint8> Bytes;
	if (!FFileHelper::LoadFileToArray(Bytes, *Path) || Bytes.Num() < 44)
	{
		return false;
	}
	if (FMemory::Memcmp(Bytes.GetData(), "RIFF", 4) != 0 || FMemory::Memcmp(Bytes.GetData() + 8, "WAVE", 4) != 0)
	{
		return false;
	}
	int32 Offset = 12;
	uint16 Channels = 2, Bits = 16;
	const uint8* DataPtr = nullptr;
	int32 DataBytes = 0;
	while (Offset + 8 <= Bytes.Num())
	{
		const uint32 ChunkSize = *reinterpret_cast<const uint32*>(Bytes.GetData() + Offset + 4);
		if (FMemory::Memcmp(Bytes.GetData() + Offset, "fmt ", 4) == 0 && Offset + 24 <= Bytes.Num())
		{
			Channels = *reinterpret_cast<const uint16*>(Bytes.GetData() + Offset + 10);
			Bits = *reinterpret_cast<const uint16*>(Bytes.GetData() + Offset + 22);
		}
		else if (FMemory::Memcmp(Bytes.GetData() + Offset, "data", 4) == 0)
		{
			DataPtr = Bytes.GetData() + Offset + 8;
			DataBytes = FMath::Min(static_cast<int32>(ChunkSize), Bytes.Num() - (Offset + 8));
			break;
		}
		Offset += 8 + static_cast<int32>(ChunkSize) + (ChunkSize & 1);
	}
	if (!DataPtr || DataBytes <= 0 || Bits != 16 || (Channels != 1 && Channels != 2))
	{
		return false;
	}
	const int16* Pcm = reinterpret_cast<const int16*>(DataPtr);
	const int32 Frames = DataBytes / (Channels * 2);
	Out.Samples.SetNumUninitialized(Frames * 2);
	Out.Frames = Frames;
	Out.Pos = 0.0;
	constexpr float Inv = 1.f / 32768.f;
	for (int32 I = 0; I < Frames; ++I)
	{
		if (Channels == 2)
		{
			Out.Samples[I * 2 + 0] = Pcm[I * 2 + 0] * Inv;
			Out.Samples[I * 2 + 1] = Pcm[I * 2 + 1] * Inv;
		}
		else
		{
			const float V = Pcm[I] * Inv;
			Out.Samples[I * 2 + 0] = V;
			Out.Samples[I * 2 + 1] = V;
		}
	}
	return true;
}

bool URideAudio::LoadMonoWavFile(const FString& Path, FWavOneShot& Out)
{
	FWavLoop Temp;
	if (!LoadWavFile(Path, Temp) || Temp.Frames <= 1)
	{
		return false;
	}
	Out.Frames = Temp.Frames;
	Out.Samples.SetNumUninitialized(Temp.Frames);
	for (int32 I = 0; I < Temp.Frames; ++I)
	{
		Out.Samples[I] = 0.5f * (Temp.Samples[I * 2 + 0] + Temp.Samples[I * 2 + 1]);
	}
	return true;
}

bool URideAudio::LoadSoundField(const FString& Path, FSoundField& Out)
{
	TArray<uint8> Bytes;
	if (!FFileHelper::LoadFileToArray(Bytes, *Path) || Bytes.Num() < 24)
	{
		return false;
	}
	if (FMemory::Memcmp(Bytes.GetData(), "VSF1", 4) != 0)
	{
		return false;
	}
	const uint32 W = *reinterpret_cast<const uint32*>(Bytes.GetData() + 4);
	const uint32 H = *reinterpret_cast<const uint32*>(Bytes.GetData() + 8);
	const float Ox = *reinterpret_cast<const float*>(Bytes.GetData() + 12);
	const float Oy = *reinterpret_cast<const float*>(Bytes.GetData() + 16);
	const float Ext = *reinterpret_cast<const float*>(Bytes.GetData() + 20);
	const int64 Expected = 24 + static_cast<int64>(W) * static_cast<int64>(H) * 6;
	if (W < 2 || H < 2 || Ext <= 1.f || Bytes.Num() < Expected)
	{
		return false;
	}
	Out.Width = static_cast<int32>(W);
	Out.Height = static_cast<int32>(H);
	Out.OriginXCm = Ox;
	Out.OriginYCm = Oy;
	Out.ExtentCm = Ext;
	const int32 BodyBytes = Out.Width * Out.Height * 6;
	Out.Data.SetNumUninitialized(BodyBytes);
	FMemory::Memcpy(Out.Data.GetData(), Bytes.GetData() + 24, BodyBytes);
	return true;
}

void URideAudio::FSoundField::Sample(const FVector& WorldCm, float& OutOceanDistM, FVector2D& OutOceanDir,
                                     float& OutForestProx, FVector2D& OutForestDir) const
{
	if (!Loaded())
	{
		OutOceanDistM = MaxOceanDistM;
		OutOceanDir = FVector2D::ZeroVector;
		OutForestProx = 0.f;
		OutForestDir = FVector2D::ZeroVector;
		return;
	}
	const float U = FMath::Clamp((static_cast<float>(WorldCm.X) - OriginXCm) / ExtentCm, 0.f, 1.f) *
	                static_cast<float>(Width - 1);
	const float V = FMath::Clamp((static_cast<float>(WorldCm.Y) - OriginYCm) / ExtentCm, 0.f, 1.f) *
	                static_cast<float>(Height - 1);
	const int32 C0 = FMath::Clamp(static_cast<int32>(U), 0, Width - 1);
	const int32 R0 = FMath::Clamp(static_cast<int32>(V), 0, Height - 1);
	const int32 C1 = FMath::Min(C0 + 1, Width - 1);
	const int32 R1 = FMath::Min(R0 + 1, Height - 1);
	const float Fu = U - static_cast<float>(C0);
	const float Fv = V - static_cast<float>(R0);

	auto ReadCell = [&](int32 R, int32 C, float& Od, FVector2D& Odir, float& Fp, FVector2D& Fdir)
	{
		const uint8* P = Data.GetData() + (R * Width + C) * 6;
		Od = static_cast<float>(P[0]) * (MaxOceanDistM / 255.f);
		Odir.X = static_cast<float>(static_cast<int8>(P[1])) / 127.f;
		Odir.Y = static_cast<float>(static_cast<int8>(P[2])) / 127.f;
		Fp = static_cast<float>(P[3]) / 255.f;
		Fdir.X = static_cast<float>(static_cast<int8>(P[4])) / 127.f;
		Fdir.Y = static_cast<float>(static_cast<int8>(P[5])) / 127.f;
	};

	float Od00, Od10, Od01, Od11, Fp00, Fp10, Fp01, Fp11;
	FVector2D O00, O10, O01, O11, F00, F10, F01, F11;
	ReadCell(R0, C0, Od00, O00, Fp00, F00);
	ReadCell(R0, C1, Od10, O10, Fp10, F10);
	ReadCell(R1, C0, Od01, O01, Fp01, F01);
	ReadCell(R1, C1, Od11, O11, Fp11, F11);

	const float W00 = (1.f - Fu) * (1.f - Fv);
	const float W10 = Fu * (1.f - Fv);
	const float W01 = (1.f - Fu) * Fv;
	const float W11 = Fu * Fv;

	OutOceanDistM = Od00 * W00 + Od10 * W10 + Od01 * W01 + Od11 * W11;
	OutOceanDir = O00 * W00 + O10 * W10 + O01 * W01 + O11 * W11;
	const float OLen = OutOceanDir.Size();
	if (OLen > 0.05f)
	{
		OutOceanDir /= OLen;
	}
	OutForestProx = Fp00 * W00 + Fp10 * W10 + Fp01 * W01 + Fp11 * W11;
	OutForestDir = F00 * W00 + F10 * W10 + F01 * W01 + F11 * W11;
}

void URideAudio::LoadLoops()
{
	const FString Dir = FPaths::ProjectContentDir() / TEXT("Audio");
	int32 LoadedCount = 0;
	auto Try = [&](const TCHAR* Name, FWavLoop& Dst)
	{
		if (LoadWavFile(Dir / Name, Dst))
		{
			++LoadedCount;
		}
	};
	Try(TEXT("bed_harbour_lake.wav"), BedHarbour);
	Try(TEXT("bed_coast_surf.wav"), BedCoast);
	Try(TEXT("bed_forest.wav"), BedForest);
	Try(TEXT("bed_moor.wav"), BedMoor);
	Try(TEXT("bed_desert.wav"), BedDesert);
	Try(TEXT("bed_rain.wav"), BedRain);
	Try(TEXT("tire_asphalt.wav"), TireAsphalt);
	Try(TEXT("tire_gravel.wav"), TireGravel);
	// A wind recorded on a bridge; without it, the desert's from another place in its loop.
	if (!LoadWavFile(Dir / TEXT("bed_bridge.wav"), BedBridge))
	{
		BedBridge = BedDesert;
		BedBridge.Pos = BedBridge.Frames / 2;
		UE_LOG(LogTemp, Display, TEXT("RIDE audio: no bed_bridge.wav, using the desert's wind"));
	}

	int32 OneShotCount = 0;
	auto TryOneShot = [&](const TCHAR* Name, FWavOneShot& Dst)
	{
		if (LoadMonoWavFile(Dir / Name, Dst))
		{
			++OneShotCount;
		}
	};
	TryOneShot(TEXT("bird_wood_1.wav"), BirdWood[0]);
	TryOneShot(TEXT("bird_wood_2.wav"), BirdWood[1]);
	TryOneShot(TEXT("bird_wood_3.wav"), BirdWood[2]);
	TryOneShot(TEXT("bird_wood_4.wav"), BirdWood[3]);
	TryOneShot(TEXT("bird_wood_5.wav"), BirdWood[4]);
	TryOneShot(TEXT("bird_wood_6.wav"), BirdWood[5]);
	TryOneShot(TEXT("bird_gull_1.wav"), BirdGull[0]);
	TryOneShot(TEXT("bird_gull_2.wav"), BirdGull[1]);

	LoadMonoWavFile(Dir / TEXT("car_roll.wav"), CarRoll);
	// Optional spot recordings must be prepared AND credited before they can play.
	FString Credits;
	FFileHelper::LoadFileToString(Credits, *(Dir / TEXT("CREDITS.txt")));
	auto Optional = [&](const FString& Stem, FWavOneShot& Dst)
	{
		const FString Name = Stem + TEXT(".wav");
		if (Credits.Contains(TEXT("[") + Name + TEXT("]")))
			LoadMonoWavFile(Dir / Name, Dst);
	};
	Optional(TEXT("hull_lap"), HullLap);
	if (Inner)
		LoadInner(Dir, Credits);
	const TCHAR* Species[] = {TEXT("cow"), TEXT("goat"), TEXT("sheep")};
	for (int32 K = 0; K < 3; ++K)
		for (int32 I = 0; I < 3; ++I)
			Optional(FString::Printf(TEXT("%s_%d"), Species[K], I + 1), Stock[K][I]);

	auto Register = [&](Life::ECallKind Kind, const auto& Bank)
	{
		auto& Family = Families[static_cast<int32>(Kind)];
		Family = {};
		for (const auto& Clip : Bank)
			if (Clip.Loaded())
				Family.Clips.Add(&Clip);
	};
	Register(Life::ECallKind::Gull, BirdGull);
	Register(Life::ECallKind::RegionalBird, BirdWood);
	Register(Life::ECallKind::Cow, Stock[0]);
	Register(Life::ECallKind::Goat, Stock[1]);
	Register(Life::ECallKind::Sheep, Stock[2]);

	const bool bMenuMusic = LoadWavFile(Dir / TEXT("menu_alt.wav"), MenuMusic);
	int32 CueCount = 0;
	auto TryCue = [&](const TCHAR* Name, FWavLoop& Dst)
	{
		if (LoadWavFile(Dir / Name, Dst))
		{
			++CueCount;
		}
	};
	TryCue(TEXT("ride_complete.wav"), CueRideComplete);
	TryCue(TEXT("workout_complete.wav"), CueWorkoutDone);
	TryCue(TEXT("pr_chime.wav"), CuePr);

	// Bike and interface sounds: each is optional and a missing one stays silent (the ticking
	// loop's place is then taken by the synthesised freehub).
	auto TrySound = [&](const TCHAR* Name, FWavLoop& Dst)
	{
		if (LoadWavFile(Dir / Name, Dst))
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE audio sound %s: loaded (%.2f s)"), Name,
			       Dst.Frames / static_cast<double>(SampleRate));
		}
		else
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE audio sound %s: not found"), Name);
		}
	};
	TrySound(TEXT("bike_pedal_loop.wav"), LoopPedal);
	TrySound(TEXT("bike_coast_loop.wav"), LoopCoast);
	TrySound(TEXT("bike_ticking_loop.wav"), LoopTicking);
	TrySound(TEXT("bike_spindown.wav"), ShotSpindown);
	TrySound(TEXT("ui_countdown_tick.wav"), ShotTick);
	TrySound(TEXT("ui_lap_start.wav"), ShotLap);

	SoundField = {};
	const bool bHasField =
	    !SoundFieldRelPath.IsEmpty() && LoadSoundField(FPaths::ProjectContentDir() / SoundFieldRelPath, SoundField);
	UE_LOG(LogTemp, Display,
	       TEXT("RIDE audio: loaded %d/8 beds, %d/8 spatial bird one-shots, menu_music=%s, cues=%d/3, "
	            "sound_field=%s (%dx%d) from %s"),
	       LoadedCount, OneShotCount, bMenuMusic ? TEXT("yes") : TEXT("no"), CueCount,
	       bHasField ? TEXT("yes") : TEXT("no"), SoundField.Width, SoundField.Height, *Dir);
}

void URideAudio::LoadInner(const FString& Dir, const FString& Credits)
{
	namespace Rec = Veloverse::InnerAudio;
	int32 Count = 0;
	TArray<FString> Missing;
	auto Load = [&](const char* Stem, Rec::FClip& Clip)
	{
		const FString Name = FString(UTF8_TO_TCHAR(Stem)) + TEXT(".wav");
		TArray<uint8> Bytes;
		if (Credits.Contains(TEXT("[") + Name + TEXT("]")) &&
		    FFileHelper::LoadFileToArray(Bytes, *(Dir / Name), FILEREAD_Silent) &&
		    Rec::ParseWav(Bytes.GetData(), Bytes.Num(), Clip))
			++Count;
		else
			Missing.Add(Name);
	};
	for (int32 I = 0; I < Rec::LoopCount; ++I)
		Load(Rec::Loops[I].Name, Inner->Clips.Loop[I]);
	for (int32 I = 0; I < Rec::CallCount * Rec::ClipsPerCall; ++I)
		Load(Rec::CallNames[I], Inner->Clips.Call[I]);
	UE_LOG(LogTemp, Display, TEXT("RIDE inner: loaded %d/%d recordings, %.1f MB%s%s"), Count,
	       Count + Missing.Num(), Inner->Clips.Bytes() / 1048576.0,
	       Missing.IsEmpty() ? TEXT("") : TEXT(", missing "), *FString::Join(Missing, TEXT(" ")));
}

void URideAudio::AimInner(float Ocean, float Trees)
{
	namespace Rec = Veloverse::InnerAudio;
	Rec::FScene Scene;
	Scene.bActive = Cur.bLifeActive;
	Scene.Region = Cur.Region;
	Scene.Ear = Cur.Life.Listener;
	Scene.Ocean = Ocean;
	Scene.Trees = Trees;
	Scene.SunHigh = Cur.SunHigh;
	Scene.DayPart = Cur.DayPart;
	Scene.FallsPool = PoolM;
	// A pause lets the beds die away as the others do; only a jump while riding cuts them.
	Inner->Aim(Rec::Targets(Scene, Inner->Clips), Cur.bResetLife && Cur.bLifeActive);

	static const bool bLog = FParse::Param(FCommandLine::Get(), TEXT("RideLifeAudioLog"));
	if (!bLog)
		return;
	const auto& Ear = Cur.Life.Listener.PositionM;
	for (int32 I = 0; I < Rec::LoopCount; ++I)
	{
		const bool bHeard = Inner->Level(I) > (InnerHeard[I] ? 0.01f : 0.02f);
		if (bHeard != InnerHeard[I])
		{
			InnerHeard[I] = bHeard;
			UE_LOG(LogTemp, Display, TEXT("RIDE inner %s %s region=%d ear=%.1f,%.1f,%.1f level=%.3f pan=%.2f"),
			       bHeard ? TEXT("start") : TEXT("stop"), UTF8_TO_TCHAR(Rec::Loops[I].Name), Cur.Region,
			       Ear.X, Ear.Y, Ear.Z, Inner->Level(I), Inner->Pan(I));
		}
	}
	if (const auto Call = Inner->TakeStarted())
		UE_LOG(LogTemp, Display, TEXT("RIDE inner call %s region=%d gain=%.3f pan=%.2f"),
		       UTF8_TO_TCHAR(Rec::CallNames[Call->Clip]), Cur.Region, Call->Gain, Call->Pan);
}

void URideAudio::PlayCue(ERideMusicCue Cue)
{
	if (!Feed)
	{
		return;
	}
	const auto Held = Feed->Lock();
	if (!Cur.bMusicAllowed || ActiveCue)
	{
		return; // no music in automated runs; one cue at a time so they never stack
	}
	const FWavLoop* Clip = Cue == ERideMusicCue::RideComplete ? &CueRideComplete
	                      : Cue == ERideMusicCue::WorkoutDone ? &CueWorkoutDone
	                                                          : &CuePr;
	if (!Clip->Loaded())
	{
		return; // a missing file stays silent
	}
	ActiveCue = Clip;
	CuePos = 0.0;
	UE_LOG(LogTemp, Display, TEXT("RIDE audio cue %d (%.1f s)"), static_cast<int32>(Cue),
	       Clip->Frames / static_cast<double>(SampleRate));
}

void URideAudio::BeginDestroy()
{
	if (Feed)
	{
		Feed->Detach();
	}
	Super::BeginDestroy();
}

void URideAudio::Stop()
{
	if (Feed)
	{
		Feed->Detach();
		Feed.Reset();
		PoolM.reset();
		Falls = {};
		Inner.reset();
		InnerHeard = {};
		ResetLife();
		Cur = {};
	}
	if (Component)
	{
		Component->Stop();
		Component->DestroyComponent();
		Component = nullptr;
	}
	Wave = nullptr;
}

float URideAudio::NextRand()
{
	// Xorshift32 -> [-1, 1]
	Rng ^= Rng << 13;
	Rng ^= Rng >> 17;
	Rng ^= Rng << 5;
	return (static_cast<float>(Rng & 0x00FFFFFFu) / 8388608.f) - 1.f;
}

float URideAudio::NextPink(float& b0, float& b1, float& b2, float& b3, float& b4, float& b5, float& b6)
{
	const float w = NextRand();
	b0 = 0.99886f * b0 + w * 0.0555179f;
	b1 = 0.99332f * b1 + w * 0.0750759f;
	b2 = 0.96900f * b2 + w * 0.1538520f;
	b3 = 0.86650f * b3 + w * 0.3104856f;
	b4 = 0.55000f * b4 + w * 0.5329522f;
	b5 = -0.7616f * b5 - w * 0.0168980f;
	const float out = (b0 + b1 + b2 + b3 + b4 + b5 + b6 + w * 0.5362f) * 0.11f;
	b6 = w * 0.115926f;
	return out;
}

// Fixed canopy sites, sampled on the game thread only. Heading never moves a site.
void URideAudio::GatherCanopy(FRideAudioState& State)
{
	if (State.bResetLife)
		CanopyCm.Reset();
	if (!State.bLifeActive || Families[static_cast<int32>(Life::ECallKind::RegionalBird)].Clips.IsEmpty() || !Component || !Component->GetWorld())
		return;

	constexpr double Cell = 6000.0;
	const FIntPoint Centre(FMath::FloorToInt(State.ListenerPos.X / Cell), FMath::FloorToInt(State.ListenerPos.Y / Cell));
	for (auto It = CanopyCm.CreateIterator(); It; ++It)
	{
		if (FMath::Abs(It.Key().X - Centre.X) > 3 || FMath::Abs(It.Key().Y - Centre.Y) > 3)
			It.RemoveCurrent();
	}
	for (int32 X = Centre.X - 2; X <= Centre.X + 2; ++X)
	{
		for (int32 Y = Centre.Y - 2; Y <= Centre.Y + 2; ++Y)
		{
			const FIntPoint Key(X, Y);
			FRandomStream Seed(GetTypeHash(Key));
			FVector P((X + Seed.FRandRange(0.2f, 0.8f)) * Cell, (Y + Seed.FRandRange(0.2f, 0.8f)) * Cell, 0);
			if (FVector::DistSquared2D(P, State.ListenerPos) > 9500.0 * 9500.0)
				continue;
			float Forest = State.bForest ? 0.85f : 0.f;
			if (SoundField.Loaded())
			{
				float Water;
				FVector2D Dir, Trees;
				SoundField.Sample(P, Water, Dir, Forest, Trees);
			}
			if (Forest <= 0.25f)
				continue;
			if (const FVector* Cached = CanopyCm.Find(Key))
				P = *Cached;
			else
			{
				P.Z = State.ListenerPos.Z;
				const FVector Up(0, 0, 12000);
				FHitResult Hit;
				if (!Component->GetWorld()->LineTraceSingleByChannel(Hit, P + Up, P - Up, ECC_WorldStatic))
					continue;
				P.Z = Hit.ImpactPoint.Z + Seed.FRandRange(400.f, 950.f);
				CanopyCm.Add(Key, P);
			}
			State.Life.AddCall(Life::ECallKind::RegionalBird, X, Y, {P.X * .01, P.Y * .01, P.Z * .01}, Forest);
		}
	}
}

void URideAudio::FActiveVoice::Aim()
{
	const float Angle = (1.f + 0.92f * Target.Pan) * PI * 0.25f;
	TargetL = Target.Gain * FMath::Cos(Angle) * 1.41421356f;
	TargetR = Target.Gain * FMath::Sin(Angle) * 1.41421356f;
}

void URideAudio::FActiveVoice::Mix(float Sample, float& Left, float& Right)
{
	constexpr float Slew = InvSampleRate / 0.035f;
	GainL += (TargetL - GainL) * Slew;
	GainR += (TargetR - GainR) * Slew;
	Rate += (Target.Pitch - Rate) * Slew;
	Left += Sample * GainL;
	Right += Sample * GainR;
}

void URideAudio::FActiveVoice::Log(const TCHAR* Event, const Life::FListener& Ear) const
{
	static const bool bLog = FParse::Param(FCommandLine::Get(), TEXT("RideLifeAudioLog"));
	if (bLog)
	{
		UE_LOG(LogTemp, Display, TEXT("RIDE life %s id=%llu src=%.1f,%.1f,%.1f ear=%.1f,%.1f,%.1f gain=%.4f pitch=%.4f"),
		       Event, static_cast<unsigned long long>(Id), SourceM.X, SourceM.Y, SourceM.Z,
		       Ear.PositionM.X, Ear.PositionM.Y, Ear.PositionM.Z, Target.Gain, Rate);
	}
}

void URideAudio::ResetLife()
{
	for (auto& Voice : Voices)
	{
		if (Voice.Clip)
			Voice.Log(TEXT("cancel call"), Cur.Life.Listener);
		Voice = {};
	}
	for (auto& Voice : Rolls)
	{
		if (Voice.Clip)
			Voice.Log(TEXT("cancel car"), Cur.Life.Listener);
		Voice = {};
	}
	if (Lap.Clip)
		Lap.Log(TEXT("cancel hull"), Cur.Life.Listener);
	Lap = {};
	Scheduler = {};
	Tracked.Reset();
	RegionalReadySec = 0;
	SmoothBirds = 0;
	BirdNotesLeft = 0;
	NextBirdSec = 2.8f;
}

void URideAudio::UpdateLife(float ForestProx, float OceanM)
{
	if (!Cur.bLifeActive)
		return;

	namespace Birds = Veloverse::Birds;
	const auto& Scene = Cur.Life;
	const auto& Ear = Scene.Listener;
	const float Woods = Birds::Woods(ForestProx, OceanM);
	const float Level = Birds::Level(Cur.bHarbour, Cur.BirdLevel, Cur.WoodsBirdLevel, Woods);
	const bool bDense = Cur.bForest || (Cur.bHarbour && Woods > 0.5f);
	const auto& Habitat = bDense ? Birds::Forest : Birds::Sparse;
	// A newly loaded sparse region should not start with a guaranteed chorus.
	if (RegionalReadySec == 0 && !bDense)
		RegionalReadySec = TimeSec + Birds::Gap(Habitat, Level, 0.5f + 0.5f * NextRand());
	RegionalReadySec = FMath::Min(RegionalReadySec, TimeSec + Birds::Gap(Habitat, Level, 1.f));

	struct FCandidate
	{
		const Life::FCallSource* Source;
		double Activity;
		Life::FSpatial Spatial;
	};
	TArray<FCandidate, TInlineAllocator<64>> Candidates;
	for (auto& Voice : Voices)
		Voice.Target.Gain = 0;
	for (size_t I = 0; I < Scene.Count; ++I)
	{
		const auto& Source = Scene.Calls[I];
		if (Families[static_cast<int32>(Source.Kind)].Clips.IsEmpty())
			continue;
		double Activity = Source.Activity;
		if (Source.Kind == Life::ECallKind::RegionalBird)
		{
			Activity *= ForestProx > 0.25f && Cur.Rain < 0.01f && SmoothRain < 0.05f &&
			            Cur.AltitudeM < 240.f && Level > 0.05f ? Level * (bDense ? 1.f : 0.6f) : 0.f;
		}
		else if (Source.Kind == Life::ECallKind::Gull)
		{
			const float Exposure = SoundField.Loaded() ? SmoothStep01(220.f, 15.f, OceanM) : 1.f;
			Activity *= Cur.bCoastal && !Cur.bMoor && Exposure > 0.35f && Cur.BirdLevel > 0.05f &&
			            SmoothRain < 0.30f ? Exposure * (1.f - SmoothRain * 2.5f) : 0.f;
		}
		const auto Spatial = Life::SpatializeCall(Source.Kind, Ear, Source.PositionM, Activity);
		Candidates.Add(FCandidate{&Source, Activity, Spatial});
		for (auto& Voice : Voices)
		{
			if (Voice.Clip && Voice.Id == Source.Id)
			{
				Voice.SourceM = Source.PositionM;
				Voice.Target = Spatial;
			}
		}
	}
	Candidates.Sort([](const FCandidate& A, const FCandidate& B)
	{
		return A.Spatial.Gain == B.Spatial.Gain ? A.Source->Id < B.Source->Id : A.Spatial.Gain > B.Spatial.Gain;
	});
	for (const auto& Candidate : Candidates)
	{
		const auto& Source = *Candidate.Source;
		auto* Entry = Tracked.Find(Source.Id);
		if (!Entry)
			Entry = &Tracked.Add(Source.Id, FTrackedCall{Life::FCallEmitter(Source.Kind, Source.Id), TimeSec});
		Entry->SeenSec = TimeSec;
		const bool bRegional = Source.Kind == Life::ECallKind::RegionalBird;
		// Long supplied takes must not overlap themselves even if their cooldown expires.
		bool bPlaying = false;
		for (const auto& Voice : Voices)
			bPlaying |= Voice.Clip && Voice.Id == Source.Id;
		const double Activity = bPlaying || (bRegional && TimeSec < RegionalReadySec) ? 0 : Candidate.Activity;
		if (const auto Start = Scheduler.TryStart(Entry->Emitter, Ear, Source.PositionM, Activity, TimeSec))
		{
			auto& Family = Families[static_cast<int32>(Source.Kind)];
			NextRand();
			Family.Last = Birds::Pick(Family.Clips.Num(), Family.Last, Rng >> 8);
			auto& Voice = Voices[Start->Slot];
			Voice = {};
			Voice.Id = Source.Id;
			Voice.Clip = Family.Clips[Family.Last];
			Voice.SourceM = Source.PositionM;
			Voice.Target = Start->Spatial;
			Voice.Log(TEXT("start call"), Ear);
			if (bRegional)
				RegionalReadySec = TimeSec + Birds::Gap(Habitat, Level, 0.5f + 0.5f * NextRand());
		}
	}
	for (auto It = Tracked.CreateIterator(); It; ++It)
	{
		if (It.Value().SeenSec != TimeSec)
		{
			Scheduler.TryStart(It.Value().Emitter, Ear, {}, 0, TimeSec);
			// Longest regional cooldown is 28 / 0.25 seconds.
			if (TimeSec - It.Value().SeenSec > 120.0)
				It.RemoveCurrent();
		}
	}
	for (auto& Voice : Voices)
	{
		if (!Voice.Clip)
			continue;
		Voice.Aim();
		const auto D = Voice.SourceM - Ear.PositionM;
		const float Dist = FMath::Max(D.Length(), 2.0);
		const float Forward = FVector::DotProduct(FVector(D.X, D.Y, D.Z), Cur.ListenerForward) / Dist;
		const float Cutoff = FMath::Clamp(7500.f - Dist * 55.f - FMath::Max(-Forward, 0.f) * 1800.f, 1400.f, 8000.f);
		Voice.LpAlpha = FMath::Clamp(TwoPi * Cutoff * InvSampleRate, 0.08f, 0.95f);
	}
	UpdateLoops(Scene.Cars.Items.data(), Scene.Cars.Count, CarRoll, Rolls, 2);
	UpdateLoops(Scene.Hulls.Items.data(), Scene.Hulls.Count, HullLap, &Lap, 1);
}

void URideAudio::UpdateLoops(const Life::FLoopSource* Sources, int32 Count, const FWavOneShot& Clip,
                             FActiveVoice* Slots, int32 Budget)
{
	if (!Clip.Loaded())
		return;
	// Keep close ties on their current slot. Match retained IDs before filling vacancies.
	const Life::FLoopSource* Best[2]{};
	double Scores[2]{};
	for (int32 I = 0; I < Count; ++I)
	{
		double Score = Sources[I].Spatial.Gain;
		for (int32 V = 0; V < Budget; ++V)
			if (Slots[V].Clip && Slots[V].Id == Sources[I].Id)
				Score *= 1.12;
		if (Score > Scores[0])
		{
			Best[1] = Best[0];
			Scores[1] = Scores[0];
			Best[0] = &Sources[I];
			Scores[0] = Score;
		}
		else if (Score > Scores[1])
		{
			Best[1] = &Sources[I];
			Scores[1] = Score;
		}
	}
	for (int32 V = 0; V < Budget; ++V)
	{
		auto& Voice = Slots[V];
		Voice.Target.Gain = 0;
		for (int32 I = 0; I < Budget; ++I)
		{
			if (Best[I] && Voice.Clip && Voice.Id == Best[I]->Id)
			{
				Voice.Target = Best[I]->Spatial;
				Voice.SourceM = Best[I]->PositionM;
				Best[I] = nullptr;
			}
		}
	}
	for (int32 V = 0; V < Budget; ++V)
	{
		auto& Voice = Slots[V];
		if (!Voice.Target.Gain)
		{
			for (int32 I = 0; I < Budget; ++I)
			{
				if (!Best[I])
					continue;
				// Same recording on both sides: crossfade its stereo gains at continuous
				// phase and slew the read rate, without a third car or a second Doppler.
				if (Voice.Clip)
					Voice.Log(TEXT("release loop (replaced)"), Cur.Life.Listener);
				else
				{
					Voice.Pos = V * 0.47 * Clip.Frames;
					Voice.Rate = Best[I]->Spatial.Pitch;
				}
				Voice.Clip = &Clip;
				Voice.Id = Best[I]->Id;
				Voice.Target = Best[I]->Spatial;
				Voice.SourceM = Best[I]->PositionM;
				Voice.Log(&Clip == &CarRoll ? TEXT("start car") : TEXT("start hull"), Cur.Life.Listener);
				Best[I] = nullptr;
				break;
			}
		}
		Voice.Aim();
	}
}

void URideAudio::MixLoop(FActiveVoice& Voice, float& Left, float& Right)
{
	if (!Voice.Clip)
		return;
	const auto& Samples = Voice.Clip->Samples;
	const int32 I = static_cast<int32>(Voice.Pos);
	const int32 J = I + 1 == Samples.Num() ? 0 : I + 1;
	Voice.Mix(FMath::Lerp(Samples[I], Samples[J], static_cast<float>(Voice.Pos - I)), Left, Right);
	Voice.Pos += Voice.Rate;
	if (Voice.Pos >= Samples.Num())
		Voice.Pos -= Samples.Num();
	if (!Voice.Target.Gain && Voice.GainL + Voice.GainR < 0.00001f)
	{
		Voice.Log(TEXT("release loop"), Cur.Life.Listener);
		Voice = {};
	}
}

void URideAudio::UpdateSounds()
{
	namespace Sounds = Veloverse::Sounds;
	const Sounds::FBikeTargets Bike = Sounds::BikeTargets(Cur.Speed, Cur.Cadence, Cur.Watts, Cur.bActive);
	auto Note = [](const FWavLoop& Clip) { return Clip.Loaded() ? TEXT("") : TEXT(" (no file)"); };
	if (Bike.bPedaling != bWasPedaling)
	{
		bWasPedaling = Bike.bPedaling;
		UE_LOG(LogTemp, Display, TEXT("RIDE audio event: pedal loop %s at %.0f W, %.0f rpm%s"),
		       bWasPedaling ? TEXT("on") : TEXT("off"), Cur.Watts, Cur.Cadence, Note(LoopPedal));
	}
	if (Bike.bCoasting != bWasCoasting)
	{
		bWasCoasting = Bike.bCoasting;
		UE_LOG(LogTemp, Display, TEXT("RIDE audio event: coast loops %s at %.1f m/s, coast%s, %s"),
		       bWasCoasting ? TEXT("on") : TEXT("off"), Cur.Speed, Note(LoopCoast),
		       LoopTicking.Loaded() ? TEXT("ticking recording") : TEXT("synth freehub"));
	}
	if (Spindown.Update(Cur.Speed, Cur.Cadence, Cur.bActive))
	{
		SpindownPos = 0.0;
		SpindownLevel = 1.f;
		UE_LOG(LogTemp, Display, TEXT("RIDE audio event: spindown at %.1f m/s%s"), Cur.Speed, Note(ShotSpindown));
	}

	// The interface sounds are music as far as the sliders go: none in automated runs.
	auto PlayShot = [&](const FWavLoop& Clip, double& Pos, const FString& What)
	{
		const bool bPlays = Clip.Loaded() && Cur.bMusicAllowed;
		if (bPlays)
		{
			Pos = 0.0;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE audio event: %s%s"), *What,
		       bPlays ? TEXT("") : Clip.Loaded() ? TEXT(" (muted: automated run)") : TEXT(" (no file)"));
	};
	if (Cur.WorkoutStep < 0)
	{
		Countdown.Reset();
	}
	else if (Cur.bActive)
	{
		if (const int32 Second = Countdown.Update(static_cast<size_t>(Cur.WorkoutStep), Cur.StepLeft))
		{
			PlayShot(ShotTick, TickPos, FString::Printf(TEXT("countdown tick %d, step %d"), Second, Cur.WorkoutStep));
		}
	}
	const Sounds::FLapStart::FEvent Crossed = LapStart.Update(Cur.RideMetres, Cur.LapMetres, Cur.SegmentStarts);
	if (Cur.bActive && (Crossed.bLap || Crossed.bSegment))
	{
		PlayShot(ShotLap, LapPos,
		         FString::Printf(TEXT("%s start at %.0f m"), Crossed.bLap ? TEXT("lap") : TEXT("segment"),
		                         Cur.RideMetres));
	}
}

void URideAudio::Update(float Dt, FRideAudioState& State)
{
	GatherCanopy(State);
	bool bOverWater = false;
	float DistM = MaxOceanDistM, Forest = State.bForest ? 0.85f : 0.f;
	if (SoundField.Loaded())
	{
		FVector2D Dir, ForestAt;
		SoundField.Sample(State.ListenerPos, DistM, Dir, Forest, ForestAt);
		bOverWater = DistM < Veloverse::Bridge::OverWaterM;
	}
	{
		// The audio thread reads all of this.
		std::unique_lock<std::mutex> Held;
		if (Feed)
		{
			Held = Feed->Lock();
		}
		if (Cur.bLifeActive && (!State.bLifeActive || State.bResetLife))
			ResetLife();
		Cur = State;
		// The recorded falls, both of them, take the generated roar's place.
		const bool bRoar = PoolM && Cur.bLifeActive && !(Inner && Inner->Clips.HasFalls());
		Falls.Aim(bRoar ? Life::WaterfallAt(Cur.Life.Listener, *PoolM) : Life::FWaterfallTarget{}, Cur.bResetLife);
		if (Inner)
		{
			const float Height = FMath::Max(Cur.AltitudeM, 0.f);
			const float Away = FMath::Sqrt(DistM * DistM + 4.f * Height * Height);
			const float Ocean = (Cur.bCoastal || Cur.bHarbour)
			                        ? SmoothStep01(220.f, 15.f, Away) * SmoothStep01(75.f, 6.f, Height)
			                        : 0.f;
			AimInner(Ocean, Forest);
		}
		Deck.Update(Cur.Probe, Dt, bOverWater);
		if (!Wave || !Component)
		{
			return;
		}
		UpdateSounds();
	}
	if (!Component->IsPlaying())
	{
		Component->Play();
	}
}

void URideAudio::SynthesizeChunk(int32 NumFrames, TArray<int16>& OutPcm)
{
	OutPcm.SetNumUninitialized(NumFrames * OutChannels);

	const FVector2D Right2D = FVector2D(Cur.ListenerRight.X, Cur.ListenerRight.Y).GetSafeNormal();
	const FVector2D Fwd2D = FVector2D(Cur.ListenerForward.X, Cur.ListenerForward.Y).GetSafeNormal();

	// Sample exact 2D proximity & direction to water and forest canopy from sound_field.bin.
	float OceanDistM = MaxOceanDistM;
	FVector2D OceanDir = FVector2D::ZeroVector;
	float ForestProx = 0.f;
	FVector2D ForestDir = FVector2D::ZeroVector;
	float OceanProx = 0.f; // the harbour's water and the gulls
	float SurfProx = 0.f;  // the open coast's surf
	float TargetSurfPan = 0.f;
	float TargetSurfFocus = 0.5f;
	float TargetForestPan = 0.f;

	const float AltAboveSeaM = FMath::Max(Cur.AltitudeM, 0.f);
	// Ocean & surf fade out smoothly as you climb coastal cliffs (full <= 6 m, gone >= 75 m),
	// and never play in mountain/snow regions (Vael, Frostholm) even near fjords.
	const float SurfAltAtten = SmoothStep01(75.f, 6.f, AltAboveSeaM);
	const bool bAllowOcean = Cur.bCoastal || Cur.bHarbour;

	if (SoundField.Loaded())
	{
		SoundField.Sample(Cur.ListenerPos, OceanDistM, OceanDir, ForestProx, ForestDir);
		const float Ocean3DM = FMath::Sqrt(OceanDistM * OceanDistM + (AltAboveSeaM * 2.0f) * (AltAboveSeaM * 2.0f));
		// The harbour's rolloff: full at the edge (<= 15 m), silent beyond 220 m inland or > 75 m up.
		// The surf's is in RideSurf.h.
		OceanProx = bAllowOcean ? (SmoothStep01(220.f, 15.f, Ocean3DM) * SurfAltAtten) : 0.f;
		SurfProx = bAllowOcean ? Veloverse::Surf::Gain(OceanDistM, AltAboveSeaM, ForestProx) : 0.f;
		TargetSurfPan = FMath::Clamp(FVector2D::DotProduct(OceanDir, Right2D), -1.f, 1.f);
		TargetSurfFocus = FMath::Lerp(0.45f, 0.88f, FMath::Clamp(Ocean3DM / 135.f, 0.f, 1.f));
		TargetForestPan = FMath::Clamp(FVector2D::DotProduct(ForestDir, Right2D), -1.f, 1.f);
	}
	else
	{
		// Fallback if sound_field.bin is unavailable.
		OceanProx = bAllowOcean ? SurfAltAtten : 0.f;
		OceanDistM = FMath::Lerp(220.f, 20.f, OceanProx);
		ForestProx = Cur.bForest ? 0.85f : (Cur.bParkOrForest ? 0.45f : 0.f);
		SurfProx = OceanProx * Veloverse::Surf::TreeGain(ForestProx);
	}
	SurfProx *= Cur.SurfBoundary;

	UpdateLife(ForestProx, OceanDistM);
	// -RideSurfLog: a line a second of what the surf's level comes from.
	static const bool bSurfLog = FParse::Param(FCommandLine::Get(), TEXT("RideSurfLog"));
	if (bSurfLog && Cur.bActive && TimeSec >= NextSurfLogSec)
	{
		NextSurfLogSec = TimeSec + 1.0;
		// Levels in dB below full scale over the last second, before the soft clip.
		auto Db = [this](double Sq) { return 10.0 * FMath::LogX(10.0, Sq / FMath::Max<int64>(SqFrames, 1) + 1e-12); };
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE surf t=%.0f m=%.0f ocean=%.0f height=%.1f forest=%.2f boundary=%.2f gain=%.3f "
		            "harbour=%.3f trees=%.2f town=%d woodland=%d rain=%.2f wind_db=%.1f bike_db=%.1f bird_db=%.1f"),
		       TimeSec, Cur.RideMetres, OceanDistM, AltAboveSeaM, ForestProx, Cur.SurfBoundary, SmoothSurf,
		       SmoothHarbour, SmoothForest, Cur.bHarbour ? 1 : 0, Cur.bForest ? 1 : 0, SmoothRain, Db(WindSq),
		       Db(BikeSq), Db(BirdSq));
		WindSq = BikeSq = BirdSq = 0.0;
		SqFrames = 0;
	}

	// The wind on the bridges: how strong it is here, and -RideBridgeLog's line a second.
	namespace Bridge = Veloverse::Bridge;
	const bool bOnDeck = Cur.bActive && Deck.bOn;
	float OpenWater = 1.f;
	if (SoundField.Loaded())
	{
		OpenWater = Bridge::OpenWater(
		    [this](double X, double Y)
		    {
			    float DistM = 0.f, Forest = 0.f;
			    FVector2D Dir, ForestAt;
			    SoundField.Sample(FVector(X * 100.0, Y * 100.0, 0.0), DistM, Dir, Forest, ForestAt);
			    return DistM;
		    },
		    Cur.ListenerPos.X / 100.0, Cur.ListenerPos.Y / 100.0);
	}
	const float TargetBridgePlace = Bridge::PlaceGain(Cur.AltitudeM, OpenWater, Cur.Speed);
	static const bool bBridgeLog = FParse::Param(FCommandLine::Get(), TEXT("RideBridgeLog"));
	if (bBridgeLog && Cur.bActive && TimeSec >= NextBridgeLogSec)
	{
		NextBridgeLogSec = TimeSec + 1.0;
		UE_LOG(LogTemp, Display,
		       TEXT("RIDE bridge t=%.0f m=%.0f probe=%d deck=%d fade=%.2f height=%.1f open=%.2f speed=%.1f place=%.2f"),
		       TimeSec, Cur.RideMetres, static_cast<int32>(Cur.Probe), bOnDeck ? 1 : 0, BridgeFade.Level(),
		       Cur.AltitudeM, OpenWater, Cur.Speed, SmoothBridgePlace);
	}

	const float TargetActive = Cur.bActive ? 1.f : 0.f;
	const float TargetSpeed = Cur.bActive ? FMath::Clamp(Cur.Speed, 0.f, 25.f) : 0.f;
	namespace Sounds = Veloverse::Sounds;
	const Sounds::FBikeTargets Bike = Sounds::BikeTargets(TargetSpeed, Cur.Cadence, Cur.Watts, Cur.bActive);
	const float TargetCoast = Bike.Coast;
	const float TargetPedal = Bike.Pedal;
	// The spindown gives way if the rider pedals off again, or pauses.
	const float TargetSpindown = (Cur.bActive && !Bike.bPedaling) ? 1.f : 0.f;
	// Harbor uses calm lapping water near shore; open coast uses cliffside surf near shore.
	const float TargetHarbour = (Cur.bActive && Cur.bHarbour) ? OceanProx : 0.f;
	const float TargetSurf = (Cur.bActive && !Cur.bHarbour) ? SurfProx : 0.f;
	const float TargetForest = Cur.bActive ? ForestProx : 0.f;
	const float TargetRain = Cur.bActive ? FMath::Clamp(Cur.Rain, 0.f, 1.f) : 0.f;
	const float TargetWet = Cur.bActive ? FMath::Clamp(Cur.Wet, 0.f, 1.f) : 0.f;
	// Fallback synth birds only if real WAV bird one-shots failed to load.
	const float TargetBirds = (Families[static_cast<int32>(Life::ECallKind::RegionalBird)].Clips.IsEmpty() && Cur.bLifeActive && Cur.bForest &&
	                           Cur.BirdLevel > 0.05f && ForestProx > 0.25f && TargetRain < 0.01f)
	                              ? ForestProx * (1.f - TargetRain * 3.f)
	                              : 0.f;
	const float TargetOffRoad = Cur.bOffRoad ? 1.f : 0.f;
	// Open moor/alpine wind: stronger in open exposed terrain, hushed inside dense woods.
	const float OpenExposure = FMath::Clamp(1.f - 0.65f * ForestProx, 0.2f, 1.f);
	const float AltBoost = FMath::Lerp(0.85f, 1.25f, FMath::Clamp(Cur.AltitudeM / 350.f, 0.f, 1.f));
	const float TargetMoor = (Cur.bActive && Cur.bMoor) ? (OpenExposure * AltBoost) : 0.f;
	const float TargetDesert = (Cur.bActive && Cur.bDesert) ? OpenExposure : 0.f;

	const float Slew = 1.f - FMath::Exp(-6.f * InvSampleRate);
	const float SlowSlew = 1.f - FMath::Exp(-1.8f * InvSampleRate);
	// Luxurious ~4.5 s crossfade between biome beds so transitions never feel abrupt.
	const float BedSlew = 1.f - FMath::Exp(-0.22f * InvSampleRate);
	const float PanSlew = 1.f - FMath::Exp(-3.5f * InvSampleRate);
	// Menu loop fades out over about a second when a ride starts and back in on returning.
	const float TargetMenu = (Cur.bMusicAllowed && Cur.bMenuMusic) ? 1.f : 0.f;
	const float MenuSlew = 1.f - FMath::Exp(-InvSampleRate / 0.65f);

	for (int32 i = 0; i < NumFrames; ++i)
	{
		TimeSec += InvSampleRate;
		SmoothSpeed += (TargetSpeed - SmoothSpeed) * Slew;
		SmoothCoast += (TargetCoast - SmoothCoast) * Slew;
		SmoothPedal += (TargetPedal - SmoothPedal) * Slew;
		SmoothPedalRate += (Bike.PedalRate - SmoothPedalRate) * Slew;
		SmoothTickingRate += (Bike.TickingRate - SmoothTickingRate) * Slew;
		SpindownLevel += (TargetSpindown - SpindownLevel) * Slew;
		SmoothSurf += (TargetSurf - SmoothSurf) * BedSlew;
		SmoothSurfPan += (TargetSurfPan - SmoothSurfPan) * PanSlew;
		SmoothSurfFocus += (TargetSurfFocus - SmoothSurfFocus) * PanSlew;
		SmoothSurfDist += (OceanDistM - SmoothSurfDist) * BedSlew;
		SmoothBirds += (TargetBirds - SmoothBirds) * BedSlew;
		SmoothSand += (Cur.Sand - SmoothSand) * SlowSlew;
		SmoothOffRoad += (TargetOffRoad - SmoothOffRoad) * SlowSlew;
		SmoothRain += (TargetRain - SmoothRain) * BedSlew;
		SmoothWet += (TargetWet - SmoothWet) * BedSlew;
		SmoothWind += (TargetActive - SmoothWind) * SlowSlew;
		SmoothHarbour += (TargetHarbour - SmoothHarbour) * BedSlew;
		SmoothForest += (TargetForest - SmoothForest) * BedSlew;
		SmoothForestPan += (TargetForestPan - SmoothForestPan) * PanSlew;
		SmoothMoor += (TargetMoor - SmoothMoor) * BedSlew;
		SmoothDesert += (TargetDesert - SmoothDesert) * BedSlew;
		const float Deckness = BridgeFade.Step(bOnDeck, InvSampleRate);
		SmoothBridgePlace += (TargetBridgePlace - SmoothBridgePlace) * SlowSlew;

		const float PL = NextPink(PinkL[0], PinkL[1], PinkL[2], PinkL[3], PinkL[4], PinkL[5], PinkL[6]);
		const float PR = NextPink(PinkR[0], PinkR[1], PinkR[2], PinkR[3], PinkR[4], PinkR[5], PinkR[6]);

		// 1. Wind Rush (velocity-swept stereo bandpass pink noise + subtle gust modulation)
		const float SpeedNorm = FMath::Clamp(SmoothSpeed / 14.f, 0.f, 1.6f);
		const float Gust = 0.85f + 0.15f * FMath::Sin(static_cast<float>(TimeSec * 1.15));
		const float WindFreq = FMath::Lerp(150.f, 680.f, FMath::Clamp(SpeedNorm, 0.f, 1.f));
		const float WindF = FMath::Clamp(TwoPi * WindFreq * InvSampleRate, 0.01f, 0.45f);
		const float WindQ = 0.65f;
		const float WindHpL = PL - WindLpL - WindQ * WindBpL;
		WindBpL += WindF * WindHpL;
		WindLpL += WindF * WindBpL;
		const float WindHpR = PR - WindLpR - WindQ * WindBpR;
		WindBpR += WindF * WindHpR;
		WindLpR += WindF * WindBpR;
		const float WindGain = 0.24f * SpeedNorm * SpeedNorm * Gust * SmoothWind;

		// 2. Tire Roll Hum (warm low road hum + granular gravel/dirt crunch when off-road)
		const float TireFreq = FMath::Lerp(95.f, 240.f, FMath::Clamp(SpeedNorm, 0.f, 1.f));
		const float TireF = FMath::Clamp(TwoPi * TireFreq * InvSampleRate, 0.01f, 0.2f);
		const float TireIn = 0.5f * (PL + PR);
		TireBp += TireF * (TireIn - TireLp - 0.85f * TireBp);
		TireLp += TireF * TireBp;
		const float TireGain = (0.14f - 0.08f * SmoothSand) * FMath::Clamp(SmoothSpeed / 8.f, 0.f, 1.2f) * SmoothWind;

		// A soft continuous swish of grains rather than gravel impacts.
		SandBed += 0.18f * (TireIn - SandBed);
		float GravelSample = (SandBed - TireLp) * 0.18f * SmoothSand * FMath::Clamp(SmoothSpeed / 7.f, 0.f, 1.2f);
		if (SmoothOffRoad > 0.01f && SmoothSpeed > 0.5f)
		{
			GravelBed = 0.962f * GravelBed + 0.038f * TireIn;
			if (NextRand() > (0.99968f - 0.00032f * FMath::Min(SpeedNorm, 1.2f)))
			{
				GravelEnv = FMath::Max(GravelEnv, 0.45f + 0.55f * FMath::Abs(NextRand()));
			}
			GravelBp = 0.91f * GravelBp + 0.09f * (PL * GravelEnv);
			GravelEnv *= 0.986f;
			const float CadMod = 0.86f + 0.14f * FMath::Sin(static_cast<float>(TimeSec * 4.5));
			const float DirtMix = (GravelBed * 0.55f + GravelBp * 0.75f) * CadMod;
			GravelSample += DirtMix * 0.20f * SmoothOffRoad * FMath::Clamp(SmoothSpeed / 7.f, 0.f, 1.2f);
		}

		// 3. Road Freehub Ratchet (crisp damped clicks per wheel rev when genuinely coasting)
		float FreehubSample = 0.f;
		if (SmoothCoast > 0.005f && !LoopTicking.Loaded())
		{
			const double ClicksPerSec = FMath::Clamp(static_cast<double>(SmoothSpeed) * (24.0 / 2.11), 8.0, 160.0);
			FreehubPhase += ClicksPerSec * InvSampleRate;
			if (FreehubPhase >= 1.0)
			{
				FreehubPhase -= 1.0;
				FreehubEnv = 1.f;
			}
			FreehubOsc1 = FMath::Fmod(FreehubOsc1 + 1850.0 * TwoPi * InvSampleRate, static_cast<double>(TwoPi));
			FreehubOsc2 = FMath::Fmod(FreehubOsc2 + 3100.0 * TwoPi * InvSampleRate, static_cast<double>(TwoPi));
			const float Ping = 0.70f * FMath::Sin(static_cast<float>(FreehubOsc1)) +
			                   0.30f * FMath::Sin(static_cast<float>(FreehubOsc2));
			FreehubSample = Ping * FreehubEnv * 0.042f * SmoothCoast;
			FreehubEnv *= 0.955f;
		}

		// 4. Subtle Drivetrain Chain Purr (rhythmic pedal stroke modulation)
		float ChainSample = 0.f;
		if (SmoothPedal > 0.01f)
		{
			const double StrokeHz = FMath::Clamp(static_cast<double>(Cur.Cadence) / 30.0, 1.0, 4.5);
			ChainPhase += StrokeHz * TwoPi * InvSampleRate;
			const float Pulse = 0.6f + 0.4f * FMath::Sin(static_cast<float>(ChainPhase));
			ChainSample = TireBp * Pulse * 0.045f * SmoothPedal;
		}

		// 5. Fallback procedural surf (only if BedCoast WAV is not loaded)
		float SurfL = 0.f, SurfR = 0.f;
		if (!BedCoast.Loaded() && SmoothSurf > 0.005f)
		{
			const float SwellL = 0.5f + 0.5f * FMath::Sin(static_cast<float>(TimeSec * 0.78));
			const float SwellR = 0.5f + 0.5f * FMath::Sin(static_cast<float>(TimeSec * 0.61 + 1.4));
			const float WaveL = SwellL * SwellL;
			const float WaveR = SwellR * SwellR;
			SurfLpL += 0.035f * (PL - SurfLpL);
			SurfLpR += 0.035f * (PR - SurfLpR);
			FoamBpL += 0.16f * ((PL - SurfLpL) - FoamBpL);
			FoamBpR += 0.16f * ((PR - SurfLpR) - FoamBpR);
			const float RawL = (SurfLpL * (0.28f + 0.45f * WaveL) + FoamBpL * 0.16f * WaveL * WaveL) * 0.30f * SmoothSurf;
			const float RawR = (SurfLpR * (0.28f + 0.45f * WaveR) + FoamBpR * 0.16f * WaveR * WaveR) * 0.30f * SmoothSurf;
			ApplyDirectionalPan(RawL, RawR, SmoothSurfPan, SmoothSurfFocus, SurfL, SurfR);
		}

		// 6. Fallback procedural birdsong (only if WAV bird one-shots are not loaded)
		float BirdL = 0.f, BirdR = 0.f;
		if (SmoothBirds > 0.02f)
		{
			if (BirdNotesLeft <= 0)
			{
				NextBirdSec -= InvSampleRate;
				if (NextBirdSec <= 0.f)
				{
					BirdNotesLeft = 2 + (static_cast<int32>(Rng) & 1);
					BirdBaseHz = 2350.f + 1150.f * (0.5f + 0.5f * NextRand());
					BirdSweepHz = 450.f + 550.f * NextRand();
					BirdPan = FMath::Clamp(0.5f + 0.38f * SmoothForestPan + 0.25f * NextRand(), 0.1f, 0.9f);
					BirdDur = 0.11f + 0.06f * (0.5f + 0.5f * NextRand());
					BirdTime = 0.f;
					NextBirdSec = 4.5f + 6.5f * (0.5f + 0.5f * NextRand());
				}
			}
			else
			{
				BirdTime += InvSampleRate;
				const float u = BirdTime / BirdDur;
				if (u < 1.f)
				{
					const float Env = FMath::Sin(u * PI) * FMath::Sin(u * PI);
					const float Hz = BirdBaseHz + BirdSweepHz * FMath::Sin(u * PI);
					BirdPhase += static_cast<double>(Hz) * TwoPi * InvSampleRate;
					const float Sig = FMath::Sin(static_cast<float>(BirdPhase)) * Env * 0.028f * SmoothBirds;
					BirdL = Sig * (1.f - BirdPan);
					BirdR = Sig * BirdPan;
				}
				else if (BirdTime > BirdDur + 0.09f)
				{
					--BirdNotesLeft;
					BirdTime = 0.f;
					BirdBaseHz *= 0.94f + 0.12f * (0.5f + 0.5f * NextRand());
				}
			}
		}

		// 7. Stereo Rain Wash + Raindrop Patters + Wet-Road Tire Spray
		float RainL = 0.f, RainR = 0.f;
		float SpraySample = 0.f;
		if (SmoothRain > 0.005f || SmoothWet > 0.01f)
		{
			const float Wl = NextRand();
			const float Wr = NextRand();
			const float RainF = 0.24f;
			RainBpL += RainF * (Wl - RainLpL - 0.75f * RainBpL);
			RainLpL += RainF * RainBpL;
			RainBpR += RainF * (Wr - RainLpR - 0.75f * RainBpR);
			RainLpR += RainF * RainBpR;
			if (SmoothRain > 0.005f)
			{
				const float DropProb = 0.9988f - 0.0022f * SmoothRain;
				if (NextRand() > DropProb) DropL = 0.6f + 0.4f * NextRand();
				if (NextRand() > DropProb) DropR = 0.6f + 0.4f * NextRand();
				DropL *= 0.94f;
				DropR *= 0.94f;
				RainL = (RainBpL * 0.14f + DropL * 0.11f * Wl) * SmoothRain;
				RainR = (RainBpR * 0.14f + DropR * 0.11f * Wr) * SmoothRain;
			}
			if (SmoothWet > 0.01f && SmoothSpeed > 1.5f)
			{
				SpraySample = 0.5f * (RainBpL + RainBpR) * 0.12f * SmoothWet * FMath::Clamp(SmoothSpeed / 10.f, 0.f, 1.3f);
			}
		}

		// Real Freesound tyre layers
		float WavTireL = 0.f, WavTireR = 0.f;
		if (SmoothSpeed > 0.3f && SmoothWind > 0.01f)
		{
			const float SpdGain = FMath::Clamp(SmoothSpeed / 9.f, 0.f, 1.25f) * SmoothWind;
			const double Rate = FMath::Clamp(0.68 + static_cast<double>(SmoothSpeed) * 0.055, 0.65, 1.45);
			if (TireAsphalt.Loaded() && SmoothOffRoad < 0.99f)
			{
				float Tl = 0.f, Tr = 0.f;
				TireAsphalt.Sample(Rate, Tl, Tr);
				const float G = 0.24f * SpdGain * (1.f - SmoothOffRoad) * (1.f - SmoothSand);
				WavTireL += Tl * G;
				WavTireR += Tr * G;
			}
			if (TireGravel.Loaded() && SmoothOffRoad > 0.01f)
			{
				float Gl = 0.f, Gr = 0.f;
				TireGravel.Sample(Rate * 0.95, Gl, Gr);
				const float G = 0.30f * SpdGain * SmoothOffRoad;
				WavTireL += Gl * G;
				WavTireR += Gr * G;
			}
		}

		// Recorded drivetrain: pedalling and coasting crossfade on the smoothed levels above.
		float BikeL = 0.f, BikeR = 0.f;
		auto AddBike = [&](float InL, float InR, float Gain)
		{
			BikeL += InL * Gain;
			BikeR += InR * Gain;
		};
		float ClipL = 0.f, ClipR = 0.f;
		if (LoopPedal.Loaded() && SmoothPedal > 0.005f)
		{
			LoopPedal.Sample(SmoothPedalRate, ClipL, ClipR);
			AddBike(ClipL, ClipR, Sounds::PedalLoopGain(SmoothPedal));
		}
		if (LoopCoast.Loaded() && SmoothCoast > 0.005f)
		{
			LoopCoast.Sample(1.0, ClipL, ClipR);
			AddBike(ClipL, ClipR, Sounds::CoastGain * SmoothCoast);
		}
		if (LoopTicking.Loaded() && SmoothCoast > 0.005f)
		{
			LoopTicking.Sample(SmoothTickingRate, ClipL, ClipR);
			AddBike(ClipL, ClipR, Sounds::TickingGain * SmoothCoast);
		}
		auto Shot = [](const FWavLoop& Clip, double& Pos, float& OutL, float& OutR)
		{
			if (Pos < 0.0)
			{
				return false;
			}
			if (Pos >= static_cast<double>(Clip.Frames - 1))
			{
				Pos = -1.0;
				return false;
			}
			Clip.SampleAt(Pos, OutL, OutR);
			Pos += 1.0;
			return true;
		};
		if (Shot(ShotSpindown, SpindownPos, ClipL, ClipR))
		{
			AddBike(ClipL, ClipR, Sounds::SpindownGain * SpindownLevel);
		}

		// Directional & proximity-attenuated ambience beds
		float WavAmbL = 0.f, WavAmbR = 0.f;
		// Inner Sound's recordings. A bed made for a place turns the general one down (the ducks
		// stay 0 everywhere else).
		const auto Own = Inner ? Inner->Step() : Veloverse::InnerAudio::FMixer::FOut{};

		// Water (Harbour calm waves OR open-coast ocean surf) -> directional pan + distance air-absorption lowpass
		float WaterL = 0.f, WaterR = 0.f;
		if (BedHarbour.Loaded() && SmoothHarbour > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedHarbour.Sample(1.0, L, R);
			WaterL += L * 0.28f * SmoothHarbour * (1.f - Own.DuckHarbour);
			WaterR += R * 0.28f * SmoothHarbour * (1.f - Own.DuckHarbour);
		}
		if (BedCoast.Loaded() && SmoothSurf > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedCoast.Sample(1.0, L, R);
			WaterL += L * 0.32f * SmoothSurf * (1.f - Own.DuckCoast);
			WaterR += R * 0.32f * SmoothSurf * (1.f - Own.DuckCoast);
		}
		if (SmoothHarbour > 0.005f || SmoothSurf > 0.005f)
		{
			// Air & elevation absorption: crisp surf at the water's edge, rolling off to a soft
			// distant rumble as you climb coastal cliffs or ride inland.
			const float EffWaterDist = SmoothSurfDist + AltAboveSeaM * 3.0f;
			const float WaterCutoff = FMath::Lerp(8500.f, 850.f, FMath::Clamp(EffWaterDist / 230.f, 0.f, 1.f));
			const float WaterAlpha = FMath::Clamp(TwoPi * WaterCutoff * InvSampleRate, 0.10f, 0.95f);
			WaterAirLpL += WaterAlpha * (WaterL - WaterAirLpL);
			WaterAirLpR += WaterAlpha * (WaterR - WaterAirLpR);
			float PanL = 0.f, PanR = 0.f;
			ApplyDirectionalPan(WaterAirLpL, WaterAirLpR, SmoothSurfPan, SmoothSurfFocus, PanL, PanR);
			WavAmbL += PanL;
			WavAmbR += PanR;
		}

		// Forest pine wind -> proximity-gated & subtly panned toward denser trees
		if (BedForest.Loaded() && SmoothForest > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedForest.Sample(1.0, L, R);
			float PanL = 0.f, PanR = 0.f;
			const float Gain = 0.28f * SmoothForest * (1.f - Own.DuckForest);
			ApplyDirectionalPan(L * Gain, R * Gain, SmoothForestPan, 0.65f, PanL, PanR);
			WavAmbL += PanL;
			WavAmbR += PanR;
		}

		// Open moor / alpine grass wind (voice-free, bird-free)
		if (BedMoor.Loaded() && SmoothMoor > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedMoor.Sample(1.0, L, R);
			const float Gain = 0.22f * SmoothMoor * (1.f - Bridge::MoorDuck * Deckness) * (1.f - Own.DuckMoor);
			WavAmbL += L * Gain;
			WavAmbR += R * Gain;
		}

		// Gusty wind over open water.
		const float DeckGust = Gusts.Step(InvSampleRate);
		if (BedBridge.Loaded() && Deckness > 0.f)
		{
			float L = 0.f, R = 0.f;
			BedBridge.Sample(1.0, L, R);
			const float Gain = Bridge::WindGain * DeckGust * Deckness * SmoothBridgePlace;
			WavAmbL += L * Gain;
			WavAmbR += R * Gain;
		}

		// Desert breeze
		if (BedDesert.Loaded() && SmoothDesert > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedDesert.Sample(1.0, L, R);
			WavAmbL += L * 0.22f * SmoothDesert;
			WavAmbR += R * 0.22f * SmoothDesert;
		}

		// Rain on leaves
		if (BedRain.Loaded() && SmoothRain > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedRain.Sample(1.0, L, R);
			WavAmbL += L * 0.34f * SmoothRain;
			WavAmbR += R * 0.34f * SmoothRain;
		}

		// Spatialized bird and livestock voices (live distance attenuation + stereo pan + air absorption
		// + smooth 0.22 s cosine fade-in/out envelope so calls never start or cut off abruptly).
		float BirdsL = 0.f, BirdsR = 0.f;
		constexpr double BirdFadeSamples = 0.22 * static_cast<double>(SampleRate);
		for (int32 V = 0; V < MaxVoices; ++V)
		{
			FActiveVoice* Voice = &Voices[V];
			if (!Voice->Active())
			{
				continue;
			}
			const double ClipLen = static_cast<double>(Voice->Clip->Samples.Num());
			const double EdgeDist = FMath::Min(Voice->Pos, ClipLen - 1.0 - Voice->Pos);
			const float Env = EdgeDist < BirdFadeSamples
			                      ? (0.5f - 0.5f * FMath::Cos(PI * FMath::Clamp(static_cast<float>(EdgeDist / BirdFadeSamples), 0.f, 1.f)))
			                      : 1.f;
			const float Raw = Voice->Clip->SampleAt(Voice->Pos) * Env;
			Voice->Pos += Voice->Rate;
			Voice->LpState += Voice->LpAlpha * (Raw - Voice->LpState);
			Voice->Mix(Voice->LpState, BirdsL, BirdsR);
			if (!Voice->Active() || (!Voice->Target.Gain && Voice->GainL + Voice->GainR < 0.00001f))
			{
				Voice->Log(TEXT("release call"), Cur.Life.Listener);
				Scheduler.Finish(V);
				*Voice = {};
			}
		}

		WavAmbL += BirdsL;
		WavAmbR += BirdsR;
		for (auto& Roll : Rolls)
			MixLoop(Roll, WavAmbL, WavAmbR);
		MixLoop(Lap, WavAmbL, WavAmbR);
		Falls.Mix(WavAmbL, WavAmbR);
		WavAmbL += Own.Outside.L;
		WavAmbR += Own.Outside.R;

		// When real WAV beds are loaded, dial back procedural synth beds so real recordings lead.
		const float SynthTireScale = TireAsphalt.Loaded() ? 0.35f : 1.f;
		const float SynthGravelScale = TireGravel.Loaded() ? 0.25f + 0.75f * SmoothSand : 1.f;
		const float SynthRainScale = BedRain.Loaded() ? 0.25f : 1.f;
		const float SynthChainScale = LoopPedal.Loaded() ? 0.35f : 1.f;

		// Music: the looping menu track and at most one cue, both under Master and Music volume.
		MenuMusicLevel += (TargetMenu - MenuMusicLevel) * MenuSlew;
		float MusicL = 0.f, MusicR = 0.f;
		if (Cur.bMusicAllowed)
		{
			if (MenuMusic.Loaded() && (Cur.bMenuMusic || MenuMusicLevel > 0.0001f))
			{
				float L = 0.f, R = 0.f;
				MenuMusic.Sample(1.0, L, R);
				MusicL += L * MenuMusicLevel;
				MusicR += R * MenuMusicLevel;
			}
			if (ActiveCue)
			{
				if (CuePos < static_cast<double>(ActiveCue->Frames - 1))
				{
					float L = 0.f, R = 0.f;
					ActiveCue->SampleAt(CuePos, L, R);
					CuePos += 1.0;
					MusicL += L;
					MusicR += R;
				}
				else
				{
					ActiveCue = nullptr;
				}
			}
			if (Shot(ShotTick, TickPos, ClipL, ClipR))
			{
				MusicL += ClipL * Sounds::CountdownGain;
				MusicR += ClipR * Sounds::CountdownGain;
			}
			if (Shot(ShotLap, LapPos, ClipL, ClipR))
			{
				MusicL += ClipL * Sounds::LapGain;
				MusicR += ClipR * Sounds::LapGain;
			}
		}

		// Master stereo mix with per-category volume gains and gentle soft-clip saturation
		const float Master = FMath::Clamp(Cur.MasterGain, 0.f, 1.5f);
		// The bike's slider at 100% is 0.8 of the old level: it sat a little loud over the
		// world (the 1 Dec QA notes), and a trim here reaches saved profiles too.
		constexpr float BikeTrim = 0.8f;
		const float BikeMix = BikeTrim * FMath::Clamp(Cur.BikeGain, 0.f, 1.5f);
		const float AmbMix = FMath::Clamp(Cur.AmbienceGain, 0.f, 1.5f);
		const float MusicMix = FMath::Clamp(Cur.MusicGain, 0.f, 1.5f);
		const bool bEchoing = SmoothCave > 0.0001f;
		SmoothCave += ((Cur.bInCave ? TargetActive : 0.f) - SmoothCave) * Slew;
		float CaveL = 0.f, CaveR = 0.f;
		if (SmoothCave > 0.0001f)
		{
			const float Drive = TireLp * TireGain * SynthTireScale + GravelSample * SynthGravelScale +
			                    FreehubSample + ChainSample * SynthChainScale + 0.5f * (WavTireL + WavTireR + BikeL + BikeR);
			Cave.Step(BikeMix * Drive, AmbMix, CaveL, CaveR,
			          AmbMix * Veloverse::InnerAudio::DripEcho * (Own.Cave.L + Own.Cave.R));
		}
		else if (bEchoing)
		{
			Cave = {};
		}
		const float Outside = AmbMix * (1.f - SmoothCave);
		const float MixL = Master * (BikeMix * (WindBpL * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireL +
		                                        SpraySample + FreehubSample + ChainSample * SynthChainScale + BikeL) +
		                             SmoothCave * (CaveL + AmbMix * Own.Cave.L) + Outside * (SurfL + BirdL + RainL * SynthRainScale + WavAmbL) +
		                             MusicMix * MusicL);
		const float MixR = Master * (BikeMix * (WindBpR * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireR +
		                                        SpraySample + FreehubSample + ChainSample * SynthChainScale + BikeR) +
		                             SmoothCave * (CaveR + AmbMix * Own.Cave.R) + Outside * (SurfR + BirdR + RainR * SynthRainScale + WavAmbR) +
		                             MusicMix * MusicR);
		{
			const float WindL = Master * BikeMix * WindBpL * WindGain;
			const float WindR = Master * BikeMix * WindBpR * WindGain;
			const float BikeOnlyL = Master * BikeMix * (TireLp * TireGain * SynthTireScale + GravelSample * SynthGravelScale +
			                                            WavTireL + SpraySample + FreehubSample +
			                                            ChainSample * SynthChainScale + BikeL);
			const float BikeOnlyR = Master * BikeMix * (TireLp * TireGain * SynthTireScale + GravelSample * SynthGravelScale +
			                                            WavTireR + SpraySample + FreehubSample +
			                                            ChainSample * SynthChainScale + BikeR);
			const float BirdGain = Master * AmbMix;
			WindSq += 0.5 * (WindL * WindL + WindR * WindR);
			BikeSq += 0.5 * (BikeOnlyL * BikeOnlyL + BikeOnlyR * BikeOnlyR);
			BirdSq += 0.5 * BirdGain * BirdGain * (BirdsL * BirdsL + BirdsR * BirdsR);
			++SqFrames;
		}
		const float OutL = FMath::Tanh(MixL * 1.15f);
		const float OutR = FMath::Tanh(MixR * 1.15f);

		OutPcm[i * 2 + 0] = static_cast<int16>(FMath::Clamp(OutL, -1.f, 1.f) * 32000.f);
		OutPcm[i * 2 + 1] = static_cast<int16>(FMath::Clamp(OutR, -1.f, 1.f) * 32000.f);
	}
}
