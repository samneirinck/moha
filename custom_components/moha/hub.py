"""Reuse HA's MQTT session. Only verified, non-retained messages create devices."""

import logging
import time
from datetime import timedelta

from homeassistant.components import mqtt
from homeassistant.core import callback
from homeassistant.exceptions import HomeAssistantError
from homeassistant.helpers import device_registry as dr
from homeassistant.helpers.event import async_track_time_interval

from . import valetudo
from .profile import DOMAIN, V50
from .protocol import DID, MODEL, TOPICS, compact, debug_received, parse
from .robot import Robot

_LOGGER = logging.getLogger(__name__)


def broker_key(hass):
    entry = hass.config_entries.async_entries("mqtt")[0]
    config = {**entry.data, **entry.options}
    return [entry.entry_id, config.get("broker"), config.get("port", 1883)]


def discovery_prefix(hass):
    entry = hass.config_entries.async_entries("mqtt")[0]
    return entry.options.get(
        "discovery_prefix", entry.data.get("discovery_prefix", "homeassistant")
    )


async def clear_exports(hass, entry, *, maps_only=False):
    """Retract only our optional camera topics, and only on the original broker."""
    if (
        not mqtt.mqtt_config_entry_enabled(hass)
        or not mqtt.is_connected(hass)
        or broker_key(hass) != entry.data["broker"]
    ):
        return
    try:
        for did, info in entry.data["robots"].items():
            if info["model"] != V50:
                continue
            suffixes = ["MapData/segments", "MapData/map-data"]
            if not maps_only:
                topic, _ = valetudo.camera_source(did, discovery_prefix(hass))
                await mqtt.async_publish(hass, topic, "", qos=1, retain=True)
                suffixes.extend(("$state", "state", *valetudo.TOPICS.values()))
            for suffix in suffixes:
                await mqtt.async_publish(
                    hass, f"moha-map/{did}/{suffix}", "", qos=1, retain=True
                )
    except HomeAssistantError:
        _LOGGER.warning("Unable to retract all retained map topics")


class Hub:
    def __init__(self, hass, entry):
        self.hass = hass
        self.entry = entry
        self.robots = {}
        self.platforms = []
        self.received = set()
        self.connected = False
        self.uploads = hass.data[DOMAIN]
        self.uploads_enabled = entry.options.get("uploads", True)
        self.export = entry.options.get("valetudo", False)
        self.hidden_rooms = frozenset(entry.options.get("hidden_rooms", ()))
        self.discovery_prefix = discovery_prefix(hass)

    def spawn(self, coro):
        return self.entry.async_create_background_task(
            self.hass, coro, "Moha " + coro.__name__
        )

    def register(self, add_entities, factory):
        def add(robot):
            entities = list(factory(robot))
            if entities:
                add_entities(entities)

        self.platforms.append(add)
        for robot in self.robots.values():
            add(robot)

    async def start(self):
        for did, info in self.entry.data.get("robots", {}).items():
            if DID.fullmatch(did) and MODEL.fullmatch(info["model"]):
                self.robots[did] = Robot(self, did, **info)
        off = self.entry.async_on_unload
        off(self.close)
        off(
            await mqtt.async_subscribe(
                self.hass, "/recv/+/#", self.receive, qos=1, encoding=None
            )
        )
        for topic in TOPICS:
            off(
                await mqtt.async_subscribe(
                    self.hass, topic, self.receive, qos=1, encoding=None
                )
            )
        off(async_track_time_interval(self.hass, self.scan, timedelta(seconds=5)))
        # Install reply subscriptions before starting any reconnect snapshot.
        off(mqtt.async_subscribe_connection_status(self.hass, self.connection))
        self.connection(mqtt.is_connected(self.hass))
        if not self.connected:
            self.scan(None)

    @callback
    def scan(self, now):
        for robot in self.robots.values():
            if robot.floor:
                self.spawn(robot.floor.refresh())

    def close(self):
        self.uploads.grants.clear()
        self.connection(False)

    @callback
    def connection(self, connected):
        connected = connected and broker_key(self.hass) == self.entry.data["broker"]
        if connected == self.connected:
            return
        self.connected = connected
        for robot in self.robots.values():
            robot.connection(connected)
        if connected:
            self.scan(None)

    async def publish(self, topic, payload, retain=False):
        if not self.connected:
            raise HomeAssistantError("MQTT is unavailable")
        await mqtt.async_publish(self.hass, topic, payload, qos=1, retain=retain)

    def remember(self, event):
        robot = self.robots.get(event.did)
        if robot and robot.model != event.model:
            _LOGGER.warning("Ignoring conflicting model for device %s", event.did)
            return None
        if robot and (not event.firmware or robot.values["firmware"] == event.firmware):
            return robot
        if not robot:
            robot = self.robots[event.did] = Robot(
                self, event.did, event.model, event.firmware
            )
            for add in self.platforms:
                add(robot)
            robot.connection(self.connected)
            if robot.floor:
                self.spawn(robot.floor.refresh())
        else:
            robot.values["firmware"] = event.firmware
            registry = dr.async_get(self.hass)
            if device := registry.async_get_device_by_identifier(
                (DOMAIN, event.did), self.entry.entry_id
            ):
                registry.async_update_device(device.id, sw_version=event.firmware)
            robot.notify("firmware")
        robots = dict(self.entry.data.get("robots", {}))
        robots[event.did] = {"model": event.model, "firmware": event.firmware}
        self.hass.config_entries.async_update_entry(
            self.entry, data={**self.entry.data, "robots": robots}
        )
        return robot

    @callback
    def receive(self, msg):
        self.uploads.capture.mqtt(msg)
        debug_received(msg)
        if msg.retain or not self.connected:
            return
        if msg.topic.startswith("/recv/"):
            _, _, did, *tail = msg.topic.split("/")
            if tail and (robot := self.robots.get(did)):
                robot.rpc.receive(msg.payload)
            return
        if event := parse(msg):
            self.handle(event, time.monotonic())

    def handle(self, event, when):
        if not self.connected or not (robot := self.remember(event)):
            return
        self.received.add((event.did, event.channel))
        reply = event.reply()
        if (
            event.channel == "query"
            and robot.floor
            and self.uploads_enabled
            and not reply
        ):
            reply = self.uploads.offer(event, robot.floor.directory)
        if reply:
            self.spawn(self.publish(f"/result/{event.did}/", compact(reply)))
        if robot.vacuum:
            if event.channel == "pair" or robot.snapshot_incomplete:
                # A late robot can wake up after the bounded startup retries.
                robot.start_snapshot()
            if event.channel == "status" and event.method == "properties_changed":
                robot.push(event.params, when)
