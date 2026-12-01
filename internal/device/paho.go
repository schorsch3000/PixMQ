package device

import (
	"errors"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const publishTimeout = 10 * time.Second

// Paho adapts a paho MQTT client. All publishes and subscriptions use qos.
// The client should be created with SetOrderMatters(true), so that
// handlers see the messages in order.
func Paho(c mqtt.Client, qos byte) Transport {
	return pahoTransport{c: c, qos: qos}
}

type pahoTransport struct {
	c   mqtt.Client
	qos byte
}

func (p pahoTransport) Publish(topic string, retained bool, payload []byte) error {
	return wait(p.c.Publish(topic, p.qos, retained, payload))
}

func (p pahoTransport) Subscribe(filter string, handler func(topic string, payload []byte)) error {
	return wait(p.c.Subscribe(filter, p.qos, func(_ mqtt.Client, m mqtt.Message) {
		handler(m.Topic(), m.Payload())
	}))
}

func wait(t mqtt.Token) error {
	if !t.WaitTimeout(publishTimeout) {
		return errors.New("mqtt: timeout")
	}
	return t.Error()
}
