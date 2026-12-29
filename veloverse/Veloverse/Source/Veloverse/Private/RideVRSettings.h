#pragma once

#include "VRSettings.h"

namespace Veloverse::VR
{
FSettings LoadSettings();
bool SaveSettings(const FSettings& Settings);
}
