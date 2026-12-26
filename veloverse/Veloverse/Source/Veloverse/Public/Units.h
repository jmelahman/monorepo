// Metric or imperial, as the rider chose (FRideProfile::bImperial): everything that shows a
// distance, a speed or a height reads it from here. ARidePawn sets it when the profile loads or
// changes.
#pragma once

#include "CoreMinimal.h"
#include "NumberFormat.h"

namespace Veloverse::Units
{
inline bool bImperial = false;

constexpr double MetresPerMile = Veloverse::MetresPerMile;
constexpr double FeetPerMetre = 3.28084;
constexpr double PoundsPerKilo = 2.20462;

// Kilometres or miles, from metres.
inline double Long(double Metres) { return bImperial ? Metres / MetresPerMile : Metres / 1000.0; }
inline const TCHAR* LongUnit() { return bImperial ? TEXT("mi") : TEXT("km"); }

// km/h or mph, from metres a second.
inline double Speed(double Mps) { return bImperial ? Mps * 3600.0 / MetresPerMile : Mps * 3.6; }
inline const TCHAR* SpeedUnit() { return bImperial ? TEXT("mph") : TEXT("km/h"); }

// Metres or feet, from metres.
inline double Height(double Metres) { return bImperial ? Metres * FeetPerMetre : Metres; }
inline const TCHAR* HeightUnit() { return bImperial ? TEXT("ft") : TEXT("m"); }

// Kilograms or pounds, from kilograms, and back.
inline double Mass(double Kilos) { return bImperial ? Kilos * PoundsPerKilo : Kilos; }
inline double Kilos(double Shown) { return bImperial ? Shown / PoundsPerKilo : Shown; }
inline const TCHAR* MassUnit() { return bImperial ? TEXT("lb") : TEXT("kg"); }

// A number to 0, 1 or 2 places with thousands commas.
inline FString Number(double Value, int32 Places)
{
	return UTF8_TO_TCHAR(Veloverse::FormatThousands(Value, Places).c_str());
}

// "12.3 km", "1,924.5 km", "7.6 mi" or "1,195.8 mi", from metres.
inline FString Distance(double Metres, int32 Places = 1)
{
	return UTF8_TO_TCHAR(Veloverse::FormatDistance(Metres, bImperial, Places).c_str());
}

// "120 m" or "394 ft", from metres.
inline FString Rise(double Metres) { return Number(Height(Metres), 0) + TEXT(" ") + HeightUnit(); }
} // namespace Veloverse::Units
