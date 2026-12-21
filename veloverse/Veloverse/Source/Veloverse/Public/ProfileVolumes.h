// The audio volumes saved in FRideProfile. Plain C++ so tests/run.sh can check the defaults,
// clamping and keys without the engine; RideRecord.cpp is the file side.
#pragma once

#include <optional>

namespace Veloverse
{
constexpr float DefaultMasterVolume = 85.f;
constexpr float DefaultBikeVolume = 100.f;
constexpr float DefaultAmbienceVolume = 100.f;
constexpr float DefaultMusicVolume = 80.f;

struct FProfileAudio
{
	float MasterVolume = DefaultMasterVolume;
	float BikeVolume = DefaultBikeVolume;
	float AmbienceVolume = DefaultAmbienceVolume;
	float MusicVolume = DefaultMusicVolume;
};

inline float ClampVolumePercent(double Value)
{
	const double Clamped = Value < 0.0 ? 0.0 : Value > 100.0 ? 100.0 : Value;
	return static_cast<float>(Clamped);
}

// A missing key (a profile from before that volume existed) keeps its default.
template <typename Lookup>
inline void ReadProfileAudio(Lookup Get, FProfileAudio& Out)
{
	if (const std::optional<double> V = Get("master_vol"))
	{
		Out.MasterVolume = ClampVolumePercent(*V);
	}
	if (const std::optional<double> V = Get("bike_vol"))
	{
		Out.BikeVolume = ClampVolumePercent(*V);
	}
	if (const std::optional<double> V = Get("ambience_vol"))
	{
		Out.AmbienceVolume = ClampVolumePercent(*V);
	}
	if (const std::optional<double> V = Get("music_vol"))
	{
		Out.MusicVolume = ClampVolumePercent(*V);
	}
}

template <typename Put>
inline void WriteProfileAudio(const FProfileAudio& In, Put Set)
{
	Set("master_vol", In.MasterVolume);
	Set("bike_vol", In.BikeVolume);
	Set("ambience_vol", In.AmbienceVolume);
	Set("music_vol", In.MusicVolume);
}
} // namespace Veloverse
