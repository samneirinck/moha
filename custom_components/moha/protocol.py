"""Local robot protocol. Nothing here depends on Home Assistant's MQTT internals."""

import asyncio
import json
import logging
import re
import secrets
import time
from collections.abc import Awaitable, Callable
from dataclasses import dataclass
from typing import Any

from homeassistant.exceptions import HomeAssistantError

_LOGGER = logging.getLogger(__name__)

TOPICS = ("/pair/+/#", "/query/+/#", "/status/+/#")
DID = re.compile(r"-?[0-9]{1,20}")
MODEL = re.compile(r"(mova|dreame)\.(vacuum|mower)(?:\.[a-zA-Z0-9_-]+)+")
type Key = tuple[int, int]
type Publish = Callable[[str, str], Awaitable[None]]


def integer(value, maximum=2**63 - 1):
    return type(value) is int and 0 <= value <= maximum


def compact(data):
    return json.dumps(data, separators=(",", ":"), allow_nan=False)


def unpack(value):
    if not isinstance(value, (str, bytes)):
        return value
    try:
        return json.loads(value)
    except ValueError, RecursionError:
        return None


def packet(payload):
    if not isinstance(payload, (str, bytes)) or len(payload) > 256 << 10:
        return None
    doc = unpack(payload)
    return doc if isinstance(doc, dict) else None


def debug_received(msg):
    """Log one summary per inbound MQTT packet without logging its body."""
    if not _LOGGER.isEnabledFor(logging.DEBUG):
        return
    doc = packet(msg.payload)
    data = doc.get("data") if doc is not None else None
    method = request_id = indexes = None
    if isinstance(data, dict):
        name = data.get("method")
        if isinstance(name, str):
            method = name[:80]
        ident = doc.get("id", data.get("id"))
        if integer(ident, 2**64 - 1):
            request_id = ident
        params = data.get("params")
        if method == "_sync.gen_tmp_presigned_url" and isinstance(params, dict):
            values = params.get("indexes")
            if isinstance(values, list) and len(values) <= 16:
                indexes = [i for i in values if integer(i, 255)]
    _LOGGER.debug(
        "MQTT received topic=%r retain=%s payload_size=%s json_object=%s "
        "method=%r id=%s upload_indexes=%s",
        msg.topic[:200],
        msg.retain,
        len(msg.payload) if isinstance(msg.payload, (bytes, str)) else None,
        doc is not None,
        method,
        request_id,
        indexes,
    )


@dataclass(frozen=True)
class Message:
    did: str
    model: str
    channel: str
    method: str
    request_id: int | None
    params: Any
    firmware: str = ""

    def reply(self):
        if self.request_id is None:
            return None
        if self.channel == "pair":
            return {"id": self.request_id}
        if self.channel == "query" and self.method == "local.query_time":
            return {
                "id": self.request_id,
                "method": "local.time",
                "params": int(time.time()),
            }
        return None


def parse(msg) -> Message | None:
    if msg.retain or not msg.topic.startswith("/"):
        return None
    parts = msg.topic[1:].removesuffix("/").split("/")
    if len(parts) not in (4, 5):
        return None
    channel, did, _, model = parts[:4]
    if not DID.fullmatch(did) or len(model) > 128 or not MODEL.fullmatch(model):
        return None
    if channel == "pair":
        if len(parts) != 4:
            return None
    elif channel not in ("status", "query") or len(parts) != 5 or not parts[4]:
        return None
    doc = packet(msg.payload)
    if not doc or str(doc.get("did", None if channel == "pair" else did)) != did:
        return None
    data = doc.get("data")
    if (
        not isinstance(data, dict)
        or not isinstance(method := data.get("method"), str)
        or not method
    ):
        return None
    request_id = doc.get("id", data.get("id"))
    if request_id is not None and not integer(request_id, 2**64 - 1):
        return None
    params = data.get("params")
    firmware = ""
    if channel == "pair":
        if request_id is None or method != "dev_start":
            return None
        ver = params.get("ver") if isinstance(params, dict) else None
        if isinstance(ver, str) and len(ver) <= 128 and ver.isprintable():
            firmware = ver.strip()
    return Message(did, model, channel, method, request_id, params, firmware)


def successful(item, did, *, push=False):
    if not isinstance(item, dict) or str(item.get("did", did)) != did:
        return False
    return integer(item.get("code", 0 if push else None), 0)


def properties(items, did, *, push=False):
    """Treat unsupported fields separately; never use conflicting reads as guards."""
    values = {}
    if isinstance(items, list):
        for item in items:
            if not successful(item, did, push=push) or "value" not in item:
                continue
            key = (item.get("siid"), item.get("piid"))
            if not all(integer(k, 65535) and k for k in key):
                continue
            if not push and key in values:
                raise HomeAssistantError("Robot returned duplicate properties")
            values[key] = item["value"]
    return values


class RPC:
    """One reply table per device. Register before publishing; never retry motion."""

    def __init__(self, did: str, publish: Publish):
        self.did = did
        self.publish = publish
        self.pending: dict[int, asyncio.Future] = {}

    def disconnect(self):
        for future in self.pending.values():
            if not future.done():
                future.set_exception(HomeAssistantError("MQTT disconnected"))

    def receive(self, payload):
        doc = packet(payload)
        if (
            not doc
            or not integer(doc.get("id"))
            or str(doc.get("did", self.did)) != self.did
        ):
            return
        future = self.pending.get(doc["id"])
        data = doc.get("data")
        if future and not future.done() and isinstance(data, dict) and "result" in data:
            future.set_result(data["result"])

    async def call(self, method, params):
        request_id = secrets.randbelow(1 << 30) + 1
        while request_id in self.pending:
            request_id = secrets.randbelow(1 << 30) + 1
        request = {
            "mid": int(time.time() * 1000),
            "did": self.did,
            "id": request_id,
            "method": method,
            "from": "userIot",
            "params": params,
        }
        future = self.pending[request_id] = asyncio.get_running_loop().create_future()
        try:
            async with asyncio.timeout(8):
                await self.publish(f"/ctrl/{self.did}/", compact(request))
                return await future
        except TimeoutError as err:
            raise HomeAssistantError(
                f"No confirmation of {method} from the robot"
            ) from err
        finally:
            del self.pending[request_id]

    def _field(self, key):
        return {"did": self.did, "siid": key[0], "piid": key[1]}

    async def read(self, keys):
        if not 1 <= len(keys) <= 12:
            raise ValueError("Invalid property batch")
        result = await self.call("get_properties", [self._field(k) for k in keys])
        return {k: v for k, v in properties(result, self.did).items() if k in keys}

    async def write(self, key, value):
        result = await self.call(
            "set_properties", [self._field(key) | {"value": value}]
        )
        if (
            not isinstance(result, list)
            or len(result) != 1
            or not successful(result[0], self.did)
        ):
            raise HomeAssistantError("Setting rejected by robot")
        if any(result[0].get(k, v) != v for k, v in zip(("siid", "piid"), key)):
            raise HomeAssistantError("Unexpected write acknowledgement")
        return (await self.read([key])).get(key)

    async def action(self, siid, aiid, inputs=None):
        params = {"did": self.did, "siid": siid, "aiid": aiid}
        if inputs:
            params["in"] = [{"piid": k, "value": v} for k, v in inputs.items()]
        result = await self.call("action", params)
        if not successful(result, self.did):
            raise HomeAssistantError("Action rejected by robot")
        return result
