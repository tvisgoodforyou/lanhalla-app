package server

import "testing"

func TestInnerNetworks(t *testing.T) {
	for name, inner := range map[string]bool{
		"docker0": true, "br-0a1b2c3d4e5f": true, "veth12ab": true, "virbr0": true,
		"eth0": false, "enp3s0": false, "wlp2s0": false, "br-lan": false, "br0": false, "vmbr0": false, "Ethernet": false, "Wi-Fi": false,
	} {
		if innerNetwork.MatchString(name) != inner {
			t.Errorf("%s: want %v", name, inner)
		}
	}
}
