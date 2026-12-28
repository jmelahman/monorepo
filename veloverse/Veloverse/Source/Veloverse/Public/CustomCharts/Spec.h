// Chart format 1: validated, typed, engine-free execution plan. See .ai/custom-charts.md.
#pragma once

#include "StrictJson.h"

#include <algorithm>
#include <array>
#include <limits>
#include <set>
#include <utility>

namespace Veloverse::Charts
{
inline constexpr int MaxBytes = 64 * 1024;
inline constexpr int MaxSamples = 1000000;
inline constexpr int MaxSummaryRows = 100000;
inline constexpr int MaxRideSamples = 86400;
inline constexpr int MaxRides = 10000;
inline constexpr std::size_t MiB = 1024 * 1024;
inline constexpr double Null = std::numeric_limits<double>::quiet_NaN();
inline constexpr double Magnitude = 1e100;

inline bool Missing(double Value) { return std::isnan(Value); }
inline double Number(double Value)
{
	return std::isfinite(Value) && std::abs(Value) <= Magnitude ? (Value == 0 ? 0 : Value) : Null;
}
inline bool Whole(double Value) { return std::isfinite(Value) && std::floor(Value) == Value; }

enum class EError { Ok, Invalid, Newer, Older, Limit, Repeated, Cancelled, Source };
inline const char* Message(EError Error)
{
	switch (Error)
	{
	case EError::Ok: return "";
	case EError::Invalid: return "Chart file is invalid: unsupported field or value.";
	case EError::Newer: return "This chart needs a newer game version.";
	case EError::Older: return "This chart format is no longer supported.";
	case EError::Limit: return "Chart is too large. Use fewer rides or group the data.";
	case EError::Repeated: return "Chart has repeated keys. Group the data first.";
	case EError::Cancelled: return "Chart evaluation was cancelled.";
	case EError::Source: return "Chart could not read the saved data.";
	}
	return "";
}

struct FDiagnostic
{
	StrictJson::FSpan Bytes;
	std::size_t Line = 0, Column = 0; // 1-based Unicode columns; 0 means no location.
	std::string Reason;
};

enum class EType { Null, Number, Text, Bool };
enum class ESource { Rides, Samples, Zones, Segments, Efforts, Days, Intervals, PlanSessions, One };
struct FField { std::string_view Name; EType Type = EType::Number; };

inline std::string_view SourceName(ESource Source)
{
	constexpr std::string_view Names[] = {
	    "rides", "samples", "zones", "segments", "efforts", "days", "intervals", "plan_sessions", "one"};
	return Names[static_cast<int>(Source)];
}

inline const std::vector<FField>& Fields(ESource Source)
{
	constexpr auto T = EType::Text, B = EType::Bool;
	static const std::vector<FField> Schemas[] = {
	    {{"ride",T},{"route",T},{"map",T},{"workout",T},{"start"},{"ftp_w"},{"weight_kg"},{"max_bpm"},
	     {"seconds"},{"metres"},{"climbed_m"},{"average_w"},{"weighted_w"},{"max_w"},{"kj"},{"average_rpm"},
	     {"average_bpm"},{"peak_bpm"},{"average_ms"},{"relative_power"},{"variability"},{"load"},
	     {"efficiency"},{"drift_pct"}},
	    {{"ride",T},{"start"},{"ftp_w"},{"max_bpm"},{"second"},{"metres"},{"watts"},{"rpm"},{"bpm"},
	     {"speed_ms"},{"elevation_m"},{"east_m"},{"south_m"}},
	    {{"ride",T},{"start"},{"zone"},{"seconds"}},
	    {{"ride",T},{"name",T},{"start"},{"segment"},{"seconds"},{"watts"},{"rank"},{"of"},{"pr",B}},
	    {{"ride",T},{"start"},{"duration"},{"watts"}},
	    {{"date"},{"load"},{"rides"}},
	    {{"ride",T},{"workout",T},{"revision",T},{"label",T},{"start"},{"run"},{"step"},{"seconds"},
	     {"planned_w"},{"actual_w"}},
	    {{"plan",T},{"workout",T},{"note",T},{"session"},{"week"},{"done",B},{"planned_load"},{"actual_load"}},
	    {}};
	return Schemas[static_cast<int>(Source)];
}

struct FColumn { std::string Name; EType Type; int Id; };
using FSchema = std::vector<FColumn>;

enum class EOp
{
	Literal, Field, Constant, Prev, Add, Sub, Mul, Div, Mod, Pow, Min, Max, Abs, Floor, Log, Exp,
	Eq, Ne, Lt, Le, Gt, Ge, And, Or, Not, If, Coalesce, IsNull, Day, Hour, Weekday, Week, Month, Year, DayOfMonth
};
struct FNode
{
	EOp Op = EOp::Literal;
	EType Type = EType::Null;
	int Ref = -1;
	std::array<int, 3> Args{};
	double Value = Null;
	std::string Text;
};
using FExpr = std::vector<FNode>; // root last; children are indexes

enum class EStep { Filter, Formula, Bin, Group, Sort, Total, Mean, Ewma, Lag, Diff, Join, Fit, Scan };
enum class EAggregate { Sum, Mean, Max, Percentile, Count };
struct FAggregate { EAggregate Op; int Input, Output; double Percent; };
struct FStep
{
	EStep Op{};
	FExpr Expr;
	std::vector<int> Keys;
	std::vector<std::pair<int, int>> Pairs;  // sort (column, descending) or join (left, right)
	std::vector<std::pair<int, int>> Copies; // join (right, output)
	std::vector<FAggregate> Aggs;
	std::vector<double> Edges;
	int Field = -1, Field2 = -1, Out = -1, Out2 = -1, Right = -1, N = 1;
	double Param = 0;
};

struct FInput { std::string Id, Label; double Default, Min, Max; bool DayScope = false; };
struct FStream
{
	std::string Id;
	ESource Source = ESource::One;
	int Parent = -1;
	int Days = 0; // 0 = all, -1 = selected
	int ScopeInput = -1;
	bool UsesSamples = false;
	bool UsesRides = false;
	bool Reachable = false;
	FSchema Schema;
	FSchema Projection;
	std::vector<FStep> Steps;
};

enum class EScale { Linear, Log, Time, Category };
enum class EMark { Line, Area, Bar, Point, Cell, Rule, Band, Text, Arc };
struct FAxis
{
	EScale Scale{};
	std::string Unit, Label;
	bool Fixed = false;
	double Low = 0, High = 0;
};
struct FTip { int Field; std::string Unit, Label; };
struct FLayer
{
	int Stream = -1;
	EMark Mark{};
	int X = -1, Y = -1, X2 = -1, Y2 = -1, Series = -1, Color = -1, Size = -1, Text = -1, Facet = -1;
	bool Stack = false;
	std::string Style;
	std::vector<std::pair<std::string,std::string>> SeriesStyle;
	std::array<int,2> XRange{-1,-1}, YRange{-1,-1};
	std::string Role = "accent", Label;
	std::vector<FTip> Tips;
};
struct FView { FAxis X, Y; bool Polar = false; std::vector<FLayer> Layers; };

struct FReadout { int Stream; FTip Value; };
struct FChart
{
	std::string Title, Empty, RideNeeds;
	std::vector<FReadout> Readouts;
	std::vector<FInput> Inputs;
	std::vector<FStream> Streams;
	std::vector<FView> Views;
	std::vector<EType> Types; // column IDs are unique across the compiled plan
};

namespace Detail
{
using J = StrictJson::FValue;
using K = StrictJson::EKind;

inline bool IsText(std::string_view Text, std::size_t Limit = 80)
{
	if (Text.empty() || Text.size() > Limit) return false;
	for (std::size_t At = 0; At < Text.size();)
		if (StrictJson::IsHidden(StrictJson::NextCodePoint(Text, At))) return false;
	return true;
}
inline bool IsId(std::string_view Text)
{
	const auto Letter = [](char C) { return (C >= 'a' && C <= 'z') || (C >= 'A' && C <= 'Z'); };
	return !Text.empty() && Text.size() <= 32 && Letter(Text.front()) &&
	       std::all_of(Text.begin(), Text.end(), [&](char C) { return Letter(C) || StrictJson::IsDigit(C) || C == '_'; });
}
inline bool Tuple(const J& V, std::size_t Min, std::size_t Max)
{
	return V.Kind == K::Array && V.Array.size() >= Min && V.Array.size() <= Max;
}
inline bool String(const J* V, std::string& Out, bool Id = false)
{
	if (!V || V->Kind != K::String || !(Id ? IsId(V->String) : IsText(V->String))) return false;
	Out = V->String;
	return true;
}
inline bool Num(const J* V, double& Out)
{
	if (!V || V->Kind != K::Number) return false;
	Out = V->Number;
	return true;
}
inline bool Int(const J& V, int& Out, int Min, int Max)
{
	if (V.Kind != K::Number || !V.Integer || V.Number < Min || V.Number > Max) return false;
	Out = static_cast<int>(V.Number);
	return true;
}
inline bool OneOf(std::string_view Value, std::initializer_list<std::string_view> Options)
{
	return std::find(Options.begin(), Options.end(), Value) != Options.end();
}
inline bool Unit(std::string_view Value)
{
	return OneOf(Value, {"raw","day","s","distance","height","speed","mass","W","rpm","bpm","kJ","W/bpm","W/kg","kJ/kg",
	                     "%","points","weekday","month","clock-hour","rides","ride-date"});
}
inline bool Compatible(EType A, EType B) { return A == B || A == EType::Null || B == EType::Null; }

class FCompiler
{
	FChart Chart;
	std::set<int> Read;
	std::vector<std::set<int>> StreamReads;
	std::vector<FSchema> Base;
	int ExprNodes = 0, Steps = 0, Layers = 0;
	EError Error = EError::Invalid;
	std::string Where, Reason;
	StrictJson::FSpan At;

