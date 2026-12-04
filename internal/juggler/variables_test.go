package juggler

import (
	"encoding/json"
	"hash/crc32"
	"net/http"
	"strings"
	"testing"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

func TestVariables(t *testing.T) {
	e := start(t)
	srv := startHTTP(t, e, "")
	value := func(name string) (string, string) {
		_, body := call(t, srv, "GET", "/api/v1/variables/"+name, "", nil)
		var v struct{ Value, Source, Error string }
		json.Unmarshal([]byte(body), &v)
		return v.Value, v.Source + v.Error
	}

	// a screen that shows a variable plays live and redraws when it changes
	e.config("config/scene/temp", `{"v":1,"items":[{"type":"canvas","layers":[{"op":"text","text":"{{var:temp|%.0f}}","x":0,"y":0}]}]}`)
	e.config("config/screen/"+d1, `{"v":1,"mode":"scene","scene":"temp"}`)
	shown := func() uint32 {
		u, ok := e.displays[d1].Slots()[idm.IndexShowNow]
		if !ok {
			return 0
		}
		return crc32.ChecksumIEEE(u.Data)
	}
	e.waitFor("the scene shown live", func() bool { return shown() != 0 })
	unset := shown()

	// set with a command
	e.b.Publish("pixmq/variable/temp/set", false, []byte("21.4"))
	e.waitFor("the value", func() bool { v, _ := value("temp"); return v == "21.4" })
	e.waitFor("the new picture", func() bool { return shown() != unset })
	if !strings.Contains(string(e.b.Retained("pixmq/variable/temp")), `"value":"21.4"`) {
		t.Errorf("value not kept: %s", e.b.Retained("pixmq/variable/temp"))
	}
	withValue := shown()

	// set over HTTP
	if code, body := call(t, srv, "PUT", "/api/v1/variables/temp", "text/plain", []byte("25")); code != http.StatusOK || !strings.Contains(body, `"source":"http"`) {
		t.Fatalf("set: %d %s", code, body)
	}
	e.waitFor("the picture with 25", func() bool { return shown() != withValue && shown() != unset })

	// bound to a topic, JSON and YAML
	e.config("config/variable/outside", `{"v":1,"topic":"sensors/+/state","query":".temperature"}`)
	e.waitFor("the binding", func() bool {
		e.j.mu.Lock()
		defer e.j.mu.Unlock()
		return e.j.boundTopics["sensors/+/state"]
	})
	e.b.Publish("sensors/garden/state", false, []byte(`{"temperature": -3.5, "humidity": 80}`))
	e.waitFor("the JSON value", func() bool { v, _ := value("outside"); return v == "-3.5" })
	if _, src := value("outside"); src != "sensors/garden/state" {
		t.Errorf("source %q", src)
	}
	e.b.Publish("sensors/garden/state", false, []byte("temperature: 4\nhumidity: 70\n"))
	e.waitFor("the YAML value", func() bool { v, _ := value("outside"); return v == "4" })
	e.b.Publish("sensors/garden/state", false, []byte(`{"humidity": 60}`))
	e.waitFor("the error", func() bool { _, s := value("outside"); return strings.Contains(s, "no key") })
	if v, _ := value("outside"); v != "4" {
		t.Errorf("a broken message changed the value to %q", v)
	}

	// trying a query
	code, body := call(t, srv, "POST", "/api/v1/query", "", []byte(`{"payload":"a:\n  b: [1, 2]","query":".a.b[1]"}`))
	if code != http.StatusOK || !strings.Contains(body, `"value":"2"`) {
		t.Errorf("query: %d %s", code, body)
	}
	if code, _ := call(t, srv, "PUT", "/api/v1/config/variable/bad", "", []byte(`{"v":1,"query":".x"}`)); code != http.StatusBadRequest {
		t.Errorf("a query without a topic was accepted: %d", code)
	}

	// values survive a restart
	e.restartJuggler()
	e.waitFor("the value after a restart", func() bool { v, ok := e.j.variable("temp"); return ok && v == "25" })

	if code, _ := call(t, srv, "DELETE", "/api/v1/variables/temp", "", nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
}
