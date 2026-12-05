using UnrealBuildTool;

public class VeloverseTarget : TargetRules
{
	public VeloverseTarget(TargetInfo Target) : base(Target)
	{
		Type = TargetType.Game;
		DefaultBuildSettings = BuildSettingsVersion.Latest;
		IncludeOrderVersion = EngineIncludeOrderVersion.Latest;
		ExtraModuleNames.Add("Veloverse");
	}
}
