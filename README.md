# PixMQ

PixMQ controls iDotMatrix Bluetooth LE pixel displays (16x16, 32x32, 64x64)
over MQTT:

- **pixmq-relay** — a small Bluetooth LE <-> MQTT bridge. Run one near your
  displays (a Raspberry Pi with built-in Bluetooth is enough). It finds the
  displays, keeps them connected and passes bytes back and forth.
- **pixmq-juggler** — the brain. It renders scenes, groups, interactive
  drawings, clocks and countdowns, and plays them on the displays through
  the relays. It can run anywhere that reaches the broker.

All configuration lives in MQTT as retained messages. Home Assistant finds
the displays by MQTT discovery.

How it works and why: [DESIGN.md](DESIGN.md). Measured hardware behaviour:
[docs/HARDWARE.md](docs/HARDWARE.md).

## Install

Requirements: an MQTT broker with persistence enabled (Mosquitto:
`persistence true`, otherwise the configuration is lost when the broker
restarts), Go 1.27 to build, BlueZ on a Linux relay machine.

The GitHub releases have a package per program and machine,
`pixmq-juggler-<version>-<platform>` and `pixmq-relay-<version>-<platform>`:
`linux-arm64` (Raspberry Pi 3/4/5 with a 64 bit OS), `linux-armv7` (32 bit
OS), `linux-armv6` (Pi Zero, Pi 1), `linux-amd64` (PCs), `windows-amd64`,
`windows-arm64` (zip), and for the Juggler also `darwin-amd64`,
`darwin-arm64` (macOS). The relay on Windows uses the system's Bluetooth
(Windows 10 or newer, no adapter choice); it has not been tried on real
hardware yet. The relay is not built for macOS: its Bluetooth library
needs cgo there (build it on a Mac: `go build ./cmd/pixmq-relay`).

Build them yourself with `make release VERSION=v0.1.0` (all packages in
`release/`) or `make` (the programs for this machine, in `build/`). A
release is built by GitHub Actions when a tag `v*` is pushed.

On the relay machine, in the unpacked package (the same for
`pixmq-juggler` wherever it runs; both can run on the same Pi):

```sh
sudo install pixmq-relay /usr/local/bin/
sudo install -D -m 600 deploy/pixmq.env /etc/pixmq/pixmq.env   # set PIXMQ_BROKER
sudo install -m 644 deploy/pixmq-relay.service /etc/systemd/system/
sudo systemctl enable --now pixmq-relay
```

If Bluetooth is blocked: `sudo rfkill unblock bluetooth`.

### Docker

Images (scratch, only the static binary): `ghcr.io/schorsch3000/pixmq-relay`
and `ghcr.io/schorsch3000/pixmq-juggler`, for amd64, arm64, armv7 and armv6
(`latest`, versions, `edge` for main). The relay uses the host's BlueZ
through the D-Bus socket, so the host needs Bluetooth running; no
privileges or host network needed.

```sh
cp .env.example .env                       # broker, relay ID, time zone
docker compose up -d                       # relay + Juggler, your broker
docker compose --profile broker up -d      # plus a bundled Mosquitto
```

Local pictures go into `./assets` and are used as `file:///assets/name.png`.
On machines without displays nearby, run only the Juggler
(`docker compose up -d juggler`); for more rooms run only the relay, each
with its own `PIXMQ_RELAY_ID`. Relays may overlap: a display goes to the
relay with the best signal and moves to another one within about half a
minute when its relay stops (a crashed relay keeps its displays until it
is restarted: BlueZ holds the connections).

Settings come from `/etc/pixmq/pixmq.env` or flags (`-help`): broker URL and
credentials, topic prefix (default `pixmq`), relay ID (default: host name),
Bluetooth adapter, Home Assistant prefix (default `homeassistant`, empty
disables discovery), `TZ` for clocks. The Juggler loads asset URLs over http
and https; `-allow-file-urls` also allows `file://`, read below `-file-root`
(`PIXMQ_FILE_ROOT`, default `/`): with `-file-root /srv/pixmq`,
`file:///assets/a.png` is `/srv/pixmq/assets/a.png`.

