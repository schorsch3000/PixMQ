package device

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

// broker is an in-memory MQTT broker. Messages are delivered one at a time
// in publish order, like paho with SetOrderMatters(true).
type broker struct {
	mu    sync.Mutex
	subs  []subscription
	queue chan message
}

type subscription struct {
	filter  string
	handler func(topic string, payload []byte)
}

type message struct {
	topic   string
	payload []byte
}

func newBroker(t *testing.T) *broker {
	b := &broker{queue: make(chan message, 1024)}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case m := <-b.queue:
				b.mu.Lock()
				subs := append([]subscription(nil), b.subs...)
				b.mu.Unlock()
				for _, s := range subs {
					if match(s.filter, m.topic) {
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

func match(filter, topic string) bool {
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

func (b *broker) Publish(topic string, _ bool, payload []byte) error {
	b.queue <- message{topic, append([]byte(nil), payload...)}
	return nil
}

func (b *broker) Subscribe(filter string, handler func(string, []byte)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs = append(b.subs, subscription{filter, handler})
	return nil
}

// display simulates a relay with one connected iDotMatrix display.
type display struct {
	b  *broker
	id string

	mu        sync.Mutex
	connected bool
	stored    map[byte][]byte // completed uploads by index
	upload    []byte          // upload in progress
	ignore    int             // number of messages to leave unanswered
	onMessage func(msg []byte)
}

func newDisplay(b *broker, id string) *display {
	d := &display{b: b, id: id, stored: map[byte][]byte{}}
	b.Subscribe("pixmq/device/"+id+"/tx", func(_ string, msg []byte) { d.handle(msg) })
	return d
}

func (d *display) setConnected(connected bool, since time.Time) {
	d.mu.Lock()
	d.connected = connected
	d.mu.Unlock()
	s, _ := json.Marshal(Status{Connected: connected, Relay: "test", Since: since})
	d.b.Publish("pixmq/device/"+d.id+"/status", true, s)
}

func (d *display) handle(msg []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.onMessage != nil {
		d.onMessage(msg)
	}
	if !d.connected {
		d.result(false, "not connected")
		return
	}
	d.result(true, "")
	if d.ignore > 0 {
		d.ignore--
		return
	}
	switch {
	case len(msg) >= 16 && msg[3] == 0 && (msg[2] == idm.TypeGIF || msg[2] == idm.TypeImage):
		if msg[4] == 0 {
			d.upload = nil
		}
		d.upload = append(d.upload, msg[16:]...)
		total := int(binary.LittleEndian.Uint32(msg[5:]))
		status := byte(1)
		if len(d.upload) >= total {
			d.stored[msg[15]] = d.upload
			status = 3
		}
		d.rx(5, 0, msg[2], 0, status)
	case len(msg) == 11 && msg[2] == 0x01 && msg[3] == 0x80:
		d.rx(9, 0, 1, 0x80, 4, 15, 1, 3, 0)
	default:
		d.rx(5, 0, msg[2], msg[3], 1)
	}
}

func (d *display) result(ok bool, errText string) {
	r, _ := json.Marshal(map[string]any{"v": 1, "ok": ok, "error": errText})
	d.b.Publish("pixmq/device/"+d.id+"/result", false, r)
}

func (d *display) rx(n ...byte) {
	d.b.Publish("pixmq/device/"+d.id+"/rx", false, n)
}

func setup(t *testing.T) (*Bus, *display) {
	ackTimeout = 200 * time.Millisecond
	b := newBroker(t)
	bus := NewBus(b, "pixmq", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := bus.Start(); err != nil {
		t.Fatal(err)
	}
	return bus, newDisplay(b, "idm-test")
}

// waitFor polls until cond is true.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestCommandsAndInfo(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device("idm-test")
	ctx := context.Background()

	if err := d.Command(ctx, idm.Brightness(50)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("command before connect: %v", err)
	}
	disp.setConnected(true, time.Now())
	waitFor(t, "connected", d.Connected)

	if err := d.Command(ctx, idm.Brightness(50)); err != nil {
		t.Fatalf("brightness: %v", err)
	}
	info, err := d.SetTime(ctx, time.Now())
	if err != nil || info.Firmware != "4.15" || info.Size != 32 {
		t.Fatalf("set time: %+v %v", info, err)
	}
}

func TestUpload(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device("idm-test")
	disp.setConnected(true, time.Now())
	waitFor(t, "connected", d.Connected)
	ctx := context.Background()

	data := bytes.Repeat([]byte("pixel"), 3000) // 4 chunks
	if err := d.Upload(ctx, idm.TypeImage, []byte("still"), idm.IndexShowNow, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Upload(ctx, idm.TypeGIF, data, 3, 10); err != nil {
		t.Fatal(err)
	}
	disp.mu.Lock()
	got := disp.stored[3]
	disp.mu.Unlock()
	if !bytes.Equal(got, data) {
		t.Fatalf("display got %d bytes, want %d", len(got), len(data))
	}
	s, ok := d.Slot(3)
	if !ok || s.CRC != crc32.ChecksumIEEE(data) || s.Seconds != 10 || s.Type != idm.TypeGIF {
		t.Errorf("slot 3: %+v %v", s, ok)
	}
	if _, ok := d.Slot(idm.IndexShowNow); ok {
		t.Error("show now still cached after a slot upload restarted the cycle")
	}
}

func TestUploadRetriesFromFirstChunk(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device("idm-test")
	disp.setConnected(true, time.Now())
	waitFor(t, "connected", d.Connected)

	var firsts int
	disp.mu.Lock()
	// the ack of the second chunk of the first attempt gets lost
	disp.onMessage = func(msg []byte) {
		if msg[4] == 0 {
			firsts++
			return
		}
		if firsts == 1 {
			disp.ignore = 1
		}
	}
	disp.mu.Unlock()

	data := bytes.Repeat([]byte{7}, 2*idm.ChunkSize+1)
	if err := d.Upload(context.Background(), idm.TypeGIF, data, idm.IndexShowNow, 0); err != nil {
		t.Fatal(err)
	}
	if firsts != 2 {
		t.Errorf("upload started %d times, want 2", firsts)
	}
}

func TestDisconnectDuringUpload(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device("idm-test")
	disp.setConnected(true, time.Now())
	waitFor(t, "connected", d.Connected)

	disp.mu.Lock()
	disp.onMessage = func([]byte) {
		disp.ignore = 1
		go disp.setConnected(false, time.Now())
	}
	disp.mu.Unlock()

	start := time.Now()
	err := d.Upload(context.Background(), idm.TypeGIF, []byte("gif"), 0, 5)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v, want ErrNotConnected", err)
	}
	if time.Since(start) >= ackTimeout {
		t.Errorf("took %v, the disconnect should end the wait", time.Since(start))
	}
}

func TestConnectionEvents(t *testing.T) {
	bus, disp := setup(t)
	var mu sync.Mutex
	var events []bool
	bus.OnConnection(func(_ *Device, connected bool) {
		mu.Lock()
		events = append(events, connected)
		mu.Unlock()
	})
	d := bus.Device("idm-test")
	count := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(events) == n }
	}

	first := time.Now()
	disp.setConnected(true, first)
	waitFor(t, "connect event", count(1))
	if err := d.Upload(context.Background(), idm.TypeImage, []byte("png"), 1, 5); err != nil {
		t.Fatal(err)
	}

	// a relay republishing its status after a broker reconnect is no event
	disp.setConnected(true, first)
	time.Sleep(20 * time.Millisecond)
	if _, ok := d.Slot(1); !ok {
		t.Error("slot cache lost on a republished status")
	}

	// a new connection the Juggler did not see go down: lost and connected
	disp.setConnected(true, first.Add(time.Minute))
	waitFor(t, "reconnect events", count(3))
	if _, ok := d.Slot(1); ok {
		t.Error("slot cache kept over a new connection")
	}

	disp.setConnected(false, time.Now())
	waitFor(t, "disconnect event", count(4))
	mu.Lock()
	defer mu.Unlock()
	if want := []bool{true, false, true, false}; !equal(events, want) {
		t.Errorf("events %v, want %v", events, want)
	}
}

func equal(a, b []bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRelayNotConnected(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device("idm-test")
	disp.setConnected(true, time.Now())
	waitFor(t, "connected", d.Connected)

	// the relay lost the display, but its status did not arrive yet
	disp.mu.Lock()
	disp.connected = false
	disp.mu.Unlock()
	if err := d.Command(context.Background(), idm.ScreenOn(true)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v, want ErrNotConnected", err)
	}
}
