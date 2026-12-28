// Evaluates a compiled chart into typed columns. No game, filesystem, layout or cache dependency.
#pragma once

#include "CustomCharts/Spec.h"

#include <bit>
#include <chrono>
#include <functional>
#include <memory>
#include <span>
#include <variant>

namespace Veloverse::Charts
{
struct FContext
{
	double Ftp = 175, Weight = 80, MaxBpm = 190;
	int Today = 0;
	std::string_view SelectedRide;
	std::map<std::string, double, std::less<>> Inputs;
};

struct FRequest
{
	ESource Source;
	int Days; // -1 selected; 0 all; otherwise trailing days (including today)
	int Today;
	std::string_view SelectedRide;
	std::span<const FColumn> Columns; // only these columns, in this order
};

struct FEstimate
{
	std::size_t Rows = 0, Bytes = 0, Work = 0; // upper bounds, including setup and full files read
};

using FCell = std::variant<std::monostate, double, std::string_view, bool>;
using FEmit = std::function<bool(std::span<const FCell>)>;

// One frozen snapshot per evaluation. Measure must not decode sample payloads. Read streams up to
// the measured count; false from Emit means stop immediately. A missing scalar is monostate.
// Adapters skip malformed saved rides and expose a warning separately from the chart result.
class ISources
{
public:
	virtual ~ISources() = default;
	virtual EError Measure(const FRequest&, FEstimate&) const = 0;
	virtual EError Read(const FRequest&, const FEmit&, const std::function<bool()>& Cancelled) const = 0;
};

inline constexpr std::size_t WorkLimit = 80000000;
inline constexpr std::size_t MemoryLimit = 128 * MiB;

struct FOptions
{
	std::size_t Work = WorkLimit, Memory = MemoryLimit; // embedders may lower these caps
	std::function<bool()> Cancelled;
};

struct FUsage { std::size_t Work = 0, Bytes = 0, Peak = 0; };

struct FResult
{
	EError Error = EError::Ok;
	FUsage Usage;
	bool HasData = false;
	// Stream names and schema; only view streams are retained on success.
	std::vector<FSchema> Schemas;
	std::vector<int> RowCounts;
	std::vector<std::vector<std::shared_ptr<const double[]>>> Tables;
	std::vector<std::string> Strings; // numeric text-column cells are indexes into this pool

	int Rows(int Stream) const
	{
		return Stream >= 0 && static_cast<std::size_t>(Stream) < RowCounts.size() ? RowCounts[Stream] : 0;
	}
	double Get(int Stream, int Field, int Row) const
	{
		if (Row < 0 || Row >= Rows(Stream) || Field < 0 || static_cast<std::size_t>(Field) >= Tables[Stream].size())
			return Null;
		const auto& Column = Tables[Stream][Field];
		return Column ? Column[Row] : Null;
	}
	double Get(int Stream, std::string_view Name, int Row) const
	{
		if (Row < 0 || Row >= Rows(Stream)) return Null;
		for (const auto& Column : Schemas[Stream])
			if (Column.Name == Name) return Get(Stream, Column.Id, Row);
		return Null;
	}
	std::string_view Text(double Cell) const
	{
		if (!Whole(Cell) || Cell < 0 || Cell >= static_cast<double>(Strings.size())) return {};
		return Strings[static_cast<std::size_t>(Cell)];
	}
};

namespace Detail
{
inline constexpr int FirstDay = -719162, LastDay = 2932896; // Gregorian years 1–9999
inline bool CivilDay(double Day) { return Day >= FirstDay && Day <= LastDay && Whole(Day); }
inline double DayOf(double Seconds)
{
	const double Day = std::floor(Seconds / 86400);
	return CivilDay(Day) ? Day : Null;
}
inline int Weekday(int Day) { return ((Day + 3) % 7 + 7) % 7; }

struct FBudget
{
	FOptions Options;
	FUsage Usage;
	EError Error = EError::Ok;
	bool Frozen = false;

	bool Fail(EError Why)
	{
		if (Error == EError::Ok) Error = Why;
		return false;
	}
	bool Poll()
	{
		if (Error != EError::Ok) return false;
		return !(Options.Cancelled && Options.Cancelled()) || Fail(EError::Cancelled);
	}
	bool Spend(std::size_t N)
	{
		const auto Limit = std::min(Options.Work, WorkLimit);
		if (N > Limit - Usage.Work) return Fail(EError::Limit);
		Usage.Work += N;
		return Poll();
	}
	bool Allocate(std::size_t Bytes)
	{
		const auto Limit = std::min(Options.Memory, MemoryLimit);
		if (Bytes > Limit - Usage.Bytes) return Fail(EError::Limit);
		Usage.Bytes += Bytes;
		Usage.Peak = std::max(Usage.Peak, Usage.Bytes);
		return true;
	}
};

struct FTable
{
	int Rows = 0;
	std::vector<std::shared_ptr<double[]>> Columns;
	std::vector<int> Live;
	explicit FTable(std::size_t Count = 0) : Columns(Count) {}
	double Get(int Id, int Row) const { return Id < 0 ? Null : Columns[Id][Row]; }
};

class FEvaluator
{
	const FChart& Chart;
	const FContext& Context;
	const ISources& Sources;
	// Columns' deleters hold the ledger alive until all result columns have been freed.
	std::shared_ptr<FBudget> Ledger;
	FBudget& Budget;
	std::vector<FTable> Tables;
	std::vector<std::string> Strings;
	std::map<std::string, int, std::less<>> Interned;
	std::array<double, 8> Constants{};
	std::array<FEstimate, 6> Estimates{};
	std::array<int, 6> Remaining{};
	std::array<bool, 6> Display{};
	bool HasData = false;
	bool HasRideLayers = false;

