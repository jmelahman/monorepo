#pragma once

#include "Engine/AssetManager.h"
#include "VeloverseAssetManager.generated.h"

/**
 * Puts /Game/Rider in its own chunk. A config rule can't: a primary asset is named by its short
 * name, and the bikes and riders repeat names, so all but the first of each would be left out.
 */
UCLASS()
class UVeloverseAssetManager : public UAssetManager
{
	GENERATED_BODY()

#if WITH_EDITOR
public:
	virtual bool GetPackageChunkIds(FName PackageName, const ITargetPlatform* TargetPlatform,
		TArrayView<const int32> ExistingChunkList, TArray<int32>& OutChunkList,
		TArray<int32>* OutOverrideChunkList = nullptr) const override;
#endif
};
