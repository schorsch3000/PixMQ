package juggler

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"image/gif"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/asset"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

// startHTTP adds an asset store and the HTTP API to a test environment.
func startHTTP(t *testing.T, e *env, token string) *httptest.Server {
	store, err := asset.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.j.uploads = store
	e.j.fetch = func(ctx context.Context, url string) ([]byte, error) {
		if id, ok := strings.CutPrefix(url, "asset:"); ok {
			return store.Get(id)
		}
		return fetch(ctx, url)
	}
	e.j.cfg.HTTPToken = token
	srv := httptest.NewServer(e.j.httpHandler())
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, srv *httptest.Server, method, path, contentType string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func TestHTTPConfigAndCommands(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")

	if code, body := call(t, srv, "PUT", "/api/v1/config/scene/s1", "application/json",
		[]byte(`{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`)); code != http.StatusNoContent {
		t.Fatalf("put scene: %d %s", code, body)
	}
	if code, _ := call(t, srv, "PUT", "/api/v1/config/scene/bad", "", []byte(`{"v":1,"items":[]}`)); code != http.StatusBadRequest {
		t.Errorf("an invalid scene was accepted: %d", code)
	}
	if code, _ := call(t, srv, "PUT", "/api/v1/config/widget/x", "", []byte(`{}`)); code != http.StatusNotFound {
		t.Errorf("unknown config kind: %d", code)
	}
	call(t, srv, "PUT", "/api/v1/config/screen/"+d1, "", []byte(`{"v":1,"mode":"scene","scene":"s1"}`))
	e.stored(d1, 5)

	e.waitFor("the config over HTTP", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/config/scene/s1", "", nil)
		return strings.Contains(body, `"red.png"`)
	})
	e.waitFor("the screen state over HTTP", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/screens/"+d1, "", nil)
		return strings.Contains(body, `"playback":"stored"`)
	})

	if code, body := call(t, srv, "POST", "/api/v1/screens/"+d1+"/cmd/brightness", "", []byte("30")); code != http.StatusOK {
		t.Fatalf("brightness: %d %s", code, body)
	}
	e.waitFor("brightness 30", func() bool { return e.displays[d1].Brightness() == 30 })
	if code, _ := call(t, srv, "POST", "/api/v1/screens/"+d1+"/cmd/wobble", "", []byte("1")); code != http.StatusBadRequest {
		t.Errorf("unknown command: %d", code)
	}

	_, body := call(t, srv, "GET", "/api/v1/devices", "", nil)
	var devices []deviceView
	if json.Unmarshal([]byte(body), &devices); len(devices) != 2 || devices[0].ID != d1 || !devices[0].Status.Connected || devices[0].Size != 32 {
		t.Errorf("devices: %s", body)
	}

	if code, _ := call(t, srv, "DELETE", "/api/v1/config/scene/s1", "", nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	e.waitFor("the deleted config gone", func() bool {
		code, _ := call(t, srv, "GET", "/api/v1/config/scene/s1", "", nil)
		return code == http.StatusNotFound
	})
}

