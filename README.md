# Moha

Run MOVA and Dreame robots locally in **Home Assistant**. Install one custom integration for the whole household. Moha uses Home Assistant’s MQTT connection and creates native devices, so you don’t need a separate service, a Go runtime, or a second set of broker credentials.

[![Open Moha in Home Assistant Marketplace](https://my.home-assistant.io/badges/marketplace_repository.svg)](https://my.home-assistant.io/redirect/marketplace_repository/?owner=samneirinck&repository=moha&category=integration)

> **Testing the `python3` branch?** Marketplace reads the repository’s default branch or published release, not this branch name. Until the integration is published there, copy just [`custom_components/moha`](custom_components/moha) into your Home Assistant configuration directory as `custom_components/moha` and restart Home Assistant.

## Install

1. **Connect your robot to local MQTT.** [Set up TLS and DNS](docs/setup.md) and connect Home Assistant’s MQTT integration to the same broker. Already running the Go bridge? [Stop it first](docs/setup.md#migrate-from-the-go-bridge).
2. On Home Assistant **2026.11 or newer**, use the badge above to add `samneirinck/moha` as a custom **Integration** repository in Marketplace. Install Moha and restart if prompted.
3. Open **Settings → Devices & services**. Confirm the discovered Moha integration after a robot boots, or [add Moha manually](https://my.home-assistant.io/redirect/config_flow_start/?domain=moha). Manual setup can check DNS and listen for robot messages. You can finish even if the robot is asleep.
4. Other robots appear automatically when they send a valid message. No need to add the integration again.

## Robot support

| Robot | What works |
| --- | --- |
| MOVA V50 Ultra (`mova.vacuum.r2582a`) | Start, pause, stop, dock, locate, room and spot cleaning, suction, cleaning settings, maintenance sensors and maps |
| Other MOVA and Dreame vacuums | Basic status, battery, firmware and Find robot where supported |
| MOVA LiDAX 800 Ultra and other mowers | Discovery and firmware only. No mowing commands. |

[Controls and automation examples](docs/controls.md) · [Floor plans and room cleaning](docs/maps.md) · [Development and tests](docs/development.md)

**Privacy:** Moha saves robot identities and firmware locally. With uploads enabled, supported robots can send map files to Home Assistant’s internal URL. MQTT floor-plan export is optional and **off by default**. Restrict access to your broker, Home Assistant and backups. The integration does not capture raw traffic to disk.

This is a personal project. The Python integration has been tested with simulated robots, not verified on every model or firmware. The [standalone Go bridge and CLI](docs/bridge.md) remain available for existing installations; they are not installed by Marketplace.
