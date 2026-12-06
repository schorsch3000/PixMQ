# PixMQ — Design

Status (2026-12-01): relay and Juggler implemented and tested on hardware:
stored and live scenes, groups with synchronised start, interactive mode,
commands, Home Assistant discovery, several relays, a web interface
(static files in `internal/juggler/web`, embedded, using only the HTTP API),
the official app's picture library (`internal/cloud`, the app's own
interface, taken from its Android version 2.1.1). Usage: [README.md](README.md).
Hardware facts this design builds on are in [docs/HARDWARE.md](docs/HARDWARE.md).

PixMQ controls iDotMatrix BLE pixel displays (16x16, 32x32, 64x64) over MQTT.
It consists of two programs:

- **PixMQ Relay** — a dumb Bluetooth LE <-> MQTT bridge. Runs on low-power
  hardware (Raspberry Pi first, possibly ESP32 later).
- **PixMQ Frame Juggler** — the brain. Takes commands from users and scripts,
  renders everything, knows the iDotMatrix protocol, plays scenes, manages
  groups, and sends ready-made messages to the relay.

Reference for the device protocol:
https://github.com/IOKernel/idotmatrix-api-client

## Guiding principles

1. **The relay is dumb.** It discovers displays, keeps them connected,
   writes the byte messages it gets to the display and publishes what the
   display sends back. It does not know the iDotMatrix command set, images,
   scenes or groups. This keeps it small enough to port to an ESP32.
2. **The Juggler renders everything** and owns the protocol: resizing,
   rotation, text, geometry, alpha, transitions, GIF encoding, upload
   chunking and acknowledgements.
3. **No realtime streaming.** An upload runs at ~4 KB/s and freezes the
   screen while it runs. Anything that moves is pre-rendered into a GIF.
   Live updates are limited to small stills (clock, countdown: ~0.3 s each).
4. **Let the display do the playing.** Scenes are stored in the display's 12
   slots whenever possible; the display then cycles on its own without BLE
   traffic.
5. **All configuration lives in MQTT** as retained messages. No local
   database. A component's local config is only what it needs to reach the
   broker.
6. **Displays reboot.** Power glitches reboot them at any time. The relay
   reconnects by itself; the Juggler restores the desired state afterwards.

## Components and platform

- **Go** for both programs, single static binaries, cross-compiled for ARM.
  - BLE: `tinygo.org/x/bluetooth` (BlueZ over D-Bus).
  - MQTT: `github.com/eclipse/paho.mqtt.golang`, MQTT 3.1.1.
  - Rendering: `image`, `image/gif`, `image/draw`, `golang.org/x/image/font`.
- A later ESP32 relay would be C++ (ESP-IDF, NimBLE, `esp-mqtt`). The MQTT
  contract below is written so that it fits there too.

## Concepts

- **Device** — one physical display. ID derived from the MAC address:
  `idm-` + the last 3 bytes in lowercase hex, e.g. `idm-d2206f` (the same
  suffix the display advertises).
- **Relay** — one PixMQ Relay instance with one BLE adapter. Several relays
  can run in different rooms.
- **Group** — devices that play together: `mirror` (same content) or
  `tiled` (one larger virtual display).
- **Screen** — what users address: a single device or a group. The Juggler
  maps screens to devices.
- **Scene** — a device-independent playlist.
- **Asset** — an image or GIF referenced by URL.
- **Mode** — a screen is in `scene` mode (plays a scene) or `interactive`
  mode (accepts draw commands). Draw commands are rejected in scene mode.

## MQTT

Root prefix `pixmq/` (configurable). Topics are lowercase. JSON documents
carry a schema version `"v": 1`. Binary payloads are raw bytes.

All publishes and subscriptions use **QoS 2**. Everything runs on a LAN,
so the extra round trips cost milliseconds, while a lost or duplicated
upload chunk would corrupt an upload. MQTT keeps the order of messages on
one topic, which the upload relies on.

Deleting a retained document = publishing an empty retained payload.

### Topic overview

