using UnrealBuildTool;

public class VeloverseEditorTarget : TargetRules
{
	public VeloverseEditorTarget(TargetInfo Target) : base(Target)
	{
		Type = TargetType.Editor;
		DefaultBuildSettings = BuildSettingsVersion.Latest;
		IncludeOrderVersion = EngineIncludeOrderVersion.Latest;
		if (Target.Platform == UnrealTargetPlatform.Win64)
		{
			WindowsPlatform.bUseCPPWinRT = true; // the SDK's winrt headers, for WinBleLink.cpp
		}
		ExtraModuleNames.AddRange(new[] { "Veloverse", "VeloverseEditor" });
	}
}