	bool RefuseAt(const J& V, std::string Why)
	{
		At = V.Span;
		return Refuse(std::move(Why));
	}

	bool Refuse(std::string Why)
	{
		Reason = std::move(Why);
		return false;
	}
	static std::string KnownName(std::string_view Name, std::string_view Prefix = {})
	{
		return IsId(Name) ? " " + std::string(Prefix) + std::string(Name) : "";
	}
	std::string Diagnostic() const
	{
		std::string Out = "Chart file is invalid: " + (Where.empty() ? "" : Where + ": ") +
		    (Reason.empty() ? "unsupported field or value" : Reason) + ".";
		if (Out.size() > 120) { Out.resize(117); Out += "..."; }
		return Out;
	}
	bool Shape(const J& V, std::initializer_list<std::string_view> Keys)
	{
		if (V.Kind != K::Object) return Refuse("expected an object");
		for (const auto& [Key, Item] : V.Object)
			if (std::find(Keys.begin(), Keys.end(), Key) == Keys.end())
				{ At = Item.KeySpan; return Refuse("unknown key" + KnownName(Key)); }
		return true;
	}

	int Add(FSchema& Schema, std::string Name, EType Type)
	{
		const int Id = static_cast<int>(Chart.Types.size());
		Schema.push_back({std::move(Name), Type, Id});
		Chart.Types.push_back(Type);
		return Id;
	}
	int Output(FSchema& Schema, const J& V, EType Type)
	{
		std::string Name;
		if (!String(&V, Name, true))
		{
			RefuseAt(V, "expected an output field name");
			return -1;
		}
		if (std::any_of(Schema.begin(), Schema.end(), [&](const auto& C) { return C.Name == Name; }))
		{
			RefuseAt(V, "output field already exists" + KnownName(Name));
			return -1;
		}
		if (Schema.size() >= 64) { Error = EError::Limit; return -1; }
		return Add(Schema, std::move(Name), Type);
	}
	int Field(const FSchema& Schema, std::string_view Name)
	{
		for (const auto& C : Schema)
			if (C.Name == Name) { Read.insert(C.Id); return C.Id; }
		Refuse("unknown field" + KnownName(Name, "$"));
		return -1;
	}
	int Field(const FSchema& Schema, const J& V)
	{
		if (V.Kind == K::String)
		{
			const int Id = Field(Schema, std::string_view(V.String));
			if (Id < 0) RefuseAt(V, "This data stream has no field" +
			    (IsId(V.String) ? " \"" + V.String + "\"" : std::string{}) + ".");
			return Id;
		}
		RefuseAt(V, "expected a field name");
		return -1;
	}
	EType Type(int Id) const { return Id < 0 ? EType::Null : Chart.Types[Id]; }
	bool Numeric(int Id) const { return Id >= 0 && Compatible(Type(Id), EType::Number); }
	int Stream(std::string_view Name) const
	{
		for (int I = 0; I < static_cast<int>(Chart.Streams.size()); ++I)
			if (Chart.Streams[I].Id == Name) return I;
		return -1;
	}
	int Input(std::string_view Name) const
	{
		for (int I = 0; I < static_cast<int>(Chart.Inputs.size()); ++I)
			if (Chart.Inputs[I].Id == Name) return I;
		return -1;
	}
	static int Profile(std::string_view Name)
	{
		constexpr std::string_view Names[] = {"ftp_w", "weight_kg", "max_bpm", "today"};
		for (int I = 0; I < 4; ++I) if (Names[I] == Name) return I;
		return -1;
	}
	bool Expr(const J& V, const FSchema& Schema, FExpr& Out, bool Prev, int Depth = 1)
	{
		const auto ParentLocation = At;
		At = V.Span;
		if (Depth > 12 || ++ExprNodes > 2048 || Out.size() >= 64)
		{
			Error = EError::Limit;
			return false;
		}
		FNode Node;
		if (V.Kind == K::Number || V.Kind == K::Bool)
		{
			Node.Type = V.Kind == K::Number ? EType::Number : EType::Bool;
			Node.Value = V.Number;
		}
		else if (V.Kind == K::String)
		{
			if (V.String.starts_with('$'))
			{
				Node.Op = EOp::Field;
				Node.Ref = Field(Schema, std::string_view(V.String).substr(1));
				if (Node.Ref < 0) return false;
				Node.Type = Type(Node.Ref);
			}
			else if (V.String.starts_with('@'))
			{
				const auto Name = std::string_view(V.String).substr(1);
				Node.Type = EType::Number;
				if (Prev && Name == "prev") Node.Op = EOp::Prev;
				else
				{
					Node.Op = EOp::Constant;
					Node.Ref = Profile(Name);
					if (Node.Ref < 0)
					{
						const int Id = Input(Name);
						if (Id < 0) return Refuse("unknown constant" + KnownName(Name, "@"));
						Node.Ref = Id + 4;
					}
				}
			}
			else
			{
				if (!IsText(V.String)) return false;
				Node.Type = EType::Text;
				Node.Text = V.String;
			}
		}
		else if (V.Kind == K::Array)
		{
			constexpr auto N = EType::Number, B = EType::Bool, Any = EType::Null;
			struct FOperator { std::string_view Name; EOp Op; int Arity; EType Arg, Result; };
			static constexpr FOperator Operators[] = {
			    {"+",EOp::Add,2,N,N},{"-",EOp::Sub,2,N,N},{"*",EOp::Mul,2,N,N},{"/",EOp::Div,2,N,N},
			    {"mod",EOp::Mod,2,N,N},{"pow",EOp::Pow,2,N,N},{"min",EOp::Min,2,N,N},{"max",EOp::Max,2,N,N},
			    {"abs",EOp::Abs,1,N,N},{"floor",EOp::Floor,1,N,N},{"log",EOp::Log,1,N,N},{"exp",EOp::Exp,1,N,N},
			    {"=",EOp::Eq,2,Any,B},{"!=",EOp::Ne,2,Any,B},{"<",EOp::Lt,2,N,B},{"<=",EOp::Le,2,N,B},
			    {">",EOp::Gt,2,N,B},{">=",EOp::Ge,2,N,B},{"and",EOp::And,2,B,B},{"or",EOp::Or,2,B,B},
			    {"not",EOp::Not,1,B,B},{"if",EOp::If,3,Any,Any},{"coalesce",EOp::Coalesce,2,Any,Any},
			    {"isnull",EOp::IsNull,1,Any,B},{"day",EOp::Day,1,N,N},{"hour",EOp::Hour,1,N,N},
			    {"weekday",EOp::Weekday,1,N,N},{"week",EOp::Week,1,N,N},{"month",EOp::Month,1,N,N},
			    {"year",EOp::Year,1,N,N},{"dayofmonth",EOp::DayOfMonth,1,N,N}};
			if (!Tuple(V, 2, 4) || V.Array[0].Kind != K::String) return false;
			const auto It = std::find_if(std::begin(Operators), std::end(Operators),
			    [&](const auto& O) { return O.Name == V.Array[0].String; });
			if (It == std::end(Operators)) return RefuseAt(V.Array[0], "unknown operator" + KnownName(V.Array[0].String));
			if (V.Array.size() != static_cast<std::size_t>(It->Arity + 1)) return Refuse("wrong number of operands");
			Node.Op = It->Op;
			Node.Type = It->Result;
			std::array<EType, 3> Args{};
			for (int I = 0; I < It->Arity; ++I)
			{
				if (!Expr(V.Array[I+1], Schema, Out, Prev, Depth + 1)) return false;
				Node.Args[I] = static_cast<int>(Out.size()) - 1;
				Args[I] = Out.back().Type;
				if (It->Arg != Any && !Compatible(It->Arg, Args[I])) return RefuseAt(V.Array[I+1], "wrong operand type");
			}
			if (Node.Op == EOp::If && !Compatible(B, Args[0])) return false;
			if (Node.Op == EOp::If || Node.Op == EOp::Coalesce || Node.Op == EOp::Eq || Node.Op == EOp::Ne)
			{
				const int I = Node.Op == EOp::If ? 1 : 0;
				if (!Compatible(Args[I], Args[I+1])) return false;
				if (Node.Type == Any) Node.Type = Args[I] == Any ? Args[I+1] : Args[I];
			}
		}
		else if (V.Kind != K::Null) return false;
		if (Out.size() >= 64) { Error = EError::Limit; return false; }
		Out.push_back(std::move(Node));
		At = ParentLocation;
		return true;
	}

