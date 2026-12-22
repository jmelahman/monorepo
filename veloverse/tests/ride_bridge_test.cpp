#include "RideBridge.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>

static void Check(bool Ok, const char* What)
{
	if (!Ok)
	{
		std::printf("FAIL: %s\n", What);
		std::exit(1);
	}
}

int main()
{
	namespace Bridge = Veloverse::Bridge;
	using Bridge::EProbe;
	constexpr float Frame = 1.f / 60.f;

	// On and off the deck.
	{
		Bridge::FDeck Deck;
		Check(!Deck.Update(EProbe::Miss, Frame, false), "off until a bridge is found");
		Check(!Deck.Update(EProbe::Road, Frame, false), "a road is not a bridge");
		Check(Deck.Update(EProbe::Bridge, Frame, false), "a bridge is");
		Check(Deck.Update(EProbe::Miss, Frame, false), "a missed probe changes nothing");
		for (int I = 0; I < 100; ++I)
		{
			Check(Deck.Update(EProbe::Miss, Frame, false), "nor do misses for under two seconds");
		}
		for (int I = 0; I < 30; ++I)
		{
			Deck.Update(EProbe::Miss, Frame, false);
		}
		Check(!Deck.bOn, "but it gives up in the end");
		Check(!Deck.Update(EProbe::Miss, Frame, false), "and stays off");
		Deck.Update(EProbe::Bridge, Frame, false);
		Check(!Deck.Update(EProbe::Road, Frame, false), "off at once onto the road");

		// Over water, only road ends a deck.
		Deck.Update(EProbe::Bridge, Frame, true);
		for (int I = 0; I < 3600; ++I)
		{
			Check(Deck.Update(EProbe::Miss, Frame, true), "a minute of misses over water");
		}
		Check(!Deck.Update(EProbe::Road, Frame, true), "road ends it");
		Check(!Deck.Update(EProbe::Miss, Frame, true), "water alone starts no deck");
	}

	// The fade: all the way in FadeSec, no step bigger than a sample's worth, turning round in place.
	{
		constexpr float Sample = 1.f / 44100.f;
		Bridge::FFade Fade;
		float Last = 0.f;
		auto Run = [&](bool bOn, float Seconds)
		{
			for (int I = 0; I < static_cast<int>(Seconds / Sample); ++I)
			{
				const float Level = Fade.Step(bOn, Sample);
				Check(std::fabs(Level - Last) < 1.6f * Sample / Bridge::FadeSec + 1e-6f, "no click");
				Check(Level >= 0.f && Level <= 1.f, "0..1");
				Last = Level;
			}
		};
		Run(true, 0.7f);
		Check(Last > 0.3f && Last < 0.6f, "half way at half time");
		Run(false, 0.2f);
		Run(true, 2.f);
		Check(Last == 1.f, "all the way in");
		Run(false, Bridge::FadeSec + 0.1f);
		Check(Last == 0.f, "and out");
	}

	// Gusts: in range, smooth, and not a regular beat.
	{
		Bridge::FGusts Gusts;
		float Last = Gusts.Step(0.01f);
		float Low = Last, High = Last;
		float Lengths[8] = {};
		int Count = 0;
		for (int I = 0; I < 60000; ++I)
		{
			const float Level = Gusts.Step(0.01f);
			Check(Level >= Bridge::GustMin && Level <= Bridge::GustMax, "gust in range");
			Check(std::fabs(Level - Last) < 0.02f, "gust is smooth");
			if (Gusts.AtSec == 0.f && Count < 8)
			{
				Lengths[Count++] = Gusts.LengthSec;
			}
			Low = std::fmin(Low, Level);
			High = std::fmax(High, Level);
			Last = Level;
		}
		Check(High - Low > 0.5f, "gusts swing");
		Check(Count == 8 && Lengths[0] != Lengths[1] && Lengths[1] != Lengths[2], "irregular");
	}

	// Stronger with height and open water, giving way to the speed wind.
	Check(Bridge::PlaceGain(18.f, 1.f, 0.f) == 1.f, "full high over open water");
	Check(Bridge::PlaceGain(9.f, 1.f, 0.f) < Bridge::PlaceGain(16.f, 1.f, 0.f), "stronger higher");
	Check(Bridge::PlaceGain(15.f, 0.4f, 0.f) < Bridge::PlaceGain(15.f, 1.f, 0.f), "and in the open");
	Check(Bridge::PlaceGain(0.f, 0.f, 30.f) > 0.f, "never silent on a deck");
	Check(Bridge::SpeedShare(Bridge::FastMps) == Bridge::SpeedShareFast, "gives way at speed");
	{
		// RMS at 60 km/h: the speed wind's (0.021, measured from RideAudio.cpp's filter) and the
		// loudest gust on the best deck, wind and whistle (0.69 RMS out of the resonance).
		constexpr float SpeedWind = 0.021f;
		const float Deck = std::hypot(0.125f * Bridge::WindGain * Bridge::GustMax,
		                              0.69f * Bridge::HumGain * Bridge::GustMax * Bridge::GustMax) *
		                   Bridge::PlaceGain(20.f, 1.f, Bridge::FastMps);
		Check(20.f * std::log10(std::hypot(SpeedWind, Deck) / SpeedWind) < 3.f,
		      "under 3 dB over the speed wind at 60 km/h");
	}

	// Open water round the rider: half a plane of sea is about half.
	{
		const auto Sea = [](double X, double) { return X > 0.0 ? 0.f : 200.f; };
		Check(Bridge::OpenWater(Sea, 1000.0, 0.0) == 1.f, "all water");
		Check(Bridge::OpenWater(Sea, -1000.0, 0.0) == 0.f, "all land");
		Check(Bridge::OpenWater(Sea, 0.0, 0.0) == 0.375f, "a shore");
	}

	std::printf("ride bridge: ok\n");
	return 0;
}
