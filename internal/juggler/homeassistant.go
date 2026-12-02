package juggler

import (
	"fmt"
	"slices"
	"time"
)

// Home Assistant MQTT discovery: every display and every group becomes a
// Home Assistant device with a light (power, brightness), a scene select
// and a mode select, all backed by the screen's cmd and state topics.

var discoverySettle = 2 * time.Second // shortened by tests

// kickDiscovery schedules publishing the discovery documents. It never
// blocks.
func (j *Juggler) kickDiscovery() {
	if j.cfg.HAPrefix == "" {
		return
	}
	select {
	case j.discoveryWake <- struct{}{}:
	default:
	}
}

func (j *Juggler) discoveryLoop() {
	for range j.discoveryWake {
		time.Sleep(discoverySettle)
		j.publishDiscovery()
	}
}

type haDevice struct {
	Identifiers  []string `json:"identifiers"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer"`
	Model        string   `json:"model"`
}

// publishDiscovery publishes the discovery documents of all screens and
// removes those of screens that are gone.
func (j *Juggler) publishDiscovery() {
	type screenInfo struct {
		id, name, model string
	}
	var screens []screenInfo
	for _, d := range j.bus.Devices() {
		if d.Info().MAC == "" {
			continue // not a display a relay has seen
		}
		j.mu.Lock()
		name, _ := j.deviceConfigs[d.ID]["name"].(string)
		size := j.sizeLocked(d.ID)
		j.mu.Unlock()
		if name == "" {
			name = d.Info().Name
		}
		model := "iDotMatrix"
		if size > 0 {
			model = fmt.Sprintf("iDotMatrix %dx%d", size, size)
		}
		screens = append(screens, screenInfo{d.ID, name, model})
	}
	j.mu.Lock()
	for id, g := range j.groups {
		name := g.Name
		if name == "" {
			name = id
		}
		screens = append(screens, screenInfo{id, name, "PixMQ " + g.Type + " group"})
	}
	var scenes []string
	for id := range j.scenes {
		scenes = append(scenes, id)
	}
	j.mu.Unlock()
	slices.Sort(scenes)

	published := map[string]bool{}
	for _, s := range screens {
		base := j.topic("screen", s.id)
		device := haDevice{Identifiers: []string{"pixmq_" + s.id}, Name: s.name, Manufacturer: "PixMQ", Model: s.model}
		common := map[string]any{
			"availability_topic":    j.topic("juggler", "status"),
			"availability_template": "{{ 'online' if value_json.online else 'offline' }}",
			"device":                device,
			"qos":                   qos,
		}
		entity := func(component, key string, doc map[string]any) {
			for k, v := range common {
				doc[k] = v
			}
			doc["unique_id"] = "pixmq_" + s.id + "_" + key
			topic := j.cfg.HAPrefix + "/" + component + "/pixmq_" + s.id + "/" + key + "/config"
			published[topic] = true
			j.publish(topic, true, doc)
		}

		entity("light", "light", map[string]any{
			"name":                      "Display",
			"command_topic":             base + "/cmd/power",
			"payload_on":                "on",
			"payload_off":               "off",
			"state_topic":               base + "/state",
			"state_value_template":      "{{ 'on' if value_json.power else 'off' }}",
			"brightness_command_topic":  base + "/cmd/brightness",
			"brightness_scale":          100,
			"brightness_state_topic":    base + "/state",
			"brightness_value_template": "{{ value_json.brightness | default(100) }}",
		})
		// A separate brightness entity: some Home Assistant versions (2022.6
		// tested) show no brightness slider for the light.
		entity("number", "brightness", map[string]any{
			"name":                "Brightness",
			"command_topic":       base + "/cmd/brightness",
			"state_topic":         base + "/state",
			"value_template":      "{{ value_json.brightness | default(100) }}",
			"min":                 5,
			"max":                 100,
			"step":                5,
			"unit_of_measurement": "%",
			"icon":                "mdi:brightness-6",
		})
		entity("select", "mode", map[string]any{
			"name":           "Mode",
			"command_topic":  base + "/cmd/mode",
			"state_topic":    base + "/state",
			"value_template": "{{ value_json.mode }}",
			"options":        []string{"scene", "interactive"},
		})
		if len(scenes) > 0 {
			entity("select", "scene", map[string]any{
				"name":           "Scene",
				"command_topic":  base + "/cmd/scene",
				"state_topic":    base + "/state",
				"value_template": "{{ value_json.scene | default('') }}",
				"options":        scenes,
			})
		}
	}

	j.mu.Lock()
	old := j.discovery
	j.discovery = published
	j.mu.Unlock()
	for topic := range old {
		if !published[topic] {
			j.broker.Send(topic, true, nil) // remove the entity
		}
	}
}
