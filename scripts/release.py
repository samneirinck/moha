"""Plan Moha releases from published version tags and stage a manifest for CI."""

import argparse
import json
import re
import subprocess
from pathlib import Path

MANIFEST = Path("custom_components/moha/manifest.json")
VERSION = re.compile(r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-beta\.([1-9]\d*))?")


def next_version(tags, bump):
    stable = (0, 0, 0)
    betas = {}
    for tag in tags:
        if not (match := VERSION.fullmatch(tag)):
            continue
        base = tuple(map(int, match.groups()[:3]))
        if beta := match[4]:
            betas[base] = max(betas.get(base, 0), int(beta))
        else:
            stable = max(stable, base)

    major, minor, patch = stable
    target = {
        "patch": (major, minor, patch + 1),
        "minor": (major, minor + 1, 0),
        "major": (major + 1, 0, 0),
        "beta": (major, minor + 1, 0),
    }[bump]
    if betas and max(betas) > target:
        raise ValueError("A newer beta exists. Promote it with minor before patching.")
    version = ".".join(map(str, target))
    if bump == "beta":
        version += f"-beta.{betas.get(target, 0) + 1}"
    return version


def set_version(path, version):
    if not VERSION.fullmatch(version):
        raise ValueError("Invalid Moha version")
    text = path.read_text(encoding="utf-8")
    manifest = json.loads(text)
    old = manifest["version"]
    updated = text.replace(f'"version": "{old}"', f'"version": "{version}"')
    if json.loads(updated) != {**manifest, "version": version}:
        raise ValueError("Could not update manifest version")
    path.write_text(updated, encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("plan").add_argument(
        "bump", choices=["beta", "patch", "minor", "major"]
    )
    commands.add_parser("set").add_argument("version")
    args = parser.parse_args()
    if args.command == "plan":
        tags = subprocess.check_output(["git", "tag", "--list"], text=True).splitlines()
        print(next_version(tags, args.bump))
    else:
        set_version(MANIFEST, args.version)
