# MQTT setup

Use one broker for the robot, Moha and Home Assistant. Enable MQTT discovery in Home Assistant.

## Connect the robot

1. Add a dedicated TLS listener to Mosquitto. Use the port the robot expects: typically `19974` for MOVA or `19973` for Dreame.

   ```conf
   listener 19974
   certfile /mosquitto/certs/fullchain.pem
   keyfile /mosquitto/certs/privkey.key
   ```

2. Mount a robot-compatible certificate chain and key read-only. Keep existing authentication in place. Restrict the listener to the robot's IP or VLAN; the certificate alone doesn't authenticate clients.
3. Restart Mosquitto. In local DNS, point the robot's broker hostname at Mosquitto. Power-cycle the robot.
4. Check for traffic on the normal broker listener:

   ```sh
   mosquitto_sub -h broker.local -v -t '/pair/#' -t '/status/#' -t '/query/#'
   ```

## Run Moha

```sh
MQTT_URL=mqtt://broker.local:1883 go run ./cmd/moha serve
```

Use the same listener as Home Assistant. Without `MQTT_URL`, Moha uses the saved URL or `mqtt://localhost:1883`.

Persist `config.json` and the robot registry (`config.json.devices.json`) together. Moha republishes Home Assistant discovery for the robots in its registry on restart. Availability reflects Moha's broker connection, not each robot's connectivity.

**Privacy:** [Message capture](capture.md) is on by default for unhandled traffic.
