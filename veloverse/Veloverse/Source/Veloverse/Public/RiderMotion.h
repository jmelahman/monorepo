// The rider's living movement, laid over the baked takes (RiderAnim.h): leaning into bends,
// pedalling through the shoulders, breathing, and small drifts that never loop, with two-bone IK
// that puts the hands back on the steered bars and the feet back on the pedals. No take is needed
// per body or bike: the takes themselves say where the hands and feet belong. Plain C++, tested in
// tests/rider_motion_test.cpp on the real skeletons.
//
// Two halves. FMotion::Step eases the ride's signals once a frame and gives FOffsets; Solve lays
// them on a pose. Everything is in the rider mesh's component space, which is the bike's frame:
// cm, +X ahead, +Y the drive side (the rider's right), +Z up. Angles are degrees; a roll, a yaw or
// a steer is positive to the right, a pitch positive nose down.
#pragma once

#include "RiderMath.h"
#include "RiderMoments.h"

namespace Veloverse::Rider
{
// The rider starts into a bend this long before the bike gets there.
inline constexpr double LeanLead = 0.55;

// Speed's own movement comes in from FastFrom (35 km/h), growing with the speed squared as the wind's
// push does, and is all there at FastFull (70 km/h).
inline constexpr double FastFrom = 35.0 / 3.6, FastFull = 70.0 / 3.6;
inline double WindOf(double Speed)
{
	const double From = FastFrom * FastFrom, Full = FastFull * FastFull;
	return std::clamp((Speed * Speed - From) / (Full - From), 0.0, 1.0);
}

// Bends X toward Most without ever reaching it, and leaves the first 60% as it is, so movements that
// add up run out of room smoothly.
inline double Soft(double X, double Most)
{
	const double Free = 0.6 * Most, Over = std::abs(X) - Free;
	return Over <= 0.0 ? X : std::copysign(Free + (Most - Free) * std::tanh(Over / (Most - Free)), X);
}
inline FTurn Soft(const FTurn& T, double Roll, double Pitch, double Yaw)
{
	return {Soft(T.Roll, Roll), Soft(T.Pitch, Pitch), Soft(T.Yaw, Yaw)};
}

// ---- Standing on the pedals ----

// When the rider gets out of the saddle, for how long, and how far up they are. It takes power and
// the road together: a sprint, a steep climb at a low cadence, or a stretch now and then on a long
// climb. Shares are of FTP.
struct FStand
{
	enum EWhy : int { Seated, Sprint, Climb, Stretch, Coast };
	static constexpr double SprintFrom = 1.5, SprintKeep = 1.15, SprintSpeed = 15.0 / 3.6, SprintCadence = 60.0;
	static constexpr double ClimbGrade = 0.07, ClimbKeep = 0.05, ClimbPower = 0.75, KeepPower = 0.55;
	static constexpr double SlowFrom = 35.0, SlowTo = 72.0, SlowKeep = 82.0;
	static constexpr double LongGrade = 0.035, Descending = -0.01, LeastSpeed = 1.5;
	static constexpr double LeastUp = 4.0, LeastSprint = 3.0, LeastDown = 8.0;

	bool bUp = false;
	EWhy Why = Seated;
	int Times = 0;          // how often the rider has stood, which picks the next random times
	double Power = 0.0, Grade = 0.0, Cadence = 0.0; // eased
	double Since = 1e3;     // s since the rider last got up or sat down
	double Ready[4] = {};   // s each reason has held
	double Lost = 0.0;      // s the reason to be up has been gone
	double Climbed = 0.0;   // s seated on this climb
	double Seconds = 1.5;   // how long the move under way takes, set by the cadence as it starts
	double Rock = 6.0;      // degrees the bike rocks each way with the rider right up
	double LastCrank = 0.0;
	bool bGently = false;   // on the TT the hands move for a change of grip alone, right one after the other
	FMove Body, Grip[2];    // the hips; and each hand, 0 on the extensions .. 1 on the base bar

	double Up() const { return Body.At(); }

	// A random time between two, new each time the rider stands.
	double Pick(double Low, double High, std::uint32_t Channel, std::uint32_t Seed) const
	{
		return Low + (High - Low) * (0.5 + 0.5 * Noise(double(Times), Channel, Seed));
	}

	void Go(bool bNow, EWhy Reason)
	{
		bUp = bNow;
		Why = Reason;
		Since = Lost = Climbed = 0.0;
		Times += bNow ? 1 : 0;
		for (double& R : Ready)
		{
			R = 0.0;
		}
		// About a turn and a half of the pedals up, and a little longer down.
		Seconds = std::clamp(60.0 / std::max(Cadence, 1.0), 0.65, 1.3) * (bNow ? 1.5 : 1.75);
	}

