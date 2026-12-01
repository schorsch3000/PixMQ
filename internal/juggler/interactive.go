package juggler

import (
	"context"
	"hash/crc32"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
)

// drawSettle collects draw operations that arrive together into one upload.
const drawSettle = 50 * time.Millisecond

// drawResult is pixmq/screen/<id>/result, the answer to a draw operation.
type drawResult struct {
	V     int    `json:"v"`
	ID    string `json:"id,omitempty"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// mode returns the configured mode of a screen.
func (j *Juggler) mode(screen string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.screens[screen].Mode
}

// onDraw queues draw operations for a screen in interactive mode.
func (j *Juggler) onDraw(_ mqtt.Client, msg mqtt.Message) {
	screen := strings.TrimSuffix(strings.TrimPrefix(msg.Topic(), j.topic("screen")+"/"), "/draw")
	ops, err := canvas.ParseOps(msg.Payload())
	if err != nil {
		j.publishResult(screen, drawResult{V: 1, Error: "invalid draw operation: " + err.Error()})
		return
	}
	j.mu.Lock()
	interactive := j.screens[screen].Mode == "interactive"
	if interactive {
		j.drawQueue[screen] = append(j.drawQueue[screen], ops...)
	}
	j.mu.Unlock()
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

	j.mu.Lock()
	ops := j.drawQueue[p.screen]
	delete(j.drawQueue, p.screen)
	c := j.canvases[p.screen]
	if width > 0 {
		if c == nil {
			c = canvas.New(width, height)
			j.canvases[p.screen] = c
		} else if w, h := c.Size(); w != width || h != height {
			j.log.Info("screen size changed, layers cleared", "screen", p.screen, "size", [2]int{width, height})
			c = canvas.New(width, height)
			j.canvases[p.screen] = c
		}
	}
	j.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), applyTimeout)
	defer cancel()
	for _, op := range ops {
		if c == nil {
			j.publishResult(p.screen, drawResult{V: 1, ID: op.ID, Error: "no display connected"})
			continue
		}
		res := drawResult{V: 1, ID: op.ID, OK: true}
		if err := c.Apply(ctx, op, j.assets.Get); err != nil {
			res.OK, res.Error = false, err.Error()
		}
		j.publishResult(p.screen, res)
	}
	if c == nil || len(ready) == 0 {
		j.publishState(p, state)
		return nil
	}
	state.Layers = c.Layers()

	composed := c.Compose()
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
	}
	if len(uploads) > 0 {
		var targets []*member
		for m := range uploads {
			targets = append(targets, m)
		}
		start := time.Now()
		err := uploadTogether(targets, func(m *member) error {
			u := uploads[m]
			return m.d.Upload(ctx, u.kind, u.data, idm.IndexShowNow, 0)
		})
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
	media = render.Gamma(media, t.Gamma)
	if media.Animated() {
		data, err := render.EncodeGIF(media)
		return upload{kind: idm.TypeGIF, data: data}, err
	}
	data, err := render.EncodePNG(media)
	return upload{kind: idm.TypeImage, data: data}, err
}