func TestHTTPAssetsAndDraw(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")

	// an uploaded image in a scene
	code, body := call(t, srv, "POST", "/api/v1/assets", "image/png", testpattern.Solid(32, testpattern.Blue))
	if code != http.StatusCreated {
		t.Fatalf("upload: %d %s", code, body)
	}
	var up struct{ ID, URL string }
	json.Unmarshal([]byte(body), &up)
	if code, _ := call(t, srv, "GET", "/api/v1/assets/"+up.ID, "", nil); code != http.StatusOK {
		t.Errorf("get asset: %d", code)
	}
	call(t, srv, "PUT", "/api/v1/config/scene/up", "", []byte(`{"v":1,"items":[{"type":"image","url":"`+up.URL+`","duration":"5s"}]}`))
	call(t, srv, "PUT", "/api/v1/config/screen/"+d1, "", []byte(`{"v":1,"mode":"scene","scene":"up"}`))
	if got := colorOf(t, e.stored(d1, 5)[0], 3, 3); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("uploaded image shows %v, want blue", got)
	}
	// the picture with LED gaps, of an asset URL and of a body
	if code, body := call(t, srv, "GET", "/api/v1/grid?url="+up.URL, "", nil); code != http.StatusOK || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("grid of the asset: %d %.40q", code, body)
	}
	if code, body := call(t, srv, "POST", "/api/v1/grid", "image/png", testpattern.Solid(8, testpattern.Blue)); code != http.StatusOK || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("grid of a body: %d %.40q", code, body)
	}
	if code, _ := call(t, srv, "POST", "/api/v1/assets", "image/png", []byte("no image")); code != http.StatusBadRequest {
		t.Errorf("upload of something else: %d", code)
	}

	// drawing an image body and JSON operations
	call(t, srv, "PUT", "/api/v1/config/screen/"+d2, "", []byte(`{"v":1,"mode":"interactive"}`))
	e.waitFor("interactive", func() bool { return e.state(d2)["mode"] == "interactive" })
	code, body = call(t, srv, "POST", "/api/v1/screens/"+d2+"/draw?layer=bg", "image/png", testpattern.Solid(32, testpattern.Red))
	if code != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("draw image: %d %s", code, body)
	}
	code, body = call(t, srv, "POST", "/api/v1/screens/"+d2+"/draw", "application/json",
		[]byte(`[{"id":"dot","layer":"fg","op":"pixel","x":0,"y":0,"color":"blue"},{"id":"bad","op":"wobble"}]`))
	if code != http.StatusBadRequest || !strings.Contains(body, `"id":"dot","ok":true`) || !strings.Contains(body, `"id":"bad","ok":false`) {
		t.Errorf("draw: %d %s", code, body)
	}
	e.waitFor("the drawing on the display", func() bool {
		u, ok := e.displays[d2].Slots()[idm.IndexShowNow]
		return ok && colorOf(t, u, 0, 0) == color.RGBA{0, 0, 255, 255} && colorOf(t, u, 5, 5) == color.RGBA{255, 0, 0, 255}
	})

	code, body = call(t, srv, "POST", "/api/v1/screens/"+d1+"/draw", "", []byte(`{"op":"fill"}`))
	if code != http.StatusBadRequest || !strings.Contains(body, "not in interactive mode") {
		t.Errorf("draw on a scene screen: %d %s", code, body)
	}
}

func TestHTTPToken(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "secret")
	if code, _ := call(t, srv, "GET", "/api/v1/devices", "", nil); code != http.StatusUnauthorized {
		t.Errorf("without token: %d", code)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/v1/devices", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("with token: %d", resp.StatusCode)
	}
}

