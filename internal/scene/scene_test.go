package scene

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func fetch(_ context.Context, url string) ([]byte, error) {
	switch url {
	case "still.png":
		return testpattern.PNG(testpattern.Pattern(16, 1)), nil
	case "anim.gif":
		return testpattern.GIF(16, 15, 1), nil // 15 frames of 100 ms
	}
	return nil, fmt.Errorf("not found: %s", url)
}

// Stills are stored as GIFs with one frame (see compileItem).
func TestCompileStored(t *testing.T) {
	s, err := Parse([]byte(`{"v":1,"name":"Test","items":[
		{"type":"image","url":"still.png","duration":"30s"},
		{"type":"image","url":"still.png"},
		{"type":"animation","url":"anim.gif","loops":3},
		{"type":"animation","url":"anim.gif","duration":"5s","fit":"cover"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := CompileStored(context.Background(), s.Items, Target{Width: 32, Height: 32, Rotation: 90}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind    byte
		seconds uint16
	}{{idm.TypeGIF, 30}, {idm.TypeGIF, 10}, {idm.TypeGIF, 5}, {idm.TypeGIF, 5}}
	for i, w := range want {
		got := stored.Items[i]
		if got.Type != w.kind || got.Seconds != w.seconds || len(got.Data) == 0 {
			t.Errorf("item %d: type %d, %d s, %d bytes; want type %d, %d s", i+1, got.Type, got.Seconds, len(got.Data), w.kind, w.seconds)
		}
	}
}

func TestNotStorable(t *testing.T) {
	for name, doc := range map[string]string{
		"not a multiple": `{"v":1,"items":[{"type":"image","url":"still.png","duration":"7s"}]}`,
		"short":          `{"v":1,"items":[{"type":"image","url":"still.png","duration":"3s"}]}`,
		"clock":          `{"v":1,"items":[{"type":"canvas","duration":"5s","layers":[{"op":"text","text":"{{time:15:04}}"}]}]}`,
		"too many":       `{"v":1,"items":[` + repeat(`{"type":"image","url":"still.png"}`, 13) + `]}`,
	} {
		s, err := Parse([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := CompileStored(context.Background(), s.Items, Target{Width: 32, Height: 32}, fetch); !errors.Is(err, ErrNotStorable) {
			t.Errorf("%s: got %v, want ErrNotStorable", name, err)
		}
	}
}

func repeat(item string, n int) string {
	out := item
	for i := 1; i < n; i++ {
		out += "," + item
	}
	return out
}

func TestPlaceholders(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 5, 7, 0, time.UTC)
	for text, want := range map[string]string{
		"{{time:15:04}}":                            "09:05",
		"it is {{time:15:04:05}}!":                  "it is 09:05:07!",
		"{{countdown:2026-12-01T10:06:08Z}}":        "01:01:01",
		"{{countdown:2026-12-24T18:00:00Z}}":        "23d 08h",
		"{{countdown:2026-12-24T18:00:00Z|%H:%m}}":  "560:54",
		"{{countdown:2026-12-01T10:06:08Z|%Ss %%}}": "3661s %",
		"{{countdown:2026-11-01T00:00:00Z}}":        "00:00:00",
		"{{countdown:tomorrow}}":                    "?",
		"plain":                                     "plain",
		"{{var:temp}}°":                             "21.456°",
		"{{var: temp |%.1f °C}}":                    "21.5 °C",
		"{{var:temp|%d}}":                           "21",
		"{{var:door|door %s}}":                      "door open",
		"{{var:door|%.1f}}":                         "open",
		"{{var:temp|100%%}}":                        "21.456",
		"{{var:missing}}":                           "?",
	} {
		vars := func(name string) (string, bool) {
			v, ok := map[string]string{"temp": "21.456", "door": "open"}[name]
			return v, ok
		}
		if got := Expand(text, now, vars); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestResolveAndCanvas(t *testing.T) {
	scenes := map[string]*Scene{
		"inner": {V: 1, Items: []Item{{Type: "image", URL: "still.png", Duration: "5s"}}},
		"loop":  {V: 1, Items: []Item{{Type: "scene", Ref: "loop"}}},
	}
	lookup := func(id string) *Scene { return scenes[id] }
	outer := &Scene{V: 1, Items: []Item{
		{Type: "canvas", Duration: "5s", Layers: []canvas.Op{{Op: "text", Text: "HI"}}},
		{Type: "scene", Ref: "inner"},
	}}
	items, err := Resolve(outer, lookup)
	if err != nil || len(items) != 2 || items[1].URL != "still.png" {
		t.Fatalf("resolve: %+v %v", items, err)
	}
	if _, err := Resolve(scenes["loop"], lookup); err == nil {
		t.Error("a scene including itself was accepted")
	}

	// a static canvas is stored, a clock is live
	if _, err := CompileStored(context.Background(), items, Target{Width: 32, Height: 32}, fetch); err != nil {
		t.Errorf("static canvas: %v", err)
	}
	clock := []Item{{Type: "canvas", Duration: "5s", Layers: []canvas.Op{{Op: "text", Text: "{{time:15:04}}"}}}}
	if _, err := CompileStored(context.Background(), clock, Target{Width: 32, Height: 32}, fetch); !errors.Is(err, ErrNotStorable) {
		t.Errorf("clock: got %v, want ErrNotStorable", err)
	}
}

func TestResolveDisabled(t *testing.T) {
	scenes := map[string]*Scene{"inner": {V: 1, Items: []Item{{Type: "image", URL: "inner.png"}}}}
	lookup := func(id string) *Scene { return scenes[id] }
	s := &Scene{V: 1, Items: []Item{
		{Type: "image", URL: "off.png", Disabled: true},
		{Type: "scene", Ref: "inner", Disabled: true},
		{Type: "transition", Effect: "fade", Disabled: true},
		{Type: "canvas", Layers: []canvas.Op{{Op: "fill"}, {Op: "text", Text: "{{time:15:04}}", Disabled: true}}},
	}}
	items, err := Resolve(s, lookup)
	if err != nil || len(items) != 1 || items[0].Type != "canvas" || items[0].Transition != nil {
		t.Fatalf("resolve: %+v %v", items, err)
	}
	if len(items[0].Layers) != 1 || items[0].Dynamic() {
		t.Errorf("disabled operation kept: %+v", items[0].Layers)
	}
	if len(s.Items[3].Layers) != 2 {
		t.Error("Resolve changed the scene")
	}
	s.Items[3].Disabled = true
	if _, err := Resolve(s, lookup); err == nil {
		t.Error("a scene without enabled items was accepted")
	}
}

func TestTransitionItems(t *testing.T) {
	s, err := Parse([]byte(`{"v":1,"items":[
		{"type":"image","url":"still.png","duration":"5s"},
		{"type":"transition","effect":"slide-left","duration":"300ms"},
		{"type":"image","url":"still.png","duration":"10s"},
		{"type":"transition","effect":"fade"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	items, err := Resolve(s, func(string) *Scene { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[1].Transition == nil || items[1].Transition.Effect != "slide-left" ||
		items[0].Transition == nil || items[0].Transition.Effect != "fade" {
		t.Fatalf("transitions not attached: %+v", items)
	}

	stored, err := CompileStored(context.Background(), items, Target{Width: 32, Height: 32}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	// stills with a transition become GIFs: 6 slide frames + the picture,
	// the display times stay
	if got := stored.Items[1]; got.Type != idm.TypeGIF || got.Seconds != 10 {
		t.Errorf("item 2: type %d, %d s", got.Type, got.Seconds)
	}
	media, duration, err := RenderEntry(context.Background(), items[0], items[1], Target{Width: 32, Height: 32}, fetch, time.Now())
	if err != nil || len(media.Frames) != 7 || duration != 10*time.Second {
		t.Errorf("entry: %v frames, %v, %v", len(media.Frames), duration, err)
	}

	bad, _ := Parse([]byte(`{"v":1,"items":[{"type":"image","url":"still.png"},
		{"type":"transition","effect":"fade"},{"type":"transition","effect":"fade"}]}`))
	if _, err := Resolve(bad, func(string) *Scene { return nil }); err == nil {
		t.Error("two transitions in a row accepted")
	}
}

func TestRandomTransitionStable(t *testing.T) {
	s, _ := Parse([]byte(`{"v":1,"items":[
		{"type":"image","url":"still.png","duration":"5s"},
		{"type":"transition","effect":"random"},
		{"type":"image","url":"anim.gif","duration":"5s"}]}`))
	items, err := Resolve(s, func(string) *Scene { return nil })
	if err != nil {
		t.Fatal(err)
	}
	target := Target{Width: 16, Height: 16}
	a, err := CompileStored(context.Background(), items, target, fetch)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := CompileStored(context.Background(), items, target, fetch)
	if !bytes.Equal(a.Items[1].Data, b.Items[1].Data) {
		t.Error("a stored scene with a random transition compiles differently each time")
	}
	if got := items[1].WithEffect(rand.New(rand.NewPCG(1, 1))).Transition.Effect; got == "random" {
		t.Error("WithEffect did not resolve the effect")
	}
	if items[1].Transition.Effect != "random" {
		t.Error("WithEffect changed the original item")
	}
}

func TestEncodeLimited(t *testing.T) {
	media, err := Render(context.Background(), Item{Type: "animation", URL: "anim.gif"}, Target{Width: 32, Height: 32}, fetch, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	full, _ := Encode(media)
	limited, err := EncodeLimited(media, Target{MaxBytes: len(full.Data) / 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.Data) > len(full.Data)/2 || limited.Type != idm.TypeGIF {
		t.Errorf("%d bytes (type %d), want at most %d", len(limited.Data), limited.Type, len(full.Data)/2)
	}
	if d := EstimateUpload(4096); d < time.Second || d > 1300*time.Millisecond {
		t.Errorf("estimate for one chunk %v", d)
	}
}

// Names only help people: they change nothing in what the displays get.
func TestItemNamesChangeNothing(t *testing.T) {
	doc := func(name string) []Item {
		s, err := Parse([]byte(`{"v":1,"items":[{"type":"image","url":"still.png","duration":"5s"` + name + `},
			{"type":"transition","effect":"random"` + name + `},{"type":"image","url":"anim.gif","duration":"5s"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		items, err := Resolve(s, func(string) *Scene { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	target := Target{Width: 16, Height: 16}
	a, err := CompileStored(context.Background(), doc(""), target, fetch)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := CompileStored(context.Background(), doc(`,"name":"Morning sun"`), target, fetch)
	for i := range a.Items {
		if !bytes.Equal(a.Items[i].Data, b.Items[i].Data) {
			t.Errorf("item %d differs with a name", i+1)
		}
	}
}
