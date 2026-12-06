package ssdptest_test

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/forkcloser/go-upnp/ssdp"
	"github.com/forkcloser/go-upnp/ssdp/ssdptest"
)

const wait = 30 * time.Second

// plugged is a host's one link on a LAN, as its Watch hands it over.
func plugged(t *testing.T) (*ssdptest.LAN, ssdp.Link) {
	t.Helper()

	lan, host := ssdptest.NewLAN(), ssdptest.NewHost()
	host.Plug(lan, "en0", 1, netip.MustParsePrefix("192.0.2.10/24"))

	links := make(chan ssdp.Link, 1)
	ctx, cancel := context.WithCancel(t.Context())
	watched := make(chan struct{})

	go func() {
		defer close(watched)

		_ = host.Watch(ctx, func(event ssdp.LinkEvent) {
			if event.Change == ssdp.Up {
				links <- event.Link
			}
		})
	}()

	t.Cleanup(func() {
		cancel()
		<-watched
	})

	select {
	case link := <-links:
		return lan, link
	case <-time.After(wait):
		t.Fatal("the Watch told of no link")

		return nil, nil
	}
}

// TestALinkPassesOverWhatIsTooLarge: a link hands on no part of a
// datagram that does not fit what it reads into, which ssdp.Link has it
// pass over, as a system's link does. It reads the next one, of what
// was sent to the group and of what answered a search alike.
func TestALinkPassesOverWhatIsTooLarge(t *testing.T) {
	t.Parallel()

	lan, link := plugged(t)

	const small = "NOTIFY * HTTP/1.1\r\nNT: upnp:rootdevice\r\nNTS: ssdp:alive\r\nUSN: uuid:1\r\n\r\n"

	// Larger by a byte, and by more.
	loud := lan.Device(netip.MustParseAddr("192.0.2.20"), ssdptest.Advert{
		USN: "uuid:1::upnp:rootdevice", Type: ssdp.RootDevice, Location: "http://192.0.2.20/",
		Header: map[string]string{"X-LARGE": strings.Repeat("a", ssdp.MaxMessage)},
	})
	lan.Device(netip.MustParseAddr("192.0.2.21"), ssdptest.Advert{
		USN: "uuid:2::upnp:rootdevice", Type: ssdp.RootDevice, Location: "http://192.0.2.21/",
	})

	loud.Say(strings.Repeat("a", ssdp.MaxMessage+1))
	loud.Say(strings.Repeat("b", 2*ssdp.MaxMessage))
	loud.Say(small)

	buffer := make([]byte, ssdp.MaxMessage)

	count, from, err := link.Heard(buffer)
	if err != nil || string(buffer[:count]) != small || from.Addr() != netip.MustParseAddr("192.0.2.20") {
		t.Errorf("past two datagrams too large, heard %d bytes from %s and %v", count, from, err)
	}

	// The first device's answer does not fit, and the second's does.
	err = link.Search([]byte(
		"M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: upnp:rootdevice\r\n\r\n",
	))
	if err != nil {
		t.Fatal(err)
	}

	count, from, err = link.Answered(buffer)
	if err != nil || !strings.Contains(string(buffer[:count]), "\r\nUSN: uuid:2::upnp:rootdevice\r\n") ||
		from.Addr() != netip.MustParseAddr("192.0.2.21") {
		t.Errorf("past an answer too large, read %d bytes from %s and %v", count, from, err)
	}
}
