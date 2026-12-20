# homeassistant-airtag

Track your AirTags in [Home Assistant](https://www.home-assistant.io/) using a Mac you already own.

`findmy-mqtt` is a small, single-binary bridge that runs on a Mac, reads the location data
the **Find My** app caches locally, and publishes it to Home Assistant over MQTT. Each AirTag
appears in Home Assistant automatically as a device with a GPS `device_tracker` (so zones like
*Home* work out of the box), a battery sensor and a "last seen" timestamp.

No Apple ID credentials, no reverse-engineered cloud APIs, no Python on the Mac.

```
 ┌───────────── Mac (macOS ≤ 14.3) ─────────────┐        ┌──────────────┐       ┌────────────────┐
 │  FindMy.app ──writes──▶ Items.data (JSON)    │        │              │       │                │
 │                              │               │  MQTT  │  MQTT broker │ MQTT  │ Home Assistant │
 │                     findmy-mqtt (LaunchAgent)├───────▶│ (Mosquitto)  ├──────▶│  (discovery)   │
 └──────────────────────────────────────────────┘        └──────────────┘       └────────────────┘
```

## Requirements

- **A Mac running macOS 14.3 (Sonoma) or earlier.** Starting with macOS 14.4, Apple
  encrypts the Find My cache and this approach no longer works. **Do not upgrade this Mac** —
  turn off automatic macOS updates in *System Settings → General → Software Update*.
  Intel and Apple Silicon are both supported.
- The Mac is signed in to the iCloud account that owns the AirTags, and opening Find My on it
  shows them with current locations.
- A user is **logged in to the Mac's desktop** (FindMy.app is a GUI app). Enabling automatic
  login and disabling sleep (*System Settings → Energy*, or `sudo pmset -a sleep 0`) is
  recommended for an always-on bridge.
- An **MQTT broker** (e.g. the Mosquitto add-on, or the `eclipse-mosquitto` container on
  Unraid/Docker) and Home Assistant's
  [MQTT integration](https://www.home-assistant.io/integrations/mqtt/) configured to use it.

## How it works

FindMy.app keeps a JSON snapshot of your items in
`~/Library/Caches/com.apple.findmy.fmipcore/Items.data` and rewrites it roughly once a minute
**while the app is open**. `findmy-mqtt`:

1. opens FindMy.app in the background when it starts, if it isn't already open, and restarts
   it if the cache stops updating (e.g. because macOS App Nap throttled it). If you quit
   Find My, the bridge leaves it closed by default; see `launch_app` below;
2. polls the cache files for changes (every 30 s by default);
3. publishes Home Assistant [MQTT discovery](https://www.home-assistant.io/integrations/mqtt/#mqtt-discovery)
   configs and a retained JSON state message for each item — only when something changed.

## Installation

1. Download the latest `findmy-mqtt_<version>_macos_universal.tar.gz` from
   [Releases](https://github.com/mcapra/homeassistant-airtag/releases) onto the Mac and extract it:

   ```sh
   mkdir findmy-mqtt
   tar xzf findmy-mqtt_*_macos_universal.tar.gz -C findmy-mqtt
   cd findmy-mqtt
   # The binary isn't notarized; if you downloaded it with a browser, clear the quarantine flag:
   xattr -d com.apple.quarantine findmy-mqtt 2>/dev/null || true
   ```

2. Check that the bridge can read your Find My data. This prints what would be published,
   without touching MQTT:

   ```sh
   ./findmy-mqtt -dump
   ```

3. Run the installer. The first run copies the binary to `/usr/local/bin` and creates
   `~/.config/findmy-mqtt/config.yaml`; edit it (at minimum, set `mqtt.broker`) and run the
   installer again to start the LaunchAgent:

   ```sh
   ./install.sh
   nano ~/.config/findmy-mqtt/config.yaml
   ./install.sh
   ```

4. Grant **Full Disk Access**. macOS protects the Find My cache, so a background process can't
   read it without permission (the log will say *"macOS is blocking access to the Find My
   data"* until you do this). In *System Settings → Privacy & Security → Full Disk Access*,
   click **+**, press ⇧⌘G, enter `/usr/local/bin/findmy-mqtt`, and make sure the toggle is on.
   The bridge retries on its own and picks the data up within a poll interval.

5. Watch the log, and your AirTags should appear in Home Assistant under
   *Settings → Devices & services → MQTT*:

   ```sh
   tail -f ~/Library/Logs/findmy-mqtt.log
   ```

The installer must be run from a Terminal **on the Mac's desktop session** (or over SSH as the
same user that is logged in to the desktop), because the LaunchAgent has to run in that
user's GUI session to be able to open FindMy.app.

### Upgrading

Download and extract the new release and run `./install.sh` again; your config is kept.
Because the binary isn't signed with an Apple Developer ID, macOS ties the Full Disk Access
grant to the exact file, so **after upgrading, remove `findmy-mqtt` from the Full Disk Access
list and add it again** (step 4).

### Uninstalling

```sh
launchctl bootout gui/$(id -u)/io.github.mcapra.findmy-mqtt
rm ~/Library/LaunchAgents/io.github.mcapra.findmy-mqtt.plist
sudo rm /usr/local/bin/findmy-mqtt
rm -r ~/.config/findmy-mqtt
```

Entities can then be removed from Home Assistant by deleting the devices in the MQTT
integration.

## Configuration

All settings live in `~/.config/findmy-mqtt/config.yaml`. Only `mqtt.broker` is required; see
[`config.example.yaml`](config.example.yaml) for every option and its default. The most useful
ones:

| Key | Default | Description |
| --- | --- | --- |
| `mqtt.broker` | — | Broker URL, e.g. `tcp://192.168.1.10:1883` or `ssl://host:8883`. |
| `mqtt.username` / `mqtt.password` | empty | Broker credentials. The password can also come from `FINDMY_MQTT_PASSWORD`. |
| `findmy.sources` | `[items]` | `items` = AirTags, AirPods and other Find My accessories (`Items.data`). Add `devices` to also publish iPhones, iPads, Macs and Watches (`Devices.data`). |
| `findmy.include` / `findmy.exclude` | empty | Only publish / never publish items with these names (case-insensitive). E.g. `exclude: ["Left Bud", "Right Bud", "Case"]`. |
| `findmy.poll_interval` | `30s` | How often to check the cache and publish changes. This doesn't make Find My refresh; it rewrites the cache about once a minute on its own while open. |
| `findmy.launch_app` | `once` | When to open FindMy.app: `once` at startup (if you quit it, it stays closed until the bridge restarts, e.g. at next login), `always` whenever it isn't running (for an unattended Mac), or `never`. |
| `findmy.restart_stale_after` | `15m` | Restart FindMy.app if it is open but the cache hasn't changed for this long. `0` disables. |

After editing the config, restart the bridge:

```sh
launchctl kickstart -k gui/$(id -u)/io.github.mcapra.findmy-mqtt
```

## What you get in Home Assistant

Each item becomes a device (named as in Find My) with these entities:

| Entity | Description |
| --- | --- |
| `device_tracker.<name>` | GPS tracker. Home Assistant computes the zone (*home*, *not_home*, …) from the coordinates. Attributes include `latitude`, `longitude`, `gps_accuracy`, `last_seen`, `address`, `position_type`, `is_old`. |
| `sensor.<name>_last_seen` | Timestamp of the location fix Apple reported. |
| `sensor.<name>_battery` | Items: `full`, `medium`, `low`, `very_low` or `unknown`. Devices: battery percentage. |
| `binary_sensor.<name>_battery_low` | Items only: on when the battery is `low` or `very_low`. |

All entities go *unavailable* when the bridge stops (MQTT last will).

> **Note:** Apple doesn't document the item `batteryStatus` values. The mapping above
> (`1` = full, `2` = medium, `3` = low, `4` = very low) is community-derived; `4` has been
> confirmed to coincide with Find My's low-battery warning. The raw value is available as the
> `battery_status_raw` attribute.

### Example automation

```yaml
alias: "Notify when an AirTag battery is low"
triggers:
  - trigger: state
    entity_id:
      - binary_sensor.backpack_battery_low
      - binary_sensor.carry_on_battery_low
    to: "on"
actions:
  - action: notify.mobile_app_my_phone
    data:
      message: "{{ trigger.to_state.name }} needs a new battery."
```

### MQTT topics

With the default `base_topic: findmy` and `discovery_prefix: homeassistant`:

| Topic | Payload |
| --- | --- |
| `findmy/status` | `online` / `offline` (retained, last will) |
| `findmy/<id>/state` | JSON state for one item (retained) |
| `homeassistant/<component>/findmy/<id>[_suffix]/config` | Discovery configs (retained) |

`<id>` is `item_<Find My identifier>` or `device_<hash>`, so it stays stable when you rename
an item.

## Troubleshooting

**"macOS is blocking access to the Find My data" / `operation not permitted`.** The bridge
doesn't have Full Disk Access. Grant it as described in [Installation](#installation) step 4.
If it was granted before an upgrade, remove the entry and add it again.

**Locations never update.** If the log says *"FindMy.app is not running"*, Find My was
closed; open it again (or set `launch_app: always`). If it says *"Find My data is stale"*, open Find My on the Mac's
screen and confirm it shows current locations. Make sure the Mac isn't sleeping and that a user
is logged in to the desktop. Check `ls -l ~/Library/Caches/com.apple.findmy.fmipcore/` — the
`Items.data` timestamp should change about once a minute while FindMy.app is running.

**Devices don't appear in Home Assistant.** Confirm the MQTT integration is connected to the
same broker, and watch the topics with
`mosquitto_sub -h <broker> -t 'findmy/#' -t 'homeassistant/+/findmy/#' -v`.

**The data looks like binary garbage / JSON errors.** The Mac is on macOS 14.4 or later and
the cache is encrypted. This bridge can't read it.

## Development

The code is plain Go (1.27.5 or newer) with two dependencies (the Eclipse Paho MQTT client and `yaml.v3`):

```
cmd/findmy-mqtt/    entry point and flags
internal/findmy/    parses Items.data / Devices.data into normalized trackers
internal/hass/      builds Home Assistant discovery and state payloads
internal/app/       main loop: watch files, keep FindMy.app alive, publish changes
internal/mqttpub/   MQTT client wrapper (availability, reconnects)
internal/config/    YAML config loading and validation
packaging/          LaunchAgent plist and install script
```

```sh
go test ./...                                   # runs anywhere; no Mac needed
GOOS=darwin GOARCH=amd64 go build ./cmd/findmy-mqtt
go run ./cmd/findmy-mqtt -dump -config my.yaml  # point data_dir at a copied cache
```

### Releasing

Releases are built by [GoReleaser](https://goreleaser.com) in GitHub Actions. To cut one, push
a semver tag:

```sh
git tag v0.1.0
git push origin v0.1.0
```

The [release workflow](.github/workflows/release.yml) runs the tests, builds a universal
(Intel + Apple Silicon) macOS binary with the version embedded, and publishes a GitHub Release
with the archive, checksums and a changelog.

## Privacy

Your AirTags' locations only travel from the Mac to your MQTT broker and Home Assistant.
Location data is sensitive; protect the broker with a username and password, and use TLS if it
is reachable from outside your home network.

## Disclaimer

This project is not affiliated with or endorsed by Apple Inc. AirTag, AirPods, Find My and macOS
are trademarks of Apple Inc. It relies on an undocumented local cache that Apple has already
changed in newer macOS versions.

## License

[Apache License 2.0](LICENSE)