	bool Keys(const J& V, const FSchema& Schema, std::vector<int>& Out)
	{
		if (!Tuple(V, 0, 4)) return false;
		for (const auto& Name : V.Array)
		{
			const int Id = Field(Schema, Name);
			if (Id < 0 || std::find(Out.begin(), Out.end(), Id) != Out.end()) return false;
			Out.push_back(Id);
		}
		return true;
	}

	bool Step(const J& V, FStream& StreamSpec)
	{
		At = V.Span;
		if (++Steps > 24) { Error = EError::Limit; return false; }
		if (!Tuple(V, 2, 7) || V.Array[0].Kind != K::String) return false;
		const auto& A = V.Array;
		const auto& Op = A[0].String;
		auto& Schema = StreamSpec.Schema;
		auto& S = StreamSpec.Steps.emplace_back();
		const auto Exact = [&](std::size_t N) { return A.size() == N; };
		if (Op == "filter")
		{
			S.Op = EStep::Filter;
			return Exact(2) && Expr(A[1], Schema, S.Expr, false) && Compatible(EType::Bool, S.Expr.back().Type);
		}
		if (Op == "formula" || Op == "scan")
		{
			const bool Scan = Op == "scan";
			S.Op = Scan ? EStep::Scan : EStep::Formula;
			if (Scan ? !Tuple(V, 4, 5) : !Exact(3)) return false;
			if (Scan && (!Num(&A[2], S.Param) || (A.size() == 5 && !Keys(A[4], Schema, S.Keys)))) return false;
			if (!Expr(A[Scan ? 3 : 2], Schema, S.Expr, Scan) ||
			    (Scan && !Compatible(S.Expr.back().Type, EType::Number))) return false;
			S.Out = Output(Schema, A[1], Scan ? EType::Number : S.Expr.back().Type);
			return S.Out >= 0;
		}
		if (Op == "bin")
		{
			S.Op = EStep::Bin;
			double Low, High, Width;
			if (!Exact(7) || !Numeric(S.Field = Field(Schema, A[1])) || !Num(&A[2], Low) ||
			    !Num(&A[3], High) || !Num(&A[4], Width) || High <= Low || Width <= 0) return false;
			const double Bins = std::ceil((High - Low) / Width);
			if (!std::isfinite(Bins) || Bins < 1 || Bins > 256) return false;
			S.Edges.push_back(Low);
			for (int I = 1; I <= static_cast<int>(Bins); ++I)
			{
				const double Edge = I == static_cast<int>(Bins) ? High : Low + I * Width;
				if (Edge <= S.Edges.back() || Edge > High) return false;
				S.Edges.push_back(Edge);
			}
			return (S.Out = Output(Schema, A[5], EType::Number)) >= 0 &&
			       (S.Out2 = Output(Schema, A[6], EType::Number)) >= 0;
		}
		if (Op == "sort")
		{
			S.Op = EStep::Sort;
			if (!Exact(2) || !Tuple(A[1], 1, 4)) return false;
			std::set<int> Seen;
			for (const auto& Order : A[1].Array)
			{
				if (!Tuple(Order, 2, 2)) return false;
				const int Id = Field(Schema, Order.Array[0]);
				const auto& Dir = Order.Array[1];
				if (Id < 0 || !Seen.insert(Id).second || Dir.Kind != K::String ||
				    !OneOf(Dir.String, {"asc","desc"})) return false;
				S.Pairs.emplace_back(Id, Dir.String == "desc");
			}
			return true;
		}
		if (Op == "group")
		{
			S.Op = EStep::Group;
			if (!Exact(3) || !Keys(A[1], Schema, S.Keys) || !Tuple(A[2], 1, 8)) return false;
			FSchema Next;
			for (int Id : S.Keys)
				Next.push_back(*std::find_if(Schema.begin(), Schema.end(), [&](const auto& C) { return C.Id == Id; }));
			for (const auto& Agg : A[2].Array)
			{
				if (!Tuple(Agg, 3, 4) || Agg.Array[1].Kind != K::String) return false;
				const auto& Name = Agg.Array[1].String;
				if (!OneOf(Name, {"sum","mean","max","percentile","count"}))
					return RefuseAt(Agg.Array[1], "unknown summary operation" + KnownName(Name));
				const auto Kind = Name == "sum" ? EAggregate::Sum : Name == "mean" ? EAggregate::Mean :
				    Name == "max" ? EAggregate::Max : Name == "count" ? EAggregate::Count : EAggregate::Percentile;
				const int In = Agg.Array[2].Kind == K::Null ? -1 : Field(Schema, Agg.Array[2]);
				if (Kind == EAggregate::Count ? (In < 0 && Agg.Array[2].Kind != K::Null) : !Numeric(In)) return false;
				double Percent = 0;
				if (Kind == EAggregate::Percentile ?
				    (Agg.Array.size() != 4 || !Num(&Agg.Array[3], Percent) || Percent < 0 || Percent > 100) :
				    Agg.Array.size() != 3) return false;
				const int Out = Output(Next, Agg.Array[0], EType::Number);
				if (Out < 0) return false;
				S.Aggs.push_back({Kind, In, Out, Percent});
			}
			Schema = std::move(Next);
			return true;
		}
		if (Op == "fit")
		{
			S.Op = EStep::Fit;
			if (!Exact(5) || !Numeric(S.Field = Field(Schema, A[1])) || !Numeric(S.Field2 = Field(Schema, A[2])))
				return false;
			Schema.clear();
			return (S.Out = Output(Schema, A[3], EType::Number)) >= 0 &&
			       (S.Out2 = Output(Schema, A[4], EType::Number)) >= 0;
		}
		if (Op == "join")
		{
			S.Op = EStep::Join;
			if (!Exact(4) || A[1].Kind != K::String || (S.Right = Stream(A[1].String)) < 0 ||
			    !Tuple(A[2], 0, 4) || !Tuple(A[3], 1, 8)) return false;
			const auto& Right = Chart.Streams[S.Right].Schema;
			StreamSpec.UsesRides |= Chart.Streams[S.Right].UsesRides;
			std::set<int> LeftKeys, RightKeys;
			for (const auto& Pair : A[2].Array)
			{
				if (!Tuple(Pair, 2, 2)) return false;
				const int L = Field(Schema, Pair.Array[0]), R = Field(Right, Pair.Array[1]);
				if (L < 0 || R < 0 || !Compatible(Type(L), Type(R)) ||
				    !LeftKeys.insert(L).second || !RightKeys.insert(R).second) return false;
				S.Pairs.emplace_back(L, R);
			}
			for (const auto& Pair : A[3].Array)
			{
				if (!Tuple(Pair, 2, 2)) return false;
				const int R = Field(Right, Pair.Array[0]);
				if (R < 0) return false;
				const int Out = Output(Schema, Pair.Array[1], Type(R));
				if (Out < 0) return false;
				S.Copies.emplace_back(R, Out);
			}
			return true;
		}
		if (!OneOf(Op, {"total","mean","ewma","lag","diff"})) return RefuseAt(A[0], "unknown transform" + KnownName(Op));
		if (A.size() < 3) return Refuse("wrong number of transform arguments");
		S.Op = Op == "total" ? EStep::Total : Op == "mean" ? EStep::Mean : Op == "ewma" ? EStep::Ewma :
		       Op == "lag" ? EStep::Lag : EStep::Diff;
		S.Field = Field(Schema, A[1]);
		if (S.Field < 0 || (S.Op != EStep::Lag && !Numeric(S.Field))) return false;
		std::size_t Arg = 3;
		if (S.Op == EStep::Mean || S.Op == EStep::Ewma)
		{
			if (Arg == A.size()) return false;
			if (S.Op == EStep::Mean ? !Int(A[Arg], S.N, 1, 1024) :
			    (!Num(&A[Arg], S.Param) || S.Param < 1 || S.Param > 3650)) return false;
			++Arg;
		}
		else if ((S.Op == EStep::Lag || S.Op == EStep::Diff) && Arg < A.size())
		{
			if (!Int(A[Arg++], S.N, 1, 1024)) return false;
		}
		if (Arg < A.size() && !Keys(A[Arg++], Schema, S.Keys)) return false;
		return Arg == A.size() && (S.Out = Output(Schema, A[2], S.Op == EStep::Lag ? Type(S.Field) : EType::Number)) >= 0;
	}

