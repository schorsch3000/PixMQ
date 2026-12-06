package juggler

import (
	"context"
	"errors"
	"image"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

// Previews show in the web interface what a screen shows, or what a scene
// would look like: as GIFs on the screen's canvas, without rotation and
// colour correction (those are for the LEDs, not for a monitor).

const (
	previewItemMax = 8 * time.Second // longer items are cut in a preview
	previewFrames  = 3000
	previewTimeout = 30 * time.Second
)

// canvasSizeLocked is the canvas of a screen: the group canvas of a tiled
// group, the first member of a mirror group, else the display's panel; 32
// if unknown.
func (j *Juggler) canvasSizeLocked(screen string) (int, int) {
	w, h := 0, 0
	if g, ok := j.groups[screen]; ok {
		var canvas image.Rectangle
		for _, m := range g.Members {
			size := j.sizeLocked(m.Device)
			if g.Type == "tiled" {
				canvas = canvas.Union(image.Rect(m.X, m.Y, m.X+size, m.Y+size))
			} else if w == 0 {
				w, h = size, size
			}
		}
		if g.Type == "tiled" {
			w, h = canvas.Max.X, canvas.Max.Y
		}
	} else {
		w = j.sizeLocked(screen)
		h = w
	}
	if w <= 0 || h <= 0 {
		return 32, 32
	}
	return w, h
}

// previewScene renders the items of a scene one after the other, each with
// its transition, for at most previewItemMax. seed picks the random
// effects and now is the time of clocks: the same make the same preview.
func (j *Juggler) previewScene(ctx context.Context, sc *scene.Scene, w, h int, seed uint64, now time.Time) (*render.Media, error) {
	items, err := scene.Resolve(sc, j.scene)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("no items")
	}
	t := scene.Target{Width: w, Height: h}
	ctx = scene.WithVariables(ctx, j.variable)
	r := rand.New(rand.NewPCG(seed, 0))
	out := &render.Media{}
	for i, item := range items {
		prev := items[(i+len(items)-1)%len(items)]
		media, duration, err := scene.RenderEntry(ctx, prev, item.WithEffect(r), t, j.fetch, now)
		if err != nil {
			return nil, errItem{i + 1, err}
		}
		show := min(duration, previewItemMax)
		if !media.Animated() {
			out.Frames = append(out.Frames, render.Frame{Image: media.Frames[0].Image, Delay: show})
			continue
		}
		for shown := time.Duration(0); shown < show && len(out.Frames) < previewFrames; {
			for _, f := range media.Frames {
				if shown >= show || len(out.Frames) >= previewFrames {
					break
				}
				out.Frames = append(out.Frames, f)
				shown += f.Delay
			}
		}
	}
	return out, nil
}

type errItem struct {
	n   int
	err error
}

func (e errItem) Error() string { return "item " + strconv.Itoa(e.n) + ": " + e.err.Error() }

// httpScreenPreview is what a screen shows: the picture of interactive
// mode, or its scene.
func (j *Juggler) httpScreenPreview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	j.mu.Lock()
	cfg, ok := j.screens[id]
	picture := j.pictures[id]
	sc := j.scenes[cfg.Scene]
	width, height := j.canvasSizeLocked(id)
	j.mu.Unlock()
	switch {
	case !ok:
		httpError(w, http.StatusNotFound, "no such screen (or it has no screen config)")
	case cfg.Mode == "interactive":
		if picture == nil {
			picture = blank(width, height)
		}
		writeMedia(w, r, picture)
	case sc == nil:
		httpError(w, http.StatusNotFound, "the screen's scene does not exist")
	default:
		ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
		defer cancel()
		media, err := j.previewScene(ctx, sc, width, height, rand.Uint64(), time.Now())
		if err != nil {
			httpError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeMedia(w, r, media)
	}
}