	// Moments may have a hand off its grip, which keeps the rider down till it's back, and asks for the
	// base bar and for a stretch out of the saddle.
	void Step(const FInput& In, double Lean, const FMoments& Moments, std::uint32_t Seed, double Dt)
	{
		if (In.Scale <= 0.0) // Motion Off rides seated, at once
		{
			*this = {};
			LastCrank = In.Crank;
			return;
		}
		const auto Ease = [Dt](double& X, double To, double Tau) { X += (To - X) * (1.0 - std::exp(-Dt / Tau)); };
		// In an ERG step the trainer sets the power and its readings wander, so the step's own target
		// counts, held back only when the rider is well short of it.
		Ease(Power, In.Power, 0.8);
		const double Asked = In.Target < 0.0 ? Power : std::min(In.Target, Power + 0.25);
		Ease(Grade, In.Grade, 1.0);
		Ease(Cadence, In.Cadence, 0.5);
		Since += Dt;

		const bool bLegs = In.Cadence > 25.0;
		const bool bCan = bLegs && Grade > Descending && In.Grade > Descending && In.Speed > LeastSpeed && std::abs(Lean) < 0.7;
		const bool bSlow = Cadence > SlowFrom && Cadence < SlowTo;
		const bool Wants[4] = {
			false,
			Asked >= SprintFrom && In.Speed >= SprintSpeed && Cadence >= SprintCadence,
			Grade >= ClimbGrade && bSlow && Asked >= ClimbPower && Since > Pick(20.0, 45.0, 60, Seed),
			Climbed > Pick(75.0, 150.0, 61, Seed) && Asked >= KeepPower && Cadence > SlowFrom && Cadence < 100.0,
		};
		static constexpr double Settle[4] = {0.0, 0.6, 1.5, 0.5};
		// A climb is one climb through a short easing of the slope.
		Climbed = bUp ? 0.0 : Grade >= LongGrade ? Climbed + Dt : std::max(Climbed - 4.0 * Dt, 0.0);
		EWhy Next = Seated;
		for (const EWhy Each : {Sprint, Climb, Stretch})
		{
			Ready[Each] = bCan && Wants[Each] ? Ready[Each] + Dt : 0.0;
			Next = Next == Seated && Ready[Each] >= Settle[Each] ? Each : Next;
		}
		// Both ways start as a pedal comes over the top, with that leg about to push.
		const auto Half = [](double Crank) { return std::floor(Crank / Pi - 0.5); };
		const bool bTop = Half(In.Crank) != Half(LastCrank);
		LastCrank = In.Crank;

		if (Why == Coast || (!bUp && Moments.bRise))
		{
			// A stretch while coasting: up and down as it asks, with no stroke to wait for.
			if (bUp != Moments.bRise)
			{
				Go(Moments.bRise, Moments.bRise ? Coast : Seated);
				Seconds = 1.8;
			}
		}
		else if (Moments.HandsOff() && !bUp)
		{
			// Both hands back first.
		}
		else if (In.Hold != 0)
		{
			if (bUp != (In.Hold > 0) && (bTop || !bLegs))
			{
				Go(In.Hold > 0, In.Hold > 0 ? Climb : Seated);
			}
		}
		else if (!bUp)
		{
			if (Next != Seated && Since >= LeastDown && bTop)
			{
				Go(true, Next);
			}
		}
		else if (!bCan)
		{
			Go(false, Seated); // coasting, over the top or into a hard bend: down now
		}
		else
		{
			const bool bKeep = Why == Sprint ? Asked >= SprintKeep
			                 : Why == Climb  ? Grade >= ClimbKeep && Cadence < SlowKeep && Asked >= KeepPower
			                                 : Grade >= 0.02 && Asked >= 0.4;
			Lost = bKeep ? 0.0 : Lost + Dt;
			const double Most = Why == Sprint ? Pick(14.0, 22.0, 62, Seed) : Why == Climb ? Pick(12.0, 28.0, 63, Seed)
			                                                                     : Pick(8.0, 14.0, 64, Seed);
			const double Least = Why == Sprint ? LeastSprint : LeastUp;
			if (Since >= Least && (Lost > 0.8 || Since >= Most) && bTop)
			{
				Go(false, Seated);
			}
		}
		if (bUp)
		{
			Ease(Rock, Why == Sprint ? 8.0 : 6.0, 0.5);
		}
		// On extensions one hand goes to the base bar, then the other, then the hips rise; and the
		// other way round going down.
		if (In.bAero)
		{
			bGently = !bUp && Up() < 0.01 && (bGently || Moments.bBase || std::max(Grip[0].At(), Grip[1].At()) < 0.01);
			const bool bHands = bUp || Up() > 0.15 || Moments.bBase;
			const double Each = bGently ? 1.3 : 0.74 * Seconds, Along = bGently ? 0.985 : 0.6;
			Grip[1].Step(bHands ? 1.0 : 0.0, Each, Dt);
			Grip[0].Step((bHands ? Grip[1].At() > Along : Grip[1].At() > (bGently ? 0.015 : 0.4)) ? 1.0 : 0.0, Each, Dt);
		}
		else
		{
			Grip[0] = Grip[1] = {};
		}
		const bool bRise = bUp && (!In.bAero || std::min(Grip[0].At(), Grip[1].At()) > 0.9);
		Body.Step(bRise ? 1.0 : 0.0, Seconds, Dt);
	}
};

// How far the over-the-bars view goes with the rider right up: a little up and forward, and tipped
// down to keep the bars in the frame. Kept small for comfort, and it doesn't rock with the bike.
inline constexpr FVec StandEye{3.0, 0.0, 5.0};
inline constexpr double StandEyeTip = 2.5;
// The heels rise as the hips go over the pedals; the shoe and its pedal tip together.
inline constexpr double StandHeel = 8.0;

struct FOffsets
{
	bool bActive = false;     // false: Motion is Off, so only the steering moves the hands
	FVec PelvisShift;
	FTurn Pelvis, Spine;      // Spine is shared by its three bones
	FTurn Head;               // against the bike, not the chest
	double Shoulder[2] = {};  // each shoulder's lift, degrees about its collarbone's root
	double Elbow[2] = {};     // each elbow's drop, degrees about the shoulder-wrist line
	double Knee[2] = {};      // each knee's opening, degrees about the hip-ankle line
	double Grip[2] = {};      // the wrist's roll over the bar, degrees
	double Flex = 0.0;        // degrees more the elbows may bend, for a torso settled low
	double Stand = 0.0;       // 0 in the saddle .. 1 stood on the pedals
	double Base[2] = {};      // each hand, 0 on the aero extension .. 1 on the base bar
	double Rock = 0.0;        // degrees the bike rocks under a standing rider, who doesn't
	double Crank = 0.0;       // radians
	FVec Eye;                 // the over-the-bars view's rise
	double EyeTip = 0.0;      // and its tip down, degrees
	double EyeYaw = 0.0;      // and its turn in a glance over the shoulder, right positive, degrees
	FAct Act;                 // the one-off movement under way
};

// How far the back arches in a stretch, degrees.
inline constexpr double ArchBack = 13.0;

// Everything the rider's own movement remembers. Reset by assigning a fresh one.
struct FMotion
{
	std::uint32_t Seed = 606;
	double Time = 0.0;       // s of unpaused riding
	double BreathPhase = 0.0; // breaths
	double Labour = 0.0;     // effort as the lungs feel it: slower than the legs
	double Scale = 0.0;
	double Rough = 0.0;
	double Wind = 0.0;       // 0 up to 35 km/h .. 1 at 70
	FFollow Turn, Gaze, Pedalling, Coasting;
	FFollow Pace;            // the speed, and so how hard the rider is slowing
	FFollow Tuck;            // 0 sat up .. 1 settled low for a fast, easy stretch
	bool bPaced = false;
	FStand Stand;            // out of the saddle
	FMoments Moments;        // a drink, a glance, a change of grip