	// Allocation overhead is charged along with the exact array payload. The fixed plan,
	// metadata and vector bookkeeping fit in the separately reserved base allowance.
	template<class T>
	std::shared_ptr<T[]> Array(std::size_t Count)
	{
		const auto Bytes = Count * sizeof(T) + 128;
		if (!Budget.Allocate(Bytes)) return {};
		return std::shared_ptr<T[]>(new T[Count], [Keep = Ledger, Bytes](T* Ptr)
		{
			delete[] Ptr;
			if (!Keep->Frozen) Keep->Usage.Bytes -= Bytes;
		});
	}
	double* Column(FTable& T, int Id)
	{
		T.Columns[Id] = Array<double>(T.Rows);
		if (!T.Columns[Id]) return nullptr;
		T.Live.push_back(Id);
		return T.Columns[Id].get();
	}
	double Intern(std::string_view Text)
	{
		if (!Budget.Spend(1 + std::bit_width(Interned.size()))) return Null;
		const auto It = Interned.find(Text);
		if (It != Interned.end()) return It->second;
		// Reserve both string copies, tree node, vector slack and allocation overhead.
		if (!Budget.Allocate(256 + 2 * Text.size())) return Null;
		const auto Id = static_cast<int>(Strings.size());
		Interned.emplace(Text, Id);
		Strings.emplace_back(Text);
		return Id;
	}
	int Compare(double A, double B, EType Type) const
	{
		if (Missing(A)) return Missing(B) ? 0 : 1;
		if (Missing(B)) return -1;
		if (A == B) return 0;
		if (Type == EType::Text) return Strings[static_cast<int>(A)] < Strings[static_cast<int>(B)] ? -1 : 1;
		return A < B ? -1 : 1;
	}

