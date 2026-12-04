package scene

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/schorsch3000/PixMQ/internal/render"
)

// An item's picture runs for exactly its duration and carries both halves
// of the transitions around it: a transition between two items is centred
// on the moment one ends and the next begins. It starts half its length
// before the end of the first item and ends half its length after the
// start of the second, and both keep playing meanwhile:
//
//	item A          |  item B
//	  A ... A→B 50% | A→B 50% ... B
//
// Each item's GIF holds its own half, so this also works when the display
// switches between storage slots on its own. An item's animation starts
// with its transition, half of that before its own start.

// Entry is an item with its neighbours, whose transitions it carries. The
// effects must be resolved (Item.WithEffect), the same for the neighbours
// as when they are rendered themselves.
type Entry struct {
	Prev, Item, Next Item
}

// Timeline options.
type Timeline struct {
	// Stored rounds a loop count up to the display's time step, as the
	// slots need it; the animation keeps going until the item ends.
	Stored bool
	// From skips the start: the picture begins at this point of the item
	// (live playback renders dynamic items again while they are shown).
	From time.Duration
	// MaxLength shortens the middle of longer items (previews).
	MaxLength time.Duration
}

// maxTimelineFrames limits the frames of one item. Longer animated items
// show their transitions without the part of the outgoing one that would
// need all frames up to the end.
const maxTimelineFrames = 1500

// RenderTimeline renders an item for a display as it appears between its
// neighbours, and returns it with the item's duration.
func RenderTimeline(ctx context.Context, e Entry, t Target, fetch Fetch, now time.Time, opts Timeline) (*render.Media, time.Duration, error) {
	x, err := renderCanvas(ctx, e.Item, t, fetch, now)
	if err != nil {
		return nil, 0, err
	}
	d, err := itemDuration(e.Item, x, opts.Stored)
	if err != nil {
		return nil, 0, err
	}
	in, out := transitionLength(e.Item), transitionLength(e.Next)
	hin, hout := in/2, out/2
	if hin+hout > d { // not more than the item: shorten both alike
		hin = time.Duration(float64(hin) * float64(d) / float64(hin+hout))
		hout = d - hin
	}

	var p, n *render.Media
	var pClockEnd time.Duration // the previous item's clock when it ends
	if hin > 0 {
		if p, err = renderCanvas(ctx, e.Prev, t, fetch, now); err != nil {
			return nil, 0, fmt.Errorf("transition: previous item: %w", err)
		}
		pd, err := itemDuration(e.Prev, p, opts.Stored)
		if err != nil {
			return nil, 0, fmt.Errorf("transition: previous item: %w", err)
		}
		pClockEnd = pd + transitionLength(e.Prev)/2
	}
	if hout > 0 {
		if n, err = renderCanvas(ctx, e.Next, t, fetch, now); err != nil {
			return nil, 0, fmt.Errorf("transition: next item: %w", err)
		}
	}

	// the middle may be shortened for previews; the clocks run on
	length := d
	skip := time.Duration(0) // time cut out of the middle
	if opts.MaxLength > 0 && d > opts.MaxLength && d-hin-hout > 0 {
		skip = min(d-opts.MaxLength, d-hin-hout)
		length = d - skip
	}
	tailStart := length - hout // in the shortened time

	tl := &render.Media{}
	add := func(img *image.RGBA, delay time.Duration) {
		if delay <= 0 {
			return
		}
		if k := len(tl.Frames) - 1; k >= 0 && tl.Frames[k].Image == img {
			tl.Frames[k].Delay += delay // the same picture: longer
			return
		}
		tl.Frames = append(tl.Frames, render.Frame{Image: img, Delay: delay})
	}
	clock := func(s time.Duration) time.Duration { // the item's own clock at shortened time s
		if s >= hin+((length-hin-hout)/2) {
			s += skip // after the cut
		}
		return s + hin
	}

	s := min(opts.From, length)
	for s < length {
		if len(tl.Frames) >= maxTimelineFrames {
			break // too long: the rest of the item is left to the GIF looping
		}
		switch {
		case s < hin: // the second half of the incoming transition
			step := min(render.TransitionFrameTime, hin-s)
			progress := float64(s+hin) / float64(2*hin)
			img, err := render.TransitionFrame(frameAt(p, pClockEnd+s), frameAt(x, clock(s)), e.Item.Transition.Effect, progress)
			if err != nil {
				return nil, 0, err
			}
			add(img, step)
			s += step
		case s >= tailStart && hout > 0: // the first half of the outgoing one
			step := min(render.TransitionFrameTime, length-s)
			progress := float64(s-tailStart) / float64(2*hout)
			img, err := render.TransitionFrame(frameAt(x, clock(s)), frameAt(n, s-tailStart), e.Next.Transition.Effect, progress)
			if err != nil {
				return nil, 0, err
			}
			add(img, step)
			s += step
		default: // the item alone, frame by frame
			until := tailStart
			if hout == 0 {
				until = length
			}
			img, left := frameAndRest(x, clock(s))
			step := min(left, until-s)
			add(img, step)
			s += step
		}
	}
	if len(tl.Frames) == 0 {
		tl.Frames = []render.Frame{{Image: frameAt(x, clock(0)), Delay: render.TransitionFrameTime}}
	}
	splitLongDelays(tl)
	media, err := finish(tl, t)
	return media, d, err
}

func transitionLength(it Item) time.Duration {
	if it.Transition == nil {
		return 0
	}
	return it.TransitionLength()
}

// itemDuration is Duration, with a loop count rounded up to the time step
// for stored playback.
func itemDuration(it Item, media *render.Media, stored bool) (time.Duration, error) {
	d, err := Duration(it, media)
	if err == nil && stored && it.Duration == "" {
		d = (d + TimeStep - 1).Truncate(TimeStep)
	}
	return d, err
}

// frameAt is the picture of an animation at time c, looping.
func frameAt(m *render.Media, c time.Duration) *image.RGBA {
	img, _ := frameAndRest(m, c)
	return img
}

// frameAndRest returns the frame shown at time c and how long it is still
// shown.
func frameAndRest(m *render.Media, c time.Duration) (*image.RGBA, time.Duration) {
	if len(m.Frames) == 1 {
		return m.Frames[0].Image, time.Hour
	}
	total := m.Duration()
	if total <= 0 {
		return m.Frames[0].Image, time.Hour
	}
	c %= total
	if c < 0 {
		c += total
	}
	for _, f := range m.Frames {
		if c < f.Delay {
			return f.Image, f.Delay - c
		}
		c -= f.Delay
	}
	last := m.Frames[len(m.Frames)-1]
	return last.Image, last.Delay
}

// splitLongDelays keeps every delay within what a GIF can hold.
func splitLongDelays(m *render.Media) {
	const maxDelay = 655 * time.Second
	var frames []render.Frame
	for _, f := range m.Frames {
		for f.Delay > maxDelay {
			frames = append(frames, render.Frame{Image: f.Image, Delay: maxDelay})
			f.Delay -= maxDelay
		}
		frames = append(frames, f)
	}
	m.Frames = frames
}
