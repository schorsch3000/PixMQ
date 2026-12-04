// Package device is the Juggler's device layer: it talks to iDotMatrix
// displays through PixMQ relays over MQTT. It publishes protocol messages
// (package idm) to <prefix>/device/<id>/tx, waits for the display's replies
// on rx and keeps track of what each display stores in its slots.
package device

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

// ackTimeout is how long to wait for the display's reply to a message.
var ackTimeout = 5 * time.Second // shortened by tests

// uploadAttempts is how often an upload is started from its first chunk
// before giving up.
const uploadAttempts = 2

var (
	ErrNotConnected = errors.New("display not connected")
	ErrTimeout      = errors.New("no answer from the display")
	ErrRejected     = errors.New("rejected by the display")
)

// Transport is the MQTT client as the device layer needs it. Handlers are
// called one at a time, in the order the messages arrived, and must not
// block.
type Transport interface {
	Publish(topic string, retained bool, payload []byte) error
	Subscribe(filter string, handler func(topic string, payload []byte)) error
}

// Status is the relay's pixmq/device/<id>/status document.
type Status struct {
	Connected bool      `json:"connected"`
	Relay     string    `json:"relay"`
	RSSI      int       `json:"rssi"`
	Since     time.Time `json:"since"`
}

// Info is the relay's pixmq/device/<id>/info document.
type Info struct {
	MAC              string            `json:"mac"`
	Name             string            `json:"name"`
	ManufacturerData map[string]string `json:"manufacturer_data"`
}

// Advertisement interprets the manufacturer data, see
// idm.ParseAdvertisement.
func (i Info) Advertisement() (idm.Advertisement, bool) {
	data, err := hex.DecodeString(i.ManufacturerData[idm.CompanyID])
	if err != nil {
		return idm.Advertisement{}, false
	}
	return idm.ParseAdvertisement(data)
}

// Slot is an item the display holds, as far as this layer knows: uploads
// since the display connected.
type Slot struct {
	Type    byte   `json:"type"`
	CRC     uint32 `json:"crc"`
	Size    int    `json:"size"`
	Seconds uint16 `json:"seconds"`
}

// Bus tracks all displays the relays report.
type Bus struct {
	t      Transport
	prefix string
	log    *slog.Logger

	onConnection func(d *Device, connected bool)
	onSlots      func(d *Device)

	mu      sync.Mutex
	devices map[string]*Device
	offline map[string]bool // relays whose status says offline
	relays  map[string]Relay
	seen    map[string]map[string]Seen // device ID -> relay ID -> last seen
}

// NewBus creates the device layer. prefix is the topic prefix, e.g. "pixmq".
func NewBus(t Transport, prefix string, log *slog.Logger) *Bus {
	return &Bus{t: t, prefix: prefix, log: log, devices: map[string]*Device{}, offline: map[string]bool{},
		relays: map[string]Relay{}, seen: map[string]map[string]Seen{}}
}

// OnConnection registers a function that is called when a display connects
// (a new connection, possibly after a reboot) or disconnects. It is called
// from the MQTT handler and must not block. Set it before Start.
func (b *Bus) OnConnection(f func(d *Device, connected bool)) {
	b.onConnection = f
}

// OnSlotsChanged registers a function that is called after an upload or a
// delete changed what a display holds. Set it before Start.
func (b *Bus) OnSlotsChanged(f func(d *Device)) {
	b.onSlots = f
}

// Start subscribes to the relays' device topics. With a clean MQTT session
// it must be called again after every reconnect to the broker.
func (b *Bus) Start() error {
	subs := map[string]func(*Device, []byte){
		"status": b.handleStatus,
		"info":   b.handleInfo,
		"rx":     b.handleRx,
		"result": b.handleResult,
	}
	for name, h := range subs {
		h := h
		err := b.t.Subscribe(b.prefix+"/device/+/"+name, func(topic string, payload []byte) {
			if id := b.topicDevice(topic); id != "" {
				h(b.Device(id), payload)
			}
		})
		if err != nil {
			return fmt.Errorf("subscribe %s: %w", name, err)
		}
	}
	if err := b.t.Subscribe(b.prefix+"/relay/+/status", b.handleRelayStatus); err != nil {
		return fmt.Errorf("subscribe relay status: %w", err)
	}
	if err := b.t.Subscribe(b.prefix+"/device/+/seen/+", b.handleSeen); err != nil {
		return fmt.Errorf("subscribe seen: %w", err)
	}
	return nil
}

