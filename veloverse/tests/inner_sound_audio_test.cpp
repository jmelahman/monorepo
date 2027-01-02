#include "CaveAudio.h"
#include "InnerSoundAudio.h"

#include <cassert>
#include <cstdio>
#include <string>

namespace Inner = Veloverse::InnerAudio;
namespace Places = Veloverse::InnerAudio::Places;
using Veloverse::WorldLifeAudio::FVec3;

// A quiet tone stands in for each recording.
static Inner::FClip Tone(int Frames)
{
	Inner::FClip Clip;
	for (int I = 0; I < Frames; ++I)
	{
		Clip.Samples.push_back(static_cast<std::int16_t>((I % 100 < 50 ? 1 : -1) * 8000));
	}
	return Clip;
}

static Inner::FClips All()
{
	Inner::FClips Clips;
	for (auto& C : Clips.Loop) C = Tone(1000);
	for (auto& C : Clips.Call) C = Tone(4410);
	return Clips;
}

static Inner::FScene At(const char* Region, const FVec3& Ear)
{
	Inner::FScene Scene;
	Scene.bActive = true;
	Scene.Region = Inner::RegionOf(Region);
	Scene.Ear.PositionM = Ear;
	return Scene;
}

static float Level(const Inner::FTargets& T, Inner::ELoop Loop) { return T.Loop[Loop].Level; }

static const FVec3 Nowhere{3000, 3000, 20};
static const FVec3 Pool{0.06328, -355.55556, 47};

static void TestRegions()
{
	assert(Inner::RegionOf("Lakefront") == Inner::Lakefront);
	assert(Inner::RegionOf("Turquoise Cay") == Inner::Cay);
	assert(Inner::RegionOf("Olive Steps") == Inner::OliveSteps);
	assert(Inner::RegionOf("Jade Gorge") == Inner::JadeGorge);
	assert(Inner::RegionOf("The Crown") == Inner::Crown);
	assert(Inner::RegionOf("Harbour") == Inner::NoRegion);

	const auto Clips = All();
	auto Lake = At("Lakefront", Places::Square);
	Lake.Ocean = 1;
	auto T = Inner::Targets(Lake, Clips);
	assert(Level(T, Inner::Waterfront) == 1 && Level(T, Inner::CityHum) == 1);
	assert(Level(T, Inner::PeopleSquare) == 1 && Level(T, Inner::PeopleStreet) < 0.5f);
	assert(T.DuckHarbour == 1 && Level(T, Inner::CaySurf) == 0);

	T = Inner::Targets(At("Turquoise Cay", Nowhere), Clips);
	assert(Level(T, Inner::CayPalms) > 0 && Level(T, Inner::CityHum) == 0 && T.DuckCoast == 1);
	T = Inner::Targets(At("Olive Steps", Nowhere), Clips);
	assert(Level(T, Inner::InsectsA) > 0 && Level(T, Inner::InsectsB) > 0);
	T = Inner::Targets(At("Jade Gorge", Nowhere), Clips);
	assert(Level(T, Inner::JadeBirds) == 1 && Level(T, Inner::JadeFrogs) > 0);
	assert(Level(T, Inner::CaveDrips) == 1);
	T = Inner::Targets(At("The Crown", Nowhere), Clips);
	assert(Level(T, Inner::CrownWind) == 1 && T.DuckMoor == 1);

	Inner::FScene Off = At("Jade Gorge", Pool);
	Off.bActive = false;
	for (const auto& L : Inner::Targets(Off, Clips).Loop) assert(L.Level == 0);
}

static void TestTimeOfDay()
{
	const auto Clips = All();
	auto Scene = At("Olive Steps", Nowhere);
	auto T = Inner::Targets(Scene, Clips);
	assert(Level(T, Inner::Crickets) == 0 && Level(T, Inner::EveningInsects) == 0);
	Scene.DayPart = 3;
	T = Inner::Targets(Scene, Clips);
	assert(Level(T, Inner::EveningInsects) == 1 && Level(T, Inner::Crickets) == 0);
	Scene.DayPart = 4;
	T = Inner::Targets(Scene, Clips);
	assert(Level(T, Inner::Crickets) == 1 && Level(T, Inner::EveningInsects) == 0);
	assert(Level(T, Inner::InsectsA) == 0);
	// Auto time follows the sun.
	assert(Inner::NightOf(0, 40) == 0 && Inner::NightOf(0, -10) == 1);
	assert(Inner::DuskOf(0, 40) == 0 && Inner::DuskOf(0, 4) == 1);
	Scene.Region = Inner::Crown;
	assert(Level(Inner::Targets(Scene, Clips), Inner::Crickets) == 0);
}

