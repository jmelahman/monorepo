#include "RideRecord.h"
#include "RaceMenu.h"

#include "FitFile.h"
#include "ProfileDevice.h"
#include "Progress.h"
#include "RideDelete.h"
#include "RideImport.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformFileManager.h"
#include "HAL/PlatformMisc.h"
#include "HAL/PlatformProcess.h"
#include "Misc/FileHelper.h"
#include "Misc/Guid.h"
#include "Misc/Paths.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"
#include "Serialization/JsonWriter.h"

namespace
{
FString ProfileFile() { return FRideProfile::Folder() / TEXT("profile.json"); }
FString DeviceFile() { return FRideProfile::Folder() / TEXT("device.json"); }

TSharedPtr<FJsonObject> ReadJson(const FString& File)
{
	FString Text;
	TSharedPtr<FJsonObject> Object;
	if (FFileHelper::LoadFileToString(Text, *File))
	{
		FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Object);
	}
	return Object;
}

bool WriteJson(const FString& File, const TSharedRef<FJsonObject>& Object)
{
	FString Text;
	FJsonSerializer::Serialize(Object, TJsonWriterFactory<>::Create(&Text));
	return FFileHelper::SaveStringToFile(Text, *File, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM);
}

// Only the new metadata uses this strict, optional view. The existing ride loader
// still reads its named summary and sample columns, independent of extra root keys.
struct FTrainingJson
{
	const FJsonObject& Object;

	std::optional<std::string> String(const char* Key) const
	{
		const auto Value = Object.TryGetField(UTF8_TO_TCHAR(Key));
		if (!Value || Value->Type != EJson::String) return std::nullopt;
		const FString Text = Value->AsString();
		const FTCHARToUTF8 Utf8(*Text, Text.Len());
		return std::string(Utf8.Get(), Utf8.Length());
	}

	std::optional<double> Number(const char* Key) const
	{
		const auto Value = Object.TryGetField(UTF8_TO_TCHAR(Key));
		if (!Value || Value->Type != EJson::Number) return std::nullopt;
		return Value->AsNumber();
	}

	bool IsNull(const char* Key) const
	{
		const auto Value = Object.TryGetField(UTF8_TO_TCHAR(Key));
		return Value && Value->Type == EJson::Null;
	}

	std::optional<FTrainingJson> Child(const char* Key) const
	{
		const TSharedPtr<FJsonObject>* ChildObject = nullptr;
		if (!Object.TryGetObjectField(UTF8_TO_TCHAR(Key), ChildObject) || !ChildObject->IsValid()) return std::nullopt;
		return FTrainingJson{**ChildObject};
	}

	template <typename Visit>
	void EachObject(const char* Key, Visit&& Visitor) const
	{
		const TArray<TSharedPtr<FJsonValue>>* Values = nullptr;
		if (!Object.TryGetArrayField(UTF8_TO_TCHAR(Key), Values)) return;
		for (const auto& Value : *Values)
		{
			const TSharedPtr<FJsonObject>* ChildObject = nullptr;
			if (Value && Value->TryGetObject(ChildObject) && ChildObject->IsValid())
			{
				Visitor(FTrainingJson{**ChildObject});
			}
		}
	}
};

void WriteRideTraining(FJsonObject& Root, const Veloverse::FRideTraining& Training)
{
	if (Training.PlanRide)
	{
		const auto& Link = *Training.PlanRide;
		const auto O = MakeShared<FJsonObject>();
		O->SetStringField(TEXT("plan"), UTF8_TO_TCHAR(Link.Plan.c_str()));
		O->SetStringField(TEXT("enrollment"), UTF8_TO_TCHAR(Link.Enrollment.c_str()));
		O->SetNumberField(TEXT("session"), Link.Session);
		Root.SetObjectField(TEXT("plan_session"), O);
	}
	if (!Training.Workouts.empty())
	{
		TArray<TSharedPtr<FJsonValue>> Runs;
		for (const auto& Run : Training.Workouts)
		{
			const auto O = MakeShared<FJsonObject>();
			O->SetStringField(TEXT("name"), UTF8_TO_TCHAR(Run.Name.c_str()));
			O->SetStringField(TEXT("revision"), UTF8_TO_TCHAR(Run.Revision.c_str()));
			TArray<TSharedPtr<FJsonValue>> Intervals;
			for (const auto& Interval : Run.Intervals)
			{
				const auto Row = MakeShared<FJsonObject>();
				Row->SetNumberField(TEXT("step"), Interval.Step);
				Row->SetStringField(TEXT("label"), UTF8_TO_TCHAR(Interval.Label.c_str()));
				Row->SetNumberField(TEXT("seconds"), Interval.Seconds);
				Row->SetNumberField(TEXT("actual_w"), Interval.ActualWatts);
				if (Interval.PlannedWatts)
				{
					Row->SetNumberField(TEXT("planned_w"), *Interval.PlannedWatts);
				}
				else
				{
					Row->SetField(TEXT("planned_w"), MakeShared<FJsonValueNull>());
				}
				Intervals.Add(MakeShared<FJsonValueObject>(Row));
			}
			O->SetArrayField(TEXT("intervals"), Intervals);
			Runs.Add(MakeShared<FJsonValueObject>(O));
		}
		Root.SetArrayField(TEXT("workouts"), Runs);
	}
}

TSharedRef<FJsonObject> DeviceJson(const Veloverse::FProfileDevice& Device)
{
	TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
	Veloverse::WriteProfileDevice(
	    Device, [O](const char* Key, double Value) { O->SetNumberField(UTF8_TO_TCHAR(Key), Value); },
	    [O](const char* Key, bool Value) { O->SetBoolField(UTF8_TO_TCHAR(Key), Value); });
	return O;
}

