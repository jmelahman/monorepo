// Stats card host: all file work, evaluation and geometry construction run on one worker.
#include "RideMenuStyle.h"

#include "Async/Async.h"
#include "HAL/IConsoleManager.h"
#include "Misc/Paths.h"
#include "RidePawn.h"
#include "TrainingPlan.h"
#if WITH_ACCESSIBILITY
#include "Widgets/Accessibility/SlateAccessibleMessageHandler.h"
#endif

#include "CustomCharts/Layout.h"
#include "CustomCharts/RideIndex.h"

#include <atomic>

namespace
{
namespace Ch = Veloverse::Charts;
using namespace VeloverseMenu;
struct FBuiltIn { const char* File; const char* Title; };
constexpr FBuiltIn BuiltIns[] = {
    {"fitness", "Fitness, fatigue and form"}, {"calendar", "Ride calendar"},
    {"power-comparison", "Best power across two periods"}, {"cadence", "Power vs cadence"},
    {"zones", "Power zones by week"}, {"hour", "When you ride"},
    {"heart-drift", "Heart-rate drift within a ride"}, {"histogram", "Ride average power"},
    {"ramp", "Ride load and weekly fitness ramp"}, {"intervals", "Interval targets and actual power"},
    {"repeat-interval", "Same step across matching workouts"}, {"intensity", "Easy, moderate and hard by week"},
    {"monthly-efficiency", "Monthly efficiency"}, {"monthly-drift", "Monthly power and heart-rate drift"},
    {"durability", "Power after 1,000 and 2,000 kJ"}, {"critical-power", "Critical power and work reserve"},
    {"work-reserve", "Estimated work reserve through a ride"}, {"plan-sessions", "Planned and completed sessions"},
    {"plan-load", "Planned and recorded load by plan week"},
};
TAutoConsoleVariable<int32> ChartsEnabled(TEXT("ride.StatsCharts"), 1, TEXT("Show the file-based Stats cards."));
FString ToText(const std::string& S) { return UTF8_TO_TCHAR(S.c_str()); }
std::string ToUtf8(const FString& S) { return TCHAR_TO_UTF8(*S); }

void AnnounceChart(const FString& Text)
{
#if WITH_ACCESSIBILITY
	if (FSlateApplication::IsInitialized())
	{
		const auto Handler = FSlateApplication::Get().GetAccessibleMessageHandler();
		if (Handler->IsActive()) Handler->MakeAccessibleAnnouncement(Text);
	}
#else
	(void)Text;
#endif
}
using FInputs = decltype(Ch::FContext::Inputs);

struct FCard
{
	Ch::FChart Chart;
	Ch::FResult Data;
	Ch::FLayout Plot;
	std::string Problem;
	bool Skipped = false;
};
struct FQuery
{
	std::vector<int> Visible;
	std::vector<std::string> Local;
	std::map<int, FInputs> Inputs;
	std::string Selected, Plan, Enrollment;
	double Ftp = 175, Weight = 80, MaxBpm = 190;
	uint64 Done = 0;
	int Today = 0;
	int Width = 0;
	bool Imperial = false;
	bool operator==(const FQuery&) const = default;
};
struct FBatch
{
	std::map<int, std::shared_ptr<const FCard>> Cards;
	std::vector<std::string> Local;
	std::vector<std::string> Rides;
};

std::size_t ResultBytes(const FCard& Card)
{
	std::size_t Bytes = Ch::MaxBytes + Card.Data.Usage.Bytes;
	for (const auto& Shape : Card.Plot.Shapes) Bytes += Shape.Path.capacity() * sizeof(Ch::FVertex);
	return Bytes + Card.Plot.Shapes.capacity() * sizeof(Ch::FGeometry) +
	       Card.Plot.Hits.capacity() * sizeof(Ch::FHit) + Card.Plot.Panels.capacity() * (sizeof(Ch::FPanel) + 4096);
}

struct FWorker
{
	Ch::Detail::fs::path Shipped, User;
	Ch::FRideIndex Index;
	struct FEntry
	{
		std::string Path, Text;
		FQuery Key;
		std::uint64_t Revision;
		std::shared_ptr<const FCard> Card;
		std::size_t Bytes;
	};
	std::vector<FEntry> Cache; // least recently used first
	std::size_t Cached = 0;
	FWorker(const FString& InShipped, const FString& InUser, const FString& Rides, const FString& IndexPath)
	    : Shipped(Ch::Detail::Path(ToUtf8(InShipped))), User(Ch::Detail::Path(ToUtf8(InUser))),
	      Index(Ch::Detail::Path(ToUtf8(Rides)), Ch::Detail::Path(ToUtf8(IndexPath))) {}

