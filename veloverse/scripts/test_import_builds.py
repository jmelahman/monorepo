"""Importing a level build must never start it: only running the file as the script does."""

import importlib.util
import runpy
import sys
import types
from pathlib import Path
from unittest import mock

import pytest

HERE = Path(__file__).parent


@pytest.fixture
def unreal(monkeypatch):
    """A stand-in for the editor's module, noting what the scripts ask of it."""
    fake = mock.MagicMock()
    monkeypatch.setitem(sys.modules, "unreal", fake)
    monkeypatch.setenv("OC_STAGE", "refused")  # a real run stops at once, before any asset
    monkeypatch.setattr(sys, "path", [str(HERE), *sys.path])
    return fake


def started(fake):
    """Whether a build began: climb_world ticks one, island_world runs it and quits the editor."""
    return fake.register_slate_post_tick_callback.called or fake.SystemLibrary.quit_editor.called


@pytest.mark.parametrize("name", ["climb_world", "island_world"])
def test_importing_starts_nothing(unreal, name):
    spec = importlib.util.spec_from_file_location(name, HERE / f"{name}.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    assert isinstance(module.main, types.FunctionType)
    assert not started(unreal)


@pytest.mark.parametrize("name", ["climb_world", "island_world"])
def test_a_command_that_sets_oc_library_starts_nothing(unreal, name):
    path = str(HERE / f"{name}.py")
    scope = runpy.run_path(path, {"OC_LIBRARY": True}, "__main__")
    assert callable(scope["main"])
    assert not started(unreal)


def test_running_climb_world_builds(unreal):
    runpy.run_path(str(HERE / "climb_world.py"), run_name="__main__")
    assert started(unreal)


def test_running_island_world_builds(unreal):
    with pytest.raises(RuntimeError, match="OC_STAGE=refused"):
        runpy.run_path(str(HERE / "island_world.py"), run_name="__main__")
    assert started(unreal)
