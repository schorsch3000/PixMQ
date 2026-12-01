// Command probe measures how an iDotMatrix display behaves over BLE: it reads
// the device info and times image and GIF uploads of different sizes.
//
// It is a throwaway measurement tool for the PixMQ design, not part of the
// relay or the Juggler. The protocol details follow
// https://github.com/IOKernel/idotmatrix-api-client (docs/DEVICE-PROTOCOL.md).
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"hash/crc32"
	"image/color"
	"log"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/testpattern"

	"tinygo.org/x/bluetooth"
)

const (
	chunkSize        = 4096
	uploadAckTimeout = 5 * time.Second
	maxPacketSize    = 509 // the official app writes 509 byte packets

	typeGIF   = 1
	typeImage = 2

	indexShowNow = 13
)

var (
	serviceUUID = bluetooth.New16BitUUID(0x00fa)
	writeUUID   = bluetooth.New16BitUUID(0xfa02)
	notifyUUID  = bluetooth.New16BitUUID(0xfa03)
)

var (
	slotDisplaySeconds uint16 = 5 // display time of an item in the slot cycle

	noResponse bool
	pace       time.Duration
)

type display struct {
	device     bluetooth.Device
	write      bluetooth.DeviceCharacteristic
	notify     chan []byte
	packetSize int
}

func main() {
	addr := flag.String("addr", "", "MAC address of the display; empty scans for IDM-* devices")
	scanTime := flag.Duration("scan", 10*time.Second, "scan duration")
	size := flag.Int("size", 0, "screen size; 0 takes it from the device info")
	frames := flag.String("frames", "4,16,64", "frame counts of the test GIFs")
	flag.BoolVar(&noResponse, "noresponse", false, "write packets without response")
	flag.Func("time", "display time in the upload header, seconds (default 5)", func(v string) error {
		_, err := fmt.Sscan(v, &slotDisplaySeconds)
		return err
	})
	flag.DurationVar(&pace, "pace", 0, "pause between packets written without response")
	one := flag.String("one", "", "upload a single item: gif|png, to -index")
	index := flag.Int("index", indexShowNow, "upload index for -one: 0-11 slots, 13 show now")
	seq := flag.String("seq", "", "run steps in one connection, e.g. del,png:13,gif:0:red,wait:5,at:<unix time> (gif/png with an index and an optional color)")
	slotTest := flag.Bool("slottest", false, "store GIFs in slots and check how slots and \"show now\" interact")
	playTest := flag.Bool("playtest", false, "show a red/blue blinking GIF, then upload a large GIF, to see whether the first keeps playing")
	flag.Parse()

	adapter := bluetooth.DefaultAdapter
	must(adapter.Enable())

	if *addr == "" {
		scan(adapter, *scanTime)
		return
	}

	d := connect(adapter, *addr)
	defer d.device.Disconnect()

	fw, screenType := d.info()
	fmt.Printf("firmware %s, screen type %d\n", fw, screenType)
	if *size == 0 {
		*size = sizeOf(screenType)
	}
	fmt.Printf("screen size %dx%d, BLE packet size %d\n", *size, *size, d.packetSize)

	seed := time.Now().UnixNano()
	if *seq != "" {
		d.runSequence(*size, *seq)
		return
	}
	if *one != "" {
		if *one == "png" {
			d.measureAt("png", typeImage, testpattern.Solid(*size, testpattern.Green), byte(*index))
		} else {
			d.measureAt("gif", typeGIF, testpattern.BlinkGIF(*size, testpattern.Green, testpattern.Black), byte(*index))
		}
		return
	}
	if *slotTest {
		d.slotTest(*size)
		return
	}
	if *playTest {
		d.measure("blink gif", typeGIF, testpattern.BlinkGIF(*size, testpattern.Red, testpattern.Blue))
		fmt.Println("watch the display: red/blue blinking for 5 s, then the large upload starts")
		time.Sleep(5 * time.Second)
		d.measure("gif 256 frames", typeGIF, testpattern.GIF(*size, 256, seed))
		return
	}

	pngData := testpattern.PNG(testpattern.Pattern(*size, seed))
	d.measure("png (new)", typeImage, pngData)
	d.measure("png (same again)", typeImage, pngData)

	for _, f := range strings.Split(*frames, ",") {
		var n int
		fmt.Sscan(f, &n)
		d.measure(fmt.Sprintf("gif %d frames", n), typeGIF, testpattern.GIF(*size, n, seed))
	}
}

func scan(adapter *bluetooth.Adapter, duration time.Duration) {
	seen := map[string]bool{}
	time.AfterFunc(duration, func() { adapter.StopScan() })
	must(adapter.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		name := r.LocalName()
		if !strings.HasPrefix(name, "IDM-") || seen[name] {
			return
		}
		seen[name] = true
		fmt.Printf("%s  %s  rssi %d\n", name, r.Address.String(), r.RSSI)
	}))
}