	bool StreamSpec(const J& V)
	{
		FStream S;
		std::string From;
		if (!Shape(V, {"id","from","scope","steps"})) return false;
		const auto* Id = V.Find("id");
		const auto* FromKey = V.Find("from");
		if (!String(Id, S.Id, true))
			return RefuseAt(Id ? *Id : V, "Give this data stream a short name in \"id\".");
		if (!String(FromKey, From, true))
			return RefuseAt(FromKey ? *FromKey : V, "Set \"from\" to the source or earlier data stream to use.");
		if (Stream(S.Id) >= 0)
			return RefuseAt(*Id, "The data name \"" + S.Id + "\" is already in use in this graph.");
		Where += " (" + S.Id + ")";
		bool Builtin = false;
		for (int I = 0; I <= static_cast<int>(ESource::One); ++I)
		{
			const auto Source = static_cast<ESource>(I);
			if (SourceName(Source) == S.Id)
				return RefuseAt(*Id, "\"" + S.Id + "\" can’t be used as a data name because the game uses it.");
			if (SourceName(Source) == From) { Builtin = true; S.Source = Source; }
		}
		const J* Scope = V.Find("scope");
		if (Builtin)
		{
			S.UsesSamples = S.Source == ESource::Samples;
			S.UsesRides = S.Source != ESource::One;
			S.Days = S.Source == ESource::Days ? 270 : S.UsesSamples || S.Source == ESource::Intervals ? -1 : 0;
			const bool RideBacked = S.Source != ESource::One && S.Source != ESource::PlanSessions;
			if (Scope)
			{
				At = Scope->Span;
				if (!RideBacked) return false;
				if (Scope->Kind == K::String)
				{
					if (Scope->String == "all") S.Days = 0;
					else if (Scope->String == "selected" && S.Source != ESource::Days) S.Days = -1;
					else if (Scope->String.starts_with('@') &&
					         (S.ScopeInput = Input(std::string_view(Scope->String).substr(1))) >= 0)
					{
						auto& Control = Chart.Inputs[S.ScopeInput];
						if (!Whole(Control.Min) || !Whole(Control.Max) || !Whole(Control.Default) ||
						    Control.Min < 1 || Control.Max > 3650) return false;
						Control.DayScope = true;
					}
					else return Refuse("unsupported scope");
				}
				else if (!Int(*Scope, S.Days, 1, 3650)) return Refuse("expected a scope of 1 to 3650 days");
			}
			for (const auto& F : Fields(S.Source)) Add(S.Schema, std::string(F.Name), F.Type);
		}
		else
		{
			S.Parent = Stream(From);
			if (Scope) return RefuseAt(*Scope, "a derived stream cannot set a scope");
			if (S.Parent < 0) return RefuseAt(*V.Find("from"), "unknown source or earlier stream" + KnownName(From));
			S.Schema = Chart.Streams[S.Parent].Schema;
			S.Source = Chart.Streams[S.Parent].Source;
			S.UsesSamples = Chart.Streams[S.Parent].UsesSamples;
			S.UsesRides = Chart.Streams[S.Parent].UsesRides;
		}
		Base.push_back(Builtin ? S.Schema : FSchema{});
		Read.clear();
		if (const auto* List = V.Find("steps"))
		{
			if (List->Kind != K::Array) return RefuseAt(*List, "expected a list of transforms");
			const auto StreamLocation = Where;
			for (std::size_t I = 0; I < List->Array.size(); ++I)
			{
				Where = StreamLocation + ", step " + std::to_string(I + 1);
				if (!Step(List->Array[I], S)) return false;
			}
		}
		Chart.Streams.push_back(std::move(S));
		StreamReads.push_back(std::move(Read));
		return true;
	}

