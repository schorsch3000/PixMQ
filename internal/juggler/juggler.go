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
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/schorsch3000/PixMQ/internal/asset"
	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

const (
	qos = 2

	bootstrapTimeout = 30 * time.Second
)

// configSettle is how long to wait for the retained config after
// subscribing, before acting on displays: the bootstrap writes to the
// device config and must not overwrite a config it has not seen yet.
var configSettle = time.Second // shortened by tests

// Broker is the MQTT client as the Juggler needs it.
type Broker interface {
	device.Transport // Publish waits until the broker has the message
	// Send publishes without waiting, keeping the order of messages. It is
	// safe to call from message handlers.
	Send(topic string, retained bool, payload []byte)
}

// Config is the local configuration of the Juggler.
type Config struct {
	Broker   string
	Username string
	Password string
	Prefix   string
	Version  string

	AllowFileURLs bool   // assets may be file:// URLs
	HAPrefix      string // Home Assistant discovery prefix, empty: no discovery

	HTTP      string // listen address of the HTTP API, e.g. ":8080"; empty: no API
	HTTPToken string // if set, the API requires "Authorization: Bearer <token>"
	DataDir   string // uploaded images; empty: no uploads
	WebDir    string // serve the web interface from here; empty: the built-in one
	FileRoot  string // file URLs are read below this directory; empty: "/"
}

// Juggler is the running Juggler.
type Juggler struct {
	cfg    Config
	log    *slog.Logger
	broker Broker
	bus    *device.Bus
	assets *asset.Fetcher
	fetch  scene.Fetch // assets by URL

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
	pictures      map[string]*render.Media // by screen ID: what interactive mode shows
	calibrations  map[string]*time.Timer   // by device ID: shows a calibration picture, ends when the timer fires
	preparing     map[string]time.Time     // by device ID: rendering for it since

	variables        map[string]variableState  // by name: the current values
	variableConfigs  map[string]variableConfig // by name: bindings to topics
	variableErrors   map[string]string         // by name: why the last bound message could not be read
	variablePayloads map[string]string         // by name: the last bound message
	boundTopics      map[string]bool           // topics subscribed for bindings on this connection
	drawQueue        map[string][]canvas.Op    // by screen ID, not applied yet

	snapshots   map[string]slotSnapshot // by device ID, saved slot knowledge
	slotPublish map[string]bool         // by device ID: a publish is pending
	layerLogs   map[string]layerLog     // by screen ID

	states     map[string]screenState                // by screen ID, as published
	configDocs map[string]map[string]json.RawMessage // kind -> ID -> document
	waiters    map[string]chan drawResult            // "screen/op ID" -> HTTP request waiting for the result
	uploads    *asset.Store                          // uploaded images, nil without a data directory
	library    *library                              // the official app's picture library

	connectedAt   time.Time // last connect to the broker, guarded by mu
	discoveryWake chan struct{}
	discovery     map[string]bool // published discovery topics
}

// New creates the Juggler. Call Run to start it.
func New(cfg Config, log *slog.Logger) *Juggler {
	assets := asset.NewFetcher(15 * time.Second)
	assets.AllowFiles = cfg.AllowFileURLs
	assets.FileRoot = cfg.FileRoot
	return &Juggler{
		cfg:           cfg,
		log:           log,
		assets:        assets,
		fetch:         assets.Get,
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
		pictures:      map[string]*render.Media{},
		calibrations:  map[string]*time.Timer{},
		preparing:     map[string]time.Time{},

		variables:        map[string]variableState{},
		variableConfigs:  map[string]variableConfig{},
		variableErrors:   map[string]string{},
		variablePayloads: map[string]string{},
		boundTopics:      map[string]bool{},
		drawQueue:        map[string][]canvas.Op{},
		discoveryWake:    make(chan struct{}, 1),
		snapshots:        map[string]slotSnapshot{},
		slotPublish:      map[string]bool{},
		layerLogs:        map[string]layerLog{},
		states:           map[string]screenState{},
		configDocs:       map[string]map[string]json.RawMessage{},
		waiters:          map[string]chan drawResult{},
		library:          newLibrary(cfg.DataDir),
	}
}

