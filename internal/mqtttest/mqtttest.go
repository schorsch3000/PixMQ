// Package mqtttest simulates the MQTT side of PixMQ for tests: an in-memory
// broker and relays with iDotMatrix displays that answer like the real
// ones (acknowledgements, device info, upload chunks, slots).
package mqtttest

import (
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

// Broker is an in-memory MQTT broker with retained messages. Messages are
// delivered one at a time in publish order, like paho with
// SetOrderMatters(true).
type Broker struct {
	mu       sync.Mutex
	subs     []subscription
	retained map[string][]byte
	queue    chan message
}

type subscription struct {
	filter  string
	handler func(topic string, payload []byte)
}

type message struct {
	topic   string
	payload []byte
	handler func(string, []byte) // only this subscriber (retained replay), nil: all
}

// NewBroker starts a broker that stops with the test.
func NewBroker(t testing.TB) *Broker {
	b := &Broker{retained: map[string][]byte{}, queue: make(chan message, 4096)}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case m := <-b.queue:
				if m.handler != nil {
					m.handler(m.topic, m.payload)
					continue
				}
				b.mu.Lock()
				subs := append([]subscription(nil), b.subs...)
				b.mu.Unlock()
				for _, s := range subs {
					if Match(s.filter, m.topic) {
						s.handler(m.topic, m.payload)
					}
				}
			case <-done:
				return
			}
		}
	}()
	t.Cleanup(func() { close(done) })
	return b
}

// Match tells whether an MQTT topic filter matches a topic.
func Match(filter, topic string) bool {
	f, tp := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, part := range f {
		if part == "#" {
			return true
		}
		if i >= len(tp) || (part != "+" && part != tp[i]) {
			return false
		}
	}
	return len(f) == len(tp)
}

// Publish queues a message. A retained empty payload deletes the retained
// message of the topic.
func (b *Broker) Publish(topic string, retained bool, payload []byte) error {
	payload = append([]byte(nil), payload...)
	if retained {
		b.mu.Lock()
		if len(payload) == 0 {
			delete(b.retained, topic)
		} else {
			b.retained[topic] = payload
		}
		b.mu.Unlock()
	}
	b.queue <- message{topic: topic, payload: payload}
	return nil
}

// Send is Publish without an error, for clients that do not wait.
func (b *Broker) Send(topic string, retained bool, payload []byte) {
	b.Publish(topic, retained, payload)
}

// Subscribe registers a handler and delivers the matching retained
// messages to it.
func (b *Broker) Subscribe(filter string, handler func(string, []byte)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs = append(b.subs, subscription{filter, handler})
	for topic, payload := range b.retained {
		if Match(filter, topic) {
			b.queue <- message{topic: topic, payload: payload, handler: handler}
		}
	}
	return nil
}

// Retained returns the retained message of a topic, nil if none.
func (b *Broker) Retained(topic string) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.retained[topic]
}

// Upload is an item a display received completely.
type Upload struct {
	Type    byte
	Index   byte
	Seconds uint16
	Data    []byte
	CRC     uint32
	At      time.Time
}

// Display simulates a relay with one connected 32x32 iDotMatrix display.
type Display struct {
	b      *Broker
	prefix string
	ID     string

	mu         sync.Mutex
	connected  bool
	since      time.Time
	slots      map[byte]Upload // stored items and show now (index 13)
	uploads    []Upload        // every completed upload, in order
	commands   [][]byte        // every other message, in order
	partial    []byte          // upload in progress
	brightness int
	power      bool
	onMessage  func(msg []byte) (ignore bool)
}

// NewDisplay creates a display with the device ID id ("idm-xxxxxx") behind
// a relay, not yet connected.
func NewDisplay(b *Broker, prefix, id string) *Display {
	d := &Display{b: b, prefix: prefix, ID: id, slots: map[byte]Upload{}, power: true, brightness: 100}
	b.Subscribe(d.topic("tx"), func(_ string, msg []byte) { d.handle(msg) })
	return d
}

func (d *Display) topic(name string) string {
	return d.prefix + "/device/" + d.ID + "/" + name
}

// Announce publishes the relay's info document, as after a scan.
func (d *Display) Announce() {
	info, _ := json.Marshal(map[string]any{
		"v": 1, "mac": "AA:BB:CC:" + strings.ToUpper(d.ID[4:6]) + ":" + strings.ToUpper(d.ID[6:8]) + ":" + strings.ToUpper(d.ID[8:10]),
		"name": strings.ToUpper(d.ID), "manufacturer_data": map[string]string{"5254": "007003040f000104"},
	})
	d.b.Publish(d.topic("info"), true, info)
}

// Connect connects the display: a new connection with its own "since".
// Like a real display after a reboot or power cycle, it keeps its slots.
func (d *Display) Connect() {
	d.mu.Lock()
	d.connected = true
	d.since = time.Now()
	since := d.since
	d.mu.Unlock()
	d.publishStatus(true, since)
}