```
pixmq/relay/<relay_id>/status               retained, LWT   relay
pixmq/device/<device_id>/info               retained        relay
pixmq/device/<device_id>/status             retained        relay
pixmq/device/<device_id>/seen/<relay_id>    retained        relay
pixmq/device/<device_id>/tx                 -               Juggler -> relay
pixmq/device/<device_id>/reconnect          -               Juggler -> relay
pixmq/device/<device_id>/rx                 -               relay -> Juggler
pixmq/device/<device_id>/result             -               relay -> Juggler

pixmq/config/device/<device_id>             retained        users / Juggler
pixmq/config/group/<group_id>               retained        users
pixmq/config/scene/<scene_id>               retained        users
pixmq/config/screen/<screen_id>             retained        users
pixmq/config/variable/<name>                retained        users (binding to a topic)

pixmq/juggler/status                        retained, LWT   Juggler
pixmq/juggler/device/<device_id>            retained        Juggler (its slot knowledge)
pixmq/juggler/screen/<screen_id>/layers     retained        Juggler (interactive layers)
pixmq/screen/<screen_id>/state              retained        Juggler
pixmq/screen/<screen_id>/cmd/<command>      -               users -> Juggler
pixmq/screen/<screen_id>/draw               -               users -> Juggler
pixmq/screen/<screen_id>/result             -               Juggler -> users
pixmq/variable/<name>                       retained        Juggler (current value)
pixmq/variable/<name>/set                   -               users -> Juggler
```

## Relay

### Topics

**`pixmq/relay/<relay_id>/status`** — retained. Published on connect; the
last will (and a clean stop) publishes the same with `"online": false`.

```json
{"v":1,"online":true,"version":"0.1.0","adapter":"B8:27:EB:1C:68:1E"}
```

**`pixmq/device/<device_id>/info`** — retained, published when a display
is discovered for the first time by this relay.

```json
{"v":1,"mac":"D5:C1:B6:D2:20:6F","name":"IDM-D2206F","manufacturer_data":{"5254":"007003040b000104"}}
```

**`pixmq/device/<device_id>/status`** — retained, published by the relay
that owns the display, on every change.

```json
{"v":1,"connected":true,"relay":"pi-livingroom","rssi":-62,"since":"2026-11-30T18:55:12Z"}
```

`since` is when `connected` last changed. A change from `false` to `true`
tells the Juggler the display may have rebooted.

**`pixmq/device/<device_id>/seen/<relay_id>`** — retained. What this relay
last saw of the display while scanning. Rate limited (on a change of more
than 5 dB, at most once a minute otherwise). Other relays use it to leave
a free display to the one with the best signal.

```json
{"v":1,"rssi":-58,"at":"2026-11-30T18:55:12Z"}
```

**`pixmq/device/<device_id>/tx`** — binary. One protocol message, e.g. one
command or one upload chunk with its header (at most 4112 bytes). The relay
writes it to `fa02` with response, split into packets of at most 509 bytes
(less if the MTU is smaller). Messages for one display are written strictly
in arrival order.

**`pixmq/device/<device_id>/reconnect`** — `{"v":1}`. A relay that may
connect the display and has not got it forgets its failed attempts and
scans and connects right away instead of after its waiting time.

**`pixmq/device/<device_id>/rx`** — binary. Every notification of `fa03`,
unchanged.

**`pixmq/device/<device_id>/result`** — JSON, one per `tx` message, in the
same order:

```json
{"v":1,"ok":true,"bytes":4112,"ms":95}
{"v":1,"ok":false,"bytes":4112,"error":"not connected"}
```

The Juggler matches results to its `tx` messages by order. It does not have
to wait for a result before sending the next message; it waits for the
display's acknowledgement on `rx` where the protocol needs one.

### Behaviour

- **Discovery:** scans for `IDM-*` at startup and then periodically, while
  any known display is not connected. One shared scan per adapter, never
  concurrent.
