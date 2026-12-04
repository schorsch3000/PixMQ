package render

import (
	"fmt"
	"image"
	"image/draw"
	"math/rand/v2"
	"time"
)

// TransitionFrameTime is the length of one transition frame (20 fps).
const TransitionFrameTime = 50 * time.Millisecond

// Effects lists the transition effects.
var Effects = []string{
	"fade",
	"slide-left", "slide-right", "slide-up", "slide-down",
	"wipe-left", "wipe-right", "wipe-up", "wipe-down",
	"wipe-up-left", "wipe-up-right", "wipe-down-left", "wipe-down-right",
	"zigzag-left", "zigzag-right", "zigzag-up", "zigzag-down",
}

// Random effects: a random effect of one kind, or of any kind. "random"
// first picks the kind (fade, slide, wipe, zigzag: a quarter each), then the
// direction, so fade is as likely as all slides together.
var randomKinds = map[string][]string{
	"slide-random":  {"slide-left", "slide-right", "slide-up", "slide-down"},
	"wipe-random":   {"wipe-left", "wipe-right", "wipe-up", "wipe-down", "wipe-up-left", "wipe-up-right", "wipe-down-left", "wipe-down-right"},
	"zigzag-random": {"zigzag-left", "zigzag-right", "zigzag-up", "zigzag-down"},
}

var randomOrder = []string{"fade", "slide-random", "wipe-random", "zigzag-random"}

// RandomEffects lists the effects PickEffect resolves.
var RandomEffects = []string{"random", "slide-random", "wipe-random", "zigzag-random"}

// PickEffect resolves a random effect with r; other effects are returned
// as they are.
func PickEffect(effect string, r *rand.Rand) string {
	if effect == "random" {
		effect = randomOrder[r.IntN(len(randomOrder))]
	}
	if choices, ok := randomKinds[effect]; ok {
		return choices[r.IntN(len(choices))]
	}
	return effect
}

// wipes maps a wipe effect to the position of a pixel along the direction
// of the moving edge (0 is uncovered first) and the total span. A pixel
// shows b once the edge passed it.
var wipes = map[string]func(x, y, w, h int) (pos, span int){
	"wipe-right":      func(x, y, w, h int) (int, int) { return x, w },
	"wipe-left":       func(x, y, w, h int) (int, int) { return w - 1 - x, w },
	"wipe-down":       func(x, y, w, h int) (int, int) { return y, h },
	"wipe-up":         func(x, y, w, h int) (int, int) { return h - 1 - y, h },
	"wipe-down-right": func(x, y, w, h int) (int, int) { return x + y, w + h - 1 },
	"wipe-down-left":  func(x, y, w, h int) (int, int) { return w - 1 - x + y, w + h - 1 },
	"wipe-up-right":   func(x, y, w, h int) (int, int) { return x + h - 1 - y, w + h - 1 },
	"wipe-up-left":    func(x, y, w, h int) (int, int) { return w - 1 - x + h - 1 - y, w + h - 1 },
	"zigzag-right":    func(x, y, w, h int) (int, int) { a := tooth(h); return x + zigzag(y, a), w + a },
	"zigzag-left":     func(x, y, w, h int) (int, int) { a := tooth(h); return w - 1 - x + zigzag(y, a), w + a },
	"zigzag-down":     func(x, y, w, h int) (int, int) { a := tooth(w); return y + zigzag(x, a), h + a },
	"zigzag-up":       func(x, y, w, h int) (int, int) { a := tooth(w); return h - 1 - y + zigzag(x, a), h + a },
}

// tooth is the depth of the zigzag teeth: 4 pixels on 32 pixels.
func tooth(length int) int { return max(length/8, 2) }

// zigzag is a triangle wave from 0 to a with a period of 2a.
func zigzag(t, a int) int {
	m := t % (2 * a)
	if m > a {
		return 2*a - m
	}
	return m
}

// Transition renders the frames that lead from picture a to picture b
// (both of the same size), without a and b themselves.
//
//	fade        b fades in over a
//	slide-left  b pushes a out to the left (right, up, down alike)
//	wipe-left   an edge moves from right to left and uncovers b (right, up, down alike)
//	wipe-up-left  a diagonal edge moves from the bottom right corner to the top left
//	zigzag-left   like wipe-left with a zigzag edge
func Transition(a, b *image.RGBA, effect string, d time.Duration) ([]Frame, error) {
	if _, random := randomKinds[effect]; random || effect == "random" {
		effect = PickEffect(effect, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	}
	n := max(int(d/TransitionFrameTime), 1)
	var frames []Frame
	for k := 0; k < n; k++ {
		p := float64(k+1) / float64(n+1) // progress, neither 0 (a) nor 1 (b)
		img, err := TransitionFrame(a, b, effect, p)
		if err != nil {
			return nil, err
		}
		frames = append(frames, Frame{Image: img, Delay: TransitionFrameTime})
	}
	return frames, nil
}

// TransitionFrame is the picture of an effect (not a random one) from a to
// b at progress p, 0 (a) to 1 (b).
func TransitionFrame(a, b *image.RGBA, effect string, p float64) (*image.RGBA, error) {
	if a.Bounds() != b.Bounds() {
		return nil, fmt.Errorf("transition between %v and %v", a.Bounds(), b.Bounds())
	}
	p = min(max(p, 0), 1)
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	dx, dy := int(p*float64(w)+0.5), int(p*float64(h)+0.5)
	switch effect {
	case "fade":
		for i := range img.Pix {
			img.Pix[i] = uint8(float64(a.Pix[i])*(1-p) + float64(b.Pix[i])*p + 0.5)
		}
	case "slide-left":
		place(img, a, -dx, 0)
		place(img, b, w-dx, 0)
	case "slide-right":
		place(img, a, dx, 0)
		place(img, b, dx-w, 0)
	case "slide-up":
		place(img, a, 0, -dy)
		place(img, b, 0, h-dy)
	case "slide-down":
		place(img, a, 0, dy)
		place(img, b, 0, dy-h)
	default:
		wipe, ok := wipes[effect]
		if !ok {
			return nil, fmt.Errorf("unknown transition effect %q", effect)
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				src := a
				if pos, span := wipe(x, y, w, h); float64(pos) < p*float64(span) {
					src = b
				}
				i := src.PixOffset(src.Rect.Min.X+x, src.Rect.Min.Y+y)
				copy(img.Pix[img.PixOffset(x, y):][:4], src.Pix[i:i+4])
			}
		}
	}
	return img, nil
}

// place draws src shifted by (x, y).
func place(dst, src *image.RGBA, x, y int) {
	r := src.Bounds().Add(image.Pt(x, y))
	draw.Draw(dst, r, src, src.Bounds().Min, draw.Src)
}
