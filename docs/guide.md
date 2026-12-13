# Moha setup and reference

## Adding robots and features

Start in [`internal/moha/profiles.go`](../internal/moha/profiles.go). A profile lists what a specific model supports **in addition to** the common behavior for its kind. Unknown vacuums keep their basic telemetry and Find Robot button. Mowers do not inherit vacuum behavior.

1. For a new MOVA or Dreame vacuum, add its exact model ID to `robotProfiles`. Start with only verified sensors, using `v50.go` as a format example. Do not copy controls based on a similar model name.
2. A `scalarSensor` row drives Home Assistant discovery, startup reads, and live updates. Add optional code labels via `labels`. A compatible switch or select goes in the profile's `settings` list; check the write constraints in `app_settings.go` first.
3. Enable control and map flags only for compatible protocols. Fan and volume writes need matching readback sensors. For a different wire format, add a decoder or command handler in the feature file rather than checking model names in MQTT code.
4. Test with `go test ./...`. See `profiles_test.go` for a sensor-only example and command isolation checks.

**Planned features:** [`v50_pending.go`](../internal/moha/v50_pending.go) and [`lidax_pending.go`](../internal/moha/lidax_pending.go) group TODOs by workflow. These entries are not advertised or executable. When adding a feature, verify it on the target model, add tests, and remove its pending entry.

**Code map:** `mova.go` parses robot messages, `devices.go` remembers identities, and `mqtt.go` schedules work. `discovery.go` describes entities. `initial.go` decodes both startup and pushed properties. `native_vacuum.go` routes vacuum commands; `properties.go` handles property reads, writes and confirmation. A new robot kind or non-MIOT protocol needs its own behavior, not just a profile entry.

## Mosquitto setup for MOVA

Use the same broker as Home Assistant; no bridge is needed. If your existing Mosquitto listener already allows anonymous clients, add the TLS listener as shown below. Leave any existing authentication settings in place.

```conf
listener 1883
allow_anonymous true

listener 19974
certfile /mosquitto/certs/fullchain.pem
keyfile /mosquitto/certs/privkey.key
```

1. Mount the robot-compatible certificate chain and matching private key read-only at `/mosquitto/certs`. Keep the key out of Git.
2. Restrict port `19974` to the robot's IP or isolated VLAN. TLS does **not** authenticate MQTT clients in this setup.
3. Publish `19974:19974` if using Docker, restart Mosquitto, and point the robot's existing broker hostname at your broker in local DNS. Use the port your robot expects (typically `19974` for MOVA or `19973` for Dreame).
4. Power-cycle the robot and check for events on the existing listener:

   ```sh
   mosquitto_sub -h BROKER_HOST -v -t '/pair/#' -t '/status/#'
   ```

## Connect Moha

Moha uses `MQTT_URL` first, then any saved broker URL, then `mqtt://localhost:1883`. Use the same broker as Home Assistant, not the robot's TLS listener. If Mosquitto runs on another host (or another container), set its address explicitly:

```sh
MQTT_URL=mqtt://BROKER_HOST:1883 mise run dev
```

With MQTT discovery enabled in Home Assistant, Moha creates a separate device for each supported robot ID it sees on live `/pair/`, `/status/`, or `/query/` traffic. A `dev_start` is not required for discovery. The model comes from the MQTT topic. Moha remembers discovered IDs, models, and firmware in `config.json.devices.json` (next to the config; keep it on the same persistent volume). It republishes known devices on startup without waiting for robot traffic. The registry is scoped to the broker endpoint and does not store credentials or property values. Moha acknowledges `dev_start` and answers `local.query_time` with the host's current Unix time in seconds. Other queries can trigger discovery but are not answered unless explicitly supported below.

