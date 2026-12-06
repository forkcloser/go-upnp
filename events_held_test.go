package upnp_test

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forkcloser/go-upnp"
)

// TestWhatAWatchLeftBehindHolds: the events a Watch has not told yet
// are held as they arrived, a mebibyte each at most, whatever a device
// writes in them: a property of four bytes is not held as an argument
// of thirty-two.
//
//nolint:paralleltest // it measures what the whole process holds
func TestWhatAWatchLeftBehindHolds(t *testing.T) {
	subscriber, callback := served(t)
	fake := device(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	entered, release, done := make(chan struct{}, 1), make(chan struct{}), make(chan error, 1)

	// The handler stays in the first event, and the rest wait.
	go func() {
		done <- subscriber.Watch(ctx, fake.Client(), evented(fake), callback, func(event upnp.Event) {
			if event.Seq == 0 {
				entered <- struct{}{}

				<-release
			}
		})
	}()

	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("the Watch ended: %v", err)
	}

	const (
		open, shut = "<propertyset><property>", "</property></propertyset>"
		events     = 8
		most       = 3 << 19
	)

	body := open + strings.Repeat("<a/>", (1<<20-len(open)-len(shut))/len("<a/>")) + shut

	var before, after runtime.MemStats

	// Twice: what a finalizer frees is gone after the second.
	//revive:disable:call-to-gc
	runtime.GC()
	runtime.GC()
	//revive:enable:call-to-gc
	runtime.ReadMemStats(&before)

	for seq := 1; seq <= events; seq++ {
		if got := fake.Send(strconv.Itoa(seq), body); !slices.Equal(got, []int{200}) {
			t.Fatalf("event %d was answered %v", seq, got)
		}
	}

	//revive:disable:call-to-gc
	runtime.GC()
	runtime.GC()
	//revive:enable:call-to-gc
	runtime.ReadMemStats(&after)

	if each := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) / events; each > most {
		t.Errorf("an event that waits costs %d bytes to hold, want %d at most", each, most)
	}

	close(release)
	runtime.KeepAlive(body)

	// The Watch tells what waited once released: left to it, it would
	// still allocate under whatever measures the process next.
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("the Watch ended with %v", err)
	}
}
