#include "WaterfallAudio.h"

#include <cassert>

namespace Audio = Veloverse::WorldLifeAudio;

static void TestDistance()
{
	Audio::FListener Ear;
	Ear.PositionM = {41, -80, 375};
	auto Previous = Audio::WaterfallAt(Ear, Ear.PositionM);
	assert(Previous.Roar == 1 && Previous.Spray == 1 && Previous.Left == Previous.Right);
	for (int I = 1; I <= 270; ++I)
	{
		const auto Next = Audio::WaterfallAt(Ear, {41, -80, 375.0 + I});
		assert(Next.Roar <= Previous.Roar && Next.Spray <= Previous.Spray);
		assert((Next.Roar > 0) == (I < 260));
		assert((Next.Spray > 0) == (I < 85));
		assert(Next.Spray <= Next.Roar);
		assert(Next.Left == Next.Right);
		Previous = Next;
	}
	const auto Road = Audio::WaterfallAt(Ear, {41, -30, 375});
	assert(Road.Roar > 0.8f && Road.Roar < 1 && Road.Spray > 0 && Road.Spray < 0.3f);
	Ear.RightXY = {0, -1, 0};
	const auto Reverse = Audio::WaterfallAt(Ear, {41, -30, 375});
	assert(Road.Right == Reverse.Left && Road.Left == Reverse.Right);
	assert(std::abs(Road.Left * Road.Left + Road.Right * Road.Right - 2.f) < 1.e-5f);
}

struct FEnergy
{
	double Left = 0, Right = 0, Width = 0;
};

static FEnergy Render(Audio::FWaterfall& Falls, int Frames)
{
	FEnergy Sum;
	for (int I = 0; I < Frames; ++I)
	{
		float L = 0, R = 0;
		Falls.Mix(L, R);
		assert(std::abs(L) < 1 && std::abs(R) < 1);
		Sum.Left += L * L;
		Sum.Right += R * R;
		Sum.Width += (L - R) * (L - R);
	}
	return Sum;
}

static void TestMix()
{
	Audio::FWaterfall Falls;
	const auto Right = Audio::WaterfallAt({}, {0, 5, 0});
	const auto Left = Audio::WaterfallAt({}, {0, -5, 0});
	assert(Render(Falls, 512).Left == 0);
	Falls.Aim(Right, false);
	const auto Attack = Render(Falls, 128);
	const auto Full = Render(Falls, Audio::FWaterfall::Rate * 5);
	assert(Full.Right > 6 * Full.Left && Full.Left > 1);
	assert(Attack.Right > 0 && Attack.Right / 128 < Full.Right / 220500 * 0.01);

	// A one-update reset must finish fading the old side even if the new target is live.
	Falls.Aim(Left, true);
	Falls.Aim(Left, false);
	const auto Tail = Render(Falls, 256);
	assert(Tail.Right > Tail.Left && Tail.Left > 0);
	Render(Falls, 1728);
	const auto Restart = Render(Falls, 64);
	assert(Restart.Left < 0.001 && Restart.Right < 0.001);
	const auto Turn = Render(Falls, Audio::FWaterfall::Rate);
	assert(Turn.Left > 6 * Turn.Right);

	Falls.Aim({}, false);
	assert(Render(Falls, 256).Left > 0);
	Render(Falls, 2000);
	const auto Silent = Render(Falls, 4096);
	assert(Silent.Left == 0 && Silent.Right == 0);
	Falls.Aim(Audio::WaterfallAt({}, {5, 0, 0}), false);
	const auto Centre = Render(Falls, Audio::FWaterfall::Rate);
	assert(Centre.Width > 1 && std::abs(Centre.Left - Centre.Right) < 0.15 * Centre.Left);
}

int main()
{
	TestDistance();
	TestMix();
}
