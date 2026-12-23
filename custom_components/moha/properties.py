"""Translate reported properties and build guarded V50 setting writes."""

import math
import re
from datetime import UTC, datetime, time

from homeassistant.exceptions import HomeAssistantError

from .profile import (
    BINARY_SENSORS,
    CUSTOM,
    DND,
    DND_TIME_FIELDS,
    DRYING,
    FAN,
    FANS,
    MODE,
    MOP_PAD_ATTACHED,
    PROPERTIES,
    SETTINGS,
    SILENT_DRY,
    SMART,
    TASK,
    VOLUME,
    WETNESS,
)
from .protocol import Key, compact, integer, unpack

STATES = {
    (2, 1): dict(
        enumerate(
            (
                "cleaning",
                "idle",
                "paused",
                "error",
                "returning",
                "docked",
                "cleaning",
                "docked",
                "cleaning",
                "returning",
                "docked",
                "cleaning",
                "docked",
            ),
            1,
        )
    ),
    (3, 2): {
        1: "charging",
        2: "not_charging",
        3: "charging_completed",
        5: "returning_to_charge",
    },
    (4, 25): dict(
        enumerate(
            (
                "idle",
                "washing",
                "drying",
                "returning",
                "paused",
                "adding_water",
                "returning_to_drain",
                "returning_to_dry_mop",
            )
        )
    ),
}
CLOCK = re.compile(r"(?:[01][0-9]|2[0-3]):[0-5][0-9]")


def periods(raw):
    entries = unpack(raw)
    if not isinstance(entries, list) or len(entries) > 32:
        return None
    seen = set()
    for item in entries:
        if (
            not isinstance(item, dict)
            or type(decimal(item.get("id"))) is not int
            or decimal(item["id"]) in seen
            or type(item.get("en")) is not bool
        ):
            return None
        seen.add(decimal(item["id"]))
        if (
            not all(
                isinstance(item.get(k), str) and CLOCK.fullmatch(item[k])
                for k in ("st", "et")
            )
            or item["st"] == item["et"]
        ):
            return None
    return entries


def decimal(value):
    if isinstance(value, str) and re.fullmatch(r"[0-9]{1,19}", value):
        return int(value)
    return value


def switch(value):
    value = decimal(value)
    if type(value) is bool or integer(value, 1):
        return bool(value)
    return None


def decode(key: Key, value):
    """Return None, rather than a guessed state, for a malformed property."""
    _, _, unit = PROPERTIES[key]
    if key in SETTINGS:
        if key == DND:
            entries = periods(value)
            if entries is None:
                return None
            if not entries:
                return None, None, None
            first = entries[0]
            return (
                first["en"],
                time.fromisoformat(first["st"]),
                time.fromisoformat(first["et"]),
            )
        if unit is None:
            return switch(value)
        if key == SMART:
            pairs = unpack(value)
            if not isinstance(pairs, list):
                return None
            modes = [
                p.get("v")
                for p in pairs
                if isinstance(p, dict) and p.get("k") == "SmartHost"
            ]
            value = modes[0] if len(modes) == 1 else None
        elif key != MODE:
            value = decimal(value)
        if not integer(value, 2**32 - 1):
            return None
        if key == WETNESS:
            if not 1 <= value <= 32:
                return None
            value = 5 if value < 6 else 27 if value > 26 else 16
        return unit.get(value & 3 if key == MODE else value)
    if key in BINARY_SENSORS and key != MOP_PAD_ATTACHED:
        return switch(value)
    if key == (4, 18) and isinstance(value, str):
        parts = [s.strip() for s in value.split(",")]
        if len(value) <= 255 and all(
            re.fullmatch(r"[0-9]+", s) and integer(int(s)) for s in parts
        ):
            return ",".join(str(int(s)) for s in parts)
        return None
    if key == (5, 1) and type(value) is bool:
        return int(value)
    if unit == "m²" and type(value) is float:
        return value if math.isfinite(value) and value >= 0 else None
    if not integer(value):
        return None
    if key in STATES:
        return STATES[key].get(value)
    if key == MOP_PAD_ATTACHED:
        return value == 0
    if unit == "timestamp":
        return datetime.fromtimestamp(value, UTC) if 0 < value <= 253402300799 else None
    if unit == "%" and value > 100:
        return None
    return value


def guard_keys(key):
    extra = {
        CUSTOM: [SMART],
        WETNESS: [MODE, CUSTOM, SMART],
        MODE: [CUSTOM, SMART],
        DRYING: [SILENT_DRY],
    }
    return [key, TASK, *extra.get(key, [])]


def setting_value(key, requested, current, *, dnd_field=None):
    """Build a write from a fresh read, never from cached entity values."""
    if dnd_field is not None and (key != DND or dnd_field not in DND_TIME_FIELDS):
        raise HomeAssistantError("Unsupported DND time field")
    if key == VOLUME and integer(requested, 100) and requested:
        return requested
    if key == FAN and requested in FANS:
        return FANS.index(requested)
    if key not in SETTINGS:
        raise HomeAssistantError("Unsupported setting")
    options = SETTINGS[key][2]
    if options:
        level = next((k for k, label in options.items() if label == requested), None)
        if level is None:
            raise HomeAssistantError("Unsupported option")
    elif dnd_field is not None:
        if (
            not isinstance(requested, time)
            or requested.tzinfo is not None
            or requested.second
            or requested.microsecond
        ):
            raise HomeAssistantError("Use a robot-local time in whole minutes")
        level = None
    elif type(requested) is not bool:
        raise HomeAssistantError("Expected on or off")
    else:
        level = int(requested)
    before = current.get(key)
    if decode(key, before) is None:
        raise HomeAssistantError("Robot did not report a supported value")
    if not integer(decimal(current.get(TASK)), 0):
        raise HomeAssistantError("Finish the current task before changing this setting")
    if key in (CUSTOM, WETNESS, MODE) and decode(SMART, current.get(SMART)) != "Off":
        raise HomeAssistantError("Turn off CleanGenius first")
    if key in (MODE, WETNESS):
        if switch(current.get(CUSTOM)) is not False:
            raise HomeAssistantError("Turn off customized room cleaning first")
        if key == MODE:
            return (before & ~3) | level
        if decode(MODE, current.get(MODE)) in (None, "Vacuum"):
            raise HomeAssistantError("Select a mopping mode first")
    if key == DRYING and switch(current.get(SILENT_DRY)) is not False:
        raise HomeAssistantError("Turn off silent drying first")
    if key == SMART:
        return compact({"k": "SmartHost", "v": level})
    if key == DND:
        entries = periods(before)
        if not entries:
            raise HomeAssistantError(
                "Create a Do Not Disturb period on the robot first"
            )
        first = entries[0] | (
            {"en": requested}
            if dnd_field is None
            else {dnd_field: requested.isoformat(timespec="minutes")}
        )
        if first["st"] == first["et"]:
            raise HomeAssistantError("DND start and end times must differ")
        return compact([first, *entries[1:]])
    return bool(level) if type(before) is bool else level
