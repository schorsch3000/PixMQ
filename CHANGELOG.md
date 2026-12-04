# Changelog

## Unreleased

- Scenes larger than about 2.5 MB could not be stored: the upload ran into
  a fixed 10 minute limit. The limit now grows with the upload time.
- **Several relays** in range of the same display work together: only the
  relay holding a display answers for it and publishes its status, a free
  display goes to the relay with the best signal, displays of a stopped or
  stopped relay move to another one within about half a minute, and the
  Juggler treats the displays of an offline relay as disconnected. A
  restarted relay takes over the connections BlueZ kept for it.
- `-broker` / `PIXMQ_BROKER` accept a bare host or `host:port` (port 1883
  by default). An address the MQTT library cannot use is an error at start;
  before, the programs retried it forever without a word.

## v0.2.0 — 2026-12-02

- **HTTP API** in the Juggler (`-http`, on port 8080 in the Docker image):
  configs, devices, screen states, commands, draw operations with their
  results, and **image uploads** — use pictures as `asset:<id>` without a
  web server of your own. Optional bearer token (`-http-token`).
- **Restarts and updates are invisible**: the Juggler keeps what each
  display holds (per relay connection) and the layers of interactive
  screens in retained MQTT topics; a new Juggler uploads only what changed.
- **Gradient and picture fills** for text and shapes (`gradient`,
  `pattern`; GIF patterns animate).
- **Transitions in interactive mode**: `"transition"` on any draw operation.
- **Upload warnings**: screen states and draw results warn when an upload
  freezes the display for more than 5 s; `max_kb` in the device config
  shrinks animations by dropping every second frame.
- Home Assistant: stale PixMQ entities are removed after a restart.
- Commands are sent once more when the display does not answer; stricter
  check of the device info reply.
- Draw operations that arrive before a display is ready wait instead of
  failing.
- Automated tests of the Juggler against a simulated broker and displays.

Upgrade: `docker compose pull && docker compose up -d`. The new compose file
publishes port 8080 and adds the volume `juggler-data`; take it over from
the repository (or add both to yours).

## v0.1.0 — 2026-12-02

First release.

- **pixmq-relay**: Bluetooth LE <-> MQTT bridge for iDotMatrix displays.
  Finds displays, keeps them connected, reconnects after power loss and
  broker outages, can leave a display alone (`"enabled": false`).
- **pixmq-juggler**:
  - scenes from images, GIFs and drawn canvases, stored in the display's
    slots when possible (the display plays them on its own), otherwise
    played live
  - clocks and countdowns (`{{time:...}}`, `{{countdown:...}}`), updated on
    the second
  - 21 transitions: fade, slides, straight and diagonal wipes, zigzag wipes,
    random ones
  - mirror and tiled groups that start together, with bezel compensation
  - interactive mode: layers with shapes, text (3x5 and 7x13 fonts), images
    and GIFs, transparency
  - rotation, gamma correction (2.2 by default)
  - commands for power, brightness, scene and mode; the desired state is kept
    in MQTT and restored after reboots
  - Home Assistant MQTT discovery
- Binaries for linux amd64, arm64, armv7, armv6; container images on
  ghcr.io; Docker Compose setup; systemd units.

Tested with two 32x32 displays (firmware 4.15) on a Raspberry Pi 3B.
