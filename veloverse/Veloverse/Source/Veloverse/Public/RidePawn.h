// The rider: carried along the track at the speed their power gives, with the camera where the
// stills put it (keeping left, eye height, looking a few metres up the road), the weather following
// where they are, and the rain shells carried round them.
#pragma once

#include "CoreMinimal.h"
#include "GameFramework/Pawn.h"
#include "MapDef.h"
#include "RidePhysics.h"
#include "RideRain.h"
#include "PacerGroup.h"
#include "RaceGroup.h"
#include "RaceMenu.h"
#include "RideRecord.h"
#include "RiderMotion.h"
#include "RiderShapes.h"
#include "Trainer.h"
#include "Progress.h"
#include "QualityTuner.h"
#include "RideSegments.h"
#include "Workout.h"
#include "Dock.h"
#include "Styling/SlateBrush.h"
#include "RouteGraph.h"
#include "SharedRoute.h"
#include "UObject/ObjectKey.h"
#include "RideWorldLife.h"
#include "VRSettings.h"
#include "RidePawn.generated.h"

class UCameraComponent;
class UStaticMeshComponent;
class UStaticMesh;
class USkeletalMeshComponent;
class UAnimSequence;
class URideTrack;
struct FPostProcessSettings;
class UDirectionalLightComponent;
class USkyLightComponent;
class UExponentialHeightFogComponent;
class APostProcessVolume;
class APlayerController;
class USceneComponent;
class USceneCaptureComponent2D;
class UTextureRenderTarget2D;
class ULocalLightComponent;
class USpotLightComponent;
class URideAudio;
class FExposureWatch;
class STextBlock;
class SBorder;

// One lightweight identity per landscape exclusion; UObject itself is abstract.
UCLASS(Transient)
class UInnerRoadGrassKey : public UObject
{
	GENERATED_BODY()
};

// Where the camera rides. Eyes: the rider's, with the body's motion (a line that wanders across the
// lane and takes the inside of bends, the lean into them, the pedalling and the pull of a surge).
// Cockpit: the same over the bike's bars. Chase: behind the bike. Steady (named Dolly in the HUD, 15 Nov): the eyes on rails, none
// of the motion. Cockpit and Chase need the bike's meshes (CockpitMesh and BikeMesh). The values
// are saved in the profile, so new ones go at the end.
enum class ERideView : uint8
{
	Eyes,
	Cockpit,
	Chase,
	Steady,
};

// What the Kit page's preview looks at: the whole of the rider and bike, or the part being chosen.
enum class EKitView : uint8
{
	Whole,
	Head,
	Torso,
	Legs,
	Socks,
	Shoes,
	Hands,
	Bike,
	Rider,
};

UCLASS()
class VELOVERSE_API ARidePawn : public APawn
{
	GENERATED_BODY()

public:
	ARidePawn();
	FRideCyclistVisual CreateCyclist(FLinearColor JerseyCol, FLinearColor AccentCol);
	FRideCyclistVisual CreateAmbientCyclist(const FRideCyclistLook& Look);
	void ApplyCyclistKit(FRideCyclistVisual& Visual, const FRideCyclistLook& Look) const;
	// Stands a rider on On at DistanceCm, LaneCm right of the centreline, facing Dir (+1 along it).
	void PlaceAmbientCyclist(FRideCyclistVisual& Visual, const URideTrack& On, double DistanceCm, float LaneCm,
	                         int32 Dir, float LeanDeg, float Dt);

	virtual void BeginPlay() override;
	virtual void Tick(float Dt) override;
	virtual void CalcCamera(float Dt, struct FMinimalViewInfo& Out) override;
	virtual void EndPlay(const EEndPlayReason::Type Reason) override;

