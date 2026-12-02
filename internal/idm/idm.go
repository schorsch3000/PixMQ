// Package idm builds and parses iDotMatrix protocol messages.
//
// Messages are byte slices as they are written to characteristic 0xfa02;
// replies are the notifications of 0xfa03. Source of the protocol:
// https://github.com/IOKernel/idotmatrix-api-client (docs/DEVICE-PROTOCOL.md),
// verified findings in docs/HARDWARE.md.
package idm

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"time"
)

// Upload types (third byte of an upload header and of its acknowledgement).
const (
	TypeGIF   byte = 1
	TypeImage byte = 2 // static image: PNG or raw RGB
)

// IndexShowNow is the upload index that shows an item right away. Indexes 0
// to 11 are the storage slots the display cycles through.
const (
	IndexShowNow byte = 13
	Slots             = 12
)

// ChunkSize is the size of the data in one upload chunk. Each chunk is
// acknowledged by the display before the next one may be sent.
const ChunkSize = 4096

const uploadHeaderSize = 16

// UploadChunks splits an upload into messages: chunks of at most ChunkSize
// bytes, each with a 16 byte header. displaySeconds is how long the item
// stays on screen in the slot cycle.
func UploadChunks(uploadType byte, data []byte, index byte, displaySeconds uint16) [][]byte {
	total := uint32(len(data))
	crc := crc32.ChecksumIEEE(data)
	var chunks [][]byte
	for offset := 0; offset < len(data); offset += ChunkSize {
		part := data[offset:min(offset+ChunkSize, len(data))]
		msg := make([]byte, uploadHeaderSize, uploadHeaderSize+len(part))
		binary.LittleEndian.PutUint16(msg[0:], uint16(uploadHeaderSize+len(part)))
		msg[2] = uploadType
		if offset > 0 {
			msg[4] = 2 // continuation
		}
		binary.LittleEndian.PutUint32(msg[5:], total)
		binary.LittleEndian.PutUint32(msg[9:], crc)
		binary.LittleEndian.PutUint16(msg[13:], displaySeconds)
		msg[15] = index
		chunks = append(chunks, append(msg, part...))
	}
	return chunks
}

// UploadStatus is the display's answer to an upload chunk.
type UploadStatus int

const (
	UploadNext     UploadStatus = iota + 1 // send the next chunk
	UploadFinished                         // done, or the display already had the data
	UploadRejected                         // not ready (0) or no space (2)
)

// ParseUploadAck interprets "05 00 <type> 00 <status>". ok is false for
// notifications that are not upload acknowledgements of that type.
func ParseUploadAck(uploadType byte, n []byte) (status UploadStatus, ok bool) {
	if len(n) < 5 || n[0] != 5 || n[1] != 0 || n[2] != uploadType || n[3] != 0 {
		return 0, false
	}
	switch n[4] {
	case 1:
		return UploadNext, true
	case 3:
		return UploadFinished, true
	default:
		return UploadRejected, true
	}
}

// command builds "<length(2)> <command> <subcommand> <payload...>".
func command(cmd, sub byte, payload ...byte) []byte {
	msg := make([]byte, 4, 4+len(payload))
	binary.LittleEndian.PutUint16(msg, uint16(4+len(payload)))
	msg[2], msg[3] = cmd, sub
	return append(msg, payload...)
}

// SetTime sets the clock of the display. The display answers with its
// device info, see ParseDeviceInfo.
func SetTime(t time.Time) []byte {
	weekday := (int(t.Weekday())+6)%7 + 1 // Monday = 1
	return command(0x01, 0x80, byte(t.Year()%100), byte(t.Month()), byte(t.Day()), byte(weekday),
		byte(t.Hour()), byte(t.Minute()), byte(t.Second()))
}

// Brightness sets the brightness in percent (5 to 100).
func Brightness(percent int) []byte {
	return command(0x04, 0x80, byte(min(max(percent, 5), 100)))
}

// ScreenOn switches the screen on or off.
func ScreenOn(on bool) []byte {
	var b byte
	if on {
		b = 1
	}
	return command(0x07, 0x01, b)
}

// DeleteSlots empties storage slots.
func DeleteSlots(slots ...byte) []byte {
	return command(0x02, 0x01, append([]byte{byte(len(slots))}, slots...)...)
}

// ParseAck interprets "05 00 <command> <subcommand> <status>", the answer to
// most commands. ok is false for other notifications.
func ParseAck(msg, n []byte) (accepted, ok bool) {
	if len(msg) < 4 || len(n) != 5 || n[0] != 5 || n[1] != 0 || n[2] != msg[2] || n[3] != msg[3] {
		return false, false
	}
	return n[4] == 1, true
}

// DeviceInfo is the answer to SetTime.
type DeviceInfo struct {
	Firmware   string
	ScreenType byte
	Size       int // panel width and height in pixels, 0 if unknown
	Protected  bool
	Raw        []byte // the notification
}

// CompanyID is the manufacturer data key of the displays' advertisement, as
// the relay publishes it (hex).
const CompanyID = "5254"

// Advertisement is what the manufacturer data of the advertisement tells
// before connecting. The meaning of the bytes is inferred from two
// firmware versions (docs/HARDWARE.md), not documented.
type Advertisement struct {
	Firmware   string
	ScreenType byte
	Size       int // 0 if unknown
}

// ParseAdvertisement interprets manufacturer data like
// "00 70 03 04 0f 00 01 04": screen type 3, firmware 4.15.
func ParseAdvertisement(data []byte) (Advertisement, bool) {
	if len(data) < 5 {
		return Advertisement{}, false
	}
	return Advertisement{
		Firmware:   fmt.Sprintf("%d.%02d", data[3], data[4]),
		ScreenType: data[2],
		Size:       screenSize(data[2]),
	}, true
}

func screenSize(screenType byte) int {
	switch screenType {
	case 1:
		return 16
	case 3:
		return 32
	case 4:
		return 64
	}
	return 0
}

// ParseDeviceInfo interprets "09 00 01 80 <major> <minor> <?> <type> <password>".
func ParseDeviceInfo(n []byte) (DeviceInfo, bool) {
	if len(n) != 9 || n[0] != 9 || n[1] != 0 || n[2] != 0x01 || n[3] != 0x80 {
		return DeviceInfo{}, false
	}
	info := DeviceInfo{
		Firmware:   fmt.Sprintf("%d.%02d", n[4], n[5]),
		ScreenType: n[7],
		Size:       screenSize(n[7]),
		Protected:  n[8] == 1,
		Raw:        n,
	}
	return info, true
}
