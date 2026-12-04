// Package render turns images and animations into what an iDotMatrix
// display can show: square frames of the panel size, rotated for the way
// the panel is mounted, encoded as PNG (stills) or GIF (animations).
package render

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg" // decoder
	"image/png"
	"math"
	"time"

	xdraw "golang.org/x/image/draw"
)

// Frame is one full picture of a Media.
type Frame struct {
	Image *image.RGBA
	Delay time.Duration // how long the frame is shown, 0 for stills
}

// Media is a still image (one frame) or an animation.
type Media struct {
	Frames []Frame
}

// Animated tells whether the media has more than one frame.
func (m *Media) Animated() bool { return len(m.Frames) > 1 }

// Duration is the length of one loop of an animation.
func (m *Media) Duration() time.Duration {
	var d time.Duration
	for _, f := range m.Frames {
		d += f.Delay
	}
	return d
}

// minDelay is what browsers use for GIF frames without a sensible delay.
const minDelay = 100 * time.Millisecond

// Decode reads a PNG, JPEG or GIF. GIF frames are composited into full
// frames, honouring the disposal methods.
func Decode(data []byte) (*Media, error) {
	if bytes.HasPrefix(data, []byte("GIF8")) {
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return fromGIF(g), nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return &Media{Frames: []Frame{{Image: toRGBA(img)}}}, nil
}

func fromGIF(g *gif.GIF) *Media {
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if bounds.Empty() && len(g.Image) > 0 {
		bounds = g.Image[0].Bounds()
	}
	canvas := image.NewRGBA(bounds)
	m := &Media{}
	for i, src := range g.Image {
		var previous *image.RGBA
		disposal := byte(0)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			previous = clone(canvas)
		}
		draw.Draw(canvas, src.Bounds(), src, src.Bounds().Min, draw.Over)

		delay := minDelay
		if i < len(g.Delay) && g.Delay[i] >= 2 {
			delay = time.Duration(g.Delay[i]) * 10 * time.Millisecond
		}
		m.Frames = append(m.Frames, Frame{Image: clone(canvas), Delay: delay})

		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, src.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = previous
		}
	}
	if len(m.Frames) == 1 {
		m.Frames[0].Delay = 0
	}
	return m
}

func toRGBA(img image.Image) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func clone(img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(img.Bounds())
	copy(out.Pix, img.Pix)
	return out
}

// Fit modes.
const (
	Contain = "contain" // whole image visible, black bars where it does not fill
	Cover   = "cover"   // fills the canvas, cropped in the middle
	Stretch = "stretch" // fills the canvas, distorted
)

// Scale renders every frame onto a black canvas of width x height pixels.
// Upscaling keeps hard pixel edges (pixel art), downscaling smooths.
func Scale(m *Media, width, height int, fit string) (*Media, error) {
	return scale(m, width, height, fit, image.Black)
}

// ScaleTransparent is Scale onto a transparent canvas.
func ScaleTransparent(m *Media, width, height int, fit string) (*Media, error) {
	return scale(m, width, height, fit, image.Transparent)
}

func scale(m *Media, width, height int, fit string, background image.Image) (*Media, error) {
	if len(m.Frames) == 0 {
		return nil, errors.New("no frames")
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid canvas %dx%d", width, height)
	}
	src := m.Frames[0].Image.Bounds()
	sw, sh := src.Dx(), src.Dy()
	if sw == 0 || sh == 0 {
		return nil, errors.New("empty image")
	}
	target := image.Rect(0, 0, width, height)
	var dst image.Rectangle
	crop := src
	switch fit {
	case "", Contain:
		if sw*height >= sh*width { // source is wider than the canvas
			h := max(1, sh*width/sw)
			dst = image.Rect(0, (height-h)/2, width, (height-h)/2+h)
		} else {
			w := max(1, sw*height/sh)
			dst = image.Rect((width-w)/2, 0, (width-w)/2+w, height)
		}
	case Cover:
		dst = target
		if sw*height > sh*width {
			w := sh * width / height
			crop = image.Rect((sw-w)/2, 0, (sw-w)/2+w, sh)
		} else {
			h := sw * height / width
			crop = image.Rect(0, (sh-h)/2, sw, (sh-h)/2+h)
		}
	case Stretch:
		dst = target
	default:
		return nil, fmt.Errorf("unknown fit %q", fit)
	}

	var scaler xdraw.Interpolator = xdraw.CatmullRom
	if dst.Dx() >= crop.Dx() && dst.Dy() >= crop.Dy() {
		scaler = xdraw.NearestNeighbor
	}
	out := &Media{}
	for _, f := range m.Frames {
		img := image.NewRGBA(target)
		draw.Draw(img, target, background, image.Point{}, draw.Src)
		scaler.Scale(img, dst, f.Image, crop, draw.Over, nil)
		out.Frames = append(out.Frames, Frame{Image: img, Delay: f.Delay})
	}
	return out, nil
}