static void TestFallsByDistance()
{
	const auto Clips = All();
	float Near = 2, Far = -1;
	for (double D = 0; D <= 400; D += 5)
	{
		const auto L = Inner::FallsLevels(D);
		assert(L[0] <= Near);
		if (D <= 80) assert(std::abs(L[0] * L[0] + L[1] * L[1] - 1.f) < 1.e-5f && L[1] >= Far);
		else assert(L[0] == 0 && L[1] <= Far);
		assert((L[1] > 0) == (D > 25 && D < 340));
		Near = L[0];
		Far = L[1];
	}
	// The curtain stands above the pool, so height alone does not carry the rider away from it.
	assert(Inner::FallsDistance({Pool.X + 30, Pool.Y, Pool.Z + 80}, Pool) == 30);

	auto Scene = At("Jade Gorge", {Pool.X + 36, Pool.Y, Pool.Z + 6});
	Scene.FallsPool = Pool;
	Scene.Ear.RightXY = {0, 1, 0};
	const auto T = Inner::Targets(Scene, Clips);
	assert(Level(T, Inner::FallsNear) > 0.9f && Level(T, Inner::FallsFar) > 0.1f);
	assert(std::abs(T.Loop[Inner::FallsNear].Pan) <= 0.6f);

	// One recording alone leaves the generated roar in charge.
	auto Half = All();
	Half.Loop[Inner::FallsFar] = {};
	assert(!Half.HasFalls() && Clips.HasFalls());
	assert(Level(Inner::Targets(Scene, Half), Inner::FallsNear) == 0);
}

static void TestPlaced()
{
	const auto Clips = All();
	auto T = Inner::Targets(At("Basalt & Steam", Places::Vents), Clips);
	assert(Level(T, Inner::Bubbling) == 1 && Level(T, Inner::Hiss) == 1);
	T = Inner::Targets(At("Basalt & Steam", Nowhere), Clips);
	assert(Level(T, Inner::Bubbling) == 0 && Level(T, Inner::Rigging) == 0);
	T = Inner::Targets(At("Lakefront", Places::Moorings[0]), Clips);
	assert(Level(T, Inner::Rigging) == 1 && T.Call[Inner::Creak].Level == 1);

	std::array<bool, 3> Heard{};
	for (const auto& P : Places::River)
	{
		T = Inner::Targets(At("Jade Gorge", {P.X, P.Y, P.Z}), Clips);
		const Inner::ELoop Loop = P.Kind == 0 ? Inner::Stream1 : P.Kind == 1 ? Inner::Stream2 : Inner::River;
		assert(Level(T, Loop) > 0.99f);
		Heard[P.Kind] = true;
	}
	assert(Heard[0] && Heard[1] && Heard[2]);
}

static void TestMissingFiles()
{
	const Inner::FClips None;
	auto Scene = At("Lakefront", Places::Moorings[0]);
	Scene.FallsPool = Pool;
	Scene.DayPart = 4;
	const auto T = Inner::Targets(Scene, None);
	for (const auto& L : T.Loop) assert(L.Level == 0);
	for (const auto& C : T.Call) assert(C.Level == 0);
	assert(T.DuckHarbour == 0 && T.DuckCoast == 0 && T.DuckMoor == 0 && T.DuckForest == 0);
}

struct FHeard
{
	float Peak = 0, Jump = 0, Cave = 0;
};

static FHeard Run(Inner::FMixer& Mixer, double Seconds)
{
	FHeard Out;
	float Last = 0;
	bool bFirst = true;
	for (int I = 0; I < static_cast<int>(Seconds * Inner::Rate); ++I)
	{
		const auto F = Mixer.Step();
		Out.Peak = std::max(Out.Peak, std::abs(F.Outside.L));
		Out.Cave = std::max(Out.Cave, std::abs(F.Cave.L));
		if (!bFirst) Out.Jump = std::max(Out.Jump, std::abs(std::abs(F.Outside.L) - Last));
		Last = std::abs(F.Outside.L);
		bFirst = false;
	}
	return Out;
}

