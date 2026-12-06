package render

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"time"

	"github.com/HugoSmits86/nativewebp"
)

// Formats are the formats Encode writes. GIF has at most 256 colours;
// APNG and WebP (lossless) keep all of them.
var Formats = []string{"gif", "apng", "webp"}

// Encode writes m as a GIF (default), an APNG or a lossless WebP, on
// black like on the panel; grid enlarges it with gaps between the pixels
// (see Grid). It returns the picture and its content type.
func Encode(m *Media, format string, grid bool) ([]byte, string, error) {
	if len(m.Frames) == 0 {
		return nil, "", errors.New("no frames")
	}
	switch format {
	case "", "gif":
		if grid {
			return gridGIF(m)
		}
		data, err := EncodeGIF(m)
		return data, "image/gif", err
	case "apng", "webp":
	default:
		return nil, "", fmt.Errorf("unknown format %q, want one of %v", format, Formats)
	}
	frames := make([]*image.RGBA, len(m.Frames))
	for i, f := range m.Frames {
		frames[i] = opaque(f.Image)
		if grid {
			b := frames[i].Bounds()
			cell, gap := gridCell(b.Dx(), b.Dy())
			frames[i] = gridRGBA(frames[i], cell, gap)
		}
	}
	delays := make([]time.Duration, len(m.Frames))
	for i, f := range m.Frames {
		delays[i] = f.Delay
		if len(m.Frames) > 1 {
			delays[i] = max(f.Delay, 20*time.Millisecond)
		}
	}
	var buf bytes.Buffer
	if format == "webp" {
		var err error
		if len(frames) == 1 {
			err = nativewebp.Encode(&buf, frames[0], nil)
		} else {
			ani := &nativewebp.Animation{BackgroundColor: 0xff000000} // opaque black, BGRA
			for i, f := range frames {
				ani.Images = append(ani.Images, f)
				ani.Durations = append(ani.Durations, uint(delays[i]/time.Millisecond))
				ani.Disposals = append(ani.Disposals, 0)
			}
			err = nativewebp.EncodeAll(&buf, ani, nil)
		}
		return buf.Bytes(), "image/webp", err
	}
	if err := encodeAPNG(&buf, frames, delays); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/apng", nil
}

// Colors counts the colours of m on black, at most limit+1.
func Colors(m *Media, limit int) int {
	seen := map[[3]uint8]bool{}
	for _, f := range m.Frames {
		img := opaque(f.Image)
		for i := 0; i+3 < len(img.Pix); i += 4 {
			seen[[3]uint8{img.Pix[i], img.Pix[i+1], img.Pix[i+2]}] = true
			if len(seen) > limit {
				return len(seen)
			}
		}
	}
	return len(seen)
}

// encodeAPNG writes full frames as an animated PNG that loops forever; a
// single frame is a plain PNG. The frames are opaque, so they all get the
// same PNG colour type.
func encodeAPNG(w *bytes.Buffer, frames []*image.RGBA, delays []time.Duration) error {
	if len(frames) == 1 {
		return png.Encode(w, frames[0])
	}
	chunk := func(typ string, data []byte) {
		binary.Write(w, binary.BigEndian, uint32(len(data)))
		td := append([]byte(typ), data...)
		w.Write(td)
		binary.Write(w, binary.BigEndian, crc32.ChecksumIEEE(td))
	}
	be32 := func(b []byte, v uint32) []byte { return binary.BigEndian.AppendUint32(b, v) }
	b := frames[0].Bounds()
	seq := uint32(0)
	w.WriteString("\x89PNG\r\n\x1a\n")
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	for i, f := range frames {
		var one bytes.Buffer
		if err := enc.Encode(&one, f); err != nil {
			return err
		}
		ihdr, idat, err := pngChunks(one.Bytes())
		if err != nil {
			return err
		}
		if i == 0 {
			chunk("IHDR", ihdr)
			chunk("acTL", be32(be32(nil, uint32(len(frames))), 0))
		}
		ms := min(max(delays[i]/time.Millisecond, 1), 65535)
		fc := be32(nil, seq)
		fc = be32(fc, uint32(b.Dx()))
		fc = be32(fc, uint32(b.Dy()))
		fc = be32(fc, 0)
		fc = be32(fc, 0)
		fc = binary.BigEndian.AppendUint16(fc, uint16(ms))
		fc = binary.BigEndian.AppendUint16(fc, 1000)
		fc = append(fc, 0, 0) // dispose: none, blend: source
		chunk("fcTL", fc)
		seq++
		if i == 0 {
			chunk("IDAT", idat)
		} else {
			chunk("fdAT", append(be32(nil, seq), idat...))
			seq++
		}
	}
	chunk("IEND", nil)
	return nil
}

// pngChunks returns the header and the joined image data of a PNG.
func pngChunks(data []byte) (ihdr, idat []byte, err error) {
	data = data[8:]
	for len(data) >= 12 {
		n := binary.BigEndian.Uint32(data)
		if int(n)+12 > len(data) {
			break
		}
		switch string(data[4:8]) {
		case "IHDR":
			ihdr = data[8 : 8+n]
		case "IDAT":
			idat = append(idat, data[8:8+n]...)
		}
		data = data[12+n:]
	}
	if ihdr == nil || idat == nil {
		return nil, nil, errors.New("png: no image data")
	}
	return ihdr, idat, nil
}
