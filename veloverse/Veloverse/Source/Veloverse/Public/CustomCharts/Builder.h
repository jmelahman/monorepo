// Engine-free choices and lossless editing for the common Advanced Stats chart form.
#pragma once

#include "Spec.h"

#include <optional>

namespace Veloverse::Charts::Builder
{
enum class EMetric { Distance, Time, Climbing, Count, Speed, Load, Energy, Power, Weighted, Peak, Heart, Cadence, Efficiency };
enum class EGroup { Day, Week, Month, Weekday, Hour, Ride };
enum class EKind { Line, Columns, Dots };
enum class EFilter { All, HalfHour, Workouts, Route };

struct FMetric
{
	EMetric Id;
	std::string_view Heading, Label, AxisLabel, NameStem, Aggregate, Field, Unit;
};
inline constexpr FMetric Metrics[] = {
	{EMetric::Distance, "Volume", "Total distance", "Distance", "Distance", "sum", "metres", "distance"},
	{EMetric::Time, "Volume", "Riding time", "Riding time", "Riding time", "sum", "seconds", "s"},
	{EMetric::Climbing, "Volume", "Climbing", "Climbing", "Climbing", "sum", "climbed_m", "height"},
	{EMetric::Count, "Volume", "Ride count", "Rides", "Ride count", "count", "", "rides"},
	{EMetric::Speed, "Volume", "Average speed", "Average speed", "Average speed", "mean", "average_ms", "speed"},
	{EMetric::Load, "Effort", "Training load", "Training load", "Training load", "sum", "load", "points"},
	{EMetric::Energy, "Effort", "Energy", "Energy", "Energy", "sum", "kj", "kJ"},
	{EMetric::Power, "Effort", "Average power", "Average power", "Average power", "mean", "average_w", "W"},
	{EMetric::Weighted, "Effort", "Weighted power (Normalized)", "Weighted power", "Weighted power", "mean", "weighted_w", "W"},
	{EMetric::Peak, "Effort", "Peak power", "Peak power", "Peak power", "max", "max_w", "W"},
	{EMetric::Heart, "Heart and cadence", "Average heart rate", "Average heart rate", "Average heart rate", "mean", "average_bpm", "bpm"},
	{EMetric::Cadence, "Heart and cadence", "Average cadence", "Average cadence", "Average cadence", "mean", "average_rpm", "rpm"},
	{EMetric::Efficiency, "Heart and cadence", "Efficiency factor (EF)", "Efficiency factor (EF)", "Efficiency factor", "mean", "efficiency", "W/bpm"},
};
constexpr unsigned KindBit(EKind Kind)
{
	const auto N = static_cast<unsigned>(Kind);
	return N < 3 ? 1u << N : 0;
}
struct FKind { EKind Id; std::string_view Label, Mark; };
inline constexpr FKind Kinds[] = {
	{EKind::Line, "Line", "line"}, {EKind::Columns, "Columns", "bar"}, {EKind::Dots, "Dots", "point"},
};
struct FGroup
{
	EGroup Id;
	std::string_view Label, AxisLabel, Unit, Period, NamePrefix, NameSuffix;
	int Bins;
	unsigned AllowedKinds;
	EKind Fallback;
	bool Allows(EKind Kind) const { return (AllowedKinds & KindBit(Kind)) != 0; }
};
inline constexpr unsigned CalendarKinds = KindBit(EKind::Line) | KindBit(EKind::Columns) | KindBit(EKind::Dots);
inline constexpr unsigned BinKinds = KindBit(EKind::Columns) | KindBit(EKind::Dots);
inline constexpr std::string_view DayExpr = R"(["day","$start"])";
inline constexpr FGroup Groups[] = {
	{EGroup::Day, "Day", "Day", "day", DayExpr, "Daily ", "", 0, CalendarKinds, EKind::Line},
	{EGroup::Week, "Week", "Week of", "day", R"(["week",["day","$start"]])", "Weekly ", "", 0, CalendarKinds, EKind::Line},
	{EGroup::Month, "Month", "Month", "month", R"(["-",["day","$start"],["-",["dayofmonth",["day","$start"]],1]])",
	    "Monthly ", "", 0, CalendarKinds, EKind::Line},
	{EGroup::Weekday, "Day of week", "Day of week", "weekday", R"(["weekday",["day","$start"]])",
	    "", " by day of week", 7, BinKinds, EKind::Dots},
	{EGroup::Hour, "Time of day", "Start time", "clock-hour", R"(["hour","$start"])", "", " by start time", 24, BinKinds, EKind::Dots},
	{EGroup::Ride, "Each ride", "Ride date", "day", DayExpr, "", " by ride", 0, KindBit(EKind::Dots), EKind::Dots},
};
struct FRange { int Days; std::string_view Label; };
inline constexpr FRange Ranges[] = {{30, "Last 30 days"}, {90, "Last 90 days"}, {365, "Last 365 days"}, {0, "All time"}};
struct FFilter { EFilter Id; std::string_view Label, Step; };
inline constexpr FFilter Filters[] = {
	{EFilter::All, "All rides", ""},
	{EFilter::HalfHour, "30 min or more", R"(["filter",[">=","$seconds",1800]])"},
	{EFilter::Workouts, "Workouts only", R"(["filter",["not",["isnull","$workout"]]])"},
	{EFilter::Route, "One route", ""},
};
struct FSmoothing { bool On; std::string_view Label; };
inline constexpr FSmoothing Smoothing[] = {{false, "Off"}, {true, "Average over 3 groups"}};
inline bool AllowsSmoothing(EKind Kind) { return Kind == EKind::Line; }

template <typename T, std::size_t N, typename Id>
const T* Choice(const T (&Items)[N], Id Key)
{
	const auto It = std::find_if(std::begin(Items), std::end(Items), [&](const T& Item) { return Item.Id == Key; });
	return It == std::end(Items) ? nullptr : It;
}

struct FSettings
{
	EMetric Metric = EMetric::Distance;
	EGroup Group = EGroup::Week;
	EKind Kind = EKind::Line;
	int Days = 90; // zero = all
	EFilter Filter = EFilter::All;
	bool Smooth = false;
	std::string Route, CustomName; // empty name follows the choices
	bool operator==(const FSettings&) const = default;
};

inline bool SetGroup(FSettings& S, EGroup Id)
{
	const auto* G = Choice(Groups, Id);
	if (!G) return false;
	S.Group = Id;
	if (!G->Allows(S.Kind)) S.Kind = G->Fallback;
	if (!AllowsSmoothing(S.Kind)) S.Smooth = false;
	return true;
}

inline bool SetKind(FSettings& S, EKind Id)
{
	const auto* G = Choice(Groups, S.Group);
	if (!G || !G->Allows(Id)) return false;
	S.Kind = Id;
	if (!AllowsSmoothing(Id)) S.Smooth = false;
	return true;
}

inline bool RouteChoice(std::string_view Name)
{
	return Detail::IsText(Name) && !Name.starts_with('$') && !Name.starts_with('@');
}
inline bool SetFilter(FSettings& S, EFilter Id, std::string_view Route = {})
{
	if (!Choice(Filters, Id) || (Id == EFilter::Route ? !RouteChoice(Route) : !Route.empty())) return false;
	std::string Selected(Route); // May refer to the current settings.
	S.Filter = Id;
	S.Route = std::move(Selected);
	return true;
}
inline bool ValidName(std::string_view Title)
{
	if (!Detail::IsText(Title)) return false;
	for (std::size_t I = 0; I < Title.size();)
	{
		const long C = StrictJson::NextCodePoint(Title, I);
		if (C != ' ' && C != 0xA0 && C != 0x1680 && !(C >= 0x2000 && C <= 0x200A) &&
		    C != 0x202F && C != 0x205F && C != 0x3000) return true;
	}
	return false;
}

inline std::string AutomaticName(EMetric Metric, EGroup Group)
{
	const auto* M = Choice(Metrics, Metric);
	const auto* G = Choice(Groups, Group);
	if (!M || !G) return {};
	std::string Stem(M->NameStem);
	if (!G->NamePrefix.empty() && Stem.front() >= 'A' && Stem.front() <= 'Z') Stem.front() += 'a' - 'A';
	return std::string(G->NamePrefix) + Stem + std::string(G->NameSuffix);
}

namespace DetailBuilder
{
using J = StrictJson::FValue;
using K = StrictJson::EKind;

// Callers supply validated plain text: the only characters needing escapes are quotes and backslashes.
inline std::string Quote(std::string_view Text)
{
	std::string Out = "\"";
	for (char C : Text)
	{
		if (C == '"' || C == '\\') Out += '\\';
		Out += C;
	}
	return Out + '"';
}
inline std::string Scope(int Days) { return Days == 0 ? "\"all\"" : std::to_string(Days); }
inline bool ValidScope(int Days) { return Days >= 0 && Days <= 3650; }
inline bool StandardRange(int Days)
{
	return std::any_of(std::begin(Ranges), std::end(Ranges), [&](const FRange& Range) { return Range.Days == Days; });
}

// The explicit default accent distinguishes an automatic name from a typed name even if equal.
// It has no effect on rendering. All non-name properties still have to match the whole form.
inline std::optional<std::string> Encode(const FSettings& S, bool ExplicitAccent)
{
	const auto* M = Choice(Metrics, S.Metric);
	const auto* G = Choice(Groups, S.Group);
	const auto* Kind = Choice(Kinds, S.Kind);
	const auto* Filter = Choice(Filters, S.Filter);
	const auto Title = S.CustomName.empty() ? AutomaticName(S.Metric, S.Group) : S.CustomName;
	if (!M || !G || !Kind || !Filter || !G->Allows(S.Kind) || (S.Smooth && !AllowsSmoothing(S.Kind)) ||
	    !StandardRange(S.Days) || !ValidName(Title) ||
	    (S.Filter == EFilter::Route ? !RouteChoice(S.Route) : !S.Route.empty())) return std::nullopt;

	std::string Steps;
	if (!Filter->Step.empty()) Steps = std::string(Filter->Step) + ',';
	else if (S.Filter == EFilter::Route) Steps = R"(["filter",["=","$route",)" + Quote(S.Route) + "]],";
	Steps += R"(["formula","period",)" + std::string(G->Period) + ']';
	std::string_view Y = "value", X = "period";
	std::string Extras;
	if (G->Id == EGroup::Ride)
	{
		if (M->Field.empty()) Steps += R"(,["formula","value",1])";
		else Y = M->Field;
		Steps += R"(,["formula","start_hour",["hour","$start"]])";
		Extras = R"(,"tip":[["start_hour","clock-hour","Start hour"],["route","raw","Route"]])";
	}
	else
	{
		Steps += R"(,["group",["period"],[["value",)" + Quote(M->Aggregate) + ',' +
		         (M->Field.empty() ? "null" : Quote(M->Field)) + "]]]";
	}
	if (S.Smooth)
	{
		Steps += R"(,["mean","value","smooth",3])";
		Y = "smooth";
	}
	if (G->Bins)
	{
		if (S.Kind == EKind::Columns)
		{
			Steps += R"(,["formula","edge",["+","$period",1]])";
			Extras += R"(,"x2":"edge")";
		}
		else
		{
			Steps += R"(,["formula","mid",["+","$period",0.5]])";
			X = "mid";
		}
	}
	if (S.Kind == EKind::Line) Extras += R"(,"style":"markers")";
	if (ExplicitAccent) Extras += R"(,"role":"accent")";
	std::string XAxis = std::string(G->Bins ? R"(["linear",)" : R"(["time",)") +
	                    Quote(G->Unit) + ',' + Quote(G->AxisLabel);
	if (G->Bins) XAxis += ",[0," + std::to_string(G->Bins) + ']';
	return "{\"version\":1,\"title\":" + Quote(Title) + ",\n" +
	       R"( "data":[{"id":"history","from":"rides","scope":)" + Scope(S.Days) +
	       ",\"steps\":[" + Steps + "]}],\n" +
	       " \"views\":[{\"x\":" + XAxis + R"(],"y":["linear",)" + Quote(M->Unit) + ',' + Quote(M->AxisLabel) +
	       R"(],"layers":[{"data":"history","mark":)" + Quote(Kind->Mark) + ",\"x\":" + Quote(X) +
	       ",\"y\":" + Quote(Y) + Extras + "}]}]\n}\n";
}

inline bool SameTree(const J& A, const J& B)
{
	if (A.Kind != B.Kind || A.String != B.String || A.Integer != B.Integer || A.Number != B.Number ||
	    A.Array.size() != B.Array.size() || A.Object.size() != B.Object.size()) return false;
	for (std::size_t I = 0; I < A.Array.size(); ++I) if (!SameTree(A.Array[I], B.Array[I])) return false;
	auto It = B.Object.begin();
	for (const auto& [Key, Value] : A.Object)
	{
		if (Key != It->first || !SameTree(Value, It->second)) return false;
		++It;
	}
	return true;
}

// Get candidates from the validated chart and its JSON; whole-tree equality is the whitelist,
// not these discriminators. A hand-authored variation is never overwritten just because it looks similar.
inline std::optional<FSettings> Recognize(const J& Root, const FChart& Chart)
{
	if (Chart.Streams.size() != 1 || Chart.Views.size() != 1 || Chart.Views[0].Layers.size() != 1) return std::nullopt;
	const auto& Stream = Chart.Streams[0];
	if (Stream.Source != ESource::Rides || Stream.Days < 0 || Stream.ScopeInput >= 0) return std::nullopt;
	const auto& View = Chart.Views[0];
	const auto& Layer = Root.Find("views")->Array[0].Find("layers")->Array[0];
	const auto Metric = std::find_if(std::begin(Metrics), std::end(Metrics),
	    [&](const FMetric& M) { return M.AxisLabel == View.Y.Label; });
	const auto Group = std::find_if(std::begin(Groups), std::end(Groups),
	    [&](const FGroup& G) { return G.AxisLabel == View.X.Label; });
	const auto Kind = std::find_if(std::begin(Kinds), std::end(Kinds),
	    [&](const FKind& Kd) { return Kd.Mark == Layer.Find("mark")->String; });
	if (Metric == std::end(Metrics) || Group == std::end(Groups) || Kind == std::end(Kinds)) return std::nullopt;
	FSettings S;
	S.Metric = Metric->Id;
	S.Group = Group->Id;
	S.Kind = Kind->Id;
	S.Days = Stream.Days;
	S.Smooth = Layer.Find("y") && Layer.Find("y")->String == "smooth";
	const bool ExplicitAccent = Layer.Find("role") != nullptr;
	if (!ExplicitAccent || Chart.Title != AutomaticName(S.Metric, S.Group)) S.CustomName = Chart.Title;

	const auto* Steps = Root.Find("data")->Array[0].Find("steps");
	if (Steps && !Steps->Array.empty() && Steps->Array[0].Array[0].String == "filter")
	{
		const auto& Expr = Steps->Array[0].Array[1];
		if (Expr.Array.size() == 3 && Expr.Array[0].String == "=" && Expr.Array[2].Kind == K::String)
		{
			S.Filter = EFilter::Route;
			S.Route = Expr.Array[2].String;
		}
		else S.Filter = Expr.Array.size() == 2 ? EFilter::Workouts : EFilter::HalfHour;
	}
	const auto Text = Encode(S, ExplicitAccent);
	J Generated;
	if (!Text || StrictJson::Parse(*Text, Generated, MaxBytes) != StrictJson::EError::Ok || !SameTree(Root, Generated))
		return std::nullopt;
	return S;
}
} // namespace DetailBuilder

inline std::optional<std::string> Write(const FSettings& Settings)
{
	return DetailBuilder::Encode(Settings, Settings.CustomName.empty());
}

class FDocument
{
	std::string Original;
	FChart Chart;
	std::optional<FSettings> Full;
	StrictJson::FSpan TitleToken;
	std::vector<StrictJson::FSpan> ScopeTokens;
	int Days = 0;

public:
	static std::optional<FDocument> Open(std::string_view Text, FDiagnostic* Info = nullptr)
	{
		FDocument Doc;
		StrictJson::FValue Root;
		if (ParseDocument(Text, Root, Doc.Chart, Info) != EError::Ok) return std::nullopt;
		Doc.Original = Text;
		Doc.TitleToken = Root.Find("title")->Span;
		Doc.Full = DetailBuilder::Recognize(Root, Doc.Chart);
		for (std::size_t I = 0; I < Doc.Chart.Streams.size(); ++I)
		{
			const auto& S = Doc.Chart.Streams[I];
			if (!S.Reachable || S.Parent >= 0 || S.Source == ESource::One || S.Source == ESource::PlanSessions) continue;
			const auto* Scope = Root.Find("data")->Array[I].Find("scope");
			if (!Scope || S.ScopeInput >= 0 || S.Days < 0 || (!Doc.ScopeTokens.empty() && S.Days != Doc.Days))
			{
				Doc.ScopeTokens.clear();
				break;
			}
			Doc.ScopeTokens.push_back(Scope->Span);
			Doc.Days = S.Days;
		}
		return Doc;
	}