static void TestFades()
{
	Inner::FMixer Mixer;
	Mixer.Clips = All();
	Mixer.Aim(Inner::Targets(At("Olive Steps", Nowhere), Mixer.Clips), true);
	Run(Mixer, 2);
	assert(Mixer.Level(Inner::InsectsA) > 0.65f); // brisk after a teleport

	// Riding into the next region crosses over slowly, without a step.
	Mixer.Aim(Inner::Targets(At("The Crown", Nowhere), Mixer.Clips), false);
	Run(Mixer, 1);
	assert(Mixer.Level(Inner::InsectsA) > 0.4f && Mixer.Level(Inner::CrownWind) > 0.1f);
	assert(Mixer.Level(Inner::CrownWind) < 0.3f);
	Run(Mixer, 25);
	assert(Mixer.Level(Inner::InsectsA) < 0.01f && Mixer.Level(Inner::CrownWind) > 0.98f);

	// A teleport releases the old place in 45 ms, then brings in the new one from silence.
	Mixer.Aim(Inner::Targets(At("Turquoise Cay", Nowhere), Mixer.Clips), true);
	Run(Mixer, Inner::FMixer::ReleaseSec + 0.001);
	assert(Mixer.Level(Inner::CrownWind) == 0 && Mixer.Level(Inner::CayPalms) < 0.01f);
	Run(Mixer, 2);
	assert(Mixer.Level(Inner::CayPalms) > 0.6f && Mixer.Level(Inner::CrownWind) == 0);

	Mixer.Aim({}, false);
	Run(Mixer, 60);
	assert(Run(Mixer, 0.1).Peak == 0);
}

static void TestCalls()
{
	Inner::FMixer Mixer;
	Mixer.Clips = All();
	auto Night = At("Jade Gorge", Nowhere);
	Night.DayPart = 4;
	auto T = Inner::Targets(Night, Mixer.Clips);
	assert(T.Call[Inner::Owl].Level == 1 && T.Call[Inner::Crack].Level == 0);
	T.Loop = {};
	Mixer.Aim(T, true);
	int Owls = 0;
	for (int I = 0; I < 300 * Inner::Rate; ++I)
	{
		Mixer.Step();
		if (const auto Started = Mixer.TakeStarted())
		{
			assert(std::string(Inner::CallNames[Started->Clip]).starts_with("night_owl"));
			assert(Started->Gain <= 0.15f);
			++Owls;
		}
	}
	assert(Owls >= 5 && Owls <= 15);

	auto Day = At("Jade Gorge", Nowhere);
	assert(Inner::Targets(Day, Mixer.Clips).Call[Inner::Owl].Level == 0);
	assert(Inner::Targets(At("The Crown", Nowhere), Mixer.Clips).Call[Inner::Crack].Level > 0);
}

static void TestAir()
{
	assert(Inner::AirAt(10, 25, 340, 2000) == 1);
	float Last = 1;
	for (double D = 30; D <= 400; D += 10)
	{
		const float A = Inner::AirAt(D, 25, 340, 2000);
		assert(A > 0 && A <= Last);
		Last = A;
	}
	assert(Last == Inner::AirAt(340, 25, 340, 2000) && Last < 0.3f);

	// Distant falls lose their highs: a fast square wave comes through duller, not just quieter.
	auto Swing = [](float Air) {
		Inner::FMixer Mixer;
		Mixer.Clips.Loop[Inner::Hiss] = Tone(1000);
		Inner::FTargets T;
		T.Loop[Inner::Hiss] = {1, 0, Air};
		Mixer.Aim(T, true);
		Run(Mixer, 3);
		float Step = 0, Before = Mixer.Step().Outside.L;
		for (int I = 0; I < 1000; ++I)
		{
			const float Now = Mixer.Step().Outside.L;
			Step = std::max(Step, std::abs(Now - Before));
			Before = Now;
		}
		return Step;
	};
	assert(Swing(Inner::AirAt(300, 25, 340, 2000)) < 0.4f * Swing(1));

	const auto Clips = All();
	auto Scene = At("Jade Gorge", {Pool.X + 300, Pool.Y, Pool.Z});
	Scene.FallsPool = Pool;
	const auto T = Inner::Targets(Scene, Clips);
	assert(T.Loop[Inner::FallsFar].Air < 0.4f && T.Loop[Inner::CityHum].Air == 1);
}

