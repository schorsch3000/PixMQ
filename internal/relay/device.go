package relay

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"tinygo.org/x/bluetooth"
)

const (
	maxPacketSize = 509 // the official app writes 509 byte packets

	// busyGrace keeps the adapter free of scans and connects for a while after
	// the last message to or from a display: between the acknowledgement of an
	// upload chunk and the next chunk, nothing else may happen on the adapter.
	busyGrace = 3 * time.Second

	// The seen/<relay> topic carries a smoothed RSSI (single readings jump by
	// up to 10 dB). It is published when the smoothed value moved by
	// seenMinDelta, but not more often than seenMinAge, and at least every
	// seenMaxAge while the display is seen.
	seenSmoothing = 0.2
	seenMinDelta  = 5
	seenMinAge    = 10 * time.Second
	seenMaxAge    = time.Minute

	pollInterval = 2 * time.Second

	// freshScan is how long a scan result is good enough to connect without
	// scanning again.
	freshScan = 10 * time.Second

	// lostScanInterval replaces ScanInterval while a known display is not
	// connected, so it is found again soon after it comes back.
	lostScanInterval = 30 * time.Second
)

var (
	serviceUUID = bluetooth.New16BitUUID(0x00fa)
	writeUUID   = bluetooth.New16BitUUID(0xfa02)
	notifyUUID  = bluetooth.New16BitUUID(0xfa03)

	backoffSteps = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}
)

// device is everything the relay knows about one display. All fields are
// guarded by Relay.mu.
type device struct {
	id   string
	mac  string
	name string
	addr bluetooth.Address
	mfr  map[string]string // manufacturer data, company ID -> hex

	enabled    bool // from pixmq/config/device/<id>, default true
	configured bool // a config message was received

	infoPublished bool

	conn         *conn // nil while disconnected
	since        time.Time
	seenAt       time.Time // last time a scan saw it
	lastActivity time.Time // last tx or rx

	rssiAvg           float64 // smoothed RSSI, 0 until the first reading
	seenPublishedRSSI int16
	seenPublishedAt   time.Time

	failures    int
	nextAttempt time.Time
	freeSince   time.Time // first scan that found it free, zero while held
	deferred    bool      // waiting for a stronger relay, logged
}

// conn is an open connection to a display.
type conn struct {
	dev        bluetooth.Device
	write      bluetooth.DeviceCharacteristic
	notify     *bluetooth.DeviceCharacteristic
	packetSize int
	tx         chan []byte
	done       chan struct{}
}

type deviceInfo struct {
	V                int               `json:"v"`
	MAC              string            `json:"mac"`
	Name             string            `json:"name"`
	ManufacturerData map[string]string `json:"manufacturer_data,omitempty"`
}

type deviceStatus struct {
	V         int       `json:"v"`
	Connected bool      `json:"connected"`
	Relay     string    `json:"relay"`
	RSSI      int16     `json:"rssi,omitempty"`
	Since     time.Time `json:"since"`
}

type seenStatus struct {
	V    int       `json:"v"`
	RSSI int16     `json:"rssi"`
	At   time.Time `json:"at"`
}

// manage is the relay's main loop: it watches the connections and runs
// scans and connects whenever the adapter is idle.
func (r *Relay) manage(stop <-chan struct{}) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	r.scan() // find the displays in range before anything else
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		case <-r.wake:
		}
		r.checkConnections()
		if !r.adapterIdle() {
			continue
		}
		if due := r.dueForConnect(); len(due) > 0 {
			if time.Since(r.lastScanTime()) > freshScan {
				r.scan() // BlueZ only connects to devices it has seen recently
			}
		} else if time.Since(r.lastScanTime()) > r.scanInterval() {
			r.scan()
		}
		for _, d := range r.dueForConnect() {
			r.connect(d)
		}
	}
}

// scanInterval is ScanInterval, or lostScanInterval while a known, enabled
// display is not connected.
func (r *Relay) scanInterval() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.devices {
		if h := r.peers.holder(d.id); d.mac != "" && d.enabled && d.conn == nil && (h == "" || h == r.cfg.ID) {
			return min(r.cfg.ScanInterval, lostScanInterval)
		}
	}
	return r.cfg.ScanInterval
}

func (r *Relay) lastScanTime() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastScan
}

// adapterIdle tells whether no display had traffic recently.
func (r *Relay) adapterIdle() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.devices {
		if d.conn != nil && (len(d.conn.tx) > 0 || time.Since(d.lastActivity) < busyGrace) {
			return false
		}
	}
	return true
}

