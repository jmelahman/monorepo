using UnrealBuildTool;

// No Engine or XR imports: this runs before plugin discovery and RHI startup.
public class VeloverseVRBoot : ModuleRules
{
	public VeloverseVRBoot(ReadOnlyTargetRules Target) : base(Target)
	{
		PCHUsage = PCHUsageMode.UseExplicitOrSharedPCHs;
		PrivateDependencyModuleNames.Add("Core");
	}
}
