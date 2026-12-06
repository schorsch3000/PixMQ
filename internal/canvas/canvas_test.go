package canvas

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func fetch(_ context.Context, url string) ([]byte, error) {
	switch url {
	case "red.png":
		return testpattern.Solid(4, testpattern.Red), nil
	case "blink.gif": // green 500 ms, black 500 ms
		return testpattern.BlinkGIF(4, testpattern.Green, testpattern.Black), nil
	}
	return nil, fmt.Errorf("not found: %s", url)
}

func apply(t *testing.T, c *Canvas, doc string) {
	t.Helper()
	ops, err := ParseOps([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if err := c.Apply(context.Background(), op, fetch); err != nil {
			t.Fatalf("%s: %v", op.Op, err)
		}
	}
}

func at(c *Canvas, frame, x, y int) color.RGBA {
	return c.Compose().Frames[frame].Image.RGBAAt(x, y)
}

func TestLayers(t *testing.T) {
	c := New(8, 8)
	apply(t, c, `[
		{"layer":"bg","op":"fill","color":"#00f"},
		{"layer":"fg","op":"rect","rect":[2,2,4,4],"fill":true,"color":"red"},
		{"layer":"fg","op":"pixel","x":0,"y":0,"color":"#ffffff","alpha":0.5}]`)
	if got := at(c, 0, 3, 3); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("rect: %v", got)
	}
	if got := at(c, 0, 7, 7); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("background: %v", got)
	}
	if got := at(c, 0, 0, 0); got.R < 120 || got.R > 135 || got.B < 250 {
		t.Errorf("half transparent white over blue: %v", got)
	}

	// updating the background keeps the foreground on top
	apply(t, c, `{"layer":"bg","op":"fill","color":"green"}`)
	if got := at(c, 0, 3, 3); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("rect after background update: %v", got)
	}
	apply(t, c, `{"layer":"fg","op":"remove"}`)
	if got := at(c, 0, 3, 3); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("after remove: %v", got)
	}
	if names := c.Layers(); len(names) != 1 || names[0] != "bg" {
		t.Errorf("layers %v", names)
	}
}

func TestShapesAndText(t *testing.T) {
	c := New(32, 32)
	apply(t, c, `[
		{"op":"line","x":0,"y":31,"x2":31,"y2":0},
		{"op":"circle","x":16,"y":16,"r":5,"color":"yellow"},
		{"layer":"t","op":"text","text":"12:45","rect":[0,0,32,7],"align":"center","color":"cyan"}]`)
	if got := at(c, 0, 31, 0); got != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("line end: %v", got)
	}
	if got := at(c, 0, 21, 16); got != (color.RGBA{255, 255, 0, 255}) {
		t.Errorf("circle edge: %v", got)
	}
	if got := at(c, 0, 14, 14); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("circle inside: %v", got)
	}
	// "12:45" is 3+1+3+1+1+1+3+1+3 = 17 pixels wide, centred: starts at 7,
	// the top row of "1" is ".#."
	if got := at(c, 0, 8, 1); got != (color.RGBA{0, 255, 255, 255}) {
		t.Errorf("text: %v", got)
	}
	small, _ := fontFor("small", false)
	if w := small.Width("12:45"); w != 17 {
		t.Errorf("text width %d", w)
	}
}

func TestFonts(t *testing.T) {
	list := Fonts()
	if len(list) < 15 || list[0].Name != "small" || list[len(list)-1].Name != "10x20" {
		t.Fatalf("fonts: %+v", list)
	}
	for _, info := range list {
		for _, variable := range []bool{false, true} {
			f, ok := fontFor(info.Name, variable)
			if !ok {
				t.Fatalf("%s not found", info.Name)
			}
			// every font has the German umlauts and ß, different from "?"
			for _, r := range "ÄÖÜäöüß" {
				img := image.NewRGBA(image.Rect(0, 0, 40, 40))
				f.Draw(img, 0, 0, string(r), color.White)
				q := image.NewRGBA(img.Rect)
				f.Draw(q, 0, 0, "?", color.White)
				if string(img.Pix) == string(q.Pix) {
					t.Errorf("%s (variable %v): %c is missing", info.Name, variable, r)
				}
			}
		}
		if info.Name != "small" && info.Height != func() int { f, _ := fontFor(info.Name, false); return f.Height() }() {
			t.Errorf("%s: height", info.Name)
		}
	}
	fixed, _ := fontFor("5x7", false)
	variable, _ := fontFor("5x7", true)
	if fixed.Width("il") != 10 || variable.Width("il") >= fixed.Width("il") {
		t.Errorf("5x7 \"il\": fixed %d, variable %d", fixed.Width("il"), variable.Width("il"))
	}
	if _, ok := fontFor("medium", false); !ok {
		t.Error("medium is gone")
	}
	if _, ok := fontFor("7x13b", false); !ok {
		t.Error("names are case-insensitive")
	}
}

