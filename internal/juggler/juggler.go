// Package juggler is PixMQ Frame Juggler: it renders content and plays it
// on iDotMatrix displays through PixMQ relays. See DESIGN.md.
//
// Implemented so far: the display bootstrap (set the clock, read the device
// info, record the panel size in <prefix>/config/device/<id>) and the stored
// playback of scenes on single displays and groups (playback.go).
package juggler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/schorsch3000/PixMQ/internal/asset"
	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

const (
	qos = 2

	// configSettle is how long to wait for the retained config after
	// subscribing, before acting on displays: the bootstrap writes to the
	// device config and must not overwrite a config it has not seen yet.
	configSettle = time.Second

	bootstrapTimeout = 30 * time.Second
)

// Config is the local configuration of the Juggler.
type Config struct {
	Broker   string
	Username string
	Password string
	Prefix   string
	Version  string

	AllowFileURLs bool   // assets may be file:// URLs
	HAPrefix      string // Home Assistant discovery prefix, empty: no discovery
}

// Juggler is the running Juggler.
type Juggler struct {
	cfg    Config
	log    *slog.Logger
	client mqtt.Client
	bus    *device.Bus
	assets *asset.Fetcher

	mu            sync.Mutex
	deviceConfigs map[string]map[string]any // by device ID, as received
	panelSizes    map[string]int            // by device ID, from the device info
	scenes        map[string]*scene.Scene
	screens       map[string]screenConfig
	screenDocs    map[string]map[string]any // the screen configs as received
	controls      map[string]*controlState  // by device ID
	groups        map[string]groupConfig
	players       map[string]*player    // by screen ID
	slots         map[string]*slotState // by device ID
	canvases      map[string]*canvas.Canvas
	drawQueue     map[string][]canvas.Op // by screen ID, not applied yet

	discoveryWake chan struct{}
	discovery     map[string]bool // published discovery topics
}

// New creates the Juggler. Call Run to start it.
func New(cfg Config, log *slog.Logger) *Juggler {
	assets := asset.NewFetcher(15 * time.Second)
	assets.AllowFiles = cfg.AllowFileURLs
	return &Juggler{
		cfg:           cfg,
		log:           log,
		assets:        assets,
		deviceConfigs: map[string]map[string]any{},
		panelSizes:    map[string]int{},
		scenes:        map[string]*scene.Scene{},
		screens:       map[string]screenConfig{},
		screenDocs:    map[string]map[string]any{},
		controls:      map[string]*controlState{},
		groups:        map[string]groupConfig{},
		players:       map[string]*player{},
		slots:         map[string]*slotState{},
		canvases:      map[string]*canvas.Canvas{},
		drawQueue:     map[string][]canvas.Op{},
		discoveryWake: make(chan struct{}, 1),
	}
}

// Run connects to the broker and runs until stop is closed.
func (j *Juggler) Run(stop <-chan struct{}) error {
	j.client = mqtt.NewClient(j.mqttOptions())
	j.bus = device.NewBus(device.Paho(j.client, qos), j.cfg.Prefix, j.log)
	j.bus.OnConnection(func(d *device.Device, connected bool) {
		if connected {
			go j.bootstrap(d)
			j.kickDiscovery()
		} else {
			j.log.Info("display disconnected", "device", d.ID)
		}
	})

	go j.discoveryLoop()
	// the client keeps retrying until the broker is there; stop must still
	// work meanwhile
	t := j.client.Connect()
	select {
	case <-t.Done():
		if t.Error() != nil {
			return fmt.Errorf("connect to broker: %w", t.Error())
		}
	case <-stop:
		j.client.Disconnect(0)
		return nil
	}
	<-stop
	j.publish(j.topic("juggler", "status"), true, status{V: 1})
	j.client.Disconnect(1000)
	return nil
}