	bool Axis(const J* V, FAxis& Out)
	{
		std::string Scale;
		if (V) At = V->Span;
		if (!V || !Tuple(*V, 3, 4) || !String(&V->Array[0], Scale) || !String(&V->Array[1], Out.Unit) ||
		    !Unit(Out.Unit) || !String(&V->Array[2], Out.Label) || !OneOf(Scale, {"linear","log","time","category"}))
			return false;
		Out.Scale = Scale == "linear" ? EScale::Linear : Scale == "log" ? EScale::Log :
		            Scale == "time" ? EScale::Time : EScale::Category;
		if ((Out.Scale == EScale::Category && !OneOf(Out.Unit, {"raw","ride-date"})) ||
		    (Out.Unit == "ride-date" && Out.Scale != EScale::Category) ||
		    (Out.Scale == EScale::Time && !OneOf(Out.Unit, {"day","month"}))) return false;
		if (V->Array.size() == 4)
		{
			const auto& D = V->Array[3];
			if (Out.Scale == EScale::Category || !Tuple(D, 2, 2) || !Num(&D.Array[0], Out.Low) ||
			    !Num(&D.Array[1], Out.High) || Out.Low >= Out.High ||
			    (Out.Scale == EScale::Log && Out.Low <= 0) ||
			    (Out.Scale == EScale::Time && (!Whole(Out.Low) || !Whole(Out.High)))) return false;
			Out.Fixed = true;
		}
		return true;
	}