	UPROPERTY(VisibleAnywhere) TObjectPtr<UCameraComponent> Camera;
	UPROPERTY(VisibleAnywhere) TObjectPtr<UStaticMeshComponent> Rain;
	UPROPERTY(VisibleAnywhere) TObjectPtr<class UProceduralMeshComponent> RainParticles;
	UPROPERTY(VisibleAnywhere) TObjectPtr<class UProceduralMeshComponent> NightStarsMesh;
	UPROPERTY(VisibleAnywhere) TObjectPtr<class UProceduralMeshComponent> AuroraMesh;
	FRideRainField RainField;
	bool bUseRainParticles = false;
	void BuildVaelCave();
	float CaveDepth(const FVector& Eye) const;
	TArray<FVector> CaveSpine;
	TWeakObjectPtr<UProceduralMeshComponent> CaveShell;
	TArray<FWeakObjectPtr> CaveGrassBoxes;
	// Landscape exclusions are keyed by weak owner; keep the road keys alive until EndPlay.
	UPROPERTY(Transient) TArray<TObjectPtr<UObject>> InnerRoadGrassBoxes;
	float CaveCover = 0.f;
	// The bike seen from behind, on the road under the rider, and its bars seen from the saddle,
	// fixed to the camera. Each is loaded from its path if it's there (/Game/Rider).
	UPROPERTY(VisibleAnywhere) TObjectPtr<UStaticMeshComponent> Bike;
	UPROPERTY(VisibleAnywhere) TObjectPtr<UStaticMeshComponent> Cockpit;
	// The headlight under the out-front mount: on through the ride, off on the start screen.
	UPROPERTY(VisibleAnywhere) TObjectPtr<USpotLightComponent> Headlight;
	UPROPERTY(VisibleAnywhere) TObjectPtr<class UPointLightComponent> NightFill;
	float HeadlightAlpha = 0.f;
	bool bHeadlightWanted = false; // the last switch logged
	// Auto head-lift pitch (deg) when climbing in Cockpit / Eyes views.
	float ClimbPitch = 0.f;
	static constexpr const TCHAR* BikeMesh = TEXT("/Game/Rider/SM_Bike.SM_Bike");
	static constexpr const TCHAR* CockpitMesh = TEXT("/Game/Rider/SM_Cockpit.SM_Cockpit");
	// The other riders on the road (SetupPacer's cyclists and the PR ghost), always the male
	// body on the road bike. The player's own look is the profile's (RiderShapes.h, UseLook).
	static constexpr const TCHAR* RiderMesh = TEXT("/Game/Rider/Body/SK_Rider.SK_Rider");
	// The rider's pedal efforts, easiest first (import_rider.py); the middle one is the default.
	static constexpr const TCHAR* RiderTakes[3] = {TEXT("/Game/Rider/Body/A_Rider_Pedal_Easy.A_Rider_Pedal_Easy"),
	                                               TEXT("/Game/Rider/Body/A_Rider_Pedal.A_Rider_Pedal"),
	                                               TEXT("/Game/Rider/Body/A_Rider_Pedal_Hard.A_Rider_Pedal_Hard")};
	// The arms' own loop for the camera over the bars: the hands as in Pedal, the shoulders drawn
	// down and back out of the frame, the head and legs folded away to be hidden.
	static constexpr const TCHAR* RiderCockpit = TEXT("/Game/Rider/Body/A_Rider_Cockpit.A_Rider_Cockpit");
	// The Blender bike's parts (/Game/Rider/Bike, import_bike_parts.py), under Bike in place of
	// its one mesh when all are there: the wheels turn with the distance, the cranks with Crank
	// and the pedals stay level. In EBikePart's order.
	UPROPERTY(Transient) TArray<TObjectPtr<UStaticMeshComponent>> BikeParts;
	// The rider's bottle (/Game/Rider/Bottle, import_bottle.py): in its cage on the down tube, or in
	// the hand while they drink. None until it's imported.
	UPROPERTY(Transient) TObjectPtr<UStaticMeshComponent> Bottle;
	UPROPERTY(Transient) TObjectPtr<UStaticMeshComponent> BottleCage;
	void PlaceBottle();
	UPROPERTY(Transient) TObjectPtr<class UWidgetComponent> BikeScreen;
	// The view's auto-exposure, read as each frame is set up, to hold the screen at one brightness on
	// the display whatever the light (LightBikeScreen).
	TSharedPtr<FExposureWatch, ESPMode::ThreadSafe> ExposureWatch;
	float BikeScreenGain = 25.f;  // by the weather's light, until the exposure is known
	float VaelLift = 0.f;         // tracked separately so a fade ends at exactly zero
	float CloudLift = 0.f;        // stops the exposure opens under cloud (ApplyWeather)
	float BackdropEv = 0.f;       // the start screen's own exposure step (-RideBackdropEv=)
	float ShownScreenGain = 25.f;
	static constexpr float BikeScreenDpi = 2.f; // the screen's render target over its layout size
	void LightBikeScreen(float Dt);
	void UpdateHeadlight(float Dt, const FString& StretchName);
	void UpdateNightSky(float Dt);
	void BuildNightStars();
	void BuildAuroraCurtains();
	// The street lamps' light: a few spotlights moved to the lit lamps nearest the rider, so a lamp
	// throws a warm pool on the trail and not only a glowing bulb (h9za's evening storm).
	void UpdateLampLights(float Dt);
	void AddBridgeLights(UStaticMeshComponent* Deck, bool bWest);
	UPROPERTY(Transient) TArray<TObjectPtr<USpotLightComponent>> BridgeWashes;
	// The Blender rider (/Game/Rider/Body, import_rider.py) on the parts, seen from behind: its
	// pedal loops (a crank revolution each) played at Crank, so the feet stay on the pedals, and
	// blended by W/kg (URiderAnim): Easy at 1.5, Pedal at 3, Hard at 5. Over
	// the bars it is hidden but casts its shadow, and RiderArms shows instead: a copy without the
	// head or legs playing the Cockpit loop, whose forearms reach in from the frame's foot. An
	// import without Cockpit plays Pedal tipped back ArmsTilt degrees about the hands instead.
	UPROPERTY(Transient) TObjectPtr<USkeletalMeshComponent> RiderBody;
	UPROPERTY(Transient) TObjectPtr<USkeletalMeshComponent> RiderArms;
	// RoboPacer & pack companions: each has a bike + animated rider riding along Track.
	Veloverse::FPacerGroup Pacer;
	// -RideRace=LAPS: a race against robo riders on a looped route, in place of the pacers.
	Veloverse::FRaceGroup Race;
	size_t RaceTold = 0; // of its notes, in the log
	float RaceLogS = 0.f;
	float PacerLogS = 0.f;
	TArray<FRideCyclistVisual> PacerVisuals;
	FRideCyclistVisual PrGhostVisual;
	float GhostPedalPhase = 0.f;
	void SetupPacer(bool bWithLeadIn = true);
	bool SetupRace(int32 Laps, float Wkg);
	void LogRace(float Dt);
	void LogPacer(float Dt);
	void PlacePacer(float Dt = 0.f); // 0 puts the tyres on the road at once
	void SetupPrGhost();
	void PlacePrGhost(float Dt);
	static float PrGhostLaneCm(const URideTrack& On);
	const std::vector<Veloverse::FPacerRider>& RoboRiders() const { return Race.Active() ? Race.All() : Pacer.All(); }
	FString RaceLine() const;
	// The field's W/kg as the menu shows it, and the player's race as the HUD does.
	float RaceFieldWkg() const { return Veloverse::RaceWkg(Profile.RaceWkg, Ftp, Profile.WeightKg); }
	Veloverse::FRaceState RaceState() const { return Veloverse::RaceStateOf(Race); } // the race so far, for the HUD
	bool RaceActive() const { return Race.Active(); }
	bool RaceBell() const { return Race.Active() && Race.LastLap(Race.PlayerIdx()) && !Race.Player().Finished(); }
	bool PacerActive() const { return Pacer.Active() && !(Workout.Active() && !Workout.Done()); }
	double PacerGapM() const { return Pacer.LeaderGapM(); }
	float PacerWkg() const { return Pacer.Config().TargetWkg; }
	float PacerDraft() const { return Race.Active() ? Race.PlayerDraft() : Pacer.PlayerDraft(); }
	float PacerLeadInSeconds() const { return static_cast<float>(Pacer.LeadInRemaining()); }
	double PacerLeaderMetres() const { return Pacer.LeaderDistCm() / 100.0; }
	// From stills of the aero rider at 25, 40 and 55: below 50 its shoulders show along the bottom.
	// 0 with Cockpit; -RideArmsTilt= sets it either way, below 0 no arms.
	float ArmsTilt = 55.f;
	bool bArmsTiltGiven = false;
	bool bArmsCockpit = false; // RiderArms plays Cockpit, not the efforts
	float RiderEffort = 1.f; // 0 Easy, 1 Pedal, 2 Hard, eased; -RideEffort= pins it for stills
	float PinnedEffort = -1.f; // chosen from stills at 40, 57 and 75: past 50 the fingers stand up off the hoods
	UPROPERTY(Transient) TObjectPtr<UAnimSequence> RiderPedal;
	UPROPERTY(Transient) TObjectPtr<URideAudio> Audio;
	TWeakObjectPtr<URideTrack> AudioTrack;
	TWeakObjectPtr<UWorld> AudioWorld;
	FVector AudioRiderCm = FVector::ZeroVector;
	FVector AudioCameraCm = FVector::ZeroVector;
	ERideView AudioView = ERideView::Eyes;
	bool bAudioMoving = false;
	UPROPERTY(Transient) TObjectPtr<URideWorldLife> WorldLife;
	const Veloverse::FMapDef* MapDef = &Veloverse::Maps::DefaultMap();
	const Veloverse::FMapDef& CurrentMap() const { return MapDef ? *MapDef : Veloverse::Maps::DefaultMap(); }
	FString CurrentMapId() const { return UTF8_TO_TCHAR(CurrentMap().Id); }
	static bool DevMapsEnabled();
	static bool PreviewInnerSoundEnabled();
	static TArray<const Veloverse::FMapDef*> AvailableMaps();
	// Clear the remembered route/start when switching to a different map.
	static void ResetChoice();
	UPROPERTY(EditAnywhere) TSoftObjectPtr<URideTrack> TrackAsset;
	UPROPERTY(Transient) TObjectPtr<URideTrack> Track;
	// Asset carrying NetNodes/NetRoads/NetTurns/NetPoints (from MapDef::RoadGraphAsset).
	UPROPERTY(Transient) TObjectPtr<URideTrack> RoadGraphSource;
	const URideTrack* RiddenTrack() const { return Track; }
	URideTrack* RoadGraphTrack() const
	{
		return RoadGraphSource ? RoadGraphSource.Get() : (Routes.IsValidIndex(0) ? Routes[0].Get() : nullptr);
	}
	float CurrentLampsAlpha() const { return FMath::Clamp(LampsSet, 0.f, 1.f); }
	float CurrentExposureInverse() const;
	// The level's routes, its default track first; Track is one of them.
	UPROPERTY(Transient) TArray<TObjectPtr<URideTrack>> Routes;
	// Rides Routes[Index] from its start (optionally reversed). Mid-ride the ride carries on there:
	// its time, distance, segments and recording go on, and it's saved under both routes' names.
	void UseRoute(int32 Index, bool bReversed = false);
	bool bChangedRoute = false;
	bool bRouteReversed = false;
	int32 ActiveRouteIndex = INDEX_NONE;
	UPROPERTY(Transient) TObjectPtr<URideTrack> ReversedTrack;
	UPROPERTY(Transient) TObjectPtr<URideTrack> BranchedTrack;
	FString RideFirstRoute; // the route the ride began on, whatever it changed to
	FString RideRoutes; // "Coast Loop, then Vael", once the route has changed
	// Off the route after a junction turn or past a 1-way finish: Track is BranchedTrack, while
	// ActiveRouteIndex, bRouteReversed and ChosenRoute still name the route it left.
	bool IsOffRoute() const { return BranchedTrack != nullptr; }
	int32 RouteIndex() const { return Routes.IsValidIndex(ActiveRouteIndex) ? ActiveRouteIndex : Routes.IndexOfByKey(Track); }

