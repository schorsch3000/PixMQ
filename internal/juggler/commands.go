package juggler

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

const controlTimeout = 30 * time.Second

// controlState is what power and brightness a display got on its current
// connection. Guarded by Juggler.mu.
type controlState struct {
	since      time.Time
	power      *bool
	brightness int
}

// onCommand handles pixmq/screen/<id>/cmd/<command>. Commands change the
// screen config, so the desired state is kept in MQTT and restored after
// a display reboot; the config handler then applies it.
func (j *Juggler) onCommand(topic string, payload []byte) {
	rest := strings.TrimPrefix(topic, j.topic("screen")+"/")
	screen, command, _ := strings.Cut(rest, "/cmd/")
	value := strings.Trim(strings.TrimSpace(string(payload)), `"`)
	j.publishResult(screen, j.command(screen, command, value))
}

// command runs a screen command (MQTT or HTTP).
func (j *Juggler) command(screen, command, value string) drawResult {
	changes, err := commandChanges(command, value)
	if err != nil {
		return drawResult{V: 1, Error: err.Error()}
	}
	if command == "scene" {
		j.mu.Lock()
		_, known := j.scenes[value]
		j.mu.Unlock()
		if !known {
			return drawResult{V: 1, Error: fmt.Sprintf("unknown scene %q", value)}
		}
	}

	j.mu.Lock()
	doc := map[string]any{"v": 1}
	for k, v := range j.screenDocs[screen] {
		doc[k] = v
	}
	for k, v := range changes {
		doc[k] = v
	}
	j.mu.Unlock()
	j.publish(j.topic("config", "screen", screen), true, doc)
	return drawResult{V: 1, OK: true}
}

// commandChanges turns a command into the screen config fields it sets.
func commandChanges(command, value string) (map[string]any, error) {
	switch command {
	case "power":
		switch strings.ToLower(value) {
		case "on", "1", "true":
			return map[string]any{"power": true}, nil
		case "off", "0", "false":
			return map[string]any{"power": false}, nil
		}
		return nil, fmt.Errorf("power: %q is not on or off", value)
	case "brightness":
		f, err := strconv.ParseFloat(value, 64) // Home Assistant may send "60.0"
		if err != nil {
			return nil, fmt.Errorf("brightness: %q is not a number", value)
		}
		v := int(math.Round(f))
		if v <= 0 {
			return map[string]any{"power": false}, nil
		}
		return map[string]any{"brightness": min(max(v, 5), 100), "power": true}, nil
	case "scene":
		if value == "" {
			return nil, errors.New("scene: no scene ID")
		}
		return map[string]any{"mode": "scene", "scene": value}, nil
	case "mode":
		if value != "scene" && value != "interactive" {
			return nil, fmt.Errorf("mode: %q is not scene or interactive", value)
		}
		return map[string]any{"mode": value}, nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

// applyControls sends power and brightness to the displays that do not
// have them yet on their current connection.
func (j *Juggler) applyControls(members []*member, cfg screenConfig) error {
	ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
	defer cancel()
	var errs []error
	for _, m := range members {
		since := m.d.Status().Since
		j.mu.Lock()
		cs := j.controls[m.d.ID]
		if cs == nil || !cs.since.Equal(since) {
			cs = &controlState{since: since}
			j.controls[m.d.ID] = cs
		}
		power, brightness := cs.power, cs.brightness
		j.mu.Unlock()

		if cfg.Brightness > 0 && cfg.Brightness != brightness {
			if err := m.d.Command(ctx, idm.Brightness(cfg.Brightness)); err != nil {
				errs = append(errs, fmt.Errorf("%s: brightness: %w", m.d.ID, err))
			} else {
				brightness = cfg.Brightness
			}
		}
		if cfg.Power != nil && (power == nil || *power != *cfg.Power) {
			if err := m.d.Command(ctx, idm.ScreenOn(*cfg.Power)); err != nil {
				errs = append(errs, fmt.Errorf("%s: power: %w", m.d.ID, err))
			} else {
				power = cfg.Power
			}
		}
		j.mu.Lock()
		cs.power, cs.brightness = power, brightness
		j.mu.Unlock()
	}
	return errors.Join(errs...)
}
