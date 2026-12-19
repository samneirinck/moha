# Development

## Home Assistant integration

Only `custom_components/moha/` is installed. There is no separate runtime or external Python package to release. `hacs.json` declares the minimum Home Assistant version. The single entry owns a hub; each broker robot ID owns a separate device, RPC reply table, command lock, state cache and floor plan.

- `config_flow.py`: MQTT discovery, setup checks and options.
- `hub.py`, `robot.py`, `protocol.py`: MQTT subscriptions, device lifecycle, state snapshots, commands and wire validation.
- `profile.py`, `properties.py`, `labels.py`: exact-model capabilities, read/write guards and labels. Do not copy vacuum actions to a mower.
- `maps.py`, `floor.py`, `uploads.py`, `valetudo.py`: binary map decoding, localized command validation, upload grants and optional export.
- `entity.py` and the platform modules: native push-only Home Assistant entities.

Use Python 3.14 and install Mosquitto on the test machine. The tests launch an isolated local broker on a temporary port, not your configured broker. Without the executable the live tests skip.

```sh
python3.14 -m venv .venv
. .venv/bin/activate
python -m pip install -r requirements-test.txt
python -m pytest -q
ruff check custom_components scripts tests
ruff format --check custom_components scripts tests
```

For manual testing copy `custom_components/moha` into a test Home Assistant configuration and restart. Do not commit household captures, maps, credentials or robot registries.

## Release

Merge to `main` first. Merging alone never publishes a release. In **Actions → Release → Run workflow**, select **main** and a bump:

- **beta** previews the next minor: `0.1.0-beta.1`, then `0.1.0-beta.2`, etc. Test on hardware with Marketplace pre-releases enabled.
- **minor** publishes the next minor stable version (e.g. `0.1.0`), promoting the current beta series if present.
- **patch** increments the stable patch number. It is blocked while a newer beta is on main to avoid shipping beta changes as a fix.
- **major** increments the major number and resets minor and patch.

Preview locally with `python scripts/release.py plan beta` after fetching tags. Do not edit the manifest version manually. The workflow stages the candidate for tests and Hassfest, runs HACS repository validation, then commits the version and pushes the commit and matching tag atomically. The publishing job needs permission to push to main and create tags and releases. A protected branch or a newer commit on main can prevent the push.

If only GitHub Release creation fails after the tag was pushed, publish **that existing tag** in GitHub Releases with generated notes (mark betas as pre-releases). Do not start a new bump. Review generated notes and put any migration instructions first.

For Marketplace distribution, keep the integration on the public repository’s default branch. The README link adds a custom repository, not a catalog listing. [Marketplace publication guide](https://contributors.home-assistant.io/marketplace/guides/integrations/)
