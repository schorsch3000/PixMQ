# PixMQ Relay

The relay connects iDotMatrix LED displays near this machine over Bluetooth
and passes their messages through MQTT. The PixMQ Juggler, running anywhere
on the network, decides what they show.

## Setup

1. Install the **Mosquitto broker** app (or have another MQTT broker).
2. Start this app. With an empty broker option it uses the Mosquitto
   broker app with credentials from Home Assistant.
3. Run the Juggler against the same broker (Docker image
   `ghcr.io/schorsch3000/pixmq-juggler` or a release package). Displays show
   up within a minute after the relay starts.

Displays need no pairing. Home Assistant's own Bluetooth integration may
keep running: both use the same adapter through BlueZ.

## Options

| Option | |
|---|---|
| `broker` | host, host:port or URL (`tcp://`, `ssl://`, `ws://`, `wss://`); empty: the Mosquitto broker app |
| `username`, `password` | for your own broker |
| `relay_id` | unique per relay, e.g. the room |
| `adapter` | Bluetooth adapter, `hci0` by default |
| `prefix` | topic prefix, the same as the Juggler's (`pixmq`) |
| `debug` | debug logging |

Several relays may cover the same displays (each with its own relay ID): a
display goes to the relay with the best signal.

More: https://github.com/schorsch3000/PixMQ
