#include "WinBleLink.h"

#if PLATFORM_WINDOWS

#include "BleScan.h"
#include "RideRecord.h"

#include "Dom/JsonObject.h"
#include "HAL/FileManager.h"
#include "HAL/PlatformProcess.h"
#include "HAL/PlatformTime.h"
#include "HAL/Runnable.h"
#include "HAL/RunnableThread.h"
#include "Misc/FileHelper.h"
#include "Misc/ScopeLock.h"
#include "Serialization/JsonReader.h"
#include "Serialization/JsonSerializer.h"
#include "Serialization/JsonWriter.h"

#include <atomic>
#include <memory>
#include <string>
#include <vector>

#include "Windows/AllowWindowsPlatformTypes.h"
#include "Windows/AllowWindowsPlatformAtomics.h"
THIRD_PARTY_INCLUDES_START
#pragma warning(push)
#pragma warning(disable : 4265 4268 4946 5204 5205 5220)
#include <combaseapi.h>
#include <winrt/Windows.Devices.Bluetooth.Advertisement.h>
#include <winrt/Windows.Devices.Bluetooth.GenericAttributeProfile.h>
#include <winrt/Windows.Devices.Bluetooth.h>
#include <winrt/Windows.Devices.Radios.h>
#include <winrt/Windows.Foundation.Collections.h>
#include <winrt/Windows.Foundation.h>
#include <winrt/Windows.Storage.Streams.h>
#pragma warning(pop)
THIRD_PARTY_INCLUDES_END
#include "Windows/HideWindowsPlatformAtomics.h"
#include "Windows/HideWindowsPlatformTypes.h"

namespace Ble = Veloverse::Ble;
namespace WinBt = winrt::Windows::Devices::Bluetooth;
namespace WinAdv = winrt::Windows::Devices::Bluetooth::Advertisement;
namespace WinGatt = winrt::Windows::Devices::Bluetooth::GenericAttributeProfile;
namespace WinRadio = winrt::Windows::Devices::Radios;
namespace WinStream = winrt::Windows::Storage::Streams;
using winrt::Windows::Foundation::AsyncStatus;

namespace
{
FString Wide(const std::string& S) { return FString(UTF8_TO_TCHAR(S.c_str())); }
std::string Narrow(const FString& S) { return std::string(TCHAR_TO_UTF8(*S)); }

FString Reason(const winrt::hresult_error& E)
{
	return FString::Printf(TEXT("%s, 0x%08X"), *FString(E.message().c_str()).TrimStartAndEnd(),
	                       static_cast<uint32>(static_cast<int32_t>(E.code())));
}

// The Bluetooth SIG's 16-bit UUIDs, as the 128-bit ones Windows takes: 0000xxxx-0000-1000-8000-00805f9b34fb.
winrt::guid LongUuid(uint16 Short)
{
	return winrt::guid(Short, 0x0000, 0x1000, {0x80, 0x00, 0x00, 0x80, 0x5F, 0x9B, 0x34, 0xFB});
}

// And back, or 0 for any other.
uint16 ShortUuid(const winrt::guid& Uuid)
{
	const uint16 Short = static_cast<uint16>(Uuid.Data1 & 0xFFFF);
	return Uuid == LongUuid(Short) ? Short : 0;
}

// The characteristics read: the trainer's, a power meter's, a cadence sensor's and a strap's.
bool Wanted(uint16 Uuid)
{
	return Uuid == Ble::IndoorBikeData || Uuid == Ble::ControlPoint || Uuid == Ble::HeartRateMeasurement ||
	       Uuid == Ble::CyclingPowerMeasurement || Uuid == Ble::SpeedCadenceMeasurement;
}

struct FAdvert
{
	uint64 Address = 0;
	bool bRandom = false;
	std::string Name;
	std::vector<uint16_t> Services;
};

// What Windows' own threads write. Its event handlers share ownership, so one still running when the
// link has gone writes here and not into freed memory.
struct FArrivals
{
	FCriticalSection Lock;
	std::vector<FAdvert> Adverts;
	TArray<TPair<uint16, Ble::Bytes>> Values;
};

FString PicksFile() { return FRideProfile::Folder() / TEXT("bluetooth.json"); }
} // namespace

