package juggler

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/canvas"
	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/idm"
)

// What the Juggler knows beyond the config is kept in retained topics, so a
// restarted Juggler continues where the last one stopped instead of
// uploading everything again (which restarts the slot cycles):
//
//	pixmq/juggler/device/<id>         what the display holds (slotSnapshot)
//	pixmq/juggler/screen/<id>/layers  the draw operations of interactive mode

// slotSnapshot is pixmq/juggler/device/<id>. It is valid for one relay
// connection: after a reconnect the display may have rebooted or been
// used by another program.
type slotSnapshot struct {
	V     int                  `json:"v"`
	Since time.Time            `json:"since"` // the relay status' "since"
	Used  int                  `json:"used"`  // slots 0 to used-1 hold the scene, the others are empty
	Slots map[byte]device.Slot `json:"slots"`
}

// layerLog is pixmq/juggler/screen/<id>/layers: the operations that rebuild
// the layers of an interactive screen.
type layerLog struct {
	V      int         `json:"v"`
	Width  int         `json:"width"`
	Height int         `json:"height"`
	Ops    []canvas.Op `json:"ops"`
}

// maxLayerOps limits the operations kept per screen; beyond that the
// layers are not restored after a restart.
const maxLayerOps = 2000

// slotPublishDelay collects the slot changes of a burst of uploads.
var slotPublishDelay = time.Second // shortened by tests

func (j *Juggler) onSlotSnapshot(topic string, payload []byte) {
	id := strings.TrimPrefix(topic, j.topic("juggler", "device")+"/")
	var snap slotSnapshot
	if len(payload) == 0 || json.Unmarshal(payload, &snap) != nil {
		return
	}
	j.mu.Lock()
	j.snapshots[id] = snap
	j.mu.Unlock()
}

// restoreSlots takes over the saved slot knowledge of a display that just
// connected, if it belongs to this connection.
func (j *Juggler) restoreSlots(d *device.Device) {
	j.mu.Lock()
	snap, ok := j.snapshots[d.ID]
	j.mu.Unlock()
	if !ok || !d.RestoreSlots(snap.Since, snap.Slots) {
		return
	}
	j.mu.Lock()
	j.slots[d.ID] = &slotState{since: snap.Since, used: snap.Used}
	j.mu.Unlock()
	j.log.Info("slot knowledge restored", "device", d.ID, "slots", len(snap.Slots))
}

// slotsChanged publishes a display's slot knowledge soon, at most once per
// slotPublishDelay (live playback changes it every second).
func (j *Juggler) slotsChanged(d *device.Device) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.slotPublish[d.ID] {
		return
	}
	j.slotPublish[d.ID] = true
	time.AfterFunc(slotPublishDelay, func() {
		since, slots := d.Slots()
		j.mu.Lock()
		delete(j.slotPublish, d.ID)
		used := idm.Slots // unknown: a stored scene cleans all slots
		if st := j.slots[d.ID]; st != nil && st.since.Equal(since) {
			used = st.used
		}
		j.mu.Unlock()
		j.publish(j.topic("juggler", "device", d.ID), true, slotSnapshot{V: 1, Since: since, Used: used, Slots: slots})
	})
}

func (j *Juggler) onLayerLog(topic string, payload []byte) {
	screen := strings.TrimSuffix(strings.TrimPrefix(topic, j.topic("juggler", "screen")+"/"), "/layers")
	var l layerLog
	if len(payload) == 0 || json.Unmarshal(payload, &l) != nil {
		return
	}
	j.mu.Lock()
	if j.canvases[screen] == nil { // only what a former Juggler left
		j.layerLogs[screen] = l
	}
	j.mu.Unlock()
}

// recordOp adds an applied operation to a layer log, dropping what a clear
// or remove made obsolete.
func recordOp(ops []canvas.Op, op canvas.Op) []canvas.Op {
	op.ID = ""
	layer := func(o canvas.Op) string {
		if o.Layer == "" {
			return "main"
		}
		return o.Layer
	}
	switch op.Op {
	case "remove", "clear":
		var kept []canvas.Op
		first := -1
		for _, o := range ops {
			if layer(o) == layer(op) {
				if first < 0 {
					first = len(kept)
				}
				continue
			}
			kept = append(kept, o)
		}
		if op.Op == "clear" {
			// keep the layer's place in the stack: an empty layer where it began
			if first < 0 {
				first = len(kept)
			}
			kept = append(kept[:first], append([]canvas.Op{op}, kept[first:]...)...)
		}
		return kept
	}
	return append(ops, op)
}
