// The rider's profile and their rides, kept between sessions as JSON in the game's Saved folder:
// ~/.config/Veloverse/profile.json (synced), device.json (local graphics settings), and a file per
// ride in ~/.config/Veloverse/Rides. The numbers are RideStats.h's; this is where they're sampled,
// stored and read back.
#pragma once

#include "CoreMinimal.h"
#include "FitFile.h"
#include "MapDef.h"
#include "PanelStats.h"
#include "ProfileVolumes.h"
#include "RideGoal.h"
#include "RideReview.h"
#include "RideStats.h"
#include "RideTraining.h"
#include "RiderKit.h"
#include "RiderSetup.h"

#include <vector>

struct FRideProfile
{
	float Ftp = 175.f;     // W: SuggestedFtp of the weight below
	float WeightKg = 80.f; // the rider
	float BikeKg = 10.f;
	int64 Xp = 0;                // points from every ride, toward levels (Progress.h)
	FString Theme = TEXT("Ember"); // the HUD colour, one of the unlocked Progress.h themes
	int32 MaxHeartRate = 190;      // bpm, for heart-rate zones (RideReview.h)
	// The rider has been through the welcome (FTP, weight, max heart rate) once. Its own flag, not
	// the profile file: first-launch quality detection saves the profile before the welcome, and a
	// profile from an older build never had the welcome.
	bool bSetUp = false;
	bool bFtpChosen = false;     // an explicit FTP, even when it equals the setup suggestion

