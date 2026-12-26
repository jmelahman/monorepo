// The one-off things a rider does now and then: a drink, a shaken-out hand, a glance over the
// shoulder, a change of grip, sitting up after a hard effort, a stretch while coasting down a hill.
// Plain C++, tested in tests/rider_moments_test.cpp.
//
// FMoments picks one from what the ride is doing, at random gaps of minutes, and runs each hand
// along its path. Where a hand is on its path is one number, U, in seconds from the bar: out is up,
// back is down, so a movement broken off anywhere comes back the way it went, and a bottle taken
// from the cage at Grab goes back into it at Grab. ReachOf turns U into a hand, for either view.
#pragma once

#include "RiderMath.h"

namespace Veloverse::Rider
{
// A movement as the pose needs it.
struct FAct
{
	int Kind = 0;        // FMoments::EKind
	bool bLeft = false;  // the hand that shakes, or the side looked to
	double U[2] = {};    // s along each hand's path, 0 on its own grip
	double Sit = 0.0;    // 0 the take's posture .. 1 the one that goes with the new grip
	double Look = 0.0;   // -1 over the left shoulder .. 1 over the right
	double Arch = 0.0;   // 0 .. 1 back arched in a stretch
	double Wave = 0.0;   // how hard a hand shakes, 0..1
	double Phase = 0.0;  // of the shake, turns
	double Tip = 0.0;    // 0 .. 1 bottle tipped up to drink
};

struct FMoments
{
	enum EKind : int { None, Drink, Shake, Glance, Drops, Tops, SitUp, Stretch, KindCount };
	static constexpr const char* Names[KindCount] = {"none", "drink", "shake", "glance", "drops", "tops", "situp", "stretch"};
	// The length of a hand's path, s, and where along a drink the hand has closed on the bottle.
	static constexpr double DrinkEnd = 3.9, ShakeEnd = 1.3, GripEnd = 1.6, Grab = 1.9;
	static constexpr double Settle = 3.0;      // s the road has to have suited a movement
	static constexpr double SprintAt = 1.35;   // of FTP: hands back on the bars
	static constexpr double LeastGap = 90.0, MostGap = 240.0, DrinkGap = 300.0; // s at Medium

	EKind Now = None, Last = None;
	bool bGoing = false;   // out, or holding there; false on the way back
	bool bLeft = false;
	int Times = 0;         // how many there have been, which picks the next random numbers
	double Since = 0.0;    // s since the last one ended
	double Held = 0.0, Hold = 0.0; // s at the far end, and how long to stay
	double SinceDrink = 1e3;
	double Power = 0.0, Grade = 0.0; // eased
	double Hard = 0.0, Easy = 0.0;   // s of hard effort, and of ease since
	double Suits[KindCount] = {};    // s each has suited the ride
	double U[2] = {}, V[2] = {};     // each hand along its path, and its speed
	bool bBase = false;              // the TT hands go to the base bar (FStand moves them)
	bool bRise = false;              // a stretch wants the hips up (FStand again)
	bool bKeepGlance = false;        // a glance asked for while glances were off: let it finish
	FMove Sit, Look, Arch;
	FFollow Wave, Tip;
	double Phase = 0.0;

	double Pick(double Low, double High, std::uint32_t Channel, std::uint32_t Seed) const
	{
		return Low + (High - Low) * (0.5 + 0.5 * Noise(double(Times), Channel, Seed));
	}
	double End() const { return Now == Drink ? DrinkEnd : Now == Shake ? ShakeEnd : GripEnd; }
	bool HandsOff() const { return U[0] > 0.0 || U[1] > 0.0; } // either away from its own grip
	bool HasBottle() const { return Now == Drink && U[1] > Grab; }
	static bool IsGrip(EKind Kind) { return Kind == Drops || Kind == Tops || Kind == SitUp; }

	FAct Act() const
	{
		return {Now, bLeft, {U[0], U[1]}, Sit.At(), Look.At() * (bLeft ? -1.0 : 1.0), Arch.At(), std::clamp(Wave.X, 0.0, 1.0), Phase,
		        std::clamp(Tip.X, 0.0, 1.0)};
	}