// handleRelayStatus notices relays that went offline without telling about
// their displays (their last will): the displays they held count as
// disconnected until a relay reports them again.
func (b *Bus) handleRelayStatus(topic string, payload []byte) {
	parts := strings.Split(strings.TrimPrefix(topic, b.prefix+"/"), "/")
	if len(parts) != 3 {
		return
	}
	var s Relay
	if len(payload) > 0 && json.Unmarshal(payload, &s) != nil {
		return
	}
	b.mu.Lock()
	b.offline[parts[1]] = !s.Online
	if len(payload) == 0 { // forgotten
		delete(b.relays, parts[1])
		delete(b.offline, parts[1])
	} else {
		s.ID, s.Updated = parts[1], time.Now()
		if old := b.relays[parts[1]]; s.Version == "" { // e.g. the last will of an older relay
			s.Version, s.Adapter = old.Version, old.Adapter
		}
		b.relays[parts[1]] = s
	}
	devices := make([]*Device, 0, len(b.devices))
	for _, d := range b.devices {
		devices = append(devices, d)
	}
	b.mu.Unlock()
	if s.Online {
		return // the relay republishes the status of its displays
	}
	for _, d := range devices {
		d.mu.Lock()
		st := d.status
		held := d.up && st.Relay == parts[1]
		d.mu.Unlock()
		if held {
			b.log.Info("relay offline, display counts as disconnected", "device", d.ID, "relay", parts[1])
			st.Connected = false
			payload, _ := json.Marshal(st)
			b.handleStatus(d, payload)
		}
	}
}

func (b *Bus) relayOffline(relay string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offline[relay]
}

// topicDevice returns the device ID of <prefix>/device/<id>/<name>.
func (b *Bus) topicDevice(topic string) string {
	parts := strings.Split(strings.TrimPrefix(topic, b.prefix+"/"), "/")
	if len(parts) != 3 || parts[0] != "device" {
		return ""
	}
	return parts[1]
}

// Device returns the display with this ID, known or not.
func (b *Bus) Device(id string) *Device {
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.devices[id]
	if d == nil {
		down := make(chan struct{})
		close(down)
		d = &Device{
			ID:      id,
			bus:     b,
			down:    down,
			slots:   map[byte]Slot{},
			rx:      make(chan []byte, 64),
			results: make(chan result, 64),
		}
		b.devices[id] = d
	}
	return d
}

// Devices returns all displays seen so far.
func (b *Bus) Devices() []*Device {
	b.mu.Lock()
	defer b.mu.Unlock()
	list := make([]*Device, 0, len(b.devices))
	for _, d := range b.devices {
		list = append(list, d)
	}
	return list
}

func (b *Bus) handleStatus(d *Device, payload []byte) {
	var s Status
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &s); err != nil {
			b.log.Warn("invalid device status", "device", d.ID, "err", err)
			return
		}
	}

	if s.Connected && b.relayOffline(s.Relay) {
		s.Connected = false // left over from a relay that is gone
	}

	d.mu.Lock()
	old := d.status
	d.status = s
	// "since" identifies a connection: a relay republishes the same status
	// after reconnecting to the broker, but a new connection gets a new time.
	connected := s.Connected && (!d.up || !s.Since.Equal(old.Since))
	lost := d.up && (!s.Connected || connected)
	if lost {
		close(d.down)
		d.up = false
	}
	if connected {
		// The display may have rebooted or been changed by another client:
		// forget what it stores.
		d.down = make(chan struct{})
		d.up = true
		d.slots = map[byte]Slot{}
	}
	d.mu.Unlock()

	if b.onConnection == nil {
		return
	}
	if lost {
		b.onConnection(d, false)
	}
	if connected {
		b.onConnection(d, true)
	}
}

func (b *Bus) handleInfo(d *Device, payload []byte) {
	var info Info
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &info); err != nil {
			b.log.Warn("invalid device info", "device", d.ID, "err", err)
			return
		}
	}
	d.mu.Lock()
	d.info = info
	d.mu.Unlock()
}

func (b *Bus) handleRx(d *Device, payload []byte) {
	select {
	case d.rx <- append([]byte(nil), payload...):
	default:
		b.log.Warn("dropped notification, nobody is reading", "device", d.ID)
	}
}

type result struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func (b *Bus) handleResult(d *Device, payload []byte) {
	var r result
	if err := json.Unmarshal(payload, &r); err != nil {
		b.log.Warn("invalid result", "device", d.ID, "err", err)
		return
	}
	select {
	case d.results <- r:
	default:
		b.log.Warn("dropped result, nobody is reading", "device", d.ID)
	}
}

