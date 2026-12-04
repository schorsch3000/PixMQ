package juggler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/png"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/mqtttest"
	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

const (
	d1 = "idm-aaaaaa"
	d2 = "idm-bbbbbb"

	wait = 5 * time.Second
)

type env struct {
	t        *testing.T
	b        *mqtttest.Broker
	displays map[string]*mqtttest.Display
	j        *Juggler
	conn     *gate // the Juggler's connection

	mu      sync.Mutex
	results []string // payloads on pixmq/screen/+/result
}

var testLog io.Writer = io.Discard

func TestMain(m *testing.M) {
	if os.Getenv("JUGGLER_LOG") != "" {
		testLog = os.Stderr
	}
	// set once: Jugglers of earlier tests keep running in the background
	configSettle, settle, drawSettle, discoverySettle, retryAfter, slotPublishDelay, staleGrace =
		20*time.Millisecond, 20*time.Millisecond, 10*time.Millisecond, 20*time.Millisecond, 200*time.Millisecond, 20*time.Millisecond, 300*time.Millisecond
	os.Exit(m.Run())
}

// start runs a Juggler against two simulated, connected 32x32 displays and
// waits until it is online.
func start(t *testing.T) *env {
	return startOn(t, mqtttest.NewBroker(t))
}

func startOn(t *testing.T, b *mqtttest.Broker) *env {
	e := &env{t: t, b: b, displays: map[string]*mqtttest.Display{}}
	for _, id := range []string{d1, d2} {
		d := mqtttest.NewDisplay(e.b, "pixmq", id)
		d.Announce()
		d.Connect()
		e.displays[id] = d
	}
	e.b.Subscribe("pixmq/screen/+/result", func(topic string, payload []byte) {
		e.mu.Lock()
		e.results = append(e.results, string(payload))
		e.mu.Unlock()
	})

	e.startJuggler()
	return e
}

// startJuggler starts a Juggler and waits until it follows its topics.
func (e *env) startJuggler() {
	e.j = New(Config{Prefix: "pixmq", HAPrefix: "homeassistant", Version: "test"},
		slog.New(slog.NewTextHandler(testLog, nil)))
	e.j.fetch = fetch
	e.conn = &gate{b: e.b}
	e.j.attach(e.conn)
	done := make(chan struct{})
	go func() {
		e.j.brokerConnected()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(wait):
		e.t.Fatal("juggler did not start")
	}
}

// restartJuggler cuts the running Juggler off the broker (like a crash or
// an update) and starts a new one.
func (e *env) restartJuggler() {
	e.conn.closed.Store(true)
	e.startJuggler()
}

// gate is a broker connection that can be cut.
type gate struct {
	b      *mqtttest.Broker
	closed atomic.Bool
}

func (g *gate) Publish(topic string, retained bool, payload []byte) error {
	if g.closed.Load() {
		return nil
	}
	return g.b.Publish(topic, retained, payload)
}

func (g *gate) Send(topic string, retained bool, payload []byte) { g.Publish(topic, retained, payload) }

func (g *gate) Subscribe(filter string, handler func(string, []byte)) error {
	return g.b.Subscribe(filter, func(topic string, payload []byte) {
		if !g.closed.Load() {
			handler(topic, payload)
		}
	})
}

func fetch(_ context.Context, url string) ([]byte, error) {
	switch url {
	case "red.png":
		return testpattern.Solid(32, testpattern.Red), nil
	case "blue.png":
		return testpattern.Solid(32, testpattern.Blue), nil
	case "anim.gif":
		return testpattern.GIF(32, 10, 1), nil
	case "big.gif": // about 40 KB: 10 s to upload
		return testpattern.GIF(32, 100, 1), nil
	}
	return nil, fmt.Errorf("not found: %s", url)
}

// config publishes a retained config document.
func (e *env) config(topic, doc string) {
	e.b.Publish("pixmq/"+topic, true, []byte(doc))
}

func (e *env) waitFor(what string, cond func() bool) {
	e.t.Helper()
	mqtttest.WaitFor(e.t, wait, what, cond)
}

