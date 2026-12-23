"""V50 enumerated preferences."""

from homeassistant.components.select import SelectEntity
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .profile import FAN, FANS, MODE, SETTINGS, SMART, WETNESS

CLEANING_CONTROLS = {MODE, SMART, WETNESS}


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, selects)


def selects(robot):
    if robot.v50:
        yield FanSpeed(robot)
        for key, (_, _, choices) in SETTINGS.items():
            if choices:
                yield Setting(robot, key)


class FanSpeed(MohaEntity, SelectEntity):
    _attr_icon = "mdi:fan"
    _attr_options = FANS

    def __init__(self, robot):
        super().__init__(robot, "fan_speed", "Fan speed", source="suction_code")

    @property
    def current_option(self):
        return self.robot.fan_speed

    async def async_select_option(self, option):
        await self.robot.set(FAN, option)


class Setting(MohaEntity, SelectEntity):
    def __init__(self, robot, key):
        name, label, choices = SETTINGS[key]
        super().__init__(robot, name, label)
        if key not in CLEANING_CONTROLS:
            self._attr_entity_category = EntityCategory.CONFIG
        self.key = key
        self._attr_options = list(choices.values())

    @property
    def current_option(self):
        return self.value

    async def async_select_option(self, option):
        await self.robot.set(self.key, option)