	FBatch Read(const FQuery& Q, const std::function<bool()>& Stop)
	{
		FBatch Out;
		std::error_code Ec;
		for (Ch::Detail::fs::directory_iterator It(User, Ec); !Ec && It != Ch::Detail::fs::directory_iterator();
		     It.increment(Ec))
		{
			if (Stop()) return {};
			const auto Name = Ch::Detail::Utf8(It->path().filename());
			if (Name.size() <= 80 && Name.ends_with(".chart.json") &&
			    Ch::Detail::IsId(std::string_view(Name).substr(0, Name.size() - 11)))
			{
				Out.Local.push_back(Name);
				if (Out.Local.size() >= 128) break;
			}
		}
		std::sort(Out.Local.begin(), Out.Local.end());
		const auto Refreshed = Index.Refresh(Stop);
		if (Stop()) return {};
		const auto Rides = Index.Summaries();
		for (auto It = Rides.rbegin(); It != Rides.rend(); ++It) Out.Rides.push_back(It->Id);
		const auto Selected = std::find(Out.Rides.begin(), Out.Rides.end(), Q.Selected);
		const std::string Selection = Selected != Out.Rides.end() ? *Selected :
		                              Out.Rides.empty() ? std::string{} : Out.Rides.front();
		auto Plans = Veloverse::BuiltInPlans();
		const auto* Plan = Veloverse::FindPlan(Plans, Q.Plan);
		std::vector<Ch::FIndexedPlanSession> Sessions;
		if (Plan)
		{
			const auto Workouts = Veloverse::BuiltInWorkouts();
			for (const auto& S : Plan->Sessions)
			{
				const auto Workout = std::find_if(Workouts.begin(), Workouts.end(), [&](const auto& W) {
					return W.Name == S.Workout;
				});
				Sessions.push_back({S.Workout, S.Note, S.Week,
				                    Sessions.size() < 64 && ((Q.Done >> Sessions.size()) & 1) != 0,
				                    Workout == Workouts.end() ? Ch::Null : Workout->Tss()});
			}
		}
		Ch::FRideSources Source;
		Source.Rides = Rides;
		Source.Plan = Q.Plan;
		Source.Enrollment = Q.Enrollment;
		Source.Sessions = Sessions;
		Source.Samples = [this](const auto& Ride, auto Fields, const auto& Emit, const auto& Cancel) {
			return Index.Samples(Ride, Fields, Emit, Cancel);
		};
		for (int Id : Q.Visible)
		{
			if (Stop()) return {};
			const bool BuiltIn = Id < static_cast<int>(std::size(BuiltIns));
			const int LocalId = Id - static_cast<int>(std::size(BuiltIns));
			if (!BuiltIn && (LocalId >= static_cast<int>(Q.Local.size()) || Q.Local != Out.Local)) continue;
			const std::string Name = BuiltIn ? std::string(BuiltIns[Id].File) + ".chart.json" : Q.Local[LocalId];
			const auto File = (BuiltIn ? Shipped : User) / Ch::Detail::Path(Name);
			const std::string Path = Ch::Detail::Utf8(File);
			const auto Status = Ch::Detail::fs::symlink_status(File, Ec);
			const auto Size = Ch::Detail::fs::is_regular_file(Status) ? Ch::Detail::fs::file_size(File, Ec) : 0;
			std::string Text;
			std::string Problem;
			if (!Ch::Detail::fs::is_regular_file(Status) || Ec ||
			    (Size <= Ch::MaxBytes && !Ch::Detail::ReadBytes(File, Size, Text, Stop)))
				Problem = "Chart file could not be read.";
			else if (Size > Ch::MaxBytes) Problem = Ch::Message(Ch::EError::Limit);
			if (Stop()) return {};
			FQuery Key = Q;
			Key.Visible.clear();
			Key.Local.clear();
			Key.Inputs.clear();
			Key.Selected = Selection;
			if (const auto At = Q.Inputs.find(Id); At != Q.Inputs.end()) Key.Inputs.emplace(Id, At->second);
			std::shared_ptr<const FCard> ReusableData;
			if (Problem.empty() && Refreshed == Ch::EError::Ok)
			{
				for (auto Hit = Cache.begin(); Hit != Cache.end(); ++Hit)
				{
					if (Hit->Path != Path || Hit->Text != Text || Hit->Revision != Index.Revision() ||
					    Hit->Card->Skipped != Index.Skipped()) continue;
					auto DataKey = Key;
					DataKey.Width = Hit->Key.Width;
					DataKey.Imperial = Hit->Key.Imperial;
					if (Hit->Key != DataKey) continue;
					ReusableData = Hit->Card;
					if (Hit->Key == Key)
					{
						Out.Cards.emplace(Id, Hit->Card);
						std::rotate(Hit, Hit + 1, Cache.end());
						break;
					}
				}
				if (Out.Cards.contains(Id)) continue;
			}
			auto Card = std::make_shared<FCard>();
			Card->Problem = std::move(Problem);
			Card->Skipped = Index.Skipped();
			if (ReusableData)
			{
				Card->Chart = ReusableData->Chart;
				Card->Data = ReusableData->Data;
				Card->Problem = ReusableData->Problem;
			}
			else if (Card->Problem.empty() && Ch::Parse(Text, Card->Chart, &Card->Problem) == Ch::EError::Ok)
			{
				if (Refreshed != Ch::EError::Ok) Card->Problem = Ch::Message(Refreshed);
				else
				{
					Ch::FContext Context{Q.Ftp, Q.Weight, Q.MaxBpm, Q.Today, Selection, {}};
					if (!Key.Inputs.empty()) Context.Inputs = Key.Inputs.begin()->second;
					Ch::FOptions Options;
					Options.Cancelled = Stop;
					Card->Data = Ch::Evaluate(Card->Chart, Context, Source, Options);
					Card->Problem = Ch::Message(Card->Data.Error);
				}
			}
			if (Card->Problem.empty())
				Card->Plot = Ch::Layout(Card->Chart, Card->Data, {16, 0, static_cast<float>(Q.Width - 32), 558},
				                       Q.Imperial, Stop);
			if (Stop()) return {};
			Out.Cards.emplace(Id, Card);
			const auto Bytes = ResultBytes(*Card) + Text.capacity();
			if (!Text.empty() && Refreshed == Ch::EError::Ok && Bytes <= 32 * Ch::MiB)
			{
				while (!Cache.empty() && Cached + Bytes > 32 * Ch::MiB)
				{
					Cached -= Cache.front().Bytes;
					Cache.erase(Cache.begin());
				}
				Cached += Bytes;
				Cache.push_back({Path, std::move(Text), std::move(Key), Index.Revision(), Card, Bytes});
			}
		}
		return Out;
	}
};

FLinearColor ChartColour(const Ch::FLegend& L, const FLinearColor& Accent)
{
	const FLinearColor Roles[] = {Accent, Ink, Muted, Sky, Heart, Fatigue, Ok};
	const std::string_view Names[] = {"accent", "ink", "muted", "sky", "heart", "fatigue", "ok"};
	if (L.Role == "zones") return Hex(ZoneHex[FMath::Clamp(L.Variant, 1, 7) - 1]);
	const auto At = std::find(std::begin(Names), std::end(Names), L.Role) - std::begin(Names);
	return Roles[(At + FMath::Max(0, L.Variant)) % std::size(Roles)];
}
} // namespace