TSharedRef<FJsonObject> SummaryJson(const Veloverse::FSummary& S)
{
	TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
	O->SetNumberField(TEXT("seconds"), S.Seconds);
	O->SetNumberField(TEXT("metres"), S.Metres);
	O->SetNumberField(TEXT("climbed_m"), S.Climbed);
	O->SetNumberField(TEXT("average_w"), S.AverageWatts);
	O->SetNumberField(TEXT("normalized_w"), S.NormalizedWatts);
	O->SetNumberField(TEXT("max_w"), S.MaxWatts);
	O->SetNumberField(TEXT("kj"), S.Kilojoules);
	O->SetNumberField(TEXT("average_rpm"), S.AverageCadence);
	O->SetNumberField(TEXT("average_bpm"), S.AverageHeartRate);
	O->SetNumberField(TEXT("max_bpm"), S.MaxHeartRate);
	O->SetNumberField(TEXT("average_ms"), S.AverageSpeed);
	O->SetNumberField(TEXT("intensity"), S.Intensity);
	O->SetNumberField(TEXT("tss"), S.Tss);
	O->SetNumberField(TEXT("vi"), S.VariabilityIndex);
	O->SetNumberField(TEXT("ef"), S.EfficiencyFactor);
	if (S.bHasDecoupling)
	{
		O->SetNumberField(TEXT("decoupling_pct"), S.AerobicDecoupling);
	}
	TArray<TSharedPtr<FJsonValue>> Zones, Best;
	for (const double Z : S.ZoneSeconds)
	{
		Zones.Add(MakeShared<FJsonValueNumber>(Z));
	}
	for (const double B : S.Best)
	{
		Best.Add(MakeShared<FJsonValueNumber>(B));
	}
	O->SetArrayField(TEXT("zone_seconds"), Zones);
	O->SetArrayField(TEXT("best_w"), Best); // over RideStats.h's BestDurations
	return O;
}

Veloverse::FSummary SummaryOf(const FJsonObject& O)
{
	Veloverse::FSummary S;
	S.Seconds = O.GetNumberField(TEXT("seconds"));
	S.Metres = O.GetNumberField(TEXT("metres"));
	S.Climbed = O.GetNumberField(TEXT("climbed_m"));
	S.AverageWatts = O.GetNumberField(TEXT("average_w"));
	S.NormalizedWatts = O.GetNumberField(TEXT("normalized_w"));
	S.MaxWatts = O.GetNumberField(TEXT("max_w"));
	S.Kilojoules = O.GetNumberField(TEXT("kj"));
	S.AverageCadence = O.GetNumberField(TEXT("average_rpm"));
	S.AverageHeartRate = O.GetNumberField(TEXT("average_bpm"));
	S.MaxHeartRate = O.GetNumberField(TEXT("max_bpm"));
	S.AverageSpeed = O.GetNumberField(TEXT("average_ms"));
	S.Intensity = O.GetNumberField(TEXT("intensity"));
	S.Tss = O.GetNumberField(TEXT("tss"));
	double Opt = 0.0;
	S.VariabilityIndex = O.TryGetNumberField(TEXT("vi"), Opt)
	                         ? Opt
	                         : (S.AverageWatts > 1.0 ? S.NormalizedWatts / S.AverageWatts : 0.0);
	S.EfficiencyFactor = O.TryGetNumberField(TEXT("ef"), Opt)
	                         ? Opt
	                         : (S.AverageHeartRate > 1.0 ? S.NormalizedWatts / S.AverageHeartRate : 0.0);
	if (O.TryGetNumberField(TEXT("decoupling_pct"), Opt))
	{
		S.AerobicDecoupling = Opt;
		S.bHasDecoupling = true;
	}
	const TArray<TSharedPtr<FJsonValue>>* Values = nullptr;
	if (O.TryGetArrayField(TEXT("zone_seconds"), Values))
	{
		for (int32 I = 0; I < FMath::Min(Values->Num(), 7); ++I)
		{
			S.ZoneSeconds[I] = (*Values)[I]->AsNumber();
		}
	}
	if (O.TryGetArrayField(TEXT("best_w"), Values))
	{
		for (int32 I = 0; I < FMath::Min(Values->Num(), static_cast<int32>(S.Best.size())); ++I)
		{
			S.Best[I] = (*Values)[I]->AsNumber();
		}
	}
	return S;
}
} // namespace

FString FRideRecorder::RidesFolder() { return FRideProfile::Folder() / TEXT("Rides"); }

// The rider's own folder (~/.config/Veloverse on Linux), outside the game's install, so a new build
// unpacked over or beside the old one keeps the profile, rides and segment history. Anything a build
// before this kept in the game's Saved folder moves across the first time.
FString FRideProfile::Folder()
{
	static const FString Path = []
	{
#if PLATFORM_LINUX
		// UserSettingsDir is ~/.config/Epic on Linux, so go by the XDG rule ourselves.
		FString Config = FPlatformMisc::GetEnvironmentVariable(TEXT("XDG_CONFIG_HOME"));
		if (Config.IsEmpty()) Config = FPaths::Combine(FPlatformProcess::UserHomeDir(), TEXT(".config"));
		const FString Mine = FPaths::Combine(Config, TEXT("Veloverse"));
#else
		const FString Mine = FPaths::Combine(FPlatformProcess::UserSettingsDir(), TEXT("Veloverse"));
#endif
		const FString Old = FPaths::ProjectSavedDir() / TEXT("Veloverse");
		IFileManager& Files = IFileManager::Get();
		// An empty file in the folder's place is a stub from a failed move in a 0.2.0 test build.
		if (Files.FileExists(*Mine) && Files.FileSize(*Mine) == 0) Files.Delete(*Mine);
		if (!Files.DirectoryExists(*Mine) && Files.DirectoryExists(*Old))
		{
			Files.MakeDirectory(*FPaths::GetPath(Mine), true);
			// Copied, not moved: a move across filesystems leaves an empty file behind. The old folder
			// stays as a backup.
			if (!FPlatformFileManager::Get().GetPlatformFile().CopyDirectoryTree(*Mine, *Old, false))
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't move %s to %s"), *Old, *Mine);
				return Old;
			}
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE profile folder %s"), *Mine);
		return Mine;
	}();
	return Path;
}

bool FRideProfile::Saved() { return IFileManager::Get().FileExists(*ProfileFile()); }

