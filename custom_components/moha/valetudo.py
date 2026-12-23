"""Optional retained Valetudo v2 output for existing MQTT map consumers."""

import uuid
import zlib
from collections import defaultdict
from itertools import groupby, islice

from .labels import FAULTS
from .maps import entries, geometry, number, orient_grid, packed_cells, segment_info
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


def carpet_rectangles(plan):
    """Coalesce carpet-marked floor cells into rectangles in display grid order."""
    frame = plan.frame
    mask, flag = (
        (3, 3)
        if frame.meta.get("fsm") == 1
        else (128, 128)
        if packed_cells(frame.meta)
        else (64, 64)
    )
    flags = frame.pixels.translate(bytes((p & mask) == flag for p in range(256)))
    if b"\x01" not in flags:
        return
    flags = orient_grid(flags, frame.width, frame.height, plan.angle).tobytes()
    # Use the filtered grid so walls and hidden rooms cannot contribute pixels.
    visible = plan.cells.tobytes().translate(bytes(0 < p < 255 for p in range(256)))
    width, height = plan.cells.size
    open_runs = {}
    for y in range(height):
        start = y * width
        row = (
            a & b
            for a, b in zip(
                flags[start : start + width], visible[start : start + width]
            )
        )
        next_runs = {}
        x = 0
        for carpet, cells in groupby(row):
            end = x + sum(1 for _ in cells)
            if carpet:
                span = (x, end)
                next_runs[span] = open_runs.pop(span, y)
            x = end
        for (x0, x1), y0 in open_runs.items():
            yield x0, y0, x1, y
        open_runs = next_runs
    for (x0, x1), y0 in open_runs.items():
        yield x0, y0, x1, height


def carpet_entities(plan, px):
    # MQTT Vacuum Camera draws carpet PolygonMapEntity objects, not a raster layer.
    # Bound entity growth on highly fragmented grids.
    for x0, y0, x1, y1 in islice(carpet_rectangles(plan), 4096):
        left, top, right, bottom = x0 * px, y0 * px, x1 * px - 1, y1 * px - 1
        if left < right and top < bottom:
            yield {
                "__class": "PolygonMapEntity",
                "type": "carpet",
                "points": [left, top, right, top, right, bottom, left, bottom],
                "metaData": {},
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
    entities = list(carpet_entities(plan, px))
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
            heading = live.pose[2]
            meta["angle"] = (
                (90 - heading - plan.angle) % 360 if heading is not None else 0
            )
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
