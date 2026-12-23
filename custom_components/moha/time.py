"""Start and end times for the first existing V50 Do Not Disturb period."""

from homeassistant.components.time import TimeEntity
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .profile import DND, DND_TIME_FIELDS


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, times)


def times(robot):
    if robot.v50:
        yield DndTime(robot, "st", "DND start")
        yield DndTime(robot, "et", "DND end")


class DndTime(MohaEntity, TimeEntity):
    _attr_entity_category = EntityCategory.CONFIG

    def __init__(self, robot, field, name):
        super().__init__(robot, DND_TIME_FIELDS[field], name)
        self.field = field

    @property
    def available(self):
        return super().available and self.value is not None

    @property
    def native_value(self):
        return self.value

    async def async_set_value(self, value):
        await self.robot.set(DND, value, dnd_field=self.field)
