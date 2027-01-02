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
	// Inner Sound's soft-loaded tracks stay in chunk 11 rather than leaking into chunk 0.
	if (PackageName.ToString().StartsWith(TEXT("/Game/World_v2/")))
	{
		OutChunkList.AddUnique(11);
		if (OutOverrideChunkList)
		{
			OutOverrideChunkList->AddUnique(11);
		}
		return true;
	}
	return Super::GetPackageChunkIds(
		PackageName, TargetPlatform, ExistingChunkList, OutChunkList, OutOverrideChunkList);
}
#endif
