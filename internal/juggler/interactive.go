package juggler

import (
	"context"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

// drawSettle collects draw operations that arrive together into one upload.
var drawSettle = 50 * time.Millisecond

// drawResult is pixmq/screen/<id>/result, the answer to a draw operation.
type drawResult struct {
	V       int    `json:"v"`
	ID      string `json:"id,omitempty"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Warning string `json:"warning,omitempty"`
}

// slowUpload is the upload time from which results and states warn.
const slowUpload = 5 * time.Second

// mode returns the configured mode of a screen.
func (j *Juggler) mode(screen string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.screens[screen].Mode
}

// onDraw queues draw operations for a screen in interactive mode.
func (j *Juggler) onDraw(topic string, payload []byte) {
	screen := strings.TrimSuffix(strings.TrimPrefix(topic, j.topic("screen")+"/"), "/draw")
	ops, err := canvas.ParseOps(payload)
	if err != nil {
		j.publishResult(screen, drawResult{V: 1, Error: "invalid draw operation: " + err.Error()})
		return
	}
	j.draw(screen, ops)
}

// draw queues operations for a screen (MQTT or HTTP); the results come
// through publishResult.
func (j *Juggler) draw(screen string, ops []canvas.Op) {
	j.mu.Lock()
	interactive := j.screens[screen].Mode == "interactive"
	var dropped []canvas.Op
	if interactive {
		q := append(j.drawQueue[screen], ops...)
		if n := len(q) - maxLayerOps; n > 0 { // nobody draws on it, e.g. no display connected
			dropped, q = q[:n], q[n:]
		}
		j.drawQueue[screen] = q
	}
	j.mu.Unlock()
	for _, op := range dropped {
		j.publishResult(screen, drawResult{V: 1, ID: op.ID, Error: "dropped: too many operations waiting for a display"})
	}
	if !interactive {
		for _, op := range ops {
			j.publishResult(screen, drawResult{V: 1, ID: op.ID, Error: "not in interactive mode"})
		}
		return
	}
	j.kick(screen)
}

func (j *Juggler) publishResult(screen string, r drawResult) {
	j.publish(j.topic("screen", screen, "result"), false, r)
	if r.ID == "" {
		return
	}
	j.mu.Lock()
	ch := j.waiters[screen+"/"+r.ID]
	delete(j.waiters, screen+"/"+r.ID)
	j.mu.Unlock()
	if ch != nil {
		ch <- r // buffered
	}
}

// applyInteractive runs the queued draw operations and shows the composed
// layers on the screen's displays with "show now".
func (j *Juggler) applyInteractive(p *player, groupType string, ready []*member, state screenState) error {
	width, height := 0, 0
	for _, m := range ready {
		switch groupType {
		case "tiled":
			width, height = m.target.Width, m.target.Height // the group canvas
		default: // single display or mirror: the first display's size
			if width == 0 {
				width, height = m.target.Width, m.target.Height
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), applyTimeout)
	defer cancel()

	j.mu.Lock()
	if width == 0 {
		// no display ready yet (e.g. just after a restart): the operations
		// wait; the display's bootstrap kicks again
		j.mu.Unlock()
		j.publishState(p, state)
		return nil
	}
	ops := j.drawQueue[p.screen]
	delete(j.drawQueue, p.screen)
	c := j.canvases[p.screen]
	saved := j.layerLogs[p.screen]
	var replay []canvas.Op
	changed := false // the layer log must be published
	if width > 0 {
		if c == nil {
			c = canvas.New(width, height)
			j.canvases[p.screen] = c
			if saved.Width == width && saved.Height == height {
				replay = saved.Ops // the layers a former Juggler left
			} else {
				saved = layerLog{}
			}
		} else if w, h := c.Size(); w != width || h != height {
			j.log.Info("screen size changed, layers cleared", "screen", p.screen, "size", [2]int{width, height})
			c = canvas.New(width, height)
			j.canvases[p.screen] = c
			saved, changed = layerLog{}, true
		}
	}
	j.mu.Unlock()

	for _, op := range replay {
		if err := c.Apply(ctx, op, canvas.Fetch(j.fetch)); err != nil {
			j.log.Warn("restoring a layer", "screen", p.screen, "op", op.Op, "err", err)
		}
	}
	log := layerLog{V: 1, Width: width, Height: height, Ops: saved.Ops}
	// a transition shows the change from the picture before the operations
	var transition *canvas.Transition
	var before *render.Media
	for _, op := range ops {
		if op.Transition != nil {
			transition = op.Transition
		}
	}
	if transition != nil {
		before = c.Compose()
	}

	var results []drawResult
	for _, op := range ops {
		res := drawResult{V: 1, ID: op.ID, OK: true}
		if err := c.Apply(ctx, op, canvas.Fetch(j.fetch)); err != nil {
			res.OK, res.Error = false, err.Error()
		} else {
			log.Ops = recordOp(log.Ops, op)
			changed = true
		}
		results = append(results, res)
	}
	// the results go out before the upload, with a warning if it is long
	warning := ""
	defer func() {
		for _, res := range results {
			res.Warning = warning
			j.publishResult(p.screen, res)
		}
	}()
	if changed {
		j.mu.Lock()
		j.layerLogs[p.screen] = log
		j.mu.Unlock()
		if len(log.Ops) <= maxLayerOps {
			j.publish(j.topic("juggler", "screen", p.screen, "layers"), true, log)
		} else {
			j.log.Warn("too many draw operations to keep the layers over a restart", "screen", p.screen, "ops", len(log.Ops))
			j.broker.Send(j.topic("juggler", "screen", p.screen, "layers"), true, nil)
		}
	}
	state.Layers = c.Layers()

	done := j.prepare(ready)
	defer done()
	composed := c.Compose()
	j.mu.Lock()
	j.pictures[p.screen] = composed
	j.mu.Unlock()
	var lead *render.Media // the transition, shown before the new picture
	var leadTime time.Duration
	if transition != nil {
		var err error
		if lead, leadTime, err = transitionMedia(before, composed, *transition); err != nil {
			warning = "shown without transition: " + err.Error() // the operations themselves ran
		}
	}
	uploads := make(map[*member]upload)
	for _, m := range ready {
		u, err := frameFor(composed, m, groupType)
		if err != nil {
			state.Error = err.Error()
			j.publishState(p, state)
			return nil
		}
		if s, ok := m.d.Slot(idm.IndexShowNow); ok && s.Type == u.kind && s.CRC == crc32.ChecksumIEEE(u.data) {
			continue // already shown
		}
		uploads[m] = u
		if d := scene.EstimateUpload(len(u.data)); d > slowUpload {
			warning = fmt.Sprintf("the upload of %d KB takes about %.0f s, the display freezes meanwhile; max_kb in the device config shrinks animations", len(u.data)/1024, d.Seconds())
		}
	}
	for _, res := range results {
		res.Warning = warning
		j.publishResult(p.screen, res)
	}
	results = nil
	if len(uploads) > 0 {
		var targets []*member
		for m := range uploads {
			targets = append(targets, m)
		}
		start := time.Now()
		var err error
		if lead != nil {
			leads := map[*member]upload{}
			for _, m := range targets {
				if leads[m], err = frameFor(lead, m, groupType); err != nil {
					state.Error = err.Error()
					j.publishState(p, state)
					return nil
				}
			}
			err = uploadTogether(targets, func(m *member) error {
				u := leads[m]
				return m.d.Upload(ctx, u.kind, u.data, idm.IndexShowNow, 0)
			})
			if err == nil {
				// an upload stops a playing GIF: let the transition finish
				sleep(ctx, leadTime)
			}
		}
		if err == nil {
			err = uploadTogether(targets, func(m *member) error {
				u := uploads[m]
				return m.d.Upload(ctx, u.kind, u.data, idm.IndexShowNow, 0)
			})
		}
		if err != nil {
			state.Error = err.Error()
			j.publishState(p, state)
			return err
		}
		j.log.Debug("interactive update", "screen", p.screen, "displays", len(targets), "took", time.Since(start).Round(time.Millisecond))
	}
	j.publishState(p, state)
	return nil
}

type upload struct {
	kind byte
	data []byte
}

// frameFor renders the composed canvas for one display: its part of a tiled
// canvas, scaled for a mirror member of another size, rotated, corrected.
func frameFor(composed *render.Media, m *member, groupType string) (upload, error) {
	media := composed
	t := m.target
	w, h := media.Frames[0].Image.Bounds().Dx(), media.Frames[0].Image.Bounds().Dy()
	switch {
	case groupType == "tiled":
		media = render.Crop(media, t.Crop)
	case w != t.Width || h != t.Height:
		var err error
		if media, err = render.Scale(media, t.Width, t.Height, render.Contain); err != nil {
			return upload{}, err
		}
	}
	media, err := render.Rotate(media, t.Rotation)
	if err != nil {
		return upload{}, err
	}
	u, err := scene.EncodeLimited(t.Correct(media), t)
	return upload{kind: u.Type, data: u.Data}, err
}

// transitionMedia renders the transition between two compositions, ending
// on the new picture (held, so the GIF does not loop back meanwhile). It
// returns the media and how long the transition plays.
func transitionMedia(before, after *render.Media, tr canvas.Transition) (*render.Media, time.Duration, error) {
	length := scene.DefaultTransition
	if tr.Duration != "" {
		var err error
		if length, err = time.ParseDuration(tr.Duration); err != nil {
			return nil, 0, fmt.Errorf("transition: %w", err)
		}
	}
	effect := render.PickEffect(tr.Effect, rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	from := before.Frames[len(before.Frames)-1].Image
	to := after.Frames[0].Image
	frames, err := render.Transition(from, to, effect, length)
	if err != nil {
		return nil, 0, err
	}
	m := &render.Media{Frames: frames}
	shown := m.Duration()
	m.Frames = append(m.Frames, render.Frame{Image: to, Delay: 10 * time.Second})
	return m, shown, nil
}
