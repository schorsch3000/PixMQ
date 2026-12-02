package render

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func TestScaleAndRotate(t *testing.T) {
	// 4x2 image: left half red, right half blue
	src := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			c := color.RGBA{255, 0, 0, 255}
			if x >= 2 {
				c = color.RGBA{0, 0, 255, 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	m := &Media{Frames: []Frame{{Image: src}}}

	contain, err := Scale(m, 8, 8, Contain)
	if err != nil {
		t.Fatal(err)
	}
	img := contain.Frames[0].Image
	if got := img.RGBAAt(0, 0); got != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("contain: top bar %v, want black", got)
	}
	if got := img.RGBAAt(0, 3); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("contain: left %v, want red", got)
	}
	if got := img.RGBAAt(7, 4); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("contain: right %v, want blue", got)
	}

	cover, _ := Scale(m, 8, 8, Cover)
	if got := cover.Frames[0].Image.RGBAAt(0, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("cover: corner %v, want red", got)
	}

	// clockwise: the left (red) side ends up at the top
	rotated, err := Rotate(cover, 90)
	if err != nil {
		t.Fatal(err)
	}
	r := rotated.Frames[0].Image
	if got := r.RGBAAt(4, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("rotate 90: top %v, want red", got)
	}
	if got := r.RGBAAt(4, 7); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("rotate 90: bottom %v, want blue", got)
	}
	if _, err := Rotate(cover, 45); err == nil {
		t.Error("rotation 45 accepted")
	}
}

func TestGIFRoundTrip(t *testing.T) {
	m, err := Decode(testpattern.GIF(16, 8, 1))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Frames) != 8 || !m.Animated() {
		t.Fatalf("decoded %d frames", len(m.Frames))
	}
	scaled, err := Scale(m, 32, 32, Contain)
	if err != nil {
		t.Fatal(err)
	}
	data, err := EncodeGIF(scaled)
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) != 8 || g.Config.Width != 32 || g.Config.Height != 32 {
		t.Fatalf("encoded %d frames %dx%d", len(g.Image), g.Config.Width, g.Config.Height)
	}
	for i, p := range g.Image {
		if p.Bounds() != image.Rect(0, 0, 32, 32) {
			t.Errorf("frame %d: bounds %v, want full frames", i, p.Bounds())
		}
		if g.Disposal[i] != gif.DisposalBackground {
			t.Errorf("frame %d: disposal %d", i, g.Disposal[i])
		}
	}
	if d := m.Duration(); d != 8*100*time.Millisecond {
		t.Errorf("duration %v", d)
	}
}

func TestPaletteManyColours(t *testing.T) {
	// a smooth gradient with 4096 colours
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 4), uint8(y * 4), uint8((x + y) * 2), 255})
		}
	}
	frames := []*image.RGBA{img}
	pal := Palette(frames, 256)
	if len(pal) != 256 {
		t.Fatalf("palette has %d colours", len(pal))
	}
	// every pixel should find a close colour
	worst := 0
	for _, img := range frames {
		for i := 0; i < len(img.Pix); i += 4 {
			c := color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], 255}
			p := pal[pal.Index(c)].(color.RGBA)
			d := abs(int(c.R)-int(p.R)) + abs(int(c.G)-int(p.G)) + abs(int(c.B)-int(p.B))
			worst = max(worst, d)
		}
	}
	if worst > 30 {
		t.Errorf("worst colour error %d", worst)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestTiled(t *testing.T) {
	// a 2x1 picture spread over two 4x4 displays side by side
	src := image.NewRGBA(image.Rect(0, 0, 2, 1))
	src.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	src.SetRGBA(1, 0, color.RGBA{0, 0, 255, 255})
	wide, err := Scale(&Media{Frames: []Frame{{Image: src}}}, 8, 4, Contain)
	if err != nil {
		t.Fatal(err)
	}
	left := Crop(wide, image.Rect(0, 0, 4, 4)).Frames[0].Image
	right := Crop(wide, image.Rect(4, 0, 8, 4)).Frames[0].Image
	if left.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("crop bounds %v", left.Bounds())
	}
	if got := left.RGBAAt(1, 1); got != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("left display %v, want red", got)
	}
	if got := right.RGBAAt(1, 1); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("right display %v, want blue", got)
	}
}