FRideProfile FRideProfile::Load()
{
	FRideProfile Profile;
	const TSharedPtr<FJsonObject> O = ReadJson(ProfileFile());
	const bool bHasDeviceFile = IFileManager::Get().FileExists(*DeviceFile());
	const TSharedPtr<FJsonObject> DevO = bHasDeviceFile ? ReadJson(DeviceFile()) : nullptr;
	if (bHasDeviceFile && !DevO)
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE can't read %s; using default graphics settings"), *DeviceFile());
	}
	if (O)
	{
		double Value = 0.0;
		if (O->TryGetNumberField(TEXT("ftp_w"), Value))
		{
			Profile.Ftp = FMath::Clamp(static_cast<float>(Value), 50.f, 600.f);
		}
		if (O->TryGetNumberField(TEXT("weight_kg"), Value))
		{
			Profile.WeightKg = FMath::Clamp(static_cast<float>(Value), 30.f, 200.f);
		}
		if (O->TryGetNumberField(TEXT("bike_kg"), Value))
		{
			Profile.BikeKg = FMath::Clamp(static_cast<float>(Value), 5.f, 30.f);
		}
		if (O->TryGetNumberField(TEXT("xp"), Value))
		{
			Profile.Xp = FMath::Max(static_cast<int64>(Value), int64{0});
		}
		O->TryGetStringField(TEXT("theme"), Profile.Theme);
		if (O->TryGetNumberField(TEXT("max_bpm"), Value))
		{
			Profile.MaxHeartRate = FMath::Clamp(static_cast<int32>(Value), 120, 230);
		}
		O->TryGetBoolField(TEXT("imperial"), Profile.bImperial);
		O->TryGetBoolField(TEXT("erg"), Profile.bErg);
		O->TryGetBoolField(TEXT("set_up"), Profile.bSetUp);
		O->TryGetBoolField(TEXT("ftp_chosen"), Profile.bFtpChosen);
		if (!Profile.bSetUp)
		{
			Profile.bFtpChosen = Veloverse::RestoreFtpChoice(Profile.WeightKg, Profile.Ftp, Profile.bFtpChosen);
		}
		if (O->TryGetNumberField(TEXT("fov"), Value))
		{
			Profile.Fov = FMath::Clamp(static_cast<float>(Value), 45.f, 100.f);
		}
		const auto Stored = [&O](const char* Key) -> std::optional<std::string>
		{
			FString Value;
			if (O->TryGetStringField(UTF8_TO_TCHAR(Key), Value))
			{
				return std::string(TCHAR_TO_UTF8(*Value));
			}
			return std::nullopt;
		};
		Veloverse::ReadPanelSlots(Stored, Profile.Panel);
		Veloverse::ReadPanelPower(Stored, Profile.bPanelPower3s);
		// A profile from before the welcome (no "set_up") holds the old 100% default, not a choice:
		// it starts again at 50%.
		if (O->TryGetNumberField(TEXT("difficulty"), Value) && O->HasField(TEXT("set_up")))
		{
			Profile.Difficulty = FMath::Clamp(static_cast<float>(Value), 0.f, 100.f);
		}
		if (O->TryGetNumberField(TEXT("weather"), Value))
		{
			Profile.Weather = FMath::Clamp(static_cast<int32>(Value), 0, 3);
		}
		if (O->TryGetNumberField(TEXT("time_of_day"), Value))
		{
			Profile.TimeOfDay = FMath::Clamp(static_cast<int32>(Value), 0, 3);
		}
		if (O->TryGetNumberField(TEXT("look_speed"), Value))
		{
			Profile.LookSpeed = FMath::Clamp(static_cast<float>(Value), 25.f, 400.f);
		}
		if (O->TryGetNumberField(TEXT("head_sway"), Value))
		{
			Profile.HeadSway = FMath::Clamp(static_cast<float>(Value), 0.f, 200.f);
		}
		if (O->TryGetNumberField(TEXT("bike_sway"), Value))
		{
			Profile.BikeSway = FMath::Clamp(static_cast<float>(Value), 0.f, 200.f);
		}
		if (O->TryGetNumberField(TEXT("view"), Value))
		{
			Profile.View = FMath::Clamp(static_cast<int32>(Value), 0, 3);
		}
		O->TryGetBoolField(TEXT("hud"), Profile.bHud);
		O->TryGetBoolField(TEXT("bike_computer"), Profile.bBikeComputer);
		O->TryGetBoolField(TEXT("graphs"), Profile.bGraphs);
		Veloverse::FProfileAudio Audio;
		Veloverse::ReadProfileAudio(
		    [&](const char* Key)
		    {
			    double Read = 0.0;
			    return O->TryGetNumberField(UTF8_TO_TCHAR(Key), Read) ? std::optional<double>(Read)
			                                                           : std::optional<double>();
		    },
		    Audio);
		Profile.MasterVolume = Audio.MasterVolume;
		Profile.BikeVolume = Audio.BikeVolume;
		Profile.AmbienceVolume = Audio.AmbienceVolume;
		Profile.MusicVolume = Audio.MusicVolume;
		if (O->TryGetNumberField(TEXT("pacer_mode"), Value))
		{
			Profile.PacerMode = FMath::Clamp(static_cast<int32>(Value), 0, 2);
		}
		if (O->TryGetNumberField(TEXT("pacer_wkg"), Value))
		{
			Profile.PacerWkg = FMath::Clamp(static_cast<float>(Value), 1.0f, 4.5f);
		}
		O->TryGetBoolField(TEXT("pacer_dynamic"), Profile.bPacerDynamic);
		O->TryGetBoolField(TEXT("race"), Profile.bRace);
		if (O->TryGetNumberField(TEXT("race_laps"), Value))
		{
			Profile.RaceLaps = Veloverse::StepRaceLaps(static_cast<int32>(Value), 0);
		}
		if (O->TryGetNumberField(TEXT("race_wkg"), Value) && Value > 0.0)
		{
			Profile.RaceWkg = Veloverse::RoundRaceWkg(static_cast<float>(Value));
		}
		O->TryGetBoolField(TEXT("pr_ghost"), Profile.bPrGhost);
		O->TryGetStringField(TEXT("active_plan"), Profile.ActivePlanId);
		const auto Enrollment = FTrainingJson{*O}.String("active_plan_enrollment");
		if (!Profile.ActivePlanId.IsEmpty() && Enrollment && Veloverse::IsPlanEnrollmentId(*Enrollment))
		{
			Profile.ActivePlanEnrollment = UTF8_TO_TCHAR(Enrollment->c_str());
		}
		if (O->TryGetNumberField(TEXT("active_plan_done"), Value))
		{
			Profile.ActivePlanDone = FMath::Clamp(static_cast<int32>(Value), 0, 52);
		}
		if (O->TryGetNumberField(TEXT("active_plan_mask"), Value))
		{
			Profile.ActivePlanMask = static_cast<uint64>(FMath::Max(0.0, Value));
		}
		else if (Profile.ActivePlanDone > 0)
		{
			Profile.ActivePlanMask = (uint64{1} << Profile.ActivePlanDone) - 1;
		}
		O->TryGetStringField(TEXT("body"), Profile.Body);
		O->TryGetStringField(TEXT("bike"), Profile.Bike);
		O->TryGetStringField(TEXT("last_map"), Profile.LastMap);
		Profile.Goal = Veloverse::ReadProfileGoal(
		    [&O](const char* Key)
		    {
			    double Read = 0.0;
			    return O->TryGetNumberField(UTF8_TO_TCHAR(Key), Read) ? std::optional<double>(Read)
			                                                           : std::optional<double>();
		    });
		const TSharedPtr<FJsonObject>* Kit = nullptr;
		if (O->TryGetObjectField(TEXT("kit"), Kit) && Kit)
		{
			for (int32 I = 0; I < Veloverse::Kit::Parts; ++I)
			{
				const Veloverse::Kit::FPart& Part = Veloverse::Kit::Part(I);
				Profile.Kit[I] = (*Kit)->TryGetNumberField(Part.Key, Value) && static_cast<int32>(Value) >= 0 && static_cast<int32>(Value) < Veloverse::Kit::SwatchCount(I)
				                     ? static_cast<int32>(Value)
				                     : -1;
			}
		}
	}
	const auto GetNum = [](const TSharedPtr<FJsonObject>& Obj, const char* Key) -> std::optional<double>
	{
		double Read = 0.0;
		return (Obj && Obj->TryGetNumberField(UTF8_TO_TCHAR(Key), Read)) ? std::optional<double>(Read)
		                                                                 : std::optional<double>();
	};
	const auto GetBool = [](const TSharedPtr<FJsonObject>& Obj, const char* Key) -> std::optional<bool>
	{
		bool Read = false;
		return (Obj && Obj->TryGetBoolField(UTF8_TO_TCHAR(Key), Read)) ? std::optional<bool>(Read)
		                                                               : std::optional<bool>();
	};
	Veloverse::FProfileDevice Device;
	const Veloverse::EDeviceSource DeviceSource = Veloverse::ResolveProfileDevice(
	    bHasDeviceFile, [&](const char* Key) { return GetNum(DevO, Key); },
	    [&](const char* Key) { return GetBool(DevO, Key); }, [&](const char* Key) { return GetNum(O, Key); },
	    [&](const char* Key) { return GetBool(O, Key); }, Device);
	Profile.GraphicsQuality = Device.GraphicsQuality;
	Profile.Upscaling = Device.Upscaling;
	Profile.bTuneGraphics = Device.bTuneGraphics;
	Profile.Grass = Device.Grass;
	Profile.HudScale = Device.HudScale;
	Profile.bFps = Device.bFps;
	// Carry machine-specific settings out of a pre-split profile.json once, writing device.json
	// first so nothing is lost if either write fails.
	if (DeviceSource == Veloverse::EDeviceSource::MigratedFromProfile && O)
	{
		if (WriteJson(DeviceFile(), DeviceJson(Device)))
		{
			Veloverse::StripProfileDeviceKeys([&O](const char* Key) { O->RemoveField(UTF8_TO_TCHAR(Key)); });
			if (!WriteJson(ProfileFile(), O.ToSharedRef()))
			{
				UE_LOG(LogTemp, Warning, TEXT("RIDE migrated device.json but couldn't update %s"), *ProfileFile());
			}
			else
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE moved machine settings to %s"), *DeviceFile());
			}
		}
		else
		{
			UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't write %s; keeping settings in %s"), *DeviceFile(),
			       *ProfileFile());
		}
	}
	return Profile;
}