// stored waits until a display holds exactly these slot display times.
func (e *env) stored(id string, seconds ...uint16) map[byte]mqtttest.Upload {
	e.t.Helper()
	d := e.displays[id]
	var slots map[byte]mqtttest.Upload
	e.waitFor(fmt.Sprintf("%s storing %v", id, seconds), func() bool {
		slots = d.Slots()
		delete(slots, idm.IndexShowNow)
		if len(slots) != len(seconds) {
			return false
		}
		for i, s := range seconds {
			if slots[byte(i)].Seconds != s {
				return false
			}
		}
		return true
	})
	return slots
}

func (e *env) state(screen string) map[string]any {
	var s map[string]any
	json.Unmarshal(e.b.Retained("pixmq/screen/"+screen+"/state"), &s)
	return s
}

func (e *env) result(contains string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.results {
		if strings.Contains(r, contains) {
			return true
		}
	}
	return false
}

func colorOf(t *testing.T, u mqtttest.Upload, x, y int) color.RGBA {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(u.Data)) // PNG (show now) or GIF (slots)
	if err != nil {
		t.Fatalf("slot %d: %v", u.Index, err)
	}
	r, g, b, _ := img.At(x, y).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
}

func hasCommand(d *mqtttest.Display, cmd, sub byte) bool {
	for _, c := range d.Commands() {
		if c[2] == cmd && c[3] == sub {
			return true
		}
	}
	return false
}

func TestBootstrap(t *testing.T) {
	e := start(t)
	e.waitFor("set time", func() bool { return hasCommand(e.displays[d1], 0x01, 0x80) })
	e.waitFor("size in the device config", func() bool {
		return strings.Contains(string(e.b.Retained("pixmq/config/device/"+d1)), `"size":32`)
	})
	e.waitFor("discovery", func() bool {
		return e.b.Retained("homeassistant/light/pixmq_"+d1+"/light/config") != nil
	})
	if !strings.Contains(string(e.b.Retained("pixmq/juggler/status")), `"online":true`) {
		t.Error("juggler status not online")
	}
}

func TestStoredScene(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"image","url":"blue.png","duration":"10s"},
		{"type":"image","url":"red.png","duration":"15s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)

	slots := e.stored(d1, 5, 10, 15)
	if got := colorOf(t, slots[1], 5, 5); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("slot 1 shows %v, want blue", got)
	}
	e.waitFor("stored state", func() bool { return e.state(d1)["playback"] == "stored" })
	if len(e.displays[d2].Slots()) != 0 {
		t.Error("the other display got content")
	}

	// unrelated changes do not upload anything again
	uploads := len(e.displays[d1].Uploads())
	e.config("config/scene/other", `{"v":1,"items":[{"type":"image","url":"blue.png","duration":"5s"}]}`)
	e.config("config/device/"+d2, `{"v":1,"size":32,"name":"Other"}`)
	time.Sleep(300 * time.Millisecond)
	if n := len(e.displays[d1].Uploads()); n != uploads {
		t.Errorf("%d uploads after unrelated changes, want %d", n, uploads)
	}

	// a shorter scene deletes the slots it no longer uses
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)
	e.stored(d1, 5)
}

func TestStoredSceneWithGIFIsStable(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"transition","effect":"random"},
		{"type":"animation","url":"anim.gif","loops":2}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)
	e.stored(d1, 5, 5)
	uploads := len(e.displays[d1].Uploads())
	e.config("config/scene/s1x", `{"v":1,"items":[{"type":"image","url":"blue.png"}]}`) // recompiles every screen
	time.Sleep(300 * time.Millisecond)
	if n := len(e.displays[d1].Uploads()); n != uploads {
		t.Errorf("recompiling uploaded again: %d uploads, want %d", n, uploads)
	}
}

func TestReconnectRestores(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1","brightness":40}`)
	e.stored(d1, 5)
	e.waitFor("brightness", func() bool { return e.displays[d1].Brightness() == 40 })

	d := e.displays[d1]
	before := len(d.Uploads())
	d.Disconnect()
	d.Connect() // e.g. after a reboot: the Juggler cannot know what the display holds
	e.waitFor("uploads after the reconnect", func() bool { return len(d.Uploads()) > before })
	e.waitFor("set time again", func() bool {
		n := 0
		for _, c := range d.Commands() {
			if c[2] == 0x01 && c[3] == 0x80 {
				n++
			}
		}
		return n == 2
	})
}

