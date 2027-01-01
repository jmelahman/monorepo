"""Tests for scripts/oc_map.py shared map selection."""

import oc_map
import pytest


def test_defaults_to_l_world(monkeypatch):
    monkeypatch.delenv("OC_MAP", raising=False)
    monkeypatch.delenv("OC_LEVEL", raising=False)
    assert oc_map.resolve_level() == "/Game/World/L_World"
    assert oc_map.resolve_level("") == "/Game/World/L_World"


def test_resolves_env_and_explicit_ids(monkeypatch):
    monkeypatch.setenv("OC_MAP", "coast_test")
    assert oc_map.resolve_level() == "/Game/Coast/L_Coast"
    assert oc_map.resolve_level("HARBOUR_ISLE") == "/Game/World/L_World"
    assert oc_map.resolve_level("inner_sound") == "/Game/World_v2/L_World_v2"


def test_passes_level_paths_and_strips_suffix():
    assert oc_map.resolve_level("/Game/Coast/L_Coast") == "/Game/Coast/L_Coast"
    assert oc_map.resolve_level("/Game/World/L_World.L_World") == "/Game/World/L_World"


def test_rejects_unknown_id():
    with pytest.raises(ValueError, match="unknown map"):
        oc_map.resolve_level("atlantis")


def test_menu_out_defaults():
    assert oc_map.default_menu_out("harbour_isle") == "/workspace/ue/Veloverse/Content/Menu"
    assert (
        oc_map.default_menu_out("central_park")
        == "/workspace/ue/Veloverse/Content/Menu/maps/central_park"
    )