- **Vacuums:** vacuum entity, firmware and battery sensors, and a **Find Robot** button. The V50 supports native Home Assistant vacuum controls, suction, and room cleaning; other vacuum models remain read-only. On startup, broker reconnect, or discovery, Moha reads state, battery, fault code, charging status, task status code, and dock status. For the V50 Ultra (`mova.vacuum.r2582a`) it also reads current cleaning time/area, activity and warning codes, dock and tank statuses, brush/filter/sensor/wheel maintenance, lifetime cleaning statistics, and selected settings. Reads use local MQTT `get_properties` in batches of at most 12. Recognized `properties_changed` messages update the same entities; values the robot does not push remain snapshots until the next read. V50 status sensors show readable labels (for example, clean water tank `2` → `Low water`). Unrecognized codes are shown with their number rather than guessed. The original codes remain on the same MQTT topics and in the `raw_code` string attribute; HA automations comparing numeric sensor states should use that attribute instead. Multiple extended faults show the first title and the number of additional faults. Unsupported or invalid readings do not publish a state. No periodic polling, cloud history, photos, or map-frame fetches.
- **Mowers:** a separate device with model metadata and a firmware sensor. Mower state and controls aren't mapped yet; vacuum properties and actions are not applied to mowers.

**Native MQTT vacuum controls (V50):** Start, Pause, Stop, Return to base, Locate, Spot clean, and Set fan speed are available on the existing vacuum entity. Fan speeds are Quiet, Standard, Strong and Turbo; the entity shows the reported suction level, not the requested value. Locate uses the same audible prompt as Find Robot.

Home Assistant versions with MQTT segment support can map the vacuum's named rooms to HA areas and use native area cleaning. Moha loads room IDs from `uploads/<DID>/9` even if neither map-rendering option is set. Before starting room or spot cleaning, it compares that file's checksum with the robot's current `6.8` map reference; if it differs, refresh the local `/9` rather than guessing room IDs. Spot clean requires a fresh position inside the map while the robot is idle or paused; it will not guess a position at the dock. Rejected commands are logged by Moha.

`vacuum.send_command` supports only `request_map` (read-only map refresh) and `clean_segment` with `params: {segments: [1, 2], repeats: 1}` (repeats defaults to 1, range 1–3). It is not a raw robot command interface. No mapping, map edits, zone, or go-to-point controls are exposed. These actions do not require MQTT Vacuum Camera or a separate HA integration.

With broker ACLs, allow HA to publish non-retained commands under `moha/mova/<DID>/vacuum/`: `set`, `fan_speed/set`, `segments/set`, and `send_command`. Allow Moha to subscribe to the same topics for its devices.

**Cleaning mode (V50):** The HA **Cleaning mode** selector offers **Vacuum**, **Mop**, **Vacuum and mop**, and **Mop after vacuuming**. Change it with no active task, and with CleanGenius and customized room cleaning off. Moha changes only the mode bits of the robot's packed setting, preserves the other settings, and reads back the result. Wait for HA to show the new mode before starting a clean. If using MQTT ACLs, allow HA to publish to `moha/mova/<DID>/cleaning_mode/set` and Moha to subscribe to `moha/mova/+/cleaning_mode/set`.

**Other V50 settings:** Home Assistant also discovers CleanGenius, customized room cleaning, mop wetness, mop drying duration, carpet boost, clean carpets first, child lock, automatic detergent, smart mop washing, automatic dust bag drying, battery charge limit, and Do Not Disturb options. The DND switch changes only the first existing period; it does not create, delete, or change its hours. Settings need a successful fresh read from the robot and no active task, and use confirmed readback. Unsupported firmware values stay unknown and are not written. Mop wetness and drying duration preserve mode restrictions. Allow `moha/mova/<DID>/settings/+/set` in broker ACLs if needed. Map management, camera/privacy settings, and other hardware-dependent options are not part of this set.

**Speaker volume (V50):** Home Assistant also discovers a writable number slider (1–100%, step 1). It writes only the local volume setting (`7.1`) and reads it back; it does not play a test sound. The existing volume sensor remains available. With broker ACLs, allow Home Assistant to publish to `moha/mova/<DID>/volume/set` and Moha to subscribe to `moha/mova/+/volume/set`.

**Find Robot** requests the audible locator prompt without moving the vacuum or changing settings. Availability follows Moha's broker connection, not each robot's connection. If you use broker ACLs, allow Moha to subscribe to `/pair/+/#`, `/status/+/#`, `/query/+/#`, and `moha/mova/+/find_robot/set`. Home Assistant publishes button presses on `moha/mova/<DID>/find_robot/set`; Moha publishes to `/result/<DID>/` and `/ctrl/<DID>/` and reads command replies from `/recv/<DID>/#`.

Web setup only configures the broker. An optional default DID can still be set in `config.json` as `"mova_device_id"`, or on startup:

```sh
MOVA_DEVICE_ID=1234567890 mise run dev
```

This registers a device before its first message and sets a CLI default, but does not limit discovery to that ID. Moha waits for a model-bearing message before adding model-specific entities.

## Testing without hardware

`go test ./...` runs the unit tests, including the robot fixtures in `internal/moha/fake_robot_test.go`. To run the service and simulated robots over MQTT with a disposable broker (requires Docker):

```sh
go test -race -tags=integration -run '^TestMQTTIntegration$' -count=1 -timeout=3m ./internal/moha
```

Alternatively set `MOHA_TEST_MQTT_URL` to an **isolated test broker**, never a household broker. The test publishes retained discovery and state. The V50 fixture stores properties, answers reads and writes, and pushes cleaning state changes. The LiDAX fixture announces itself and sends sample status; any command to it fails the test. These are protocol fixtures, not a way to verify hardware behavior.

## Unknown robot messages

Search the service logs for `unknown robot message`. Each entry includes the device ID, model when recognized, MQTT channel, method and reason. Property and event messages include numeric service, property or event IDs when available. An `unhandled property` can also mean a known property arrived with an unexpected value. Raw topics, payloads and property values are not logged.

Each MQTT session logs a signature once per ten-minute window, up to 256 distinct signatures per window. Retained messages are ignored. Redact device IDs before sharing logs.

### Robot message capture

Moha saves unhandled robot messages by default. Look for `moha-robots-*.jsonl` beside your configuration file. The startup log shows the exact path.

| `MOHA_CAPTURE` | What gets saved |
| --- | --- |
| Unset or `unknown` | Full messages containing unsupported methods, events, properties or invalid envelopes |
| `all` | All non-retained `/pair/`, `/query/` and `/status/` messages up to 256 KiB |
| `off` | Nothing |

Restart after changing the setting. Each run creates a new file and stops recording at 32 MiB. Old files are not automatically deleted.

#### Investigate a feature

Use `all`, change one setting on the robot, and note the time. Compare the messages immediately before and after the change:

```sh
jq -c '[.time, .payload.data.method?, .payload.data.params?]' moha-robots-*.jsonl
```

Each record includes a UTC timestamp, full topic, payload and optional reason. Repeats are preserved. Non-JSON data uses `payload_base64`.

**Keep these files private.** They are owner-only (`0600`) but unencrypted. Remove account IDs, tokens, maps and personal data before turning samples into test fixtures.

## Local V50 map uploads (optional)

Set `MOVA_UPLOAD_BASE_URL=http://192.168.1.20:8080` to the origin **as seen by the robot**, then restart Moha. This uses the existing HTTP listener (`HTTP_ADDR`, default `:8080`); publish or route that port if running in a container. Leave the variable unset to disable uploads. Keep the listener on a trusted LAN; do not expose it to the internet or log the full upload URLs.

Moha answers `_sync.gen_tmp_presigned_url` with an expiring `/uploads/<uuid>` URL per requested index. The UUID is a bearer token, expires after one hour, and is consumed after a successful PUT. Moha stores up to 16 MiB per file at `uploads/<DID>/<index>` next to `MOHA_CONFIG`, replacing the previous file at that index. The upload endpoint never returns stored files. This does not handle cloud storage, logs, or photos.

### Show the saved map in Home Assistant

Set `MOVA_PUBLISH_MAP=1` and restart Moha. Put the saved-map list at `uploads/<DID>/9` next to `MOHA_CONFIG` (keep an untouched backup elsewhere). You can do this with uploads disabled: `MOVA_UPLOAD_BASE_URL` is **not** required for a file you already downloaded. Moha discovers **Saved map** as an MQTT `image` entity on the V50 device, selecting the active map from the file and rendering a room-colored floor plan. This is a static saved map, not a live position or camera feed. It refreshes when the file changes and doesn't call the robot or MOVA cloud. Encrypted frames and map lists that contain only external object references are not supported.

The PNG is retained on `moha/mova/<DID>/saved_map/image`, so restrict read access on the broker to clients that should see your floor plan. If using ACLs, also permit Moha to publish `homeassistant/image/moha_mova_<DID>/saved_map/config` and Home Assistant to subscribe. To retract a published image, move the local `/9` file out of `uploads/` while map publishing is still enabled and let Moha clear the retained image and discovery config before turning the option off. If Moha is already stopped, you can instead clear both retained topics with empty retained publications.

