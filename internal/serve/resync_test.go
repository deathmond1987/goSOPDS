package serve

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

var errResyncBoom = errors.New("boom")

type resyncRecorder struct {
	mu          sync.Mutex
	calls       int
	inFlight    int
	maxInFlight int
}

func (r *resyncRecorder) enter() {
	r.mu.Lock()
	r.calls++
	r.inFlight++
	if r.inFlight > r.maxInFlight {
		r.maxInFlight = r.inFlight
	}
	r.mu.Unlock()
}

func (r *resyncRecorder) leave() {
	r.mu.Lock()
	r.inFlight--
	r.mu.Unlock()
}

func (r *resyncRecorder) snapshot() (calls, maxInFlight int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, r.maxInFlight
}

func waitResyncCalls(t *testing.T, rec *resyncRecorder, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if calls, _ := rec.snapshot(); calls >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	calls, _ := rec.snapshot()
	t.Fatalf("resync calls = %d, want %d", calls, want)
}

func blockingResync(rec *resyncRecorder, started chan struct{}, release chan struct{}) func() error {
	return func() error {
		rec.enter()
		started <- struct{}{}
		<-release
		rec.leave()
		return nil
	}
}

func TestResyncTriggerKeepsSingleResyncInFlight(t *testing.T) {
	var rec resyncRecorder
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	trig := newResyncTrigger(
		func(fn func()) { go fn() },
		blockingResync(&rec, started, release),
		discardLog(),
	)

	trig.request()
	<-started
	trig.request()
	time.Sleep(100 * time.Millisecond)

	if calls, _ := rec.snapshot(); calls != 1 {
		t.Fatalf("resync calls while the first one is still running = %d, want 1", calls)
	}

	close(release)
	waitResyncCalls(t, &rec, 2)
	time.Sleep(100 * time.Millisecond)

	calls, maxInFlight := rec.snapshot()
	if calls != 2 {
		t.Fatalf("resync calls after release = %d, want 2 (queued apply must be replayed)", calls)
	}
	if maxInFlight != 1 {
		t.Fatalf("max concurrent resync = %d, want 1", maxInFlight)
	}
}

func TestResyncTriggerCollapsesBurstIntoSingleReplay(t *testing.T) {
	var rec resyncRecorder
	started := make(chan struct{}, 8)
	release := make(chan struct{})
	trig := newResyncTrigger(
		func(fn func()) { go fn() },
		blockingResync(&rec, started, release),
		discardLog(),
	)

	trig.request()
	<-started
	for i := 0; i < 5; i++ {
		trig.request()
	}

	close(release)
	waitResyncCalls(t, &rec, 2)
	time.Sleep(100 * time.Millisecond)

	calls, maxInFlight := rec.snapshot()
	if calls != 2 {
		t.Fatalf("resync calls = %d, want 2 (a burst of applies must collapse into one replay)", calls)
	}
	if maxInFlight != 1 {
		t.Fatalf("max concurrent resync = %d, want 1", maxInFlight)
	}
}

func TestResyncTriggerLogsFailureAndStaysUsable(t *testing.T) {
	var buf bytes.Buffer
	var rec resyncRecorder
	trig := newResyncTrigger(
		func(fn func()) { fn() },
		func() error {
			rec.enter()
			defer rec.leave()
			return errResyncBoom
		},
		slog.New(slog.NewTextHandler(&buf, nil)).With("component", "booktracker"),
	)

	trig.request()
	trig.request()

	out := buf.String()
	if !strings.Contains(out, "component=booktracker") || !strings.Contains(out, "resync failed") || !strings.Contains(out, "boom") {
		t.Fatalf("log = %q, want the resync failure", out)
	}
	calls, _ := rec.snapshot()
	if calls != 2 {
		t.Fatalf("resync calls = %d, want 2 (both applies replayed after the failure)", calls)
	}
}
