#include "VeloverseAssetManager.h"

#if WITH_EDITOR
bool UVeloverseAssetManager::GetPackageChunkIds(FName PackageName,
	const ITargetPlatform* TargetPlatform, TArrayView<const int32> ExistingChunkList,
	TArray<int32>& OutChunkList, TArray<int32>* OutOverrideChunkList) const
{
	// Ahead of the engine's rules: a rider asset the world also uses still ships in chunk 2 only.
	if (PackageName.ToString().StartsWith(TEXT("/Game/Rider/")))
	{
		OutChunkList.AddUnique(2);
		if (OutOverrideChunkList)
		{
			OutOverrideChunkList->AddUnique(2);
		}
		return true;
	}
	return Super::GetPackageChunkIds(
		PackageName, TargetPlatform, ExistingChunkList, OutChunkList, OutOverrideChunkList);
}
#endif
