package ssdp_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-upnp/ssdp"
)

// TestWhatIsKeptCostsWhatWasHeard: what a Browser keeps of an
// advertisement is bounded by what two datagrams hold, whatever a
// device says: a header of a thousand lines of a few bytes each, and
// eight places whose URLs fill a datagram between them.
//
//nolint:paralleltest // it measures what the whole process holds
func TestWhatIsKeptCostsWhatWasHeard(t *testing.T) {
	lan, _, browser := network(t, ssdp.Config{})
	device := lan.Device(address("192.0.2.30"))

	// Header lines of five bytes, as many as a datagram holds beside
	// what an announcement has to say.
	var lines strings.Builder

	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"

	for index := range 1296 {
		fmt.Fprintf(&lines, "%c%c:\r\n", letters[index/36], letters[index%36])
	}

	calls, done, stop := browsing(t, browser, ssdp.RootDevice)
	defer stop()

	var before, after runtime.MemStats

	// Twice: what a finalizer frees is gone after the second.
	//revive:disable:call-to-gc
	runtime.GC()
	runtime.GC()
	//revive:enable:call-to-gc
	runtime.ReadMemStats(&before)

	const adverts = 128

	for index := range adverts {
		usn := fmt.Sprintf("uuid:%d::upnp:rootdevice", index)

		for at := range 8 {
			location := fmt.Sprintf("http://192.0.2.30/%d/%s", at, strings.Repeat("a", 1000))

			more := ""
			if at == 7 {
				more = lines.String()
			}

			device.Say(said("alive", usn, ssdp.RootDevice, location, more))

			// The handler was told and has returned: nothing of what it was
			// handed is held by the test.
			if got := next(t, calls, done); got.of.USN != usn {
				t.Fatalf("told of %s, want %s", got.of.USN, usn)
			}
		}
	}

	//revive:disable:call-to-gc
	runtime.GC()
	runtime.GC()
	//revive:enable:call-to-gc
	runtime.ReadMemStats(&after)

	const most = 24 << 10

	if each := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) / adverts; each > most {
		t.Errorf("an advertisement costs %d bytes to keep, want %d at most", each, most)
	}

	runtime.KeepAlive(browser)
}

// TestPlacesPastWhatADatagramHolds: an advertisement's places are kept
// while their URLs fit one datagram between them; a place past that is
// not taken, as one past the eighth is not, and a later one that fits
// is.
func TestPlacesPastWhatADatagramHolds(t *testing.T) {
	t.Parallel()

	lan, _, browser := network(t, ssdp.Config{})
	device := lan.Device(address("192.0.2.30"))

	calls, done, stop := browsing(t, browser, ssdp.RootDevice)
	defer stop()

	const usn = "uuid:1::upnp:rootdevice"

	long := func(at int) string {
		return fmt.Sprintf("http://192.0.2.30/%d/%s", at, strings.Repeat("a", 5000))
	}

	device.Say(said("alive", usn, ssdp.RootDevice, long(1), ""))

	if got := next(t, calls, done); got.change != ssdp.Found || len(got.of.Locations) != 1 {
		t.Fatalf("told %v of %d places, want it found at one", got.change, len(got.of.Locations))
	}

	// The second is not taken; the third fits, and is told with the
	// first alone.
	device.Say(said("alive", usn, ssdp.RootDevice, long(2), ""))
	device.Say(said("alive", usn, ssdp.RootDevice, "http://192.0.2.30/3", ""))

	got := next(t, calls, done)
	if got.change != ssdp.Changed || len(got.of.Locations) != 2 ||
		got.of.Locations[0].URL != long(1) || got.of.Locations[1].URL != "http://192.0.2.30/3" {
		t.Errorf(
			"told %v of %d places, want it changed, at the first place and the third",
			got.change,
			len(got.of.Locations),
		)
	}
}
