package render

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
	"time"
)

func TestGridGIF(t *testing.T) {
	// 256 colours and no black: the gaps must still be black
	red, blue := image.NewRGBA(image.Rect(0, 0, 16, 16)), image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			red.SetRGBA(x, y, color.RGBA{255, uint8(x * 16), uint8(y*16 + 1), 255})
			blue.SetRGBA(x, y, color.RGBA{0, 0, 255, 255})
		}
	}
	red.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	data, err := EncodeGIF(&Media{Frames: []Frame{{Image: red, Delay: 100 * time.Millisecond}, {Image: blue, Delay: 200 * time.Millisecond}}})
	if err != nil {
		t.Fatal(err)
	}
	out, typ, err := Grid(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if typ != "image/gif" {
		t.Errorf("type %s", typ)
	}
	g, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	cell, gap := gridCell(16, 16)
	if g.Config.Width != 16*cell || len(g.Image) != 2 || g.Delay[1] != 20 {
		t.Fatalf("width %d, %d frames, delay %v", g.Config.Width, len(g.Image), g.Delay)
	}
	check := func(f int, x, y int, want color.RGBA) {
		t.Helper()
		if r, gg, b, a := g.Image[f].At(x, y).RGBA(); (color.RGBA{uint8(r >> 8), uint8(gg >> 8), uint8(b >> 8), uint8(a >> 8)}) != want {
			t.Errorf("frame %d at %d,%d: %v, want %v", f, x, y, g.Image[f].At(x, y), want)
		}
	}
	check(0, 0, 0, color.RGBA{255, 0, 0, 255})
	check(0, cell-gap, 0, color.RGBA{0, 0, 0, 255}) // the gap
	check(1, cell, cell, color.RGBA{0, 0, 255, 255})
}

func TestGridPNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.SetRGBA(1, 1, color.RGBA{0, 255, 0, 255})
	var buf bytes.Buffer
	png.Encode(&buf, img)
	out, typ, err := Grid(buf.Bytes(), "")
	if err != nil || typ != "image/png" {
		t.Fatal(typ, err)
	}
	got, _ := png.Decode(bytes.NewReader(out))
	cell, gap := gridCell(2, 2)
	if got.Bounds().Dx() != 2*cell {
		t.Errorf("width %d", got.Bounds().Dx())
	}
	if c := color.RGBAModel.Convert(got.At(cell, cell)).(color.RGBA); c != (color.RGBA{0, 255, 0, 255}) {
		t.Errorf("pixel %v", c)
	}
	if c := color.RGBAModel.Convert(got.At(2*cell-gap, cell)).(color.RGBA); c != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("gap %v", c)
	}
	if _, _, err := Grid([]byte("nope"), ""); err == nil {
		t.Error("no error for no picture")
	}
}
