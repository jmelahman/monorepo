#include "RideVR.h"

#include "CoreGlobals.h"
#include "HAL/IConsoleManager.h"
#include "Misc/CommandLine.h"
#include "Misc/ConfigUtilities.h"
#include "Misc/Parse.h"
#include "Modules/ModuleManager.h"

DEFINE_LOG_CATEGORY_STATIC(LogRideVRBoot, Log, All);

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
		FString ScaleArg;
		FParse::Value(Line, TEXT("-RideVRScale="), ScaleArg, false);
		const int32 Scale = Veloverse::VR::ParseRenderScale(TCHAR_TO_UTF8(*ScaleArg));
		const bool bEmulateLayers = FParse::Param(Line, TEXT("RideVRLayerEmulation"));
		const bool bAllowDepthLayer = FParse::Param(Line, TEXT("RideVRAllowDepthLayer"));
		const bool bAcquireOnAnyThread = FParse::Param(Line, TEXT("RideVRAcquireAnyThread"));
		// Until an in-headset start flow is tested, go straight to the seated ride.
		// Distinguish our bypass from a caller explicitly requesting an automated ride.
		const bool bNoMenu = FParse::Param(Line, TEXT("RideNoMenu"));
		FCommandLine::Append(bNoMenu ? TEXT(" -vr") : TEXT(" -vr -RideNoMenu -RideVRBootNoMenu"));
		const auto Set = [](const TCHAR* Name, const TCHAR* Value)
		{
			UE::ConfigUtilities::OnSetCVarFromIniEntry(TEXT("-RideVR"), Name, Value,
			                                             ECVF_SetByCommandline);
		};
		Set(TEXT("r.DynamicGlobalIlluminationMethod"), TEXT("0"));
		Set(TEXT("r.ReflectionMethod"), TEXT("0"));
		Set(TEXT("r.SSR.Quality"), TEXT("0"));
		Set(TEXT("r.Shadow.Virtual.Enable"), TEXT("0"));
		Set(TEXT("r.Shadow.CSM.MaxCascades"), TEXT("1"));
		Set(TEXT("r.Shadow.MaxCSMResolution"), TEXT("512"));
		Set(TEXT("grass.DensityScale"), TEXT("0.18"));
		Set(TEXT("r.AntiAliasingMethod"), TEXT("2")); // TAA upsampling, not TSR
		Set(TEXT("r.TemporalAA.Upsampling"), TEXT("1"));
		Set(TEXT("r.TemporalAA.Quality"), TEXT("1"));
		Set(TEXT("r.DynamicRes.OperationMode"), TEXT("0"));
		Set(TEXT("r.DepthOfFieldQuality"), TEXT("0"));
		Set(TEXT("r.MotionBlurQuality"), TEXT("0"));
		Set(TEXT("r.AmbientOcclusionLevels"), TEXT("0"));
		Set(TEXT("r.DistanceFieldAO"), TEXT("0"));
		Set(TEXT("r.VolumetricFog"), TEXT("0"));
		Set(TEXT("r.VolumetricCloud"), TEXT("0"));
		Set(TEXT("r.VSync"), TEXT("0"));
		Set(TEXT("t.MaxFPS"), TEXT("0"));
		// Scale the scene, not the OpenXR swapchain. RideVR.cpp keeps HMD pixel density at 1.
		Set(TEXT("r.ScreenPercentage"), *FString::FromInt(Scale));
		// Disable optional XR depth submission, not the scene's depth buffer. The flag
		// restores UE's default so runtimes offering depth composition can be A/B tested.
		if (!bAllowDepthLayer)
		{
			Set(TEXT("xr.OpenXRAllowDepthLayer"), TEXT("0"));
		}
		if (bAcquireOnAnyThread)
		{
			// Diagnostic only: UE defaults to mode 2 (acquire on the RHI thread).
			Set(TEXT("xr.OpenXRAcquireMode"), TEXT("1"));
		}
		if (bEmulateLayers)
		{
			// Diagnostic: bypass native overlay swapchains, not the main projection swapchain.
			// OpenXR caches this at BeginPlay, so setting it from the in-game console is too late.
			Set(TEXT("xr.OpenXRForceStereoLayerEmulation"), TEXT("1"));
		}
		UE_LOG(LogRideVRBoot, Display, TEXT("RideVR: scene render scale %d%%; force layer emulation %s"),
		       Scale, bEmulateLayers ? TEXT("on") : TEXT("off"));
		UE_LOG(LogRideVRBoot, Display, TEXT("RideVR: OpenXR depth submission %s; acquire mode %s"),
		       bAllowDepthLayer ? TEXT("engine default") : TEXT("disabled"),
		       bAcquireOnAnyThread ? TEXT("1 (any thread)") : TEXT("engine default"));
	}
};

IMPLEMENT_MODULE(FVeloverseVRBoot, VeloverseVRBoot)
