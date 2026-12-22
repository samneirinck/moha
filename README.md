# Moha

Run MOVA and Dreame robots locally in **Home Assistant**. Install one custom integration for the whole household. Moha uses Home Assistant’s MQTT connection and creates native devices, so you don’t need a separate service or a second set of broker credentials.

[![Open Moha in Home Assistant Marketplace](https://my.home-assistant.io/badges/marketplace_repository.svg)](https://my.home-assistant.io/redirect/marketplace_repository/?owner=samneirinck&repository=moha&category=integration)

## Install

1. **Connect your robot to local MQTT.** [Set up TLS and DNS](docs/setup.md) and connect Home Assistant’s MQTT integration to the same broker.
2. On Home Assistant **2026.11 or newer**, use the badge above to add `samneirinck/moha` as a custom **Integration** repository in Marketplace. Install Moha and restart if prompted.
3. Open **Settings → Devices & services**. Confirm the discovered Moha integration after a robot boots, or [add Moha manually](https://my.home-assistant.io/redirect/config_flow_start/?domain=moha). Manual setup can check DNS and listen for robot messages. You can finish even if the robot is asleep.
4. Other robots appear automatically when they send a valid message. No need to add the integration again.

## Dashboard card

The optional **Moha** card puts the [floor plan](docs/maps.md), battery, cleaned area, cleaning time and vacuum controls together. Tap rooms to select them, pinch or scroll to zoom, and drag to pan. Tap **Fit** to recenter.

Moha registers the card automatically. After installing or updating the integration, restart Home Assistant and reload the dashboard. Choose **Edit dashboard → Add card → Moha**. The editor selects your vacuum if there's only one. Otherwise, choose a robot to see a live preview, then select **Save**.

If you previously added `/moha/moha-card.js` under **Settings → Dashboards → ⋮ → Resources**, you can remove that entry. Existing cards keep working.

For YAML dashboards, use the native Moha vacuum (not the MQTT map export):

```yaml
type: custom:moha-card
entity: vacuum.your_robot
# Optional fallback for image-only mode: mapped Home Assistant area IDs
areas: [kitchen, living_room]
```

**All** starts a whole-home clean. Tap one or more rooms on the interactive map, or choose them under **Room**, then tap **Clean selected**. Native rooms don't need Home Assistant area mappings. If the interactive view is unavailable, the card falls back to the saved image and optional [mapped Home Assistant areas](docs/controls.md). **Spot** cleans around the idle robot’s current position and requires a fresh map update.

To hide individual rooms across all dashboards and the optional MQTT map export, open **Settings → Devices & services → Moha → Configure → Hidden rooms**. This changes what Moha displays and publishes, not where the robot cleans. [Room visibility and limits](docs/maps.md#hide-individual-rooms)

**Layers** toggles room labels, furniture, carpets, restrictions, obstacles and the cleaning trail. Dirt and Wi-Fi overlays require data from the robot. **3D** shows the map at an angle with raised walls and furniture where geometry is available. While cleaning, scrub the current trail and return the slider to **Live** to follow the robot.

Choose **Zone** to switch to a fitted top-down image and drag on the map to draw up to five rectangles. Use **Undo zone** or **Clear zones** before starting. During cleaning, the card shows the percentage reported by the robot. **Edit map** lets you rotate the saved floor plan or rename a room. Both edits change the map on the robot after confirmation.

Tap **CleanGenius** to choose a cleaning routine. Turn it off to see manual mode, suction and mop wetness. The station button shows tank, dust bag and detergent status. When docked, you can wash or dry the mops, stop drying, or empty the dust bin. See the [command requirements](docs/controls.md).

The card finds companion entities on the same device by their default ID suffixes. If you renamed them, set `saved_map`, `battery`, `cleaned_area`, `cleaning_time`, `cleaning_progress`, `dock_status`, `cleaning_mode`, `fan_speed`, `cleangenius`, `mop_wetness`, `fault`, `clean_water_tank_status`, `dirty_water_tank_status`, `dust_bag_status` or `detergent_status` to the corresponding entity ID in the card YAML. For example, `saved_map: image.downstairs_floor`.

## Robot support

| Robot | What works |
| --- | --- |
| MOVA V50 Ultra (`mova.vacuum.r2582a`) | Start, pause, stop, dock, locate, room, zone and spot cleaning, suction, cleaning settings, maintenance sensors, map rotation, room naming and station controls |
| Other MOVA and Dreame vacuums | Basic status, battery, firmware and Find robot where supported |
| MOVA LiDAX 800 Ultra and other mowers | Discovery and firmware only. No mowing commands. |

[Controls and automation examples](docs/controls.md) · [Floor plans and room cleaning](docs/maps.md) · [Development and tests](docs/development.md)

**Privacy:** Moha saves robot identities and firmware locally. With uploads enabled, supported robots can send map files to Home Assistant’s internal URL. MQTT floor-plan export is optional and **off by default**. Restrict access to your broker, Home Assistant and backups. The integration does not capture raw traffic to disk.

This is a personal project. The Python integration has been tested with simulated robots, not verified on every model or firmware.
