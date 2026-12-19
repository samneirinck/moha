"""Regression cases for wire validation and per-device command isolation."""

import asyncio
import json
from types import SimpleNamespace
from unittest.mock import AsyncMock

import pytest
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import config_flow
from custom_components.moha.profile import (
    CUSTOM,
    DND,
    DRYING,
    FAN,
    MODE,
    SETTINGS,
    SMART,
    TASK,
    V50,
    VOLUME,
    WETNESS,
)
from custom_components.moha.properties import decode, setting_value
from custom_components.moha.protocol import RPC, debug_received, parse, properties
from custom_components.moha.robot import Robot

PAIR = f"/pair/-123/user/{V50}/"
BOOT = {
    "id": 123,
    "did": -123,
    "data": {"method": "dev_start", "params": {"ver": "108"}},
}


def message(topic, doc, retain=False):
    return SimpleNamespace(topic=topic, payload=json.dumps(doc).encode(), retain=retain)


def test_debug_receives_retained_and_malformed_packets_without_bodies(caplog):
    msg = message(
        f"/query/-123/u/{V50}/eu",
        {
            "id": 12,
            "data": {
                "method": "_sync.gen_tmp_presigned_url",
                "params": {"indexes": [9], "pwd": "private-password"},
            },
        },
        retain=True,
    )
    debug_received(msg)
    assert not caplog.records
    with caplog.at_level("DEBUG", logger="custom_components.moha.protocol"):
        debug_received(msg)
        debug_received(
            SimpleNamespace(topic=PAIR, retain=False, payload=b"private-body")
        )
    assert len(caplog.records) == 2
    assert "retain=True" in caplog.text
    assert (
        "method='_sync.gen_tmp_presigned_url' id=12 upload_indexes=[9]" in caplog.text
    )
    assert "json_object=False" in caplog.text
    assert "private-password" not in caplog.text
    assert "private-body" not in caplog.text


def test_discovery():
    pair = parse(message(PAIR, BOOT))
    assert (pair.did, pair.model, pair.firmware) == ("-123", V50, "108")
    assert pair.reply() == {"id": 123}
    event = parse(
        message(
            "/query/-123/u/dreame.vacuum.other/eu",
            {"data": {"method": "local.query_time", "id": 12}},
        )
    )
    assert event.reply()["method"] == "local.time"
    assert event.reply()["id"] == 12
    assert (
        parse(
            message(
                "/query/10/u/mova.mower.x/eu/", {"data": {"method": "other", "id": 1}}
            )
        ).reply()
        is None
    )


@pytest.mark.parametrize(
    "msg",
    [
        message(PAIR, BOOT, True),
        message(PAIR, BOOT | {"did": 5}),
        message(PAIR, BOOT | {"did": None}),
        message(PAIR, BOOT | {"id": True}),
        message(PAIR, BOOT | {"id": -5}),
        message(PAIR, BOOT | {"data": {"method": "other"}}),
        message(PAIR.replace("-123", ".."), BOOT),
        message(PAIR.replace("mova", "other"), BOOT),
        message(PAIR + "extra", BOOT),
        message(PAIR, [1]),
        message(PAIR, "x" * 262145),
        message(PAIR.replace("pair", "status"), BOOT),
    ],
)
def test_bad_discovery(msg):
    assert parse(msg) is None


def test_property_filters():
    item = {"siid": 3, "piid": 1, "value": 65}
    assert properties([item], "1") == {}
    assert properties(
        [
            None,
            item,
            item | {"did": "2", "value": 35},
            item | {"code": -1, "value": 22},
        ],
        "1",
        push=True,
    ) == {(3, 1): 65}
    with pytest.raises(HomeAssistantError):
        properties([item | {"code": 0}] * 2, "1")


@pytest.mark.asyncio
async def test_rpc_isolation_and_disconnect():
    publish = AsyncMock()
    rpc = RPC("123", publish)
    pending = asyncio.create_task(rpc.action(2, 1))
    await asyncio.sleep(0)
    topic, payload = publish.await_args.args
    assert topic == "/ctrl/123/"
    request = json.loads(payload)
    assert request["from"] == "userIot" and request["params"] == {
        "did": "123",
        "siid": 2,
        "aiid": 1,
    }
    reply = {"id": request["id"], "data": {"result": {"code": 0}}}
    rpc.receive(json.dumps(reply | {"did": "456"}))
    rpc.receive(json.dumps(reply | {"id": 0}))
    assert not rpc.pending[request["id"]].done()
    rpc.receive(json.dumps(reply))
    await pending
    assert not rpc.pending
    pending = asyncio.create_task(rpc.action(3, 1))
    await asyncio.sleep(0)
    rpc.disconnect()
    with pytest.raises(HomeAssistantError, match="disconnected"):
        await pending
    assert not rpc.pending and publish.await_count == 2


