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

For MQTT Vacuum Camera, select the existing Moha vacuum. After upgrading and restarting Moha, reload Home Assistant’s **MQTT** integration first, then reload the **MQTT Vacuum Camera** entry. Reloading only the camera can leave it using a stale topic from the vacuum’s existing MQTT subscriptions. The camera map now uses `moha-map/<ROBOT_ID>`; vacuum state and command topics are unchanged. The adapter is read-only. A missing or stale position hides the marker.

To hide a room in Home Assistant, open MQTT Vacuum Camera’s **Image Settings → Map Elements Visibility → Segments Visibility**. After submitting the room toggles, return to the camera options’ main menu and select **Save Options**. This changes the camera view, not the MQTT map payload.

**Floor plans are retained on MQTT.** Restrict broker access. To retract a map, move the `9` file out of `uploads/` and let Moha clear retained messages before disabling publishing.
