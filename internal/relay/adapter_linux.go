package relay

import "tinygo.org/x/bluetooth"

// selectAdapter picks a BlueZ adapter by name ("hci0", "hci1", ...).
func selectAdapter(name string) (*bluetooth.Adapter, error) {
	if name == "" || name == "hci0" {
		return bluetooth.DefaultAdapter, nil
	}
	return bluetooth.NewAdapter(name), nil
}