struct FWinBleLink::FImpl : public FRunnable
{
	// One characteristic read from a device.
	struct FSource
	{
		WinGatt::GattCharacteristic Characteristic{nullptr};
		uint16 Uuid = 0;
		winrt::event_token Token{};
		bool bListening = false;
		int32 Tries = 0;
	};
	// A device in use. Windows drops the connection once the session, the services and the device are
	// all closed, so Release does each.
	struct FPeer
	{
		uint64 Address = 0; // 0 for none
		WinBt::BluetoothLEDevice Device{nullptr};
		WinGatt::GattSession Session{nullptr};
		std::vector<WinGatt::GattDeviceService> Services;
		std::vector<FSource> Sources;
		double Tried = -1e9; // when a connect was last tried
	};

	const std::shared_ptr<FArrivals> Arrivals = std::make_shared<FArrivals>();
	FRunnableThread* Thread = nullptr;
	std::atomic<bool> bStop{false};
	std::atomic<bool> bTrainer{false};

	// Shared with the game thread, under Lock.
	mutable FCriticalSection Lock;
	FString Status = TEXT("starting");
	FString Trouble; // why there can be no device at all, or empty
	TArray<FString> Found;
	FString Choice; // the trainer picked, by name; empty for the first found
	TArray<FSensor> Sensors;
	FString StrapChoice; // the strap picked, likewise
	TArray<Ble::Bytes> Outbox;

	// The worker's own.
	WinAdv::BluetoothLEAdvertisementWatcher Watcher{nullptr};
	Ble::FScan Scan;
	FPeer Trainer, Strap;
	WinGatt::GattCharacteristic Control{nullptr};
	bool bSending = false;
	FString LoggedStatus;

	FImpl(const FString& InChoice, const FString& InStrapChoice) : Choice(InChoice), StrapChoice(InStrapChoice)
	{
		Thread = FRunnableThread::Create(this, TEXT("WinBluetooth"), 0, TPri_BelowNormal);
	}

	virtual ~FImpl() override
	{
		bStop = true;
		if (Thread)
		{
			Thread->WaitForCompletion();
			delete Thread;
		}
	}

	virtual void Stop() override { bStop = true; }

	void SetStatus(const FString& Now, const FString& InTrouble = FString())
	{
		{
			FScopeLock Guard(&Lock);
			Status = Now;
			Trouble = InTrouble;
		}
		if (Now != LoggedStatus)
		{
			LoggedStatus = Now;
			UE_LOG(LogTemp, Display, TEXT("RIDE ble: %s"), *Now);
		}
	}

	// Every WinRT call can throw (an adapter pulled out mid-call, say), and nothing may leave this
	// thread: a failure is logged, everything is let go, and the next survey starts afresh.
	virtual uint32 Run() override
	{
		// This thread uses COM's multithreaded apartment, kept for the life of the game: C++/WinRT caches
		// objects that live in it, and a later link would find them gone had it closed with this one.
		static CO_MTA_USAGE_COOKIE Kept;
		static const HRESULT Apartment = CoIncrementMTAUsage(&Kept);
		if (FAILED(Apartment))
		{
			SetStatus(FString::Printf(TEXT("Windows' Bluetooth can't start (0x%08X)"), static_cast<uint32>(Apartment)),
			          TEXT("Bluetooth isn't working. Try restarting the game"));
			return 0;
		}
		double Surveyed = -1e9;
		while (!bStop)
		{
			const double Now = FPlatformTime::Seconds();
			Guarded([&]
			        {
				        if (Now - Surveyed > 2.0)
				        {
					        Surveyed = Now;
					        Survey();
				        }
				        Send();
			        });
			FPlatformProcess::Sleep(0.03f);
		}
		Guarded([&] { Send(); }); // the grade or watts the ride let go of on its way out
		LetGoAll();
		return 0;
	}