void FRideProfile::EnrollInPlan(const FString& PlanId)
{
	ActivePlanId = PlanId;
	ActivePlanEnrollment = FGuid::NewGuid().ToString(EGuidFormats::Digits).ToLower();
	ActivePlanDone = 0;
	ActivePlanMask = 0;
}

void FRideProfile::LeavePlan()
{
	ActivePlanId.Reset();
	ActivePlanEnrollment.Reset();
	ActivePlanDone = 0;
	ActivePlanMask = 0;
}

void FRideProfile::Save() const
{
	IFileManager::Get().MakeDirectory(*Folder(), true);
	TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
	O->SetNumberField(TEXT("ftp_w"), Ftp);
	O->SetNumberField(TEXT("weight_kg"), WeightKg);
	O->SetNumberField(TEXT("bike_kg"), BikeKg);
	O->SetNumberField(TEXT("xp"), static_cast<double>(Xp));
	O->SetStringField(TEXT("theme"), Theme);
	O->SetNumberField(TEXT("max_bpm"), MaxHeartRate);
	O->SetBoolField(TEXT("imperial"), bImperial);
	O->SetBoolField(TEXT("erg"), bErg);
	O->SetBoolField(TEXT("set_up"), bSetUp);
	O->SetBoolField(TEXT("ftp_chosen"), bFtpChosen);
	O->SetNumberField(TEXT("fov"), Fov);
	O->SetNumberField(TEXT("difficulty"), Difficulty);
	O->SetNumberField(TEXT("weather"), Weather);
	O->SetNumberField(TEXT("time_of_day"), TimeOfDay);
	O->SetNumberField(TEXT("look_speed"), LookSpeed);
	O->SetNumberField(TEXT("head_sway"), HeadSway);
	O->SetNumberField(TEXT("bike_sway"), BikeSway);
	O->SetNumberField(TEXT("view"), View);
	O->SetBoolField(TEXT("hud"), bHud);
	O->SetBoolField(TEXT("bike_computer"), bBikeComputer);
	O->SetBoolField(TEXT("graphs"), bGraphs);
	Veloverse::WriteProfileAudio(
	    {MasterVolume, BikeVolume, AmbienceVolume, MusicVolume},
	    [O](const char* Key, double Value) { O->SetNumberField(UTF8_TO_TCHAR(Key), Value); });
	O->SetNumberField(TEXT("pacer_mode"), PacerMode);
	O->SetNumberField(TEXT("pacer_wkg"), PacerWkg);
	O->SetBoolField(TEXT("pacer_dynamic"), bPacerDynamic);
	O->SetBoolField(TEXT("race"), bRace);
	O->SetNumberField(TEXT("race_laps"), RaceLaps);
	O->SetNumberField(TEXT("race_wkg"), RaceWkg);
	O->SetBoolField(TEXT("pr_ghost"), bPrGhost);
	O->SetStringField(TEXT("active_plan"), ActivePlanId);
	if (!ActivePlanEnrollment.IsEmpty())
	{
		O->SetStringField(TEXT("active_plan_enrollment"), ActivePlanEnrollment);
	}
	O->SetNumberField(TEXT("active_plan_done"), ActivePlanDone);
	O->SetNumberField(TEXT("active_plan_mask"), static_cast<double>(ActivePlanMask));
	O->SetStringField(TEXT("body"), Body);
	O->SetStringField(TEXT("bike"), Bike);
	if (!LastMap.IsEmpty())
	{
		O->SetStringField(TEXT("last_map"), LastMap);
	}
	TSharedRef<FJsonObject> KitO = MakeShared<FJsonObject>();
	for (int32 I = 0; I < Veloverse::Kit::Parts; ++I)
	{
		if (Kit[I] >= 0)
		{
			KitO->SetNumberField(Veloverse::Kit::Part(I).Key, Kit[I]);
		}
	}
	O->SetObjectField(TEXT("kit"), KitO);
	const auto Store = [&O](const char* Key, const char* Value)
	{ O->SetStringField(UTF8_TO_TCHAR(Key), UTF8_TO_TCHAR(Value)); };
	Veloverse::WritePanelSlots(Panel, Store);
	Veloverse::WritePanelPower(bPanelPower3s, Store);
	Veloverse::WriteProfileGoal(Goal,
	                            [O](const char* Key, double Value) { O->SetNumberField(UTF8_TO_TCHAR(Key), Value); });
	WriteJson(ProfileFile(), O);
	const Veloverse::FProfileDevice Device{GraphicsQuality, Upscaling, bTuneGraphics, Grass, HudScale, bFps};
	WriteJson(DeviceFile(), DeviceJson(Device));
}

