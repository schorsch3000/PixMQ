// Package scene parses scenes (pixmq/config/scene/<id>) and renders their
// items. A scene is played "stored" (compiled into the display's slots, the
// display cycles on its own) when it can be, otherwise "live" (the Juggler
// shows each item when it is due). See DESIGN.md, "Scenes".
package scene

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"image"
	"math"
	"math/rand/v2"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
)

// Scene is a playlist, played in a loop.
type Scene struct {
	V     int    `json:"v"`
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

// Item is one entry of a scene.
type Item struct {
	Type     string `json:"type"`               // image, animation, canvas, scene, transition
	URL      string `json:"url,omitempty"`      // image, animation
	Duration string `json:"duration,omitempty"` // e.g. "10s"
	Loops    int    `json:"loops,omitempty"`    // animation: play this often
	Fit      string `json:"fit,omitempty"`      // contain (default), cover, stretch

	// canvas: draw operations as in interactive mode, on the screen's
	// canvas; text may contain placeholders, see Expand
	Layers []canvas.Op `json:"layers,omitempty"`

	Ref string `json:"ref,omitempty"` // scene: the ID of the scene to play here

	// transition item: the effect (render.Effects) and its length, e.g.
	// "500ms"; it leads into the next item (after the last one: into the
	// first). Resolve moves it into that item's Transition.
	Effect     string      `json:"effect,omitempty"`
	Transition *Transition `json:"transition,omitempty"`
}

// Transition is how an item appears: an effect from the previous item.
type Transition = canvas.Transition

// DefaultTransition is the length of a transition without a duration.
const DefaultTransition = 500 * time.Millisecond

// TimeStep is the resolution of the display time in the slot cycle: the
// display rounds the display time down to a multiple of 5 s, and skips
// stills (plays GIFs once) below 5 s. See docs/HARDWARE.md.
const TimeStep = 5 * time.Second

// DefaultImageDuration applies to images and canvases without a duration.
const DefaultImageDuration = 10 * time.Second

// Parse reads a scene document.
func Parse(data []byte) (*Scene, error) {
	var s Scene
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s.V != 1 {
		return nil, fmt.Errorf("unsupported scene version %d", s.V)
	}
	if len(s.Items) == 0 {
		return nil, errors.New("scene has no items")
	}
	return &s, nil
}

// Resolve replaces scene references with the items of the referenced
// scenes, recursively, and attaches transition items to the item they lead
// into.
func Resolve(s *Scene, lookup func(id string) *Scene) ([]Item, error) {
	items, err := resolve(s.Items, lookup, nil)
	if err != nil {
		return nil, err
	}
	var out []Item
	var pending *Transition
	for _, item := range items {
		if item.Type != "transition" {
			if pending != nil {
				if item.Transition != nil {
					return nil, errors.New("two transitions in a row")
				}
				item.Transition = pending
				pending = nil
			}
			out = append(out, item)
			continue
		}
		if pending != nil {
			return nil, errors.New("two transitions in a row")
		}
		pending = &Transition{Effect: item.Effect, Duration: item.Duration}
	}
	if len(out) == 0 {
		return nil, errors.New("scene has no items besides transitions")
	}
	if pending != nil { // the last item leads into the first one
		if out[0].Transition != nil {
			return nil, errors.New("two transitions in a row")
		}
		out[0].Transition = pending
	}
	return out, nil
}

func resolve(items []Item, lookup func(string) *Scene, path []string) ([]Item, error) {
	var out []Item
	for _, item := range items {
		if item.Type != "scene" {
			out = append(out, item)
			continue
		}
		for _, p := range path {
			if p == item.Ref {
				return nil, fmt.Errorf("scene %q includes itself", item.Ref)
			}
		}
		ref := lookup(item.Ref)
		if ref == nil {
			return nil, fmt.Errorf("unknown scene %q", item.Ref)
		}
		sub, err := resolve(ref.Items, lookup, append(path, item.Ref))
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

// Target describes the display a scene is rendered for. The scene is
// rendered on a canvas of Width x Height; a display of a tiled group gets
// its part of it (Crop), all others the whole canvas.
type Target struct {
	Width    int
	Height   int
	Crop     image.Rectangle // empty: the whole canvas
	Rotation int             // degrees clockwise, applied to every frame
	Gamma    float64         // colour correction, 0 or 1 for none
	// WhiteBalance scales red, green and blue (0 to 1) before the gamma
	// correction; zero: none
	WhiteBalance [3]float64
	MaxBytes     int // animations are shrunk to this size, 0: no limit
}

// Fetch returns the bytes of an asset URL.
type Fetch func(ctx context.Context, url string) ([]byte, error)

// Dynamic tells whether an item's content changes over time (placeholders
// in canvas text).
func (item Item) Dynamic() bool {
	for _, op := range item.Layers {
		if HasPlaceholders(op.Text) {
			return true
		}
	}
	return false
}

// WithEffect returns the item with a random transition effect resolved
// (render.PickEffect).
func (item Item) WithEffect(r *rand.Rand) Item {
	if item.Transition != nil {
		tr := *item.Transition
		tr.Effect = render.PickEffect(tr.Effect, r)
		item.Transition = &tr
	}
	return item
}

// TransitionLength is how long an item's transition plays, 0 without one.
func (item Item) TransitionLength() time.Duration {
	if item.Transition == nil {
		return 0
	}
	if d, err := time.ParseDuration(item.Transition.Duration); err == nil {
		return d
	}
	return DefaultTransition
}

// renderCanvas renders an item on the target's whole canvas, before
// cropping, rotation and colour correction.
func renderCanvas(ctx context.Context, item Item, t Target, fetch Fetch, now time.Time) (*render.Media, error) {
	var media *render.Media
	switch item.Type {
	case "image", "animation":
		if item.URL == "" {
			return nil, errors.New("no url")
		}
		data, err := fetch(ctx, item.URL)
		if err != nil {
			return nil, err
		}
		if media, err = render.Decode(data); err != nil {
			return nil, fmt.Errorf("decode %s: %w", item.URL, err)
		}
		if media, err = render.Scale(media, t.Width, t.Height, item.Fit); err != nil {
			return nil, err
		}
	case "canvas":
		c := canvas.New(t.Width, t.Height)
		for _, op := range item.Layers {
			op.Text = Expand(op.Text, now, variablesFrom(ctx))
			if err := c.Apply(ctx, op, canvas.Fetch(fetch)); err != nil {
				return nil, fmt.Errorf("%s: %w", op.Op, err)
			}
		}
		media = c.Compose()
	default:
		return nil, fmt.Errorf("unknown item type %q", item.Type)
	}
	return media, nil
}

// finish cuts out the display's part and turns and corrects it.
func finish(media *render.Media, t Target) (*render.Media, error) {
	if !t.Crop.Empty() {
		media = render.Crop(media, t.Crop)
	}
	media, err := render.Rotate(media, t.Rotation)
	if err != nil {
		return nil, err
	}
	return t.Correct(media), nil
}

// Correct applies the target's white balance and gamma correction.
func (t Target) Correct(media *render.Media) *render.Media {
	wb := t.WhiteBalance
	if wb == [3]float64{} {
		wb = render.NoWhiteBalance
	}
	return render.Correct(media, t.Gamma, wb)
}

// Upload is a rendered item, encoded for the display.
type Upload struct {
	Type byte // idm.TypeImage or idm.TypeGIF
	Data []byte
}

// EstimateUpload is about how long uploading n bytes takes; the display
// freezes meanwhile (measured: 0.9 s per 4 KB chunk, see docs/HARDWARE.md).
func EstimateUpload(n int) time.Duration {
	return 300*time.Millisecond + time.Duration(n)*time.Second/4300
}

// EncodeLimited is Encode for a target: animations larger than its
// MaxBytes lose every second frame until they fit (the length stays).
func EncodeLimited(media *render.Media, t Target) (Upload, error) {
	for {
		u, err := Encode(media)
		if err != nil || t.MaxBytes <= 0 || len(u.Data) <= t.MaxBytes || len(media.Frames) < 2 {
			return u, err
		}
		media = render.HalveFrames(media)
	}
}

// Encode encodes media as PNG (still) or GIF (animation).
func Encode(media *render.Media) (Upload, error) {
	if media.Animated() {
		data, err := render.EncodeGIF(media)
		return Upload{Type: idm.TypeGIF, Data: data}, err
	}
	data, err := render.EncodePNG(media)
	return Upload{Type: idm.TypeImage, Data: data}, err
}

// Duration is how long an item stays on screen in live playback.
func Duration(item Item, media *render.Media) (time.Duration, error) {
	if item.Duration != "" {
		if item.Loops != 0 {
			return 0, errors.New("duration and loops are exclusive")
		}
		d, err := time.ParseDuration(item.Duration)
		if err == nil && d <= 0 {
			err = fmt.Errorf("duration %v is not positive", d)
		}
		return d, err
	}
	if !media.Animated() {
		return DefaultImageDuration, nil
	}
	return time.Duration(max(item.Loops, 1)) * media.Duration(), nil
}

// Stored is a scene compiled for the "stored" playback: one upload per
// storage slot, the display cycles through them on its own.
type Stored struct {
	Items []StoredItem
}

// StoredItem is the upload for one slot.
type StoredItem struct {
	Type    byte // idm.TypeImage or idm.TypeGIF
	Data    []byte
	Seconds uint16
}

// ErrNotStorable means the scene needs live playback.
var ErrNotStorable = errors.New("scene cannot be stored in the display's slots")

// CompileStored renders resolved scene items for one display's slots.
func CompileStored(ctx context.Context, items []Item, t Target, fetch Fetch) (*Stored, error) {
	if len(items) > idm.Slots {
		return nil, fmt.Errorf("%w: %d items, the display has %d slots", ErrNotStorable, len(items), idm.Slots)
	}
	for i, item := range items {
		if item.Dynamic() {
			return nil, fmt.Errorf("%w: item %d changes over time", ErrNotStorable, i+1)
		}
	}
	// Random transitions are picked once per scene content: the same for
	// every display of a group, and unchanged when the scene is compiled
	// again (a new pick would upload the item again).
	doc, _ := json.Marshal(items)
	h := fnv.New64a()
	h.Write(doc)
	seed := h.Sum64()

	resolved := make([]Item, len(items))
	for i, item := range items {
		resolved[i] = item.WithEffect(rand.New(rand.NewPCG(seed, uint64(i))))
	}
	out := &Stored{}
	for i := range resolved {
		si, err := compileItem(ctx, EntryAt(resolved, i), t, fetch)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
		out.Items = append(out.Items, si)
	}
	return out, nil
}

// EntryAt is item i of a scene with its neighbours (the scene loops).
func EntryAt(items []Item, i int) Entry {
	n := len(items)
	return Entry{Prev: items[(i+n-1)%n], Item: items[i], Next: items[(i+1)%n]}
}

func compileItem(ctx context.Context, e Entry, t Target, fetch Fetch) (StoredItem, error) {
	// a loop count is rounded up to the display's time step: the animation
	// keeps going until the next item starts
	media, duration, err := RenderTimeline(ctx, e, t, fetch, time.Now(), Timeline{Stored: true})
	if err != nil {
		return StoredItem{}, err
	}
	if duration%TimeStep != 0 || duration < TimeStep || duration.Seconds() > math.MaxUint16 {
		return StoredItem{}, fmt.Errorf("%w: duration %v is not a multiple of %v", ErrNotStorable, duration, TimeStep)
	}
	u, err := EncodeLimited(media, t)
	if err == nil && u.Type == idm.TypeImage {
		// Stills are stored as GIFs with one frame: while a still image is
		// in a slot, the displays reject GIFs over about 16 KB for other
		// slots (firmware 4.15, see docs/HARDWARE.md).
		u.Data, err = render.EncodeGIF(media)
		u.Type = idm.TypeGIF
	}
	return StoredItem{Type: u.Type, Data: u.Data, Seconds: uint16(duration.Seconds())}, err
}
