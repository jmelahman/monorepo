"""Rebuilds MPC_Ride, M_Rain (2-layer parallax streaks + Frostholm snow flurries), and the
wet-road materials (M_ClimbRoad, M_ClimbPath, M_Trail, M_CityAsphalt with flat mirror puddles
and animated raindrop ripples) in place without rebuilding L_World.

Run via: bash scripts/ue_run.sh rebuild_rain_mats.py /workspace/ue/out/qa/rain_mats.log
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import climb_world
import make_coast
import unreal


def main():
    make_coast.ride_collection()
    make_coast.rain_material()
    climb_world.road_material()
    climb_world.path_material()
    climb_world.trail_material()
    climb_world.city_asphalt_material()
    climb_world.fence_mesh_material()
    climb_world.lamp_glass("M_LampBulb", (9.0, 6.0, 2.4))
    unreal.log("RAIN_MATS done")


if __name__ == "__main__":
    main()