	// Approaching a multi-way junction: the rider can choose Left / Straight / Right (A/D, arrows,
	// or clicking a turn pill on the HUD) before reaching the junction mouth to branch seamlessly.
	Veloverse::FJunctionTurnState JunctionTurn;
	int32 SelectedTurnIndex() const { return JunctionTurn.SelectedIndex(); }
	int32 TurnHover = -1;
	double TurnCooldownMetres = 0.0;
	void UpdateJunctionTurn();
	void SelectTurnDelta(int32 Delta);
	void ExecuteJunctionTurn(Veloverse::FLeg ChosenLeg);
	// Seamlessly continues riding onto the road network after finishing a 1-way route.
	bool ContinueAfterFinish();
	FObjectKey ContinueFailedOn; // the open track ContinueAfterFinish found no way on from
	float RouteCompleteTimer = 0.f;
	FString RouteCompleteTitle;
	// The graphics suggestion: the first rides measure the frame rate (QualityTuner.h) and offer a
	// preset that holds about 30 fps. The rider decides (the user, 5 Dec): a HUD card that doesn't
	// stop the ride, the same choice on the pause and finish page, and on the phone.
	Veloverse::FQualityTuner Tuner;
	int32 GraphicsOffer = -1;       // the preset offered and not yet answered, or -1
	bool bTunerIdle = false;        // suggestions were off: restart the tuner when they come back on
	float GraphicsOfferFps = 0.f;   // the slow frames' fps that prompted it
	float GraphicsOfferTimer = 0.f; // s the HUD card still shows; the offer stays after it goes
	void AnswerGraphicsOffer(bool bAccept);
	static const TCHAR* QualityName(int32 Quality);
	bool bTuneTest = false; // -RideTune: tune in an automated ride too, from its -RideQuality
	bool bTuneSeeded = false; // the test ride's starting preset has been read
	float GraphicsNoteTimer = 0.f;
	FString GraphicsNote;
	void TuneGraphics(float Dt);
	void ApplyGraphics(); // the profile's preset and upscaling

