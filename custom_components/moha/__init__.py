"""Local MOVA and Dreame robots via Home Assistant MQTT."""

from pathlib import Path

from homeassistant.components import mqtt
from homeassistant.components.http import StaticPathConfig
from homeassistant.config_entries import ConfigEntry
from homeassistant.const import Platform
from homeassistant.core import HomeAssistant
from homeassistant.exceptions import ConfigEntryError, ConfigEntryNotReady
from homeassistant.helpers import config_validation as cv

from .hub import Hub, broker_key, clear_exports
from .profile import DOMAIN
from .scene import SceneView
from .uploads import UploadView

CONFIG_SCHEMA = cv.config_entry_only_config_schema(DOMAIN)
PLATFORMS = (
    Platform.VACUUM,
    Platform.SENSOR,
    Platform.BUTTON,
    Platform.NUMBER,
    Platform.SWITCH,
    Platform.SELECT,
    Platform.IMAGE,
    Platform.BINARY_SENSOR,
)
type MohaEntry = ConfigEntry[Hub]


async def async_setup(hass: HomeAssistant, config):
    await hass.http.async_register_static_paths(
        [
            StaticPathConfig(
                f"/moha/{name}", str(Path(__file__).with_name(name)), False
            )
            for name in ("moha-card.js", "moha-floor.js")
        ]
    )
    hass.http.register_view(SceneView())
    view = hass.data[DOMAIN] = UploadView(hass)
    hass.http.register_view(view)
    return True


async def async_setup_entry(hass: HomeAssistant, entry: MohaEntry):
    if not await mqtt.async_wait_for_mqtt_client(hass):
        raise ConfigEntryNotReady("Configure the MQTT integration first")
    if entry.data["broker"] != broker_key(hass):
        raise ConfigEntryError(
            "MQTT broker changed. Remove and add Moha again to discover robots on this broker"
        )
    entry.runtime_data = Hub(hass, entry)
    await entry.runtime_data.start()
    await hass.config_entries.async_forward_entry_setups(entry, PLATFORMS)


async def async_unload_entry(hass: HomeAssistant, entry: MohaEntry):
    await hass.config_entries.async_unload_platforms_or_raise(entry, PLATFORMS)
    if entry.runtime_data.export and not entry.options.get("valetudo"):
        entry.runtime_data.export = False
        await clear_exports(hass, entry)


async def async_remove_entry(hass: HomeAssistant, entry: MohaEntry):
    if entry.options.get("valetudo"):
        await clear_exports(hass, entry)
