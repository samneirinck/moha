"""One room filter across the HA map, room commands, scene and retained MQTT."""

import io
import json
import zlib
from base64 import b64decode
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.exceptions import HomeAssistantError
from PIL import Image

from custom_components.moha import config_flow, maps, scene, valetudo
from custom_components.moha.floor import Floor, parse_rooms

from .test_maps import frame, saved
from .test_scene import overlay


@pytest.mark.parametrize("angle", [0, 90, 180, 270])
def test_filtered_map(angle):
    original = maps.saved_map(saved(angle))
    plan = original.hiding({"1"})
    assert plan.rooms == {"2": "Kitchen"}
    assert original.rooms == {"1": "Study", "2": "Kitchen"}
    assert original.checksum == plan.checksum and original.version != plan.version
    assert original.hiding({"9"}) is original
    assert 1 not in plan.cells.tobytes()
    assert 2 in plan.cells.tobytes()
    with pytest.raises(HomeAssistantError):
        parse_rooms([1], 1, plan)
    assert parse_rooms([2], 1, plan) == [2]

    plan.frame.meta.update(
        {
            "funiture_info": [[0, 4, 1, 25, 40, 0, 25, 25, 0, 45]],
            "walls_info": {
                "storeys": [
                    {
                        "rooms": [
                            {
                                "room_id": 1,
                                "walls": [
                                    {
                                        "type": 0,
                                        "beg_pt_x": 0,
                                        "beg_pt_y": 0,
                                        "end_pt_x": 50,
                                        "end_pt_y": 0,
                                    }
                                ],
                            }
                        ]
                    }
                ]
            },
        }
    )
    live = maps.decode_frame(frame(b"P", curid=5, ai_obstacle=[[25, 25]], sa=[[1]]))
    args = (plan, live, [[(10, 10), (25, 25), (35, 30)]])
    image = Image.open(io.BytesIO(maps.render(*args)))
    x, y = plan.project([25, 25])
    assert image.getpixel((int(x / 10), int(y / 10)))[3] == 0
    data = scene.encode(*args, overlay([13] * 6), overlay([2] * 6))
    assert b"Study" not in data
    display = json.loads(data)
    assert display["version"] == plan.version
    assert display["heading"] is None
    assert not display["shapes"] and not display["walls"] and not display["furniture"]
    for key in ("cells", "wifi", "dirt"):
        pixels = zlib.decompress(b64decode(display[key]))
        assert pixels[int(y // 50) * plan.cells.width + int(x // 50)] == 0
    exported = json.loads(zlib.decompress(valetudo.encode(*args)))
    assert not exported["entities"]
    assert [
        layer["metaData"]["segmentId"]
        for layer in exported["layers"]
        if layer["type"] == "segment"
    ] == ["2"]


def test_trail_does_not_cross_hidden_room():
    plan = maps.saved_map(saved(0))
    plan.cells = Image.frombytes("L", (3, 2), bytes([2, 1, 2, 2, 1, 2]))
    plan = plan.hiding({"1"})
    live = maps.decode_frame(frame(b"P", curid=5))
    points = [(5, 25), (25, 25), (125, 25), (140, 25)]
    runs = [
        coords for kind, coords in maps.geometry(plan, live, [points]) if kind == "path"
    ]
    assert runs == [[(5, 75), (25, 75)], [(125, 75), (140, 75)]]


@pytest.mark.asyncio
async def test_hidden_room_options_and_mqtt(tmp_path):
    async def executor(fn, *args):
        return fn(*args)

    hass = SimpleNamespace(
        config=SimpleNamespace(path=lambda *args: tmp_path),
        async_add_executor_job=executor,
    )
    hub = SimpleNamespace(hass=hass, export=True, hidden_rooms={"123:5:1", "123:7:2"})
    robot = SimpleNamespace(
        hub=hub,
        did="123",
        available=True,
        export=AsyncMock(),
        notify=lambda key: None,
        values={},
    )
    floor = robot.floor = Floor(robot)
    (tmp_path / "9").write_bytes(saved())
    await floor.refresh()
    assert floor.rooms == {"2": "Kitchen"}
    assert floor.rendered_plan is floor.plan
    assert floor.snapshot[0] is floor.plan
    robot.export.assert_any_await("MapData/segments", '{"2":"Kitchen"}')
    assert b"Study" not in zlib.decompress(robot.export.await_args.args[1])
    current = {"hidden_rooms": list(hub.hidden_rooms)}
    schema = config_flow.options(current, [robot])
    choices = {
        i["value"]: i["label"] for i in schema.schema["hidden_rooms"].config["options"]
    }
    assert "Study" in choices["123:5:1"] and "Kitchen" in choices["123:5:2"]
    assert "123:7:2" in choices
    assert schema(current)["hidden_rooms"] == current["hidden_rooms"]
    assert schema({"hidden_rooms": []})["hidden_rooms"] == []
    robot.did = "456"
    assert floor._load_plan(saved()).rooms == {"1": "Study", "2": "Kitchen"}
    robot.did = "123"
    hub.hidden_rooms.add("123:5:2")
    robot.export.reset_mock()
    await Floor(robot).refresh()
    robot.export.assert_any_await("MapData/segments", "")
    robot.export.assert_any_await("MapData/map-data", b"")
