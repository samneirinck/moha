# Development

## Add a robot or feature

1. Register the exact model ID in [profiles.go](../internal/moha/profiles.go). Enable only verified capabilities.
2. Add a sensor following [v50.go](../internal/moha/v50.go). One entry drives discovery, startup reads and live updates. For writable settings, see [app_settings.go](../internal/moha/app_settings.go).
3. Put new protocol handling in the feature file, not the MQTT loop. Test that unsupported models cannot issue commands.
4. Remove the matching TODO from [V50](../internal/moha/v50_pending.go) or [LiDAX](../internal/moha/lidax_pending.go).

## Test without hardware

```sh
go test ./...
go test -race -tags=integration -run '^TestMQTTIntegration$' -count=1 -timeout=3m ./internal/moha
```

The integration test uses Docker or `MOHA_TEST_MQTT_URL`. **Use an isolated broker** because tests publish retained messages and robot commands.

The [fake V50](../internal/moha/fake_robot_test.go) handles reads, writes and cleaning state changes. The fake mower sends status and rejects commands.
