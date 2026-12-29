// Stats card host: all file work, evaluation and geometry construction run on one worker.
#include "RideMenuStyle.h"

#include "Async/Async.h"
#include "HAL/FileManager.h"
#include "HAL/IConsoleManager.h"
#include "HAL/PlatformApplicationMisc.h"
#include "HAL/PlatformProcess.h"
#include "Misc/FileHelper.h"
#include "Misc/Paths.h"
#include "RidePawn.h"
#include "TrainingPlan.h"
#if WITH_ACCESSIBILITY
#include "Widgets/Accessibility/SlateAccessibleMessageHandler.h"
#endif

#include "CustomCharts/Layout.h"
#include "CustomCharts/Live.h"
#include "CustomCharts/RideIndex.h"
#include "CustomCharts/Store.h"

#include <atomic>

namespace
{
namespace Ch = Veloverse::Charts;
namespace B = Ch::Builder;
namespace Fs = Ch::Store;
namespace Live = Ch::Live;
using namespace VeloverseMenu;
struct FBuiltIn { const char* File; const char* Title; };
constexpr FBuiltIn BuiltIns[] = {
    {"calendar", "Ride calendar"}, {"cadence", "Power vs cadence"},
    {"zones", "Power zones by week"}, {"hour", "When you ride"},
    {"heart-drift", "Heart-rate drift within a ride"}, {"histogram", "Ride average power"},
    {"ramp", "Ride load and weekly fitness ramp"}, {"intervals", "Interval targets and actual power"},
    {"repeat-interval", "Same step across matching workouts"}, {"intensity", "Easy, moderate and hard by week"},
    {"monthly-efficiency", "Monthly efficiency"}, {"monthly-drift", "Monthly power and heart-rate drift"},
    {"durability", "Power after 1,000 and 2,000 kJ"}, {"critical-power", "Critical power and work reserve"},
    {"work-reserve", "Estimated work reserve through a ride"}, {"plan-sessions", "Planned and completed sessions"},
    {"plan-load", "Planned and recorded load by plan week"},
    {"fitness", "Fitness, fatigue and form"}, {"power-comparison", "Best power across two periods"},
};
constexpr int DefaultCount = 17;
constexpr int PreviewId = -2;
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

enum class EPeriodNote { None, Week, Month };
EPeriodNote ChartPeriod(const Ch::FChart& Chart)
{
	for (const auto& View : Chart.Views)
	{
		if (View.X.Scale != Ch::EScale::Time) continue;
		if (View.X.Label == "Week of") return EPeriodNote::Week;
		if (View.X.Unit == "month" && View.X.Label == "Month") return EPeriodNote::Month;
	}
	return EPeriodNote::None;
}
struct FRideChoice { std::string Id, Name, Date; };
struct FCard
{
	Ch::FChart Chart;
	Ch::FResult Data;
	Ch::FLayout Plot;
	std::string Problem;
	std::vector<FRideChoice> Choices;
	std::vector<std::pair<std::string,std::string>> Readouts;
	float ControlsHeight = 0, LegendHeight = 0;
	int Pick = 0;
	bool Skipped = false;
};
struct FChartFile
{
	int Id;
	std::string Key, Name, Title;
	bool BuiltIn;
	std::shared_ptr<const B::FDocument> Doc;
	Ch::FDiagnostic Error;
	std::string BrokenBytes;
	std::string_view Bytes() const { return Doc ? std::string_view(Doc->Source()) : std::string_view(BrokenBytes); }
};

enum class EAction { None, Earlier, Later, Hide, Undo, Restore, Delete, Create, Replace, Reload };
struct FAction
{
	EAction Kind = EAction::None;
	int Id = -1;
	std::string Bytes, Expected;
};
struct FActionResult
{
	EAction Kind = EAction::None;
	Fs::EFile Status = Fs::EFile::Ok;
	int Id = -1;
	bool LayoutFailed = false;
};

struct FQuery
{
	std::vector<int> Visible;
	std::string Preview;
	std::map<int, FInputs> Inputs;
	std::map<int,std::string> Selection;
	std::string Selected, Plan, Enrollment;
	double Ftp = 175, Weight = 80, MaxBpm = 190;
	uint64 Done = 0;
	int Today = 0;
	int Width = 0, Height = 0;
	bool Imperial = false, Arrange = false, PreviewPanel = false;
	bool operator==(const FQuery&) const = default;
};
struct FBatch
{
	std::map<int, std::shared_ptr<const FCard>> Cards;
	std::map<int, std::shared_ptr<const FChartFile>> Files;
	std::vector<int> Order, Hidden;
	std::vector<std::string> Routes;
	Fs::ELayout Layout = Fs::ELayout::Missing;
	FActionResult Action;
	bool Ready = false;
	bool NoRides = false;
};

std::size_t ResultBytes(const FCard& Card)
{
	std::size_t Bytes = Ch::MaxBytes + Card.Data.Usage.Bytes + Card.Choices.capacity() * sizeof(FRideChoice);
	for (const auto& R : Card.Choices) Bytes += R.Id.capacity()+R.Name.capacity()+R.Date.capacity();
	for (const auto& Shape : Card.Plot.Shapes) Bytes += Shape.Path.capacity() * sizeof(Ch::FVertex);
	return Bytes + Card.Plot.Shapes.capacity() * sizeof(Ch::FGeometry) +
	       Card.Plot.Hits.capacity() * sizeof(Ch::FHit) + Card.Plot.Panels.capacity() * (sizeof(Ch::FPanel) + 4096);
}

struct FWorker
{
	Ch::Detail::fs::path Shipped;
	Fs::FNativeFiles Disk;
	Fs::FStore Store;
	Fs::FLayoutLoad Layout;
	std::map<std::string,int> LocalIds;
	std::map<int, std::shared_ptr<const FChartFile>> Files;
	std::vector<std::string> Defaults, Locals;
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
	    : Shipped(Ch::Detail::Path(ToUtf8(InShipped))), Store(Disk, Ch::Detail::Path(ToUtf8(InUser))),
	      Index(Ch::Detail::Path(ToUtf8(Rides)), Ch::Detail::Path(ToUtf8(IndexPath)))
	{
		for (int Id = 0; Id < DefaultCount; ++Id) Defaults.push_back(Fs::ShippedId(BuiltIns[Id].File));
	}

	int IdFor(const std::string& Key)
	{
		return LocalIds.try_emplace(Key, static_cast<int>(std::size(BuiltIns) + LocalIds.size())).first->second;
	}

	void Catalog(FBatch& Out, const std::function<bool()>& Stop)
	{
		std::vector<std::string> Names;
		Store.Discover(Names);
		std::vector<std::string> NewLocals;
		const auto Add = [&](int Id, const std::string& Key, const std::string& Name,
		                     const std::string& DefaultTitle, bool BuiltIn)
		{
			auto File = BuiltIn ? Disk.Read(Shipped / Name, Ch::MaxBytes) : Store.ReadChart(Name);
			if (const auto Old = Files.find(Id); Old != Files.end() &&
			    File.Result == Fs::EFile::Ok && Old->second->Name == Name && Old->second->Bytes() == File.Bytes)
			{
				Out.Files.emplace(Id, Old->second);
				return;
			}
			FChartFile Info{Id, Key, Name, DefaultTitle, BuiltIn, {}, {}, {}};
			if (File.Result == Fs::EFile::Ok)
			{
				if (auto Doc = B::FDocument::Open(File.Bytes, &Info.Error))
				{
					Info.Title = Doc->Compiled().Title;
					Info.Doc = std::make_shared<B::FDocument>(std::move(*Doc));
				}
				else Info.BrokenBytes = std::move(File.Bytes);
			}
			else Info.Error.Reason = File.Result == Fs::EFile::TooLarge
			    ? "This chart file is too large." : "This chart file could not be read.";
			Out.Files.emplace(Id, std::make_shared<FChartFile>(std::move(Info)));
		};
		for (int Id = 0; Id < static_cast<int>(std::size(BuiltIns)) && !Stop(); ++Id)
		{
			const auto& F = BuiltIns[Id];
			Add(Id, Fs::ShippedId(F.File), std::string(F.File) + ".chart.json", F.Title, true);
		}
		for (const auto& Name : Names)
		{
			if (Stop()) return;
			auto Key = Fs::LocalId(Name);
			Add(IdFor(Key), Key, Name, Name.substr(0, Name.size()-Fs::ChartSuffix.size()), false);
			NewLocals.push_back(std::move(Key));
		}
		if (Stop()) return;
		Locals = std::move(NewLocals);
		Layout = Store.LoadLayout(Defaults, Locals);
		Out.Layout = Layout.State;
		auto Available = Defaults;
		Available.insert(Available.end(), Locals.begin(), Locals.end());
		std::map<std::string,int> Ids;
		for (const auto& [Id, Info] : Out.Files) Ids.emplace(Info->Key, Id);
		for (const auto& Key : Layout.Layout.Present(Available)) Out.Order.push_back(Ids.at(Key));
		for (const auto& Key : Layout.Layout.Present(Available, true)) Out.Hidden.push_back(Ids.at(Key));
		Files = Out.Files;
		Out.Ready = true;
	}

	FActionResult Apply(const FAction& Action)
	{
		FActionResult Out{Action.Kind, Fs::EFile::Ok, Action.Id};
		const auto At = Files.find(Action.Id);
		const auto* Info = At == Files.end() ? nullptr : At->second.get();
		if (Action.Kind == EAction::None || Action.Kind == EAction::Reload) return Out;
		if (Action.Kind == EAction::Create)
		{
			const auto Created = Store.CreateChart(Action.Bytes);
			Out.Status = Created.Result;
			if (Created.Result == Fs::EFile::Ok)
			{
				auto Key = Fs::LocalId(Created.Name);
				Out.Id = IdFor(Key);
				auto Draft = Layout;
				Draft.Layout.Reconcile({}, std::span<const std::string>(&Key, 1));
				Out.LayoutFailed = Store.SaveLayout(Draft) != Fs::EFile::Ok;
			}
			return Out;
		}
		if (!Info || ((Action.Kind == EAction::Replace || Action.Kind == EAction::Delete) && Info->BuiltIn))
		{
			Out.Status = Fs::EFile::Conflict;
			return Out;
		}
		if (Action.Kind == EAction::Replace)
		{
			Out.Status = Store.ReplaceChart(Info->Name, Action.Expected, Action.Bytes);
			return Out;
		}
		auto Draft = Layout;
		if (Draft.State == Fs::ELayout::Newer || Draft.State == Fs::ELayout::Damaged || Draft.State == Fs::ELayout::Unreadable)
		{
			Out.Status = Fs::EFile::Blocked;
			return Out;
		}
		if (Action.Kind == EAction::Delete)
		{
			Out.Status = Store.DeleteChart(Info->Name, Action.Expected).Result;
			if (Out.Status == Fs::EFile::Ok)
			{
				Draft.Layout.ForgetLocal(Info->Key);
				Out.LayoutFailed = Store.SaveLayout(Draft) != Fs::EFile::Ok;
			}
			return Out;
		}
		bool Changed = false;
		if (Action.Kind == EAction::Earlier || Action.Kind == EAction::Later)
		{
			auto Available = Defaults;
			Available.insert(Available.end(), Locals.begin(), Locals.end());
			Changed = Draft.Layout.Swap(Info->Key, Action.Kind == EAction::Earlier ? -1 : 1, Available);
		}
		else if (Action.Kind == EAction::Hide) Changed = Draft.Layout.Hide(Info->Key);
		else if (Action.Kind == EAction::Undo) Changed = Draft.Layout.UndoHide(Info->Key);
		else if (Action.Kind == EAction::Restore) Changed = Draft.Layout.Restore(Info->Key);
		if (Changed) Out.Status = Store.SaveLayout(Draft);
		return Out;
	}

	FBatch Read(const FQuery& Q, const FAction& Action, const std::function<bool()>& Stop)
	{
		FBatch Out;
		Out.Action = Apply(Action);
		Catalog(Out, Stop);
		if (Stop()) return {};
		const auto Refreshed = Index.Refresh(Stop);
		if (Stop()) return {};
		const auto Rides = Index.Summaries();
		Out.NoRides = Refreshed == Ch::EError::Ok && Rides.empty() && !Index.Skipped();
		std::set<std::string> Routes;
		for (const auto& Ride : Rides) if (B::RouteChoice(Ride.Route)) Routes.insert(Ride.Route);
		Out.Routes.assign(Routes.begin(), Routes.end());
		if (Out.NoRides && Q.Height==0 && Q.Preview.empty()) return Out;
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
			const auto File = Out.Files.find(Id);
			const auto* Info = File == Out.Files.end() ? nullptr : File->second.get();
			if (Id != PreviewId && !Info) continue;
			std::string Text = Id == PreviewId ? Q.Preview : std::string(Info->Bytes());
			std::string Path = Id == PreviewId ? "preview" : Info->Key;
			std::string Problem = Info ? Info->Error.Reason : std::string{};
			FQuery Key = Q;
			Key.Visible.clear();
			Key.Preview.clear();
			Key.Inputs.clear();
			Key.Selection.clear();
			Key.Selected.clear();
			if (const auto At = Q.Selection.find(Id); At != Q.Selection.end()) Key.Selected=At->second;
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
					DataKey.Height = Hit->Key.Height;
					DataKey.Arrange = Hit->Key.Arrange;
					DataKey.PreviewPanel = Hit->Key.PreviewPanel;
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
				Card->Choices = ReusableData->Choices;
				Card->Pick = ReusableData->Pick;
			}
			else if (Card->Problem.empty())
			{
				if (Info && Info->Doc) Card->Chart = Info->Doc->Compiled();
				else Ch::Parse(Text, Card->Chart, &Card->Problem);
				if (!Card->Problem.empty()) { Out.Cards.emplace(Id, Card); continue; }
				if (Refreshed != Ch::EError::Ok) Card->Problem = Ch::Message(Refreshed);
				else
				{
					std::string Selection;
					if (Ch::HasSelectedRide(Card->Chart))
					{
						const bool IncludeYear=!Rides.empty() &&
						    Ch::ChartYear(Ch::Detail::DayOf(Rides.front().Start)) != Ch::ChartYear(Ch::Detail::DayOf(Rides.back().Start));
						for (auto It=Rides.rbegin(); It!=Rides.rend(); ++It)
						{
							if (Stop()) return {};
							if (!Ch::UsableRide(Card->Chart,*It)) continue;
							if (It->Id==Key.Selected) Card->Pick=static_cast<int>(Card->Choices.size());
							Card->Choices.push_back({It->Id, It->Route.empty() ? "Ride" : It->Route,
							    Ch::ChartDate(Ch::Detail::DayOf(It->Start),false,IncludeYear)});
						}
						if (!Card->Choices.empty()) Selection=Card->Choices[Card->Pick].Id;
					}
					Ch::FContext Context{Q.Ftp, Q.Weight, Q.MaxBpm, Q.Today, Selection, {}};
					if (!Key.Inputs.empty()) Context.Inputs = Key.Inputs.begin()->second;
					Ch::FOptions Options;
					Options.Cancelled = Stop;
					Card->Data = Ch::Evaluate(Card->Chart, Context, Source, Options);
					Card->Problem = Ch::Message(Card->Data.Error);
				}
			}
			if (Card->Problem.empty())
			{
				for (const auto& Readout : Card->Chart.Readouts)
					for (int Row=0; Row<Card->Data.Rows(Readout.Stream); ++Row)
					{
						if ((Row&255)==0 && Stop()) return {};
						const auto& V=Readout.Value;
						const auto N=Card->Data.Get(Readout.Stream,V.Field,Row);
						if (Ch::Missing(N)) continue;
						const double Display=Card->Chart.Types[V.Field]!=Ch::EType::Number ? N :
						    V.Unit=="W" ? std::round(N) :
						    V.Unit=="kJ" ? std::round(N*10.)/10. : V.Unit=="%" ? std::round(N*100.)/100. : N;
						Card->Readouts.emplace_back(V.Label,Ch::Detail::CellLabel(Card->Chart,Card->Data,V.Field,
						    Display,V.Unit,Ch::EScale::Linear,Q.Imperial));
						break;
					}
				Card->ControlsHeight = (!Card->Chart.Inputs.empty() ? Ch::ChartInputRow : 0.f) +
				    (!Card->Choices.empty() ? 33.f : 0.f) + (!Card->Readouts.empty() ? 25.f : 0.f);
				const auto MakeLayout=[&] {
					const bool HasNote = ChartPeriod(Card->Chart) != EPeriodNote::None;
					float Height = Ch::ChartCardHeight - 57 - Card->ControlsHeight - Card->LegendHeight -
					    (Card->Skipped ? 22.f : 0.f) - (HasNote ? 22.f : 0.f);
					if (Q.Arrange)
						Height = Q.Height - 103 - (HasNote ? 29.f : 12.f);
					else if (Q.PreviewPanel)
						Height = Q.Height - 86 - (Card->Choices.empty() ? 0.f : 50.f) -
						    (Card->Chart.Inputs.empty() ? 0.f : 50.f) -
						    22.f * std::min<std::size_t>(3,Card->Readouts.size()) - Card->LegendHeight -
						    (HasNote ? 38.f : 12.f);
					Card->Plot = Ch::Layout(Card->Chart,Card->Data,{12,0,static_cast<float>(Q.Width-24),Height},
					    Q.Imperial,Stop);
				};
				MakeLayout();
				float LegendWidth=0;
				for (const auto& Legend : Card->Plot.Legend)
					if (!Legend.Text.empty() && !Legend.Guide)
						LegendWidth += std::min(290.f,30.f+static_cast<float>(Legend.Text.size())*8.f);
				if (LegendWidth > 0 && (Q.Arrange || Q.Height > 0 || LegendWidth+75.f+static_cast<float>(Card->Chart.Title.size())*12.f>Q.Width))
				{
					Card->LegendHeight = LegendWidth > Q.Width-35 ? 36.f : 20.f;
					MakeLayout();
				}
			}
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
	if (const int Zone = Ch::ZonePaletteIndex(L); Zone >= 0) return Hex(ZoneHex[Zone]);
	const auto At = std::find(std::begin(Names), std::end(Names), L.Role) - std::begin(Names);
	return Roles[(At + FMath::Max(0, L.Variant)) % std::size(Roles)];
}
} // namespace

