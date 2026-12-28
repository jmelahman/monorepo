#include "RideAudio.h"
#include "RideBirds.h"
#include "RideSurf.h"

#include "Components/AudioComponent.h"
#include "Misc/CommandLine.h"
#include "Misc/FileHelper.h"
#include "Misc/Parse.h"
#include "Misc/Paths.h"
#include "Sound/SoundWaveProcedural.h"

namespace
{
constexpr int32 SampleRate = 44100;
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

	const bool bHasField = LoadSoundField(Dir / TEXT("sound_field.bin"), SoundField);
	UE_LOG(LogTemp, Display,
	       TEXT("RIDE audio: loaded %d/8 beds, %d/8 spatial bird one-shots, menu_music=%s, cues=%d/3, "
	            "sound_field=%s (%dx%d) from %s"),
	       LoadedCount, OneShotCount, bMenuMusic ? TEXT("yes") : TEXT("no"), CueCount,
	       bHasField ? TEXT("yes") : TEXT("no"), SoundField.Width, SoundField.Height, *Dir);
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

void URideAudio::TrySpawnSpatialBirds(float ChunkSec, float ForestProx, const FVector2D& ForestDir,
                                      float OceanProx, const FVector2D& OceanDir)
{
	if (!Cur.bActive)
	{
		return;
	}

	auto FindFreeVoice = [&]() -> FActiveVoice*
	{
		for (int32 V = 0; V < MaxVoices; ++V)
		{
			if (!Voices[V].Active())
			{
				return &Voices[V];
			}
		}
		return nullptr;
	};

	// 1. Woodland birds: only when actually near trees, below alpine treeline, and not raining.
	namespace Birds = Veloverse::Birds;
	float OceanM = MaxOceanDistM;
	if (SoundField.Loaded())
	{
		FVector2D Unused, Unused2;
		float UnusedForest = 0.f;
		SoundField.Sample(Cur.ListenerPos, OceanM, Unused, UnusedForest, Unused2);
	}
	const float WoodsHere = Cur.bHarbour ? Birds::Woods(ForestProx, OceanM) : 0.f;
	const float BirdLevel = Birds::Level(Cur.bHarbour, Cur.BirdLevel, Cur.WoodsBirdLevel, WoodsHere);
	if (BirdWood[0].Loaded() && ForestProx > 0.25f && Cur.Rain < 0.01f && SmoothRain < 0.05f &&
	    Cur.AltitudeM < 240.f && BirdLevel > 0.05f)
	{
		const bool bInWoods = Cur.bForest || WoodsHere > 0.5f;
		const Birds::FCalls& Calls = bInWoods ? Birds::Forest : Birds::Sparse;
		auto Rand01 = [this] { return 0.5f + 0.5f * NextRand(); };
		// A long wait drawn out in the open doesn't follow the rider into the woods.
		NextWoodBirdSec = FMath::Min(NextWoodBirdSec, Birds::Gap(Calls, BirdLevel, 1.f)) - ChunkSec;
		if (NextWoodBirdSec <= 0.f)
		{
			NextWoodBirdSec = Birds::Gap(Calls, BirdLevel, Rand01());

			if (FActiveVoice* Voice = FindFreeVoice())
			{
				int32 Count = 0;
				while (Count < WoodCalls && BirdWood[Count].Loaded())
				{
					++Count;
				}
				NextRand();
				const int32 Pick = Birds::Pick(Count, LastWoodPick, Rng >> 8);
				LastWoodPick = Pick;
				// Spawn biased toward the actual tree direction.
				FVector2D Dir2D;
				if (ForestDir.SizeSquared() > 0.04f)
				{
					const float BaseAng = FMath::Atan2(ForestDir.Y, ForestDir.X);
					const float Ang = BaseAng + NextRand() * 0.95f; // +-54 deg around tree direction
					Dir2D = FVector2D(FMath::Cos(Ang), FMath::Sin(Ang));
				}
				else
				{
					// Surrounded by trees: spawn anywhere around the rider (slightly biased ahead so it passes by).
					const float FwdAng = FMath::Atan2(Cur.ListenerForward.Y, Cur.ListenerForward.X);
					const float Ang = FwdAng + NextRand() * 2.1f;
					Dir2D = FVector2D(FMath::Cos(Ang), FMath::Sin(Ang));
				}
				const float DistM = FMath::Lerp(Calls.NearM, Calls.FarM, Rand01());
				const float HeightM = FMath::Lerp(Calls.LowM, Calls.HighM, Rand01());
				Voice->Clip = &BirdWood[Pick];
				Voice->Pos = 0.0;
				Voice->Rate = 0.92 + 0.18 * static_cast<double>(Rand01());
				Voice->BaseGain = Calls.Gain * FMath::Clamp(ForestProx * 1.15f, bInWoods ? 0.7f : 0.3f, 1.f);
				// About a second's ride ahead, so the call is not behind the rider at once.
				const FVector Ahead = Cur.ListenerForward * (SmoothSpeed * 100.f);
				Voice->WorldPos = Cur.ListenerPos + Ahead +
				                  FVector(Dir2D.X * DistM * 100.f, Dir2D.Y * DistM * 100.f, HeightM * 100.f);
				Voice->LpState = 0.f;
				if (FParse::Param(FCommandLine::Get(), TEXT("RideSurfLog")))
				{
					UE_LOG(LogTemp, Display,
					       TEXT("RIDE bird t=%.0f m=%.0f call=%d level=%.2f woods=%d dist=%.0f gain=%.3f"), TimeSec,
					       Cur.RideMetres, Pick + 1, BirdLevel, bInWoods ? 1 : 0, DistM, Voice->BaseGain);
				}
			}
		}
	}

	// 2. Coastal seagulls: strictly coastal/harbor at low elevation during daylight, rare & distant.
	if (BirdGull[0].Loaded() && Cur.bCoastal && !Cur.bMoor && OceanProx > 0.35f && Cur.AltitudeM < 60.f &&
	    Cur.BirdLevel > 0.05f && SmoothRain < 0.30f)
	{
		NextGullSec -= ChunkSec;
		if (NextGullSec <= 0.f)
		{
			NextGullSec = 34.0f + 34.0f * (0.5f + 0.5f * NextRand());
			if (FActiveVoice* Voice = FindFreeVoice())
			{
				int32 Pick = static_cast<int32>(Rng & 1u);
				if (!BirdGull[Pick].Loaded())
				{
					Pick = 0;
				}
				const float BaseAng = (OceanDir.SizeSquared() > 0.04f)
				                          ? FMath::Atan2(OceanDir.Y, OceanDir.X)
				                          : FMath::Atan2(Cur.ListenerRight.Y, Cur.ListenerRight.X);
				const float Ang = BaseAng + NextRand() * 0.75f; // +-43 deg over the water
				const float DistM = 50.f + 45.f * (0.5f + 0.5f * NextRand());
				const float HeightM = 16.f + 22.f * (0.5f + 0.5f * NextRand());
				Voice->Clip = &BirdGull[Pick];
				Voice->Pos = 0.0;
				Voice->Rate = 0.93 + 0.14 * static_cast<double>(0.5f + 0.5f * NextRand());
				Voice->BaseGain = 0.07f * FMath::Clamp(OceanProx, 0.35f, 1.f) * (1.f - SmoothRain * 2.5f);
				Voice->WorldPos = Cur.ListenerPos + FVector(FMath::Cos(Ang) * DistM * 100.f,
				                                            FMath::Sin(Ang) * DistM * 100.f, HeightM * 100.f);
				Voice->LpState = 0.f;
			}
		}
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

void URideAudio::Update(float Dt, const FRideAudioState& State)
{
	bool bOverWater = false;
	if (SoundField.Loaded())
	{
		float DistM = 0.f, Forest = 0.f;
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
		Cur = State;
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

	const float ChunkSec = static_cast<float>(NumFrames) * InvSampleRate;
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

	TrySpawnSpatialBirds(ChunkSec, ForestProx, ForestDir, OceanProx, OceanDir);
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

	// Precompute per-chunk 3D spatial parameters for any active bird/gull one-shot voices.
	struct FVoiceMix
	{
		FActiveVoice* Voice = nullptr;
		float GainL = 0.f;
		float GainR = 0.f;
		float LpAlpha = 1.f;
	};
	FVoiceMix ActiveMix[MaxVoices];
	int32 NumActiveVoices = 0;
	for (int32 V = 0; V < MaxVoices; ++V)
	{
		if (!Voices[V].Active())
		{
			continue;
		}
		const FVector DeltaM = (Voices[V].WorldPos - Cur.ListenerPos) * 0.01f;
		const float DistM = FMath::Max(DeltaM.Size(), 2.f);
		const FVector Dir = DeltaM / DistM;
		const float Pan = FMath::Clamp(static_cast<float>(FVector::DotProduct(Dir, Cur.ListenerRight)), -1.f, 1.f);
		const float FwdDot = FMath::Clamp(static_cast<float>(FVector::DotProduct(Dir, Cur.ListenerForward)), -1.f, 1.f);
		// Inverse-square-style proximity rolloff (audibly fades as you ride past).
		const float Atten = 1.f / (1.f + (DistM / 28.f) * (DistM / 28.f));
		const float Angle = (0.5f + 0.5f * Pan * 0.92f) * (PI * 0.5f);
		const float G = Voices[V].BaseGain * Atten;
		// Distance & behind-head high-frequency air absorption.
		const float CutoffHz = FMath::Clamp(7500.f - DistM * 55.f - FMath::Max(-FwdDot, 0.f) * 1800.f, 1400.f, 8000.f);
		const float Alpha = FMath::Clamp(TwoPi * CutoffHz * InvSampleRate, 0.08f, 0.95f);

		FVoiceMix& M = ActiveMix[NumActiveVoices++];
		M.Voice = &Voices[V];
		M.GainL = G * FMath::Cos(Angle) * 1.41421356f;
		M.GainR = G * FMath::Sin(Angle) * 1.41421356f;
		M.LpAlpha = Alpha;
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
	const float TargetBirds = (!BirdWood[0].Loaded() && Cur.bActive && ForestProx > 0.25f && TargetRain < 0.25f)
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
		const float TireGain = 0.14f * FMath::Clamp(SmoothSpeed / 8.f, 0.f, 1.2f) * SmoothWind;

		float GravelSample = 0.f;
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
			GravelSample = DirtMix * 0.20f * SmoothOffRoad * FMath::Clamp(SmoothSpeed / 7.f, 0.f, 1.2f);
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
				const float G = 0.24f * SpdGain * (1.f - SmoothOffRoad);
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

		// Water (Harbour calm waves OR open-coast ocean surf) -> directional pan + distance air-absorption lowpass
		float WaterL = 0.f, WaterR = 0.f;
		if (BedHarbour.Loaded() && SmoothHarbour > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedHarbour.Sample(1.0, L, R);
			WaterL += L * 0.28f * SmoothHarbour;
			WaterR += R * 0.28f * SmoothHarbour;
		}
		if (BedCoast.Loaded() && SmoothSurf > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedCoast.Sample(1.0, L, R);
			WaterL += L * 0.32f * SmoothSurf;
			WaterR += R * 0.32f * SmoothSurf;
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
			ApplyDirectionalPan(L * 0.28f * SmoothForest, R * 0.28f * SmoothForest,
			                    SmoothForestPan, 0.65f, PanL, PanR);
			WavAmbL += PanL;
			WavAmbR += PanR;
		}

		// Open moor / alpine grass wind (voice-free, bird-free)
		if (BedMoor.Loaded() && SmoothMoor > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedMoor.Sample(1.0, L, R);
			const float Gain = 0.22f * SmoothMoor * (1.f - Bridge::MoorDuck * Deckness);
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

		// 3D spatialized bird & gull one-shot voices (live distance attenuation + stereo pan + air absorption
		// + smooth 0.22 s cosine fade-in/out envelope so calls never start or cut off abruptly).
		float BirdsL = 0.f, BirdsR = 0.f;
		constexpr double BirdFadeSamples = 0.22 * static_cast<double>(SampleRate);
		for (int32 V = 0; V < NumActiveVoices; ++V)
		{
			FActiveVoice* Voice = ActiveMix[V].Voice;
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
			Voice->LpState += ActiveMix[V].LpAlpha * (Raw - Voice->LpState);
			BirdsL += Voice->LpState * ActiveMix[V].GainL;
			BirdsR += Voice->LpState * ActiveMix[V].GainR;
			if (!Voice->Active())
			{
				Voice->Clip = nullptr;
			}
		}

		WavAmbL += BirdsL;
		WavAmbR += BirdsR;

		// When real WAV beds are loaded, dial back procedural synth beds so real recordings lead.
		const float SynthTireScale = TireAsphalt.Loaded() ? 0.35f : 1.f;
		const float SynthGravelScale = TireGravel.Loaded() ? 0.25f : 1.f;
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
		const float MixL = Master * (BikeMix * (WindBpL * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireL +
		                                        SpraySample + FreehubSample + ChainSample * SynthChainScale + BikeL) +
		                             AmbMix * (SurfL + BirdL + RainL * SynthRainScale + WavAmbL) +
		                             MusicMix * MusicL);
		const float MixR = Master * (BikeMix * (WindBpR * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireR +
		                                        SpraySample + FreehubSample + ChainSample * SynthChainScale + BikeR) +
		                             AmbMix * (SurfR + BirdR + RainR * SynthRainScale + WavAmbR) +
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
