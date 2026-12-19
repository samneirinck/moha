# V50 floor plans

The native **Saved map** image on the robot device shows the current floor with live overlays when available. It does not require MQTT Vacuum Camera. Add the image entity to a dashboard or open it from Devices & services.

## Get the saved map

1. In Moha’s setup or options, leave **Allow robot map uploads** enabled. Under **Settings → System → Network**, make sure Home Assistant’s internal URL is reachable from the robot. A LAN address such as `http://192.168.1.20:8123` is suitable on a trusted network. No extra web server is required.
2. Moha requests the saved map after the initial property reads if none is present. Use **Refresh saved map** after editing or switching floors, or to retry. An acknowledgement does not guarantee delivery.
3. The robot asks for one-use PUT URLs, valid for one hour. Files are stored under `uploads/<robot-id>/` in the Home Assistant config directory, up to 16 MiB per file. Protect this directory, backups and MQTT access. Moha never serves these files from upload URLs. Disabling uploads revokes outstanding grants but does not delete files.

You can also copy a saved map list to `uploads/<robot-id>/9` manually. Moha checks for changes every five seconds. Only unencrypted V50 frames are supported. Room labels are available via Home Assistant’s vacuum segment mapping. A stale local map cannot be used for localized cleaning: Moha compares the file with the robot’s active map version before each command.

Live frames provide the robot’s position, active rooms, cleaning zones, reported obstacles and trail. Moha polls while cleaning or returning if pushes go quiet. Live overlays expire after 25 seconds. Spot cleaning requires an on-map position no more than eight seconds old and an idle or paused vacuum. [Controls](controls.md)

## Optional MQTT Vacuum Camera

If you use an external map renderer, enable **Also publish maps and status to MQTT**. This publishes retained Valetudo v2 data under `moha-map/<robot-id>/`. Broker clients with access can see your floor plan. You need publish rights on this prefix and on `<discovery-prefix>/vacuum/moha_map_<id>/config`.

With MQTT discovery enabled, Moha also publishes a separate **read-only** MQTT vacuum named **Moha map <robot-id>**. Select that source in MQTT Vacuum Camera, not the native Moha vacuum. Use the native vacuum for commands. No map changes are sent back to the robot. If migrating from the bridge, you may need to reconfigure the camera.

Keep MQTT connected when disabling export so Moha can retract retained messages. If the broker was offline, check and clear the corresponding retained topics manually. For the legacy bridge’s environment variables, see [bridge maps](bridge-maps.md).
