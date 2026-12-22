"""One broker, one config entry, automatic device discovery within that entry."""

import asyncio
import socket
import time
from ipaddress import ip_address

import probatio
from homeassistant import config_entries
from homeassistant.components import mqtt
from homeassistant.core import callback
from homeassistant.helpers.selector import SelectSelector, SelectSelectorMode
from homeassistant.helpers.service_info.mqtt import MqttServiceInfo

from .hub import broker_key
from .profile import DOMAIN
from .protocol import TOPICS, debug_received, parse

PROBE_SECONDS = 5


async def check_dns(host, broker):
    """Advisory: HA and the robot can use different resolvers and interfaces."""

    async def resolve(name):
        records = await asyncio.get_running_loop().getaddrinfo(
            name, None, type=socket.SOCK_STREAM
        )
        return {ip_address(record[4][0]) for record in records}

    try:
        async with asyncio.timeout(4):
            answers = await resolve(host)
            if not answers:
                return "dns_failed"
            if not any(
                a.is_private and not a.is_loopback and not a.is_unspecified
                for a in answers
            ):
                return "dns_public"
            if broker and not answers.intersection(await resolve(broker)):
                return "dns_mismatch"
    except OSError, ValueError, TimeoutError:
        return "dns_failed"
    return None


class MohaFlow(config_entries.ConfigFlow, domain=DOMAIN):
    VERSION = 1

    def __init__(self):
        self.found = {}
        self.unsub = []
        self.ready = asyncio.Event()
        self.pending = {}

    @callback
    def _observe(self, msg):
        debug_received(msg)
        if event := parse(msg):
            self._remember(event)

    def _remember(self, event):
        old = self.found.get(event.did)
        if old and old.model != event.model:
            return
        if old is None or event.firmware:
            self.found[event.did] = event
        self.pending[event.did, event.channel] = (time.monotonic(), event)
        self.ready.set()

    @callback
    def async_remove(self):
        while self.unsub:
            self.unsub.pop()()
        super().async_remove()

    async def _begin(self):
        await self.async_set_unique_id(DOMAIN)
        self._abort_if_unique_id_configured()
        if not mqtt.mqtt_config_entry_enabled(self.hass):
            return "mqtt_missing"
        if not await mqtt.async_wait_for_mqtt_client(
            self.hass
        ) or not mqtt.is_connected(self.hass):
            return "mqtt_offline"
        self.broker = broker_key(self.hass)
        for topic in TOPICS:
            self.unsub.append(
                await mqtt.async_subscribe(
                    self.hass, topic, self._observe, qos=1, encoding=None
                )
            )
        return None

    async def async_step_mqtt(self, discovery_info: MqttServiceInfo):
        debug_received(discovery_info)
        event = parse(discovery_info)
        if not event:
            return self.async_abort(reason="invalid_discovery")
        if error := await self._begin():
            return self.async_abort(reason=error)
        self._remember(event)
        self.context["title_placeholders"] = {"name": event.model}
        return await self.async_step_confirm()

    async def async_step_user(self, user_input=None):
        if user_input is not None:
            return await self.async_step_retry()
        if error := await self._begin():
            return self.async_abort(reason=error)
        return self.async_show_form(
            step_id="user",
            description_placeholders={
                "setup_url": "https://github.com/samneirinck/moha/blob/main/docs/setup.md"
            },
            data_schema=probatio.Schema({}),
        )

    async def async_step_retry(self, user_input=None):
        try:
            async with asyncio.timeout(PROBE_SECONDS):
                await self.ready.wait()
        except TimeoutError:
            return await self.async_step_wait()
        return await self.async_step_confirm()

    async def async_step_confirm(self, user_input=None):
        if user_input is not None:
            self._abort_if_unique_id_configured()
            if (
                not mqtt.mqtt_config_entry_enabled(self.hass)
                or not mqtt.is_connected(self.hass)
                or self.broker != broker_key(self.hass)
            ):
                return self.async_abort(reason="mqtt_offline")
            robots = {
                did: {"model": m.model, "firmware": m.firmware}
                for did, m in self.found.items()
            }
            return self.async_create_entry(
                title="Moha",
                data={"broker": self.broker, "robots": robots},
                options=user_input,
            )
        names = ", ".join(f"{m.model} ({did})" for did, m in self.found.items()) or "—"
        return self.async_show_form(
            step_id="confirm",
            description_placeholders={"robots": names},
            data_schema=options({}),
        )

    async def async_step_wait(self, user_input=None):
        return self.async_show_menu(
            step_id="wait", menu_options=["confirm", "retry", "dns"]
        )

    async def async_step_dns(self, user_input=None):
        errors = {}
        if self.found:
            return await self.async_step_confirm()
        if user_input is not None:
            host = user_input.get("hostname", "").strip()
            if not host:
                return await self.async_step_wait()
            if error := await check_dns(host, self.broker[1]):
                errors["hostname"] = error
            else:
                return await self.async_step_retry()
        return self.async_show_form(
            step_id="dns",
            data_schema=probatio.Schema({probatio.Optional("hostname"): str}),
            errors=errors,
        )

    async def async_on_create_entry(self, result):
        # The first dev_start may be the only one. Answer it after consent,
        # without saving message bodies, request IDs or map frames to disk.
        entry = result["result"]
        if entry.state is config_entries.ConfigEntryState.LOADED:
            hub = entry.runtime_data
            for when, event in self.pending.values():
                if (
                    time.monotonic() - when < 60
                    and (event.did, event.channel) not in hub.received
                ):
                    hub.handle(event, when)
        return result

    @staticmethod
    @callback
    def async_get_options_flow(config_entry):
        return MohaOptions()


def options(current, robots=()):
    fields = {
        probatio.Required("uploads", default=current.get("uploads", True)): bool,
        probatio.Required("valetudo", default=current.get("valetudo", False)): bool,
    }
    # Keep selections for inactive floors and robots without a current map.
    hidden = current.get("hidden_rooms", [])
    choices = {}
    for robot in robots:
        if not robot.floor or not (plan := robot.floor.plan):
            continue
        for segment, name in (plan.rooms | plan.hidden).items():
            key = f"{robot.did}:{plan.frame.floor}:{segment}"
            choices[key] = f"{name} · {robot.did} / {plan.frame.floor} / {segment}"
    for key in hidden:
        choices.setdefault(key, key.replace(":", " / "))
    if choices:
        fields[probatio.Optional("hidden_rooms", default=[])] = SelectSelector(
            {
                "options": [
                    {"value": key, "label": label} for key, label in choices.items()
                ],
                "multiple": True,
                "mode": SelectSelectorMode.DROPDOWN,
            }
        )
    return probatio.Schema(fields)


class MohaOptions(config_entries.OptionsFlowWithReload):
    async def async_step_init(self, user_input=None):
        if user_input is not None:
            return self.async_create_entry(data=user_input)
        entry = self.config_entry
        robots = (
            entry.runtime_data.robots.values()
            if entry.state is config_entries.ConfigEntryState.LOADED
            else ()
        )
        schema = self.add_suggested_values_to_schema(
            options(entry.options, robots), entry.options
        )
        return self.async_show_form(step_id="init", data_schema=schema)