- **Connections:** connects every discovered display it owns, enables
  notifications on `fa03` and keeps the connection open. Reconnects with
  backoff (1 s, 2 s, 5 s, 10 s, then every 30 s) when a display drops.
  Every reconnect shows a connection animation on the display, so there is
  no idle disconnect.
- **BLE scheduling:** a display is *busy* from a `tx` write until its next
  `rx` notification or 5 s, whichever is first. Scans and connects wait until
  no display on the adapter is busy, because they can break running uploads.
- **Opt-out:** the relay reads `pixmq/config/device/+` and leaves displays
  with `"enabled": false` alone (disconnects them if connected).
- **Errors:** a `tx` for a display that is not connected is answered with an
  error result and dropped, never queued, unless another relay holds the
  display (then that one answers). The Juggler decides what to retry.
- **Local config** (flags or environment): broker URL, credentials, relay
  ID (default: hostname), adapter, topic prefix.
- **Ownership:** a relay connects every free display it sees; with several
  relays in range of one display, see "Several relays" below.

## Juggler

### Responsibilities

- **Device layer:** the iDotMatrix protocol (port of the reference client):
  commands, upload chunking with the 16 byte header and CRC32, waiting for
  chunk acknowledgements on `rx` (5 s timeout), restarting an upload from
  the first chunk after an error (one retry). One operation per display at
  a time. A new connection is recognised by a new `since` in the status; a
  relay republishing the same status after a broker reconnect is not one.
- **Device bootstrap:** when a display's `status` changes to connected, send
  "set time" (keeps the clock right) and read the device info from the reply
  (firmware, panel size). Store the size in `pixmq/config/device/<id>` if it
  is not set.
- **Device state cache:** what is stored in which slot (CRC, display time),
  what is shown now. Reset when a display reconnects, then restore the
  screen's desired state. Saved per relay connection in
  `pixmq/juggler/device/<id>`: a restarted Juggler takes it over when the
  connection is the same and uploads only what changed. Interactive layers
  are saved as their draw operations in `pixmq/juggler/screen/<id>/layers`.
- **Rendering:** scenes and draw commands rendered for the screen's size and
  each member's rotation, encoded as PNG (stills) or GIF (anything that
  moves). GIF rules from the reference client: full frames, one 256 colour
  table, disposal 2.
- **Playback:** see scenes below.
- **Screens and groups:** fan out to the members; in tiled groups each
  member gets its slice.
- **Home Assistant:** MQTT discovery per screen: a `light` (power and
  brightness), a `select` for the scene, a `select` for the mode.

### Configuration

```
pixmq/config/device/<device_id>   {"v":1,"name":"Kitchen","size":32,"rotation":90,"enabled":true}
pixmq/config/group/<group_id>     {"v":1,"name":"Wall","type":"mirror","members":["idm-d2206f","idm-622bf5"]}
                                  {"v":1,"name":"Wall","type":"tiled","members":[
                                      {"device":"idm-d2206f","x":0,"y":0},
                                      {"device":"idm-622bf5","x":32,"y":0}]}
pixmq/config/scene/<scene_id>     scene definition, see below
pixmq/config/screen/<screen_id>   {"v":1,"mode":"scene","scene":"<scene_id>"}
                                  {"v":1,"mode":"interactive"}
```

- `rotation`: `0`, `90`, `180` or `270` degrees clockwise. The Juggler
  rotates every frame before upload. In a tiled group each member has its
  own rotation.
- `size`: filled in by the Juggler from the device info; can be overridden.
- `gamma`: colour correction for the LEDs, default `2.2`; `1` turns it off.
- A screen ID is a device ID or a group ID.
- On startup the Juggler subscribes to `pixmq/config/#` and builds its state
  from it.

### Runtime topics

```
pixmq/juggler/status                retained, LWT
pixmq/screen/<screen_id>/state      retained   {"v":1,"mode":"scene","scene":"morning","playback":"stored","since":"..."}
pixmq/screen/<screen_id>/cmd/<cmd>  power, brightness, play-scene, next, ...
pixmq/screen/<screen_id>/draw       interactive draw operations
pixmq/screen/<screen_id>/result     {"v":1,"id":"<correlation>","ok":false,"error":"not in interactive mode"}
```

