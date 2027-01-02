// Offline listen-through of Inner Sound's audio, for judging levels by ear. Runs the game's own
// engine-free mixer (InnerSoundAudio.h), generated falls (WaterfallAudio.h) and surf curve
// (RideSurf.h) and cave echo (CaveAudio.h). The general beds (without their pan), and the bike,
// wind, tyres and rain of a rider pedalling at 25 km/h, are mixed as RideAudio.cpp mixes them:
// FBike and FRain below copy its formulas. No birds or traffic. Driven by
// scripts/render_inner_sound.py.
//
// usage: inner_sound_render PATH.txt OUT.wav RECORDINGS_DIR BED_DIR FIELD.bin
//        [--generated] [--rain] [--music]
// PATH.txt: 30 rows a second: x y z fwd_x fwd_y region daypart sunhigh cave reset
// --generated: no recordings at all, as the game sounds before they are installed.
// --rain: heavy rain on a wet road. --music: the menu track at the default Music volume.
// Prints "levels world bike peak": RMS in dBFS of the world and of your own sounds, and the
// highest sample, both before the mixer's soft clip.
#include "CaveAudio.h"
#include "InnerSoundAudio.h"
#include "RideSounds.h"
#include "RideSurf.h"
#include "WaterfallAudio.h"

#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <iterator>
#include <string>

namespace Inner = Veloverse::InnerAudio;
namespace Life = Veloverse::WorldLifeAudio;

static std::vector<std::uint8_t> Read(const std::string& Path)
{
	std::ifstream In(Path, std::ios::binary);
	return {std::istreambuf_iterator<char>(In), std::istreambuf_iterator<char>()};
}

// The shared loops are 16-bit stereo at 44.1 kHz with a 44-byte header.
struct FBed
{
	std::vector<std::int16_t> S;
	std::size_t Pos = 0;
	float Level = 0;
	void Load(const std::string& Path)
	{
		const auto B = Read(Path);
		if (B.size() <= 44)
		{
			std::fprintf(stderr, "missing bed %s\n", Path.c_str());
			std::exit(1);
		}
		S.resize((B.size() - 44) / 4 * 2);
		std::memcpy(S.data(), B.data() + 44, S.size() * 2);
	}
	void Mix(float Gain, float& L, float& R)
	{
		L += S[Pos] / 32768.f * Gain;
		R += S[Pos + 1] / 32768.f * Gain;
		Pos = (Pos + 2) % S.size();
	}
	// The same at a playback rate.
	double At = 0;
	void MixAt(double Rate, float Gain, float& L, float& R)
	{
		const std::size_t Frames = S.size() / 2;
		const std::size_t I = static_cast<std::size_t>(At) % Frames, J = (I + 1) % Frames;
		const float F = static_cast<float>(At - std::floor(At));
		L += (S[I * 2] + (S[J * 2] - S[I * 2]) * F) / 32768.f * Gain;
		R += (S[I * 2 + 1] + (S[J * 2 + 1] - S[I * 2 + 1]) * F) / 32768.f * Gain;
		At = std::fmod(At + Rate, static_cast<double>(Frames));
	}
};

struct FNoise
{
	std::uint32_t Seed = 12345;
	float operator()()
	{
		Seed = Seed * 1664525u + 1013904223u;
		return (Seed >> 8) / 8388608.f - 1.f;
	}
};

struct FPink
{
	float B0 = 0, B1 = 0, B2 = 0, B3 = 0, B4 = 0, B5 = 0, B6 = 0;
	float Step(float W)
	{
		B0 = 0.99886f * B0 + W * 0.0555179f;
		B1 = 0.99332f * B1 + W * 0.0750759f;
		B2 = 0.96900f * B2 + W * 0.1538520f;
		B3 = 0.86650f * B3 + W * 0.3104856f;
		B4 = 0.55000f * B4 + W * 0.5329522f;
		B5 = -0.7616f * B5 - W * 0.0168980f;
		const float Out = (B0 + B1 + B2 + B3 + B4 + B5 + B6 + W * 0.5362f) * 0.11f;
		B6 = W * 0.115926f;
		return Out;
	}
};