func TestMirrorGroupStartsTogether(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"image","url":"blue.png","duration":"5s"}]}`)
	e.config("config/scene/s2", `{"v":1,"items":[{"type":"image","url":"blue.png","duration":"10s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s2"}`) // overruled by the group
	e.config("config/group/wall", `{"v":1,"type":"mirror","members":["`+d1+`","`+d2+`"]}`)
	e.config("config/screen/wall", `{"v":1,"mode":"scene","scene":"s1"}`)

	e.stored(d1, 5, 5)
	e.stored(d2, 5, 5)
	e.waitFor("synchronised start", func() bool { return e.state("wall")["members"] == d1+","+d2 })
	last := func(id string) mqtttest.Upload {
		u := e.displays[id].Uploads()
		return u[len(u)-1]
	}
	a, b := last(d1), last(d2)
	if a.Index != 0 || b.Index != 0 {
		t.Fatalf("last uploads to slots %d and %d, want the restart trigger in slot 0", a.Index, b.Index)
	}
	if gap := a.At.Sub(b.At).Abs(); gap > 50*time.Millisecond {
		t.Errorf("triggers %v apart", gap)
	}

	// deleting the group screen gives the displays back to their own screens
	e.b.Publish("pixmq/config/screen/wall", true, nil)
	e.stored(d1, 10)
}

func TestTiledGroup(t *testing.T) {
	e := start(t)
	e.config("config/scene/wide", `{"v":1,"items":[{"type":"canvas","duration":"5s","layers":[
		{"op":"rect","rect":[0,0,32,32],"fill":true,"color":"red"},
		{"op":"rect","rect":[32,0,32,32],"fill":true,"color":"blue"}]}]}`)
	e.config("config/group/wall", `{"v":1,"type":"tiled","members":[
		{"device":"`+d1+`","x":0,"y":0},{"device":"`+d2+`","x":32,"y":0}]}`)
	e.config("config/screen/wall", `{"v":1,"mode":"scene","scene":"wide"}`)

	left, right := e.stored(d1, 5), e.stored(d2, 5)
	// gamma 2.2 keeps full red and blue
	if got := colorOf(t, left[0], 16, 16); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("left display %v, want red", got)
	}
	if got := colorOf(t, right[0], 16, 16); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("right display %v, want blue", got)
	}
}

func TestLivePlayback(t *testing.T) {
	e := start(t)
	e.config("config/scene/clock", `{"v":1,"items":[{"type":"canvas","duration":"1m","layers":[
		{"op":"text","text":"{{time:15:04:05}}"}]}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"clock"}`)

	d := e.displays[d1]
	shown := func() []mqtttest.Upload {
		var out []mqtttest.Upload
		for _, u := range d.Uploads() {
			if u.Index == idm.IndexShowNow {
				out = append(out, u)
			}
		}
		return out
	}
	// the first update may come just before a full second, the next ones
	// come once a second
	e.waitFor("three clock updates", func() bool { return len(shown()) >= 3 })
	s := shown()
	if s[1].CRC == s[2].CRC {
		t.Error("the clock did not change")
	}
	if gap := s[2].At.Sub(s[1].At); gap < 700*time.Millisecond || gap > 1300*time.Millisecond {
		t.Errorf("updates %v apart, want about a second", gap)
	}
	e.waitFor("live state", func() bool { return e.state(d1)["playback"] == "live" })

	// back to a stored scene: the slot upload ends the live updates
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)
	e.stored(d1, 5)
	n := len(shown())
	time.Sleep(1500 * time.Millisecond)
	if len(shown()) != n {
		t.Error("live updates continue after switching to a stored scene")
	}
}

func TestInteractive(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"blue.png","duration":"5s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"interactive"}`)
	e.waitFor("interactive state", func() bool { return e.state(d1)["mode"] == "interactive" })

	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`[
		{"id":"bg","layer":"bg","op":"fill","color":"red"},
		{"id":"dot","layer":"fg","op":"pixel","x":0,"y":0,"color":"blue"}]`))
	d := e.displays[d1]
	e.waitFor("show now", func() bool {
		u, ok := d.Slots()[idm.IndexShowNow]
		return ok && colorOf(t, u, 5, 5) == color.RGBA{255, 0, 0, 255}
	})
	if got := colorOf(t, d.Slots()[idm.IndexShowNow], 0, 0); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("top layer pixel %v, want blue", got)
	}
	e.waitFor("results", func() bool { return e.result(`"id":"bg","ok":true`) && e.result(`"id":"dot","ok":true`) })

	e.b.Publish("pixmq/screen/"+d2+"/draw", false, []byte(`{"id":"nope","op":"fill"}`))
	e.waitFor("rejection", func() bool { return e.result(`"id":"nope","ok":false,"error":"not in interactive mode"`) })

	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`{"id":"bad","op":"wobble"}`))
	e.waitFor("error result", func() bool { return e.result(`"id":"bad","ok":false`) })

	// switching to a scene stores it, which also ends "show now"
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)
	e.stored(d1, 5)
}

