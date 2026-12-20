"""Automatic dashboard module registration with either setup order."""

import json
from pathlib import Path
from unittest.mock import AsyncMock, Mock

import pytest
from homeassistant import core, loader
from homeassistant.components.frontend import DATA_EXTRA_MODULE_URL, UrlManager
from homeassistant.const import EVENT_COMPONENT_LOADED

from custom_components import moha


@pytest.mark.asyncio
@pytest.mark.parametrize("frontend_first", [True, False])
async def test_card_registration(tmp_path, frontend_first):
    (tmp_path / "custom_components").symlink_to(Path("custom_components").resolve())
    hass = core.HomeAssistant(str(tmp_path))
    loader.async_setup(hass)
    hass.http = Mock(async_register_static_paths=AsyncMock())
    on_change = Mock()

    def load_frontend():
        hass.data[DATA_EXTRA_MODULE_URL] = UrlManager(on_change, [])
        hass.config.components.add("frontend")
        hass.bus.async_fire(EVENT_COMPONENT_LOADED, {"component": "frontend"})

    if frontend_first:
        load_frontend()
    assert await moha.async_setup(hass, {})
    if not frontend_first:
        on_change.assert_not_called()
        load_frontend()
    await hass.async_block_till_done()

    version = json.loads(Path(moha.__file__).with_name("manifest.json").read_text())[
        "version"
    ]
    url = f"/moha/{version}/moha-card.js"
    on_change.assert_called_once_with("added", url)
    assert hass.data[DATA_EXTRA_MODULE_URL].urls == {url}
    paths = hass.http.async_register_static_paths.await_args.args[0]
    registered = {p.url_path: Path(p.path) for p in paths}
    for script in ("moha-card.js", "moha-floor.js"):
        assert registered[f"/moha/{version}/{script}"] == registered[f"/moha/{script}"]
        assert registered[f"/moha/{script}"].is_file()
