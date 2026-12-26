// Checks SharedRoute.h without the engine: the sample files under testdata/shared_routes (each
// against the reason expected.txt gives), and the cases git can't hold (links, pipes, sizes).
// Run with tests/run.sh.
#include "SharedRoute.h"

#include <cmath>
#include <cstdio>
#include <cstdlib>
#include <map>
#include <sstream>

#include <sys/stat.h>

using namespace Veloverse;
using SharedRoute::EWhy;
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

static const char* Name(EWhy Why)
{
	static constexpr const char* Names[] = {
	    "Ok",       "NeedsMap",     "NoLongerFits",  "NoFolder",     "NoFile",    "ExtraFile", "NotRegular",
	    "TooBig",   "Unreadable",   "NotJson",       "Escape",       "UnknownField",
	    "RepeatedField", "MissingField", "WrongType", "TooDeep",     "BadVersion", "BadMap",   "StopCount",
	    "BadStop"};
	return Names[static_cast<int>(Why)];
}

static void Is(EWhy Got, EWhy Want, const std::string& What)
{
	Check(Got == Want, What + ": " + Name(Got) + ", wanted " + Name(Want));
}

// A ring of roads through an unnamed fork (by the name given), and a road nothing else reaches.
static FRoadNetwork Roads(const char* Fork)
{
	FRoadNetwork Net;
	const std::vector<std::pair<std::string, FPoint3>> At = {
	    {"QUAY", {0, 0, 0}},        {"URB_W", {500, 0, 0}},  {Fork, {800, 300, 10}},
	    {"J606_N", {500, 600, 20}}, {"URB_E", {0, 600, 0}},  {"ISLE", {5000, 0, 0}},
	    {"ISLE2", {5500, 0, 0}}};
	for (const auto& [Id, P] : At)
	{
		Net.Nodes.push_back({Id, Id == "QUAY" ? "Harbor Quay" : Id, true, P});
	}
	auto Road = [&](int A, int B)
	{
		FNetRoad R{At[A].first, At[B].first, {}, {"Harbor"}};
		const FPoint3 P = At[A].second, Q = At[B].second;
		const int N = static_cast<int>(std::hypot(Q.X - P.X, Q.Y - P.Y));
		for (int K = 0; K <= N; ++K)
		{
			const double F = static_cast<double>(K) / N;
			R.Points.push_back({P.X + (Q.X - P.X) * F, P.Y + (Q.Y - P.Y) * F, P.Z + (Q.Z - P.Z) * F});
		}
		Net.Roads.push_back(R);
	};
	Road(0, 1);
	Road(1, 2);
	Road(2, 3);
	Road(3, 4);
	Road(4, 0);
	Road(5, 6);
	// Every way across each junction but straight back.
	for (const FNetNode& N : Net.Nodes)
	{
		std::vector<std::pair<int, bool>> Ends;
		for (size_t R = 0; R < Net.Roads.size(); ++R)
		{
			if (Net.Roads[R].A == N.Id)
			{
				Ends.push_back({static_cast<int>(R), false});
			}
			if (Net.Roads[R].B == N.Id)
			{
				Ends.push_back({static_cast<int>(R), true});
			}
		}
		for (const auto& [I, IB] : Ends)
		{
			for (const auto& [J, JB] : Ends)
			{
				if (I != J || IB != JB)
				{
					Net.Turns.push_back({N.Id, I, IB, J, !JB, {}});
				}
			}
		}
	}
	Net.Index();
	return Net;
}

static const FRoadNetwork OldWorld = Roads("URB_W_6");
static const FRoadNetwork NewWorld = Roads("URB_W_FORK");

static SharedRoute::FRoadsFor Installed(const FRoadNetwork& Net)
{
	return [&Net](const std::string& Map) { return Map == "harbour_isle" ? &Net : nullptr; };
}

static std::string Slurp(const fs::path& Path)
{
	std::ifstream In(Path, std::ios::binary);
	std::ostringstream Out;
	Out << In.rdbuf();
	return Out.str();
}

static void Put(const fs::path& Path, const std::string& Text)
{
	std::ofstream(Path, std::ios::binary) << Text;
}

static void Samples()
{
	const fs::path Data = fs::path(__FILE__).parent_path() / "testdata" / "shared_routes";
	std::ifstream List(Data / "expected.txt");
	std::map<std::string, std::string> Want;
	for (std::string Case, Why; List >> Case >> Why;)
	{
		Want[Case] = Why;
	}
	Check(Want.size() > 60, "expected.txt read");
	size_t Folders = 0;
	for (const auto& Entry : fs::directory_iterator(Data))
	{
		if (!Entry.is_directory())
		{
			continue;
		}
		++Folders;
		const std::string Case = Entry.path().filename().string();
		for (const FRoadNetwork* Net : {&OldWorld, &NewWorld})
		{
			const SharedRoute::FShared Got = SharedRoute::Load({Entry.path(), ""}, Installed(*Net));
			Check(Want.count(Case) && Want[Case] == Name(Got.Why),
			      Case + ": " + Name(Got.Why) + ", wanted " + Want[Case]);
			Check((Got.Why == EWhy::Ok) == (Got.Metres > 0), Case + ": distance only when rideable");
			Check(!Got.Name.empty(), Case + ": has a name");
		}
	}
	Check(Folders == Want.size(), "every expected sample is there");
}

