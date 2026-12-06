package render

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"time"
)

// Grid enlarges a picture to look like the LED panel: every pixel a square
// with a thin black gap after it, as in the web interface. A GIF stays an
// animated GIF (on black, like on the panel), or becomes the format given
// (see Encode); other pictures become a PNG. It returns the picture and
// its content type.
func Grid(data []byte, format string) ([]byte, string, error) {
	cfg, srcFormat, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 512 || cfg.Height > 512 {
		return nil, "", errors.New("grid: at most 512 x 512 pixels")
	}
	m, err := Decode(data)
	if err != nil {
		return nil, "", err
	}
	if format == "" && srcFormat != "gif" {
		img := opaque(m.Frames[0].Image)
		b := img.Bounds()
		cell, gap := gridCell(b.Dx(), b.Dy())
		var buf bytes.Buffer
		if err := png.Encode(&buf, gridRGBA(img, cell, gap)); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/png", nil
	}
	return Encode(m, format, true)
}

// gridGIF is Grid for GIFs: the palette comes from the small frames, with
// room for the black of the gaps; each enlarged frame is filled from the
// indexes of its pixels.
func gridGIF(m *Media) ([]byte, string, error) {
	b := m.Frames[0].Image.Bounds()
	w, h := b.Dx(), b.Dy()
	cell, gap := gridCell(w, h)
	var buf bytes.Buffer
	frames := make([]*image.RGBA, len(m.Frames))
	for i, f := range m.Frames {
		frames[i] = opaque(f.Image)
	}
	pal := Palette(frames, 255)
	black := -1
	for i, c := range pal {
		if c == (color.RGBA{0, 0, 0, 255}) {
			black = i
		}
	}
	if black < 0 {
		black = len(pal)
		pal = append(pal, color.RGBA{0, 0, 0, 255})
	}
	lookup := map[color.RGBA]uint8{}
	idx := make([]uint8, w*h)
	g := &gif.GIF{Config: image.Config{Width: w * cell, Height: h * cell, ColorModel: pal}}
	for i, img := range frames {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := img.RGBAAt(b.Min.X+x, b.Min.Y+y)
				n, ok := lookup[c]
				if !ok {
					n = uint8(pal.Index(c))
					lookup[c] = n
				}
				idx[y*w+x] = n
			}
		}
		out := image.NewPaletted(image.Rect(0, 0, w*cell, h*cell), pal)
		for y := 0; y < h*cell; y++ {
			row := out.Pix[y*out.Stride : y*out.Stride+w*cell]
			gapRow := y%cell >= cell-gap
			for x := range row {
				if gapRow || x%cell >= cell-gap {
					row[x] = uint8(black)
				} else {
					row[x] = idx[(y/cell)*w+x/cell]
				}
			}
		}
		g.Image = append(g.Image, out)
		g.Delay = append(g.Delay, max(int(m.Frames[i].Delay/(10*time.Millisecond)), 2))
		g.Disposal = append(g.Disposal, gif.DisposalNone)
	}
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/gif", nil
}

// gridRGBA enlarges an opaque frame with black gaps.
func gridRGBA(src *image.RGBA, cell, gap int) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*cell, b.Dy()*cell))
	for y := 0; y < out.Rect.Dy(); y++ {
		row := out.Pix[y*out.Stride : y*out.Stride+out.Rect.Dx()*4]
		gapRow := y%cell >= cell-gap
		for x := 0; x < out.Rect.Dx(); x++ {
			p := row[x*4 : x*4+4]
			if gapRow || x%cell >= cell-gap {
				p[0], p[1], p[2], p[3] = 0, 0, 0, 255
			} else {
				copy(p, src.Pix[src.PixOffset(b.Min.X+x/cell, b.Min.Y+y/cell):][:4])
			}
		}
	}
	return out
}

// gridCell is the size of a pixel in a grid picture of about 512 pixels
// (at least 4), and of the gap in it: about a seventh, as in the web
// interface.
func gridCell(w, h int) (cell, gap int) {
	cell = max(4, 512/max(w, h))
	return cell, max(1, (cell+3)/7)
}