// Device is one display. Its operations may be called from several
// goroutines; they run one after the other.
type Device struct {
	ID  string
	bus *Bus

	op sync.Mutex // held for a whole operation (command, upload)

	mu     sync.Mutex
	status Status
	info   Info
	up     bool
	down   chan struct{} // closed when the current connection ends
	slots  map[byte]Slot // index -> item, since the display connected

	activity Activity // what it is busy with, see begin
	waiting  int      // operations waiting for op

	rx      chan []byte
	results chan result
}

// Status returns the relay's last status of the display.
func (d *Device) Status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

// Info returns the relay's info about the display.
func (d *Device) Info() Info {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.info
}

// Connected tells whether a relay holds a connection to the display.
func (d *Device) Connected() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.up
}

// Slots returns what the display holds as far as this layer knows, and the
// connection ("since" of the relay status) the knowledge belongs to.
func (d *Device) Slots() (since time.Time, slots map[byte]Slot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	slots = make(map[byte]Slot, len(d.slots))
	for k, v := range d.slots {
		slots[k] = v
	}
	return d.status.Since, slots
}

// RestoreSlots takes over slot knowledge saved earlier (e.g. by a Juggler
// before its restart). It is used only if it belongs to the current
// connection and nothing was uploaded on it yet; it tells whether it was.
func (d *Device) RestoreSlots(since time.Time, slots map[byte]Slot) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.up || !d.status.Since.Equal(since) || len(d.slots) > 0 {
		return false
	}
	for k, v := range slots {
		d.slots[k] = v
	}
	return true
}

func (d *Device) slotsChanged() {
	if d.bus.onSlots != nil {
		d.bus.onSlots(d)
	}
}

// Slot returns what was uploaded to a storage slot (or IndexShowNow) since
// the display connected.
func (d *Device) Slot(index byte) (Slot, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.slots[index]
	return s, ok
}

// Command sends a command and waits for its acknowledgement.
func (d *Device) Command(ctx context.Context, msg []byte) (err error) {
	end := d.begin("command", commandName(msg))
	defer func() { end(err) }()
	n, err := d.exchangeRetry(ctx, msg, func(n []byte) bool { _, ok := idm.ParseAck(msg, n); return ok })
	if err != nil {
		return err
	}
	if accepted, _ := idm.ParseAck(msg, n); !accepted {
		return ErrRejected
	}
	return nil
}

// SetTime sets the display's clock and returns its device info, which the
// display sends as the reply.
func (d *Device) SetTime(ctx context.Context, t time.Time) (_ idm.DeviceInfo, err error) {
	end := d.begin("command", "set clock")
	defer func() { end(err) }()
	n, err := d.exchangeRetry(ctx, idm.SetTime(t), func(n []byte) bool { _, ok := idm.ParseDeviceInfo(n); return ok })
	if err != nil {
		return idm.DeviceInfo{}, err
	}
	info, _ := idm.ParseDeviceInfo(n)
	return info, nil
}

// DeleteSlots empties storage slots.
func (d *Device) DeleteSlots(ctx context.Context, slots ...byte) error {
	if err := d.Command(ctx, idm.DeleteSlots(slots...)); err != nil {
		return err
	}
	d.mu.Lock()
	for _, s := range slots {
		delete(d.slots, s)
	}
	d.mu.Unlock()
	d.slotsChanged()
	return nil
}

// Upload sends an image (idm.TypeImage) or a GIF (idm.TypeGIF) to a storage
// slot (0 to 11, shown for seconds in the slot cycle) or to
// idm.IndexShowNow. If the display rejects a chunk or does not answer, the
// upload is started again from the first chunk.
func (d *Device) Upload(ctx context.Context, kind byte, data []byte, index byte, seconds uint16) (err error) {
	end := d.begin("upload", target(index))
	defer func() { end(err) }()
	start := time.Now()
	for attempt := 1; attempt <= uploadAttempts; attempt++ {
		var already bool
		already, err = d.upload(ctx, kind, data, index, seconds, attempt)
		if err == nil {
			d.mu.Lock()
			d.activity.LastUpload = &UploadRecord{At: time.Now(), Target: target(index), Bytes: len(data), Took: time.Since(start), Already: already}
			d.slots[index] = Slot{Type: kind, CRC: crc32.ChecksumIEEE(data), Size: len(data), Seconds: seconds}
			if index != idm.IndexShowNow {
				delete(d.slots, idm.IndexShowNow) // storing restarts the slot cycle
			}
			d.mu.Unlock()
			d.slotsChanged()
			return nil
		}
		if errors.Is(err, ErrNotConnected) || ctx.Err() != nil {
			break
		}
		d.bus.log.Warn("upload failed", "device", d.ID, "attempt", attempt, "err", err)
	}
	return err
}

