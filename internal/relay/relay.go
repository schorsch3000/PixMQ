// Package relay bridges iDotMatrix displays between Bluetooth LE and MQTT.
//
// The relay does not know the iDotMatrix protocol. It discovers displays,
// keeps them connected, writes the messages it receives on
// <prefix>/device/<id>/tx to the display and publishes the display's
// notifications on <prefix>/device/<id>/rx. See DESIGN.md for the contract.
package relay

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"tinygo.org/x/bluetooth"
)

const (
	qos = 2

	txQueueSize = 256
)

// Config is the local configuration of a relay.
type Config struct {
	Broker   string // e.g. tcp://10.0.10.2:1883
	Username string
	Password string
	ID       string // relay ID, unique per relay
	Prefix   string // topic prefix, e.g. "pixmq"
	Adapter  string // BLE adapter, e.g. "hci0"
	Version  string

	ScanInterval time.Duration // how often to look for new displays while all are connected
	ScanDuration time.Duration
}

// Relay is one running relay.
type Relay struct {
	cfg     Config
	log     *slog.Logger
	client  mqtt.Client
	adapter *bluetooth.Adapter

	// adapterOp is held exclusively by scans and connects, and shared by
	// writes, so that a scan or connect never runs during a write.
	adapterOp sync.RWMutex

	mu       sync.Mutex
	devices  map[string]*device // by device ID
	lastScan time.Time
	peers    peers
	started  time.Time

	wake chan struct{} // runs the main loop now instead of on its next tick
}

// New creates a relay. Call Run to start it.
func New(cfg Config, log *slog.Logger) *Relay {
	adapter, err := selectAdapter(cfg.Adapter)
	if err != nil {
		log.Warn("using the default Bluetooth adapter", "err", err)
	}
	return &Relay{
		cfg:     cfg,
		log:     log,
		adapter: adapter,
		devices: map[string]*device{},
		peers:   newPeers(),
		wake:    make(chan struct{}, 1),
	}
}

// Run connects to the broker and the adapter and runs until stop is closed.
func (r *Relay) Run(stop <-chan struct{}) error {
	r.started = time.Now()
	if err := r.adapter.Enable(); err != nil {
		return fmt.Errorf("enable bluetooth adapter: %w", err)
	}

	r.client = mqtt.NewClient(r.mqttOptions())
	// the client keeps retrying until the broker is there; stop must still
	// work meanwhile
	t := r.client.Connect()
	select {
	case <-t.Done():
		if t.Error() != nil {
			return fmt.Errorf("connect to broker: %w", t.Error())
		}
	case <-stop:
		r.client.Disconnect(0)
		return nil
	}
	defer r.client.Disconnect(1000)

	r.manage(stop)

	r.mu.Lock()
	for _, d := range r.devices {
		if d.conn != nil {
			r.dropLocked(d, "relay stopping")
		}
	}
	r.mu.Unlock()
	time.Sleep(500 * time.Millisecond) // let the disconnects and status messages go out
	r.publish(r.topic("relay", r.cfg.ID, "status"), true, r.statusOffline())
	time.Sleep(500 * time.Millisecond)
	return nil
}

func (r *Relay) mqttOptions() *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions().
		AddBroker(r.cfg.Broker).
		SetClientID("pixmq-relay-" + r.cfg.ID).
		SetUsername(r.cfg.Username).
		SetPassword(r.cfg.Password).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetMaxReconnectInterval(30 * time.Second).
		SetOrderMatters(true)

	will, _ := json.Marshal(r.statusOffline())
	opts.SetWill(r.topic("relay", r.cfg.ID, "status"), string(will), qos, true)

	opts.SetOnConnectHandler(func(c mqtt.Client) {
		r.log.Info("connected to broker", "broker", r.cfg.Broker)
		r.publish(r.topic("relay", r.cfg.ID, "status"), true, r.statusOnline())
		c.Subscribe(r.topic("device", "+", "tx"), qos, r.onTx)
		c.Subscribe(r.topic("device", "+", "reconnect"), qos, r.onReconnect)
		c.Subscribe(r.topic("config", "device", "+"), qos, r.onDeviceConfig)
		r.subscribePeers(c)

		// the broker may have lost retained state, publish it again; the
		// status only where it is still this relay's
		r.mu.Lock()
		for _, d := range r.devices {
			r.publishInfoLocked(d)
			if d.conn != nil || r.peers.status[d.id].Relay == r.cfg.ID {
				r.publishStatusLocked(d)
			}
		}
		r.mu.Unlock()
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		r.log.Warn("lost broker connection", "err", err)
	})
	return opts
}

