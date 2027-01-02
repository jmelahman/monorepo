// Inner Sound's recorded beds, placed sounds and rare calls (docs/audio/world-sounds.md), engine-free:
// where each one sounds and how loud, and the mix itself, at RideAudio's stereo rate. The game
// loads the recordings on Inner Sound only; tests/inner_sound_audio_test.cpp and
// scripts/inner_sound_render.cpp run the same code.
#pragma once

#include "InnerSoundPlaces.h"
#include "MapDef.h"
#include "WorldLifeAudio.h"

#include <algorithm>
#include <array>
#include <cmath>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <optional>
#include <string_view>
#include <vector>

namespace Veloverse::InnerAudio
{
using WorldLifeAudio::Falloff;
using WorldLifeAudio::FListener;
using WorldLifeAudio::FVec3;
using WorldLifeAudio::PanAt;

inline constexpr int Rate = 44100;

// Same order as Maps::Detail::InnerSoundRegions.
enum ERegion { NoRegion = -1, Lakefront, Cay, DuneWell, OliveSteps, JadeGorge, WestShelf, Basalt, Crown };

inline int RegionOf(std::string_view StretchName)
{
	const auto& Regions = Maps::Detail::InnerSoundRegions;
	for (std::size_t I = 0; I < Regions.size(); ++I)
	{
		if (Maps::ContainsIgnoreCase(StretchName, Regions[I].Match) ||
		    (Regions[I].Alias && Maps::ContainsIgnoreCase(StretchName, Regions[I].Alias)))
		{
			return static_cast<int>(I);
		}
	}
	return NoRegion;
}

enum ELoop
{
	// Region beds: slow crossfade.
	Waterfront, CityHum, PeopleSquare, PeopleStreet, CaySurf, CayPalms, InsectsA, InsectsB,
	JadeBirds, JadeFrogs, CrownWind, Crickets, EveningInsects,
	// Placed by distance: follow the rider quickly.
	FallsNear, FallsFar, Stream1, Stream2, River, Bubbling, Hiss, Rigging,
	// Heard in the cave only.
	CaveDrips,
	LoopCount
};
inline constexpr int FirstPlaced = FallsNear;

struct FLoopInfo
{
	const char* Name; // <name>.wav in Content/Audio
	float Gain;       // linear, at full level
};

// Gains start from docs/audio/world-sounds.md and are balanced with the bike, wind and tyres at
// 25 km/h: places within about 4 dB of each other and under the bike. The falls stand well above
// them, massive and clearly heard from the road.
inline constexpr std::array<FLoopInfo, LoopCount> Loops{{
    {"waterfront_quiet", 0.45f}, {"city_hum", 0.31f},           {"people_square", 0.37f},
    {"people_quiet_street", 0.37f}, {"cay_surf", 0.40f},        {"cay_palms", 0.33f},
    {"terraces_insects_a", 0.26f}, {"terraces_insects_b", 0.26f}, {"jade_birds_stream", 0.15f},
    {"jade_frogs", 0.15f},       {"crown_wind", 0.41f},         {"night_crickets", 0.20f},
    {"evening_insects", 0.18f},  {"waterfall_near", 1.20f},      {"waterfall_far", 1.45f},
    {"stream_1", 0.15f},         {"stream_2", 0.15f},           {"river", 0.47f},
    {"steam_bubbling", 0.15f},   {"steam_hiss", 0.15f},         {"rigging", 0.15f},
    {"cave_drips", 0.80f},
}};

enum ECall { Owl, Crack, Creak, CallCount };
inline constexpr int ClipsPerCall = 2;
inline constexpr std::array<const char*, CallCount * ClipsPerCall> CallNames{
    "night_owl_1", "night_owl_2", "glacier_crack_1", "glacier_crack_2", "rope_creak_1", "rope_creak_2"};

struct FCallInfo
{
	float Gain, MinGapSec, MaxGapSec;
};
inline constexpr std::array<FCallInfo, CallCount> Calls{{
    {0.15f, 20.f, 60.f}, // owl: as a woodland bird call
    {0.17f, 50.f, 140.f}, // glacier: rare
    {0.15f, 8.f, 22.f},   // rope at a mooring
}};

// A mono recording as 16-bit, half the memory of the mixer's float stereo loops.
struct FClip
{
	std::vector<std::int16_t> Samples;
	float Scale = 1.f / 32768.f; // restores the loudness a stereo downmix loses
	double Step = 1.0;           // source frames per output frame