	// Whether the ride suits starting one.
	bool Suited(EKind Kind, const FInput& In, double Lean, double Asked) const
	{
		const double Bend = std::max(std::abs(Lean), std::abs(In.Speed * In.Speed * In.CurveExit / 9.81) / 0.24);
		const bool bLegs = In.Cadence > 25.0;
		if (Bend > 0.25 || In.Speed < 3.0 || Asked > 1.2)
		{
			return false;
		}
		switch (Kind)
		{
		case Drink: return In.bBottle && bLegs && Asked < 0.85 && std::abs(Grade) < 0.025 && In.Speed < 12.5;
		case Shake: return Asked < 1.0 && Grade > -0.03 && Grade < 0.06 && In.Speed < 12.5;
		case Glance: return In.bGlance && Grade > -0.04 && In.Speed < 14.0;
		case Drops: return In.bAero ? Asked < 1.0 && Grade > -0.03 && In.Speed < 12.5
		                            : bLegs && Asked > 0.55 && Grade > -0.05 && Grade < 0.02 && In.Speed > 7.0;
		case Tops: return !In.bAero && bLegs && Asked < 0.8 && Grade > -0.01 && Grade < 0.06 && In.Speed < 11.0;
		case SitUp: return Hard > 25.0 / std::max(In.Scale, 0.1) && Easy > 2.5 && Easy < 40.0 && Grade > -0.03 && In.Speed < 12.5;
		case Stretch: return !bLegs && Grade < -0.02 && In.Grade < -0.02 && In.Speed > 7.0 && In.Speed < 18.0;
		default: return false;
		}
	}

	// Whether the ride calls one off.
	bool Broken(const FInput& In, double Lean, double Asked) const
	{
		const bool bBend = std::abs(Lean) > 0.45;
		const bool bSprint = std::max(Asked, In.Power) >= SprintAt;
		if (Now == Stretch)
		{
			return bBend || In.Cadence > 25.0 || In.Speed < 5.0 || Grade > -0.005;
		}
		if (bSprint || In.Speed < 2.0)
		{
			return true;
		}
		if (IsGrip(Now)) // both hands are on the bars, so a bend only holds them there
		{
			return (Now == Tops || Now == SitUp) && Grade < -0.035;
		}
		return bBend || (Now == Glance ? !In.bGlance && !bKeepGlance : Grade < -0.045);
	}

	void Start(EKind Kind, bool bOnLeft, std::uint32_t Seed)
	{
		static constexpr double Low[KindCount] = {0.0, 2.4, 1.5, 0.45, 20.0, 15.0, 6.0, 5.0};
		static constexpr double High[KindCount] = {0.0, 3.6, 2.3, 0.9, 45.0, 35.0, 10.0, 9.0};
		++Times;
		Now = Kind;
		bLeft = bOnLeft && Kind != Drink; // the bottle is the right hand's
		bGoing = true;
		bKeepGlance = false;
		Held = 0.0;
		Hold = Pick(Low[Kind], High[Kind], 73, Seed);
		Phase = 0.0;
	}

	// One hand along its path: up to speed, on at that speed, and slower into either end.
	void Slide(int S, double To, double Rate, double Dt)
	{
		const int Parts = std::max(1, int(std::ceil(Dt * 240.0 - 1e-6)));
		const double H = Dt / Parts, Keep = std::exp(-H / 0.1);
		for (int I = 0; I < Parts; ++I)
		{
			const double Want = std::clamp((To - U[S]) * 2.4, -Rate, Rate);
			V[S] = Want + (V[S] - Want) * Keep;
			U[S] += V[S] * H;
			if (std::abs(To - U[S]) < 0.004)
			{
				U[S] = To;
				V[S] = 0.0;
				return;
			}
		}
	}

