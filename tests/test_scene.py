"""Card scene access, world coordinates, native layers and room commands."""

import json
import zlib
from base64 import b64decode, b64encode
from types import SimpleNamespace
from unittest.mock import AsyncMock, Mock

import pytest
from aiohttp import web
from homeassistant.auth.permissions.const import POLICY_READ
from homeassistant.components.http import KEY_HASS, KEY_HASS_USER
from homeassistant.components.image.const import DATA_COMPONENT
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import maps, scene
from custom_components.moha.floor import Floor
from custom_components.moha.image import MapImage

from .test_maps import frame, saved


def unpack(value):
    return list(zlib.decompress(b64decode(value)))


def overlay(pixels, **meta):
    header = zlib.decompress(b64decode(frame()))[: maps.HEADER.size]
    return b64encode(
        zlib.compress(header + bytes(pixels) + json.dumps(meta).encode())
    ).decode()


def test_scene_geometry_and_layers():
    plan = maps.saved_map(saved(90))
    plan.frame.meta.update(
        {
            "whm": overlay([10, 11, 12, 13, 14, 0]),
            "funiture_info": [
                [0, 4, 1, 50, 40, 0, 50, 20, 0, 45],
                [0, 4, 1, 30, 20, 0, 999, 999, 0, 0],
            ],
            "walls_info": {
                "storeys": [
                    {
                        "rooms": [
                            {
                                "walls": [
                                    {
                                        "type": 0,
                                        "beg_pt_x": 0,
                                        "beg_pt_y": 0,
                                        "end_pt_x": 150,
                                        "end_pt_y": 0,
                                    }
                                ]
                            }
                        ]
                    }
                ]
            },
            "private": "not for the browser",
        }
    )
    live = maps.decode_frame(frame(b"P", curid=5, ai_obstacle=[[10, 20]]))
    data = scene.encode(
        plan, live, [[(10, 20), (25, 25)]], None, overlay([1, 2, 0, 1, 2, 0])
    )
    assert b"not for the browser" not in data
    result = json.loads(data)
    assert unpack(result["cells"]) == list(plan.cells.tobytes())
    assert unpack(result["wifi"]) == [0, 12, 14, 11, 13, 10]
    assert unpack(result["dirt"]) == [0, 0, 2, 2, 1, 1]
    assert result["heading"] == -135
    assert result["walls"] == [[[100, 150], [100, 0]]]
    assert result["furniture"] == [[80, 100, 50, 40, -135, 4]]
    assert ["robot_position", [[75, 125]]] in result["shapes"]
    assert ["path", [[80, 140], [75, 125]]] in result["shapes"]


def test_missing_or_unrelated_heat():
    plan = maps.saved_map(saved(0))
    data = json.loads(
        scene.encode(plan, None, [], "invalid", overlay([2] * 6, curid=7))
    )
    assert data["wifi"] is None and data["dirt"] is None
    assert data["heading"] is None
    shifted = overlay([1, 2, 1, 0, 0, 0], origin=[50, 0])
    assert unpack(scene.heat(plan, shifted, False)) == [0, 0, 0, 0, 1, 2]


@pytest.mark.asyncio
async def test_scene_permission_and_cache(tmp_path):
    plan = maps.saved_map(saved())
    component = Mock()
    hass = SimpleNamespace(
        config=SimpleNamespace(path=lambda *args: tmp_path),
        data={DATA_COMPONENT: component},
        async_add_executor_job=AsyncMock(side_effect=lambda fn, *args: fn(*args)),
    )
    image = Mock(spec=MapImage, available=True)
    image.robot = SimpleNamespace(hub=SimpleNamespace(hass=hass), did="10")
    floor = image.robot.floor = Floor(image.robot)
    floor.snapshot = (plan, None, [], None, None)
    component.get_entity.return_value = image
    permissions = Mock()
    permissions.check_entity.return_value = False

    class Request(dict):
        app = {KEY_HASS: hass}

    request = Request({KEY_HASS_USER: SimpleNamespace(permissions=permissions)})
    view = scene.SceneView()
    with pytest.raises(web.HTTPForbidden):
        await view.get(request, "image.test")
    permissions.check_entity.assert_called_once_with("image.test", POLICY_READ)
    component.get_entity.assert_not_called()
    permissions.check_entity.return_value = True
    for _ in range(2):
        response = await view.get(request, "image.test")
        assert response.headers["Cache-Control"] == "no-store"
        assert json.loads(response.body)["version"] == plan.checksum
    hass.async_add_executor_job.assert_awaited_once()
    image.available = False
    with pytest.raises(web.HTTPNotFound):
        await view.get(request, "image.test")


@pytest.mark.asyncio
async def test_touch_commands(tmp_path):
    hass = SimpleNamespace(config=SimpleNamespace(path=lambda *args: tmp_path))
    robot = SimpleNamespace(hub=SimpleNamespace(hass=hass), did="10", rpc=AsyncMock())
    floor = Floor(robot)
    plan = floor.plan = maps.saved_map(saved())
    params = {"map_version": plan.checksum}
    robot.rpc.read.return_value = {
        (6, 8): {"md5": plan.checksum},
        (6, 15): overlay([12] * 6),
    }
    robot.rpc.action.return_value = {}
    await floor.map_command("request_wifi_map", params)
    robot.rpc.action.assert_awaited_once_with(6, 4)
    assert floor.wifi == robot.rpc.read.return_value[6, 15]
    await floor.map_command("clean_rooms", params | {"segments": ["2", "1"]})
    robot.rpc.action.assert_awaited_with(
        4, 1, {1: 18, 10: '{"selects":[[2,1,1,2,1],[1,1,1,2,1]]}'}
    )
    with pytest.raises(HomeAssistantError):
        await floor.map_command(
            "clean_rooms", {"map_version": "stale", "segments": ["1"]}
        )
    assert robot.rpc.action.await_count == 2
