"""Locate and refresh controls."""

from homeassistant.components.button import ButtonDeviceClass, ButtonEntity

from .entity import MohaEntity


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, buttons)


def buttons(robot):
    if robot.vacuum:
        yield Find(robot, "find_robot", "Find robot")
    if robot.v50 and robot.hub.uploads_enabled:
        yield Refresh(robot, "refresh_map", "Refresh saved map")


class Find(MohaEntity, ButtonEntity):
    _attr_device_class = ButtonDeviceClass.IDENTIFY

    async def async_press(self):
        await self.robot.locate()


class Refresh(MohaEntity, ButtonEntity):
    _attr_icon = "mdi:map-sync"

    async def async_press(self):
        await self.robot.command("request_saved_map")
