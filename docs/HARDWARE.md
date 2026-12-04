# iDotMatrix hardware findings

What we measured and observed on real displays, with the tool
`tools/probe`. The protocol itself is documented in the reference client:
https://github.com/IOKernel/idotmatrix-api-client (`docs/DEVICE-PROTOCOL.md`).
This file only records what we verified ourselves and what it means for
PixMQ.

Test setup (2026-11-30): Raspberry Pi 3 Model B with its built-in adapter,
BlueZ, two 32x32 displays, firmware 4.11, later updated to 4.15 with the
official app (same results unless noted).

| Device ID    | MAC                 | RSSI at the Pi |
|--------------|---------------------|----------------|
| `IDM-D2206F` | `D5:C1:B6:D2:20:6F` | ~ -55 to -70 dBm |
| `IDM-622BF5` | `AE:62:64:62:2B:F5` | ~ -50 to -70 dBm |

## Bluetooth

- Advertised name `IDM-` + the last 3 bytes of the MAC. Discovery matches
  on the `IDM-` prefix. No pairing needed.
- Manufacturer data key `0x5254`, value `00 70 03 04 0b 00 01 04` on both
  displays with firmware 4.11, `00 70 03 04 0f 00 01 04` after the update to
  4.15. So bytes 3-5 are most likely the screen type (3 = 32x32) and the
  firmware version (4.11 = `04 0b`, 4.15 = `04 0f`): panel size and firmware
  are known from the advertisement, before connecting. The other bytes are
  unknown.
- GATT (same as the reference client):

  | Service  | Characteristic | Properties                    | Use                       |
  |----------|----------------|-------------------------------|---------------------------|
  | `0x00fa` | `0xfa02`       | write, write-without-response | commands                  |
  | `0x00fa` | `0xfa03`       | notify                        | acknowledgements, replies |
  | `0xae00` | `0xae01`       | write-without-response        | firmware update (OTA)     |
  | `0xae00` | `0xae02`       | notify                        | firmware update (OTA)     |

  Full UUIDs use the Bluetooth base, e.g.
  `0000fa02-0000-1000-8000-00805f9b34fb`.
- MTU: BlueZ negotiates enough for 509 byte packets, the size the official
  app uses.
- Connect plus service discovery takes 0.4-1.5 s.
- **Every connect shows a connection animation** on the display and
  interrupts what was shown. Connections must be kept open.
- **A connected display stops advertising.** Scans on the same adapter do
  not see it (BlueZ reports its cached entry with RSSI 0), and neither do
  other adapters: on 2026-12-04 a second relay (laptop, RSSI -37 and -42,
  closer than the Pi) found neither display while the Pi held both; after
  the Pi relay stopped, its next scan found and connected both. So only one
  relay can hold a display, and others cannot see it until it is free.
- BlueZ allows only one discovery per adapter: a second concurrent scan
  fails with `Operation already in progress`.
- **Scanning or connecting while an upload runs can break the upload**
  (`ATT error 0x0e`, or a missing acknowledgement followed by a lost
  connection). The Pi 3B's combined WiFi/BT chip is known for weak
  coexistence.
- Two displays connected to one adapter upload in parallel at full speed
  each. More than two not tested.

## Device info

The reply to "set time" (`0b 00 01 80 ...`) is
`09 00 01 80 <major> <minor> <?> <screen type> <password flag>`.
Both displays: firmware 4.11 (later 4.15), screen type 3 = 32x32. The panel
size can be detected, no manual config needed.

## Upload speed

| What                         | Size    | Chunks | Time      | Rate     |
|------------------------------|---------|--------|-----------|----------|
| PNG 32x32                    | 0.3 KB  | 1      | 0.27 s    |          |
| same PNG again               | 0.3 KB  | 1      | 0.16 s    |          |
| GIF, 4 frames                | 2.2 KB  | 1      | 0.67 s    | 3.3 KB/s |
| GIF, 16 frames               | 6.6 KB  | 2      | 1.6 s     | 3.9 KB/s |
| GIF, 64 frames               | 24 KB   | 6      | 5.5 s     | 4.2 KB/s |
| GIF, 128 frames              | 47 KB   | 12     | 10.8 s    | 4.3 KB/s |
| GIF, 256 frames              | 93 KB   | 23     | 21.8 s    | 4.2 KB/s |
| same 64 frame GIF again      | 24 KB   | 1      | 1.0 s     | (dedup)  |

- About **0.9 s per 4096 byte chunk**. Writes without response reach
  ~5.3 KB/s regardless of pacing (0, 5, 20 ms), so the display is the
  bottleneck, not the link. PixMQ uses writes with response, like the app.
- Data the display already holds (same CRC, same display time) is answered
  "finished" after the first chunk.
- 256 frames (93 KB) played fine.

## Playback behaviour

- **A playing GIF stops while an upload runs**, for the whole upload.
- **Storage slots** (index 0-11): storing an item starts the slot cycle
  immediately; the display then cycles through all stored items on its own,
  without any BLE traffic.