FLinearColor FRideProfile::Accent() const
{
	unsigned Rgb = Veloverse::Themes()[0].Rgb;
	for (const Veloverse::FTheme& T : Veloverse::Themes())
	{
		if (Theme == UTF8_TO_TCHAR(T.Name) && Veloverse::IsUnlocked(T, Xp))
		{
			Rgb = T.Rgb;
		}
	}
	return FLinearColor(FColor((Rgb >> 16) & 0xFF, (Rgb >> 8) & 0xFF, Rgb & 0xFF));
}

void FRideRecorder::Reset()
{
	Recorded.clear();
	Clock = Watts = Cadence = Heart = Span = 0.0;
}

void FRideRecorder::Tick(float Dt, double Metres, double InWatts, double InCadence, double HeartRate, double Speed,
                         double Elevation, double East, double South)
{
	if (Recorded.empty() && Span == 0.0)
	{
		Started = FDateTime::Now();
	}
	Clock += Dt;
	Span += Dt;
	Watts += InWatts * Dt;
	Cadence += InCadence * Dt;
	Heart += HeartRate * Dt;
	// A sample for each whole second ridden, carrying that second's averages (shared, when one tick
	// covers several).
	if (Clock < static_cast<double>(Recorded.size() + 1))
	{
		return;
	}
	Veloverse::FSample S;
	S.Metres = Metres;
	S.Watts = Watts / Span;
	S.Cadence = Cadence / Span;
	S.HeartRate = Heart / Span;
	S.Speed = Speed;
	S.Elevation = Elevation;
	S.East = East;
	S.South = South;
	while (Clock >= static_cast<double>(Recorded.size() + 1))
	{
		S.Seconds = static_cast<double>(Recorded.size() + 1);
		Recorded.push_back(S);
	}
	Watts = Cadence = Heart = Span = 0.0;
}

