"""Locate, map refresh and guarded station controls."""

from homeassistant.components.button import ButtonDeviceClass, ButtonEntity

from .entity import MohaEntity


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, buttons)


def buttons(robot):
    if robot.vacuum:
        yield Find(robot, "find_robot", "Find robot")
    if robot.v50:
        if robot.hub.uploads_enabled:
            yield Refresh(robot, "refresh_map", "Refresh saved map")
        for command, name, icon in (
            ("wash_mop", "Wash mop pads", "mdi:water"),
            ("dry_mop", "Dry mop pads", "mdi:weather-windy"),
            ("stop_drying", "Stop mop drying", "mdi:stop"),
            ("empty_dust", "Empty dust bin", "mdi:delete-empty"),
        ):
            yield Station(robot, command, name, icon)


class Find(MohaEntity, ButtonEntity):
    _attr_device_class = ButtonDeviceClass.IDENTIFY

    async def async_press(self):
        await self.robot.locate()


class Refresh(MohaEntity, ButtonEntity):
    _attr_icon = "mdi:map-sync"

    async def async_press(self):
        await self.robot.command("request_saved_map")


class Station(MohaEntity, ButtonEntity):
    def __init__(self, robot, command, name, icon):
        super().__init__(robot, command, name)
        self._attr_icon = icon

    async def async_press(self):
        await self.robot.command(self.source)