Displays need no pairing. Within a minute after the relay starts they show
up as `pixmq/device/idm-xxxxxx/...` (the last 6 hex digits of the address,
as in the display's name `IDM-XXXXXX`). Use one power supply per display
that can deliver its peak current: weak supplies make them reboot.

### Home Assistant app

The relay also runs as a Home Assistant app (add-on) on Home Assistant OS,
e.g. on a Raspberry Pi with its built-in Bluetooth (64-bit: aarch64, or
amd64). Add `https://github.com/schorsch3000/PixMQ` under Settings > Apps >
App store > Repositories and install **PixMQ Relay**. Without a broker
option it uses the Mosquitto broker app. The Juggler runs elsewhere (Docker,
release package). See [its documentation](homeassistant/pixmq-relay/DOCS.md).

## Web interface

The Juggler's HTTP port (`-http :8080`, on in the Docker image) also serves
a web interface: open `http://<juggler>:8080/`. It does everything the API
does:

- **Screens**: a live picture of every display and group, power,
  brightness, mode and scene; in interactive mode a pixel painter, text and
  shapes, pictures, the layers and raw draw operations, each with a
  transition if you like.
- **Scenes**: an editor for every item type with a live preview of the
  unsaved scene (or of one item, ▶), how long the loops of an animation
  last, and whether the scene is stored in the displays or played live.
- **Groups**: members, mirror or tiled, and the tiled layout by dragging
  the displays into place.
- **Displays**: status and what each display is busy with right now
  (uploading with progress and time left, a command, preparing content,
  calibration, operations waiting), its last upload and last error;
  firmware, name, rotation, upload limit, disabling a
  display for the official app, and **colour calibration**: sliders for
  red, green, blue and gamma that the display shows live on a test card (or
  your own picture) while you compare it with the monitor.
- **Relays**: which relays are online (version, adapter), the displays each
  holds with their signal, and which other displays their scans found;
  offline relays can be forgotten.
- **Variables**: their values, setting them, and binding them to an MQTT
  topic with a query you can try on the last message.
- **Images**: upload by drag and drop, rename, see what is in use, and
  delete the drawings no screen needs any more; the **library of the
  official app** (about 750 animations and 350 images for 32 × 32 in five
  categories): browse it, take single pictures, or download all of it. The
  image picker of scenes and interactive mode has it as a tab too. The
  pictures belong to the app's maker: they are fetched from its server
  into your Juggler's data directory and are not part of PixMQ.

With `-http-token` it asks for the token once and keeps it in the browser.

## Configuration

Retained JSON documents under `pixmq/config/`. Publish them with any MQTT
client, e.g.

```sh
mosquitto_pub -r -t pixmq/config/screen/idm-d2206f -m '{"v":1,"mode":"scene","scene":"morning"}'
```

An empty retained message deletes a document.

### Displays: `pixmq/config/device/<id>`

```json
{"v": 1, "name": "Kitchen", "rotation": 90, "gamma": 2.2, "enabled": true}
```

| Field | |
|---|---|
| `name` | name in Home Assistant |
| `size` | panel size; filled in by the Juggler from the display |
| `rotation` | `0`, `90`, `180`, `270`: degrees clockwise every picture is turned |
| `gamma` | colour correction, default `2.2`, `1` turns it off |
| `white_balance` | `[r, g, b]`, each 0 to 255: scales the channels before the gamma correction. Many panels show white bluish (green and blue LEDs brighter than red), e.g. `[255, 176, 240]`; easiest set with the calibration in the web interface |
| `max_kb` | largest upload in KB: bigger animations lose every second frame until they fit (same length, less smooth); uploads run at about 4 KB/s and freeze the display |
| `enabled` | `false`: the relay disconnects the display and leaves it alone, e.g. to use the official app |

### Scenes: `pixmq/config/scene/<id>`

A playlist, played in a loop.

```json
{"v": 1, "name": "Morning", "items": [
  {"type": "image", "url": "https://example.com/sun.png", "duration": "10s"},
  {"type": "animation", "url": "https://example.com/coffee.gif", "loops": 3},
  {"type": "canvas", "duration": "30s", "layers": [
    {"op": "fill", "color": "#001030"},
    {"op": "text", "text": "{{time:15:04}}", "rect": [0, 6, 32, 7], "align": "center"},
    {"op": "text", "text": "{{countdown:2026-12-24T18:00:00+01:00}}", "rect": [0, 18, 32, 7], "align": "center"}
  ]},
  {"type": "scene", "ref": "weather"}
]}
```

| Item | |
|---|---|
| `image` | still image (PNG, JPEG, GIF), `duration` (default 10s), `fit` |
| `animation` | GIF, `duration` or `loops` (default 1), `fit` |
| `canvas` | drawn with the operations of interactive mode (`layers`), `duration` |
| `scene` | the items of another scene (`ref`) |
| `transition` | `effect` and `duration` (default 500ms): leads into the next item (after the last item: into the first) |

Every item may have a `name`: it only helps to keep things apart (the web
interface shows it), the Juggler ignores it. `"disabled": true` leaves an
item out of the scene without deleting it; the same works for the drawing
operations of a canvas. A disabled item keeps the switches of its
operations.

Transition effects: `fade`, `slide-left`, `slide-right`, `slide-up`,
`slide-down` (the next picture pushes the current one out), `wipe-left`,
`wipe-right`, `wipe-up`, `wipe-down` (an edge uncovers the next picture),
`wipe-up-left`, `wipe-up-right`, `wipe-down-left`, `wipe-down-right` (a
diagonal edge from the opposite corner), `zigzag-left`, `zigzag-right`,
`zigzag-up`, `zigzag-down` (a wipe with a zigzag edge); `slide-random`,
`wipe-random`, `zigzag-random` (a random direction of that kind) and
`random` (fade, slides, wipes and zigzags a quarter each, then a random
direction). In a stored scene a random effect is picked once (the display
plays what it holds); in a live scene anew on every pass. The
transition becomes the start of the next item's animation, so it also works
in stored scenes and does not count as an item; its time is part of the next
item's duration.

`fit`: `contain` (default, whole picture with black bars), `cover` (fills,
cropped), `stretch`.

Text placeholders: `{{time:LAYOUT}}` with a
[Go time layout](https://pkg.go.dev/time#pkg-constants) (`15:04:05`,
`02.01.2006`), `{{countdown:RFC3339 time}}` (`04:05:06`, `3d 04h` from
one day on; both fit 32 pixels in the small font). A format after `|`
changes the countdown: `{{countdown:2026-12-24T18:00:00+01:00|%H:%m}}` with
`%d` days, `%h` hours of the day, `%H` hours in total, `%m`/`%M` minutes of
the hour / in total, `%s`/`%S` seconds of the minute / in total, `%%` a
percent sign. `{{var:name}}` shows a variable (see below); a format after
`|` formats numbers or text with printf: `{{var:outside|%.1f °C}}`,
`{{var:count|%d}}`, `{{var:door|door %s}}`. A variable without a value
shows as `?`.

**Playback.** A scene with at most 12 items, no placeholders and only
durations in steps of 5 seconds (5s, 10s, 15s, ...) is stored in the
display: it plays on its own, without Bluetooth traffic. Everything else is
played live by the Juggler, which uploads each item when it is due (about
0.3 s for a still, 4 KB per second for GIFs; the display freezes during an
upload).

### Groups: `pixmq/config/group/<id>`

```json
{"v": 1, "name": "Wall", "type": "mirror", "members": ["idm-d2206f", "idm-622bf5"]}
{"v": 1, "name": "Wall", "type": "tiled", "members": [
  {"device": "idm-622bf5", "x": 0, "y": 0},
  {"device": "idm-d2206f", "x": 35, "y": 0}]}
```

`mirror` shows the same on all members, `tiled` spreads one picture over
them (`x`, `y`: the top left pixel of each display on the group's canvas).
Leave gaps for the frames of the displays (`35` instead of `32` above). The
members start their cycles together (within a few milliseconds).

### Variables

Values that scene texts show with `{{var:name}}`, e.g. a temperature or a
message. A variable is set

- with the command topic `pixmq/variable/<name>/set` (plain payload), the
  web interface or `PUT /api/v1/variables/<name>`, or
- from another MQTT topic: `pixmq/config/variable/<name>` binds it, and
  every message on that topic sets the value.

```json
{"v": 1, "name": "Outside", "topic": "zigbee2mqtt/garden", "query": ".temperature"}
```

| Field | |
|---|---|
| `topic` | MQTT topic the value comes from; `+` and `#` work |
| `query` | path into the message: `.temperature`, `.sensors[0].value`, `.["key with spaces"]`, also JSONPath style `$.a.b`; empty: the whole message. Objects and lists become JSON |
| `format` | `auto` (default: JSON, else YAML, else the text), `json`, `yaml`, `text` |
| `name` | what the web interface shows |

The current values are kept in `pixmq/variable/<name>` (retained, `{"value":
"21.5", "updated": ..., "source": ...}`), so they survive restarts. Scenes
with variables play live, so a change shows within a second.

### Screens: `pixmq/config/screen/<id>`

What a display (screen ID = device ID) or a group (screen ID = group ID)
shows:

```json
{"v": 1, "mode": "scene", "scene": "morning", "power": true, "brightness": 80}
{"v": 1, "mode": "interactive"}
```

A configured group screen controls its members; their own screen configs
wait until the group screen is deleted.

## Commands

`pixmq/screen/<id>/cmd/<command>`, plain payload. They update the screen
config, so the state survives reboots.

| Command | Payload |
|---|---|
| `power` | `on`, `off` |
| `brightness` | `5` to `100` (`0` switches off) |
| `scene` | scene ID, switches to scene mode |
| `mode` | `scene`, `interactive` |

The answer comes on `pixmq/screen/<id>/result`, the current state on
`pixmq/screen/<id>/state` (retained). The state and the results of draw
operations carry a `warning` when an upload takes longer than 5 s.

## Interactive mode

In interactive mode, `pixmq/screen/<id>/draw` takes draw operations (one
JSON object or an array). They paint into named layers (`"layer"`, default
`main`, stacked in the order they were created); the Juggler shows the
result about 0.3 s later. Each operation may carry an `"id"`, which the
result on `pixmq/screen/<id>/result` echoes.

```sh
mosquitto_pub -t pixmq/screen/idm-d2206f/draw -m '[
  {"layer": "bg", "op": "fill", "color": "#001030"},
  {"layer": "clock", "op": "text", "text": "12:45", "rect": [0, 2, 32, 7], "align": "center"}]'
mosquitto_pub -t pixmq/screen/idm-d2206f/draw -m '[
  {"layer": "clock", "op": "clear"},
  {"layer": "clock", "op": "text", "text": "12:46", "rect": [0, 2, 32, 7], "align": "center"}]'
```

| Operation | Fields |
|---|---|
| `fill` | `color` |
| `pixel` | `x`, `y`, `color` |
| `line` | `x`, `y`, `x2`, `y2`, `width`, `color` |
| `rect` | `rect` `[x, y, w, h]`, `fill`, `width`, `color` |
| `circle` | `x`, `y` (centre), `r`, `fill`, `color` |
| `text` | `text` (`\n` for lines), `x`, `y` or `rect` (centred vertically), `align` (`left`, `center`, `right`), `font` (see below), `variable`, `color` |
| `image` | `url` (PNG, JPEG, GIF; GIFs animate the layer), `rect`, `fit` |
| `clear` | empties the layer |
| `remove` | deletes the layer |

Fonts: `small` (3x5, capitals; the default) and the X11 pixel fonts `4x6`,
`5x7`, `5x8`, `6x9`, `6x10`, `6x12`, `6x13`, `6x13B`, `7x13` (also called
`medium`), `7x13B`, `8x13`, `8x13B`, `9x15`, `9x15B`, `10x20` (width x
height, B: bold). All have the German umlauts and ß; the X11 fonts all of
Latin-1 and €, arrows, ♥, ✓. Characters sit in a fixed cell; with
`"variable": true` each is only as wide as its pixels, with one column
between them (narrower texts, e.g. a clock).

Instead of `color`, `fill`, `line`, `rect`, `circle` and `text` can be
painted with `gradient` (two or more colours, evenly spaced; `direction`:
`horizontal`, `vertical`, `diagonal`, `diagonal-up`, or instead `angle` in
degrees: 0 runs left to right, 90 top to bottom, 45 from the top left corner
to the bottom right one) or `pattern` (a picture
URL; a GIF animates; `fit`, default `cover`). Both are stretched over what
the operation draws, e.g. the letters of a text:

```json
{"op": "text", "text": "HELLO", "rect": [0, 12, 32, 7], "align": "center", "gradient": ["red", "yellow", "green"]}
```

Every operation can take a `transition` (`{"effect": "fade", "duration":
"500ms"}`, all effects of scenes including the random ones): the change of
the request is shown with that effect from the picture before.

Every operation takes `alpha` (0 to 1). Colours: `#rgb`, `#rrggbb`,
`#rrggbbaa` or `black`, `white`, `red`, `green`, `blue`, `yellow`, `cyan`,
`magenta`, `orange`, `purple`, `gray`.

## HTTP API

The Juggler can also be used over HTTP (`-http :8080`, `PIXMQ_HTTP`; on by
default in the Docker image). It does what the MQTT topics do, and takes
images as the request body, so you need no web server for your pictures.
Uploads are kept in the data directory (`-data`, `PIXMQ_DATA`; `/data` in
the image, `/var/lib/pixmq` with the systemd unit). The Juggler must be able
to write it and does not start otherwise; the Docker image runs as user
65534, so a host directory or an older volume mounted at `/data` needs
`chown -R 65534:65534`. With `-http-token` /
`PIXMQ_HTTP_TOKEN` every request needs `Authorization: Bearer <token>`.

| Request | |
|---|---|
| `GET /api/v1/config/{kind}` | all documents of a kind: `device`, `scene`, `group`, `screen`, `variable` |
| `GET`, `PUT`, `DELETE /api/v1/config/{kind}/{id}` | one config document; `PUT` checks it and publishes it to MQTT |
| `GET /api/v1/devices` | the displays with relay status, info and size, what they are busy with (`activity`: the running upload with its progress or command, operations waiting, the last upload and the last error), the screen that controls them, and whether the Juggler is preparing content for them or calibrating them |
| `DELETE /api/v1/relays/{id}` | forget an offline relay: removes its status and what its scans saw from the broker |
| `GET /api/v1/relays` | the relays (online, version, adapter), the displays each holds with their signal, and the displays their scans found (`sees`, with the relay that holds them, if any) |
| `GET /api/v1/screens`, `GET /api/v1/screens/{id}` | screen states |
| `POST /api/v1/screens/{id}/cmd/{command}` | a command, the value as body |
| `POST /api/v1/screens/{id}/draw` | draw operations (JSON), or an image (`Content-Type: image/...`) with the query parameters `layer`, `rect=x,y,w,h`, `fit`, `alpha`; answers with the results |
| `POST /api/v1/assets` | upload an image (PNG, JPEG, GIF); answers with its `id` and a `url` (`asset:<id>`) to use in scenes and draw operations |
| `GET /api/v1/assets`, `GET`, `DELETE /api/v1/assets/{id}` | uploaded images; the list has their name, format, size and whether a config or a screen's layers use them (`used`) |
| `PUT /api/v1/assets/{id}/name` | rename an image (plain text body); `POST /api/v1/assets?name=…` names it on upload |
| `GET /api/v1/screens/{id}/preview` | what the screen shows, as a GIF (its scene, or the picture of interactive mode) |
| `POST /api/v1/preview` | a scene document (body) rendered as a GIF, on the canvas of `?screen=<id>` or `?size=<w>x<h>` (default 32x32); items are cut after 8 s, without colour correction. `?format=apng` or `webp` (lossless) keep more than 256 colours, `?grid=1` enlarges it like `grid`. The answer's `X-Colors` is its number of colours; `X-Preview-Seed` and `X-Preview-Time` passed back as `?seed=` and `?at=` render the same preview again (random effects, clocks) |
| `GET /api/v1/grid?url=<url>`, `POST /api/v1/grid` | a picture (of the URL, or the body) enlarged to about 512 pixels with black gaps between the pixels, like the LED panel; a GIF stays an animated GIF (or `?format=apng`, `webp`), others become a PNG |
| `GET /api/v1/media?url=…` | size, frame count and loop length (`duration_ms`) of a picture, as the Juggler decodes it |
| `POST /api/v1/devices/{id}/reconnect` | asks the relays to try a disconnected display now, without their waiting time after failed attempts |
| `POST /api/v1/devices/{id}/calibrate` | shows the test card (or `url`) with `{"white_balance": [r, g, b], "gamma": 2.2}` on the display; its screen pauses until `DELETE` on the same path, or 5 minutes after the last call |
| `GET /api/v1/testcard?size=32` | the calibration test card, uncorrected (PNG) |
| `GET /api/v1/variables`, `GET`, `PUT`, `DELETE /api/v1/variables/{name}` | variables: values, where they came from, bindings and the last bound message; `PUT` sets the value (plain text body), `DELETE` removes it. Bindings are config documents of kind `variable` |
| `POST /api/v1/query` | tries a query: `{"payload": "...", "format": "auto", "query": ".a.b"}` gives `{"value": ...}` |
| `GET /api/v1/library` | the app library's categories, the state of a "download all" and how many pictures were taken |
| `GET /api/v1/library/{type}/{category}?page=1&size=32x32` | a page of the library: `type` `animation` or `image`, `category` `everyday`, `festival`, `expression`, `creative`, `business`; `device=<id>` instead of `size` uses that display's size and model; each item says whether it is in your images (`asset`) |
| `GET /api/v1/library/file/{id}?url=...` | a library picture (cached in the data directory) |
| `POST /api/v1/library/import` | takes a picture into your images: `{"id", "url", "type", "category", "width", "height"}` from a page |
| `POST`, `DELETE /api/v1/library/download-all?size=32x32` | starts or stops taking the whole library for that size |
| `GET /api/v1/info` | version, transition effects and what this Juggler allows, for the web interface |

```sh
J=http://pi:8080/api/v1
url=$(curl -s --data-binary @cat.gif -H 'Content-Type: image/gif' $J/assets | jq -r .url)
curl -X PUT $J/config/scene/cat -d '{"v":1,"items":[{"type":"animation","url":"'$url'","loops":3}]}'
curl -X POST $J/screens/idm-d2206f/cmd/scene -d cat
# interactive: show a picture right away
curl -X POST $J/screens/idm-d2206f/cmd/mode -d interactive
curl --data-binary @photo.jpg -H 'Content-Type: image/jpeg' "$J/screens/idm-d2206f/draw?layer=photo&fit=cover"
```

## Home Assistant

With discovery enabled every display and every group appears as a device
with a light (on/off, brightness), a brightness number, a mode select and a
scene select.

## Tools

- `pixctl -device idm-d2206f info|brightness 50|on|off|show file.png|test-gif 64|delete 0 1`
  talks to one display through a relay.
- `tools/probe` measures Bluetooth behaviour directly (see docs/HARDWARE.md).

## License

MIT, see [LICENSE](LICENSE).
