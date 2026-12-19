"""Synthetic floor plan, live position, trail, Valetudo and guarded movement."""

import json
import struct
import time
import zlib
from base64 import b64encode
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import maps, valetudo
from custom_components.moha.floor import Floor, parse_rooms


def frame(kind=b"I", seq=1, **meta):
    w, h = (3, 2) if kind == b"I" else (0, 0)
    header = struct.pack(
        "<HHchhhhhhHHHhh", 5, seq, kind, 25, 25, 45, 0, 0, 0, 50, w, h, 0, 0
    )
    pixels = bytes([1, 1, 2, 128, 2, 0]) if w else b""
    return b64encode(
        zlib.compress(header + pixels + json.dumps(meta).encode())
    ).decode()


def saved(angle=90):
    encoded = frame(
        seg_inf={
            "1": {"name": "U3R1ZHk=", "material": 1, "direction": 0},
            "2": {"type": 4},
        },
        charger=[10, 20],
        vw={"rect": [[0, 0, 50, 50]], "line": [[10, 20, 20, 30]]},
    )
    return json.dumps(
        {"curr_id": "5", "mapstr": [{"map": encoded, "angle": angle}]}
    ).encode()


def test_native_and_export():
    plan = maps.saved_map(saved())
    assert plan.rooms == {"1": "Study", "2": "Kitchen"}
    assert plan.cells.size == (2, 3)
    live = maps.decode_frame(
        frame(b"P", curid=5, sa=[[2]], ai_obstacle=[[10, 20]], tr="M0,0L10,20")
    )
    assert plan.frame.contains(live)
    trail = maps.Trail()
    trail.observe(live)
    trail.observe(live)
    trail.observe(maps.decode_frame(frame(b"P", seq=2, tr="l10,20L1,1")))
    assert len(trail.runs) == 1 and trail.runs[0][-1] == (11, 21)
    assert maps.render(plan, live, trail.runs).startswith(b"\x89PNG")
    payload = json.loads(zlib.decompress(valetudo.encode(plan, live, trail.runs)))
    assert payload["size"] == {"x": 10, "y": 15}
    assert payload["layers"][0]["metaData"]["material"] == "wood_vertical"
    assert payload["layers"][1]["metaData"]["active"] == 1
    assert {e["type"] for e in payload["entities"]} == {
        "path",
        "obstacle",
        "charger_location",
        "virtual_wall",
        "no_go_area",
        "robot_position",
    }
    assert not plan.frame.contains(maps.decode_frame(frame(b"P", curid=4)))
    assert not plan.frame.contains(maps.decode_frame(frame(b"P", nr=True)))


@pytest.mark.parametrize(
    "data",
    [
        b"{}",
        b"not json",
        saved(45),
        b'{"mapstr":[{"map":"abc"}]}',
        saved().replace(b'"curr_id": "5"', b'"curr_id":"4"'),
    ],
)
def test_invalid_maps(data):
    with pytest.raises(ValueError):
        maps.saved_map(data)


@pytest.mark.parametrize(
    ("rooms", "repeats"),
    [
        ([], 1),
        ([1, 1], 1),
        ([1, 3], 1),
        ([True], 1),
        ([1], 4),
        ([1], 0),
        (["2"], False),
    ],
)
def test_bad_rooms(rooms, repeats):
    with pytest.raises(HomeAssistantError):
        parse_rooms(rooms, repeats, maps.saved_map(saved()))


@pytest.mark.asyncio
async def test_localized(tmp_path):
    hub = SimpleNamespace(
        hass=SimpleNamespace(config=SimpleNamespace(path=lambda *a: tmp_path))
    )
    robot = SimpleNamespace(
        hub=hub, did="17", rpc=AsyncMock(), values={"vacuum": "idle"}
    )
    floor = Floor(robot)
    floor.plan = maps.saved_map(saved())
    robot.rpc.read.return_value = {(6, 8): {"md5": "0" * 32}}
    with pytest.raises(HomeAssistantError):
        await floor.localized([1])
    robot.rpc.action.assert_not_called()
    robot.rpc.read.return_value = {
        (6, 8): json.dumps({"md5": floor.plan.checksum}),
        (4, 4): 3,
        (28, 1): 5,
    }
    await floor.localized(["1", 2], 2)
    robot.rpc.action.assert_awaited_once_with(
        4, 1, {1: 18, 10: '{"selects":[[1,2,3,1,1],[2,2,3,1,1]]}'}
    )
    floor.live = maps.decode_frame(frame(b"P"))
    floor.at = time.monotonic() - 9
    with pytest.raises(HomeAssistantError):
        await floor.localized(spot=True)
    floor.at = time.monotonic()
    await floor.localized(spot=True)
    robot.rpc.action.assert_awaited_with(
        4, 1, {1: 20, 10: '{"points":[[25,25,1,3,1]]}'}
    )
    floor.activity("docked")
    assert floor.live is None
