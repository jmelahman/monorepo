#include "CustomCharts/Store.h"

#include <cassert>
#include <chrono>
#include <functional>
#include <iostream>

namespace B = Veloverse::Charts::Builder;
using namespace Veloverse::Charts::Store;

static const fs::path Charts = "Profile/Charts";
static const auto LayoutPath = Charts / "layout.json";
static const std::array Shipped = {ShippedId("zones"), ShippedId("calendar"), ShippedId("repeat-interval")};
static const std::array Local = {LocalId("Zed.chart.json"), LocalId("pace.chart.json")};
static const std::vector<std::string> Available = {Shipped[0], Shipped[1], Shipped[2], Local[0], Local[1]};

static const std::string Example = *B::Write({});
static const std::string Changed = *B::FDocument::Open(Example)->Patch("Changed", {});

class FMemoryFiles final : public IFiles
{
public:
	enum class EStep { None, Directory, List, Read, Open, Write, Flush, Close, Move, Replace };
	EStep Fail = EStep::None;
	std::set<fs::path> Folders;
	std::map<fs::path, std::string> Content;
	std::function<void(EStep, const fs::path&)> Before;
	FMemoryFiles() { Folders.insert(Charts); }

	bool Disrupt(EStep Step, const fs::path& Path)
	{
		if (Before) Before(Step, Path);
		return Fail == Step;
	}
	EFile Directory(const fs::path& Path, bool Create) override
	{
		if (Disrupt(EStep::Directory, Path)) return EFile::Io;
		if (Create) Folders.insert(Path);
		return Folders.contains(Path) ? EFile::Ok : EFile::Missing;
	}
	EFile List(const fs::path& Path, std::vector<std::string>& Names) override
	{
		if (Disrupt(EStep::List, Path)) return EFile::Io;
		for (const auto& Item : Content)
			if (Item.first.parent_path() == Path) Names.push_back(Item.first.filename().string());
		return EFile::Ok;
	}
	FRead Read(const fs::path& Path, std::size_t Limit) override
	{
		if (Disrupt(EStep::Read, Path)) return {EFile::Io, {}};
		const auto It = Content.find(Path);
		if (It == Content.end()) return {EFile::Missing, {}};
		return It->second.size() > Limit ? FRead{EFile::TooLarge, {}} : FRead{EFile::Ok, It->second};
	}
	EFile WriteNew(const fs::path& Path, std::string_view Bytes) override
	{
		if (Disrupt(EStep::Open, Path)) return EFile::Io;
		const auto [It, Added] = Content.emplace(Path, std::string{});
		if (!Added) return EFile::Exists;
		It->second = Bytes.substr(0, Bytes.size() / 2);
		if (Disrupt(EStep::Write, Path) || Disrupt(EStep::Flush, Path) || Disrupt(EStep::Close, Path))
		{
			Content.erase(It);
			return EFile::Io;
		}
		It->second = Bytes;
		return EFile::Ok;
	}
	EFile MoveNew(const fs::path& From, const fs::path& To) override
	{
		if (Disrupt(EStep::Move, To)) return EFile::Io;
		if (Content.contains(To)) return EFile::Exists;
		auto Entry = Content.extract(From);
		if (Entry.empty()) return EFile::Missing;
		Entry.key() = To;
		Content.insert(std::move(Entry));
		return EFile::Ok;
	}
	EFile Replace(const fs::path& From, const fs::path& To) override
	{
		if (Disrupt(EStep::Replace, To)) return EFile::Io;
		const auto It = Content.find(From);
		if (It == Content.end()) return EFile::Io;
		Content[To] = It->second;
		Content.erase(It);
		return EFile::Ok;
	}
	void Remove(const fs::path& Path) override { Content.erase(Path); }

	bool HasTemp() const
	{
		return std::any_of(Content.begin(), Content.end(), [](const auto& Entry) {
			return Entry.first.extension() == ".tmp";
		});
	}
};

