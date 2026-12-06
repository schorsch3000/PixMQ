// Package canvas is the layer stack of a screen in interactive mode: draw
// operations paint into named layers, Compose flattens them into what the
// display shows. See DESIGN.md, "Interactive mode".
package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/render"
)

// Op is one draw operation. Coordinates are canvas pixels, rectangles are
// [x, y, width, height].
type Op struct {
	ID    string `json:"id,omitempty"`    // echoed in the result
	Layer string `json:"layer,omitempty"` // default "main"
	Op    string `json:"op"`
	// Disabled operations are skipped (scenes: switched off in the editor)
	Disabled bool     `json:"disabled,omitempty"`
	Color    string   `json:"color,omitempty"` // #rgb, #rrggbb, #rrggbbaa or a name
	Alpha    *float64 `json:"alpha,omitempty"` // opacity of the whole operation, 0 to 1

	X     int   `json:"x,omitempty"`
	Y     int   `json:"y,omitempty"`
	X2    int   `json:"x2,omitempty"`
	Y2    int   `json:"y2,omitempty"`
	R     int   `json:"r,omitempty"`
	Rect  []int `json:"rect,omitempty"`
	Width int   `json:"width,omitempty"` // line width
	Fill  bool  `json:"fill,omitempty"`

	Text     string `json:"text,omitempty"`
	Font     string `json:"font,omitempty"`     // small (3x5, default), medium (7x13), 4x6 ... 10x20, see Fonts
	Variable bool   `json:"variable,omitempty"` // characters as wide as their pixels
	Align    string `json:"align,omitempty"`    // left (default), center, right

	URL string `json:"url,omitempty"`
	Fit string `json:"fit,omitempty"`

	// Instead of color, shapes and text can be painted with a gradient
	// (two or more colours, evenly spaced) or a picture (a URL, GIFs
	// animate), stretched over what the operation draws.
	Gradient  []string `json:"gradient,omitempty"`
	Direction string   `json:"direction,omitempty"` // horizontal (default), vertical, diagonal, diagonal-up
	Angle     float64  `json:"angle,omitempty"`     // instead of direction: degrees, 0 left to right, 90 top to bottom
	Pattern   string   `json:"pattern,omitempty"`

	// Transition shows the change of this operation with an effect from
	// the previous picture (interactive mode).
	Transition *Transition `json:"transition,omitempty"`
}

// Transition is how a change appears: an effect (render.Effects,
// render.RandomEffects) and its length, default 500ms.
type Transition struct {
	Effect   string `json:"effect"`
	Duration string `json:"duration,omitempty"`
}

// ParseOps reads one operation or an array of them.
func ParseOps(data []byte) ([]Op, error) {
	data = []byte(strings.TrimSpace(string(data)))
	if len(data) > 0 && data[0] == '[' {
		var ops []Op
		err := json.Unmarshal(data, &ops)
		return ops, err
	}
	var op Op
	if err := json.Unmarshal(data, &op); err != nil {
		return nil, err
	}
	return []Op{op}, nil
}

// Fetch returns the bytes of an asset URL.
type Fetch func(ctx context.Context, url string) ([]byte, error)

// Canvas is a stack of layers, bottom first.
type Canvas struct {
	width, height int
	layers        []*layer
}

type layer struct {
	name  string
	media *render.Media // canvas sized, transparent where nothing is drawn
}

// New creates an empty canvas.
func New(width, height int) *Canvas {
	return &Canvas{width: width, height: height}
}

// Size returns the canvas size.
func (c *Canvas) Size() (int, int) { return c.width, c.height }

func (c *Canvas) blank() *render.Media {
	return &render.Media{Frames: []render.Frame{{Image: image.NewRGBA(image.Rect(0, 0, c.width, c.height))}}}
}

func (c *Canvas) layer(name string, create bool) *layer {
	for _, l := range c.layers {
		if l.name == name {
			return l
		}
	}
	if !create {
		return nil
	}
	l := &layer{name: name, media: c.blank()}
	c.layers = append(c.layers, l)
	return l
}

