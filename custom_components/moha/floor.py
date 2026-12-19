"""Per-device map lifecycle, active floor checks and localized cleaning."""

import asyncio
import logging
import re
import stat
import time
from datetime import UTC, datetime
from pathlib import Path

from homeassistant.exceptions import HomeAssistantError

from . import maps, valetudo
from .profile import FAN, WETNESS
from .protocol import compact, integer, unpack

_LOGGER = logging.getLogger(__name__)
TTL = 25
LIVE_INPUT = '{"req_type":1,"frame_type":"I","force_type":1}'


def read_changed(path, previous):
    try:
        info = path.stat()
    except FileNotFoundError:
        return None, None
    key = (info.st_ino, info.st_size, info.st_mtime_ns)
    if key == previous:
        return key, None
    if not stat.S_ISREG(info.st_mode) or info.st_size > maps.MAX_BYTES:
        return key, b""
    with path.open("rb") as file:
        return key, file.read(maps.MAX_BYTES + 1)


def parse_rooms(rooms, repeats, plan):
    if (
        not isinstance(rooms, list)
        or not 1 <= len(rooms) <= 32
        or not integer(repeats, 3)
        or not repeats
    ):
        raise HomeAssistantError("Choose 1–32 rooms and 1–3 passes")
    ids = [maps.number(r) for r in rooms]
    if len(set(ids)) != len(ids) or any(
        not integer(n, 63) or str(n) not in plan.rooms for n in ids
    ):
        raise HomeAssistantError("Select distinct rooms on the current saved map")
    return ids