// Wind, tyres and drivetrain on the road: 25 km/h, 85 rpm, 180 W, before the Bike slider.
struct FBike
{
	static constexpr float Speed = 25.f / 3.6f, Cadence = 85.f, Watts = 180.f;
	FNoise Noise;
	FPink PinkL, PinkR;
	FBed Tyre, Pedal;
	float WindLpL = 0, WindBpL = 0, WindLpR = 0, WindBpR = 0, TireLp = 0, TireBp = 0;
	double ChainPhase = 0, Time = 0;

	// Cave: what the rock is driven with.
	void Step(float& L, float& R, float& Cave)
	{
		constexpr float TwoPi = 6.2831853f, Dt = 1.f / Inner::Rate;
		namespace Sounds = Veloverse::Sounds;
		const auto Targets = Sounds::BikeTargets(Speed, Cadence, Watts, true);
		Time += Dt;
		const float PL = PinkL.Step(Noise()), PR = PinkR.Step(Noise());
		const float SpeedNorm = Speed / 14.f;
		const float Gust = 0.85f + 0.15f * std::sin(static_cast<float>(Time * 1.15));
		const float WindF = TwoPi * (150.f + 530.f * SpeedNorm) * Dt;
		WindBpL += WindF * (PL - WindLpL - 0.65f * WindBpL);
		WindLpL += WindF * WindBpL;
		WindBpR += WindF * (PR - WindLpR - 0.65f * WindBpR);
		WindLpR += WindF * WindBpR;
		const float WindGain = 0.24f * SpeedNorm * SpeedNorm * Gust;

		const float TireF = TwoPi * (95.f + 145.f * SpeedNorm) * Dt;
		TireBp += TireF * (0.5f * (PL + PR) - TireLp - 0.85f * TireBp);
		TireLp += TireF * TireBp;
		const float Synth = TireLp * 0.14f * std::min(Speed / 8.f, 1.2f) * 0.35f;

		ChainPhase += Cadence / 30.f * TwoPi * Dt;
		const float Chain = TireBp * (0.6f + 0.4f * std::sin(static_cast<float>(ChainPhase))) *
		                    0.045f * Targets.Pedal * 0.35f;

		float WavL = 0, WavR = 0;
		Tyre.MixAt(0.68 + Speed * 0.055, 0.24f * std::min(Speed / 9.f, 1.25f), WavL, WavR);
		Pedal.MixAt(Targets.PedalRate, Sounds::PedalLoopGain(Targets.Pedal), WavL, WavR);
		L = WindBpL * WindGain + Synth + Chain + WavL;
		R = WindBpR * WindGain + Synth + Chain + WavR;
		Cave = Synth + Chain + 0.5f * (WavL + WavR);
	}
};

// Full rain: the synth wash and drops beside the recording, and the spray off a wet road.
struct FRain
{
	FNoise Noise;
	float LpL = 0, BpL = 0, LpR = 0, BpR = 0, DropL = 0, DropR = 0;
	FBed Bed;

	void Step(float& L, float& R, float& Spray)
	{
		const float Wl = Noise(), Wr = Noise();
		BpL += 0.24f * (Wl - LpL - 0.75f * BpL);
		LpL += 0.24f * BpL;
		BpR += 0.24f * (Wr - LpR - 0.75f * BpR);
		LpR += 0.24f * BpR;
		if (Noise() > 0.9966f) DropL = 0.6f + 0.4f * Noise();
		if (Noise() > 0.9966f) DropR = 0.6f + 0.4f * Noise();
		DropL *= 0.94f;
		DropR *= 0.94f;
		L = (BpL * 0.14f + DropL * 0.11f * Wl) * 0.25f;
		R = (BpR * 0.14f + DropR * 0.11f * Wr) * 0.25f;
		Spray = 0.5f * (BpL + BpR) * 0.12f * std::min(FBike::Speed / 10.f, 1.3f);
		Bed.Mix(0.34f, L, R);
	}
};

