# Home Assistant controls

Vacuums report battery, activity, faults, charging and dock state. **Find Robot** plays a sound. Mowers currently expose firmware only.

## V50 Ultra

- **Vacuum:** start, pause, stop, return to base, locate and set fan speed.
- **Fan speed:** a separate dropdown on the robot’s device for quiet, standard, strong or turbo. It stays in sync with the native vacuum’s fan speed.
- **Room and spot cleaning:** require a [current map](maps.md). Spot cleaning also needs a fresh on-map position while idle or paused.
- **Cleaning mode:** vacuum, mop, both, or mop after vacuuming. Stop active tasks and disable CleanGenius and customized room cleaning before switching.
- **Settings:** volume, child lock, carpet preferences, mop wetness, drying, detergent, charging limit and more. The Do Not Disturb toggle and **DND start** / **DND end** controls affect only the first existing period. Times use the robot’s local clock and whole minutes. Overnight periods are supported. Create a period in MOVAhome first if none exists; edits in HA leave other periods and the first period’s enabled state and selected days unchanged.

Use the native vacuum’s area mapping to assign [saved rooms](maps.md) to Home Assistant areas and use `vacuum.clean_area`. The **Refresh saved map** button requests a new saved map; `request_map` requests a live frame.

On the robot’s Home Assistant device page, **Controls** includes everyday settings such as cleaning mode, fan speed, CleanGenius and mop wetness. **Configuration** holds preferences such as child lock, speaker volume, DND and charging limit. Battery, cleaning progress and dock alerts stay with the regular status entities; maintenance counters, lifetime totals, firmware and low-level readings are under **Diagnostic**. This grouping doesn’t change entity IDs or disable entities.

**Auto-empty mode**, **Silent drying**, resume after charging, carpet detection, automatic mop washing, and automatic mop pad mounting are read-only diagnostics. Auto-empty mode reports the configured setting, not whether the station can empty right now. The robot can also report mop pad and scale inhibitor life, plus the time left in a dust-bag drying cycle.

Use the **Battery charging** and **Needs attention** binary sensors in automations. The latter cover clean water, dirty water, the dust bag, and detergent. For the specific reason, check the corresponding dock status sensor.

Moha reads settings back after writing them. Wait for the confirmed value before starting a task.

### Custom commands

Use `vacuum.send_command` on the native V50 entity. For example:

```yaml
action: vacuum.send_command
target:
  entity_id: vacuum.your_robot
data:
  command: clean_segment
  params:
    segments: [1, 2]
    repeats: 1
```

Use room IDs from the current map. Repeats range from 1 to 3.

**Station:** use **Wash mop pads**, **Dry mop pads**, **Stop mop drying**, or **Empty dust bin** on the device page, or send `wash_mop`, `dry_mop`, `stop_drying` or `empty_dust` without parameters. Moha checks the current robot and station state before sending an action. Start with a docked robot and no active tasks. Washing and drying require attached mop pads. Emptying requires enabled dust collection without a limit or Do Not Disturb block. Stop active drying before starting another operation.

**Map:** `request_map` requests a live frame; `request_saved_map` requests a new saved copy. For the following commands, include the current Saved map image’s `map_version` attribute in `params`. Moha also checks the active version on the robot. Start with the robot idle or docked and no cleaning task in progress.

| Command | Other parameters |
| --- | --- |
| `clean_rooms` | `segments`: list of current room IDs, in selection order. The card includes the displayed map version to guard against floor changes. |
| `request_wifi_map` | No other parameters. Request signal coverage for the active map, if supported. |
| `clean_zone` | `zones`: 1–5 rectangles, each `[x1, y1, x2, y2]` in ten-thousandths of the displayed image width and height from the top left. Each side must be at least 0.5 m. One pass. |
| `rename_room` | `segment`: room ID from the image’s `rooms` attribute; `name`: printable text up to 32 UTF-8 bytes. |
| `rotate_map` | `angle`: absolute counterclockwise rotation of 0, 90, 180 or 270 degrees. |

Room names and rotations are written to the robot. Wait for the saved map to update before another edit. With uploads disabled, [replace the local map manually](maps.md). An acknowledgement alone does not confirm the updated map was received.
