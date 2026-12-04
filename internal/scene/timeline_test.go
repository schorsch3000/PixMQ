package scene

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/schorsch3000/PixMQ/internal/render"
)

func TestTimelineAnimationsPlayThroughTransitions(t *testing.T) {
	// two animations of 1.5 s, twice each, a fade of 1 s between them
	a := Item{Type: "animation", URL: "anim.gif", Loops: 2, Transition: &Transition{Effect: "fade", Duration: "1s"}}
	b := Item{Type: "animation", URL: "anim.gif", Loops: 2, Fit: "cover", Transition: &Transition{Effect: "fade", Duration: "1s"}}
	items := []Item{a, b}
	target := Target{Width: 16, Height: 16}
	ctx := context.Background()

	mb, d, err := RenderTimeline(ctx, EntryAt(items, 1), target, fetch, time.Now(), Timeline{})
	if err != nil {
		t.Fatal(err)
	}
	if d != 3*time.Second || mb.Duration() != d {
		t.Fatalf("item b: %v, picture %v long", d, mb.Duration())
	}
	// b begins in the middle of the fade: a at the end of its time (3 s
	// plus the half of its own fade it started early), b already 0.5 s in
	anim, _ := renderCanvas(ctx, a, target, fetch, time.Now())
	want, _ := render.TransitionFrame(frameAt(anim, 3500*time.Millisecond), frameAt(anim, 500*time.Millisecond), "fade", 0.5)
	if !bytes.Equal(mb.Frames[0].Image.Pix, want.Pix) {
		t.Error("b does not start in the middle of the fade with both animations running")
	}
	// the animation plays on during the transition into a still: every
	// transition frame differs
	still := Item{Type: "image", URL: "still.png", Duration: "5s", Transition: &Transition{Effect: "fade", Duration: "1s"}}
	ma, _, err := RenderTimeline(ctx, EntryAt([]Item{a, still}, 0), target, fetch, time.Now(), Timeline{})
	if err != nil {
		t.Fatal(err)
	}
	tail := ma.Frames[len(ma.Frames)-10:]
	distinct := map[string]bool{}
	for _, f := range tail {
		distinct[string(f.Image.Pix)] = true
	}
	if len(distinct) < 8 {
		t.Errorf("only %d different pictures in the last 10 frames: an animation stands still", len(distinct))
	}

	// stored: loops are rounded up to 5 s, the picture lasts exactly as long
	ms, d, err := RenderTimeline(ctx, EntryAt(items, 0), target, fetch, time.Now(), Timeline{Stored: true})
	if err != nil || d != 5*time.Second || ms.Duration() != d {
		t.Errorf("stored: %v, picture %v long, %v", d, ms.Duration(), err)
	}
}

func TestTimelineOptions(t *testing.T) {
	still := Item{Type: "image", URL: "still.png", Duration: "20s", Transition: &Transition{Effect: "wipe-left", Duration: "400ms"}}
	items := []Item{still, still}
	ctx := context.Background()
	target := Target{Width: 16, Height: 16}

	full, d, _ := RenderTimeline(ctx, EntryAt(items, 0), target, fetch, time.Now(), Timeline{})
	if d != 20*time.Second || full.Duration() != d {
		t.Fatalf("%v, %v long", d, full.Duration())
	}
	short, _, _ := RenderTimeline(ctx, EntryAt(items, 0), target, fetch, time.Now(), Timeline{MaxLength: 5 * time.Second})
	if short.Duration() != 5*time.Second || len(short.Frames) != len(full.Frames) {
		t.Errorf("shortened: %v long, %d frames (full %d)", short.Duration(), len(short.Frames), len(full.Frames))
	}
	later, _, _ := RenderTimeline(ctx, EntryAt(items, 0), target, fetch, time.Now(), Timeline{From: 19 * time.Second})
	if later.Duration() != time.Second {
		t.Errorf("from 19 s: %v long", later.Duration())
	}
	// a transition longer than the item is shortened to fit
	quick := Item{Type: "image", URL: "still.png", Duration: "1s", Transition: &Transition{Effect: "fade", Duration: "3s"}}
	m, d, err := RenderTimeline(ctx, EntryAt([]Item{quick, quick}, 0), target, fetch, time.Now(), Timeline{})
	if err != nil || m.Duration() != d {
		t.Errorf("long transition: %v long, item %v, %v", m.Duration(), d, err)
	}
}
