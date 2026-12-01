package juggler

import (
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"pixmq/internal/device"
	"pixmq/internal/idm"
	"pixmq/internal/render"
	"pixmq/internal/scene"
)

const (
	applyTimeout = 10 * time.Minute
	retryAfter   = 30 * time.Second

	// settle collects config changes published right after each other
	// (device, scene, screen) into one upload.
	settle = 500 * time.Millisecond
)

// screenConfig is pixmq/config/screen/<id>. So far a screen is a single
// display: the screen ID is the device ID.
type screenConfig struct {
	V     int    `json:"v"`
	Mode  string `json:"mode"` // scene, interactive
	Scene string `json:"scene"`
}

// screenState is pixmq/screen/<id>/state.
type screenState struct {
	V        int       `json:"v"`
	Mode     string    `json:"mode"`
	Scene    string    `json:"scene,omitempty"`
	Playback string    `json:"playback,omitempty"` // stored
	Items    int       `json:"items,omitempty"`
	Error    string    `json:"error,omitempty"`
	Since    time.Time `json:"since"`
}

func (j *Juggler) onSceneConfig(_ mqtt.Client, msg mqtt.Message) {
	id := strings.TrimPrefix(msg.Topic(), j.topic("config", "scene")+"/")
	var sc *scene.Scene
	if len(msg.Payload()) > 0 {
		var err error
		if sc, err = scene.Parse(msg.Payload()); err != nil {
			j.log.Warn("invalid scene", "scene", id, "err", err)
		}
	}
	j.mu.Lock()
	if sc == nil {
		delete(j.scenes, id)
	} else {
		j.scenes[id] = sc
	}
	j.mu.Unlock()
	j.kickAll()
}

func (j *Juggler) onScreenConfig(_ mqtt.Client, msg mqtt.Message) {
	id := strings.TrimPrefix(msg.Topic(), j.topic("config", "screen")+"/")
	var cfg screenConfig
	if len(msg.Payload()) > 0 {
		if err := json.Unmarshal(msg.Payload(), &cfg); err != nil {
			j.log.Warn("invalid screen config", "screen", id, "err", err)
			return
		}
	}
	j.mu.Lock()
	if len(msg.Payload()) == 0 {
		delete(j.screens, id)
	} else {
		j.screens[id] = cfg
	}
	j.mu.Unlock()
	j.kick(id)
}

// player brings one display to the state its screen config asks for. Its
// fields are owned by its goroutine.
type player struct {
	d    *device.Device
	wake chan struct{}

	since time.Time // connection the slot knowledge below refers to
	used  int       // slots 0 to used-1 hold the scene, the others are empty
	state screenState
}

// kick makes the player of a display check its state. It never blocks.
func (j *Juggler) kick(deviceID string) {
	j.mu.Lock()
	p := j.players[deviceID]
	if p == nil {
		p = &player{d: j.bus.Device(deviceID), wake: make(chan struct{}, 1)}
		j.players[deviceID] = p
		go j.play(p)
	}
	j.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default: // a check is pending anyway
	}
}

func (j *Juggler) kickAll() {
	for _, d := range j.bus.Devices() {
		j.kick(d.ID)
	}
}

func (j *Juggler) play(p *player) {
	for range p.wake {
		time.Sleep(settle)
		select {
		case <-p.wake: // kicked again meanwhile: covered by this run
		default:
		}
		if err := j.apply(p); err != nil {
			j.log.Warn("playback failed", "device", p.d.ID, "err", err, "retry_in", retryAfter)
			time.AfterFunc(retryAfter, func() { j.kick(p.d.ID) })
		}
	}
}

// apply uploads what the screen's scene needs and is not on the display yet.
func (j *Juggler) apply(p *player) error {
	d := p.d
	if !d.Connected() {
		return nil
	}
	j.mu.Lock()
	cfg, configured := j.screens[d.ID]
	sc := j.scenes[cfg.Scene]
	target := scene.Target{Size: j.panelSizes[d.ID], Gamma: render.DefaultGamma}
	if dc := j.deviceConfigs[d.ID]; dc != nil {
		if size, ok := dc["size"].(float64); ok && size > 0 {
			target.Size = int(size)
		}
		if rotation, ok := dc["rotation"].(float64); ok {
			target.Rotation = int(rotation)
		}
		if gamma, ok := dc["gamma"].(float64); ok {
			target.Gamma = gamma
		}
	}
	j.mu.Unlock()

	if !configured || cfg.Mode != "scene" {
		return nil // interactive mode is not implemented yet
	}
	if target.Size == 0 {
		return nil // the bootstrap kicks again once the size is known
	}
	state := screenState{V: 1, Mode: cfg.Mode, Scene: cfg.Scene, Playback: "stored"}
	if sc == nil {
		state.Error = "unknown scene"
		j.publishState(p, state)
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), applyTimeout)
	defer cancel()
	stored, err := scene.CompileStored(ctx, sc, target, j.assets.Get)
	if err != nil {
		state.Error = err.Error()
		j.publishState(p, state)
		if errors.Is(err, scene.ErrNotStorable) {
			return nil // retrying does not help
		}
		return err
	}
	state.Items = len(stored.Items)

	since := d.Status().Since
	if !since.Equal(p.since) {
		p.since, p.used = since, idm.Slots // unknown slots, clean them all
	}

	start := time.Now()
	uploaded := 0
	for i, item := range stored.Items {
		if s, ok := d.Slot(byte(i)); ok && s.Type == item.Type && s.CRC == crc32.ChecksumIEEE(item.Data) && s.Seconds == item.Seconds {
			continue
		}
		if err := d.Upload(ctx, item.Type, item.Data, byte(i), item.Seconds); err != nil {
			state.Error = err.Error()
			j.publishState(p, state)
			return err
		}
		uploaded++
	}
	if _, showing := d.Slot(idm.IndexShowNow); showing && uploaded == 0 {
		// something else is shown now: re-storing an item restarts the cycle
		item := stored.Items[0]
		if err := d.Upload(ctx, item.Type, item.Data, 0, item.Seconds); err != nil {
			return err
		}
	}

	// Delete what is left of a longer scene. Never all slots: the scene has
	// at least one item.
	var stale []byte
	for i := len(stored.Items); i < p.used; i++ {
		stale = append(stale, byte(i))
	}
	if len(stale) > 0 {
		if err := d.DeleteSlots(ctx, stale...); err != nil {
			return err
		}
	}
	p.used = len(stored.Items)

	if uploaded > 0 || len(stale) > 0 {
		j.log.Info("scene stored", "device", d.ID, "scene", cfg.Scene, "items", len(stored.Items),
			"uploaded", uploaded, "deleted", len(stale), "took", time.Since(start).Round(time.Millisecond))
	}
	j.publishState(p, state)
	return nil
}

// publishState publishes the screen state when it changed.
func (j *Juggler) publishState(p *player, s screenState) {
	s.Since = p.state.Since
	if s != p.state || s.Since.IsZero() {
		s.Since = time.Now().UTC()
		p.state = s
		j.publish(j.topic("screen", p.d.ID, "state"), true, s)
	}
}
