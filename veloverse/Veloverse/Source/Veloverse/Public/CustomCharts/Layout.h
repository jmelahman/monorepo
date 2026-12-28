// Engine-free card layout. Coordinates are local Slate units, independent of the menu scroll.
#pragma once

#include "CustomCharts/Units.h"

#include <numbers>

namespace Veloverse::Charts
{
struct FPoint { float X = 0, Y = 0; };
struct FRect
{
	float X = 0, Y = 0, W = 0, H = 0;
	bool Contains(FPoint P) const { return P.X >= X && P.X <= X + W && P.Y >= Y && P.Y <= Y + H; }
};
inline constexpr float MaxBarWidth = 104;
inline constexpr float ChartCardHeight = 370;
inline constexpr float ChartInputRow = 40;
inline constexpr float ChartCardGap = 26;
inline constexpr float ChartCardPitch = ChartCardHeight + ChartCardGap;
inline FRect ChartCardRect(int Index,float X,float Y,float W)
{
	const float Width=(W-ChartCardGap)/2;
	return {X+(Index%2)*(Width+ChartCardGap),Y+(Index/2)*ChartCardPitch,Width,ChartCardHeight};
}
inline float SnapPixel(float At,float Scale) { return std::round(At*Scale)/Scale; }

struct FTick { float At; std::string Label; };
inline constexpr float AxisGutter = 91;
inline constexpr float AxisEndGutter = 40;
inline constexpr float AxisTitleOffset = 40;
struct FLegend { std::string Text; std::string Role; int Variant; bool Ramp; bool Sized; bool Guide; };
inline int ZonePaletteIndex(const FLegend& L)
{
	if (L.Role == "zones") return std::clamp(L.Variant, 1, 7) - 1;
	if (L.Role.size() == 5 && L.Role.starts_with("zone") && L.Role.back() >= '1' && L.Role.back() <= '7')
		return L.Role.back() - '1';
	return -1;
}
struct FPanel
{
	FRect Plot;
	std::vector<FTick> X, Y;
	std::string Name, XLabel, YLabel;
	bool Polar = false;
	float TickGutter = AxisGutter;
};
struct FVertex
{
	FPoint Top, Base;
	int Row;
};
struct FGeometry
{
	EMark Mark;
	int Panel, View, Layer, Legend, Group;
	std::vector<FVertex> Path;
	FRect Rect;
	float Radius = 0, Angle = 0, Sweep = 0; // polar: clockwise from twelve
	float Shade = -1; // palette ramp fraction; -1 means plain role colour
	int Row = -1;
};
struct FHit
{
	int Shape, Vertex;
	FPoint At;
	float Angle = -1; // sorted by clock hour rather than screen x in polar panels
};
struct FLayout
{
	std::vector<FPanel> Panels;
	std::vector<FGeometry> Shapes;
	std::vector<FHit> Hits;
	std::vector<FLegend> Legend;
	bool Small = false;

	int Hit(FPoint Cursor) const
	{
		float Best = 12 * 12;
		int Found = -1;
		for (int I = 0; I < static_cast<int>(Hits.size()); ++I)
		{
			const auto& H = Hits[I];
			const auto& G = Shapes[H.Shape];
			if (!Panels[G.Panel].Plot.Contains(Cursor)) continue;
			float D = (H.At.X - Cursor.X) * (H.At.X - Cursor.X) + (H.At.Y - Cursor.Y) * (H.At.Y - Cursor.Y);
			if (G.Mark == EMark::Arc)
			{
				const float X = Cursor.X - G.Rect.X, Y = Cursor.Y - G.Rect.Y;
				const auto Pi2 = 2 * std::numbers::pi_v<float>;
				const float A = std::fmod(std::atan2(X, -Y) - G.Angle + 2 * Pi2, Pi2);
				if (X*X + Y*Y <= G.Radius*G.Radius && A <= G.Sweep) D = 0;
			}
			else if ((G.Mark == EMark::Cell || G.Mark == EMark::Bar || G.Mark == EMark::Band ||
			          G.Mark == EMark::Rule) && G.Rect.Contains(Cursor)) D = 0;
			if (D <= Best && (D < Best || Found < 0)) { Best = D; Found = I; }
		}
		return Found;
	}

