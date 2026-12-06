package render

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
)

// gradientMedia has two frames with 1024 colours together.
func gradientMedia() *Media {
	m := &Media{}
	for f := 0; f < 2; f++ {
		img := image.NewRGBA(image.Rect(0, 0, 32, 16))
		for y := 0; y < 16; y++ {
			for x := 0; x < 32; x++ {
				img.SetRGBA(x, y, color.RGBA{uint8(x * 8), uint8(y * 16), uint8(f * 128), 255})
			}
		}
		m.Frames = append(m.Frames, Frame{Image: img, Delay: 250 * time.Millisecond})
	}
	return m
}

func TestEncodeFormats(t *testing.T) {
	m := gradientMedia()
	if n := Colors(m, 1<<16); n != 1024 {
		t.Errorf("%d colours, want 1024", n)
	}
	if n := Colors(m, 100); n != 101 {
		t.Errorf("limited count %d, want 101", n)
	}

	data, typ, err := Encode(m, "apng", false)
	if err != nil || typ != "image/apng" {
		t.Fatal(typ, err)
	}
	if !bytes.Contains(data, []byte("acTL")) || bytes.Count(data, []byte("fcTL")) != 2 || !bytes.Contains(data, []byte("fdAT")) {
		t.Error("not an animated PNG with 2 frames")
	}
	// the first frame is a normal PNG for programs without APNG, with
	// every colour
	first, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := color.RGBAModel.Convert(first.At(31, 15)).(color.RGBA); got != (color.RGBA{248, 240, 0, 255}) {
		t.Errorf("apng pixel %v", got)
	}

	data, typ, err = Encode(m, "webp", true)
	if err != nil || typ != "image/webp" {
		t.Fatal(typ, err)
	}
	if string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" || !bytes.Contains(data, []byte("ANIM")) || bytes.Count(data, []byte("ANMF")) != 2 {
		t.Error("not an animated WebP with 2 frames")
	}

	if _, _, err := Encode(m, "bmp", false); err == nil {
		t.Error("no error for an unknown format")
	}
}
