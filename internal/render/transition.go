package render

import (
	"fmt"
	"image"
	"image/draw"
	"time"
)

// TransitionFrameTime is the length of one transition frame (20 fps).
const TransitionFrameTime = 50 * time.Millisecond

// Effects lists the transition effects.
var Effects = []string{
	"fade",
	"slide-left", "slide-right", "slide-up", "slide-down",
	"wipe-left", "wipe-right", "wipe-up", "wipe-down",
}

// Transition renders the frames that lead from picture a to picture b
// (both of the same size), without a and b themselves.
//
//	fade        b fades in over a
//	slide-left  b pushes a out to the left (right, up, down alike)
//	wipe-left   an edge moves from right to left and uncovers b (right, up, down alike)
func Transition(a, b *image.RGBA, effect string, d time.Duration) ([]Frame, error) {
	if a.Bounds() != b.Bounds() {
		return nil, fmt.Errorf("transition between %v and %v", a.Bounds(), b.Bounds())
	}
	n := max(int(d/TransitionFrameTime), 1)
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	var frames []Frame
	for k := 0; k < n; k++ {
		p := float64(k+1) / float64(n+1) // progress, neither 0 (a) nor 1 (b)
		img := image.NewRGBA(a.Bounds())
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
		case "wipe-left":
			copy(img.Pix, a.Pix)
			draw.Draw(img, image.Rect(w-dx, 0, w, h), b, image.Pt(w-dx, 0), draw.Src)
		case "wipe-right":
			copy(img.Pix, a.Pix)
			draw.Draw(img, image.Rect(0, 0, dx, h), b, image.Point{}, draw.Src)
		case "wipe-up":
			copy(img.Pix, a.Pix)
			draw.Draw(img, image.Rect(0, h-dy, w, h), b, image.Pt(0, h-dy), draw.Src)
		case "wipe-down":
			copy(img.Pix, a.Pix)
			draw.Draw(img, image.Rect(0, 0, w, dy), b, image.Point{}, draw.Src)
		default:
			return nil, fmt.Errorf("unknown transition effect %q", effect)
		}
		frames = append(frames, Frame{Image: img, Delay: TransitionFrameTime})
	}
	return frames, nil
}

// place draws src shifted by (x, y).
func place(dst, src *image.RGBA, x, y int) {
	r := src.Bounds().Add(image.Pt(x, y))
	draw.Draw(dst, r, src, src.Bounds().Min, draw.Src)
}
