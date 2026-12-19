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
ruff check custom_components tests
ruff format --check custom_components tests
```

For manual testing copy `custom_components/moha` into a test Home Assistant configuration and restart. Do not commit household captures, maps, credentials or robot registries.

For Marketplace distribution, put the integration on the public repository’s default branch, update `custom_components/moha/manifest.json` and publish a GitHub release matching its version. The README link adds a custom repository, not a catalog listing. [Marketplace publication guide](https://contributors.home-assistant.io/marketplace/guides/integrations/)
