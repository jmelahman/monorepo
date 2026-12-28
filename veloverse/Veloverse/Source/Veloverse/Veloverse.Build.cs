using UnrealBuildTool;

public class Veloverse : ModuleRules
{
	public Veloverse(ReadOnlyTargetRules Target) : base(Target)
	{
		PCHUsage = PCHUsageMode.UseExplicitOrSharedPCHs;
		// Each file keeps its drawing helpers in an anonymous namespace, and some share names.
		bUseUnity = false;
		PublicDependencyModuleNames.AddRange(new[] { "Core", "CoreUObject", "Engine", "InputCore", "UMG", "Slate", "SlateCore", "RHI", "RenderCore", "ImageCore", "Json", "HTTP", "MoviePlayer", "ProceduralMeshComponent", "Landscape", "ApplicationCore" });
		PrivateDependencyModuleNames.AddRange(new[] { "VeloverseVRBoot", "HeadMountedDisplay" });
		AddEngineThirdPartyPrivateStaticDependencies(Target, "OpenSSL");
		if (Target.Platform == UnrealTargetPlatform.Linux || Target.Platform == UnrealTargetPlatform.Win64 || Target.Platform == UnrealTargetPlatform.Mac)
		{
			PrivateDependencyModuleNames.Add("SteamShared");
			AddEngineThirdPartyPrivateStaticDependencies(Target, "Steamworks");
		}
		if (Target.Platform == UnrealTargetPlatform.Win64)
		{
			PublicSystemLibraries.Add("ws2_32.lib"); // StravaLocal.h's listener and PhoneLink.cpp's bridge
			PublicSystemLibraries.Add("iphlpapi.lib"); // PhoneLink.cpp's own address
			PublicSystemLibraries.Add("runtimeobject.lib"); // WinBleLink.cpp's WinRT
			bEnableExceptions = true; // which is how C++/WinRT reports a failure
		}
	}
}
