"""Concurrency and snapshot semantics shared by native entities."""

import asyncio
import json
from datetime import time
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.components.binary_sensor import BinarySensorDeviceClass
from homeassistant.components.sensor import SensorDeviceClass
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import robot
from custom_components.moha.binary_sensor import binary_sensors
from custom_components.moha.profile import (
    BINARY_SENSORS,
    DND,
    DUST_ENABLE,
    PROPERTIES,
    SILENT_DRY,
    TASK,
    V50,
    VOLUME,
)
from custom_components.moha.sensor import sensors
from custom_components.moha.time import times

from .test_maps import saved


@pytest.fixture
def device(tmp_path):
    hub = SimpleNamespace(
        hass=SimpleNamespace(config=SimpleNamespace(path=lambda *args: tmp_path)),
        publish=AsyncMock(),
        export=False,
        uploads_enabled=False,
    )
    return robot.Robot(hub, "123", V50)


@pytest.mark.asyncio
async def test_station_and_mop_readings(device):
    readings = {entity.source: entity for entity in sensors(device)}
    binary = {entity.source: entity for entity in binary_sensors(device)}
    assert readings["auto_empty_mode"].native_value is None
    assert device.update(DUST_ENABLE, 1)
    assert readings["auto_empty_mode"].native_value == "Enabled"
    assert device.update(DUST_ENABLE, 0)
    assert readings["auto_empty_mode"].native_value == "Disabled or limited"
    assert device.update(DUST_ENABLE, 99)
    assert readings["auto_empty_mode"].native_value == "Unrecognized (99)"

    assert binary["silent_drying"].is_on is None
    assert device.update(SILENT_DRY, "1")
    assert binary["silent_drying"].is_on is True
    assert not device.update(SILENT_DRY, 2)
    assert device.update(SILENT_DRY, False)
    assert binary["silent_drying"].is_on is False

    assert device.update((18, 1), 75)
    assert not device.update((18, 1), 101)
    assert device.update((18, 2), 60)
    assert readings["mop_pad_life"].native_value == 75
    assert readings["mop_pad_hours"].native_value == 60
    assert readings["mop_pad_hours"].native_unit_of_measurement == "h"
    for key in (DUST_ENABLE, *BINARY_SENSORS, (18, 1), (18, 2), (31, 1), (31, 2)):
        with pytest.raises(HomeAssistantError, match="Unsupported setting"):
            await device.set(key, 1)
    device.hub.publish.assert_not_awaited()


def test_additional_reports(device):
    readings = {entity.source: entity for entity in sensors(device)}
    binary = {
        entity.unique_id.removeprefix("moha_mova_123_"): entity
        for entity in binary_sensors(device)
    }
    for key, name in (
        ((4, 11), "resume_cleaning_enabled"),
        ((4, 33), "carpet_detection_enabled"),
        ((4, 34), "automatic_mop_washing_enabled"),
        ((4, 45), "auto_mount_mop_enabled"),
    ):
        assert binary[name].is_on is None
        assert device.update(key, 1)
        assert binary[name].is_on is True
        assert device.update(key, "0")
        assert binary[name].is_on is False
        assert not device.update(key, 2)

    for key, name, normal, problem in (
        ((27, 1), "clean_water_problem", 3, 2),
        ((27, 2), "dirty_water_problem", 0, 1),
        ((27, 3), "dust_bag_problem", 0, 2),
        ((27, 4), "detergent_problem", 0, 4),
    ):
        indicator = binary[name]
        assert indicator.device_class == BinarySensorDeviceClass.PROBLEM
        assert indicator.is_on is None
        assert device.update(key, normal)
        assert indicator.is_on is False
        assert device.update(key, problem)
        assert indicator.is_on is True
        assert device.update(key, 99)
        assert indicator.is_on is None

    charging = binary["battery_charging"]
    assert charging.device_class == BinarySensorDeviceClass.BATTERY_CHARGING
    assert device.update((3, 2), 1)
    assert charging.is_on is True
    assert device.update((3, 2), 5)
    assert charging.is_on is False

    for key, name, value, unit in (
        ((31, 1), "scale_inhibitor_days", 1089, "d"),
        ((27, 17), "bag_drying_time_left", 10798, "s"),
    ):
        assert device.update(key, value)
        assert readings[name].native_value == value
        assert readings[name].native_unit_of_measurement == unit
        assert readings[name].device_class == SensorDeviceClass.DURATION
    assert device.update((31, 2), 99)
    assert not device.update((31, 2), 101)
    assert readings["scale_inhibitor_life"].native_value == 99


