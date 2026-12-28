#include "WorkoutDelete.h"

#include <cassert>
#include <chrono>
#include <fstream>
#include <vector>

namespace fs = std::filesystem;
using Veloverse::DeleteWorkoutFile;

int main()
{
	const auto Stamp = std::chrono::steady_clock::now().time_since_epoch().count();
	const fs::path Root = fs::temp_directory_path() / ("vv-workout-delete-" + std::to_string(Stamp));
	assert(fs::create_directory(Root));
	struct FCleanup
	{
		fs::path Path;
		~FCleanup() { std::error_code Ec; fs::remove_all(Path, Ec); }
	} Cleanup{Root};

	const fs::path Profile = Root / "Profile", Workouts = Profile / "Workouts";
	assert(fs::create_directories(Workouts / "sub"));
	const auto Put = [](const fs::path& Path) { assert(std::ofstream(Path) << "contents"); };
	Put(Workouts / "session.zwo");
	Put(Workouts / "session.ERG");
	Put(Workouts / fs::path(u8"Après le vélo.mrc"));
	Put(Workouts / "session.zwo.bak");
	Put(Workouts / "session.fit");
	Put(Workouts / "sub" / "session.zwo");
	Put(Profile / "session.zwo");

	assert(!DeleteWorkoutFile(Profile, "session.zwo"));
	assert(!fs::exists(Workouts / "session.zwo"));
	assert(fs::exists(Workouts / "session.ERG"));
	assert(!DeleteWorkoutFile(Profile, "session.ERG"));
	assert(!DeleteWorkoutFile(Profile, "Après le vélo.mrc"));

	assert(fs::create_directory(Workouts / "dir.zwo"));
	fs::create_symlink(Profile / "session.zwo", Workouts / "link.zwo");
	fs::create_symlink(Workouts / "missing.zwo", Workouts / "broken.zwo");
	fs::create_hard_link(Profile / "session.zwo", Workouts / "hard.mrc");
	fs::create_directory_symlink(Profile, Root / "LinkedProfile");
	assert(fs::create_directory(Root / "OtherProfile"));
	fs::create_directory_symlink(Workouts, Root / "OtherProfile" / "Workouts");
	Put(Workouts / "keep.zwo");
	assert(DeleteWorkoutFile(Root / "LinkedProfile", "keep.zwo"));
	assert(DeleteWorkoutFile(Root / "OtherProfile", "keep.zwo"));
	assert(DeleteWorkoutFile(Profile / ".." / "Profile", "keep.zwo"));
	for (const std::string& Bad : std::vector<std::string>{
	         "", ".", "..", "../session.zwo", "..\\session.zwo", "sub/session.zwo", "sub/../keep.zwo",
	         (Profile / "session.zwo").string(), "session.zwo.bak", "session.fit", "missing.zwo", ".zwo",
	         "dir.zwo", "link.zwo", "broken.zwo", "hard.mrc", std::string("keep.zwo\0.zwo", 13), "C:keep.zwo"})
	{
		assert(DeleteWorkoutFile(Profile, Bad));
	}
	assert(fs::exists(Profile / "session.zwo"));
	assert(fs::exists(Workouts / "keep.zwo"));
	assert(fs::exists(Workouts / "session.zwo.bak"));
	assert(fs::exists(Workouts / "session.fit"));
	assert(fs::exists(Workouts / "sub" / "session.zwo"));
	assert(fs::is_directory(Workouts / "dir.zwo"));
	assert(fs::is_symlink(Workouts / "link.zwo"));
	assert(fs::is_symlink(Workouts / "broken.zwo"));
	assert(fs::exists(Workouts / "hard.mrc"));
}