	// Routes the rider made (CustomRoutesFile()): each rides as a transient track in Routes, after
	// the level's own, along the shortest way through its stops (junction ids) that takes real turns.
	struct FCustomRoute
	{
		uint64 LocalId = 0;                // stable in-memory id for async publish/edit tracking
		FString Title;
		TArray<FString> Stops;
		bool bLoop = true;
		FString World;                     // the level it was made on
		FString MapId;                     // MapDef.h id it belongs to
		FString WorkshopId;                // published Workshop item id, if shared
		TWeakObjectPtr<URideTrack> Track;  // in Routes; none when it can't be ridden here
	};
	TArray<FCustomRoute> CustomRoutes;
	struct FShareState
	{
		bool bBusy = false;
		bool bDone = false;
		bool bOk = false;
		FString Status;
	};
	TMap<uint64, FShareState> ShareStates;
	// Subscribed Workshop routes (never written to CustomRoutes.json unless the rider clicks Edit copy).
	struct FSharedRouteEntry
	{
		FString ItemId;
		FString Name;                      // sanitized with SharedRoute::CleanName
		FString Folder;
		Veloverse::SharedRoute::EWhy Why = Veloverse::SharedRoute::EWhy::Ok;
		FString MapId;
		TArray<FString> Stops;
		bool bLoop = false;
		double Metres = 0.0;               // worked out by our game on Ok
		double Climb = 0.0;                // worked out by our game on Ok
		TWeakObjectPtr<URideTrack> Track;  // in Routes; none unless Why == Ok
	};
	TArray<FSharedRouteEntry> SharedRoutes;
	uint32 SharedRoutesVersion = 0; // bumped on each RefreshSharedRoutes so open menus catch up
	bool bSharedRoutesDirty = false; // set when a download/subscription changes mid-ride
	int32 LevelRoutes = 0; // Routes before the custom and shared ones
	static FString CustomRoutesFile(); // ~/.config/Veloverse/CustomRoutes.json
	// The level's roads to make routes over, from its default track; no roads in older levels.
	const Veloverse::FRoadNetwork& RoadNetwork();
	// The line through Stops, if there's a way; if not, Stuck is the first stop it can't get on to.
	std::optional<Veloverse::FRouteLine> PlanRoute(const TArray<FString>& Stops, bool bLoop, int32* Stuck = nullptr);
	// Saves a route and adds it to Routes; its index there, or INDEX_NONE if it can't be ridden.
	int32 AddCustomRoute(const FString& Title, const TArray<FString>& Stops, bool bLoop);
	// Updates an existing custom route in place, keeping its WorkshopId and LocalId intact.
	// Refuses if the route is currently being ridden (distance/segments belong to the active line).
	bool UpdateCustomRoute(int32 CustomIndex, const FString& Title, const TArray<FString>& Stops, bool bLoop);
	bool UpdateCustomRouteByLocalId(uint64 LocalId, const FString& Title, const TArray<FString>& Stops, bool bLoop);
	void SetCustomRouteWorkshopId(int32 CustomIndex, const FString& WorkshopId);
	bool IsRouteBeingRidden(const URideTrack* Target) const;
	bool IsPublishingCustomRoute(uint64 LocalId) const;
	bool StartSharePublish(uint64 LocalId, const FString& Title, const TArray<uint8>& PreviewPng,
	                       TFunction<void(uint64)> OnStateChanged);
	int32 CustomRouteIndexForLocalId(uint64 LocalId) const;
	void DeleteCustomRoute(int32 Index);
	void RefreshSharedRoutes();
	void RequestSharedRoutesRefresh(); // defers during an active ride to avoid mid-ride hitches
	void FlushSharedRoutesRefresh();
	bool RemoveSharedRoute(int32 SharedIndex);
	int32 CustomRouteIndexFor(int32 Index) const;
	int32 SharedRouteIndexFor(int32 Index) const;
	bool IsCustomRoute(int32 Index) const;
	bool IsSharedRoute(int32 Index) const;
	// "Harbour Quay, The Moor and back": a custom route's line from its stops' names.
	FString StopsBlurb(const TArray<FString>& Stops, bool bLoop);

	// cm above the road: the rider's eyes at the Pedal effort (rider/README.md; 150 before the rider)
	UPROPERTY(EditAnywhere) float EyeHeight = 137.5f;
	UPROPERTY(EditAnywhere) float StartMetres = 0.f;

	// Where a ride can start, for the start screen: the track's start, then each stretch's. The
	// first is where it starts unless the rider picks another: the track's StartAt stretch, or its
	// own start. -RideStart=METRES and -RideFrom=STRETCH choose too (the first of that name).
	struct FStart
	{
		FString Name;
		float Metres = 0.f;
	};
	TArray<FStart> Starts() const;
	// The places a track can start at. Tracks don't change once made, so it's worked out once a
	// track: the Routes page asks every frame.
	TArray<FStart> StartsFor(const URideTrack* On) const;
	mutable TMap<FObjectKey, TArray<FStart>> StartsCache;
	TArray<FStart> WorkOutStarts(const URideTrack* On) const;
	int32 StartIndex() const;
	// Moves the rider to Starts()[Index]; mid-ride, the ride carries on from there.
	void UseStart(int32 Index);
	// cm ridden since the start, wherever it was, across any jumps and changes of route.
	double Ridden() const { return RiddenBefore + Distance - StartMetres * 100.0; }

	// The views there are meshes for, in the order V steps through them, and the one in use
	// (Profile.View, if it's there; the eyes otherwise). CycleView steps to the next (V).
	TArray<ERideView> Views() const;
	ERideView View() const;
	void CycleView();

	// The dock along the foot of the screen (Dock.h): it rises when the mouse moves, and the mouse
	// turns the head while a button is held. In free look (Tab, or the dock's button) the mouse
	// turns the head on its own, with no cursor or dock, until Tab brings them back.
	Veloverse::FDockReveal Dock;
	Veloverse::FDockReveal FreeLookHint;
	int32 DockHover = -1; // the button under the pointer, or -1
	// The bike computer again, sharp, over its place in the scene (Cockpit view; ARideHUD).
	void DrawBikeScreen(class UCanvas* Canvas) const;
	void NextTimeOfDay();
	void NextWeather();
	bool bFreeLook = false;
	void SetFreeLook(bool bOn);
	void PressDock(Veloverse::EDock Button);

