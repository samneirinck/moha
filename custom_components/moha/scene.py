"""Authenticated map snapshots for the card. Never expose raw robot metadata."""

import json
import zlib
from base64 import b64encode

from aiohttp import web
from homeassistant.auth.permissions.const import POLICY_READ
from homeassistant.components.http import KEY_HASS, KEY_HASS_USER
from homeassistant.components.image.const import DATA_COMPONENT
from homeassistant.helpers.http import HomeAssistantView
from PIL import Image

from . import maps
from .image import MapImage


class SceneView(HomeAssistantView):
    url = "/api/moha/scene/{entity_id}"
    name = "api:moha:scene"
    requires_auth = True

    async def get(self, request, entity_id):
        if not request[KEY_HASS_USER].permissions.check_entity(entity_id, POLICY_READ):
            raise web.HTTPForbidden
        hass = request.app[KEY_HASS]
        component = hass.data.get(DATA_COMPONENT)
        image = component.get_entity(entity_id) if component else None
        if not isinstance(image, MapImage) or not image.available:
            raise web.HTTPNotFound
        floor = image.robot.floor
        async with floor.scene_lock:
            snapshot = floor.snapshot
            if not snapshot:
                raise web.HTTPNotFound
            if floor.scene is None:
                payload = await hass.async_add_executor_job(encode, *snapshot)
                if floor.snapshot is not snapshot:
                    raise web.HTTPConflict
                floor.scene = payload
            return web.Response(
                body=floor.scene,
                content_type="application/json",
                headers={"Cache-Control": "no-store"},
            )


def pack(pixels):
    return b64encode(zlib.compress(pixels)).decode("ascii")


def heat(plan, encoded, wifi):
    """Resample a nested native heat frame in world space before display rotation."""
    if not encoded:
        return None
    try:
        data = maps.decode_frame(encoded, saved=True, overlay=True)
    except ValueError, RecursionError:
        return None
    f = plan.frame
    floor = maps.number(data.meta.get("curid"))
    if not data.grid or (floor is not None and f.floor != floor):
        return None
    levels = range(10, 15) if wifi else (1, 2)
    mask = 15 if wifi else 3
    palette = bytes((i & mask) if (i & mask) in levels else 0 for i in range(256))
    source = Image.frombytes(
        "L", (data.width, data.height), data.pixels.translate(palette)
    )
    scale = f.grid / data.grid
    aligned = source.transform(
        (f.width, f.height),
        Image.Transform.AFFINE,
        (
            scale,
            0,
            (f.left - data.left) / data.grid,
            0,
            scale,
            (f.top - data.top) / data.grid,
        ),
    ).transpose(Image.Transpose.FLIP_TOP_BOTTOM)
    if plan.angle:
        aligned = aligned.transpose(getattr(Image.Transpose, f"ROTATE_{plan.angle}"))
    if plan.mask is not None:
        aligned.paste(0, (0, 0, *aligned.size), plan.mask)
    if not aligned.getbbox():
        return None
    return pack(aligned.tobytes())


def bounded(value):
    return type(value) in (float, int) and -32768 <= value < 32767


def furniture(plan):
    meta = plan.frame.meta
    for row in maps.entries(meta, "funiture_info"):
        if len(row) < 10 or not all(bounded(row[i]) for i in (1, 3, 4, 6, 7, 9)):
            continue
        center = plan.project(row[6:8])
        if (
            center
            and row[3]
            and row[4]
            and 1 <= row[1] <= 25
            and str(row[2]) not in plan.hidden
            and plan.visible(center)
        ):
            yield [*center, abs(row[3]), abs(row[4]), -row[9] - plan.angle, row[1]]


def walls(plan):
    info = plan.frame.meta.get("walls_info")
    storeys = info.get("storeys") if isinstance(info, dict) else None
    if not isinstance(storeys, list) or not storeys or not isinstance(storeys[0], dict):
        return
    rooms = storeys[0].get("rooms")
    if not isinstance(rooms, list):
        return
    for room in rooms[:64]:
        if not isinstance(room, dict) or str(room.get("room_id")) in plan.hidden:
            continue
        items = room.get("walls")
        if not isinstance(items, list):
            continue
        for wall in items[:128]:
            if not isinstance(wall, dict) or wall.get("type") != 0:
                continue
            coords = [
                wall.get(key)
                for key in ("beg_pt_x", "beg_pt_y", "end_pt_x", "end_pt_y")
            ]
            if all(map(bounded, coords)):
                a, b = plan.project(coords[:2]), plan.project(coords[2:])
                if a and b and a != b and plan.visible(a, b):
                    yield [a, b]


def encode(plan, live, trail, wifi, dirt):
    f = plan.frame
    shapes = list(maps.geometry(plan, live, trail))
    has_robot = any(kind == "robot_position" for kind, _ in shapes)
    heading = live.pose[2] if has_robot else None
    return json.dumps(
        {
            "version": plan.version,
            "width": plan.cells.width,
            "height": plan.cells.height,
            "grid": f.grid,
            "rooms": plan.rooms,
            "cells": pack(plan.cells.tobytes()),
            "shapes": shapes,
            "heading": -(heading + plan.angle) if heading is not None else None,
            "position_source": live.pose_source if has_robot else None,
            "walls": list(walls(plan)),
            "furniture": list(furniture(plan)),
            "wifi": heat(plan, wifi or f.meta.get("whm"), True),
            "dirt": heat(plan, dirt or f.meta.get("decmap"), False),
        },
        separators=(",", ":"),
        allow_nan=False,
    ).encode()