func connect(adapter *bluetooth.Adapter, mac string) *display {
	var addr bluetooth.Address
	addr.Set(mac)

	// BlueZ only connects to devices it has seen recently, so scan for it first.
	start := time.Now()
	stop := time.AfterFunc(15*time.Second, func() { adapter.StopScan() })
	must(adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		if strings.EqualFold(r.Address.String(), mac) {
			a.StopScan()
		}
	}))
	stop.Stop()
	fmt.Printf("found in %v\n", time.Since(start).Round(time.Millisecond))

	start = time.Now()
	device, err := adapter.Connect(addr, bluetooth.ConnectionParams{})
	must(err)
	services, err := device.DiscoverServices([]bluetooth.UUID{serviceUUID})
	must(err)
	chars, err := services[0].DiscoverCharacteristics([]bluetooth.UUID{writeUUID, notifyUUID})
	must(err)
	fmt.Printf("connected in %v\n", time.Since(start).Round(time.Millisecond))

	d := &display{device: device, notify: make(chan []byte, 64)}
	for i := range chars {
		switch chars[i].UUID() {
		case writeUUID:
			d.write = chars[i]
		case notifyUUID:
			must(chars[i].EnableNotifications(func(buf []byte) {
				d.notify <- append([]byte(nil), buf...)
			}))
		}
	}

	mtu, err := d.write.GetMTU()
	must(err)
	d.packetSize = min(int(mtu)-3, maxPacketSize)
	return d
}

// info sends "set time", which the device answers with its device info.
func (d *display) info() (firmware string, screenType int) {
	now := time.Now()
	weekday := (int(now.Weekday())+6)%7 + 1 // Monday = 1
	d.drain()
	d.send([]byte{0x0b, 0x00, 0x01, 0x80,
		byte(now.Year() % 100), byte(now.Month()), byte(now.Day()), byte(weekday),
		byte(now.Hour()), byte(now.Minute()), byte(now.Second())})

	deadline := time.After(3 * time.Second)
	for {
		select {
		case n := <-d.notify:
			if len(n) >= 9 && n[0] == 0x09 && n[2] == 0x01 && n[3] == 0x80 {
				return fmt.Sprintf("%d.%02d", n[4], n[5]), int(n[7])
			}
		case <-deadline:
			log.Print("no device info received")
			return "?", 0
		}
	}
}

func sizeOf(screenType int) int {
	switch screenType {
	case 1:
		return 16
	case 3:
		return 32
	case 4:
		return 64
	}
	log.Printf("unknown screen type %d, assuming 32x32", screenType)
	return 32
}

func (d *display) measure(name string, uploadType byte, data []byte) {
	d.measureAt(name, uploadType, data, indexShowNow)
	time.Sleep(2 * time.Second) // let the result show on the display
}

func (d *display) measureAt(name string, uploadType byte, data []byte, index byte) {
	start := time.Now()
	chunks, err := d.upload(uploadType, data, index)
	elapsed := time.Since(start)
	status := "ok"
	if err != nil {
		status = err.Error()
	}
	fmt.Printf("%-18s %7d bytes %3d chunks %8v  %6.1f KB/s  %s\n",
		name, len(data), chunks, elapsed.Round(time.Millisecond),
		float64(len(data))/1024/elapsed.Seconds(), status)
}

// upload sends an image or GIF in 4096 byte chunks and waits for the
// acknowledgement of each chunk. It returns the number of chunks sent.
func (d *display) upload(uploadType byte, data []byte, index byte) (int, error) {
	total := uint32(len(data))
	crc := crc32.ChecksumIEEE(data)

	sent := 0
	for offset := 0; offset < len(data); offset += chunkSize {
		chunk := data[offset:min(offset+chunkSize, len(data))]

		header := make([]byte, 16)
		binary.LittleEndian.PutUint16(header[0:], uint16(len(chunk)+16))
		header[2] = uploadType
		if offset > 0 {
			header[4] = 2
		}
		binary.LittleEndian.PutUint32(header[5:], total)
		binary.LittleEndian.PutUint32(header[9:], crc)
		binary.LittleEndian.PutUint16(header[13:], slotDisplaySeconds)
		header[15] = index

		d.drain()
		d.send(append(header, chunk...))
		sent++

		finished, err := d.waitUploadAck(uploadType)
		if err != nil || finished {
			return sent, err
		}
	}
	return sent, errors.New("all chunks sent but no 'finished'")
}

