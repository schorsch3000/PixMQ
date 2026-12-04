package broker

import "testing"

func TestURL(t *testing.T) {
	for in, want := range map[string]string{
		"10.0.10.2":                 "tcp://10.0.10.2:1883",
		"10.0.10.2:1884":            "tcp://10.0.10.2:1884",
		"mqtt.local":                "tcp://mqtt.local:1883",
		"::1":                       "tcp://[::1]:1883",
		"[::1]:1884":                "tcp://[::1]:1884",
		"tcp://localhost:1883":      "tcp://localhost:1883",
		"ssl://broker.example:8883": "ssl://broker.example:8883",
	} {
		if got, err := URL(in); err != nil || got != want {
			t.Errorf("URL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"http://10.0.10.2", "tcp://", ""} {
		if got, err := URL(in); err == nil {
			t.Errorf("URL(%q) = %q, want an error", in, got)
		}
	}
}
