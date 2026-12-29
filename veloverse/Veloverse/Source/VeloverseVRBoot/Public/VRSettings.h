#pragma once

#include <cmath>

namespace Veloverse::VR
{
inline constexpr int DefaultRenderScale = 70;
inline constexpr int MinRenderScale = 50;
inline constexpr int MaxRenderScale = 100;
inline constexpr float DefaultBikeDamping = 0.22f;
inline constexpr float MinBikeDamping = 0.05f;
inline constexpr float MaxBikeDamping = 0.60f;
inline constexpr float MaxEyeOffset = 50.f;

inline constexpr float ClampEyeOffset(float Cm)
{
	return Cm < -MaxEyeOffset ? -MaxEyeOffset : Cm > MaxEyeOffset ? MaxEyeOffset : Cm;
}

// Also used on raw JSON numbers before narrowing: wrong types/missing/nonfinite values fall back,
// finite values saturate, and render scale rounds to a whole percentage.
inline double Bounded(double Value, double Min, double Max, double Fallback)
{
	return !std::isfinite(Value) ? Fallback : Value < Min ? Min : Value > Max ? Max : Value;
}

struct FSettings
{
	int RenderScale = DefaultRenderScale;
	float ForwardCm = 0.f;
	float UpCm = 0.f;
	float BikeDamping = DefaultBikeDamping;
	// Gentle road pitch by default; true locks the horizon flat.
	bool bHorizonLock = false;
	float Vignette = 0.f;
	bool bShowHud = true;

	void Clamp()
	{
		RenderScale = static_cast<int>(Bounded(RenderScale, MinRenderScale, MaxRenderScale, DefaultRenderScale));
		ForwardCm = static_cast<float>(Bounded(ForwardCm, -MaxEyeOffset, MaxEyeOffset, 0));
		UpCm = static_cast<float>(Bounded(UpCm, -MaxEyeOffset, MaxEyeOffset, 0));
		BikeDamping = static_cast<float>(Bounded(BikeDamping, MinBikeDamping, MaxBikeDamping, DefaultBikeDamping));
		Vignette = static_cast<float>(Bounded(Vignette, 0, 1, 0));
	}
};
}