static void Order()
{
	FMemoryFiles Files;
	FStore Store(Files, Charts);
	auto Current = Store.LoadLayout(Shipped, Local);
	auto& L = Current.Layout;
	assert(Current.State == ELayout::Missing);
	assert(L.Order() == (std::vector{Shipped[0], Shipped[1], Shipped[2], Local[1], Local[0]}));
	assert(!L.Swap(Shipped[0], -1, Available) && !L.Swap(Shipped[0], 0, Available));
	assert(L.Hide(Shipped[1]) && !L.Hide(Shipped[1]));
	const auto OriginalOrder = L.Order();
	assert(L.UndoHide(Shipped[1]) && !L.UndoHide(Shipped[1]));
	assert(L.Order() == OriginalOrder && L.Present(Available).size() == 5);
	assert(L.Hide(Shipped[1]));
	assert(L.Swap(Shipped[2], -1, Available));
	assert(L.Present(Available) == (std::vector{Shipped[2], Shipped[0], Local[1], Local[0]}));
	assert(L.Present(Available, true) == std::vector{Shipped[1]});
	assert(L.Restore(Shipped[1]) && L.Order().back() == Shipped[1] && !L.Restore(Shipped[1]));
	assert(L.Hide(Local[0]));
	assert(Store.SaveLayout(Current) == EFile::Ok && !Files.HasTemp());

	// Missing local keeps both its position and Hide bit; new locals append deterministically.
	const std::array Discovered = {LocalId("New.chart.json"), Local[1], LocalId("After.chart.json")};
	auto Reload = Store.LoadLayout(Shipped, Discovered);
	assert(Reload.State == ELayout::Ready && Reload.Layout.HiddenIds().contains(Local[0]));
	assert(Reload.Layout.Order() == (std::vector{Shipped[2], Shipped[0], Local[1], Local[0], Shipped[1], Discovered[2], Discovered[0]}));
	auto Present = std::vector{Shipped[0], Shipped[1], Shipped[2], Discovered[0], Local[1], Discovered[2]};
	assert(Reload.Layout.Present(Present, true).empty());
	Present.push_back(Local[0]);
	assert(Reload.Layout.Present(Present, true) == std::vector{Local[0]});
	assert(Store.SaveLayout(Reload) == EFile::Ok);
	assert(Store.SaveLayout(Current) == EFile::Conflict && !Files.HasTemp());
	assert(Reload.Layout.ForgetLocal(Local[0]) && !Reload.Layout.HiddenIds().contains(Local[0]));
	assert(!Reload.Layout.ForgetLocal(Shipped[0]));
	Reload.Layout.Reconcile(Shipped, Local);
	assert(Reload.Layout.Order().back() == Local[0]); // Manually recovered from Deleted.
}

static void Recover()
{
	FMemoryFiles Files;
	FStore Store(Files, Charts);
	const std::string Future = R"({"version":2,"anything":{"nested":{"nested":{"nested":{"other":"schema"}}}}})";
	Files.Content[LayoutPath] = Future;
	auto Draft = Store.LoadLayout(Shipped, Local);
	assert(Draft.State == ELayout::Newer && Draft.Layout.Present(Available).size() == 5);
	assert(Store.SaveLayout(Draft) == EFile::Blocked && Files.Content.at(LayoutPath) == Future);

	const std::string Corrupt = "{ not json";
	Files.Content[LayoutPath] = Corrupt;
	Files.Content[Charts / "LAYOUT_DAMAGED.JSON"] = "older recovery";
	Files.Fail = FMemoryFiles::EStep::Move;
	Draft = Store.LoadLayout(Shipped, Local);
	assert(Draft.State == ELayout::Damaged && Draft.Backup.empty() && Files.Content.at(LayoutPath) == Corrupt);
	assert(Store.SaveLayout(Draft) == EFile::Blocked);
	Files.Fail = FMemoryFiles::EStep::None;
	Draft = Store.LoadLayout(Shipped, Local);
	assert(Draft.State == ELayout::Recovered && Draft.Backup == "layout_damaged_2.json");
	assert(Files.Content.at(Charts / Draft.Backup) == Corrupt && !Files.Content.contains(LayoutPath));
	assert(Store.SaveLayout(Draft) == EFile::Ok && Files.Content.at(LayoutPath) != Corrupt);

	for (const auto Bad : {
	    R"({"version":1,"order":["local:a.chart.json","local:a.chart.json"],"hidden":[]})",
	    R"({"version":1,"order":["local:../a.chart.json"],"hidden":[]})",
	    R"({"version":1,"order":[],"hidden":["shipped:calendar"]})",
	    R"({"version":1,"order":["local:NUL.chart.json"],"hidden":[]})",
	    R"({"version":1,"order":["local:a.chart.json"],"hidden":["local:a.chart.json","local:a.chart.json"]})"})
	{
		FLayout L;
		assert(FLayout::Read(Bad, L) == ELayout::Damaged && L.Order().empty());
	}
	Files.Content[LayoutPath] = std::string(MaxLayoutBytes + 1, ' ');
	Draft = Store.LoadLayout(Shipped, Local);
	assert(Draft.State == ELayout::Recovered && Files.Content.at(Charts / Draft.Backup).size() == MaxLayoutBytes + 1);

	Files.Fail = FMemoryFiles::EStep::Read;
	Files.Content[LayoutPath] = "unreadable";
	Draft = Store.LoadLayout(Shipped, Local);
	assert(Draft.State == ELayout::Unreadable && Store.SaveLayout(Draft) == EFile::Blocked);
}

