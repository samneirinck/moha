"""Robot status and maintenance readings."""

from homeassistant.components.sensor import (
    SensorDeviceClass,
    SensorEntity,
    SensorStateClass,
)
from homeassistant.const import EntityCategory

from .entity import MohaEntity
from .labels import LABELS
from .profile import BASE, SENSORS

# Keep current cleaning and actionable robot/dock status on the main device page.
PRIMARY_READINGS = {
    "battery",
    "charging_status",
    "fault_code",
    "cleaning_time",
    "cleaned_area",
    "cleaning_progress",
    "dock_status",
    "clean_tank_status",
    "dirty_tank_status",
    "dust_bag_status",
    "detergent_status",
}


async def async_setup_entry(hass, entry, async_add_entities):
    entry.runtime_data.register(async_add_entities, sensors)


def sensors(robot):
    yield Reading(robot, "firmware", "Firmware", "")
    if robot.vacuum:
        for key, name, unit in BASE.values():
            if key != "vacuum":
                yield Reading(robot, key, name, unit)
    if robot.v50:
        for key, name, unit in SENSORS.values():
            yield Reading(robot, key, name, unit)


class Reading(MohaEntity, SensorEntity):
    def __init__(self, robot, key, name, unit):
        self.labels = LABELS.get(key) if robot.v50 else None
        super().__init__(
            robot, key, name.removesuffix(" code") if self.labels else name
        )
        if key not in PRIMARY_READINGS:
            self._attr_entity_category = EntityCategory.DIAGNOSTIC
        if unit == "timestamp":
            self._attr_device_class = SensorDeviceClass.TIMESTAMP
        elif unit:
            self._attr_native_unit_of_measurement = unit
            self._attr_state_class = SensorStateClass.MEASUREMENT
            if unit in ("s", "min", "h", "d"):
                self._attr_device_class = SensorDeviceClass.DURATION
            elif key == "battery":
                self._attr_device_class = SensorDeviceClass.BATTERY

    @property
    def native_value(self):
        if not self.labels or self.value is None:
            return self.value
        codes = str(self.value).split(",")
        text = self.labels.get(int(codes[0]), f"Unrecognized ({codes[0]})")
        return text + (f" (+{len(codes) - 1} more)" if len(codes) > 1 else "")

    @property
    def extra_state_attributes(self):
        if self.labels and self.value is not None:
            return {"raw_code": str(self.value)}
        return None