func TestTransitions(t *testing.T) {
	solid := func(c color.RGBA) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		return img
	}
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	a, b := solid(red), solid(blue)

	for _, effect := range Effects {
		frames, err := Transition(a, b, effect, 300*time.Millisecond)
		if err != nil {
			t.Fatalf("%s: %v", effect, err)
		}
		if len(frames) != 6 {
			t.Errorf("%s: %d frames, want 6", effect, len(frames))
		}
		// every effect starts near a and ends near b
		first, last := frames[0].Image, frames[5].Image
		if first.RGBAAt(4, 4) == blue {
			t.Errorf("%s: centre already b in the first frame", effect)
		}
		if last.RGBAAt(4, 4) == red {
			t.Errorf("%s: centre still a in the last frame", effect)
		}
	}

	// slide-left, halfway (frame 3 of 5: progress 0.5): left half still a,
	// right half b
	frames, _ := Transition(a, b, "slide-left", 250*time.Millisecond)
	mid := frames[2].Image
	if got := mid.RGBAAt(0, 4); got != red {
		t.Errorf("slide-left: left %v, want red", got)
	}
	if got := mid.RGBAAt(7, 4); got != blue {
		t.Errorf("slide-left: right %v, want blue", got)
	}
	// wipe-down: the top is uncovered first
	frames, _ = Transition(a, b, "wipe-down", 250*time.Millisecond)
	if got := frames[0].Image.RGBAAt(4, 0); got != blue {
		t.Errorf("wipe-down: top %v, want blue", got)
	}
	if got := frames[0].Image.RGBAAt(4, 7); got != red {
		t.Errorf("wipe-down: bottom %v, want red", got)
	}
	// fade: halfway is the mix
	frames, _ = Transition(a, b, "fade", 50*time.Millisecond)
	if got := frames[0].Image.RGBAAt(0, 0); got.R < 120 || got.R > 135 || got.B < 120 || got.B > 135 {
		t.Errorf("fade: %v", got)
	}
	// wipe-down-right: starts in the top left corner
	frames, _ = Transition(a, b, "wipe-down-right", 250*time.Millisecond)
	if got := frames[0].Image.RGBAAt(0, 0); got != blue {
		t.Errorf("wipe-down-right: top left %v, want blue", got)
	}
	if got := frames[4].Image.RGBAAt(7, 7); got != red {
		t.Errorf("wipe-down-right: bottom right %v, want red", got)
	}
	// zigzag-right on 32 pixels: teeth of 4 pixels, so halfway the edge
	// is further right on rows at a tooth's tip than between teeth
	big := func(c color.RGBA) *image.RGBA {
		img := image.NewRGBA(image.Rect(0, 0, 32, 32))
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		return img
	}
	frames, _ = Transition(big(red), big(blue), "zigzag-right", 250*time.Millisecond)
	edge := func(y int) int {
		for x := 0; x < 32; x++ {
			if frames[2].Image.RGBAAt(x, y) == red {
				return x
			}
		}
		return 32
	}
	if edge(0) != edge(4)+4 {
		t.Errorf("zigzag-right: edge at row 0 %d, at row 4 %d, want 4 apart", edge(0), edge(4))
	}
	if _, err := Transition(a, b, "spin", time.Second); err == nil {
		t.Error("unknown effect accepted")
	}
}

func TestPickEffect(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	kinds := map[string]int{}
	const n = 40000
	for i := 0; i < n; i++ {
		e := PickEffect("random", r)
		kind, _, _ := strings.Cut(e, "-")
		kinds[kind]++
		if _, err := Transition(image.NewRGBA(image.Rect(0, 0, 2, 2)), image.NewRGBA(image.Rect(0, 0, 2, 2)), e, 50*time.Millisecond); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
	}
	for _, kind := range []string{"fade", "slide", "wipe", "zigzag"} {
		if share := float64(kinds[kind]) / n; share < 0.23 || share > 0.27 {
			t.Errorf("%s: %.3f of the picks, want about 0.25", kind, share)
		}
	}
	for i := 0; i < 100; i++ {
		if e := PickEffect("zigzag-random", r); !strings.HasPrefix(e, "zigzag-") || e == "zigzag-random" {
			t.Fatalf("zigzag-random gave %s", e)
		}
	}
	if e := PickEffect("fade", r); e != "fade" {
		t.Errorf("fade gave %s", e)
	}
}

func TestEncodeGIFDeterministic(t *testing.T) {
	m, err := Decode(testpattern.GIF(32, 16, 7)) // more than 256 colours
	if err != nil {
		t.Fatal(err)
	}
	first, _ := EncodeGIF(m)
	for i := 0; i < 5; i++ {
		if again, _ := EncodeGIF(m); !bytes.Equal(first, again) {
			t.Fatal("the same frames encode to different GIFs")
		}
	}
}