struct FField
{
	std::vector<std::uint8_t> B;
	int W = 0, H = 0;
	float Ox = 0, Oy = 0, Extent = 1;
	void Load(const std::string& Path)
	{
		B = Read(Path);
		if (B.size() < 24 || std::memcmp(B.data(), "VSF1", 4) != 0)
		{
			std::fprintf(stderr, "bad field %s\n", Path.c_str());
			std::exit(1);
		}
		std::memcpy(&W, &B[4], 4);
		std::memcpy(&H, &B[8], 4);
		std::memcpy(&Ox, &B[12], 4);
		std::memcpy(&Oy, &B[16], 4);
		std::memcpy(&Extent, &B[20], 4);
	}
	// Nearest texel: distance to the sea in metres, canopy 0..1.
	void Sample(const Life::FVec3& M, float& OceanM, float& Trees) const
	{
		const int C = std::clamp(static_cast<int>((M.X * 100 - Ox) / Extent * (W - 1) + 0.5), 0, W - 1);
		const int R = std::clamp(static_cast<int>((M.Y * 100 - Oy) / Extent * (H - 1) + 0.5), 0, H - 1);
		const std::uint8_t* P = &B[24 + (R * W + C) * 6];
		OceanM = P[0] * 2.f;
		Trees = P[3] / 255.f;
	}
};

struct FRow
{
	double X, Y, Z, Fx, Fy;
	int Region, DayPart;
	float SunHigh;
	int Cave, Reset;
};

static float Smooth(float A, float B, float X) { return Veloverse::Surf::Ease(A, B, X); }