	// bStanding: out of the saddle, or about to be. Base is each TT hand's way to the base bar.
	void Step(const FInput& In, double Lean, bool bStanding, double Up, const double (&Base)[2], std::uint32_t Seed, double Dt)
	{
		if (In.Scale <= 0.0) // Motion Off keeps the hands on the bars, at once
		{
			*this = {};
			return;
		}
		const auto Ease = [Dt](double& X, double To, double Tau) { X += (To - X) * (1.0 - std::exp(-Dt / Tau)); };
		Ease(Power, In.Power, 0.8);
		Ease(Grade, In.Grade, 1.0);
		const double Asked = In.Target < 0.0 ? Power : std::max(Power, In.Target);
		SinceDrink += Dt;
		Hard = std::clamp(Hard + (Power > 1.0 ? Dt : Easy > 40.0 ? -Dt : 0.0), 0.0, 90.0);
		Easy = Power < 0.75 ? Easy + Dt : 0.0;
		for (int Kind = 1; Kind < KindCount; ++Kind)
		{
			Suits[Kind] = Suited(EKind(Kind), In, Lean, Asked) && !bStanding ? Suits[Kind] + Dt : 0.0;
		}

		if (Now == None)
		{
			Since += Dt;
			Choose(In, Seed);
		}
		else if (In.Ask < 0 || (In.Ask == 0 && bGoing && Broken(In, Lean, Asked)))
		{
			bGoing = false;
		}
		if (Now == None)
		{
			return;
		}

		// The hands: one leaves only while the other holds, and none leaves in a bend.
		const bool bHands = Now == Drink || Now == Shake || (IsGrip(Now) && !In.bAero);
		const double Far = End(), Rate = bGoing || IsGrip(Now) ? 1.0 : 1.4;
		const bool bBend = std::abs(Lean) > 0.45 && In.Ask == 0;
		for (int Turn = 0; Turn < 2 && bHands; ++Turn)
		{
			const int S = Now == Drink || (Now == Shake && !bLeft) || (IsGrip(Now) && !bLeft) ? 1 - Turn : Turn;
			const int Mate = 1 - S;
			if (Turn == 1 && !IsGrip(Now))
			{
				continue; // the other hand steers
			}
			const double To = bGoing ? Far : 0.0;
			const bool bAway = U[S] > 0.0 && U[S] < Far;
			const bool bMateHolds = U[Mate] <= 0.0 || (IsGrip(Now) && U[Mate] >= Far);
			if (bAway || (U[S] != To && bMateHolds && !(IsGrip(Now) && bBend)))
			{
				Slide(S, To, Rate, Dt);
			}
		}
		bBase = IsGrip(Now) && In.bAero && bGoing;
		bRise = Now == Stretch && bGoing;

		const bool bThere = Now == Glance    ? Look.At() > 0.95
		                    : Now == Stretch ? Up > 0.9
		                    : !bHands        ? std::min(Base[0], Base[1]) > 0.97
		                    : IsGrip(Now)    ? std::min(U[0], U[1]) >= Far
		                                     : std::max(U[0], U[1]) >= Far - 0.15;
		Held += bThere ? Dt : 0.0;
		if (Held >= Hold && In.Ask == 0)
		{
			bGoing = false;
		}
		const double Lead = In.bAero && IsGrip(Now) ? std::max(Base[0], Base[1]) : std::max(U[0], U[1]);
		// The back goes down as the first hand reaches for the drops, and up as the last one leaves them.
		const bool bLow = Now == Drops && !In.bAero && !bGoing && Lead > 0.85 * Far;
		Sit.Step(IsGrip(Now) && ((bGoing && Lead > 0.15) || bLow) ? 1.0 : 0.0, 2.6, Dt);
		Look.Step(Now == Glance && bGoing ? 1.0 : 0.0, 1.5, Dt);
		Arch.Step(Now == Stretch && bGoing && Up > 0.5 ? 1.0 : 0.0, 2.2, Dt);
		// The shake dies away before the hand sets off back, and the bottle comes down first.
		Wave.Step(Now == Shake && bGoing && bThere && Held < Hold - 0.35 ? 1.0 : 0.0, 9.0, Dt);
		Tip.Step(Now == Drink && bGoing && bThere && Held < Hold - 0.5 ? 1.0 : 0.0, 6.0, Dt);
		Phase = Now == Shake ? Phase + 4.3 * Dt : 0.0;
		SinceDrink = Now == Drink ? 0.0 : SinceDrink;

		const bool bHome = !HandsOff() && Look.At() < 1e-3 && Sit.At() < 1e-3 && Arch.At() < 1e-3 &&
		                   (!IsGrip(Now) || !In.bAero || bStanding || std::max(Base[0], Base[1]) < 1e-3) &&
		                   (Now != Stretch || Up < 1e-2);
		if (!bGoing && bHome)
		{
			Last = Now;
			Now = None;
			Hard = Last == SitUp ? 0.0 : Hard;
			Since = 0.0;
			V[0] = V[1] = 0.0;
			Sit = Look = Arch = {};
			Wave = Tip = {};
			bKeepGlance = false;
		}
	}

