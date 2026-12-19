"""Concurrency and snapshot semantics shared by native entities."""

import asyncio
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import robot
from custom_components.moha.profile import PROPERTIES, V50, VOLUME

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
@pytest.mark.parametrize("local_map", [False, True])
async def test_startup_map_with_incomplete_snapshot(device, monkeypatch, local_map):
    monkeypatch.setattr(robot, "STARTUP_DELAY", 0)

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
