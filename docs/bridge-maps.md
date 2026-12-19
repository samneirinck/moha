# V50 maps

Place the saved map list at `uploads/<ROBOT_ID>/9` beside the configuration file, using the robot's numeric ID. Keep a backup. Room cleaning checks the file against the robot's current map, even when display is disabled.

## Get maps from the robot

Skip this step if you already have the file.

1. Set `MOVA_UPLOAD_BASE_URL=http://192.168.1.20:8080` using Moha's address as seen by the robot. Keep the listener on a trusted LAN.
2. Restart Moha and run the [CLI](cli.md) action `request-saved-map`.
3. Check for a new `9` file. An acknowledgment doesn't guarantee an upload.

Upload URLs are single-use secrets valid for one hour. Each upload replaces its index, up to 16 MiB.

## Display in Home Assistant

When a supported robot has a saved map, Moha publishes it for MQTT Vacuum Camera by default, with room names and live position when available. Change these settings and restart Moha:

| Variable | Result |
| --- | --- |
| `MOVA_PUBLISH_VALETUDO_MAP=0` | Disable MQTT Vacuum Camera map publishing |
| `MOVA_PUBLISH_MAP=1` | Also publish a static **Saved map** image, refreshed when the file changes |

For MQTT Vacuum Camera, select the existing Moha vacuum. After upgrading and restarting Moha, reload Home Assistant’s **MQTT** integration first, then reload the **MQTT Vacuum Camera** entry. Reloading only the camera can leave it using a stale topic from the vacuum’s existing MQTT subscriptions. The camera map now uses `moha-map/<ROBOT_ID>`; vacuum state and command topics are unchanged. The adapter is read-only. A missing or stale position hides the marker. The camera reports idle while the vacuum is docked so its renderer can handle a map without a robot marker; the Home Assistant vacuum and dock status are unchanged.

To hide a room in Home Assistant, open MQTT Vacuum Camera’s **Image Settings → Map Elements Visibility → Segments Visibility**. After submitting the room toggles, return to the camera options’ main menu and select **Save Options**. This changes the camera view, not the MQTT map payload.

### What MQTT Vacuum Camera can display

The [camera integration](https://github.com/sca075/mqtt_vacuum_camera#-features) handles colours, visibility, cropping, calibration, snapshots, and streaming. Moha supplies the map data for those features:

| Source | Published data |
| --- | --- |
| Saved map | Room outlines and names, known floor materials, charger position, no-go and no-mop rectangles, virtual walls, and explicit carpet rectangles |
| Fresh live frame for the displayed floor | Robot position, active rooms and cleaning zones, reported obstacle positions, and a bounded trail of reported path sections |
| Robot telemetry | Activity, battery level, fault description, dock status, mop-pad attachment, and the configured cleaning mode for camera mop styling |

Only data present in the robot’s messages is shown. Refresh the saved-map upload after editing boundaries in the MOVA app. Live overlays dim out when no new frame arrives for 25 seconds. The trail is kept in memory during the current run and cleared on idle, docking, error, or a floor change. Missing trail sections are left blank rather than reconstructed. Passable thresholds are not drawn as virtual walls.

Moha does not yet export predicted routes, obstacle photos, or a separately selectable stream for each floor. Camera-specific controls that expect native Valetudo commands or Rand256 sensors are not emulated; use the existing Moha vacuum entity for commands. Map overlays are read-only and do not change the robot’s restrictions.

**Floor plans are retained on MQTT.** Restrict broker access. To retract a map, move the `9` file out of `uploads/` and let Moha clear retained messages before disabling publishing.