	// Change x within a series, change series at near x, or change facet/view at near x.
	int Navigate(int From, int Horizontal, int Vertical, int Facet) const
	{
		if (Hits.empty()) return -1;
		if (From < 0 || static_cast<std::size_t>(From) >= Hits.size()) return 0;
		const auto& H = Hits[From];
		const auto& G = Shapes[H.Shape];
		double Best = 1e30;
		int Result = From;
		for (int I = 0; I < static_cast<int>(Hits.size()); ++I)
		{
			if (I == From) continue;
			const auto& Other = Hits[I];
			const auto& S = Shapes[Other.Shape];
			const int Panel = S.Panel - G.Panel, Group = S.Group - G.Group;
			const float X = Other.Angle >= 0 && H.Angle >= 0 ? Other.Angle - H.Angle : Other.At.X - H.At.X;
			double Distance;
			if (Facet)
			{
				if (Panel * Facet <= 0) continue;
				Distance = 100000 * std::abs(Panel) + std::abs(X);
			}
			else if (Vertical)
			{
				if (Panel || Group * Vertical <= 0) continue;
				Distance = 100000 * std::abs(Group) + std::abs(X);
			}
			else
			{
				if (Panel || Group || X * Horizontal <= 0) continue;
				Distance = std::abs(X);
			}
			if (Distance < Best) { Best = Distance; Result = I; }
		}
		return Result;
	}
};

namespace Detail
{
inline std::string CellLabel(const FChart& Chart, const FResult& R, int Col, double Value,
                             std::string_view Unit = "raw", EScale Scale = EScale::Linear, bool Imperial = false)
{
	if (Missing(Value)) return "—";
	if (Col >= 0 && Chart.Types[Col] == EType::Text) return std::string(R.Text(Value));
	if (Col >= 0 && Chart.Types[Col] == EType::Bool) return Value == 1 ? "Yes" : "No";
	return FormatUnit(Value, Unit, Scale, Imperial);
}

struct FDomain
{
	const FAxis& Axis;
	const FResult& Result;
	EType CategoryType = EType::Number;
	double Low = std::numeric_limits<double>::infinity(), High = -Low;
	std::vector<double> Categories;
	bool Polar = false;
	double Pad = 0;
	bool Good(double V) const
	{
		return !Missing(V) && (Axis.Scale != EScale::Log || V > 0) &&
		       (Axis.Scale != EScale::Time || CivilDay(V)) &&
		       (Axis.Unit != "ride-date" || CivilDay(std::floor(V / 86400.))) &&
		       (Axis.Scale != EScale::Category || CategoryType != EType::Number || Whole(V));
	}
	double Position(double V) const
	{
		if (Axis.Scale == EScale::Category)
		{
			const auto At = std::lower_bound(Categories.begin(), Categories.end(), V,
			    [&](double A, double B) { return Less(A, B); });
			return (static_cast<double>(At - Categories.begin()) + 0.5) / std::max<std::size_t>(Categories.size(), 1);
		}
		if (Axis.Scale == EScale::Log) return Pad + (1-2*Pad)*(std::log(V) - std::log(Low)) / (std::log(High) - std::log(Low));
		return Pad + (1-2*Pad)*(V - Low) / (High - Low);
	}
	bool Less(double A, double B) const
	{
		return CategoryType == EType::Text ? Result.Text(A) < Result.Text(B) : A < B;
	}
	void Add(double V)
	{
		if (!Good(V)) return;
		if (Axis.Scale == EScale::Category) Categories.push_back(V);
		else { Low = std::min(Low, V); High = std::max(High, V); }
	}
	void Finish()
	{
		if (Axis.Scale == EScale::Category)
		{
			std::sort(Categories.begin(), Categories.end(), [&](double A, double B) { return Less(A, B); });
			Categories.erase(std::unique(Categories.begin(), Categories.end()), Categories.end());
			return;
		}
		if (Axis.Fixed) { Low = Axis.Low; High = Axis.High; return; }
		if (Polar) Low = 0;
		if (!std::isfinite(Low)) Low = Axis.Scale == EScale::Log ? 1 : 0;
		if (!std::isfinite(High)) High = Axis.Scale == EScale::Log ? 10 : 1;
		if (Low < High) return;
		if (Axis.Scale == EScale::Log) { Low /= 10; High *= 10; }
		else
		{
			const double Spread = Axis.Scale == EScale::Time ? 1 : std::max(1., std::abs(Low) * .05);
			High += Spread;
			if (!Polar) Low -= Spread;
		}
	}
	std::vector<FTick> Ticks(int MaxTicks, bool Imperial) const
	{
		std::vector<FTick> Out;
		const auto AddTick = [&](double V)
		{
			const auto At = Position(V);
			if (At < Pad-1e-8 || At > 1-Pad+1e-8) return;
			std::string Label;
			if (Axis.Unit == "ride-date")
			{
				const auto Day=[](double Stamp){return std::floor(Stamp / 86400.);};
				Label = ChartDate(Day(V),false,ChartYear(Day(Categories.front())) != ChartYear(Day(Categories.back())));
			}
			else if (Axis.Scale == EScale::Category && CategoryType == EType::Text) Label = Result.Text(V);
			else if (Axis.Scale == EScale::Category && CategoryType == EType::Bool) Label = V == 1 ? "Yes" : "No";
			else if (Axis.Scale == EScale::Time && (Axis.Unit == "day" || Axis.Unit == "month"))
				Label=ChartDate(V,Axis.Unit=="month",ChartYear(std::ceil(Low)) != ChartYear(std::floor(High)));
			else Label = FormatUnit(V, Axis.Unit, Axis.Scale, Imperial);
			if (Label != "—") Out.push_back({static_cast<float>(At), std::move(Label)});
		};
		if (Axis.Scale == EScale::Category)
		{
			const auto Step = std::max<std::size_t>(1, (Categories.size() + MaxTicks - 1) / MaxTicks);
			for (std::size_t I = 0; I < Categories.size(); I += Step) AddTick(Categories[I]);
		}
		else if (Axis.Unit == "weekday")
		{
			for (int I = 0; I < 7; ++I)
				if (I >= Low && I + 1 <= High) Out.push_back({static_cast<float>(Position(I + 0.5)), FormatUnit(I, Axis.Unit)});
		}
		else if (Axis.Unit == "clock-hour" && Low == 0 && High == 24)
		{
			for (int I = 0; I < 24; I += MaxTicks < 5 ? 6 : 4) AddTick(I);
		}
		else if (Axis.Scale == EScale::Log && Axis.Unit == "s")
		{
			constexpr double Efforts[] = {1,5,60,300,1200,3600,7200,14400};
			for (auto At : Efforts) AddTick(At);
			if (Out.empty()) { AddTick(Low); AddTick(High); }
		}
		else if (Axis.Scale == EScale::Log)
		{
			const int First = static_cast<int>(std::ceil(std::log10(Low)));
			const int Last = static_cast<int>(std::floor(std::log10(High)));
			const int Step = std::max(1, (Last - First + MaxTicks - 1) / MaxTicks);
			for (int P = First; P <= Last; P += Step) AddTick(std::pow(10., P));
			if (Out.size() < 2) { Out.clear(); AddTick(Low); AddTick(High); }
		}
		else if (Axis.Scale == EScale::Time && Axis.Unit == "month" && CivilDay(std::ceil(Low)) && CivilDay(std::floor(High)))
		{
			const std::chrono::year_month_day Date{std::chrono::sys_days{std::chrono::days{static_cast<int>(std::ceil(Low))}}};
			auto Month = Date.year() / Date.month();
			const int Skip = std::max(1, static_cast<int>((High - Low) / (28 * MaxTicks)) + 1);
			for (int I = 0; I <= MaxTicks + 1; ++I, Month += std::chrono::months{Skip})
				AddTick(std::chrono::sys_days(Month / 1).time_since_epoch().count());
			if (Out.empty()) AddTick(std::ceil(Low));
		}
		else if (Axis.Scale == EScale::Time && High - Low >= 28)
		{
			// Unix day 4 is a Monday; keep week-labelled charts on actual week boundaries.
			const double Step = 7 * std::ceil((High - Low) / (7 * MaxTicks));
			const double Start = 4 + std::ceil((Low - 4) / Step) * Step;
			for (int I = 0; I <= MaxTicks; ++I) AddTick(Start + I * Step);
		}
		else
		{
			const double Raw = (High - Low) / std::max(1, MaxTicks - 1);
			const double Base = std::pow(10., std::floor(std::log10(Raw)));
			const double Ratio = Raw / Base;
			double Step = (Ratio <= 1 ? 1 : Ratio <= 2 ? 2 : Ratio <= 5 ? 5 : 10) * Base;
			double Finer = (Ratio <= 1 ? .5 : Ratio <= 2 ? 1 : Ratio <= 5 ? 2 : 5) * Base;
			if (Axis.Unit == "s" && Raw >= 60 && Raw <= 86400)
			{
				constexpr double Durations[] = {30,60,120,180,300,600,900,1800,3600,7200,10800,21600,43200,86400};
				const auto Next = std::lower_bound(std::begin(Durations),std::end(Durations),Raw);
				Step = *Next;
				Finer = *(Next-1);
			}
			if (!std::isfinite(Step) || Step <= 0) return Out;
			const auto AddSeries = [&](double Every)
			{
				if (Axis.Scale == EScale::Time) Every = std::max(1., std::ceil(Every));
				const double Start = std::ceil(Low / Every - 1e-8) * Every;
				for (int I = 0; I <= MaxTicks; ++I) AddTick(Start + I * Every);
			};
			if (Finer > 0 && (High - Low) / Finer <= MaxTicks) AddSeries(Finer);
			else AddSeries(Step);
		}
		// Converted/rounded unit labels can coincide. Never paint them more than once.
		Out.erase(std::unique(Out.begin(),Out.end(),[](const auto& A,const auto& B){ return A.Label == B.Label; }),Out.end());
		return Out;
	}
};
struct FDatum
{
	int Layer, Row, Facet, Legend, Group;
	double X, Y, X2, Y2, Color, Size;
};
inline float ClampPosition(double V) { return static_cast<float>(std::clamp(V, -8., 9.)); }

inline bool LayoutView(const FChart& C, const FResult& R, const FView& V, int Vi, FRect Area, bool Imperial,
                       FLayout& Out, const std::function<bool()>& Stop, double SharedLow, double SharedHigh)
{
	const int PanelStart = static_cast<int>(Out.Panels.size());
	const bool Faceted = std::any_of(V.Layers.begin(), V.Layers.end(), [](const FLayer& L) { return L.Facet >= 0; });
	int FacetField = -1;
	std::vector<double> Facets;
	FDomain X{V.X,R,EType::Number,{}, {}, {}, false}, Y{V.Y,R,EType::Number,{}, {}, {}, V.Polar};
	X.Low = Y.Low = std::numeric_limits<double>::infinity();
	X.High = Y.High = -X.Low;
	const auto Category = [&](FDomain& D, int Id)
	{
		if (Id >= 0 && C.Types[Id] != EType::Null) D.CategoryType = C.Types[Id];
	};
	for (const auto& L : V.Layers)
	{
		Category(X,L.X); Category(Y,L.Y);
		if (L.Facet >= 0) FacetField = L.Facet;
		for (int Row = 0; L.Facet >= 0 && Row < R.Rows(L.Stream); ++Row)
		{
			if ((Row & 1023) == 0 && Stop && Stop()) return false;
			const double F = R.Get(L.Stream,L.Facet,Row);
			if (!Missing(F) && (C.Types[L.Facet] != EType::Number || Whole(F)) &&
			    std::find(Facets.begin(), Facets.end(), F) == Facets.end() && Facets.size() < 8) Facets.push_back(F);
		}
	}
	if (Facets.empty()) Facets.push_back(Null);
	if (!Missing(Facets.front()))
		std::sort(Facets.begin(), Facets.end(), [&](double A, double B)
		{
			return C.Types[FacetField] == EType::Text ? R.Text(A) < R.Text(B) : A < B;
		});
	std::vector<FDatum> Rows;
	std::vector<std::array<double,4>> Ramps;
	for (int Li = 0; Li < static_cast<int>(V.Layers.size()); ++Li)
	{
		const auto& L = V.Layers[Li];
		const bool Path = L.Mark == EMark::Line || L.Mark == EMark::Area;
		const bool Guide = L.Mark == EMark::Rule || L.Mark == EMark::Band;
		std::map<double,std::pair<int,int>> LegendByKey;
		std::vector<double> Series;
		if (L.Series >= 0)
		{
			for (int Row = 0; Row < R.Rows(L.Stream); ++Row)
			{
				const double S = R.Get(L.Stream,L.Series,Row);
				if (!Missing(S) && (C.Types[L.Series] != EType::Number || Whole(S)) &&
				    std::find(Series.begin(), Series.end(), S) == Series.end() && Series.size() < 16) Series.push_back(S);
			}
			std::sort(Series.begin(), Series.end(), [&](double A, double B)
			{
				return C.Types[L.Series] == EType::Text ? R.Text(A) < R.Text(B) : A < B;
			});
		}
		else Series.push_back(0);
		const auto StyleAt = [&](double Value) {
			return std::find_if(L.SeriesStyle.begin(),L.SeriesStyle.end(),[&](const auto& S){ return S.first == R.Text(Value); });
		};
		if (!L.SeriesStyle.empty())
			std::stable_sort(Series.begin(),Series.end(),[&](double A,double B){return StyleAt(A) < StyleAt(B);});
		const auto MakeLegend = [&](double Key, int Ordinal)
		{
			const int Id = static_cast<int>(Out.Legend.size());
			std::string Text = L.Label;
			if (L.Series >= 0)
			{
				if (!Text.empty()) Text += " · ";
				Text += L.Role == "zones" ? "Zone " : "";
				Text += CellLabel(C,R,L.Series,Key);
			}
			if (Text.empty() && (L.Size >= 0 || L.Color >= 0))
				Text = L.Color >= 0 ? (L.Tips.empty() ? "Colour scale" : L.Tips.back().Label) : "Larger dots: more time";
			const int Variant = L.Role == "zones" && Key >= 1 && Key <= 7 ? static_cast<int>(Key) : Ordinal;
			if (V.Polar && L.Label.empty()) Text.clear();
			const auto Style = L.SeriesStyle.empty() ? L.SeriesStyle.end() : StyleAt(Key);
			Out.Legend.push_back({std::move(Text),Style == L.SeriesStyle.end() ? L.Role : Style->second,
			                      Style == L.SeriesStyle.end() ? Variant : 0,L.Color >= 0,L.Size >= 0,Guide});
			return std::pair{Id, Id};
		};
		for (int I = 0; I < static_cast<int>(Series.size()); ++I) LegendByKey.emplace(Series[I],MakeLegend(Series[I],I));
		const std::size_t Begin = Rows.size();
		double CL = std::numeric_limits<double>::infinity(), CH = -CL, SL = CL, SH = CH;
		for (int I = 0; I < R.Rows(L.Stream); ++I)
		{
			if ((I & 1023) == 0 && Stop && Stop()) return false;
			const double F = R.Get(L.Stream,L.Facet,I);
			const auto Facet = !Faceted ? Facets.begin() : std::find(Facets.begin(),Facets.end(),F);
			if (Facet == Facets.end()) continue;
			const auto SeriesKey = LegendByKey.find(L.Series >= 0 ? R.Get(L.Stream,L.Series,I) : 0);
			if ((L.Series >= 0 && Missing(R.Get(L.Stream,L.Series,I))) || SeriesKey == LegendByKey.end()) continue;
			const double VX = R.Get(L.Stream,L.X,I), VY = R.Get(L.Stream,L.Y,I);
			if (L.X >= 0 && !X.Good(VX)) continue;
			if (L.Y >= 0 && !Y.Good(VY) && !Path) continue;
			if ((V.Polar && VY < 0) || ((L.Style == "inset" || L.Style == "tick") && VY == 0)) continue;
			const double EX = R.Get(L.Stream,L.X2,I), EY = R.Get(L.Stream,L.Y2,I);
			if ((L.X2 >= 0 && (!X.Good(EX) || EX <= VX)) ||
			    (L.Y2 >= 0 && (!Y.Good(EY) || (L.Mark != EMark::Area && EY <= VY)))) continue;
			if (L.Text >= 0 && Missing(R.Get(L.Stream,L.Text,I))) continue;
			const double Colour = R.Get(L.Stream,L.Color,I), Size = R.Get(L.Stream,L.Size,I);
			if (!Missing(Colour)) { CL = std::min(CL,Colour); CH = std::max(CH,Colour); }
			if (!Missing(Size)) { SL = std::min(SL,Size); SH = std::max(SH,Size); }
			const auto [Legend, Group] = SeriesKey->second;
			Rows.push_back({Li,I,static_cast<int>(Facet - Facets.begin()),Legend,Group,VX,VY,EX,EY,Colour,Size});
		}
		Ramps.push_back({CL,CH,SL,SH});
		auto Start = Rows.begin() + static_cast<std::ptrdiff_t>(Begin);
		std::stable_sort(Start, Rows.end(), [&](const FDatum& A, const FDatum& B)
		{
			if (A.Facet != B.Facet) return A.Facet < B.Facet;
			if (A.Group != B.Group) return A.Group < B.Group;
			return !Missing(A.X) && (Missing(B.X) || (X.Axis.Scale == EScale::Category ? X.Less(A.X,B.X) : A.X < B.X));
		});
		std::map<std::pair<int,double>,std::pair<double,double>> Stacks;
		for (auto It = Start; It != Rows.end(); ++It)
		{
			auto& D = *It;
			if (L.Stack && Y.Good(D.Y))
			{
				auto& St = Stacks[{D.Facet,D.X}];
				auto& Base = D.Y >= 0 ? St.first : St.second;
				D.Y2 = Base;
				Base = Number(Base + D.Y);
				D.Y = Base;
			}
			else if ((L.Mark == EMark::Area || L.Mark == EMark::Bar) && L.Y2 < 0) D.Y2 = 0;
			if (!Guide)
			{
				X.Add(D.X); X.Add(D.X2);
				Y.Add(D.Y); Y.Add(D.Y2);
			}
		}
	}
	if (V.X.Scale == EScale::Time && SharedLow < SharedHigh) { X.Add(SharedLow); X.Add(SharedHigh); }
	X.Finish(); Y.Finish();
	const bool Cells=std::any_of(V.Layers.begin(),V.Layers.end(),[](const auto& L){return L.Mark==EMark::Cell;});
	if (!V.Polar)
	{
		if (!Cells && V.X.Scale != EScale::Category) X.Pad=.028;
	}
	else Y.High = std::ceil(Y.High / std::max(1.,std::pow(10.,std::floor(std::log10(Y.High)))*.5)) *
	                         std::max(1.,std::pow(10.,std::floor(std::log10(Y.High)))*.5);
	if (V.Polar && V.Y.Unit == "rides") Y.High = std::ceil(Y.High);
	std::vector<FTick> Bins;
	double LastDateBin = X.Low;
	for (const auto& D : Rows)
		if (V.X.Scale == EScale::Time && V.Layers[D.Layer].X2 >= 0) LastDateBin = std::max(LastDateBin,D.X);
	for (const auto& D : Rows)
	{
		const auto& L=V.Layers[D.Layer];
		if (L.X2<0 || (L.Mark!=EMark::Bar && L.Mark!=EMark::Cell)) continue;
		const bool Time=V.X.Scale==EScale::Time;
		const auto AddEdge=[&](double Vx,double At) {
			const auto Label=Time ? ChartDate(Vx,false,ChartYear(X.Low)!=ChartYear(LastDateBin)) :
			                      FormatUnit(Vx,V.X.Unit,V.X.Scale,Imperial);
			Bins.push_back({static_cast<float>(X.Position(At)),Label});
		};
		AddEdge(D.X,Time ? (D.X+D.X2)/2 : D.X);
		if (!Time) AddEdge(D.X2,D.X2);
	}
	std::sort(Bins.begin(),Bins.end(),[](const auto& A,const auto& B){ return A.At < B.At; });
	Bins.erase(std::unique(Bins.begin(),Bins.end(),[](const auto& A,const auto& B){return A.At==B.At;}),Bins.end());
	const int Columns = V.Polar || Area.W < 570 ? 1 : std::min<int>(2, Facets.size());
	const int Lines = (static_cast<int>(Facets.size()) + Columns - 1) / Columns;
	const float Width = Area.W / Columns, Height = Area.H / Lines;
	if (Width < 230 || Height < 96) { Out.Small = true; return true; }
	const float PlotHeight = Height - (V.Polar ? 63.f : 76.f);
	// In a short facet, 8% alone may not even clear the radius of a dot.
	if (!V.Polar && !Cells && V.Y.Scale != EScale::Category)
		Y.Pad = std::max(.080, 8.5 / PlotHeight);
	for (int I = 0; I < static_cast<int>(Facets.size()); ++I)
	{
		const float X0 = Area.X + (I % Columns) * Width, Y0 = Area.Y + (I / Columns) * Height;
		const auto Gutter=Width<420 ? 72.f : AxisGutter;
		FPanel P{{X0+Gutter,Y0+26.f,Width-Gutter-AxisEndGutter,PlotHeight},
		         Bins.empty() ? X.Ticks(Width < 500 ? 3 : 6, Imperial) : Bins,Y.Ticks(Height < 195 ? 3 : 5, Imperial),
		         Facets.size()>1 ? CellLabel(C,R,FacetField,Facets[I]) : "",V.X.Label,V.Y.Label,V.Polar};
		if (V.Polar)
		{
			const float Side = std::min(P.Plot.W,P.Plot.H) - 6;
			P.Plot.X += (P.Plot.W - Side) / 2; P.Plot.Y += (P.Plot.H - Side) / 2;
			P.Plot.W = P.Plot.H = Side;
			if (V.Y.Unit == "rides")
			{
				P.Y.clear();
				const double Step = std::max(1., std::ceil(Y.High / 5.));
				for (double At=Step; At<Y.High; At+=Step)
				{
					const float Pos=static_cast<float>(At/Y.High);
					const bool NearEnd=(1.f-Pos)*Side*.5f < 28.f;
					P.Y.push_back({Pos,NearEnd ? "" : FormatUnit(At,"raw")});
				}
				P.Y.push_back({1.f,FormatUnit(Y.High,"rides")});
			}
			else if (P.Y.empty() || P.Y.back().At < .995f)
			{
				if (!P.Y.empty() && P.Y.back().At > .90f) P.Y.pop_back();
				P.Y.push_back({1.f,FormatUnit(Y.High,V.Y.Unit,V.Y.Scale,Imperial)});
			}
		}
		if (!P.Polar)
		{
			if (P.Y.size() < 3 && Height >= 195) P.Y=Y.Ticks(7,Imperial);
			P.TickGutter = Width < 460 ? 91.f : 105.f;
			if (C.Views.size() == 1)
				for (const auto& T : P.Y)
					P.TickGutter = std::max(P.TickGutter, 12.f + 8.6f*static_cast<float>(T.Label.size()));
			P.TickGutter = std::min(P.TickGutter, Width*.32f);
			P.Plot.X += P.TickGutter-Gutter;
			P.Plot.W -= P.TickGutter-Gutter;
			if (!Bins.empty())
			{
				const float Min=60.f/P.Plot.W;
				float Last=-1.f;
				P.X.erase(std::remove_if(P.X.begin(),P.X.end(),[&](const auto& T) {
					if (T.At-Last<Min) return true;
					Last=T.At; return false;
				}),P.X.end());
			}
			for (auto& T : P.X) T.At = P.Plot.X + T.At * P.Plot.W;
			for (auto& T : P.Y)
				T.At = P.Plot.Y + (Y.Axis.Unit == "weekday" ? T.At : 1 - T.At) * P.Plot.H;
		}
		Out.Panels.push_back(std::move(P));
	}
	const auto Fraction = [](double N, double Low, double High)
	{
		return Missing(N) ? -1.f : High <= Low ? .5f : static_cast<float>(std::clamp((N-Low)/(High-Low),0.,1.));
	};
	for (std::size_t I = 0; I < Rows.size();)
	{
		if ((I & 255) == 0 && Stop && Stop()) return false;
		const auto& D = Rows[I];
		const auto& L = V.Layers[D.Layer];
		const FRect P = Out.Panels[PanelStart + D.Facet].Plot;
		const auto PX = [&](double A) { return P.X + ClampPosition(X.Position(A))*P.W; };
		const auto PY = [&](double A) {
			const float At = ClampPosition(Y.Position(A));
			return P.Y + (Y.Axis.Unit == "weekday" ? At : 1-At)*P.H;
		};
		FGeometry G{};
		G.Mark = L.Mark; G.Panel = PanelStart + D.Facet; G.View = Vi; G.Layer = D.Layer;
		G.Group = D.Group; G.Legend = D.Legend; G.Row = D.Row;
		const auto Push = [&](FGeometry Item)
		{
			const int Si = static_cast<int>(Out.Shapes.size());
			if (Item.Mark == EMark::Line || Item.Mark == EMark::Area)
			{
				for (int J = 0; J < static_cast<int>(Item.Path.size()); ++J)
					if (P.Contains(Item.Path[J].Top)) Out.Hits.push_back({Si,J,Item.Path[J].Top});
			}
			else
			{
				const auto& Rect = Item.Rect;
				if (Item.Mark != EMark::Arc &&
				    (Rect.X + Rect.W < P.X || Rect.X > P.X + P.W ||
				     Rect.Y + Rect.H < P.Y || Rect.Y > P.Y + P.H)) return;
				const FPoint H = Item.Mark == EMark::Arc ?
				    FPoint{Item.Rect.X + std::sin(Item.Angle+Item.Sweep/2)*Item.Radius*.6f,
				           Item.Rect.Y - std::cos(Item.Angle+Item.Sweep/2)*Item.Radius*.6f} :
				    FPoint{std::clamp(Item.Rect.X+Item.Rect.W*.5f,P.X,P.X+P.W),
				           std::clamp(Item.Rect.Y+Item.Rect.H*.5f,P.Y,P.Y+P.H)};
				Out.Hits.push_back({Si,-1,H,V.Polar ? static_cast<float>(X.Position(D.X)) : -1.f});
			}
			Out.Shapes.push_back(std::move(Item));
		};
		if (L.Mark == EMark::Line || L.Mark == EMark::Area)
		{
			std::vector<FVertex> Bucket;
			int Pixel = std::numeric_limits<int>::min();
			const auto Flush = [&]()
			{
				if (Bucket.empty()) return;
				const auto [Min, Max] = std::minmax_element(Bucket.begin(),Bucket.end(),
				    [](const auto& A, const auto& B){ return A.Top.Y < B.Top.Y; });
				std::array<std::size_t,4> Keep{0,static_cast<std::size_t>(Min-Bucket.begin()),
				                             static_cast<std::size_t>(Max-Bucket.begin()),Bucket.size()-1};
				std::sort(Keep.begin(),Keep.end());
				const auto End = std::unique(Keep.begin(),Keep.end());
				for (auto It=Keep.begin(); It!=End; ++It) G.Path.push_back(Bucket[*It]);
				Bucket.clear();
			};
			for (; I < Rows.size() && Rows[I].Layer == D.Layer && Rows[I].Facet == D.Facet && Rows[I].Group == D.Group; ++I)
			{
				if ((I & 255) == 0 && Stop && Stop()) return false;
				const auto& A = Rows[I];
				if (!Y.Good(A.Y) || (L.Mark == EMark::Area && !Y.Good(A.Y2)))
				{
					Flush();
					if (!G.Path.empty()) { Push(G); G.Path.clear(); }
					continue;
				}
				const float Xp = PX(A.X);
				const auto Column = static_cast<int>(std::floor(Xp));
				if (Column != Pixel) { Flush(); Pixel = Column; }
				Bucket.push_back({{Xp,PY(A.Y)},{Xp,L.Mark == EMark::Area ? PY(A.Y2) : P.Y+P.H},A.Row});
			}
			Flush();
			if (!G.Path.empty()) Push(std::move(G));
			continue;
		}
		++I;
		const float Xp = L.X < 0 ? P.X : PX(D.X), Yp = L.Y < 0 ? P.Y : PY(D.Y);
		const auto& Scale = Ramps[D.Layer];
		G.Shade = Fraction(D.Color,Scale[0],Scale[1]);
		if (L.Color >= 0 && G.Shade < 0) G.Shade = 0;
		if (V.Polar)
		{
			const float Rad = std::clamp(static_cast<float>(Y.Position(D.Y)),0.f,1.f) * P.W*.5f;
			const float Angle = static_cast<float>(X.Position(D.X))*2*std::numbers::pi_v<float>;
			const FPoint Center{P.X+P.W/2,P.Y+P.H/2};
			if (L.Mark == EMark::Arc)
			{
				G.Rect = {Center.X,Center.Y,0,0}; G.Radius = Rad; G.Angle = Angle;
				G.Sweep = std::clamp(static_cast<float>(X.Position(D.X2)-X.Position(D.X)),0.f,1.f)*2*std::numbers::pi_v<float>;
			}
			else G.Rect = {Center.X+Rad*std::sin(Angle)-4,Center.Y-Rad*std::cos(Angle)-4,8,8};
		}
		else if (L.Mark == EMark::Bar || L.Mark == EMark::Cell || L.Mark == EMark::Band || L.Mark == EMark::Rule)
		{
			float Lx = Xp, Rx = L.X2 >= 0 ? PX(D.X2) : L.X < 0 ? P.X+P.W : Xp+1;
			if (L.Mark == EMark::Bar && L.X2 < 0)
			{
				float W = X.Axis.Scale == EScale::Category ? P.W / std::max<std::size_t>(1,X.Categories.size()) * .75f :
				          std::numeric_limits<float>::infinity();
				if (X.Axis.Scale != EScale::Category)
				{
					const auto Near = [&](std::size_t At)
					{
						const auto& N = Rows[At];
						if (N.Layer == D.Layer && N.Facet == D.Facet && N.Group == D.Group)
							W = std::min(W,.8f*std::abs(PX(N.X)-Xp));
					};
					if (I >= 2) Near(I-2);
					if (I < Rows.size()) Near(I);
				}
				W = std::isfinite(W) ? std::max(W,1.f) : 24.f; Lx -= W/2; Rx = Xp+W/2;
			}
			const float Other = L.Mark == EMark::Bar || L.Y2 >= 0 ? PY(D.Y2) : L.Y < 0 ? P.Y+P.H : Yp+1;
			if (L.Mark == EMark::Cell)
				{
				const float Gap=Y.Axis.Unit=="weekday" ? 1.f : 0.f;
				G.Rect = {Lx+Gap,std::min(Yp,Other)+Gap,std::max(Rx-Lx-2*Gap,1.f),std::max(std::abs(Yp-Other)-2*Gap,1.f)};
			}
			else if (L.Mark == EMark::Bar)
			{
				const float Center=(Lx+Rx)/2;
				const float Span=std::min(L.X2 >= 0 && V.X.Scale != EScale::Time ? P.W : MaxBarWidth,std::max(1.f,Rx-Lx-3));
				const float BarWidth=Span*(L.Style=="inset" ? .54f : L.Style=="tick" ? .87f : 1.f);
				G.Rect = {Center-BarWidth/2,L.Style=="tick" ? Yp-1.5f : std::min(Yp,Other),
				          BarWidth,L.Style=="tick" ? 3.f : std::abs(Yp-Other)};
			}
			else G.Rect = {Lx,std::min(Yp,Other),std::max(Rx-Lx,1.f),std::max(std::abs(Yp-Other),1.f)};
		}
		else
		{
			const float Diameter = L.Size < 0 ? 12 : 8 + 8 * std::max(0.f,Fraction(D.Size,Scale[2],Scale[3]));
			if (L.Mark == EMark::Point && P.Contains({Xp,Yp}))
				G.Rect = {std::clamp(Xp,P.X+Diameter/2,P.X+P.W-Diameter/2)-Diameter/2,
				          std::clamp(Yp,P.Y+Diameter/2,P.Y+P.H-Diameter/2)-Diameter/2,Diameter,Diameter};
			else G.Rect = {Xp-Diameter/2,Yp-Diameter/2,Diameter,Diameter};
		}
		Push(std::move(G));
	}
	return true;
}
} // namespace Detail

inline FLayout Layout(const FChart& C, const FResult& R, FRect Area, bool Imperial = false,
                      const std::function<bool()>& Cancelled = {})
{
	FLayout Out;
	if (R.Error != EError::Ok || !R.HasData) return Out;
	if (Area.W < 230 || Area.H < 96) { Out.Small = true; return Out; }
	double SharedLow=std::numeric_limits<double>::infinity(), SharedHigh=-SharedLow;
	if (C.Views.size()>1 && std::all_of(C.Views.begin(),C.Views.end(),[](const auto& V){return V.X.Scale==EScale::Time && !V.X.Fixed;}))
		for (const auto& V : C.Views) for (const auto& L : V.Layers)
			if (L.Mark!=EMark::Rule && L.Mark!=EMark::Band)
				for (int I=0; I<R.Rows(L.Stream); ++I)
				{
					if ((I&1023)==0 && Cancelled && Cancelled()) return {};
					for (int F : {L.X,L.X2})
						if (const double X=R.Get(L.Stream,F,I); Detail::CivilDay(X))
							{ SharedLow=std::min(SharedLow,X); SharedHigh=std::max(SharedHigh,X); }
				}
	const float Gap=C.Views.size()>1 ? 9.f : 0.f;
	const float Height = (Area.H-Gap) / std::max<std::size_t>(1,C.Views.size());
	for (int I = 0; I < static_cast<int>(C.Views.size()); ++I)
		if (!Detail::LayoutView(C,R,C.Views[I],I,{Area.X,Area.Y+I*(Height+Gap),Area.W,Height},Imperial,Out,Cancelled,SharedLow,SharedHigh))
			return {};
	return Out;
}

inline std::vector<std::string> Tooltip(const FChart& C, const FResult& R, const FLayout& Layout,
                                        int Hit, bool Imperial = false)
{
	if (Hit < 0 || static_cast<std::size_t>(Hit) >= Layout.Hits.size()) return {};
	const auto& H = Layout.Hits[Hit];
	const auto& G = Layout.Shapes[H.Shape];
	const auto& V = C.Views[G.View];
	const auto& L = V.Layers[G.Layer];
	const int Row = H.Vertex < 0 ? G.Row : G.Path[H.Vertex].Row;
	std::vector<std::string> Out;
	const auto& Legend = Layout.Legend[G.Legend].Text;
	if (!Legend.empty() && (L.Series>=0 || !L.Label.empty())) Out.push_back(Legend);
	const auto Add = [&](int Id, std::string_view Label, std::string_view Unit, EScale Scale,
	                     std::array<int,2> Range = {-1,-1})
	{
		if (Id < 0) return;
		if (Range[0]>=0 && !Missing(R.Get(L.Stream,Range[0],Row)) && !Missing(R.Get(L.Stream,Range[1],Row)))
		{
			auto A=FormatUnit(R.Get(L.Stream,Range[0],Row),Unit,Scale,Imperial);
			const auto B=FormatUnit(R.Get(L.Stream,Range[1],Row),Unit,Scale,Imperial);
			const auto At=A.rfind(' ');
			if (At!=std::string::npos && B.ends_with(A.substr(At))) A.resize(At);
			Out.push_back(std::string(Label)+": "+A+"–"+B);
		}
		else Out.push_back(std::string(Label) + ": " + Detail::CellLabel(C,R,Id,R.Get(L.Stream,Id,Row),Unit,Scale,Imperial));
	};
	auto XRange=L.XRange;
	if (XRange[0]<0 && L.X2>=0 && V.X.Scale!=EScale::Time) XRange={L.X,L.X2};
	Add(L.X,V.X.Label,V.X.Unit,V.X.Scale,XRange);
	Add(L.Y,V.Y.Label,V.Y.Unit,V.Y.Scale,L.YRange);
	for (const auto& T : L.Tips) Add(T.Field,T.Label,T.Unit,EScale::Linear);
	return Out;
}
} // namespace Veloverse::Charts