static void FileTransactions()
{
	using Step = FMemoryFiles::EStep;
	FMemoryFiles Files;
	FStore Store(Files, Charts);
	assert(MakeStem("123 / Côte – Zwift!") == "graph_123_c_te_zwift");
	assert(MakeStem("NUL") == "nul_graph" && MakeStem("COM9") == "com9_graph" && MakeStem("LPT1") == "lpt1_graph");
	assert(MakeStem("✨") == "graph");
	assert(Numbered(std::string(32, 'x'), 2, ChartSuffix) == std::string(30, 'x') + "_2.chart.json");
	for (auto Bad : {"../x.chart.json", "NUL.chart.json", "com9.chart.json", "/x.chart.json", "C:x.chart.json", "_x.chart.json"})
		assert(Store.ReadChart(Bad).Result == EFile::Invalid);

	const auto Name = std::string("weekly_distance.chart.json");
	const auto Path = Charts / Name;
	for (auto Fail : {Step::Directory, Step::List, Step::Open, Step::Write, Step::Flush, Step::Close, Step::Move})
	{
		Files.Fail = Fail;
		assert(Store.CreateChart(Example).Result == EFile::Io);
		assert(Files.Content.empty());
	}
	Files.Fail = Step::None;
	assert(Store.CreateChart("{").Result == EFile::Invalid);
	Files.Content[Charts / "WEEKLY_DISTANCE.chart.json"] = "other graph";
	assert(Store.CreateChart(Example).Name == "weekly_distance_2.chart.json");
	assert(Store.CreateChart(Example).Name == "weekly_distance_3.chart.json");
	assert(Files.Content.at(Charts / "weekly_distance_2.chart.json") == Example);
	assert(Files.Content.at(Charts / "weekly_distance_3.chart.json") == Example);
	Files.Content.clear();

	// A competing writer wins without clobbering its new file.
	bool Won = false;
	Files.Before = [&](Step Which, const fs::path& P) {
		if (Which == Step::Move && P == Path && !Won) { Files.Content[P] = "concurrent"; Won = true; }
	};
	assert(Store.CreateChart(Example).Name == "weekly_distance_2.chart.json" && Files.Content.at(Path) == "concurrent");
	Files.Before = {};
	Files.Content[Path] = Example;
	const auto Start = Files.Content;
	for (auto Fail : {Step::Open, Step::Write, Step::Flush, Step::Close, Step::Read, Step::Replace})
	{
		Files.Fail = Fail;
		assert(Store.ReplaceChart(Name, Example, Changed) == EFile::Io && Files.Content == Start);
	}
	Files.Fail = Step::None;
	bool ChangedUnderfoot = false;
	Files.Before = [&](Step Which, const fs::path& P) {
		if (Which == Step::Read && P == Path) { Files.Content[P] = "external edit"; ChangedUnderfoot = true; }
	};
	assert(Store.ReplaceChart(Name, Example, Changed) == EFile::Conflict && ChangedUnderfoot && !Files.HasTemp());
	assert(Files.Content.at(Path) == "external edit");
	Files.Before = {};
	assert(Store.ReplaceChart(Name, Example, Example) == EFile::Conflict);
	assert(Store.ReplaceChart(Name, "external edit", Changed) == EFile::Ok && Files.Content.at(Path) == Changed);
	assert(Store.ReplaceChart(Name, Changed, Changed) == EFile::Ok);

	const auto Deleted = Charts / "Deleted";
	Files.Content[Deleted / "WEEKLY_DISTANCE.chart.json"] = "older";
	const auto Prior = Files.Content;
	for (auto Fail : {Step::Directory, Step::Read, Step::List, Step::Move})
	{
		Files.Fail = Fail;
		assert(Store.DeleteChart(Name, Changed).Result == EFile::Io && Files.Content == Prior);
	}
	Files.Fail = Step::None;
	assert(Store.DeleteChart(Name, Example).Result == EFile::Conflict);
	assert(Store.DeleteChart(Name, Changed).Name == "weekly_distance_2.chart.json");
	assert(!Files.Content.contains(Path) && Files.Content.at(Deleted / "weekly_distance_2.chart.json") == Changed);
	assert(Files.Content.at(Deleted / "WEEKLY_DISTANCE.chart.json") == "older");

	auto LayoutDraft = Store.LoadLayout(Shipped, Local);
	Files.Fail = Step::Move;
	assert(Store.SaveLayout(LayoutDraft) == EFile::Io && LayoutDraft.State == ELayout::Missing && !Files.HasTemp());
	Files.Fail = Step::None;
	assert(Store.SaveLayout(LayoutDraft) == EFile::Ok);
	const auto LastSaved = Files.Content.at(LayoutPath);
	LayoutDraft.Layout.Hide(Local[0]);
	Files.Fail = Step::Replace;
	assert(Store.SaveLayout(LayoutDraft) == EFile::Io && Files.Content.at(LayoutPath) == LastSaved && !Files.HasTemp());
	assert(LayoutDraft.Original == LastSaved);
}