struct FCustomChartMenu
{
	std::shared_ptr<FWorker> Worker;
	std::shared_ptr<std::atomic_bool> Cancel;
	TFuture<FBatch> Work;
	FQuery Pending, Current;
	FBatch Shown;
	std::map<int, FInputs> Inputs;
	std::string Ride;
	int Inspect = -1, FocusedMark = -1;
	FVector2f LastMouse{-1, -1};
	float LastScroll = -1;
	std::map<int, int> Hover;
	double LastRead = -10.;
	bool Visible = false;
	bool First = true;
	double Opened = 0, DemandAt = 0;
	~FCustomChartMenu() { if (Cancel) Cancel->store(true); }

	void Pause()
	{
		if (Cancel) Cancel->store(true);
		Visible = false;
		Inspect = -1;
		Shown.Cards.clear();
		Current.Visible.clear();
	}

	void Request(FQuery Next, double Now)
	{
		Visible = true;
		if (Work.IsValid() && Work.IsReady())
		{
			auto Done = Work.Get();
			Work = {};
			if (!Cancel->load() && Pending == Next)
			{
				Shown = std::move(Done);
				Current = Pending;
				Hover.clear();
				LastMouse = {-1,-1};
			}
		}
		if (Work.IsValid())
		{
			if (Pending != Next) Cancel->store(true);
			return;
		}
		if (Next == Current && Now - LastRead < 2.) return;
		LastRead = Now;
		// Retain unaffected visible cards while adjacent cards are being loaded.
		for (auto It = Shown.Cards.begin(); It != Shown.Cards.end();)
			if (std::find(Next.Visible.begin(), Next.Visible.end(), It->first) == Next.Visible.end())
				It = Shown.Cards.erase(It);
			else ++It;
		Pending = Next;
		Cancel = std::make_shared<std::atomic_bool>(false);
		Work = Async(EAsyncExecution::ThreadPool, [Worker = Worker, Cancel = Cancel, Next = std::move(Next)] {
			return Worker->Read(Next, [&] { return Cancel->load(); });
		});
	}
};

