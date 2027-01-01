// Opens the menus over the ride and hands input between them and the rider. A ride starts on the
// start screen unless it is automated from the command line (ARidePawn::Automated).
//
// -RideTour=DIR shows the menus unattended: the start screen, the routes, the sensors, the graphics
// and rider settings, the stats, some riding (-RideTourRide=SECONDS, 40 by default), the pause menu
// and the ride's review, each saved with its screenshot into DIR as menu_*.png, then quits.
// -RideTourRoute=N also changes route halfway through the ride, as the dock's button does: the
// routes page over the ride (menu_8_change.png), then route N, the ride going on along it.
// -RideTour=DIR -RideTourCredits saves only start.png and credits.png (Settings > Credits).
// -RideTourKit shows the Kit page instead: each of its tabs, saved as kit_*.png (scripts/kit_stills.sh).
// -RideTourGoal shows the rider's goal instead: its card, editor and ride summary, saved as goal_*.png.
// -RideTourPause shows Settings (without World), the pause menu, and steps Weather and Time of day
// with controller keys, saved as pause_*.png.
// -RideTourDelete shows Stats with this week best, Ride history's Delete ride button, its confirm
// dialog, the list after deleting one ride, the empty list and the empty start screen (delete_*.png).
// -RideTourReview shows Ride history review for the newest demo ride (review.png).
#pragma once

#include "CoreMinimal.h"
#include "GameFramework/PlayerController.h"
#include "RidePlayerController.generated.h"

class ARidePawn;
class URideMenu;
enum class ERideMenuPage : uint8;

UCLASS()
class VELOVERSE_API ARidePlayerController : public APlayerController
{
	GENERATED_BODY()

public:
	void ShowStart();
	void ShowPause();
	void Ride();    // from the start screen
	void Resume();  // from the pause menu
	void EndRide(); // from the pause menu: saves the ride and shows its summary
	void ShowSummary();
	void ShowWorkoutDone();
	void ShowRoutes(); // mid-ride, from the dock: pick another route and ride on along it
	void OpenClipMenu(const FString& Name); // trailer capture: open a specific menu page cleanly
	// Riding: the cursor and dock with the mouse, or free look's mouse as a head alone.
	void RideInput();
	// Back to the start screen, the ride reset: a fresh pawn in the same world, not a level reload
	// (OpenLevel tore L_World down for ~14 s and loaded it again; the 1 Dec QA notes saw ~20 s).
	void Restart();
	// Switch to another available map (saves Profile.LastMap and opens back on the Routes page).
	// Returns true when a level load was started.
	bool SwitchMap(const FString& MapId);
	void Quit();
	bool InMenu() const;
	ARidePawn* Rider() const;

protected:
	virtual void OnPossess(APawn* InPawn) override;

private:
	UPROPERTY(Transient) TObjectPtr<URideMenu> Menu;
	FString TourDir;
	FString ChartTourBatch;
	int32 TourStep = 0;
	double ChartStepAt = 0;
	int32 TourKeys = -1; // the next of -RideTourKit's arrow keys; -1 before its page opens
	float TourRide = 40.f;
	int32 TourRoute = -1;
	int32 TourChange = 0; // the route change's steps: open, shot, pick
	FTimerHandle TourTimer;
	bool bRestarting = false; // OnPossess from Restart: the menus only, not the first launch's setup
	bool TourChangeRoute();
	void Tour();
	void ChartTour();
	void KitTour();
	void GoalTour();
	void DeleteTour();
	void DeleteWorkoutTour();
	void ReviewTour();
	void PauseTour();
	void SharedTour();
	void RaceTour();
	void EveryRouteTour();
	void DetectQualityOnFirstLaunch();
	void UseCursor();
	void Open(ERideMenuPage Page);
	void Close();
};
