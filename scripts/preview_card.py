"""Serve the card simulator on loopback with an optional local V50 map."""

import argparse
import json
from base64 import b64encode
from dataclasses import replace
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

from PIL import Image

from custom_components.moha import maps, scene

ROOT = Path(__file__).resolve().parents[1]
ASSETS = {
    f"/custom_components/moha/{name}": ROOT / "custom_components/moha" / name
    for name in ("moha-card.js", "moha-floor.js")
}


def preview_data(raw):
    """Prepare display-only rotations without writing anything to the uploads folder."""
    plan = maps.saved_map(raw)
    views = {}
    for angle in range(0, 360, 90):
        delta = (angle - plan.angle) % 360
        cells = plan.cells
        if delta:
            cells = cells.transpose(getattr(Image.Transpose, f"ROTATE_{delta}"))
        view = replace(plan, angle=angle, cells=cells, checksum=f"preview-{angle}")
        views[angle] = {
            "scene": json.loads(scene.encode(view, None, [], None, None)),
            "png": b64encode(maps.render(view, None, [])).decode("ascii"),
        }
    # Never let a user-defined room name terminate the inline JSON element.
    return (
        json.dumps({"angle": plan.angle, "views": views})
        .replace("<", "\\u003c")
        .encode()
    )


class Preview(BaseHTTPRequestHandler):
    data = b"null"

    def do_GET(self):
        host = self.headers.get("Host", "").split(":")[0].lower()
        if host not in ("localhost", "127.0.0.1"):
            self.send_error(403)
            return
        path = urlsplit(self.path).path
        if path in ("/", "/index.html"):
            content = (ROOT / "scripts/preview-card.html").read_bytes()
            content = content.replace(b"<!--LOCAL_MAP-->", self.data)
            mime = "text/html; charset=utf-8"
        elif path in ASSETS:
            content = ASSETS[path].read_bytes()
            mime = "text/javascript"
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--map", type=Path, help="Saved map list (upload index 9)")
    parser.add_argument("--port", type=int, default=8765)
    args = parser.parse_args()
    if args.map:
        if args.map.stat().st_size > maps.MAX_BYTES:
            parser.error("Saved map exceeds size limit")
        Preview.data = preview_data(args.map.read_bytes())
    with ThreadingHTTPServer(("127.0.0.1", args.port), Preview) as server:
        print(f"Preview: http://127.0.0.1:{args.port}/", flush=True)
        server.serve_forever()


if __name__ == "__main__":
    main()
