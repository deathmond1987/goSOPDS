package serve

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

func queueTestLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func waitQueueRunning(t *testing.T, q *scanQueue, want bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if q.running() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("running() did not become %v", want)
}

func TestScanQueueRunsRequestThatArrivesDuringScan(t *testing.T) {
	q := newScanQueue()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var seen []string
	started := make(chan string, 8)
	release := make(chan struct{})

	go q.run(ctx, func(source string) {
		mu.Lock()
		seen = append(seen, source)
		mu.Unlock()
		started <- source
		if source == "first" {
			<-release
		}
	}, queueTestLog())

	q.request("first", queueTestLog())
	if got := <-started; got != "first" {
		t.Fatalf("first scan source = %q, want first", got)
	}
	waitQueueRunning(t, q, true)

	q.request("torrent_sync", queueTestLog())

	close(release)

	select {
	case got := <-started:
		if got != "torrent_sync" {
			t.Fatalf("follow-up scan source = %q, want torrent_sync", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request arriving during a scan was dropped")
	}

	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "first" || got[1] != "torrent_sync" {
		t.Fatalf("scans = %v, want [first torrent_sync]", got)
	}
	waitQueueRunning(t, q, false)
}

func TestScanQueueCoalescesRequestsWhileBusy(t *testing.T) {
	q := newScanQueue()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	var mu sync.Mutex
	var seen []string
	started := make(chan struct{}, 8)
	gate := make(chan struct{})

	go func() {
		q.run(ctx, func(source string) {
			mu.Lock()
			seen = append(seen, source)
			mu.Unlock()
			started <- struct{}{}
			<-gate
		}, queueTestLog())
		close(done)
	}()

	q.request("first", queueTestLog())
	<-started

	q.request("watch_inpx", queueTestLog())
	q.request("cron", queueTestLog())
	q.request("torrent_sync", queueTestLog())

	close(gate)

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no follow-up scan after the busy period")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after context cancel")
	}

	mu.Lock()
	got := append([]string(nil), seen...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "first" {
		t.Fatalf("scans = %v, want exactly one follow-up scan after first", got)
	}
}

func TestScanQueueStopsOnContextDone(t *testing.T) {
	q := newScanQueue()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		q.run(ctx, func(string) {}, queueTestLog())
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not return after context cancel")
	}
}