namespace
{
// Fill contiguous marks at one layer with Slate's mesh batcher. Positions are
// transformed by the card's paint geometry, just as they are for ordinary boxes.
struct FChartMesh
{
	const FPainter& P;
	FSlateRenderTransform Transform;
	TArray<FSlateVertex> V;
	TArray<SlateIndex> Ix;
	explicit FChartMesh(const FPainter& In)
	    : P(In), Transform(P.At(0,0,1,1).GetAccumulatedRenderTransform()) {}
	void Flush()
	{
		if (Ix.IsEmpty()) return;
		const auto* Brush = FCoreStyle::Get().GetBrush("WhiteBrush");
		const auto Handle = FSlateApplication::Get().GetRenderer()->GetResourceHandle(*Brush);
		FSlateDrawElement::MakeCustomVerts(P.Out, ++P.Layer, Handle, V, Ix, nullptr, 0, 0);
		V.Reset();
		Ix.Reset();
	}
	SlateIndex Add(float X, float Y, FColor C)
	{
		return static_cast<SlateIndex>(V.Add(FSlateVertex::Make<ESlateVertexRounding::Disabled>(
		    Transform, FVector2f(X*P.S, Y*P.S), FVector2f(.5f,.5f), C)));
	}
	void Triangle(SlateIndex A, SlateIndex B, SlateIndex C)
	{
		Ix.Add(A); Ix.Add(B); Ix.Add(C);
	}
	void Quad(float X0, float Y0, float X1, float Y1, float X2, float Y2, float X3, float Y3, FColor C)
	{
		if (V.Num() >= 32000) Flush();
		const auto A = Add(X0,Y0,C), B = Add(X1,Y1,C), D = Add(X2,Y2,C), E = Add(X3,Y3,C);
		Triangle(A,B,D); Triangle(A,D,E);
	}
	void Fan(float X, float Y, float Radius, float Angle, float Sweep, int Count, FColor C)
	{
		if (V.Num() >= 32000) Flush();
		const auto Center = Add(X,Y,C);
		auto Prev = Add(X+FMath::Sin(Angle)*Radius,Y-FMath::Cos(Angle)*Radius,C);
		for (int I = 1; I <= Count; ++I)
		{
			const float A = Angle + Sweep*I/Count;
			const auto Next = Add(X+FMath::Sin(A)*Radius,Y-FMath::Cos(A)*Radius,C);
			Triangle(Center,Prev,Next);
			Prev = Next;
		}
	}
};

void ChartPlot(const FPainter& P, const FCard& Card, float X, float Y, const FLinearColor& Accent)
{
	const auto& L = Card.Plot;
	const auto Font = P.Font("Medium", 16.f);
	for (int I = 0; I < static_cast<int>(L.Panels.size()); ++I)
	{
		const auto& Panel = L.Panels[I];
		const auto& R = Panel.Plot;
		const float Left = X + R.X, Top = Y + R.Y;
		if (!Panel.Name.empty())
			P.Text(Left, Top - 24, P.Fit(ToText(Panel.Name) + TEXT("  ·  ") + ToText(Panel.YLabel),
			                            Font, R.W), Font, Ink);
		if (!Panel.Polar)
		{
			for (const auto& T : Panel.Y)
			{
				P.Rect(Left, Y + T.At, R.W, 1.f, InkA(.14f));
				P.Text(Left - 8, Y + T.At + 5, P.Fit(ToText(T.Label), Font, Ch::AxisGutter - 10), Font, Soft, EAlign::Right);
			}
			float End = Left - 35;
			for (const auto& T : Panel.X)
			{
				const auto Label = ToText(T.Label);
				const float W = P.Width(Label, Font);
				if (X + T.At - W/2 < End || X + T.At + W/2 > Left + R.W + Ch::AxisEndGutter - 8) continue;
				End = X + T.At + W/2 + 7;
				P.Text(X + T.At, Top + R.H + 19, Label, Font, Soft, EAlign::Centre);
			}
			P.Text(Left + R.W/2, Top + R.H + 40, P.Fit(ToText(Panel.XLabel), Font, R.W), Font, Muted, EAlign::Centre);
			if (Panel.Name.empty())
				P.Text(Left, Top - 22, P.Fit(ToText(Panel.YLabel), Font, R.W), Font, Muted);
		}
		else
		{
			const float Cx = Left + R.W/2, Cy = Top + R.H/2, Rad = R.W/2;
			for (const auto& Tick : Panel.Y)
			{
				if (Tick.At <= .05f) continue;
				TArray<FVector2f> Ring;
				for (int J = 0; J <= 36; ++J)
				{
					const float A = J * 2 * PI / 36;
					Ring.Emplace(Cx + FMath::Cos(A)*Rad*Tick.At, Cy + FMath::Sin(A)*Rad*Tick.At);
				}
				P.Lines(MoveTemp(Ring),InkA(.15f),1.f);
				P.Text(Cx+.707f*Rad*Tick.At+6, Cy-.707f*Rad*Tick.At, ToText(Tick.Label), Font, Soft);
			}
			P.Text(Cx, Cy-Rad-7, TEXT("00:00"), Font, Soft, EAlign::Centre);
			P.Text(Cx+Rad+8, Cy+5, TEXT("06:00"), Font, Soft);
			P.Text(Cx, Cy+Rad+20, TEXT("12:00"), Font, Soft, EAlign::Centre);
			P.Text(Cx-Rad-8, Cy+5, TEXT("18:00"), Font, Soft, EAlign::Right);
		}
		P.Out.PushClip(FSlateClippingZone(P.G.ToPaintGeometry(FVector2f(R.W*P.S,R.H*P.S),
		                                    FSlateLayoutTransform(FVector2f(Left*P.S,Top*P.S)))));
		FChartMesh Mesh(P);
		for (const auto& G : L.Shapes)
		{
			if (G.Panel != I) continue;
			const auto& Layer = Card.Chart.Views[G.View].Layers[G.Layer];
			const auto& Legend = L.Legend[G.Legend];
			auto C = ChartColour(Legend, Accent);
			if (G.Shade >= 0) C = FMath::Lerp(Hex(0x283230), C, G.Shade);
			const float Lx = X + G.Rect.X, Ly = Y + G.Rect.Y, W = G.Rect.W, H = G.Rect.H;
			switch (G.Mark)
			{
			case Ch::EMark::Area:
			case Ch::EMark::Line:
			{
				TArray<FVector2f> Line;
				Line.Reserve(static_cast<int32>(G.Path.size()));
				for (const auto& V : G.Path) Line.Emplace(X + V.Top.X, Y + V.Top.Y);
				if (G.Mark == Ch::EMark::Area)
				{
					// Fill one pixel-wide strip per thinned x; never scan the whole path for each row.
					for (std::size_t J = 1; J < G.Path.size(); ++J)
					{
						const auto& A = G.Path[J-1]; const auto& B = G.Path[J];
						if (B.Top.X - A.Top.X < .5f) continue;
						Mesh.Quad(X+A.Top.X,Y+A.Top.Y,X+B.Top.X,Y+B.Top.Y,X+B.Base.X,Y+B.Base.Y,
						          X+A.Base.X,Y+A.Base.Y, WithAlpha(C,.27f).ToFColor(true));
					}
				}
				if (Line.Num() == 1) Mesh.Fan(Line[0].X, Line[0].Y, 3, 0, 2*PI, 8, C.ToFColor(true));
				else { Mesh.Flush(); P.Lines(MoveTemp(Line), C, 2.f); }
				break;
			}
			case Ch::EMark::Bar: case Ch::EMark::Cell: case Ch::EMark::Rule: case Ch::EMark::Band:
				Mesh.Quad(Lx,Ly,Lx+W,Ly,Lx+W,Ly+H,Lx,Ly+H,
				          (G.Mark == Ch::EMark::Band ? WithAlpha(C,.12f) : C).ToFColor(true));
				break;
			case Ch::EMark::Point:
				Mesh.Fan(Lx+W/2,Ly+H/2,W/2,0,2*PI,8,WithAlpha(C,.80f).ToFColor(true));
				break;
			case Ch::EMark::Text:
			{
				Mesh.Flush();
				const auto Label = Ch::Detail::CellLabel(Card.Chart, Card.Data, Layer.Text,
				    Card.Data.Get(Layer.Stream, Layer.Text, G.Row), "raw", Ch::EScale::Linear, false);
				P.Text(Lx, Ly-13, P.Fit(ToText(Label), Font, FMath::Min(192.f, R.W)), Font, C, EAlign::Centre);
				break;
			}
			case Ch::EMark::Arc:
			{
				const int N = FMath::Clamp(FMath::CeilToInt(G.Sweep * 12.f), 2, 24);
				Mesh.Fan(Lx,Ly,G.Radius,G.Angle,G.Sweep,N,C.ToFColor(true));
				break;
			}
			}
		}
		Mesh.Flush();
		P.Out.PopClip();
	}
}
} // namespace