	template <typename FWork>
	void Guarded(FWork&& Work)
	{
		FString Failure;
		try
		{
			Work();
			return;
		}
		catch (const winrt::hresult_error& E)
		{
			Failure = Reason(E);
		}
		catch (const std::exception& E)
		{
			Failure = UTF8_TO_TCHAR(E.what());
		}
		catch (...)
		{
			Failure = TEXT("no reason given");
		}
		LetGoAll();
		SetStatus(FString::Printf(TEXT("Windows' Bluetooth failed (%s)"), *Failure),
		          TEXT("Bluetooth isn't working. Trying again"));
	}

	// For closing things: one that's already gone may complain, and that's no matter.
	template <typename FWork>
	static void Quietly(FWork&& Work)
	{
		try
		{
			Work();
		}
		catch (...)
		{
		}
	}

	// Waits for one of Windows' operations, still sending what's due to the trainer meanwhile: joining
	// a strap can take seconds. Null when it took too long or the game is leaving; throws if it failed.
	template <typename TOperation>
	auto Await(const TOperation& Operation, double Seconds) -> decltype(Operation.GetResults())
	{
		const double End = FPlatformTime::Seconds() + Seconds;
		while (Operation.Status() == AsyncStatus::Started)
		{
			// The last write as the game leaves still gets its moment.
			if (FPlatformTime::Seconds() > End || (bStop && !bSending))
			{
				Operation.Cancel();
				return nullptr;
			}
			Send();
			FPlatformProcess::Sleep(0.005f);
		}
		return Operation.GetResults();
	}

	// ---- The radio ------------------------------------------------------------------------------

	// Whether there's a radio to use, saying why when there isn't.
	bool RadioReady()
	{
		const WinBt::BluetoothAdapter Adapter = Await(WinBt::BluetoothAdapter::GetDefaultAsync(), 5.0);
		if (bStop)
		{
			return false;
		}
		if (!Adapter)
		{
			SetStatus(TEXT("no Bluetooth adapter"), TEXT("No Bluetooth adapter found"));
			return false;
		}
		if (!Adapter.IsLowEnergySupported() || !Adapter.IsCentralRoleSupported())
		{
			SetStatus(TEXT("the Bluetooth adapter has no Low Energy"), TEXT("This Bluetooth adapter is too old for trainers"));
			return false;
		}
		const WinRadio::Radio Radio = Await(Adapter.GetRadioAsync(), 5.0);
		if (Radio && Radio.State() != WinRadio::RadioState::On)
		{
			SetStatus(TEXT("Bluetooth is off"), TEXT("Bluetooth is off in Windows"));
			return false;
		}
		return true;
	}

	void Listen()
	{
		if (Watcher)
		{
			const auto State = Watcher.Status();
			if (State == WinAdv::BluetoothLEAdvertisementWatcherStatus::Created ||
			    State == WinAdv::BluetoothLEAdvertisementWatcherStatus::Started)
			{
				return;
			}
			StopListening(); // the radio went and came back
		}
		Watcher = WinAdv::BluetoothLEAdvertisementWatcher();
		// Active: many devices give their name only when asked.
		Watcher.ScanningMode(WinAdv::BluetoothLEScanningMode::Active);
		Watcher.Received(
		    [To = Arrivals](const auto&, const WinAdv::BluetoothLEAdvertisementReceivedEventArgs& Args)
		    {
			    Quietly(
			        [&]
			        {
				        FAdvert A;
				        A.Address = Args.BluetoothAddress();
				        A.bRandom = Args.BluetoothAddressType() == WinBt::BluetoothAddressType::Random;
				        A.Name = winrt::to_string(Args.Advertisement().LocalName());
				        for (const winrt::guid& Uuid : Args.Advertisement().ServiceUuids())
				        {
					        if (const uint16 Short = ShortUuid(Uuid))
					        {
						        A.Services.push_back(Short);
					        }
				        }
				        FScopeLock Guard(&To->Lock);
				        if (To->Adverts.size() < 1024)
				        {
					        To->Adverts.push_back(MoveTemp(A));
				        }
			        });
		    });
		Watcher.Start();
	}

	void StopListening()
	{
		if (Watcher)
		{
			Quietly([&] { Watcher.Stop(); });
			Watcher = nullptr;
		}
	}

	void LetGoAll()
	{
		Release(Trainer);
		Release(Strap);
		StopListening();
		Scan.Clear();
		FScopeLock Guard(&Lock);
		Found.Reset();
		Sensors.Reset();
	}

