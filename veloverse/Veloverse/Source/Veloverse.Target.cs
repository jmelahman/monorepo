using UnrealBuildTool;

public class VeloverseTarget : TargetRules
{
	public VeloverseTarget(TargetInfo Target) : base(Target)
	{
		Type = TargetType.Game;
		DefaultBuildSettings = BuildSettingsVersion.Latest;
		IncludeOrderVersion = EngineIncludeOrderVersion.Latest;
		if (Target.Platform == UnrealTargetPlatform.Win64)
		{
			WindowsPlatform.bUseCPPWinRT = true; // the SDK's winrt headers, for WinBleLink.cpp
		}
		ExtraModuleNames.Add("Veloverse");
	}
}