func TestHTTPPreviewAndUI(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "secret")
	auth := func(method, path, contentType string, body []byte) (int, string, http.Header) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out), resp.Header
	}

	// the web interface needs no token, the API does
	if code, body := call(t, srv, "GET", "/", "", nil); code != http.StatusOK || !strings.Contains(body, "app.js") {
		t.Errorf("web interface: %d", code)
	}
	if code, _ := call(t, srv, "GET", "/api/v1/info", "", nil); code != http.StatusUnauthorized {
		t.Errorf("info without token: %d", code)
	}
	if code, body, _ := auth("GET", "/api/v1/info", "", nil); code != http.StatusOK || !strings.Contains(body, `"zigzag-left"`) {
		t.Errorf("info: %d %s", code, body)
	}

	// a scene that is not saved yet
	code, body, hdr := auth("POST", "/api/v1/preview?size=16x8", "application/json",
		[]byte(`{"v":1,"items":[{"type":"canvas","duration":"5s","layers":[{"op":"fill","color":"red"}]},{"type":"transition","effect":"fade"},{"type":"canvas","layers":[{"op":"fill","color":"blue"}]}]}`))
	if code != http.StatusOK || hdr.Get("Content-Type") != "image/gif" {
		t.Fatalf("preview: %d %s", code, body)
	}
	g, err := gif.DecodeAll(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if b := g.Image[0].Bounds(); b.Dx() != 16 || b.Dy() != 8 || len(g.Image) < 3 {
		t.Errorf("preview: %v, %d frames", b, len(g.Image))
	}
	if r, _, _, _ := g.Image[0].At(1, 1).RGBA(); r>>8 != 255 {
		t.Error("the first frame is not red: no colour correction in previews")
	}
	if hdr.Get("X-Colors") == "" || hdr.Get("X-Preview-Seed") == "" || hdr.Get("X-Preview-Time") == "" {
		t.Errorf("preview headers: %v", hdr)
	}

	// the same seed and time make the same preview, in other formats too
	// (a random transition, a clock)
	random := []byte(`{"v":1,"items":[{"type":"canvas","duration":"1s","layers":[{"op":"text","text":"{{time:15:04:05.000}}","x":0,"y":0}]},{"type":"transition","effect":"random"},{"type":"canvas","duration":"1s","layers":[{"op":"fill","gradient":["red","blue"],"angle":30}]}]}`)
	_, first, h1 := auth("POST", "/api/v1/preview", "application/json", random)
	again := "/api/v1/preview?seed=" + h1.Get("X-Preview-Seed") + "&at=" + h1.Get("X-Preview-Time")
	if _, second, _ := auth("POST", again, "application/json", random); second != first {
		t.Error("the same seed and time made another preview")
	}
	if code, body, h := auth("POST", again+"&format=apng&grid=1", "application/json", random); code != http.StatusOK || h.Get("Content-Type") != "image/apng" || !strings.Contains(body, "acTL") {
		t.Errorf("apng grid: %d %s", code, h.Get("Content-Type"))
	} else if n, _ := strconv.Atoi(h.Get("X-Colors")); n < 100 {
		t.Errorf("a gradient and a fade: %d colours", n)
	}
	if code, _, h := auth("POST", again+"&format=webp", "application/json", random); code != http.StatusOK || h.Get("Content-Type") != "image/webp" {
		t.Errorf("webp: %d %s", code, h.Get("Content-Type"))
	}
	if code, _, _ := auth("POST", again+"&format=bmp", "application/json", random); code != http.StatusBadRequest {
		t.Errorf("unknown format: %d", code)
	}
	if code, body, _ := auth("POST", "/api/v1/preview", "", []byte(`{"v":1,"items":[{"type":"image"}]}`)); code != http.StatusUnprocessableEntity || !strings.Contains(body, "item 1") {
		t.Errorf("broken scene: %d %s", code, body)
	}

	// what a screen shows
	auth("PUT", "/api/v1/config/screen/"+d2, "", []byte(`{"v":1,"mode":"interactive"}`))
	e.waitFor("interactive", func() bool { return e.state(d2)["mode"] == "interactive" })
	auth("POST", "/api/v1/screens/"+d2+"/draw", "", []byte(`{"op":"fill","color":"#00ff00"}`))
	e.waitFor("the drawing in the preview", func() bool {
		code, body, _ := auth("GET", "/api/v1/screens/"+d2+"/preview", "", nil)
		g, err := gif.DecodeAll(strings.NewReader(body))
		if code != http.StatusOK || err != nil {
			return false
		}
		_, gr, _, _ := g.Image[0].At(3, 3).RGBA()
		return gr>>8 == 255
	})
	up := testpattern.GIF(8, 4, 1)
	_, body, _ = auth("POST", "/api/v1/assets", "image/gif", up)
	var a struct{ URL string }
	json.Unmarshal([]byte(body), &a)
	if code, body, _ := auth("GET", "/api/v1/media?url="+a.URL, "", nil); code != http.StatusOK || !strings.Contains(body, `"frames":4`) || !strings.Contains(body, `"duration_ms":`) {
		t.Errorf("media: %d %s", code, body)
	}
	if code, _, _ := auth("GET", "/api/v1/screens/nothing/preview", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown screen: %d", code)
	}
}

