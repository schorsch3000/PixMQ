// Command mqttc is a tiny MQTT client for testing PixMQ.
//
//	mqttc sub 'pixmq/#'              print messages (binary payloads as hex)
//	mqttc pub <topic> <json>         publish a text payload
//	mqttc pubhex <topic> <hex>       publish a binary payload
//	mqttc clear <topic>              delete a retained message
package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func main() {
	broker := flag.String("broker", "tcp://10.0.10.2:1883", "MQTT broker URL")
	retain := flag.Bool("retain", false, "publish retained")
	flag.Parse()
	args := flag.Args()
	if len(args) < 2 {
		flag.Usage()
		os.Exit(2)
	}

	opts := mqtt.NewClientOptions().AddBroker(*broker).SetClientID(fmt.Sprintf("mqttc-%d", os.Getpid()))
	client := mqtt.NewClient(opts)
	if t := client.Connect(); t.Wait() && t.Error() != nil {
		log.Fatal(t.Error())
	}
	defer client.Disconnect(250)

	switch args[0] {
	case "sub":
		client.Subscribe(args[1], 2, func(_ mqtt.Client, m mqtt.Message) {
			fmt.Printf("%s %s%s %s\n", time.Now().Format("15:04:05.000"), m.Topic(), retainedMark(m), show(m.Payload()))
		})
		select {}
	case "pub":
		wait(client.Publish(args[1], 2, *retain, strings.Join(args[2:], " ")))
	case "pubhex":
		b, err := hex.DecodeString(strings.ReplaceAll(strings.Join(args[2:], ""), " ", ""))
		if err != nil {
			log.Fatal(err)
		}
		wait(client.Publish(args[1], 2, *retain, b))
	case "clear":
		wait(client.Publish(args[1], 2, true, []byte{}))
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func retainedMark(m mqtt.Message) string {
	if m.Retained() {
		return " (retained)"
	}
	return ""
}

func show(b []byte) string {
	if utf8.Valid(b) && !strings.ContainsFunc(string(b), func(r rune) bool { return r < 32 && r != '\n' }) {
		return string(b)
	}
	return "hex:" + hex.EncodeToString(b)
}

func wait(t mqtt.Token) {
	if t.Wait() && t.Error() != nil {
		log.Fatal(t.Error())
	}
}