static void Folders(const fs::path& Tmp)
{
	const std::string Good = SharedRoute::Write({"harbour_isle", 1, true, {"QUAY", "J606_N"}});
	auto Fresh = [&](const char* Case)
	{
		fs::create_directories(Tmp / Case);
		return Tmp / Case;
	};
	auto Why = [&](const fs::path& Folder)
	{ return SharedRoute::Load({Folder, ""}, Installed(OldWorld)).Why; };
	Put(Tmp / "outside.json", Good);

	const fs::path Plain = Fresh("plain");
	Put(Plain / "route.json", Good);
	Is(Why(Plain), EWhy::Ok, "plain folder");
	Is(Why(Plain.string() + "/"), EWhy::Ok, "trailing slash");

	const fs::path Full = Fresh("full");
	Put(Full / "route.json", Good + std::string(SharedRoute::MaxBytes - Good.size(), ' '));
	Is(Why(Full), EWhy::Ok, "exactly 16 KB");
	const fs::path Over = Fresh("over");
	Put(Over / "route.json", Good + std::string(SharedRoute::MaxBytes - Good.size() + 1, ' '));
	Is(Why(Over), EWhy::TooBig, "one byte over");
	const fs::path Huge = Fresh("huge");
	Put(Huge / "route.json", Good);
	fs::resize_file(Huge / "route.json", std::uintmax_t{1} << 33);
	Is(Why(Huge), EWhy::TooBig, "8 GB sparse file");

	Is(Why(Tmp / "nowhere"), EWhy::NoFolder, "missing folder");
	Is(Why(Tmp / "outside.json"), EWhy::NoFolder, "a file for a folder");
	Is(Why(Fresh("bare")), EWhy::NoFile, "empty folder");
	fs::create_directory_symlink(Plain, Tmp / "linked_folder");
	Is(Why(Tmp / "linked_folder"), EWhy::NoFolder, "linked folder");
	Is(Why((Tmp / "linked_folder").string() + "/"), EWhy::NoFolder, "linked folder with a slash");

	const fs::path Soft = Fresh("soft");
	fs::create_symlink(Tmp / "outside.json", Soft / "route.json");
	Is(Why(Soft), EWhy::NotRegular, "symlink");
	const fs::path Dangling = Fresh("dangling");
	fs::create_symlink(Tmp / "nothing", Dangling / "route.json");
	Is(Why(Dangling), EWhy::NotRegular, "dangling symlink");
	const fs::path Hard = Fresh("hard");
	Put(Tmp / "shared.json", Good);
	fs::create_hard_link(Tmp / "shared.json", Hard / "route.json");
	Is(Why(Hard), EWhy::NotRegular, "hard link");
	const fs::path Dir = Fresh("dir");
	fs::create_directory(Dir / "route.json");
	Is(Why(Dir), EWhy::NotRegular, "a folder named route.json");
	const fs::path Pipe = Fresh("pipe");
	Check(::mkfifo((Pipe / "route.json").c_str(), 0600) == 0, "made a pipe");
	Is(Why(Pipe), EWhy::NotRegular, "pipe");

	for (const char* Extra : {".hidden", "Route.json", "map.pak"})
	{
		const fs::path More = Fresh((std::string("extra_") + Extra).c_str());
		Put(More / "route.json", Good);
		Put(More / Extra, "x");
		Is(Why(More), EWhy::ExtraFile, Extra);
	}
	const fs::path Sub = Fresh("sub");
	Put(Sub / "route.json", Good);
	fs::create_directory(Sub / "Content");
	Is(Why(Sub), EWhy::ExtraFile, "extra folder");

	// Writing never goes through a link, nor into a folder holding anything else.
	Check(SharedRoute::WriteFolder(Soft, {"harbour_isle", 1, false, {"QUAY", "URB_E"}}), "replaces a link");
	Is(Why(Soft), EWhy::Ok, "written over a link");
	Check(Slurp(Tmp / "outside.json") == Good, "the link's target is untouched");
	Check(!SharedRoute::WriteFolder(Sub, {"harbour_isle", 1, false, {"QUAY", "URB_E"}}), "no write beside others");
	Check(!SharedRoute::WriteFolder(Tmp / "linked_folder", {"harbour_isle", 1, false, {"QUAY", "URB_E"}}),
	      "no write through a linked folder");

	// One bad item among good ones, and no more than 200.
	std::vector<SharedRoute::FItem> Items = {{Plain, "First"}, {Pipe, ""}, {Over, ""}, {Full, "Last"}};
	auto All = SharedRoute::LoadAll(Items, Installed(OldWorld));
	Check(All.size() == 4 && All[0].Why == EWhy::Ok && All[1].Why == EWhy::NotRegular && All[2].Why == EWhy::TooBig &&
	          All[3].Why == EWhy::Ok,
	      "bad items leave the others alone");
	Items.assign(250, {Plain, ""});
	Check(SharedRoute::LoadAll(Items, Installed(OldWorld)).size() == 200, "at most 200");
	Check(All[0].Name == "First" && SharedRoute::Load({Plain, ""}, Installed(OldWorld)).Name == "Harbor Quay to J606_N",
	      "title, else first and last stops");

	// A map that isn't installed is never answered with another.
	std::vector<std::string> Asked;
	const auto Got = SharedRoute::Load({Plain, ""}, [&](const std::string& Map) -> const FRoadNetwork*
	                                   { Asked.push_back(Map); return nullptr; });
	Is(Got.Why, EWhy::NeedsMap, "no maps");
	Check(Asked == std::vector<std::string>{"harbour_isle"}, "asks for the file's map only");
	Check(std::string(SharedRoute::Message(EWhy::NeedsMap)) == "Needs a map you don't have" &&
	          std::string(SharedRoute::Message(EWhy::NoLongerFits)) == "No longer fits this map",
	      "messages");
}

