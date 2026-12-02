# Changelog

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