namespace
{
enum class EChartPage { Stats, Arrange, Hidden, Start, Builder, Broken };
enum class EChartDialog { None, Discard, Delete, Conflict };
enum class EChartList { None, Metric, Group, Kind, Range, Filter, Route, Smooth };
struct FChartDraft
{
	std::shared_ptr<const FChartFile> Original;
	std::optional<B::FSettings> Simple;
	std::optional<int> Range;
	FString Name;
	bool Copy = false;

	bool Partial() const { return Original && !Simple; }
	bool NewFile() const { return !Original || Copy; }
	int Id() const { return Original ? Original->Id : -1; }
	FString Title() const
	{
		return Name.IsEmpty() && Simple ? ToText(B::AutomaticName(Simple->Metric, Simple->Group)) : Name;
	}
	bool Dirty() const
	{
		if (Simple)
		{
			auto Settings = *Simple;
			Settings.CustomName = ToUtf8(Name);
			return Settings != (Original ? *Original->Doc->Settings() : B::FSettings{});
		}
		return Name != ToText(Original->Title) || Range != Original->Doc->EditableRange();
	}
	std::optional<std::string> Encode() const
	{
		if (Original && !Dirty()) return std::string(Original->Bytes());
		if (Simple)
		{
			auto Settings = *Simple;
			Settings.CustomName = ToUtf8(Name);
			return B::Write(Settings);
		}
		const auto NameBytes = ToUtf8(Name);
		return Original->Doc->Patch(NameBytes, Range);
	}
};
FString CardKey(int Id) { return FString::Printf(TEXT("chart_%d"), Id); }
FString OptionKey(int Id) { return FString::Printf(TEXT("graph_option_%d"), Id); }
FString PickerKey(int Id) { return FString::Printf(TEXT("graph_pick_%d"), Id); }
}

struct FCustomChartMenu
{
	std::shared_ptr<FWorker> Worker;
	Live::FWorkGate WorkGate;
	TFuture<FBatch> Work;
	FQuery Pending, Current;
	FBatch Shown;
	std::map<int, FInputs> Inputs;
	std::map<int,std::string> Selection;
	int Inspect = -1, FocusedMark = -1;
	FVector2f LastMouse{-1, -1};
	float LastScroll = -1;
	std::map<int, int> Hover;
	double LastRead = -10.;
	bool Visible = false;
	bool First = true;
	bool ActionRunning = false;
	double Opened = 0, DemandAt = 0;

	EChartPage Page = EChartPage::Stats, ReturnPage = EChartPage::Arrange;
	EChartDialog Dialog = EChartDialog::None;
	EChartList List = EChartList::None;
	FString ReturnFocus, ListFocus, DialogFocus, Message;
	FChartDraft Draft;
	std::shared_ptr<const FChartFile> Broken, DeleteFile;
	std::string Preview;
	int Pick = -1, Undo = -1;
	bool Typing = false, SelectName = false, Location = false, ScrollToFocus = true;
	bool SavedLocation = false;
	Live::EOriginal OriginalState = Live::EOriginal::Current;
	std::shared_ptr<const FCard> LastPreview;
	double PreviewAt = 0.;
	FString DeferredFocus;
	int TourFrames = 0;
	double TourSeconds = 0., TourPeak = 0.;
	bool TourMeasuring = false;
	float ArrangeScroll = 0, HiddenScroll = 0, PickerScroll = 0, OptionsScroll = 0;
	float EditorScrollMax = 0, OptionScrollMax = 0;
	float SavedStatsScroll = 0;