	bool Layer(const J& V, FView& View, const J* Facet)
	{
		At = V.Span;
		if (++Layers > 8) { Error = EError::Limit; return false; }
		FLayer L;
		std::string Data, Mark;
		if (!Shape(V, {"data","mark","x","y","x2","y2","series","role","color","size","stack","label","text","tip","style","series_style","x_range","y_range"}) ||
		    !String(V.Find("data"), Data) || !String(V.Find("mark"), Mark))
			return false;
		constexpr std::string_view Marks[] = {"line","area","bar","point","cell","rule","band","text","arc"};
		L.Stream = Stream(Data);
		if (L.Stream < 0) return RefuseAt(*V.Find("data"), "unknown stream" + KnownName(Data));
		const auto M = std::find(std::begin(Marks), std::end(Marks), Mark);
		if (M == std::end(Marks)) return RefuseAt(*V.Find("mark"), "unknown chart mark" + KnownName(Mark));
		L.Mark = static_cast<EMark>(M - std::begin(Marks));
		const auto& Schema = Chart.Streams[L.Stream].Schema;
		const auto Bind = [&](std::string_view Key, int& Id)
		{
			const auto* Value = V.Find(Key);
			return !Value || (Id = Field(Schema, *Value)) >= 0;
		};
		if (!Bind("x", L.X) || !Bind("y", L.Y) || !Bind("x2", L.X2) || !Bind("y2", L.Y2) ||
		    !Bind("series", L.Series) || !Bind("color", L.Color) || !Bind("size", L.Size) || !Bind("text", L.Text))
			return false;
		if (Facet && (L.Facet = Field(Schema, *Facet)) < 0) return false;
		if (const auto* Role = V.Find("role"); Role &&
		    (!String(Role, L.Role) || !OneOf(L.Role, {"accent","ink","muted","sky","heart","fatigue","ok","zones"}))) return false;
		if (const auto* Label = V.Find("label"); Label && !String(Label, L.Label)) return false;
		if (const auto* Style = V.Find("style"); Style &&
		    (!String(Style,L.Style) || !((L.Mark == EMark::Bar && OneOf(L.Style,{"tick","inset"})) ||
		                                  (L.Mark == EMark::Line && L.Style == "markers")))) return false;
		if (const auto* Entries = V.Find("series_style"))
		{
			if (L.Series < 0 || Chart.Types[L.Series] != EType::Text || !Tuple(*Entries,1,16)) return false;
			for (const auto& Entry : Entries->Array)
			{
				std::string Name, Hue;
				if (!Tuple(Entry,2,2) || !String(&Entry.Array[0],Name) || !String(&Entry.Array[1],Hue) ||
				    !OneOf(Hue,{"accent","ink","muted","sky","heart","fatigue","ok","zone1","zone2","zone3","zone4","zone5","zone6","zone7"}) ||
				    std::any_of(L.SeriesStyle.begin(),L.SeriesStyle.end(),[&](const auto& Pair){return Pair.first == Name;}))
					return false;
				L.SeriesStyle.emplace_back(std::move(Name),std::move(Hue));
			}
		}
		const auto Range = [&](std::string_view Key, auto& Fields) {
			const auto* Value = V.Find(Key);
			if (!Value) return true;
			if (!Tuple(*Value,2,2)) return false;
			for (int I=0; I<2; ++I)
				if ((Fields[I]=Field(Schema,Value->Array[I])) < 0 || !Numeric(Fields[I])) return false;
			return true;
		};
		if (!Range("x_range",L.XRange) || !Range("y_range",L.YRange)) return false;
		if (const auto* Stack = V.Find("stack"))
		{
			if (Stack->Kind != K::Bool) return false;
			L.Stack = Stack->Number != 0;
		}
		if (const auto* Tips = V.Find("tip"))
		{
			if (!Tuple(*Tips, 0, 6)) return false;
			for (const auto& Tip : Tips->Array)
			{
				FTip T{};
				if (!Tuple(Tip, 3, 3) || (T.Field = Field(Schema, Tip.Array[0])) < 0 ||
				    !String(&Tip.Array[1], T.Unit) || !Unit(T.Unit) || !String(&Tip.Array[2], T.Label)) return false;
				L.Tips.push_back(std::move(T));
			}
		}
		const bool X = L.X >= 0, Y = L.Y >= 0, X2 = L.X2 >= 0, Y2 = L.Y2 >= 0;
		if (L.Mark == EMark::Rule ? (X == Y || X2 || Y2) :
		    L.Mark == EMark::Band ? !((X && X2 && !Y && !Y2) || (Y && Y2 && !X && !X2)) :
		    (!X || !Y)) return false;
		if ((L.Mark == EMark::Cell && (!X2 || !Y2)) || (L.Mark == EMark::Arc && !X2) ||
		    (X2 && !OneOf(Mark, {"cell","arc","bar","band"})) || (Y2 && !OneOf(Mark, {"cell","area","band"})) ||
		    ((L.Text >= 0) != (L.Mark == EMark::Text)) ||
		    (L.Color >= 0 && (!Numeric(L.Color) || !OneOf(Mark, {"point","cell","bar","arc"}))) ||
		    (L.Size >= 0 && (!Numeric(L.Size) || L.Mark != EMark::Point)) ||
		    (View.Polar ? !OneOf(Mark, {"arc","point"}) : L.Mark == EMark::Arc)) return false;
		const auto Position = [&](const FAxis& AxisSpec, int Primary, int Secondary,
		                          std::string_view Key, std::string_view SecondKey)
		{
			if (AxisSpec.Scale == EScale::Category)
			{
				if (Secondary >= 0) return RefuseAt(*V.Find(SecondKey), "category axes cannot bind a second position");
				// A rule/band may not bind this axis at all; keep the existing ride-date rule.
				if (AxisSpec.Unit == "ride-date" && !Numeric(Primary))
					return RefuseAt(Primary < 0 ? V : *V.Find(Key), "ride dates need a numeric field");
				return true;
			}
			if (Primary >= 0 && !Numeric(Primary)) return RefuseAt(*V.Find(Key), "this axis needs a numeric field");
			if (Secondary >= 0 && !Numeric(Secondary)) return RefuseAt(*V.Find(SecondKey), "this axis needs a numeric field");
			return true;
		};
		if (!Position(View.X, L.X, L.X2, "x", "x2") || !Position(View.Y, L.Y, L.Y2, "y", "y2") ||
		    (OneOf(Mark, {"area","bar","arc"}) &&
		     (!Numeric(L.Y) || View.Y.Scale == EScale::Category || (!Y2 && View.Y.Scale == EScale::Log))) ||
		    (L.Stack && (!OneOf(Mark, {"area","bar"}) || L.Series < 0 || Y2 ||
		                 View.Y.Scale != EScale::Linear || !L.Style.empty()))) return false;
		View.Layers.push_back(std::move(L));
		return true;
	}