static void Writing()
{
	const SharedRoute::FFile In{"harbour_isle", 7, true, {"QUAY", "URB_W_6", "GW_N_23"}};
	const std::string Text = SharedRoute::Write(In);
	SharedRoute::FFile Out;
	Is(SharedRoute::Parse(Text, Out), EWhy::Ok, "reads back");
	Check(Out.Map == In.Map && Out.Roads == 7 && Out.bLoop &&
	          Out.Stops == std::vector<std::string>{"QUAY", "URB_W_FORK", "GW_N_FORK"},
	      "same route, the forks by their fixed names");
	Check(SharedRoute::Write({"harbour_isle", 1, true, {"QUAY"}}).empty(), "one stop isn't written");
	Check(SharedRoute::Write({"harbour_isle", 0, true, {"QUAY", "URB_W"}}).empty(), "version 0 isn't written");
	Check(SharedRoute::Write({"a\",\"x", 1, true, {"QUAY", "URB_W"}}).empty(), "a quote in the map isn't written");
	Check(SharedRoute::Write({"harbour_isle", 1, true, {"QUAY", "a\",\"b"}}).empty(),
	      "a quote in a stop isn't written");

	// Old and fixed names route alike on worlds built either way.
	for (const FRoadNetwork* Net : {&OldWorld, &NewWorld})
	{
		const auto Old = Net->Plan({"QUAY", "URB_W_6"}, false);
		const auto Fixed = Net->Plan({"QUAY", "URB_W_FORK"}, false);
		Check(Old && Fixed && Old->Legs == Fixed->Legs && Net->Node("URB_W_6") == Net->Node("URB_W_FORK"),
		      "both names of a fork");
	}
}

static void Names()
{
	using SharedRoute::CleanName;
	Check(CleanName("  Coast   loop \n") == "Coast loop", "spaces");
	Check(CleanName("a\x01" "b\x7f" "c\td") == "abcd", "controls");
	Check(CleanName("ab\xe2\x80\xae" "cd\xe2\x81\xa6" "e\xd8\x9c" "f\xe2\x80\x8f") == "abcdef", "direction marks");
	Check(CleanName("\xe2\x80\x8b\xf3\xa0\x81\x81\xef\xbb\xbf").empty(), "invisible only");
	Check(CleanName("\xe2\x80\x8d \xe2\x80\x8c").empty(), "joiners only");
	Check(CleanName("a\xff\xc0\xaf\xed\xa0\x80" "b\xe2") == "ab", "bad UTF-8");
	Check(CleanName("Caf\xc3\xa9 \xf0\x9f\x9a\xb2") == "Caf\xc3\xa9 \xf0\x9f\x9a\xb2", "good UTF-8 kept");
	Check(CleanName(std::string(500, 'x')) == std::string(48, 'x'), "cut to 48");
	Check(CleanName(std::string(47, 'x') + " yz") == std::string(47, 'x'), "no space left at the end");
	std::string Wide;
	for (int I = 0; I < 60; ++I)
	{
		Wide += "\xc3\xa9";
	}
	Check(CleanName(Wide).size() == 96, "48 characters, not bytes");
}

int main()
{
	char Template[] = "/tmp/shared_route_test.XXXXXX";
	const char* Tmp = ::mkdtemp(Template);
	if (!Tmp)
	{
		return 1;
	}
	Samples();
	Folders(Tmp);
	Writing();
	Names();
	fs::remove_all(Tmp);
	std::printf(Failures ? "%d FAILED\n" : "shared routes ok\n", Failures);
	return Failures ? 1 : 0;
}