	bool Busy() const { return ActionRunning; }
	bool ArrangeAllowed() const
	{
		return Shown.Ready && Shown.Layout != Fs::ELayout::Newer && Shown.Layout != Fs::ELayout::Unreadable &&
		       Shown.Layout != Fs::ELayout::Damaged;
	}
	const FChartFile* File(int Id) const
	{
		const auto At = Shown.Files.find(Id);
		return At == Shown.Files.end() ? nullptr : At->second.get();
	}
	void Pause()
	{
		WorkGate.Invalidate();
		Visible = false;
		Inspect = -1;
		Shown.Cards.clear();
		Current.Visible.clear();
	}
	void RefreshDraft()
	{
		auto Bytes = Draft.Encode().value_or(std::string{});
		if (Bytes != Preview)
		{
			WorkGate.Invalidate();
			Preview = std::move(Bytes);
			PreviewAt = FPlatformTime::Seconds();
		}
		Message.Reset();
	}
	void PasteName(const FString& Clipboard)
	{
		auto Text = SelectName ? FString() : Draft.Name;
		for (const TCHAR Ch : Clipboard.TrimStartAndEnd())
			if (Ch>=32 && !FChar::IsControl(Ch) && Ch!=127) Text.AppendChar(Ch);
		if (ToUtf8(Text).size()>80)
		{
			Message=TEXT("That pasted name is too long. Try a shorter one.");
			return;
		}
		Draft.Name=std::move(Text);
		SelectName=false;
		RefreshDraft();
	}
	void ClosePreview()
	{
		WorkGate.Invalidate();
		Preview.clear();
		LastPreview.reset();
	}
	void CheckOriginal()
	{
		OriginalState = Live::EOriginal::Current;
		if (Page != EChartPage::Builder || Draft.NewFile()) return;
		const auto* OnDisk = File(Draft.Id());
		OriginalState = Live::CompareOriginal(Draft.Original->Bytes(),
		    OnDisk ? std::optional(OnDisk->Bytes()) : std::nullopt);
	}
	void Open(int Id, bool Copy, EChartPage From, const FString& FromFocus)
	{
		ReturnPage = From;
		ReturnFocus = FromFocus;
		ClosePreview();
		OriginalState = Live::EOriginal::Current;
		Draft = {};
		Draft.Copy = Copy;
		Message.Reset();
		Location = false;
		Typing = false;
		Broken.reset();
		Dialog = EChartDialog::None;
		List = EChartList::None;
		if (Id >= 0 && File(Id) && !File(Id)->Doc)
		{
			Page = EChartPage::Broken;
			Broken = Shown.Files.at(Id);
			return;
		}
		if (Id >= 0 && File(Id))
		{
			Draft.Original = Shown.Files.at(Id);
			Draft.Simple = Draft.Original->Doc->Settings();
			if (Draft.Simple) Draft.Name = ToText(Draft.Simple->CustomName);
			else
			{
				Draft.Range = Draft.Original->Doc->EditableRange();
				Draft.Name = ToText(Draft.Original->Title);
			}
		}
		else Draft.Simple.emplace();
		Inputs.erase(PreviewId);
		Selection.erase(PreviewId);
		Page = EChartPage::Builder;
		RefreshDraft();
	}
	void Queue(EAction Kind, int Id, std::string Bytes = {}, std::string Expected = {})
	{
		if (Busy()) return;
		// Dispatch before returning from the button handler. The menu may be
		// removed before its next tick/paint. Serialize with an outstanding read,
		// and give this write a token that can never be canceled by leaving Stats.
		auto Token = WorkGate.Start(true);
		auto Earlier = std::move(Work);
		ActionRunning = true;
		Pending = {};
		LastRead = -10.;
		Message.Reset();
		Work = Async(EAsyncExecution::ThreadPool, [Worker = Worker, Token = std::move(Token),
		        Earlier = std::move(Earlier), Action = FAction{Kind,Id,std::move(Bytes),std::move(Expected)}]() mutable {
			if (Earlier.IsValid()) Earlier.Wait();
			return Worker->Read({}, Action, [&] { return Token->load(); });
		});
	}
	std::optional<FActionResult> Collect()
	{
		if (!Work.IsValid() || !Work.IsReady()) return {};
		auto Done = Work.Get();
		Work = {};
		const bool Accepted = WorkGate.Accept();
		const bool Reading = !ActionRunning;
		ActionRunning = false;
		if (!Accepted) return {};
		if (Reading && Page == EChartPage::Builder && Pending.Preview == Preview)
			if (const auto Result = Done.Cards.find(PreviewId); Result != Done.Cards.end())
			{
				LastPreview = Result->second;
				if (PreviewAt > 0. && FParse::Param(FCommandLine::Get(),TEXT("RideChartPreviewTiming")))
				{
					UE_LOG(LogTemp, Display, TEXT("RIDE graph preview: %.1f ms from edit"),
					       1000.*(FPlatformTime::Seconds()-PreviewAt));
					PreviewAt = 0.;
				}
			}
		Shown = std::move(Done);
		CheckOriginal();
		if (Page == EChartPage::Start && Pick >= 0 && !File(Pick)) Pick = -1;
		Current = Pending;
		Hover.clear();
		LastMouse = {-1,-1};
		if (Shown.Action.Kind == EAction::None) return {};
		return Shown.Action;
	}
	void Request(FQuery Next, double Now)
	{
		Visible = true;
		if (Work.IsValid())
		{
			if (Pending != Next) WorkGate.Invalidate();
			return;
		}
		if (Next == Current && Now - LastRead < 2.) return;
		LastRead = Now;
		for (auto It = Shown.Cards.begin(); It != Shown.Cards.end();)
			if (std::find(Next.Visible.begin(), Next.Visible.end(), It->first) == Next.Visible.end())
				It = Shown.Cards.erase(It);
			else ++It;
		Pending = Next;
		auto Cancel = WorkGate.Start(false);
		Work = Async(EAsyncExecution::ThreadPool, [Worker = Worker, Cancel = std::move(Cancel), Next = std::move(Next)] {
			return Worker->Read(Next, {}, [&] { return Cancel->load(); });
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

void ChartPlot(const FPainter& P, const FCard& Card, float X, float Y, const FLinearColor& Accent, float Pixel)
{
	const auto& L = Card.Plot;
	const auto Font = P.Font("Medium", 15.f);
	const auto Snap=[&](float At){return Ch::SnapPixel(At,Pixel);};
	for (int I = 0; I < static_cast<int>(L.Panels.size()); ++I)
	{
		const auto& Panel = L.Panels[I];
		const auto& R = Panel.Plot;
		const float Left = X + R.X, Top = Y + R.Y;
		if (!Panel.Name.empty() && !Panel.Polar)
			P.Text(Left, Top - 9, P.Fit(ToText(Panel.Name),Font,R.W),Font,Ink);
		if (!Panel.Polar)
		{
			const bool Calendar = std::any_of(Card.Chart.Views.begin(),Card.Chart.Views.end(),[](const auto& V) {
				return V.Y.Unit=="weekday" && std::any_of(V.Layers.begin(),V.Layers.end(),[](const auto& L){return L.Mark==Ch::EMark::Cell;});
			});
			for (const auto& T : Panel.Y)
			{
				if (!Calendar) P.Rect(Snap(Left),Snap(Y+T.At),Snap(Left+R.W)-Snap(Left),1.f/Pixel,InkA(.15f));
				P.Text(Left - 8, Y + T.At + 5, P.Fit(ToText(T.Label), Font, Panel.TickGutter-11), Font, Soft, EAlign::Right);
			}
			float End = Left - Ch::AxisEndGutter;
			for (const auto& T : Panel.X)
			{
				const auto Label = ToText(T.Label);
				const float W = P.Width(Label, Font);
				if (X + T.At - W/2 < End || X + T.At + W/2 > Left + R.W + Ch::AxisEndGutter - 8) continue;
				End = X + T.At + W/2 + 7;
				P.Text(X + T.At, Top + R.H + 16, Label, Font, Soft, EAlign::Centre);
			}
			P.Text(Left + R.W/2, Top + R.H + Ch::AxisTitleOffset, P.Fit(ToText(Panel.XLabel), Font, R.W), Font, Muted, EAlign::Centre);
			if (Panel.Name.empty())
				P.Text(Left, Top - 9, P.Fit(ToText(Panel.YLabel), Font, R.W), Font, Muted);
		}
		else
		{
			const float Cx = Left + R.W/2, Cy = Top + R.H/2, Rad = R.W/2;
			for (const auto& Tick : Panel.Y)
			{
				if (Tick.At <= .05f) continue;
				TArray<FVector2f> Ring;
				for (int J = 0; J <= 96; ++J)
				{
					const float A = J * 2 * PI / 96;
					Ring.Emplace(Cx + FMath::Cos(A)*Rad*Tick.At, Cy + FMath::Sin(A)*Rad*Tick.At);
				}
				P.Lines(MoveTemp(Ring),InkA(.15f),1.f);
				if (!Tick.Label.empty()) P.Text(Cx+.707f*Rad*Tick.At+6, Cy-.707f*Rad*Tick.At, ToText(Tick.Label), Font, Soft);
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
			if (G.Shade >= 0)
			{
				const bool Heat = G.Mark == Ch::EMark::Cell && Card.Chart.Views[G.View].Y.Unit != "weekday";
				C = FMath::Lerp(Hex(0x283230), C, Heat ? .20f+.80f*G.Shade : G.Shade);
			}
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
				else
				{
					Mesh.Flush();
					P.Lines(MoveTemp(Line), C, 2.f);
					if (Layer.Style == "markers" && Card.Data.Rows(Layer.Stream) <= 12)
						for (const auto& V : G.Path) Mesh.Fan(X+V.Top.X,Y+V.Top.Y,4.f,0,2*PI,16,C.ToFColor(true));
				}
				break;
			}
			case Ch::EMark::Bar: case Ch::EMark::Cell: case Ch::EMark::Band:
			{
				if (H <= 0) break;
				const float Ax=Snap(Lx), Ay=Snap(Ly), Bx=FMath::Max(Ax+1.f/Pixel,Snap(Lx+W)),
				            By=FMath::Max(Ay+1.f/Pixel,Snap(Ly+H));
				const auto Fill=G.Mark == Ch::EMark::Band ? WithAlpha(C,.12f) : Legend.Role=="muted" ? WithAlpha(C,.53f) : C;
				Mesh.Quad(Ax,Ay,Bx,Ay,Bx,By,Ax,By,Fill.ToFColor(true));
				break;
			}
			case Ch::EMark::Rule:
			{
				Mesh.Flush();
				const float Ax=Snap(Lx), Ay=Snap(Ly);
				P.Rect(Ax,Ay,Layer.X>=0 ? 1.f/Pixel : W,Layer.Y>=0 ? 1.f/Pixel : H,C);
				if (!Legend.Text.empty())
				{
					if (Layer.X>=0)
						P.Text(FMath::Min(Ax+5,Left+R.W-92),Top+16,P.Fit(ToText(Legend.Text),Font,89),Font,Soft);
					else P.Text(Left+R.W-7,FMath::Max(Top+16,Ay-5),P.Fit(ToText(Legend.Text),Font,R.W-12),Font,Soft,EAlign::Right);
				}
				break;
			}
			case Ch::EMark::Point:
				Mesh.Fan(Lx+W/2,Ly+H/2,W/2,0,2*PI,24,C.ToFColor(true));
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

namespace
{
FQuery ChartQuery(const URideMenu::FPaintContext& C, const FCustomChartMenu& State)
{
	FQuery Q;
	Q.Inputs = State.Inputs;
	Q.Selection = State.Selection;
	const auto Now = FDateTime::Now();
	Q.Today = static_cast<int>((Now.GetDate() - FDateTime(1970, 1, 1)).GetDays());
	if (const auto* Pawn = C.Pawn)
	{
		const auto& Pr = Pawn->Profile;
		Q.Ftp = Pawn->Ftp;
		Q.Weight = Pr.WeightKg;
		Q.MaxBpm = Pr.MaxHeartRate;
		Q.Imperial = Pr.bImperial;
		Q.Plan = ToUtf8(Pr.ActivePlanId);
		Q.Enrollment = ToUtf8(Pr.ActivePlanEnrollment);
		Q.Done = Pr.ActivePlanMask;
	}
	return Q;
}
}

namespace
{
FString IncompletePeriod(const FCard& Card, int Today, std::optional<int> Days, bool Monthly);
}
float URideMenu::PaintCustomCharts(FPaintContext& C, float Origin, float SectionW, float Start, float Scroll,
                                  float Top, float Bottom) const
{
	if (!ChartsEnabled.GetValueOnGameThread())
	{
		if (CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
		return Start;
	}
	constexpr float CardH=Ch::ChartCardHeight, Pitch=Ch::ChartCardPitch;
	ChartsTop = Start + 50 - Top - 80;
	const float StartY = Start + 50 - Scroll;
	const bool NoRides = CustomCharts && CustomCharts->Shown.NoRides;
	std::vector<int> Defaults(DefaultCount);
	for (int Id=0; Id<DefaultCount; ++Id) Defaults[Id] = Id;
	const auto& Order = CustomCharts && CustomCharts->Shown.Ready ? CustomCharts->Shown.Order : Defaults;
	const auto Count = static_cast<int>(Order.size());
	const float End=Start+50+((Count+1)/2)*Pitch;
	const auto& P=C.P;
	const bool HeaderVisible = StartY - 44 < Bottom && StartY - 20 >= Top;
	if (HeaderVisible)
	{
		P.Text(Origin,StartY-20,TEXT("More ways to see your rides"),P.Font("Bold",23.f),Ink);
		C.Button(TEXT("graph_arrange"), Origin+SectionW-144,StartY-48,144,42,TEXT("Edit graphs"),EButton::Outline,
		         [Menu=&C.Menu]{ Menu->OpenChartArrange(); },nullptr,17);
		Hits.Last().ClipTop = Top;
		Hits.Last().ClipBottom = Bottom;
	}
	FQuery Query;
	std::vector<int> Slots;
	const int First=2*FMath::Max(0,FMath::FloorToInt((Top-StartY)/Pitch));
	for (int CardIndex=First; CardIndex<Count; ++CardIndex)
	{
		const float Y=StartY+(CardIndex/2)*Pitch;
		if (Y>=Bottom) break;
		if (Y+CardH>Top) Slots.push_back(CardIndex);
	}
	if (Slots.empty() && !HeaderVisible)
	{
		if (CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
		return NoRides ? Start+92 : End;
	}
	auto& State = C.Menu.ChartMenu();
	if (!State.Visible) State.DemandAt = C.Time;
	Query = ChartQuery(C, State);
	for (int CardIndex : Slots) Query.Visible.push_back(Order[CardIndex]);
	const auto& Visible = Query.Visible;
	Query.Width = FMath::FloorToInt(Ch::ChartCardRect(0,0,0,SectionW).W);
	State.Request(Query, C.Time);
	if (State.Shown.NoRides)
	{
		P.Text(Origin,StartY+15,TEXT("No rides yet. Finish one to start the charts."),P.Font("Medium",17.f),Muted);
		return Start+92;
	}
	if (Order.empty() && State.Shown.Ready)
	{
		P.Text(Origin,StartY+15,TEXT("No graphs shown. Edit graphs to add or restore one."),P.Font("Medium",17),Muted);
		return Start+92;
	}
	if (std::find(Visible.begin(),Visible.end(),State.Inspect)==Visible.end()) State.Inspect=-1;
	const bool Moved = Mouse != State.LastMouse || State.LastScroll != Scroll;
	State.LastMouse = Mouse;
	State.LastScroll = Scroll;
	const auto Font = P.Font("Medium", 16.f);
	const int HitBegin = Hits.Num();
	for (int CardIndex : Slots)
	{
		const int Id = Order[CardIndex];
		const auto Rect=Ch::ChartCardRect(CardIndex,Origin,StartY,SectionW);
		const float X=Rect.X,Y=Rect.Y,W=Rect.W;
		const FString Key = FString::Printf(TEXT("chart_%d"), Id);
		const auto At = State.Shown.Cards.find(Id);
		const FCard* Card = At == State.Shown.Cards.end() ? nullptr : At->second.get();
		const auto* Info = State.File(Id);
		FString Title = Info ? ToText(Info->Title) : Id < DefaultCount ? UTF8_TO_TCHAR(BuiltIns[Id].Title) : TEXT("Custom chart");
		if (Card && !Card->Chart.Title.empty()) Title = ToText(Card->Chart.Title);
		C.Panel(X, Y, W, CardH);
		if (bKeys && (Focus==Key || Focus.StartsWith(Key+TEXT("_"))))
			P.Border(X+2,Y+2,W-4,CardH-4,13,Ink,2.f);
		const auto TitleFont=P.Font("Bold",20.f);
		float LegendWidth=0.f;
		const float LegendLabelLimit = FMath::Min(260.f,W-62.f);
		if (Card)
			for (const auto& L : Card->Plot.Legend)
				if (!L.Text.empty() && !L.Guide)
					LegendWidth += P.Width(P.Fit(ToText(L.Text),Font,LegendLabelLimit),Font)+30;
		const bool Inline = Card && Card->LegendHeight==0 && LegendWidth>0;
		P.Text(X+28,Y+34,P.Fit(Title,TitleFont,W-56-(Inline ? LegendWidth+12 : 0)),TitleFont,Ink);
		C.Hit(Key,X+2,Y+2,W-4,40).OnClick = [Menu = &C.Menu, Id, Key, Title] {
			if (!Menu->CustomCharts) return;
			if (const auto* Info = Menu->CustomCharts->File(Id); Info && !Info->Doc)
			{
				Menu->CustomCharts->Open(Id, false, EChartPage::Stats, Key);
				Menu->Focus = TEXT("graph_file");
				return;
			}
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
				else if (!A.Data.HasData) Spoken += TEXT(". ") + (A.Chart.Empty.empty() ? FString(TEXT("No data for this chart.")) : ToText(A.Chart.Empty));
				else for (const auto& Line : Ch::Tooltip(A.Chart,A.Data,A.Plot,0,S.Current.Imperial))
					Spoken += TEXT(". ") + ToText(Line);
			}
			AnnounceChart(Spoken);
		};
		if (!Card || !Card->Problem.empty() || !Card->Data.HasData || Card->Plot.Small || Card->Plot.Shapes.empty())
		{
			const FString Message = !Card ? TEXT("Loading chart…") : !Card->Problem.empty() ? ToText(Card->Problem) :
			                        Card->Plot.Small ? TEXT("Chart needs more room.") :
			                        Card->Chart.Empty.empty() ? TEXT("No data for this chart.") : ToText(Card->Chart.Empty);
			P.Text(X + W/2, Y + CardH/2, P.Fit(Message, Font, W-48), Font, Muted, EAlign::Centre);
		}
		if (!Card) continue;
		float Lx=Inline ? X+W-28-LegendWidth : X+28;
		float Ly=Inline ? Y+33 : Y+53;
		for (const auto& Legend : Card->Plot.Legend)
		{
			if (Legend.Text.empty() || Legend.Guide) continue;
			const auto Label=P.Fit(ToText(Legend.Text),Font,LegendLabelLimit);
			const float Width=P.Width(Label,Font)+30;
			if (!Inline && Lx+Width>X+W-14) {Lx=X+28; Ly+=16;}
			if (!Inline && Ly>Y+53+Card->LegendHeight-5) break;
			const auto Col=ChartColour(Legend,C.Accent);
			if (Legend.Ramp)
				for (int J=0; J<6; ++J) P.Rect(Lx+J*2,Ly-10,2,7,FMath::Lerp(Hex(0x283230),Col,J/5.f));
			else P.Rect(Lx,Ly-10,12,7,Col);
			P.Text(Lx+18,Ly,Label,Font,Soft);
			Lx+=Width;
		}
		float ControlY=Y+43+Card->LegendHeight;
		const float Controls=FMath::Min(245.f,(W-40)/FMath::Max(1.f,Card->Chart.Inputs.size()));
		float Cx = X + 28;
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
			C.Button(Base + TEXT("-"), Cx, ControlY, 33, 32, TEXT("−"), EButton::Outline, [Change]{ Change(-1); });
			Hits.Last().OnLeft = [Change]{ Change(-1); };
			Hits.Last().OnRight = [Change]{ Change(1); };
			P.Text(Cx+40, ControlY+19, Label, Font, Ink);
			C.Button(Base + TEXT("+"), Cx+Controls-39, ControlY, 33, 32, TEXT("+"), EButton::Outline,
			         [Change]{ Change(1); });
			Hits.Last().OnLeft = [Change]{ Change(-1); };
			Hits.Last().OnRight = [Change]{ Change(1); };
			Cx += Controls;
		}
		if (!Card->Chart.Inputs.empty()) ControlY+=Ch::ChartInputRow;
		if (!Card->Choices.empty())
		{
			const auto& Ride=Card->Choices[Card->Pick];
			const auto Change=[Menu=&C.Menu,Id](int Dir) {
				auto& S=*Menu->CustomCharts;
				const auto At=S.Shown.Cards.find(Id);
				if (At==S.Shown.Cards.end() || At->second->Choices.empty()) return;
				const auto& A=*At->second;
				S.Selection[Id]=A.Choices[std::clamp(A.Pick+Dir,0,static_cast<int>(A.Choices.size())-1)].Id;
			};
			const float Rx=X+28, Rw=FMath::Min(W-36,430.f);
			const auto Arrow=[&](const TCHAR* Suffix, const TCHAR* Label, float At, int Dir) {
				if (const auto Pick=Card->Pick+Dir; Pick>=0 && Pick<static_cast<int>(Card->Choices.size()))
					C.Button(Key+Suffix,At,ControlY,29,26,Label,EButton::Outline,[Change,Dir]{Change(Dir);});
				else
				{
					P.Border(At,ControlY,29,26,10.f,InkA(.12f));
					P.Text(At+14.5f,ControlY+18,Label,Font,InkA(.30f),EAlign::Centre);
				}
			};
			Arrow(TEXT("_prev"),TEXT("‹"),Rx,1);
			Arrow(TEXT("_next"),TEXT("›"),Rx+Rw-29,-1);
			P.Text(Rx+39,ControlY+18,P.Fit(ToText(Ride.Date+" · "+Ride.Name),Font,Rw-79),Font,Ink);
			ControlY+=33;
		}
		if (!Card->Readouts.empty())
		{
			float Rx=X+28;
			for (const auto& [Label, Value] : Card->Readouts)
			{
				auto Text=P.Fit(ToText(Label+": "+Value),P.Font("Bold",16),
				                (W-38)/static_cast<float>(Card->Readouts.size())-12);
				P.Text(Rx,ControlY+18,Text,P.Font("Bold",16),Ink);
				Rx+=P.Width(Text,P.Font("Bold",16))+20;
			}
			ControlY+=25;
		}
		const float PlotY=ControlY;
		const float Pixel=FMath::Max(.1f,P.S*PixelScale);
		ChartPlot(P,*Card,X,PlotY,C.Accent,Pixel);
		if (State.First && !Card->Plot.Shapes.empty())
		{
			State.First = false;
			UE_LOG(LogTemp, Display, TEXT("Stats chart: first graph in %.1f ms from Stats open, %.1f ms from card entering viewport"),
			       (C.Time-State.Opened)*1000., (C.Time-State.DemandAt)*1000.);
		}
		const auto PeriodNote=ChartPeriod(Card->Chart);
		if (PeriodNote!=EPeriodNote::None)
		{
			const auto Note=IncompletePeriod(*Card,Query.Today,Info && Info->Doc ? Info->Doc->EditableRange() : std::nullopt,
			                                 PeriodNote==EPeriodNote::Month);
			P.Text(X+24,Y+CardH-(Card->Skipped ? 44 : 22),P.Fit(Note,Font,W-48),Font,Muted);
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
	return End;
}

FCustomChartMenu& URideMenu::ChartMenu()
{
	if (!CustomCharts)
	{
		CustomCharts = MakeShared<FCustomChartMenu>();
		const auto Folder = FRideProfile::Folder();
		CustomCharts->Worker = std::make_shared<FWorker>(FPaths::ConvertRelativePathToFull(FPaths::ProjectContentDir()/TEXT("Charts")),
		                                                 Folder/TEXT("Charts"), FRideRecorder::RidesFolder(),
		                                                 Folder/TEXT("chart-index.v1"));
	}
	return *CustomCharts;
}

void URideMenu::ChartFocus(const FString& Key)
{
	auto& S = ChartMenu();
	if (Current != ERideMenuPage::Stats || !bStatsAdvanced)
	{
		S.DeferredFocus = Key;
		return;
	}
	S.DeferredFocus.Reset();
	Focus = Key;
	bKeys = true;
	S.ScrollToFocus = true;
	Invalidate(EInvalidateWidgetReason::Paint);
}

void URideMenu::OpenChartArrange()
{
	auto& S = ChartMenu();
	S.Page = EChartPage::Arrange;
	S.SavedStatsScroll = StatsScroll;
	S.ArrangeScroll = 0;
	S.Message.Reset();
	S.Undo = -1;
	S.Inspect = -1;
	S.SavedLocation = false;
	ChartFocus(TEXT("graph_add"));
}

void URideMenu::BackChartEditor()
{
	auto& S = ChartMenu();
	if (S.Busy()) return;
	if (S.List != EChartList::None)
	{
		if (S.List == EChartList::Route)
		{
			S.List = EChartList::Filter;
			S.OptionsScroll = 0;
			ChartFocus(OptionKey(static_cast<int>(B::EFilter::Route)));
			return;
		}
		S.List = EChartList::None;
		ChartFocus(S.ListFocus);
		return;
	}
	if (S.Dialog != EChartDialog::None)
	{
		S.Dialog = EChartDialog::None;
		ChartFocus(S.DialogFocus);
		return;
	}
	switch (S.Page)
	{
	case EChartPage::Stats: return;
	case EChartPage::Arrange:
		S.Page = EChartPage::Stats;
		S.Undo = -1;
		StatsScroll = S.SavedStatsScroll;
		ChartFocus(TEXT("graph_arrange"));
		return;
	case EChartPage::Hidden:
	case EChartPage::Start:
		ChartFocus(S.Page == EChartPage::Start ? TEXT("graph_add") : TEXT("graph_hidden"));
		S.Page = EChartPage::Arrange;
		return;
	case EChartPage::Builder:
		S.Typing = false;
		if (S.Draft.Dirty())
		{
			S.Dialog = EChartDialog::Discard;
			S.DialogFocus = Focus;
			ChartFocus(TEXT("graph_keep"));
			return;
		}
		break;
	case EChartPage::Broken: break;
	}
	S.Page = S.ReturnPage;
	S.Draft = {};
	S.ClosePreview();
	S.Broken.reset();
	ChartFocus(S.ReturnFocus);
}

void URideMenu::FinishChartAction()
{
	if (!CustomCharts) return;
	auto& S = *CustomCharts;
	const auto Result = S.Collect();
	if (!Result) return;
	const auto [Kind, Status, Id, LayoutFailed] = *Result;
	if (Kind == EAction::Reload)
	{
		if (!S.File(Id))
		{
			S.Dialog = EChartDialog::None;
			S.OriginalState = Live::EOriginal::Missing;
			S.Message = TEXT("The original is gone. Your draft is still here.");
			ChartFocus(TEXT("graph_save_copy"));
			return;
		}
		S.Open(Id, false, S.ReturnPage, S.ReturnFocus);
		ChartFocus(S.Page == EChartPage::Broken ? TEXT("graph_file") : TEXT("graph_name"));
		return;
	}
	if (Status != Fs::EFile::Ok)
	{
		if (Kind == EAction::Replace && Status == Fs::EFile::Conflict)
		{
			if (S.OriginalState == Live::EOriginal::Missing)
			{
				ChartFocus(TEXT("graph_save_copy"));
				return;
			}
			S.Dialog = EChartDialog::Conflict;
			S.DialogFocus = TEXT("graph_save_copy");
			ChartFocus(TEXT("graph_confirm"));
			return;
		}
		S.Dialog = EChartDialog::None;
		S.Message = Status == Fs::EFile::Conflict ? TEXT("The file changed outside the game. Nothing was changed.") :
		            Status == Fs::EFile::Blocked ? TEXT("This layout can’t be changed here.") :
		            Kind == EAction::Delete ? TEXT("Couldn’t move the graph. Its file was kept.") :
		            Kind == EAction::Create || Kind == EAction::Replace ? TEXT("Couldn’t save the graph. Your changes are still here.") :
		            TEXT("Couldn’t save the layout. Try again.");
		if (Kind == EAction::Create || Kind == EAction::Replace) ChartFocus(TEXT("graph_save"));
		else if (Kind == EAction::Delete) ChartFocus(S.DialogFocus);
		return;
	}
	S.Dialog = EChartDialog::None;
	if (Kind == EAction::Create || Kind == EAction::Replace)
	{
		S.Page = S.ReturnPage == EChartPage::Start ? EChartPage::Arrange : S.ReturnPage;
		S.SavedLocation = true;
		S.Pick = Id;
		S.Draft = {};
		S.ClosePreview();
		S.Undo = -1;
		S.Message = LayoutFailed ? TEXT("Graph saved. The layout could not be updated.") : TEXT("Graph saved.");
		ChartFocus(S.Page == EChartPage::Arrange && S.ArrangeAllowed()
		               ? (S.ReturnPage == EChartPage::Start ? CardKey(Id)+TEXT("_open") : S.ReturnFocus)
		               : S.Page == EChartPage::Hidden ? S.ReturnFocus : TEXT("graph_arrange"));
		return;
	}
	if (Kind == EAction::Hide)
	{
		S.Undo = Id;
		if (const auto* Info = S.File(Id)) S.Message = ToText(Info->Title) + TEXT(" hidden.");
		ChartFocus(TEXT("graph_undo"));
	}
	else
	{
		S.Undo = -1;
		if (Kind == EAction::Earlier || Kind == EAction::Later)
			ChartFocus(CardKey(Id)+(Kind == EAction::Earlier ? TEXT("_earlier") : TEXT("_later")));
		else if (Kind == EAction::Undo) ChartFocus(CardKey(Id)+TEXT("_hide"));
		else if (Kind == EAction::Restore || Kind == EAction::Delete)
		{
			S.Message = Kind == EAction::Restore ? TEXT("Graph restored to the end.") :
			            LayoutFailed ? TEXT("Graph moved to Deleted. The layout could not be updated.") :
			            TEXT("Graph moved to Charts / Deleted.");
			ChartFocus(S.Page == EChartPage::Hidden ? TEXT("graph_back") : TEXT("graph_add"));
		}
	}
}

namespace
{
FString RangeLabel(int Days)
{
	for (const auto& R : B::Ranges) if (R.Days == Days) return ToText(std::string(R.Label));
	return FString::Printf(TEXT("Last %d days"),Days);
}
FString Excerpt(const FChartFile& File)
{
	const auto Text = std::string_view(File.BrokenBytes);
	if (!File.Error.Line || Text.empty()) return {};
	const auto At = std::min(File.Error.Bytes.First,Text.size());
	const auto From = At == 0 ? std::string_view::npos : Text.find_last_of("\r\n",At-1);
	const auto To = Text.find_first_of("\r\n",At);
	auto Line = Text.substr(From == std::string_view::npos ? 0 : From+1,
	                       To == std::string_view::npos ? Text.size() : To-(From == std::string_view::npos ? 0 : From+1));
	// A malformed UTF-8 file still has a useful diagnostic; don't feed broken bytes to Slate.
	std::size_t I = 0;
	while (I < Line.size() && I < 180)
	{
		const auto Before = I;
		if (Veloverse::StrictJson::NextCodePoint(Line,I) < 0)
		{
			Line = Line.substr(0,Before);
			break;
		}
	}
	return ToText(std::string(Line.substr(0,I)));
}
FString IncompletePeriod(const FCard& Card, int Today, std::optional<int> Days, bool Monthly)
{
	FString Note;
	const auto Bucket = [Monthly](int D)
	{
		const auto T = FDateTime(1970,1,1)+FTimespan::FromDays(D);
		return D-(Monthly ? T.GetDay()-1 : Ch::Detail::Weekday(D));
	};
	const int Current = Bucket(Today);
	const int Start = Days && *Days ? Today-*Days+1 : Today;
	const int First = Bucket(Start);
	bool HasCurrent = false, HasFirst = false;
	for (const auto& Hit : Card.Plot.Hits)
	{
		const auto& Mark=Card.Plot.Shapes[Hit.Shape];
		const auto& Layer=Card.Chart.Views[Mark.View].Layers[Mark.Layer];
		if (Layer.X<0 || Layer.Stream<0) continue;
		const int Row=Hit.Vertex<0 ? Mark.Row : Mark.Path[Hit.Vertex].Row;
		if (Row<0) continue;
		const double X=Card.Data.Get(Layer.Stream,Layer.X,Row);
		HasCurrent |= X == Current;
		HasFirst |= X == First;
	}
	if (HasCurrent) Note = Monthly ? TEXT("Current month is still in progress.") : TEXT("Current week is still in progress.");
	if (Days && *Days && First != Start && HasFirst)
	{
		if (!Note.IsEmpty()) Note += TEXT("  ");
		Note += Monthly ? TEXT("The first month starts partway through.") : TEXT("The first week starts partway through.");
	}
	return Note;
}
}

bool URideMenu::PaintChartEditor(FPaintContext& C) const
{
	if (!CustomCharts || CustomCharts->Page == EChartPage::Stats) return false;
	auto& S = *CustomCharts;
	auto* M = &C.Menu;
	const auto& P = C.P;
	const float L = FMath::Clamp(C.W*.033f,32.f,64.f), R = C.W-L, W = R-L;
	const auto Body = P.Font("Medium",18.f), Label = P.Font("Bold",17.f), Section = P.Font("Bold",24.f);
	const bool Arranging = S.Page == EChartPage::Arrange;
	const bool Hidden = S.Page == EChartPage::Hidden;
	const bool Start = S.Page == EChartPage::Start;
	const bool Building = S.Page == EChartPage::Builder;
	const bool Broken = S.Page == EChartPage::Broken;
	const bool Partial = Building && S.Draft.Partial();
	const bool Locked = !S.ArrangeAllowed();
	const bool Busy = S.Busy();
	const auto Footer = [&](const FString& Note)
	{
		P.Rect(L,981,W,1,InkA(.17f));
		P.Text(L,1034,TEXT("Arrows / Tab   Move focus      Enter / A   Select      Esc / B   Back"),Body,Muted);
		if (!Note.IsEmpty()) P.Text(L,957,P.Fit(Note,Body,W-32),Body,Soft);
	};
	const auto Button = [&](const FString& Key, float X, float Y, float Width, const FString& Text,
	                       EButton Style, TFunction<void()> On, bool Enabled = true)
	{
		if (Enabled) C.Button(Key,X,Y,Width,46,Text,Style,std::move(On),nullptr,17.f);
		else
		{
			P.Border(X,Y,Width,46,12,InkA(.12f));
			P.Text(X+Width/2,Mid(Y+23,17),Text,P.Font("Medium",17),InkA(.35f),EAlign::Centre);
		}
	};
	const auto Thumb = [&](float X,float Top,float Bottom,float Scroll,float Max)
	{
		if (Max<1) return;
		const float H=Bottom-Top, Grip=FMath::Max(32.f,H*H/(H+Max));
		P.Round(X,Top,4,H,2,InkA(.10f));
		P.Round(X,Top+(H-Grip)*Scroll/Max,4,Grip,2,InkA(.38f));
	};
	const auto GoBackInCharts = [M]{ M->BackChartEditor(); };
	const auto Guide = [&](const TCHAR* Url)
	{
		Button(TEXT("graph_guide"),R-152,145,152,TEXT("Graph guide"),EButton::Outline,
		       [Url]{FPlatformProcess::LaunchURL(Url,nullptr,nullptr);},!Busy);
	};
	C.BackButton(GoBackInCharts);
	const FString Title = Arranging ? TEXT("Stats") : Hidden ? TEXT("Hidden graphs") : Start ? TEXT("Start from") :
	                      Broken ? TEXT("Graph file problem") : Partial ? (S.Draft.Copy ? TEXT("Copy graph") : TEXT("Edit graph")) :
	                      TEXT("Graph builder");
	P.Text(140,90,Title,P.Serif(44),Ink);
	P.Text(R,79,TEXT("Stats  ›  Advanced"),Body,Soft,EAlign::Right);
	auto Q = ChartQuery(C,S);
	auto PushClip = [&](float X,float Y,float Width,float Height)
	{
		P.Out.PushClip(FSlateClippingZone(P.G.ToPaintGeometry(FVector2f(Width*P.S,Height*P.S),
		    FSlateLayoutTransform(FVector2f(X*P.S,Y*P.S)))));
	};
	const auto FinishClip = [&](int First, float Top, float Bottom)
	{
		P.Out.PopClip();
		for (int I=First; I<Hits.Num(); ++I)
		{
			Hits[I].ClipTop = Top;
			Hits[I].ClipBottom = Bottom;
		}
	};

	const auto Open = [M,&S](int Id, bool Copy, EChartPage From, const FString& Key)
	{
		S.Open(Id,Copy,From,Key);
		M->ChartFocus(S.Page == EChartPage::Broken ? TEXT("graph_file") : TEXT("graph_name"));
	};
	const auto ShowLocation = [M,&S](bool BuiltIn)
	{
		S.Location = true;
		FPlatformProcess::ExploreFolder(*(BuiltIn ? FPaths::ConvertRelativePathToFull(FPaths::ProjectContentDir()/TEXT("Charts"))
		                                           : FRideProfile::Folder()/TEXT("Charts")));
		M->Invalidate(EInvalidateWidgetReason::Paint);
	};
	const auto FilePath = [](const FChartFile& File)
	{
		return (File.BuiltIn ? FPaths::ConvertRelativePathToFull(FPaths::ProjectContentDir()/TEXT("Charts"))
		                     : FRideProfile::Folder()/TEXT("Charts")) / ToText(File.Name);
	};
	const auto Delete = [M,&S](int Id, const FString& Key)
	{
		if (S.Busy() || !S.ArrangeAllowed() || !S.File(Id)) return;
		S.DeleteFile = S.Shown.Files.at(Id);
		S.Dialog = EChartDialog::Delete;
		S.DialogFocus = Key;
		M->ChartFocus(TEXT("graph_keep"));
	};

	const auto DrawPreview = [&](int Id, float X,float Y,float Width,float H, const FString& Header,bool ForDraft)
	{
		C.Panel(X,Y,Width,H);
		const auto At = S.Shown.Cards.find(Id);
		const auto Picture = ForDraft ? S.LastPreview : At == S.Shown.Cards.end() ? nullptr : At->second;
		const auto* Card = Picture.get();
		P.Text(X+27,Y+45,P.Fit(Header,Section,Width-212),Section,Ink);
		P.Text(X+Width-27,Y+43,ForDraft ? TEXT("Live preview") : TEXT("Original graph"),Body,Muted,EAlign::Right);
		const auto State = Live::PreviewState(Card != nullptr,S.Shown.NoRides,
		    Card && Card->Data.HasData && !Card->Plot.Shapes.empty());
		if (State != Live::EPreview::Plot || (Card && !Card->Problem.empty()))
		{
			const FString Text = Card && !Card->Problem.empty() ? ToText(Card->Problem) :
			    State == Live::EPreview::NoRides ? TEXT("No rides yet. Save a ride to see it here.") :
			    State == Live::EPreview::Loading ? TEXT("Loading preview…") :
			    !Card->Chart.Empty.empty() ? ToText(Card->Chart.Empty) :
			    ForDraft ? TEXT("No rides match. Try a wider date range or another filter.") :
			    TEXT("No rides match this graph.");
			P.Text(X+Width/2,Y+H/2,P.Fit(Text,Body,Width-56),Body,Muted,EAlign::Centre);
			return;
		}
		float Cy = Y+62;
		if (!Card->Choices.empty())
		{
			const auto Change = [M,&S,Id,Card=Picture](int Dir)
			{
				const int Row = std::clamp(Card->Pick+Dir,0,static_cast<int>(Card->Choices.size()-1));
				S.Selection[Id] = Card->Choices[Row].Id;
				S.WorkGate.Invalidate();
				M->Invalidate(EInvalidateWidgetReason::Paint);
			};
			const auto& Ride = Card->Choices[Card->Pick];
			Button(TEXT("graph_preview_prev"),X+27,Cy,42,TEXT("‹"),EButton::Outline,[Change]{Change(1);});
			const auto RideText = P.Fit(ToText(Ride.Date+" · "+Ride.Name),Body,Width-156);
			P.Text(X+83,Cy+27,RideText,Body,Soft);
			Button(TEXT("graph_preview_next"),X+97+P.Width(RideText,Body),Cy,42,TEXT("›"),EButton::Outline,[Change]{Change(-1);});
			Cy += 50;
		}
		if (!Card->Chart.Inputs.empty())
		{
			const float Cell = (Width-54)/static_cast<float>(Card->Chart.Inputs.size());
			float AtX = X+27;
			for (const auto& Input : Card->Chart.Inputs)
			{
				auto& Values = S.Inputs[Id];
				const auto It = Values.find(Input.Id);
				const double Value = It == Values.end() ? Input.Default : It->second;
				const FString Base = TEXT("graph_preview_")+ToText(Input.Id);
				const auto Change = [&S,Id,Input,Value](int Dir)
				{
					const double Step = Input.DayScope || (Ch::Whole(Input.Min) && Ch::Whole(Input.Max) && Ch::Whole(Input.Default))
						? 1. : (Input.Max-Input.Min)/48.;
					S.Inputs[Id][Input.Id] = std::clamp(Value+Dir*Step,Input.Min,Input.Max);
					S.WorkGate.Invalidate();
				};
				Button(Base+TEXT("_minus"),AtX,Cy,42,TEXT("−"),EButton::Outline,[Change]{Change(-1);});
				P.Text(AtX+49,Cy+27,P.Fit(ToText(Input.Label)+FString::Printf(TEXT("  %.4g"),Value),Body,Cell-99),Body,Soft);
				Button(Base+TEXT("_plus"),AtX+Cell-48,Cy,42,TEXT("+"),EButton::Outline,[Change]{Change(1);});
				AtX += Cell;
			}
			Cy += 50;
		}
		for (const auto& [Name, Value] : Card->Readouts)
		{
			P.Text(X+28,Cy+15,P.Fit(ToText(Name+": "+Value),Body,Width-56),Body,Soft);
			Cy += 22;
			if (Cy >= Y+168) break;
		}
		const auto LegendFont = P.Font("Medium",16);
		float Lx = X+28, Ly = Cy+16;
		for (const auto& Legend : Card->Plot.Legend)
		{
			if (Legend.Guide || Legend.Text.empty()) continue;
			const auto Text = P.Fit(ToText(Legend.Text),LegendFont,225);
			const float Span = P.Width(Text,LegendFont)+32;
			if (Lx+Span > X+Width-22) { Lx=X+28; Ly+=22; }
			if (Ly > Cy+42) break;
			P.Rect(Lx,Ly-8,13,6,ChartColour(Legend,C.Accent));
			P.Text(Lx+19,Ly,Text,LegendFont,Soft);
			Lx += Span;
		}
		const float PlotY = Ly+8;
		PushClip(X,Y+54,Width,H-54-(ChartPeriod(Card->Chart)!=EPeriodNote::None ? 37.f : 10.f));
		ChartPlot(P,*Card,X,PlotY,C.Accent,FMath::Max(.1f,P.S*PixelScale));
		P.Out.PopClip();
		const auto* Info = S.File(Id);
		const auto PeriodNote=ChartPeriod(Card->Chart);
		if (PeriodNote!=EPeriodNote::None)
		{
			const auto Days = ForDraft ? (S.Draft.Simple ? std::optional<int>(S.Draft.Simple->Days) : S.Draft.Range) :
			                  Info && Info->Doc ? Info->Doc->EditableRange() : std::nullopt;
			const bool Monthly=PeriodNote==EPeriodNote::Month;
			const auto Note = IncompletePeriod(*Card,Q.Today,Days,Monthly);
			P.Text(X+27,Y+H-22,P.Fit(Note,Body,Width-54),Body,Muted);
		}
	};

	if (Arranging || Hidden)
	{
		const auto& Items = Hidden ? S.Shown.Hidden : S.Shown.Order;
		const float Top = 217, Bottom = 962;
		Footer({});
		P.Text(L,163,Hidden ? TEXT("Restore a graph to show it again") : TEXT("More ways to see your rides"),Section,Ink);
		const FString Notice = S.Shown.Layout == Fs::ELayout::Newer ? TEXT("This layout needs a newer game. Arranging is off.") :
		                       Locked && S.Shown.Ready ? TEXT("The layout couldn’t be read. Arranging is off.") :
		                       Hidden ? TEXT("Restored graphs go to the end of your list.") :
		                       TEXT("Earlier and Later follow the numbers. Each graph has its own date range.");
		P.Text(L,191,Notice,Body,Soft);
		if (Arranging)
		{
			Button(TEXT("graph_add"),R-472,145,143,TEXT("Add graph"),EButton::Primary,[M,&S]
			{
				S.Page=EChartPage::Start; S.Pick=-1; S.PickerScroll=0; S.Message.Reset(); S.Location=false; S.SavedLocation=false;
				M->ChartFocus(PickerKey(-1));
			}, !Busy);
			Button(TEXT("graph_hidden"),R-313,145,196,FString::Printf(TEXT("Hidden graphs (%d)"),static_cast<int>(S.Shown.Hidden.size())),
			       EButton::Outline,[M,&S]{ S.Page=EChartPage::Hidden; S.HiddenScroll=0; S.Message.Reset(); M->ChartFocus(TEXT("graph_back")); },!Busy);
		}
		Button(TEXT("graph_back"),R-101,145,101,Hidden ? TEXT("Back") : TEXT("Done"),EButton::Outline,GoBackInCharts,!Busy);
		const float CardH = Hidden ? 104 : 344, Pitch = CardH+23;
		float& Scroll = Hidden ? S.HiddenScroll : S.ArrangeScroll;
		S.EditorScrollMax = FMath::Max(0.f,static_cast<float>((Items.size()+1)/2)*Pitch-(Bottom-Top));
		Scroll = FMath::Clamp(Scroll,0.f,S.EditorScrollMax);
		const float Col = (W-24)*.5f;
		Q.Width = FMath::FloorToInt(Col);
		Q.Height = static_cast<int>(CardH);
		Q.Arrange = true;
		const int FirstHit = Hits.Num();
		PushClip(L-6,Top,W+12,Bottom-Top);
		for (int CardIndex=0; CardIndex<static_cast<int>(Items.size()); ++CardIndex)
		{
			const int Id = Items[CardIndex];
			const auto* Info = S.File(Id);
			if (!Info) continue;
			const float X = L+(CardIndex%2)*(Col+24), Y = Top+(CardIndex/2)*Pitch-Scroll;
			const bool InView = Y+CardH>Top && Y<Bottom;
			const bool Local = !Info->BuiltIn;
			const auto Key = CardKey(Id);
			const auto Edits = [&, Id, Key](const FString& Tail, float X0, float Width, const FString& Text,
			                               TFunction<void()> F, bool Enabled)
			{
				const FString HitKey = Key+Tail;
				if (InView) Button(HitKey,X0,Y+19,Width,Text,EButton::Outline,std::move(F),Enabled);
				else if (Enabled) C.Hit(HitKey,X0,Y+19,Width,46).OnClick = std::move(F);
			};
			const float EditW = !Info->Doc ? 91 : Local ? 65 : 136;
			const float ActionW = (Hidden ? 84 : 82+73+61) + EditW+8 + (Local ? 83 : 0);
			float Btn = X+Col-ActionW-21;
			if (InView)
			{
				C.Panel(X,Y,Col,CardH);
				if (!Hidden)
				{
					P.Border(X+20,Y+23,30,30,8,InkA(.19f));
					P.Text(X+35,Y+43,FString::FromInt(CardIndex+1),Body,Soft,EAlign::Centre);
				}
				const float Tx = X+(Hidden ? 24 : 64);
				P.Text(Tx,Y+40,P.Fit(ToText(Info->Title),Section,Btn-Tx-17),Section,Ink);
				P.Text(Tx,Y+65,Local ? TEXT("My graph") : TEXT("Built-in"),Body,Muted);
			}
			if (!Hidden)
			{
				Edits(TEXT("_earlier"),Btn,74,TEXT("Earlier"),[&S,Id]{ S.Queue(EAction::Earlier,Id); },!Busy && !Locked && CardIndex>0);
				Btn += 82;
				Edits(TEXT("_later"),Btn,65,TEXT("Later"),[&S,Id]{ S.Queue(EAction::Later,Id); },
				      !Busy && !Locked && CardIndex+1<static_cast<int>(Items.size()));
				Btn += 73;
			}
			Edits(TEXT("_open"),Btn,EditW,!Info->Doc ? TEXT("File error") : Local ? TEXT("Edit") : TEXT("Make a copy"),
			      [Open,Id,Local,Hidden,Key]{Open(Id,!Local,Hidden ? EChartPage::Hidden : EChartPage::Arrange,Key+TEXT("_open"));},!Busy);
			Btn += EditW+8;
			Edits(Hidden ? TEXT("_restore") : TEXT("_hide"),Btn,Hidden ? 84 : 61,Hidden ? TEXT("Restore") : TEXT("Hide"),
			      [&S,Id,Hidden]{ S.Queue(Hidden ? EAction::Restore : EAction::Hide,Id); },!Busy && !Locked);
			Btn += Hidden ? 92 : 69;
			if (Local) Edits(TEXT("_delete"),Btn,75,TEXT("Delete"),[Delete,Id,Key]{Delete(Id,Key+TEXT("_delete"));},!Busy && !Locked);
			if (Hidden || !InView) continue;
			Q.Visible.push_back(Id);
			const auto It = S.Shown.Cards.find(Id);
			if (It == S.Shown.Cards.end() || !It->second->Problem.empty() || !It->second->Data.HasData)
			{
				const auto Text = !Info->Doc ? TEXT("This graph file has a problem.") :
				                  It == S.Shown.Cards.end() ? (S.Shown.NoRides ? TEXT("No rides yet. Save a ride to see it here.") : TEXT("Loading graph…")) :
				                  It->second->Problem.empty() ? (S.Shown.NoRides ? TEXT("No rides yet. Save a ride to see it here.") : TEXT("No rides match this graph.")) : ToText(It->second->Problem);
				P.Text(X+Col*.5f,Y+190,P.Fit(Text,Body,Col-54),Body,Muted,EAlign::Centre);
			}
			else
			{
				const auto& Card = *It->second;
				float X0=X+24;
				for (const auto& Legend : Card.Plot.Legend)
				{
					if (Legend.Text.empty() || Legend.Guide) continue;
					auto Text=P.Fit(ToText(Legend.Text),Label,163);
					if (X0+P.Width(Text,Label)+30 > X+Col-32) break;
					P.Rect(X0,Y+84,11,6,ChartColour(Legend,C.Accent));
					P.Text(X0+16,Y+92,Text,Label,Soft);
					X0+=P.Width(Text,Label)+29;
				}
				ChartPlot(P,Card,X,Y+103,C.Accent,FMath::Max(.1f,P.S*PixelScale));
				const auto PeriodNote=ChartPeriod(Card.Chart);
				if (PeriodNote!=EPeriodNote::None)
				{
					const auto Note=IncompletePeriod(Card,Q.Today,Info->Doc ? Info->Doc->EditableRange() : std::nullopt,
					                                 PeriodNote==EPeriodNote::Month);
					const auto NoteFont=P.Font("Medium",16);
					P.Text(X+24,Y+CardH-13,P.Fit(Note,NoteFont,Col-48),NoteFont,Muted);
				}
			}
		}
		FinishClip(FirstHit,Top,Bottom);
		Thumb(R+9,Top,Bottom,Scroll,S.EditorScrollMax);
		if (!Busy && Items.empty())
			P.Text(L+25,290,Hidden ? TEXT("No hidden graphs.") : S.Shown.Ready ? TEXT("No graphs shown.") : TEXT("Loading graphs…"),Body,Muted);
		if (S.Undo >= 0 && Arranging)
			Button(TEXT("graph_undo"),R-105,997,105,TEXT("Undo"),EButton::Primary,[&S]{S.Queue(EAction::Undo,S.Undo);},!Busy && !Locked);
		if (S.SavedLocation && S.File(S.Pick) && !Hidden && !S.File(S.Pick)->BuiltIn)
			Button(TEXT("graph_saved_location"),R-329,997,204,TEXT("Show file location"),EButton::Outline,[ShowLocation]{ShowLocation(false);},!Busy);
		P.Text(L+650,1034,P.Fit(Busy ? TEXT("Saving…") : S.Location && S.File(S.Pick) ? FilePath(*S.File(S.Pick)) : S.Message,
		                       Body,FMath::Max(100.f,W-990)),Body,Soft);
	}
	else if (Start)
	{
		Footer({});
		P.Text(L,163,TEXT("Choose a starting point"),Section,Ink);
		P.Text(L,191,TEXT("Start fresh, or make a copy. The original graph won’t change."),Body,Soft);
		const float X = L+510, Y = 232, Width = R-X, H = 639;
		C.Panel(L,Y,480,698);
		const float Top = Y+61, Bottom = Y+676;
		const int FirstHit = Hits.Num();
		P.Text(L+26,Y+37,TEXT("Graphs"),Section,Ink);
		S.EditorScrollMax = FMath::Max(0.f,static_cast<float>(S.Shown.Files.size()+1)*55+7-(Bottom-Top));
		S.PickerScroll = FMath::Clamp(S.PickerScroll,0.f,S.EditorScrollMax);
		float Ry = Top+7-S.PickerScroll;
		PushClip(L+12,Top,456,Bottom-Top);
		const auto Row = [&](int Id, const FString& Text)
		{
			const auto Key = PickerKey(Id);
			const auto Select = [M,&S,Id,Key]{ S.WorkGate.Invalidate(); S.Pick=Id; M->ChartFocus(Key); };
			if (Ry+47>Top && Ry<Bottom)
				Button(Key,L+26,Ry,427,P.Fit(Text,Body,393),S.Pick==Id ? EButton::Primary : EButton::Outline,Select);
			else C.Hit(Key,L+26,Ry,427,46).OnClick = Select;
			Ry+=55;
		};
		Row(-1,TEXT("New graph"));
		for (const auto& [Id, Info] : S.Shown.Files)
			Row(Id,ToText(Info->Title)+(Info->Doc ? TEXT("") : TEXT("  ·  File error")));
		FinishClip(FirstHit,Top,Bottom);
		Thumb(L+464,Top,Bottom,S.PickerScroll,S.EditorScrollMax);
		const auto* Info = S.File(S.Pick);
		if (Info && Info->Doc)
		{
			Q.Visible.push_back(Info->Id);
			DrawPreview(Info->Id,X,Y,Width,H,ToText(Info->Title),false);
		}
		else
		{
			C.Panel(X,Y,Width,H);
			P.Text(X+27,Y+44,Info ? ToText(Info->Title) : FString(TEXT("New graph")),Section,Ink);
			P.Text(X+27,Y+81,Info ? TEXT("This graph file has a problem. See the file details before making a copy.") :
			       TEXT("Start with weekly distance, then choose what you want to see."),Body,Soft);
		}
		Q.Width = FMath::FloorToInt(Width);
		Q.Height = static_cast<int>(H);
		Q.PreviewPanel = true;
		Button(TEXT("graph_cancel"),R-334,997,111,TEXT("Cancel"),EButton::Outline,GoBackInCharts);
		Button(TEXT("graph_use"),R-205,997,205,!Info ? TEXT("Build graph") : Info->Doc ? TEXT("Use a copy") : TEXT("See file error"),
		       EButton::Primary,[Open,Id=S.Pick]{ Open(Id,Id>=0,EChartPage::Start,PickerKey(Id)); });
	}
	else if (Building)
	{
		Guide(TEXT("https://veloverse.app/charts.html"));
		const float FormW = 519, Px = L+FormW+25, Pw = R-Px;
		const float Top = Partial ? 342 : 232, H = Partial ? 567 : 677;
		P.Text(L,163,Partial ? (S.Draft.Copy ? TEXT("Edit a copy") : TEXT("Edit a graph")) : TEXT("Build a graph"),Section,Ink);
		P.Text(L,191,Partial ? FString(TEXT("From “"))+ToText(S.Draft.Original->Title)+TEXT("”") :
		       TEXT("Pick what to see. The preview updates as you go."),Body,Soft);
		if (Partial)
		{
			P.Round(L,232,W,86,12,C.Accent.CopyWithNewOpacity(.08f));
			P.Border(L,232,W,86,12,C.Accent.CopyWithNewOpacity(.40f));
			P.Text(L+22,267,S.Draft.Range ? TEXT("You can change the name and date range.") : TEXT("You can change the name."),
			       Section,C.Accent);
			P.Text(L+22,295,TEXT("The rest of this graph stays as it is. You can edit its setup in the file after saving."),Body,Soft);
		}
		C.Panel(L,Top,FormW,H);
		P.Text(L+27,Top+45,TEXT("Graph settings"),Section,Ink);
		float Ry = Top+70;
		const auto Field = [&](const FString& Key,const FString& Name,const FString& Value,TFunction<void()> Click,bool Arrow)
		{
			P.Text(L+27,Ry+15,Name,Label,Soft);
			P.Round(L+27,Ry+25,FormW-54,46,10,InkA(.035f));
			P.Border(L+27,Ry+25,FormW-54,46,10,InkA(C.Hot(Key) ? .45f : .26f));
			const auto Display = P.Fit(Value,Body,FormW-118);
			const bool Selected = Key==TEXT("graph_name") && S.Typing && S.SelectName;
			if (Selected)
				P.Round(L+42,Ry+32,P.Width(Display,Body)+8,32,4,C.Accent.CopyWithNewOpacity(.35f));
			P.Text(L+46,Ry+54,Display,Body,Ink);
			if (Arrow) P.Text(L+FormW-44,Ry+55,TEXT("›"),Section,Soft,EAlign::Right);
			C.Ring(Key,L+27,Ry+25,FormW-54,46,10);
			if (!Busy) C.Hit(Key,L+27,Ry+25,FormW-54,46).OnClick=std::move(Click);
			Ry+=82;
		};
		const auto Choose = [M,&S](EChartList List, const FString& Key, int Selected)
		{
			S.List = List; S.ListFocus=Key; S.OptionsScroll=0; S.Typing=false;
			M->ChartFocus(OptionKey(Selected));
		};
		Field(TEXT("graph_name"),TEXT("Graph name"),S.Typing && !S.SelectName ? (S.Draft.Name+TEXT("│")) : S.Draft.Title(),[M,&S]{
			S.Typing=true; S.SelectName=false; M->ChartFocus(TEXT("graph_name"));
		},false);
		if (S.Draft.Simple)
		{
			const auto& D = *S.Draft.Simple;
			Field(TEXT("graph_metric"),TEXT("What to show"),ToText(std::string(B::Choice(B::Metrics,D.Metric)->Label)),
			      [Choose,Id=D.Metric]{Choose(EChartList::Metric,TEXT("graph_metric"),static_cast<int>(Id));},true);
			Field(TEXT("graph_group"),TEXT("Group by"),ToText(std::string(B::Choice(B::Groups,D.Group)->Label)),
			      [Choose,Id=D.Group]{Choose(EChartList::Group,TEXT("graph_group"),static_cast<int>(Id));},true);
			Field(TEXT("graph_kind"),TEXT("Chart type"),ToText(std::string(B::Choice(B::Kinds,D.Kind)->Label)),
			      [Choose,Id=D.Kind]{Choose(EChartList::Kind,TEXT("graph_kind"),static_cast<int>(Id));},true);
		}
		if (S.Draft.Simple || S.Draft.Range)
		{
			const int Days = S.Draft.Simple ? S.Draft.Simple->Days : *S.Draft.Range;
			Field(TEXT("graph_range"),TEXT("Date range"),RangeLabel(Days),
			      [Choose,Days]{Choose(EChartList::Range,TEXT("graph_range"),Days);},true);
		}
		if (S.Draft.Simple)
		{
			const auto& D = *S.Draft.Simple;
			Field(TEXT("graph_filter"),TEXT("Include rides"),D.Filter == B::EFilter::Route ? ToText(D.Route) :
			      ToText(std::string(B::Choice(B::Filters,D.Filter)->Label)),
			      [Choose,Id=D.Filter]{Choose(EChartList::Filter,TEXT("graph_filter"),static_cast<int>(Id));},true);
			if (B::AllowsSmoothing(D.Kind))
				Field(TEXT("graph_smooth"),TEXT("Smooth line"),ToText(std::string(B::Smoothing[D.Smooth].Label)),
				      [Choose,On=D.Smooth]{Choose(EChartList::Smooth,TEXT("graph_smooth"),On);},true);
		}
		else
		{
			P.Rect(L+27,Ry+10,FormW-54,1,InkA(.14f));
			P.Text(L+27,Ry+43,TEXT("Kept as-is"),Section,Ink);
			P.Wrap(L+27,Ry+73,FormW-54,23,TEXT("The chart type, data and any extra settings in the file."),Body,Soft,3);
			P.Text(L+27,Ry+153,TEXT("Graph file"),Section,Ink);
			P.Text(L+27,Ry+182,P.Fit(S.Draft.NewFile() ? TEXT("Saved to Charts as a new file.") :
			       ToText(S.Draft.Original->Name),Body,FormW-54),Body,Soft);
		}
		if (!S.Preview.empty())
		{
			Q.Preview = S.Preview;
			Q.Visible.push_back(PreviewId);
		}
		Q.Width=FMath::FloorToInt(Pw);
		Q.Height=static_cast<int>(H);
		Q.PreviewPanel = true;
		DrawPreview(PreviewId,Px,Top,Pw,H,S.Draft.Title(),true);
		Footer(Busy ? TEXT("Saving…") : !S.Message.IsEmpty() ? S.Message : S.OriginalState == Live::EOriginal::Missing ?
		       TEXT("The original file is gone. You can save your draft as a new graph.") :
		       S.OriginalState == Live::EOriginal::Changed ?
		       TEXT("The file changed outside the game. Your draft is still here.") :
		       S.Typing ? (Partial ? TEXT("Type a name for this graph.") : TEXT("Type a name, or leave it blank for an automatic name.")) :
		       S.Preview.empty() ? TEXT("Choose a short name for this graph.") : FString());
		Button(TEXT("graph_cancel"),R-297,997,110,TEXT("Cancel"),EButton::Outline,GoBackInCharts,!Busy);
		if (S.OriginalState == Live::EOriginal::Current) Button(TEXT("graph_save"),R-174,997,174,S.Draft.Copy ? TEXT("Save copy") : TEXT("Save graph"),EButton::Primary,[&S]{
			S.Typing=false;
			S.Queue(S.Draft.NewFile() ? EAction::Create : EAction::Replace,S.Draft.Id(),S.Preview,
			        S.Draft.Original ? std::string(S.Draft.Original->Bytes()) : std::string{});
		},!Busy && !S.Preview.empty());
		if (S.OriginalState != Live::EOriginal::Current)
		{
			Button(TEXT("graph_save_copy"),R-174,997,174,TEXT("Save a copy"),EButton::Primary,
			       [&S]{S.Typing=false; S.Queue(EAction::Create,S.Draft.Id(),S.Preview);},!Busy && !S.Preview.empty());
			if (S.OriginalState == Live::EOriginal::Changed)
				Button(TEXT("graph_review_change"),R-476,997,161,TEXT("Review change"),EButton::Outline,[M,&S]{
					S.Typing=false; S.Dialog=EChartDialog::Conflict;
					S.DialogFocus=TEXT("graph_review_change"); M->ChartFocus(TEXT("graph_confirm"));
				},!Busy);
		}
	}
	else if (Broken && S.Broken)
	{
		Guide(TEXT("https://veloverse.app/charts.html#file-problems"));
		const auto* Found = S.File(S.Broken->Id);
		const auto& File = Found ? *Found : *S.Broken;
		Footer({});
		P.Text(L,163,!Found ? TEXT("This graph file was removed.") :
		       File.Doc ? TEXT("This graph file is ready to open.") : TEXT("This graph needs a change in its file."),Section,Ink);
		P.Text(L,191,TEXT("The game hasn’t changed the file."),Body,Soft);
		C.Panel(L,232,W,428);
		P.Text(L+27,281,P.Fit(ToText(File.Name),Section,W-54),Section,Ink);
		if (Found && File.Error.Line)
			P.Text(L+27,327,FString::Printf(TEXT("Line %d, column %d"),static_cast<int>(File.Error.Line),
			       static_cast<int>(File.Error.Column)),Label,C.Accent);
		if (Found) P.Wrap(L+27,366,W-54,24,ToText(File.Error.Reason),Body,Ink,2);
		const auto Source = Found ? Excerpt(File) : FString();
		if (!Source.IsEmpty())
		{
			P.Round(L+27,411,W-54,55,10,InkA(.045f));
			P.Text(L+44,444,P.Fit(Source,Body,W-84),Body,Soft);
		}
		Button(TEXT("graph_file"),L+27,507,224,TEXT("Show file location"),EButton::Primary,
		       [ShowLocation,Built=File.BuiltIn]{ShowLocation(Built);});
		if (Found && File.Doc)
			Button(TEXT("graph_reopen"),L+271,507,174,TEXT("Open graph"),EButton::Outline,
			       [Open,Id=File.Id,Copy=S.Draft.Copy,From=S.ReturnPage,Return=S.ReturnFocus]{Open(Id,Copy,From,Return);});
		if (S.Location) P.Wrap(L+27,594,W-54,23,FilePath(File),Body,Soft);
		Button(TEXT("graph_cancel"),R-126,997,126,TEXT("Back"),EButton::Outline,GoBackInCharts);
	}
	S.Request(std::move(Q),C.Time);

	if (S.Dialog != EChartDialog::None)
	{
		Hits.Reset();
		P.Rect(0,0,C.W,1080,Hex(0x080B0A,.70f));
		const float X=C.W*.5f-350,Y=360;
		C.Panel(X,Y,700,264,16,1.f);
		const bool Removing = S.Dialog == EChartDialog::Delete;
		const bool Conflict = S.Dialog == EChartDialog::Conflict;
		P.Text(X+27,Y+52,Removing ? TEXT("Delete graph?") : Conflict ? TEXT("Graph changed outside the game") :
		       TEXT("Discard changes?"),P.Font("Bold",29),Ink);
		const auto Detail = Removing && S.DeleteFile ? P.Fit(ToText(S.DeleteFile->Title),Body,645)+TEXT("\nMove this file to Charts / Deleted?") :
		                    Conflict ? FString(TEXT("Reload discards your draft and opens the current file. Save a copy keeps both.")) :
		                    FString(TEXT("Your changes haven’t been saved."));
		P.Wrap(X+27,Y+91,646,25,Detail,Body,Soft,3);
		Button(Conflict ? TEXT("graph_reload") : TEXT("graph_keep"),X+289,Y+178,184,
		       Removing ? TEXT("Keep graph") : Conflict ? TEXT("Reload") : TEXT("Keep editing"),EButton::Outline,
		       [M,&S,Conflict]{ if (Conflict) S.Queue(EAction::Reload,S.Draft.Id()); else M->BackChartEditor(); },!Busy);
		Button(TEXT("graph_confirm"),X+488,Y+178,184,Removing ? TEXT("Delete") : Conflict ? TEXT("Save a copy") :
		       TEXT("Discard"),Removing ? EButton::Outline : EButton::Primary,[M,&S,Removing,Conflict]{
			if (Removing && S.DeleteFile)
				S.Queue(EAction::Delete,S.DeleteFile->Id,{},std::string(S.DeleteFile->Bytes()));
			else if (Conflict) S.Queue(EAction::Create,S.Draft.Id(),S.Preview);
			else
			{
				S.Dialog=EChartDialog::None; S.Page=S.ReturnPage; S.ClosePreview(); S.Draft={}; M->ChartFocus(S.ReturnFocus);
			}
		},!Busy && (!Conflict || !S.Preview.empty()));
	}
	else if (S.List != EChartList::None)
	{
		Hits.Reset();
		P.Rect(0,0,C.W,1080,Hex(0x080B0A,.70f));
		const bool Metric=S.List == EChartList::Metric;
		const bool Routes=S.List == EChartList::Route;
		const float Width=Metric ? 1124 : 692, X=(C.W-Width)/2,Y=225;
		const float ModalH=Metric ? 491 : Routes ? 554 : 517;
		C.Panel(X,Y,Width,ModalH,16,1.f);
		const FString Heading=Metric ? TEXT("What to show") : S.List==EChartList::Group ? TEXT("Group by") :
		    S.List==EChartList::Kind ? TEXT("Chart type") : S.List==EChartList::Range ? TEXT("Date range") :
		    Routes ? TEXT("One route") : S.List==EChartList::Filter ? TEXT("Include rides") : TEXT("Smooth line");
		P.Text(X+27,Y+48,Heading,Section,Ink);
		P.Text(X+27,Y+77,Metric ? TEXT("Choose one measurement for this graph.") :
		       Routes ? TEXT("Choose a route from your ride history.") :
		       S.List==EChartList::Smooth ? TEXT("Uses the last 3 groups with rides; starts at the third.") :
		       TEXT("Choose one option."),Body,Soft);
		Button(TEXT("graph_list_back"),X+Width-119,Y+24,91,TEXT("Back"),EButton::Outline,GoBackInCharts);
		const auto End = [M,&S] { S.List=EChartList::None; S.RefreshDraft(); M->ChartFocus(S.ListFocus); };
		const auto Option = [&](int Id,float X0,float Y0,float RowW,std::string_view Text,bool On,TFunction<void()> Select,
		                        bool Enabled=true,bool Draw=true)
		{
			const auto Key=OptionKey(Id);
			if (!Draw)
			{
				if (Enabled) C.Hit(Key,X0,Y0,RowW,46).OnClick=std::move(Select);
				return;
			}
			P.Round(X0,Y0,RowW,46,10,On ? C.Accent.CopyWithNewOpacity(.14f) : InkA(C.Hot(Key) ? .09f : .015f));
			P.Border(X0,Y0,RowW,46,10,On ? C.Accent : InkA(.24f));
			const float TextX=X0+(On ? 51 : 19);
			if (On) P.Text(X0+19,Y0+30,TEXT("✓"),Section,C.Accent);
			P.Text(TextX,Y0+30,P.Fit(ToText(std::string(Text)),Body,RowW-(TextX-X0)-15),Body,Enabled ? Ink : Muted);
			C.Ring(Key,X0,Y0,RowW,46,10);
			if (Enabled) C.Hit(Key,X0,Y0,RowW,46).OnClick=std::move(Select);
		};
		if (Metric)
		{
			std::string_view Group;
			float X0=X+28-362, RowY=0;
			for (const auto& A : B::Metrics)
			{
				if (Group!=A.Heading)
				{
					Group=A.Heading; X0+=362; RowY=Y+143;
					P.Text(X0,Y+125,ToText(std::string(Group)),P.Font("Bold",20),Soft);
				}
				Option(static_cast<int>(A.Id),X0,RowY,343,A.Label,S.Draft.Simple->Metric==A.Id,
				       [&S,Id=A.Id,End]{S.Draft.Simple->Metric=Id; End();});
				RowY+=55;
			}
		}
		else
		{
			const float Top=Y+103, Bottom=Y+ModalH-62;
			const int First=Hits.Num();
			S.OptionScrollMax=Routes ? FMath::Max(0.f,static_cast<float>(S.Shown.Routes.size())*53-(Bottom-Top-8)) : 0.f;
			S.OptionsScroll=FMath::Clamp(S.OptionsScroll,0.f,S.OptionScrollMax);
			float RowY=Top+7-S.OptionsScroll;
			PushClip(X+14,Top,Width-28,Bottom-Top);
			const auto Row = [&](int Id,std::string_view Text,bool On,TFunction<void()> Select,bool Enabled=true)
			{
				Option(Id,X+27,RowY,Width-54,Text,On,std::move(Select),Enabled,RowY+46>Top && RowY<Bottom);
				RowY+=53;
			};
			const auto* D=S.Draft.Simple ? &*S.Draft.Simple : nullptr;
			switch (S.List)
			{
			case EChartList::Group:
				for (const auto& A : B::Groups)
					Row(static_cast<int>(A.Id),A.Label,D->Group==A.Id,[&S,Id=A.Id,End]{B::SetGroup(*S.Draft.Simple,Id); End();});
				break;
			case EChartList::Kind:
				for (const auto& A : B::Kinds)
					if (B::Choice(B::Groups,D->Group)->Allows(A.Id))
						Row(static_cast<int>(A.Id),A.Label,D->Kind==A.Id,[&S,Id=A.Id,End]{B::SetKind(*S.Draft.Simple,Id); End();});
				break;
			case EChartList::Range:
			{
				const int Days=D ? D->Days : *S.Draft.Range;
				const auto Change=[&S,End](int DaysNew){
					if (S.Draft.Simple) S.Draft.Simple->Days=DaysNew; else S.Draft.Range=DaysNew;
					End();
				};
				for (const auto& A : B::Ranges)
					Row(A.Days,A.Label,Days==A.Days,[Change,V=A.Days]{Change(V);});
				if (!D)
				{
					const int Original=*S.Draft.Original->Doc->EditableRange();
					if (!B::DetailBuilder::StandardRange(Original))
						Row(Original,ToUtf8(RangeLabel(Original)),Days==Original,[Change,Original]{Change(Original);});
				}
				break;
			}
			case EChartList::Filter:
				for (const auto& A : B::Filters)
					Row(static_cast<int>(A.Id),A.Label,D->Filter==A.Id,[M,&S,Id=A.Id,End]{
						if (Id!=B::EFilter::Route) {B::SetFilter(*S.Draft.Simple,Id); End(); return;}
						S.List=EChartList::Route; S.OptionsScroll=0;
						const auto At=std::find(S.Shown.Routes.begin(),S.Shown.Routes.end(),S.Draft.Simple->Route);
						M->ChartFocus(OptionKey(At==S.Shown.Routes.end() ? 0 : static_cast<int>(At-S.Shown.Routes.begin())));
					},A.Id!=B::EFilter::Route || !S.Shown.Routes.empty());
				break;
			case EChartList::Route:
				for (int I=0; I<static_cast<int>(S.Shown.Routes.size()); ++I)
					Row(I,S.Shown.Routes[I],D->Route==S.Shown.Routes[I],[&S,Route=S.Shown.Routes[I],End]{
						B::SetFilter(*S.Draft.Simple,B::EFilter::Route,Route); End();
					});
				break;
			case EChartList::Smooth:
				for (const auto& A : B::Smoothing)
					Row(A.On,A.Label,D->Smooth==A.On,[&S,On=A.On,End]{S.Draft.Simple->Smooth=On; End();});
				break;
			default: break;
			}
			FinishClip(First,Top,Bottom);
		}
		P.Rect(X+27,Y+ModalH-53,Width-54,1,InkA(.14f));
		P.Text(X+27,Y+ModalH-20,TEXT("Arrows / Tab   Move focus     Enter / A   Choose     Esc / B   Back"),Body,Muted);
	}
	if (S.ScrollToFocus && bKeys)
	{
		if (!Find(Focus) && !Busy)
		{
			const auto Candidate=Focus.Left(Focus.Find(TEXT("_"),ESearchCase::CaseSensitive,ESearchDir::FromEnd))+TEXT("_open");
			if (Arranging && Focus.StartsWith(TEXT("chart_")) && Find(Candidate)) M->Focus=Candidate;
			else if (Hits.Num()>0) M->Focus=Hits[0].Key;
		}
		if (const auto* Hit=Find(Focus); Hit && Hit->ClipTop>-1000.f)
		{
			float* Scroll = ChartEditorScroll();
			if (Scroll)
			{
				const float Move=Hit->Y<Hit->ClipTop+5 ? Hit->Y-Hit->ClipTop-5 :
				                 Hit->Y+Hit->H>Hit->ClipBottom-5 ? Hit->Y+Hit->H-Hit->ClipBottom+5 : 0.f;
				if (FMath::Abs(Move)>.5f) { *Scroll+=Move; M->Invalidate(EInvalidateWidgetReason::Paint); }
			}
		}
		S.ScrollToFocus=false;
	}
	return true;
}
void URideMenu::TickCustomCharts(float DeltaTime)
{
	const bool OnStats = Current == ERideMenuPage::Stats && bStatsAdvanced;
	if (!OnStats && CustomCharts && CustomCharts->Visible) CustomCharts->Pause();
	if (CustomCharts && CustomCharts->Work.IsValid() && CustomCharts->Work.IsReady())
	{
		FinishChartAction();
		Invalidate(EInvalidateWidgetReason::Paint);
	}
	if (!OnStats)
	{
		ChartsOpened = 0;
		return;
	}
	if (CustomCharts && !CustomCharts->DeferredFocus.IsEmpty())
		ChartFocus(FString(CustomCharts->DeferredFocus));
	if (ChartsOpened == 0)
	{
		ChartsOpened = FPlatformTime::Seconds();
		if (CustomCharts) CustomCharts->First = true;
	}
	if (CustomCharts)
	{
		CustomCharts->Opened = ChartsOpened;
		if (CustomCharts->TourMeasuring && CustomCharts->Page == EChartPage::Builder)
		{
			++CustomCharts->TourFrames;
			CustomCharts->TourSeconds += DeltaTime;
			CustomCharts->TourPeak = FMath::Max(CustomCharts->TourPeak,static_cast<double>(DeltaTime));
		}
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
			const float End = ChartsEnabled.GetValueOnGameThread() ? ChartsTop + 2*Ch::ChartCardPitch : StatsScrollMax;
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

float* URideMenu::ChartEditorScroll() const
{
	if (!CustomCharts) return nullptr;
	auto& S = *CustomCharts;
	if (S.Dialog != EChartDialog::None) return nullptr;
	if (S.List != EChartList::None) return S.List == EChartList::Route ? &S.OptionsScroll : nullptr;
	switch (S.Page)
	{
	case EChartPage::Arrange: return &S.ArrangeScroll;
	case EChartPage::Hidden: return &S.HiddenScroll;
	case EChartPage::Start: return &S.PickerScroll;
	default: return nullptr;
	}
}

bool URideMenu::CustomChartWheel(float Wheel)
{
	if (Current != ERideMenuPage::Stats || !CustomCharts || CustomCharts->Page == EChartPage::Stats) return false;
	auto& S=*CustomCharts;
	if (auto* Scroll=ChartEditorScroll())
	{
		*Scroll=FMath::Clamp(*Scroll-Wheel*76,0.f,S.List==EChartList::Route ? S.OptionScrollMax : S.EditorScrollMax);
		S.ScrollToFocus=false;
		Invalidate(EInvalidateWidgetReason::Paint);
	}
	return true;
}

bool URideMenu::ChartNameTyping() const
{
	return Current==ERideMenuPage::Stats && CustomCharts && CustomCharts->Typing;
}

bool URideMenu::CustomChartChar(TCHAR Character)
{
	if (Current != ERideMenuPage::Stats || !CustomCharts || !CustomCharts->Typing) return false;
	auto& S=*CustomCharts;
	if (Character>=32 && Character!=127 && !FChar::IsControl(Character))
	{
		auto Name = S.SelectName ? FString() : S.Draft.Name;
		Name.AppendChar(Character);
		const auto Bytes=ToUtf8(Name);
		if (Bytes.size()<=80)
		{
			S.SelectName=false;
			S.Draft.Name=std::move(Name);
			S.RefreshDraft();
		}
		else S.Message = TEXT("That name is too long. Try a shorter one.");
		Invalidate(EInvalidateWidgetReason::Paint);
	}
	return true;
}

bool URideMenu::CustomChartKey(const FKeyEvent& Event)
{
	if (Current != ERideMenuPage::Stats) return false;
	const auto Key=Event.GetKey();
	const bool bBack=Key==EKeys::Escape || Key==EKeys::Gamepad_FaceButton_Right;
	if (CustomCharts && CustomCharts->Page != EChartPage::Stats)
	{
		auto& S=*CustomCharts;
		if (S.Busy()) return true;
		const bool Up=Key==EKeys::Up || Key==EKeys::Gamepad_DPad_Up || Key==EKeys::Gamepad_LeftStick_Up;
		const bool Down=Key==EKeys::Down || Key==EKeys::Gamepad_DPad_Down || Key==EKeys::Gamepad_LeftStick_Down;
		const bool Left=Key==EKeys::Left || Key==EKeys::Gamepad_DPad_Left || Key==EKeys::Gamepad_LeftStick_Left;
		const bool Right=Key==EKeys::Right || Key==EKeys::Gamepad_DPad_Right || Key==EKeys::Gamepad_LeftStick_Right;
		const bool Pressed=Key==EKeys::Enter || Key==EKeys::Gamepad_FaceButton_Bottom;
		if (S.Typing)
		{
			if (Key==EKeys::BackSpace)
			{
				if (S.SelectName) S.Draft.Name.Reset();
				else if (!S.Draft.Name.IsEmpty())
				{
					const int Count=S.Draft.Name.Len();
					const int End=S.Draft.Name[Count-1];
					S.Draft.Name.LeftChopInline(End>=0xDC00 && End<=0xDFFF && Count>1 ? 2 : 1);
				}
				S.SelectName=false;
				S.RefreshDraft();
			}
			else if (Event.IsControlDown() && Key==EKeys::A) S.SelectName=true;
			else if (Event.IsControlDown() && Key==EKeys::V)
			{
				FString Clipboard;
				FPlatformApplicationMisc::ClipboardPaste(Clipboard);
				S.PasteName(Clipboard);
			}
			else if (bBack || Pressed || Up || Down || Key==EKeys::Tab)
			{
				S.Typing=false;
				S.SelectName=false;
				Invalidate(EInvalidateWidgetReason::Paint);
				if (Up || Down || Key==EKeys::Tab) return CustomChartKey(Event);
			}
			else return false; // NativeOnKeyChar receives the printable character.
			Invalidate(EInvalidateWidgetReason::Paint);
			return true;
		}
		if (bBack) { BackChartEditor(); return true; }
		if (Key==EKeys::PageUp || Key==EKeys::PageDown || Key==EKeys::Gamepad_LeftShoulder || Key==EKeys::Gamepad_RightShoulder)
			return CustomChartWheel(Key==EKeys::PageDown || Key==EKeys::Gamepad_RightShoulder ? -7.f : 7.f);
		if (!Pressed && Key!=EKeys::SpaceBar && Key!=EKeys::Tab && !Up && !Down && !Left && !Right) return true;
		bKeys=true;
		S.ScrollToFocus=true;
		if (!Find(Focus) && Hits.Num()) Focus=Hits[0].Key;
		if (Pressed || Key==EKeys::SpaceBar) Press(Focus);
		else if (Key==EKeys::Tab && Hits.Num())
		{
			const int Index=Hits.IndexOfByPredicate([&](const FHit& H){return H.Key==Focus;});
			Focus=Hits[(Index+(Event.IsShiftDown() ? -1 : 1)+Hits.Num())%Hits.Num()].Key;
		}
		else MoveFocus(FVector2f(Left ? -1.f : Right ? 1.f : 0.f,Up ? -1.f : Down ? 1.f : 0.f));
		Invalidate(EInvalidateWidgetReason::Paint);
		return true;
	}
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

int32 URideMenu::FindLocalChartForTour(const char* Name) const
{
	if (CustomCharts)
		for (const auto& [Id, File] : CustomCharts->Shown.Files)
			if (!File->BuiltIn && File->Name == Name) return Id;
	return INDEX_NONE;
}

bool URideMenu::PlaceChartForTour(int32 Id)
{
	if (ChartsTop < 0 || StatsScrollMax <= 0.f) return false;
	int32 CardIndex = Id;
	if (CustomCharts && CustomCharts->Shown.Ready)
	{
		const auto& Order = CustomCharts->Shown.Order;
		if (const auto At = std::find(Order.begin(), Order.end(), Id); At != Order.end())
			CardIndex = static_cast<int32>(At - Order.begin());
	}
	ScrollStatsForTour(ChartsTop + (CardIndex/2)*Ch::ChartCardPitch);
	return true;
}

void URideMenu::ScrollStatsForTour(float Offset)
{
	StatsScroll = FMath::Clamp(Offset, 0.f, StatsScrollMax);
	Invalidate(EInvalidateWidgetReason::Paint);
}

bool URideMenu::ChartReadyForTour(int32 Id) const
{
	return CustomCharts && (CustomCharts->Shown.NoRides || CustomCharts->Shown.Cards.contains(Id));
}

void URideMenu::FocusChartForTour(int32 Id)
{
	Focus = FString::Printf(TEXT("chart_%d"),Id);
	bKeys = true;
}

// Drive the demo using both named actions and the widget's real input handlers.
// Wait for UI/worker state rather than assuming a save has finished.
bool URideMenu::DriveChartEditorForTour(FStringView Step)
{
	if (Step==TEXT("place")) return PlaceChartForTour(0);
	if (Step==TEXT("return-to-stats") && CustomCharts && GetVisibility()==ESlateVisibility::Collapsed)
	{
		// A save must finish even if the menu can neither tick nor paint.
		if (CustomCharts->Work.IsValid() && !CustomCharts->Work.IsReady()) return false;
		SetVisibility(ESlateVisibility::Visible);
		return false; // Let the menu collect its completed action in the next tick.
	}
	if (!CustomCharts || !CustomCharts->Shown.Ready || CustomCharts->Busy()) return false;
	auto& S=*CustomCharts;
	const auto Do=[this](const FString& Key)
	{
		if (const auto* H=Find(Key); !H || !H->OnClick) return false;
		ChartFocus(Key);
		Press(Key);
		return true;
	};
	const auto KeyDown=[this](const FKey& Key, const FModifierKeysState& Mods=FModifierKeysState())
	{
		return NativeOnKeyDown(GetCachedGeometry(),FKeyEvent(Key,Mods,0,false,0,0)).IsEventHandled();
	};
	const auto InView=[this](const FString& Key)
	{
		const auto* H=Find(Key);
		return H && H->Y>=H->ClipTop && H->Y+H->H<=H->ClipBottom;
	};
	const int Fixture=FindLocalChartForTour("weekly_fixture.chart.json");
	const int Generated=FindLocalChartForTour("training_load_by_ride.chart.json");
	const auto DraftReady=[&S] {
		return S.Page==EChartPage::Builder && S.LastPreview && S.Current.Preview==S.Preview;
	};
	const auto DemoCharts=[]() -> FString {
		// Only the launcher's marked, private demo profile can be mutated by QA.
		FString Expected, Marker;
		const FString Actual=FPaths::ConvertRelativePathToFull(FRideProfile::Folder()/TEXT("Charts"));
		if (!FParse::Value(FCommandLine::Get(),TEXT("RideChartFixture="),Expected) ||
		    !FPaths::IsSamePath(Expected,Actual) ||
		    !FFileHelper::LoadFileToString(Marker,*(Actual/TEXT(".chart-tour"))) ||
		    Marker!=TEXT("veloverse-private-chart-tour")) return {};
		return Actual;
	};
	if (Step==TEXT("empty-stats")) return S.Page==EChartPage::Stats && S.Shown.NoRides;
	if (Step==TEXT("empty-arrange")) return S.Page==EChartPage::Arrange && S.Shown.NoRides;
	if (Step==TEXT("empty-preview"))
		return DraftReady() && S.Shown.NoRides && !S.LastPreview->Data.HasData && S.LastPreview->Problem.empty();
	if (Step==TEXT("no-matches"))
		return DraftReady() && !S.Shown.NoRides && !S.LastPreview->Data.HasData &&
		    S.LastPreview->Problem.empty() && S.Draft.Simple && S.Draft.Simple->Filter==B::EFilter::Workouts;
	if (Step==TEXT("preview-ready")) return DraftReady() && !S.LastPreview->Plot.Shapes.empty();
	if (Step==TEXT("rapid-preview"))
	{
		if (!DraftReady() || !S.Draft.Simple || S.Work.IsValid()) return false;
		const auto Before=S.LastPreview;
		auto Immediate=S.Current;
		S.Draft.Simple->Metric=B::EMetric::Energy;
		S.RefreshDraft();
		Immediate.Preview=S.Preview;
		S.Request(std::move(Immediate),FPlatformTime::Seconds());
		S.Draft.Simple->Metric=B::EMetric::Load;
		S.RefreshDraft();
		return !S.WorkGate.Accept() && S.LastPreview==Before;
	}
	if (Step==TEXT("latest-preview"))
		return DraftReady() && S.Draft.Simple && S.Draft.Simple->Metric==B::EMetric::Load &&
		    S.LastPreview->Chart.Title==ToUtf8(S.Draft.Title()) && S.LastPreview->Data.Rows(0)==1000 &&
		    !S.LastPreview->Plot.Shapes.empty();
	if (Step==TEXT("bench-start"))
	{
		if (!DraftReady()) return false;
		S.TourMeasuring=true;
		return true;
	}
	if (Step==TEXT("bench-done"))
	{
		if (S.TourFrames<180) return false;
		S.TourMeasuring=false;
		UE_LOG(LogTemp, Display, TEXT("RIDE graph editor bench: mean %.2f ms max %.2f ms (%d frames)"),
		    1000.*S.TourSeconds/S.TourFrames,1000.*S.TourPeak,S.TourFrames);
		return true;
	}
	if (Step==TEXT("edit-fixture")) return Fixture>=0 && Do(CardKey(Fixture)+TEXT("_open"));
	if (Step==TEXT("long-name-selected")) return S.Typing && S.SelectName && !S.Message.IsEmpty();
	if (Step==TEXT("select-name") || Step==TEXT("long-name"))
	{
		const FModifierKeysState Ctrl(false,false,true,false,false,false,false,false,false);
		if (Step==TEXT("select-name") && !Do(TEXT("graph_name"))) return false;
		if (!KeyDown(EKeys::A,Ctrl) || !S.SelectName) return false;
		if (Step==TEXT("long-name"))
		{
			const auto Previous=S.Draft.Name;
			S.PasteName(FString::ChrN(81,TEXT('W')));
			Invalidate(EInvalidateWidgetReason::Paint);
			return S.Draft.Name==Previous && S.SelectName && S.Message.StartsWith(TEXT("That pasted name"));
		}
		return true;
	}
	if (Step==TEXT("outside-edit"))
	{
		const auto Folder=DemoCharts();
		if (Folder.IsEmpty() || !S.Draft.Original || !S.Draft.Dirty()) return false;
		const auto Edited=S.Draft.Original->Doc->Patch("Outside edit",{});
		return Edited && FFileHelper::SaveStringToFile(ToText(*Edited),*(Folder/TEXT("weekly_fixture.chart.json")),
		    FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM) &&
		    FFileHelper::SaveStringToFile(ToText(*Edited),*(Folder/TEXT("outside.chart.json")),
		    FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
	}
	if (Step==TEXT("outside-changed"))
		return S.OriginalState==Live::EOriginal::Changed && S.Draft.Name==TEXT("Unsaved graph") &&
		    S.File(Fixture) && S.File(Fixture)->Title=="Outside edit" &&
		    FindLocalChartForTour("outside.chart.json")>=0 && !Find(TEXT("graph_save"));
	if (Step==TEXT("review-change")) return Do(TEXT("graph_review_change"));
	if (Step==TEXT("close-change")) return KeyDown(EKeys::Escape) && S.Dialog==EChartDialog::None;
	if (Step==TEXT("outside-delete"))
	{
		const auto Folder=DemoCharts();
		return !Folder.IsEmpty() && IFileManager::Get().Delete(*(Folder/TEXT("weekly_fixture.chart.json")),true);
	}
	if (Step==TEXT("outside-missing"))
		return S.OriginalState==Live::EOriginal::Missing && S.Draft.Name==TEXT("Unsaved graph") && Fixture<0 &&
		    !Find(TEXT("graph_save"));
	if (Step==TEXT("save-and-leave") || Step==TEXT("copy-and-leave"))
	{
		const bool Running=Step==TEXT("copy-and-leave");
		if (Running && S.Work.IsValid()) return false;
		if (!Do(Running ? TEXT("graph_save_copy") : TEXT("graph_save")) || !S.ActionRunning) return false;
		Show(ERideMenuPage::Start);
		if (!Running) SetVisibility(ESlateVisibility::Collapsed);
		return true;
	}
	if (Step==TEXT("return-to-stats"))
	{
		if (Current!=ERideMenuPage::Start || !S.SavedLocation || S.Page!=EChartPage::Arrange ||
		    Focus.StartsWith(TEXT("graph_")) || Focus.StartsWith(TEXT("chart_"))) return false;
		Show(ERideMenuPage::Stats);
		SetStatsAdvanced(true);
		return true;
	}
	if (Step==TEXT("normal")) return S.Page==EChartPage::Stats && S.Shown.Cards.contains(0);
	if (Step==TEXT("arrange")) return Do(TEXT("graph_arrange"));
	if (Step==TEXT("edit-graphs")) return S.Page==EChartPage::Arrange && S.Current.Arrange && !S.Shown.Cards.empty();
	if (Step==TEXT("hidden")) return Do(TEXT("graph_hidden"));
	if (Step==TEXT("hidden-graphs")) return S.Page==EChartPage::Hidden && !S.Shown.Hidden.empty();
	if (Step==TEXT("back")) return Do(TEXT("graph_back"));
	if (Step==TEXT("add")) return Do(TEXT("graph_add"));
	if (Step==TEXT("start-from")) return S.Page==EChartPage::Start && S.Pick==2 &&
	    S.Shown.Cards.contains(2) && !S.Shown.Cards.at(2)->Plot.Shapes.empty() && !S.Current.Arrange;
	if (Step==TEXT("new")) return Do(PickerKey(-1));
	if (Step==TEXT("use")) return Do(TEXT("graph_use"));
	if (Step==TEXT("mouse-build"))
	{
		const auto* H=Find(TEXT("graph_use"));
		if (S.Page!=EChartPage::Start || S.Pick!=-1 || !H || !InView(H->Key)) return false;
		const auto Geometry=GetCachedGeometry();
		const auto Point=Geometry.LocalToAbsolute(FVector2D(H->X+H->W/2,H->Y+H->H/2)*Scale);
		return NativeOnMouseButtonDown(Geometry,FPointerEvent(0,Point,Point,
		    TSet<FKey>{EKeys::LeftMouseButton},EKeys::LeftMouseButton,0.f,FModifierKeysState())).IsEventHandled()
		    && S.Page==EChartPage::Builder;
	}
	if (Step==TEXT("tab-metric"))
		return Focus==TEXT("graph_name") && KeyDown(EKeys::Tab) && Focus==TEXT("graph_metric");
	if (Step==TEXT("keyboard-metric"))
		return Focus==TEXT("graph_metric") && KeyDown(EKeys::Enter) && S.List==EChartList::Metric;
	if (Step==TEXT("controller-option"))
	{
		const auto Previous=Focus;
		return S.List==EChartList::Metric && KeyDown(EKeys::Gamepad_DPad_Down) && Focus!=Previous
		    && Focus.StartsWith(TEXT("graph_option_"));
	}
	if (Step==TEXT("controller-list-back"))
		return KeyDown(EKeys::Gamepad_FaceButton_Right) && S.List==EChartList::None && Focus==TEXT("graph_metric");
	if (Step==TEXT("metric")) return Do(TEXT("graph_metric"));
	if (Step==TEXT("training")) return Do(OptionKey(static_cast<int>(B::EMetric::Load)));
	if (Step==TEXT("group")) return Do(TEXT("graph_group"));
	if (Step==TEXT("each-ride")) return Do(OptionKey(static_cast<int>(B::EGroup::Ride)));
	if (Step==TEXT("range")) return Do(TEXT("graph_range"));
	if (Step==TEXT("all-time")) return Do(OptionKey(0));
	if (Step==TEXT("filter")) return Do(TEXT("graph_filter"));
	if (Step==TEXT("workouts")) return Do(OptionKey(static_cast<int>(B::EFilter::Workouts)));
	if (Step==TEXT("builder-list")) return S.List==EChartList::Metric &&
	    S.Draft.Simple && S.Draft.Simple->Metric==B::EMetric::Load && DraftReady() && !S.LastPreview->Plot.Shapes.empty();
	if (Step==TEXT("list-back")) return Do(TEXT("graph_list_back"));
	if (Step==TEXT("builder") || Step==TEXT("partly-editable"))
		return DraftReady() && S.List==EChartList::None &&
		    S.Draft.Partial()==(Step==TEXT("partly-editable")) && !S.LastPreview->Plot.Shapes.empty();
	if (Step==TEXT("cancel") || Step==TEXT("file-back")) return Do(TEXT("graph_cancel"));
	if (Step==TEXT("discard")) return Do(TEXT("graph_confirm"));
	if (Step==TEXT("zones")) return Do(PickerKey(2));
	if (Step==TEXT("bad"))
	{
		const int Id=FindLocalChartForTour("bad_example.chart.json");
		return Id>=0 && Do(PickerKey(Id));
	}
	if (Step==TEXT("reserved"))
	{
		const int Id=FindLocalChartForTour("reserved.chart.json");
		return Id>=0 && Do(PickerKey(Id));
	}
	if (Step==TEXT("broken-file") || Step==TEXT("reserved-name"))
	{
		if (S.Page!=EChartPage::Broken || !S.Broken) return false;
		const bool Reserved = Step==TEXT("reserved-name");
		const auto Expected = Reserved ? "\"rides\"" : "\"clmbed_m\"";
		const auto& Error=S.Broken->Error;
		return Error.Line==(Reserved ? 4u : 6u) && S.Broken->Bytes().substr(Error.Bytes.First,
		    Error.Bytes.End-Error.Bytes.First)==Expected;
	}
	if (Step==TEXT("delete-fixture")) return Fixture>=0 && Do(CardKey(Fixture)+TEXT("_delete"));
	if (Step==TEXT("delete-confirmation")) return S.Dialog==EChartDialog::Delete && Focus==TEXT("graph_keep");
	if (Step==TEXT("save")) return Do(TEXT("graph_save"));
	if (Step==TEXT("scroll-arrange-top"))
		return S.Page==EChartPage::Arrange && CustomChartWheel(S.EditorScrollMax/76.f+1.f);
	if (Step==TEXT("move-created"))
		return Generated>=0 && S.Shown.Order.size()>1 && S.Shown.Order.back()==Generated &&
		    Do(CardKey(Generated)+TEXT("_earlier"));
	if (Step==TEXT("persisted-order"))
		return Generated>=0 && S.Shown.Order.size()>1 && S.Shown.Order[S.Shown.Order.size()-2]==Generated;
	if (Step==TEXT("moved-focus"))
		return Generated>=0 && Focus==CardKey(Generated)+TEXT("_earlier") && InView(Focus);
	if (Step==TEXT("edit-created")) return Generated>=0 && Do(CardKey(Generated)+TEXT("_open"));
	if (Step==TEXT("type-name"))
	{
		if (S.Page!=EChartPage::Builder || (!S.Typing && !Do(TEXT("graph_name")))) return false;
		const FModifierKeysState Ctrl(false,false,true,false,false,false,false,false,false);
		if (!KeyDown(EKeys::A,Ctrl)) return false;
		for (const TCHAR C : FString(TEXT("Unsaved graph")))
			if (!NativeOnKeyChar(GetCachedGeometry(),FCharacterEvent(C,{},false,0)).IsEventHandled()) return false;
		return S.Draft.Name==TEXT("Unsaved graph") && S.Draft.Dirty();
	}
	if (Step==TEXT("end-typing")) return S.Typing && KeyDown(EKeys::Escape) && !S.Typing;
	if (Step==TEXT("escape-discard"))
		return KeyDown(EKeys::Escape) && S.Dialog==EChartDialog::Discard && Focus==TEXT("graph_keep");
	if (Step==TEXT("returned-to-card"))
		return Generated>=0 && S.Page==EChartPage::Arrange && Focus==CardKey(Generated)+TEXT("_open") && InView(Focus);
	if (Step==TEXT("hide-created")) return Generated>=0 && Do(CardKey(Generated)+TEXT("_hide"));
	if (Step==TEXT("check-hidden"))
		return Generated>=0 && std::find(S.Shown.Hidden.begin(),S.Shown.Hidden.end(),Generated)!=S.Shown.Hidden.end();
	if (Step==TEXT("undo-hide")) return Focus==TEXT("graph_undo") && KeyDown(EKeys::Enter);
	if (Step==TEXT("restore-created")) return Generated>=0 && Do(CardKey(Generated)+TEXT("_restore"));
	if (Step==TEXT("check-appended")) return Generated>=0 && !S.Shown.Order.empty() && S.Shown.Order.back()==Generated;
	if (Step==TEXT("delete-created")) return Generated>=0 && Do(CardKey(Generated)+TEXT("_delete"));
	if (Step==TEXT("keep-created"))
		return Focus==TEXT("graph_keep") && KeyDown(EKeys::Gamepad_FaceButton_Bottom) && S.Dialog==EChartDialog::None;
	if (Step==TEXT("select-delete"))
		return Focus==TEXT("graph_keep") && KeyDown(EKeys::Gamepad_DPad_Right) && Focus==TEXT("graph_confirm");
	if (Step==TEXT("delete")) return Focus==TEXT("graph_confirm") && KeyDown(EKeys::Gamepad_FaceButton_Bottom);
	if (Step==TEXT("check-deleted")) return Generated<0;
	return false;
}
