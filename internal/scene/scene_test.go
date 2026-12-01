package scene

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"pixmq/internal/idm"
	"pixmq/internal/testpattern"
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

func TestCompileStored(t *testing.T) {
	s, err := Parse([]byte(`{"v":1,"name":"Test","items":[
		{"type":"image","url":"still.png","duration":"30s"},
		{"type":"image","url":"still.png"},
		{"type":"animation","url":"anim.gif","loops":3},
		{"type":"animation","url":"anim.gif","duration":"5s","fit":"cover"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	stored, err := CompileStored(context.Background(), s, Target{Width: 32, Height: 32, Rotation: 90}, fetch)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind    byte
		seconds uint16
	}{{idm.TypeImage, 30}, {idm.TypeImage, 10}, {idm.TypeGIF, 5}, {idm.TypeGIF, 5}}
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
		"type":           `{"v":1,"items":[{"type":"canvas"}]}`,
		"too many":       `{"v":1,"items":[` + repeat(`{"type":"image","url":"still.png"}`, 13) + `]}`,
	} {
		s, err := Parse([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := CompileStored(context.Background(), s, Target{Width: 32, Height: 32}, fetch); !errors.Is(err, ErrNotStorable) {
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