	// The settings that ride with the rider (the screen's own are in GameUserSettings.ini).
	bool bImperial = false;    // miles, mph and feet (Units.h)
	float Fov = 61.f;          // the view's width, degrees: a 20 mm lens
	Veloverse::FPanelSlots Panel = Veloverse::DefaultPanelSlots; // the power panel's four stats
	bool bPanelPower3s = false; // its big number is the last 3 s's mean, not the live power
	float HudScale = 100.f;    // on-screen HUD & dock scale, % of 0.90x base (70..125)
	float Difficulty = 50.f;   // %: trainer resistance feel only; ~3 mph anti-stall floor when <= 50%
	bool bErg = true;          // a workout's targets go to the trainer
	int32 Weather = 0;         // 0 the route's own, 1 clear, 2 overcast, 3 rain
	int32 TimeOfDay = 0;       // 0 the route's own, 1 morning, 2 midday, 3 evening, 4 night
	float Grass = 100.f;       // how far the grass reaches, % of standard reach (GrassReach.h)
	float LookSpeed = 100.f;   // how fast the mouse turns the view, % of 0.12 degrees per count
	float HeadSway = 25.f;     // how much the head moves with the pedalling and the road, %
	float BikeSway = 45.f;     // how much the bike rolls with the pedalling and into bends, %
	// 4-step curated motion level: 0 Off, 1 Low, 2 Medium (default), 3 High.
	int32 MotionLevel() const
	{
		if (BikeSway < 5.f && HeadSway < 5.f) return 0;
		if (BikeSway < 34.f) return 1;
		if (BikeSway < 72.f) return 2;
		return 3;
	}
	void SetMotionLevel(int32 Level)
	{
		static constexpr float BikeVals[4] = {0.f, 22.f, 45.f, 100.f};
		static constexpr float HeadVals[4] = {0.f, 12.f, 25.f, 65.f};
		const int32 I = FMath::Clamp(Level, 0, 3);
		BikeSway = BikeVals[I];
		HeadSway = HeadVals[I];
	}
	int32 View = 2;            // ERideView: 0 Eyes, 1 Cockpit, 2 Chase (default third-person), 3 Steady
	bool bHud = true;          // the ride's panels shown (the dock's H)
	bool bBikeComputer = true; // optional out-front GPS cycling computer on the stem
	bool bGraphs = false;      // power and heart rate across the foot of the screen (G)
	bool bFps = false;         // the frame rate in the ride's bottom-right corner (Graphics)
	float MasterVolume = Veloverse::DefaultMasterVolume;       // 0..100% overall audio volume
	float BikeVolume = Veloverse::DefaultBikeVolume;           // 0..100% wind, tires, freehub & drivetrain
	float AmbienceVolume = Veloverse::DefaultAmbienceVolume;   // 0..100% coastal surf & park/forest birdsong
	float MusicVolume = Veloverse::DefaultMusicVolume;         // 0..100% menu music & ride cues
	int32 GraphicsQuality = 2;   // 0 Low, 1 Medium, 2 High (default), 3 Epic; -1 custom
	int32 Upscaling = 1;         // 0 Off (100%), 1 Quality (75%), 2 Balanced (67%), 3 Performance (50%)
	bool bTuneGraphics = false;  // the first rides still tune GraphicsQuality to the frame rate (QualityTuner.h)
	int32 PacerMode = 0;         // 0 Off, 1 Solo, 2 Small group (5), 3 Peloton (10)
	float PacerWkg = 2.0f;       // 1.0 .. 4.5 W/kg target for the RoboPacer
	bool bPacerDynamic = true;   // true: +14% climbs / -12% descents; false: steady W/kg
	bool bRace = false;          // race the robo riders (loops only), in place of a pacer
	int32 RaceLaps = 3;          // 1 .. 20
	float RaceWkg = 0.f;         // the field's W/kg; 0 follows the rider's own FTP and weight
	bool bPrGhost = true;        // 3D HoloReplay ghost of your personal best on timed climbs
	FString ActivePlanId;        // active multi-week TrainingPlan id (empty = none)
	FString ActivePlanEnrollment; // unique to this enrollment, not to the plan definition
	void EnrollInPlan(const FString& PlanId);
	void LeavePlan();
	int32 ActivePlanDone = 0;    // legacy count (synced with ActivePlanMask for backward compatibility)
	uint64 ActivePlanMask = 0;   // bitmask of completed sessions (supports out-of-order completion)
	bool IsPlanSessionDone(int32 Idx) const { return Idx >= 0 && Idx < 64 && ((ActivePlanMask & (uint64{1} << Idx)) != 0); }
	void SetPlanSessionDone(int32 Idx, bool bDone)
	{
		if (Idx >= 0 && Idx < 64)
		{
			if (bDone) ActivePlanMask |= (uint64{1} << Idx);
			else ActivePlanMask &= ~(uint64{1} << Idx);
			ActivePlanDone = PlanCompletedCount(64);
		}
	}
	int32 PlanCompletedCount(int32 Total) const
	{
		int32 Count = 0;
		for (int32 I = 0; I < FMath::Min(Total, 64); ++I)
		{
			if (IsPlanSessionDone(I)) ++Count;
		}
		return Count;
	}
	int32 NextPlanSession(int32 Total) const
	{
		for (int32 I = 0; I < FMath::Min(Total, 64); ++I)
		{
			if (!IsPlanSessionDone(I)) return I;
		}
		return Total;
	}
	// The rider's look (RiderKit.h): a swatch per part, -1 for the rider's own colour (Settings > Kit).
	// Past each palette's own colours sit the reward colourways' (RiderKit.h), so a kit's pick
	// saves as an index like any other. Filled in FRideProfile() so every part starts unpicked.
	int32 Kit[Veloverse::Kit::Parts] = {};
	FRideProfile()
	{
		for (int32& Pick : Kit)
		{
			Pick = -1;
		}
	}
	// The rider's body and bike shape (RiderShapes.h), picked in Settings > Kit. Empty is today's
	// look: the male body and the Road Midnight bike, which is also what an unknown key or a
	// missing asset falls back to. The bike a rider already rides is never locked for them
	// (Veloverse::Shapes::BikeUnlocked).
	FString Body;
	FString Bike;
	// Last selected map id (MapDef.h); empty or unavailable falls back to DefaultMap().Id.
	FString LastMap;
	// The rider's own goal (RideGoal.h), off until they set one.
	Veloverse::FRideGoal Goal;