// One head each, so a voice is not heard again in the other ear half a loop later.
static void TestCrowdsAreNotDoubled()
{
	for (const auto Loop : {Inner::PeopleSquare, Inner::PeopleStreet})
	{
		Inner::FMixer Mixer;
		auto& Clip = Mixer.Clips.Loop[Loop];
		Clip.Samples.assign(1000, 0);
		Clip.Samples[100] = 20000;
		Inner::FTargets T;
		T.Loop[Loop] = {1, 0};
		Mixer.Aim(T, true);
		int Heard = 0;
		for (int I = 0; I < 10 * Inner::Rate; ++I)
		{
			const auto F = Mixer.Step();
			assert(F.Outside.L == F.Outside.R);
			if (I >= 9 * Inner::Rate && F.Outside.L > 0.01f) ++Heard;
		}
		assert(Heard >= 44 && Heard <= 45); // once a loop
	}
}

static void TestForestGivesWay()
{
	const auto Clips = All();
	assert(Inner::Targets(At("Jade Gorge", Nowhere), Clips).DuckForest > 0);
	assert(Inner::Targets(At("Basalt & Steam", Nowhere), Clips).DuckForest > 0);
	assert(Inner::Targets(At("Olive Steps", Nowhere), Clips).DuckForest == 0);
}

// The drips are heard again off the rock; with nothing sent, the cave sounds as it did.
static void TestDripEcho()
{
	Veloverse::FCaveAudio Plain, Sent;
	float Difference = 0;
	for (int I = 0; I < Inner::Rate; ++I)
	{
		float L = 0, R = 0, SL = 0, SR = 0;
		Plain.Step(0, 0, L, R);
		Sent.Step(0, 0, SL, SR, I < 100 ? 0.1f : 0.f);
		if (I < 1000) assert(L == SL && R == SR); // no dry copy
		Difference = std::max(Difference, std::abs(SL - L));
	}
	assert(Difference > 0.005f);
}

static void TestWav()
{
	// Stereo 16-bit at 48 kHz, opposite-ish channels.
	std::vector<std::uint8_t> W;
	auto Text = [&](const char* S) { W.insert(W.end(), S, S + 4); };
	auto U16 = [&](int V) { W.push_back(V & 255); W.push_back((V >> 8) & 255); };
	auto U32 = [&](int V) { U16(V & 65535); U16((V >> 16) & 65535); };
	Text("RIFF"); U32(36 + 16); Text("WAVE");
	Text("fmt "); U32(16); U16(1); U16(2); U32(48000); U32(192000); U16(4); U16(16);
	Text("data"); U32(16);
	for (int I = 0; I < 4; ++I) { U16(1000); U16(3000); }
	Inner::FClip Clip;
	assert(Inner::ParseWav(W.data(), W.size(), Clip));
	assert(Clip.Samples.size() == 4 && Clip.Samples[0] == 2000 && Clip.Bytes() == 8);
	assert(std::abs(Clip.Step - 48000.0 / 44100.0) < 1e-9);
	// The fold keeps the channels' loudness.
	assert(std::abs(Clip.At(0) * 32768.0 - std::sqrt((1000.0 * 1000 + 3000.0 * 3000) / 2)) < 1);
	Inner::FClip Bad;
	assert(!Inner::ParseWav(W.data(), 20, Bad) && !Bad.Loaded());
	W[0] = 'X';
	assert(!Inner::ParseWav(W.data(), W.size(), Bad));
}

int main()
{
	TestRegions();
	TestTimeOfDay();
	TestFallsByDistance();
	TestPlaced();
	TestMissingFiles();
	TestAir();
	TestCrowdsAreNotDoubled();
	TestForestGivesWay();
	TestDripEcho();
	TestFades();
	TestCalls();
	TestWav();
	std::puts("inner_sound_audio_test: ok");
}
