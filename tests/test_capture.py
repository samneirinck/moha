"""Bounded private capture of the actual received payloads."""

import asyncio
import json
from types import SimpleNamespace

import pytest
from homeassistant.exceptions import HomeAssistantError

from custom_components.moha import capture


@pytest.fixture
def recorder(tmp_path):
    hass = SimpleNamespace(
        config=SimpleNamespace(path=tmp_path.joinpath),
        async_add_executor_job=asyncio.to_thread,
        async_create_background_task=lambda coro, name: asyncio.create_task(
            coro, name=name
        ),
    )
    return capture.Capture(hass)


def mqtt(payload):
    return SimpleNamespace(
        topic="/status/123/device", payload=payload, retain=True, qos=1
    )


def records(recorder):
    return [json.loads(line) for line in recorder.path.read_text().splitlines()]


@pytest.mark.asyncio
async def test_capture_is_opt_in_and_keeps_received_bytes(recorder):
    recorder.mqtt(mqtt(b"not recorded"))
    assert not recorder.path.exists()
    await recorder.async_start()
    with pytest.raises(HomeAssistantError, match="already running"):
        await recorder.async_start()
    raw = b'{ "data":\n{"method":"properties_changed"} }'
    recorder.mqtt(mqtt(raw))
    recorder.mqtt(mqtt(b"\xff"))
    recorder.upload("123", "0", b"base64-map-frame")
    await recorder.async_stop()
    recorder.mqtt(mqtt(b"not recorded after stop"))

    packet, binary, upload, end = records(recorder)
    assert packet["source"] == "mqtt"
    assert packet["topic"] == "/status/123/device"
    assert packet["retain"] and packet["qos"] == 1
    assert packet["payload"].encode() == raw
    assert binary["payload_base64"] == "/w=="
    assert upload["source"] == "live_map_upload"
    assert (upload["robot_id"], upload["index"], upload["payload"]) == (
        "123",
        0,
        "base64-map-frame",
    )
    assert end["source"] == "capture_end"
    assert end["reason"] == "stopped" and not end["dropped"]
    assert recorder.path.stat().st_mode & 0o777 == 0o600

    await recorder.async_start()
    await recorder.async_stop()
    assert len(records(recorder)) == 1


@pytest.mark.asyncio
async def test_capture_reports_queue_overflow_and_omitted_bodies(recorder, monkeypatch):
    monkeypatch.setattr(capture, "MAX_RECORDS", 1)
    monkeypatch.setattr(capture, "MAX_PAYLOAD", 4)
    await recorder.async_start()
    recorder.mqtt(mqtt(b"oversized"))
    recorder.mqtt(mqtt(b"drop"))
    await recorder.async_stop()
    packet, end = records(recorder)
    assert "payload" not in packet and packet["payload_omitted"]
    assert packet["payload_bytes"] == len(b"oversized")
    assert end["dropped"] == 1


@pytest.mark.asyncio
async def test_capture_stops_at_time_and_size_limits(recorder, monkeypatch):
    monkeypatch.setattr(capture, "DURATION", 0.01)
    await recorder.async_start()
    await asyncio.wait_for(recorder.task, 2)
    assert records(recorder)[-1]["reason"] == "time_limit"

    monkeypatch.setattr(capture, "DURATION", 60)
    monkeypatch.setattr(capture, "MAX_FILE", capture.FOOTER_SPACE + 200)
    await recorder.async_start()
    recorder.mqtt(mqtt(b"ok"))
    recorder.mqtt(mqtt(b"x" * 400))
    await asyncio.wait_for(recorder.task, 2)
    packet, end = records(recorder)
    assert packet["payload"] == "ok"
    assert end["reason"] == "size_limit" and end["dropped"] == 1
    assert recorder.path.stat().st_size <= capture.MAX_FILE