	// What the HUD shows.
	// cm along the track, not wrapped: laps add up. Double: 25 km is 2.5 million cm, where a float
	// resolves only a quarter of a centimetre against a physics substep's few.
	double Distance = 0.0;
	float Speed = 0.f;    // m/s
	float Grade = 0.f;    // rise over run
	float Elapsed = 0.f;  // seconds riding
	bool bPaused = false;
	bool bFinished = false;
	bool bStarted = false; // off the start screen
	// Streaming curtain after switching routes: stays up until landscape grass actually settles,
	// then fades smoothly out over 0.65 s (capped at 8 s so bare snow/bridge starts never stall).
	float RouteLoadTimer = 0.f;
	static constexpr float RouteLoadDuration = 2.4f;
	bool bRouteLoadSettling = false;
	float RouteLoadElapsed = 0.f;
	float RouteLoadStable = 0.f;
	int64 RouteLoadLastGrass = -1;
	int64 CountResidentGrass() const;
	FString RouteLoadTitle;
	float CurrentRain = 0.f;
	float CurrentWet = 0.f;
	float CurrentSnow = 0.f;
	float PassSnow = 0.f; // Local dry flakes only; never drive rain audio, spray or surface wetness.
	// The start screen's view: a backdrop spot from the active map's definition, or a named stretch
	// override (-RideBackdropIn=). False if no route reaches it, and the rider's own start serves.
	bool Backdrop(const URideTrack*& On, double& At) const;
	bool bOnBackdrop = false;
	float RiderFov = 0.f; // the rider's lens while the start screen's view has the board's
	FTrainerReading Reading;
	float ClimbedMetres = 0.f;
	double Joules = 0.0;
	// Power zones as shares of FTP (-RideFtp=, the profile's, 175 W new), Coggan's seven: Zone gives 0..6.
	float Ftp = 175.f;
	int32 Zone(float Watts) const;
	float ZoneSeconds[7] = {};
	FString TrainerName() const;

	// The rider's FTP and weight, kept in ~/.config/Veloverse/profile.json. -RideFtp= overrides the FTP
	// for one ride. SetProfile saves it and rides with it from now.
	FRideProfile Profile;
	void SetProfile(const FRideProfile& Changed);
	// The ride so far, a sample a second, saved when it ends: at the finish, on "End ride", or when
	// the level goes (back to the start, quit). Unattended rides aren't kept unless -RideRecord.
	FRideRecorder Recorder;
	// The power panel's running totals, and what it reads right now (Watts as the HUD shows it).
	Veloverse::FPanelTotals PanelTotals;
	Veloverse::FPanelLive PanelLive(float Watts) const;
	// Ends the ride and saves it, once; returns the file, or "" when it wasn't kept.
	FString EndRide();
	// Clears any ERG target and flattens the road on the trainer: on pause, at the end, on leaving.
	void ReleaseTrainer();
	FString SavedRide;
	bool bRideSaved = false;
	// What the kept ride earned toward the rider's level, and the XP before it.
	Veloverse::FRideXp EarnedXp;
	int64 XpBefore = 0;
	float TrackLength() const;

	// The route's climbs, timed against the rider's best; saved with the ride.
	FRideSegments Segments;

	// A structured workout, if one is on: each step's target goes to the trainer in ERG mode (or, with
	// ERG off, is only shown). StartWorkout replaces any running one; Bias is the rider's own
	// adjustment, a share of the target ([ and ] in 5% steps); N skips a step, E toggles ERG.
	// -RideWorkout=NAME starts a built-in one by name, or a .zwo/.erg/.mrc file.
	enum class EWorkoutTrainerMode : uint8 { Erg, Slope, Terrain };
	Veloverse::FWorkoutPlayer Workout;
	float WorkoutBias = 0.f;
	bool bErg = true;
	EWorkoutTrainerMode WorkoutMode = EWorkoutTrainerMode::Erg;
	bool bWorkoutDoneShown = false;
	void StartWorkout(const Veloverse::FWorkout& Chosen);
	void StartPlanWorkout(const Veloverse::FWorkout& Chosen, const FString& PlanId, int32 SessionIndex);
	void EndWorkout();
	void FinishRampTestEarly();
	TOptional<double> WorkoutTarget() const;
	// The workouts to choose from: the built-in ones, then any in ~/.config/Veloverse/Workouts.
	static TArray<Veloverse::FWorkout> WorkoutLibrary(float RiderFtp);
	static FString WorkoutsFolder();

	// Where power comes from: "keyboard", or "sim", a Bluetooth trainer played from the keys.
	static const TArray<FString> TrainerSources;
	FString TrainerSource;
	void UseTrainer(const FString& Source);
	ITrainer* CurrentTrainer() const { return Trainer.Get(); }

	// An unattended ride, for tests and stills: any of -RideStart, -RideFrom, -RideWatts, -RideShots or
	// -RideNoMenu skips the start screen and the menus.
	static bool Automated();
	static bool ActiveRideVR();
	bool HasRideVR() const { return VRCamera != nullptr; }
	void OpenRideVRMenu();

private:
	Veloverse::FRideTrainingCapture RideTraining;
	void CompletePlanWorkout();

	TOptional<Veloverse::FRoadNetwork> Net;
	uint64 NextCustomLocalId = 1;
	void LoadCustomRoutes();
	void WriteCustomRoutes() const;
	// The route and start picked on the start screen, for the reloaded level after "Back to the
	// start". ChosenStart is metres, negative for none.
	static FString ChosenRoute;
	static float ChosenStart;
	bool bStartGiven = false; // -RideStart or -RideFrom on the command line
	double RiddenBefore = 0.0; // cm ridden before the last jump or change of route
	// The road's climbing, for the panel's "climbing left": read once a road.
	Veloverse::FClimbProfile ClimbProfile;
	TWeakObjectPtr<const URideTrack> ClimbProfileOf;
	void TickPanel();
	FVector2f MouseAt = FVector2f(-1.f, -1.f); // in the HUD's frame
	bool bPressOnDock = false; // the button went down on the dock, so the drag doesn't look
	void Docking(APlayerController& Player);
	float DefaultStart() const;
	TUniquePtr<ITrainer> Trainer;
	// The keys always drive these legs: as the rider's power, or as a simulated trainer's rider.
	FKeyboardTrainer Legs;
	Veloverse::FRider Rider;
	float WeatherClock = 0.f;