	bool View(const J& V)
	{
		FView Spec;
		std::string Coord, FacetName;
		At = V.Span;
		if (!Shape(V, {"x","y","coord","facet","layers"}) || !Axis(V.Find("x"), Spec.X) || !Axis(V.Find("y"), Spec.Y))
			return false;
		if (const auto* C = V.Find("coord"))
		{
			if (!String(C, Coord) || !OneOf(Coord, {"xy","polar"})) return false;
			Spec.Polar = Coord == "polar";
		}
		if (Spec.Polar && (Spec.X.Scale != EScale::Linear || !Spec.X.Fixed || Spec.Y.Scale != EScale::Linear ||
		    (Spec.Y.Fixed && Spec.Y.Low != 0))) return false;
		const auto* Facet = V.Find("facet");
		if (Facet && !String(Facet, FacetName, true)) return RefuseAt(*Facet, "expected a facet field name");
		const auto* List = V.Find("layers");
		if (!List || !Tuple(*List, 1, 8)) return false;
		EType FacetType = EType::Null, XType = EType::Null, YType = EType::Null;
		const auto Unify = [&](EType& T, int Id)
		{
			if (!Compatible(T, Type(Id))) return false;
			if (T == EType::Null) T = Type(Id);
			return true;
		};
		const auto ViewLocation = Where;
		for (std::size_t I = 0; I < List->Array.size(); ++I)
		{
			Where = ViewLocation + ", layer " + std::to_string(I + 1);
			if (!Layer(List->Array[I], Spec, Facet)) return false;
			const auto& Last = Spec.Layers.back();
			if (!Unify(FacetType, Last.Facet) || (Spec.X.Scale == EScale::Category && !Unify(XType, Last.X)) ||
			    (Spec.Y.Scale == EScale::Category && !Unify(YType, Last.Y))) return false;
		}
		Chart.Views.push_back(std::move(Spec));
		return true;
	}

