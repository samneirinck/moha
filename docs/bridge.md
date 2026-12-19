# Legacy Go bridge

This standalone alternative is not needed for the Home Assistant integration. Do not run both against the same broker.

Moha connects MOVA and Dreame robots to Home Assistant through a local MQTT broker. It discovers each robot, publishes its status, and translates Home Assistant commands into requests the robot understands.

**This is a personal project.** I build Moha primarily for the robots and Home Assistant setup I use at home. If you’re working on a similar setup, you or your coding agent can use it as inspiration or a starting point. Check the model-specific behavior against your own hardware.

## Robot support

| Robot | What works |
| --- | --- |
| MOVA V50 Ultra | Start, pause, stop, dock, locate, room and spot cleaning, suction, cleaning settings, maintenance sensors and optional maps |
| Other MOVA and Dreame vacuums | Basic status, battery, firmware and Find Robot where supported |
| MOVA LiDAX 800 Ultra and other mowers | Discovery and firmware only. No mowing controls yet. |

## Quick start

1. Enable MQTT discovery in Home Assistant and [connect your robot to the same broker](setup.md#connect-the-robot). Moha does not redirect robot traffic for you.
2. With Go installed, run this from the repository root, replacing `broker.local` with your broker's address:

   ```sh
   MQTT_URL=mqtt://broker.local:1883 go run ./cmd/moha serve
   ```

   `serve` is the default when no command is given.

3. Open **Settings → Devices & services → MQTT** in Home Assistant. Each robot appears as a separate device after Moha receives its first message.

**Privacy:** Moha saves unhandled robot messages locally by default; set `MOHA_CAPTURE=off` to disable [capture](capture.md). If a supported robot has a saved map, Moha also publishes it as retained MQTT data by default; set `MOVA_PUBLISH_VALETUDO_MAP=0` to disable that [map publishing](bridge-maps.md).

## Learn more

- [MQTT setup](setup.md) · [Controls](controls.md) · [Maps](maps.md)
- [Robot CLI](cli.md) · [Message capture](capture.md) · [Development and testing](development.md)