@pytest.mark.parametrize(
    ("key", "raw", "expected"),
    [
        ((2, 1), 12, "cleaning"),
        ((2, 1), None, None),
        ((2, 1), 55, None),
        ((2, 1), True, None),
        ((3, 1), 101, None),
        ((3, 1), 0, 0),
        ((4, 18), "2, 07", "2,7"),
        ((4, 18), "2,a", None),
        ((4, 3), 2.5, 2.5),
        ((4, 3), float("nan"), None),
        ((5, 1), False, 0),
        ((4, 53), 0, True),
        ((12, 1), 0, None),
        (MODE, 4278264594, "Vacuum"),
        (WETNESS, 26, "Moist"),
        (WETNESS, 33, None),
        (SMART, '[{"k":"SmartHost","v":1}]', "Routine cleaning"),
        (CUSTOM, "0", False),
    ],
)
def test_properties(key, raw, expected):
    assert decode(key, raw) == expected


def test_settings():
    assert len(SETTINGS) == 16
    guards = {
        TASK: 0,
        MODE: 0xFF012312,
        CUSTOM: False,
        SMART: [{"k": "SmartHost", "v": 0}],
        WETNESS: 6,
    }
    assert setting_value(MODE, "Mop", guards) == 0xFF012311
    assert setting_value(SMART, "Deep cleaning", guards) == '{"k":"SmartHost","v":2}'
    assert setting_value(CUSTOM, True, guards) is True
    assert type(setting_value(CUSTOM, True, guards | {CUSTOM: 0})) is int
    assert setting_value(WETNESS, "Wet", guards | {MODE: 0}) == 27
    assert setting_value(FAN, "turbo", {}) == 3
    for bad in [{TASK: 1}, {SMART: None}, {CUSTOM: True}, {MODE: -1}, {TASK: False}]:
        with pytest.raises(HomeAssistantError):
            setting_value(MODE, "Mop", guards | bad)
    for key, value in [
        (WETNESS, "Wet"),
        (FAN, "high"),
        (VOLUME, 0),
        (VOLUME, 101),
        (DRYING, "2 hours"),
        ((4, 99), False),
    ]:
        with pytest.raises(HomeAssistantError):
            setting_value(key, value, guards | {DRYING: 1})


def test_dnd():
    task = {"id": 1, "st": "21:00", "et": "08:00", "en": False, "wk": 127}
    tasks = [task, task | {"id": 2}]
    assert json.loads(setting_value(DND, True, {TASK: 0, DND: json.dumps(tasks)})) == [
        task | {"en": True},
        tasks[1],
    ]
    for bad in [[task, task], [task | {"et": "25:00"}], [task | {"st": "08:00"}], []]:
        with pytest.raises(HomeAssistantError):
            setting_value(DND, True, {TASK: 0, DND: bad})


@pytest.mark.asyncio
async def test_model_boundaries_and_newer_push(tmp_path):
    hub = SimpleNamespace(
        hass=SimpleNamespace(config=SimpleNamespace(path=lambda *args: tmp_path)),
        publish=AsyncMock(),
        export=False,
    )
    mower = Robot(hub, "1", "mova.mower.vacuum.other")
    generic = Robot(hub, "2", "dreame.vacuum.other")
    for robot in [mower, generic]:
        with pytest.raises(HomeAssistantError):
            await robot.command("start")
        with pytest.raises(HomeAssistantError):
            await robot.set(VOLUME, 77)
    with pytest.raises(HomeAssistantError):
        await mower.locate()
    hub.publish.assert_not_called()
    v50 = Robot(hub, "3", V50)

    async def write(key, value):
        v50.update(key, 75)
        return 64

    v50.rpc.write = write
    await v50.set(VOLUME, 66)
    assert v50.values["volume"] == 75


@pytest.mark.asyncio
async def test_dns():
    assert await config_flow.check_dns("192.168.10.2", "192.168.10.2") is None
    assert await config_flow.check_dns("192.168.10.2", "192.168.10.3") == "dns_mismatch"
    assert await config_flow.check_dns("invalid host", None) == "dns_failed"
