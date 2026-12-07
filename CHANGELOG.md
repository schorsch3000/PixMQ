# Changelog

## v0.7.2 — 2026-12-07

- Web interface: previews of scenes and screens are APNGs instead of GIFs:
  all colours, and about ten times faster to make. The download window
  starts with APNG; GIF is still there. The API's previews stay GIFs
  unless `?format=` says otherwise.

## v0.7.1 — 2026-12-07

- Web interface: a click outside a dialog closes it, like Escape (not the
  login).

## v0.7.0 — 2026-12-06

- Scene previews download as GIF, APNG or WebP (lossless, animated), each
  as Original or Grid. A GIF has at most 256 colours: the download window
  says when a scene has more, and then shows it as an APNG. A download
  renders the preview again with the same random effects and time.
- HTTP API: `/api/v1/preview` and `/api/v1/grid` take `?format=apng` or
  `webp`, the preview also `?grid=1`, `?seed=` and `?at=`; previews answer
  with their number of colours (`X-Colors`).

## v0.6.2 — 2026-12-06

- Web interface: a click on a scene's preview (overview and editor) shows
  it large with a download, like the pictures of image fields. A toggle
  chooses Original (the picture pixel for pixel, e.g. the GIF for a
  display) or Grid (enlarged to about 512 pixels with the gaps between the
  LEDs), for the view and the download.
- HTTP API: `/api/v1/grid` enlarges a picture (`?url=` or the body) with
  the gaps between the LEDs.

## v0.6.1 — 2026-12-06

- Gradients run at any angle: `"angle": 30` (degrees, 0 left to right, 90
  top to bottom) instead of a named direction; in the web interface
  "angle…" in the direction list, with a slider and a degree field.

## v0.6.0 — 2026-12-06

- The Juggler does not start when it cannot write its data directory, and
  says which directory and which user; uploads failed quietly before.
- Web interface: messages show above open dialogs (an upload error in the
  image chooser was hidden behind it) and errors go to the browser console
  too; "Your images" in the chooser leaves out the app library's pictures;
  uploading several files at once uploads all of them.
- Web interface: a click on the small picture next to an image field shows
  it large, with the gaps between the LEDs, and offers it for download.
- Scene editor: the head with the save button stays in view like the
  preview.
- The Home Assistant app has an icon and a logo.

## v0.5.0 — 2026-12-06

- **Home Assistant app** for the relay (`homeassistant/pixmq-relay`, the
  repository is this one): a Raspberry Pi with Home Assistant OS becomes a
  relay, with the Mosquitto broker app found by itself.

## v0.4.0 — 2026-12-06

- **Web interface** at the Juggler's HTTP port: live pictures of all
  screens and their controls, a pixel painter and every draw operation for
  interactive mode, a scene editor with a live preview, the tiled layout of
  groups by dragging, display settings and an image library. The scene
  editor plays single items (a transition between its neighbours), shows
  how long the loops of an animation last, and the previews show the dark
  gaps between the LEDs.
- **Switch items off** in the scene editor, and each drawing operation of a
  drawing: `"disabled": true` leaves them out of the scene without deleting
  them. Switching an item off keeps the switches of its operations; the
  preview still plays a disabled item on its own.
- **White balance** per display (`white_balance` in the device config),
  applied before the gamma correction, and a calibration in the web
  interface: the display shows a test card with the values being tried.
- **Variables** for scene texts: `{{var:name}}`, with printf formats
  (`{{var:outside|%.1f °C}}`). Set them with `pixmq/variable/<name>/set`,
  the HTTP API or the web interface, or bind them to any MQTT topic with a
  query into its JSON or YAML (`pixmq/config/variable/<name>`).
- **More fonts**: the X11 pixel fonts from 4x6 to 10x20 (some bold), all
  with German umlauts and ß (the small 3x5 font too), each in fixed or
  variable width (`"variable": true`).
- **The official app's picture library** in the web interface: browse it by
  category, take pictures into your images (also from the image picker),
  or download all of it. Fetched from the maker's server for your own
  Juggler, never shipped with PixMQ. One browser everywhere filters by
  type, category and size, shows the pictures you already have first and
  asks the maker's server only for the rest; the Unused tab of the images
  leaves library pictures out.
- **Several relays** in range of the same display work together: only the
  relay holding a display answers for it and publishes its status, a free
  display goes to the relay with the best signal, the displays of a
  stopped relay move to another one within about half a minute, and the
  Juggler treats the displays of an offline relay as disconnected. A
  restarted relay takes over the connections BlueZ kept for it.
- **Relays page**: the relays with their displays and signal strength, and
  what their scans found. An offline relay can be forgotten (its status
  and scan reports).
- **Reconnect now** for a disconnected display (Displays page, the
  display's page, `POST /api/v1/devices/{id}/reconnect`): the relays try
  it right away instead of after their waiting time
  (`pixmq/device/<id>/reconnect`). A relay connects displays right after a
  scan found them, not on its next round 2 s later.
- **What a display is doing**: the Displays page shows uploads with
  progress and time left, commands, content being prepared, calibration,
  waiting operations, the last upload and the last error.
- **Versions**: the Juggler's next to its name, each relay's on its card;
  relays publish their version when offline too.
- **Release packages per program**: `pixmq-juggler-…` and `pixmq-relay-…`
  for each platform, new for **Windows** (amd64, arm64; the relay with the
  system's Bluetooth, not tried on hardware yet) and the Juggler for
  **macOS**. `make release` replaces `make dist` (packages in `release/`),
  `make cross` checks the builds for all release platforms (`make arm64`
  and `make armv6` are gone).
- HTTP API: previews of screens and of unsaved scenes as GIFs
  (`/screens/{id}/preview`, `/preview`), `/media`, `/info`, names and metadata of
  uploaded images, and which images are in use.
- Scene items can have a `name`, only for organizing them in the editor.
- Animations loop in the browser: GIFs without a loop count get one when
  they are served.
- Live playback: an item's time starts when its upload is finished. Large
  animations took longer to upload than they were shown, so the next
  upload froze the display before they could play.
- Scenes larger than about 2.5 MB could not be stored: the upload ran into
  a fixed 10 minute limit. The limit now grows with the upload time.
- `-broker` / `PIXMQ_BROKER` accept a bare host or `host:port` (port 1883
  by default). An address the MQTT library cannot use is an error at start;
  before, the programs retried it forever without a word.
- `-file-root` / `PIXMQ_FILE_ROOT`: the directory `file://` URLs are read below.
- `-web-dir` / `PIXMQ_WEB_DIR` serves the interface from a directory, for
  working on it without rebuilding.
- Hardware findings (docs/HARDWARE.md): connected displays stop
  advertising, at least 3.85 MB fit into the slots, stored items survive a
  power cycle.

## v0.3.0 — 2026-12-04

- Still images are stored as GIFs with one frame: while a still image was
  in a slot, the displays rejected GIFs over about 16 KB for other slots.
- Failed playback is retried with growing pauses (30 s, doubling, up to
  10 minutes) instead of every 30 s.
- A restarted Juggler that does not know which slots a display uses cleans
  all of them; the Juggler publishes its offline status on a clean stop.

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
