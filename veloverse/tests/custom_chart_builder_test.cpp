#include "CustomCharts/Live.h"
#include "CustomCharts/Builder.h"
#include "CustomCharts/RideSources.h"
#include "CustomCharts/Layout.h"

#include <cassert>
#include <filesystem>
#include <fstream>
#include <iostream>

using namespace Veloverse::Charts;
namespace B = Veloverse::Charts::Builder;
namespace Json = Veloverse::StrictJson;
namespace fs = std::filesystem;
static const auto Root = fs::path(__FILE__).parent_path().parent_path();

static std::string Read(const fs::path& Path)
{
	std::ifstream In(Path, std::ios::binary);
	assert(In);
	return {std::istreambuf_iterator<char>(In), {}};
}

static void RoundTrips()
{
	int Checked = 0;
	for (const auto& Metric : B::Metrics)
	for (const auto& Group : B::Groups)
	for (const auto& Kind : B::Kinds)
	for (const auto& Filter : B::Filters)
	for (const auto& Range : B::Ranges)
	for (const auto& Smooth : B::Smoothing)
	{
		B::FSettings S;
		S.Metric = Metric.Id;
		S.Group = Group.Id;
		S.Kind = Kind.Id;
		S.Filter = Filter.Id;
		S.Days = Range.Days;
		S.Smooth = Smooth.On;
		if (Filter.Id == B::EFilter::Route) S.Route = "Cliff \"Loop\" \\ côte";
		const auto Bytes = B::Write(S);
		if (!Group.Allows(S.Kind) || (S.Smooth && !B::AllowsSmoothing(S.Kind))) { assert(!Bytes); continue; }
		assert(Bytes);
		const auto Doc = B::FDocument::Open(*Bytes);
		assert(Doc && Doc->Settings() == S && Doc->EditableRange() == S.Days);
		++Checked;
	}
	assert(Checked == 3536);

	B::FSettings S;
	assert(B::AutomaticName(S.Metric, S.Group) == "Weekly distance");
	S.Metric = B::EMetric::Load;
	S.Smooth = true;
	assert(B::SetGroup(S, B::EGroup::Ride) && S.Kind == B::EKind::Dots && !S.Smooth);
	assert(!B::SetKind(S, B::EKind::Line));
	const auto Title = B::AutomaticName(S.Metric, S.Group);
	assert(Title == "Training load by ride");
	S.CustomName = Title; // Explicitly typing the same name must still pin it.
	auto Pinned = B::FDocument::Open(*B::Write(S));
	assert(Pinned && Pinned->Settings() == S);
	Pinned = B::FDocument::Open(" \n\t" + Pinned->Source() + "\r\n");
	assert(Pinned && Pinned->Settings() == S);
	S.CustomName = "  ";
	assert(!B::Write(S));
	S.CustomName = "\xc2\xa0";
	assert(!B::Write(S));
	S.CustomName = std::string(81, 'a');
	assert(!B::Write(S));
	S.CustomName = {};
	S.Filter = B::EFilter::Route;
	for (const auto& Bad : {std::string{}, std::string("$start"), std::string("@route"), std::string(81, 'a'), std::string("a\nb")})
	{
		S.Route = Bad;
		assert(!B::Write(S));
	}
	assert(B::SetFilter(S, B::EFilter::Route, "Moor"));
	assert(!B::SetFilter(S, B::EFilter::Route, "$route") && S.Route == "Moor");
	assert(B::SetFilter(S, B::EFilter::Workouts) && S.Route.empty());
	S.Days = 14;
	assert(!B::Write(S)); // nonstandard shipped ranges belong to the token editor
	S.Days = 90;
	S.Kind = static_cast<B::EKind>(-1);
	assert(!B::Write(S));
}