float URideMenu::PaintCustomCharts(FPaintContext& C, float X, float W, float Start, float Scroll,
                                  float Top, float Bottom) const
{
	if (!ChartsEnabled.GetValueOnGameThread())
	{
		if (CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
		return Start;
	}
	constexpr float CardH = 750, Gap = 16, Header = 62;
	ChartsTop = Start + 52 - Top - 100;
	const float StartY = Start + 52 - Scroll;
	const float Pitch = CardH + Gap;
	const int Count = static_cast<int>(std::size(BuiltIns)) + (CustomCharts ? CustomCharts->Shown.Local.size() : 0);
	std::vector<int> Visible;
	const int First = FMath::Max(0, FMath::FloorToInt((Top - StartY) / Pitch));
	for (int I = First; I < Count && StartY + I*Pitch < Bottom; ++I)
		if (StartY + I*Pitch + CardH > Top) Visible.push_back(I);
	const auto& P = C.P;
	if (StartY - 62 >= Top && StartY - 37 < Bottom)
		P.Text(X, StartY - 37, TEXT("More ways to see your rides"), P.Font("Bold", 24.f), Ink);
	if (Visible.empty())
	{
		if (CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
		return Start + 52 + Count*Pitch;
	}
	if (!CustomCharts)
	{
		CustomCharts = MakeShared<FCustomChartMenu>();
		const auto Folder = FRideProfile::Folder();
		CustomCharts->Worker = std::make_shared<FWorker>(FPaths::ConvertRelativePathToFull(FPaths::ProjectContentDir()/TEXT("Charts")),
		                                                 Folder/TEXT("Charts"), FRideRecorder::RidesFolder(),
		                                                 Folder/TEXT("chart-index.v1"));
	}
	auto& State = *CustomCharts;
	if (!State.Visible) State.DemandAt = C.Time;
	FQuery Query;
	Query.Visible = Visible;
	Query.Inputs = State.Inputs;
	Query.Local = State.Shown.Local;
	Query.Selected = State.Ride;
	Query.Width = FMath::FloorToInt(W);
	const auto Now = FDateTime::Now();
	Query.Today = static_cast<int>((Now.GetDate() - FDateTime(1970, 1, 1)).GetDays());
	if (const auto* Pawn = C.Pawn)
	{
		const auto& Pr = Pawn->Profile;
		Query.Ftp = Pawn->Ftp;
		Query.Weight = Pr.WeightKg;
		Query.MaxBpm = Pr.MaxHeartRate;
		Query.Imperial = Pr.bImperial;
		Query.Plan = ToUtf8(Pr.ActivePlanId);
		Query.Enrollment = ToUtf8(Pr.ActivePlanEnrollment);
		Query.Done = Pr.ActivePlanMask;
	}
	State.Request(Query, C.Time);
	const bool Moved = Mouse != State.LastMouse || State.LastScroll != Scroll;
	State.LastMouse = Mouse;
	State.LastScroll = Scroll;
	const auto Font = P.Font("Medium", 16.f);
	const int HitBegin = Hits.Num();
	for (int Id : Visible)
	{
		const float Y = StartY + Id*Pitch;
		const FString Key = FString::Printf(TEXT("chart_%d"), Id);
		const auto At = State.Shown.Cards.find(Id);
		const FCard* Card = At == State.Shown.Cards.end() ? nullptr : At->second.get();
		const auto BuiltInCount = static_cast<int>(std::size(BuiltIns));
		FString Title = Id < BuiltInCount ? FString(UTF8_TO_TCHAR(BuiltIns[Id].Title)) :
		    Id - BuiltInCount < static_cast<int>(Query.Local.size()) ? ToText(Query.Local[Id-BuiltInCount]) : TEXT("Custom chart");
		if (Card && !Card->Chart.Title.empty()) Title = ToText(Card->Chart.Title);
		C.Panel(X, Y, W, CardH);
		C.Button(Key, X + 20, Y + 12, W - 40, 38,
		         P.Fit(Title, P.Font("Bold",22), W-62), EButton::Quiet, [Menu = &C.Menu, Id, Key, Title] {
			if (!Menu->CustomCharts) return;
			Menu->Focus = Key;
			auto& S = *Menu->CustomCharts;
			S.Inspect = Id;
			S.FocusedMark = 0;
			const auto Entry = S.Shown.Cards.find(Id);
			FString Spoken = Title;
			if (Entry != S.Shown.Cards.end())
			{
				const auto& A = *Entry->second;
				if (!A.Problem.empty()) Spoken += TEXT(". ") + ToText(A.Problem);
				else if (!A.Data.HasData) Spoken += TEXT(". No data for this chart.");
				else for (const auto& Line : Ch::Tooltip(A.Chart,A.Data,A.Plot,0,S.Current.Imperial))
					Spoken += TEXT(". ") + ToText(Line);
			}
			AnnounceChart(Spoken);
		}, nullptr, 22.f);
		if (!Card || !Card->Problem.empty() || !Card->Data.HasData || Card->Plot.Small || Card->Plot.Shapes.empty())
		{
			const FString Message = !Card ? TEXT("Loading chart…") : !Card->Problem.empty() ? ToText(Card->Problem) :
			                        Card->Plot.Small ? TEXT("Expand chart") : TEXT("No data for this chart.");
			P.Text(X + W/2, Y + CardH/2, P.Fit(Message, Font, W-48), Font, Muted, EAlign::Centre);
		}
		if (!Card) continue;
		bool Selected = false;
		for (const auto& Stream : Card->Chart.Streams) if (Stream.Days == -1) Selected = true;
		const float Controls = FMath::Min(300.f, (W-40) /
		    FMath::Max(1.f, Card->Chart.Inputs.size() + (Selected ? 1.f : 0.f)));
		float Cx = X + 20;
		for (const auto& Input : Card->Chart.Inputs)
		{
			auto& Values = State.Inputs[Id];
			const auto Value = Values.find(Input.Id);
			const double N = Value == Values.end() ? Input.Default : Value->second;
			const auto Change = [Menu = &C.Menu, Id, Input](int Dir) {
				auto& V = Menu->CustomCharts->Inputs[Id];
				const auto Old = V.find(Input.Id);
				const double A = Old == V.end() ? Input.Default : Old->second;
				const double Step = Input.DayScope || (Ch::Whole(Input.Min) && Ch::Whole(Input.Max) && Ch::Whole(Input.Default))
				                      ? 1.
				                      : (Input.Max - Input.Min) / 48.;
				V[Input.Id] = std::clamp(A + Dir * Step, Input.Min, Input.Max);
			};
			const FString Label = P.Fit(ToText(Input.Label) + FString::Printf(TEXT("  %.4g"), N), Font, Controls-86);
			const FString Base = Key + TEXT("_") + ToText(Input.Id);
			C.Button(Base + TEXT("-"), Cx, Y+Header, 33, 32, TEXT("−"), EButton::Outline, [Change]{ Change(-1); });
			Hits.Last().OnLeft = [Change]{ Change(-1); };
			Hits.Last().OnRight = [Change]{ Change(1); };
			P.Text(Cx+40, Y+Header+22, Label, Font, Ink);
			C.Button(Base + TEXT("+"), Cx+Controls-39, Y+Header, 33, 32, TEXT("+"), EButton::Outline,
			         [Change]{ Change(1); });
			Hits.Last().OnLeft = [Change]{ Change(-1); };
			Hits.Last().OnRight = [Change]{ Change(1); };
			Cx += Controls;
		}
		if (Selected && !State.Shown.Rides.empty())
		{
			const auto RideAt = std::find(State.Shown.Rides.begin(), State.Shown.Rides.end(), State.Ride);
			const int Pos = RideAt == State.Shown.Rides.end() ? 0 : static_cast<int>(RideAt-State.Shown.Rides.begin());
			const auto Change = [Menu = &C.Menu, Pos](int Dir) {
				auto& S = *Menu->CustomCharts;
				if (!S.Shown.Rides.empty())
					S.Ride = S.Shown.Rides[std::clamp(Pos+Dir,0,static_cast<int>(S.Shown.Rides.size())-1)];
			};
			C.Button(Key+TEXT("_ride"), Cx, Y+Header, FMath::Min(275.f,Controls), 32,
			         FString::Printf(TEXT("Ride %d / %d  ›"), Pos+1, static_cast<int>(State.Shown.Rides.size())),
			         EButton::Outline, [Change]{ Change(1); }, nullptr, 16);
			Hits.Last().OnLeft = [Change]{ Change(-1); };
			Hits.Last().OnRight = [Change]{ Change(1); };
		}
		const float PlotY = Y + 167;
		float Lx = X + 24, Ly = Y + 112;
		for (const auto& Legend : Card->Plot.Legend)
		{
			if (Legend.Text.empty()) continue;
			const auto Label = P.Fit(ToText(Legend.Text), Font, W/3-20);
			const float Width = P.Width(Label, Font) + 46;
			if (Lx + Width > X + W - 20) { Lx = X+24; Ly += 19; }
			if (Ly > Y + 131) break;
			const auto Col = ChartColour(Legend,C.Accent);
			if (Legend.Ramp)
				for (int J = 0; J < 6; ++J) P.Rect(Lx+J*3, Ly-10, 3, 9, FMath::Lerp(Hex(0x283230),Col,J/5.f));
			else P.Rect(Lx, Ly-10, 18, 8, Col);
			P.Text(Lx+24, Ly, Label, Font, Soft);
			Lx += Width;
		}
		ChartPlot(P,*Card,X,PlotY,C.Accent);
		if (State.First && !Card->Plot.Shapes.empty())
		{
			State.First = false;
			UE_LOG(LogTemp, Display, TEXT("Stats chart: first graph in %.1f ms from Stats open, %.1f ms from card entering viewport"),
			       (C.Time-State.Opened)*1000., (C.Time-State.DemandAt)*1000.);
		}
		if (Card->Skipped) P.Text(X+24,Y+CardH-24,TEXT("Some saved rides could not be read."),Font,Muted);
		if (Moved) State.Hover[Id] = Mouse.Y > Top && Mouse.Y < Bottom && Mouse.X >= X && Mouse.X <= X+W
		                              ? Card->Plot.Hit({Mouse.X-X, Mouse.Y-PlotY}) : -1;
		const auto HoveredMark = State.Hover.find(Id);
		const int Hit = State.Inspect == Id ? State.FocusedMark : HoveredMark == State.Hover.end() ? -1 : HoveredMark->second;
		if (Hit >= 0 && static_cast<std::size_t>(Hit) < Card->Plot.Hits.size())
		{
			const auto Tip = Ch::Tooltip(Card->Chart, Card->Data, Card->Plot, Hit, Query.Imperial);
			const auto Mark = Card->Plot.Hits[Hit].At;
			const float Height = 34.f+Tip.size()*22.f;
			if (Bottom-Top < Height) continue;
			const float Ty = FMath::Clamp(PlotY+Mark.Y-Height-10, Top, Bottom-Height);
			const float Width = FMath::Min(W-48, 324.f);
			const float Tx = FMath::Clamp(X+Mark.X+15, X+10, X+W-Width-10);
			P.Border(X+Mark.X-6,PlotY+Mark.Y-6,12,12,6,Ink,2.f);
			P.Round(Tx,Ty,Width,Height,9,Hex(0x101514));
			P.Border(Tx,Ty,Width,Height,9,InkA(.30f));
			P.Text(Tx+12, Ty+19, P.Fit(Title,Font,Width-24), Font, Ink);
			for (int I = 0; I < static_cast<int>(Tip.size()); ++I)
				P.Text(Tx+12,Ty+41+I*22,P.Fit(ToText(Tip[I]),Font,Width-24),Font,Soft);
		}
	}
	for (int I = HitBegin; I < Hits.Num(); ++I)
	{
		Hits[I].ClipTop = Top;
		Hits[I].ClipBottom = Bottom;
	}
	return Start + 52 + Count*Pitch;
}

void URideMenu::TickCustomCharts(float DeltaTime)
{
	if (Current != ERideMenuPage::Stats)
	{
		if (CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
		ChartsOpened = 0;
		return;
	}
	if (ChartsOpened == 0)
	{
		ChartsOpened = FPlatformTime::Seconds();
		if (CustomCharts) CustomCharts->First = true;
	}
	if (CustomCharts)
	{
		CustomCharts->Opened = ChartsOpened;
		if (CustomCharts->Visible && ((CustomCharts->Work.IsValid() && CustomCharts->Work.IsReady()) ||
		    (!CustomCharts->Work.IsValid() && FPlatformTime::Seconds()-CustomCharts->LastRead >= 2.)))
			Invalidate(EInvalidateWidgetReason::Paint);
	}
	FString Batch;
	static const bool IsBench = FParse::Value(FCommandLine::Get(), TEXT("RideTourCharts="), Batch) &&
	                            Batch.StartsWith(TEXT("bench"));
	if (IsBench)
	{
		const double Age = FPlatformTime::Seconds() - ChartsOpened;
		if (Age > 14. && Age < 28.)
		{
			const float End = ChartsEnabled.GetValueOnGameThread() ? ChartsTop + 4*766.f : StatsScrollMax;
			const float Progress = FMath::Fmod((static_cast<float>(Age)-14.f)*.20f,2.f);
			ScrollStatsForTour(FMath::Max(0.f,End) * (Progress <= 1.f ? Progress : 2.f-Progress));
		}
		if (Age >= 28. && Age < 41.)
			ScrollStatsForTour(ChartsEnabled.GetValueOnGameThread() ? ChartsTop : StatsScrollMax);
		if ((Age >= 3. && Age < 13.) || (Age >= 16. && Age < 26.) || (Age >= 31. && Age < 40.))
		{
			++ChartBenchFrames;
			ChartBenchSeconds += DeltaTime;
			ChartBenchPeak = FMath::Max(ChartBenchPeak, static_cast<double>(DeltaTime));
		}
		if (((Age >= 13. && Age < 14.) || (Age >= 26. && Age < 28.) || Age >= 40.) && ChartBenchFrames > 0)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE Stats bench cards=%d %s: mean %.2f ms max %.2f ms (%d frames)"),
			       ChartsEnabled.GetValueOnGameThread(), Age < 14. ? TEXT("stationary top") : Age < 28. ? TEXT("scroll") : TEXT("stationary lower"),
			       1000. * ChartBenchSeconds / ChartBenchFrames, 1000. * ChartBenchPeak, ChartBenchFrames);
			ChartBenchFrames = 0;
			ChartBenchSeconds = ChartBenchPeak = 0.;
		}
	}
}

bool URideMenu::CustomChartKey(const FKey& Key)
{
	if (Current != ERideMenuPage::Stats) return false;
	const int Horiz = Key == EKeys::Right || Key == EKeys::Gamepad_DPad_Right ? 1 :
	                  Key == EKeys::Left || Key == EKeys::Gamepad_DPad_Left ? -1 : 0;
	const int Vert = Key == EKeys::Down || Key == EKeys::Gamepad_DPad_Down ? 1 :
	                 Key == EKeys::Up || Key == EKeys::Gamepad_DPad_Up ? -1 : 0;
	const int Page = Key == EKeys::PageDown || Key == EKeys::Gamepad_RightShoulder ? 1 :
	                 Key == EKeys::PageUp || Key == EKeys::Gamepad_LeftShoulder ? -1 : 0;
	if (CustomCharts && CustomCharts->Inspect >= 0)
	{
		auto& S = *CustomCharts;
		if (Key == EKeys::Escape || Key == EKeys::Gamepad_FaceButton_Right || Key == EKeys::Tab)
			S.Inspect = -1;
		else if (Horiz || Vert || Page)
		{
			const auto At = S.Shown.Cards.find(S.Inspect);
			if (At != S.Shown.Cards.end())
				{
				const auto& A = *At->second;
				const int Next = A.Plot.Navigate(S.FocusedMark,Horiz,Vert,Page);
				if (Next != S.FocusedMark)
				{
					S.FocusedMark = Next;
					FString Spoken;
					for (const auto& Line : Ch::Tooltip(A.Chart,A.Data,A.Plot,Next,S.Current.Imperial))
						Spoken += ToText(Line) + TEXT(". ");
					AnnounceChart(Spoken);
				}
			}
		}
		else return false;
		Invalidate(EInvalidateWidgetReason::Paint);
		return true;
	}
	if (!Page) return false;
	StatsScroll = FMath::Clamp(StatsScroll + Page * 672.f, 0.f, StatsScrollMax);
	bKeys = true;
	Invalidate(EInvalidateWidgetReason::Paint);
	return true;
}

bool URideMenu::PlaceChartForTour(int32 Id)
{
	if (ChartsTop < 0 || StatsScrollMax <= 0.f) return false;
	ScrollStatsForTour(ChartsTop + Id * 766.f);
	return true;
}

void URideMenu::ScrollStatsForTour(float Offset)
{
	StatsScroll = FMath::Clamp(Offset, 0.f, StatsScrollMax);
	Invalidate(EInvalidateWidgetReason::Paint);
}

bool URideMenu::ChartReadyForTour(int32 Id) const
{
	return CustomCharts && CustomCharts->Shown.Cards.contains(Id);
}

void URideMenu::FocusChartForTour(int32 Id)
{
	Focus = FString::Printf(TEXT("chart_%d"),Id);
	bKeys = true;
}
