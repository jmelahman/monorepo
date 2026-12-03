// Puts the ride's overlay (URideOverlay) on the screen, and draws the bike computer at the
// display's resolution over its place in the scene (ARidePawn::DrawBikeScreen).
#pragma once

#include "CoreMinimal.h"
#include "GameFramework/HUD.h"
#include "RideHUD.generated.h"

class URideOverlay;

UCLASS()
class VELOVERSEUE_API ARideHUD : public AHUD
{
	GENERATED_BODY()

protected:
	virtual void BeginPlay() override;
	virtual void DrawHUD() override;

private:
	UPROPERTY(Transient) TObjectPtr<URideOverlay> Overlay;
};
