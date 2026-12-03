#include "RideHUD.h"

#include "RideOverlay.h"
#include "RidePawn.h"

void ARideHUD::BeginPlay()
{
	Super::BeginPlay();
	if (APlayerController* Player = GetOwningPlayerController())
	{
		Overlay = CreateWidget<URideOverlay>(Player, URideOverlay::StaticClass());
		Overlay->AddToViewport(0); // under the menus
	}
}

void ARideHUD::DrawHUD()
{
	Super::DrawHUD();
	if (const ARidePawn* Pawn = Cast<ARidePawn>(GetOwningPawn()))
	{
		Pawn->DrawBikeScreen(Canvas);
	}
}
