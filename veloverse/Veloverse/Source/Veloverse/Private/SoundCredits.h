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
	{TEXT("High Force Waterfall, Bottom of Gorge, Massive Roar, Teesdale UK - Stereo"), TEXT("Hear_it_use_it"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/849934")},
	{TEXT("Felix Blume - Cows Mooing 1 min"), TEXT("qubodup"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/181955")},
	{TEXT("Cow - Moo 1 - 96kHz.wav"), TEXT("JarredGibb"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/233130")},
	{TEXT("Cow - Moo 6 - 96kHz.wav"), TEXT("JarredGibb"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/233133")},
	{TEXT("Single Goat Bleating 2x"), TEXT("Kinoton"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/581240")},
	{TEXT("Bleating Goat"), TEXT("aisselles"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/722658")},
	{TEXT("Baby goat bleating"), TEXT("jsbarrett"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/200333")},
	{TEXT("Sheep baaing 5 - Norwegian sheep expressing itself concisely"), TEXT("michaelperfect"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/710300")},
	{TEXT("Ewe Shetland Sheep Baa"), TEXT("satoristudios3"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/692900")},
	{TEXT("sheep bleat outdoors"), TEXT("Yuval"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/210511")},
	{TEXT("Crickets in a grass field at night"), TEXT("TimoSchmied"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/530978")},
	{TEXT("230819_2537_FR_Summer_twilight_in_the_mountains.wav"), TEXT("kevp888"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/701473")},
	{TEXT("Tawny Owl - Male"), TEXT("sean.townsend"), TEXT("CC BY 3.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/202917")},
	{TEXT("tawnyhoot.wav"), TEXT("Sparrer"), TEXT("CC BY 4.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/59229")},
	{TEXT("Soutuvene, liplatus venettä vasten / Rowing boat, wooden, small waves lapping against the boat, holding still on a lake when fishing, autumn"), TEXT("YleArkisto"), TEXT("CC BY 4.0"), TEXT("cut, mono, filtered, looped, re-levelled"), TEXT("freesound.org/s/361112")},
	{TEXT("221101_2231_FR_WindyMarina.wav"), TEXT("kevp888"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/658517")},
	{TEXT("Mooring Rope.wav"), TEXT("Rmutt"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/145721")},
	{TEXT("Lakefront waves.wav"), TEXT("HenKonen"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/682200")},
	{TEXT("260705- Tram passing by - Liège, Belgium (Stereo, to the right)"), TEXT("Valerie-Vivegnis"), TEXT("CC0 1.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/861335")},
	{TEXT("230502_2413FR_DistantUrbanAtmosphere.wav"), TEXT("kevp888"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/688276")},
	{TEXT("Quiet and calm street (Switzerland)"), TEXT("xkeril"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/689548")},
	{TEXT("Square people city NL 1228PM 220620_0418.wav"), TEXT("klankbeeld"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/659242")},
	{TEXT("Bicycle Passes 2.WAV"), TEXT("jakobthiesen"), TEXT("CC BY 3.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/194860")},
	{TEXT("130914 Brook, babbling small stream water bird, Sarah's cottage"), TEXT("TRP"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/715694")},
	{TEXT("Stream Nov.wav"), TEXT("juskiddink"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/136403")},
	{TEXT("Flowing river."), TEXT("Tom_Kaszuba"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/660252")},
	{TEXT("waves small close 07 190515_1380.wav"), TEXT("klankbeeld"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/569009")},
	{TEXT("Palm Trees in the Wind.wav"), TEXT("StrangeAcoustics"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/346106")},
	{TEXT("Crickets - Jungle & Summer day"), TEXT("Vrymaa"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/805467")},
	{TEXT("Cicadas_mono_3.wav"), TEXT("shiversmedia"), TEXT("CC BY 4.0"), TEXT("cut, mono, filtered, looped, re-levelled"), TEXT("freesound.org/s/198549")},
	{TEXT("Birds near a jungle stream (with Montezuma oropendola)"), TEXT("zachrau"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/812934")},
	{TEXT("Cloud Forest Frogs"), TEXT("RTB45"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/473572")},
	{TEXT("Ambiance_Hot_Spring_Furnas_Caldeiras_Loop_Stereo_04"), TEXT("Nox_Sound"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/829623")},
	{TEXT("20090828.krisuvik.hotspring.03.wav"), TEXT("dobroide"), TEXT("CC BY 4.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/79275")},
	{TEXT("mountain wind heavy strong gusts Swiss Alps.flac"), TEXT("kyles"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/454092")},
	{TEXT("2015-04-09 Svínafellsjökull glacier top.flac"), TEXT("drelliott0net"), TEXT("CC BY 4.0"), TEXT("cut, mono, filtered, faded, re-levelled"), TEXT("freesound.org/s/376184")},
	{TEXT("Drops in the small cave"), TEXT("Selector"), TEXT("CC0 1.0"), TEXT("cut, filtered, looped, re-levelled"), TEXT("freesound.org/s/402929")},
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
