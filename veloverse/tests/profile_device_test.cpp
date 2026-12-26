// Checks ProfileDevice.h without the engine: defaults, migration from a pre-split profile.json
// (including legacy "grass"), cloud-synced profile with no device.json, local device.json winning
// over stale profile keys, corrupt device.json safety, clamping, round trip, and key stripping.
// Run with tests/run.sh.
#include "ProfileDevice.h"

#include <cstdio>
#include <map>
#include <string>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static bool Near(float A, float B) { return A > B - 1e-4f && A < B + 1e-4f; }

struct FMapJson
{
	std::map<std::string, double> Nums;
	std::map<std::string, bool> Bools;

	std::optional<double> Num(const char* Key) const
	{
		const auto It = Nums.find(Key);
		return It == Nums.end() ? std::optional<double>() : std::optional<double>(It->second);
	}
	std::optional<bool> Bool(const char* Key) const
	{
		const auto It = Bools.find(Key);
		return It == Bools.end() ? std::optional<bool>() : std::optional<bool>(It->second);
	}
	void Remove(const char* Key)
	{
		Nums.erase(Key);
		Bools.erase(Key);
	}
};

int main()
{
	const FProfileDevice Defaults;
	Check(Defaults.GraphicsQuality == 2 && Defaults.Upscaling == 1 && !Defaults.bTuneGraphics &&
	          Near(Defaults.Grass, 100.f) && Near(Defaults.HudScale, 100.f) && !Defaults.bFps,
	      "default device settings", Defaults.GraphicsQuality);

	// Pre-split profile.json with all six machine settings and no device.json migrates every value.
	{
		FMapJson Profile;
		Profile.Nums = {{"xp", 4200.0},
		                {"ftp_w", 265.0},
		                {"graphics_quality", 3.0},
		                {"upscaling", 0.0},
		                {"grass_reach", 135.0},
		                {"hud_scale", 85.0}};
		Profile.Bools = {{"set_up", true}, {"tune_graphics", true}, {"fps", true}};
		FMapJson Device;
		FProfileDevice Out;
		const EDeviceSource Src = ResolveProfileDevice(
		    false, [&](const char* K) { return Device.Num(K); }, [&](const char* K) { return Device.Bool(K); },
		    [&](const char* K) { return Profile.Num(K); }, [&](const char* K) { return Profile.Bool(K); }, Out);
		Check(Src == EDeviceSource::MigratedFromProfile, "pre-split profile migrates", static_cast<int>(Src));
		Check(Out.GraphicsQuality == 3 && Out.Upscaling == 0 && Out.bTuneGraphics && Near(Out.Grass, 135.f) &&
		          Near(Out.HudScale, 85.f) && Out.bFps,
		      "migrated profile keeps all six device settings", Out.Grass);

		StripProfileDeviceKeys([&](const char* K) { Profile.Remove(K); });
		Check(Profile.Nums.size() == 2 && Profile.Nums["xp"] == 4200.0 && Profile.Nums["ftp_w"] == 265.0 &&
		          Profile.Bools.size() == 1 && Profile.Bools["set_up"],
		      "stripping device keys keeps every rider setting", Profile.Nums.size());
	}

	// Pre-split profile.json with only legacy "grass" and one other key migrates and defaults the rest.
	{
		FMapJson Profile;
		Profile.Nums = {{"grass", 100.0}, {"xp", 100.0}};
		Profile.Bools = {{"fps", true}};
		FMapJson Empty;
		FProfileDevice Out;
		const EDeviceSource Src = ResolveProfileDevice(
		    false, [&](const char* K) { return Empty.Num(K); }, [&](const char* K) { return Empty.Bool(K); },
		    [&](const char* K) { return Profile.Num(K); }, [&](const char* K) { return Profile.Bool(K); }, Out);
		Check(Src == EDeviceSource::MigratedFromProfile, "legacy grass triggers migration", static_cast<int>(Src));
		Check(Near(Out.Grass, 80.f) && Out.bFps && Out.GraphicsQuality == 2 && Out.Upscaling == 1 &&
		          !Out.bTuneGraphics && Near(Out.HudScale, 100.f),
		      "legacy grass converts 100->80 and missing keys default", Out.Grass);
		StripProfileDeviceKeys([&](const char* K) { Profile.Remove(K); });
		Check(Profile.Nums.size() == 1 && Profile.Nums["xp"] == 100.0 && Profile.Bools.empty(),
		      "legacy grass is stripped along with device keys", Profile.Nums.size());
	}

	// grass_reach wins over legacy grass when both are present.
	{
		FMapJson Profile;
		Profile.Nums = {{"grass_reach", 115.0}, {"grass", 100.0}};
		FProfileDevice Out;
		ReadProfileDevice([&](const char* K) { return Profile.Num(K); },
		                  [&](const char* K) { return Profile.Bool(K); }, Out);
		Check(Near(Out.Grass, 115.f), "grass_reach beats legacy grass", Out.Grass);
	}

	// Cloud-synced profile.json from another PC with no device.json and no device keys uses defaults.
	{
		FMapJson Synced;
		Synced.Nums = {{"xp", 9999.0}, {"ftp_w", 280.0}, {"weight_kg", 72.0}, {"goal_period", 1.0}};
		Synced.Bools = {{"imperial", true}, {"set_up", true}};
		FMapJson Empty;
		FProfileDevice Out;
		const EDeviceSource Src = ResolveProfileDevice(
		    false, [&](const char* K) { return Empty.Num(K); }, [&](const char* K) { return Empty.Bool(K); },
		    [&](const char* K) { return Synced.Num(K); }, [&](const char* K) { return Synced.Bool(K); }, Out);
		Check(Src == EDeviceSource::Defaults, "synced profile without device.json uses defaults",
		      static_cast<int>(Src));
		Check(Out.GraphicsQuality == 2 && Out.Upscaling == 1 && !Out.bTuneGraphics && Near(Out.Grass, 100.f) &&
		          Near(Out.HudScale, 100.f) && !Out.bFps,
		      "synced profile gets default graphics settings", Out.GraphicsQuality);
	}

	// Existing device.json always wins over stale keys in profile.json (even when partial).
	{
		FMapJson LocalDevice;
		LocalDevice.Nums = {{"graphics_quality", 1.0}};
		FMapJson StaleProfile;
		StaleProfile.Nums = {{"graphics_quality", 3.0}, {"upscaling", 0.0}, {"grass_reach", 150.0},
		                     {"hud_scale", 75.0}};
		StaleProfile.Bools = {{"tune_graphics", true}, {"fps", true}};
		FProfileDevice Out;
		const EDeviceSource Src = ResolveProfileDevice(
		    true, [&](const char* K) { return LocalDevice.Num(K); },
		    [&](const char* K) { return LocalDevice.Bool(K); },
		    [&](const char* K) { return StaleProfile.Num(K); },
		    [&](const char* K) { return StaleProfile.Bool(K); }, Out);
		Check(Src == EDeviceSource::DeviceFile, "local device.json takes precedence", static_cast<int>(Src));
		Check(Out.GraphicsQuality == 1 && Out.Upscaling == 1 && !Out.bTuneGraphics && Near(Out.Grass, 100.f) &&
		          Near(Out.HudScale, 100.f) && !Out.bFps,
		      "stale profile keys cannot override partial device.json", Out.GraphicsQuality);
	}

	// Unreadable/corrupt device.json (file exists, no readable keys) keeps defaults instead of profile keys.
	{
		FMapJson Unreadable;
		FMapJson StaleProfile;
		StaleProfile.Nums = {{"graphics_quality", 3.0}};
		StaleProfile.Bools = {{"fps", true}};
		FProfileDevice Out;
		const EDeviceSource Src = ResolveProfileDevice(
		    true, [&](const char* K) { return Unreadable.Num(K); },
		    [&](const char* K) { return Unreadable.Bool(K); },
		    [&](const char* K) { return StaleProfile.Num(K); },
		    [&](const char* K) { return StaleProfile.Bool(K); }, Out);
		Check(Src == EDeviceSource::DeviceFile && Out.GraphicsQuality == 2 && !Out.bFps,
		      "unreadable device.json uses defaults without falling back", Out.GraphicsQuality);
	}

	// Save and load round trip writes all six device keys.
	{
		FProfileDevice Saved;
		Saved.GraphicsQuality = -1;
		Saved.Upscaling = 3;
		Saved.bTuneGraphics = true;
		Saved.Grass = 65.f;
		Saved.HudScale = 120.f;
		Saved.bFps = true;
		FMapJson File;
		WriteProfileDevice(
		    Saved, [&](const char* K, double V) { File.Nums[K] = V; },
		    [&](const char* K, bool V) { File.Bools[K] = V; });
		Check(File.Nums.size() == 4 && File.Bools.size() == 2, "device.json writes exactly six keys",
		      File.Nums.size() + File.Bools.size());
		FProfileDevice Reloaded;
		ReadProfileDevice([&](const char* K) { return File.Num(K); },
		                  [&](const char* K) { return File.Bool(K); }, Reloaded);
		Check(Reloaded.GraphicsQuality == -1 && Reloaded.Upscaling == 3 && Reloaded.bTuneGraphics &&
		          Near(Reloaded.Grass, 65.f) && Near(Reloaded.HudScale, 120.f) && Reloaded.bFps,
		      "device settings round trip", Reloaded.HudScale);
	}

	// Out-of-range values clamp cleanly, including legacy grass.
	{
		FMapJson Wild;
		Wild.Nums = {{"graphics_quality", 9.0}, {"upscaling", -4.0}, {"grass_reach", 500.0}, {"hud_scale", 10.0}};
		FProfileDevice Out;
		ReadProfileDevice([&](const char* K) { return Wild.Num(K); },
		                  [&](const char* K) { return Wild.Bool(K); }, Out);
		Check(Out.GraphicsQuality == 3 && Out.Upscaling == 0 && Near(Out.Grass, 160.f) && Near(Out.HudScale, 70.f),
		      "out-of-range device values clamp high/low", Out.HudScale);

		FMapJson Low;
		Low.Nums = {{"graphics_quality", -5.0}, {"upscaling", 9.0}, {"grass", 0.0}, {"hud_scale", 999.0}};
		FProfileDevice OutLow;
		ReadProfileDevice([&](const char* K) { return Low.Num(K); },
		                  [&](const char* K) { return Low.Bool(K); }, OutLow);
		Check(OutLow.GraphicsQuality == -1 && OutLow.Upscaling == 3 && Near(OutLow.Grass, 20.f) &&
		          Near(OutLow.HudScale, 125.f),
		      "out-of-range device values clamp low/high and legacy grass", OutLow.Grass);
	}

	return Failures == 0 ? 0 : 1;
}
