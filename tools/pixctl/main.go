// Command pixctl talks to one display through a PixMQ relay. It is a test
// tool for the relay and a first cut of the Juggler's device layer.
//
//	pixctl -device idm-d2206f info
//	pixctl -device idm-d2206f brightness 50
//	pixctl -device idm-d2206f on|off
//	pixctl -device idm-d2206f show picture.png|animation.gif
//	pixctl -device idm-d2206f test-gif 64
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"pixmq/internal/idm"
	"pixmq/internal/testpattern"
)

const ackTimeout = 5 * time.Second

type display struct {
	client mqtt.Client
	topic  string // <prefix>/device/<id>
	rx     chan []byte
	errs   chan string
}

func main() {
	broker := flag.String("broker", "tcp://10.0.10.2:1883", "MQTT broker URL")
	prefix := flag.String("prefix", "pixmq", "topic prefix")
	device := flag.String("device", "", "device ID, e.g. idm-d2206f")
	index := flag.Int("index", int(idm.IndexShowNow), "upload index: 0-11 storage slots, 13 show now")
	displayTime := flag.Int("time", 5, "display time in the slot cycle, seconds")
	size := flag.Int("size", 32, "panel size for test images")
	flag.Parse()
	args := flag.Args()
	if *device == "" || len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}

	d, err := connect(*broker, *prefix+"/device/"+*device)
	if err != nil {
		log.Fatal(err)
	}
	defer d.client.Disconnect(250)

	switch args[0] {
	case "info":
		d.send(idm.SetTime(time.Now()))
		n, err := d.wait(func(n []byte) bool { _, ok := idm.ParseDeviceInfo(n); return ok })
		if err != nil {
			log.Fatal(err)
		}
		info, _ := idm.ParseDeviceInfo(n)
		fmt.Printf("firmware %s, screen type %d, size %d, protected %v\n", info.Firmware, info.ScreenType, info.Size, info.Protected)
	case "brightness":
		v, _ := strconv.Atoi(arg(args, 1))
		d.command(idm.Brightness(v))
	case "on", "off":
		d.command(idm.ScreenOn(args[0] == "on"))
	case "show":
		data, err := os.ReadFile(arg(args, 1))
		if err != nil {
			log.Fatal(err)
		}
		kind := idm.TypeImage
		if strings.EqualFold(filepath.Ext(args[1]), ".gif") {
			kind = idm.TypeGIF
		}
		d.upload(kind, data, byte(*index), uint16(*displayTime))
	case "test-gif":
		frames, _ := strconv.Atoi(arg(args, 1))
		d.upload(idm.TypeGIF, testpattern.GIF(*size, max(frames, 1), time.Now().UnixNano()), byte(*index), uint16(*displayTime))
	case "test-png":
		d.upload(idm.TypeImage, testpattern.PNG(testpattern.Pattern(*size, time.Now().UnixNano())), byte(*index), uint16(*displayTime))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func arg(args []string, i int) string {
	if i >= len(args) {
		log.Fatalf("%s: missing argument", args[0])
	}
	return args[i]
}

func connect(broker, topic string) (*display, error) {
	d := &display{topic: topic, rx: make(chan []byte, 64), errs: make(chan string, 64)}
	opts := mqtt.NewClientOptions().AddBroker(broker).SetClientID(fmt.Sprintf("pixctl-%d", os.Getpid()))
	d.client = mqtt.NewClient(opts)
	if t := d.client.Connect(); t.Wait() && t.Error() != nil {
		return nil, t.Error()
	}

	var status struct {
		Connected bool `json:"connected"`
	}
	statusSeen := make(chan struct{}, 1)
	subs := map[string]mqtt.MessageHandler{
		topic + "/rx": func(_ mqtt.Client, m mqtt.Message) { d.rx <- append([]byte(nil), m.Payload()...) },
		topic + "/result": func(_ mqtt.Client, m mqtt.Message) {
			var res struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if json.Unmarshal(m.Payload(), &res) == nil && !res.OK {
				d.errs <- res.Error
			}
		},
		topic + "/status": func(_ mqtt.Client, m mqtt.Message) {
			json.Unmarshal(m.Payload(), &status)
			select {
			case statusSeen <- struct{}{}:
			default:
			}
		},
	}
	for t, h := range subs {
		if tok := d.client.Subscribe(t, 2, h); tok.Wait() && tok.Error() != nil {
			return nil, tok.Error()
		}
	}
	select {
	case <-statusSeen:
		if !status.Connected {
			return nil, errors.New("display is not connected to a relay")
		}
	case <-time.After(2 * time.Second):
		return nil, errors.New("no status for this display")
	}
	return d, nil
}

func (d *display) send(msg []byte) {
	if t := d.client.Publish(d.topic+"/tx", 2, false, msg); t.Wait() && t.Error() != nil {
		log.Fatal(t.Error())
	}
}

// wait returns the first notification that match accepts.
func (d *display) wait(match func([]byte) bool) ([]byte, error) {
	deadline := time.After(ackTimeout)
	for {
		select {
		case n := <-d.rx:
			if match(n) {
				return n, nil
			}
		case e := <-d.errs:
			return nil, errors.New("relay: " + e)
		case <-deadline:
			return nil, errors.New("no answer from the display")
		}
	}
}

func (d *display) drain() {
	for {
		select {
		case <-d.rx:
		case <-d.errs:
		default:
			return
		}
	}
}

// command sends a command and waits for its acknowledgement.
func (d *display) command(msg []byte) {
	d.drain()
	d.send(msg)
	n, err := d.wait(func(n []byte) bool { _, ok := idm.ParseAck(msg, n); return ok })
	if err != nil {
		log.Fatal(err)
	}
	if accepted, _ := idm.ParseAck(msg, n); !accepted {
		log.Fatal("the display rejected the command")
	}
	fmt.Println("ok")
}

// upload sends the chunks one by one, each after the acknowledgement of the
// previous one.
func (d *display) upload(kind byte, data []byte, index byte, displayTime uint16) {
	start := time.Now()
	chunks := idm.UploadChunks(kind, data, index, displayTime)
	for i, chunk := range chunks {
		d.drain()
		d.send(chunk)
		n, err := d.wait(func(n []byte) bool { _, ok := idm.ParseUploadAck(kind, n); return ok })
		if err != nil {
			log.Fatalf("chunk %d of %d: %v", i+1, len(chunks), err)
		}
		status, _ := idm.ParseUploadAck(kind, n)
		switch {
		case status == idm.UploadRejected:
			log.Fatalf("chunk %d of %d rejected (% x)", i+1, len(chunks), n)
		case status == idm.UploadFinished:
			elapsed := time.Since(start)
			fmt.Printf("%d bytes, %d of %d chunks sent, %v, %.1f KB/s\n", len(data), i+1, len(chunks),
				elapsed.Round(time.Millisecond), float64(len(data))/1024/elapsed.Seconds())
			return
		}
	}
	log.Fatal("all chunks sent, but the display did not report finished")
}
