"""Mop pad attachment."""

from homeassistant.components.binary_sensor import BinarySensorEntity

from .entity import MohaEntity


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities,
        lambda r: [Pad(r, "mop_pad_attached", "Mop pad attached")] if r.v50 else [],
    )


class Pad(MohaEntity, BinarySensorEntity):
    @property
    def is_on(self):
        return self.value