	// ---- The connection -------------------------------------------------------------------------

	void Survey()
	{
		if (!RadioReady())
		{
			if (!bStop) // leaving, the trainer is still owed its last write
			{
				LetGoAll();
			}
			return;
		}
		Listen();

		const double Now = FPlatformTime::Seconds();
		std::vector<FAdvert> Adverts;
		{
			FScopeLock Guard(&Arrivals->Lock);
			Adverts.swap(Arrivals->Adverts);
		}
		for (const FAdvert& A : Adverts)
		{
			Scan.Hear(A.Address, A.bRandom, A.Name, A.Services, Now);
		}
		for (FPeer* Peer : {&Trainer, &Strap})
		{
			const bool bConnected = Connected(*Peer);
			if (Peer->Device && !bConnected)
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE ble: %s dropped"), *NameOf(Peer->Address));
				Disconnect(*Peer); // its subscriptions went with the connection
			}
			Scan.SetConnected(Peer->Address, bConnected, Now);
		}
		Scan.Prune(Now);

		FString Want, WantStrap;
		{
			FScopeLock Guard(&Lock);
			Want = Choice;
			WantStrap = StrapChoice;
		}
		Use(Trainer, Scan.ChooseTrainer(Narrow(Want), Trainer.Address));
		Use(Strap, Scan.ChooseStrap(Narrow(WantStrap), Strap.Address));
		Publish();
		if (!Trainer.Address)
		{
			SetStatus(Want == Ble::NoDevice ? FString(TEXT("trainer disconnected"))
			          : Want.IsEmpty()      ? FString(TEXT("looking for a trainer"))
			                                : FString::Printf(TEXT("looking for %s"), *Want));
		}
		else if (!Trainer.Device)
		{
			SetStatus(FString::Printf(TEXT("connecting to %s"), *NameOf(Trainer.Address)));
		}
		Join(Trainer);
		if (Trainer.Device)
		{
			const FString Name = NameOf(Trainer.Address);
			SetStatus(bTrainer ? Name : FString::Printf(TEXT("%s, power only (no control)"), *Name));
		}
		Publish();
		Join(Strap);
		Publish();
	}

	FString NameOf(uint64 Address)
	{
		const Ble::FHeard* D = Scan.Find(Address);
		return Wide(D ? D->Name : Ble::FHeard::AddressText(Address));
	}

	static bool Connected(const FPeer& Peer)
	{
		return Peer.Device && Peer.Device.ConnectionStatus() == WinBt::BluetoothConnectionStatus::Connected;
	}

	void Use(FPeer& Peer, uint64 Address)
	{
		if (Peer.Address != Address)
		{
			Release(Peer);
			Peer.Address = Address;
		}
	}

	// Tells the game thread what's on offer: the trainers in the order BleScan.h ranks them, then the
	// straps.
	void Publish()
	{
		TArray<FString> Names;
		TArray<FSensor> List;
		for (const Ble::FHeard* D : Scan.Trainers())
		{
			const FSensor::EKind Kind =
			    D->Offers(Ble::FitnessMachineService) ? FSensor::EKind::Trainer : FSensor::EKind::Power;
			Names.Add(Wide(D->Name));
			List.Add({Wide(D->Name), Kind, D->Address == Trainer.Address, D->bConnected});
		}
		for (const Ble::FHeard* D : Scan.Straps())
		{
			List.Add({Wide(D->Name), FSensor::EKind::Heart, D->Address == Strap.Address, D->bConnected});
		}
		FScopeLock Guard(&Lock);
		Found = MoveTemp(Names);
		Sensors = MoveTemp(List);
	}

	// Connects a device that's in use and not connected yet, and subscribes to what's read from it.
	void Join(FPeer& Peer)
	{
		if (!Peer.Address)
		{
			return;
		}
		if (!Peer.Device)
		{
			// Only while it's there to answer: a try at a device that's off takes many seconds.
			const double Now = FPlatformTime::Seconds();
			const Ble::FHeard* Heard = Scan.Find(Peer.Address);
			if (!Heard || Now - Heard->At > 6.0 || Now - Peer.Tried < 5.0)
			{
				return;
			}
			Peer.Tried = Now;
			const FString Name = Wide(Heard->Name);
			FString Failure;
			try
			{
				Failure = Connect(Peer, Heard->bRandom);
			}
			catch (const winrt::hresult_error& E)
			{
				Failure = Reason(E);
			}
			if (!Failure.IsEmpty())
			{
				UE_LOG(LogTemp, Display, TEXT("RIDE ble: connecting %s: %s"), *Name, *Failure);
				Disconnect(Peer);
				return;
			}
		}
		for (FSource& Source : Peer.Sources)
		{
			if (!Source.bListening && Source.Tries < 5)
			{
				Subscribe(Peer, Source);
			}
		}
	}

	// Finds the device's services, which is what makes Windows connect. Says what went wrong, or
	// nothing.
	FString Connect(FPeer& Peer, bool bRandom)
	{
		Peer.Device = Await(WinBt::BluetoothLEDevice::FromBluetoothAddressAsync(
		                        Peer.Address, bRandom ? WinBt::BluetoothAddressType::Random : WinBt::BluetoothAddressType::Public),
		                    10.0);
		if (!Peer.Device)
		{
			return TEXT("Windows can't find it");
		}
		// Windows keeps the connection up for as long as the session asks.
		Peer.Session = Await(WinGatt::GattSession::FromDeviceIdAsync(Peer.Device.BluetoothDeviceId()), 5.0);
		if (Peer.Session && Peer.Session.CanMaintainConnection())
		{
			Peer.Session.MaintainConnection(true);
		}
		std::vector<uint16_t> Offered;
		for (const uint16 Kind : {Ble::FitnessMachineService, Ble::CyclingPowerService, Ble::SpeedCadenceService, Ble::HeartRateService})
		{
			const auto Services =
			    Await(Peer.Device.GetGattServicesForUuidAsync(LongUuid(Kind), WinBt::BluetoothCacheMode::Uncached), 15.0);
			if (!Services || Services.Status() != WinGatt::GattCommunicationStatus::Success)
			{
				return Services ? Describe(Services.Status()) : FString(TEXT("no answer"));
			}
			for (const WinGatt::GattDeviceService& Service : Services.Services())
			{
				Peer.Services.push_back(Service); // before anything can fail, so that it's closed
				Offered.push_back(Kind);
				const auto Characteristics =
				    Await(Service.GetCharacteristicsAsync(WinBt::BluetoothCacheMode::Uncached), 10.0);
				if (!Characteristics || Characteristics.Status() != WinGatt::GattCommunicationStatus::Success)
				{
					return Characteristics ? Describe(Characteristics.Status()) : FString(TEXT("no answer"));
				}
				for (const WinGatt::GattCharacteristic& C : Characteristics.Characteristics())
				{
					if (const uint16 Uuid = ShortUuid(C.Uuid()); Wanted(Uuid))
					{
						Peer.Sources.push_back({C, Uuid});
					}
				}
			}
		}
		if (Peer.Sources.empty())
		{
			return TEXT("it has nothing to read");
		}
		// It may offer more than it advertises, and give its name only now.
		const double Now = FPlatformTime::Seconds();
		Scan.Hear(Peer.Address, bRandom, winrt::to_string(Peer.Device.Name()), Offered, Now);
		Scan.SetConnected(Peer.Address, true, Now);
		return FString();
	}

	static FString Describe(WinGatt::GattCommunicationStatus Status)
	{
		switch (Status)
		{
		case WinGatt::GattCommunicationStatus::Unreachable:
			return TEXT("out of reach");
		case WinGatt::GattCommunicationStatus::ProtocolError:
			return TEXT("it refused");
		case WinGatt::GattCommunicationStatus::AccessDenied:
			return TEXT("Windows denied access: another app may have it");
		default:
			return TEXT("failed");
		}
	}

	void Subscribe(FPeer& Peer, FSource& Source)
	{
		++Source.Tries;
		const WinGatt::GattCharacteristicProperties Has = Source.Characteristic.CharacteristicProperties();
		const bool bNotify = (Has & WinGatt::GattCharacteristicProperties::Notify) == WinGatt::GattCharacteristicProperties::Notify;
		FString Failure;
		try
		{
			// Listening first, so that nothing sent straight away is missed.
			if (!Source.Token)
			{
				Source.Token = Source.Characteristic.ValueChanged(
				    [To = Arrivals, Uuid = Source.Uuid](const auto&, const WinGatt::GattValueChangedEventArgs& Args)
				    {
					    Quietly(
					        [&]
					        {
						        const auto Reader = WinStream::DataReader::FromBuffer(Args.CharacteristicValue());
						        Ble::Bytes Value(Reader.UnconsumedBufferLength());
						        Reader.ReadBytes(Value);
						        FScopeLock Guard(&To->Lock);
						        if (To->Values.Num() < 1024)
						        {
							        To->Values.Add({Uuid, MoveTemp(Value)});
						        }
					        });
				    });
			}
			const auto Result =
			    Await(Source.Characteristic.WriteClientCharacteristicConfigurationDescriptorWithResultAsync(
			              bNotify ? WinGatt::GattClientCharacteristicConfigurationDescriptorValue::Notify
			                      : WinGatt::GattClientCharacteristicConfigurationDescriptorValue::Indicate),
			          5.0);
			Source.bListening = Result && Result.Status() == WinGatt::GattCommunicationStatus::Success;
			if (!Source.bListening)
			{
				Failure = Result ? Describe(Result.Status()) : FString(TEXT("no answer"));
			}
		}
		catch (const winrt::hresult_error& E)
		{
			Failure = Reason(E);
		}
		const FString Name = NameOf(Peer.Address);
		if (!Source.bListening)
		{
			UE_LOG(LogTemp, Display, TEXT("RIDE ble: %s 0x%04X: %s"), *Name, Source.Uuid, *Failure);
			return;
		}
		UE_LOG(LogTemp, Display, TEXT("RIDE ble: %s notifies 0x%04X"), *Name, Source.Uuid);
		if (Source.Uuid == Ble::ControlPoint && &Peer == &Trainer)
		{
			Control = Source.Characteristic;
			bTrainer = true;
		}
	}

	// Closes the connection; the device stays the one in use, to be joined again.
	void Disconnect(FPeer& Peer)
	{
		if (&Peer == &Trainer)
		{
			Control = nullptr;
			bTrainer = false;
		}
		for (FSource& Source : Peer.Sources)
		{
			if (Source.Token)
			{
				Quietly([&] { Source.Characteristic.ValueChanged(Source.Token); });
			}
		}
		Peer.Sources.clear();
		for (WinGatt::GattDeviceService& Service : Peer.Services)
		{
			Quietly([&] { Service.Close(); });
		}
		Peer.Services.clear();
		if (Peer.Session)
		{
			Quietly([&] { Peer.Session.MaintainConnection(false); });
			Quietly([&] { Peer.Session.Close(); });
			Peer.Session = nullptr;
		}
		if (Peer.Device)
		{
			Quietly([&] { Peer.Device.Close(); });
			Peer.Device = nullptr;
		}
		Scan.SetConnected(Peer.Address, false, 0.0);
	}

	void Release(FPeer& Peer)
	{
		Disconnect(Peer);
		Peer.Address = 0;
		Peer.Tried = -1e9;
	}

	// Control point writes, with a response, so a lost one is known.
	void Send()
	{
		if (bSending)
		{
			return; // called again from the wait for its own write
		}
		TArray<Ble::Bytes> Writes;
		{
			FScopeLock Guard(&Lock);
			Swap(Writes, Outbox);
		}
		TGuardValue<bool> Sending(bSending, true);
		for (const Ble::Bytes& Value : Writes)
		{
			if (!Control || Value.empty())
			{
				continue;
			}
			FString Failure;
			try
			{
				const WinStream::DataWriter Writer;
				Writer.WriteBytes(Value);
				const auto Result = Await(
				    Control.WriteValueWithResultAsync(Writer.DetachBuffer(), WinGatt::GattWriteOption::WriteWithResponse), bStop ? 1.0 : 3.0);
				if (!Result || Result.Status() != WinGatt::GattCommunicationStatus::Success)
				{
					Failure = Result ? Describe(Result.Status()) : FString(TEXT("no answer"));
				}
			}
			catch (const winrt::hresult_error& E)
			{
				Failure = Reason(E);
			}
			UE_CLOG(!Failure.IsEmpty(), LogTemp, Display, TEXT("RIDE ble: control point write: %s"), *Failure);
		}
	}
};

