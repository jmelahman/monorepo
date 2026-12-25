// Phone BLE bridge for FBleTrainer: runs a lightweight HTTP server on port 8765 serving a
// zero-install Web Bluetooth mobile page (GET /) and accepting forwarded FTMS/CPS/HR BLE bytes
// (POST /ble), returning pending FTMS Control Point writes in the response.
//
// FCompositeBleLink pairs the radio link with FPhoneLink so the default BLE mode accepts a phone bridge
// automatically whenever a phone connects, with no CLI flag needed.
#pragma once

#include "CoreMinimal.h"
#include "BleTrainer.h"

class FPhoneLink : public IBleLink
{
public:
	explicit FPhoneLink(int32 InPort = 8765);
	virtual ~FPhoneLink() override;

	virtual FString Name() const override;
	virtual void Poll(Veloverse::Ble::FSession& Session, double Now) override;
	virtual void Write(const Veloverse::Ble::Bytes& ControlPoint) override;
	virtual bool HasTrainer() const override;
	virtual TArray<FString> Devices() const override;
	virtual FString Picked() const override;
	virtual void Pick(const FString& Device) override;
	virtual TArray<FSensor> Sensors() const override;
	virtual void PickStrap(const FString& Device) override;

	// True while a phone has posted within the last few seconds.
	bool IsActive() const;
	FString BridgeUrl() const;

	struct FImpl;

private:
	TUniquePtr<FImpl> Impl;
};

// The phone as a second bike computer and remote: the pawn publishes the ride's state (JSON) a few
// times a second, the bridge hands it to the phone in each POST /ble reply, and the commands the
// phone sends in its "cmds" come back to the pawn.
namespace Veloverse::PhoneBridge
{
void PublishState(const FString& Json);
TArray<FString> TakeCommands();
bool Watching(); // a phone has polled within the last few seconds
} // namespace Veloverse::PhoneBridge

// Runs a primary radio link (BlueZ, or Windows' Bluetooth) alongside FPhoneLink: whenever a phone is active, it owns
// the session; otherwise the radio runs as normal.
class FCompositeBleLink : public IBleLink
{
public:
	FCompositeBleLink(TUniquePtr<IBleLink> InRadio, TUniquePtr<FPhoneLink> InPhone)
	    : Radio(MoveTemp(InRadio)), Phone(MoveTemp(InPhone))
	{
	}

	virtual FString Name() const override
	{
		return (Phone && Phone->IsActive()) ? Phone->Name() : (Radio ? Radio->Name() : TEXT("No BLE"));
	}
	virtual FString Problem() const override
	{
		return (Radio && !(Phone && Phone->IsActive())) ? Radio->Problem() : FString();
	}
	virtual void Poll(Veloverse::Ble::FSession& Session, double Now) override
	{
		if (Phone && Phone->IsActive())
		{
			Phone->Poll(Session, Now);
		}
		else if (Radio)
		{
			Radio->Poll(Session, Now);
		}
	}
	virtual void Write(const Veloverse::Ble::Bytes& ControlPoint) override
	{
		if (Phone && Phone->IsActive())
		{
			Phone->Write(ControlPoint);
		}
		else if (Radio)
		{
			Radio->Write(ControlPoint);
		}
	}
	virtual bool HasTrainer() const override
	{
		return (Phone && Phone->IsActive()) ? Phone->HasTrainer() : (Radio && Radio->HasTrainer());
	}
	virtual TArray<FString> Devices() const override
	{
		TArray<FString> Out;
		if (Phone && Phone->IsActive())
		{
			Out.Append(Phone->Devices());
		}
		if (Radio)
		{
			Out.Append(Radio->Devices());
		}
		return Out;
	}
	virtual FString Picked() const override
	{
		return (Phone && Phone->IsActive()) ? Phone->Picked() : (Radio ? Radio->Picked() : FString());
	}
	virtual void Pick(const FString& Device) override
	{
		if (Radio)
		{
			Radio->Pick(Device);
		}
	}
	virtual TArray<FSensor> Sensors() const override
	{
		TArray<FSensor> Out;
		if (Phone)
		{
			Out.Append(Phone->Sensors());
		}
		if (Radio)
		{
			Out.Append(Radio->Sensors());
		}
		return Out;
	}
	virtual void PickStrap(const FString& Device) override
	{
		if (Radio)
		{
			Radio->PickStrap(Device);
		}
	}

private:
	TUniquePtr<IBleLink> Radio;
	TUniquePtr<FPhoneLink> Phone;
};