	const std::string& Source() const { return Original; }
	const FChart& Compiled() const { return Chart; }
	const std::optional<FSettings>& Settings() const { return Full; }
	std::optional<int> EditableRange() const { return ScopeTokens.empty() ? std::nullopt : std::optional<int>(Days); }

	// No-op edits preserve the entire file. Replacements are applied backwards so spans stay valid.
	std::optional<std::string> Patch(std::optional<std::string_view> Name, std::optional<int> Range,
	                                 FDiagnostic* Info = nullptr) const
	{
		if (Info) *Info = {};
		using namespace DetailBuilder;
		std::vector<std::pair<StrictJson::FSpan, std::string>> Changes;
		if (Name && *Name != Chart.Title)
		{
			if (!ValidName(*Name))
			{
				if (Info) Info->Reason = "Enter a nonblank name of at most 80 UTF-8 bytes.";
				return std::nullopt;
			}
			Changes.emplace_back(TitleToken, Quote(*Name));
		}
		if (Range)
		{
			if (ScopeTokens.empty() || !ValidScope(*Range))
			{
				if (Info) Info->Reason = "This date range is not available for this graph.";
				return std::nullopt;
			}
			if (*Range != Days) for (const auto Span : ScopeTokens) Changes.emplace_back(Span, Scope(*Range));
		}
		std::sort(Changes.begin(), Changes.end(), [](const auto& A, const auto& B) { return A.first.First > B.first.First; });
		std::string Result = Original;
		for (const auto& [Span, Text] : Changes) Result.replace(Span.First, Span.End - Span.First, Text);
		if (!Changes.empty())
		{
			StrictJson::FValue Root;
			FChart Candidate;
			if (ParseDocument(Result, Root, Candidate, Info) != EError::Ok) return std::nullopt;
		}
		return Result;
	}
};
} // namespace Veloverse::Charts::Builder
