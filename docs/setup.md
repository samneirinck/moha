# Connect Moha

Home Assistant and the robot must use the **same MQTT broker**. They can use different listeners. The integration reuses Home Assistant’s existing MQTT session. It does not configure your router, change robot firmware, provide certificates or run a broker.

## Connect the robot

1. Add the **MQTT** integration under **Settings → Devices & services**. Use the broker’s normal Home Assistant listener. Enable MQTT discovery for the automatic setup card. Manual Moha setup and native entities also work without MQTT discovery.
2. Add a dedicated TLS listener to the broker. The robot chooses the port: typically `19974` for MOVA or `19973` for Dreame. Example Mosquitto snippet:

   ```conf
   listener 19974
   certfile /mosquitto/certs/fullchain.pem
   keyfile /mosquitto/certs/privkey.key
   ```

   Use a compatible certificate chain and key mounted read-only. Keep authentication in place and restrict access to the robot’s IP or VLAN. A server certificate does not authenticate clients. If using a container, expose the listener to the robot’s network.
3. In local DNS, point the robot’s original broker hostname to the broker’s LAN address. The hostname depends on the region and model; look for the robot’s DNS requests at startup in your resolver log. Apply the override on the resolver the **robot** uses.
4. Restart Mosquitto and power-cycle the robot. Home Assistant needs read permission on `/pair/+/#`, `/status/+/#`, `/query/+/#`, `/recv/+/#`, and write permission on `/ctrl/<id>/` and `/result/<id>/`. Allow only trusted clients to publish on robot topics. IDs are not authentication.

## What setup checks

- **Discovered:** With MQTT discovery enabled, a live `dev_start` on `/pair/…` offers Moha under Devices & services. MQTT loads discovery matchers at startup; after a hot install, restart Home Assistant if necessary or use **Add integration → Moha**. One confirmation covers all robots.
- **Manual:** Moha checks MQTT connectivity and listens on pair, status and query topics. Enter the original hostname to check that Home Assistant resolves it to a local address matching the configured broker. Leave it blank if your broker has a different internal address (common with the Mosquitto app), or Home Assistant and the robot use different resolvers. No hostname or robot ID is required.
- **No messages:** You can listen again or finish and let Moha discover in the background. Check the broker log for connections and TLS errors. In MQTT’s **Listen to a topic** tool, try `/pair/#`, `/status/#` and `/query/#` including the leading slash. Retained replays and malformed packets are ignored. Seeing a DNS record does not verify TLS or prove the robot uses that record.
- **Device appears but controls time out:** Check the robot’s subscription to `/ctrl/<id>/` and replies under `/recv/<id>/`. Check the physical robot before repeating an unconfirmed command. Availability tracks the broker connection, not a per-robot heartbeat.
- **Replaced the MQTT broker:** Remove and re-add Moha. Remembered IDs are tied to the previous broker so Moha cannot silently address another fleet.

## Migrate from the Go bridge

1. Back up your HA configuration and existing map files. Stop the bridge before enabling the integration. Running both may produce duplicate protocol replies.
2. Keep the existing broker, listeners, DNS and MQTT integration. Moha discovers robots afresh. For maps you can copy each `uploads/<id>/9` to the same relative path under the Home Assistant config directory.
3. The old bridge’s MQTT entities are separate from native Moha entities. If needed, remove obsolete MQTT discovery configurations by clearing **only** the old retained `homeassistant/<component>/moha_mova_<id>/<key>/config` topics. Check entity IDs in your automations and dashboards. Direct bridge command topics such as `moha/mova/<id>/vacuum/set` are not native HA actions.
4. Update any [map consumers](maps.md). Previously retained MQTT messages are not erased by installing Moha.

For the legacy service rather than the integration, see [Go bridge](bridge.md). Persist `config.json` and `config.json.devices.json` together.
