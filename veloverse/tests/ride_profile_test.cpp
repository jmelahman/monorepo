// Checks ProfileVolumes.h without the engine: the defaults, an old profile with no music_vol,
// save/load round trip and clamping. Run with tests/run.sh.
#include "ProfileVolumes.h"

#include <map>
#include <cstdio>
#include <string>

using namespace Veloverse;

static int Failures = 0;

static void Check(bool Ok, const char* What, double Got = 0.0)
{
	std::printf("%s %s (%.3f)\n", Ok ? "ok  " : "FAIL", What, Got);
	Failures += Ok ? 0 : 1;
}

static bool Near(float A, float B) { return A > B - 1e-4f && A < B + 1e-4f; }

int main()
{
	const FProfileAudio Defaults;
	Check(Near(Defaults.MasterVolume, 85.f) && Near(Defaults.BikeVolume, 100.f) &&
	          Near(Defaults.AmbienceVolume, 100.f) && Near(Defaults.MusicVolume, 80.f),
	      "default volumes", Defaults.MusicVolume);

	// An old profile has no music_vol: music gets its sensible default.
	const std::map<std::string, double> Old = {
	    {"master_vol", 50.0}, {"bike_vol", 30.0}, {"ambience_vol", 70.0}};
	FProfileAudio Loaded;
	ReadProfileAudio(
	    [&](const char* Key)
	    {
		    const auto It = Old.find(Key);
		    return It == Old.end() ? std::optional<double>() : std::optional<double>(It->second);
	    },
	    Loaded);
	Check(Near(Loaded.MasterVolume, 50.f) && Near(Loaded.BikeVolume, 30.f) &&
	          Near(Loaded.AmbienceVolume, 70.f),
	      "old profile keeps its saved volumes", Loaded.BikeVolume);
	Check(Near(Loaded.MusicVolume, DefaultMusicVolume), "old profile defaults music", Loaded.MusicVolume);

	// Save and load every volume back, including the new music_vol key.
	FProfileAudio Saved;
	Saved.MasterVolume = 75.f;
	Saved.BikeVolume = 60.f;
	Saved.AmbienceVolume = 45.f;
	Saved.MusicVolume = 35.f;
	std::map<std::string, double> File;
	WriteProfileAudio(Saved, [&](const char* Key, double Value) { File[Key] = Value; });
	Check(File.count("music_vol") == 1 && Near(static_cast<float>(File["music_vol"]), 35.f),
	      "music_vol is saved", static_cast<float>(File["music_vol"]));
	FProfileAudio Reloaded;
	ReadProfileAudio(
	    [&](const char* Key)
	    {
		    const auto It = File.find(Key);
		    return It == File.end() ? std::optional<double>() : std::optional<double>(It->second);
	    },
	    Reloaded);
	Check(Near(Reloaded.MasterVolume, 75.f) && Near(Reloaded.BikeVolume, 60.f) &&
	          Near(Reloaded.AmbienceVolume, 45.f) && Near(Reloaded.MusicVolume, 35.f),
	      "profile volumes round trip", Reloaded.MusicVolume);

	// Values outside 0..100 are clamped, including music.
	const std::map<std::string, double> Wild = {
	    {"master_vol", -10.0}, {"bike_vol", 150.0}, {"ambience_vol", 0.0}, {"music_vol", 250.0}};
	FProfileAudio Clamped;
	ReadProfileAudio(
	    [&](const char* Key)
	    {
		    const auto It = Wild.find(Key);
		    return It == Wild.end() ? std::optional<double>() : std::optional<double>(It->second);
	    },
	    Clamped);
	Check(Near(Clamped.MasterVolume, 0.f) && Near(Clamped.BikeVolume, 100.f) &&
	          Near(Clamped.AmbienceVolume, 0.f) && Near(Clamped.MusicVolume, 100.f),
	      "volumes clamp to 0..100", Clamped.MusicVolume);

	return Failures == 0 ? 0 : 1;
}