### MQTT Vacuum Camera (experimental)

Set `MOVA_PUBLISH_VALETUDO_MAP=1` and restart Moha. Leave `MOVA_PUBLISH_MAP` unset to use only MQTT Vacuum Camera; the old native saved-map image is removed in this mode. Set both flags if you want both views. In **MQTT Vacuum Camera**, add an entry and select the existing Moha MQTT vacuum. Moha exports the active `/9` map as Valetudo v2 zlib-compressed JSON on `moha/mova/<DID>/MapData/map-data`, with the segment-name dictionary on `moha/mova/<DID>/MapData/segments`. MQTT Vacuum Camera should use `moha/mova/<DID>` as the base topic. With this option enabled, HA’s device software label reads **Valetudo-compatible map adapter (Moha)** so MQTT Vacuum Camera selects Hypfer map decoding instead of Rand256. This label describes the adapter, not the robot firmware (the Firmware sensor still shows that). Reload the MQTT Vacuum Camera entry after Moha republishes discovery. With ACLs, allow Moha to publish both topics and `moha/mova/<DID>/$state`, and allow Home Assistant to subscribe.

This is a read-only format adapter, not Valetudo firmware. The floor, wall and room layers come from the saved map. The robot marker comes from fresh local live-map frames, received via MQTT or a referenced local upload. If no fresh pose is pushed while the V50 reports cleaning or returning, Moha requests at most one read-only full frame every 10 seconds. A frame must match the saved map ID and contain a position inside that map; the marker disappears after 25 seconds without fresh position data. If the robot is docked or the firmware sends an empty frame response, the map can show without a marker. No cleaning path or map controls are exported; no robot commands are accepted on Valetudo topics. Use the standard Home Assistant vacuum actions for Start, Pause, Stop, and Return to base. Both map payloads are retained; removing the file while publishing is enabled clears both. If you disable the option before doing that, clear those two retained topics manually as well if you want to retract the floor plan.

## Robot CLI

```sh
mise exec -- go run ./cmd/moha --device 1234567890 get
mise exec -- go run ./cmd/moha --device 1234567890 get 2.1 3.1
mise exec -- go run ./cmd/moha --device 1234567890 action play-test-sound
mise exec -- go run ./cmd/moha --device 1234567890 action find-robot
mise exec -- go run ./cmd/moha --device 1234567890 action request-map
mise exec -- go run ./cmd/moha --device 1234567890 action request-saved-map
mise exec -- go run ./cmd/moha --device 1234567890 get audio-diagnostics
```

If you install the binary with `go install ./cmd/moha`, use `moha` in place of `mise exec -- go run ./cmd/moha`.

- `get` (alias: `properties`) reads state, error, battery, charging, and task status by default. To select properties, pass up to 12 `SIID.PIID` pairs.
- `get audio-diagnostics` reads state, fault, DND settings, volume, voice pack and change status, and timezone without changing anything.
- `action play-test-sound` requests the built-in test sound; `action find-robot` requests the locator prompt. Neither takes arguments, changes settings, or moves the robot. A successful reply does not confirm the speaker made a sound. Raw actions and property writes are not exposed.

`action request-map` asks the V50 for one full frame (`6/1`). It does not start a mapping run or move the robot. If the first reply contains only a robot timestamp, the CLI tries up to three follow-ups five seconds apart using that timestamp. It prints the final action reply and exits nonzero if no inline frame or object reference was returned. Any separate MQTT message or HTTP upload still arrives independently. The default total timeout for this action is 25 seconds. A docked robot may not deliver a frame, and the request does not force fresh upload URLs.

`action request-saved-map` sends a `T` frame request for the saved map without moving the robot or editing maps. The reply acknowledges the request only. Watch for an index `9` upload to the running Moha service; success does not guarantee a fresh upload.

The CLI uses `MQTT_URL` or the saved broker config. Omit `--device` if `MOVA_DEVICE_ID` or `mova_device_id` is set. The robot must already be connected. The CLI prints the robot's result as JSON and exits nonzero on rejection or timeout; a partial property read still prints all returned values. Options go before the command, e.g. `--timeout 15s` to override the default deadline.
