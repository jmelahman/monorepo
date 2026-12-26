// Checks SharedRouteStore.h (the local-folder Workshop stand-in) without the engine.
// Run with tests/run.sh.
#include "SharedRouteStore.h"

#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <sstream>

using namespace Veloverse;
namespace Store = SharedRouteStore;
namespace fs = std::filesystem;

static int Failures = 0;

static void Check(bool Ok, const std::string& What)
{
	if (!Ok)
	{
		std::printf("FAIL %s\n", What.c_str());
		++Failures;
	}
}

static std::string Slurp(const fs::path& Path)
{
	std::ifstream In(Path, std::ios::binary);
	std::ostringstream Out;
	Out << In.rdbuf();
	return Out.str();
}

int main()
{
	char Template[] = "/tmp/shared_route_store_test.XXXXXX";
	const char* TmpStr = ::mkdtemp(Template);
	if (!TmpStr)
	{
		return 1;
	}
	const fs::path Tmp(TmpStr);
	const fs::path Root = Tmp / "workshop";
	Store::FLocalStore Workshop(Root);

	Check(!Store::IsSafeItemId(""), "empty id unsafe");
	Check(!Store::IsSafeItemId("../x"), "path traversal id unsafe");
	Check(!Store::IsSafeItemId("a/b"), "slash id unsafe");
	Check(!Store::IsSafeItemId(std::string(65, 'a')), "long id unsafe");
	Check(Store::IsSafeItemId("item_42-ok"), "normal id safe");

	// Empty store lists nothing.
	Check(Workshop.List().empty(), "empty list");

	// Publish creates one clean item folder with route.json, plus title and preview outside it.
	std::string Id1, Err;
	const SharedRoute::FFile File1{"harbour_isle", SharedRoute::RoadsVersion, true, {"QUAY", "URB_W_6", "GW_N_23"}};
	const std::vector<std::uint8_t> FakePng = {0x89, 'P', 'N', 'G'};
	Check(Workshop.Publish("", "  Harbor\x01  Loop ", File1, FakePng, Id1, Err), "publish first");
	Check(Id1 == "1" && Err.empty(), "first id is 1");
	Check(fs::exists(Root / "items" / "1" / "route.json"), "route.json exists");
	Check(!fs::exists(Root / "items" / "1" / "preview.png"), "preview not inside item folder");
	Check(fs::exists(Root / "previews" / "1.png"), "preview saved outside item folder");
	Check(Slurp(Root / "titles" / "1.txt") == "Harbor Loop", "title cleaned");

	// Verify written route.json parses strictly and fixes fork names.
	std::string Raw;
	Check(SharedRoute::ReadFolder(Root / "items" / "1", Raw) == SharedRoute::EWhy::Ok, "item folder clean");
	SharedRoute::FFile Parsed;
	Check(SharedRoute::Parse(Raw, Parsed) == SharedRoute::EWhy::Ok, "route.json valid");
	Check(Parsed.Stops == std::vector<std::string>{"QUAY", "URB_W_FORK", "GW_N_FORK"}, "fork names fixed");

	// Updating the same item overwrites in place without allocating a new id.
	std::string Id1Again;
	const SharedRoute::FFile File1Edit{"harbour_isle", SharedRoute::RoadsVersion, false, {"QUAY", "URB_E"}};
	Check(Workshop.Publish(Id1, "Harbor Point-to-Point", File1Edit, FakePng, Id1Again, Err), "update first");
	Check(Id1Again == Id1, "same id on update");
	Check(Workshop.List().size() == 1, "still one item after update");
	Check(Workshop.List()[0].Title == "Harbor Point-to-Point", "updated title");
	Check(SharedRoute::ReadFolder(Root / "items" / "1", Raw) == SharedRoute::EWhy::Ok &&
	          SharedRoute::Parse(Raw, Parsed) == SharedRoute::EWhy::Ok && !Parsed.bLoop &&
	          Parsed.Stops == std::vector<std::string>{"QUAY", "URB_E"},
	      "updated route.json");

	// Publishing a second route gets id 2.
	std::string Id2;
	Check(Workshop.Publish("", "Second Ride", File1, {}, Id2, Err) && Id2 == "2", "second id is 2");
	Check(Workshop.List().size() == 2, "two items listed");

	// Invalid inputs fail with plain error and don't create extra items.
	std::string BadId;
	Check(!Workshop.Publish("", "   ", File1, {}, BadId, Err) && !Err.empty(), "empty title refused");
	Check(!Workshop.Publish("", "Bad", {"harbour_isle", 1, true, {"ONLY_ONE"}}, {}, BadId, Err) && !Err.empty(),
	      "invalid route refused");
	Check(!Workshop.Publish("../escape", "Bad", File1, {}, BadId, Err) && !Err.empty(), "unsafe existing id refused");
	Check(Workshop.List().size() == 2, "refused publishes didn't add items");

	// Extra file inside an item folder causes update publish to fail safely.
	std::ofstream(Root / "items" / "2" / "extra.txt") << "x";
	Check(!Workshop.Publish("2", "Blocked", File1, {}, BadId, Err) && !Err.empty(), "refuses dirty item folder");
	// Dirty item is still returned by List() so SharedRoute::Load rejects it explicitly.
	Check(Workshop.List().size() == 2, "dirty item still listed for Load rejection");
	std::string Ignored;
	Check(SharedRoute::ReadFolder(Root / "items" / "2", Ignored) == SharedRoute::EWhy::ExtraFile,
	      "dirty item rejected as ExtraFile");

	// Unsubscribe hides immediately and persists across a fresh FLocalStore instance.
	Check(!Workshop.Unsubscribe("../bad"), "unsafe unsubscribe refused");
	Check(Workshop.Unsubscribe("1"), "unsubscribe 1");
	Store::FLocalStore Reloaded(Root);
	const auto After = Reloaded.List();
	Check(After.size() == 1 && After[0].Id == "2", "removed item stays hidden");

	// OpenItemPage and Browse log actions.
	Reloaded.OpenItemPage("1");
	Reloaded.OpenItemPage("../evil");
	Reloaded.Browse();
	Check(Slurp(Root / "opened.log") == "item 1\nbrowse\n", "actions logged safely");

	// Symlink at items/3 is still listed so SharedRoute::Load rejects it as NoFolder.
	fs::create_directory_symlink(Tmp, Root / "items" / "3");
	Check(SharedRoute::ReadFolder(Root / "items" / "3", Ignored) == SharedRoute::EWhy::NoFolder,
	      "linked item folder rejected");

	fs::remove_all(Tmp);
	std::printf(Failures ? "%d FAILED\n" : "shared route store ok\n", Failures);
	return Failures ? 1 : 0;
}