func TestCommands(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)
	d := e.displays[d1]
	cmd := func(name, value string) { e.b.Publish("pixmq/screen/"+d1+"/cmd/"+name, false, []byte(value)) }

	cmd("scene", "s1")
	e.stored(d1, 5)
	cmd("brightness", "40.0")
	e.waitFor("brightness 40", func() bool { return d.Brightness() == 40 })
	cmd("power", "off")
	e.waitFor("screen off", func() bool { return !d.Power() })
	e.waitFor("state", func() bool { return e.state(d1)["power"] == false && e.state(d1)["brightness"] == 40.0 })

	var cfg map[string]any
	json.Unmarshal(e.b.Retained("pixmq/config/screen/"+d1), &cfg)
	if cfg["scene"] != "s1" || cfg["brightness"] != 40.0 || cfg["power"] != false || cfg["mode"] != "scene" {
		t.Errorf("screen config %v", cfg)
	}

	cmd("scene", "missing")
	e.waitFor("unknown scene", func() bool { return e.result(`unknown scene \"missing\"`) })
	cmd("power", "maybe")
	e.waitFor("invalid power", func() bool { return e.result(`not on or off`) })
}

func TestRestartKeepsSlots(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"animation","url":"anim.gif","duration":"10s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)
	e.stored(d1, 5, 10)
	e.waitFor("saved slots", func() bool {
		return strings.Contains(string(e.b.Retained("pixmq/juggler/device/"+d1)), `"used":2`)
	})

	d := e.displays[d1]
	uploads := len(d.Uploads())
	e.restartJuggler()
	time.Sleep(300 * time.Millisecond)
	if n := len(d.Uploads()); n != uploads {
		t.Fatalf("%d uploads after the restart, want %d: the cycle was restarted", n, uploads)
	}

	// the new Juggler knows the slots: a changed item is the only upload
	e.config("config/scene/s1", `{"v":1,"items":[
		{"type":"image","url":"blue.png","duration":"5s"},
		{"type":"animation","url":"anim.gif","duration":"10s"}]}`)
	e.waitFor("the changed item", func() bool { return len(d.Uploads()) == uploads+1 })
	time.Sleep(100 * time.Millisecond)
	if n := len(d.Uploads()); n != uploads+1 {
		t.Errorf("%d uploads, want %d", n, uploads+1)
	}
}

func TestRestartAfterReconnectUploads(t *testing.T) {
	e := start(t)
	e.config("config/scene/s1", `{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"s1"}`)
	e.stored(d1, 5)
	e.waitFor("saved slots", func() bool { return e.b.Retained("pixmq/juggler/device/"+d1) != nil })

	// while no Juggler runs the display reconnects (it may have rebooted)
	e.conn.closed.Store(true)
	d := e.displays[d1]
	d.Disconnect()
	d.Connect()
	uploads := len(d.Uploads())
	e.startJuggler()
	e.waitFor("the scene uploaded again", func() bool { return len(d.Uploads()) > uploads })
}

