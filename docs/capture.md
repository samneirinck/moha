# Message capture

Moha writes `moha-robots-*.jsonl` beside its configuration. Restart after changing `MOHA_CAPTURE`.

| Value | Capture |
| --- | --- |
| `unknown` (default) | Full messages containing unhandled methods, events, properties or invalid envelopes |
| `all` | All non-retained messages on the robot's pair, query and status channels up to 256 KiB |
| `off` | No capture file |

For troubleshooting, use `all`, change one setting, then compare timestamps and payloads. Captures preserve repeats; service logs suppress duplicates.

**Files are private but unencrypted.** Each run creates a new file (32 MiB maximum). Delete old files manually. Remove identifiers, tokens, maps and personal data before sharing samples or adding test fixtures.