	bool Loaded() const { return Samples.size() > 1; }
	std::size_t Bytes() const { return Samples.size() * sizeof(std::int16_t); }

	// Position in source frames, wrapping.
	float At(double Pos) const
	{
		const std::size_t N = Samples.size();
		const std::size_t I = static_cast<std::size_t>(Pos) % N;
		const float Frac = static_cast<float>(Pos - std::floor(Pos));
		const float A = Samples[I], B = Samples[(I + 1) % N];
		return (A + (B - A) * Frac) * Scale;
	}
};

// A 16-bit mono or stereo PCM WAV. Stereo is folded to mono.
inline bool ParseWav(const std::uint8_t* Data, std::size_t Size, FClip& Out)
{
	auto U16 = [&](std::size_t At) { return static_cast<std::uint32_t>(Data[At] | (Data[At + 1] << 8)); };
	auto U32 = [&](std::size_t At) { return U16(At) | (U16(At + 2) << 16); };
	if (!Data || Size < 44 || std::memcmp(Data, "RIFF", 4) != 0 || std::memcmp(Data + 8, "WAVE", 4) != 0)
	{
		return false;
	}
	std::uint32_t Channels = 0, SampleRate = 0, Bits = 0;
	std::size_t At = 12, DataAt = 0, DataBytes = 0;
	while (At + 8 <= Size)
	{
		const std::size_t Chunk = U32(At + 4);
		if (std::memcmp(Data + At, "fmt ", 4) == 0 && At + 24 <= Size)
		{
			Channels = U16(At + 10);
			SampleRate = U32(At + 12);
			Bits = U16(At + 22);
		}
		else if (std::memcmp(Data + At, "data", 4) == 0)
		{
			DataAt = At + 8;
			DataBytes = std::min(Chunk, Size - DataAt);
			break;
		}
		At += 8 + Chunk + (Chunk & 1);
	}
	if (!DataAt || Bits != 16 || (Channels != 1 && Channels != 2) || SampleRate == 0)
	{
		return false;
	}
	const std::size_t Frames = DataBytes / (2 * Channels);
	if (Frames < 2)
	{
		return false;
	}
	Out.Samples.resize(Frames);
	double Each = 0, Folded = 0;
	for (std::size_t I = 0; I < Frames; ++I)
	{
		int Sum = 0;
		for (std::uint32_t C = 0; C < Channels; ++C)
		{
			const int V = static_cast<std::int16_t>(U16(DataAt + (I * Channels + C) * 2));
			Sum += V;
			Each += static_cast<double>(V) * V / Channels;
		}
		const int Mono = Sum / static_cast<int>(Channels);
		Out.Samples[I] = static_cast<std::int16_t>(Mono);
		Folded += static_cast<double>(Mono) * Mono;
	}
	const double Restore = Folded > 0 ? std::min(std::sqrt(Each / Folded), 1.5) : 1.0;
	Out.Scale = static_cast<float>(Restore / 32768.0);
	Out.Step = static_cast<double>(SampleRate) / Rate;
	return true;
}

struct FClips
{
	std::array<FClip, LoopCount> Loop;
	std::array<FClip, CallCount * ClipsPerCall> Call;

