package upnp_test

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/forkcloser/go-upnp"
	"github.com/forkcloser/go-upnp/upnptest"
)

// running is the goroutines that run upnp's own code, as the runtime
// writes them, each under the name the runtime gives it.
func running() map[string]string {
	stacks := make([]byte, 1<<16)

	for {
		n := runtime.Stack(stacks, true)
		if n < len(stacks) {
			stacks = stacks[:n]

			break
		}

		stacks = make([]byte, 2*len(stacks))
	}

	found := map[string]string{}

	for one := range strings.SplitSeq(string(stacks), "\n\n") {
		if strings.Contains(one, "\ngithub.com/forkcloser/go-upnp.") {
			name, _, _ := strings.Cut(one, " [")
			found[name] = one
		}
	}

	return found
}

// TestNothingRunsPastAWatch: once a Watch has returned, no goroutine
// runs upnp's code, the one it starts when its context ends while the
// subscription is asked for included. That one was let go and not waited
// for: it was still in upnp's code after the Watch that started it.
//
//nolint:paralleltest // it reads what the whole process runs
func TestNothingRunsPastAWatch(t *testing.T) {
	subscriber := upnp.NewSubscriber()
	service := upnp.Service{Type: upnptest.SwitchType, Events: "http://device.invalid/events"}

	// What a test before this one left running is not this Watch's.
	before := running()

	// One round may miss a goroutine that is about to end: many do not.
	for range 200 {
		ctx, cancel := context.WithCancel(t.Context())

		// The context ends while the subscription is asked for, and the
		// asking fails at once.
		client := doer(func(*http.Request) (*http.Response, error) {
			cancel()

			return nil, errGone
		})

		err := subscriber.Watch(ctx, client, service, "http://callback.invalid/events/", func(upnp.Event) {})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("a Watch whose context ended while subscribing = %v", err)
		}

		for name, stack := range running() {
			if _, was := before[name]; !was {
				t.Fatalf("a Watch that returned left running:\n%s", stack)
			}
		}
	}
}
