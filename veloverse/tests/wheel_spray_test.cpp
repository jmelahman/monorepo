// The tyre spray's rules: none when stopped or dry, more with speed, a thin fan in the wheel's
// plane that leans with it, mist left behind, and the same at any frame rate.
#include "WheelSpray.h"

#include <cstdio>
#include <cstdlib>

using namespace Veloverse::Spray;

#define CHECK(X) \
	do { if (!(X)) { std::printf("FAILED line %d: %s\n", __LINE__, #X); std::exit(1); } } while (0)

static FWheel Rear(float SpeedMs, float X, float LeanRad = 0.f)
{
	FWheel W;
	W.Contact = {X, 0.f, 0.f};
	W.Fwd = {1.f, 0.f, 0.f};
	W.Right = {0.f, std::cos(LeanRad), -std::sin(LeanRad)};
	W.Up = {0.f, std::sin(LeanRad), std::cos(LeanRad)};
	W.SpeedMs = SpeedMs;
	return W;
}

struct FSeen
{
	int Drops = 0, Mist = 0;
	float Top = 0.f, Behind = 0.f, MistBehind = 0.f, Across = 0.f, High = 0.f;
};

static FSeen Ride(FField& F, float SpeedMs, float Wet, float Fps, float Seconds, float Lean = 0.f)
{
	float X = 0.f;
	for (int I = 0; I < int(Seconds * Fps); ++I)
	{
		X += SpeedMs * 100.f / Fps;
		F.Step(1.f / Fps, {Rear(SpeedMs, X, Lean)}, Wet, {});
	}
	FSeen S;
	int Highs = 0;
	for (const FParticle& P : F.Drops)
	{
		if (P.Life <= 0.f) { continue; }
		++S.Drops;
		S.Top = std::max(S.Top, P.Pos.Z);
		S.Behind += X - P.Pos.X;
		if (P.Pos.Z > 30.f) { S.Across += P.Pos.Y; S.High += P.Pos.Z; ++Highs; }
		CHECK(P.Pos.Z >= -1.f);
	}
	for (const FParticle& P : F.Mist)
	{
		if (P.Life > 0.f) { ++S.Mist; S.MistBehind += X - P.Pos.X; }
	}
	S.Behind /= std::max(S.Drops, 1);
	S.MistBehind /= std::max(S.Mist, 1);
	S.Across /= std::max(Highs, 1);
	S.High /= std::max(Highs, 1);
	return S;
}

int main()
{
	CHECK(Flow(0.f, 1.f) == 0.f);
	CHECK(Flow(12.f, 0.f) == 0.f);
	CHECK(Flow(4.17f, 1.f) < Flow(8.33f, 1.f) && Flow(8.33f, 1.f) < Flow(12.5f, 1.f));
	CHECK(Flow(8.33f, 0.25f) < Flow(8.33f, 1.f));

	FField Dry, Still;
	Ride(Dry, 12.f, 0.f, 30.f, 2.f);
	Ride(Still, 0.f, 1.f, 30.f, 2.f);
	CHECK(!Dry.Any() && !Still.Any());

	FField F15, F30, F45;
	const FSeen A = Ride(F15, 4.17f, 1.f, 60.f, 3.f), B = Ride(F30, 8.33f, 1.f, 60.f, 3.f), C = Ride(F45, 12.5f, 1.f, 60.f, 3.f);
	std::printf("15/30/45 km/h: drops %d %d %d, mist %d %d %d, top %.0f %.0f %.0f cm, behind %.0f %.0f %.0f cm, mist %.0f %.0f %.0f cm\n",
	            A.Drops, B.Drops, C.Drops, A.Mist, B.Mist, C.Mist, A.Top, B.Top, C.Top, A.Behind, B.Behind, C.Behind,
	            A.MistBehind, B.MistBehind, C.MistBehind);
	CHECK(A.Drops > 0 && A.Drops < B.Drops && B.Drops < C.Drops);
	CHECK(A.Top < B.Top && B.Top < C.Top);
	// At road speed the fan reaches the rider, not several metres above the bike.
	CHECK(B.Top > 70.f && B.Top < 140.f && C.Top < 200.f);
	for (const FParticle& P : F45.Drops)
	{
		if (P.Life > 0.f) { CHECK(P.Pos.X < 12.5f * 100.f * 3.f); }
	}

	// The front wheel sheds a smaller, lower fan.
	FField Front;
	for (int I = 0; I < 180; ++I)
	{
		FWheel W = Rear(8.33f, I * 833.f / 60.f);
		W.bFront = true;
		W.Share = FrontShare;
		Front.Step(1.f / 60.f, {W}, 1.f, {});
	}
	int FrontDrops = 0;
	for (const FParticle& P : Front.Drops)
	{
		if (P.Life <= 0.f) { continue; }
		++FrontDrops;
		CHECK(P.Pos.Z < B.Top);
	}
	CHECK(FrontDrops > 0 && FrontDrops < B.Drops / 2);
	CHECK(B.Behind > 40.f && B.MistBehind > B.Behind);
	CHECK(std::fabs(B.Across) < 4.f);

	// Leaning 15 degrees, the fan leans too: tan(15) = 0.27 of its height.
	FField Lean;
	const FSeen L = Ride(Lean, 8.33f, 1.f, 60.f, 3.f, 0.2618f);
	CHECK(L.Across > 0.15f * L.High && L.Across < 0.45f * L.High);

	// A slow machine sees the same spray.
	FField Slow;
	const FSeen S = Ride(Slow, 8.33f, 1.f, 15.f, 3.f);
	CHECK(std::abs(S.Drops - B.Drops) < B.Drops / 5);
	CHECK(std::fabs(S.Behind - B.Behind) < 0.25f * B.Behind);

	// Stopped, the last of it settles within 2 s; cleared, it goes at once.
	for (int I = 0; I < 60; ++I) { F45.Step(1.f / 30.f, {Rear(0.f, 0.f)}, 1.f, {}); }
	CHECK(!F45.Any());
	F30.Clear();
	CHECK(!F30.Any());

	// A bunch of twelve still fits the pools.
	FField Bunch;
	std::vector<FWheel> Many;
	for (int I = 0; I < 24; ++I) { Many.push_back(Rear(12.f, 300.f * I)); }
	for (int I = 0; I < 90; ++I) { Bunch.Step(1.f / 30.f, Many, 1.f, {}); }
	CHECK(Bunch.Any());
	std::printf("wheel_spray_test: ok\n");
}