class Floor:
    def __init__(self, robot):
        self.robot = robot
        self.hub = robot.hub
        self.directory = Path(self.hub.hass.config.path("uploads", robot.did))
        self.plan = None
        self.image = None
        self.updated = None
        self.version = None
        self.live_version = None
        self.slot = None
        self.ref_at = 0
        self.changed = False
        self.last_poll = 0
        self.clear()
        self.cleared = 0  # Accept the first frame that triggered discovery.
        self.lock = asyncio.Lock()

    @property
    def rooms(self):
        return self.plan.rooms if self.plan else {}

    def clear(self):
        self.live = None
        self.trail_floor = None
        self.at = 0
        self.cleared = time.monotonic()
        self.slot = None
        self.trail = maps.Trail()
        self.changed = True

    def activity(self, state):
        if state == "docked":
            self.clear()
        elif state in ("idle", "error"):
            self.trail = maps.Trail()
            self.changed = True

    async def localized(self, rooms=None, repeats=1, *, spot=False):
        plan = self.plan
        if not plan:
            raise HomeAssistantError("Request a saved map first")
        if not spot:
            ids = parse_rooms(rooms, repeats, plan)
        values = await self.robot.rpc.read([(6, 8), FAN, WETNESS])
        ref = unpack(values.get((6, 8)))
        checksum = ref.get("md5") if isinstance(ref, dict) else None
        if (
            plan is not self.plan
            or not isinstance(checksum, str)
            or checksum.lower() != plan.checksum
        ):
            raise HomeAssistantError(
                "Active map does not match the saved copy. Refresh the saved map"
            )
        suction = maps.number(values.get(FAN))
        if not integer(suction, 3):
            suction = 1
        wet = maps.number(values.get(WETNESS))
        water = 1 if integer(wet, 5) else 3 if wet and wet > 26 else 2
        if spot:
            if (
                self.robot.values.get("vacuum") not in ("idle", "paused")
                or time.monotonic() - self.at > 8
                or not plan.frame.contains(self.live)
            ):
                raise HomeAssistantError(
                    "Spot cleaning requires a fresh on-map position while idle or paused"
                )
            x, y, _ = self.live.pose
            data = {"points": [[x, y, 1, suction, water]]}
        else:
            data = {"selects": [[i, repeats, suction, water, 1] for i in ids]}
        await self.robot.rpc.action(4, 1, {1: 20 if spot else 18, 10: compact(data)})

    async def request_missing(self):
        if not self.hub.uploads_enabled:
            return
        if not self.hub.uploads.origin():
            _LOGGER.debug(
                "Skipping saved map request for %s: no internal URL", self.robot.did
            )
            return
        # Wait for any startup disk scan before deciding whether to ask the robot.
        async with self.lock:
            try:
                await self._read()
            except OSError:
                _LOGGER.warning("Cannot check local saved map for %s", self.robot.did)
                return
            if self.plan:
                return
        try:
            await self.request(saved=True)
        except HomeAssistantError:
            _LOGGER.debug("Saved map request not confirmed for %s", self.robot.did)

    async def request(self, saved=False):
        if saved and (not self.hub.uploads_enabled or not self.hub.uploads.origin()):
            raise HomeAssistantError(
                "Enable map uploads and configure an internal Home Assistant URL"
            )
        started = time.monotonic()
        if saved:
            _LOGGER.debug("Requesting saved map from %s", self.robot.did)
        result = await self.robot.rpc.action(
            6, 1, {2: '{"frame_type":"T"}' if saved else LIVE_INPUT}
        )
        if saved:
            _LOGGER.debug("Robot %s acknowledged saved map request", self.robot.did)
        if isinstance(result.get("out"), list):
            for field in result["out"]:
                if isinstance(field, dict):
                    self.field(field.get("piid"), field.get("value"), started)

    def field(self, piid, value, when):
        if (
            not isinstance(value, str)
            or not value
            or when < max(self.at, self.cleared, self.ref_at)
        ):
            return
        if piid == 1:
            self.hub.spawn(self.accept(value, when))
        elif piid == 3 and re.fullmatch(
            rf"ali_dreame/[^/]*/{self.robot.did}/[0-7]", value
        ):
            self.slot = value[-1]
            self.ref_at = when

    async def accept(self, encoded, when):
        try:
            live = await self.hub.hass.async_add_executor_job(
                maps.decode_frame, encoded
            )
        except ValueError, RecursionError:
            return
        if when < max(self.at, self.cleared) or time.monotonic() - when >= TTL:
            return
        if self.trail_floor != live.floor:
            self.trail = maps.Trail()
            self.trail_floor = live.floor
        if self.robot.values.get("vacuum") not in ("idle", "docked", "error"):
            self.trail.observe(live)
        self.live, self.at = live, when
        self.changed = True

    async def _read(self):
        run = self.hub.hass.async_add_executor_job
        version, raw = await run(read_changed, self.directory / "9", self.version)
        if version != self.version:
            self.version = version
            self.plan = None
            self.changed = True
            if raw is not None:
                try:
                    self.plan = await run(maps.saved_map, raw)
                except ValueError, RecursionError:
                    _LOGGER.warning("Invalid saved map for %s", self.robot.did)
            self.robot.notify("rooms")
        if self.slot and time.monotonic() - self.ref_at < TTL:
            slot = self.slot
            version, raw = await run(
                read_changed, self.directory / slot, self.live_version
            )
            if raw and slot == self.slot:
                self.live_version = version
                when = time.monotonic() - (time.time() - version[2] / 1e9)
                if self.ref_at - 5 <= when <= time.monotonic():
                    await self.accept(raw, when)

    async def refresh(self):
        if self.lock.locked():
            return
        async with self.lock:
            try:
                await self._read()
            except OSError:
                _LOGGER.warning("Cannot read robot map", exc_info=True)
                return
            now = time.monotonic()
            if self.live and now - self.at >= TTL:
                self.live = None
                self.changed = True
            if self.changed:
                self.changed = False
                await self._render()
            if (
                self.robot.available
                and self.plan
                and self.robot.values.get("vacuum") in ("cleaning", "returning")
                and (not self.plan.frame.contains(self.live) or now - self.at >= 10)
                and now - self.last_poll >= 10
            ):
                self.last_poll = now
                try:
                    await self.request()
                except HomeAssistantError:
                    _LOGGER.debug("Live map request not confirmed")

    async def _render(self):
        live = (
            self.live
            if self.plan and self.live and self.live.floor == self.plan.frame.floor
            else None
        )
        args = (self.plan, live, self.trail.runs.copy())
        run = self.hub.hass.async_add_executor_job
        self.image = await run(maps.render, *args) if self.plan else None
        self.updated = datetime.now(UTC) if self.image else None
        self.robot.notify("saved_map")
        if self.hub.export and self.robot.available:
            try:
                payload = await run(valetudo.encode, *args) if self.plan else b""
            except ValueError:
                _LOGGER.warning("Cannot export this map as Valetudo")
                return
            await self.robot.export(
                "MapData/segments", compact(self.rooms) if self.plan else ""
            )
            await self.robot.export("MapData/map-data", payload)