	// Unattended rides for tests and stills, from the command line: -RideStart=METRES or
	// -RideFrom=STRETCH,
	// -RideWatts=W (held), -RideShots=SECONDS,SECONDS,... (screenshots with the HUD, into
	// -RideShotDir=), then quit. -RideTrainer=keyboard|sim picks where power comes from, and is
	// only the first choice on the start screen. A status line is logged every few seconds.
	TArray<float> ShotTimes;
	int32 NextShot = 0;
	FString ShotDir;
	// Deterministic trailer clip capture (-RideClip=DIR -RideClipStart=SEC -RideClipFrames=N
	// -RideClipHud=0|1 -RideDrone=x0,y0,z0,tx0,ty0,tz0,x1,y1,z1,tx1,ty1,tz1 in metres).
	FString ClipDir;
	FString ClipMenu;
	bool bClipMenuOpened = false;
	float ClipStart = 4.f;
	int32 ClipFrames = 0;
	int32 ClipFrame = 0;
	bool bClipHud = true;
	bool bDrone = false;
	float DroneDelay = 0.f;
	FVector DroneEye0 = FVector::ZeroVector, DroneEye1 = FVector::ZeroVector;
	FVector DroneTgt0 = FVector::ZeroVector, DroneTgt1 = FVector::ZeroVector;
	// Rider-relative cinema camera (-RideCine=track|flyby,fwd_m,right_m,up_m,lookZ_m,fov).
	int32 CineMode = 0; // 0 off, 1 track, 2 flyby
	FVector CineOffset = FVector::ZeroVector; // cm (X=fwd, Y=right, Z=up)
	float CineLookZ = 95.f;
	float CineFov = 0.f;
	bool bCineAnchored = false;
	FVector CineAnchor = FVector::ZeroVector;
	float LogClock = 0.f;
	// Frames since the last status line: the slowest, and how many took over 50 ms (a hitch the eye
	// sees as the ride stepping, whatever the average).
	float SlowestFrame = 0.f;
	int32 Hitches = 0;
	int32 Frames = 0;
	// The head's rotation, eased toward the road's: the track is straight between samples a metre
	// apart, so following it rigidly turns the view in small kinks several times a second.
	FRotator Head;
	bool bHeadSet = false;
	// The view an automated launch rides in (-RideView=N, ERideView's order); the eyes otherwise.
	int32 ShotView = 0;
	float RideStopAt = -1.f;
	// Stands the rider between these ride seconds and keeps them seated outside them, for captures.
	FVector2f RideStand = FVector2f(-1.f, -1.f);
	// One-off movements asked for at these ride seconds (-RideMoments=), for captures.
	struct FMomentCue
	{
		float At = 0.f;
		int32 Ask = 0; // as FInput::Ask
		bool bLeft = false;
	};
	TArray<FMomentCue> MomentCues; // soonest first
	// The body on the bike: the crank's angle (radians), which drives a pedalling sway, and the
	// roll into a bend, eased, both in degrees. The sway's size follows the effort. In every view
	// but Steady; tests and stills ride steady unless they start with -RideSway.
	bool bSway = false;
	float Crank = 0.f;
	float SmoothCadence = 0.f; // eased RPM driving both leg/crank animation and freehub/drivetrain audio
	float Sway = 0.f;
	float RockAmp = 0.f; // torque- and grade-driven pedal rock amplitude, degrees, eased
	float Lean = 0.f; // physical bike cornering lean, degrees, eased
	float SmoothFrameYaw = 0.f; // the frame's heading, eased for the view over the bars
	bool bFrameYawSet = false;
	float SteerCurve = 0.f; // eased fork steering angle into a bend, degrees
	float Steer = 0.f; // degrees the fork turns into a bend plus crank-frequency weave, right positive
	// The rider's own movement over the takes (RiderMotion.h), and the ride as it last saw it: a
	// pause stops both.
	Veloverse::Rider::FMotion RiderMotion;
	Veloverse::Rider::FInput RiderRide;
	float RoadGrain = 0.f; // the surface under the tyres: 0 smooth, 1 dirt
	// The rider's line: cm toward the inside of the bend, eased, on top of the drift across the
	// lane (RideLine), and the speed's change, eased, which tips the head back on a surge.
	float Apex = 0.f;
	float Surge = 0.f;
	float LastSpeed = -1.f;
	// Head transfer & camera dynamics: neck-damped suspension, Cockpit gaze lead & aero posture,
	// speed-responsive FOV boost, and spring-lagged Chase yaw.
	float HeadLiftZ = 0.f;
	float HeadJudder = 0.f;
	float GazeLead = 0.f;
	float PostureZ = 0.f;
	float BaseFov = 0.f;
	float FovBoost = 0.f;
	float ChasePull = 0.f; // cm the chase camera has dropped back with speed or down a hill, eased
	float ChaseDip = 0.f; // degrees it looks further down on a descent, eased
	float ChaseLift = 0.f; // cm it rises on a descent, eased
	float ChaseClear = 0.f; // cm it rises off the ground under it, eased
	float ChaseYaw = 0.f;
	float RainTilt = 0.f; // degrees the rain slants from ahead, eased
	float Motion = 0.f; // 0 steady to 1 moving, eased, so changing view doesn't jump the line
	float DirtCenterBlend = 0.f; // 0 on asphalt (right lane), 1 on dirt/unlined paths (center)
	float TrailLaneBlend = 0.f; // 1 on concrete trails (M_Trail, 45 cm rubber shoulder -> 65 cm midpoint)
	float SmoothFtpRatio = 0.f; // smoothed watts / FTP so trainer noise never jitters bike rock
	float BikeLiftSm = 0.f; // low-pass bike vertical bounce (tau = 0.05s) so bars don't buzz at 17 Hz
	float BikeJudderSm = 0.f; // low-pass bike pitch judder (tau = 0.05s)
	float GroundLiftSm = 0.f; // cm the tyres are lifted onto the rendered road, eased
	float GroundTyres(const FVector& BikeAt, float FrameYaw, float TipDeg, float Dt);
	bool Moves() const;
	void ResetMotion();
	// Cm right of the centreline the rider rides at S: KeepLeft, wandering with the distance.
	float RideLine(const class URideTrack& On, float S) const;
	// The mouse's look round, degrees on top of the road's view, and how long it has rested.
	float LookYaw = 0.f;
	float LookPitch = 0.f;
	float LookYawTarget = 0.f;
	float LookPitchTarget = 0.f;
	float LookRest = 0.f;
	static constexpr float LookSpeed = 0.12f; // degrees per mouse count, at the profile's 100%
	void MouseLook(APlayerController& Player);
	float QuitAt = -1.f;
	float ProfileAt = -1.f;
	// -RideExecAt=SECONDS -RideExec="cmd|cmd": console commands for a test ride, run once there.
	float ExecAt = -1.f;
	FString ExecCommands;
	// Free look stutter tests: -RideFreeLook=SECONDS turns free look on and sweeps the view +-80
	// degrees once per SECONDS; -RideFrameLog logs each frame's view beside the bike and rider.
	float SweepPeriod = 0.f;
	bool bFrameLog = false;
	// -RideGrassLog: track newly populated landscape batches during a moving capture.
	int32 SwitchQuality = -1;
	float NextGrassSample = -1.f;
	TSet<uint32> LastGrassBatches;
	void LogGrass();
	float RawDx = 0.f, RawDy = 0.f; // this frame's mouse delta before the spike clamp, for the log
	// -RideFrameShots=SECONDS: a screenshot on each of 40 frames in a row from then.
	float BurstAt = -1.f;
	int32 BurstLeft = 40;
	void LogFrame(float Dt);
	void ReadCommandLine();
	// Logs a warning for each command-line flag that does nothing without another.
	void WarnIdleFlags() const;
	void Automate(float Dt);