	struct FBoundNode { const FNode* Node; const double* Cells; double Literal; };
	using FBound = std::array<FBoundNode, 64>;
	FBound Bind(const FExpr& Expr, const FTable& T)
	{
		FBound Bound{};
		for (std::size_t I = 0; I < Expr.size(); ++I)
		{
			const auto& N = Expr[I];
			Bound[I] = {&N, N.Op == EOp::Field ? T.Columns[N.Ref].get() : nullptr,
			            N.Op == EOp::Literal && N.Type == EType::Text ? Intern(N.Text) : N.Value};
		}
		return Bound;
	}
	static std::size_t ExprCost(const FExpr& Expr)
	{
		std::size_t Cost = 0;
		for (const auto& N : Expr)
		{
			switch (N.Op)
			{
			case EOp::Pow: case EOp::Log: case EOp::Exp: Cost += 8; break;
			case EOp::Month: case EOp::Year: case EOp::DayOfMonth: Cost += 4; break;
			case EOp::Mod: Cost += 4; break;
			default: ++Cost; break;
			}
		}
		return Cost;
	}
	double Eval(const FBound& Bound, int Index, int Row, double Prev = Null) const
	{
		const auto& Compiled = Bound[Index];
		const auto& N = *Compiled.Node;
		switch (N.Op)
		{
		case EOp::Literal: return Compiled.Literal;
		case EOp::Field: return Compiled.Cells[Row];
		case EOp::Constant: return Constants[N.Ref];
		case EOp::Prev: return Prev;
		default: break;
		}
		const auto Arg = [&](int I) { return Eval(Bound, N.Args[I], Row, Prev); };
		const double A = Arg(0);
		switch (N.Op)
		{
		case EOp::IsNull: return Missing(A);
		case EOp::Coalesce: return Missing(A) ? Arg(1) : A;
		case EOp::If: return Missing(A) ? Null : Arg(A == 1 ? 1 : 2);
		case EOp::And:
		case EOp::Or:
		{
			const double Stop = N.Op == EOp::Or ? 1 : 0;
			if (A == Stop) return Stop;
			const double B = Arg(1);
			return B == Stop ? Stop : Missing(A) || Missing(B) ? Null : B;
		}
		default: break;
		}
		if (Missing(A)) return Null;
		switch (N.Op)
		{
		case EOp::Not: return A == 0;
		case EOp::Abs: return std::abs(A);
		case EOp::Floor: return std::floor(A);
		case EOp::Log: return A <= 0 ? Null : Number(std::log(A));
		case EOp::Exp: return Number(std::exp(A));
		case EOp::Day: return DayOf(A);
		case EOp::Hour:
		{
			const double Day = DayOf(A);
			return Missing(Day) ? Null : std::floor((A - Day * 86400) / 3600);
		}
		case EOp::Weekday: case EOp::Week: case EOp::Month: case EOp::Year: case EOp::DayOfMonth:
		{
			if (!CivilDay(A)) return Null;
			const int Day = static_cast<int>(A);
			if (N.Op == EOp::Weekday) return Weekday(Day);
			if (N.Op == EOp::Week) return Number(Day - Weekday(Day));
			const std::chrono::year_month_day Date{std::chrono::sys_days{std::chrono::days{Day}}};
			if (N.Op == EOp::Month) return static_cast<unsigned>(Date.month());
			if (N.Op == EOp::Year) return static_cast<int>(Date.year());
			return static_cast<unsigned>(Date.day());
		}
		default: break;
		}
		const double B = Arg(1);
		if (Missing(B)) return Null;
		switch (N.Op)
		{
		case EOp::Add: return Number(A + B);
		case EOp::Sub: return Number(A - B);
		case EOp::Mul: return Number(A * B);
		case EOp::Div: return B == 0 ? Null : Number(A / B);
		case EOp::Mod: return B <= 0 ? Null : Number(A - Number(std::floor(Number(A / B)) * B));
		case EOp::Pow: return (A == 0 && B <= 0) || (A < 0 && !Whole(B)) ? Null : Number(std::pow(A, B));
		case EOp::Min: return std::min(A, B);
		case EOp::Max: return std::max(A, B);
		case EOp::Eq: return A == B; // text is interned across the entire evaluation
		case EOp::Ne: return A != B;
		case EOp::Lt: return A < B;
		case EOp::Le: return A <= B;
		case EOp::Gt: return A > B;
		case EOp::Ge: return A >= B;
		default: return Null;
		}
	}
	FRequest Request(const FStream& S) const
	{
		return {S.Source, S.ScopeInput < 0 ? S.Days : static_cast<int>(Constants[S.ScopeInput + 4]),
		        Context.Today, Context.SelectedRide, S.Projection};
	}
	bool Preflight()
	{
		std::size_t AllSamples = 0, AllBytes = 0;
		for (std::size_t I = 0; I < Chart.Streams.size(); ++I)
		{
			const auto& S = Chart.Streams[I];
			if (!S.Reachable) continue;
			if (S.Parent >= 0) ++Remaining[S.Parent];
			for (const auto& Step : S.Steps) if (Step.Right >= 0) ++Remaining[Step.Right];
			if (S.Parent >= 0 || S.Source == ESource::One) continue;
			if (!Budget.Poll()) return false;
			auto& E = Estimates[I];
			if (const auto Why = Sources.Measure(Request(S), E); Why != EError::Ok) return Budget.Fail(Why);
			if (E.Rows > static_cast<std::size_t>(S.UsesSamples ? MaxSamples : MaxSummaryRows) ||
			    E.Bytes > 128 * MiB - AllBytes || (S.UsesSamples && E.Rows > MaxSamples - AllSamples))
				return Budget.Fail(EError::Limit);
			AllBytes += E.Bytes;
			if (S.UsesSamples) AllSamples += E.Rows;
			if (!Budget.Spend(E.Work) || !Budget.Spend(E.Bytes / 32 + E.Rows * (1 + S.Projection.size()))) return false;
		}
		for (const auto& V : Chart.Views) for (const auto& L : V.Layers)
		{
			Display[L.Stream] = true;
			if (Chart.Streams[L.Stream].UsesRides) HasRideLayers = true;
		}
		return true;
	}
	bool ReadSource(int I, FTable& T)
	{
		const auto& S = Chart.Streams[I];
		if (S.Source == ESource::One) { T.Rows = 1; return Budget.Spend(1); }
		const auto Count = static_cast<int>(Estimates[I].Rows);
		T.Rows = Count;
		for (const auto& F : S.Projection) if (!Column(T, F.Id)) return false;
		T.Rows = 0;
		std::array<double, 64> LastId;
		LastId.fill(Null);
		const auto Emit = [&](std::span<const FCell> Cells)
		{
			if (T.Rows >= Count || Cells.size() != S.Projection.size()) return Budget.Fail(EError::Source);
			if ((T.Rows & 255) == 0 && !Budget.Poll()) return false;
			for (std::size_t C = 0; C < Cells.size(); ++C)
			{
				const auto& F = S.Projection[C];
				const auto& Cell = Cells[C];
				double Value = Null;
				if (F.Type == EType::Number)
				{
					if (const auto* N = std::get_if<double>(&Cell)) Value = Number(*N);
				}
				else if (F.Type == EType::Bool)
				{
					if (const auto* B = std::get_if<bool>(&Cell)) Value = *B;
				}
				else if (const auto* Text = std::get_if<std::string_view>(&Cell))
				{
					if (!Missing(LastId[C]) && *Text == Strings[static_cast<int>(LastId[C])]) Value = LastId[C];
					else if (IsText(*Text, 256)) Value = LastId[C] = Intern(*Text);
				}
				T.Columns[F.Id][T.Rows] = Value;
			}
			++T.Rows;
			return Budget.Error == EError::Ok;
		};
		const auto Why = Sources.Read(Request(S), Emit, [&]() { return !Budget.Poll(); });
		return Why == EError::Ok ? Budget.Poll() : Budget.Fail(Why);
	}

