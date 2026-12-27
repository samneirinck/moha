"""Robot PUTs to one-use, expiring capabilities, never to client-selected paths."""

import asyncio
import logging
import os
import tempfile
import time
import uuid
from dataclasses import dataclass
from pathlib import Path

from aiohttp import web
from homeassistant.helpers.http import HomeAssistantView
from homeassistant.helpers.network import NoURLAvailableError, get_url

from .maps import MAX_BYTES, saved_map
from .protocol import integer

_LOGGER = logging.getLogger(__name__)
BASE = "/api/moha/uploads"


def store(path: Path, raw: bytes):
    if path.name == "9":
        saved_map(raw)  # Keep the existing file unless the replacement is usable.
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as tmp:
        try:
            tmp.write(raw)
            tmp.close()
            os.replace(tmp.name, path)
        finally:
            Path(tmp.name).unlink(missing_ok=True)


@dataclass
class Grant:
    path: Path
    expires: float
    busy: bool = False


class UploadView(HomeAssistantView):
    name = "api:moha:uploads"
    url = BASE + "/{token}"
    requires_auth = False
    max_body_size = MAX_BYTES + 1

    def __init__(self, hass, capture):
        self.hass = hass
        self.capture = capture
        self.grants: dict[str, Grant] = {}
        self.slots = asyncio.Semaphore(8)

    def origin(self):
        try:
            return get_url(self.hass, allow_external=False, allow_cloud=False)
        except NoURLAvailableError:
            return None

    def offer(self, event, directory):
        if (
            event.method != "_sync.gen_tmp_presigned_url"
            or event.request_id is None
            or not isinstance(event.params, dict)
        ):
            return None
        indexes = event.params.get("indexes")
        if (
            not isinstance(indexes, list)
            or not 1 <= len(indexes) <= 16
            or not all(integer(i, 255) for i in indexes)
        ):
            return None
        now = time.monotonic()
        self.grants = {k: g for k, g in self.grants.items() if g.expires > now}
        origin = self.origin()
        if not origin:
            _LOGGER.debug(
                "No internal Home Assistant URL for robot %s uploads", event.did
            )
            return None
        if len(self.grants) + len(indexes) > 256:
            _LOGGER.debug("Upload grant limit reached for robot %s", event.did)
            return None
        urls = []
        for i in indexes:
            token = str(uuid.uuid4())
            self.grants[token] = Grant(directory / str(i), now + 3600)
            urls.append(
                {
                    "url": f"{origin}{BASE}/{token}",
                    "method": "PUT",
                    "ok": True,
                    "obj_name": f"ali_dreame//{event.did}/{i}",
                    "expires_time": int(time.time()) + 3600,
                    "pwd": str(uuid.uuid4()),
                    "index": i,
                }
            )
        _LOGGER.debug(
            "Offered upload grants to robot %s for indexes %s", event.did, indexes
        )
        return {"id": event.request_id, "result": {"urls": urls}}

    def _grant(self, token):
        g = self.grants.get(token)
        if not g or g.expires <= time.monotonic():
            raise web.HTTPNotFound()
        return g

    async def get(self, request, token):
        self._grant(token)
        return web.Response(
            headers={"Cache-Control": "no-store", "Allow": "GET, HEAD, PUT, OPTIONS"}
        )

    head = get

    async def put(self, request, token):
        try:
            grant = self._grant(token)
        except web.HTTPNotFound:
            _LOGGER.debug("Received PUT without an active robot upload grant")
            raise
        did, index = grant.path.parent.name, grant.path.name
        _LOGGER.debug("Received PUT for robot %s upload index %s", did, index)
        if grant.busy:
            raise web.HTTPConflict()
        if self.slots.locked():
            raise web.HTTPServiceUnavailable()
        async with self.slots:
            grant.busy = True
            try:
                async with asyncio.timeout(90):
                    data = await request.read()
                if not data or len(data) > MAX_BYTES:
                    raise web.HTTPBadRequest()
                if self._grant(token) is not grant:
                    raise web.HTTPNotFound()
                try:
                    await self.hass.async_add_executor_job(store, grant.path, data)
                except (ValueError, RecursionError) as err:
                    _LOGGER.debug("Rejected invalid saved-map upload for robot %s", did)
                    raise web.HTTPBadRequest(text="Invalid saved map") from err
                self.grants.pop(token, None)
                if int(index) < 8:
                    self.capture.upload(did, index, data)
                _LOGGER.debug(
                    "Stored upload for robot %s index %s (%s bytes)",
                    did,
                    index,
                    len(data),
                )
            except TimeoutError as err:
                raise web.HTTPRequestTimeout() from err
            finally:
                grant.busy = False
        return web.Response(text="ok\n", headers={"Cache-Control": "no-store"})
