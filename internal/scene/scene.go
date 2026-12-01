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
	"image"
	"math"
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
	Type     string `json:"type"`               // image, animation, canvas, scene
	URL      string `json:"url,omitempty"`      // image, animation
	Duration string `json:"duration,omitempty"` // e.g. "10s"
	Loops    int    `json:"loops,omitempty"`    // animation: play this often
	Fit      string `json:"fit,omitempty"`      // contain (default), cover, stretch

	// canvas: draw operations as in interactive mode, on the screen's
	// canvas; text may contain placeholders, see Expand
	Layers []canvas.Op `json:"layers,omitempty"`

	Ref string `json:"ref,omitempty"` // scene: the ID of the scene to play here
}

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
// scenes, recursively.
func Resolve(s *Scene, lookup func(id string) *Scene) ([]Item, error) {
	return resolve(s.Items, lookup, nil)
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

// Render renders an item for a display at the given time: the media as it
// is uploaded, rotated and colour corrected.
func Render(ctx context.Context, item Item, t Target, fetch Fetch, now time.Time) (*render.Media, error) {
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
			op.Text = Expand(op.Text, now)
			if err := c.Apply(ctx, op, canvas.Fetch(fetch)); err != nil {
				return nil, fmt.Errorf("%s: %w", op.Op, err)
			}
		}
		media = c.Compose()
	default:
		return nil, fmt.Errorf("unknown item type %q", item.Type)
	}
	if !t.Crop.Empty() {
		media = render.Crop(media, t.Crop)
	}
	media, err := render.Rotate(media, t.Rotation)
	if err != nil {
		return nil, err
	}
	return render.Gamma(media, t.Gamma), nil
}

// Upload is a rendered item, encoded for the display.
type Upload struct {
	Type byte // idm.TypeImage or idm.TypeGIF
	Data []byte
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
	out := &Stored{}
	for i, item := range items {
		si, err := compileItem(ctx, item, t, fetch)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
		out.Items = append(out.Items, si)
	}
	return out, nil
}

func compileItem(ctx context.Context, item Item, t Target, fetch Fetch) (StoredItem, error) {
	media, err := Render(ctx, item, t, fetch, time.Now())
	if err != nil {
		return StoredItem{}, err
	}
	duration, err := Duration(item, media)
	if err != nil {
		return StoredItem{}, err
	}
	if item.Duration == "" && media.Animated() {
		// a loop count is rounded up to the display's time step: the
		// animation keeps looping until the next item starts
		duration = (duration + TimeStep - 1).Truncate(TimeStep)
	}
	if duration%TimeStep != 0 || duration < TimeStep || duration.Seconds() > math.MaxUint16 {
		return StoredItem{}, fmt.Errorf("%w: duration %v is not a multiple of %v", ErrNotStorable, duration, TimeStep)
	}
	u, err := Encode(media)
	return StoredItem{Type: u.Type, Data: u.Data, Seconds: uint16(duration.Seconds())}, err
}
