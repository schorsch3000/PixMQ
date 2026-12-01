// Package juggler is PixMQ Frame Juggler: it renders content and plays it
// on iDotMatrix displays through PixMQ relays. See DESIGN.md.
//
// So far it bootstraps displays: when a display connects, it sets the
// display's clock, reads the device info and records the panel size in
// <prefix>/config/device/<id>.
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

	"pixmq/internal/device"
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
}

// Juggler is the running Juggler.
type Juggler struct {
	cfg    Config
	log    *slog.Logger
	client mqtt.Client
	bus    *device.Bus

	mu            sync.Mutex
	deviceConfigs map[string]map[string]any // by device ID, as received
}

// New creates the Juggler. Call Run to start it.
func New(cfg Config, log *slog.Logger) *Juggler {
	return &Juggler{cfg: cfg, log: log, deviceConfigs: map[string]map[string]any{}}
}

// Run connects to the broker and runs until stop is closed.
func (j *Juggler) Run(stop <-chan struct{}) error {
	j.client = mqtt.NewClient(j.mqttOptions())
	j.bus = device.NewBus(device.Paho(j.client, qos), j.cfg.Prefix, j.log)
	j.bus.OnConnection(func(d *device.Device, connected bool) {
		if connected {
			go j.bootstrap(d)
		} else {
			j.log.Info("display disconnected", "device", d.ID)
		}
	})

	if t := j.client.Connect(); t.Wait() && t.Error() != nil {
		return fmt.Errorf("connect to broker: %w", t.Error())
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
		t := c.Subscribe(j.topic("config", "device", "+"), qos, j.onDeviceConfig)
		if t.Wait() && t.Error() != nil {
			j.log.Error("subscribe to device config", "err", t.Error())
		}
		time.Sleep(configSettle)
		if err := j.bus.Start(); err != nil {
			j.log.Error("start device layer", "err", err)
		}
		j.publish(j.topic("juggler", "status"), true, status{V: 1, Online: true, Version: j.cfg.Version})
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
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(msg.Payload()) == 0 {
		delete(j.deviceConfigs, id)
		return
	}
	var cfg map[string]any
	if err := json.Unmarshal(msg.Payload(), &cfg); err != nil {
		j.log.Warn("invalid device config", "device", id, "err", err)
		return
	}
	j.deviceConfigs[id] = cfg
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
		return
	}

	// record the panel size, keeping everything else in the config
	j.mu.Lock()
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
}