- **The display time is rounded down to a multiple of 5 s** (header value
  in seconds). Measured on 2026-12-01, firmware 4.15, by eye and on video:

  | Sent | Shown |
  |------|-------|
  | still, 3 s | never shown, skipped in the cycle |
  | GIF (2 s loop), 4 s | one loop, then the next slot |
  | still, 5 s / 7 s / 9 s | ~5 s |
  | GIF (1 s loop), 8 s | 5 loops |
  | still, 10 s | 10 s |
  | GIF (1 s loop), 12 s | ~10 s |
  | still, 29 s | 25 s |

  A cycle whose only valid item is a GIF plays that GIF endlessly. The
  official app only offers 5, 10, 30, 60 and 300 s, so it never hits this.
- **"Show now"** (index 13) replaces the slot cycle and stays: a still image
  stayed for 25 s, a GIF kept playing.
- **Re-uploading any stored item into its slot restarts the whole cycle**
  from the beginning. Thanks to the dedup this is a one-chunk transfer
  (~0.3 s).
- **Group sync:** two displays got that trigger 4 ms apart and switched
  together. Filmed at 240 fps they were still within half a frame (~2 ms)
  after 4 minutes.

## Still images in slots block large GIFs

**While the slot cycle runs and one of its slots holds a still image (type
2, PNG), the display rejects GIF uploads over about 16 KB** with "not ready"
(`05 00 01 00 00`) at chunk 4 to 6, into any slot and also with "show now".
Measured on 2026-12-04, both displays, firmware 4.15, 80 and 93 KB GIFs:

| Slots before the upload | 80 KB GIF into slot 1 |
|---|---|
| empty | ok |
| a GIF in slot 0 (also a small one) | ok |
| a still image in slot 0, cycle running (immediately or 12 s later) | rejected at chunk 5 or 6 |
| a still image in slot 0, cycle stopped by a "show now" | ok |
| the GIF stored first, the still image afterwards | ok |
| the same still as a GIF with one frame in slot 0 | ok |

GIFs up to about 16 KB (4 chunks) are not affected, nor are large uploads
while no still image is in the cycle (93 KB into slot 1: 4.1 KB/s, like
"show now"). The Juggler therefore stores stills as GIFs with one frame;
"show now" keeps PNG.

This first looked like an unreliable display: the order of the tests (a
"show now" stops the cycle, storing a slot starts it) made the rejections
come and go.

The Juggler retries a failed scene after 30 s, 1 min, 2 min, ... up to
10 min, because every attempt freezes the display.

## Storage

Measured on 2026-12-04 with `IDM-D2206F` (firmware 4.15), 12 different
random GIFs stored as one scene through the Juggler:

| Per slot | Total   | Stored in | Result                                  |
| -------- | ------- | --------- | --------------------------------------- |
| 93 KB    | 1.1 MB  | 3 min 40 s | accepted                               |
| 186 KB   | 2.2 MB  | 7 min 27 s | accepted                               |
| 320 KB   | 3.85 MB | ~16 min   | accepted (a 1024 frame GIF per slot)    |

- **At least 3.85 MB fit, at least 320 KB per slot.** No "no space" answer
  so far. More was not measured: storing it would freeze the display for
  half an hour, far beyond any useful scene.
- **Stored items survive a power cycle.** After unplugging the display
  with 12 × 93 KB stored, storing the same scene again took 14 s: every
  item was recognised after its first chunk (dedup), so all 12 were still
  there.

## Colours

- Gamma 2.2 looks much better than no correction (compared by eye on
  2026-12-01).
- Even with gamma, pictures look bluish next to a monitor: the green and
  blue LEDs are brighter than the red ones. Calibrated by eye with the web
  interface on 2026-12-04, both displays (firmware 4.15) look right with
  `"white_balance": [255, 224, 192]` (green 88 %, blue 75 %).

## Reboots

- Both displays rebooted during slot tests (link lost with `btmon`
  reason `Connection Timeout (0x08)`, default scene shown afterwards).
- On firmware 4.11 it was reproducible with
  `probe -seq del,png:13,wait:7,png:13` (delete all slots, show now, wait).
  After the update to 4.15 that sequence passed.
- `IDM-D2206F` kept rebooting on 4.15 (5 of 6 slot test runs) while
  `IDM-622BF5` passed every run. The cause was its power: an unstable
  powered USB hub. On a power bank it passed 4 of 4 runs. Flash writes
  (slot uploads) probably draw the peak current.
- Recommendation: a decent dedicated 5 V supply per display. PixMQ must
  still expect reboots at any time.

## Raspberry Pi notes

- The Bluetooth adapter came soft-blocked by rfkill:
  `sudo rfkill unblock bluetooth`.
- No Go toolchain on the Pi; binaries are cross-compiled
  (`GOOS=linux GOARCH=arm64 CGO_ENABLED=0`).