FWinBleLink::FWinBleLink()
{
	FString Text;
	TSharedPtr<FJsonObject> Picks;
	if (FFileHelper::LoadFileToString(Text, *PicksFile()) &&
	    FJsonSerializer::Deserialize(TJsonReaderFactory<>::Create(Text), Picks) && Picks)
	{
		Picks->TryGetStringField(TEXT("trainer"), SavedTrainer);
		Picks->TryGetStringField(TEXT("strap"), SavedStrap);
	}
	Impl = MakeUnique<FImpl>(SavedTrainer, SavedStrap);
}

FWinBleLink::~FWinBleLink() = default;

// Saves a device picked from those found. Anything else is for this session only: none, after a
// disconnect by hand, or the menu's row for the phone bridge.
void FWinBleLink::Remember(FString& Saved, const FString& Device)
{
	{
		FScopeLock Guard(&Impl->Lock);
		if (Device == Saved || !Impl->Sensors.ContainsByPredicate([&](const FSensor& S) { return S.Name == Device; }))
		{
			return;
		}
	}
	Saved = Device;
	const TSharedRef<FJsonObject> Picks = MakeShared<FJsonObject>();
	Picks->SetStringField(TEXT("trainer"), SavedTrainer);
	Picks->SetStringField(TEXT("strap"), SavedStrap);
	FString Text;
	FJsonSerializer::Serialize(Picks, TJsonWriterFactory<>::Create(&Text));
	IFileManager::Get().MakeDirectory(*FRideProfile::Folder(), true);
	if (!FFileHelper::SaveStringToFile(Text, *PicksFile(), FFileHelper::EEncodingOptions::ForceUTF8WithoutBOM))
	{
		UE_LOG(LogTemp, Warning, TEXT("RIDE couldn't save %s"), *PicksFile());
	}
}

