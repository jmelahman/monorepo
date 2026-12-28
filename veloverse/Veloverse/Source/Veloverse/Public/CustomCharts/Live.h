#pragma once

#include <atomic>
#include <memory>
#include <optional>
#include <string_view>

namespace Veloverse::Charts::Live
{
// The UI owns the gate; only the cancellation flag crosses to the worker.
// A canceled token stays canceled even if the rider returns to the same settings.
class FWorkGate
{
	std::shared_ptr<std::atomic_bool> Token;
	bool Action = false;

public:
	~FWorkGate() { Invalidate(); }
	auto Start(bool InAction)
	{
		Invalidate();
		Action = InAction;
		Token = std::make_shared<std::atomic_bool>(false);
		return Token;
	}
	void Invalidate()
	{
		if (Token && !Action) Token->store(true);
	}
	bool Accept() const { return Token && !Token->load(); }
};

enum class EOriginal { Current, Changed, Missing };

inline EOriginal CompareOriginal(std::string_view Base, std::optional<std::string_view> OnDisk)
{
	if (!OnDisk) return EOriginal::Missing;
	return Base == *OnDisk ? EOriginal::Current : EOriginal::Changed;
}

enum class EPreview { Loading, NoRides, NoMatches, Plot };

inline EPreview PreviewState(bool HasResult, bool NoRides, bool HasPlot)
{
	if (HasResult && HasPlot) return EPreview::Plot; // e.g. planned sessions without recorded rides
	if (NoRides) return EPreview::NoRides;
	return HasResult ? EPreview::NoMatches : EPreview::Loading;
}
}