func TestHTTPAssetMeta(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	code, body := call(t, srv, "POST", "/api/v1/assets?name=blue.png", "image/png", testpattern.Solid(8, testpattern.Blue))
	if code != http.StatusCreated || !strings.Contains(body, `"name":"blue.png"`) || !strings.Contains(body, `"width":8`) {
		t.Fatalf("upload: %d %s", code, body)
	}
	var up struct{ ID, URL string }
	json.Unmarshal([]byte(body), &up)
	if _, body := call(t, srv, "GET", "/api/v1/assets", "", nil); !strings.Contains(body, `"used":false`) {
		t.Errorf("unused asset: %s", body)
	}
	call(t, srv, "PUT", "/api/v1/config/scene/s", "", []byte(`{"v":1,"items":[{"type":"image","url":"`+up.URL+`"}]}`))
	e.waitFor("the asset in use", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/assets", "", nil)
		return strings.Contains(body, `"used":true`)
	})
	if code, body := call(t, srv, "PUT", "/api/v1/assets/"+up.ID+"/name", "text/plain", []byte("sky")); code != http.StatusOK || !strings.Contains(body, `"name":"sky"`) {
		t.Errorf("rename: %d %s", code, body)
	}
}

func TestCalibration(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	call(t, srv, "PUT", "/api/v1/config/scene/s1", "", []byte(`{"v":1,"items":[{"type":"image","url":"red.png","duration":"5s"}]}`))
	call(t, srv, "PUT", "/api/v1/config/screen/"+d1, "", []byte(`{"v":1,"mode":"scene","scene":"s1"}`))
	e.stored(d1, 5)
	uploads := len(e.displays[d1].Uploads())

	// the test card with the values being tried, white in the top left
	if code, body := call(t, srv, "POST", "/api/v1/devices/"+d1+"/calibrate", "", []byte(`{"white_balance":[255,128,0],"gamma":1}`)); code != http.StatusOK {
		t.Fatalf("calibrate: %d %s", code, body)
	}
	shown := e.displays[d1].Slots()[idm.IndexShowNow]
	if got := colorOf(t, shown, 0, 0); got != (color.RGBA{255, 128, 0, 255}) {
		t.Errorf("white shows as %v, want 255,128,0", got)
	}
	// the screen pauses: a new scene is not stored meanwhile
	call(t, srv, "PUT", "/api/v1/config/scene/s1", "", []byte(`{"v":1,"items":[{"type":"image","url":"red.png","duration":"10s"}]}`))
	time.Sleep(100 * time.Millisecond)
	if n := len(e.displays[d1].Uploads()); n != uploads+1 {
		t.Errorf("%d uploads during calibration, want only the test card", n-uploads)
	}

	// done: the screen takes over again
	if code, _ := call(t, srv, "DELETE", "/api/v1/devices/"+d1+"/calibrate", "", nil); code != http.StatusNoContent {
		t.Errorf("end: %d", code)
	}
	e.stored(d1, 10)
	if code, _ := call(t, srv, "DELETE", "/api/v1/devices/"+d1+"/calibrate", "", nil); code != http.StatusNotFound {
		t.Errorf("end twice: %d", code)
	}

	// a saved white balance applies to what the display stores
	call(t, srv, "PUT", "/api/v1/config/device/"+d1, "", []byte(`{"v":1,"white_balance":[128,255,255],"gamma":1}`))
	e.waitFor("the corrected red", func() bool {
		u, ok := e.displays[d1].Slots()[0]
		return ok && colorOf(t, u, 3, 3) == color.RGBA{128, 0, 0, 255}
	})
}

