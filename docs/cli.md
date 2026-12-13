# Robot CLI

Use `moha serve` to start the Home Assistant service. Running `moha` with no arguments does the same thing.

Use the same `MQTT_URL` or saved broker configuration as Moha. Replace the example with your numeric robot ID, the `did` in its MQTT messages.

```sh
export MOVA_DEVICE_ID=1234567890
go run ./cmd/moha get
go run ./cmd/moha get 2.1 3.1
go run ./cmd/moha get audio-diagnostics
go run ./cmd/moha action find-robot
```

- `get` reads basic status or up to 12 `SIID.PIID` pairs.
- `get audio-diagnostics` checks volume, quiet hours and voice settings.
- `action find-robot` and `action play-test-sound` request audible prompts.
- V50: `action request-map` requests a live frame; `action request-saved-map` requests a [saved map upload](maps.md). Neither starts mapping.

Put flags before the command: `go run ./cmd/moha --device 1234567890 --timeout 15s get`.
