// Multi-week structured training plans built from Veloverse's workout library.
// Plain C++ with no engine types.
#pragma once

#include <string>
#include <vector>

namespace Veloverse
{
struct FPlanSession
{
	int Week = 1;
	std::string Workout; // matches BuiltInWorkouts() Name
	std::string Note;
};

struct FTrainingPlan
{
	std::string Id;
	std::string Title;
	std::string Subtitle;
	int Weeks = 4;
	std::vector<FPlanSession> Sessions;
};

inline std::vector<FTrainingPlan> BuiltInPlans()
{
	return {
	    {
	        "ftp_builder",
	        "4-Week FTP Builder",
	        "Classic threshold progression: baseline ramp test, sweet spot volume, over-unders, and a final retest.",
	        4,
	        {
	            {1, "Ramp test", "Set your baseline FTP"},
	            {1, "Endurance hour", "Aerobic base after testing"},
	            {1, "Sweet spot 3x10", "Build sub-threshold durability"},
	            {2, "Over-unders", "Clear lactate above threshold"},
	            {2, "Recovery spin", "Easy flush between hard days"},
	            {2, "Threshold 2x20", "Sustained race-pace power"},
	            {3, "VO2 max 5x3", "Lift your aerobic ceiling"},
	            {3, "Endurance hour", "Steady zone 2 cadence drills"},
	            {3, "Threshold 2x20", "Lock in longer FTP intervals"},
	            {4, "Sweet spot 3x10", "Tapered sharp threshold tune-up"},
	            {4, "Recovery spin", "Fresh legs for retest"},
	            {4, "Ramp test", "Measure your new FTP"},
	        },
	    },
	    {
	        "climber",
	        "4-Week Alpine Climber",
	        "Built for long mountain passes like Vael and Frostholm: sustained sweet spot, over-unders, and VO2 surges.",
	        4,
	        {
	            {1, "Sweet spot 3x10", "Seated climbing rhythm"},
	            {1, "Endurance hour", "Long steady aerobic base"},
	            {1, "Over-unders", "Handle steep pitch changes"},
	            {2, "VO2 max 5x3", "Punch over steep hairpins"},
	            {2, "Recovery spin", "Active leg recovery"},
	            {2, "Threshold 2x20", "Steady 20-minute pass climbs"},
	            {3, "Over-unders", "Repeated summit surges"},
	            {3, "VO2 max 5x3", "Peak high-altitude power"},
	            {3, "Endurance hour", "Recovery & cadence efficiency"},
	            {4, "Threshold 2x20", "Final alpine simulation"},
	            {4, "Recovery spin", "Taper and freshen up"},
	            {4, "Sprints 6x15s", "Crisp neuromuscular openers"},
	        },
	    },
	    {
	        "gran_fondo",
	        "6-Week Gran Fondo",
	        "Endurance and sweet-spot stamina for 60+ km rides like The Grand Tour without burning matches early.",
	        6,
	        {
	            {1, "Endurance hour", "Zone 2 aerobic foundation"},
	            {1, "Sweet spot 3x10", "Efficient tempo-threshold cruise"},
	            {1, "Recovery spin", "Keep the legs loose"},
	            {2, "Endurance hour", "Steady cadence endurance"},
	            {2, "Over-unders", "Rolling terrain surges"},
	            {2, "Endurance hour", "Back-to-back aerobic volume"},
	            {3, "Sweet spot 3x10", "Sustained climbing economy"},
	            {3, "Recovery spin", "Mid-block recovery"},
	            {3, "Threshold 2x20", "Long steady climbs"},
	            {4, "Endurance hour", "Deload week zone 2"},
	            {4, "Sweet spot 3x10", "Maintain sub-threshold feel"},
	            {4, "Recovery spin", "Absorb training load"},
	            {5, "VO2 max 5x3", "Top-end aerobic boost"},
	            {5, "Endurance hour", "Long aerobic ride"},
	            {5, "Threshold 2x20", "Peak stamina test"},
	            {6, "Sweet spot 3x10", "Final sharpening block"},
	            {6, "Recovery spin", "Taper week spin"},
	            {6, "Sprints 6x15s", "Event-ready leg openers"},
	        },
	    },
	    {
	        "active_base",
	        "3-Week Active Base",
	        "Low-stress consistency builder: three approachable rides a week to establish a solid indoor habit.",
	        3,
	        {
	            {1, "Recovery spin", "Easy 30-minute opener"},
	            {1, "Endurance hour", "Comfortable zone 2 cruise"},
	            {1, "Sweet spot 3x10", "First structured tempo blocks"},
	            {2, "Endurance hour", "Build aerobic efficiency"},
	            {2, "Recovery spin", "Mid-plan recovery"},
	            {2, "Sweet spot 3x10", "Stronger sub-threshold pacing"},
	            {3, "Over-unders", "Introduce threshold surges"},
	            {3, "Endurance hour", "Consolidate aerobic gains"},
	            {3, "Sprints 6x15s", "Finish with snappy sprints"},
	        },
	    },
	};
}

inline const FTrainingPlan* FindPlan(const std::vector<FTrainingPlan>& Plans, const std::string& Id)
{
	for (const FTrainingPlan& P : Plans)
	{
		if (P.Id == Id)
		{
			return &P;
		}
	}
	return nullptr;
}
} // namespace Veloverse
