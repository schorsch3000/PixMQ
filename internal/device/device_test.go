package device

import (
	"bytes"
	"context"
	"errors"
	"hash/crc32"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/mqtttest"
)

const testID = "idm-aabbcc"

func setup(t *testing.T) (*Bus, *mqtttest.Display) {
	ackTimeout = 200 * time.Millisecond
	b := mqtttest.NewBroker(t)
	bus := NewBus(b, "pixmq", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := bus.Start(); err != nil {
		t.Fatal(err)
	}
	return bus, mqtttest.NewDisplay(b, "pixmq", testID)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	mqtttest.WaitFor(t, time.Second, what, cond)
}

func TestCommandsAndInfo(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	ctx := context.Background()

	if err := d.Command(ctx, idm.Brightness(50)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("command before connect: %v", err)
	}
	disp.Connect()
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
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)
	ctx := context.Background()

	data := bytes.Repeat([]byte("pixel"), 3000) // 4 chunks
	if err := d.Upload(ctx, idm.TypeImage, []byte("still"), idm.IndexShowNow, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Upload(ctx, idm.TypeGIF, data, 3, 10); err != nil {
		t.Fatal(err)
	}
	if got := disp.Slots()[3].Data; !bytes.Equal(got, data) {
		t.Fatalf("display got %d bytes, want %d", len(disp.Slots()[3].Data), len(data))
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
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	var firsts atomic.Int32
	// the ack of the second chunk of the first attempt gets lost
	disp.OnMessage(func(msg []byte) bool {
		if msg[4] == 0 {
			firsts.Add(1)
			return false
		}
		return firsts.Load() == 1
	})

	data := bytes.Repeat([]byte{7}, 2*idm.ChunkSize+1)
	if err := d.Upload(context.Background(), idm.TypeGIF, data, idm.IndexShowNow, 0); err != nil {
		t.Fatal(err)
	}
	if n := firsts.Load(); n != 2 {
		t.Errorf("upload started %d times, want 2", n)
	}
}

func TestDisconnectDuringUpload(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	disp.OnMessage(func([]byte) bool {
		go disp.Disconnect()
		return true
	})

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
	d := bus.Device(testID)
	count := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(events) == n }
	}

	disp.Connect()
	waitFor(t, "connect event", count(1))
	if err := d.Upload(context.Background(), idm.TypeImage, []byte("png"), 1, 5); err != nil {
		t.Fatal(err)
	}

	// a relay republishing its status after a broker reconnect is no event
	disp.RepublishStatus()
	time.Sleep(20 * time.Millisecond)
	if _, ok := d.Slot(1); !ok {
		t.Error("slot cache lost on a republished status")
	}

	// a new connection the Juggler did not see go down: lost and connected
	disp.Connect()
	waitFor(t, "reconnect events", count(3))
	if _, ok := d.Slot(1); ok {
		t.Error("slot cache kept over a new connection")
	}

	disp.Disconnect()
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
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	// the relay lost the display, but its status did not arrive yet
	disp.Drop()
	if err := d.Command(context.Background(), idm.ScreenOn(true)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("got %v, want ErrNotConnected", err)
	}
}

func TestRestoreSlots(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	var changes atomic.Int32
	bus.OnSlotsChanged(func(*Device) { changes.Add(1) })
	disp.Connect()
	waitFor(t, "connected", d.Connected)
	since, _ := d.Slots()

	saved := map[byte]Slot{0: {Type: idm.TypeImage, CRC: 42, Size: 3, Seconds: 5}}
	if d.RestoreSlots(since.Add(time.Second), saved) {
		t.Error("restored the knowledge of another connection")
	}
	if !d.RestoreSlots(since, saved) {
		t.Fatal("not restored")
	}
	if s, ok := d.Slot(0); !ok || s.CRC != 42 {
		t.Errorf("slot 0: %+v %v", s, ok)
	}
	if d.RestoreSlots(since, map[byte]Slot{}) {
		t.Error("restored over existing knowledge")
	}

	if err := d.Upload(context.Background(), idm.TypeImage, []byte("png"), 1, 5); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteSlots(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if n := changes.Load(); n != 2 {
		t.Errorf("%d change notifications, want 2", n)
	}
	if _, slots := d.Slots(); len(slots) != 1 || slots[1].Seconds != 5 {
		t.Errorf("slots %+v", slots)
	}
}

func TestCommandRetriedOnce(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	var sent atomic.Int32
	disp.OnMessage(func([]byte) bool { return sent.Add(1) == 1 }) // the first reply gets lost
	if err := d.Command(context.Background(), idm.Brightness(50)); err != nil {
		t.Fatalf("command: %v", err)
	}
	if n := sent.Load(); n != 2 {
		t.Errorf("sent %d times, want 2", n)
	}
	if got := disp.Brightness(); got != 50 {
		t.Errorf("brightness %d", got)
	}
}

func TestRelayOffline(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	b := bus.t.(*mqtttest.Broker)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	// the relay died: its last will, the display status stays "connected"
	b.Publish("pixmq/relay/test/status", true, []byte(`{"v":1,"online":false}`))
	waitFor(t, "disconnected", func() bool { return !d.Connected() })
	disp.RepublishStatus()
	time.Sleep(20 * time.Millisecond)
	if d.Connected() {
		t.Error("a status of an offline relay counts")
	}

	// back: it republishes the status of the display it still holds
	b.Publish("pixmq/relay/test/status", true, []byte(`{"v":1,"online":true}`))
	disp.RepublishStatus()
	waitFor(t, "connected again", d.Connected)
}

func TestActivity(t *testing.T) {
	bus, disp := setup(t)
	d := bus.Device(testID)
	disp.Connect()
	waitFor(t, "connected", d.Connected)

	var during []Activity
	var mu sync.Mutex
	disp.OnMessage(func(msg []byte) bool {
		mu.Lock()
		during = append(during, d.Activity())
		mu.Unlock()
		return false
	})
	data := bytes.Repeat([]byte{1, 2, 3}, 4000) // 3 chunks
	if err := d.Upload(context.Background(), idm.TypeGIF, data, 2, 5); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(during) != 3 || during[0].Op != "upload" || during[0].Detail != "slot 2" || during[2].Bytes != 2*4096 || during[2].Total != len(data) {
		t.Errorf("during the upload: %+v", during)
	}
	mu.Unlock()
	a := d.Activity()
	if a.Op != "" || a.LastUpload == nil || a.LastUpload.Bytes != len(data) || a.LastUpload.Target != "slot 2" || a.LastUpload.Already {
		t.Errorf("after: %+v %+v", a, a.LastUpload)
	}

	disp.Drop()
	d.Command(context.Background(), idm.Brightness(50))
	if a := d.Activity(); a.LastError == nil || a.LastError.Op != "command brightness" {
		t.Errorf("last error: %+v", a.LastError)
	}
}
