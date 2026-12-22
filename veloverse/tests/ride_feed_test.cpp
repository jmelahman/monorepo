// The ride's sound under uneven frame times: nothing the game thread does between frames leaves
// the mixer short.
#include "RideFeed.h"

#include <algorithm>
#include <atomic>
#include <chrono>
#include <cstdio>
#include <cstdlib>
#include <thread>

#define CHECK(x)                                                                                   \
	do                                                                                             \
	{                                                                                              \
		if (!(x))                                                                                  \
		{                                                                                          \
			std::printf("FAIL %s:%d: %s\n", __FILE__, __LINE__, #x);                               \
			std::exit(1);                                                                          \
		}                                                                                          \
	} while (false)

namespace
{
constexpr int Rate = 44100;
constexpr int Channels = 2;
// The mixer takes 1024 frames at a time.
constexpr int Block = 1024 * Channels;
// A slow ride's frames, ms: ordinary ones, hitches, and a run at 8 to 9 fps.
constexpr int FrameMs[] = {16, 17, 16, 120, 16, 300, 16, 33, 110, 125, 118, 112, 300, 300, 16};

struct FSource
{
	int State = 0; // the game's frame number
	int Made = 0;  // samples
	int Heard = 0; // the state the last block was made from
};

// Plays the frames against a mixer that takes a block whenever the last one has run out, and
// returns the samples it was short. Without Pull, the sound is queued once a frame, QueueMs ahead.
int Missing(bool bPull, int QueueMs, int& Taken)
{
	FSource Source;
	Veloverse::Feed::THandOver<FSource> Feed(&Source);
	int Queued = 0, Short = 0;
	double GameMs = 0.0, AudioMs = 0.0;
	Taken = 0;
	for (int Frame = 0; Frame < 10 * static_cast<int>(std::size(FrameMs)); ++Frame)
	{
		{
			const auto Held = Feed.Lock();
			Source.State = Frame;
		}
		if (!bPull)
		{
			Queued = std::max(Queued, Rate * QueueMs / 1000 * Channels);
		}
		GameMs += FrameMs[Frame % std::size(FrameMs)];
		for (; AudioMs < GameMs; AudioMs += 1000.0 * Block / Channels / Rate)
		{
			if (bPull && Queued < Block)
			{
				Feed.Pull(Block - Queued, Channels, [&](FSource& From, int Frames)
				{
					From.Made += Frames * Channels;
					From.Heard = From.State;
					Queued += Frames * Channels;
				});
				// What is heard is made from the frame being played, not an older one.
				CHECK(Source.Heard == Frame);
			}
			const int Got = std::min(Queued, Block);
			Queued -= Got;
			Short += Block - Got;
			Taken += Block;
		}
	}
	return Short;
}

void TestNoGapAtAnyFrameTime()
{
	int Taken = 0;
	CHECK(Missing(true, 0, Taken) == 0);
	CHECK(Taken > 0);
	// The model does see gaps: queuing 100 ms once a frame, as before, leaves them.
	CHECK(Missing(false, 100, Taken) > Taken / 10);
}

void TestPullsWhileTheGameIsBusy()
{
	FSource Source;
	Veloverse::Feed::THandOver<FSource> Feed(&Source);
	std::atomic<int> Pulls{0};
	std::atomic<bool> bDone{false};
	std::thread Audio([&]
	{
		while (!bDone)
		{
			Feed.Pull(Block, Channels, [&](FSource&, int Frames)
			{
				CHECK(Frames == Block / Channels);
				++Pulls;
			});
			std::this_thread::sleep_for(std::chrono::milliseconds(1));
		}
	});
	for (const int Ms : {120, 300})
	{
		const int Before = Pulls;
		std::this_thread::sleep_for(std::chrono::milliseconds(Ms)); // one slow frame
		CHECK(Pulls > Before);
	}
	{
		// While the game changes the source, nothing reads it.
		const auto Held = Feed.Lock();
		const int Before = Pulls;
		std::this_thread::sleep_for(std::chrono::milliseconds(20));
		CHECK(Pulls == Before);
	}
	Feed.Detach();
	const int After = Pulls;
	std::this_thread::sleep_for(std::chrono::milliseconds(20));
	CHECK(Pulls == After);
	bDone = true;
	Audio.join();
}
} // namespace

int main()
{
	TestNoGapAtAnyFrameTime();
	TestPullsWhileTheGameIsBusy();
	std::printf("ride feed tests passed\n");
	return 0;
}