// dueForConnect returns the enabled, disconnected displays whose backoff has
// passed and that were seen by a recent scan, unless another relay holds
// them or may take them with a better signal (see peers).
func (r *Relay) dueForConnect() []*device {
	r.mu.Lock()
	defer r.mu.Unlock()
	var due []*device
	for _, d := range r.devices {
		if !d.enabled || d.conn != nil || d.seenAt.IsZero() || !time.Now().After(d.nextAttempt) ||
			time.Since(d.seenAt) >= freshScan+r.cfg.ScanDuration {
			continue
		}
		if h := r.peers.holder(d.id); h != "" && h != r.cfg.ID {
			continue
		}
		if s := r.peers.stronger(d.id, r.cfg.ID, int16(math.Round(d.rssiAvg))); s != "" && time.Since(d.freeSince) < preferWait {
			if !d.deferred {
				d.deferred = true
				r.log.Info("leaving the display to a stronger relay", "device", d.id, "relay", s, "rssi", int(math.Round(d.rssiAvg)), "for", preferWait)
			}
			continue
		}
		due = append(due, d)
	}
	return due
}

// scan looks for displays for ScanDuration. It holds the adapter exclusively.
func (r *Relay) scan() {
	r.adapterOp.Lock()
	defer r.adapterOp.Unlock()

	timer := time.AfterFunc(r.cfg.ScanDuration, func() { r.adapter.StopScan() })
	defer timer.Stop()
	err := r.adapter.Scan(func(_ *bluetooth.Adapter, res bluetooth.ScanResult) {
		if strings.HasPrefix(res.LocalName(), "IDM-") {
			r.seen(res)
		}
	})
	if err != nil {
		r.log.Warn("scan failed", "err", err)
	}
	r.mu.Lock()
	r.lastScan = time.Now()
	r.mu.Unlock()
}

func (r *Relay) seen(res bluetooth.ScanResult) {
	mac := res.Address.String()
	id := deviceID(mac)

	r.mu.Lock()
	defer r.mu.Unlock()
	d := r.devices[id]
	if d == nil {
		d = &device{id: id, enabled: true}
		r.devices[id] = d
	}
	if d.conn != nil {
		return // BlueZ reports connected displays from its cache, RSSI 0
	}
	if d.seenAt.IsZero() {
		if !d.configured {
			d.enabled = true
		}
		r.log.Info("discovered display", "device", id, "name", res.LocalName(), "rssi", res.RSSI)
	}
	d.mac, d.addr = mac, res.Address
	d.name = res.LocalName()
	d.seenAt = time.Now()
	if d.freeSince.IsZero() {
		d.freeSince = d.seenAt
	}
	if mfr := res.ManufacturerData(); len(mfr) > 0 {
		d.mfr = map[string]string{}
		for _, m := range mfr {
			d.mfr[fmt.Sprintf("%04x", m.CompanyID)] = hex.EncodeToString(m.Data)
		}
	}
	if !d.infoPublished {
		r.publishInfoLocked(d)
	}

	if res.RSSI == 0 {
		// BlueZ' cached entry of a display it is still connected to, e.g.
		// one a crashed relay left: no measurement
		return
	}
	if d.rssiAvg == 0 {
		d.rssiAvg = float64(res.RSSI)
	} else {
		d.rssiAvg += seenSmoothing * (float64(res.RSSI) - d.rssiAvg)
	}
	avg := int16(math.Round(d.rssiAvg))
	age := time.Since(d.seenPublishedAt)
	moved := math.Abs(float64(avg-d.seenPublishedRSSI)) >= seenMinDelta
	if d.seenPublishedAt.IsZero() || (moved && age > seenMinAge) || age > seenMaxAge {
		d.seenPublishedRSSI, d.seenPublishedAt = avg, time.Now()
		r.publish(r.topic("device", id, "seen", r.cfg.ID), true, seenStatus{V: 1, RSSI: avg, At: d.seenAt.UTC()})
	}
}

func (r *Relay) publishInfoLocked(d *device) {
	if d.mac == "" {
		return
	}
	d.infoPublished = true
	r.publish(r.topic("device", d.id, "info"), true, deviceInfo{V: 1, MAC: d.mac, Name: d.name, ManufacturerData: d.mfr})
}

func (r *Relay) publishStatusLocked(d *device) {
	if d.mac == "" || d.since.IsZero() {
		return
	}
	r.publish(r.topic("device", d.id, "status"), true, deviceStatus{
		V: 1, Connected: d.conn != nil, Relay: r.cfg.ID, RSSI: int16(math.Round(d.rssiAvg)), Since: d.since.UTC(),
	})
}

