# V50 maps

Place the saved map list at `uploads/<ROBOT_ID>/9` beside the configuration file, using the robot's numeric ID. Keep a backup. Room cleaning checks the file against the robot's current map, even when display is disabled.

## Get maps from the robot

Skip this step if you already have the file.

1. Set `MOVA_UPLOAD_BASE_URL=http://192.168.1.20:8080` using Moha's address as seen by the robot. Keep the listener on a trusted LAN.
2. Restart Moha and run the [CLI](cli.md) action `request-saved-map`.
3. Check for a new `9` file. An acknowledgment doesn't guarantee an upload.

Upload URLs are single-use secrets valid for one hour. Each upload replaces its index, up to 16 MiB.

## Display in Home Assistant

Set either or both flags and restart:

| Variable | Result |
| --- | --- |
| `MOVA_PUBLISH_MAP=1` | Static **Saved map** image, refreshed when the file changes |
| `MOVA_PUBLISH_VALETUDO_MAP=1` | Experimental MQTT Vacuum Camera adapter with room names and live position when available |

For MQTT Vacuum Camera, select the existing Moha vacuum. The adapter is read-only. A missing or stale position hides the marker.

**Floor plans are retained on MQTT.** Restrict broker access. To retract a map, move the `9` file out of `uploads/` and let Moha clear retained messages before disabling publishing.
