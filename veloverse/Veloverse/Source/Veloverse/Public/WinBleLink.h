// The radio link for FBleTrainer on Windows: Bluetooth LE through Windows' own API (WinRT's
// Windows.Devices.Bluetooth), in place of BlueZLink. With no adapter, or Bluetooth switched off, the
// link says so (Problem) and keeps checking, so plugging one in or switching it on is enough.
//
// A worker thread does the talking, as BlueZLink's does: it listens for advertisements, connects the
// trainer and the strap BleScan.h chooses, subscribes to their measurements and the control point,
// and writes control point commands with a response. The game thread only swaps queues. The devices
// picked by name are remembered in the profile folder's bluetooth.json.
#pragma once

#include "CoreMinimal.h"
#include "BleTrainer.h"

#if PLATFORM_WINDOWS
class FWinBleLink : public IBleLink
{
public:
	FWinBleLink();
	virtual ~FWinBleLink() override;

	virtual FString Name() const override;
	virtual FString Problem() const override;
	virtual void Poll(Veloverse::Ble::FSession& Session, double Now) override;
	virtual void Write(const Veloverse::Ble::Bytes& ControlPoint) override;
	virtual bool HasTrainer() const override;
	virtual TArray<FString> Devices() const override;
	virtual FString Picked() const override;
	virtual void Pick(const FString& Device) override;
	virtual TArray<FSensor> Sensors() const override;
	virtual void PickStrap(const FString& Device) override;

	struct FImpl; // the WinRT side, in WinBleLink.cpp

private:
	void Remember(FString& Saved, const FString& Device);
	FString SavedTrainer, SavedStrap; // as in bluetooth.json
	TUniquePtr<FImpl> Impl;
};
#endif
