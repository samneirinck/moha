"""V50 unencrypted map frames. Decode and render in the executor, not the HA loop."""

import hashlib
import io
import json
import math
import re
import struct
import zlib
from base64 import b64decode
from dataclasses import dataclass, field, replace
from itertools import islice

from PIL import Image, ImageChops, ImageDraw, ImageFilter

from .protocol import integer

MAX_BYTES = 16 << 20
HEADER = struct.Struct("<HHc3h6x3H2h")
ROOM_TYPES = (
    "",
    "Living Room",
    "Primary Bedroom",
    "Study",
    "Kitchen",
    "Dining Hall",
    "Bathroom",
    "Balcony",
    "Corridor",
    "Utility Room",
    "Closet",
    "Meeting Room",
    "Office",
    "Fitness Area",
    "Recreation Area",
    "Secondary Bedroom",
)
COLORS = ["#80b8eb", "#f6bc8a", "#91cca5", "#c6a8e4", "#eea6b5", "#7bc8c4", "#ecd885"]


def number(value):
    if isinstance(value, str) and re.fullmatch(r"-?[0-9]{1,19}", value):
        return int(value)
    return value if type(value) is int else None


def room_name(room, segment):
    name = room.get("name")
    if isinstance(name, str) and 0 < len(name) <= 172:
        try:
            raw = b64decode(name, validate=True)
            if raw and len(raw) <= 128:
                return raw.decode()
        except ValueError:
            pass
    kind, index = room.get("type"), room.get("index")
    if integer(kind, len(ROOM_TYPES) - 1) and kind:
        return ROOM_TYPES[kind] + (
            f" {index + 1}" if integer(index, 999) and index else ""
        )
    return f"Room {segment}"


def packed_cells(meta):
    return any(k in meta for k in ("saveMapId", "cover", "diff", "curtain"))


def cell(p, meta):
    if meta.get("fsm") == 1:
        if p < 4:
            return (0, 254, 255, 254)[p]
        room = p >> 2
        return {61: 0, 62: 254, 63: 255}.get(room, room)
    if packed_cells(meta):
        room = p & 31
        if room and p & 96:
            return 255
        return 254 if room == 31 else room
    return 255 if p & 128 else p & 63


@dataclass
class Frame:
    floor: int
    stream: int
    sequence: int
    pose: tuple[int, int, int | None] | None
    grid: int
    width: int
    height: int
    left: int
    top: int
    meta: dict
    pixels: bytes
    pose_source: str = "live"

    def contains(self, live):
        if not live or live.floor != self.floor or not live.pose:
            return False
        x, y, _ = live.pose
        return (
            0 <= x - self.left < self.width * self.grid
            and 0 <= y - self.top < self.height * self.grid
        )


def decode_frame(encoded, saved=False, *, overlay=False):
    if not isinstance(encoded, (bytes, str)) or len(encoded) > MAX_BYTES:
        raise ValueError("Invalid map frame")
    try:
        if isinstance(encoded, str):
            encoded = encoded.encode("ascii")
        blob = b64decode(
            encoded.strip().rstrip(b"=")
            + b"=" * (-len(encoded.strip().rstrip(b"=")) % 4),
            altchars=b"-_",
            validate=True,
        )
        decoder = zlib.decompressobj()
        data = decoder.decompress(blob, HEADER.size + 4_000_000 + (2 << 20) + 1)
    except zlib.error as err:
        raise ValueError("Invalid zlib frame") from err
    if not decoder.eof or len(data) < HEADER.size:
        raise ValueError("Truncated or oversized frame")
    stream, seq, kind, x, y, heading, grid, w, h, left, top = HEADER.unpack_from(data)
    if not overlay and kind != b"I" and (saved or kind != b"P"):
        raise ValueError("Unsupported frame type")
    if w * h > 4_000_000 or (not w * h and (saved or kind != b"P" or w != h)):
        raise ValueError("Invalid frame dimensions")
    end = HEADER.size + w * h
    if not 0 <= len(data) - end <= 2 << 20:
        raise ValueError("Invalid grid or metadata size")
    tail = data[end:].strip(b" \r\n\t\x00")
    meta = json.loads(tail) if tail else {}
    if not isinstance(meta, dict):
        raise ValueError("Invalid metadata")
    origin = meta.get("origin")
    if (
        isinstance(origin, list)
        and len(origin) >= 2
        and all(type(n) is int and -32768 <= n <= 32767 for n in origin[:2])
    ):
        left, top = origin[:2]
    floor = number(meta.get("curid"))
    pose = (
        None
        if 32767 in (x, y, heading) or meta.get("nr") is True or number(meta.get("nr"))
        else (x, y, heading)
    )
    pixels = data[HEADER.size : end] if saved else b""
    return Frame(
        stream if saved or floor is None else floor,
        stream,
        seq,
        pose,
        grid,
        w,
        h,
        left,
        top,
        meta,
        pixels,
    )