	void Step(const FInput& In)
	{
		if (!(In.Dt > 0.0))
		{
			return;
		}
		const double Dt = std::min(In.Dt, 0.25); // a hitch mustn't throw the rider
		const auto Ease = [Dt](double& X, double To, double Tau) { X += (To - X) * (1.0 - std::exp(-Dt / Tau)); };
		const double Lean = std::atan(In.Speed * In.Speed * In.CurveSoon / 9.81) / Rad / 13.5;
		const double Going = std::clamp((In.Speed - 1.0) / 3.0, 0.0, 1.0);
		Turn.Step(std::clamp(Lean, -1.0, 1.0), 4.5, Dt);
		Gaze.Step(std::clamp(In.CurveExit * 30.0, -1.0, 1.0) * Going, 4.0, Dt);
		const double Legs = std::clamp(In.Cadence / 50.0, 0.0, 1.0);
		Pedalling.Step(Legs, 6.0, Dt);
		Coasting.Step((1.0 - Legs) * Going, 4.0, Dt);
		if (!bPaced) // a ride picked up at speed hasn't just sped up
		{
			Pace.X = In.Speed;
			bPaced = true;
		}
		Pace.Step(In.Speed, 3.0, Dt);
		Wind = WindOf(Pace.X);
		// Low while it's fast and easy; up again to pedal hard, to brake, or for a bend.
		const double Quick = SmoothStep((Pace.X - FastFrom) / (50.0 / 3.6 - FastFrom));
		const double Idle = 1.0 - SmoothStep((In.Effort - 0.2) / 0.7);
		const double Slowing = SmoothStep((-Pace.V - 0.4) / 1.2);
		Tuck.Step(Quick * Idle * (1.0 - Slowing) * (1.0 - 0.6 * std::min(std::abs(Lean), 1.0)), 2.2, Dt);
		const double Base[2] = {Stand.Grip[0].At(), Stand.Grip[1].At()};
		Moments.Step(In, Lean, Stand.Why != FStand::Coast && (Stand.bUp || Stand.Up() > 0.0), Stand.Up(), Base, Seed, Dt);
		Stand.Step(In, Lean, Moments, Seed, Dt);
		Ease(Labour, std::clamp(In.Effort, 0.0, 2.0) * 0.5, 7.0);
		Ease(Rough, std::clamp(In.Rough, 0.0, 1.0), 0.3);
		Ease(Scale, std::max(In.Scale, 0.0), 0.4);
		if (In.Scale <= 0.0 && Scale < 1e-3)
		{
			Scale = 0.0;
		}
		Time += Dt;
		BreathPhase += Dt * (15.0 + 23.0 * Labour) / 60.0;
		BreathPhase -= std::floor(BreathPhase);
	}

	FOffsets Offsets(const FInput& In) const
	{
		FOffsets O;
		if (In.Scale <= 0.0) // Off is off at once
		{
			return O;
		}
		O.bActive = true;
		const auto Drift = [this](std::uint32_t Channel, double Period)
		{ return Noise(Time / Period + 0.37 * Channel, Channel, Seed); };
		const double Hard = std::clamp(In.Effort, 0.0, 2.0) * 0.5;
		const double Wander = 0.7 + 0.5 * Labour; // calm when easy, restless when hard
		const double Bend = Turn.X, Look = Gaze.X;

		// The stroke: +1 with the right leg pushing, -1 with the left. The chest goes with the
		// pushing leg, and the arm on that side pulls.
		const double Push = std::cos(In.Crank - 0.15) * Pedalling.X;
		const double Twice = std::cos(2.0 * In.Crank - 0.5) * Pedalling.X;
		const double Stroke = 0.25 + 0.75 * Hard;

		// In quicker than out, with a rest between breaths when the effort is low.
		const double P = BreathPhase, In0 = 0.42;
		const double Lung = P < In0 ? 0.5 - 0.5 * std::cos(Pi * P / In0) : 0.5 + 0.5 * std::cos(Pi * (P - In0) / (1.0 - In0));
		const double Breath = (Lung - 0.5) * (0.6 + 1.6 * Labour);

		O.PelvisShift = {0.25 * Wander * Drift(1, 13.7),
		                 0.55 * Wander * Drift(2, 11.3) + 0.25 * Wander * Drift(3, 4.7) + 0.9 * Bend, 0.0};
		O.Pelvis = {0.5 * Wander * Drift(4, 9.1) + 0.8 * Bend, 0.0, 0.5 * Wander * Drift(5, 7.9) + 0.8 * Bend};
		O.Spine = {1.1 * Stroke * Push + 0.7 * Wander * Drift(6, 6.7) + 4.0 * Bend,
		           0.5 * Stroke * Twice + 0.8 * Wander * Drift(7, 10.3) - 0.8 * Breath + 0.8 * std::abs(Bend),
		           0.9 * Stroke * Push + 0.7 * Wander * Drift(8, 8.9) + 2.5 * Bend + 2.0 * Look};
		// The head stays closer to level than the bike, and looks where the road goes.
		O.Head = {1.0 * Wander * Drift(9, 7.3) - 0.5 * std::clamp(In.BikeRoll, -22.0, 22.0),
		          1.3 * Wander * Drift(10, 5.9) + 0.6 * Stroke * Twice - 0.3 * Breath,
		          2.0 * Wander * Drift(11, 8.3) + 1.0 * Drift(12, 3.1) + 11.0 * Look};
		// The wind at speed, on top of the legs' work: gusts that swell and die on the head and
		// shoulders, and slow corrections against them. A rider working hard holds firmer.
		const double Swell = 0.65 + 0.35 * Drift(50, 3.7);
		const double Gust = Wind * Swell * (1.0 - 0.35 * Hard);
		const double Steady = Wind * (1.0 - 0.35 * Hard);
		O.Head = O.Head + FTurn{0.7 * Gust * Drift(51, 0.83), 0.9 * Gust * Drift(52, 0.71), 0.8 * Gust * Drift(53, 0.97)};
		O.Spine = O.Spine + FTurn{0.5 * Gust * Drift(54, 1.13) + 0.9 * Steady * Drift(55, 2.3), 0.4 * Gust * Drift(56, 1.31),
		                          0.7 * Steady * Drift(57, 2.9)};
		// Settled low: the back comes down about the hips and the elbows fold to let it.
		const double Low = std::clamp(Tuck.X, 0.0, 1.0);
		O.PelvisShift.X -= 0.6 * Low;
		O.Spine.Pitch += 9.0 * Low;
		O.Flex = 10.0 * Low;
		for (int S = 0; S < 2; ++S)
		{
			const double Side = S == 0 ? -1.0 : 1.0;
			const std::uint32_t Own = 20 + 10 * S;
			const double Inside = std::max(Side * Bend, 0.0), Outside = std::max(-Side * Bend, 0.0);
			const double Buzz = Rough * (0.7 * Drift(Own + 1, 0.29) + 0.5 * Drift(Own + 2, 0.47));
			O.Shoulder[S] = 0.8 * Wander * Drift(Own + 3, S ? 5.3 : 6.1) + 1.4 * Breath -
			                0.7 * Stroke * Side * Push - 1.5 * Inside + 0.3 * Buzz;
			O.Elbow[S] = 1.8 * Wander * Drift(Own + 4, S ? 4.3 : 3.7) + 2.6 * Stroke * Side * Push +
			             9.0 * Inside - 2.0 * Outside + 0.8 * Buzz - 0.8 * Breath;
			O.Shoulder[S] += 0.6 * Gust * Drift(Own + 7, S ? 0.91 : 1.07);
			O.Elbow[S] += 1.2 * Steady * Drift(Own + 8, S ? 1.9 : 2.3) + 2.0 * Low;
			O.Knee[S] = Coasting.X * 7.0 * Inside + 0.4 * Wander * Drift(Own + 5, S ? 6.9 : 8.1);
			O.Grip[S] = 0.7 * Drift(Own + 6, S ? 9.7 : 12.1) + 0.25 * Buzz;
		}
		const double K = std::min(Scale, 1.6);
		O.PelvisShift = O.PelvisShift * K;
		O.Pelvis = O.Pelvis * K;
		O.Spine = O.Spine * K;
		O.Head = O.Head * std::min(K, 1.3);
		for (int S = 0; S < 2; ++S)
		{
			O.Shoulder[S] *= K;
			O.Elbow[S] *= K;
			O.Knee[S] *= K;
			O.Grip[S] *= std::min(K, 1.2);
			O.Shoulder[S] = Soft(O.Shoulder[S], 7.0);
			O.Elbow[S] = Soft(O.Elbow[S], 20.0);
		}
		O.Flex *= std::min(K, 1.0);
		O.Spine = Soft(O.Spine, 12.0, 16.0, 13.0);
		O.Head = Soft(O.Head, 22.0, 9.0, 24.0);

		// Standing, whole at any Motion level, as half out of the saddle is no posture; the view's
		// rise and the bike's rock are what the setting scales.
		O.Stand = Stand.Up();
		O.Crank = In.Crank;
		O.Rock = In.Rock * O.Stand;
		O.Head.Roll -= O.Rock * (1.0 - 0.5 * std::min(K, 1.3)); // the rest of the rock: the head stays level
		O.Eye = StandEye * (O.Stand * K);
		O.EyeTip = StandEyeTip * O.Stand * K;
		for (int S = 0; S < 2; ++S)
		{
			O.Base[S] = Stand.Grip[S].At();
		}
		Lay(Moments.Act(), K, O);
		return O;
	}

