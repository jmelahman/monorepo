#include "RideVR.h"

#include "CoreGlobals.h"
#include "HAL/IConsoleManager.h"
#include "Misc/CommandLine.h"
#include "Misc/ConfigUtilities.h"
#include "Misc/Parse.h"
#include "Modules/ModuleManager.h"

class FVeloverseVRBoot final : public IModuleInterface
{
	void StartupModule() override
	{
		const TCHAR* Line = FCommandLine::Get();
		const bool bGame = !GIsEditor && !IsRunningCommandlet() && !IsRunningDedicatedServer();
		if (!Veloverse::VR::Requested(FParse::Param(Line, TEXT("RideVR")),
		                              FParse::Param(Line, TEXT("nohmd")), bGame))
		{
			// Keep the plugin in the build receipt and staged, but skip it in a flat launch.
			// -nohmd alone is not a plugin gate: Vulkan can still query a registered HMD module.
			FCommandLine::Append(TEXT(" -DisablePlugins=OpenXR"));
			return;
		}

		// UE consults -vr during HMD preinit, before it chooses Vulkan extensions/adapter.
		FCommandLine::Append(TEXT(" -vr -RideNoMenu"));
		const auto Set = [](const TCHAR* Name, const TCHAR* Value)
		{
			UE::ConfigUtilities::OnSetCVarFromIniEntry(TEXT("-RideVR"), Name, Value,
			                                             ECVF_SetByCommandline);
		};
		Set(TEXT("r.DynamicGlobalIlluminationMethod"), TEXT("0"));
		Set(TEXT("r.ReflectionMethod"), TEXT("0"));
		Set(TEXT("r.Shadow.Virtual.Enable"), TEXT("0"));
		Set(TEXT("r.AntiAliasingMethod"), TEXT("2")); // TAA, not TSR
		Set(TEXT("r.DynamicRes.OperationMode"), TEXT("0"));
		Set(TEXT("r.DepthOfFieldQuality"), TEXT("0"));
		Set(TEXT("r.VSync"), TEXT("0"));
		Set(TEXT("t.MaxFPS"), TEXT("0"));
		Set(TEXT("r.ScreenPercentage"), TEXT("100")); // no second scale on top of the runtime's eye size
	}
};

IMPLEMENT_MODULE(FVeloverseVRBoot, VeloverseVRBoot)
