package relay

import "testing"

func TestHolder(t *testing.T) {
	p := newPeers()
	if h := p.holder("idm-1"); h != "" {
		t.Errorf("no status: holder %q", h)
	}
	p.status["idm-1"] = deviceStatus{Connected: true, Relay: "a"}
	if h := p.holder("idm-1"); h != "a" {
		t.Errorf("relay status unknown: holder %q, want a", h)
	}
	p.online["a"] = false
	if h := p.holder("idm-1"); h != "" {
		t.Errorf("relay offline: holder %q, want none", h)
	}
	p.online["a"] = true
	p.status["idm-1"] = deviceStatus{Connected: false, Relay: "a"}
	if h := p.holder("idm-1"); h != "" {
		t.Errorf("disconnected: holder %q, want none", h)
	}
}

func TestStronger(t *testing.T) {
	p := newPeers()
	p.seen["idm-1"] = map[string]seenStatus{"a": {RSSI: -50}, "b": {RSSI: -40}, "self": {RSSI: -30}}
	p.online["a"], p.online["b"] = false, false
	if s := p.stronger("idm-1", "self", -60); s != "" {
		t.Errorf("both offline: got %q", s)
	}
	p.online["a"] = true
	if s := p.stronger("idm-1", "self", -60); s != "a" {
		t.Errorf("a is 10 dB stronger and online: got %q", s)
	}
	p.online["b"] = true
	if s := p.stronger("idm-1", "self", -60); s != "a" && s != "b" {
		t.Errorf("stronger %q, want a or b", s)
	}
	if s := p.stronger("idm-1", "self", -45); s != "" {
		t.Errorf("b is only 5 dB stronger: %q", s)
	}
	if s := p.stronger("idm-1", "self", -46); s != "b" {
		t.Errorf("b is 6 dB stronger: %q", s)
	}
}
