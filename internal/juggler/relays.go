package juggler

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/device"
)

// relayView is a relay in the HTTP API: its status, the displays it holds
// and the displays its scans found.
type relayView struct {
	device.Relay
	Known    bool            `json:"known"` // its status topic exists
	Displays []relayDisplay  `json:"displays"`
	Sees     []relaySighting `json:"sees"`
}

type relayDisplay struct {
	ID    string    `json:"id"`
	RSSI  int       `json:"rssi,omitempty"`
	Since time.Time `json:"since"`
}

type relaySighting struct {
	ID     string    `json:"id"`
	RSSI   int       `json:"rssi"`
	At     time.Time `json:"at"`
	HeldBy string    `json:"held_by,omitempty"` // the relay connected to it, if any
}

// httpRelayForget removes what an offline relay left on the broker: its
// status and what its scans saw. It shows up again when it comes back.
func (j *Juggler) httpRelayForget(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	known := false
	for _, rl := range j.bus.Relays() {
		if rl.ID == id {
			if rl.Online {
				httpError(w, http.StatusConflict, "the relay is online; stop it first")
				return
			}
			known = true
		}
	}
	var topics []string
	for _, d := range j.bus.Devices() {
		if _, ok := j.bus.SeenBy(d.ID)[id]; ok {
			topics = append(topics, j.topic("device", d.ID, "seen", id))
		}
	}
	if !known && len(topics) == 0 {
		httpError(w, http.StatusNotFound, "no such relay")
		return
	}
	for _, t := range append(topics, j.topic("relay", id, "status")) {
		if err := j.broker.Publish(t, true, nil); err != nil {
			httpError(w, http.StatusBadGateway, "broker: "+err.Error())
			return
		}
	}
	j.log.Info("relay forgotten", "relay", id)
	w.WriteHeader(http.StatusNoContent)
}

// httpReconnect asks the relays to try a disconnected display again now,
// instead of after their waiting time.
func (j *Juggler) httpReconnect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	i := slices.IndexFunc(j.bus.Devices(), func(d *device.Device) bool { return d.ID == id && d.Info().MAC != "" })
	if i < 0 {
		httpError(w, http.StatusNotFound, "no such display")
		return
	}
	if j.bus.Device(id).Connected() {
		httpError(w, http.StatusConflict, "the display is connected")
		return
	}
	if err := j.broker.Publish(j.topic("device", id, "reconnect"), false, []byte(`{"v":1}`)); err != nil {
		httpError(w, http.StatusBadGateway, "broker: "+err.Error())
		return
	}
	j.log.Info("reconnect requested", "device", id)
	w.WriteHeader(http.StatusAccepted)
}

func (j *Juggler) httpRelays(w http.ResponseWriter, r *http.Request) {
	views := map[string]*relayView{}
	view := func(id string) *relayView {
		if views[id] == nil {
			views[id] = &relayView{Relay: device.Relay{ID: id}, Displays: []relayDisplay{}, Sees: []relaySighting{}}
		}
		return views[id]
	}
	for _, rl := range j.bus.Relays() {
		v := view(rl.ID)
		v.Relay, v.Known = rl, true
	}
	for _, d := range j.bus.Devices() {
		st := d.Status()
		holder := ""
		if d.Connected() && st.Relay != "" {
			holder = st.Relay
			view(holder).Displays = append(view(holder).Displays, relayDisplay{ID: d.ID, RSSI: st.RSSI, Since: st.Since})
		}
		for relay, s := range j.bus.SeenBy(d.ID) {
			view(relay).Sees = append(view(relay).Sees, relaySighting{ID: d.ID, RSSI: s.RSSI, At: s.At, HeldBy: holder})
		}
	}
	list := make([]relayView, 0, len(views))
	for _, v := range views {
		slices.SortFunc(v.Displays, func(a, b relayDisplay) int { return strings.Compare(a.ID, b.ID) })
		slices.SortFunc(v.Sees, func(a, b relaySighting) int { return b.RSSI - a.RSSI })
		list = append(list, *v)
	}
	slices.SortFunc(list, func(a, b relayView) int { return strings.Compare(a.ID, b.ID) })
	httpJSON(w, http.StatusOK, list)
}
