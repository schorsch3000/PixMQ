// Command pixctl talks to one display through a PixMQ relay, using the
// Juggler's device layer. It is a test tool for the relay and the device
// layer.
//
//	pixctl -device idm-d2206f info
//	pixctl -device idm-d2206f brightness 50
//	pixctl -device idm-d2206f on|off
//	pixctl -device idm-d2206f show picture.png|animation.gif
//	pixctl -device idm-d2206f test-gif 64
//	pixctl -device idm-d2206f delete 0 1 2
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/schorsch3000/PixMQ/internal/device"
	"github.com/schorsch3000/PixMQ/internal/idm"
	"github.com/schorsch3000/PixMQ/internal/testpattern"
)

func main() {
	defaultBroker := "tcp://localhost:1883"
	if b := os.Getenv("PIXMQ_BROKER"); b != "" {
		defaultBroker = b
	}
	broker := flag.String("broker", defaultBroker, "MQTT broker URL (PIXMQ_BROKER)")
	prefix := flag.String("prefix", "pixmq", "topic prefix")
	id := flag.String("device", "", "device ID, e.g. idm-d2206f")
	index := flag.Int("index", int(idm.IndexShowNow), "upload index: 0-11 storage slots, 13 show now")
	displayTime := flag.Int("time", 5, "display time in the slot cycle, seconds")
	size := flag.Int("size", 32, "panel size for test images")
	flag.Parse()
	args := flag.Args()
	if *id == "" || len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}

	opts := mqtt.NewClientOptions().AddBroker(*broker).SetClientID(fmt.Sprintf("pixctl-%d", os.Getpid())).SetOrderMatters(true)
	client := mqtt.NewClient(opts)
	if t := client.Connect(); t.Wait() && t.Error() != nil {
		log.Fatal(t.Error())
	}
	defer client.Disconnect(250)
	bus := device.NewBus(device.Paho(client, 2), *prefix, slog.Default())
	if err := bus.Start(); err != nil {
		log.Fatal(err)
	}
	d := bus.Device(*id)
	for deadline := time.Now().Add(2 * time.Second); !d.Connected(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			log.Fatal("display is not connected to a relay")
		}
	}

	ctx := context.Background()
	start := time.Now()
	var err error
	switch args[0] {
	case "info":
		var info idm.DeviceInfo
		info, err = d.SetTime(ctx, time.Now())
		if err == nil {
			fmt.Printf("firmware %s, screen type %d, size %d, protected %v\n", info.Firmware, info.ScreenType, info.Size, info.Protected)
		}
		if adv, ok := d.Info().Advertisement(); ok {
			fmt.Printf("advertised: firmware %s, screen type %d, size %d\n", adv.Firmware, adv.ScreenType, adv.Size)
		}
	case "brightness":
		v, _ := strconv.Atoi(arg(args, 1))
		err = d.Command(ctx, idm.Brightness(v))
	case "on", "off":
		err = d.Command(ctx, idm.ScreenOn(args[0] == "on"))
	case "delete":
		var slots []byte
		for _, a := range args[1:] {
			n, _ := strconv.Atoi(a)
			slots = append(slots, byte(n))
		}
		err = d.DeleteSlots(ctx, slots...)
	case "show":
		data, rerr := os.ReadFile(arg(args, 1))
		if rerr != nil {
			log.Fatal(rerr)
		}
		kind := idm.TypeImage
		if strings.EqualFold(filepath.Ext(args[1]), ".gif") {
			kind = idm.TypeGIF
		}
		err = upload(ctx, d, kind, data, byte(*index), uint16(*displayTime))
	case "test-gif":
		frames, _ := strconv.Atoi(arg(args, 1))
		err = upload(ctx, d, idm.TypeGIF, testpattern.GIF(*size, max(frames, 1), time.Now().UnixNano()), byte(*index), uint16(*displayTime))
	case "test-png":
		err = upload(ctx, d, idm.TypeImage, testpattern.PNG(testpattern.Pattern(*size, time.Now().UnixNano())), byte(*index), uint16(*displayTime))
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("ok, %v\n", time.Since(start).Round(time.Millisecond))
}

func upload(ctx context.Context, d *device.Device, kind byte, data []byte, index byte, seconds uint16) error {
	start := time.Now()
	if err := d.Upload(ctx, kind, data, index, seconds); err != nil {
		return err
	}
	elapsed := time.Since(start)
	fmt.Printf("%d bytes, %.1f KB/s\n", len(data), float64(len(data))/1024/elapsed.Seconds())
	return nil
}

func arg(args []string, i int) string {
	if i >= len(args) {
		log.Fatalf("%s: missing argument", args[0])
	}
	return args[i]
}