	// Waterfall recordings replace the generated roar only as a pair.
	bool HasFalls() const { return Loop[FallsNear].Loaded() && Loop[FallsFar].Loaded(); }
	std::size_t Bytes() const
	{
		std::size_t Sum = 0;
		for (const FClip& C : Loop) Sum += C.Bytes();
		for (const FClip& C : Call) Sum += C.Bytes();
		return Sum;
	}
};

// What the game knows about the rider's surroundings, once a tick.
struct FScene
{
	bool bActive = false; // riding, not paused or in a menu
	int Region = NoRegion;
	FListener Ear;
	float Ocean = 0;   // 0..1 nearness to the sea, from the sound field
	float Trees = 0;   // 0..1 canopy nearness, from the sound field
	float SunHigh = 30; // sun elevation, degrees
	int DayPart = 0;    // 0 auto, 1 morning, 2 midday, 3 evening, 4 night
	std::optional<FVec3> FallsPool;
};

inline float Smooth(float Edge0, float Edge1, float X)
{
	const float T = std::clamp((X - Edge0) / (Edge1 - Edge0), 0.f, 1.f);
	return T * T * (3.f - 2.f * T);
}

inline float NightOf(int DayPart, float SunHigh)
{
	return DayPart == 4 ? 1.f : 1.f - Smooth(-5.f, 2.f, SunHigh);
}

inline float DuskOf(int DayPart, float SunHigh)
{
	if (DayPart == 4) return 0.f;
	if (DayPart == 3) return 1.f;
	if (DayPart != 0) return 0.f;
	return (1.f - Smooth(8.f, 14.f, SunHigh)) * (1.f - NightOf(DayPart, SunHigh));
}

struct FLayer
{
	float Level = 0; // 0..1 of the loop's gain
	float Pan = 0;   // -1 left, +1 right
	float Air = 1;   // one-pole coefficient of the air in between: 1 is clear
};

struct FCallAim
{
	float Level = 0; // 0 while the call has no place here
	float Pan = 0;
	float Air = 1;
};

struct FTargets
{
	std::array<FLayer, LoopCount> Loop{};
	std::array<FCallAim, CallCount> Call{};
	// How far each generic bed gives way to the recording made for this place.
	float DuckHarbour = 0, DuckCoast = 0, DuckMoor = 0, DuckForest = 0;
};

// Distance from the ear to the falls' curtain, which stands from the pool up to the lip.
inline double FallsDistance(const FVec3& Ear, const FVec3& Pool)
{
	const double Z = std::clamp(Ear.Z, Pool.Z, Pool.Z + Places::FallsHeightM);
	return (FVec3{Pool.X, Pool.Y, Z} - Ear).Length();
}

// Near and far recordings, equal power across the change.
inline std::array<float, 2> FallsLevels(double DistanceM)
{
	const float Away = Smooth(25.f, 80.f, static_cast<float>(DistanceM));
	const float Reach = static_cast<float>(Falloff(DistanceM, 80, 340));
	return {std::sqrt(1.f - Away), std::sqrt(Away) * Reach};
}

// Air takes the highs from a distant sound: clear up to NearM, falling to a low-pass of FarHz
// at FarM.
inline float AirAt(double DistanceM, double NearM, double FarM, float FarHz)
{
	const float Away = std::clamp(static_cast<float>((DistanceM - NearM) / (FarM - NearM)), 0.f, 1.f);
	if (Away == 0.f) return 1.f;
	const float Hz = 16000.f * std::pow(FarHz / 16000.f, Away);
	return 1.f - std::exp(-6.2831853f * Hz / Rate);
}

// How much of the cave's own recording is sent into its echo (CaveAudio.h).
inline constexpr float DripEcho = 0.5f;

inline FTargets Targets(const FScene& Scene, const FClips& Clips)
{
	FTargets Out;
	if (!Scene.bActive)
	{
		return Out;
	}
	const FVec3 Ear = Scene.Ear.PositionM;
	const float Night = NightOf(Scene.DayPart, Scene.SunHigh);
	const float Dusk = DuskOf(Scene.DayPart, Scene.SunHigh);
	const float Day = 1.f - Night;
	const int Region = Scene.Region;

	auto Set = [&](ELoop Loop, float Level, float Pan = 0.f, float Air = 1.f)
	{
		if (Clips.Loop[Loop].Loaded())
		{
			Out.Loop[Loop] = {std::clamp(Level, 0.f, 1.f), Pan, Air};
		}
	};
	auto Point = [&](ELoop Loop, const FVec3& At, double NearM, double FarM)
	{
		const FVec3 Delta = At - Ear;
		Set(Loop, static_cast<float>(Falloff(Delta.Length(), NearM, FarM)),
		    static_cast<float>(0.8 * PanAt(Scene.Ear, Delta)), AirAt(Delta.Length(), NearM, FarM, 3500));
	};

	if (Region == Lakefront)
	{
		const float Square = static_cast<float>(Falloff((Places::Square - Ear).Length(), 40, 260));
		const float Awake = 1.f - 0.7f * Night;
		Set(Waterfront, 0.25f + 0.75f * Scene.Ocean);
		Set(CityHum, 1.f);
		Set(PeopleSquare, Square * Awake,
		    static_cast<float>(0.5 * PanAt(Scene.Ear, Places::Square - Ear)));
		Set(PeopleStreet, (1.f - 0.6f * Square) * Awake);
		if (Clips.Loop[Waterfront].Loaded()) Out.DuckHarbour = 1.f;
	}
	else if (Region == Cay)
	{
		Set(CaySurf, Scene.Ocean);
		Set(CayPalms, 0.7f + 0.3f * Scene.Trees);
		if (Clips.Loop[CaySurf].Loaded()) Out.DuckCoast = 1.f;
	}
	else if (Region == OliveSteps)
	{
		// Two takes together, each turned down so the pair sits where one would.
		Set(InsectsA, 0.71f * Day);
		Set(InsectsB, 0.71f * Day);
	}
	else if (Region == JadeGorge)
	{
		Set(JadeBirds, Day);
		Set(JadeFrogs, 0.45f + 0.55f * std::max(Night, Dusk));
	}
	else if (Region == Crown)
	{
		Set(CrownWind, 1.f);
		if (Clips.Loop[CrownWind].Loaded()) Out.DuckMoor = 1.f;
	}
	// Under thick canopy the general forest bed alone would stand above every other place.
	if ((Region == JadeGorge && Clips.Loop[JadeBirds].Loaded()) ||
	    (Region == Basalt && Clips.Loop[Hiss].Loaded()))
	{
		Out.DuckForest = 0.35f;
	}

	// Open ground after dark: how much grass each region has.
	constexpr std::array<float, 8> Grass{0.35f, 0.8f, 1.f, 1.f, 0.6f, 1.f, 0.5f, 0.f};
	if (Region >= 0)
	{
		Set(Crickets, Grass[Region] * Night);
		Set(EveningInsects, Grass[Region] * Dusk);
	}

	if (Scene.FallsPool && Clips.HasFalls())
	{
		const FVec3 Delta = *Scene.FallsPool - Ear;
		const double Away = FallsDistance(Ear, *Scene.FallsPool);
		const auto Level = FallsLevels(Away);
		const float Air = AirAt(Away, 25, 340, 2000);
		// A wide curtain: never wholly to one side.
		const float Pan = static_cast<float>(0.6 * PanAt(Scene.Ear, Delta));
		Set(FallsNear, Level[0], Pan, Air);
		Set(FallsFar, Level[1], Pan, Air);
	}

	// The river and its headwater, from the nearest point of each reach.
	{
		constexpr std::array<ELoop, 3> Reach{Stream1, Stream2, River};
		constexpr std::array<double, 3> FarM{180, 180, 220};
		std::array<double, 3> Nearest{1e9, 1e9, 1e9};
		std::array<FVec3, 3> At{};
		for (std::size_t I = 0; I + 1 < Places::River.size(); ++I)
		{
			const auto& A = Places::River[I];
			const auto& B = Places::River[I + 1];
			if (A.Kind != B.Kind) continue;
			const FVec3 From{A.X, A.Y, A.Z}, Along = FVec3{B.X, B.Y, B.Z} - From, Rel = Ear - From;
			const double T = std::clamp(Rel.Dot(Along) / std::max(Along.Dot(Along), 1.0), 0.0, 1.0);
			const FVec3 On{From.X + Along.X * T, From.Y + Along.Y * T, From.Z + Along.Z * T};
			const double D = (On - Ear).Length();
			if (D < Nearest[A.Kind])
			{
				Nearest[A.Kind] = D;
				At[A.Kind] = On;
			}
		}
		for (int K = 0; K < 3; ++K)
		{
			Set(Reach[K], static_cast<float>(Falloff(Nearest[K], 12, FarM[K])),
			    static_cast<float>(0.7 * PanAt(Scene.Ear, At[K] - Ear)),
			    AirAt(Nearest[K], 15, FarM[K], 3000));
		}
	}

	Point(Bubbling, Places::Vents, 12, 60);
	Point(Hiss, Places::Vents, 18, 110);

	double Mooring = 1e9;
	FVec3 MooringAt{};
	for (const FVec3& M : Places::Moorings)
	{
		const double D = (M - Ear).Length();
		if (D < Mooring)
		{
			Mooring = D;
			MooringAt = M;
		}
	}
	const float MooringPan = static_cast<float>(0.8 * PanAt(Scene.Ear, MooringAt - Ear));
	Set(Rigging, static_cast<float>(Falloff(Mooring, 30, 150)), MooringPan);

	Set(CaveDrips, 1.f); // reaches the ears only through the cave's share of the mix

	auto Aim = [&](ECall Call, float Level, float Pan, float Air = 1.f)
	{
		for (int I = 0; I < ClipsPerCall; ++I)
		{
			if (Clips.Call[Call * ClipsPerCall + I].Loaded())
			{
				Out.Call[Call] = {Level, Pan, Air};
			}
		}
	};
	if (Night > 0.5f && (Region == JadeGorge || Scene.Trees > 0.3f))
	{
		Aim(Owl, 1.f, 0.f); // the mixer picks its side for each call
	}
	if (Region == Crown)
	{
		const FVec3 Delta = Places::Glacier - Ear;
		Aim(Crack, 0.4f + 0.6f * static_cast<float>(Falloff(Delta.Length(), 200, 1500)),
		    static_cast<float>(0.8 * PanAt(Scene.Ear, Delta)), AirAt(Delta.Length(), 200, 1500, 1500));
	}
	const float Creaks = static_cast<float>(Falloff(Mooring, 20, 90));
	if (Creaks > 0.05f)
	{
		Aim(Creak, Creaks, MooringPan);
	}
	return Out;
}

struct FStereo
{
	float L = 0, R = 0;
};

// Game thread aims (feed lock held); the audio thread steps once a frame.
class FMixer
{
public:
	static constexpr float ReleaseSec = 0.045f;

