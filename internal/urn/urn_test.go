package urn_test

import (
	"testing"

	"github.com/forkcloser/go-upnp/internal/urn"
)

// TestServes: a type serves for itself at its version or an earlier
// one, when it is a URN that ends with a version, and for nothing
// otherwise.
func TestServes(t *testing.T) {
	t.Parallel()

	const light = "urn:schemas-upnp-org:service:SwitchPower:"

	for _, one := range []struct {
		has, wanted string
		serves      bool
	}{
		{light + "1", light + "1", true},
		{light + "2", light + "1", true},
		{light + "1", light + "2", false},
		{light + "10", light + "9", true},
		{"URN:Schemas-UPnP-Org:service:SwitchPower:2", light + "1", true},
		{light + "2", "urn:schemas-upnp-org:service:Dimming:1", false},
		// No URN has no version: a name that ends like one is a name.
		{"room:12", "room:3", false},
		{"room:3", "room:3", false},
		{"urn:3", "urn:2", false},
		// A version is digits: no sign, not nothing, not past any there is.
		{light + "+2", light + "1", false},
		{light + "2", light + "-0", false},
		{light, light, false},
		{light + "2", light, false},
		{light + "99999999999999999999", light + "1", false},
		{light + "2", light + "1 ", false},
		{"", "", false},
	} {
		if got := urn.Serves(one.has, one.wanted); got != one.serves {
			t.Errorf("Serves(%q, %q) = %v, want %v", one.has, one.wanted, got, one.serves)
		}
	}
}