Commands and draw operations may carry an `"id"`; the result echoes it.

Commands (implemented): `power` (`on`/`off`), `brightness` (5-100, 0 is
off), `scene` (scene ID, switches to scene mode), `mode` (`scene`,
`interactive`). A command does not act on the displays directly: it
updates `pixmq/config/screen/<id>` (fields `power`, `brightness`, `mode`,
`scene`), so the desired state stays in MQTT and is restored after a
display reboot or a Juggler restart.

Home Assistant discovery (implemented, prefix `homeassistant`, flag
`-ha-prefix`, empty disables it): every display and every group becomes a
device with a `light` (power, brightness), a `select` for the mode and a
`select` for the scene, available while `pixmq/juggler/status` is online.

## Assets

Referenced by URL, never stored as bytes in MQTT. The Juggler fetches,
decodes, resizes and caches them. Schemes: `http`, `https`, `file` (with
`-allow-file-urls`), and `asset:<id>` for images uploaded through the
Juggler's HTTP API: they are kept in its data directory, named by their
content hash. The HTTP API mirrors the MQTT topics (configs, commands,
draw operations, states) for clients that prefer HTTP; see README.md.

## Scenes

A scene is an ordered list of items, played in a loop:

- `image` — still image, shown for a duration.
- `animation` — GIF, shown for a duration or a loop count.
- `transition` — fade, slide, wipe, ... between neighbouring items, rendered
  into a GIF.
- `canvas` — layers of images, text and geometry with dynamic content
  (clock, countdown, weather, ...). Same renderer as interactive mode.
- `scene` — a reference to another scene, expanded in place.

```json
{
  "v": 1,
  "name": "Morning",
  "items": [
    {"type": "image", "url": "https://.../sun.png", "duration": "10s"},
    {"type": "transition", "effect": "slide-left", "duration": "500ms"},
    {"type": "animation", "url": "https://.../coffee.gif", "loops": 3},
    {"type": "canvas", "duration": "30s", "layers": [
      {"op": "fill", "color": "#001020"},
      {"op": "text", "text": "{{time:15:04}}", "rect": [0, 10, 32, 12], "color": "#ffffff"}
    ]},
    {"type": "scene", "ref": "weather"}
  ]
}
```

Scenes are resolution independent; the Juggler renders each item for the
target screen.

### Playback

The Juggler compiles a scene into one of two playback strategies:

- **Stored** — if the expanded scene has at most 12 items, no dynamic
  content, and every duration is a multiple of 5 s (the display rounds
  display times down to 5 s steps, see hardware findings). Each item is
  rendered and uploaded into a slot with its duration as the display time;
  a transition is baked into the start of the following item's GIF.
  A loop count becomes a duration (loops x GIF length, rounded up to 5 s;
  the GIF keeps looping until then). The display cycles
  on its own. The screen freezes once during the upload; uploading an
  unchanged scene again is cheap (dedup).
- **Live** — everything else. The Juggler keeps the timeline and uploads
  each item with "show now" when it is due. Uploads freeze the screen, so
  items must be small, and the Juggler uploads the next item early enough
  that it is ready on time.

Switching back from a "show now" (interactive mode, live item) to a stored
scene: re-upload one stored item into its slot, which restarts the cycle.
Unused slots are deleted so that nothing stale cycles; never delete all
slots while something is shown (firmware 4.11 rebooted on that).

### Groups

Mirror and tiled groups use the stored strategy with a synchronised start:
upload the slots of every member, then send the restart trigger (re-upload
of slot 0) to all members at the same moment. Measured precision: ~2 ms,
no drift over minutes (see hardware findings). Across several relays the
Juggler sends the triggers to all relays at once; if LAN latency is not
good enough, a scheduled send time on the relays (NTP) is the fallback.

Live playback in groups is best effort.

- The group screen controls its members; their own screen configs are
  inactive while the group screen is in scene mode. A display in several
  such groups belongs to the first group by ID.
