using UnrealBuildTool;

public class VeloverseEditorTarget : TargetRules
{
	public VeloverseEditorTarget(TargetInfo Target) : base(Target)
	{
		Type = TargetType.Editor;
		DefaultBuildSettings = BuildSettingsVersion.Latest;
		IncludeOrderVersion = EngineIncludeOrderVersion.Latest;
		ExtraModuleNames.AddRange(new[] { "Veloverse", "VeloverseEditor" });
	}
}