	// The body's part in a one-off movement: whole at any Motion level, which sets how often they come
	// and how far the view goes with them.
	static void Lay(const FAct& Act, double K, FOffsets& O)
	{
		O.Act = Act;
		const auto Over = [](double U, double From, double To) { return SmoothStep((U - From) / (To - From)); };
		if (Act.Kind == FMoments::Drink)
		{
			// Down to the cage, eyes on it, then up with the head back.
			const double Down = Over(Act.U[1], 0.4, 1.5) * (1.0 - Over(Act.U[1], 2.1, 3.1));
			const double Sip = Over(Act.U[1], 3.0, FMoments::DrinkEnd);
			O.Spine = O.Spine + FTurn{6.0 * Down, 8.0 * Down - 4.0 * Sip, -3.0 * Down};
			O.Head = O.Head + FTurn{0.0, 13.0 * Down - (4.0 + 14.0 * Act.Tip) * Sip, 6.0 * Down};
		}
		else if (Act.Kind == FMoments::Shake)
		{
			const double Out = Over(Act.U[Act.bLeft ? 0 : 1], 0.3, FMoments::ShakeEnd), Side = Act.bLeft ? -1.0 : 1.0;
			O.Spine = O.Spine + FTurn{-1.5 * Side * Out, -1.5 * Out, 1.5 * Side * Out};
			O.Head = O.Head + FTurn{0.0, 3.0 * Out, 7.0 * Side * Out};
		}
		O.Spine = O.Spine + FTurn{1.5 * Act.Look, 0.0, 13.0 * Act.Look};
		O.Head = O.Head + FTurn{2.0 * Act.Look, 2.0 * std::abs(Act.Look), 62.0 * Act.Look};
		O.EyeYaw = 24.0 * Act.Look * std::min(K, 1.0);
		O.Spine.Pitch -= ArchBack * Act.Arch;
		O.Head.Pitch -= 5.0 * Act.Arch;
		if (Act.Kind == FMoments::SitUp)
		{
			O.Eye = O.Eye + FVec{-2.0, 0.0, 5.0} * (Act.Sit * K);
			O.EyeTip += 2.0 * Act.Sit * K;
		}
	}

