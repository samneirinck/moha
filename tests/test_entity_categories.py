"""Keep the Home Assistant device page focused on everyday controls and status."""

from types import SimpleNamespace

from homeassistant.const import EntityCategory

from custom_components.moha.number import Volume
from custom_components.moha.profile import DND, V50
from custom_components.moha.select import selects
from custom_components.moha.sensor import sensors
from custom_components.moha.switch import Setting


def test_v50_device_page_categories():
    robot = SimpleNamespace(did="123", model=V50, vacuum=True, v50=True, values={})
    entities = {
        entity.unique_id.removeprefix("moha_mova_123_"): entity.entity_category
        for entity in (
            *selects(robot),
            *sensors(robot),
            Setting(robot, DND),
            Volume(robot, "speaker_volume", "Speaker volume", source="volume"),
        )
    }

    for key in (
        "fan_speed",
        "cleaning_mode",
        "cleangenius",
        "mop_wetness",
        "battery",
        "fault_code",
        "cleaning_progress",
        "dock_status",
        "clean_tank_status",
    ):
        assert entities[key] is None
    for key in ("dnd", "speaker_volume", "battery_charge_limit", "drying_time"):
        assert entities[key] == EntityCategory.CONFIG
    for key in (
        "firmware",
        "volume",
        "suction_code",
        "main_brush_life",
        "cleaning_count",
    ):
        assert entities[key] == EntityCategory.DIAGNOSTIC
