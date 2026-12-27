"""Exercise the actual HA integration, MQTT discovery and services with Mosquitto."""

import asyncio
import json
import shutil
import socket
import subprocess
import zlib
from pathlib import Path
from types import MappingProxyType

import aiohttp
import pytest
import pytest_asyncio
from homeassistant import bootstrap, config_entries, core, loader
from homeassistant.components import mqtt
from homeassistant.core_config import async_process_ha_core_config
from homeassistant.helpers import entity_registry as er
from homeassistant.setup import async_setup_component

from custom_components.moha import config_flow
from custom_components.moha.profile import FAN, V50

from .test_maps import saved


def port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


async def until(check):
    async with asyncio.timeout(6):
        while not (result := check()):
            await asyncio.sleep(0.05)
        return result


@pytest_asyncio.fixture
async def hass(tmp_path):
    if not shutil.which("mosquitto"):
        pytest.skip("Install mosquitto to run the HA integration test")
    (tmp_path / "configuration.yaml").write_text("{}")
    (tmp_path / "custom_components").symlink_to(Path("custom_components").resolve())
    broker_port = port()
    http_port = port()
    broker = subprocess.Popen(
        ["mosquitto", "-p", str(broker_port)], stderr=subprocess.DEVNULL
    )
    hass = core.HomeAssistant(str(tmp_path))
    loader.async_setup(hass)
    hass.config.skip_pip = True
    client = None
    try:
        config = {
            "http": {"server_host": ["127.0.0.1"], "server_port": http_port},
            "homeassistant": {"internal_url": f"http://127.0.0.1:{http_port}"},
        }
        hass.config_entries = config_entries.ConfigEntries(hass, config)
        await loader.async_get_custom_components(hass)
        assert await bootstrap.async_load_base_functionality(hass)
        for domain in bootstrap.CORE_INTEGRATIONS:
            assert await async_setup_component(hass, domain, config)
        await async_process_ha_core_config(hass, config["homeassistant"])
        assert await async_setup_component(hass, "http", config)
        await hass.async_start()
        client = config_entries.ConfigEntry(
            domain="mqtt",
            title="MQTT",
            data={"broker": "127.0.0.1", "port": broker_port, "protocol": "5"},
            options={},
            discovery_keys=MappingProxyType({}),
            source="user",
            unique_id=None,
            version=2,
            minor_version=1,
            subentries_data=[],
        )
        await hass.config_entries.async_add(client)
        assert client.state == config_entries.ConfigEntryState.LOADED
        await until(lambda: mqtt.is_connected(hass))
        # HA batches MQTT subscriptions.
        await asyncio.sleep(0.7)
        yield hass
    finally:
        if client and client.state == config_entries.ConfigEntryState.LOADED:
            await hass.config_entries.async_unload(client.entry_id)
        await hass.async_stop(force=True)
        broker.terminate()
        broker.wait(timeout=5)


def entity(hass, domain, did, name):
    return er.async_get(hass).async_get_entity_id(
        domain, "moha", f"moha_mova_{did}_{name}"
    )


async def send(hass, did, method, params, model=V50):
    channel = {"dev_start": "pair", "properties_changed": "status"}.get(method, "query")
    end = "/" if channel == "pair" else "/1/"
    await mqtt.async_publish(
        hass,
        f"/{channel}/{did}/user/{model}{end}",
        json.dumps({"did": did, "id": 5, "data": {"method": method, "params": params}}),
        qos=1,
    )