func TestRestartKeepsLayers(t *testing.T) {
	e := start(t)
	e.config("config/screen/"+d1, `{"v":1,"mode":"interactive"}`)
	e.waitFor("interactive state", func() bool { return e.state(d1)["mode"] == "interactive" })
	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`[
		{"layer":"bg","op":"fill","color":"red"},
		{"layer":"top","op":"pixel","x":0,"y":0,"color":"blue"},
		{"layer":"gone","op":"fill","color":"green"},
		{"layer":"gone","op":"remove"}]`))
	d := e.displays[d1]
	e.waitFor("layers saved", func() bool {
		return strings.Contains(string(e.b.Retained("pixmq/juggler/screen/"+d1+"/layers")), `"top"`)
	})
	if strings.Contains(string(e.b.Retained("pixmq/juggler/screen/"+d1+"/layers")), `"gone"`) {
		t.Error("a removed layer is kept")
	}

	e.restartJuggler()
	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`{"layer":"more","op":"pixel","x":1,"y":1,"color":"green"}`))
	e.waitFor("the new pixel", func() bool {
		u, ok := d.Slots()[idm.IndexShowNow]
		return ok && colorOf(t, u, 1, 1) == (color.RGBA{0, 255, 0, 255})
	})
	u := d.Slots()[idm.IndexShowNow]
	if got := colorOf(t, u, 5, 5); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("background %v, want red from before the restart", got)
	}
	if got := colorOf(t, u, 0, 0); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("top layer %v, want blue from before the restart", got)
	}
}

func TestRecordOp(t *testing.T) {
	var ops []canvas.Op
	for _, op := range []canvas.Op{
		{ID: "1", Layer: "a", Op: "fill"},
		{Layer: "b", Op: "pixel"},
		{Layer: "a", Op: "pixel"},
		{Layer: "a", Op: "clear"},
		{Layer: "c", Op: "fill"},
		{Layer: "b", Op: "remove"},
		{Op: "pixel"},
	} {
		ops = recordOp(ops, op)
	}
	var got []string
	for _, op := range ops {
		got = append(got, op.Layer+":"+op.Op+":"+op.ID)
	}
	if want := "a:clear: c:fill: :pixel:"; strings.Join(got, " ") != want {
		t.Errorf("log %q, want %q", strings.Join(got, " "), want)
	}
}

func TestDiscoveryCleanup(t *testing.T) {
	b := mqtttest.NewBroker(t)
	// left by an earlier Juggler: a display that is gone, and one of the user's own devices
	b.Publish("homeassistant/light/pixmq_idm-gone00/light/config", true, []byte(`{"name":"old"}`))
	b.Publish("homeassistant/light/other_device/light/config", true, []byte(`{"name":"mine"}`))
	e := startOn(t, b)

	e.waitFor("the current entity", func() bool {
		return e.b.Retained("homeassistant/light/pixmq_"+d1+"/light/config") != nil
	})
	if e.b.Retained("homeassistant/light/pixmq_idm-gone00/light/config") == nil {
		t.Fatal("removed before the grace period")
	}
	e.waitFor("the stale entity removed", func() bool {
		return e.b.Retained("homeassistant/light/pixmq_idm-gone00/light/config") == nil
	})
	if e.b.Retained("homeassistant/light/other_device/light/config") == nil {
		t.Error("removed an entity of another program")
	}
	if e.b.Retained("homeassistant/light/pixmq_"+d1+"/light/config") == nil {
		t.Error("removed a current entity")
	}
}

func TestSlowUploadWarningAndLimit(t *testing.T) {
	e := start(t)
	e.config("config/scene/big", `{"v":1,"items":[{"type":"animation","url":"big.gif","duration":"10s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"big"}`)
	e.stored(d1, 10)
	e.waitFor("a warning", func() bool {
		w, _ := e.state(d1)["warning"].(string)
		return strings.Contains(w, "freezes")
	})

	// max_kb shrinks the animation and the warning goes away
	e.config("config/device/"+d1, `{"v":1,"size":32,"max_kb":8}`)
	e.waitFor("a smaller upload", func() bool {
		s := e.displays[d1].Slots()[0]
		return len(s.Data) > 0 && len(s.Data) <= 8*1024 && s.Type == idm.TypeGIF
	})
	e.waitFor("no warning", func() bool { return e.state(d1)["warning"] == nil })

	// interactive: the draw result warns
	e.config("config/screen/"+d2, `{"v":1,"mode":"interactive"}`)
	e.waitFor("interactive", func() bool { return e.state(d2)["mode"] == "interactive" })
	e.b.Publish("pixmq/screen/"+d2+"/draw", false, []byte(`{"id":"big","op":"image","url":"big.gif"}`))
	e.waitFor("a warning in the result", func() bool { return e.result(`"id":"big","ok":true,"warning":"the upload of`) })
}

