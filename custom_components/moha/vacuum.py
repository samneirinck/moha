"""Native vacuum state and allowlisted actions."""

from homeassistant.components.vacuum import Segment, StateVacuumEntity, VacuumActivity
from homeassistant.components.vacuum import VacuumEntityFeature as Feature
from homeassistant.core import callback
from homeassistant.exceptions import HomeAssistantError

from .entity import MohaEntity
from .profile import FAN, FANS

PARALLEL_UPDATES = 0


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(
        async_add_entities, lambda r: [Vacuum(r)] if r.vacuum else []
    )


class Vacuum(MohaEntity, StateVacuumEntity):
    def __init__(self, robot):
        super().__init__(robot, "vacuum", None)
        self._attr_supported_features = Feature.STATE | Feature.LOCATE
        if robot.v50:
            self._attr_supported_features |= (
                Feature.START
                | Feature.PAUSE
                | Feature.STOP
                | Feature.RETURN_HOME
                | Feature.FAN_SPEED
                | Feature.SEND_COMMAND
                | Feature.CLEAN_SPOT
            )
            self._attr_fan_speed_list = FANS

    async def async_added_to_hass(self):
        await super().async_added_to_hass()
        if self.robot.floor:
            callbacks = self.robot.listeners["rooms"]
            callbacks.add(self._rooms_changed)
            self.async_on_remove(lambda: callbacks.discard(self._rooms_changed))
            self._rooms_changed()

    @callback
    def _rooms_changed(self):
        rooms = self.robot.floor.rooms
        if rooms:
            self._attr_supported_features |= Feature.CLEAN_AREA
            if (previous := self.last_seen_segments) is not None and {
                s.id: s.name for s in previous
            } != rooms:
                self.async_create_segments_issue()
        else:
            self._attr_supported_features &= ~Feature.CLEAN_AREA
        self.async_write_ha_state()

    @property
    def activity(self):
        return VacuumActivity(self.value) if self.value else None

    @property
    def fan_speed(self):
        return self.robot.fan_speed

    async def async_start(self):
        await self.robot.command("start")

    async def async_pause(self):
        await self.robot.command("pause")

    async def async_stop(self, **kwargs):
        await self.robot.command("stop")

    async def async_return_to_base(self, **kwargs):
        await self.robot.command("return_to_base")

    async def async_locate(self, **kwargs):
        await self.robot.locate()

    async def async_clean_spot(self, **kwargs):
        await self.robot.command("clean_spot")

    async def async_set_fan_speed(self, fan_speed, **kwargs):
        await self.robot.set(FAN, fan_speed)

    async def async_get_segments(self):
        if not self.robot.floor:
            return []
        return [Segment(id=k, name=v) for k, v in self.robot.floor.rooms.items()]

    async def async_clean_segments(self, segment_ids, **kwargs):
        await self.robot.command("clean_segment", {"segments": segment_ids})

    async def async_send_command(self, command, params=None, **kwargs):
        if command not in {
            "request_map",
            "request_saved_map",
            "clean_segment",
            "clean_zone",
            "clean_rooms",
            "request_wifi_map",
            "rename_room",
            "rotate_map",
            "wash_mop",
            "dry_mop",
            "stop_drying",
            "empty_dust",
        }:
            raise HomeAssistantError("Unsupported Moha command")
        await self.robot.command(command, params)
