// What Settings > Credits names: every recording and model that asks for attribution, and the
// sounds' CC0 authors. The sounds mirror scripts/audio_credits.py, which also writes
// Content/Audio/CREDITS.txt; scripts/test_audio_credits.py keeps the two together.
#pragma once

#include "CoreMinimal.h"

struct FRideCredit
{
	const TCHAR* Title;
	const TCHAR* Author;
	const TCHAR* Licence;
	const TCHAR* Changes;
	const TCHAR* Link;
};

inline const FRideCredit RideSoundCredits[] = {
	{TEXT("Vehicle_Car_Passby_Exterior_Mono.wav"), TEXT("Nox_Sound"), TEXT("CC0 1.0"), TEXT("cut, resampled, high-passed, levelled, looped"), TEXT("freesound.org/s/522222")},
	{TEXT("Gentle lapping waves - Sand Point Beach 6-20-24"), TEXT("Ambient-X"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/743342")},
	{TEXT("Cliffside Ocean Waves"), TEXT("black_trillium"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/711903")},
	{TEXT("Wind in Pine Trees, Soft Rustle, Slaley Forest, ORTF Stereo"), TEXT("Hear_it_use_it"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/849627")},
	{TEXT("wind blows through marram grass 1229 PM 240726_0842"), TEXT("klankbeeld"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/768388")},
	{TEXT("Kalgoorlie Wind #4"), TEXT("kangaroovindaloo"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/180235")},
	{TEXT("Storm wind on bridge.wav"), TEXT("juskiddink"), TEXT("CC BY 4.0"), TEXT("high-passed, looped, re-levelled"), TEXT("freesound.org/s/81187")},
	{TEXT("Rain on grass and leaves"), TEXT("SamsterBirdies"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, limited, re-levelled"), TEXT("freesound.org/s/584268")},
	{TEXT("bicycle ride clean.wav"), TEXT("klankbeeld"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/191427")},
	{TEXT("VEHBike_Bicycle Wheel Rides On Fine gravel.Close Up_EM"), TEXT("newlocknew"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/715789")},
	{TEXT("edge forest 726AM 210221_0257"), TEXT("klankbeeld"), TEXT("CC BY 4.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/593690")},
	{TEXT("Seagulls_short.wav"), TEXT("Lydmakeren"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/510917")},
	{TEXT("Herring Gull passing over roof"), TEXT("genghisattenborough"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/744592")},
	{TEXT("Bike Pedal and Chain"), TEXT("JZProductions"), TEXT("CC BY 4.0"), TEXT("cut, resampled, re-levelled, looped or faded"), TEXT("freesound.org/s/147380")},
	{TEXT("Bicycle Pedalling Rolling Braking_01"), TEXT("Rudmer_Rotteveel"), TEXT("CC0 1.0"), TEXT("cut, re-levelled, looped or faded"), TEXT("freesound.org/s/719482")},
};

inline const FRideCredit RideSunoCredit = {
	TEXT("Menu music, ride cues and some interface sounds"), TEXT("AI-generated with Suno"),
	TEXT("Suno paid plan"), TEXT("cut, faded or looped, re-levelled"), TEXT("suno.com")};

// The DZ pack's licence is as the project's download notes record it (steam-release/STORE-FACTS.md).
inline const FRideCredit RideModelCredits[] = {
	{TEXT("Five Birch trees pack (lowpoly, LODs)"), TEXT("LOLIPOP"), TEXT("CC BY 4.0"), TEXT("textures repacked, lower LODs dropped"), TEXT("fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29")},
	{TEXT("DZ Sample Trees"), TEXT("DropZone Studios"), TEXT("CC BY 4.0"), TEXT("placed and scaled in the world"), TEXT("fab.com/listings/7c95ac5f-246e-42fb-9d2a-4807db87f69d")},
};

// Epic's Unreal Engine EULA trademark and copyright notice (unrealengine.com/eula/unreal).
// Kept in sync with scripts/unreal_notice.txt; scripts/test_unreal_notice.py checks both.
inline const TCHAR* RideEngineNotice =
	TEXT("Veloverse uses Unreal\u00ae Engine. Unreal\u00ae is a trademark or registered trademark of Epic Games, Inc. in the United States of America and elsewhere.");
inline const TCHAR* RideEngineCopyright =
	TEXT("Unreal\u00ae Engine, Copyright 1998 \u2013 2026, Epic Games, Inc. All rights reserved.");
