// The machine-specific settings kept in device.json (never synced by Steam Cloud), split out of
// profile.json. Plain C++ so tests/run.sh can check defaults, clamping, legacy migration and the
// split without the engine; RideRecord.cpp is the file side.
#pragma once

#include <algorithm>
#include <array>
#include <cmath>
#include <optional>
#include <string_view>

namespace Veloverse
{
constexpr int DefaultGraphicsQuality = 2; // 0 Low, 1 Medium, 2 High (default), 3 Epic; -1 custom
constexpr int DefaultUpscaling = 1;       // 0 Off (100%), 1 Quality (75%), 2 Balanced (67%), 3 Performance (50%)
constexpr bool DefaultTuneGraphics = false;
constexpr float DefaultGrassReach = 100.f; // % of standard reach (GrassReach.h)
constexpr float DefaultHudScale = 100.f;   // % of 0.90x base HUD scale (70..125)
constexpr bool DefaultShowFps = false;

// Keys stored in device.json, plus legacy "grass" migrated into "grass_reach" on load.
inline constexpr std::array<std::string_view, 6> DeviceSettingKeys = {
    "graphics_quality", "upscaling", "tune_graphics", "grass_reach", "hud_scale", "fps"};
inline constexpr std::string_view LegacyGrassKey = "grass";

struct FProfileDevice
{
	int GraphicsQuality = DefaultGraphicsQuality;
	int Upscaling = DefaultUpscaling;
	bool bTuneGraphics = DefaultTuneGraphics;
	float Grass = DefaultGrassReach;
	float HudScale = DefaultHudScale;
	bool bFps = DefaultShowFps;
};

enum class EDeviceSource
{
	Defaults,            // no device.json and no device keys in profile.json (e.g. synced to a new PC)
	DeviceFile,          // device.json exists (local machine settings always win)
	MigratedFromProfile, // no device.json yet; at least one device key came from a pre-split profile.json
};

// Reads any of the six device settings (or legacy "grass") present via GetNumber/GetBool into Out.
// Returns true if at least one key was found. Missing keys leave Out unchanged.
template <typename LookupNumber, typename LookupBool>
inline bool ReadProfileDevice(LookupNumber GetNumber, LookupBool GetBool, FProfileDevice& Out)
{
	bool bFound = false;
	if (const std::optional<double> V = GetNumber("graphics_quality"))
	{
		Out.GraphicsQuality = std::clamp(static_cast<int>(*V), -1, 3);
		bFound = true;
	}
	if (const std::optional<double> V = GetNumber("upscaling"))
	{
		Out.Upscaling = std::clamp(static_cast<int>(*V), 0, 3);
		bFound = true;
	}
	if (const std::optional<bool> V = GetBool("tune_graphics"))
	{
		Out.bTuneGraphics = *V;
		bFound = true;
	}
	// "grass_reach" is % of the standard reach (1.25 of the grass's own distance, 15 Nov);
	// "grass" before it was % of the grass's own distance, so 125 there is 100 here.
	if (const std::optional<double> V = GetNumber("grass_reach"))
	{
		Out.Grass = std::clamp(static_cast<float>(*V), 20.f, 160.f);
		bFound = true;
	}
	else if (const std::optional<double> Legacy = GetNumber("grass"))
	{
		Out.Grass = std::clamp(static_cast<float>(std::round(static_cast<float>(*Legacy) / 1.25f)), 20.f, 160.f);
		bFound = true;
	}
	if (const std::optional<double> V = GetNumber("hud_scale"))
	{
		Out.HudScale = std::clamp(static_cast<float>(*V), 70.f, 125.f);
		bFound = true;
	}
	if (const std::optional<bool> V = GetBool("fps"))
	{
		Out.bFps = *V;
		bFound = true;
	}
	return bFound;
}

template <typename PutNumber, typename PutBool>
inline void WriteProfileDevice(const FProfileDevice& In, PutNumber SetNumber, PutBool SetBool)
{
	SetNumber("graphics_quality", In.GraphicsQuality);
	SetNumber("upscaling", In.Upscaling);
	SetBool("tune_graphics", In.bTuneGraphics);
	SetNumber("grass_reach", In.Grass);
	SetNumber("hud_scale", In.HudScale);
	SetBool("fps", In.bFps);
}

// Removes all device keys (and legacy "grass") from a profile object.
template <typename RemoveKey>
inline void StripProfileDeviceKeys(RemoveKey Remove)
{
	for (const std::string_view Key : DeviceSettingKeys)
	{
		Remove(Key.data());
	}
	Remove(LegacyGrassKey.data());
}

// Chooses where machine-specific settings come from. If device.json already exists on this PC, it
// always wins and profile.json's device keys (if any) are ignored. If device.json is absent, a
// pre-split profile.json migrates its keys; a cloud-synced profile.json without them keeps defaults.
template <typename DNum, typename DBool, typename PNum, typename PBool>
inline EDeviceSource ResolveProfileDevice(bool bHasDeviceFile, DNum DeviceNumber, DBool DeviceBool,
                                          PNum ProfileNumber, PBool ProfileBool, FProfileDevice& Out)
{
	Out = FProfileDevice{};
	if (bHasDeviceFile)
	{
		ReadProfileDevice(DeviceNumber, DeviceBool, Out);
		return EDeviceSource::DeviceFile;
	}
	return ReadProfileDevice(ProfileNumber, ProfileBool, Out) ? EDeviceSource::MigratedFromProfile
	                                                          : EDeviceSource::Defaults;
}
} // namespace Veloverse
