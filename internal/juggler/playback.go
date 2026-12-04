package juggler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

const applyTimeout = 10 * time.Minute

// Timings, shortened by tests.
var (
	retryAfter    = 30 * time.Second
	maxRetryAfter = 10 * time.Minute

	// settle collects config changes published right after each other
	// (device, scene, screen) into one upload.
	settle = 500 * time.Millisecond
)

// screenConfig is pixmq/config/screen/<id>. A screen is a single display
// (the screen ID is the device ID) or a group (the group ID).
type screenConfig struct {
	V          int    `json:"v"`
	Mode       string `json:"mode"` // scene, interactive
	Scene      string `json:"scene"`
	Power      *bool  `json:"power,omitempty"`      // screen on or off, unchanged if missing
	Brightness int    `json:"brightness,omitempty"` // percent, 5 to 100, unchanged if 0
}

// groupConfig is pixmq/config/group/<id>.
type groupConfig struct {
	V       int           `json:"v"`
	Name    string        `json:"name"`
	Type    string        `json:"type"` // mirror, tiled
	Members []groupMember `json:"members"`
}

// groupMember is a device ID (mirror) or {"device","x","y"} (tiled: the
// position of the display's top left pixel on the group's canvas).
type groupMember struct {
	Device string `json:"device"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

func (m *groupMember) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &m.Device)
	}
	type plain groupMember
	return json.Unmarshal(data, (*plain)(m))
}

// screenState is pixmq/screen/<id>/state.
type screenState struct {
	V          int       `json:"v"`
	Mode       string    `json:"mode"`
	Scene      string    `json:"scene,omitempty"`
	Playback   string    `json:"playback,omitempty"` // stored
	Items      int       `json:"items,omitempty"`
	Members    string    `json:"members,omitempty"` // connected displays of a group
	Layers     []string  `json:"layers,omitempty"`  // interactive mode, bottom first
	Power      bool      `json:"power"`
	Brightness int       `json:"brightness,omitempty"`
	Error      string    `json:"error,omitempty"`
	Warning    string    `json:"warning,omitempty"` // e.g. uploads that freeze the display long
	Since      time.Time `json:"since"`
}

// slotState is what the Juggler knows about a display's slots beyond the
// device layer's cache. Guarded by Juggler.mu.
type slotState struct {
	since time.Time // connection the knowledge refers to
	used  int       // slots 0 to used-1 hold the scene, the others are empty
}

func (j *Juggler) onSceneConfig(topic string, payload []byte) {
	id := strings.TrimPrefix(topic, j.topic("config", "scene")+"/")
	j.rememberConfig("scene", id, payload)
	var sc *scene.Scene
	if len(payload) > 0 {
		var err error
		if sc, err = scene.Parse(payload); err != nil {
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
	j.kickDiscovery()
}

func (j *Juggler) onScreenConfig(topic string, payload []byte) {
	id := strings.TrimPrefix(topic, j.topic("config", "screen")+"/")
	j.rememberConfig("screen", id, payload)
	var cfg screenConfig
	var doc map[string]any
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &cfg); err != nil {
			j.log.Warn("invalid screen config", "screen", id, "err", err)
			return
		}
		json.Unmarshal(payload, &doc)
	}
	j.mu.Lock()
	if len(payload) == 0 {
		if _, known := j.screens[id]; known {
			j.broker.Send(j.topic("screen", id, "state"), true, nil) // no state without config
			delete(j.states, id)
		}
		delete(j.screens, id)
		delete(j.screenDocs, id)
	} else {
		j.screens[id] = cfg
		j.screenDocs[id] = doc
	}
	j.mu.Unlock()
	j.kickAll() // a group screen takes its members from other screens
	j.kickDiscovery()
}

func (j *Juggler) onGroupConfig(topic string, payload []byte) {
	id := strings.TrimPrefix(topic, j.topic("config", "group")+"/")
	j.rememberConfig("group", id, payload)
	var cfg groupConfig
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &cfg); err != nil {
			j.log.Warn("invalid group config", "group", id, "err", err)
			return
		}
		if cfg.Type != "mirror" && cfg.Type != "tiled" {
			j.log.Warn("invalid group config", "group", id, "err", fmt.Sprintf("unknown type %q", cfg.Type))
			return
		}
	}
	j.mu.Lock()
	if len(payload) == 0 {
		delete(j.groups, id)
	} else {
		j.groups[id] = cfg
	}
	j.mu.Unlock()
	j.kickAll()
	j.kickDiscovery()
}

// ownerLocked returns the screen that controls a display: a configured
// group screen that has it as a member (the first by ID), else the
// display's own screen.
func (j *Juggler) ownerLocked(deviceID string) string {
	var owners []string
	for id, g := range j.groups {
		if _, ok := j.screens[id]; !ok {
			continue
		}
		for _, m := range g.Members {
			if m.Device == deviceID {
				owners = append(owners, id)
			}
		}
	}
	if len(owners) == 0 {
		return deviceID
	}
	slices.Sort(owners)
	return owners[0]
}

// player brings one screen to the state its config asks for. Its fields are
// owned by its goroutine.
type player struct {
	screen string
	wake   chan struct{}

	members string // connected members at the last synchronised start
	state   screenState
	live    *liveRun // running live playback, nil if none

	failures int // failed applies in a row
}

// kick makes the player of a screen check its state. It never blocks.
func (j *Juggler) kick(screen string) {
	j.mu.Lock()
	p := j.players[screen]
	if p == nil {
		p = &player{screen: screen, wake: make(chan struct{}, 1)}
		j.players[screen] = p
		go j.play(p)
	}
	j.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default: // a check is pending anyway
	}
}

// kickDevice kicks the screen that controls a display.
func (j *Juggler) kickDevice(deviceID string) {
	j.mu.Lock()
	screen := j.ownerLocked(deviceID)
	j.mu.Unlock()
	j.kick(screen)
}

// kickAll kicks every configured screen and every display.
func (j *Juggler) kickAll() {
	j.mu.Lock()
	screens := map[string]bool{}
	for id := range j.screens {
		screens[id] = true
	}
	j.mu.Unlock()
	for _, d := range j.bus.Devices() {
		screens[d.ID] = true
	}
	for id := range screens {
		j.kick(id)
	}
}

func (j *Juggler) play(p *player) {
	for range p.wake {
		if j.mode(p.screen) == "interactive" {
			time.Sleep(drawSettle)
		} else {
			time.Sleep(settle)
		}
		select {
		case <-p.wake: // kicked again meanwhile: covered by this run
		default:
		}
		if err := j.apply(p); err != nil {
			// every attempt may freeze the display: wait longer each time
			wait := min(retryAfter<<min(p.failures, 5), maxRetryAfter)
			p.failures++
			j.log.Warn("playback failed", "screen", p.screen, "err", err, "retry_in", wait)
			time.AfterFunc(wait, func() { j.kick(p.screen) })
		} else {
			p.failures = 0
		}
	}
}

// member is one display of a screen with what it needs to render.
type member struct {
	d      *device.Device
	target scene.Target
	items  []scene.StoredItem

	uploaded int
	restart  bool // the display needs its cycle restarted
}

// apply uploads what the screen's scene needs and is not on its displays
// yet, and starts the displays of a group together.
func (j *Juggler) apply(p *player) error {
	j.mu.Lock()
	cfg, configured := j.screens[p.screen]
	sc := j.scenes[cfg.Scene]
	group, isGroup := j.groups[p.screen]
	var members []*member
	if isGroup {
		members = j.groupMembersLocked(p.screen, group)
	} else if j.ownerLocked(p.screen) == p.screen {
		size := j.sizeLocked(p.screen)
		members = []*member{{d: j.bus.Device(p.screen), target: j.targetLocked(p.screen, size, size)}}
	}
	j.mu.Unlock()

	keepLive := false
	defer func() {
		if !keepLive {
			j.stopLive(p)
		}
	}()
	if !configured {
		p.state = screenState{} // the next config publishes its state again
		return nil
	}
	var ready []*member
	var names []string
	for _, m := range members {
		// the bootstrap kicks again once the display is there and its size known
		if m.d.Connected() && m.target.Width > 0 && m.target.Height > 0 && !j.calibrating(m.d.ID) {
			ready = append(ready, m)
			names = append(names, m.d.ID)
		}
	}
	state := screenState{V: 1, Mode: cfg.Mode, Power: cfg.Power == nil || *cfg.Power, Brightness: cfg.Brightness}
	if isGroup {
		state.Members = strings.Join(names, ",")
	}
	if err := j.applyControls(ready, cfg); err != nil {
		state.Error = err.Error()
		j.publishState(p, state)
		return err
	}
	switch cfg.Mode {
	case "interactive":
		return j.applyInteractive(p, group.Type, ready, state)
	case "":
		j.publishState(p, state) // power and brightness only
		return nil
	case "scene":
	default:
		state.Error = fmt.Sprintf("unknown mode %q", cfg.Mode)
		j.publishState(p, state)
		return nil
	}

	state.Scene, state.Playback = cfg.Scene, "stored"
	if sc == nil {
		state.Error = "unknown scene"
		j.publishState(p, state)
		return nil
	}
	if len(ready) == 0 {
		return nil
	}

	items, err := scene.Resolve(sc, j.scene)
	if err != nil {
		state.Error = err.Error()
		j.publishState(p, state)
		return nil
	}

	ctx, cancel := context.WithTimeout(scene.WithVariables(context.Background(), j.variable), applyTimeout)
	defer cancel()
	done := j.prepare(ready)
	for _, m := range ready {
		stored, err := scene.CompileStored(ctx, items, m.target, j.fetch)
		if errors.Is(err, scene.ErrNotStorable) {
			done()
			keepLive = true
			state.Playback, state.Items = "live", len(items)
			j.startLive(p, items, ready)
			j.publishState(p, state)
			return nil
		}
		if err != nil {
			done()
			state.Error = err.Error()
			j.publishState(p, state)
			return err
		}
		m.items = stored.Items
	}
	done()
	state.Items = len(ready[0].items)
	var total int
	for _, item := range ready[0].items {
		total += len(item.Data)
	}
	// large scenes take longer than applyTimeout to upload (about 4 KB/s);
	// members on one adapter may share its speed
	all := 0
	for _, m := range ready {
		for _, item := range m.items {
			all += len(item.Data)
		}
	}
	ctx, cancel = context.WithTimeout(context.Background(), applyTimeout+2*scene.EstimateUpload(all))
	defer cancel()
	if d := scene.EstimateUpload(total); d > slowUpload {
		state.Warning = fmt.Sprintf("storing this scene (%d KB) takes about %.0f s, the display freezes meanwhile; max_kb in the device config shrinks animations",
			total/1024, d.Seconds())
	}

	start := time.Now()
	if err := forEach(ready, func(m *member) error { return j.store(ctx, m) }); err != nil {
		state.Error = err.Error()
		j.publishState(p, state)
		return err
	}

	// Start the cycles: a group always together after any change, a
	// single display only if something else is shown now.
	uploaded, restart := 0, false
	for _, m := range ready {
		uploaded += m.uploaded
		restart = restart || m.restart
	}
	sync := isGroup && len(ready) > 1 && (uploaded > 0 || restart || state.Members != p.members)
	if sync || (!isGroup && restart) {
		if err := j.restart(ctx, ready); err != nil {
			state.Error = err.Error()
			j.publishState(p, state)
			return err
		}
	}
	p.members = state.Members

	if uploaded > 0 || sync {
		j.log.Info("scene stored", "screen", p.screen, "scene", cfg.Scene, "displays", strings.Join(names, ","),
			"items", state.Items, "uploaded", uploaded, "synchronised", sync, "took", time.Since(start).Round(time.Millisecond))
	}
	j.publishState(p, state)
	return nil
}

// groupMembersLocked lists the displays a group screen controls with their
// render targets.
func (j *Juggler) groupMembersLocked(id string, g groupConfig) []*member {
	var canvas image.Rectangle
	if g.Type == "tiled" {
		for _, m := range g.Members {
			size := j.sizeLocked(m.Device)
			canvas = canvas.Union(image.Rect(m.X, m.Y, m.X+size, m.Y+size))
		}
	}
	var members []*member
	for _, gm := range g.Members {
		if j.ownerLocked(gm.Device) != id {
			continue // controlled by another group
		}
		size := j.sizeLocked(gm.Device)
		t := j.targetLocked(gm.Device, size, size)
		if g.Type == "tiled" {
			t.Width, t.Height = canvas.Max.X, canvas.Max.Y
			t.Crop = image.Rect(gm.X, gm.Y, gm.X+size, gm.Y+size)
			if size == 0 {
				t.Width = 0 // not renderable before the size is known
			}
		}
		members = append(members, &member{d: j.bus.Device(gm.Device), target: t})
	}
	return members
}

// sizeLocked is a display's panel size: from its config, else from its
// device info, 0 if unknown.
func (j *Juggler) sizeLocked(deviceID string) int {
	if size, ok := j.deviceConfigs[deviceID]["size"].(float64); ok && size > 0 {
		return int(size)
	}
	return j.panelSizes[deviceID]
}

// targetLocked is the render target of a display with its rotation and
// colour correction.
func (j *Juggler) targetLocked(deviceID string, width, height int) scene.Target {
	t := scene.Target{Width: width, Height: height, Gamma: render.DefaultGamma}
	dc := j.deviceConfigs[deviceID]
	if rotation, ok := dc["rotation"].(float64); ok {
		t.Rotation = int(rotation)
	}
	if gamma, ok := dc["gamma"].(float64); ok {
		t.Gamma = gamma
	}
	t.WhiteBalance = whiteBalance(dc["white_balance"])
	if kb, ok := dc["max_kb"].(float64); ok && kb > 0 {
		t.MaxBytes = int(kb * 1024)
	}
	return t
}

// store uploads the items a display does not hold yet and deletes the slots
// a longer scene left behind.
func (j *Juggler) store(ctx context.Context, m *member) error {
	d := m.d
	since := d.Status().Since
	j.mu.Lock()
	st := j.slots[d.ID]
	if st == nil || !st.since.Equal(since) {
		st = &slotState{since: since, used: idm.Slots} // unknown slots, clean them all
		j.slots[d.ID] = st
	}
	used := st.used
	j.mu.Unlock()

	for i, item := range m.items {
		if s, ok := d.Slot(byte(i)); ok && s.Type == item.Type && s.CRC == crc32.ChecksumIEEE(item.Data) && s.Seconds == item.Seconds {
			continue
		}
		if err := d.Upload(ctx, item.Type, item.Data, byte(i), item.Seconds); err != nil {
			return fmt.Errorf("%s: %w", d.ID, err)
		}
		m.uploaded++
	}
	if _, showing := d.Slot(idm.IndexShowNow); showing && m.uploaded == 0 {
		m.restart = true // something else is shown now
	}

	// Never delete all slots: the scene has at least one item.
	var stale []byte
	for i := len(m.items); i < used; i++ {
		stale = append(stale, byte(i))
	}
	if len(stale) > 0 {
		if err := d.DeleteSlots(ctx, stale...); err != nil {
			return fmt.Errorf("%s: %w", d.ID, err)
		}
	}
	j.mu.Lock()
	st.used = len(m.items)
	j.mu.Unlock()
	return nil
}

// uploadTogether runs one upload per member, all started at the same
// moment.
func uploadTogether(members []*member, upload func(*member) error) error {
	gate := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, len(members))
	for i, m := range members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			errs[i] = upload(m)
		}()
	}
	close(gate)
	wg.Wait()
	return errors.Join(errs...)
}

// restart starts the slot cycles of the displays at the same moment by
// storing their first item again. The displays already hold it, so this is
// a single short chunk; measured: within ~2 ms on one relay.
func (j *Juggler) restart(ctx context.Context, members []*member) error {
	return uploadTogether(members, func(m *member) error {
		item := m.items[0]
		return m.d.Upload(ctx, item.Type, item.Data, 0, item.Seconds)
	})
}

// forEach runs f for all members in parallel and returns the errors.
func forEach(members []*member, f func(*member) error) error {
	var wg sync.WaitGroup
	errs := make([]error, len(members))
	for i, m := range members {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f(m)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// publishState publishes the screen state when it changed.
func (j *Juggler) publishState(p *player, s screenState) {
	s.Since = p.state.Since
	if !reflect.DeepEqual(s, p.state) || s.Since.IsZero() {
		s.Since = time.Now().UTC()
		p.state = s
		j.mu.Lock()
		j.states[p.screen] = s
		j.mu.Unlock()
		j.publish(j.topic("screen", p.screen, "state"), true, s)
	}
}

// whiteBalance reads "white_balance" of a device config: [r, g, b], each 0
// to 255 (255: unchanged). Anything else means none.
func whiteBalance(v any) [3]float64 {
	list, ok := v.([]any)
	if !ok || len(list) != 3 {
		return [3]float64{}
	}
	var wb [3]float64
	for i, x := range list {
		f, ok := x.(float64)
		if !ok || f < 0 || f > 255 {
			return [3]float64{}
		}
		wb[i] = f / 255
	}
	return wb
}

// prepare marks displays as being rendered for (the web interface shows
// it); the returned function ends that.
func (j *Juggler) prepare(members []*member) func() {
	j.mu.Lock()
	for _, m := range members {
		j.preparing[m.d.ID] = time.Now()
	}
	j.mu.Unlock()
	return func() {
		j.mu.Lock()
		for _, m := range members {
			delete(j.preparing, m.d.ID)
		}
		j.mu.Unlock()
	}
}