static void Shipped()
{
	constexpr std::string_view RangeNames[] = {
	    "zones.chart.json", "intensity.chart.json", "monthly-efficiency.chart.json",
	    "monthly-drift.chart.json", "durability.chart.json", "critical-power.chart.json"
	};
	int Seen = 0, Ranged = 0;
	for (const auto& Entry : fs::directory_iterator(Root / "Veloverse/Content/Charts"))
	{
		const auto Name = Entry.path().filename().string();
		if (!Name.ends_with(".chart.json")) continue;
		const auto Original = Read(Entry.path());
		const auto Doc = B::FDocument::Open(Original);
		assert(Doc && !Doc->Settings());
		++Seen;
		Json::FValue Ast;
		assert(Json::Parse(Original, Ast, MaxBytes) == Json::EError::Ok);
		auto Expected = Original;
		const auto Title = Ast.Find("title")->Span;
		const std::string TitleText = "Rider's \"graph\" \\ côte";
		const auto Renamed = Doc->Patch(TitleText, {});
		assert(Renamed);
		Expected.replace(Title.First, Title.End - Title.First, R"("Rider's \"graph\" \\ côte")");
		assert(*Renamed == Expected);
		assert(B::FDocument::Open(*Renamed)->Compiled().Title == TitleText);
		assert(Doc->Patch(Doc->Compiled().Title, {}) == Original);
		const bool Eligible = std::find(std::begin(RangeNames), std::end(RangeNames), Name) != std::end(RangeNames);
		assert(Doc->EditableRange().has_value() == Eligible);
		const auto RangedCopy = Doc->Patch({}, 30);
		assert(RangedCopy.has_value() == Eligible);
		if (!Eligible) continue;
		++Ranged;
		Expected = Original;
		const auto Scope = Ast.Find("data")->Array[0].Find("scope")->Span;
		Expected.replace(Scope.First, Scope.End - Scope.First, "30");
		assert(*RangedCopy == Expected);
		assert(B::FDocument::Open(*RangedCopy)->EditableRange() == 30);
		assert(Doc->Patch({}, Doc->EditableRange()) == Original);
	}
	assert(Seen == 19 && Ranged == 6);

	const std::string Multi = R"({"title":"a","version":1,"data":[
	    {"id":"first","from":"rides","scope":"\u0061ll"},{"id":"second","from":"days","scope":"all"},
	    {"id":"unused","from":"rides","scope":3}],
	    "views":[{"x":["time","day","Day"],"y":["linear","points","Load"],"layers":[
	    {"mark":"point","data":"first","x":"start","y":"load"},{"mark":"point","data":"second","x":"date","y":"load"}]}]})";
	const auto Doc = B::FDocument::Open(Multi);
	assert(Doc && Doc->EditableRange() == 0);
	const auto Both = Doc->Patch("b", 90);
	auto Want = Multi;
	auto At = Want.find(R"("all")");
	Want.replace(At, 5, "90");
	At = Want.find(R"("\u0061ll")");
	Want.replace(At, 10, "90");
	Want[Want.find("\"a\"") + 1] = 'b';
	assert(Both == Want && B::FDocument::Open(*Both)->EditableRange() == 90);
	auto Mixed = Multi;
	Mixed.replace(Mixed.find(R"("all")"), 5, "90");
	assert(!B::FDocument::Open(Mixed)->EditableRange());
	assert(!Doc->Patch(" ", {}));
	assert(!Doc->Patch({}, 3651));

	// Reordering object keys and escaping tokens doesn't change editability. Extra valid data does.
	const auto Settings = B::Write({});
	auto Extra = *Settings;
	Extra.insert(1, R"("empty":"No rides suited to this view.",)");
	assert(!B::FDocument::Open(Extra)->Settings());
	auto Reordered = *Settings;
	Reordered.replace(0, Reordered.find(",\n"), R"({"title":"Weekly\u0020distance","version":1)");
	assert(B::FDocument::Open(Reordered)->Settings() == B::FSettings{});
	const auto Short = *B::FDocument::Open(*Settings)->Patch({}, 14);
	const auto At14 = B::FDocument::Open(Short);
	assert(At14 && !At14->Settings() && At14->EditableRange() == 14);
}

