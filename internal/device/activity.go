package device

import (
	"fmt"
	"time"

	"github.com/schorsch3000/PixMQ/internal/idm"
)

// Activity is what a display is busy with, for showing it to people.
type Activity struct {
	Op      string    `json:"op,omitempty"`     // upload, command; empty: idle
	Detail  string    `json:"detail,omitempty"` // e.g. "slot 3", "brightness"
	Bytes   int       `json:"bytes,omitempty"`  // upload: sent so far
	Total   int       `json:"total,omitempty"`  // upload: size
	Attempt int       `json:"attempt,omitempty"`
	Started time.Time `json:"started,omitzero"`
	Waiting int       `json:"waiting"` // operations queued behind this one

	LastUpload *UploadRecord `json:"last_upload,omitempty"`
	LastError  *ErrorRecord  `json:"last_error,omitempty"`
}

// UploadRecord is a finished upload.
type UploadRecord struct {
	At      time.Time     `json:"at"`
	Target  string        `json:"target"` // "slot 3", "show now"
	Bytes   int           `json:"bytes"`
	Took    time.Duration `json:"took_ns"`
	Already bool          `json:"already"` // the display had it: finished after the first chunk
}

// ErrorRecord is the last operation that failed.
type ErrorRecord struct {
	At    time.Time `json:"at"`
	Op    string    `json:"op"`
	Error string    `json:"error"`
}

// Activity returns what the display is busy with and how its last upload
// and its last failure went.
func (d *Device) Activity() Activity {
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.activity
	a.Waiting = d.waiting
	return a
}

// begin waits for the display and records the operation; the returned
// function ends it with its error.
func (d *Device) begin(op, detail string) func(error) {
	d.mu.Lock()
	d.waiting++
	d.mu.Unlock()
	d.op.Lock()
	d.mu.Lock()
	d.waiting--
	d.activity.Op, d.activity.Detail, d.activity.Started = op, detail, time.Now()
	d.activity.Bytes, d.activity.Total, d.activity.Attempt = 0, 0, 0
	d.mu.Unlock()
	return func(err error) {
		d.mu.Lock()
		if err != nil {
			d.activity.LastError = &ErrorRecord{At: time.Now(), Op: op + " " + detail, Error: err.Error()}
		}
		d.activity.Op, d.activity.Detail = "", ""
		d.activity.Bytes, d.activity.Total, d.activity.Attempt = 0, 0, 0
		d.mu.Unlock()
		d.op.Unlock()
	}
}

func (d *Device) progress(sent, total, attempt int) {
	d.mu.Lock()
	d.activity.Bytes, d.activity.Total, d.activity.Attempt = sent, total, attempt
	d.mu.Unlock()
}

func target(index byte) string {
	if index == idm.IndexShowNow {
		return "show now"
	}
	return fmt.Sprintf("slot %d", index)
}

// commandName names a command for people.
func commandName(msg []byte) string {
	if len(msg) < 4 {
		return "command"
	}
	switch [2]byte{msg[2], msg[3]} {
	case [2]byte{0x04, 0x80}:
		return "brightness"
	case [2]byte{0x07, 0x01}:
		return "screen on/off"
	case [2]byte{0x02, 0x01}:
		return "delete slots"
	case [2]byte{0x01, 0x80}:
		return "set clock"
	}
	return fmt.Sprintf("command %02x %02x", msg[2], msg[3])
}
