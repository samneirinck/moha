"""V50 on/off readings."""

from homeassistant.components.binary_sensor import (
    BinarySensorDeviceClass,
    BinarySensorEntity,
)
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .profile import BINARY_SENSORS, MOP_PAD_ATTACHED

# Decode only known codes; an unknown tank or bag status is not a clear alert.
DOCK_PROBLEMS = {
    "clean_tank_status": (
        "clean_water_problem",
        "Clean water tank needs attention",
        {0: False, 1: True, 2: True, 3: False},
    ),
    "dirty_tank_status": (
        "dirty_water_problem",
        "Dirty water tank needs attention",
        {0: False, 1: True},
    ),
    "dust_bag_status": (
        "dust_bag_problem",
        "Dust bag needs attention",
        {0: False, 1: True, 2: True},
    ),
    "detergent_status": (
        "detergent_problem",
        "Detergent needs attention",
        {0: False, 1: True, 2: True, 3: True, 4: True},
    ),
}
CHARGING = {
    "charging": True,
    "not_charging": False,
    "charging_completed": False,
    "returning_to_charge": False,
}


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, binary_sensors)


def binary_sensors(robot):
    if robot.v50:
        for key, (source, name, _) in BINARY_SENSORS.items():
            yield Reading(robot, source, name, diagnostic=key != MOP_PAD_ATTACHED)
        for source, (key, name, states) in DOCK_PROBLEMS.items():
            yield Indicator(
                robot, key, name, source, states, BinarySensorDeviceClass.PROBLEM
            )
        yield Indicator(
            robot,
            "battery_charging",
            "Battery charging",
            "charging_status",
            CHARGING,
            BinarySensorDeviceClass.BATTERY_CHARGING,
        )


class Reading(MohaEntity, BinarySensorEntity):
    def __init__(self, robot, source, name, *, diagnostic):
        super().__init__(robot, source, name)
        if diagnostic:
            self._attr_entity_category = EntityCategory.DIAGNOSTIC

    @property
    def is_on(self):
        return self.value


class Indicator(MohaEntity, BinarySensorEntity):
    def __init__(self, robot, key, name, source, states, device_class):
        super().__init__(robot, key, name, source=source)
        self.states = states
        self._attr_device_class = device_class

    @property
    def is_on(self):
        return self.states.get(self.value)
