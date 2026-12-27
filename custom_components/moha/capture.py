"""Opt-in JSONL diagnostics for incoming robot traffic."""

import asyncio
import json
import logging
import os
import tempfile
from base64 import b64encode
from collections import deque
from datetime import UTC, datetime
from pathlib import Path

from homeassistant.core import HassJob, callback
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers.service import async_register_admin_service

from .profile import DOMAIN

_LOGGER = logging.getLogger(__name__)
FILENAME = ".storage/moha-mqtt-capture.jsonl"
DURATION = 2 * 60 * 60
MAX_FILE = 32 << 20
MAX_PAYLOAD = 1 << 20
MAX_QUEUE = 4 << 20
MAX_RECORDS = 128
FOOTER_SPACE = 1024


def _reset(path):
    path.parent.mkdir(exist_ok=True, mode=0o700)
    fd, name = tempfile.mkstemp(dir=path.parent)
    os.close(fd)
    try:
        os.replace(name, path)
    finally:
        Path(name).unlink(missing_ok=True)


def _append(path, records, budget):
    written = count = 0
    with path.open("ab") as file:
        for fields, payload in records:
            if payload is not None:
                try:
                    fields["payload"] = payload.decode("utf-8")
                except UnicodeDecodeError:
                    fields["payload_base64"] = b64encode(payload).decode("ascii")
            line = (json.dumps(fields, separators=(",", ":")) + "\n").encode()
            if written + len(line) > budget:
                break
            file.write(line)
            written += len(line)
            count += 1
    return written, count


class Capture:
    def __init__(self, hass):
        self.hass = hass
        self.path = Path(hass.config.path(*FILENAME.split("/")))
        self.lock = asyncio.Lock()
        self.ready = asyncio.Event()
        self.pending = deque()
        self.queued = self.dropped = 0
        self.reason = "inactive"
        self.task = None

    @callback
    def register(self):
        async_register_admin_service(
            self.hass, DOMAIN, "start_mqtt_capture", self.async_start
        )
        async_register_admin_service(
            self.hass, DOMAIN, "stop_mqtt_capture", self.async_stop
        )
        self.hass.async_add_shutdown_job(HassJob(self.async_stop))

    async def async_start(self, _call=None):
        async with self.lock:
            if self.task and not self.task.done():
                raise HomeAssistantError("Moha MQTT capture is already running")
            try:
                await self.hass.async_add_executor_job(_reset, self.path)
            except OSError as err:
                raise HomeAssistantError(
                    "Cannot create Moha MQTT capture file"
                ) from err
            self.dropped = 0
            self.reason = None
            self.task = self.hass.async_create_background_task(
                self._write(), "Moha MQTT capture"
            )
            _LOGGER.info("Moha MQTT capture started: %s", FILENAME)

    @callback
    def _finish(self, reason):
        if self.reason is None:
            self.reason = reason
            self.ready.set()

    async def async_stop(self, _call=None):
        async with self.lock:
            self._finish("stopped")
            if self.task and not self.task.done():
                await asyncio.shield(self.task)

    @callback
    def mqtt(self, msg):
        if self.reason is None:
            self._record(
                msg.payload,
                source="mqtt",
                topic=msg.topic,
                retain=msg.retain,
                qos=msg.qos,
            )

    @callback
    def upload(self, did, index, payload):
        if self.reason is None:
            self._record(
                payload, source="live_map_upload", robot_id=did, index=int(index)
            )

    @callback
    def _record(self, payload, **fields):
        if isinstance(payload, str):
            payload = payload.encode("utf-8")
        fields["time"] = datetime.now(UTC).isoformat()
        fields["payload_bytes"] = len(payload)
        if len(payload) > MAX_PAYLOAD:
            fields["payload_omitted"] = True
            payload = None
        size = len(payload) if payload is not None else 0
        if len(self.pending) >= MAX_RECORDS or self.queued + size > MAX_QUEUE:
            self.dropped += 1
            return
        self.pending.append((fields, payload))
        self.queued += size
        self.ready.set()

    async def _write(self):
        budget = MAX_FILE - FOOTER_SPACE
        loop = asyncio.get_running_loop()
        timer = loop.call_later(DURATION, self._finish, "time_limit")
        try:
            while self.reason is None or self.pending:
                if not self.pending:
                    self.ready.clear()
                    await self.ready.wait()
                    continue
                batch = [
                    self.pending.popleft() for _ in range(min(32, len(self.pending)))
                ]
                self.queued -= sum(
                    len(payload) for _, payload in batch if payload is not None
                )
                written, count = await self.hass.async_add_executor_job(
                    _append, self.path, batch, budget
                )
                budget -= written
                if count < len(batch):
                    self.reason = "size_limit"
                    self.dropped += len(batch) - count + len(self.pending)
                    break
            await self.hass.async_add_executor_job(
                _append,
                self.path,
                [
                    (
                        {
                            "source": "capture_end",
                            "time": datetime.now(UTC).isoformat(),
                            "reason": self.reason,
                            "dropped": self.dropped,
                        },
                        None,
                    )
                ],
                FOOTER_SPACE,
            )
            _LOGGER.info("Moha MQTT capture ended (%s): %s", self.reason, FILENAME)
        except OSError:
            _LOGGER.exception("Cannot write Moha MQTT capture")
        finally:
            timer.cancel()
            self.reason = "inactive"
            self.pending.clear()
            self.queued = 0