// Disconnect ends the connection and publishes the status.
func (d *Display) Disconnect() {
	d.mu.Lock()
	d.connected = false
	d.since = time.Now()
	since := d.since
	d.mu.Unlock()
	d.publishStatus(false, since)
}

// Drop loses the connection without the status telling yet.
func (d *Display) Drop() {
	d.mu.Lock()
	d.connected = false
	d.mu.Unlock()
}

// RepublishStatus publishes the unchanged status again, like a relay after
// a reconnect to the broker.
func (d *Display) RepublishStatus() {
	d.mu.Lock()
	connected, since := d.connected, d.since
	d.mu.Unlock()
	d.publishStatus(connected, since)
}

func (d *Display) publishStatus(connected bool, since time.Time) {
	s, _ := json.Marshal(map[string]any{"v": 1, "connected": connected, "relay": "test", "since": since})
	d.b.Publish(d.topic("status"), true, s)
}

// OnMessage sets a function that sees every message first; if it returns
// true the message stays unanswered. It runs with the display locked.
func (d *Display) OnMessage(f func(msg []byte) (ignore bool)) {
	d.mu.Lock()
	d.onMessage = f
	d.mu.Unlock()
}

func (d *Display) handle(msg []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.connected {
		d.result(false, "not connected")
		return
	}
	if d.onMessage != nil && d.onMessage(msg) {
		d.result(true, "")
		return
	}
	d.result(true, "")
	switch {
	case len(msg) >= 16 && msg[3] == 0 && (msg[2] == idm.TypeGIF || msg[2] == idm.TypeImage):
		if msg[4] == 0 {
			d.partial = nil
		}
		d.partial = append(d.partial, msg[16:]...)
		total := int(binary.LittleEndian.Uint32(msg[5:]))
		if d.stillBlocksGIF(msg[2], msg[15]) && len(d.partial) > 16<<10 {
			// like firmware 4.15: a still image in a slot makes the display
			// reject GIFs over about 16 KB for the other slots
			d.partial = nil
			d.rx(5, 0, msg[2], 0, 0)
			return
		}
		if len(d.partial) < total {
			d.rx(5, 0, msg[2], 0, 1)
			return
		}
		u := Upload{
			Type: msg[2], Index: msg[15], Seconds: binary.LittleEndian.Uint16(msg[13:]),
			Data: d.partial, CRC: crc32.ChecksumIEEE(d.partial), At: time.Now(),
		}
		d.partial = nil
		d.slots[u.Index] = u
		if u.Index != idm.IndexShowNow {
			delete(d.slots, idm.IndexShowNow) // storing restarts the slot cycle
		}
		d.uploads = append(d.uploads, u)
		d.rx(5, 0, msg[2], 0, 3)
	case len(msg) == 11 && msg[2] == 0x01 && msg[3] == 0x80:
		d.commands = append(d.commands, msg)
		d.rx(9, 0, 1, 0x80, 4, 15, 1, 3, 0)
	default:
		d.commands = append(d.commands, msg)
		switch {
		case msg[2] == 0x04 && msg[3] == 0x80 && len(msg) == 5:
			d.brightness = int(msg[4])
		case msg[2] == 0x07 && msg[3] == 0x01 && len(msg) == 5:
			d.power = msg[4] == 1
		case msg[2] == 0x02 && msg[3] == 0x01 && len(msg) >= 5:
			for _, s := range msg[5:] {
				delete(d.slots, s)
			}
		}
		d.rx(5, 0, msg[2], msg[3], 1)
	}
}

func (d *Display) stillBlocksGIF(kind, index byte) bool {
	if kind != idm.TypeGIF || index >= idm.Slots {
		return false
	}
	for i, s := range d.slots {
		if i != index && i < idm.Slots && s.Type == idm.TypeImage {
			return true
		}
	}
	return false
}

func (d *Display) result(ok bool, errText string) {
	r, _ := json.Marshal(map[string]any{"v": 1, "ok": ok, "error": errText})
	d.b.Publish(d.topic("result"), false, r)
}

func (d *Display) rx(n ...byte) {
	d.b.Publish(d.topic("rx"), false, n)
}

// Slots returns what the display holds: storage slots and show now (13).
func (d *Display) Slots() map[byte]Upload {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[byte]Upload{}
	for k, v := range d.slots {
		out[k] = v
	}
	return out
}

// Uploads returns all completed uploads in order.
func (d *Display) Uploads() []Upload {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Upload(nil), d.uploads...)
}

// Commands returns all messages that were not upload chunks, in order.
func (d *Display) Commands() [][]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([][]byte(nil), d.commands...)
}

// Brightness and Power return the display's settings.
func (d *Display) Brightness() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.brightness
}

func (d *Display) Power() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.power
}

// WaitFor polls cond until it is true or the timeout passed.
func WaitFor(t testing.TB, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timeout waiting for %s", what)
}
