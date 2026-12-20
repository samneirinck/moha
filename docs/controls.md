# Home Assistant controls

Vacuums report battery, activity, faults, charging and dock state. **Find Robot** plays a sound. Mowers currently expose firmware only.

## V50 Ultra

- **Vacuum:** start, pause, stop, return to base, locate and set fan speed.
- **Fan speed:** a separate dropdown on the robot’s device for quiet, standard, strong or turbo. It stays in sync with the native vacuum’s fan speed.
- **Room and spot cleaning:** require a [current map](maps.md). Spot cleaning also needs a fresh on-map position while idle or paused.
- **Cleaning mode:** vacuum, mop, both, or mop after vacuuming. Stop active tasks and disable CleanGenius and customized room cleaning before switching.
- **Settings:** volume, child lock, carpet preferences, mop wetness, drying, detergent, charging limit and more. The Do Not Disturb toggle affects only the first existing period.

Use the native vacuum’s area mapping to assign [saved rooms](maps.md) to Home Assistant areas and use `vacuum.clean_area`. The **Refresh saved map** button requests a new saved map; `request_map` requests a live frame.

Moha reads settings back after writing them. Wait for the confirmed value before starting a task.

### Custom commands

`vacuum.send_command` accepts only `request_map` and `clean_segment`. Example:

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