	TWeakObjectPtr<UDirectionalLightComponent> Sun;
	float SunAngle = -1.f; // the level's own sun disc, degrees, read on the first weather
	FRotator SunAim = FRotator(1000.f, 0.f, 0.f); // where the sun was last turned, none yet
	float LampsSet = -1.f; // MPC_Grass "Lamps" as last set, none yet
	float SunHigh = 40.f;  // the sun's elevation as last applied, degrees (for the birds)
	int32 DayPart = 0;     // the time of day as last applied: 0 auto, 1 morning, 2 midday, 3 evening, 4 night
	float CurrentClearNight = 0.f; // [0, 1] clear-night star visibility from ApplyWeather
	float CurrentAurora = 0.f;     // [0, 1] Frostholm northern lights visibility from ApplyWeather
	float NightSkyClock = 0.f;
	float StarsAlphaSet = -1.f;
	float AuroraAlphaSet = -1.f;
	TWeakObjectPtr<AActor> HiddenNightCloud;
	bool bNightLighting = false;
	bool bNightStarsBuilt = false;
	bool bAuroraBuilt = false;
	bool bNightStarsWarned = false;
	bool bAuroraWarned = false;
	bool bHeadlightNightApplied = false;
	UPROPERTY(Transient) TObjectPtr<class UMaterialInstanceDynamic> StarsMid;
	UPROPERTY(Transient) TObjectPtr<class UMaterialInstanceDynamic> AuroraMid;
	UPROPERTY(Transient) TArray<TObjectPtr<USpotLightComponent>> LampLights;
	TArray<int32> LampLightOf;  // each light's lamp in LampBulbs, INDEX_NONE for none
	TArray<float> LampLightAlpha;
	TArray<FVector> LampBulbs;  // every lit lamp's bulb, world cm, found once
	bool bTownLampsFound = false;
	float LampScanTimer = 0.f;
	float LampPickTimer = 0.f;
	// Street lamp downward spotlight intensity (-RideLampCd=): 40,000 cd (~1,480 lux at 5.2 m)
	// reads as a warm pool on wet storm/evening asphalt under physical exposure.
	float LampCandelas = 40000.f; // -RideLampCd=
	// Headlight intensity scale (-RideHeadlightGain=): its peak is 2,200 cd x gain.
	float HeadlightGain = 1.f;
	float SunLux = 0.f; // the sun's lux as ApplyWeather last set it
	bool bHeadlightLevelLogged = false;
	TWeakObjectPtr<USkyLightComponent> SkyLight;
	TWeakObjectPtr<UExponentialHeightFogComponent> Fog;
	bool bInnerSound = false; // riding L_World_v2
	TOptional<float> ProbeRoughnessBefore; // Lumen's own value, put back when the ride ends
	TOptional<float> ProbeBiasBefore;      // the same for how far Lumen looks past the ground
	TWeakObjectPtr<class USkyAtmosphereComponent> Atmosphere;
	float Rayleigh = 0.f, Mie = 0.f, Absorption = 0.f;
	TWeakObjectPtr<APostProcessVolume> Post;