@dataclass
class Plan:
    frame: Frame
    angle: int
    checksum: str
    rooms: dict[str, str]
    cells: Image.Image
    hidden: dict[str, str] = field(default_factory=dict)
    mask: Image.Image | None = None

    @property
    def version(self):
        # Invalidate the card's cached room grid without changing the map checksum
        # used for command verification with the robot.
        if not self.hidden:
            return self.checksum
        ids = ",".join(sorted(self.hidden)).encode()
        return f"{self.checksum}-{zlib.crc32(ids):08x}"

    def hiding(self, ids):
        """Create a display/export plan without modifying the robot's file."""
        hidden = {k: v for k, v in self.rooms.items() if k in ids}
        if not hidden:
            return self
        rooms = {k: v for k, v in self.rooms.items() if k not in hidden}
        if rooms:
            # Remove walls next to hidden rooms, keeping shared walls and
            # unsegmented space (e.g. underneath visible furniture) intact.
            visible = self.cells.point(
                [255 if str(i) in rooms else 0 for i in range(256)]
            )
            mask = self.cells.point(
                [255 if str(i) in hidden else 0 for i in range(256)]
            )
            expand = ImageFilter.MaxFilter(5)
            border = ImageChops.subtract(mask.filter(expand), visible.filter(expand))
            mask = ImageChops.lighter(mask, border)
        else:
            mask = Image.new("L", self.cells.size, 255)
        cells = self.cells.copy()
        cells.paste(0, (0, 0, *cells.size), mask)
        return replace(self, rooms=rooms, hidden=hidden, cells=cells, mask=mask)

    def visible(self, *points):
        """Omit overlays intersecting the mask, including lines crossing a room."""
        if self.mask is None:
            return True
        grid = self.frame.grid
        w, h = self.cells.size
        xs = [min(w - 1, max(0, int(x // grid))) for x, _ in points]
        ys = [min(h - 1, max(0, int(y // grid))) for _, y in points]
        left, top, right, bottom = min(xs), min(ys), max(xs) + 1, max(ys) + 1
        if right - left == bottom - top == 1:
            return not self.mask.getpixel((left, top))
        # Bound work for malformed metadata containing thousands of large shapes.
        if (right - left) * (bottom - top) > 65536:
            return False
        return not self.mask.crop((left, top, right, bottom)).getbbox()

    def walkable(self, a, b):
        """Check a short segment between reported poses against the visible grid."""
        start, end = self.project(a), self.project(b)
        if start is None or end is None or not self.visible(start, end):
            return False
        x, y = start
        dx, dy = end[0] - x, end[1] - y
        grid = self.frame.grid
        width, height = self.cells.size
        steps = max(1, math.ceil(2 * max(abs(dx), abs(dy)) / grid))
        return all(
            0
            < self.cells.getpixel(
                (
                    min(width - 1, int((x + dx * (i / steps)) // grid)),
                    min(height - 1, int((y + dy * (i / steps)) // grid)),
                )
            )
            < 255
            for i in range(steps + 1)
        )

    def unproject(self, u, v):
        """Map image coordinates in ten-thousandths to robot millimetres."""
        f = self.frame
        x, y = ((u, 10000 - v), (10000 - v, 10000 - u), (10000 - u, v), (v, u))[
            self.angle // 90
        ]
        return (
            f.left + round(x * f.width * f.grid / 10000),
            f.top + round(y * f.height * f.grid / 10000),
        )

    def project(self, point):
        f = self.frame
        x, y = point[0] - f.left, point[1] - f.top
        w, h = f.width * f.grid, f.height * f.grid
        if not 0 <= x <= w or not 0 <= y <= h:
            return None
        a, b = ((x, h - y), (h - y, w - x), (w - x, y), (y, x))[self.angle // 90]
        return a, b


def orient_grid(data, width, height, angle):
    image = Image.frombytes("L", (width, height), data).transpose(
        Image.Transpose.FLIP_TOP_BOTTOM
    )
    return (
        image.transpose(getattr(Image.Transpose, f"ROTATE_{angle}")) if angle else image
    )


def saved_map(raw):
    if not 0 < len(raw) <= MAX_BYTES:
        raise ValueError("Invalid map size")
    doc = json.loads(raw)
    entries = doc.get("mapstr") if isinstance(doc, dict) else None
    if not isinstance(entries, list) or not 1 <= len(entries) <= 16:
        raise ValueError("Invalid map list")
    floor = number(doc.get("curr_id"))
    if floor is None and len(entries) != 1:
        raise ValueError("Missing current floor")
    for item in entries:
        if not isinstance(item, dict):
            continue
        try:
            f = decode_frame(item.get("map"), True)
        except ValueError:
            continue
        if floor is not None and f.floor != floor:
            continue
        angle = number(item["angle"]) if item.get("angle") is not None else 0
        if angle is None or angle % 90 or not f.grid:
            raise ValueError("Invalid rotation or grid")
        angle %= 360
        pixels = f.pixels.translate(bytes(cell(p, f.meta) for p in range(256)))
        cells = orient_grid(pixels, f.width, f.height, angle)
        rooms = {}
        for segment in sorted(set(pixels) - {0, 254, 255}):
            room = segment_info(f, segment)
            rooms[str(segment)] = room_name(room, segment)
        # Compare with property 6.8, a file version marker, not authentication.
        return Plan(
            f, angle, hashlib.md5(raw, usedforsecurity=False).hexdigest(), rooms, cells
        )
    raise ValueError("Active map missing")


def segment_info(frame, segment):
    info = frame.meta.get("seg_inf")
    room = info.get(str(segment)) if isinstance(info, dict) else None
    return room if isinstance(room, dict) else {}


def entries(meta, key):
    items = meta.get(key) if isinstance(meta, dict) else None
    return (
        [v for v in items[:256] if isinstance(v, list)]
        if isinstance(items, list)
        else []
    )


def shapes(plan, live):
    meta = plan.frame.meta
    yield "charger_location", meta.get("charger")
    for key, kind in (
        ("rect", "no_go_area"),
        ("mop", "no_mop_area"),
        ("addcpt", "carpet"),
        ("line", "virtual_wall"),
    ):
        for coords in entries(meta.get("vw"), key):
            yield kind, coords
    if live:
        for coords in entries(live.meta.get("da2"), "areas"):
            yield "active_zone", coords
        for key in ("ai_obstacle", "laser_obstacle"):
            for coords in entries(live.meta, key):
                yield "obstacle", coords


def shape_values(coords, size):
    if not isinstance(coords, list) or len(coords) < size:
        return None
    try:
        values = [float(v) for v in coords[:size]]
    except ValueError, TypeError, OverflowError:
        return None
    if all(-32768 <= v < 32767 for v in values):
        return [round(v) for v in values]
    return None


def rectangle(values):
    x, y, a, b = values
    if x != a and y != b:
        x, a = sorted((x, a))
        y, b = sorted((y, b))
        return [(x, y), (a, y), (a, b), (x, b)]
    return None


def detected_carpets(meta):
    polygons = meta.get("carpet_polygon")
    outlines = meta.get("carpet_info")
    if isinstance(polygons, dict) and polygons:
        for row in islice(polygons.values(), 256):
            coords = row[0] if isinstance(row, list) and row else None
            if (
                isinstance(coords, list)
                and 8 <= len(coords) <= 4096
                and not len(coords) % 2
            ):
                if values := shape_values(coords, len(coords)):
                    points = list(zip(values[::2], values[1::2]))
                    if len(set(points)) >= 3:
                        yield points
    elif isinstance(outlines, dict):
        for row in islice(outlines.values(), 256):
            if (values := shape_values(row, 4)) and (points := rectangle(values)):
                yield points


def shape_points(plan, live):
    for kind, coords in shapes(plan, live):
        size = 2 if kind in ("charger_location", "obstacle") else 4
        if not (values := shape_values(coords, size)):
            continue
        if size == 2:
            yield kind, [tuple(values)]
        elif kind == "virtual_wall":
            start, end = tuple(values[:2]), tuple(values[2:])
            if start != end:
                yield kind, [start, end]
        elif points := rectangle(values):
            yield kind, points
    meta = plan.frame.meta
    if (
        live
        and live.floor == plan.frame.floor
        and ("carpet_polygon" in live.meta or "carpet_info" in live.meta)
    ):
        meta = live.meta
    for points in detected_carpets(meta):
        yield "carpet", points


def geometry(plan, live, trail):
    """Project only complete, in-bounds shapes. Leave gaps in incomplete paths."""
    for kind, points in shape_points(plan, live):
        projected = [plan.project(p) for p in points]
        if None not in projected and plan.visible(*projected):
            yield kind, projected
    for path in trail:
        run = []
        for point in path:
            xy = plan.project(point)
            visible = xy is not None and plan.visible(xy)
            if not visible or (run and not plan.visible(run[-1], xy)):
                if len(run) > 1:
                    yield "path", run
                run = []
            if visible:
                run.append(xy)
        if len(run) > 1:
            yield "path", run
    if plan.frame.contains(live):
        point = plan.project(live.pose)
        if plan.visible(point):
            yield "robot_position", [point]


def paths(text):
    if not isinstance(text, str) or len(text) > 256 << 10:
        return []
    runs = []
    pos = 0
    for m in re.finditer(r"([MWSLl])(-?[0-9]{1,5}),(-?[0-9]{1,5})", text):
        x, y = int(m[2]), int(m[3])
        if m.start() != pos or min(x, y) < -32768 or max(x, y) > 32767:
            return []
        pos = m.end()
        if m[1] != "L":
            runs.append([(x, y)])
        elif runs:
            a, b = runs[-1][-1]
            runs[-1].append((a + x, b + y))
    return runs if pos == len(text) else []


class Trail:
    def __init__(self):
        self.runs = []
        self.last = None
        self.last_added = False

    def observe(self, frame, walkable=None):
        text = frame.meta.get("tr")
        text = text if isinstance(text, str) else ""
        stamp = number(frame.meta.get("timestamp_ms")) or 0
        stream = (frame.floor, frame.stream)
        pose = frame.pose[:2] if walkable and frame.pose else None
        adjacent = False
        old_stamp, old_pose = 0, None
        if self.last:
            old_stream, old_seq, old_stamp, old_text, old_pose = self.last
            if stream == old_stream:
                if (stamp and old_stamp > stamp) or (
                    frame.sequence == old_seq
                    and stamp == old_stamp
                    and text == old_text
                ):
                    return
                adjacent = frame.sequence == (old_seq + 1) % 65536

        incoming = paths(text)
        # Some V50 passes report motion but no line ('tr' is empty or just a
        # continuation point). Use nearby, consecutive poses on known floor
        # cells; never fill in a missing frame or extrapolate from one point.
        sampled = (
            adjacent
            and old_pose
            and pose
            and old_pose != pose
            and old_stamp
            and 0 < stamp - old_stamp <= 6000
            and (
                not text
                or (
                    text.startswith("l")
                    and len(incoming) == 1
                    and len(incoming[0]) == 1
                )
            )
        )
        if sampled:
            points = [old_pose, *(incoming[0] if incoming else []), pose]
            edges = [(a, b) for a, b in zip(points, points[1:]) if a != b]
            sampled = sum(math.dist(a, b) for a, b in edges) <= 1200 and all(
                walkable(a, b) for a, b in edges
            )
            if sampled:
                incoming = [[edges[0][0], *(b for _, b in edges)]]

        if incoming and adjacent and self.last_added:
            tail = self.runs[-1][-1]
            head = incoming[0][0]
            if (sampled and tail == head) or (
                not sampled and text.startswith("l") and math.dist(tail, head) <= 250
            ):
                incoming[0] = self.runs.pop() + incoming[0][int(tail == head) :]
        self.last = stream, frame.sequence, stamp, text, pose
        self.last_added = bool(incoming)
        if not incoming:
            return
        self.runs = (self.runs + incoming)[-4096:]
        extra = sum(map(len, self.runs)) - 65536
        while extra > 0:
            run = self.runs.pop(0)
            if extra < len(run):
                self.runs.insert(0, run[extra:])
            extra -= len(run)


def render(plan, live, trail):
    """Native HA image; no separate dashboard integration needed."""
    active = (
        {number(row[0]) for row in entries(live.meta, "sa") if row} if live else set()
    )
    img = plan.cells.convert("P")
    palette = [(0, 0, 0), (49, 62, 81), (209, 222, 230)]
    colors = [tuple(bytes.fromhex(c[1:])) for c in COLORS]
    palette = (
        [palette[0]]
        + [
            (137, 234, 225) if n in active else colors[(n - 1) % 7]
            for n in range(1, 254)
        ]
        + palette[1:][::-1]
    )
    img.putpalette(bytes(c for rgb in palette for c in rgb))
    img.info["transparency"] = 0
    scale = min(5, 1200 / max(img.size))
    img = img.resize(
        tuple(max(1, round(n * scale)) for n in img.size), Image.Resampling.NEAREST
    ).convert("RGBA")
    draw = ImageDraw.Draw(img, "RGBA")
    colors = {
        "no_go_area": "#d74343",
        "no_mop_area": "#3876ba",
        "active_zone": "#33ae70",
        "carpet": "#c18a44",
        "virtual_wall": "#cb3838",
        "path": "#ffffff",
        "charger_location": "#17885d",
        "robot_position": "#1868ce",
        "obstacle": "#eb7b26",
    }
    for kind, points in geometry(plan, live, trail):
        xy = [
            (round(x * scale / plan.frame.grid), round(y * scale / plan.frame.grid))
            for x, y in points
        ]
        color = colors[kind]
        if len(xy) == 1:
            x, y = xy[0]
            r = 7 if kind == "robot_position" else 4
            draw.ellipse(
                (x - r, y - r, x + r, y + r), fill=color, outline="white", width=2
            )
        elif kind in ("path", "virtual_wall"):
            draw.line(xy, fill=color, width=2)
        else:
            draw.polygon(xy, outline=color, width=2)
    if plan.mask is not None:
        img.paste(
            (0, 0, 0, 0),
            (0, 0, *img.size),
            plan.mask.resize(img.size, Image.Resampling.NEAREST),
        )
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    return buf.getvalue()