	void Choose(const FInput& In, std::uint32_t Seed)
	{
		if (In.Ask != 0)
		{
			if (In.Ask > 1 && In.Ask <= KindCount && (In.bBottle || In.Ask != 1 + Drink))
			{
				Start(EKind(In.Ask - 1), In.bAskLeft, Seed);
				bKeepGlance = Now == Glance && !In.bGlance;
			}
			return;
		}
		const double Often = std::max(In.Scale, 0.1);
		const bool bLeftNext = Noise(double(Times), 72, Seed) < 0.0;
		if (Suits[SitUp] >= 0.5 && Since > 10.0) // what a hard effort earns doesn't wait its turn
		{
			Start(SitUp, bLeftNext, Seed);
			return;
		}
		if (Since < Pick(LeastGap, MostGap, 70, Seed) / Often)
		{
			return;
		}
		static constexpr double Weight[KindCount] = {0.0, 1.6, 1.2, 1.2, 1.0, 1.0, 0.0, 3.0};
		double All = 0.0, Share[KindCount] = {};
		for (int Kind = 1; Kind < KindCount; ++Kind)
		{
			const bool bRested = Kind != Last && (Kind != Drink || SinceDrink > DrinkGap / Often);
			Share[Kind] = Suits[Kind] >= Settle && bRested ? Weight[Kind] : 0.0;
			All += Share[Kind];
		}
		double Left = All * (0.5 + 0.5 * Noise(double(Times), 71, Seed));
		for (int Kind = 1; Kind < KindCount; ++Kind)
		{
			if (Share[Kind] > 0.0 && (Left -= Share[Kind]) <= 0.0)
			{
				Start(EKind(Kind), bLeftNext, Seed);
				return;
			}
		}
	}
};

// ---- Where a hand is on its path ----

// How far a hand's fingers are from the take's own grip, each 0..1, laid one over the other: the
// other take's grip, the bottle's, and the open hand.
struct FFingers
{
	double Other = 0.0, Bottle = 0.0, Open = 0.0;
};
struct FHands
{
	FFingers Of[2];
};

struct FReach
{
	FBone Hand;
	FVec Elbow;          // the way the elbow points
	double Pointed = 0.0; // and how much that counts against the take's own way
	FFingers Fingers;
};

// The bottle stands in its cage on the down tube (bike/build_bottle.py): the middle of its base and
// its axis, in the bike's frame. It is 20 cm to the tip of its spout.
inline constexpr FVec BottleFoot{17.73, 0.0, 59.77}, BottleAxis{0.667, 0.0, 0.745};
inline constexpr double BottleTall = 20.0;
inline FRot Basis(const FVec& X, const FVec& Y, const FVec& Z)
{
	const double T = X.X + Y.Y + Z.Z;
	if (T > 0.0)
	{
		const double S = std::sqrt(T + 1.0) * 2.0;
		return FRot{(Y.Z - Z.Y) / S, (Z.X - X.Z) / S, (X.Y - Y.X) / S, 0.25 * S}.Normal();
	}
	if (X.X > Y.Y && X.X > Z.Z)
	{
		const double S = std::sqrt(1.0 + X.X - Y.Y - Z.Z) * 2.0;
		return FRot{0.25 * S, (Y.X + X.Y) / S, (Z.X + X.Z) / S, (Y.Z - Z.Y) / S}.Normal();
	}
	if (Y.Y > Z.Z)
	{
		const double S = std::sqrt(1.0 + Y.Y - X.X - Z.Z) * 2.0;
		return FRot{(Y.X + X.Y) / S, 0.25 * S, (Z.Y + Y.Z) / S, (Z.X - X.Z) / S}.Normal();
	}
	const double S = std::sqrt(1.0 + Z.Z - X.X - Y.Y) * 2.0;
	return FRot{(Z.X + X.Z) / S, (Z.Y + Y.Z) / S, 0.25 * S, (X.Y - Y.X) / S}.Normal();
}
// The turn that takes Z along Along and Y as near Side as it goes.
inline FRot Upright(const FVec& Along, const FVec& Side)
{
	const FVec Z = Unit(Along, {0.0, 0.0, 1.0});
	const FVec Y = Unit(Side - Z * Dot(Side, Z), {0.0, 1.0, 0.0});
	return Basis(Cross(Y, Z), Y, Z);
}
inline FBone InCage() { return {BottleFoot, Upright(BottleAxis, {0.0, 1.0, 0.0})}; }

// A right hand's frame has +X to the thumb's side, -Y down the fingers and +Z out of the palm.
// PalmTo faces the palm and Fingers points the fingers.
inline FRot HandTo(const FVec& Fingers, const FVec& PalmTo)
{
	const FVec Y = Unit(Fingers, {1.0, 0.0, 0.0}) * -1.0;
	const FVec Z = Unit(PalmTo - Y * Dot(PalmTo, Y), {0.0, -1.0, 0.0});
	return Basis(Cross(Y, Z), Y, Z);
}

inline FBone operator*(const FBone& A, const FBone& B) { return {A.At + A.Rot * B.At, (A.Rot * B.Rot).Normal()}; }
inline FBone Inverse(const FBone& A)
{
	const FRot R = A.Rot.Inverse();
	return {R * (A.At * -1.0), R};
}
// How the right hand holds the bottle: its axis in the hand's own frame, up to the spout, and the
// point on it across from the knuckles; how far up the bottle that is, and how far round from the
// bottle's right side the palm goes, degrees. Fitted to the hand's skin round a 6.8 cm waist, as the
// fingers in RiderAnim.cpp are.
inline constexpr FVec AxisInHand{0.761, -0.191, 0.620}, HoldInHand{-4.02, -10.07, 3.52};
inline constexpr double HoldUp = 11.8, HoldRound = 48.0;
inline FBone HandOnBottle()
{
	const FRot Turn = Upright(AxisInHand, {0.0, 0.0, -1.0}) * About({0.0, 0.0, 1.0}, HoldRound * Rad);
	return Inverse({HoldInHand - Turn * FVec{0.0, 0.0, HoldUp}, Turn.Normal()});
}
// Where the bottle is with the right hand holding it.
inline FBone InHand(const FBone& Hand) { return Hand * Inverse(HandOnBottle()); }

// A left hand seen in a mirror is a right hand, whose paths are the only ones written down.
inline FVec Mirrored(const FVec& V) { return {V.X, -V.Y, V.Z}; }
inline FRot Mirrored(const FRot& R) { return {-R.X, R.Y, -R.Z, R.W}; }
inline FBone MirroredHand(const FBone& B) { return {Mirrored(B.At), Mirrored(B.Rot) * FRot{0.0, 0.0, 1.0, 0.0}}; }

// Points along a path that a hand passes, or comes to rest at.
struct FPath
{
	static constexpr int Most = 12, Wide = 14;
	double T[Most] = {}, X[Most][Wide] = {};
	bool bRest[Most] = {};
	int Count = 0;

