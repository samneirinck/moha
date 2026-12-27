"""Per-device map lifecycle, active floor checks and localized cleaning."""

import asyncio
import logging
import re
import stat
import time
from base64 import b64encode
from dataclasses import replace
from datetime import UTC, datetime
from pathlib import Path

from homeassistant.exceptions import HomeAssistantError

from . import maps, valetudo
from .profile import FAN, WETNESS
from .protocol import compact, integer, unpack

_LOGGER = logging.getLogger(__name__)
TTL = 25
STATIONARY = ("idle", "paused")
CLEANING_TASKS = (1, 2, 3, 4, 24)  # Automatic, zone, room, spot, summoned.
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


def zone_bounds(plan, zones):
    if not isinstance(zones, list) or not 1 <= len(zones) <= 5:
        raise HomeAssistantError("Draw between one and five zones")
    result = []
    for rect in zones:
        if (
            not isinstance(rect, list)
            or len(rect) != 4
            or not all(integer(n, 10000) for n in rect)
        ):
            raise HomeAssistantError("Invalid zone coordinates")
        x1, y1 = plan.unproject(*rect[:2])
        x2, y2 = plan.unproject(*rect[2:])
        if min(abs(x2 - x1), abs(y2 - y1)) < 500 or any(
            not -32768 <= n < 32767 for n in (x1, y1, x2, y2)
        ):
            raise HomeAssistantError(
                "Draw a zone at least 0.5 m wide and high within the map"
            )
        result.append([min(x1, x2), min(y1, y2), max(x1, x2), max(y1, y2)])
    return result


def map_edit(plan, name, params):
    floor = plan.frame.floor
    if name == "rotate_map" and set(params) == {"map_version", "angle"}:
        angle = params["angle"]
        if integer(angle, 270) and angle % 90 == 0:
            return {"smra": {str(floor): {"ra": angle}}}
    if name == "rename_room" and set(params) == {"map_version", "segment", "name"}:
        segment = parse_rooms([params["segment"]], 1, plan)[0]
        label = params["name"]
        if (
            isinstance(label, str)
            and label.isprintable()
            and 0 < len(label.strip().encode()) <= 32
        ):
            info = maps.segment_info(plan.frame, segment)
            index = info.get("index", 0)
            room = {
                "type": 0,
                "index": index if integer(index, 999) else 0,
                "name": b64encode(label.strip().encode()).decode(),
            }
            if integer(info.get("roomID")):
                room["roomID"] = info["roomID"]
            return {"nsr": {str(segment): room}, "mapid": floor}
    raise HomeAssistantError(
        "Choose a valid rotation or room name (up to 32 UTF-8 bytes)"
    )


