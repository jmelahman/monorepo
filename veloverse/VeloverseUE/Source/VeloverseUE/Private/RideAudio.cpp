#include "RideAudio.h"

#include "Components/AudioComponent.h"
#include "Misc/FileHelper.h"
#include "Misc/Paths.h"
#include "Sound/SoundWaveProcedural.h"

namespace
{
constexpr int32 SampleRate = 44100;
constexpr int32 NumChannels = 2;
constexpr float InvSampleRate = 1.f / static_cast<float>(SampleRate);
constexpr float TwoPi = 6.28318530718f;
}

void URideAudio::Start(AActor* Owner)
{
	if (!Owner || Component)
	{
		return;
	}
	Wave = NewObject<USoundWaveProcedural>(this);
	Wave->SetSampleRate(SampleRate);
	Wave->NumChannels = NumChannels;
	Wave->Duration = INDEFINITELY_LOOPING_DURATION;
	Wave->SoundGroup = SOUNDGROUP_Default;
	Wave->bLooping = false;

	Component = NewObject<UAudioComponent>(Owner);
	Component->bAutoActivate = false;
	Component->bAllowSpatialization = false;
	Component->bIsUISound = true;
	Component->SetSound(Wave);
	Component->RegisterComponent();
	Component->Play();
	LoadLoops();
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
	UE_LOG(LogTemp, Display, TEXT("RIDE audio: loaded %d/8 Freesound loops from %s"), LoadedCount, *Dir);
}