	void Add(double At, const FBone& Hand, bool bStop, const FFingers& F, const FVec& Elbow = {}, double Pointed = 0.0)
	{
		double* Row = X[Count];
		FRot R = Hand.Rot;
		if (Count > 0)
		{
			const double* Was = X[Count - 1];
			if (Was[3] * R.X + Was[4] * R.Y + Was[5] * R.Z + Was[6] * R.W < 0.0)
			{
				R = {-R.X, -R.Y, -R.Z, -R.W};
			}
		}
		const FVec Way = Pointed > 0.0 || Count == 0 ? Elbow : FVec{X[Count - 1][7], X[Count - 1][8], X[Count - 1][9]};
		const double Values[Wide] = {Hand.At.X, Hand.At.Y, Hand.At.Z, R.X, R.Y, R.Z, R.W,
		                             Way.X, Way.Y, Way.Z, Pointed, F.Other, F.Bottle, F.Open};
		std::copy(Values, Values + Wide, Row);
		T[Count] = At;
		bRest[Count++] = bStop;
	}

	FReach At(double Time) const
	{
		int I = 0;
		while (I < Count - 2 && Time > T[I + 1])
		{
			++I;
		}
		const double Long = T[I + 1] - T[I], F = std::clamp((Time - T[I]) / Long, 0.0, 1.0);
		const double F2 = F * F, F3 = F2 * F;
		double Out[Wide];
		for (int C = 0; C < Wide; ++C)
		{
			const auto Slope = [&](int K)
			{ return bRest[K] || K == 0 || K == Count - 1 ? 0.0 : (X[K + 1][C] - X[K - 1][C]) / (T[K + 1] - T[K - 1]); };
			Out[C] = (2.0 * F3 - 3.0 * F2 + 1.0) * X[I][C] + (F3 - 2.0 * F2 + F) * Long * Slope(I) +
			         (3.0 * F2 - 2.0 * F3) * X[I + 1][C] + (F3 - F2) * Long * Slope(I + 1);
		}
		const auto Part = [](double V) { return std::clamp(V, 0.0, 1.0); };
		return {{{Out[0], Out[1], Out[2]}, FRot{Out[3], Out[4], Out[5], Out[6]}.Normal()}, Unit({Out[7], Out[8], Out[9]}, {0.0, 1.0, 0.0}),
		        Part(Out[10]), {Part(Out[11]), Part(Out[12]), Part(Out[13])}};
	}
};

// What ReachOf needs to know of the rider: the hand's own grip as it is now; the other take's grip
// and the drops' on straight bars; the bars' turn; and the mouth (over the bars, where the view's would be).
struct FReachFrom
{
	FBone Home, Other, Drops;
	FRot Bars;
	FVec Mouth;
	bool bOver = false;
};

// Where a bar lies in a right hand's own frame.
inline constexpr FVec FistInHand{-0.42, -10.22, 3.78};
// The right hand on the bar's flat top, fingers over it: the drops' own fist, laid along the bar.
inline constexpr FVec TopsFist{48.9, 14.6, 88.0}, TopsAlong{0.0, -1.0, 0.0}, DropsAlong{0.2, -0.06, 0.98};
// Rolled round the bar and turned out along it, degrees, so the wrist follows the forearm: that comes
// down from the shoulders in chase view, and level from beside the view in the cockpit's.
inline constexpr double TopsRoll = -15.0, TopsYaw = 15.0, LowRoll = 18.0, LowYaw = -15.0;
inline FBone OnTops(const FBone& Drops, bool bOver, const FVec& Palm = FistInHand)
{
	const FVec Fist = Drops.Rot * Palm;
	const FRot Turn = About({0.0, 0.0, 1.0}, (bOver ? LowYaw : TopsYaw) * Rad) * About(TopsAlong, (bOver ? LowRoll : TopsRoll) * Rad) *
	                  Between(Unit(DropsAlong, {0.0, 0.0, 1.0}), TopsAlong);
	return {TopsFist - Turn * Fist, (Turn * Drops.Rot).Normal()};
}

// The right hand U seconds along its path in one movement.
inline FReach RightReach(const FAct& Act, double U, const FReachFrom& From)
{
	using M = FMoments;
	const FBone& Home = From.Home;
	const auto Held = [&From](const FBone& B) { return FBone{SteerPivot + From.Bars * (B.At - SteerPivot), (From.Bars * B.Rot).Normal()}; };
	const auto Off = [](const FBone& B, const FVec& By) { return FBone{B.At + By, B.Rot}; };
	// Clear of the bar the hand leaves: up off a hood, out and back from the drops' hook.
	const FVec Clear = From.bOver ? FVec{-3.5, 4.5, 0.5} : FVec{-2.0, 1.5, 4.0};
	FPath P;
	P.Add(0.0, Home, true, {});
	P.Add(0.22, Home, true, {0.0, 0.0, 0.6});
	if (Act.Kind == M::Shake)
	{
		// Out beside the bars, hanging loose; over the bars, up into the view.
		const FVec At = From.bOver ? FVec{36.0, 30.0, 97.0} : FVec{27.0, 33.0, 84.0};
		const FVec Down = From.bOver ? FVec{0.85, -0.28, 0.25} : FVec{0.45, 0.12, -0.88};
		const FVec Palm = From.bOver ? FVec{0.1, -0.5, -0.85} : FVec{-0.2, -0.95, -0.15};
		const double Turn = 2.0 * Pi * Act.Phase, Wave = Act.Wave;
		const FBone Loose{At, HandTo(Down, Palm)};
		const FVec Elbow = From.bOver ? FVec{-0.1, 0.8, -0.6} : FVec{-0.5, 0.85, -0.1};
		FBone Far = Loose;
		Far.Rot = (Loose.Rot * About({1.0, 0.0, 0.0}, 24.0 * Rad * Wave * std::sin(Turn)) *
		           About({0.0, 1.0, 0.0}, 20.0 * Rad * Wave * std::sin(Turn + 1.1))).Normal();
		Far.At = Loose.At + FVec{0.5 * std::sin(Turn + 0.6), 0.6 * std::sin(Turn + 2.0), 1.1 * std::sin(Turn - 0.7)} * Wave;
		P.Add(0.5, Off(Home, Clear + FVec{-1.0, 2.0, 0.0}), false, {0.0, 0.0, 0.7}, Elbow, 0.2);
		P.Add(M::ShakeEnd, Far, true, {0.0, 0.0, 0.62 + 0.2 * Wave * std::sin(Turn - 0.9)}, Elbow, 1.0);
	}
	else if (Act.Kind == M::Drink)
	{
		const FBone Grip = HandOnBottle(), Cage = InCage();
		const FBone On = Cage * Grip;
		const FVec Draw = Cage.Rot * FVec{0.0, 0.0, 1.0};
		// Out to the right past the top tube, upright in front of the chest, and to the lips from the
		// right, the elbow out: the bottle turns in front of the wrist, which stays near straight.
		const auto Turned = [](const FVec& Up, double Roll) { return (Upright(Up, {0.0, 1.0, 0.0}) * About({0.0, 0.0, 1.0}, Roll * Rad)).Normal(); };
		const FBone Out{Cage.At + Draw * 3.0 + FVec{1.0, 15.0, 3.0}, Turned({0.55, 0.12, 0.83}, From.bOver ? -10.0 : 25.0)};
		const double Lift = (10.0 + 20.0 * Act.Tip) * Rad, Side = 40.0 * Rad;
		const FVec Pour{-std::cos(Lift) * std::cos(Side), -std::cos(Lift) * std::sin(Side), -std::sin(Lift)};
		const FBone Mouth{From.Mouth - Pour * (BottleTall - 0.6), Turned(Pour, From.bOver ? -10.0 : -45.0)};
		const FBone Lifted{Lerp(Out.At, Mouth.At, 0.6) + (From.bOver ? FVec{16.0, 10.0, 2.0} : FVec{1.0, 7.0, -4.0}),
		                   From.bOver ? Turned({-0.45, -0.5, 0.74}, -25.0) : Turned({-0.35, -0.2, 0.9}, -5.0)};
		// By the cage the elbow is ahead of the knee, which comes up beside the forearm at every turn of the pedals.
		const FVec Wing{-0.3, 0.95, 0.1}, Low = From.bOver ? Wing : FVec{0.3, 1.0, 0.2};
		// Seen from behind the elbow hangs until the bottle is up, and only then comes out.
		const FVec High = From.bOver ? FVec{-0.7, 0.7, 0.1} : FVec{0.5, 0.8, -0.35};
		P.Add(0.5, Off(Home, Clear), false, {0.0, 0.0, 0.7}, Low, 0.25);
		P.Add(1.0, {Lerp(Home.At, On.At, 0.5) + FVec{3.0, 9.0, 2.0}, Mix(Home.Rot, On.Rot, 0.5)}, false, {0.0, 0.6, 0.5}, Low, 0.8);
		P.Add(1.35, Off(On, Cage.Rot * FVec{0.0, 6.0, 2.0}), false, {0.0, 1.0, 0.45}, Low, 1.0);
		P.Add(1.6, On, true, {0.0, 1.0, 0.3}, Low, 1.0);
		P.Add(M::Grab, On, true, {0.0, 1.0, 0.0}, Low, 1.0);
		P.Add(2.2, Off(On, Draw * 3.0 + FVec{0.0, 1.5, 0.0}), false, {0.0, 1.0, 0.0}, Low, 1.0);
		P.Add(2.6, Out * Grip, false, {0.0, 1.0, 0.0}, From.bOver ? Wing : FVec{-0.4, 0.7, -0.6}, 1.0);
		P.Add(3.15, Lifted * Grip, false, {0.0, 1.0, 0.0}, From.bOver ? Lerp(Wing, High, 0.6) : FVec{0.0, 0.6, -0.8}, 1.0);
		P.Add(M::DrinkEnd, Mouth * Grip, true, {0.0, 1.0, 0.0}, High, 1.0);
	}
	else // a change of grip
	{
		const bool bTops = Act.Kind != M::Drops;
		const FBone Far = Held(bTops ? OnTops(From.Drops, From.bOver) : From.Other);
		const double Other = bTops && From.bOver ? 0.0 : 1.0; // the tops are held as the drops are
		const FVec Near = From.Bars * (bTops ? FVec{-1.5, 0.5, 4.5} : From.bOver ? FVec{-2.0, 2.0, 4.5} : FVec{-4.0, 5.0, 0.5});
		const FVec Wide = From.Bars * (bTops && !From.bOver ? FVec{-2.0, 1.0, 5.0} : FVec{-3.0, 7.0, 3.0});
		P.Add(0.5, Off(Home, From.Bars * Clear), false, {0.3 * Other, 0.0, 0.7});
		P.Add(0.85, {Lerp(Home.At, Far.At, 0.55) + Wide, Mix(Home.Rot, Far.Rot, 0.5)}, false, {0.6 * Other, 0.0, 0.7});
		P.Add(1.15, Off(Far, Near), false, {Other, 0.0, 0.7});
		P.Add(1.38, Far, true, {Other, 0.0, 0.55});
		P.Add(M::GripEnd, Far, true, {Other, 0.0, 0.0});
	}
	return P.At(U);
}

// Either hand, S 0 the left; the left works the right hand's path in a mirror.
inline FReach ReachOf(const FAct& Act, int S, const FReachFrom& From)
{
	if (S == 1)
	{
		return RightReach(Act, Act.U[1], From);
	}
	FReach R = RightReach(Act, Act.U[0], {MirroredHand(From.Home), MirroredHand(From.Other), MirroredHand(From.Drops),
	                                      Mirrored(From.Bars), Mirrored(From.Mouth), From.bOver});
	R.Hand = MirroredHand(R.Hand);
	R.Elbow = Mirrored(R.Elbow);
	return R;
}
} // namespace Veloverse::Rider