@pytest.mark.asyncio
async def test_live(hass, tmp_path, caplog):
    caplog.set_level("DEBUG", logger="custom_components.moha")
    replies = asyncio.Queue()
    requests = []
    fan_speeds = {}

    @core.callback
    def reply(msg):
        replies.put_nowait((msg.topic, json.loads(msg.payload)))

    async def robot(msg):
        assert not msg.retain
        request = json.loads(msg.payload)
        requests.append((msg.topic, request))
        if request["method"] == "action":
            if request["did"] == "456" and request["params"].get("in") == [
                {"piid": 2, "value": '{"frame_type":"T"}'}
            ]:
                assert request["params"] == {
                    "did": "456",
                    "siid": 6,
                    "aiid": 1,
                    "in": [{"piid": 2, "value": '{"frame_type":"T"}'}],
                }
                await send(
                    hass, 456, "_sync.gen_tmp_presigned_url", {"indexes": [8, 9]}
                )
            result = {"code": 0}
        else:
            assert 0 < len(request["params"]) <= 12
            result = []
            for p in request["params"]:
                value = 65 if p["siid"] == 7 else 0
                key = (p["siid"], p["piid"])
                if key == (2, 1):
                    value = 6
                elif key == (3, 1):
                    value = 76
                elif key == FAN:
                    if request["method"] == "set_properties":
                        fan_speeds[p["did"]] = p["value"]
                    value = fan_speeds.get(p["did"], 0)
                result.append(p | {"code": 0, "value": value})
        await mqtt.async_publish(
            hass,
            f"/recv/{request['did']}/device",
            json.dumps({"id": request["id"], "data": {"result": result}}),
        )

    off_reply = await mqtt.async_subscribe(hass, "/result/+/", reply)
    off_robot = await mqtt.async_subscribe(hass, "/ctrl/+/", robot)
    await asyncio.sleep(0.7)
    entries = hass.config_entries
    await send(hass, 123, "dev_start", {"ver": "108"})
    progress = await until(lambda: entries.flow.async_progress_by_handler("moha"))
    flow = progress[0]
    assert flow["step_id"] == "confirm"
    result = await entries.flow.async_configure(
        flow["flow_id"], {"uploads": True, "valetudo": False}
    )
    entry = result["result"]
    await hass.async_block_till_done()
    assert entry.state == config_entries.ConfigEntryState.LOADED
    assert await asyncio.wait_for(replies.get(), 2) == ("/result/123/", {"id": 5})
    await hass.services.async_call("moha", "start_mqtt_capture", {}, blocking=True)
    await asyncio.sleep(0.7)
    await send(
        hass,
        123,
        "properties_changed",
        [{"siid": 2, "piid": 1, "value": 6}, {"siid": 3, "piid": 1, "value": 78}],
    )
    await send(hass, 456, "properties_changed", [{"siid": 2, "piid": 1, "value": 1}])
    await send(hass, -7, "dev_start", {"ver": "397"}, "mova.mower.g2529b")
    assert await asyncio.wait_for(replies.get(), 2) == ("/result/-7/", {"id": 5})
    await until(lambda: len(hass.states.async_all("vacuum")) == 2)
    await hass.async_block_till_done()
    first = entity(hass, "vacuum", 123, "vacuum")
    second = entity(hass, "vacuum", 456, "vacuum")
    assert hass.states.get(first).state == "docked"
    assert hass.states.get(second).state == "cleaning"
    assert hass.states.get(entity(hass, "sensor", 123, "battery")).state == "78"
    assert hass.states.get(entity(hass, "sensor", -7, "firmware")).state == "397"
    assert not entity(hass, "vacuum", -7, "vacuum")
    assert not entries.flow.async_progress_by_handler("moha")
    await send(hass, 456, "dev_start", {"ver": "109"})
    assert await asyncio.wait_for(replies.get(), 2) == ("/result/456/", {"id": 5})
    assert hass.states.get(entity(hass, "sensor", 456, "firmware")).state == "109"
    await hass.services.async_call(
        "vacuum", "pause", {"entity_id": second}, blocking=True
    )
    topic, command = next(
        r
        for r in requests
        if r[1]["method"] == "action" and r[1]["params"]["siid"] == 2
    )
    assert topic == "/ctrl/456/" and command["params"] == {
        "did": "456",
        "siid": 2,
        "aiid": 2,
    }
    speaker = entity(hass, "number", 123, "speaker_volume")
    await hass.services.async_call(
        "number", "set_value", {"entity_id": speaker, "value": 70}, blocking=True
    )
    assert float(hass.states.get(speaker).state) == 65  # confirmed, not optimistic
    fan = entity(hass, "select", 123, "fan_speed")
    await hass.services.async_call(
        "select", "select_option", {"entity_id": fan, "option": "turbo"}, blocking=True
    )
    assert fan_speeds["123"] == 3
    assert hass.states.get(fan).state == "turbo"
    assert hass.states.get(first).attributes["fan_speed"] == "turbo"
    await hass.services.async_call(
        "vacuum",
        "set_fan_speed",
        {"entity_id": first, "fan_speed": "quiet"},
        blocking=True,
    )
    assert hass.states.get(fan).state == "quiet"
    topic, body = await asyncio.wait_for(replies.get(), 6)
    assert topic == "/result/456/"
    urls = body["result"]["urls"]
    assert [item["index"] for item in urls] == [8, 9]
    url = urls[1]["url"]
    async with aiohttp.ClientSession() as session:
        async with session.get(f"{hass.config.internal_url}/moha/moha-card.js") as card:
            assert card.status == 200
            assert "customElements.define('moha-card'" in await card.text()
        raw = saved()
        async with session.put(url, data=raw) as response:
            assert response.status == 200
        async with session.put(url, data=b"stale") as response:
            assert response.status == 404
        await send(hass, 456, "_sync.gen_tmp_presigned_url", {"indexes": [9]})
        _, body = await asyncio.wait_for(replies.get(), 2)
        async with session.put(
            body["result"]["urls"][0]["url"], data=b"invalid"
        ) as response:
            assert response.status == 400
        await send(hass, 456, "_sync.gen_tmp_presigned_url", {"indexes": [0]})
        _, live = await asyncio.wait_for(replies.get(), 2)
        live_url = live["result"]["urls"][0]["url"]
        async with session.put(live_url, data=b"live-map-frame") as response:
            assert response.status == 200
    await hass.services.async_call("moha", "stop_mqtt_capture", {}, blocking=True)
    captured = (tmp_path / ".storage/moha-mqtt-capture.jsonl").read_text()
    records = [json.loads(line) for line in captured.splitlines()]
    assert any(r.get("topic", "").startswith("/status/123/") for r in records)
    assert any(
        r["source"] == "live_map_upload" and r["payload"] == "live-map-frame"
        for r in records
    )
    assert url not in captured and live_url not in captured
    assert (tmp_path / "uploads/456/9").read_bytes() == raw
    assert "upload_indexes=[8, 9]" in caplog.text
    assert "Stored upload for robot 456 index 9" in caplog.text
    assert "Rejected invalid saved-map upload for robot 456" in caplog.text
    assert url not in caplog.text
    floor = entry.runtime_data.robots["456"].floor
    assert (await until(lambda: floor.image)).startswith(b"\x89PNG")
    assert floor.rooms == {"1": "Study", "2": "Kitchen"}
    assert hass.states.get(entity(hass, "image", 456, "saved_map")).state != "unknown"
    assert await entries.async_reload(entry.entry_id)
    await hass.async_block_till_done()
    assert set(entry.runtime_data.robots) == {"123", "456", "-7"}
    assert len(hass.states.async_all("vacuum")) == 2
    await until(lambda: entry.runtime_data.robots["456"].floor.rooms)
    # Reload restores entities by querying known robots, without a new push or pair.
    battery = entity(hass, "sensor", 456, "battery")
    await until(lambda: hass.states.get(battery).state == "76")
    assert hass.states.get(second).state == "docked"
    options = await entries.options.async_init(entry.entry_id)
    assert "hidden_rooms" in options["data_schema"].schema
    await entries.options.async_configure(
        options["flow_id"], {"uploads": False, "valetudo": True}
    )
    await hass.async_block_till_done()
    camera = await until(
        lambda: er.async_get(hass).async_get_entity_id("vacuum", "mqtt", "moha_map_456")
    )
    await until(lambda: (state := hass.states.get(camera)) and state.state == "docked")
    assert entry.runtime_data.export
    published = {}

    @core.callback
    def capture(msg):
        published[msg.topic.rsplit("/", 1)[1]] = msg.payload

    off_map = await mqtt.async_subscribe(
        hass, "moha-map/456/MapData/+", capture, encoding=None
    )
    await until(lambda: published.get("map-data") and published.get("segments"))
    assert json.loads(published["segments"]) == {"1": "Study", "2": "Kitchen"}
    assert b"Study" in zlib.decompress(published["map-data"])
    options = await entries.options.async_init(entry.entry_id)
    await entries.options.async_configure(
        options["flow_id"],
        {"uploads": False, "valetudo": True, "hidden_rooms": ["456:5:1"]},
    )
    await hass.async_block_till_done()
    await until(
        lambda: (
            published.get("segments")
            and json.loads(published["segments"]) == {"2": "Kitchen"}
            and published.get("map-data")
            and b"Study" not in zlib.decompress(published["map-data"])
        )
    )
    assert entry.runtime_data.robots["456"].floor.rooms == {"2": "Kitchen"}
    off_map()
    options = await entries.options.async_init(entry.entry_id)
    await entries.options.async_configure(
        options["flow_id"], {"uploads": False, "valetudo": False, "hidden_rooms": []}
    )
    await hass.async_block_till_done()
    await until(
        lambda: (
            not er.async_get(hass).async_get_entity_id("vacuum", "mqtt", "moha_map_456")
        )
    )
    await until(lambda: "1" in entry.runtime_data.robots["456"].floor.rooms)
    assert await entries.async_unload(entry.entry_id)
    off_reply()
    off_robot()


