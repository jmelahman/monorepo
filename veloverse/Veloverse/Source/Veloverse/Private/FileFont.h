// A Slate font from a .ttf/.otf file, in the composite-font form UE 5.6 asks for (the path
// constructor is deprecated). Each file's font is made once and kept, so Slate's font cache, keyed on
// the composite font, isn't refilled every frame.

#pragma once

#include "CoreMinimal.h"
#include "Fonts/CompositeFont.h"
#include "Fonts/SlateFontInfo.h"

inline FSlateFontInfo FileFont(const FString& File, float Size)
{
	// A plain FCompositeFont (not the standalone kind, an FGCObject that mustn't outlive the GC at exit):
	// a file font refers to no UObject.
	static TMap<FString, TSharedPtr<const FCompositeFont>> Fonts;
	TSharedPtr<const FCompositeFont>& Font = Fonts.FindOrAdd(File);
	if (!Font.IsValid())
	{
		Font = MakeShared<const FCompositeFont>(NAME_None, File, EFontHinting::Default, EFontLoadingPolicy::LazyLoad);
	}
	return FSlateFontInfo(Font, Size);
}