// httpPreview renders a scene document from the request body, e.g. while
// it is edited: on the canvas of ?screen=<id>, or ?size=<w>x<h> (default
// 32x32). The answer names the seed of the random effects and the time it
// rendered (X-Preview-Seed, X-Preview-Time in Unix ms); ?seed= and ?at=
// render the same preview again, e.g. in another format (see writeMedia).
func (j *Juggler) httpPreview(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	sc, err := scene.Parse(body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	width, height := 32, 32
	if s := r.URL.Query().Get("screen"); s != "" {
		j.mu.Lock()
		width, height = j.canvasSizeLocked(s)
		j.mu.Unlock()
	} else if s := r.URL.Query().Get("size"); s != "" {
		ws, hs, _ := strings.Cut(s, "x")
		width, _ = strconv.Atoi(ws)
		height, _ = strconv.Atoi(hs)
		if width <= 0 || height <= 0 || width > 512 || height > 512 {
			httpError(w, http.StatusBadRequest, "size: want <width>x<height>, at most 512x512")
			return
		}
	}
	seed := rand.Uint64()
	if s := r.URL.Query().Get("seed"); s != "" {
		if seed, err = strconv.ParseUint(s, 10, 64); err != nil {
			httpError(w, http.StatusBadRequest, "seed: "+err.Error())
			return
		}
	}
	now := time.Now()
	if s := r.URL.Query().Get("at"); s != "" {
		ms, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			httpError(w, http.StatusBadRequest, "at: want Unix milliseconds")
			return
		}
		now = time.UnixMilli(ms)
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	media, err := j.previewScene(ctx, sc, width, height, seed, now)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.Header().Set("X-Preview-Seed", strconv.FormatUint(seed, 10))
	w.Header().Set("X-Preview-Time", strconv.FormatInt(now.UnixMilli(), 10))
	writeMedia(w, r, media)
}

// httpGrid enlarges a picture with gaps between the pixels like the LED
// panel (render.Grid): the request body, or the picture of ?url=.
func (j *Juggler) httpGrid(w http.ResponseWriter, r *http.Request) {
	var data []byte
	var err error
	if url := r.URL.Query().Get("url"); url != "" {
		ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
		defer cancel()
		data, err = j.fetch(ctx, url)
	} else {
		data, err = io.ReadAll(io.LimitReader(r.Body, 32<<20))
	}
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	out, typ, err := render.Grid(data, r.URL.Query().Get("format"))
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(out)
}

func blank(w, h int) *render.Media {
	return &render.Media{Frames: []render.Frame{{Image: image.NewRGBA(image.Rect(0, 0, w, h))}}}
}

// writeMedia answers with a preview as a GIF, or as ?format= apng or webp
// (all colours), enlarged with gaps between the LEDs with ?grid=1.
// X-Colors is how many colours it has: a GIF keeps 256, and one more is
// the black of the gaps.
func writeMedia(w http.ResponseWriter, r *http.Request, m *render.Media) {
	grid := r.URL.Query().Get("grid") == "1"
	data, typ, err := render.Encode(m, r.URL.Query().Get("format"), grid)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("X-Colors", strconv.Itoa(render.Colors(m, 1<<16)))
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}

// httpMedia describes a picture a scene may use (?url=): its size, frames
// and the length of one loop, as the Juggler decodes it.
func (j *Juggler) httpMedia(w http.ResponseWriter, r *http.Request) {
	url := r.URL.Query().Get("url")
	if url == "" {
		httpError(w, http.StatusBadRequest, "url missing")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	data, err := j.fetch(ctx, url)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	m, err := render.Decode(data)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	b := m.Frames[0].Image.Bounds()
	httpJSON(w, http.StatusOK, map[string]any{
		"width": b.Dx(), "height": b.Dy(), "frames": len(m.Frames), "duration_ms": m.Duration().Milliseconds(),
	})
}

// httpInfo tells the web interface what this Juggler supports.
func (j *Juggler) httpInfo(w http.ResponseWriter, r *http.Request) {
	httpJSON(w, http.StatusOK, map[string]any{
		"version":     j.cfg.Version,
		"effects":     append(append([]string(nil), render.Effects...), render.RandomEffects...),
		"uploads":     j.uploads != nil,
		"file_urls":   j.cfg.AllowFileURLs,
		"ha_prefix":   j.cfg.HAPrefix,
		"time_step_s": int(scene.TimeStep.Seconds()),
		"fonts":       canvas.Fonts(),
	})
}
