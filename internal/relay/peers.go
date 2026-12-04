package relay

import (
	"encoding/json"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Several relays may be in range of the same display. There is no
// coordinator: every relay follows the others' topics and applies the same
// rules (DESIGN.md, "Several relays"):
//
//   - A display is held by the relay its status names while that relay is
//     online. Only the holder answers tx and publishes the display's status.
//     A connected display does not advertise, so the others cannot even see
//     it.
//   - A free display is taken by whoever connects first, except that a
//     relay waits up to preferWait while another online relay saw the
//     display preferMargin dB stronger, to give that one the chance.
//   - Displays are never taken away from a holder: every connect shows the
//     connection animation.

const (
	preferMargin = 6 // dB
	preferWait   = 90 * time.Second
)

// peers is what the relay knows from the other relays' topics. Guarded by
// Relay.mu.
type peers struct {
	online map[string]bool                  // relay ID -> online; missing: unknown
	status map[string]deviceStatus          // device ID -> last status, from any relay
	seen   map[string]map[string]seenStatus // device ID -> relay ID -> last seen
}

func newPeers() peers {
	return peers{online: map[string]bool{}, status: map[string]deviceStatus{}, seen: map[string]map[string]seenStatus{}}
}

// holder returns the relay that holds a display, "" if none. A relay whose
// status is unknown counts as online.
func (p *peers) holder(id string) string {
	s, ok := p.status[id]
	if !ok || !s.Connected {
		return ""
	}
	if online, known := p.online[s.Relay]; known && !online {
		return ""
	}
	return s.Relay
}

// stronger returns another online relay that saw the display at least
// preferMargin dB stronger than rssi, "" if none.
func (p *peers) stronger(id, self string, rssi int16) string {
	for relay, s := range p.seen[id] {
		if relay != self && p.online[relay] && s.RSSI >= rssi+preferMargin {
			return relay
		}
	}
	return ""
}

func (r *Relay) subscribePeers(c mqtt.Client) {
	c.Subscribe(r.topic("relay", "+", "status"), qos, r.onRelayStatus)
	c.Subscribe(r.topic("device", "+", "status"), qos, r.onDeviceStatus)
	c.Subscribe(r.topic("device", "+", "seen", "+"), qos, r.onSeen)
	c.Subscribe(r.topic("device", "+", "info"), qos, r.onInfo)
}

func (r *Relay) onRelayStatus(_ mqtt.Client, msg mqtt.Message) {
	relay := topicPart(msg.Topic(), r.cfg.Prefix, 1)
	var s relayStatus
	if relay == r.cfg.ID || json.Unmarshal(msg.Payload(), &s) != nil {
		return
	}
	r.mu.Lock()
	r.peers.online[relay] = s.Online
	r.mu.Unlock()
}

func (r *Relay) onDeviceStatus(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 1)
	var s deviceStatus
	if len(msg.Payload()) > 0 && json.Unmarshal(msg.Payload(), &s) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.peers.status[id] = s
	d := r.devices[id]
	switch {
	case s.Connected && s.Relay == r.cfg.ID && s.Since.Before(r.started) && (d == nil || d.conn == nil):
		// left over from before a restart or crash of this relay
		s.Connected, s.Since = false, time.Now().UTC()
		r.peers.status[id] = s
		r.publish(r.topic("device", id, "status"), true, s)
	case d != nil && s.Connected && s.Relay != r.cfg.ID:
		d.freeSince, d.deferred = time.Time{}, false // taken by another relay
	}
}

func (r *Relay) onSeen(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 1)
	relay := topicPart(msg.Topic(), r.cfg.Prefix, 3)
	var s seenStatus
	if relay == r.cfg.ID || json.Unmarshal(msg.Payload(), &s) != nil {
		return
	}
	r.mu.Lock()
	if r.peers.seen[id] == nil {
		r.peers.seen[id] = map[string]seenStatus{}
	}
	r.peers.seen[id][relay] = s
	r.mu.Unlock()
}

// onInfo learns displays other relays (or this one before a restart) found,
// so that they count as known: while nobody holds them, they are looked for
// every lostScanInterval.
func (r *Relay) onInfo(_ mqtt.Client, msg mqtt.Message) {
	id := topicPart(msg.Topic(), r.cfg.Prefix, 1)
	var info deviceInfo
	if json.Unmarshal(msg.Payload(), &info) != nil || info.MAC == "" || deviceID(info.MAC) != id {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[id]
	if d == nil {
		d = &device{id: id, enabled: true}
		r.devices[id] = d
	}
	if d.mac == "" {
		d.mac, d.name, d.mfr = info.MAC, info.Name, info.ManufacturerData
		d.infoPublished = true // already there
	}
}