	// The theme's colour, or Ember's when the theme isn't known or isn't unlocked.
	FLinearColor Accent() const;

	static FRideProfile Load();
	static bool Saved(); // false until the rider's first profile is written: a first run
	void Save() const;
	static FString Folder(); // ~/.config/Veloverse
};

// A climb timed on a ride, as the ride's file keeps it.
struct FRideClimb
{
	FString Name;
	double Seconds = 0.0, Watts = 0.0;
	int32 Rank = 0, Of = 0; // among every try, this one included
	bool bPr = false;
};

// One saved ride as the history lists it: its summary without the samples.
struct FRideEntry
{
	FString File;
	FDateTime Started;
	FString MapId; // MapDef.h id; rides saved before map ids existed load as DefaultMap().Id
	FString Route;
	float Ftp = 0.f;
	int32 MaxHeartRate = 190;
	int32 Xp = 0;
	Veloverse::FSummary Summary;
	Veloverse::FCurve Curve = {}; // over RideReview.h's CurveDurations; rides before it fill what Best has
	TArray<FRideClimb> Climbs;
	Veloverse::FRideTraining Training;
};

// Samples a ride once a second of riding and writes it out when it ends.
class FRideRecorder
{
public:
	// Called every frame the rider moves on, with that frame's riding time.
	// East and South are metres from the world origin, for the map.
	void Tick(float Dt, double Metres, double Watts, double Cadence, double HeartRate, double Speed, double Elevation,
	          double East, double South);
	void Reset();

	const std::vector<Veloverse::FSample>& Samples() const { return Recorded; }
	Veloverse::FSummary Summary(float Ftp) const { return Veloverse::Summarize(Recorded, Ftp); }

	// Writes the ride to ~/.config/Veloverse/Rides/<when>.json, and beside it <when>.fit for Strava and
	// the like; returns the .json, or "" if it was too short to keep (under MinSeconds) or the write
	// failed.
	// Climbs and Xp are what the ride earned, kept for its review.
	FString Save(const FString& Route, float StartMetres, const FRideProfile& Profile,
	             const TArray<FRideClimb>& Climbs = {}, int32 Xp = 0, const FString& MapId = FString(),
	             double OriginLat = Veloverse::Geo::OriginLat, double OriginLon = Veloverse::Geo::OriginLon,
	             const FString& FirstRoute = FString(), const FString& WorkoutName = FString(),
	             const Veloverse::FRideTraining& Training = {}) const;
	static constexpr double MinSeconds = 30.0;

	// The saved rides, newest first.
	static TArray<FRideEntry> History();
	// One saved ride's samples, a second apart; empty if it can't be read.
	static std::vector<Veloverse::FSample> LoadSamples(const FString& File);
	static FString RidesFolder();  // ~/.config/Veloverse/Rides
	static FString ImportFolder(); // ~/.config/Veloverse/Import (drop Zwift/Garmin .fit or .gpx here)

	// Import .fit and .gpx rides from ImportFolder() (and ~/Documents/Zwift/Activities if present).
	// Deduplicates by start timestamp so repeated imports never duplicate rides.
	static int32 ImportRides(const FRideProfile& Profile, int32& OutSkipped);

	// Export a saved ride to a .gpx file beside its .json/.fit; returns the .gpx path or "".
	static FString ExportGpx(const FString& RideJsonFile, const FString& RouteTitle, const FDateTime& Started,
	                         double OriginLat = Veloverse::Geo::OriginLat, double OriginLon = Veloverse::Geo::OriginLon);

	// Delete a saved ride's .json and matching .fit/.gpx/.strava files inside RidesFolder().
	// Refuses anything outside that folder; returns false and keeps the ride on any failure.
	static bool DeleteRide(const FString& EntryFile, FString& OutError);

private:
	std::vector<Veloverse::FSample> Recorded;
	FDateTime Started;
	double Clock = 0.0; // riding seconds
	// Sums over the current second, averaged into its sample.
	double Watts = 0.0, Cadence = 0.0, Heart = 0.0, Span = 0.0;
};
