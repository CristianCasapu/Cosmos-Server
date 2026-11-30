package docker

import "testing"

func TestTheVPNNetworkIsNotLocalContainers(t *testing.T) {
	if !forkNotLocalNetwork(map[string]string{ForkVPNNetworkLabel: "true"}) {
		t.Fatal("the VPN's network counted as local containers")
	}
	if forkNotLocalNetwork(nil) || forkNotLocalNetwork(map[string]string{"other": "true"}) {
		t.Fatal("another network left out")
	}
}
