# Development

## Preview the dashboard card

Open `scripts/preview-card.html` directly in a browser from your local checkout. It loads the real card with mock Home Assistant data, simplified icons and a synthetic floor plan. No server, dependencies or robot required. Try drawing a zone, pause the simulated clean, change the robot state or toggle dark mode. The last service call appears below the card. Tap a setting to cycle its values. Reload to reset the simulation or pick up JavaScript changes.

To test the real map decoder and interactive renderer with a private saved floor, run this from the checkout on the server:

```sh
.venv/bin/python -m scripts.preview_card --map uploads/<robot-id>/9
```

Replace `<robot-id>` with the robot's ID. Forward port 8765 over SSH (`ssh -N -L 8765:127.0.0.1:8765 user@server` on your computer) and open `http://localhost:8765`. The map selector switches between the saved snapshot and the synthetic demo. All commands and edits are simulated. The preview serves the rendered floor and room labels to anyone with access to the server's loopback port, without Home Assistant authentication. Use a trusted host, don't expose the port publicly, and stop the process when done. Restart it to load a newer map.

## Home Assistant integration

Only `custom_components/moha/` is installed. There is no separate runtime or external Python package to release. `hacs.json` declares the minimum Home Assistant version. The single entry owns a hub; each broker robot ID owns a separate device, RPC reply table, command lock, state cache and floor plan.

- `config_flow.py`: MQTT discovery, setup checks and options.
- `hub.py`, `robot.py`, `protocol.py`: MQTT subscriptions, device lifecycle, state snapshots, commands and wire validation.
- `profile.py`, `properties.py`, `labels.py`: exact-model capabilities, read/write guards and labels. Do not copy vacuum actions to a mower.
- `maps.py`, `floor.py`, `uploads.py`, `valetudo.py`: binary map decoding, localized command validation, upload grants and optional export.
- `entity.py` and the platform modules: native push-only Home Assistant entities.

Install [mise](https://mise.jdx.dev/) and put Mosquitto on your PATH. The live tests start an isolated broker on a temporary port and skip if Mosquitto is missing. From the repository root:

```sh
mise install             # Python 3.14 and uv
mise run setup           # Sync .venv from uv.lock
mise run test            # Current Home Assistant
mise run test:minimum    # Minimum supported Home Assistant
mise run lint            # Ruff lint and format checks
mise run format          # Apply formatting
```

No virtual environment activation is needed. CI runs the same tasks. The two Home Assistant versions are mutually exclusive dependency groups in `pyproject.toml`, locked together in `uv.lock`. The minimum-version task uses a separate `.venv-minimum` so it won't change your default environment. After editing dependencies, run `uv lock` and commit both files. The development project version is unrelated to the Marketplace manifest version.

For manual testing copy `custom_components/moha` into a test Home Assistant configuration and restart. Do not commit household captures, maps, credentials or robot registries.

## Release

Merge to `main` first. Merging alone never publishes a release. In **Actions → Release → Run workflow**, select **main** and a bump:

- **beta** previews the next minor: `0.1.0-beta.1`, then `0.1.0-beta.2`, etc. Test on hardware with Marketplace pre-releases enabled.
- **minor** publishes the next minor stable version (e.g. `0.1.0`), promoting the current beta series if present.
- **patch** increments the stable patch number. It is blocked while a newer beta is on main to avoid shipping beta changes as a fix.
- **major** increments the major number and resets minor and patch.

After fetching tags, preview locally with `mise run release:preview` (beta) or `mise run release:preview minor`, `patch` or `major`. Do not edit the manifest version manually. The workflow stages the candidate for tests and Hassfest, runs HACS repository validation, then commits the version and pushes the commit and matching tag atomically. The publishing job needs permission to push to main and create tags and releases. A protected branch or a newer commit on main can prevent the push.

If only GitHub Release creation fails after the tag was pushed, publish **that existing tag** in GitHub Releases with generated notes (mark betas as pre-releases). Do not start a new bump. Review generated notes and put any migration instructions first.

For Marketplace distribution, keep the integration on the public repository’s default branch. The README link adds a custom repository, not a catalog listing. [Marketplace publication guide](https://contributors.home-assistant.io/marketplace/guides/integrations/)
