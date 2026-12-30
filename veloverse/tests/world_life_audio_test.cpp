#include "WorldLifeAudio.h"

#include <cassert>

namespace Audio = Veloverse::WorldLifeAudio;
using Audio::ECallKind;

static void TestBirdSpatialization()
{
	const Audio::FListener Listener;
	for (const ECallKind Kind : {ECallKind::Gull, ECallKind::RegionalBird})
	{
		const double Near = Audio::SpatializeCall(Kind, Listener, {10, 0, 0}).Gain;
		const double Far = Audio::SpatializeCall(Kind, Listener, {48, 0, 0}).Gain;
		const double High = Audio::SpatializeCall(Kind, Listener, {0, 0, 48}).Gain;
		assert(Near > Far && Far > High && High > 0);
		assert(Audio::SpatializeCall(Kind, Listener, {0, 0, 101}).Gain == 0);
		assert(Audio::SpatializeCall(Kind, Listener, {151, 0, 0}).Gain == 0);
		assert(Audio::SpatializeCall(Kind, Listener, {0, 10, 0}).Pan == 1);
		assert(Audio::SpatializeCall(Kind, Listener, {0, -10, 0}).Pan == -1);
		assert(Audio::SpatializeCall(Kind, Listener, {0, 0, 12}).Pan == 0);
		assert(Audio::SpatializeCall(Kind, Listener, {0, 0, 0}, 0).Gain == 0);
	}

	Audio::FListener Alpine;
	Alpine.PositionM.Z = 1200;
	assert(Audio::SpatializeCall(ECallKind::RegionalBird, Alpine, {0, 10, 1205}).Gain ==
	       Audio::SpatializeCall(ECallKind::RegionalBird, Listener, {0, 10, 5}).Gain);
}

struct FTiming
{
	double StartSec;
	double GapSec;
};

static FTiming MeasureTiming(ECallKind Kind, std::uint64_t Seed, double Activity = 1.0)
{
	const Audio::FListener Listener;
	Audio::FCallScheduler Scheduler;
	Audio::FCallEmitter Emitter(Kind, Seed);
	double StartSec = -1.0;
	for (int Tick = 0; Tick < 2000; ++Tick)
	{
		const double NowSec = Tick * 0.05;
		if (auto Call = Scheduler.TryStart(Emitter, Listener, {5, 0, 0}, Activity, NowSec))
		{
			Scheduler.Finish(Call->Slot);
			if (StartSec >= 0.0)
			{
				return {StartSec, NowSec - StartSec};
			}
			StartSec = NowSec;
		}
	}
	return {-1, -1};
}

static void TestPerEmitterTiming()
{
	for (const ECallKind Kind : {ECallKind::Gull, ECallKind::RegionalBird,
	                             ECallKind::Cow, ECallKind::Goat, ECallKind::Sheep})
	{
		const FTiming First = MeasureTiming(Kind, 0);
		const FTiming Repeat = MeasureTiming(Kind, 0);
		const FTiming Other = MeasureTiming(Kind, 1);
		const auto Params = Audio::Profile(Kind);
		const double EntryMinimum = Audio::IsLivestock(Kind) ? Audio::FCallScheduler::QuietApproachSec : 1.0;
		assert(First.StartSec >= EntryMinimum && First.StartSec <= EntryMinimum + 4.05);
		assert(First.StartSec == Repeat.StartSec && First.GapSec == Repeat.GapSec);
		assert(First.StartSec != Other.StartSec && First.GapSec != Other.GapSec);
		assert(First.GapSec >= Params.MinGapSec && First.GapSec <= Params.MaxGapSec + 0.05);
	}
	assert(MeasureTiming(ECallKind::RegionalBird, 3, 1.5).GapSec <
	       MeasureTiming(ECallKind::RegionalBird, 3, 1.0).GapSec);
}

static void TestLivestockApproach()
{
	Audio::FListener Listener;
	for (const ECallKind Kind : {ECallKind::Cow, ECallKind::Goat, ECallKind::Sheep})
	{
		Audio::FCallScheduler Scheduler;
		Audio::FCallEmitter Animal(Kind, 44);
		const Audio::FVec3 AnimalM{0, 12, 2};
		const double Beside = Audio::SpatializeCall(Kind, Listener, AnimalM).Gain;
		Listener.PositionM.Y = 45;
		const double AcrossField = Audio::SpatializeCall(Kind, Listener, AnimalM).Gain;
		assert(Beside > AcrossField && AcrossField > 0.0);
		assert(Audio::SpatializeCall(Kind, Listener, AnimalM).Pan == -1);
		Listener.PositionM.Y = 0;
		assert(Audio::SpatializeCall(Kind, Listener, AnimalM).Pan == 1);

		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 0));
		Listener.RiderSpeedMps = 15;
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 10)); // fast approach breaks dwell
		Listener.RiderSpeedMps = 5;
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 11));
		Listener.PositionM.Y = 120;
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 21)); // out of range
		Listener.PositionM.Y = 0;
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 22));
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 24.99));
		const auto Call = Scheduler.TryStart(Animal, Listener, AnimalM, 1, 29);
		assert(Call && Call->Spatial.Gain == Beside);
		Scheduler.Finish(Call->Slot);

		// Temporary culling must reset the approach gate without resetting the cooldown.
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 0, 30));
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 31));
		assert(!Scheduler.TryStart(Animal, Listener, AnimalM, 1, 39));
	}
}

