// Package broker checks MQTT broker addresses.
package broker

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// URL turns a broker address into a URL for paho: "host" and "host:port"
// become tcp:// URLs (port 1883). paho itself retries an address it cannot
// use forever without a word, so anything else that is not a URL with a
// known scheme is an error.
func URL(addr string) (string, error) {
	if !strings.Contains(addr, "://") {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(strings.Trim(addr, "[]"), "1883")
		}
		addr = "tcp://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "", fmt.Errorf("broker address %q: %w", addr, err)
	}
	switch u.Scheme {
	case "tcp", "mqtt", "ssl", "tls", "mqtts", "ws", "wss":
	default:
		return "", fmt.Errorf("broker address %q: unknown scheme %q (tcp, ssl, ws or wss)", addr, u.Scheme)
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("broker address %q: no host", addr)
	}
	return addr, nil
}
