// The automatic graphics quality: after the first launch's guess, the first rides measure the frame
// rate and step the preset down until the slow frames hold about 30 fps, or up while a GPU has plenty
// of room, then settle. Plain C++, tested in tests/quality_tuner_test.cpp.
#pragma once

#include <algorithm>
#include <cstddef>
#include <vector>

namespace Veloverse
{
// The upscaling that goes with each preset (0 Low .. 3 Epic): Performance (50%) on Low, Balanced
// (67%) on Medium, Quality (75%) above.
inline int UpscalingFor(int Quality) { return Quality <= 0 ? 3 : Quality == 1 ? 2 : 1; }

enum class ETune
{
	Hold,    // measuring
	Down,    // the slow frames fell under the floor: one preset lower
	Up,      // they had room to spare: one preset higher
	Settled, // steady for long enough: stop tuning
};

class FQualityTuner
{
public:
	static constexpr double Grace = 10.0;  // s after a start or a change, while shaders and grass settle
	static constexpr double Window = 30.0; // s of riding each verdict is made from
	static constexpr double Floor = 25.0;  // fps the slow frames must hold before offering a step down
	static constexpr double LowFloor = 20.0; // lower floor before offering the drop from Medium to Low
	static constexpr double Roomy = 57.0;  // fps they must hold to try a preset higher (60 Hz vsync's 58)
	static constexpr int SettleWindows = 6; // three minutes without a change settles it

	// One frame of Dt seconds ridden; at the end of a window, the verdict on it.
	ETune Add(double Dt, double MinFps = Floor)
	{
		if (Dt <= 0.0 || Dt > 0.5) // a pause, a load or a hitch, not the frame rate
		{
			return ETune::Hold;
		}
		if (Waited < Grace)
		{
			Waited += Dt;
			return ETune::Hold;
		}
		Frames.push_back(Dt);
		Measured += Dt;
		if (Measured < Window)
		{
			return ETune::Hold;
		}
		SlowFps = SlowFramesFps();
		Frames.clear();
		Measured = 0.0;
		if (SlowFps < MinFps)
		{
			bMayRise = false; // came down from it once: don't try it again
			Restart();
			return ETune::Down;
		}
		if (SlowFps > Roomy && bMayRise)
		{
			Restart();
			return ETune::Up;
		}
		return ++Good >= SettleWindows ? ETune::Settled : ETune::Hold;
	}

	// After the preset changes, or a new ride: wait out the grace again and start a fresh window.
	void Restart()
	{
		Waited = 0.0;
		Measured = 0.0;
		Good = 0;
		Frames.clear();
	}

	// The frame rate of the slowest tenth of the window's frames, which is what stutters.
	double SlowFramesFps() const
	{
		if (Frames.empty())
		{
			return 0.0;
		}
		std::vector<double> Sorted = Frames;
		const std::size_t At = Sorted.size() * 9 / 10;
		std::nth_element(Sorted.begin(), Sorted.begin() + At, Sorted.end());
		return 1.0 / Sorted[At];
	}

	bool bMayRise = true;
	double SlowFps = 0.0; // the last window's
	int Good = 0;         // windows in a row without a change

private:
	double Waited = 0.0;
	double Measured = 0.0;
	std::vector<double> Frames;
};
} // namespace Veloverse