static void TestSharedVoiceBudget()
{
	Audio::FCallScheduler Scheduler;
	const Audio::FListener Listener;
	const Audio::FVec3 SourceM{12, 0, 0};
	Audio::FCallEmitter First(ECallKind::Gull, 7);
	Audio::FCallEmitter Second(ECallKind::Gull, 8);
	Audio::FCallEmitter Third(ECallKind::RegionalBird, 9);
	Audio::FCallEmitter Fourth(ECallKind::Sheep, 10);
	for (auto* Emitter : {&First, &Second, &Third, &Fourth})
	{
		assert(!Scheduler.TryStart(*Emitter, Listener, SourceM, 1, 0));
	}
	const auto A = Scheduler.TryStart(First, Listener, SourceM, 1, 7);
	assert(A);
	assert(!Scheduler.TryStart(Third, Listener, SourceM, 1, 7.5)); // shared spacing
	assert(!Scheduler.TryStart(Second, Listener, SourceM, 1, 10)); // flock pacing
	const auto B = Scheduler.TryStart(Third, Listener, SourceM, 1, 11);
	const auto C = Scheduler.TryStart(Second, Listener, SourceM, 1, 19);
	assert(B && C && A->Slot != B->Slot && A->Slot != C->Slot && B->Slot != C->Slot);
	assert(!Scheduler.TryStart(Fourth, Listener, SourceM, 1, 21));
	Scheduler.Finish(B->Slot);
	const auto D = Scheduler.TryStart(Fourth, Listener, SourceM, 1, 21);
	assert(D && D->Slot == B->Slot);
}

static void TestCarPassBy()
{
	Audio::FListener Listener;
	const Audio::FVec3 CarM{10, 4, 0};
	const Audio::FVec3 Inbound{-10, 0, 0};
	const auto Approaching = Audio::CarPassBy(Listener, CarM, Inbound, 4, false);
	const auto Leaving = Audio::CarPassBy(Listener, CarM, {10, 0, 0}, 4, false);
	assert(Approaching.Gain > 0 && Approaching.Gain == Leaving.Gain);
	assert(Approaching.Pitch > 1 && Approaching.Pitch <= 1.03 && Approaching.Pan > 0);
	assert(Leaving.Pitch < 1 && Leaving.Pitch >= 0.97);
	assert(Audio::CarPassBy(Listener, {0, 4, 0}, Inbound, 4, false).Pitch == 1);
	assert(Audio::CarPassBy(Listener, {}, Inbound, 0, false).Pitch == 1);
	assert(Audio::CarPassBy(Listener, CarM, {-5, 0, 0}, 4, false).Gain < Approaching.Gain);
	assert(Audio::CarPassBy(Listener, {75, 4, 0}, Inbound, 4, false).Gain < 0.05 * Approaching.Gain);
	assert(Audio::CarPassBy(Listener, CarM, Inbound, 45, false).Gain < 0.05 * Approaching.Gain);
	assert(Audio::CarPassBy(Listener, CarM, Inbound, 55, false).Gain == 0);
	assert(Audio::CarPassBy(Listener, {10, 4, -100}, Inbound, 4, false).Gain == 0);
	assert(Audio::CarPassBy(Listener, CarM, Inbound, 4, true).Gain == 0);
	assert(Audio::CarPassBy(Listener, CarM, {}, 4, false).Gain == 0);
	Listener.VelocityMps = Inbound;
	assert(Audio::CarPassBy(Listener, CarM, Inbound, 4, false).Pitch == 1);
	assert(Audio::CarPassBy(Listener, CarM, {-1000, 0, 0}, 4, false).Pitch == 1.03);
}

static void TestSnapshot()
{
	Audio::FSnapshot S;
	S.AddCall(ECallKind::Cow, 1, 1, {90, 0, 0});
	assert(!S.Count);
	S.AddCall(ECallKind::Gull, 1, 1, {});
	S.AddCall(ECallKind::Gull, 1, 2, {});
	S.AddCall(ECallKind::Cow, 1, 1, {});
	assert(S.Calls[0].Id != S.Calls[1].Id && S.Calls[0].Id != S.Calls[2].Id);
	for (unsigned I = 0; I < 100; ++I)
	{
		S.AddCall(ECallKind::RegionalBird, I, 0, {});
		S.AddHull(7, I, {0, 100.0 - I, 0});
	}
	assert(S.Count == S.Calls.size() && S.Hulls.Count == 4);
	assert(S.Hulls.Items[0].Spatial.Pan == 1 && S.Hulls.Items[3].Spatial.Gain == 0.08);
}

int main()
{
	TestSnapshot();
	TestBirdSpatialization();
	TestPerEmitterTiming();
	TestLivestockApproach();
	TestSharedVoiceBudget();
	TestCarPassBy();
}