void URideAudio::Stop()
{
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

void URideAudio::Update(float Dt, const FRideAudioState& State)
{
	Cur = State;
	if (!Wave || !Component)
	{
		return;
	}
	if (!Component->IsPlaying())
	{
		Component->Play();
	}

	// Keep ~100 ms buffered ahead of the audio thread so frame hitches never cause clicks.
	const int32 BytesPerFrame = NumChannels * static_cast<int32>(sizeof(int16));
	const int32 TargetBytes = (SampleRate / 10) * BytesPerFrame; // 100 ms
	const int32 Queued = Wave->GetAvailableAudioByteCount();
	if (Queued >= TargetBytes)
	{
		return;
	}

	const int32 NeedFrames = FMath::Clamp((TargetBytes - Queued) / BytesPerFrame, 256, SampleRate / 8);
	SynthesizeChunk(NeedFrames, ScratchPcm);
	Wave->QueueAudio(reinterpret_cast<const uint8*>(ScratchPcm.GetData()),
	                 ScratchPcm.Num() * static_cast<int32>(sizeof(int16)));
}

void URideAudio::SynthesizeChunk(int32 NumFrames, TArray<int16>& OutPcm)
{
	OutPcm.SetNumUninitialized(NumFrames * NumChannels);

	const float TargetActive = Cur.bActive ? 1.f : 0.f;
	const float TargetSpeed = Cur.bActive ? FMath::Clamp(Cur.Speed, 0.f, 25.f) : 0.f;
	const bool bCoasting = Cur.bActive && TargetSpeed > 2.0f && Cur.Cadence < 10.f;
	const bool bPedaling = Cur.bActive && Cur.Cadence >= 10.f && TargetSpeed > 0.3f;
	const float TargetCoast = bCoasting ? 1.f : 0.f;
	const float TargetPedal = bPedaling ? FMath::Clamp(Cur.Watts / 220.f, 0.25f, 1.4f) : 0.f;
	const float TargetSurf = (Cur.bActive && Cur.bCoastal)
	                             ? FMath::Clamp(1.f - Cur.AltitudeM / 55.f, 0.15f, 1.f)
	                             : 0.f;
	const float TargetRain = Cur.bActive ? FMath::Clamp(Cur.Rain, 0.f, 1.f) : 0.f;
	const float TargetWet = Cur.bActive ? FMath::Clamp(Cur.Wet, 0.f, 1.f) : 0.f;
	const float TargetBirds = (Cur.bActive && Cur.bParkOrForest && TargetRain < 0.25f)
	                              ? FMath::Clamp(1.f - (TargetSpeed - 6.f) / 10.f, 0.15f, 1.f) * (1.f - TargetRain * 3.f)
	                              : 0.f;
	const float TargetOffRoad = Cur.bOffRoad ? 1.f : 0.f;
	const float TargetHarbour = (Cur.bActive && Cur.bHarbour) ? 1.f : 0.f;
	const float TargetForest = (Cur.bActive && Cur.bForest) ? 1.f : 0.f;
	const float TargetMoor = (Cur.bActive && Cur.bMoor) ? 1.f : 0.f;
	const float TargetDesert = (Cur.bActive && Cur.bDesert) ? 1.f : 0.f;

	const float Slew = 1.f - FMath::Exp(-6.f * InvSampleRate);
	const float SlowSlew = 1.f - FMath::Exp(-1.5f * InvSampleRate);

	for (int32 i = 0; i < NumFrames; ++i)
	{
		TimeSec += InvSampleRate;
		SmoothSpeed += (TargetSpeed - SmoothSpeed) * Slew;
		SmoothCoast += (TargetCoast - SmoothCoast) * Slew;
		SmoothPedal += (TargetPedal - SmoothPedal) * Slew;
		SmoothSurf += (TargetSurf - SmoothSurf) * SlowSlew;
		SmoothBirds += (TargetBirds - SmoothBirds) * SlowSlew;
		SmoothOffRoad += (TargetOffRoad - SmoothOffRoad) * SlowSlew;
		SmoothRain += (TargetRain - SmoothRain) * SlowSlew;
		SmoothWet += (TargetWet - SmoothWet) * SlowSlew;
		SmoothWind += (TargetActive - SmoothWind) * SlowSlew;
		SmoothHarbour += (TargetHarbour - SmoothHarbour) * SlowSlew;
		SmoothForest += (TargetForest - SmoothForest) * SlowSlew;
		SmoothMoor += (TargetMoor - SmoothMoor) * SlowSlew;
		SmoothDesert += (TargetDesert - SmoothDesert) * SlowSlew;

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
			// Warm earthy packed-dirt rolling rumble (~250 Hz low-passed pink noise) + sparse
			// organic pebble crunches (~14-28/s) instead of harsh high-rate white-noise static.
			GravelBed = 0.962f * GravelBed + 0.038f * TireIn;
			if (NextRand() > (0.99968f - 0.00032f * FMath::Min(SpeedNorm, 1.2f)))
			{
				GravelEnv = FMath::Max(GravelEnv, 0.45f + 0.55f * FMath::Abs(NextRand()));
			}
			GravelBp = 0.91f * GravelBp + 0.09f * (PL * GravelEnv);
			GravelEnv *= 0.986f; // ~3.2 ms muffled pebble thud
			const float CadMod = 0.86f + 0.14f * FMath::Sin(static_cast<float>(TimeSec * 4.5));
			const float DirtMix = (GravelBed * 0.55f + GravelBp * 0.75f) * CadMod;
			GravelSample = DirtMix * 0.20f * SmoothOffRoad * FMath::Clamp(SmoothSpeed / 7.f, 0.f, 1.2f);
		}

		// 3. Road Freehub Ratchet (crisp damped clicks per wheel rev when genuinely coasting)
		float FreehubSample = 0.f;
		if (SmoothCoast > 0.005f)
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
			FreehubEnv *= 0.955f; // ~0.9 ms crisp metallic pawl tick (no continuous sine whine)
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

		// 5. Coastal Ocean Surf Ambience (slow rolling stereo wave swells)
		float SurfL = 0.f, SurfR = 0.f;
		if (SmoothSurf > 0.005f)
		{
			const float SwellL = 0.5f + 0.5f * FMath::Sin(static_cast<float>(TimeSec * 0.78));
			const float SwellR = 0.5f + 0.5f * FMath::Sin(static_cast<float>(TimeSec * 0.61 + 1.4));
			const float WaveL = SwellL * SwellL;
			const float WaveR = SwellR * SwellR;
			SurfLpL += 0.035f * (PL - SurfLpL);
			SurfLpR += 0.035f * (PR - SurfLpR);
			FoamBpL += 0.16f * ((PL - SurfLpL) - FoamBpL);
			FoamBpR += 0.16f * ((PR - SurfLpR) - FoamBpR);
			SurfL = (SurfLpL * (0.28f + 0.45f * WaveL) + FoamBpL * 0.16f * WaveL * WaveL) * 0.34f * SmoothSurf;
			SurfR = (SurfLpR * (0.28f + 0.45f * WaveR) + FoamBpR * 0.16f * WaveR * WaveR) * 0.34f * SmoothSurf;
		}

		// 6. Lincoln Park & Greenwood Birdsong (occasional soft melodic chirps)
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
					BirdPan = 0.18f + 0.64f * (0.5f + 0.5f * NextRand());
					BirdDur = 0.11f + 0.06f * (0.5f + 0.5f * NextRand());
					BirdTime = 0.f;
					NextBirdSec = 3.6f + 4.8f * (0.5f + 0.5f * NextRand());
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
					const float Sig = FMath::Sin(static_cast<float>(BirdPhase)) * Env * 0.032f * SmoothBirds;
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
			const float RainF = 0.24f; // ~1.7 kHz soft rainfall hiss band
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

		// Real Freesound stereo ambience & tyre layers (blended smoothly when loaded).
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

		float WavAmbL = 0.f, WavAmbR = 0.f;
		if (BedHarbour.Loaded() && SmoothHarbour > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedHarbour.Sample(1.0, L, R);
			WavAmbL += L * 0.32f * SmoothHarbour;
			WavAmbR += R * 0.32f * SmoothHarbour;
		}
		if (BedCoast.Loaded() && SmoothSurf > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedCoast.Sample(1.0, L, R);
			const float G = 0.30f * SmoothSurf * (1.f - 0.55f * SmoothHarbour);
			WavAmbL += L * G;
			WavAmbR += R * G;
		}
		if (BedForest.Loaded() && SmoothForest > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedForest.Sample(1.0, L, R);
			WavAmbL += L * 0.36f * SmoothForest;
			WavAmbR += R * 0.36f * SmoothForest;
		}
		if (BedMoor.Loaded() && SmoothMoor > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedMoor.Sample(1.0, L, R);
			WavAmbL += L * 0.34f * SmoothMoor;
			WavAmbR += R * 0.34f * SmoothMoor;
		}
		if (BedDesert.Loaded() && SmoothDesert > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedDesert.Sample(1.0, L, R);
			WavAmbL += L * 0.30f * SmoothDesert;
			WavAmbR += R * 0.30f * SmoothDesert;
		}
		if (BedRain.Loaded() && SmoothRain > 0.005f)
		{
			float L = 0.f, R = 0.f;
			BedRain.Sample(1.0, L, R);
			WavAmbL += L * 0.36f * SmoothRain;
			WavAmbR += R * 0.36f * SmoothRain;
		}

		// When real WAV beds are loaded, dial back the procedural synth beds so real recordings lead.
		const float SynthTireScale = TireAsphalt.Loaded() ? 0.35f : 1.f;
		const float SynthGravelScale = TireGravel.Loaded() ? 0.25f : 1.f;
		const float SynthSurfScale = BedCoast.Loaded() ? 0.20f : 1.f;
		const float SynthBirdScale = BedForest.Loaded() ? 0.25f : 1.f;
		const float SynthRainScale = BedRain.Loaded() ? 0.25f : 1.f;

		// Master stereo mix with per-category volume gains and gentle soft-clip saturation
		const float Master = FMath::Clamp(Cur.MasterGain, 0.f, 1.5f);
		const float BikeMix = FMath::Clamp(Cur.BikeGain, 0.f, 1.5f);
		const float AmbMix = FMath::Clamp(Cur.AmbienceGain, 0.f, 1.5f);
		const float MixL = Master * (BikeMix * (WindBpL * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireL +
		                                        SpraySample + FreehubSample + ChainSample) +
		                             AmbMix * (SurfL * SynthSurfScale + BirdL * SynthBirdScale +
		                                       RainL * SynthRainScale + WavAmbL));
		const float MixR = Master * (BikeMix * (WindBpR * WindGain + TireLp * TireGain * SynthTireScale +
		                                        GravelSample * SynthGravelScale + WavTireR +
		                                        SpraySample + FreehubSample + ChainSample) +
		                             AmbMix * (SurfR * SynthSurfScale + BirdR * SynthBirdScale +
		                                       RainR * SynthRainScale + WavAmbR));
		const float OutL = FMath::Tanh(MixL * 1.15f);
		const float OutR = FMath::Tanh(MixR * 1.15f);

		OutPcm[i * 2 + 0] = static_cast<int16>(FMath::Clamp(OutL, -1.f, 1.f) * 32000.f);
		OutPcm[i * 2 + 1] = static_cast<int16>(FMath::Clamp(OutR, -1.f, 1.f) * 32000.f);
	}
}