class Floor:
    def __init__(self, robot):
        self.robot = robot
        self.hub = robot.hub
        self.directory = Path(self.hub.hass.config.path("uploads", robot.did))
        self.plan = None
        self.rendered_plan = None
        self.snapshot = self.scene = None
        self.scene_lock = asyncio.Lock()
        self.wifi = self.dirt = None
        self.image = None
        self.updated = None
        self.version = None
        self.live_version = None
        self.slot = None
        self.ref_at = 0
        self.changed = False
        self.last_poll = 0
        self.trail_floor = None
        self.trail = maps.Trail()
        self.clear_live()
        self.cleared = 0  # Accept the first frame that triggered discovery.
        self.lock = asyncio.Lock()

    @property
    def rooms(self):
        return self.plan.rooms if self.plan else {}

    def clear_live(self):
        self.live = self.parked = None
        self.stationary_polled = False
        self.at = 0
        self.cleared = time.monotonic()
        self.slot = None
        self.changed = True

    def reset_trail(self):
        self.trail_floor = None
        self.trail = maps.Trail()
        self.changed = True

    def task(self, code):
        # Task status distinguishes a new run from resuming after a pause or
        # a trip to the dock, even if the reported vacuum activity is unchanged.
        if code in CLEANING_TASKS and self.robot.values.get("task_status_code") == 0:
            self.reset_trail()

    def activity(self, state):
        if state == "docked":
            self.clear_live()
            return
        if (
            state == "cleaning"
            and self.robot.values.get("task_status_code") is None
            and self.robot.values.get("vacuum") in ("idle", "docked", "error")
        ):
            self.reset_trail()
        if state not in STATIONARY:
            self.parked = None
        self.stationary_polled = False
        self.changed = True

    async def map_command(self, name, params):
        plan = self.plan
        if not plan or params.get("map_version") != plan.version:
            raise HomeAssistantError("Map changed. Refresh the saved map and try again")
        if name == "request_wifi_map" and set(params) == {"map_version"}:
            await self._verified_read(plan, [])
            result = await self.robot.rpc.action(6, 4)
            fields = result.get("out")
            encoded = (
                next(
                    (
                        field.get("value")
                        for field in fields
                        if isinstance(field, dict) and field.get("piid") == 15
                    ),
                    None,
                )
                if isinstance(fields, list)
                else None
            )
            if not encoded:
                encoded = (await self._verified_read(plan, [(6, 15)])).get((6, 15))
            if plan is self.plan and isinstance(encoded, str) and encoded:
                self.field(15, encoded, time.monotonic())
            return
        if name == "clean_rooms" and set(params) == {"segments", "map_version"}:
            await self.localized(params["segments"])
            return
        if name == "clean_zone":
            if set(params) != {"map_version", "zones"}:
                raise HomeAssistantError("Specify zones and map_version")
            zones = zone_bounds(plan, params["zones"])
            await self.localized(zones=zones)
            return
        edit = map_edit(plan, name, params)
        values = await self._verified_read(plan, [(2, 1), (4, 7), (4, 25)])
        if values.get((2, 1)) not in (2, 6, 13) or not all(
            integer(values.get(k), 0) for k in ((4, 7), (4, 25))
        ):
            raise HomeAssistantError(
                "Finish cleaning and station tasks before editing the map"
            )
        result = await self.robot.rpc.action(6, 2, {4: compact(edit)})
        for item in result.get("out") or []:
            if (
                isinstance(item, dict)
                and item.get("piid") == 6
                and item.get("value") != 0
            ):
                raise HomeAssistantError("Robot rejected the map edit")
        if self.hub.uploads_enabled and self.hub.uploads.origin():
            try:
                await self.request(saved=True)
            except HomeAssistantError:
                raise HomeAssistantError(
                    "Edit sent. Refresh the saved map to check it"
                ) from None

    async def _verified_read(self, plan, keys):
        values = await self.robot.rpc.read([(6, 8), *keys])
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
        return values

    async def localized(self, rooms=None, repeats=1, *, spot=False, zones=None):
        plan = self.plan
        if not plan:
            raise HomeAssistantError("Request a saved map first")
        if not spot and zones is None:
            ids = parse_rooms(rooms, repeats, plan)
        keys = [FAN, WETNESS]
        if zones is not None:
            keys.extend([(2, 1), (4, 7)])
        values = await self._verified_read(plan, keys)
        suction = maps.number(values.get(FAN))
        if not integer(suction, 3):
            suction = 1
        wet = maps.number(values.get(WETNESS))
        water = 1 if integer(wet, 5) else 3 if wet and wet > 26 else 2
        if zones is not None:
            if values.get((2, 1)) not in (2, 6, 13) or not integer(
                values.get((4, 7)), 0
            ):
                raise HomeAssistantError(
                    "Finish the current task before starting a zone"
                )
            areas = [rect + [1, suction, water] for rect in zones]
            await self.robot.rpc.action(4, 1, {1: 19, 10: compact({"areas": areas})})
            return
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
        if piid == 15 and self.plan and len(value) <= maps.MAX_BYTES:
            self.wifi = value
            self.changed = True
        elif piid == 1:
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
        state = self.robot.values.get("vacuum")
        if self.robot.values.get("task_status_code") != 0 and state not in (
            "idle",
            "docked",
            "error",
        ):
            if self.trail_floor != live.floor:
                self.reset_trail()
                self.trail_floor = live.floor
            walkable = (
                self.plan.walkable
                if state == "cleaning" and self.plan and self.plan.frame.contains(live)
                else None
            )
            self.trail.observe(live, walkable)
        if self.plan and live.floor == self.plan.frame.floor:
            for field, attr in (("decmap", "dirt"), ("whm", "wifi")):
                layer = live.meta.get(field)
                if isinstance(layer, str) and layer:
                    setattr(self, attr, layer)
        self.live, self.at = live, when
        self.parked = None
        self.changed = True

    def _load_plan(self, raw):
        plan = maps.saved_map(raw)
        prefix = f"{self.robot.did}:{plan.frame.floor}:"
        hidden = getattr(self.hub, "hidden_rooms", ())
        return plan.hiding({key for key in plan.rooms if prefix + key in hidden})

    async def _read(self):
        run = self.hub.hass.async_add_executor_job
        version, raw = await run(read_changed, self.directory / "9", self.version)
        if version != self.version:
            self.version = version
            self.wifi = self.dirt = None
            self.plan = self.parked = None
            self.stationary_polled = False
            self.changed = True
            if raw is not None:
                try:
                    self.plan = await run(self._load_plan, raw)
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
            state = self.robot.values.get("vacuum")
            if self.live and now - self.at >= TTL:
                if (
                    state in STATIONARY
                    and self.plan
                    and self.plan.frame.contains(self.live)
                ):
                    self.parked = replace(
                        self.plan.frame,
                        pose=self.live.pose,
                        meta={},
                        pose_source="last_known",
                    )
                self.live = None
                self.changed = True
            if self.changed:
                self.changed = False
                await self._render()
            if not self.robot.available or not self.plan or now - self.last_poll < 10:
                return
            has_pose = self.plan.frame.contains(self.live)
            moving = state in ("cleaning", "returning")
            missing_stationary = (
                state in STATIONARY
                and not has_pose
                and self.parked is None
                and not self.stationary_polled
            )
            if missing_stationary or (moving and (not has_pose or now - self.at >= 10)):
                self.last_poll = now
                self.stationary_polled = missing_stationary
                try:
                    await self.request()
                except HomeAssistantError:
                    _LOGGER.debug("Live map request not confirmed")

    def _display_frame(self):
        if not self.plan or not self.robot.available:
            return None
        frame = self.plan.frame
        if self.live and self.live.floor != frame.floor:
            return None
        if frame.contains(self.live):
            return self.live
        state = self.robot.values.get("vacuum")
        if state in STATIONARY and frame.contains(self.parked):
            return self.parked
        if state == "docked":
            dock = maps.shape_values(frame.meta.get("charger"), 2)
            if dock:
                parked = replace(
                    frame, pose=(*dock, None), meta={}, pose_source="docked"
                )
                if frame.contains(parked):
                    return parked
        return self.live

    async def _render(self):
        display = self._display_frame()
        trail = (
            self.trail.runs.copy()
            if self.plan and self.trail_floor == self.plan.frame.floor
            else []
        )
        args = (self.plan, display, trail)
        run = self.hub.hass.async_add_executor_job
        self.image = await run(maps.render, *args) if self.plan else None
        self.rendered_plan = self.plan if self.image else None
        self.snapshot = (*args, self.wifi, self.dirt) if self.image else None
        self.scene = None
        self.updated = datetime.now(UTC) if self.image else None
        self.robot.notify("saved_map")
        if self.hub.export and self.robot.available:
            try:
                payload = (
                    await run(valetudo.encode, *args)
                    if self.plan and (self.rooms or not self.plan.hidden)
                    else b""
                )
            except ValueError:
                _LOGGER.warning("Cannot export this map as Valetudo")
                payload = b""
            # Never leave the previous unfiltered map retained on an empty export.
            await self.robot.export(
                "MapData/segments", compact(self.rooms) if payload else ""
            )
            await self.robot.export("MapData/map-data", payload)