static void Locations()
{
	const auto Check = [](std::string_view Text, std::size_t Line, std::size_t Column, std::string_view Reason)
	{
		FDiagnostic Got;
		assert(!B::FDocument::Open(Text, &Got));
		if (Got.Line != Line || Got.Column != Column || Got.Reason != Reason)
			std::cerr << "Diagnostic was " << Got.Line << ':' << Got.Column << ' ' << Got.Reason << '\n';
		assert(Got.Line == Line && Got.Column == Column && Got.Reason == Reason);
		return Text.substr(Got.Bytes.First, Got.Bytes.End - Got.Bytes.First);
	};
	assert(Check("{\r\n \"version\": 2\r\n}", 2, 13, "This chart needs a newer game version.") == "2");
	Check("{\n  \"version\": 1, \"version\": 1\n}", 2, 17, "duplicate key");
	Check("{\n  ]", 2, 3, "malformed JSON");
	assert(Check("{\"version\":1,\"title\":\"côte\", \"nope\":true}", 1, 30, "unknown key nope") == "\"nope\"");

	const std::string Prefix = "{\"version\":1,\"title\":\"test\",\n\"data\":[{\"id\":\"hist\",\"from\":\"rides\",\"steps\":[\n";
	const auto Reserved = std::string("{\"version\":1,\"title\":\"test\",\n\"data\":[{\"id\":\"rides\",\"from\":\"rides\"}],\"views\":[{}]}");
	assert(Check(Reserved, 2, 15, "\"rides\" can’t be used as a data name because the game uses it.") == "\"rides\"");

	const std::string Views = R"("views":[{"x":["linear","raw","X"],"y":["linear","W","Y"],"layers":[)";
	const std::string Layer = "{\"data\":\"hist\",\"mark\":\"point\",\"x\":\"start\",\"y\":";
	assert(Check(Prefix + "[\"formula\",\"value\",\"$powre\"]] }],\n" + Views + Layer + "\"load\"}]}]}",
	             3, 20, "unknown field $powre") == "\"$powre\"");
	assert(Check(Prefix + "] }],\n" + Views + "\n" + Layer + "\"powre\"}]}]}",
	             5, Layer.size() + 1, "This data stream has no field \"powre\".") == "\"powre\"");
	assert(Check(Prefix + "] }],\n" + Views + "\n" + Layer + "\"route\"}]}]}",
	             5, Layer.size() + 1, "this axis needs a numeric field") == "\"route\"");
}

static void EvaluateSettings()
{
	using namespace B;
	constexpr int Hour = 3600, Day = 86400;
	// Today is Mon 5 Jan 1970; exercise a Monday/month boundary and two rides in one bucket.
	std::array<FRideSummary, 6> Rides;
	constexpr int Starts[] = {-39 * Day + Hour, -8 * Day + 19 * Hour, -Day + 8 * Hour,
	                           3 * Day + 8 * Hour, 4 * Day + 8 * Hour, 4 * Day + 9 * Hour};
	constexpr int Distances[] = {9000, 14000, 21000, 26000, 34000, 11000};
	constexpr int Powers[] = {300, 450, 550, 470, 725, 610};
	for (std::size_t I = 0; I < Rides.size(); ++I)
	{
		auto& R = Rides[I];
		R.Id = std::to_string(I);
		R.Start = Starts[I];
		R.Seconds = I % 2 == 0 ? 1800 : 1799;
		R.Metres = Distances[I];
		R.MaxWatts = Powers[I];
		R.AverageBpm = I % 2 == 0 ? 140 : 0;
		R.Load = static_cast<double>(I * 10);
		R.Route = I % 2 == 0 ? "Coast" : "Moor";
		R.Workout = I >= 3 ? "Tempo" : "";
	}
	FContext C;
	C.Today = 4;
	FRideSources Sources;
	Sources.Rides = Rides;
	const auto Run = [&](const FSettings& S)
	{
		const auto Doc = FDocument::Open(*Write(S));
		assert(Doc);
		auto Out = Evaluate(Doc->Compiled(), C, Sources);
		assert(Out.Error == EError::Ok && Out.HasData);
		const auto Plot = Layout(Doc->Compiled(), Out, {0, 0, 900, 360});
		assert(!Plot.Small && !Plot.Shapes.empty());
		return Out;
	};

	FSettings S;
	S.Days = 30;
	S.Smooth = true;
	auto Out = Run(S);
	assert(Out.Rows(0) == 3 && Out.Get(0, "period", 2) == 4 && Out.Get(0, "value", 2) == 45000);
	assert(Missing(Out.Get(0, "smooth", 0)) && Missing(Out.Get(0, "smooth", 1)));
	assert(std::abs(Out.Get(0, "smooth", 2) - (106000.0 / 3)) < 1e-8); // (14000 + 47000 + 45000) / 3

	S.Filter = EFilter::HalfHour;
	S.Smooth = false;
	Out = Run(S);
	assert(Out.Rows(0) == 2 && Out.Get(0, "value", 0) == 21000 && Out.Get(0, "value", 1) == 34000);

	S.Filter = EFilter::All;
	B::SetGroup(S, EGroup::Month);
	Out = Run(S);
	assert(Out.Rows(0) == 2 && Out.Get(0, "period", 0) == -31 && Out.Get(0, "period", 1) == 0);
	assert(Out.Get(0, "value", 0) == 35000 && Out.Get(0, "value", 1) == 71000);

	S.Metric = EMetric::Peak;
	B::SetGroup(S, EGroup::Weekday);
	B::SetKind(S, EKind::Columns);
	Out = Run(S);
	assert(Out.Rows(0) == 3 && Out.Get(0, "period", 0) == 0 && Out.Get(0, "edge", 0) == 1);
	assert(Out.Get(0, "value", 0) == 725 && Out.Get(0, "value", 1) == 550 && Out.Get(0, "value", 2) == 470);

	S.Filter = EFilter::Route;
	S.Route = "Moor";
	B::SetGroup(S, EGroup::Hour);
	B::SetKind(S, EKind::Dots);
	Out = Run(S);
	assert(Out.Rows(0) == 3 && Out.Get(0, "mid", 0) == 8.5 && Out.Get(0, "mid", 2) == 19.5);
	assert(Out.Get(0, "value", 0) == 470 && Out.Get(0, "value", 1) == 610 && Out.Get(0, "value", 2) == 450);

	S.Filter = EFilter::Workouts;
	S.Route.clear();
	S.Metric = EMetric::Load;
	B::SetGroup(S, EGroup::Ride);
	Out = Run(S);
	assert(Out.Rows(0) == 3 && Out.Get(0, "load", 0) == 30 && Out.Get(0, "load", 2) == 50);
	assert(Out.Get(0, "period", 1) == 4 && Out.Get(0, "period", 2) == 4);
	S.Metric = EMetric::Count;
	Out = Run(S);
	assert(Out.Rows(0) == 3 && Out.Get(0, "value", 2) == 1);

	S.Filter = EFilter::All;
	S.Metric = EMetric::Heart;
	B::SetGroup(S, EGroup::Week);
	Out = Run(S);
	assert(Missing(Out.Get(0, "value", 0)) && Out.Get(0, "value", 1) == 140 && Out.Get(0, "value", 2) == 140);
}