func (r *Relay) topic(parts ...string) string {
	return r.cfg.Prefix + "/" + strings.Join(parts, "/")
}

// publish sends a JSON document or raw bytes. It never waits, so it is safe
// to call from MQTT handlers.
func (r *Relay) publish(topic string, retained bool, payload any) {
	var body any = payload
	if _, raw := payload.([]byte); !raw {
		b, err := json.Marshal(payload)
		if err != nil {
			r.log.Error("marshal payload", "topic", topic, "err", err)
			return
		}
		body = b
	}
	t := r.client.Publish(topic, qos, retained, body)
	go func() {
		if t.Wait() && t.Error() != nil {
			r.log.Warn("publish failed", "topic", topic, "err", t.Error())
		}
	}()
}

type relayStatus struct {
	V       int    `json:"v"`
	Online  bool   `json:"online"`
	Version string `json:"version,omitempty"`
	Adapter string `json:"adapter,omitempty"`
}

// statusOffline still names the version and adapter, so that offline
// relays can be told apart.
func (r *Relay) statusOffline() relayStatus {
	s := r.statusOnline()
	s.Online = false
	return s
}

func (r *Relay) statusOnline() relayStatus {
	s := relayStatus{V: 1, Online: true, Version: r.cfg.Version}
	if addr, err := r.adapter.Address(); err == nil {
		s.Adapter = addr.String()
	}
	return s
}

// deviceID derives the device ID from the MAC address: "idm-" and the last
// three bytes, the same suffix the display advertises.
func deviceID(mac string) string {
	hex := strings.ToLower(strings.ReplaceAll(mac, ":", ""))
	if len(hex) > 6 {
		hex = hex[len(hex)-6:]
	}
	return "idm-" + hex
}

// onTx queues a message for a display. It must not block.
func (r *Relay) onTx(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 1)
	payload := append([]byte(nil), msg.Payload()...)

	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[id]
	switch {
	case (d == nil || d.conn == nil) && r.peers.holder(id) != "" && r.peers.holder(id) != r.cfg.ID:
		// another relay holds it and answers
	case d == nil || d.conn == nil:
		r.publishResult(id, result{V: 1, Bytes: len(payload), Error: "not connected"})
	case len(payload) == 0:
		r.publishResult(id, result{V: 1, Error: "empty message"})
	default:
		select {
		case d.conn.tx <- payload:
			d.lastActivity = time.Now()
		default:
			r.publishResult(id, result{V: 1, Bytes: len(payload), Error: "queue full"})
		}
	}
}

// onReconnect tries a disconnected display again right away: it forgets
// the failed attempts and scans for it now. It must not block.
func (r *Relay) onReconnect(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 1)

	r.mu.Lock()
	d := r.devices[id]
	if d == nil || !d.enabled || d.conn != nil {
		r.mu.Unlock()
		return
	}
	if h := r.peers.holder(id); h != "" && h != r.cfg.ID {
		r.mu.Unlock()
		return
	}
	d.failures, d.nextAttempt = 0, time.Time{}
	r.lastScan = time.Time{} // the next round scans first
	r.mu.Unlock()
	r.log.Info("reconnect requested", "device", id)
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

type deviceConfig struct {
	Enabled *bool `json:"enabled"`
}

func (r *Relay) onDeviceConfig(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 2)
	enabled := true
	if len(msg.Payload()) > 0 {
		var cfg deviceConfig
		if err := json.Unmarshal(msg.Payload(), &cfg); err != nil {
			r.log.Warn("invalid device config", "device", id, "err", err)
			return
		}
		if cfg.Enabled != nil {
			enabled = *cfg.Enabled
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[id]
	if d == nil {
		// not seen yet: remember the setting for when it shows up
		d = &device{id: id}
		r.devices[id] = d
	}
	if d.enabled == enabled && d.configured {
		return
	}
	d.enabled, d.configured = enabled, true
	r.log.Info("device config", "device", id, "enabled", enabled)
	if !enabled && d.conn != nil {
		r.dropLocked(d, "disabled")
	}
}

// topicPart returns the n-th part of a topic after the prefix.
func topicPart(topic, prefix string, n int) string {
	parts := strings.Split(strings.TrimPrefix(topic, prefix+"/"), "/")
	if n < len(parts) {
		return parts[n]
	}
	return ""
}

type result struct {
	V     int    `json:"v"`
	OK    bool   `json:"ok"`
	Bytes int    `json:"bytes"`
	MS    int64  `json:"ms,omitempty"`
	Error string `json:"error,omitempty"`
}

func (r *Relay) publishResult(id string, res result) {
	r.publish(r.topic("device", id, "result"), false, res)
}