@pytest.mark.asyncio
async def test_manual(hass, monkeypatch):
    entries = hass.config_entries
    monkeypatch.setattr(config_flow, "PROBE_SECONDS", 0.05)
    flow = await entries.flow.async_init("moha", context={"source": "user"})
    assert flow["step_id"] == "user"
    translations = json.loads(
        Path("custom_components/moha/translations/en.json").read_text()
    )
    description = translations["config"]["step"]["user"]["description"]
    assert "https://" not in description
    assert (
        "[Setup guide](https://github.com/samneirinck/moha/blob/main/docs/setup.md)"
        in description.format(**flow["description_placeholders"])
    )
    flow_id = flow["flow_id"]
    assert not flow["data_schema"].schema
    result = await entries.flow.async_configure(flow_id, {})
    assert result["step_id"] == "wait"
    result = await entries.flow.async_configure(flow_id, {"next_step_id": "dns"})
    assert result["step_id"] == "dns"
    result = await entries.flow.async_configure(flow_id, {"hostname": "8.8.8.8"})
    assert result["errors"] == {"hostname": "dns_public"}
    result = await entries.flow.async_configure(flow_id, {})
    assert result["step_id"] == "wait"
    result = await entries.flow.async_configure(flow_id, {"next_step_id": "confirm"})
    assert result["step_id"] == "confirm"
    result = await entries.flow.async_configure(
        flow_id, {"uploads": False, "valetudo": False}
    )
    entry = result["result"]
    assert entry.state == config_entries.ConfigEntryState.LOADED
    assert not entry.runtime_data.robots
    await asyncio.sleep(0.7)
    await send(
        hass,
        789,
        "properties_changed",
        [{"siid": 3, "piid": 1, "value": 40}],
        "dreame.vacuum.generic",
    )
    await until(lambda: entity(hass, "sensor", 789, "battery"))
    assert hass.states.get(entity(hass, "sensor", 789, "battery")).state == "40"
    assert not entity(hass, "number", 789, "speaker_volume")
    assert not entity(hass, "select", 789, "fan_speed")
    await send(
        hass, 789, "properties_changed", [{"siid": 3, "piid": 1, "value": 15}], V50
    )
    await asyncio.sleep(0.2)
    assert hass.states.get(entity(hass, "sensor", 789, "battery")).state == "40"
    assert await entries.async_unload(entry.entry_id)
