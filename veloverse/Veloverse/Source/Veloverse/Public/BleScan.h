// The Bluetooth devices a scan has heard, and which of them the ride should use. Plain C++ with no
// engine or radio in it, so tests/ble_scan_test.cpp checks it on any machine; WinBleLink.cpp feeds
// it Windows' advertisements. The choices follow BlueZLink's: fitness machines before power meters,
// the device picked by name or else the first, and "-" for none.
#pragma once

#include "BleProtocol.h"

#include <cstdio>
#include <string>

namespace Veloverse::Ble
{
constexpr const char* NoDevice = "-"; // picked when the rider disconnects a device themselves

struct FHeard
{
	uint64_t Address = 0;
	bool bRandom = false; // a random address, not a public one: connecting needs to know
	std::string Name;     // the address until the device gives its name
	std::vector<uint16_t> Services;
	double At = 0.0; // when it was last heard
	bool bConnected = false;

	bool Offers(uint16_t Service) const
	{
		return std::find(Services.begin(), Services.end(), Service) != Services.end();
	}
	bool Called(const std::string& Wanted) const { return Wanted == Name || Wanted == AddressText(Address); }

	static std::string AddressText(uint64_t Address)
	{
		char Text[18];
		std::snprintf(Text, sizeof(Text), "%02X:%02X:%02X:%02X:%02X:%02X", unsigned(Address >> 40 & 0xFF),
		              unsigned(Address >> 32 & 0xFF), unsigned(Address >> 24 & 0xFF), unsigned(Address >> 16 & 0xFF),
		              unsigned(Address >> 8 & 0xFF), unsigned(Address & 0xFF));
		return Text;
	}
};

class FScan
{
public:
	double ForgetSeconds = 30.0; // a device not heard for this long has gone

	// One advertisement. A device's name and its services often come in separate ones, so what's
	// known adds up.
	void Hear(uint64_t Address, bool bRandom, const std::string& Name, const std::vector<uint16_t>& Services, double Now)
	{
		FHeard* D = Find(Address);
		if (!D)
		{
			D = &Devices.emplace_back();
			D->Address = Address;
			D->Name = FHeard::AddressText(Address);
		}
		D->bRandom = bRandom;
		D->At = Now;
		if (!Name.empty()) D->Name = Name;
		for (const uint16_t S : Services)
		{
			if (!D->Offers(S)) D->Services.push_back(S);
		}
	}

	// A connected device stops advertising, so while it's connected it counts as heard.
	void SetConnected(uint64_t Address, bool bConnected, double Now)
	{
		if (FHeard* D = Find(Address))
		{
			D->bConnected = bConnected;
			if (bConnected) D->At = Now;
		}
	}

	// Drops the devices that have gone quiet. One that's in use goes too: if it comes back it's heard
	// again, perhaps from a new address, and chosen again.
	void Prune(double Now)
	{
		std::erase_if(Devices, [&](const FHeard& D) { return !D.bConnected && Now - D.At > ForgetSeconds; });
	}

	void Clear() { Devices.clear(); }

	FHeard* Find(uint64_t Address)
	{
		for (FHeard& D : Devices)
		{
			if (D.Address == Address) return &D;
		}
		return nullptr;
	}

	// The devices with power, fitness machines first.
	std::vector<const FHeard*> Trainers() const
	{
		std::vector<const FHeard*> Out;
		for (const FHeard& D : Devices)
		{
			if (D.Offers(FitnessMachineService)) Out.push_back(&D);
		}
		for (const FHeard& D : Devices)
		{
			if (D.Offers(CyclingPowerService) && !D.Offers(FitnessMachineService)) Out.push_back(&D);
		}
		return Out;
	}

	// The heart-rate straps: a trainer that also sends heart rate isn't one.
	std::vector<const FHeard*> Straps() const
	{
		std::vector<const FHeard*> Out;
		for (const FHeard& D : Devices)
		{
			if (D.Offers(HeartRateService) && !D.Offers(FitnessMachineService) && !D.Offers(CyclingPowerService))
				Out.push_back(&D);
		}
		return Out;
	}

	// The address to use, or 0. Wanted is a name, "" for the first, or NoDevice. The one in use stays
	// unless another was asked for, or it's only a power meter and a fitness machine has turned up.
	uint64_t ChooseTrainer(const std::string& Wanted, uint64_t InUse) const
	{
		std::vector<const FHeard*> From = Trainers();
		if (Wanted.empty() && !From.empty() && From.front()->Offers(FitnessMachineService))
		{
			std::erase_if(From, [](const FHeard* D) { return !D->Offers(FitnessMachineService); });
		}
		return Choose(From, Wanted, InUse);
	}
	uint64_t ChooseStrap(const std::string& Wanted, uint64_t InUse) const { return Choose(Straps(), Wanted, InUse); }

private:
	static uint64_t Choose(const std::vector<const FHeard*>& From, const std::string& Wanted, uint64_t InUse)
	{
		const FHeard* Best = nullptr;
		if (Wanted == NoDevice) return 0;
		for (const FHeard* D : From)
		{
			if (!Wanted.empty() && !D->Called(Wanted)) continue;
			if (D->Address == InUse) return InUse;
			// Two of one name are often one device that changed its address: the later is the live one.
			if (!Best || (!Wanted.empty() && D->At > Best->At)) Best = D;
		}
		return Best ? Best->Address : 0;
	}

	std::vector<FHeard> Devices; // in the order they were first heard
};
} // namespace Veloverse::Ble
