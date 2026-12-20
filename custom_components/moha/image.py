"""Saved floor plan with fresh robot overlays."""

from homeassistant.components.image import ImageEntity

from .entity import MohaEntity


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities, lambda r: [MapImage(r)] if r.floor else []
    )


class MapImage(MohaEntity, ImageEntity):
    _attr_content_type = "image/png"
    _attr_icon = "mdi:floor-plan"

    def __init__(self, robot):
        ImageEntity.__init__(self, robot.hub.hass)
        MohaEntity.__init__(self, robot, "saved_map", "Saved map")

    @property
    def image_last_updated(self):
        return self.robot.floor.updated

    @property
    def extra_state_attributes(self):
        plan = self.robot.floor.rendered_plan
        if not plan:
            return {}
        return {"map_version": plan.checksum, "rooms": plan.rooms, "angle": plan.angle}

    async def async_image(self):
        return self.robot.floor.image