func (j *Juggler) mqttOptions() *mqtt.ClientOptions {
	opts := mqtt.NewClientOptions().
		AddBroker(j.cfg.Broker).
		SetClientID("pixmq-juggler").
		SetUsername(j.cfg.Username).
		SetPassword(j.cfg.Password).
		SetCleanSession(true).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetMaxReconnectInterval(30 * time.Second).
		SetOrderMatters(true)

	will, _ := json.Marshal(status{V: 1})
	opts.SetWill(j.topic("juggler", "status"), string(will), qos, true)

	// paho runs this in its own goroutine, so it may wait for tokens
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		j.log.Info("connected to broker", "broker", j.cfg.Broker)
		for filter, handler := range map[string]mqtt.MessageHandler{
			j.topic("config", "device", "+"):   j.onDeviceConfig,
			j.topic("config", "scene", "+"):    j.onSceneConfig,
			j.topic("config", "screen", "+"):   j.onScreenConfig,
			j.topic("config", "group", "+"):    j.onGroupConfig,
			j.topic("screen", "+", "draw"):     j.onDraw,
			j.topic("screen", "+", "cmd", "+"): j.onCommand,
		} {
			if t := c.Subscribe(filter, qos, handler); t.Wait() && t.Error() != nil {
				j.log.Error("subscribe", "topic", filter, "err", t.Error())
			}
		}
		time.Sleep(configSettle)
		if err := j.bus.Start(); err != nil {
			j.log.Error("start device layer", "err", err)
		}
		j.publish(j.topic("juggler", "status"), true, status{V: 1, Online: true, Version: j.cfg.Version})
		j.kickDiscovery()
	})
	opts.SetConnectionLostHandler(func(_ mqtt.Client, err error) {
		j.log.Warn("lost broker connection", "err", err)
	})
	return opts
}

type status struct {
	V       int    `json:"v"`
	Online  bool   `json:"online"`
	Version string `json:"version,omitempty"`
}

func (j *Juggler) topic(parts ...string) string {
	return j.cfg.Prefix + "/" + strings.Join(parts, "/")
}

// publish sends a JSON document. It never waits, so it is safe to call from
// MQTT handlers.
func (j *Juggler) publish(topic string, retained bool, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		j.log.Error("marshal payload", "topic", topic, "err", err)
		return
	}
	t := j.client.Publish(topic, qos, retained, body)
	go func() {
		if t.Wait() && t.Error() != nil {
			j.log.Warn("publish failed", "topic", topic, "err", t.Error())
		}
	}()
}

func (j *Juggler) onDeviceConfig(_ mqtt.Client, msg mqtt.Message) {
	id := strings.TrimPrefix(msg.Topic(), j.topic("config", "device")+"/")
	var cfg map[string]any
	if len(msg.Payload()) > 0 {
		if err := json.Unmarshal(msg.Payload(), &cfg); err != nil {
			j.log.Warn("invalid device config", "device", id, "err", err)
			return
		}
	}
	j.mu.Lock()
	if cfg == nil {
		delete(j.deviceConfigs, id)
	} else {
		j.deviceConfigs[id] = cfg
	}
	j.mu.Unlock()
	j.kickDevice(id)
	j.kickDiscovery()
}

// bootstrap prepares a display that just connected.
func (j *Juggler) bootstrap(d *device.Device) {
	ctx, cancel := context.WithTimeout(context.Background(), bootstrapTimeout)
	defer cancel()

	info, err := d.SetTime(ctx, time.Now())
	if err != nil {
		j.log.Warn("display bootstrap failed", "device", d.ID, "err", err)
		return
	}
	j.log.Info("display connected", "device", d.ID, "relay", d.Status().Relay,
		"firmware", info.Firmware, "size", info.Size, "protected", info.Protected, "reply", fmt.Sprintf("%x", info.Raw))
	if info.Size == 0 {
		j.kickDevice(d.ID)
		return
	}

	// record the panel size, keeping everything else in the config
	j.mu.Lock()
	j.panelSizes[d.ID] = info.Size
	cfg := map[string]any{"v": 1}
	for k, v := range j.deviceConfigs[d.ID] {
		cfg[k] = v
	}
	_, known := cfg["size"]
	if !known {
		cfg["size"] = info.Size
		j.deviceConfigs[d.ID] = cfg
	}
	j.mu.Unlock()
	if !known {
		j.publish(j.topic("config", "device", d.ID), true, cfg)
	}
	j.kickDevice(d.ID)
}
