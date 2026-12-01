// Package scene parses scenes (pixmq/config/scene/<id>) and compiles them
// into what a display plays. See DESIGN.md, "Scenes".
package scene

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"pixmq/internal/idm"
	"pixmq/internal/render"
)

// Scene is a playlist, played in a loop.
type Scene struct {
	V     int    `json:"v"`
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

// Item is one entry of a scene.
type Item struct {
	Type     string `json:"type"` // image, animation
	URL      string `json:"url"`
	Duration string `json:"duration,omitempty"` // e.g. "10s"
	Loops    int    `json:"loops,omitempty"`    // animation: play this often
	Fit      string `json:"fit,omitempty"`      // contain (default), cover, stretch
}

// TimeStep is the resolution of the display time in the slot cycle: the
// display rounds the display time down to a multiple of 5 s, and skips
// stills (plays GIFs once) below 5 s. See docs/HARDWARE.md.
const TimeStep = 5 * time.Second

// DefaultImageDuration applies to images without a duration.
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

// ErrNotStorable means the scene needs live playback, which is not
// implemented yet.
var ErrNotStorable = errors.New("scene cannot be stored in the display's slots")

// CompileStored renders a scene for one display.
func CompileStored(ctx context.Context, s *Scene, t Target, fetch Fetch) (*Stored, error) {
	if len(s.Items) > idm.Slots {
		return nil, fmt.Errorf("%w: %d items, the display has %d slots", ErrNotStorable, len(s.Items), idm.Slots)
	}
	out := &Stored{}
	for i, item := range s.Items {
		si, err := compileItem(ctx, item, t, fetch)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i+1, err)
		}
		out.Items = append(out.Items, si)
	}
	return out, nil
}

func compileItem(ctx context.Context, item Item, t Target, fetch Fetch) (StoredItem, error) {
	if item.Type != "image" && item.Type != "animation" {
		return StoredItem{}, fmt.Errorf("%w: item type %q", ErrNotStorable, item.Type)
	}
	if item.URL == "" {
		return StoredItem{}, errors.New("no url")
	}
	data, err := fetch(ctx, item.URL)
	if err != nil {
		return StoredItem{}, err
	}
	media, err := render.Decode(data)
	if err != nil {
		return StoredItem{}, fmt.Errorf("decode %s: %w", item.URL, err)
	}
	if media, err = render.Scale(media, t.Width, t.Height, item.Fit); err != nil {
		return StoredItem{}, err
	}
	if !t.Crop.Empty() {
		media = render.Crop(media, t.Crop)
	}
	if media, err = render.Rotate(media, t.Rotation); err != nil {
		return StoredItem{}, err
	}
	media = render.Gamma(media, t.Gamma)

	duration, err := itemDuration(item, media)
	if err != nil {
		return StoredItem{}, err
	}
	if duration%TimeStep != 0 || duration < TimeStep || duration.Seconds() > math.MaxUint16 {
		return StoredItem{}, fmt.Errorf("%w: duration %v is not a multiple of %v", ErrNotStorable, duration, TimeStep)
	}
	seconds := duration.Seconds()

	si := StoredItem{Seconds: uint16(seconds)}
	if media.Animated() {
		si.Type = idm.TypeGIF
		si.Data, err = render.EncodeGIF(media)
	} else {
		si.Type = idm.TypeImage
		si.Data, err = render.EncodePNG(media)
	}
	return si, err
}

// itemDuration is how long an item stays on screen. A loop count is
// rounded up to the display's time step: the animation keeps looping until
// the next item starts.
func itemDuration(item Item, media *render.Media) (time.Duration, error) {
	if item.Duration != "" {
		if item.Loops != 0 {
			return 0, errors.New("duration and loops are exclusive")
		}
		d, err := time.ParseDuration(item.Duration)
		if err != nil {
			return 0, err
		}
		return d, nil
	}
	if !media.Animated() {
		return DefaultImageDuration, nil
	}
	loops := max(item.Loops, 1)
	d := time.Duration(loops) * media.Duration()
	return (d + TimeStep - 1).Truncate(TimeStep), nil
}