FString FRideRecorder::Save(const FString& Route, float StartMetres, const FRideProfile& Profile,
                           const TArray<FRideClimb>& Climbs, int32 Xp, const FString& MapId, double OriginLat,
                           double OriginLon, const FString& FirstRoute, const FString& WorkoutName,
                           const Veloverse::FRideTraining& Training) const
{
	if (Recorded.empty() || Recorded.back().Seconds < MinSeconds)
	{
		return FString();
	}
	IFileManager::Get().MakeDirectory(*RidesFolder(), true);
	TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
	O->SetNumberField(TEXT("version"), 1);
	O->SetStringField(TEXT("started"), Started.ToIso8601());
	const FString StoredMapId = MapId.IsEmpty() ? FString(UTF8_TO_TCHAR(Veloverse::Maps::DefaultMap().Id)) : MapId;
	O->SetStringField(TEXT("map"), StoredMapId);
	O->SetStringField(TEXT("route"), Route);
	// What Strava names the ride after: the route it began on, or the workout it did.
	O->SetStringField(TEXT("first_route"), FirstRoute);
	O->SetStringField(TEXT("workout"), WorkoutName);
	WriteRideTraining(*O, Training);
	O->SetNumberField(TEXT("start_m"), StartMetres);
	O->SetNumberField(TEXT("ftp_w"), Profile.Ftp);
	O->SetNumberField(TEXT("weight_kg"), Profile.WeightKg);
	O->SetNumberField(TEXT("max_bpm"), Profile.MaxHeartRate);
	O->SetNumberField(TEXT("xp"), Xp);
	O->SetObjectField(TEXT("summary"), SummaryJson(Summary(Profile.Ftp)));
	TArray<TSharedPtr<FJsonValue>> Curve, ClimbValues;
	for (const double W : Veloverse::PowerCurve(Recorded))
	{
		Curve.Add(MakeShared<FJsonValueNumber>(FMath::RoundToDouble(W)));
	}
	O->SetArrayField(TEXT("curve_w"), Curve); // over RideReview.h's CurveDurations
	for (const FRideClimb& C : Climbs)
	{
		TSharedRef<FJsonObject> Climb = MakeShared<FJsonObject>();
		Climb->SetStringField(TEXT("name"), C.Name);
		Climb->SetNumberField(TEXT("seconds"), FMath::RoundToDouble(C.Seconds * 10.0) / 10.0);
		Climb->SetNumberField(TEXT("w"), FMath::RoundToDouble(C.Watts));
		Climb->SetNumberField(TEXT("rank"), C.Rank);
		Climb->SetNumberField(TEXT("of"), C.Of);
		Climb->SetBoolField(TEXT("pr"), C.bPr);
		ClimbValues.Add(MakeShared<FJsonValueObject>(Climb));
	}
	O->SetArrayField(TEXT("climbs"), ClimbValues);
	// The samples as columns, one value a second.
	TSharedRef<FJsonObject> Columns = MakeShared<FJsonObject>();
	auto Column = [&](const TCHAR* Name, double Veloverse::FSample::*Field, double Scale)
	{
		TArray<TSharedPtr<FJsonValue>> Values;
		Values.Reserve(Recorded.size());
		for (const Veloverse::FSample& S : Recorded)
		{
			Values.Add(MakeShared<FJsonValueNumber>(FMath::RoundToDouble(S.*Field * Scale) / Scale));
		}
		Columns->SetArrayField(Name, Values);
	};
	Column(TEXT("m"), &Veloverse::FSample::Metres, 10.0);
	Column(TEXT("w"), &Veloverse::FSample::Watts, 1.0);
	Column(TEXT("rpm"), &Veloverse::FSample::Cadence, 1.0);
	Column(TEXT("bpm"), &Veloverse::FSample::HeartRate, 1.0);
	Column(TEXT("ms"), &Veloverse::FSample::Speed, 100.0);
	Column(TEXT("ele_m"), &Veloverse::FSample::Elevation, 10.0);
	Column(TEXT("east_m"), &Veloverse::FSample::East, 10.0);
	Column(TEXT("south_m"), &Veloverse::FSample::South, 10.0);
	O->SetObjectField(TEXT("samples"), Columns);
	const FString Base = RidesFolder() / Started.ToString(TEXT("%Y%m%d-%H%M%S"));
	if (!WriteJson(Base + TEXT(".json"), O))
	{
		return FString();
	}
	// FIT wants UTC: Started is local time, so take the offset from now.
	const FTimespan ToUtc = FDateTime::UtcNow() - FDateTime::Now();
	const std::vector<uint8_t> Fit = Veloverse::Fit::Activity(
	    Recorded, Summary(Profile.Ftp), (Started + ToUtc).ToUnixTimestamp(), Profile.Ftp, true, OriginLat, OriginLon);
	FFileHelper::SaveArrayToFile(TArrayView<const uint8>(Fit.data(), static_cast<int32>(Fit.size())),
	                             *(Base + TEXT(".fit")));
	return Base + TEXT(".json");
}

TArray<FRideEntry> FRideRecorder::History()
{
	TArray<FString> Files;
	IFileManager::Get().FindFiles(Files, *(RidesFolder() / TEXT("*.json")), true, false);
	Files.Sort([](const FString& A, const FString& B) { return A > B; }); // named by time: newest first
	TArray<FRideEntry> Out;
	for (const FString& Name : Files)
	{
		const TSharedPtr<FJsonObject> O = ReadJson(RidesFolder() / Name);
		const TSharedPtr<FJsonObject>* Summary = nullptr;
		if (!O || !O->TryGetObjectField(TEXT("summary"), Summary))
		{
			continue;
		}
		FRideEntry Entry;
		Entry.File = RidesFolder() / Name;
		FDateTime::ParseIso8601(*O->GetStringField(TEXT("started")), Entry.Started);
		FString StoredMapId;
		O->TryGetStringField(TEXT("map"), StoredMapId);
		const std::string ResolvedMap = Veloverse::Maps::ResolveRideMapId(TCHAR_TO_UTF8(*StoredMapId));
		Entry.MapId = UTF8_TO_TCHAR(ResolvedMap.c_str());
		Entry.Route = O->GetStringField(TEXT("route"));
		Entry.Ftp = O->GetNumberField(TEXT("ftp_w"));
		Entry.Summary = SummaryOf(**Summary);
		double Number = 0.0;
		if (O->TryGetNumberField(TEXT("max_bpm"), Number))
		{
			Entry.MaxHeartRate = static_cast<int32>(Number);
		}
		if (O->TryGetNumberField(TEXT("xp"), Number))
		{
			Entry.Xp = static_cast<int32>(Number);
		}
		const TArray<TSharedPtr<FJsonValue>>* Values = nullptr;
		if (O->TryGetArrayField(TEXT("curve_w"), Values))
		{
			for (int32 I = 0; I < FMath::Min(Values->Num(), static_cast<int32>(Entry.Curve.size())); ++I)
			{
				Entry.Curve[I] = (*Values)[I]->AsNumber();
			}
		}
		else
		{
			// Before the curve was kept: the summary's bests sit at some of its durations.
			for (std::size_t B = 0; B < Veloverse::BestDurations.size(); ++B)
			{
				for (std::size_t I = 0; I < Entry.Curve.size(); ++I)
				{
					if (Veloverse::CurveDurations[I] == Veloverse::BestDurations[B])
					{
						Entry.Curve[I] = Entry.Summary.Best[B];
					}
				}
			}
		}
		if (O->TryGetArrayField(TEXT("climbs"), Values))
		{
			for (const TSharedPtr<FJsonValue>& V : *Values)
			{
				const TSharedPtr<FJsonObject>* C = nullptr;
				if (V->TryGetObject(C))
				{
					FRideClimb Climb;
					Climb.Name = (*C)->GetStringField(TEXT("name"));
					Climb.Seconds = (*C)->GetNumberField(TEXT("seconds"));
					Climb.Watts = (*C)->GetNumberField(TEXT("w"));
					Climb.Rank = static_cast<int32>((*C)->GetNumberField(TEXT("rank")));
					Climb.Of = static_cast<int32>((*C)->GetNumberField(TEXT("of")));
					Climb.bPr = (*C)->GetBoolField(TEXT("pr"));
					Entry.Climbs.Add(MoveTemp(Climb));
				}
			}
		}
		Entry.Training = Veloverse::ReadRideTraining(FTrainingJson{*O});
		Out.Add(MoveTemp(Entry));
	}
	return Out;
}

