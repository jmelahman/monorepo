// Offline listen-through of Inner Sound's audio, for judging levels by ear. Runs the game's own
// engine-free mixer (InnerSoundAudio.h), generated falls (WaterfallAudio.h) and surf curve
// (RideSurf.h); the general beds are mixed as RideAudio.cpp mixes them, without its pan and air
// filter. No bike, wind, tyre, bird or traffic sounds. Driven by scripts/render_inner_sound.py.
//
// usage: inner_sound_render PATH.txt OUT.wav RECORDINGS_DIR BED_DIR FIELD.bin [--generated]
// PATH.txt: 30 rows a second: x y z fwd_x fwd_y region daypart sunhigh cave reset
// --generated: no recordings at all, as the game sounds before they are installed.
#include "InnerSoundAudio.h"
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

// The shared beds are 16-bit stereo at 44.1 kHz with a 44-byte header.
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
	const bool bGenerated = Argc > 6 && std::string(Argv[6]) == "--generated";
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
			float L = 0, R = 0;
			Harbour.Mix(0.28f * Harbour.Level * (1 - Own.DuckHarbour), L, R);
			Coast.Mix(0.32f * Coast.Level * (1 - Own.DuckCoast), L, R);
			Forest.Mix(0.28f * Forest.Level, L, R);
			Moor.Mix(0.22f * Moor.Level * (1 - Own.DuckMoor), L, R);
			Desert.Mix(0.22f * Desert.Level, L, R);
			Falls.Mix(L, R);
			L = (1 - Cave) * (L + Own.Outside.L) + Cave * Own.Cave.L;
			R = (1 - Cave) * (R + Own.Outside.R) + Cave * Own.Cave.R;
			if (I >= PreRows)
			{
				// The default sliders: Master 85%, Ambience 100%.
				Pcm.push_back(static_cast<std::int16_t>(std::tanh(0.85f * L * 1.15f) * 32000.f));
				Pcm.push_back(static_cast<std::int16_t>(std::tanh(0.85f * R * 1.15f) * 32000.f));
			}
		}
	}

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
