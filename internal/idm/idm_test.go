package idm

import (
	"bytes"
	"encoding/hex"
	"hash/crc32"
	"testing"
	"time"
)

func TestCommands(t *testing.T) {
	tests := []struct {
		name string
		got  []byte
		want string
	}{
		// values from docs/DEVICE-PROTOCOL.md of the reference client
		{"brightness", Brightness(50), "0500048032"},
		{"screen on", ScreenOn(true), "0500070101"},
		{"delete all slots", DeleteSlots(0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11), "110002010c000102030405060708090a0b"},
		// Monday 2026-11-30 19:06:50
		{"set time", SetTime(time.Date(2026, 11, 30, 19, 6, 50, 0, time.Local)), "0b0001801a0b1e01130632"},
	}
	for _, tt := range tests {
		if got := hex.EncodeToString(tt.got); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestUploadChunks(t *testing.T) {
	data := bytes.Repeat([]byte{0xab}, ChunkSize+10)
	chunks := UploadChunks(TypeGIF, data, IndexShowNow, 5)
	if len(chunks) != 2 {
		t.Fatalf("got %d chunks, want 2", len(chunks))
	}
	crc := crc32.ChecksumIEEE(data)
	for i, want := range []struct {
		size  int
		first byte
	}{{ChunkSize + 16, 0}, {10 + 16, 2}} {
		c := chunks[i]
		if len(c) != want.size || int(c[0])|int(c[1])<<8 != want.size {
			t.Errorf("chunk %d: length %d, header says %d, want %d", i, len(c), int(c[0])|int(c[1])<<8, want.size)
		}
		if c[2] != TypeGIF || c[3] != 0 || c[4] != want.first {
			t.Errorf("chunk %d: type/continuation bytes % x", i, c[2:5])
		}
		if total := uint32(c[5]) | uint32(c[6])<<8 | uint32(c[7])<<16 | uint32(c[8])<<24; total != uint32(len(data)) {
			t.Errorf("chunk %d: total %d", i, total)
		}
		if got := uint32(c[9]) | uint32(c[10])<<8 | uint32(c[11])<<16 | uint32(c[12])<<24; got != crc {
			t.Errorf("chunk %d: crc %08x, want %08x", i, got, crc)
		}
		if c[13] != 5 || c[14] != 0 || c[15] != IndexShowNow {
			t.Errorf("chunk %d: display time/index bytes % x", i, c[13:16])
		}
	}
}

func TestParse(t *testing.T) {
	if s, ok := ParseUploadAck(TypeGIF, []byte{5, 0, 1, 0, 3}); !ok || s != UploadFinished {
		t.Errorf("finished: %v %v", s, ok)
	}
	if _, ok := ParseUploadAck(TypeImage, []byte{5, 0, 1, 0, 3}); ok {
		t.Error("ack of another type accepted")
	}
	if accepted, ok := ParseAck(Brightness(200), []byte{5, 0, 4, 0x80, 0}); !ok || accepted {
		t.Errorf("rejected brightness: %v %v", accepted, ok)
	}
	info, ok := ParseDeviceInfo([]byte{0x09, 0x00, 0x01, 0x80, 0x04, 0x0f, 0x01, 0x03, 0x00})
	if !ok || info.Firmware != "4.15" || info.Size != 32 || info.Protected {
		t.Errorf("device info: %+v %v", info, ok)
	}
}

func TestParseAdvertisement(t *testing.T) {
	adv, ok := ParseAdvertisement([]byte{0x00, 0x70, 0x03, 0x04, 0x0f, 0x00, 0x01, 0x04})
	if !ok || adv.Firmware != "4.15" || adv.ScreenType != 3 || adv.Size != 32 {
		t.Errorf("advertisement: %+v %v", adv, ok)
	}
}

func TestParseDeviceInfoStrict(t *testing.T) {
	for _, n := range [][]byte{
		{0x09, 0x00, 0x01, 0x80, 0x04, 0x0f, 0x01, 0x03},             // short
		{0x09, 0x00, 0x01, 0x80, 0x04, 0x0f, 0x01, 0x03, 0x00, 0x00}, // long
		{0x09, 0x01, 0x01, 0x80, 0x04, 0x0f, 0x01, 0x03, 0x00},       // length high byte
	} {
		if _, ok := ParseDeviceInfo(n); ok {
			t.Errorf("% x accepted as device info", n)
		}
	}
}
