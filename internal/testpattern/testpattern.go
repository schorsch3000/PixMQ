// Package testpattern draws test images and GIFs for iDotMatrix displays.
package testpattern

import (
	"bytes"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/png"
	"math"
)

// Pattern draws a colorful test picture that differs for every seed, so the
// device cannot skip the upload as a duplicate.
func Pattern(size int, seed int64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	shift := float64(seed%1000) / 1000 * 2 * math.Pi
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, Hue(float64(x+y)/float64(2*size)*2*math.Pi+shift))
		}
	}
	return img
}

// Hue maps an angle to a saturated color.
func Hue(h float64) color.RGBA {
	c := func(offset float64) uint8 { return uint8(127 + 127*math.Sin(h+offset)) }
	return color.RGBA{c(0), c(2 * math.Pi / 3), c(4 * math.Pi / 3), 255}
}

// PNG encodes an image.
func PNG(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// GIF renders a rotating color wheel with a moving dot. All frames are
// full size, share one 256 color table and use disposal method 2, as the
// device needs.
func GIF(size, frames int, seed int64) []byte {
	pal := color.Palette(palette.Plan9)
	anim := &gif.GIF{Config: image.Config{Width: size, Height: size, ColorModel: pal}}
	for f := 0; f < frames; f++ {
		src := Pattern(size, seed+int64(f*1000/frames))
		dot := f * size / frames
		for i := 0; i < max(1, size/8); i++ {
			src.Set(dot, size/2+i, color.White)
		}
		frame := image.NewPaletted(src.Bounds(), pal)
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				frame.Set(x, y, src.At(x, y))
			}
		}
		anim.Image = append(anim.Image, frame)
		anim.Delay = append(anim.Delay, 10) // 100 ms
		anim.Disposal = append(anim.Disposal, gif.DisposalBackground)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// BlinkGIF alternates two full screen colors every 500 ms.
func BlinkGIF(size int, colors ...color.Color) []byte {
	pal := color.Palette(palette.Plan9)
	anim := &gif.GIF{Config: image.Config{Width: size, Height: size, ColorModel: pal}}
	for _, c := range colors {
		frame := image.NewPaletted(image.Rect(0, 0, size, size), pal)
		idx := uint8(pal.Index(c))
		for i := range frame.Pix {
			frame.Pix[i] = idx
		}
		anim.Image = append(anim.Image, frame)
		anim.Delay = append(anim.Delay, 50)
		anim.Disposal = append(anim.Disposal, gif.DisposalBackground)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Plain full-brightness colors.
var (
	Black  = color.RGBA{0, 0, 0, 255}
	White  = color.RGBA{255, 255, 255, 255}
	Red    = color.RGBA{255, 0, 0, 255}
	Green  = color.RGBA{0, 255, 0, 255}
	Blue   = color.RGBA{0, 0, 255, 255}
	Yellow = color.RGBA{255, 255, 0, 255}
)

// Colors are the named colors.
var Colors = map[string]color.Color{
	"white": White, "red": Red, "green": Green, "blue": Blue, "yellow": Yellow,
}

// Solid is a PNG filled with one color.
func Solid(size int, c color.Color) []byte {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for i := 0; i < len(img.Pix); i += 4 {
		r, g, b, _ := c.RGBA()
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(r>>8), uint8(g>>8), uint8(b>>8), 255
	}
	return PNG(img)
}
