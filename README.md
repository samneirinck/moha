# Moha

Moha connects MOVA and Dreame robots to Home Assistant through a local MQTT broker. It discovers each robot, publishes its status, and translates Home Assistant commands into requests the robot understands.

**This is a personal project.** I build Moha primarily for the robots and Home Assistant setup I use at home. If you’re working on a similar setup, you or your coding agent can use it as inspiration or a starting point. Check the model-specific behavior against your own hardware.

## Robot support

| Robot | What works |
| --- | --- |
| MOVA V50 Ultra | Start, pause, stop, dock, locate, room and spot cleaning, suction, cleaning settings, maintenance sensors and optional maps |
| Other MOVA and Dreame vacuums | Basic status, battery, firmware and Find Robot where supported |
| MOVA LiDAX 800 Ultra and other mowers | Discovery and firmware only. No mowing controls yet. |

## Quick start

1. Enable MQTT discovery in Home Assistant and [connect your robot to the same broker](docs/guide.md#mosquitto-setup-for-mova). Moha does not redirect robot traffic for you.
2. With Go installed, run this from the repository root, replacing `broker.local` with your broker's address:

   ```sh
   MQTT_URL=mqtt://broker.local:1883 go run ./cmd/moha
   ```

3. Open **Settings → Devices & services → MQTT** in Home Assistant. Each robot appears as a separate device after Moha receives its first message.

**Privacy:** Moha saves unhandled robot messages locally by default. These files can contain sensitive data. Set `MOHA_CAPTURE=off` to disable [message capture](docs/guide.md#robot-message-capture).

## Learn more

- [Configuration and controls](docs/guide.md#connect-moha) · [Maps](docs/guide.md#local-v50-map-uploads-optional) · [Robot CLI](docs/guide.md#robot-cli)
- [Adding robots and features](docs/guide.md#adding-robots-and-features) · [Testing without hardware](docs/guide.md#testing-without-hardware)