int main(int Argc, char** Argv)
{
	if (Argc < 6)
	{
		return 2;
	}
	bool bGenerated = false, bRain = false, bMusic = false;
	for (int I = 6; I < Argc; ++I)
	{
		const std::string Arg = Argv[I];
		bGenerated |= Arg == "--generated";
		bRain |= Arg == "--rain";
		bMusic |= Arg == "--music";
	}
	Inner::FMixer Mixer;
	if (!bGenerated)
	{
		auto Load = [&](const char* Name, Inner::FClip& Clip)
		{
			const auto B = Read(std::string(Argv[3]) + "/" + Name + ".wav");
			if (!Inner::ParseWav(B.data(), B.size(), Clip))
			{
				std::fprintf(stderr, "missing recording %s\n", Name);
				std::exit(1);
			}
		};
		for (int I = 0; I < Inner::LoopCount; ++I) Load(Inner::Loops[I].Name, Mixer.Clips.Loop[I]);
		for (int I = 0; I < Inner::CallCount * Inner::ClipsPerCall; ++I) Load(Inner::CallNames[I], Mixer.Clips.Call[I]);
		std::fprintf(stderr, "recordings in memory: %.1f MB\n", Mixer.Clips.Bytes() / 1048576.0);
	}
	const std::string Beds = Argv[4];
	FBed Harbour, Coast, Forest, Moor, Desert;
	Harbour.Load(Beds + "/bed_harbour_lake.wav");
	Coast.Load(Beds + "/bed_coast_surf.wav");
	Forest.Load(Beds + "/bed_forest.wav");
	Moor.Load(Beds + "/bed_moor.wav");
	Desert.Load(Beds + "/bed_desert.wav");
	FBike Bike;
	Bike.Tyre.Load(Beds + "/tire_asphalt.wav");
	Bike.Pedal.Load(Beds + "/bike_pedal_loop.wav");
	FRain Rain;
	Rain.Bed.Load(Beds + "/bed_rain.wav");
	FBed Music;
	Music.Load(Beds + "/menu_main.wav");
	Veloverse::FCaveAudio Rock;
	FField Field;
	Field.Load(Argv[5]);

	std::vector<FRow> Rows;
	{
		std::ifstream In(Argv[1]);
		FRow R;
		while (In >> R.X >> R.Y >> R.Z >> R.Fx >> R.Fy >> R.Region >> R.DayPart >> R.SunHigh >> R.Cave >> R.Reset)
		{
			Rows.push_back(R);
		}
	}
	const Life::FVec3 Pool{0.06328, -355.55556, 47}; // DefaultGame.ini [Veloverse.InnerSound]
	Life::FWaterfall Falls;
	constexpr int PerRow = Inner::Rate / 30;
	const float BedSlew = 1.f - std::exp(-0.22f / Inner::Rate);
	const float CaveSlew = 1.f - std::exp(-6.f / Inner::Rate);
	std::array<float, 5> Want{};
	float Cave = 0;
	std::vector<std::int16_t> Pcm;
	float WaterLpL = 0, WaterLpR = 0, Cutoff = 8500;
	double WorldSq = 0, BikeSq = 0;
	float Peak = 0;
	auto Aim = [&](const FRow& Row, bool bReset)
	{
		const Life::FVec3 Ear{Row.X, Row.Y, Row.Z};
		float OceanM = 510, Trees = 0;
		Field.Sample(Ear, OceanM, Trees);
		Inner::FScene Scene;
		Scene.bActive = true;
		Scene.Region = Row.Region;
		Scene.Ear.PositionM = Ear;
		Scene.Ear.RightXY = {-Row.Fy, Row.Fx, 0}; // Unreal's right-hand side
		Scene.Trees = Trees;
		Scene.DayPart = Row.DayPart;
		Scene.SunHigh = Row.SunHigh;
		Scene.FallsPool = Pool;

		const auto* Flags = Row.Region >= 0 ? &Veloverse::Maps::Detail::InnerSoundRegions[Row.Region] : nullptr;
		const float Height = std::max(static_cast<float>(Row.Z), 0.f);
		const float Away = std::sqrt(OceanM * OceanM + 4 * Height * Height);
		const bool bSea = Flags && (Flags->bCoastal || Flags->bHarbour);
		Scene.Ocean = bSea ? Smooth(220, 15, Away) * Smooth(75, 6, Height) : 0.f;
		Mixer.Aim(Inner::Targets(Scene, Mixer.Clips), bReset);

		const bool bRoar = !Mixer.Clips.HasFalls();
		Falls.Aim(bRoar ? Life::WaterfallAt(Scene.Ear, Pool) : Life::FWaterfallTarget{}, bReset);

		const float Open = std::clamp(1.f - 0.65f * Trees, 0.2f, 1.f);
		const float High = 0.85f + 0.4f * std::clamp(Height / 350.f, 0.f, 1.f);
		const float Surf = bSea ? Veloverse::Surf::Gain(OceanM, Height, Trees) : 0.f;
		Want = {Flags && Flags->bHarbour ? Scene.Ocean : 0.f, Flags && !Flags->bHarbour ? Surf : 0.f, Trees,
		        Flags && Flags->bMoor ? Open * High : 0.f, Flags && Flags->bDesert ? Open : 0.f};
		Cutoff = 8500.f - 7650.f * std::clamp((OceanM + 3 * Height) / 230.f, 0.f, 1.f);
	};
	// Three seconds of settling that are not written.
	if (Rows.empty())
	{
		return 2;
	}
	Aim(Rows[0], true);
	Harbour.Level = Want[0];
	Coast.Level = Want[1];
	Forest.Level = Want[2];
	Moor.Level = Want[3];
	Desert.Level = Want[4];
	Cave = static_cast<float>(Rows[0].Cave);
	const int PreRows = 90;
	for (int I = 0; I < PreRows + static_cast<int>(Rows.size()); ++I)
	{
		const FRow& Row = Rows[std::max(I - PreRows, 0)];
		if (I >= PreRows)
		{
			Aim(Row, Row.Reset != 0);
		}
		for (int S = 0; S < PerRow; ++S)
		{
			const auto Own = Mixer.Step();
			if (const auto Call = Mixer.TakeStarted(); Call && I >= PreRows)
			{
				std::printf("call %.1f %s gain %.3f\n", (I - PreRows) / 30.0, Inner::CallNames[Call->Clip], Call->Gain);
			}
			Harbour.Level += BedSlew * (Want[0] - Harbour.Level);
			Coast.Level += BedSlew * (Want[1] - Coast.Level);
			Forest.Level += BedSlew * (Want[2] - Forest.Level);
			Moor.Level += BedSlew * (Want[3] - Moor.Level);
			Desert.Level += BedSlew * (Want[4] - Desert.Level);
			Cave += CaveSlew * (Row.Cave - Cave);
			float WaterL = 0, WaterR = 0, L = 0, R = 0;
			Harbour.Mix(0.28f * Harbour.Level * (1 - Own.DuckHarbour), WaterL, WaterR);
			Coast.Mix(0.32f * Coast.Level * (1 - Own.DuckCoast), WaterL, WaterR);
			const float WaterAlpha = std::clamp(6.2831853f * Cutoff / Inner::Rate, 0.1f, 0.95f);
			WaterLpL += WaterAlpha * (WaterL - WaterLpL);
			WaterLpR += WaterAlpha * (WaterR - WaterLpR);
			L = WaterLpL;
			R = WaterLpR;
			Forest.Mix(0.28f * Forest.Level * (1 - Own.DuckForest), L, R);
			Moor.Mix(0.22f * Moor.Level * (1 - Own.DuckMoor), L, R);
			Desert.Mix(0.22f * Desert.Level, L, R);
			Falls.Mix(L, R);
			L += Own.Outside.L;
			R += Own.Outside.R;

			float BikeL = 0, BikeR = 0, Drive = 0;
			Bike.Step(BikeL, BikeR, Drive);
			if (bRain)
			{
				float RainL = 0, RainR = 0, Spray = 0;
				Rain.Step(RainL, RainR, Spray);
				L += RainL;
				R += RainR;
				BikeL += Spray;
				BikeR += Spray;
			}
			// The default sliders: Bike 100% (trimmed to 0.8), Ambience 100%, Music 80%, Master 85%.
			constexpr float BikeMix = 0.8f, Master = 0.85f;
			float CaveL = 0, CaveR = 0;
			if (Cave > 0.0001f)
			{
				Rock.Step(BikeMix * Drive, 1.f, CaveL, CaveR, Inner::DripEcho * (Own.Cave.L + Own.Cave.R));
			}
			float WorldL = (1 - Cave) * L + Cave * (CaveL + Own.Cave.L);
			float WorldR = (1 - Cave) * R + Cave * (CaveR + Own.Cave.R);
			if (bMusic)
			{
				Music.Mix(0.8f, WorldL, WorldR);
			}
			const float MixL = Master * (BikeMix * BikeL + WorldL);
			const float MixR = Master * (BikeMix * BikeR + WorldR);
			if (I >= PreRows)
			{
				WorldSq += 0.5 * Master * Master * (WorldL * WorldL + WorldR * WorldR);
				BikeSq += 0.5 * Master * Master * BikeMix * BikeMix * (BikeL * BikeL + BikeR * BikeR);
				Peak = std::max({Peak, std::abs(MixL), std::abs(MixR)});
				Pcm.push_back(static_cast<std::int16_t>(std::tanh(MixL * 1.15f) * 32000.f));
				Pcm.push_back(static_cast<std::int16_t>(std::tanh(MixR * 1.15f) * 32000.f));
			}
		}
	}
	const double Frames = Pcm.size() / 2;
	std::printf("levels %.2f %.2f %.3f\n", 10 * std::log10(WorldSq / Frames + 1e-12),
	            10 * std::log10(BikeSq / Frames + 1e-12), Peak);

	std::ofstream Out(Argv[2], std::ios::binary);
	auto U32 = [&](std::uint32_t V) { Out.write(reinterpret_cast<const char*>(&V), 4); };
	auto U16 = [&](std::uint16_t V) { Out.write(reinterpret_cast<const char*>(&V), 2); };
	const auto Bytes = static_cast<std::uint32_t>(Pcm.size() * 2);
	Out << "RIFF";
	U32(36 + Bytes);
	Out << "WAVEfmt ";
	U32(16);
	U16(1);
	U16(2);
	U32(Inner::Rate);
	U32(Inner::Rate * 4);
	U16(4);
	U16(16);
	Out << "data";
	U32(Bytes);
	Out.write(reinterpret_cast<const char*>(Pcm.data()), Bytes);
	return Out ? 0 : 1;
}
