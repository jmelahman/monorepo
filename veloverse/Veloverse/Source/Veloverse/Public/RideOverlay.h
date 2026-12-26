// The HUD over the ride, painted in code to the layout in the design canvas (a 1280x720 frame,
// scaled to the screen's height). Top left: power, its zone, the zone bar and the rider's
// four stats (PowerPanel.h). Top right, the same
// size as the power panel to mirror it: the grade as a badge, the road ahead or the climb you're
// on coloured yellow to red, and at its foot the stretch you're in over a bar of the loop; the
// weather under it. Top middle: the ride so far. Along the foot, when on: the dock (Dock.h) and the
// graphs of power and heart rate; H puts the panels away.
#pragma once

#include "CoreMinimal.h"
#include "Blueprint/UserWidget.h"
#include "Dock.h"
#include "RideOverlay.generated.h"

class ARidePawn;
class FRideSegments;
class URideTrack;
namespace VeloversePaint
{
struct FPainter;
}

UCLASS()
class VELOVERSE_API URideOverlay : public UUserWidget
{
	GENERATED_BODY()

protected:
	virtual TSharedRef<SWidget> RebuildWidget() override;
	virtual void NativeTick(const FGeometry& Geometry, float DeltaTime) override;
	virtual int32 NativePaint(const FPaintArgs& Args, const FGeometry& Geometry, const FSlateRect& Culling,
	                          FSlateWindowElementList& Out, int32 Layer, const FWidgetStyle& Style,
	                          bool bParentEnabled) const override;

private:
	// The road every SampleM metres: height in metres, and the grade over the 50 m round it.
	static constexpr float SampleM = 10.f;
	TArray<float> Heights;
	TArray<float> Grades;
	struct FClimb
	{
		float Start = 0.f, Top = 0.f; // metres along the track
		float Rise = 0.f;             // metres
		float Steepest = 0.f;         // rise over run
	};
	TArray<FClimb> Climbs;          // the route's segment climbs, once the pawn has found them
	TWeakObjectPtr<const URideTrack> ClimbsOf;
	void TakeClimbs(const FRideSegments& Segments);
	float LengthM = 0.f;
	bool bClosed = false;
	TWeakObjectPtr<const URideTrack> Surveyed;

	// Power as shown, eased over about a second so the number and the zone don't flicker.
	float Watts = 0.f;
	// And as a workout judges it: the mean of the last 3 s, sampled every 0.1 s.
	TArray<float> PowerSamples;
	float SinceSample = 0.f;
	float Watts3 = 0.f;
	float FrameSeconds = 0.f; // the frame time, smoothed over about half a second, for the counter
	mutable bool bRideStatsCombined = false; // previous frame state for resize hysteresis

	const ARidePawn* Rider() const;
	void Survey(const URideTrack& Track);
	float HeightAt(float Metres) const;
	float GradeAt(float Metres) const;
	// The climb at Metres, or the next one within Reach, with its start and top unwrapped past Here.
	const FClimb* ClimbAt(float Metres, bool& bOn, float& Start, float& Top, float Reach) const;
	void PaintGraphs(const VeloversePaint::FPainter& P, float W, float H) const;
	void PaintDock(const VeloversePaint::FPainter& P, const Veloverse::FDockLayout& L, const FLinearColor& Accent) const;
	void PaintTurnBar(const VeloversePaint::FPainter& P, float W, float H, float DockShown,
	                  const FLinearColor& Accent) const;
};
