package torrent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadTorrentSettingsSyncTimeout(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	if got := loadTorrentSettings(st).syncTimeout; got != defaultSyncTimeout {
		t.Fatalf("default = %s, want %s", got, defaultSyncTimeout)
	}
	cases := []struct{ in, want string }{
		{"60", "1m0s"},
		{"0", "0s"},
		{" 300 ", "5m0s"},
		{"abc", defaultSyncTimeout.String()},
		{"-5", defaultSyncTimeout.String()},
		{"", defaultSyncTimeout.String()},
	}
	for _, c := range cases {
		setSetting(t, st, "GOSOPDS_TORRENT_SYNC_TIMEOUT", c.in)
		if got := loadTorrentSettings(st).syncTimeout.String(); got != c.want {
			t.Fatalf("GOSOPDS_TORRENT_SYNC_TIMEOUT=%q -> %s, want %s", c.in, got, c.want)
		}
	}
	_ = eng
}

func TestBackoffGrowsAndCaps(t *testing.T) {
	eng, _, _, _, _ := newTestEngine(t)
	want := []time.Duration{
		30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute,
		8 * time.Minute, 15 * time.Minute, 15 * time.Minute,
	}
	for i, w := range want {
		eng.noteSyncError()
		got := time.Until(eng.backoffUntil)
		if got < w-time.Second || got > w+time.Second {
			t.Fatalf("error %d: backoff = %s, want %s", i+1, got, w)
		}
		if !eng.backoffActive() {
			t.Fatalf("error %d: backoffActive = false, want true", i+1)
		}
	}
	eng.resetSyncErrors()
	if eng.backoffActive() {
		t.Fatal("backoffActive after reset, want false")
	}
	eng.noteSyncError()
	if got := time.Until(eng.backoffUntil); got < 29*time.Second || got > 31*time.Second {
		t.Fatalf("backoff after reset = %s, want 30s", got)
	}
}

func TestTickSkipsWhileBackoffActive(t *testing.T) {
	eng, st, _, _, stub := newTestEngine(t)
	hash := strings.Repeat("d", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	stub.err = errors.New("dead seed")

	eng.tick(context.Background())
	if stub.calls != 1 {
		t.Fatalf("first tick calls = %d, want 1", stub.calls)
	}
	if !eng.backoffActive() {
		t.Fatal("failed sync must arm a backoff")
	}
	eng.tick(context.Background())
	eng.tick(context.Background())
	if stub.calls != 1 {
		t.Fatalf("ticks during backoff called the fetcher %d times, want 1", stub.calls)
	}
	if got := eng.loadState().Status; got != StatusError {
		t.Fatalf("status = %q, want %q", got, StatusError)
	}
	eng.resetSyncErrors()
	eng.tick(context.Background())
	if stub.calls != 2 {
		t.Fatalf("tick after reset calls = %d, want 2", stub.calls)
	}
}

type ctxAwareFetcher struct {
	entered chan struct{}
}

func (f *ctxAwareFetcher) Fetch(ctx context.Context, _ FetchRequest) (*TorrentInfo, error) {
	close(f.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestRunSyncAppliesTimeout(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("e", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	setSetting(t, st, "GOSOPDS_TORRENT_SYNC_TIMEOUT", "1")
	eng.SetFetcher(&ctxAwareFetcher{entered: make(chan struct{})})

	start := time.Now()
	err := eng.SyncNow(context.Background())
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("SyncNow must fail when the sync timeout hits")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed < 900*time.Millisecond || elapsed > 6*time.Second {
		t.Fatalf("SyncNow took %s, want the 1s timeout", elapsed)
	}
	if got := eng.loadState().Status; got != StatusError {
		t.Fatalf("status = %q, want %q", got, StatusError)
	}
	eng.mu.Lock()
	running := eng.cancelFn != nil
	eng.mu.Unlock()
	if running {
		t.Fatal("cancelFn must be released after a timed-out sync")
	}

	setSetting(t, st, "GOSOPDS_TORRENT_SYNC_TIMEOUT", "0")
	eng.SetFetcher(&ctxAwareFetcher{entered: make(chan struct{})})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = eng.SyncNow(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err with timeout=0 = %v, want the caller deadline to apply", err)
	}
}

type slowStopFetcher struct {
	entered chan struct{}
	release chan struct{}
}

func (f *slowStopFetcher) Fetch(ctx context.Context, _ FetchRequest) (*TorrentInfo, error) {
	close(f.entered)
	<-f.release
	time.Sleep(200 * time.Millisecond)
	return nil, ctx.Err()
}

func TestWaitSyncStoppedWaitsForRealStop(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("f", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	f := &slowStopFetcher{entered: make(chan struct{}), release: make(chan struct{})}
	eng.SetFetcher(f)

	go func() { _ = eng.SyncNow(context.Background()) }()
	<-f.entered
	eng.Stop()
	close(f.release)

	start := time.Now()
	if err := eng.waitSyncStopped(context.Background()); err != nil {
		t.Fatalf("waitSyncStopped: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("waitSyncStopped returned after %s, want to wait for the real stop", elapsed)
	}
	eng.mu.Lock()
	running := eng.cancelFn != nil
	eng.mu.Unlock()
	if running {
		t.Fatal("cancelFn must be nil once waitSyncStopped returned")
	}
}

type progressFetcher struct {
	eng    *Engine
	states int
}

func (f *progressFetcher) Fetch(_ context.Context, req FetchRequest) (*TorrentInfo, error) {
	for i := int64(1); i <= 20; i++ {
		req.Progress(i, 20, 1)
		if st := f.eng.loadState(); st.Status == StatusFetching && st.Downloaded == i {
			f.states++
		}
	}
	return nil, context.DeadlineExceeded
}

func TestProgressBurstWritesStateOnce(t *testing.T) {
	eng, st, _, _, _ := newTestEngine(t)
	hash := strings.Repeat("a", 40)
	setSetting(t, st, "GOSOPDS_TORRENT_MAGNET", magnetFor(hash))
	f := &progressFetcher{eng: eng}
	eng.SetFetcher(f)

	if err := eng.SyncNow(context.Background()); err == nil {
		t.Fatal("fetcher must fail the sync")
	}
	if f.states != 1 {
		t.Fatalf("progress state writes = %d, want 1 per %s", f.states, progressWriteEvery)
	}
}

func TestProgressGateThrottles(t *testing.T) {
	var g progressGate
	t0 := time.Now()
	if !g.allowAt(t0, progressWriteEvery) {
		t.Fatal("first progress must be written")
	}
	if g.allowAt(t0.Add(time.Second), progressWriteEvery) {
		t.Fatal("progress inside the interval must be skipped")
	}
	if g.allowAt(t0.Add(progressWriteEvery-time.Millisecond), progressWriteEvery) {
		t.Fatal("progress just before the interval must be skipped")
	}
	if !g.allowAt(t0.Add(progressWriteEvery), progressWriteEvery) {
		t.Fatal("progress at the interval must be written")
	}
	if !g.allowAt(t0.Add(2*progressWriteEvery), progressWriteEvery) {
		t.Fatal("progress after the interval must be written")
	}
}

func TestProgressGateIsConcurrencySafe(t *testing.T) {
	var g progressGate
	var mu sync.Mutex
	allowed := 0
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g.allow(progressWriteEvery) {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 1 {
		t.Fatalf("allowed = %d, want exactly 1 per interval", allowed)
	}
}