std::vector<Veloverse::FSample> FRideRecorder::LoadSamples(const FString& File)
{
	std::vector<Veloverse::FSample> Out;
	const TSharedPtr<FJsonObject> O = ReadJson(File);
	const TSharedPtr<FJsonObject>* Columns = nullptr;
	if (!O || !O->TryGetObjectField(TEXT("samples"), Columns))
	{
		return Out;
	}
	const TArray<TSharedPtr<FJsonValue>>* Metres = nullptr;
	if (!(*Columns)->TryGetArrayField(TEXT("m"), Metres))
	{
		return Out;
	}
	Out.resize(Metres->Num());
	for (int32 I = 0; I < Metres->Num(); ++I)
	{
		Out[I].Seconds = I + 1.0;
	}
	auto Column = [&](const TCHAR* Name, double Veloverse::FSample::*Field)
	{
		const TArray<TSharedPtr<FJsonValue>>* Values = nullptr;
		if ((*Columns)->TryGetArrayField(Name, Values))
		{
			for (int32 I = 0; I < FMath::Min(Values->Num(), static_cast<int32>(Out.size())); ++I)
			{
				Out[I].*Field = (*Values)[I]->AsNumber();
			}
		}
	};
	Column(TEXT("m"), &Veloverse::FSample::Metres);
	Column(TEXT("w"), &Veloverse::FSample::Watts);
	Column(TEXT("rpm"), &Veloverse::FSample::Cadence);
	Column(TEXT("bpm"), &Veloverse::FSample::HeartRate);
	Column(TEXT("ms"), &Veloverse::FSample::Speed);
	Column(TEXT("ele_m"), &Veloverse::FSample::Elevation);
	Column(TEXT("east_m"), &Veloverse::FSample::East);
	Column(TEXT("south_m"), &Veloverse::FSample::South);
	return Out;
}

FString FRideRecorder::ImportFolder() { return FRideProfile::Folder() / TEXT("Import"); }