func TestCalibrationEndsByItself(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	old := calibrateIdle
	calibrateIdle = 50 * time.Millisecond
	defer func() { calibrateIdle = old }()
	call(t, srv, "PUT", "/api/v1/config/screen/"+d1, "", []byte(`{"v":1,"mode":"interactive"}`))
	e.waitFor("interactive", func() bool { return e.state(d1)["mode"] == "interactive" })
	call(t, srv, "POST", "/api/v1/devices/"+d1+"/calibrate", "", []byte(`{"white_balance":[255,255,255]}`))
	e.waitFor("the calibration to end", func() bool { return !e.j.calibrating(d1) })
}

func TestHTTPRelays(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	e.b.Publish("pixmq/relay/test/status", true, []byte(`{"v":1,"online":true,"version":"v9","adapter":"AA:BB"}`))
	e.b.Publish("pixmq/relay/far/status", true, []byte(`{"v":1,"online":false}`))
	e.b.Publish("pixmq/device/"+d1+"/seen/far", true, []byte(`{"v":1,"rssi":-80,"at":"2026-12-04T10:00:00Z"}`))
	var relays []struct {
		ID, Version string
		Online      bool
		Displays    []struct{ ID string }
		Sees        []struct {
			ID     string
			RSSI   int
			HeldBy string `json:"held_by"`
		}
	}
	e.waitFor("both relays", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/relays", "", nil)
		relays = nil
		json.Unmarshal([]byte(body), &relays)
		return len(relays) == 2 && len(relays[0].Sees) == 1
	})
	far, local := relays[0], relays[1]
	if far.ID != "far" || far.Online || far.Sees[0].ID != d1 || far.Sees[0].RSSI != -80 || far.Sees[0].HeldBy != "test" {
		t.Errorf("far: %+v", far)
	}
	if local.ID != "test" || !local.Online || local.Version != "v9" || len(local.Displays) != 2 {
		t.Errorf("test: %+v", local)
	}

	// forgetting: only offline relays, and their seen reports go too
	if code, _ := call(t, srv, "DELETE", "/api/v1/relays/test", "", nil); code != http.StatusConflict {
		t.Errorf("forgot an online relay: %d", code)
	}
	if code, body := call(t, srv, "DELETE", "/api/v1/relays/far", "", nil); code != http.StatusNoContent {
		t.Fatalf("forget: %d %s", code, body)
	}
	e.waitFor("far forgotten", func() bool {
		_, body := call(t, srv, "GET", "/api/v1/relays", "", nil)
		return !strings.Contains(body, `"far"`)
	})
	if e.b.Retained("pixmq/relay/far/status") != nil || e.b.Retained("pixmq/device/"+d1+"/seen/far") != nil {
		t.Error("retained topics of the forgotten relay are left")
	}
	if code, _ := call(t, srv, "DELETE", "/api/v1/relays/nobody", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown relay: %d", code)
	}
}

func TestHTTPReconnect(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	var asked atomic.Int32
	e.b.Subscribe("pixmq/device/"+d1+"/reconnect", func(string, []byte) { asked.Add(1) })
	if code, _ := call(t, srv, "POST", "/api/v1/devices/"+d1+"/reconnect", "", nil); code != http.StatusConflict {
		t.Errorf("reconnect of a connected display: %d", code)
	}
	e.displays[d1].Disconnect()
	e.waitFor("disconnected", func() bool { return !e.j.bus.Device(d1).Connected() })
	if code, body := call(t, srv, "POST", "/api/v1/devices/"+d1+"/reconnect", "", nil); code != http.StatusAccepted {
		t.Fatalf("reconnect: %d %s", code, body)
	}
	e.waitFor("the request to the relays", func() bool { return asked.Load() == 1 })
	if code, _ := call(t, srv, "POST", "/api/v1/devices/idm-000000/reconnect", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown display: %d", code)
	}
}
