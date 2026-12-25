// Which of the devices a scan hears the ride uses (BleScan.h).
#include "BleScan.h"

#include <cstdio>

using namespace Veloverse::Ble;

static int Failures = 0;

static void Check(bool Ok, const char* What)
{
	std::printf("%s %s\n", Ok ? "ok  " : "FAIL", What);
	Failures += Ok ? 0 : 1;
}

int main()
{
	constexpr uint64_t Pedals = 0xA1, Kickr = 0xB2, Tacx = 0xC3, Strap = 0xD4, Phone = 0xE5;
	FScan Scan;
	Check(Scan.ChooseTrainer("", 0) == 0 && Scan.ChooseStrap("", 0) == 0, "nothing heard, nothing chosen");

	Scan.Hear(Phone, true, "Phone", {}, 0.0);
	Check(Scan.ChooseTrainer("", 0) == 0, "a device with none of the services is never a trainer");
	Scan.Hear(Pedals, false, "Pedals", {CyclingPowerService}, 0.0);
	Check(Scan.ChooseTrainer("", 0) == Pedals, "a power meter will do when it's all there is");

	Scan.Hear(Kickr, true, "", {FitnessMachineService, CyclingPowerService}, 1.0);
	Check(Scan.Find(Kickr)->Name == "00:00:00:00:00:B2", "a device goes by its address until it gives a name");
	Scan.Hear(Kickr, true, "KICKR", {}, 1.1);
	Check(Scan.Find(Kickr)->Name == "KICKR" && Scan.Find(Kickr)->Offers(FitnessMachineService) && Scan.Find(Kickr)->bRandom,
	      "the name and the services add up over advertisements");
	Scan.Hear(Kickr, true, "", {FitnessMachineService}, 1.2);
	Check(Scan.Find(Kickr)->Name == "KICKR" && Scan.Find(Kickr)->Services.size() == 2, "and aren't lost or repeated");
	Check(Scan.ChooseTrainer("", Pedals) == Kickr, "a fitness machine takes over from a power meter");
	Check(Scan.Trainers().size() == 2 && Scan.Trainers()[0]->Address == Kickr, "and is listed first");

	Scan.Hear(Tacx, false, "Tacx", {FitnessMachineService}, 2.0);
	Check(Scan.ChooseTrainer("", 0) == Kickr, "the first trainer heard is the default");
	Check(Scan.ChooseTrainer("", Tacx) == Tacx, "the one in use stays");
	Check(Scan.ChooseTrainer("Tacx", Kickr) == Tacx, "one picked by name is used instead");
	Check(Scan.ChooseTrainer("Pedals", Kickr) == Pedals, "so is a power meter picked by name");
	Check(Scan.ChooseTrainer("00:00:00:00:00:C3", 0) == Tacx, "or by the address it was listed under");
	Check(Scan.ChooseTrainer("Elite", Kickr) == 0, "a picked trainer that isn't here isn't swapped for another");
	Check(Scan.ChooseTrainer(NoDevice, Kickr) == 0, "a disconnected trainer stays disconnected");

	Scan.Hear(Strap, true, "HRM", {HeartRateService}, 2.0);
	Scan.Hear(Tacx, false, "Tacx", {HeartRateService}, 2.0);
	Check(Scan.Straps().size() == 1 && Scan.ChooseStrap("", 0) == Strap, "a trainer with heart rate isn't a strap");
	Check(Scan.ChooseStrap(NoDevice, Strap) == 0, "a disconnected strap stays disconnected");

	Scan.SetConnected(Strap, true, 20.0);
	Scan.Prune(31.5);
	Check(Scan.Find(Strap) && !Scan.Find(Pedals) && !Scan.Find(Kickr) && Scan.Find(Tacx),
	      "quiet devices go, and connected ones stay");
	Scan.SetConnected(Strap, false, 33.0);
	Scan.Prune(49.0);
	Check(Scan.Find(Strap) && !Scan.Find(Tacx), "a device that drops is kept a while");

	Scan.Hear(0xF1, true, "KICKR", {FitnessMachineService}, 50.0);
	Scan.Hear(0xF2, true, "KICKR", {FitnessMachineService}, 60.0);
	Check(Scan.ChooseTrainer("KICKR", 0) == 0xF2, "of two with one name, the one heard last");
	Check(Scan.ChooseTrainer("KICKR", 0xF1) == 0xF1, "unless the other is in use");
	Scan.Clear();
	Check(Scan.Trainers().empty(), "cleared when the radio goes");

	return Failures == 0 ? 0 : 1;
}
