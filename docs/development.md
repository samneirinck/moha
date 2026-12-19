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

## Legacy Go bridge

### Domain terms

| Term | Meaning in Moha |
| --- | --- |
| Robot ID | The numeric robot identifier in MQTT topics and the protocol's `did` field. `MOVA_DEVICE_ID` selects a CLI target or seeds service discovery. |
| Bridge ID | Moha's own MQTT client ID, set by `MOHA_DEVICE_ID` and used in `moha/<bridge-id>/availability`. It does not identify a robot. |
| Robot registry | The robot identities Moha remembers for one broker, stored in the `*.devices.json` file. |
| Robot profile | The verified capabilities for an exact robot model. |
| Robot message | A message from the robot's `pair`, `query`, or `status` channel. |
| Home Assistant discovery | MQTT configuration that describes a device and its entities. The robot is the physical device; a battery sensor or vacuum control is an entity. |
| Property, state update, command | A **property** is a value addressed by `SIID.PIID` in the robot protocol. Moha turns property reads and changes into **state updates** for Home Assistant. A **command** requests a change and can translate into a property write or a protocol **action**. |

### Package boundaries

- `cmd/moha`: executable entry point and signal handling.
- `internal/moha`: CLI, HTTP setup, robot profiles and commands, MQTT session orchestration, and Home Assistant publishing.
- `internal/broker`: MQTT URL and TLS validation, client options, and operation timeouts. It knows nothing about robots.
- `internal/robotmap`: saved and live map decoding, room names, pose projection, and PNG/Valetudo rendering. The service owns uploads, watches files, and publishes output over MQTT.
- `internal/capture`: bounded, asynchronous writing of private robot-message captures. The service decides which messages are unhandled.
- `internal/jsonvalue`: shared decoding for robot fields that can arrive as either numbers or strings.

### Add a robot or feature

1. Register the exact model ID in [profiles.go](../internal/moha/profiles.go). Enable only verified capabilities.
2. Add a sensor following [v50.go](../internal/moha/v50.go). One entry drives discovery, startup reads and live updates. For writable settings, see [app_settings.go](../internal/moha/app_settings.go).
3. Put new protocol handling in the feature file, not the MQTT loop. Test that unsupported models cannot issue commands.
4. Remove the matching TODO from [V50](../internal/moha/v50_pending.go) or [LiDAX](../internal/moha/lidax_pending.go).

### Test without hardware

```sh
go test ./...
go test -race -tags=integration -run 'Integration$' -count=1 -timeout=3m ./internal/moha
```

The integration tests use Docker or `MOHA_TEST_MQTT_URL`. **Use an isolated broker** because tests publish retained messages and robot commands.

CI also renders synthetic Moha maps with the same parser version as MQTT Vacuum Camera. This catches renderer failures (such as a valid docked map falling back to a gray image) without needing Home Assistant or private maps. To reproduce locally in a Python 3.14 virtual environment:

```sh
python -m pip install -r internal/moha/testdata/camera-render-requirements.txt
MOHA_TEST_CAMERA_PYTHON=python go test -run '^TestValetudoCameraRenderContract$' -count=1 ./internal/moha
```

Update the parser pin when testing against a newer MQTT Vacuum Camera release.

The [fake V50](../internal/moha/fake_robot_test.go) handles reads, writes and cleaning state changes. The fake mower sends status and rejects commands.
