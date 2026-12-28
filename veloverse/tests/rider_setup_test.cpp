#include "RiderSetup.h"

#include <array>
#include <cassert>

using namespace Veloverse;

int main()
{
	float Ftp = SuggestedFtp(80.f);
	bool bFtpChosen = false;
	assert(Ftp == 175.f);
	ChooseFtp(180.f, Ftp, bFtpChosen);

	// The drag crosses weights with a 180 W suggestion in both directions.
	for (const auto [From, To, Step] : {std::array{80.f, 150.f, 0.5f},
	                                    std::array{150.f, 40.f, -0.5f},
	                                    std::array{40.f, 150.f, 0.5f}})
	{
		for (float Kg = From; Kg != To + Step; Kg += Step)
		{
			Ftp = FtpAfterWeightChange(Kg, Ftp, bFtpChosen, false);
			assert(Ftp == 180.f);
		}
	}

	Ftp = SuggestedFtp(80.f);
	bFtpChosen = false;
	Ftp = FtpAfterWeightChange(150.f, Ftp, bFtpChosen, false);
	assert(Ftp == 200.f);
	Ftp = FtpAfterWeightChange(40.f, Ftp, bFtpChosen, false);
	assert(Ftp == 160.f);
	Ftp = FtpAfterWeightChange(82.f, Ftp, bFtpChosen, false);
	assert(Ftp == 180.f);
	assert(FtpAfterWeightChange(150.f, Ftp, bFtpChosen, true) == 180.f);

	// Explicitly picking even the current suggestion stops automatic changes.
	ChooseFtp(Ftp, Ftp, bFtpChosen);
	assert(FtpAfterWeightChange(150.f, Ftp, bFtpChosen, false) == 180.f);

	assert(RestoreFtpChoice(82.f, Ftp, bFtpChosen));
	assert(!RestoreFtpChoice(82.f, Ftp, false));
	assert(RestoreFtpChoice(80.f, Ftp, false));
}
