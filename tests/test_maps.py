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

from custom_components.moha import maps, scene, valetudo
from custom_components.moha.floor import TTL, Floor, parse_rooms


def frame(kind=b"I", seq=1, *, pixels=None, **meta):
    w, h = (3, 2) if kind == b"I" else (0, 0)
    header = struct.pack(
        "<HHchhhhhhHHHhh", 5, seq, kind, 25, 25, 45, 0, 0, 0, 50, w, h, 0, 0
    )
    if pixels is None:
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


def test_export_carpet_shapes():
    plan = maps.saved_map(saved(0))
    plan.frame.meta["vw"]["addcpt"] = [[10, 20, 40, 50, 1]]
    plan.frame.meta["carpet_info"] = {"1": [50, 20, 80, 50]}
    live = maps.decode_frame(
        frame(
            b"P",
            curid=5,
            carpet_polygon={
                "2": [[50, 20, 80, 20, 80, 40, 60, 40, 60, 50]],
                "bad": [[50, 20, 80, 20, None, 40, 50, 40]],
            },
        )
    )
    for current, expected in (
        (None, [5, 8, 8, 8, 8, 5, 5, 5]),
        (live, [5, 8, 8, 8, 8, 6, 6, 6, 6, 5]),
    ):
        payload = json.loads(zlib.decompress(valetudo.encode(plan, current, [])))
        assert [e for e in payload["entities"] if e["type"] == "carpet"] == [
            {
                "__class": "PolygonMapEntity",
                "type": "carpet",
                "points": points,
                "metaData": {},
            }
            for points in ([1, 8, 4, 8, 4, 5, 1, 5], expected)
        ]


@pytest.mark.parametrize(
    ("marked", "other", "meta"),
    [(65, 2, {}), (7, 8, {"fsm": 1}), (129, 2, {"saveMapId": 5})],
)
def test_export_carpet_cells(marked, other, meta):
    raw = frame(pixels=bytes([marked, other, other, marked, other, 0]), **meta)
    plan = maps.saved_map(json.dumps({"mapstr": [{"map": raw, "angle": 90}]}).encode())
    data = json.loads(zlib.decompress(valetudo.encode(plan, None, [])))
    assert data["entities"] == [
        {
            "__class": "PolygonMapEntity",
            "type": "carpet",
            "points": [0, 10, 9, 10, 9, 14, 0, 14],
            "metaData": {},
        }
    ]
    filtered = json.loads(
        zlib.decompress(valetudo.encode(plan.hiding({"1"}), None, []))
    )
    assert filtered["entities"] == []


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


@pytest.fixture
def floor_display(tmp_path):
    async def executor(fn, *args):
        return fn(*args)

    hub = SimpleNamespace(
        hass=SimpleNamespace(
            config=SimpleNamespace(path=lambda *args: tmp_path),
            async_add_executor_job=executor,
        ),
        export=True,
    )
    robot = SimpleNamespace(
        hub=hub,
        did="17",
        available=True,
        values={"vacuum": "idle"},
        notify=lambda key: None,
        rpc=AsyncMock(),
        export=AsyncMock(),
    )
    floor = Floor(robot)
    (tmp_path / "9").write_bytes(saved())
    floor.request = AsyncMock()
    return floor


def display(floor):
    native = json.loads(scene.encode(*floor.snapshot))
    topic, payload = floor.robot.export.await_args.args
    assert topic == "MapData/map-data"
    entities = json.loads(zlib.decompress(payload))["entities"]
    points = [e["points"] for e in entities if e["type"] == "robot_position"]
    return native, points


@pytest.mark.asyncio
async def test_idle_position_survives_live_overlay_expiry(floor_display):
    floor = floor_display
    await floor.refresh()
    await floor.refresh()
    floor.request.assert_awaited_once_with()
    assert display(floor)[1] == []

    await floor.accept(frame(b"P", ai_obstacle=[[10, 20]]), time.monotonic())
    await floor.refresh()
    native, points = display(floor)
    assert native["position_source"] == "live"
    assert ["obstacle", [[80, 140]]] in native["shapes"]
    assert points == [[8, 13]]

    floor.at = time.monotonic() - TTL - 1
    await floor.refresh()
    native, points = display(floor)
    assert floor.live is None
    assert native["position_source"] == "last_known"
    assert native["heading"] == -135
    assert ["robot_position", [[75, 125]]] in native["shapes"]
    assert not any(kind in ("path", "obstacle") for kind, _ in native["shapes"])
    assert points == [[8, 13]]
    floor.robot.rpc.read.return_value = {(6, 8): {"md5": floor.plan.checksum}}
    with pytest.raises(HomeAssistantError, match="fresh on-map position"):
        await floor.localized(spot=True)
    floor.robot.rpc.action.assert_not_awaited()

    await floor.accept(frame(b"P", curid=4), time.monotonic())
    await floor.refresh()
    assert display(floor)[1] == []
    assert floor.parked is None


@pytest.mark.asyncio
async def test_docked_marker_uses_saved_dock(floor_display):
    floor = floor_display
    floor.robot.values["vacuum"] = "docked"
    floor.activity("docked")
    await floor.refresh()
    native, points = display(floor)
    assert native["position_source"] == "docked"
    assert native["heading"] is None
    assert ["robot_position", [[80, 140]]] in native["shapes"]
    assert points == [[8, 14]]
    assert floor.live is None
    floor.request.assert_not_awaited()

    floor.hub.hidden_rooms = {"17:5:1"}
    floor.version = None
    await floor.refresh()
    assert display(floor)[1] == []
    assert display(floor)[0]["position_source"] is None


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