static void Native()
{
	const auto Key = std::chrono::steady_clock::now().time_since_epoch().count();
	const auto Root = fs::temp_directory_path() / ("veloverse-chart-store-test-" + std::to_string(Key));
	assert(fs::create_directory(Root));
	struct FCleanup { fs::path Dir; ~FCleanup() { std::error_code Ec; fs::remove_all(Dir, Ec); } } Cleanup{Root};
	const auto Folder = Root / "Charts";
	FNativeFiles Files;
	FStore Store(Files, Folder);
	const auto First = Store.CreateChart(Example);
	assert(First.Result == EFile::Ok);
	assert(Store.ReadChart(First.Name).Bytes == Example);
	assert(Files.WriteNew(Folder / First.Name, "overwrite") == EFile::Exists);
	assert(Store.ReplaceChart(First.Name, Example, Changed) == EFile::Ok);
	assert(Store.ReadChart(First.Name).Bytes == Changed);
	assert(Store.DeleteChart(First.Name, Changed).Name == First.Name);
	assert(Store.ReadChart(First.Name).Result == EFile::Missing);
	assert(Files.Read(Folder / "Deleted" / First.Name, 65536).Bytes == Changed);

	auto Draft = Store.LoadLayout(Shipped, Local);
	assert(Store.SaveLayout(Draft) == EFile::Ok);
	assert(Store.LoadLayout(Shipped, Local).State == ELayout::Ready);
#ifndef _WIN32
	const auto Outside = Root / "outside";
	assert(Files.WriteNew(Outside, Example) == EFile::Ok);
	fs::create_symlink(Outside, Folder / "link.chart.json");
	assert(Store.ReadChart("link.chart.json").Result == EFile::Io);
	assert(Store.ReplaceChart("link.chart.json", Example, Changed) == EFile::Io);
	assert(Store.DeleteChart("link.chart.json", Example).Result == EFile::Io);
	assert(Files.Read(Outside, 65536).Bytes == Example);
#endif
}

static void Discovery()
{
	assert(AsciiBasename(std::wstring_view(L"chart.chart.json")) == "chart.chart.json");
	constexpr wchar_t Surrogate[] = {static_cast<wchar_t>(0xd800), L'x'};
	constexpr char Invalid[] = {static_cast<char>(0xff), 'x'};
	assert(!AsciiBasename(std::wstring_view(Surrogate, 2)));
	assert(!AsciiBasename(std::string_view(Invalid, 2)));
	FMemoryFiles Files;
	FStore Store(Files, Charts);
	std::vector<std::string> Names;
	Files.Folders.clear();
	assert(Store.Discover(Names) == EFile::Missing);
	assert(Files.Directory(Charts, true) == EFile::Ok);
	for (const auto* N : {"b.chart.json", "C.chart.json", "c.chart.json", "notes.txt", "con.chart.json", "layout.json"})
		Files.Content[Charts/N] = "fixture";
	assert(Store.Discover(Names) == EFile::Ok && Names == (std::vector<std::string>{"C.chart.json", "b.chart.json"}));
}

int main()
{
	Discovery();
	Order();
	Recover();
	FileTransactions();
	Native();
	std::cout << "chart store tests passed\n";
}