- Mirror: every member renders the scene for its own size and rotation.
- Tiled: the scene is rendered once on the canvas that covers all members
  (`x`, `y` are the member's top left pixel), each member gets its part.
  Leaving gaps between members on the canvas (e.g. `x: 35` next to a 32
  pixel display at `x: 0`) drops those pixels, which compensates for the
  frames of the displays.
- The members are restarted together after every change and whenever a
  member (re)connects. Implemented and verified on hardware 2026-12-01:
  trigger sent 0.5 ms apart, the displays switch visibly together.

## Interactive mode

Draw operations target named **layers**. The Juggler keeps a layer stack per
screen, composites it and uploads the result with "show now". Updating one
layer (e.g. a clock) leaves the others untouched.

- `image` — still or GIF, fullscreen or into a rectangle.
- `text` — font, size, alignment; fill is a solid colour, a gradient, or a
  bitmap (an image aligned like the text, the text acts as the mask).
- `line`, `rect`, `circle`, ... — colour, thickness, fill.
- `clear`, `fill` — whole screen, optionally with a transition (fade,
  slide, ...), pre-rendered as a GIF.
- `remove` — remove a layer.

Every operation has an optional `alpha` for the whole operation.

```json
{"layer":"clock","op":"text","rect":[0,20,32,12],"text":"12:45","color":"#fff","alpha":0.8}
```

The Juggler estimates the upload time (~0.9 s per 4 KB) and can warn about
operations that would freeze the screen for long.

## Several relays

Several relays may be in range of the same display. There is no
coordinator; every relay follows the others' topics (`relay/+/status`,
`device/+/status`, `device/+/seen/+`, `device/+/info`) and applies the same
rules (`internal/relay/peers.go`):

- **A connected display stops advertising** (docs/HARDWARE.md), so only one
  relay can hold it and the others cannot even see it. The holder is the
  relay its status names, as long as that relay is online.
- Only the holder answers `tx` and publishes the display's status. Another
  relay never overwrites it, also not after a broker reconnect. A status
  that names this relay from before its restart is corrected to
  `connected: false`.
- Displays known from `info` count as known to every relay: while nobody
  holds one, every relay looks for it every 30 s, so a display moves to
  another relay within about half a minute when its relay stops.
- **A free display goes to the best signal:** a relay that sees it waits up
  to 90 s while another online relay saw it at least 6 dB stronger
  (`seen`), to give that one the chance; then it connects anyway. Otherwise
  the first relay that sees it connects.
- Held displays are never moved to a relay with a better signal: the other
  relays cannot measure it while it is connected, and every move shows the
  connection animation.
- **A relay that dies** leaves `connected: true` in the status of its
  displays; its last will (`online: false`) tells the others and the
  Juggler that it no longer serves them. But BlueZ keeps the connections
  of a dead relay process, so the displays stay on that adapter (and do
  not advertise) until the relay is restarted (systemd and Docker Compose
  restart it): the new process corrects the left over status and takes
  over the existing connection within seconds, without a new connect.

Not measured yet: the group trigger across relays. The Juggler sends the
triggers to all members at once; if LAN latency is not good enough, a
scheduled send time on the relays (NTP) is the fallback.

## Open questions

1. How many displays one adapter can hold (two work).
2. Behaviour on 16x16 and 64x64 panels; only 32x32 tested so far.
3. MQTT broker must have persistence enabled (Mosquitto: `persistence true`),
   otherwise all config is lost on a broker restart. An export/import tool
   for `pixmq/config/#` is cheap insurance.

## Development environment

- The relay is developed against a Raspberry Pi 3B at `10.0.100.50` (user
  `pi`), which is in range of the displays. Cross-compile and copy:
  `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build`.
- `tools/probe` is the measurement tool used for docs/HARDWARE.md.
- `tools/pixctl` drives one display through a relay with the Juggler's
  device layer (`pixctl -device idm-d2206f test-gif 64`).
- `go test ./...` runs the device layer against a simulated relay and
  display, no hardware needed.
