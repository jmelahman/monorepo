"""The host folder that holds the Unreal checkout (vv binds it at /workspace/ue).

The same rule as scripts/cache_dir.sh, which explains it; test_move_cache.py holds them together.
"""

import os

OLD = "opencycle"
NEW = "veloverse"


def ue_dir(home=None):
    """~/.cache/opencycle until it is moved, then ~/.cache/veloverse."""
    base = os.path.join(home or os.path.expanduser("~"), ".cache")
    old, new = os.path.join(base, OLD), os.path.join(base, NEW)
    if os.path.isdir(old) and not (os.path.exists(new) and os.path.samefile(old, new)):
        return old
    return new