// connect opens the connection to a display and starts its writer.
func (r *Relay) connect(d *device) {
	r.adapterOp.Lock()
	defer r.adapterOp.Unlock()

	r.mu.Lock()
	addr, id := d.addr, d.id
	r.mu.Unlock()

	start := time.Now()
	c, err := r.open(addr)
	if err != nil {
		r.mu.Lock()
		wait := backoffSteps[min(d.failures, len(backoffSteps)-1)]
		d.failures++
		d.nextAttempt = time.Now().Add(wait)
		r.mu.Unlock()
		r.log.Warn("connect failed", "device", id, "err", err, "retry_in", wait)
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if !d.enabled {
		c.close()
		return
	}
	d.conn = c
	d.failures = 0
	d.freeSince, d.deferred = time.Time{}, false
	d.since = time.Now()
	d.lastActivity = time.Now()
	r.log.Info("connected", "device", id, "took", time.Since(start).Round(time.Millisecond), "packet_size", c.packetSize)
	r.publishStatusLocked(d)
	go r.writer(d, c)
}

func (r *Relay) open(addr bluetooth.Address) (*conn, error) {
	dev, err := r.adapter.Connect(addr, bluetooth.ConnectionParams{})
	if err != nil {
		return nil, err
	}
	c, err := r.setup(dev, addr)
	if err != nil {
		dev.Disconnect()
		return nil, err
	}
	return c, nil
}

func (r *Relay) setup(dev bluetooth.Device, addr bluetooth.Address) (*conn, error) {
	services, err := dev.DiscoverServices([]bluetooth.UUID{serviceUUID})
	if err != nil {
		return nil, fmt.Errorf("discover services: %w", err)
	}
	if len(services) == 0 {
		return nil, errors.New("service 0x00fa not found")
	}
	chars, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{writeUUID, notifyUUID})
	if err != nil {
		return nil, fmt.Errorf("discover characteristics: %w", err)
	}

	c := &conn{dev: dev, tx: make(chan []byte, txQueueSize), done: make(chan struct{})}
	id := deviceID(addr.String())
	for i := range chars {
		switch chars[i].UUID() {
		case writeUUID:
			c.write = chars[i]
		case notifyUUID:
			c.notify = &chars[i]
		}
	}
	if c.notify == nil || c.write.UUID() != writeUUID {
		return nil, errors.New("characteristics 0xfa02/0xfa03 not found")
	}
	if err := c.notify.EnableNotifications(func(buf []byte) { r.onNotification(id, buf) }); err != nil {
		c.notify.EnableNotifications(nil) // drop the signal handler of the failed attempt
		return nil, fmt.Errorf("enable notifications: %w", err)
	}

	c.packetSize = maxPacketSize
	if mtu, err := c.write.GetMTU(); err == nil && int(mtu)-3 < c.packetSize && mtu > 23 {
		c.packetSize = int(mtu) - 3
	}
	return c, nil
}

func (r *Relay) onNotification(id string, buf []byte) {
	r.mu.Lock()
	if d := r.devices[id]; d != nil {
		d.lastActivity = time.Now()
	}
	r.mu.Unlock()
	r.publish(r.topic("device", id, "rx"), false, append([]byte(nil), buf...))
}

// close ends the notifications and the connection. The notifications must
// be ended explicitly: the library keeps its D-Bus signal handler otherwise,
// and after a reconnect every notification would be delivered once more.
func (c *conn) close() {
	c.notify.EnableNotifications(nil)
	c.dev.Disconnect()
}

// writer writes the queued messages of one connection in order.
func (r *Relay) writer(d *device, c *conn) {
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.tx:
			start := time.Now()
			err := r.write(c, msg)
			res := result{V: 1, OK: err == nil, Bytes: len(msg), MS: time.Since(start).Milliseconds()}
			r.mu.Lock()
			d.lastActivity = time.Now()
			if err != nil {
				res.Error = err.Error()
				r.log.Warn("write failed", "device", d.id, "err", err)
			}
			r.publishResult(d.id, res)
			if err != nil && d.conn == c {
				r.dropLocked(d, "write failed")
			}
			r.mu.Unlock()
		}
	}
}

// write sends one message with response, split into packets. Scans and
// connects wait until it is done.
func (r *Relay) write(c *conn, msg []byte) error {
	r.adapterOp.RLock()
	defer r.adapterOp.RUnlock()
	for len(msg) > 0 {
		n := min(c.packetSize, len(msg))
		if _, err := c.write.Write(msg[:n]); err != nil {
			return err
		}
		msg = msg[n:]
	}
	return nil
}

// checkConnections notices displays that went away (BlueZ does not tell
// about remote disconnects through the library, so it is polled).
func (r *Relay) checkConnections() {
	r.mu.Lock()
	var open []*device
	for _, d := range r.devices {
		if d.conn != nil {
			open = append(open, d)
		}
	}
	r.mu.Unlock()

	for _, d := range open {
		r.mu.Lock()
		c := d.conn
		r.mu.Unlock()
		if c == nil {
			continue
		}
		if ok, err := c.dev.Connected(); err == nil && ok {
			continue
		}
		r.mu.Lock()
		if d.conn == c {
			r.dropLocked(d, "connection lost")
		}
		r.mu.Unlock()
	}
}

// dropLocked closes a connection, answers its queued messages with an error
// and schedules a reconnect.
func (r *Relay) dropLocked(d *device, reason string) {
	c := d.conn
	d.conn = nil
	d.since = time.Now()
	d.nextAttempt = time.Now().Add(backoffSteps[0])
	close(c.done)
	for {
		select {
		case msg := <-c.tx:
			r.publishResult(d.id, result{V: 1, Bytes: len(msg), Error: "not connected"})
			continue
		default:
		}
		break
	}
	go c.close()
	r.log.Warn("disconnected", "device", d.id, "reason", reason)
	r.publishStatusLocked(d)
}
