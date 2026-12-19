"""Optional retained Valetudo v2 output for existing MQTT map consumers."""

import uuid
import zlib
from collections import defaultdict
from itertools import groupby

from .labels import FAULTS
from .maps import entries, geometry, number, segment_info
from .protocol import compact, integer

TOPICS = {
    "vacuum": "StatusStateAttribute/status",
    "battery": "BatteryStateAttribute/level",
    "fault_code": "StatusStateAttribute/error_description",
    "mop_pad_attached": "AttachmentStateAttribute/mop",
    "cleaning_mode": "OperationModeControlCapability/preset",
    "dock_status": "DockStatusStateAttribute/status",
}


def camera_source(did, prefix):
    """MQTT Vacuum Camera derives the prefix from an MQTT vacuum subscription."""
    key = f"moha_map_{did}"
    config = {
        "name": None,
        "unique_id": key,
        "device": {
            "identifiers": [key],
            "name": f"Moha map {did}",
            "manufacturer": "MOVA",
            "model": "Camera source",
            "sw_version": "Valetudo-compatible map adapter (Moha)",
        },
        "supported_features": [],
        "state_topic": f"moha-map/{did}/state",
    }
    return f"{prefix}/vacuum/{key}/config", compact(config)


def telemetry(name, value):
    if name == "fault_code":
        return FAULTS.get(value, f"Robot fault {value}") if value else ""
    if name == "mop_pad_attached":
        return str(value).lower()
    return {
        "docked": "idle",
        "washing": "cleaning",
        "Vacuum": "vacuum",
        "Mop": "mop",
        "Vacuum and mop": "vacuum_and_mop",
        "Mop after vacuuming": "vacuum_then_mop",
    }.get(value, str(value))


def material(plan, segment):
    info = segment_info(plan.frame, segment)
    code = info.get("material")
    if not integer(code, 7):
        return None
    if code == 1:
        direction = number(info.get("direction"))
        if direction not in (0, 90):
            return "wood"
        code = 4 if not direction else 3
    if code in (3, 4) and plan.angle in (90, 270):
        code = 7 - code
    return (
        None,
        "wood",
        "tile",
        "wood_vertical",
        "wood_horizontal",
        "carpet",
        "carpet",
        "carpet",
    )[code]


def axis(lo, hi, total, n):
    return {
        "min": lo,
        "max": hi,
        "mid": (lo + hi + 1) // 2,
        "avg": (2 * total + n) // (2 * n),
    }


def layers(plan, px, active):
    data = plan.cells.tobytes()
    width = plan.cells.width
    runs = defaultdict(list)
    count = 0
    for y, i in enumerate(range(0, len(data), width)):
        x = 0
        for cell, items in groupby(data[i : i + width]):
            length = sum(1 for _ in items)
            if cell:
                count += 1
                if count > 150_000:
                    raise ValueError("Too many pixel runs")
                runs[cell].append((x, y, length))
            x += length
    if not runs:
        raise ValueError("Empty map")
    for cell, row in sorted(runs.items()):
        n = sum(r[2] for r in row)
        x = axis(
            min(r[0] for r in row),
            max(x + length - 1 for x, _, length in row),
            sum(length * (2 * x + length - 1) // 2 for x, _, length in row),
            n,
        )
        y = axis(row[0][1], row[-1][1], sum(y * length for _, y, length in row), n)
        kind = {254: "floor", 255: "wall"}.get(cell, "segment")
        meta = {"area": n * px * px}
        if kind == "segment":
            meta.update(segmentId=str(cell), name=plan.rooms[str(cell)])
            if texture := material(plan, cell):
                meta["material"] = texture
            if cell in active:
                meta["active"] = 1
        yield {
            "__class": "MapLayer",
            "type": kind,
            "pixels": [],
            "compressedPixels": [v for r in row for v in r],
            "metaData": meta,
            "dimensions": {"x": x, "y": y, "pixelCount": n},
        }


def encode(plan, live, trail):
    px, rem = divmod(plan.frame.grid, 10)
    w, h = (s * px for s in plan.cells.size)
    if not px or rem or max(w, h) > 6000 or w * h > 24_000_000:
        raise ValueError("Unsupported grid size")
    active = (
        {number(row[0]) for row in entries(live.meta, "sa") if row} if live else set()
    )
    parts = list(layers(plan, px, active))
    entities = []
    for kind, coords in geometry(plan, live, trail):
        label = {"path": "Path", "virtual_wall": "Line"}.get(
            kind, "Point" if len(coords) == 1 else "Polygon"
        )
        points = [
            min((v + 5) // 10, limit - 1)
            for pair in coords
            for v, limit in zip(pair, (w, h))
        ]
        meta = {}
        if kind == "robot_position":
            meta["angle"] = (90 - live.pose[2] - plan.angle) % 360
        if kind == "obstacle":
            meta["label"] = "Obstacle"
        entities.append(
            {
                "__class": label + "MapEntity",
                "type": kind,
                "points": points,
                "metaData": meta,
            }
        )
    total = sum(p["metaData"]["area"] for p in parts)
    doc = {
        "__class": "ValetudoMap",
        "size": {"x": w, "y": h},
        "pixelSize": px,
        "layers": parts,
        "entities": entities,
        "metaData": {"version": 2, "nonce": str(uuid.uuid4()), "totalLayerArea": total},
    }
    payload = zlib.compress(compact(doc).encode())
    if len(payload) > 1 << 20:
        raise ValueError("Map payload too large")
    return payload
