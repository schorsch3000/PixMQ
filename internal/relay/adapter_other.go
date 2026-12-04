//go:build !linux

package relay

import (
	"fmt"

	"tinygo.org/x/bluetooth"
)

// selectAdapter: other systems have one adapter (Windows: the system's).
func selectAdapter(name string) (*bluetooth.Adapter, error) {
	if name != "" && name != "hci0" {
		return bluetooth.DefaultAdapter, fmt.Errorf("-adapter %q: only Linux can choose an adapter", name)
	}
	return bluetooth.DefaultAdapter, nil
}
