"""V50 enumerated preferences."""

from homeassistant.components.select import SelectEntity
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .profile import SETTINGS


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities,
        lambda r: (
            [Setting(r, k) for k, (_, _, choices) in SETTINGS.items() if choices]
            if r.v50
            else []
        ),
    )


class Setting(MohaEntity, SelectEntity):
    _attr_entity_category = EntityCategory.CONFIG

    def __init__(self, robot, key):
        name, label, choices = SETTINGS[key]
        super().__init__(robot, name, label)
        self.key = key
        self._attr_options = list(choices.values())

    @property
    def current_option(self):
        return self.value

    async def async_select_option(self, option):
        await self.robot.set(self.key, option)