func TestAnimatedLayer(t *testing.T) {
	c := New(4, 4)
	apply(t, c, `[
		{"layer":"anim","op":"image","url":"blink.gif"},
		{"layer":"top","op":"pixel","x":0,"y":0,"color":"red"}]`)
	m := c.Compose()
	if len(m.Frames) != 2 || m.Duration() != time.Second {
		t.Fatalf("%d frames, %v", len(m.Frames), m.Duration())
	}
	if got := m.Frames[0].Image.RGBAAt(2, 2); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("frame 1: %v", got)
	}
	if got := m.Frames[1].Image.RGBAAt(2, 2); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("frame 2: %v", got)
	}
	for i, f := range m.Frames {
		if got := f.Image.RGBAAt(0, 0); got != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("frame %d: static layer missing: %v", i+1, got)
		}
	}

	apply(t, c, `{"layer":"anim","op":"clear"}`)
	if n := len(c.Compose().Frames); n != 1 {
		t.Errorf("after clear: %d frames", n)
	}
}

func TestErrors(t *testing.T) {
	c := New(8, 8)
	for _, doc := range []string{
		`{"op":"wobble"}`,
		`{"op":"fill","color":"#12"}`,
		`{"op":"rect","rect":[1,2]}`,
		`{"op":"text","text":"x","font":"huge"}`,
		`{"op":"image","url":"missing.png"}`,
	} {
		ops, _ := ParseOps([]byte(doc))
		if err := c.Apply(context.Background(), ops[0], fetch); err == nil {
			t.Errorf("%s: no error", doc)
		}
	}
}

func TestGradientAndPattern(t *testing.T) {
	c := New(8, 8)
	apply(t, c, `{"layer":"g","op":"rect","rect":[0,0,8,4],"fill":true,"gradient":["red","blue"]}`)
	if got := at(c, 0, 0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("gradient start %v, want red", got)
	}
	if got := at(c, 0, 7, 0); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("gradient end %v, want blue", got)
	}
	if got := at(c, 0, 3, 2); got.R < 100 || got.B < 100 {
		t.Errorf("gradient middle %v, want a mix", got)
	}
	if got := at(c, 0, 3, 6); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("outside the rect %v, want black", got)
	}

	// a vertical gradient spans the drawn text, not the canvas
	c = New(32, 8)
	apply(t, c, `{"op":"text","text":"8","x":0,"y":0,"gradient":["#f00","#00f"],"direction":"vertical"}`)
	if got := at(c, 0, 0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("text top %v, want red", got)
	}
	if got := at(c, 0, 0, 4); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("text bottom %v, want blue", got)
	}
	if got := at(c, 0, 1, 1); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("inside the 8 %v, want black", got)
	}

	// angles in degrees: 90 runs top to bottom, 180 right to left, 45
	// from the top left corner to the bottom right one
	for _, tc := range []struct {
		angle              string
		red, blue, between [2]int
	}{
		{"90", [2]int{3, 0}, [2]int{3, 7}, [2]int{3, 3}},
		{"180", [2]int{7, 3}, [2]int{0, 3}, [2]int{4, 3}},
		{"45", [2]int{0, 0}, [2]int{7, 7}, [2]int{7, 0}},
		{"-90", [2]int{3, 7}, [2]int{3, 0}, [2]int{3, 4}},
	} {
		c = New(8, 8)
		apply(t, c, `{"op":"fill","gradient":["red","blue"],"angle":`+tc.angle+`}`)
		if got := at(c, 0, tc.red[0], tc.red[1]); got != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("angle %s: %v at %v, want red", tc.angle, got, tc.red)
		}
		if got := at(c, 0, tc.blue[0], tc.blue[1]); got != (color.RGBA{0, 0, 255, 255}) {
			t.Errorf("angle %s: %v at %v, want blue", tc.angle, got, tc.blue)
		}
		if got := at(c, 0, tc.between[0], tc.between[1]); got.R < 100 || got.B < 100 {
			t.Errorf("angle %s: %v at %v, want a mix", tc.angle, got, tc.between)
		}
	}

	// an animated pattern animates the text
	c = New(8, 8)
	apply(t, c, `{"op":"rect","rect":[2,2,4,4],"fill":true,"pattern":"blink.gif"}`)
	m := c.Compose()
	if len(m.Frames) != 2 {
		t.Fatalf("%d frames, want the 2 of the pattern", len(m.Frames))
	}
	if got := m.Frames[0].Image.RGBAAt(3, 3); got != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("pattern frame 1 %v, want green", got)
	}
	if got := m.Frames[0].Image.RGBAAt(0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("outside the pattern %v", got)
	}

	for _, doc := range []string{
		`{"op":"fill","gradient":["red"]}`,
		`{"op":"fill","gradient":["red","blue"],"direction":"sideways"}`,
		`{"op":"fill","gradient":["red","blue"],"direction":"vertical","angle":30}`,
		`{"op":"fill","gradient":["red","blue"],"pattern":"red.png"}`,
	} {
		ops, _ := ParseOps([]byte(doc))
		if err := c.Apply(context.Background(), ops[0], fetch); err == nil {
			t.Errorf("%s: no error", doc)
		}
	}
}
