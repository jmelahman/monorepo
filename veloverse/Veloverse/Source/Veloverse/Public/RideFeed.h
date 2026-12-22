// How the ride's sound reaches the mixer: the audio thread pulls what it is about to play, so no
// frame, however slow, can leave it short. The game thread holds the same lock while it changes
// what the sound is made from. Engine-free, so tests/ride_feed_test.cpp covers it; RideAudio.cpp
// uses it.
#pragma once

#include <mutex>

namespace Veloverse::Feed
{

template <class TSource>
class THandOver
{
public:
	explicit THandOver(TSource* InSource) : Source(InSource) {}

	// Held by the game thread around every change to the source.
	[[nodiscard]] std::unique_lock<std::mutex> Lock() { return std::unique_lock<std::mutex>(Mutex); }

	// The source is going away: waits for a pull in progress, and there are none after it.
	void Detach()
	{
		const auto Held = Lock();
		Source = nullptr;
	}

	// The audio thread: Make(source, frames) for what the mixer is short of, counted in samples
	// over all channels.
	template <class TMake>
	void Pull(int SamplesShort, int Channels, TMake&& Make)
	{
		const auto Held = Lock();
		if (Source && SamplesShort > 0 && Channels > 0)
		{
			Make(*Source, (SamplesShort + Channels - 1) / Channels);
		}
	}

private:
	std::mutex Mutex;
	TSource* Source;
};

} // namespace Veloverse::Feed