	static void CameraLook(FPostProcessSettings& Look);
	void ReadKeys();
	// The phone as a second bike computer and remote (PhoneLink.h): publishes the ride's state a few
	// times a second while a phone is watching, and carries out its commands.
	void PhoneRemote(float Dt);
	void PhoneCommand(const FString& Cmd);
	void SaveProfile() const; // Profile.Save(), skipped on automated test rides
	float PhoneStateTimer = 0.f;
	void Ride(float Dt);
	// XR drives a child camera; this pawn's untracked root still carries the bike and rain.
	UPROPERTY(Transient) TObjectPtr<UCameraComponent> VRCamera;
	UPROPERTY(Transient) TObjectPtr<UWidgetComponent> VRHud;
	UPROPERTY(Transient) TObjectPtr<UWidgetComponent> VRMenu;
	Veloverse::VR::FSettings VRSettings;
	TSharedPtr<STextBlock> VRHudText;
	TArray<TSharedPtr<STextBlock>> VRMenuValues;
	TArray<TSharedPtr<SBorder>> VRMenuRows;
	TSharedPtr<STextBlock> VRMenuStatus;
	float VRHudClock = 0.f;
	float VRPanelGain = 0.f;
	float VRRigPitch = 0.f;
	float VRTurnWeight = 0.f;
	float VRLastYaw = 0.f;
	int32 VRSelectedRow = 0;
	int32 VRRouteChoice = INDEX_NONE;
	TOptional<int32> VRTime;
	TOptional<int32> VRWeather;
	bool bVRMenuOpen = false;
	bool bVRWasPaused = false;
	bool bVRConfirmQuit = false;
	float VRBikePitch = 0.f;
	float VRBikeRoll = 0.f;
	float VRBikeLift = 0.f;
	void InitExposureWatch();
	void SetupRideVR();
	void ReadVRKeys(APlayerController& Player);
	void RecenterRideVR();
	void SetupVRPanels();
	void UpdateVRPanels(float Dt);
	void RefreshVRMenu();
	void CloseRideVRMenu();
	void AdjustVRMenu(int32 Direction, bool bActivate);
	void ApplyVRSettings(const TCHAR* Reason, bool bLive = true);
	void PlaceVRPanels(const FVector& NeutralEye, float Yaw);
	float VRVignetteIntensity() const;
	int32 RideTimeOfDay() const { return VRTime.Get(Profile.TimeOfDay); }
	int32 RideWeather() const { return VRWeather.Get(Profile.Weather); }
	void ApplyRideVRHeadMask();
	void PlaceRideVR(const FVector& RoadPos, const FVector& BikeAt, float Yaw, float RoadPitch,
	                 float BikeRoll, float TyreLift, float Dt);
	void Place();
	void PlaceRain(float Dt);
	bool Sheltered(float Dt);
	float ShelterClock = 0.f;
	bool bShelter = false;
	void MakeBikeParts();
	void MakeRider();
	void PoseBike();
	bool HasBike() const;
	// The profile's body and bike (RiderShapes.h) resolved to assets that exist, falling back one
	// step at a time to today's look (the male body, Road Midnight, its own takes). Called once
	// the profile is read, before the parts and rider are made, and again from SetProfile when the
	// choice changes (bLiveRepoint: the ride's and the Kit preview's meshes move with it).
	void UseLook(bool bLiveRepoint);
	int32 LookBody = 0, LookBike = 0;   // into Veloverse::Shapes' tables
	FString LookBodyMesh;               // the body's skeletal mesh
	FString LookTakes[3];               // its efforts on this bike's bars, easiest first
	FString LookCockpit;                // its arms over the bars
	FString LookBikeFolder;             // the bike's nine parts
	FVector LookScreen = FVector(55.806f, 0.f, 90.589f); // the GPS head unit's quad on the computer
	FString ShotBody, ShotBike;         // -RideBody= / -RideBike= pin the look for stills and tests
	void FindWeather();
	void ApplyWeather();
	// The profile's settings: the units, the view, ERG and the grass's reach.
	void UseSettings();
	bool BareHands() const; // the kit's gloves are off
	void ApplyKit(); // the profile's skin tone, hair and kit colours on both copies of the rider
	void SetGrassPriority(int32 FramesToPrioritize);
	void UseGrassReach(); // grass.CullDistanceScale from the Grass setting, net of r.ViewDistanceScale
	float GrassViewScale = -1.f; // the r.ViewDistanceScale it was set against
	int32 GrassWarmupFrames = 0;
	int32 GrassPriorityFrames = 0;
	int32 GrassFlushCountdown = 0; // post-teleport countdown so grass.FlushCache runs after LastFrameCameras updates

public:
	// The Kit page's turntable: the bike and a third copy of the rider in the profile's kit, pedalling
	// as they turn in a studio of their own, high above the land and seen only by its capture. The page
	// asks for it each frame it shows (Radius: the card's corners, in pixels), for the part to look at
	// and the size to render; it renders only while asked, and is null until the first ask has built
	// it. A change of View moves the camera there and turns the rider to show it.
	const FSlateBrush* KitPreview(float Radius, EKitView View, FIntPoint Pixels) const;
	// The swatch of a kit part the rider wears: the profile's pick, or the one that is the body's own
	// colour; -1 when that colour is on no swatch.
	int32 KitWorn(int32 Which) const;
	void TurnKit(float Degrees); // the turntable, by hand: it stays put a few seconds, then turns on
	int32 ClipFrameIndex() const { return ClipFrame; }
	int32 ClipFrameTotal() const { return ClipFrames; }

private:
	void MakeKitPreview();
	void StudioLook(int32 Variant);
	void TurnKitPreview(float Dt);
	UPROPERTY(Transient) TObjectPtr<USceneComponent> Studio;
	UPROPERTY(Transient) TObjectPtr<USceneComponent> Turntable;
	UPROPERTY(Transient) TObjectPtr<USceneCaptureComponent2D> StudioCapture;
	UPROPERTY(Transient) TObjectPtr<UTextureRenderTarget2D> StudioTarget;
	UPROPERTY(Transient) TArray<TObjectPtr<UStaticMeshComponent>> StudioParts;
	UPROPERTY(Transient) TObjectPtr<USkeletalMeshComponent> StudioRider;
	UPROPERTY(Transient) TArray<TObjectPtr<ULocalLightComponent>> StudioLights;
	UPROPERTY(Transient) TObjectPtr<UStaticMeshComponent> StudioBackdrop; // the Kit preview's grey
	UPROPERTY(Transient) TObjectPtr<ULocalLightComponent> StudioWash;     // and the light on it
	mutable EKitView StudioWants = EKitView::Whole;                  // the page's last ask
	mutable FIntPoint StudioPixels = FIntPoint(780, 1060);
	EKitView StudioView = EKitView::Whole; // the view the camera is at or on its way to
	FVector StudioCentre = FVector::ZeroVector; // what it looks at, on the turntable
	float StudioTall = 0.f; // cm of the studio the frame's height takes in; 0 before the first frame
	float StudioTurnTo = 214.f; // degrees: where the turntable is easing to
	float StudioHold = 0.f;     // seconds before it turns by itself again
	float StudioOpenFor = 0.f;  // seconds since the page opened
	void AimKitPreview(float Dt);
	mutable FSlateBrush StudioBrush;
	mutable double StudioAsked = -1.0; // FPlatformTime::Seconds() of the page's last ask
	float StudioTurn = 214.f; // degrees: starts three-quarters on, the drive side toward the camera
	float StudioCrank = 0.f;
	bool bStudioOn = false;
	float StudioRunFor = 0.f; // seconds the capture has run, for -RideKitDump
	int32 StudioDumps = 0;
};
