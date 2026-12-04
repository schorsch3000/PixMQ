package juggler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"time"

	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/render"
	"github.com/schorsch3000/PixMQ/internal/scene"
)

// liveErrorPause is the wait after an item failed, before the next one.
const liveErrorPause = 5 * time.Second

// Dynamic items are rendered for the next full second and uploaded ahead of
// it by the time an upload takes, so a clock changes on the second. The
// upload time is measured; initialUploadLead is the estimate before that.
const (
	initialUploadLead = 300 * time.Millisecond
	maxUploadLead     = 800 * time.Millisecond
)

// liveRun is a running live playback of a screen.
type liveRun struct {
	key    string // what it plays where; a change restarts it
	cancel context.CancelFunc
	done   chan struct{}
}

// scene returns a scene by ID, nil if unknown.
func (j *Juggler) scene(id string) *scene.Scene {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.scenes[id]
}

// startLive starts the live playback of items on the members, unless it
// already runs unchanged. Called by the player goroutine.
func (j *Juggler) startLive(p *player, items []scene.Item, members []*member) {
	key, _ := json.Marshal(items)
	keyText := string(key)
	for _, m := range members {
		keyText += fmt.Sprintf("|%s %+v", m.d.ID, m.target)
	}
	if p.live != nil && p.live.key == keyText {
		return
	}
	j.stopLive(p)
	ctx, cancel := context.WithCancel(scene.WithVariables(context.Background(), j.variable))
	run := &liveRun{key: keyText, cancel: cancel, done: make(chan struct{})}
	p.live = run
	j.log.Info("live playback", "screen", p.screen, "items", len(items), "displays", len(members))
	go func() {
		defer close(run.done)
		j.runLive(ctx, p.screen, items, members)
	}()
}

// stopLive ends the live playback of a screen, if any.
func (j *Juggler) stopLive(p *player) {
	if p.live == nil {
		return
	}
	p.live.cancel()
	<-p.live.done
	p.live = nil
}

// runLive plays the items in a loop until ctx ends.
func (j *Juggler) runLive(ctx context.Context, screen string, items []scene.Item, members []*member) {
	lead := initialUploadLead
	for ctx.Err() == nil {
		for i, item := range items {
			prev := items[(i+len(items)-1)%len(items)]
			if err := j.playLive(ctx, prev, item, members, &lead); err != nil && ctx.Err() == nil {
				j.log.Warn("live item failed", "screen", screen, "type", item.Type, "err", err)
				sleep(ctx, liveErrorPause)
			}
			if ctx.Err() != nil {
				return
			}
		}
	}
}

// playLive shows one item with "show now" for its duration, the first time
// with its transition from prev. Dynamic items are rendered again for every
// second and uploaded when they changed; lead is the measured upload time.
func (j *Juggler) playLive(ctx context.Context, prev, item scene.Item, members []*member, lead *time.Duration) error {
	// a random transition is picked anew on every pass, the same for all
	// displays of a group
	item = item.WithEffect(rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))
	start := time.Now()
	var end time.Time
	var duration time.Duration    // the item's, set by its first rendering
	shown := map[*member]uint32{} // CRC of what this item put on the display
	warned := false
	renderAt := start // the time the content is rendered for
	for {
		now := renderAt
		uploads := map[*member]scene.Upload{}
		for _, m := range members {
			if !m.d.Connected() || j.calibrating(m.d.ID) {
				continue
			}
			current, showing := m.d.Slot(idm.IndexShowNow)
			if !item.Dynamic() && !end.IsZero() && showing && current.CRC == shown[m] {
				continue // unchanged still or animation, nothing to render
			}
			if _, entered := shown[m]; entered && time.Now().Before(start.Add(item.TransitionLength())) {
				continue // let the transition play before updating
			}
			var media *render.Media
			var err error
			done := j.prepare([]*member{m})
			if _, entered := shown[m]; !entered {
				var d time.Duration
				media, d, err = scene.RenderEntry(ctx, prev, item, m.target, j.fetch, now)
				if err == nil && end.IsZero() {
					end, duration = start.Add(d), d
				}
			} else {
				media, err = scene.Render(ctx, item, m.target, j.fetch, now)
			}
			done()
			if err != nil {
				return err
			}
			u, err := scene.EncodeLimited(media, m.target)
			if err != nil {
				return err
			}
			if d := scene.EstimateUpload(len(u.Data)); d > slowUpload && !warned {
				warned = true
				j.log.Warn("live item uploads slowly, the display freezes meanwhile", "type", item.Type, "kb", len(u.Data)/1024, "seconds", d.Round(time.Second))
			}
			crc := crc32.ChecksumIEEE(u.Data)
			shown[m] = crc
			if showing && current.CRC == crc && current.Type == u.Type {
				continue
			}
			uploads[m] = u
		}
		if len(uploads) > 0 {
			var targets []*member
			for m := range uploads {
				targets = append(targets, m)
			}
			began := time.Now()
			err := uploadTogether(targets, func(m *member) error {
				u := uploads[m]
				return m.d.Upload(ctx, u.Type, u.Data, idm.IndexShowNow, 0)
			})
			if err != nil && !onlyNotConnected(err) {
				return err
			}
			if err == nil && item.Dynamic() {
				took := time.Since(began)
				*lead = min((*lead*7+took*3)/10, maxUploadLead)
			}
		}
		if end.IsZero() {
			end = start.Add(scene.DefaultImageDuration) // no display to render for
		} else if duration > 0 {
			// the item's time runs from when the displays have it: a large
			// animation takes many seconds to upload, and the display
			// stands still meanwhile; without this it would hardly play
			// before the next upload freezes it again
			if after := time.Now().Add(duration); after.After(end) {
				end = after
			}
			duration = 0
		}

		next := renderAt.Truncate(time.Second).Add(time.Second)
		for !next.After(time.Now()) { // fell behind: skip to the coming second
			next = next.Add(time.Second)
		}
		if !next.Before(end) {
			sleep(ctx, time.Until(end))
			return nil
		}
		if !sleep(ctx, time.Until(next.Add(-*lead))) {
			return nil
		}
		renderAt = next
	}
}

// onlyNotConnected tells whether err only reports displays that went away;
// they get the item when they are back.
func onlyNotConnected(err error) bool {
	var joined interface{ Unwrap() []error }
	if errors.As(err, &joined) {
		for _, e := range joined.Unwrap() {
			if e != nil && !errors.Is(e, device.ErrNotConnected) {
				return false
			}
		}
		return true
	}
	return errors.Is(err, device.ErrNotConnected)
}

// sleep waits for d or until ctx ends; false if ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
