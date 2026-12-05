package render

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

func TestLoopForever(t *testing.T) {
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{LoopCount: -1} // no loop extension: plays once
	for i := 0; i < 2; i++ {
		img := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
		img.SetColorIndex(i, i, 1)
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
	}
	for _, count := range []int{-1, 3} {
		g.LoopCount = count
		var buf bytes.Buffer
		if err := gif.EncodeAll(&buf, g); err != nil {
			t.Fatal(err)
		}
		out, err := gif.DecodeAll(bytes.NewReader(LoopForever(buf.Bytes())))
		if err != nil {
			t.Fatalf("count %d: %v", count, err)
		}
		if out.LoopCount != 0 || len(out.Image) != 2 || out.Image[1].ColorIndexAt(1, 1) != 1 {
			t.Errorf("count %d: loop count %d, %d frames", count, out.LoopCount, len(out.Image))
		}
	}
	png := []byte("\\x89PNG....")
	if !bytes.Equal(LoopForever(png), png) {
		t.Error("changed something that is no GIF")
	}
}
