"""Render synthetic MQTT payloads with the parser used by MQTT Vacuum Camera."""
import asyncio
import base64
import io
import json
import logging
import sys
import zlib

from PIL import Image
from valetudo_map_parser.config.colors import ColorsManagement
from valetudo_map_parser.config.shared import CameraSharedManager
from valetudo_map_parser.const import DEFAULT_VALUES
from valetudo_map_parser.hypfer_handler import HypferMapImageHandler


async def main():
    request = json.load(sys.stdin)
    frame = json.loads(zlib.decompress(base64.b64decode(request["map"])))
    entity_types = {entity["type"] for entity in frame["entities"]}
    if not {"no_go_area", "charger_location"} <= entity_types:
        raise RuntimeError("saved-map overlays missing from render fixture")
    live_types = {"robot_position", "path", "obstacle"}
    want_live_types = live_types if request["trail"] else set()
    if (live_types & entity_types) != want_live_types:
        raise RuntimeError("unexpected robot marker, path, or obstacle in render fixture")

    config = {**DEFAULT_VALUES, "show_vac_status": False, "def_context_type": "jpeg"}
    shared = CameraSharedManager("moha-test", config).get_instance()
    shared.vacuum_connection = True
    shared.vacuum_state = request["status"]
    shared.vacuum_battery = "100"
    ColorsManagement(shared).set_initial_colours(config)
    handler = HypferMapImageHandler(shared)
    _, data = await handler.async_get_image(frame, bytes_format=True)

    # The upstream handler can swallow a render error and return its last
    # image, initially a gray rectangle. Require a newly encoded frame.
    image_data = data.get("image", {}).get("binary")
    if not isinstance(image_data, bytes) or not image_data:
        raise RuntimeError(f"no new camera image for status {request['status']!r}")
    with Image.open(io.BytesIO(image_data)) as image:
        if all(lo == hi for lo, hi in image.convert("RGB").getextrema()):
            raise RuntimeError("camera rendered a single-color placeholder")


if __name__ == "__main__":
    logging.basicConfig(level=logging.DEBUG)
    asyncio.run(main())