	FClips Clips; // filled before the audio thread starts

	// Reset: a teleport or new world. The old place fades out in 45 ms, then the new one comes in.
	void Aim(const FTargets& Next, bool bReset)
	{
		Target = Next;
		if (bReset && bSounding)
		{
			bReleasing = true;
		}
		else if (bReset)
		{
			Settle = 1.f;
		}
	}

	struct FOut
	{
		FStereo Outside, Cave;
		float DuckHarbour = 0, DuckCoast = 0, DuckMoor = 0, DuckForest = 0;
	};

	FOut Step()
	{
		FOut Out;
		bool bAny = false;
		constexpr float Dt = 1.f / Rate;
		constexpr float ReleaseStep = Dt / ReleaseSec;
		Settle = std::max(0.f, Settle - Dt);
		// Beds cross over about 4.5 s between regions, but arrive briskly after a teleport.
		const float BedAlpha = Dt / (Settle > 0 ? 0.25f : 4.5f);
		const float PlacedAlpha = Dt / 0.3f;
		float Release = 0;
		if (bReleasing)
		{
			Fade = std::max(0.f, Fade - ReleaseStep);
			Release = Fade;
		}
		const float Master = bReleasing ? Release : 1.f;

		for (int I = 0; I < LoopCount; ++I)
		{
			float& Level = Now[I].Level;
			const float Want = bReleasing ? Level : Target.Loop[I].Level;
			if (Level < 1e-4f && Want == 0.f)
			{
				Level = 0.f;
				continue;
			}
			if (Level == 0.f)
			{
				Now[I].Pan = Target.Loop[I].Pan;
				Now[I].Air = Target.Loop[I].Air;
				Low[I] = {};
			}
			const float Alpha = I >= FirstPlaced ? PlacedAlpha : BedAlpha;
			Level += Alpha * (Want - Level);
			if (!bReleasing)
			{
				Now[I].Pan += PlacedAlpha * (Target.Loop[I].Pan - Now[I].Pan);
				Now[I].Air += PlacedAlpha * (Target.Loop[I].Air - Now[I].Air);
			}
			const FClip& Clip = Clips.Loop[I];
			if (!Clip.Loaded())
			{
				continue;
			}
			bAny = true;
			// Two read heads half a loop apart make a wide image from one channel. A placed
			// point source uses one head, so it stays a point; so do the crowds, or each voice
			// would come round again in the other ear half a loop later.
			const bool bCrowd = I == PeopleSquare || I == PeopleStreet;
			const bool bWide = (I < FirstPlaced && !bCrowd) || I == FallsNear || I == FallsFar || I == CaveDrips;
			const double Half = static_cast<double>(Clip.Samples.size() / 2);
			const float A = Clip.At(Pos[I]);
			const float B = bWide ? Clip.At(Pos[I] + Half) : A;
			Pos[I] += Clip.Step;
			if (Pos[I] >= static_cast<double>(Clip.Samples.size()))
			{
				Pos[I] -= static_cast<double>(Clip.Samples.size());
			}
			const float Gain = Loops[I].Gain * Level * Master;
			const float Pan = Now[I].Pan;
			FStereo& Bus = I == CaveDrips ? Out.Cave : Out.Outside;
			Low[I].L += Now[I].Air * (A - Low[I].L);
			Low[I].R += Now[I].Air * (B - Low[I].R);
			Bus.L += Low[I].L * Gain * std::sqrt(1.f - Pan);
			Bus.R += Low[I].R * Gain * std::sqrt(1.f + Pan);
		}

		StepCalls(Out.Outside, Master);

		DuckHarbour += BedAlpha * (Target.DuckHarbour - DuckHarbour);
		DuckCoast += BedAlpha * (Target.DuckCoast - DuckCoast);
		DuckMoor += BedAlpha * (Target.DuckMoor - DuckMoor);
		DuckForest += BedAlpha * (Target.DuckForest - DuckForest);
		Out.DuckHarbour = DuckHarbour;
		Out.DuckCoast = DuckCoast;
		Out.DuckMoor = DuckMoor;
		Out.DuckForest = DuckForest;

		bSounding = bAny || Voice.Clip;
		if (bReleasing && Fade == 0.f)
		{
			bReleasing = false;
			Fade = 1.f;
			Now = {};
			Voice = {};
			NextCallSec = {};
			DuckHarbour = Target.DuckHarbour;
			DuckCoast = Target.DuckCoast;
			DuckMoor = Target.DuckMoor;
			DuckForest = Target.DuckForest;
			bSounding = false;
			Settle = 1.f;
		}
		TimeSec += Dt;
		return Out;
	}

