#include "RideVRSettings.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "Misc/FileHelper.h"
#include "RideRecord.h"
#include "Serialization/JsonSerializer.h"

namespace Veloverse::VR
{
namespace
{
FString SettingsPath()
{
	return FRideProfile::Folder() / TEXT("vr_settings.json");
}
}

FSettings LoadSettings()
{
	FSettings Result;
	const FString Path = SettingsPath();
	if (!IFileManager::Get().FileExists(*Path))
	{
		return Result;
	}
	FString Text;
	TSharedPtr<FJsonObject> Object;
	if (!FFileHelper::LoadFileToString(Text, *Path) ||
	    !FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Object) || !Object.IsValid())
	{
		UE_LOG(LogTemp, Warning, TEXT("RideVR: cannot read %s; using defaults"), *Path);
		return Result;
	}
	const auto Number = [&Object](const TCHAR* Key, double Min, double Max, double Default)
	{
		const TSharedPtr<FJsonValue> Field = Object->TryGetField(Key);
		return Field && Field->Type == EJson::Number ? Bounded(Field->AsNumber(), Min, Max, Default) : Default;
	};
	Result.RenderScale = FMath::RoundToInt(Number(TEXT("renderScale"), MinRenderScale, MaxRenderScale, Result.RenderScale));
	Result.ForwardCm = Number(TEXT("forwardCm"), -MaxEyeOffset, MaxEyeOffset, Result.ForwardCm);
	Result.UpCm = Number(TEXT("upCm"), -MaxEyeOffset, MaxEyeOffset, Result.UpCm);
	Result.BikeDamping = Number(TEXT("bikeDampingSeconds"), MinBikeDamping, MaxBikeDamping, Result.BikeDamping);
	Result.Vignette = Number(TEXT("vignette"), 0, 1, Result.Vignette);
	const auto Boolean = [&Object](const TCHAR* Key, bool Default)
	{
		const TSharedPtr<FJsonValue> Field = Object->TryGetField(Key);
		return Field && Field->Type == EJson::Boolean ? Field->AsBool() : Default;
	};
	Result.bHorizonLock = Boolean(TEXT("horizonLock"), Result.bHorizonLock);
	Result.bShowHud = Boolean(TEXT("showHud"), Result.bShowHud);
	UE_LOG(LogTemp, Display, TEXT("RideVR: loaded %s"), *Path);
	return Result;
}

bool SaveSettings(const FSettings& Settings)
{
	const TSharedRef<FJsonObject> Object = MakeShared<FJsonObject>();
	Object->SetNumberField(TEXT("renderScale"), Settings.RenderScale);
	Object->SetNumberField(TEXT("forwardCm"), Settings.ForwardCm);
	Object->SetNumberField(TEXT("upCm"), Settings.UpCm);
	Object->SetNumberField(TEXT("bikeDampingSeconds"), Settings.BikeDamping);
	Object->SetNumberField(TEXT("vignette"), Settings.Vignette);
	Object->SetBoolField(TEXT("horizonLock"), Settings.bHorizonLock);
	Object->SetBoolField(TEXT("showHud"), Settings.bShowHud);
	FString Text;
	const FString Path = SettingsPath();
	const FString Temp = Path + TEXT(".tmp");
	IFileManager& Files = IFileManager::Get();
	if (FJsonSerializer::Serialize(Object, TJsonWriterFactory<>::Create(&Text)) &&
	    Files.MakeDirectory(*FRideProfile::Folder(), true) &&
	    FFileHelper::SaveStringToFile(Text, *Temp, FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM) &&
	    Files.Move(*Path, *Temp, true))
	{
		UE_LOG(LogTemp, Display, TEXT("RideVR: saved %s"), *Path);
		return true;
	}
	Files.Delete(*Temp, false, true);
	UE_LOG(LogTemp, Warning, TEXT("RideVR: cannot save %s"), *Path);
	return false;
}
}