// waitUploadAck waits for "05 00 <type> 00 <status>": 1 = next chunk,
// 3 = finished, 0 = not ready, 2 = no space.
func (d *display) waitUploadAck(uploadType byte) (finished bool, err error) {
	deadline := time.After(uploadAckTimeout)
	for {
		select {
		case n := <-d.notify:
			if len(n) < 5 || n[0] != 5 || n[1] != 0 || n[2] != uploadType || n[3] != 0 {
				continue
			}
			switch n[4] {
			case 1:
				return false, nil
			case 3:
				return true, nil
			default:
				return false, fmt.Errorf("rejected with status %d", n[4])
			}
		case <-deadline:
			return false, errors.New("no acknowledgement")
		}
	}
}

// send writes a message with response, split into BLE packets.
func (d *display) send(msg []byte) {
	for len(msg) > 0 {
		n := min(d.packetSize, len(msg))
		var err error
		if noResponse {
			_, err = d.write.WriteWithoutResponse(msg[:n])
			time.Sleep(pace)
		} else {
			_, err = d.write.Write(msg[:n])
		}
		must(err)
		msg = msg[n:]
	}
}

func (d *display) drain() {
	for {
		select {
		case <-d.notify:
		default:
			return
		}
	}
}

// slotTest checks how the storage slots behave:
//
//	A: white still via "show now" (start marker)
//	B: blinking red, green and blue GIFs stored in slots 0-2. Does the screen change?
//	C: wait. Does the device cycle through the slots by itself?
//	D: yellow still via "show now". Does the cycle stop, and does it come back?
//	E: the green GIF again via "show now". The device has it already, so this
//	   is the fast path that could start a group in sync.
func (d *display) slotTest(size int) {
	phase := func(name string) { fmt.Printf("%s PHASE %s\n", time.Now().Format("15:04:05"), name) }

	phase("A: white still")
	d.measureAt("white", typeImage, testpattern.Solid(size, testpattern.White), indexShowNow)
	time.Sleep(2 * time.Second) // firmware 4.11 drops the link after ~5 s with all slots empty

	phase("B: store red, green, blue blink GIFs in slots 0-2")
	greenGIF := testpattern.BlinkGIF(size, testpattern.Green, testpattern.Black)
	d.measureAt("slot 0 red", typeGIF, testpattern.BlinkGIF(size, testpattern.Red, testpattern.Black), 0)
	d.measureAt("slot 1 green", typeGIF, greenGIF, 1)
	d.measureAt("slot 2 blue", typeGIF, testpattern.BlinkGIF(size, testpattern.Blue, testpattern.Black), 2)
	// Firmware 4.11 drops the link a few seconds after "show now" when all slots
	// are empty, so slots 3-11 are only emptied once 0-2 are filled.
	d.drain()
	d.send([]byte{0x0e, 0x00, 0x02, 0x01, 0x09, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	d.waitAck(0x02, 0x01)

	phase("C: wait 25 s")
	time.Sleep(25 * time.Second)

	phase("D: yellow still via show now, wait 25 s")
	d.measureAt("yellow", typeImage, testpattern.Solid(size, testpattern.Yellow), indexShowNow)
	time.Sleep(25 * time.Second)

	phase("E: green GIF again via show now, wait 10 s")
	d.measureAt("green again", typeGIF, greenGIF, indexShowNow)
	time.Sleep(10 * time.Second)
	phase("end")
}

func (d *display) runSequence(size int, seq string) {
	for i, step := range strings.Split(seq, ",") {
		parts := strings.Split(step, ":")
		kind := parts[0]
		var n int
		if len(parts) > 1 {
			fmt.Sscan(parts[1], &n)
		}
		// every step gets its own data, so the device cannot skip it as a
		// duplicate, unless a named color is given (gif:0:red)
		var c color.Color = testpattern.Hue(float64(i))
		if len(parts) > 2 {
			c = testpattern.Colors[parts[2]]
		}
		switch kind {
		case "del":
			d.drain()
			d.send([]byte{0x11, 0x00, 0x02, 0x01, 0x0c, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
			d.waitAck(0x02, 0x01)
		case "png":
			d.measureAt(step, typeImage, testpattern.Solid(size, c), byte(n))
		case "gif":
			d.measureAt(step, typeGIF, testpattern.BlinkGIF(size, c, testpattern.Black), byte(n))
		case "wait":
			time.Sleep(time.Duration(n) * time.Second)
		case "at": // wait until a Unix time, to start several displays together
			time.Sleep(time.Until(time.Unix(int64(n), 0)))
			fmt.Printf("at %s\n", time.Now().Format("15:04:05.000"))
		}
	}
}

// waitAck waits for "05 00 <command> <subcommand> <status>".
func (d *display) waitAck(command, subcommand byte) {
	deadline := time.After(3 * time.Second)
	for {
		select {
		case n := <-d.notify:
			if len(n) >= 5 && n[0] == 5 && n[2] == command && n[3] == subcommand {
				fmt.Printf("ack %x\n", n)
				return
			}
		case <-deadline:
			fmt.Println("no ack")
			return
		}
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