	// How far the pedals rock the bike each way with the rider up, degrees.
	double StandRock() const { return Stand.Rock * std::min(Scale, 1.25); }
};

// Coasting through a hard bend, the outside pedal goes down. Turns a free crank the short way to
// it, no faster than an easy pedal stroke; Bend is FMotion's Turn. Returns the new crank angle.
inline double OutsidePedalDown(double Crank, double Bend, double Dt)
{
	const double Want = std::clamp((std::abs(Bend) - 0.35) / 0.25, 0.0, 1.0);
	if (Want <= 0.0 || !(Dt > 0.0))
	{
		return Crank;
	}
	const double Down = Bend < 0.0 ? 0.5 * Pi : 1.5 * Pi; // a left bend's outside pedal is the right
	const double Off = std::remainder(Down - Crank, 2.0 * Pi);
	const double Most = 3.5 * Want * Dt;
	return Crank + std::clamp(Off * (1.0 - std::exp(-4.0 * Want * Dt)), -Most, Most);
}

// How much the pedals want holding level: coasting fast, and not in a bend that wants the outside one
// down.
inline double PedalsLevel(const FMotion& M)
{
	const double Fast = SmoothStep((M.Pace.X - FastFrom) / (45.0 / 3.6 - FastFrom));
	return M.Coasting.X * (M.Moments.bRise || M.Stand.Why == FStand::Coast ? 1.0 : Fast) *
	       (1.0 - SmoothStep((std::abs(M.Turn.X) - 0.2) / 0.15));
}

// Coasting fast, the pedals come level the short way, whichever is ahead. Returns the crank's angle.
inline double LevelPedals(double Crank, double Want, double Dt)
{
	if (Want <= 0.0 || !(Dt > 0.0))
	{
		return Crank;
	}
	const double Off = std::remainder(-Crank, Pi);
	const double Most = 3.0 * Want * Dt;
	return Crank + std::clamp(Off * (1.0 - std::exp(-4.0 * Want * Dt)), -Most, Most);
}

// ---- The pose ----

// How much of the movement a fit can take.
struct FTune
{
	double Body = 1.0;  // the pelvis, back and shoulders
	double Elbow = 1.0; // the elbows' swing
	double Flex = 14.0; // degrees an elbow may bend or straighten from the take's
	bool bOver = false; // the arms seen over the bars: standing, they go with the view
	// On a TT's base bar, degrees: how far the elbow swings round the arm, and how far the skin's
	// hinge is from the way the take's arm bows; and how far the shoulders sink under the view, cm.
	double Swing = 0.0, Hinge = 0.0, Sink = 0.0;
	double Pads = 0.0; // 1 where arm rests hold the elbows, and the shoulder blades take up the body's movement
	double BareDrop = 0.0; // cm a rolled forearm sinks to seat its flat side on the rest
	double Unfold = 0.0; // degrees to lift the folded chest toward upright around the shoulder line
};
inline constexpr FTune RoadTune{1.0, 1.0, 14.0};
inline constexpr FTune AeroTune{0.4, 0.4, 5.0, false, 0.0, 0.0, 0.0, 1.0};
inline constexpr FTune CockpitTune{0.55, 1.0, 9.0, true}; // the folded shoulders stay out of the frame
inline constexpr FTune AeroCockpitTune{0.3, 0.4, 5.0, true, -140.0, 120.0, 6.0, 0.0, 0.5, 40.0};

// Turns a bone about its own joint, or moves it, with every bone below it.
inline void Move(FPose& P, int Bone, const FRot& R, const FVec& Shift = {})
{
	bool Below[BoneCount] = {};
	const FVec Pivot = P[Bone].At;
	for (int I = Bone; I < BoneCount; ++I)
	{
		Below[I] = I == Bone || (BoneParents[I] >= 0 && Below[BoneParents[I]]);
		if (Below[I])
		{
			P[I].At = Pivot + Shift + R * (P[I].At - Pivot);
			P[I].Rot = (R * P[I].Rot).Normal();
		}
	}
}

// How far apart a limb's ends are with its middle joint bent by this much (0 is straight).
inline double Span(double A, double B, double BendDeg)
{
	return std::sqrt(std::max(A * A + B * B + 2.0 * A * B * std::cos(BendDeg * Rad), 0.0));
}
inline double BendOf(double A, double B, double Apart)
{
	return std::acos(std::clamp((Apart * Apart - A * A - B * B) / (2.0 * A * B), -1.0, 1.0)) / Rad;
}

// Puts a limb's end on Goal: bends the middle joint and turns the upper bone, keeping the plane the
// take bends it in, swung by Swivel. Hinge moves that plane without turning the bones with it. Was
// holds the take's limb. The bones never stretch.
inline void PlaceLimb(FPose& P, const FPose& Was, int Upper, const FBone& Goal, double SwivelDeg, double HingeDeg = 0.0)
{
	const int Mid = Upper + 1, End = Upper + 2;
	const FVec S0 = Was[Upper].At, M0 = Was[Mid].At, E0 = Was[End].At;
	const double A = Length(M0 - S0), B = Length(E0 - M0);
	const FVec Ahead{1.0, 0.0, 0.0};
	const FVec Axis0 = Unit(E0 - S0, Ahead);
	const FVec Bow = (M0 - S0) - Axis0 * Dot(M0 - S0, Axis0);
	const FVec Pole0 = About(Axis0, HingeDeg * Rad) * Unit(Bow, {0.0, 0.0, -1.0});
	const FVec S = P[Upper].At, Reach = Goal.At - S;
	const FVec Axis = Unit(Reach, Axis0);
	const FVec Pole = About(Axis, SwivelDeg * Rad) * (Between(Axis0, Axis) * Pole0);
	const double D = std::clamp(Length(Reach), std::abs(A - B) + 0.01, A + B - 1e-6);
	const double Along = (A * A - B * B + D * D) / (2.0 * D);
	const FVec M = S + Axis * Along + Pole * std::sqrt(std::max(A * A - Along * Along, 0.0));
	const FVec E = S + Axis * D;
	// Each bone keeps the take's twist about the limb's plane.
	const auto Turned = [](const FVec& From, const FVec& FromPole, const FVec& To, const FVec& ToPole)
	{
		const FRot Swing = Between(From, To);
		const FVec X = Swing * FromPole;
		const FVec Y = Unit(ToPole - To * Dot(ToPole, To), X);
		return About(To, std::atan2(Dot(Cross(X, Y), To), Dot(X, Y))) * Swing;
	};
	const auto Square = [](const FVec& Off, const FVec& Dir) { return Unit(Off - Dir * Dot(Off, Dir), Off); };
	const FVec U0 = Unit(M0 - S0, Axis0), L0 = Unit(E0 - M0, Axis0);
	const FVec U = Unit(M - S, Axis), L = Unit(E - M, Axis);
	P[Upper].Rot = (Turned(U0, Square(Pole0, U0), U, Pole) * Was[Upper].Rot).Normal();
	P[Mid] = {M, (Turned(L0, Square(Pole0, L0), L, Pole) * Was[Mid].Rot).Normal()};
	P[End] = {E, Goal.Rot};
}

// The TT bike's grips (bike/build_bike.py's bar_path and build_aerobar), right side: the middle of
// the fist and the way the bar runs through it.
struct FGrip
{
	FVec At, Along;
};
inline constexpr FGrip Extension{{67.24, 5.5, 105.37}, {0.459, 0.0, 0.888}};
inline constexpr FGrip BaseBar{{57.5, 18.6, 88.3}, {0.995, 0.0, 0.1}};

// A fist holds the extension's rising end thumb up, palm in. From outside it holds the base bar's
// horn just so, tipped forward. Over the bars, where the elbows stay low and wide, that would break
// the wrist: there it tips only part of the way and rolls over the horn, degrees, palm down.
inline constexpr double OverTip = 0.2, OverRoll = 20.0;
inline FVec PalmOf(const FBone& Hand, bool bRight)
{
	return Hand.Rot * (bRight ? FistInHand : FVec{-FistInHand.X, FistInHand.Y, FistInHand.Z});
}
// On its way between the bars the forearm has to clear its arm rest's raised edge: the hand lifts by
// HopLift, cm, and the elbow swings by HopSwing, degrees, most just after the hand leaves the
// extension, and the hand crosses once that is under way. T goes from the extension (0) to the base
// bar (1).
inline constexpr double HopLift = 8.0, HopSwing = -65.0;
inline double Hop(double T)
{
	const double X = std::pow(T, 0.34);
	return 16.0 * X * X * (1.0 - X) * (1.0 - X);
}
// A hand part way from the extension (T 0) to the base bar (1): lifted clear, over, and down, the
// fist turning about its palm from the one bar to the other.
inline FBone Regrip(const FBone& Hand, bool bRight, double T, bool bOver = false)
{
	const auto Mirror = [bRight](const FVec& V) { return bRight ? V : FVec{V.X, -V.Y, V.Z}; };
	const FVec From = Hand.At + PalmOf(Hand, bRight), To = Mirror(BaseBar.At);
	const FVec Horn = Unit(Mirror(BaseBar.Along), {1.0, 0.0, 0.0});
	const FRot Whole = Between(Unit(Mirror(Extension.Along), {1.0, 0.0, 0.0}), Horn);
	const double Tip = bOver ? OverTip : 1.0, Roll = bOver ? (bRight ? OverRoll : -OverRoll) : 0.0;
	const double Lift = HopLift * Hop(T);
	T = std::pow(T, 1.4);
	const FRot Turn = About(Horn, Roll * T * Rad) * Mix(FRot{}, Whole, Tip * T);
	const FVec Fist = Lerp(From, To, T) + FVec{0.0, 0.0, Lift};
	return {Fist + Turn * (Hand.At - From), (Turn * Hand.Rot).Normal()};
}

// Where the hands and feet belong with the rider this far up. The pedals turn on their spindles, at
// the ends of 17.25 cm cranks about the bottom bracket (RidePawn.cpp's PosePedals).
inline constexpr FVec BottomBracketAt{0.0, 0.0, 26.9};
inline constexpr double CrankArm = 17.25;
// The arms come down steeper on the hoods, so the hands roll forward over them about the knuckles.
inline constexpr FVec HoodKnuckles{7.0, 0.0, -3.0};
inline constexpr double StandRoll = 14.0;
inline FContacts Standing(FContacts On, const FOffsets& O, bool bOver = false)
{
	const FRot Heel = FTurn{0.0, StandHeel * O.Stand, 0.0}.Rot();
	for (int S = 0; S < 2; ++S)
	{
		if (O.Base[S] > 0.0)
		{
			On.Hand[S] = Regrip(On.Hand[S], S == 1, O.Base[S], bOver);
		}
		if (O.Stand > 0.0 && !bOver)
		{
			const FRot Over = FTurn{0.0, StandRoll * O.Stand, 0.0}.Rot();
			const FVec Held = O.Base[S] > 0.0 ? PalmOf(On.Hand[S], S == 1) : HoodKnuckles;
			On.Hand[S].At = On.Hand[S].At + Held - Over * Held;
			On.Hand[S].Rot = (Over * On.Hand[S].Rot).Normal();
		}
		if (O.Stand > 0.0)
		{
			const double Arm = S == 1 ? CrankArm : -CrankArm;
			const FVec Spindle = BottomBracketAt + FVec{Arm * std::cos(O.Crank), 0.0, -Arm * std::sin(O.Crank)};
			const FVec Off{On.Foot[S].At.X - Spindle.X, 0.0, On.Foot[S].At.Z - Spindle.Z};
			On.Foot[S].At = On.Foot[S].At - Off + Heel * Off;
			On.Foot[S].Rot = (Heel * On.Foot[S].Rot).Normal();
		}
	}
	return On;
}

// The smaller of two, rounded off within K of each other so a limit is met without a kink.
inline double SoftMin(double A, double B, double K)
{
	const double H = K > 1e-6 ? std::max(K - std::abs(A - B), 0.0) / K : 0.0;
	return std::min(A, B) - 0.25 * H * H * K;
}

// Right up: the hips this far from the saddle, just behind the bottom bracket, and the elbows bent
// this much. The share of the bike's rock the body doesn't follow; it all but stays put while the
// bike goes under it, about the tyres.
inline constexpr FVec StandShift{17.0, 0.0, 4.0};
inline constexpr double StandElbow = 38.0, StandStill = 0.85;
// The base bar is wider and lower than the hoods, and the far elbow would lock at full rock.
inline constexpr double BaseElbow = 60.0;
inline double StandBend(double Base) { return StandElbow + (BaseElbow - StandElbow) * Base; }

// How far to tip the body back about the hips for the elbows to bend by Bend, degrees, nose
// down positive. The takes' backs differ by effort and fit; standing, they come to one posture.
inline double StandPitch(const FPose& P, const FContacts& On, const FVec& Shift, double Bend)
{
	const FVec Hip = P[Pelvis].At + Shift;
	const FVec Shoulders = (P[UpperArmL].At + P[UpperArmR].At) * 0.5 + Shift - Hip;
	const FVec Hands = (On.Hand[0].At + On.Hand[1].At) * 0.5 - Hip;
	const double Out = 0.5 * std::abs((P[UpperArmR].At.Y - P[UpperArmL].At.Y) - (On.Hand[1].At.Y - On.Hand[0].At.Y));
	const double Arm = Span(Length(P[LowerArmR].At - P[UpperArmR].At), Length(P[HandR].At - P[LowerArmR].At), Bend);
	const double Reach = std::sqrt(std::max(Arm * Arm - Out * Out, 1.0));
	const double Back = std::hypot(Shoulders.X, Shoulders.Z), Bar = std::hypot(Hands.X, Hands.Z);
	const double Open = std::acos(std::clamp((Back * Back + Bar * Bar - Reach * Reach) / (2.0 * Back * Bar), -1.0, 1.0));
	return (std::atan2(Shoulders.Z, Shoulders.X) - std::atan2(Hands.Z, Hands.X) - Open) / Rad;
}

// Seated on another grip, the back comes up or down till the elbows bend this much: on the drops, on
// the tops, and sat up. The hips tip by this share of it and the back the rest.
inline constexpr double DropsElbow = 38.0, TopsElbow = 34.0, SatElbow = 16.0, SatBase = 34.0, SitHips = 0.45;
inline double SitLean(const FPose& P, const FContacts& Held, const FContacts& On, const FOffsets& O, const FContacts* Other)
{
	const bool bBase = std::max(O.Base[0], O.Base[1]) > 0.0;
	FContacts Far = Other && !bBase ? *Other : On;
	double Bend = O.Act.Kind == FMoments::Drops ? DropsElbow : O.Act.Kind == FMoments::Tops ? TopsElbow : SatElbow;
	if (bBase)
	{
		Bend = O.Act.Kind == FMoments::SitUp ? SatBase : BaseElbow;
		Far.Hand[0] = Regrip(Held.Hand[0], false, 1.0);
		Far.Hand[1] = Regrip(Held.Hand[1], true, 1.0);
	}
	else if (O.Act.Kind != FMoments::Drops)
	{
		Far.Hand[1] = OnTops(Far.Hand[1], false);
		Far.Hand[0] = MirroredHand(OnTops(MirroredHand(Far.Hand[0]), false));
	}
	// The hips alone would tip it by StandPitch; the back, hinging higher up, tips further for the same.
	const double Whole = StandPitch(P, Far, {}, Bend);
	const FVec Shoulders = (P[UpperArmL].At + P[UpperArmR].At) * 0.5;
	const double Long = Length(Shoulders - P[Pelvis].At), Short = Length(Shoulders - P[Spine2].At);
	return Whole / (SitHips + (1.0 - SitHips) * Short / Long);
}

// The over-the-bars view's eye (RidePawn.cpp's CockpitCamera), its mouth (further off than a real one,
// or the bottle would fill the lens and be cut open by the near plane), and the lips in the head's
// own frame.
inline constexpr FVec CockpitEye{-27.0, 0.0, 120.0}, MouthOver{10.0, 3.0, -14.0}, LipsInHead{0.0, 2.95, 11.46};

// Lays the movement on a pose, then puts the hands on the bars turned by SteerDeg and the feet on
// the pedals. With Motion Off and the bars straight the take comes back as it was.
// Other is the hands on the bars' other grip, as the other view's take has them. Returns what the
// fingers do.
inline FHands Solve(FPose& P, const FContacts& Held, const FOffsets& O, double SteerDeg, const FTune& Tune,
                    const FContacts* Other = nullptr)
{
	FHands Fingers;
	const FPose Was = P;
	const double Steer = std::clamp(SteerDeg, -22.0, 22.0);
	const double Body = O.bActive ? Tune.Body : 0.0;
	const FRot Bars = Steered(SteerDeg);

	FVec Shift = O.PelvisShift * Body;
	Shift.Y = std::clamp(Shift.Y, -2.5, 2.5); // still on the saddle
	FRot Hips = (O.Pelvis * Body).Rot();
	const double Up = O.bActive ? O.Stand : 0.0;
	const FContacts On = O.bActive ? Standing(Held, O, Tune.bOver) : Held;
	if (Up > 0.0)
	{
		if (Tune.bOver)
		{
			Shift = Shift + O.Eye - FVec{0.0, 0.0, Tune.Sink * std::min(O.Base[0], O.Base[1])};
		}
		else
		{
			// Lowest with a leg pushing, highest as the pedals pass top and bottom.
			Shift = Shift + (StandShift + FVec{0.0, 0.0, -0.8 * std::cos(2.0 * O.Crank)}) * Up;
			Hips = FTurn{0.0, StandPitch(P, On, StandShift, StandBend(std::min(O.Base[0], O.Base[1]))) * Up, 0.0}.Rot() * Hips;
		}
		// The bike goes over about its tyres and the body stays, so against the bike it goes back.
		const FRot Still = FTurn{-StandStill * O.Rock, 0.0, 0.0}.Rot();
		const FVec At = P[Pelvis].At;
		Shift = Still * (At + Shift) - At;
		Hips = Still * Hips;
	}
	double Lean = 0.0; // the back's share of a new grip's posture, degrees
	if (O.bActive && O.Act.Sit > 0.0 && Tune.bOver)
	{
		Shift = Shift + O.Eye * (1.0 - Up);
	}
	else if (O.bActive && O.Act.Sit > 0.0)
	{
		const double Bow = SitLean(P, Held, On, O, Other) * O.Act.Sit * (1.0 - Up);
		Hips = FTurn{0.0, SitHips * Bow, 0.0}.Rot() * Hips;
		Lean = (1.0 - SitHips) * Bow;
	}
	if (O.bActive)
	{
		Move(P, Pelvis, Hips, Shift);
	}
	// The shoulders follow the bars round, so neither arm has to reach for them.
	// Over the bars the chest stays out of sight in a stretch: only the view rises.
	const double Arched = Tune.bOver && O.bActive ? ArchBack * O.Act.Arch * Body : 0.0;
	const FTurn Back = O.Spine * Body + FTurn{0.0, Lean + Arched, 0.5 * Steer};
	const FRot Third = (Back * (1.0 / 3.0)).Rot();
	for (const int Bone : {Spine1, Spine2, Spine3})
	{
		Move(P, Bone, Third);
	}
	const FRot Chest = Third * Third * Third * Hips;
	const FRot Face = O.Head.Rot(); // no turn when Off: the head looks up the road, not at the bars
	Move(P, Neck, Mix(Chest, Face, 0.5) * Chest.Inverse());
	Move(P, Head, Face * Mix(Chest, Face, 0.5).Inverse());

	for (int S = 0; S < 2; ++S)
	{
		const double Side = S == 0 ? -1.0 : 1.0;
		const int Collar = S == 0 ? ClavicleL : ClavicleR, Upper = Collar + 1;
		// The hand turns with the bars; a change of grip rolls the wrist over the knuckles, which
		// stay where they hold the bar.
		FBone Hand{SteerPivot + Bars * (On.Hand[S].At - SteerPivot), (Bars * On.Hand[S].Rot).Normal()};
		if (O.bActive)
		{
			Move(P, Collar, FTurn{-Side * O.Shoulder[S] * Body, 0.0, 0.0}.Rot());
			const FVec Forearm = Unit(Was[Upper + 2].At - Was[Upper + 1].At, {1.0, 0.0, 0.0});
			const FVec Knuckles = Hand.At + Bars * Forearm * 8.0;
			const FRot Roll = About(Bars * FVec{0.0, 1.0, 0.0}, std::clamp(O.Grip[S], -1.5, 1.5) * Rad);
			Hand = {Knuckles + Roll * (Hand.At - Knuckles), (Roll * Hand.Rot).Normal()};
		}
		FReach Reach;
		const double Off = O.bActive ? std::min(4.0 * O.Act.U[S], 1.0) : 0.0;
		if (Off > 0.0)
		{
			const FVec Mouth = Tune.bOver ? CockpitEye + O.Eye + MouthOver : P[Head].At + P[Head].Rot * LipsInHead;
			const FBone There = Other ? Other->Hand[S] : Held.Hand[S];
			Reach = ReachOf(O.Act, S, {Hand, There, Tune.bOver ? Held.Hand[S] : There, Bars, Mouth, Tune.bOver});
			Hand = Reach.Hand;
			Fingers.Of[S] = Reach.Fingers;
		}
		// Bound how far the elbow bends or straightens, and let the shoulder blade give the rest:
		// a nearly straight arm would otherwise throw its elbow out for a small move.
		const double A = Length(Was[Upper + 1].At - Was[Upper].At), B = Length(Was[Upper + 2].At - Was[Upper + 1].At);
		const double Took = BendOf(A, B, Length(Was[Upper + 2].At - Was[Upper].At));
		// The base bar is nearer than the extensions, so a TT rider's elbows fold until the hips rise,
		// and over the bars, whose view stays low, they stay folded.
		const double Folded = Took + 24.0 * O.Base[S];
		const double Bend = Tune.bOver ? Folded : Folded + (StandBend(O.Base[S]) - Folded) * Up;
		// Stood up, and with a hand on its way between grips, the arm is free of the take's bend.
		// It frees up as soon as the hand leaves, or the first of the reach would tug the shoulder.
		const double Still = 1.0 - std::max(std::min(4.0 * O.Base[S], 1.0), Off);
		const double Free = std::max({Up, 1.0 - Still * Still, O.bActive ? O.Act.Sit : 0.0});
		const double Flex = (Tune.Flex + O.Flex * Tune.Elbow) * (1.0 - Free) + 34.0 * Free + 1.2 * std::abs(Steer);
		const double Least = std::max(Bend - Flex, std::min(Bend, 10.0 + 4.0 * Free));
		const double Far = Span(A, B, Least + (std::min(Least, 14.0) - Least) * Off);
		const double Near = Span(A, B, std::min(Bend + Flex, 125.0) * (1.0 - Off) + 138.0 * Off);
		const double Rests = O.bActive ? Tune.Pads * (1.0 - Free) : 0.0;
		const FVec Rest = SteerPivot + Bars * (Was[Upper + 1].At - SteerPivot);
		const FVec Root = P[Collar].At;
		const double Bone = Length(P[Upper].At - Root);
		FVec Joint = P[Upper].At;
		for (int Pass = 0; Pass < 6; ++Pass)
		{
			const double D = Length(Joint - Hand.At);
			// Standing, the shoulders move enough to come up against both limits every stroke.
			const double Apart = -SoftMin(-SoftMin(D, Far, 4.0 * Free), -Near, 4.0 * Free);
			const FVec Hung = Hand.At + (Joint - Hand.At) * (Apart / std::max(D, 1e-6));
			const FVec Want = Lerp(Hung, Rest + Unit(Joint - Rest, {0.0, 0.0, 1.0}) * A, Rests);
			Joint = Root + Unit(Want - Root, {0.0, Side, 0.0}) * Bone;
		}
		Move(P, Collar, Between(Unit(P[Upper].At - Root, {0.0, Side, 0.0}), Unit(Joint - Root, {0.0, Side, 0.0})));
		const double Out = std::clamp(O.Elbow[S] * Tune.Elbow, -12.0, 20.0) + (Tune.Swing + Tune.Hinge) * O.Base[S] + HopSwing * Hop(O.Base[S]);
		const double Swivel = O.bActive ? -Side * Out : 0.0, Hinge = O.bActive ? Side * Tune.Hinge * O.Base[S] : 0.0;
		PlaceLimb(P, Was, Upper, Hand, Swivel, Hinge);
		// Swings the elbow on to its rest, or the way a hand off the bars wants it.
		const auto Swing = [&](const FVec& Want, double Share)
		{
			const FVec Arm = Unit(Hand.At - P[Upper].At, {1.0, 0.0, 0.0});
			const FVec Is = P[Upper + 1].At - P[Upper].At;
			const double Round = std::atan2(Dot(Cross(Is, Want), Arm), Dot(Is, Want) - Dot(Is, Arm) * Dot(Want, Arm));
			PlaceLimb(P, Was, Upper, Hand, Swivel + Share * Round / Rad, Hinge);
		};
		if (Rests > 0.0)
		{
			Swing(Rest - P[Upper].At, Rests);
		}
		if (Off > 0.0 && Reach.Pointed > 0.0)
		{
			Swing(Reach.Elbow, Reach.Pointed);
		}
		PlaceLimb(P, Was, S == 0 ? ThighL : ThighR, On.Foot[S], O.bActive ? -Side * std::clamp(O.Knee[S], -4.0, 12.0) : 0.0);
	}
	return Fingers;
}

// Twist of a child about its parent's axis, in degrees relative to the mesh's bind pose.
inline double TwistOf(const FPose& P, int Child, const FRot& AtRest)
{
	const FRot Parent = P[Child - 1].Rot.Inverse();
	const FVec Along = Unit(Parent * (P[Child].At - P[Child - 1].At), {1.0, 0.0, 0.0});
	const FRot Off = Parent * P[Child].Rot * AtRest.Inverse();
	return std::remainder(2.0 * std::atan2(Dot({Off.X, Off.Y, Off.Z}, Along), Off.W), 2.0 * Pi) / Rad;
}

// The folded take winds the sleeve around the shoulder. Share that roll with the clavicle
// before IK, while the take is still at its fixed grip (a reach can cross the +/-180 seam).
// Rotate about the collarbone itself so neither end nor any child in component space moves.
inline void SettleShoulders(FPose& P, const FRot (&UpperAtRest)[2], const FTune& Tune)
{
	// With both elbows tucked into the TT pads, the horizontal chest folds through
	// the sleeves. Pivot the body away from the arms about the shoulder line. Both
	// sockets stay put; the arms keep the take's pad and grip contacts for IK.
	if (Tune.Unfold != 0.0)
	{
		const FVec Pivot = P[UpperArmL].At;
		const FRot Lift = About(Unit(P[UpperArmR].At - Pivot, {0.0, 1.0, 0.0}), -Tune.Unfold * Rad);
		for (int I = 0; I < BoneCount; ++I)
		{
			if ((I >= UpperArmL && I <= HandL) || (I >= UpperArmR && I <= HandR))
			{
				continue;
			}
			P[I].At = Pivot + Lift * (P[I].At - Pivot);
			P[I].Rot = (Lift * P[I].Rot).Normal();
		}
	}

	for (int S = 0; S < 2; ++S)
	{
		const int Upper = S ? UpperArmR : UpperArmL;
		FBone& Collar = P[Upper - 1];
		const FVec Axis = Unit(P[Upper].At - Collar.At, {0.0, 1.0, 0.0});
		const double Twist = TwistOf(P, Upper, UpperAtRest[S]);
		Collar.Rot = (About(Axis, 0.5 * Twist * Rad) * Collar.Rot).Normal();
	}
}

// How far an arm still lies on its aerobar rest, 0..1: none on the base bar or with its hand away.
inline double OnRest(const FOffsets& O, int S)
{
	return O.bActive ? 1.0 - std::max(std::clamp(O.Base[S], 0.0, 1.0), std::clamp(4.0 * O.Act.U[S], 0.0, 1.0)) : 1.0;
}

// The wrist weights cross from forearm to hand within 12 mm either side of the joint.
// Spread the grip roll up the arm instead of pinching that ring. Over the bars the biceps
// take a share too, so the extra forearm rotation doesn't simply move the crease to the
// elbow. The hands stay fixed; Drop seats the turned forearms on the TT pads (cm).
inline void RollForearms(FPose& P, const FRot (&AtRest)[2], const double (&Drop)[2], bool bOver = false)
{
	for (int S = 0; S < 2; ++S)
	{
		const int Hand = S == 0 ? HandL : HandR, Fore = Hand - 1;
		const double Twist = TwistOf(P, Hand, AtRest[S]);
		const FVec Was = P[Fore].At - P[Hand].At;
		const FVec Out = Unit(Was, {-1.0, 0.0, 0.0});
		const FVec Now = Unit(Was - FVec{0.0, 0.0, Drop[S]}, Out);
		const FVec Shift = Now * Length(Was) - Was;
		P[Fore].Rot = (About(Now * -1.0, (bOver ? 2.0 / 3.0 : 0.5) * Twist * Rad) * Between(Out, Now) * P[Fore].Rot).Normal();
		P[Fore].At = P[Fore].At + Shift;
		FBone& Upper = P[Fore - 1];
		Upper.At = Upper.At + Shift;
		if (bOver)
		{
			const FVec Axis = Unit(P[Fore].At - Upper.At, Out);
			Upper.Rot = (About(Axis, Twist * Rad / 3.0) * Upper.Rot).Normal();
		}
	}
}
} // namespace Veloverse::Rider