// Apply runs one operation.
func (c *Canvas) Apply(ctx context.Context, op Op, fetch Fetch) error {
	if op.Disabled {
		return nil
	}
	name := op.Layer
	if name == "" {
		name = "main"
	}
	alpha := 1.0
	if op.Alpha != nil {
		alpha = min(max(*op.Alpha, 0), 1)
	}

	switch op.Op {
	case "remove":
		for i, l := range c.layers {
			if l.name == name {
				c.layers = append(c.layers[:i], c.layers[i+1:]...)
				break
			}
		}
		return nil
	case "clear": // also creates an empty layer
		c.layer(name, true).media = c.blank()
		return nil
	case "image":
		top, err := c.placeImage(ctx, op, fetch)
		if err != nil {
			return err
		}
		l := c.layer(name, true)
		l.media = overlay(l.media, top, alpha)
		return nil
	}

	img := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	col, err := parseColor(op.Color)
	if err != nil {
		return err
	}
	switch op.Op {
	case "fill":
		draw.Draw(img, img.Bounds(), image.NewUniform(col), image.Point{}, draw.Src)
	case "pixel":
		img.Set(op.X, op.Y, col)
	case "line":
		line(img, op.X, op.Y, op.X2, op.Y2, max(op.Width, 1), col)
	case "rect":
		r, err := rect(op.Rect)
		if err != nil {
			return err
		}
		if op.Fill {
			draw.Draw(img, r, image.NewUniform(col), image.Point{}, draw.Src)
		} else {
			w := max(op.Width, 1)
			for _, side := range []image.Rectangle{
				image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+w),
				image.Rect(r.Min.X, r.Max.Y-w, r.Max.X, r.Max.Y),
				image.Rect(r.Min.X, r.Min.Y, r.Min.X+w, r.Max.Y),
				image.Rect(r.Max.X-w, r.Min.Y, r.Max.X, r.Max.Y),
			} {
				draw.Draw(img, side.Intersect(r), image.NewUniform(col), image.Point{}, draw.Src)
			}
		}
	case "circle":
		circle(img, op.X, op.Y, op.R, op.Fill, col)
	case "text":
		if err := text(img, op, col); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown op %q", op.Op)
	}
	shape := &render.Media{Frames: []render.Frame{{Image: img}}}
	if len(op.Gradient) > 0 || op.Pattern != "" {
		// what was drawn is the mask for the paint
		paint, err := c.paint(ctx, op, img, fetch)
		if err != nil {
			return err
		}
		shape = masked(paint, img)
	}
	l := c.layer(name, true)
	l.media = overlay(l.media, shape, alpha)
	return nil
}

// paint renders a gradient or a pattern over the area mask covers.
func (c *Canvas) paint(ctx context.Context, op Op, mask *image.RGBA, fetch Fetch) (*render.Media, error) {
	area := covered(mask)
	if area.Empty() {
		return c.blank(), nil
	}
	if op.Pattern != "" {
		if len(op.Gradient) > 0 {
			return nil, errors.New("gradient and pattern are exclusive")
		}
		data, err := fetch(ctx, op.Pattern)
		if err != nil {
			return nil, err
		}
		m, err := render.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", op.Pattern, err)
		}
		fit := op.Fit
		if fit == "" {
			fit = render.Cover
		}
		scaled, err := render.ScaleTransparent(m, area.Dx(), area.Dy(), fit)
		if err != nil {
			return nil, err
		}
		out := &render.Media{}
		for _, f := range scaled.Frames {
			img := image.NewRGBA(mask.Bounds())
			draw.Draw(img, area, f.Image, image.Point{}, draw.Src)
			out.Frames = append(out.Frames, render.Frame{Image: img, Delay: f.Delay})
		}
		return out, nil
	}

	if len(op.Gradient) < 2 {
		return nil, errors.New("a gradient needs two or more colours")
	}
	stops := make([]color.RGBA, len(op.Gradient))
	for i, s := range op.Gradient {
		var err error
		if stops[i], err = parseColor(s); err != nil {
			return nil, err
		}
	}
	// position of a pixel along the gradient, 0 to 1
	w, h := float64(max(area.Dx()-1, 1)), float64(max(area.Dy()-1, 1))
	var pos func(x, y float64) float64
	switch op.Direction {
	case "":
		pos = angled(op.Angle, w, h)
	case "horizontal":
		pos = func(x, y float64) float64 { return x / w }
	case "vertical":
		pos = func(x, y float64) float64 { return y / h }
	case "diagonal":
		pos = func(x, y float64) float64 { return (x/w + y/h) / 2 }
	case "diagonal-up":
		pos = func(x, y float64) float64 { return (x/w + 1 - y/h) / 2 }
	default:
		return nil, fmt.Errorf("unknown gradient direction %q", op.Direction)
	}
	if op.Direction != "" && op.Angle != 0 {
		return nil, errors.New("a gradient has a direction or an angle, not both")
	}
	img := image.NewRGBA(mask.Bounds())
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			img.SetRGBA(x, y, between(stops, pos(float64(x-area.Min.X), float64(y-area.Min.Y))))
		}
	}
	return &render.Media{Frames: []render.Frame{{Image: img}}}, nil
}

