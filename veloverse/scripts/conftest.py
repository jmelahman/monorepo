"""Shared pytest fixtures for tests that read the generated world files."""

import json
from pathlib import Path

import pytest


@pytest.fixture(scope="session")
def load_features_json():
    """Return a loader that parses each world's features.json at most once per test session."""
    cache = {}

    def _load(src):
        key = str(Path(src).resolve())
        if key not in cache:
            with open(Path(src) / "features.json") as f:
                cache[key] = json.load(f)
        return cache[key]

    return _load