// Crop cuts a rectangle out of every frame, e.g. one display's part of a
// tiled group. Areas outside the frames are black.
func Crop(m *Media, r image.Rectangle) *Media {
	out := &Media{}
	for _, f := range m.Frames {
		img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)
		draw.Draw(img, img.Bounds(), f.Image, r.Min, draw.Src)
		out.Frames = append(out.Frames, Frame{Image: img, Delay: f.Delay})
	}
	return out
}

// Rotate turns every frame clockwise by 0, 90, 180 or 270 degrees.
func Rotate(m *Media, degrees int) (*Media, error) {
	turns := ((degrees % 360) + 360) % 360
	if turns%90 != 0 {
		return nil, fmt.Errorf("rotation %d is not a multiple of 90", degrees)
	}
	if turns == 0 {
		return m, nil
	}
	out := &Media{}
	for _, f := range m.Frames {
		img := f.Image
		for i := 0; i < turns/90; i++ {
			img = rotate90(img)
		}
		out.Frames = append(out.Frames, Frame{Image: img, Delay: f.Delay})
	}
	return out, nil
}

func rotate90(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.SetRGBA(b.Dy()-1-y, x, src.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// EncodePNG encodes the first frame.
func EncodePNG(m *Media) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, opaque(m.Frames[0].Image)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeGIF encodes all frames the way the display needs them: full
// frames, one global 256 colour table, disposal 2, looping forever.
func EncodeGIF(m *Media) ([]byte, error) {
	if len(m.Frames) == 0 {
		return nil, errors.New("no frames")
	}
	frames := make([]*image.RGBA, len(m.Frames))
	for i, f := range m.Frames {
		frames[i] = opaque(f.Image)
	}
	pal := Palette(frames, 256)
	b := frames[0].Bounds()
	g := &gif.GIF{Config: image.Config{Width: b.Dx(), Height: b.Dy(), ColorModel: pal}}
	lookup := map[color.RGBA]uint8{}
	for i, img := range frames {
		p := image.NewPaletted(b, pal)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := img.RGBAAt(x, y)
				idx, ok := lookup[c]
				if !ok {
					idx = uint8(pal.Index(c))
					lookup[c] = idx
				}
				p.SetColorIndex(x, y, idx)
			}
		}
		delay := int(m.Frames[i].Delay / (10 * time.Millisecond))
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, max(delay, 2))
		g.Disposal = append(g.Disposal, gif.DisposalBackground)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// opaque puts an image on black: the panel has no transparency.
func opaque(img *image.RGBA) *image.RGBA {
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Over)
	return out
}

// DefaultGamma is the colour correction used unless a display's config says
// otherwise: clearly better than none by eye on 32x32 displays.
const DefaultGamma = 2.2

// Gamma corrects colours for the LEDs: LED brightness is linear in the
// value, while images are made for screens with a gamma of about 2.2.
// Without correction mid tones look washed out. gamma 1 leaves the media
// unchanged.
func Gamma(m *Media, gamma float64) *Media {
	return Correct(m, gamma, NoWhiteBalance)
}

// NoWhiteBalance leaves the channels as they are.
var NoWhiteBalance = [3]float64{1, 1, 1}

// Correct adjusts the colours for the LEDs: each channel is scaled by its
// white balance factor (0 to 1; the green and blue LEDs of many panels are
// brighter than the red ones, so white looks bluish), then gamma corrected.
func Correct(m *Media, gamma float64, wb [3]float64) *Media {
	if gamma <= 0 {
		gamma = 1
	}
	if gamma == 1 && wb == NoWhiteBalance {
		return m
	}
	var tables [3][256]uint8
	for c := range tables {
		f := min(max(wb[c], 0), 1)
		for i := range tables[c] {
			tables[c][i] = uint8(math.Round(255 * math.Pow(float64(i)/255*f, gamma)))
		}
	}
	out := &Media{}
	for _, f := range m.Frames {
		img := clone(f.Image)
		for i := 0; i+3 < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2] = tables[0][img.Pix[i]], tables[1][img.Pix[i+1]], tables[2][img.Pix[i+2]]
		}
		out.Frames = append(out.Frames, Frame{Image: img, Delay: f.Delay})
	}
	return out
}

// HalveFrames keeps every second frame of an animation, each shown as long
// as the two it replaces: half the size, the same length.
func HalveFrames(m *Media) *Media {
	if len(m.Frames) < 2 {
		return m
	}
	out := &Media{}
	for i := 0; i < len(m.Frames); i += 2 {
		f := m.Frames[i]
		if i+1 < len(m.Frames) {
			f.Delay += m.Frames[i+1].Delay
		}
		out.Frames = append(out.Frames, f)
	}
	return out
}
