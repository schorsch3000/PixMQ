package juggler

import (
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