int32 FRideRecorder::ImportRides(const FRideProfile& Profile, int32& OutSkipped)
{
	OutSkipped = 0;
	IFileManager& Files = IFileManager::Get();
	const FString ImpDir = ImportFolder();
	Files.MakeDirectory(*ImpDir, true);
	Files.MakeDirectory(*RidesFolder(), true);

	// Scan ~/.config/Veloverse/Import AND ~/Documents/Zwift/Activities (if present).
	TArray<TPair<FString, FString>> Sources;
	Sources.Add({ImpDir, TEXT("Imported")});
	const FString ZwiftDir = FPaths::Combine(FPlatformProcess::UserHomeDir(), TEXT("Documents"), TEXT("Zwift"), TEXT("Activities"));
	if (Files.DirectoryExists(*ZwiftDir))
	{
		Sources.Add({ZwiftDir, TEXT("Zwift")});
	}

	const FTimespan FromUtc = FDateTime::Now() - FDateTime::UtcNow();
	int32 Imported = 0;

	for (const TPair<FString, FString>& Src : Sources)
	{
		// Case-insensitive scan so .FIT / .GPX from GPS head units are found on Linux too.
		TArray<FString> AllFiles;
		Files.FindFiles(AllFiles, *(Src.Key / TEXT("*")), true, false);
		for (const FString& FileName : AllFiles)
		{
			const FString Ext = FPaths::GetExtension(FileName).ToLower();
			if (Ext != TEXT("fit") && Ext != TEXT("gpx"))
			{
				continue;
			}
			// Skip Zwift's live in-progress activity temp files.
			if (FileName.StartsWith(TEXT("inProgressActivity"), ESearchCase::IgnoreCase))
			{
				continue;
			}
			const FString FullPath = Src.Key / FileName;
			Veloverse::FImportedRide Ride;
			bool bParsed = false;
			TArray<uint8> RawFit;
			if (Ext == TEXT("fit"))
			{
				if (FFileHelper::LoadFileToArray(RawFit, *FullPath) && RawFit.Num() > 14)
				{
					bParsed = Veloverse::ParseFitRide(RawFit.GetData(), static_cast<size_t>(RawFit.Num()), Ride);
				}
			}
			else if (Ext == TEXT("gpx"))
			{
				FString XmlText;
				if (FFileHelper::LoadFileToString(XmlText, *FullPath))
				{
					const FTCHARToUTF8 Utf8(*XmlText);
					bParsed = Veloverse::ParseGpxRide(std::string(Utf8.Get(), Utf8.Length()), Ride);
				}
			}
			if (!bParsed || Ride.Samples.size() < 30 || Ride.StartUnix <= 0)
			{
				++OutSkipped;
				continue;
			}

			const FDateTime LocalStart = FDateTime::FromUnixTimestamp(Ride.StartUnix) + FromUtc;
			const FString Base = RidesFolder() / LocalStart.ToString(TEXT("%Y%m%d-%H%M%S"));
			const FString JsonPath = Base + TEXT(".json");
			if (Files.FileExists(*JsonPath))
			{
				++OutSkipped;
				continue;
			}

			FString Title = !Ride.Name.empty() ? FString(UTF8_TO_TCHAR(Ride.Name.c_str()))
			                                   : FString::Printf(TEXT("%s · %s"), *Src.Value, *FPaths::GetBaseFilename(FileName));
			const Veloverse::FSummary Sum = Veloverse::Summarize(Ride.Samples, Profile.Ftp);

			TSharedRef<FJsonObject> O = MakeShared<FJsonObject>();
			O->SetNumberField(TEXT("version"), 1);
			O->SetStringField(TEXT("started"), LocalStart.ToIso8601());
			O->SetStringField(TEXT("route"), Title);
			O->SetNumberField(TEXT("start_m"), 0.0);
			O->SetNumberField(TEXT("ftp_w"), Profile.Ftp);
			O->SetNumberField(TEXT("weight_kg"), Profile.WeightKg);
			O->SetNumberField(TEXT("max_bpm"), Profile.MaxHeartRate);
			O->SetNumberField(TEXT("xp"), 0);
			O->SetObjectField(TEXT("summary"), SummaryJson(Sum));
			TArray<TSharedPtr<FJsonValue>> CurveVals;
			for (const double W : Veloverse::PowerCurve(Ride.Samples))
			{
				CurveVals.Add(MakeShared<FJsonValueNumber>(FMath::RoundToDouble(W)));
			}
			O->SetArrayField(TEXT("curve_w"), CurveVals);
			O->SetArrayField(TEXT("climbs"), TArray<TSharedPtr<FJsonValue>>());
			TSharedRef<FJsonObject> Columns = MakeShared<FJsonObject>();
			auto PutCol = [&](const TCHAR* ColName, double Veloverse::FSample::*Field, double Scale)
			{
				TArray<TSharedPtr<FJsonValue>> Vals;
				Vals.Reserve(Ride.Samples.size());
				for (const Veloverse::FSample& S : Ride.Samples)
				{
					Vals.Add(MakeShared<FJsonValueNumber>(FMath::RoundToDouble(S.*Field * Scale) / Scale));
				}
				Columns->SetArrayField(ColName, Vals);
			};
			PutCol(TEXT("m"), &Veloverse::FSample::Metres, 10.0);
			PutCol(TEXT("w"), &Veloverse::FSample::Watts, 1.0);
			PutCol(TEXT("rpm"), &Veloverse::FSample::Cadence, 1.0);
			PutCol(TEXT("bpm"), &Veloverse::FSample::HeartRate, 1.0);
			PutCol(TEXT("ms"), &Veloverse::FSample::Speed, 100.0);
			PutCol(TEXT("ele_m"), &Veloverse::FSample::Elevation, 10.0);
			PutCol(TEXT("east_m"), &Veloverse::FSample::East, 10.0);
			PutCol(TEXT("south_m"), &Veloverse::FSample::South, 10.0);
			O->SetObjectField(TEXT("samples"), Columns);

			if (WriteJson(JsonPath, O))
			{
				// Keep a .fit file alongside so imported rides can also be re-uploaded to Strava.
				if (Ext == TEXT("fit") && RawFit.Num() > 0)
				{
					FFileHelper::SaveArrayToFile(RawFit, *(Base + TEXT(".fit")));
				}
				else
				{
					const std::vector<uint8_t> Fit = Veloverse::Fit::Activity(Ride.Samples, Sum, Ride.StartUnix, Profile.Ftp);
					FFileHelper::SaveArrayToFile(TArrayView<const uint8>(Fit.data(), static_cast<int32>(Fit.size())),
					                             *(Base + TEXT(".fit")));
				}
				++Imported;
			}
		}
	}
	return Imported;
}

FString FRideRecorder::ExportGpx(const FString& RideJsonFile, const FString& RouteTitle, const FDateTime& Started,
                                 double OriginLat, double OriginLon)
{
	const std::vector<Veloverse::FSample> Samples = LoadSamples(RideJsonFile);
	if (Samples.empty())
	{
		return FString();
	}
	const FTimespan ToUtc = FDateTime::UtcNow() - FDateTime::Now();
	const FDateTime ValidStart = Started.GetTicks() > 0 ? Started : FDateTime::Now();
	const int64 StartUnix = (ValidStart + ToUtc).ToUnixTimestamp();
	const std::string Xml = Veloverse::WriteGpxRide(TCHAR_TO_UTF8(*RouteTitle), StartUnix, Samples, OriginLat, OriginLon);
	const FString GpxPath = FPaths::ChangeExtension(RideJsonFile, TEXT("gpx"));
	if (!FFileHelper::SaveStringToFile(UTF8_TO_TCHAR(Xml.c_str()), *GpxPath, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM))
	{
		return FString();
	}
	return GpxPath;
}

bool FRideRecorder::DeleteRide(const FString& EntryFile, FString& OutError)
{
	auto ToPath = [](const FString& Text)
	{
		const FTCHARToUTF8 Utf8(*Text);
		return std::filesystem::path(
		    std::u8string_view(reinterpret_cast<const char8_t*>(Utf8.Get()), static_cast<std::size_t>(Utf8.Length())));
	};
	const Veloverse::FDeleteRideResult Result = Veloverse::DeleteRideFiles(ToPath(RidesFolder()), ToPath(EntryFile));
	if (!Result.bOk)
	{
		OutError = UTF8_TO_TCHAR(Result.Error.c_str());
		UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't delete %s: %s"), *EntryFile, *OutError);
		return false;
	}
	UE_LOG(LogTemp, Display, TEXT("RIDE deleted %d file(s) for %s"), static_cast<int32>(Result.Deleted.size()),
	       *EntryFile);
	return true;
}
