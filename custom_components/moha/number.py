"""Confirmed speaker volume, separate from the reading."""

from homeassistant.components.number import NumberEntity, NumberMode
from homeassistant.const import EntityCategory
from homeassistant.exceptions import HomeAssistantError

from .entity import MohaEntity
from .profile import VOLUME


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities,
        lambda r: (
            [Volume(r, "speaker_volume", "Speaker volume", source="volume")]
            if r.v50
            else []
        ),
    )


class Volume(MohaEntity, NumberEntity):
    _attr_entity_category = EntityCategory.CONFIG
    _attr_native_min_value = 1
    _attr_native_max_value = 100
    _attr_native_step = 1
    _attr_native_unit_of_measurement = "%"
    _attr_mode = NumberMode.SLIDER
    _attr_icon = "mdi:volume-high"

    @property
    def native_value(self):
        return self.value

    async def async_set_native_value(self, value):
        if not float(value).is_integer():
            raise HomeAssistantError("Use a whole percentage")
        await self.robot.set(VOLUME, int(value))