// upload sends the chunks; already tells that the display reported
// finished before the last chunk (it had the data).
func (d *Device) upload(ctx context.Context, kind byte, data []byte, index byte, seconds uint16, attempt int) (already bool, err error) {
	chunks := idm.UploadChunks(kind, data, index, seconds)
	sent := 0
	d.progress(0, len(data), attempt)
	for i, chunk := range chunks {
		n, err := d.exchange(ctx, chunk, func(n []byte) bool { _, ok := idm.ParseUploadAck(kind, n); return ok })
		if err != nil {
			return false, fmt.Errorf("chunk %d of %d: %w", i+1, len(chunks), err)
		}
		sent += len(chunk) - 16
		d.progress(sent, len(data), attempt)
		switch status, _ := idm.ParseUploadAck(kind, n); status {
		case idm.UploadFinished:
			return i < len(chunks)-1, nil
		case idm.UploadRejected:
			return false, fmt.Errorf("chunk %d of %d: %w (% x)", i+1, len(chunks), ErrRejected, n)
		}
	}
	return false, errors.New("all chunks sent, but the display did not report finished")
}

// exchangeRetry is exchange, sent once more if the display did not answer.
// Commands are idempotent; a reply seemed to get lost right after a
// connect once (16184c2).
func (d *Device) exchangeRetry(ctx context.Context, msg []byte, match func([]byte) bool) ([]byte, error) {
	n, err := d.exchange(ctx, msg, match)
	if errors.Is(err, ErrTimeout) {
		d.bus.log.Warn("no answer, sending again", "device", d.ID, "message", fmt.Sprintf("% x", msg[:min(len(msg), 4)]))
		n, err = d.exchange(ctx, msg, match)
	}
	return n, err
}

// exchange sends one message and waits for the first reply that match
// accepts. The caller holds d.op.
func (d *Device) exchange(ctx context.Context, msg []byte, match func([]byte) bool) ([]byte, error) {
	d.mu.Lock()
	up, down := d.up, d.down
	d.mu.Unlock()
	if !up {
		return nil, ErrNotConnected
	}

	// Leftovers of earlier operations (late or duplicate replies) must not
	// be taken as the answer to this message.
	d.drain()
	if err := d.bus.t.Publish(d.bus.prefix+"/device/"+d.ID+"/tx", false, msg); err != nil {
		return nil, fmt.Errorf("publish: %w", err)
	}

	timer := time.NewTimer(ackTimeout)
	defer timer.Stop()
	for {
		select {
		case n := <-d.rx:
			if match(n) {
				return n, nil
			}
		case r := <-d.results:
			if !r.OK {
				if r.Error == "not connected" {
					return nil, ErrNotConnected
				}
				return nil, fmt.Errorf("relay: %s", r.Error)
			}
		case <-down:
			return nil, ErrNotConnected
		case <-timer.C:
			return nil, ErrTimeout
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (d *Device) drain() {
	for {
		select {
		case <-d.rx:
		case <-d.results:
		default:
			return
		}
	}
}

// Relay is a relay's pixmq/relay/<id>/status.
type Relay struct {
	ID      string    `json:"id"`
	Online  bool      `json:"online"`
	Version string    `json:"version,omitempty"`
	Adapter string    `json:"adapter,omitempty"`
	Updated time.Time `json:"updated"` // when this Juggler got the status
}

// Seen is what a relay last saw of a display while scanning
// (pixmq/device/<id>/seen/<relay>).
type Seen struct {
	RSSI int       `json:"rssi"`
	At   time.Time `json:"at"`
}

func (b *Bus) handleSeen(topic string, payload []byte) {
	parts := strings.Split(strings.TrimPrefix(topic, b.prefix+"/"), "/")
	if len(parts) != 4 {
		return
	}
	var s Seen
	if len(payload) > 0 && json.Unmarshal(payload, &s) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(payload) == 0 {
		delete(b.seen[parts[1]], parts[3])
		return
	}
	if b.seen[parts[1]] == nil {
		b.seen[parts[1]] = map[string]Seen{}
	}
	b.seen[parts[1]][parts[3]] = s
}

// Relays returns the relays known from their status topics.
func (b *Bus) Relays() []Relay {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Relay, 0, len(b.relays))
	for _, r := range b.relays {
		out = append(out, r)
	}
	return out
}

// SeenBy returns which relays saw a display while scanning, and how well.
func (b *Bus) SeenBy(deviceID string) map[string]Seen {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]Seen{}
	for r, s := range b.seen[deviceID] {
		out[r] = s
	}
	return out
}
