"""The shared world-material builder must work before the night commandlet runs."""

import runpy
import sys
from pathlib import Path
from types import SimpleNamespace


def test_clean_night_materials(monkeypatch):
    saved = {}
    events = []

    class Asset:
        def set_editor_property(self, name, value):
            setattr(self, name, value)

        def get_editor_property(self, name):
            return getattr(self, name)

    def create(name, folder, *_):
        events.append(name)
        mpc = Asset()
        saved[f"{folder}/{name}"] = mpc
        return mpc

    def save(mpc, **_):
        (param,) = mpc.scalar_parameters
        assert (param.parameter_name, param.default_value) == ("Night", 0.0)
        events.append("saved")
        return True

    unreal = SimpleNamespace(
        EditorAssetLibrary=SimpleNamespace(
            does_asset_exist=saved.__contains__, save_loaded_asset=save
        ),
        AssetToolsHelpers=SimpleNamespace(
            get_asset_tools=lambda: SimpleNamespace(create_asset=create)
        ),
        CollectionScalarParameter=Asset,
        MaterialParameterCollection=Asset,
        MaterialParameterCollectionFactoryNew=Asset,
        CustomMaterialOutputType=SimpleNamespace(CMOT_FLOAT3=3),
        load_asset=saved.__getitem__,
    )
    monkeypatch.setitem(sys.modules, "unreal", unreal)
    monkeypatch.setitem(sys.modules, "ue_lib", SimpleNamespace())
    monkeypatch.setattr(sys, "path", sys.path.copy())
    ensure = runpy.run_path(str(Path(__file__).with_name("rebuild_night_mats.py")))[
        "ensure_night_materials"
    ]
    for key, name in (
        ("night_stars_material", "M_NightStars"),
        ("night_aurora_material", "M_NightAurora"),
    ):
        monkeypatch.setitem(
            ensure.__globals__, key, lambda name=name: create(name, "/Game/Coast/Materials")
        )
    assert ensure() is ensure()
    assert events == ["MPC_Night", "saved", "M_NightStars", "M_NightAurora"]
