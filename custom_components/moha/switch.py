"""V50 boolean preferences."""

from homeassistant.components.switch import SwitchEntity
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .profile import SETTINGS


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities,
        lambda r: (
            [Setting(r, k) for k, (_, _, choices) in SETTINGS.items() if not choices]
            if r.v50
            else []
        ),
    )


class Setting(MohaEntity, SwitchEntity):
    _attr_entity_category = EntityCategory.CONFIG

    def __init__(self, robot, key):
        super().__init__(robot, *SETTINGS[key][:2])
        self.key = key

    @property
    def is_on(self):
        return self.value

    async def async_turn_on(self, **kwargs):
        await self.robot.set(self.key, True)

    async def async_turn_off(self, **kwargs):
        await self.robot.set(self.key, False)
