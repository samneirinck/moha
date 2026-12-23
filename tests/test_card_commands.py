"""V50 card commands, rendered geometry and safety checks."""

import json
from dataclasses import replace
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import maps
from custom_components.moha.button import buttons
from custom_components.moha.image import MapImage
from custom_components.moha.profile import V50
from custom_components.moha.robot import Robot

from .test_maps import saved


@pytest.fixture
def robot(tmp_path):
    hub = SimpleNamespace(
        hass=SimpleNamespace(config=SimpleNamespace(path=lambda *args: tmp_path)),
        publish=AsyncMock(),
        uploads_enabled=False,
        export=False,
    )
    device = Robot(hub, "123", V50)
    plan = maps.saved_map(saved())
    device.floor.plan = replace(
        plan, frame=replace(plan.frame, grid=1000, left=-2000, top=-1000)
    )
    device.rpc.read = AsyncMock(
        return_value={
            (6, 8): {"md5": plan.checksum},
            (2, 1): 6,
            (4, 25): 0,
            (4, 7): 0,
            (4, 4): 2,
            (28, 1): 16,
            (15, 5): 0,
            (15, 3): 1,
            (4, 53): 0,
        }
    )
    device.rpc.action = AsyncMock(return_value={})
    return device


@pytest.mark.parametrize("angle", [0, 90, 180, 270])
def test_image_coordinates(angle):
    plan = maps.saved_map(saved(angle))
    for u, v in [(0, 0), (2000, 8000), (10000, 10000)]:
        x, y = plan.project(plan.unproject(u, v))
        assert (x, y) == (u * plan.cells.width / 200, v * plan.cells.height / 200)


@pytest.mark.asyncio
async def test_zones(robot):
    version = robot.floor.plan.checksum
    params = {"map_version": version, "zones": [[7500, 10000, 2500, 0]]}
    await robot.command("clean_zone", params)
    robot.rpc.action.assert_awaited_once_with(
        4, 1, {1: 19, 10: '{"areas":[[-2000,-500,1000,500,1,2,2]]}'}
    )
    robot.rpc.action.reset_mock()
    for zones in (
        [],
        [[0, 0, 1, 1]],
        [[0, 0, 11000, 9000]],
        [[0, False, 9000, 9000]],
        params["zones"] * 6,
    ):
        with pytest.raises(HomeAssistantError):
            await robot.command("clean_zone", params | {"zones": zones})
    with pytest.raises(HomeAssistantError):
        await robot.command("clean_zone", params | {"map_version": "old"})
    robot.rpc.read.return_value[4, 7] = 1
    with pytest.raises(HomeAssistantError):
        await robot.command("clean_zone", params)
    robot.rpc.action.assert_not_called()


@pytest.mark.asyncio
async def test_map_edits(robot):
    plan = robot.floor.plan
    image = SimpleNamespace(robot=robot)
    assert MapImage.extra_state_attributes.fget(image) == {}
    robot.floor.rendered_plan = plan
    attrs = MapImage.extra_state_attributes.fget(image)
    assert attrs == {"map_version": plan.checksum, "angle": 90, "rooms": plan.rooms}
    params = {"map_version": plan.checksum}
    await robot.command("rotate_map", params | {"angle": 180})
    robot.rpc.action.assert_awaited_once_with(6, 2, {4: '{"smra":{"5":{"ra":180}}}'})
    rename = params | {"segment": "1", "name": "Den"}
    await robot.command("rename_room", rename)
    assert json.loads(robot.rpc.action.await_args.args[2][4]) == {
        "nsr": {"1": {"type": 0, "index": 0, "name": "RGVu"}},
        "mapid": 5,
    }
    robot.rpc.action.reset_mock()
    for patch in (
        {"segment": 12},
        {"name": " "},
        {"name": "\n"},
        {"name": "é" * 17},
        {"extra": 1},
    ):
        with pytest.raises(HomeAssistantError):
            await robot.command("rename_room", rename | patch)
    with pytest.raises(HomeAssistantError):
        await robot.command("rotate_map", params | {"angle": 45})
    robot.rpc.read.return_value[6, 8] = {"md5": "changed"}
    with pytest.raises(HomeAssistantError):
        await robot.command("rename_room", rename)
    robot.rpc.action.assert_not_called()


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("name", "args"),
    [
        ("wash_mop", (4, 4, {10: "2,1"})),
        ("dry_mop", (4, 4, {10: "3,1"})),
        ("stop_drying", (4, 4, {10: "3,0"})),
        ("empty_dust", (15, 1)),
    ],
)
async def test_station(robot, name, args):
    if name == "stop_drying":
        robot.rpc.read.return_value[4, 25] = 2
    station_button = next(button for button in buttons(robot) if button.source == name)
    await station_button.async_press()
    robot.rpc.action.assert_awaited_once_with(*args)
    robot.rpc.action.reset_mock()
    robot.rpc.read.return_value[4, 25] = 1
    with pytest.raises(HomeAssistantError):
        await station_button.async_press()
    robot.rpc.read.return_value = {}
    with pytest.raises(HomeAssistantError):
        await robot.command(name)
    robot.rpc.action.assert_not_called()


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("name", "key", "value"),
    [
        ("empty_dust", (15, 3), 2),
        ("empty_dust", (15, 5), 2),
        ("wash_mop", (4, 53), 1),
        ("dry_mop", (2, 1), 2),
        ("dry_mop", (4, 7), 3),
    ],
)
async def test_block_station(robot, name, key, value):
    robot.rpc.read.return_value[key] = value
    with pytest.raises(HomeAssistantError):
        await robot.command(name)
    robot.rpc.action.assert_not_called()


def test_reported_progress(robot):
    assert robot.update((4, 63), 76)
    assert not robot.update((4, 63), 101)
    assert robot.values["cleaning_progress"] == 76