	void Require(int Id)
	{
		auto& S = Chart.Streams[Id];
		if (S.Reachable) return;
		S.Reachable = true;
		if (S.Parent >= 0) Require(S.Parent);
		for (const auto& StepSpec : S.Steps)
			if (StepSpec.Right >= 0) Require(StepSpec.Right);
	}

public:
	EError Run(const J& Root, FChart& Out, FDiagnostic* Info, std::string* Explanation)
	{
		const auto Why = Compile(Root, Out);
		if (Explanation) *Explanation = Why == EError::Invalid ? Diagnostic() : Message(Why);
		if (Why != EError::Ok && Info)
		{
			Info->Bytes = At;
			Info->Reason = Why == EError::Invalid ? (Reason.empty() ?
			    (Where.empty() ? "This graph has a setting the game doesn’t recognize." :
			                     "Check the settings in " + Where + ". The game can’t use one of them.") : Reason) : Message(Why);
		}
		return Why;
	}

private:
	EError Compile(const J& Root, FChart& Out)
	{
		At = Root.Span;
		if (Root.Kind != K::Object) { Refuse("expected a chart object"); return Error; }
		const auto* Version = Root.Find("version");
		if (Version) At = Version->Span;
		if (!Version || Version->Kind != K::Number || !Version->Integer)
		{
			Refuse("expected an integer version");
			return Error;
		}
		if (Version->Number != 1) return Version->Number > 1 ? EError::Newer : EError::Older;
		At = Root.Span;
		if (!Shape(Root, {"version","title","inputs","data","views","empty","ride_needs","readouts"})) return Error;
		if (const auto* T = Root.Find("title"); !String(T, Chart.Title))
		{
			if (T) At = T->Span;
			Refuse("expected a chart name of 1 to 80 UTF-8 bytes");
			return Error;
		}
		if (const auto* E = Root.Find("empty"); E && !String(E,Chart.Empty)) return Error;
		if (const auto* N = Root.Find("ride_needs"); N &&
		    (!String(N,Chart.RideNeeds) || !OneOf(Chart.RideNeeds,{"workout","cadence","heart-rate","power"}))) return Error;
		if (const auto* List = Root.Find("inputs"))
		{
			if (!Tuple(*List, 0, 4)) return Error;
			for (std::size_t I = 0; I < List->Array.size(); ++I)
			{
				Where = "input " + std::to_string(I + 1);
				const auto& V = List->Array[I];
				At = V.Span;
				FInput Control{};
				if (!Shape(V, {"id","label","default","min","max"}) || !String(V.Find("id"), Control.Id, true) ||
				    Profile(Control.Id) >= 0 || Control.Id == "prev" || Input(Control.Id) >= 0 ||
				    !String(V.Find("label"), Control.Label) || !Num(V.Find("default"), Control.Default) ||
				    !Num(V.Find("min"), Control.Min) || !Num(V.Find("max"), Control.Max) ||
				    Control.Min >= Control.Max || Control.Default < Control.Min || Control.Default > Control.Max) return Error;
				Chart.Inputs.push_back(std::move(Control));
			}
		}
		const auto* Data = Root.Find("data");
		const auto* Views = Root.Find("views");
		At = Root.Span;
		if (!Data || !Tuple(*Data, 1, 6))
		{
			if (Data) At = Data->Span;
			Refuse("expected 1 to 6 data streams");
			return Error;
		}
		if (!Views || !Tuple(*Views, 1, 2))
		{
			if (Views) At = Views->Span;
			Refuse("expected 1 or 2 chart views");
			return Error;
		}
		for (std::size_t I = 0; I < Data->Array.size(); ++I)
		{
			Where = "data " + std::to_string(I + 1);
			At = Data->Array[I].Span;
			if (!StreamSpec(Data->Array[I])) return Error;
		}
		Read.clear();
		for (std::size_t I = 0; I < Views->Array.size(); ++I)
		{
			Where = "view " + std::to_string(I + 1);
			if (!View(Views->Array[I])) return Error;
		}
		for (const auto& V : Chart.Views) for (const auto& L : V.Layers) Require(L.Stream);
		if (const auto* Readouts = Root.Find("readouts"))
		{
			Where = "readouts";
			At = Readouts->Span;
			if (!Tuple(*Readouts,1,3)) return Error;
			for (const auto& Row : Readouts->Array)
			{
				At = Row.Span;
				std::string StreamId;
				FReadout A{};
				if (!Tuple(Row,4,4) || !String(&Row.Array[0],StreamId,true) || (A.Stream=Stream(StreamId)) < 0 ||
				    (A.Value.Field=Field(Chart.Streams[A.Stream].Schema,Row.Array[1])) < 0 ||
				    !String(&Row.Array[2],A.Value.Unit) || !Unit(A.Value.Unit) ||
				    !String(&Row.Array[3],A.Value.Label)) return Error;
				Require(A.Stream);
				Chart.Readouts.push_back(std::move(A));
			}
		}
		for (std::size_t I = 0; I < Base.size(); ++I)
			if (Chart.Streams[I].Reachable) Read.insert(StreamReads[I].begin(), StreamReads[I].end());
		for (std::size_t I = 0; I < Base.size(); ++I)
			for (const auto& F : Base[I]) if (Read.contains(F.Id)) Chart.Streams[I].Projection.push_back(F);
		Out = std::move(Chart);
		return EError::Ok;
	}
};
} // namespace Detail

// Resolve offsets only for diagnostics, not while parsing every token.
inline void Locate(std::string_view Text, FDiagnostic& Info)
{
	Info.Line = Info.Column = 1;
	for (std::size_t I = 0, End = std::min(Info.Bytes.First, Text.size()); I < End;)
	{
		const auto C = StrictJson::NextCodePoint(Text, I);
		if (C == '\r' || C == '\n')
		{
			if (C == '\r' && I < End && Text[I] == '\n') ++I;
			++Info.Line;
			Info.Column = 1;
		}
		else ++Info.Column;
	}
}

// The lossless editor needs the very same parsed document that was validated.
// Both outputs are unchanged on failure. Evaluate only charts validated here.
inline EError ParseDocument(std::string_view Text, StrictJson::FValue& Document, FChart& Out,
                            FDiagnostic* Info = nullptr, std::string* Explanation = nullptr)
{
	if (Info) *Info = {};
	StrictJson::FValue Root;
	std::size_t Offset = 0;
	const auto Why = StrictJson::Parse(Text, Root, MaxBytes, 20, Magnitude, &Offset);
	if (Why == StrictJson::EError::Ok)
	{
		const auto Result = Detail::FCompiler{}.Run(Root, Out, Info, Explanation);
		if (Result == EError::Ok) Document = std::move(Root);
		else if (Info) Locate(Text, *Info);
		return Result;
	}
	const bool Large = Why == StrictJson::EError::Size || Why == StrictJson::EError::Depth;
	const char* Reason = Why == StrictJson::EError::Duplicate ? "duplicate key" :
	                     Why == StrictJson::EError::Number ? "number out of range" :
	                     Why == StrictJson::EError::Depth ? "chart is nested too deeply" :
	                     Why == StrictJson::EError::Size ? "chart file is too large" : "malformed JSON";
	if (Explanation)
		*Explanation = Large ? Message(EError::Limit) :
		    "Chart file is invalid: byte " + std::to_string(Offset + 1) + ": " + Reason + ".";
	if (Info)
	{
		Info->Reason = Reason;
		if (Why != StrictJson::EError::Size)
		{
			Info->Bytes = {Offset, std::min(Text.size(), Offset + 1)};
			Locate(Text, *Info);
		}
	}
	return Large ? EError::Limit : EError::Invalid;
}

inline EError Parse(std::string_view Text, FChart& Out, std::string* Explanation = nullptr)
{
	StrictJson::FValue Document;
	return ParseDocument(Text, Document, Out, nullptr, Explanation);
}
} // namespace Veloverse::Charts
