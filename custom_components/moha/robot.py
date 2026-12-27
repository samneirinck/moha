"""Independent state, snapshots, notifications and command ordering per robot."""

import asyncio
import logging
import time
from collections import defaultdict
from itertools import batched

from homeassistant.exceptions import HomeAssistantError

from . import valetudo
from .floor import Floor
from .profile import (
    ACTIONS,
    BASE,
    DND,
    DND_TIME_FIELDS,
    DUST_ENABLE,
    FAN,
    FANS,
    MOP_PAD_ATTACHED,
    PROPERTIES,
    SETTINGS,
    TASK,
    V50,
    VOLUME,
)
from .properties import decode, guard_keys, setting_value
from .protocol import RPC, compact, integer, properties

_LOGGER = logging.getLogger(__name__)
PRIORITY = {"pause": 1, "return_to_base": 2, "stop": 3}
STATION = {
    "wash_mop": "2,1",
    "dry_mop": "3,1",
    "stop_drying": "3,0",
    "empty_dust": None,
}
STARTUP_DELAY = 4  # Robots subscribe to /ctrl/ shortly after dev_start.
SNAPSHOT_RETRY_DELAY = 5
SNAPSHOT_ATTEMPTS = 3


class Robot:
    def __init__(self, hub, did, model, firmware=""):
        self.hub = hub
        self.did = did
        self.model = model
        self.vacuum = model.split(".")[1] == "vacuum"
        self.v50 = model == V50
        self.fields = PROPERTIES if self.v50 else BASE if self.vacuum else {}
        self.values = {"firmware": firmware or None}
        self.rpc = RPC(did, hub.publish)
        self.floor = Floor(self) if self.v50 else None
        self.listeners = defaultdict(set)
        self.revision = defaultdict(int)
        self.snapshot = None
        self.snapshot_incomplete = False
        self.command_lock = asyncio.Lock()
        self.pending = None
        self.last_locate = -float("inf")
        self.locating = False
        self.volume_lock = asyncio.Lock()
        self.latest_volume = None

    @property
    def available(self):
        return self.hub.connected

    @property
    def fan_speed(self):
        code = self.values.get("suction_code")
        return FANS[code] if code is not None and 0 <= code < len(FANS) else None

    def notify(self, key=None):
        keys = [key] if key else list(self.listeners)
        if key == "suction_code":
            keys.append("vacuum")
        for name in keys:
            for fn in tuple(self.listeners[name]):
                fn()

    def connection(self, connected):
        if not connected:
            self.pending = self.latest_volume = None
            self.rpc.disconnect()
            if self.snapshot:
                self.snapshot.cancel()
                self.snapshot = None
            if self.floor:
                self.floor.clear_live()
        elif self.vacuum:
            self.start_snapshot()
            if self.floor:
                self.floor.changed = True
                if self.hub.export:
                    self.hub.spawn(self.announce_camera())
        self.notify()

    async def announce_camera(self):
        topic, config = valetudo.camera_source(self.did, self.hub.discovery_prefix)
        await self.hub.publish(topic, config, retain=True)
        await self.export("$state", "ready")

    async def export(self, topic, payload):
        if self.hub.export:
            await self.hub.publish(f"moha-map/{self.did}/{topic}", payload, retain=True)

    def start_snapshot(self):
        if self.snapshot is None or self.snapshot.done():
            self.snapshot = self.hub.spawn(self._snapshot())

    async def _snapshot(self):
        before = self.revision.copy()
        await asyncio.sleep(STARTUP_DELAY)
        self.snapshot_incomplete = not await self._read_snapshot(before)
        if self.floor:
            await self.floor.request_missing()

    async def _read_snapshot(self, before):
        for keys in batched(self.fields, 12):
            # After a broker restart, MQTT can be available before the robot is.
            # Retry reads only; don't repeat successful batches or any actions.
            for attempt in range(SNAPSHOT_ATTEMPTS):
                try:
                    values = await self.rpc.read(keys)
                    break
                except HomeAssistantError:
                    if attempt == SNAPSHOT_ATTEMPTS - 1:
                        _LOGGER.debug("Incomplete snapshot for %s", self.did)
                        return False
                    await asyncio.sleep(SNAPSHOT_RETRY_DELAY)
            for key, raw in values.items():
                if self.revision[key] == before.get(key, 0):
                    self.update(key, raw)
        return True

    def push(self, params, when):
        for key, raw in properties(params, self.did, push=True).items():
            if key in self.fields:
                self.update(key, raw)
            elif self.floor and key[0] == 6:
                self.floor.field(key[1], raw, when)

    def update(self, key, raw):
        value = decode(key, raw)
        if value is None:
            return False
        name = self.fields[key][0]
        self.revision[key] += 1
        if self.floor:
            if name == "vacuum" and self.values.get(name) != value:
                self.floor.activity(value)
            elif key == TASK:
                self.floor.task(value)
        if self.floor and self.hub.export and name in valetudo.TOPICS:
            if name == "vacuum":
                self.hub.spawn(self.export("state", compact({"state": value})))
            self.hub.spawn(
                self.export(valetudo.TOPICS[name], valetudo.telemetry(name, value))
            )
        updates = (
            dict(zip((name, *DND_TIME_FIELDS.values()), value, strict=True))
            if key == DND
            else {name: value}
        )
        changed = [
            key for key, value in updates.items() if self.values.get(key) != value
        ]
        self.values.update(updates)
        for key in changed:
            self.notify(key)
        return True

    async def locate(self):
        if not self.vacuum:
            raise HomeAssistantError("Locate requires a vacuum")
        now = time.monotonic()
        if self.locating or now - self.last_locate < 3:
            return
        self.last_locate = now
        self.locating = True
        try:
            await self.rpc.action(*ACTIONS["locate"])
        finally:
            self.locating = False

    async def command(self, name, params=None):
        if not self.v50:
            raise HomeAssistantError("Unsupported model")
        if self.command_lock.locked():
            if name not in PRIORITY:
                raise HomeAssistantError("Another command is in progress")
            # At most one deferred control; never queue movement starts.
            if PRIORITY[name] > PRIORITY.get(self.pending, 0):
                self.pending = name
            async with self.command_lock:
                pending, self.pending = self.pending, None
                if pending:
                    await self.rpc.action(*ACTIONS[pending])
            return
        async with self.command_lock:
            if name in ACTIONS:
                await self.rpc.action(*ACTIONS[name])
            elif name in STATION and not params:
                await self._station(name)
            elif name in (
                "rename_room",
                "rotate_map",
                "clean_zone",
                "clean_rooms",
                "request_wifi_map",
            ) and isinstance(params, dict):
                await self.floor.map_command(name, params)
            elif name == "clean_spot":
                await self.floor.localized(spot=True)
            elif (
                name == "clean_segment"
                and isinstance(params, dict)
                and set(params) <= {"segments", "repeats"}
            ):
                await self.floor.localized(
                    params.get("segments"), params.get("repeats", 1)
                )
            elif name in ("request_map", "request_saved_map") and not params:
                await self.floor.request(name == "request_saved_map")
            else:
                raise HomeAssistantError("Unsupported command or parameters")

    async def _station(self, name):
        keys = [(2, 1), (4, 25), (4, 7), (15, 5)]
        if name == "empty_dust":
            keys.append(DUST_ENABLE)
        elif name != "stop_drying":
            keys.append(MOP_PAD_ATTACHED)
        values = await self.rpc.read(keys)
        if any(not integer(values.get(k)) for k in keys):
            raise HomeAssistantError("Cannot verify station state")
        status, dock, task, dust = (values[k] for k in keys[:4])
        if name == "stop_drying":
            if dock != 2:
                raise HomeAssistantError("Mop drying is not active")
        elif status not in (6, 13) or dock or task or dust:
            raise HomeAssistantError("Dock the robot and finish active tasks first")
        elif name == "empty_dust":
            if values[DUST_ENABLE] != 1:
                raise HomeAssistantError("Dust collection is not enabled or is limited")
            await self.rpc.action(15, 1)
            return
        elif values[MOP_PAD_ATTACHED] != 0:
            raise HomeAssistantError("Attach the mop pads first")
        await self.rpc.action(4, 4, {10: STATION[name]})

    async def set(self, key, requested, *, dnd_field=None):
        if not self.v50 or key not in SETTINGS and key not in (VOLUME, FAN):
            raise HomeAssistantError("Unsupported setting")
        if dnd_field is not None and key != DND:
            raise HomeAssistantError("DND times can only update Do Not Disturb")
        if key == VOLUME:
            self.latest_volume = requested
            async with self.volume_lock:
                if self.latest_volume is not None:
                    level, self.latest_volume = self.latest_volume, None
                    await self._write(key, level)
            return
        if self.command_lock.locked():
            raise HomeAssistantError("Another command is in progress")
        async with self.command_lock:
            await self._write(key, requested, dnd_field=dnd_field)

    async def _write(self, key, requested, *, dnd_field=None):
        current = await self.rpc.read(guard_keys(key)) if key in SETTINGS else {}
        value = setting_value(key, requested, current, dnd_field=dnd_field)
        before = self.revision[key]
        readback = await self.rpc.write(key, value)
        if self.revision[key] == before and not self.update(key, readback):
            raise HomeAssistantError("Robot did not confirm the requested property")
        if (
            dnd_field is not None
            and self.values.get(DND_TIME_FIELDS[dnd_field]) != requested
        ):
            raise HomeAssistantError("Robot did not confirm the requested DND time")