static void LiveUpdates()
{
	using namespace Live;
	FWorkGate Gate;
	const auto First = Gate.Start(false);
	Gate.Invalidate(); // editing the same setting again must not resurrect this result
	assert(First->load() && !Gate.Accept());
	const auto Latest = Gate.Start(false);
	assert(!Latest->load() && Gate.Accept() && First->load());
	const auto Save = Gate.Start(true);
	Gate.Invalidate(); // leaving Stats cancels reads, never a dispatched write
	assert(Latest->load() && !Save->load() && Gate.Accept());

	const auto Base = *B::Write(B::FSettings{});
	auto Settings = B::FSettings{};
	Settings.CustomName = "A rider's unsaved draft";
	const auto Draft = *B::Write(Settings);
	Settings.CustomName = "Changed on disk";
	const auto Edited = *B::Write(Settings);
	assert(CompareOriginal(Base, Base) == EOriginal::Current);
	assert(CompareOriginal(Base, Edited) == EOriginal::Changed);
	assert(CompareOriginal(Base, std::nullopt) == EOriginal::Missing);
	assert(B::FDocument::Open(Draft)->Compiled().Title == "A rider's unsaved draft");

	assert(PreviewState(false, false, false) == EPreview::Loading);
	assert(PreviewState(true, true, false) == EPreview::NoRides);
	assert(PreviewState(true, false, false) == EPreview::NoMatches);
	assert(PreviewState(true, true, true) == EPreview::Plot);

	FChart Chart;
	assert(Parse(Base, Chart) == EError::Ok);
	const auto Empty = Evaluate(Chart, {}, FRideSources{});
	assert(Empty.Error == EError::Ok && !Empty.HasData);
}

int main()
{
	RoundTrips();
	Shipped();
	Locations();
	EvaluateSettings();
	LiveUpdates();
	std::cout << "chart builder tests passed\n";
}