	// Stable bottom-up merge sort on row indexes. Inputs in order require only a linear pass.
	// Window partitions sort by key with input order as the stable tie break.
	template<class Less>
	bool Sort(std::span<int> Order, Less Before, std::size_t CompareCost)
	{
		if (Order.size() < 2) return true;
		if (!Budget.Spend(Order.size() * (1 + CompareCost))) return false;
		bool Sorted = true;
		for (std::size_t I = 1; I < Order.size(); ++I)
		{
			if ((I & 255) == 0 && !Budget.Poll()) return false;
			if (Before(Order[I], Order[I - 1])) { Sorted = false; break; }
		}
		if (Sorted) return true;
		auto Scratch = Array<int>(Order.size());
		if (!Scratch) return false;
		std::span<int> In = Order, Out(Scratch.get(), Order.size());
		for (std::size_t Width = 1; Width < Order.size(); Width *= 2)
		{
			if (!Budget.Spend(Order.size() * (1 + CompareCost))) return false;
			for (std::size_t Start = 0; Start < Order.size(); Start += 2 * Width)
			{
				std::size_t L = Start, R = std::min(Start + Width, Order.size());
				const auto Middle = R, End = std::min(Start + 2 * Width, Order.size());
				for (std::size_t I = Start; I < End; ++I)
				{
					if ((I & 255) == 0 && !Budget.Poll()) return false;
					Out[I] = L == Middle || (R < End && Before(In[R], In[L])) ? In[R++] : In[L++];
				}
			}
			std::swap(In, Out);
		}
		if (In.data() != Order.data())
		{
			if (!Budget.Spend(Order.size())) return false;
			std::copy(In.begin(), In.end(), Order.begin());
		}
		return true;
	}
	std::shared_ptr<int[]> Index(int N)
	{
		if (!Budget.Spend(N)) return {};
		auto Order = Array<int>(N);
		if (Order) for (int I = 0; I < N; ++I) Order[I] = I;
		return Order;
	}
	int CompareKeys(const FTable& T, int A, int B, const std::vector<int>& Keys) const
	{
		for (int Id : Keys)
			if (const int C = Compare(T.Get(Id, A), T.Get(Id, B), Chart.Types[Id]); C != 0) return C;
		return 0;
	}
	bool Gather(FTable& Table, std::span<const int> Order)
	{
		FTable Next(Chart.Types.size());
		Next.Rows = static_cast<int>(Order.size());
		if (!Budget.Spend(Order.size() * Table.Live.size())) return false;
		for (int Id : Table.Live)
		{
			auto* Out = Column(Next, Id);
			if (!Out) return false;
			const auto* Old = Table.Columns[Id].get();
			for (int I = 0; I < Next.Rows; ++I)
			{
				if ((I & 1023) == 0 && !Budget.Poll()) return false;
				Out[I] = Old[Order[I]];
			}
		}
		Table = std::move(Next);
		return true;
	}
	bool Select(FTable& T, const FStep& S)
	{
		if (S.Op == EStep::Filter)
		{
			const auto Expr = Bind(S.Expr, T);
			if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (1 + ExprCost(S.Expr)))) return false;
			auto Indexes = Array<int>(T.Rows);
			if (!Indexes) return false;
			int Count = 0;
			for (int I = 0; I < T.Rows; ++I)
			{
				if ((I & 127) == 0 && !Budget.Poll()) return false;
				if (Eval(Expr, static_cast<int>(S.Expr.size()) - 1, I) == 1) Indexes[Count++] = I;
			}
			return Count == T.Rows || Gather(T, {Indexes.get(), static_cast<std::size_t>(Count)});
		}
		auto Indexes = Index(T.Rows);
		if (!Indexes) return false;
		const auto Before = [&](int A, int B)
		{
			for (auto [Id, Desc] : S.Pairs)
			{
				const double X = T.Get(Id, A), Y = T.Get(Id, B);
				const int C = Compare(X, Y, Chart.Types[Id]);
				if (C) return Desc && !Missing(X) && !Missing(Y) ? C > 0 : C < 0;
			}
			return false;
		};
		std::span<int> Order(Indexes.get(), T.Rows);
		return Sort(Order, Before, S.Pairs.size()) && Gather(T, Order);
	}
	bool Group(FTable& T, const FStep& S)
	{
		auto Order = Index(T.Rows);
		if (!Order) return false;
		if (!S.Keys.empty() && !Sort({Order.get(), static_cast<std::size_t>(T.Rows)},
		    [&](int A, int B) { return CompareKeys(T, A, B, S.Keys) < 0; }, S.Keys.size())) return false;
		if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (2 + 2 * S.Keys.size() + 3 * S.Aggs.size()))) return false;
		const auto Starts = [&](int At)
		{
			return At == 0 || CompareKeys(T, Order[At-1], Order[At], S.Keys) != 0;
		};
		FTable Next(Chart.Types.size());
		for (int I = 0; I < T.Rows; ++I)
		{
			if ((I & 255) == 0 && !Budget.Poll()) return false;
			if (Starts(I)) ++Next.Rows;
		}
		for (int Id : S.Keys) if (!Column(Next, Id)) return false;
		for (const auto& A : S.Aggs) if (!Column(Next, A.Output)) return false;
		for (int Start = 0, R = 0; Start < T.Rows; ++R)
		{
			if (!Budget.Poll()) return false;
			int End = Start + 1;
			for (; End < T.Rows && !Starts(End); ++End)
				if ((End & 255) == 0 && !Budget.Poll()) return false;
			for (int Id : S.Keys) Next.Columns[Id][R] = T.Get(Id, Order[Start]);
			for (const auto& A : S.Aggs)
			{
				int Count = 0;
				double Sum = 0, Max = Null;
				std::shared_ptr<double[]> Values;
				if (A.Op == EAggregate::Percentile)
				{
					Values = Array<double>(End - Start);
					if (!Values) return false;
				}
				for (int P = Start; P < End; ++P)
				{
					if ((P & 255) == 0 && !Budget.Poll()) return false;
					const double Cell = A.Input < 0 ? 1 : T.Get(A.Input, Order[P]);
					if (Missing(Cell)) continue;
					if (A.Op == EAggregate::Sum || A.Op == EAggregate::Mean) Sum = Number(Sum + Cell);
					else if (A.Op == EAggregate::Max && (Missing(Max) || Cell > Max)) Max = Cell;
					else if (Values) Values[Count] = Cell;
					++Count;
				}
				double Value = Null;
				if (A.Op == EAggregate::Count) Value = Count;
				else if (Count)
				{
					if (A.Op == EAggregate::Sum) Value = Sum;
					else if (A.Op == EAggregate::Mean) Value = Number(Sum / Count);
					else if (A.Op == EAggregate::Max) Value = Max;
					else
					{
						auto Ranked = Index(Count);
						if (!Ranked || !Sort({Ranked.get(), static_cast<std::size_t>(Count)},
						    [&](int X, int Y) { return Values[X] < Values[Y]; }, 1)) return false;
						const double Rank = (Count - 1) * A.Percent / 100;
						const int L = static_cast<int>(Rank), H = std::min(L + 1, Count - 1);
						const double X = Values[Ranked[L]], Y = Values[Ranked[H]];
						Value = Number(Number(X * (1 - (Rank - L))) + Number(Y * (Rank - L)));
					}
				}
				Next.Columns[A.Output][R] = Value;
			}
			Start = End;
		}
		T = std::move(Next);
		return true;
	}
	bool Join(FTable& T, const FStep& S)
	{
		const auto& Right = Tables[S.Right];
		auto Order = Array<int>(Right.Rows);
		if (!Order || !Budget.Spend(static_cast<std::size_t>(Right.Rows) * (1 + 2 * S.Pairs.size()))) return false;
		std::size_t Size = 0;
		for (int R = 0; R < Right.Rows; ++R)
		{
			if ((R & 255) == 0 && !Budget.Poll()) return false;
			if (std::none_of(S.Pairs.begin(), S.Pairs.end(), [&](auto P) { return Missing(Right.Get(P.second, R)); }))
				Order[Size++] = R;
		}
		const auto Cmp = [&](const FTable& Left, int L, int R, bool OnRight)
		{
			for (auto [A, B] : S.Pairs)
				if (const int C = Compare(Left.Get(OnRight ? B : A, L), Right.Get(B, R), Chart.Types[B]); C)
					return C;
			return 0;
		};
		if (!Sort({Order.get(), Size}, [&](int A, int B) { return Cmp(Right, A, B, true) < 0; }, S.Pairs.size()))
			return false;
		for (std::size_t I = 1; I < Size; ++I)
		{
			if ((I & 255) == 0 && !Budget.Poll()) return false;
			if (Cmp(Right, Order[I-1], Order[I], true) == 0) return Budget.Fail(EError::Repeated);
		}
		if (!Budget.Spend(static_cast<std::size_t>(T.Rows) *
		    (1 + S.Copies.size() + (1 + std::bit_width(Size)) * (1 + S.Pairs.size())))) return false;
		for (auto [In, Out] : S.Copies) if (!Column(T, Out)) return false;
		for (int I = 0; I < T.Rows; ++I)
		{
			if ((I & 127) == 0 && !Budget.Poll()) return false;
			std::size_t Lo = 0, Hi = Size;
			while (Lo < Hi)
			{
				const auto Mid = Lo + (Hi - Lo) / 2;
				if (Cmp(T, I, Order[Mid], false) > 0) Lo = Mid + 1;
				else Hi = Mid;
			}
			const bool Found = Lo < Size && Cmp(T, I, Order[Lo], false) == 0;
			for (auto [In, Out] : S.Copies) T.Columns[Out][I] = Found ? Right.Get(In, Order[Lo]) : Null;
		}
		return true;
	}
	bool Fit(FTable& T, const FStep& S)
	{
		if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * 14)) return false;
		int Count = 0;
		double XSum = 0, YSum = 0;
		for (int I = 0; I < T.Rows; ++I)
		{
			if ((I & 255) == 0 && !Budget.Poll()) return false;
			const double X = T.Get(S.Field, I), Y = T.Get(S.Field2, I);
			if (!Missing(X) && !Missing(Y)) { ++Count; XSum = Number(XSum + X); YSum = Number(YSum + Y); }
		}
		double Slope = Null, Intercept = Null;
		if (Count >= 2 && !Missing(XSum) && !Missing(YSum))
		{
			const double MX = XSum / Count, MY = YSum / Count;
			double XX = 0, XY = 0;
			for (int I = 0; I < T.Rows; ++I)
			{
				if ((I & 255) == 0 && !Budget.Poll()) return false;
				const double X = T.Get(S.Field, I), Y = T.Get(S.Field2, I);
				if (Missing(X) || Missing(Y)) continue;
				const double DX = Number(X - MX), DY = Number(Y - MY);
				XX = Number(XX + Number(DX * DX));
				XY = Number(XY + Number(DX * DY));
			}
			if (XX > 0)
			{
				Slope = Number(XY / XX);
				Intercept = Number(MY - Number(Slope * MX));
			}
		}
		T = FTable(Chart.Types.size());
		T.Rows = !Missing(Intercept);
		auto* X = Column(T, S.Out);
		auto* Y = Column(T, S.Out2);
		if (!X || !Y) return false;
		if (T.Rows) { X[0] = Slope; Y[0] = Intercept; }
		return true;
	}
	bool Window(FTable& T, const FStep& S)
	{
		std::shared_ptr<int[]> Order;
		if (!S.Keys.empty())
		{
			Order = Index(T.Rows);
			if (!Order || !Sort({Order.get(), static_cast<std::size_t>(T.Rows)},
			    [&](int A, int B) { return CompareKeys(T, A, B, S.Keys) < 0; }, S.Keys.size())) return false;
		}
		const int Base = static_cast<int>(std::bit_ceil(static_cast<unsigned>(S.N)));
		const auto Cost = S.Op == EStep::Mean ? 4 * (1 + std::bit_width(static_cast<unsigned>(Base))) : 4 + ExprCost(S.Expr);
		if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (Cost + S.Keys.size()))) return false;
		auto* Out = Column(T, S.Out);
		if (!Out) return false;
		const auto Expr = Bind(S.Expr, T);
		const int Root = static_cast<int>(S.Expr.size()) - 1;
		const double Alpha = S.Op == EStep::Ewma ? 1 - std::exp(-1 / S.Param) : 0;
		struct FSum { double Sum; int Count; };
		std::shared_ptr<FSum[]> Tree;
		if (S.Op == EStep::Mean)
		{
			Tree = Array<FSum>(2 * Base);
			if (!Tree) return false;
		}
		const auto At = [&](int I) { return Order ? Order[I] : I; };
		for (int Begin = 0; Begin < T.Rows;)
		{
			int End = T.Rows;
			if (Order)
			{
				End = Begin + 1;
				for (; End < T.Rows && CompareKeys(T, At(Begin), At(End), S.Keys) == 0; ++End)
					if ((End & 255) == 0 && !Budget.Poll()) return false;
			}
			if (Tree && End - Begin >= S.N)
			{
				if (!Budget.Spend(2 * Base)) return false;
				std::fill_n(Tree.get(), 2 * Base, FSum{0, 0});
			}
			double State = S.Op == EStep::Scan ? S.Param : 0;
			for (int P = Begin; P < End; ++P)
			{
				if ((P & 127) == 0 && !Budget.Poll()) return false;
				const int Row = At(P), Offset = P - Begin;
				const double Value = T.Get(S.Field, Row);
				double Result = Null;
				switch (S.Op)
				{
				case EStep::Total:
					if (!Missing(Value)) Result = State = Number(State + Value);
					break;
				case EStep::Ewma:
					if (!Missing(Value))
					{
						Result = Number(State + Number(Number(Value - State) * Alpha));
						if (!Missing(Result)) State = Result;
					}
					break;
				case EStep::Lag: case EStep::Diff:
					if (Offset >= S.N)
					{
						const double Back = T.Get(S.Field, At(P - S.N));
						Result = S.Op == EStep::Lag ? Back : Number(Value - Back);
					}
					break;
				case EStep::Mean:
				{
					if (End - Begin < S.N) break;
					int Node = Base + Offset % S.N;
					Tree[Node] = Missing(Value) ? FSum{0, 0} : FSum{Value, 1};
					while ((Node /= 2) > 0)
						Tree[Node] = {Number(Tree[2*Node].Sum + Tree[2*Node+1].Sum),
						              Tree[2*Node].Count + Tree[2*Node+1].Count};
					if (Tree[1].Count == S.N) Result = Number(Tree[1].Sum / S.N);
					break;
				}
				case EStep::Scan:
					Result = Eval(Expr, Root, Row, State);
					if (!Missing(Result)) State = Result;
					break;
				default: break;
				}
				Out[Row] = Result;
			}
			Begin = End;
		}
		return true;
	}
	bool Apply(FTable& T, const FStep& S)
	{
		switch (S.Op)
		{
		case EStep::Filter: case EStep::Sort: return Select(T, S);
		case EStep::Group: return Group(T, S);
		case EStep::Join: return Join(T, S);
		case EStep::Fit: return Fit(T, S);
		case EStep::Bin:
		{
			if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (4 + std::bit_width(S.Edges.size())))) return false;
			auto* Low = Column(T, S.Out);
			auto* High = Column(T, S.Out2);
			if (!Low || !High) return false;
			for (int I = 0; I < T.Rows; ++I)
			{
				if ((I & 255) == 0 && !Budget.Poll()) return false;
				const double X = T.Get(S.Field, I);
				if (X >= S.Edges.front() && X < S.Edges.back())
				{
					const auto Edge = std::upper_bound(S.Edges.begin(), S.Edges.end(), X);
					Low[I] = Edge[-1]; High[I] = *Edge;
				}
				else Low[I] = High[I] = Null;
			}
			return true;
		}
		case EStep::Formula:
		{
			if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (1 + ExprCost(S.Expr)))) return false;
			const auto Expr = Bind(S.Expr, T);
			auto* Out = Column(T, S.Out);
			if (!Out) return false;
			for (int I = 0; I < T.Rows; ++I)
			{
				if ((I & 127) == 0 && !Budget.Poll()) return false;
				Out[I] = Eval(Expr, static_cast<int>(S.Expr.size()) - 1, I);
			}
			return true;
		}
		default: return Window(T, S);
		}
	}

	bool CheckView(const FView& View, std::size_t& Marks)
	{
		std::array<double, 8> Facets{};
		std::size_t FacetCount = 0;
		const auto Remember = [](auto& Keys, std::size_t& Count, double V)
		{
			const auto End = Keys.begin() + Count;
			if (std::find(Keys.begin(), End, V) != End) return true;
			if (Count == Keys.size()) return false;
			Keys[Count++] = V;
			return true;
		};
		const auto Position = [](const FAxis& Axis, double V)
		{
			return !Missing(V) && (Axis.Scale != EScale::Log || V > 0) &&
			       (Axis.Scale != EScale::Time || CivilDay(V));
		};
		for (const auto& L : View.Layers)
		{
			const auto& T = Tables[L.Stream];
			const bool Path = L.Mark == EMark::Line || L.Mark == EMark::Area;
			const bool Unique = Path || L.Stack;
			std::shared_ptr<int[]> Keys;
			int KeyCount = 0, Vertices = 0;
			if (Unique)
			{
				Keys = Array<int>(std::min(T.Rows, Path ? 100000 : 8192));
				if (!Keys) return false;
			}
			if (!Budget.Spend(static_cast<std::size_t>(T.Rows) * (6 + 8 + 16))) return false;
			std::array<double, 16> Series{};
			std::size_t SeriesCount = 0;
			const auto ValidCategory = [&](int Id, double V)
			{
				return Id < 0 || (!Missing(V) && (Chart.Types[Id] != EType::Number || Whole(V)));
			};
			for (int I = 0; I < T.Rows; ++I)
			{
				if ((I & 127) == 0 && !Budget.Poll()) return false;
				const double Facet = T.Get(L.Facet, I), Key = T.Get(L.Series, I);
				if (!ValidCategory(L.Facet, Facet) || !ValidCategory(L.Series, Key)) continue;
				if ((L.Facet >= 0 && !Remember(Facets, FacetCount, Facet)) ||
				    (L.Series >= 0 && !Remember(Series, SeriesCount, Key))) return Budget.Fail(EError::Limit);
				const double X = T.Get(L.X, I), Y = T.Get(L.Y, I), X2 = T.Get(L.X2, I), Y2 = T.Get(L.Y2, I);
				const bool GoodX = L.X < 0 || (Position(View.X, X) &&
				    (View.X.Scale != EScale::Category || ValidCategory(L.X, X)));
				const bool GoodY = L.Y < 0 || (Position(View.Y, Y) &&
				    (View.Y.Scale != EScale::Category || ValidCategory(L.Y, Y)));
				const bool Good = GoodX && GoodY && (!View.Polar || Y >= 0) &&
				    (L.X2 < 0 || (Position(View.X, X2) && X2 > X)) &&
				    (L.Y2 < 0 || (Position(View.Y, Y2) && (L.Mark == EMark::Area || Y2 > Y))) &&
				    (L.Text < 0 || !Missing(T.Get(L.Text, I)));
				if (Path ? GoodX : (L.Stack && Good))
				{
					if (KeyCount == (Path ? 100000 : 8192)) return Budget.Fail(EError::Limit);
					Keys[KeyCount++] = I;
				}
				if (Good)
				{
					if (Path ? ++Vertices > 100000 : ++Marks > 8192) return Budget.Fail(EError::Limit);
					if (!HasRideLayers || Chart.Streams[L.Stream].UsesRides) HasData = true;
				}
			}
			if (Unique)
			{
				const auto CompareRows = [&](int A, int B)
				{
					for (int Id : {L.Facet, L.Series, L.X})
					{
						if (Id < 0) continue;
						if (const int C = Compare(T.Get(Id, A), T.Get(Id, B), Chart.Types[Id]); C) return C;
					}
					return 0;
				};
				if (!Sort({Keys.get(), static_cast<std::size_t>(KeyCount)},
				    [&](int A, int B) { return CompareRows(A, B) < 0; }, 3) ||
				    !Budget.Spend(3 * static_cast<std::size_t>(KeyCount))) return false;
				for (int I = 1; I < KeyCount; ++I)
				{
					if ((I & 255) == 0 && !Budget.Poll()) return false;
					if (!CompareRows(Keys[I-1], Keys[I])) return Budget.Fail(EError::Repeated);
				}
			}
		}
		return true;
	}
	void Release(int I)
	{
		if (--Remaining[I] == 0 && !Display[I]) Tables[I] = FTable();
	}

	bool Run()
	{
		for (const auto& Readout : Chart.Readouts) Display[Readout.Stream] = true;
		if (!CivilDay(Context.Today)) return Budget.Fail(EError::Source);
		Constants = {Number(Context.Ftp), Number(Context.Weight), Number(Context.MaxBpm),
		             static_cast<double>(Context.Today), 0, 0, 0, 0};
		for (std::size_t I = 0; I < Chart.Inputs.size(); ++I) Constants[I + 4] = Chart.Inputs[I].Default;
		for (const auto& [Name, Value] : Context.Inputs)
		{
			const auto It = std::find_if(Chart.Inputs.begin(), Chart.Inputs.end(), [&](const auto& C) { return C.Id == Name; });
			if (It == Chart.Inputs.end() || Missing(Number(Value)) || Value < It->Min || Value > It->Max ||
			    (It->DayScope && !Whole(Value))) return Budget.Fail(EError::Invalid);
			Constants[4 + (It - Chart.Inputs.begin())] = Value;
		}
		if (!Budget.Allocate(MiB) || !Preflight()) return false;
		for (int I = 0; I < static_cast<int>(Chart.Streams.size()); ++I)
		{
			const auto& S = Chart.Streams[I];
			if (!S.Reachable) continue;
			auto& T = Tables[I];
			if (S.Parent >= 0)
			{
				T = Tables[S.Parent];
				Release(S.Parent);
			}
			else
			{
				T = FTable(Chart.Types.size());
				if (!ReadSource(I, T)) return false;
			}
			for (const auto& Step : S.Steps)
			{
				if (!Apply(T, Step)) return false;
				if (Step.Right >= 0) Release(Step.Right);
			}
		}
		std::size_t Marks = 0;
		for (const auto& V : Chart.Views) if (!CheckView(V, Marks)) return false;
		return Budget.Poll();
	}