@pytest.mark.asyncio
async def test_edit_first_dnd_period(device):
    device.hub.connected = True
    first = {"id": 1, "st": "21:00", "et": "08:00", "en": False, "wk": 127}
    second = first | {"id": 2, "st": "09:00", "et": "10:00"}
    start, end = times(device)
    assert not start.available and not end.available
    assert device.update(DND, [first, second])
    assert start.available and end.available
    assert (start.native_value, end.native_value) == (time(21), time(8))

    # A fresh read may contain newer settings than the entity cache.
    fresh = first | {"en": True, "wk": 31}
    device.rpc.read = AsyncMock(return_value={DND: [fresh, second], TASK: 0})
    device.rpc.write = AsyncMock(side_effect=lambda key, value: value)
    await start.async_set_value(time(22, 30))
    key, payload = device.rpc.write.await_args.args
    assert key == DND
    assert json.loads(payload) == [fresh | {"st": "22:30"}, second]
    assert start.native_value == time(22, 30)
    assert end.native_value == time(8)
    assert device.values["dnd"] is True

    device.rpc.write.reset_mock()
    with pytest.raises(HomeAssistantError, match="must differ"):
        await end.async_set_value(time(21))
    with pytest.raises(HomeAssistantError, match="whole minutes"):
        await end.async_set_value(time(23, 15, 30))
    device.rpc.read.return_value = {DND: [fresh, second], TASK: 1}
    with pytest.raises(HomeAssistantError, match="current task"):
        await end.async_set_value(time(7))
    device.rpc.read.return_value = {DND: [], TASK: 0}
    with pytest.raises(HomeAssistantError, match="Create a Do Not Disturb period"):
        await end.async_set_value(time(7))
    device.rpc.write.assert_not_awaited()

    device.rpc.read.return_value = {DND: [fresh, second], TASK: 0}
    device.rpc.write.side_effect = None
    device.rpc.write.return_value = [fresh, second]
    with pytest.raises(
        HomeAssistantError, match="did not confirm the requested DND time"
    ):
        await end.async_set_value(time(7))
    assert end.native_value == time(8)
    assert device.update(DND, "[]")
    assert not start.available and not end.available
    assert device.values["dnd"] is None


@pytest.mark.asyncio
async def test_bootstrap(device, monkeypatch):
    monkeypatch.setattr(robot, "STARTUP_DELAY", 0)
    requested = []

    async def read(keys):
        assert len(keys) <= 12
        requested.extend(keys)
        if (3, 1) in keys:
            device.update((3, 1), 84)
            return {(3, 1): 50, (2, 1): 2}
        return {}

    device.rpc.read = read
    await device._snapshot()
    assert requested == list(PROPERTIES)
    assert device.values["battery"] == 84 and device.values["vacuum"] == "idle"


@pytest.mark.asyncio
async def test_reconnect_retries_snapshot_and_republishes_unchanged_telemetry(
    device, monkeypatch
):
    monkeypatch.setattr(robot, "STARTUP_DELAY", 0)
    monkeypatch.setattr(robot, "SNAPSHOT_RETRY_DELAY", 0)
    device.hub.spawn = asyncio.create_task
    device.hub.discovery_prefix = "homeassistant"
    device.hub.export = True
    device.values.update(battery=80, vacuum="docked")
    requested = []

    async def read(keys):
        requested.append(keys)
        if len(requested) == 1:
            raise HomeAssistantError("Robot has not reconnected yet")
        return {
            key: value
            for key, value in {(2, 1): 6, (3, 1): 80, VOLUME: 65}.items()
            if key in keys
        }

    device.rpc.read = read
    device.connection(True)
    await device.snapshot
    await asyncio.sleep(0)
    assert not device.snapshot_incomplete
    assert requested[0] == requested[1]
    assert [key for batch in requested[1:] for key in batch] == list(PROPERTIES)
    assert device.values["volume"] == 65
    published = {
        call.args[0]: call.args[1] for call in device.hub.publish.await_args_list
    }
    assert published["moha-map/123/state"] == '{"state":"docked"}'
    assert published["moha-map/123/BatteryStateAttribute/level"] == "80"
    assert "homeassistant/vacuum/moha_map_123/config" in published
    assert all(call.kwargs["retain"] for call in device.hub.publish.await_args_list)


@pytest.mark.asyncio
@pytest.mark.parametrize("local_map", [False, True])
async def test_startup_map_with_incomplete_snapshot(device, monkeypatch, local_map):
    monkeypatch.setattr(robot, "STARTUP_DELAY", 0)
    monkeypatch.setattr(robot, "SNAPSHOT_RETRY_DELAY", 0)

    async def executor(fn, *args):
        return fn(*args)

    device.hub.hass.async_add_executor_job = executor
    device.hub.uploads_enabled = True
    device.hub.uploads = SimpleNamespace(origin=lambda: "http://ha.local:8123")
    device.rpc.read = AsyncMock(side_effect=HomeAssistantError("No reply"))
    device.rpc.action = AsyncMock(return_value={"code": 0})
    if local_map:
        (device.floor.directory / "9").write_bytes(saved())

    await device._snapshot()

    assert device.snapshot_incomplete
    assert device.rpc.read.await_count == robot.SNAPSHOT_ATTEMPTS
    if local_map:
        assert device.floor.rooms == {"1": "Study", "2": "Kitchen"}
        device.rpc.action.assert_not_awaited()
    else:
        device.rpc.action.assert_awaited_once_with(6, 1, {2: '{"frame_type":"T"}'})


@pytest.mark.asyncio
async def test_stop_overrides_dock_no_queued_start(device):
    done = asyncio.Event()
    calls = []

    async def action(siid, aiid):
        calls.append((siid, aiid))
        await done.wait()

    device.rpc.action = action
    tasks = []
    for name in ("start", "pause", "return_to_base", "stop"):
        tasks.append(asyncio.create_task(device.command(name)))
        await asyncio.sleep(0)
    with pytest.raises(HomeAssistantError):
        await device.command("start")
    done.set()
    await asyncio.gather(*tasks)
    assert calls == [(2, 1), (4, 2)]


@pytest.mark.asyncio
async def test_coalesce_volume(device):
    writes = []
    done = asyncio.Event()

    async def write(key, value):
        writes.append((key, value))
        await done.wait()
        return value

    device.rpc.write = write
    calls = []
    for value in (10, 20, 30):
        calls.append(asyncio.create_task(device.set(VOLUME, value)))
        await asyncio.sleep(0)
    done.set()
    await asyncio.gather(*calls)
    assert writes == [(VOLUME, 10), (VOLUME, 30)]
    assert device.values["volume"] == 30
