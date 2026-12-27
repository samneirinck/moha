# V50 floor plans

The native **Saved map** image on the robot device shows the current floor with live overlays when available. It does not require MQTT Vacuum Camera. Add the image entity to a dashboard or open it from Devices & services.

## Get the saved map

1. In Moha’s setup or options, leave **Allow robot map uploads** enabled. Under **Settings → System → Network**, make sure Home Assistant’s internal URL is reachable from the robot. A LAN address such as `http://192.168.1.20:8123` is suitable on a trusted network. No extra web server is required.
2. On startup, Moha checks for a usable local map first. If none is present and uploads are enabled, Moha requests the robot’s saved map over local MQTT, even if the initial property reads failed. An acknowledgement does not guarantee delivery: wait for the **Saved map** image. Use **Refresh saved map** after editing or switching floors, or to retry.
3. The robot asks for one-use PUT URLs, valid for one hour. Files are stored under `uploads/<robot-id>/` in the Home Assistant config directory, up to 16 MiB per file. Protect this directory, backups and MQTT access. Moha never serves these files from upload URLs. An invalid saved-map upload does not replace the existing file. Disabling uploads stops automatic saved-map requests and revokes outstanding grants but does not delete files.

You can also copy a saved map list to `uploads/<robot-id>/9` manually. Moha checks for changes every five seconds. Only unencrypted V50 frames are supported. Room labels are available via Home Assistant’s vacuum segment mapping. A stale local map cannot be used for localized cleaning: Moha compares the file with the robot’s active map version before each command.

Live frames provide the robot’s position, active rooms, cleaning zones, reported obstacles and trail. Moha polls while cleaning or returning if live updates stop. Live overlays expire after 25 seconds. While idle or paused, the map keeps the last reported position on the current floor and requests a frame once if no position is known. When docked without a live position, the map places the marker at the saved dock location, if available. This also applies to the optional MQTT map export. Neither fallback counts for spot cleaning: it still requires a live on-map position no more than eight seconds old and an idle or paused vacuum. [Controls](controls.md)

## Hide individual rooms

Once a saved map has loaded, open **Settings → Devices & services → Moha → Configure**. Select **Hidden rooms** and save. Labels include the robot, floor and room IDs so rooms with the same name can be distinguished. Reopen Configure and deselect a room to show it again. Settings for inactive floors are preserved by ID. Review them after remapping or splitting rooms, when IDs can change.

Moha filters the Saved map image, interactive scene, native vacuum segment list and optional retained MQTT map and segment topics. A hidden room cannot be selected by segment ID. Keep MQTT connected when saving so Moha can retract previously retained maps. Hiding every room clears both retained map topics for that robot.

This is a display and export filter, **not a no-go zone or a privacy boundary**. Whole-home, spot and zone cleaning can still enter hidden rooms. The original upload, the robot's own MQTT traffic, existing recordings and third-party caches are unchanged. Shared walls and gaps may still suggest the outline of a room.

## Interactive card layers

The [Moha card](../README.md#dashboard-card) loads a snapshot through Home Assistant with the same read permissions as the Saved map image. The browser uses the actual room grid for selection. It interpolates between reported robot positions and headings; it does not predict the next route. When a cleaning update omits the detailed trail, Moha can join nearby positions from consecutive updates over visible floor cells. Missing updates still leave gaps. The trail slider follows the available points, not elapsed time. The last cleaning path stays visible after the robot finishes or docks, until a new cleaning task starts. The path is kept in memory, not saved across Home Assistant restarts.

The 3D view projects available wall segments and furniture footprints at illustrative heights. **Turn** changes the viewing angle without editing the saved map. Layer switches only change the display, not robot behavior.

**Dirt** shows the latest cleaned/dirty classifications from a local detection frame, not a measured amount of dirt. **Wi-Fi** shows the robot's signal categories, not a live scan by Home Assistant. Try **Layers → Request Wi-Fi map** when no coverage map is available. Firmware may omit either layer; unavailable layers stay disabled. The simulator uses synthetic layers and never contacts the robot.

## Troubleshoot uploads

Enable debug logging on the Moha integration in Home Assistant and check **Settings → System → Logs**. To capture initial onboarding, set `custom_components.moha` to `debug` in Home Assistant’s `logger` configuration before adding the integration. Debug logs summarize every received MQTT packet on Moha’s subscriptions, including ignored and malformed packets. For a saved map, look for the request, an upload URL request for index `9`, and `Stored upload`. A robot acknowledgement alone does not mean the file arrived.

The summaries include MQTT topics and robot IDs, but not raw payloads, map contents, passwords or upload tokens. Turn debug logging off when finished.

To diagnose a missing cleaning path, run `moha.start_mqtt_capture` in **Developer Tools → Actions** before starting the clean. Reproduce the issue, then run `moha.stop_mqtt_capture`. These admin-only actions record the MQTT packets Moha receives and any live map uploads in `.storage/moha-mqtt-capture.jsonl` under the Home Assistant configuration directory (usually `/config`). Normal debug logging is not required.

The capture stops after two hours or 32 MiB at most; starting a new one replaces the previous file. Each line contains a timestamp and the original payload (`payload` for UTF-8 or `payload_base64` for binary). Large payloads may be omitted and the final record reports any dropped messages. Raw captures can contain floor plans, device IDs and other private data. Review before sharing and delete the file when you no longer need it.

## Optional MQTT Vacuum Camera

If you use an external map renderer, enable **Also publish maps and status to MQTT**. This publishes retained Valetudo v2 data under `moha-map/<robot-id>/`, including carpet outlines and carpet-marked grid cells when the robot reports them. Broker clients with access can see your floor plan. You need publish rights on this prefix and on `<discovery-prefix>/vacuum/moha_map_<id>/config`.

With MQTT discovery enabled, Moha also publishes a separate **read-only** MQTT vacuum named **Moha map <robot-id>**. Select that source in MQTT Vacuum Camera, not the native Moha vacuum. Use the native vacuum for commands. No map changes are sent back to the robot.

Keep MQTT connected when disabling export so Moha can retract retained messages. If the broker was offline, check and clear the corresponding retained topics manually.