// angled is the position along a gradient at deg degrees (clockwise, 0:
// left to right) in a w x h area: the corners the gradient runs between
// get the first and the last colour.
func angled(deg, w, h float64) func(x, y float64) float64 {
	sin, cos := math.Sincos(deg * math.Pi / 180)
	proj := func(x, y float64) float64 { return x*cos + y*sin }
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
		v := proj(p[0], p[1])
		lo, hi = min(lo, v), max(hi, v)
	}
	return func(x, y float64) float64 { return (proj(x, y) - lo) / (hi - lo) }
}

// between returns the colour at t (0 to 1) of evenly spaced stops.
func between(stops []color.RGBA, t float64) color.RGBA {
	t = min(max(t, 0), 1) * float64(len(stops)-1)
	i := min(int(t), len(stops)-2)
	f := t - float64(i)
	a, b := stops[i], stops[i+1]
	mix := func(p, q uint8) uint8 { return uint8(float64(p)*(1-f) + float64(q)*f + 0.5) }
	return color.RGBA{mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), mix(a.A, b.A)}
}

// covered is the bounding box of the pixels drawn into img.
func covered(img *image.RGBA) image.Rectangle {
	var r image.Rectangle
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.RGBAAt(x, y).A > 0 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// masked keeps the paint where mask is drawn.
func masked(paint *render.Media, mask *image.RGBA) *render.Media {
	out := &render.Media{}
	for _, f := range paint.Frames {
		img := image.NewRGBA(mask.Bounds())
		draw.DrawMask(img, img.Bounds(), f.Image, image.Point{}, mask, image.Point{}, draw.Src)
		out.Frames = append(out.Frames, render.Frame{Image: img, Delay: f.Delay})
	}
	return out
}

// placeImage loads an image or GIF and puts it into the operation's
// rectangle (default: the whole canvas) on a transparent canvas.
func (c *Canvas) placeImage(ctx context.Context, op Op, fetch Fetch) (*render.Media, error) {
	if op.URL == "" {
		return nil, errors.New("image: no url")
	}
	r := image.Rect(0, 0, c.width, c.height)
	if op.Rect != nil {
		var err error
		if r, err = rect(op.Rect); err != nil {
			return nil, err
		}
	}
	data, err := fetch(ctx, op.URL)
	if err != nil {
		return nil, err
	}
	m, err := render.Decode(data)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", op.URL, err)
	}
	// Scale fills the rectangle with black bars; keep them transparent by
	// scaling onto a transparent placement instead.
	scaled, err := render.ScaleTransparent(m, r.Dx(), r.Dy(), op.Fit)
	if err != nil {
		return nil, err
	}
	out := &render.Media{}
	for _, f := range scaled.Frames {
		img := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
		draw.Draw(img, r, f.Image, image.Point{}, draw.Src)
		out.Frames = append(out.Frames, render.Frame{Image: img, Delay: f.Delay})
	}
	return out, nil
}

// Compose flattens the layers onto black.
func (c *Canvas) Compose() *render.Media {
	black := c.blank()
	draw.Draw(black.Frames[0].Image, black.Frames[0].Image.Bounds(), image.Black, image.Point{}, draw.Src)
	out := black
	for _, l := range c.layers {
		out = overlay(out, l.media, 1)
	}
	return out
}

// Layers returns the layer names, bottom first.
func (c *Canvas) Layers() []string {
	var names []string
	for _, l := range c.layers {
		names = append(names, l.name)
	}
	return names
}

// overlay draws top over base. If either is animated, the result follows
// the longer animation and samples the other one at the same time.
func overlay(base, top *render.Media, alpha float64) *render.Media {
	master := base
	if top.Duration() > base.Duration() {
		master = top
	}
	mask := image.NewUniform(color.Alpha{A: uint8(alpha*255 + 0.5)})
	out := &render.Media{}
	var t time.Duration
	for _, f := range master.Frames {
		b := frameAt(base, t)
		img := image.NewRGBA(b.Bounds())
		copy(img.Pix, b.Pix)
		draw.DrawMask(img, img.Bounds(), frameAt(top, t), image.Point{}, mask, image.Point{}, draw.Over)
		out.Frames = append(out.Frames, render.Frame{Image: img, Delay: f.Delay})
		t += f.Delay
	}
	if len(out.Frames) == 1 {
		out.Frames[0].Delay = 0
	}
	return out
}