	// For -RideLifeAudioLog.
	float Level(int Loop) const { return Now[Loop].Level; }
	float Pan(int Loop) const { return Now[Loop].Pan; }
	struct FStarted
	{
		int Clip; // index into CallNames
		float Gain, Pan;
	};
	std::optional<FStarted> TakeStarted()
	{
		auto Out = Started;
		Started.reset();
		return Out;
	}

private:
	struct FVoice
	{
		const FClip* Clip = nullptr;
		double Pos = 0;
		float L = 0, R = 0, Air = 1, Low = 0;
	};

	float Random01()
	{
		Random ^= Random << 13;
		Random ^= Random >> 17;
		Random ^= Random << 5;
		return static_cast<float>(Random >> 8) / 16777216.f;
	}

	// One call at a time. A place's first call comes after a few seconds, then at its own gap.
	void StepCalls(FStereo& Bus, float Master)
	{
		for (int C = 0; C < CallCount && !bReleasing; ++C)
		{
			if (Target.Call[C].Level <= 0.f)
			{
				NextCallSec[C] = 0.0; // coming back starts the wait again
				continue;
			}
			if (NextCallSec[C] == 0.0)
			{
				NextCallSec[C] = TimeSec + 2.0 + 6.0 * Random01();
			}
			if (TimeSec < NextCallSec[C] || Voice.Clip)
			{
				continue;
			}
			int Pick = C * ClipsPerCall + (Random01() < 0.5f ? 0 : 1);
			if (!Clips.Call[Pick].Loaded())
			{
				Pick ^= 1;
			}
			const float Pan = C == Owl ? 1.4f * Random01() - 0.7f : Target.Call[C].Pan;
			const float Gain = Calls[C].Gain * Target.Call[C].Level;
			Voice = {&Clips.Call[Pick], 0.0, Gain * std::sqrt(1.f - Pan), Gain * std::sqrt(1.f + Pan),
			         Target.Call[C].Air};
			Started = FStarted{Pick, Gain, Pan};
			NextCallSec[C] = TimeSec + Calls[C].MinGapSec + (Calls[C].MaxGapSec - Calls[C].MinGapSec) * Random01();
		}
		if (Voice.Clip)
		{
			// The cuts are faded at both ends, so a call needs no envelope of its own.
			Voice.Low += Voice.Air * (Voice.Clip->At(Voice.Pos) - Voice.Low);
			const float V = Voice.Low * Master;
			Bus.L += V * Voice.L;
			Bus.R += V * Voice.R;
			Voice.Pos += Voice.Clip->Step;
			if (Voice.Pos >= static_cast<double>(Voice.Clip->Samples.size() - 1))
			{
				Voice = {};
			}
		}
	}

	FTargets Target;
	std::array<FLayer, LoopCount> Now{};
	std::array<double, LoopCount> Pos{};
	std::array<FStereo, LoopCount> Low{}; // the air filters' state
	std::array<double, CallCount> NextCallSec{};
	FVoice Voice;
	std::optional<FStarted> Started;
	std::uint32_t Random = 0x5c1e9a37u;
	double TimeSec = 0.01;
	float DuckHarbour = 0, DuckCoast = 0, DuckMoor = 0, DuckForest = 0;
	float Fade = 1.f, Settle = 1.f;
	bool bReleasing = false, bSounding = false;
};
}