FString FWinBleLink::Name() const
{
	FScopeLock Guard(&Impl->Lock);
	return TEXT("Bluetooth: ") + Impl->Status;
}

FString FWinBleLink::Problem() const
{
	FScopeLock Guard(&Impl->Lock);
	return Impl->Trouble;
}

void FWinBleLink::Poll(Ble::FSession& Session, double Now)
{
	TArray<TPair<uint16, Ble::Bytes>> Got;
	{
		FScopeLock Guard(&Impl->Arrivals->Lock);
		Swap(Got, Impl->Arrivals->Values);
	}
	for (const TPair<uint16, Ble::Bytes>& Each : Got)
	{
		if (Each.Key == Ble::ControlPoint)
		{
			Session.Reply(Each.Value);
		}
		else
		{
			Session.Notify(Each.Key, Each.Value, Now);
		}
	}
}

void FWinBleLink::Write(const Ble::Bytes& ControlPoint)
{
	FScopeLock Guard(&Impl->Lock);
	Impl->Outbox.Add(ControlPoint);
}

bool FWinBleLink::HasTrainer() const { return Impl->bTrainer; }

TArray<FString> FWinBleLink::Devices() const
{
	FScopeLock Guard(&Impl->Lock);
	return Impl->Found;
}

FString FWinBleLink::Picked() const
{
	FScopeLock Guard(&Impl->Lock);
	return Impl->Choice;
}

void FWinBleLink::Pick(const FString& Device)
{
	{
		FScopeLock Guard(&Impl->Lock);
		Impl->Choice = Device;
	}
	Remember(SavedTrainer, Device);
}

TArray<FSensor> FWinBleLink::Sensors() const
{
	FScopeLock Guard(&Impl->Lock);
	return Impl->Sensors;
}

void FWinBleLink::PickStrap(const FString& Device)
{
	{
		FScopeLock Guard(&Impl->Lock);
		Impl->StrapChoice = Device;
	}
	Remember(SavedStrap, Device);
}

#endif // PLATFORM_WINDOWS