// frameAt returns the frame shown at time t of a looping animation.
func frameAt(m *render.Media, t time.Duration) *image.RGBA {
	d := m.Duration()
	if d <= 0 {
		return m.Frames[0].Image
	}
	t %= d
	for _, f := range m.Frames {
		if t < f.Delay {
			return f.Image
		}
		t -= f.Delay
	}
	return m.Frames[len(m.Frames)-1].Image
}

func rect(v []int) (image.Rectangle, error) {
	if len(v) != 4 || v[2] < 0 || v[3] < 0 {
		return image.Rectangle{}, errors.New("rect must be [x, y, width, height]")
	}
	return image.Rect(v[0], v[1], v[0]+v[2], v[1]+v[3]), nil
}

func line(img *image.RGBA, x0, y0, x1, y1, width int, c color.Color) {
	dx, dy := abs(x1-x0), -abs(y1-y0)
	sx, sy := sign(x1-x0), sign(y1-y0)
	e := dx + dy
	for {
		for oy := 0; oy < width; oy++ {
			for ox := 0; ox < width; ox++ {
				img.Set(x0+ox-width/2, y0+oy-width/2, c)
			}
		}
		if x0 == x1 && y0 == y1 {
			return
		}
		if e2 := 2 * e; e2 >= dy {
			e += dy
			x0 += sx
		} else {
			e += dx
			y0 += sy
		}
	}
}

func circle(img *image.RGBA, cx, cy, r int, fill bool, c color.Color) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			d := (x-cx)*(x-cx) + (y-cy)*(y-cy)
			if d <= r*r+r && (fill || d >= r*r-r) {
				img.Set(x, y, c)
			}
		}
	}
}

func text(img *image.RGBA, op Op, c color.Color) error {
	f, ok := fontFor(op.Font, op.Variable)
	if !ok {
		return fmt.Errorf("unknown font %q", op.Font)
	}
	lines := strings.Split(op.Text, "\n")
	lineHeight := f.Height() + 1
	area := image.Rect(op.X, op.Y, op.X+img.Bounds().Dx(), op.Y+len(lines)*lineHeight-1)
	if op.Rect != nil {
		var err error
		if area, err = rect(op.Rect); err != nil {
			return err
		}
	}
	y := area.Min.Y
	if op.Rect != nil { // centred vertically in the rectangle
		y += (area.Dy() - (len(lines)*lineHeight - 1)) / 2
	}
	for _, s := range lines {
		x := area.Min.X
		switch op.Align {
		case "center":
			x += (area.Dx() - f.Width(s)) / 2
		case "right":
			x = area.Max.X - f.Width(s)
		}
		f.Draw(img, x, y, s, c)
		y += lineHeight
	}
	return nil
}

var names = map[string]color.RGBA{
	"black": {0, 0, 0, 255}, "white": {255, 255, 255, 255}, "red": {255, 0, 0, 255},
	"green": {0, 255, 0, 255}, "blue": {0, 0, 255, 255}, "yellow": {255, 255, 0, 255},
	"cyan": {0, 255, 255, 255}, "magenta": {255, 0, 255, 255}, "orange": {255, 128, 0, 255},
	"purple": {128, 0, 255, 255}, "gray": {128, 128, 128, 255}, "transparent": {},
}

func parseColor(s string) (color.RGBA, error) {
	if s == "" {
		return names["white"], nil
	}
	if c, ok := names[strings.ToLower(s)]; ok {
		return c, nil
	}
	h := strings.TrimPrefix(s, "#")
	if len(h) == 3 || len(h) == 4 {
		var long strings.Builder
		for _, ch := range h {
			long.WriteRune(ch)
			long.WriteRune(ch)
		}
		h = long.String()
	}
	if len(h) == 6 {
		h += "ff"
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if len(h) != 8 || err != nil {
		return color.RGBA{}, fmt.Errorf("invalid color %q", s)
	}
	a := uint8(v)
	// premultiplied, as color.RGBA expects
	pm := func(c uint8) uint8 { return uint8(uint32(c) * uint32(a) / 255) }
	return color.RGBA{pm(uint8(v >> 24)), pm(uint8(v >> 16)), pm(uint8(v >> 8)), a}, nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func sign(v int) int {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}