public:
	FEvaluator(const FChart& C, const FContext& X, const ISources& S, const FOptions& Opt)
	    : Chart(C), Context(X), Sources(S), Ledger(std::make_shared<FBudget>(FBudget{Opt, {}, EError::Ok})),
	      Budget(*Ledger), Tables(C.Streams.size()) {}

	FResult Evaluate()
	{
		FResult Result;
		const bool Ok = Run();
		Result.Usage = Budget.Usage;
		Result.Error = Ok ? EError::Ok : Budget.Error;
		if (!Ok) return Result;
		Result.HasData = HasData;
		Result.Strings = std::move(Strings);
		for (std::size_t I = 0; I < Tables.size(); ++I)
		{
			Result.Schemas.push_back(Display[I] ? Chart.Streams[I].Schema : FSchema{});
			Result.RowCounts.push_back(Display[I] ? Tables[I].Rows : 0);
			auto& Columns = Result.Tables.emplace_back();
			if (Display[I])
			{
				Columns.resize(Chart.Types.size());
				for (const auto& F : Result.Schemas.back()) Columns[F.Id] = std::move(Tables[I].Columns[F.Id]);
			}
		}
		Budget.Options.Cancelled = {};
		Budget.Frozen = true;
		return Result;
	}
};
} // namespace Detail

inline FResult Evaluate(const FChart& Chart, const FContext& Context, const ISources& Sources,
                        const FOptions& Options = {})
{
	return Detail::FEvaluator(Chart, Context, Sources, Options).Evaluate();
}
} // namespace Veloverse::Charts