// Run connects to the broker and runs until stop is closed.
func (j *Juggler) Run(stop <-chan struct{}) error {
	if j.cfg.DataDir != "" {
		if err := checkDataDir(j.cfg.DataDir); err != nil {
			return err
		}
		store, err := asset.NewStore(filepath.Join(j.cfg.DataDir, "assets"))
		if err != nil {
			return fmt.Errorf("data directory: %w", err)
		}
		j.uploads, j.assets.Store = store, store
	}
	client := mqtt.NewClient(j.mqttOptions())
	j.attach(pahoBroker{c: client, log: j.log})
	if j.cfg.HTTP != "" {
		srv := &http.Server{Addr: j.cfg.HTTP, Handler: j.httpHandler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			j.log.Info("HTTP API", "address", j.cfg.HTTP)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				j.log.Error("HTTP API", "err", err)
			}
		}()
		defer srv.Close()
	}

	// the client keeps retrying until the broker is there; stop must still
	// work meanwhile
	t := client.Connect()
	select {
	case <-t.Done():
		if t.Error() != nil {
			return fmt.Errorf("connect to broker: %w", t.Error())
		}
	case <-stop:
		client.Disconnect(0)
		return nil
	}
	<-stop
	// wait for it: a clean disconnect does not send the last will
	offline, _ := json.Marshal(status{V: 1})
	if err := j.broker.Publish(j.topic("juggler", "status"), true, offline); err != nil {
		j.log.Warn("publish offline status", "err", err)
	}
	client.Disconnect(1000)
	return nil
}

// attach sets up the device layer on a broker connection. Call
// brokerConnected after every (re)connect.
func (j *Juggler) attach(b Broker) {
	j.broker = b
	j.bus = device.NewBus(b, j.cfg.Prefix, j.log)
	j.bus.OnSlotsChanged(j.slotsChanged)
	j.bus.OnConnection(func(d *device.Device, connected bool) {
		if connected {
			j.restoreSlots(d)
			go j.bootstrap(d)
			j.kickDiscovery()
		} else {
			j.log.Info("display disconnected", "device", d.ID)
		}
	})
	go j.discoveryLoop()
}

// brokerConnected subscribes to everything the Juggler follows and starts
// working. It waits, so it must not run in a message handler.
func (j *Juggler) brokerConnected() {
	j.mu.Lock()
	j.connectedAt = time.Now()
	j.mu.Unlock()
	time.AfterFunc(staleGrace+time.Second, j.kickDiscovery) // then remove stale entities
	// first what a former Juggler left, so it is there before the displays
	for filter, handler := range map[string]func(string, []byte){
		j.topic("juggler", "device", "+"):           j.onSlotSnapshot,
		j.topic("juggler", "screen", "+", "layers"): j.onLayerLog,
	} {
		if err := j.broker.Subscribe(filter, handler); err != nil {
			j.log.Error("subscribe", "topic", filter, "err", err)
		}
	}
	j.subscribeVariables()
	if j.cfg.HAPrefix != "" {
		filter := j.cfg.HAPrefix + "/+/+/+/config"
		if err := j.broker.Subscribe(filter, j.onDiscovery); err != nil {
			j.log.Error("subscribe", "topic", filter, "err", err)
		}
	}
	for filter, handler := range map[string]func(string, []byte){
		j.topic("config", "device", "+"):   j.onDeviceConfig,
		j.topic("config", "scene", "+"):    j.onSceneConfig,
		j.topic("config", "screen", "+"):   j.onScreenConfig,
		j.topic("config", "group", "+"):    j.onGroupConfig,
		j.topic("screen", "+", "draw"):     j.onDraw,
		j.topic("screen", "+", "cmd", "+"): j.onCommand,
	} {
		if err := j.broker.Subscribe(filter, handler); err != nil {
			j.log.Error("subscribe", "topic", filter, "err", err)
		}
	}
	time.Sleep(configSettle)
	if err := j.bus.Start(); err != nil {
		j.log.Error("start device layer", "err", err)
	}
	j.publish(j.topic("juggler", "status"), true, status{V: 1, Online: true, Version: j.cfg.Version})
	j.kickDiscovery()
}

// pahoBroker adapts a paho client.
type pahoBroker struct {
	c   mqtt.Client
	log *slog.Logger
}

func (p pahoBroker) Publish(topic string, retained bool, payload []byte) error {
	return device.Paho(p.c, qos).Publish(topic, retained, payload)
}

func (p pahoBroker) Subscribe(filter string, handler func(string, []byte)) error {
	return device.Paho(p.c, qos).Subscribe(filter, handler)
}

func (p pahoBroker) Send(topic string, retained bool, payload []byte) {
	t := p.c.Publish(topic, qos, retained, payload)
	go func() {
		if t.Wait() && t.Error() != nil {
			p.log.Warn("publish failed", "topic", topic, "err", t.Error())
		}
	}()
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
	opts.SetOnConnectHandler(func(mqtt.Client) {
		j.log.Info("connected to broker", "broker", j.cfg.Broker)
		j.brokerConnected()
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
	j.broker.Send(topic, retained, body)
}

func (j *Juggler) onDeviceConfig(topic string, payload []byte) {
	id := strings.TrimPrefix(topic, j.topic("config", "device")+"/")
	j.rememberConfig("device", id, payload)
	var cfg map[string]any
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &cfg); err != nil {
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