func TestInteractiveTransition(t *testing.T) {
	e := start(t)
	e.config("config/screen/"+d1, `{"v":1,"mode":"interactive"}`)
	e.waitFor("interactive", func() bool { return e.state(d1)["mode"] == "interactive" })
	d := e.displays[d1]
	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`{"id":"red","op":"fill","color":"red"}`))
	e.waitFor("red", func() bool { return e.result(`"id":"red","ok":true`) })
	e.waitFor("red shown", func() bool {
		u, ok := d.Slots()[idm.IndexShowNow]
		return ok && u.Type == idm.TypeImage
	})
	before := len(d.Uploads())

	start := time.Now()
	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`{"id":"blue","op":"fill","color":"blue","transition":{"effect":"random","duration":"300ms"}}`))
	e.waitFor("the transition and the picture", func() bool { return len(d.Uploads()) >= before+2 })
	ups := d.Uploads()[before:]
	if ups[0].Type != idm.TypeGIF || ups[1].Type != idm.TypeImage {
		t.Fatalf("uploads of types %d, %d; want the transition GIF, then the picture", ups[0].Type, ups[1].Type)
	}
	if gap := ups[1].At.Sub(ups[0].At); gap < 300*time.Millisecond {
		t.Errorf("the picture came %v after the transition, before it finished", gap)
	}
	if got := colorOf(t, ups[1], 5, 5); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("final picture %v, want blue", got)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("too slow")
	}

	e.b.Publish("pixmq/screen/"+d1+"/draw", false, []byte(`{"id":"odd","op":"fill","color":"red","transition":{"effect":"spin"}}`))
	e.waitFor("a warning", func() bool { return e.result(`"id":"odd","ok":true,"warning":"shown without transition`) })
}

func TestRebootDuringUpload(t *testing.T) {
	e := start(t)
	d := e.displays[d1]
	var chunks atomic.Int32
	d.OnMessage(func(msg []byte) bool {
		// the display reboots in the middle of the big GIF
		if len(msg) > 16 && msg[2] == idm.TypeGIF && chunks.Add(1) == 3 {
			go func() {
				d.Disconnect()
				time.Sleep(100 * time.Millisecond)
				d.OnMessage(nil)
				d.Connect()
			}()
			return true
		}
		return false
	})
	e.config("config/scene/big", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"animation","url":"big.gif","duration":"10s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"big"}`)

	e.stored(d1, 5, 10)
	if chunks.Load() < 3 {
		t.Fatal("the upload was not interrupted")
	}
	e.waitFor("stored state without error", func() bool {
		s := e.state(d1)
		return s["playback"] == "stored" && s["error"] == nil
	})
}

func TestStillsDoNotBlockBigGIF(t *testing.T) {
	e := start(t)
	e.config("config/scene/mixed", `{"v":1,"items":[
		{"type":"image","url":"red.png","duration":"5s"},
		{"type":"animation","url":"big.gif","duration":"10s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"mixed"}`)
	slots := e.stored(d1, 5, 10)
	if slots[0].Type != idm.TypeGIF {
		t.Errorf("the still is stored as type %d, want a GIF", slots[0].Type)
	}
}

// A live item gets its whole time on the display: a slow upload does not
// eat into it (an animation would hardly play before the next upload
// freezes the display again).
func TestLiveItemTimeStartsAfterUpload(t *testing.T) {
	e := start(t)
	d := e.displays[d1]
	d.OnMessage(func(msg []byte) bool {
		if len(msg) > 1000 {
			time.Sleep(60 * time.Millisecond) // a slow display: about 0.6 s for big.gif
		}
		return false
	})
	e.config("config/scene/slow", `{"v":1,"items":[
		{"type":"animation","url":"big.gif","duration":"1s"},
		{"type":"image","url":"red.png","duration":"1s"}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"slow"}`)

	var gif, still mqtttest.Upload
	e.waitFor("the animation and then the still", func() bool {
		gif, still = mqtttest.Upload{}, mqtttest.Upload{}
		for _, u := range d.Uploads() {
			if u.Index != idm.IndexShowNow {
				continue
			}
			if u.Type == idm.TypeGIF && len(u.Data) > 10000 {
				gif, still = u, mqtttest.Upload{}
			} else if !gif.At.IsZero() && still.At.IsZero() {
				still = u
			}
		}
		return !still.At.IsZero()
	})
	if shown := still.At.Sub(gif.At); shown < 950*time.Millisecond {
		t.Errorf("the animation was on the display for %v, want its whole second", shown)
	}
}
