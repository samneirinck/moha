"""Common device identity and push-only lifecycle for native Moha entities."""

from homeassistant.helpers.device_registry import DeviceInfo
from homeassistant.helpers.entity import Entity

from .profile import DOMAIN, V50
from .robot import Robot


class MohaEntity(Entity):
    _attr_has_entity_name = True
    _attr_should_poll = False

    def __init__(self, robot: Robot, key: str, name: str | None, *, source=None):
        self.robot = robot
        self.source = source or key
        self._attr_unique_id = f"moha_mova_{robot.did}_{key}"
        self._attr_name = name
        model = "MOVA V50 Ultra" if robot.model == V50 else robot.model
        self._attr_device_info = DeviceInfo(
            identifiers={(DOMAIN, robot.did)},
            name=f"{model} {robot.did}",
            manufacturer="Dreame" if robot.model.startswith("dreame.") else "MOVA",
            model=robot.model,
            sw_version=robot.values.get("firmware"),
        )

    @property
    def available(self):
        return self.robot.available

    @property
    def value(self):
        return self.robot.values.get(self.source)

    async def async_added_to_hass(self):
        await super().async_added_to_hass()
        callbacks = self.robot.listeners[self.source]
        callbacks.add(self.async_write_ha_state)
        self.async_on_remove(lambda: callbacks.discard(self.async_write_ha_state))
