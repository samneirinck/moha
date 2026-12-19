"""Use the Marketplace's own checks on the files it installs."""

import json
from pathlib import Path

from homeassistant.components.marketplace.repositories.integration import (
    _check_loadable_manifest,
)
from homeassistant.components.marketplace.utils.validate import (
    REPOSITORY_MANIFEST_VALUES,
)


def test_marketplace_package():
    root = Path(__file__).resolve().parents[1]
    component = root / "custom_components" / "moha"
    _check_loadable_manifest(component, "moha")
    hacs = json.loads((root / "hacs.json").read_text())
    for name, value in hacs.items():
        REPOSITORY_MANIFEST_VALUES[name](value)
    manifest = json.loads((component / "manifest.json").read_text())
    assert manifest["config_flow"] and manifest["name"] == hacs["name"]
    assert "mqtt" in manifest["dependencies"] and "/pair/+/#" in manifest["mqtt"]
    assert (component / "brand/icon.png").is_file()
    translated = json.loads((component / "translations/en.json").read_text())
    for step in translated["config"]["step"]:
        assert f"async_step_{step}" in (component / "config_flow.py").read_text()
