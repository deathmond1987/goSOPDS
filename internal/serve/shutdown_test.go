package serve

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
	"gosopds/internal/testcorpus"
)

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestBGGroupDrainWaitsForTasks(t *testing.T) {
	g := newBGGroup(context.Background())
	finished := make(chan struct{})
	g.start(func() {
		time.Sleep(150 * time.Millisecond)
		close(finished)
	})
	start := time.Now()
	if !g.drain(5 * time.Second) {
		t.Fatal("drain reported a timeout although the task finished")
	}
	select {
	case <-finished:
	default:
		t.Fatal("drain returned before the task finished")
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("drain returned after %s, the task needed 150ms", elapsed)
	}
}

func TestBGGroupDrainTimesOut(t *testing.T) {
	g := newBGGroup(context.Background())
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	entered := make(chan struct{})
	g.start(func() {
		close(entered)
		<-release
	})
	<-entered
	start := time.Now()
	if g.drain(100 * time.Millisecond) {
		t.Fatal("drain must report a timeout while a task is stuck")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("drain waited %s despite the 100ms budget", elapsed)
	}
	if g.ctx.Err() == nil {
		t.Fatal("drain must cancel the shared context")
	}
}

func TestBGGroupStartAfterDrainIsDropped(t *testing.T) {
	g := newBGGroup(context.Background())
	g.drain(time.Second)
	ran := make(chan struct{}, 1)
	g.start(func() { close(ran) })
	select {
	case <-ran:
		t.Fatal("a task started after drain must be dropped")
	case <-time.After(200 * time.Millisecond):
	}
	if !g.drain(time.Second) {
		t.Fatal("drain after a dropped task must still succeed")
	}
}

func TestStopBackgroundClosesStoreAfterTasks(t *testing.T) {
	g := newBGGroup(context.Background())
	var mu sync.Mutex
	var order []string
	record := func(what string) {
		mu.Lock()
		order = append(order, what)
		mu.Unlock()
	}
	cronStopped := false
	g.start(func() {
		time.Sleep(100 * time.Millisecond)
		record("task")
	})
	stopBackground(g,
		func() { cronStopped = true },
		func() error { record("close"); return nil },
		5*time.Second,
		discardLog(),
	)
	if !cronStopped {
		t.Fatal("cronStop was not called")
	}
	if len(order) != 2 || order[0] != "task" || order[1] != "close" {
		t.Fatalf("shutdown order = %v, want [task close]", order)
	}
}

func TestStopBackgroundClosesStoreAfterTimeout(t *testing.T) {
	g := newBGGroup(context.Background())
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	entered := make(chan struct{})
	g.start(func() {
		close(entered)
		<-release
	})
	<-entered
	closed := make(chan struct{})
	start := time.Now()
	stopBackground(g, func() {}, func() error { close(closed); return nil }, 100*time.Millisecond, discardLog())
	select {
	case <-closed:
	default:
		t.Fatal("store was not closed")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("shutdown waited %s despite the 100ms budget", elapsed)
	}
}

func TestServeRunShutdownDrainsBackgroundTasks(t *testing.T) {
	data := t.TempDir()
	lib := t.TempDir()
	addr := freeAddr(t)
	t.Setenv("GOSOPDS_DATA_DIR", data)
	t.Setenv("GOSOPDS_ROOT_LIB", lib)
	t.Setenv("GOSOPDS_LISTEN_ADDR", addr)
	t.Setenv("GOSOPDS_SCAN_START_DIRECTLY", "true")
	t.Setenv("GOSOPDS_SCAN_WATCH", "false")
	t.Setenv("GOSOPDS_TELEBOT_ENABLE", "false")
	if _, err := testcorpus.Generate(lib, testcorpus.Corpus()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, nil) }()

	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not return after cancel")
	}

	st, err := store.Open(filepath.Join(data, "sopds.bolt"))
	if err != nil {
		t.Fatalf("store must be reopenable after shutdown: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Ping(); err != nil {
		t.Fatalf("ping after shutdown: %v", err)
	}
	if err := st.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket([]byte("meta"))
		if meta == nil {
			t.Error("meta bucket missing")
			return nil
		}
		return meta.Put([]byte("shutdown_probe"), []byte("1"))
	}); err != nil {
		t.Fatalf("write after shutdown: %v", err)
	}
	if err := st.View(func(tx *bolt.Tx) error {
		if v := tx.Bucket([]byte("meta")).Get([]byte("shutdown_probe")); string(v) != "1" {
			t.Errorf("shutdown_probe = %q, want 1", v)
		}
		return nil
	}); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if info, err := os.Stat(filepath.Join(data, "sopds.bolt")); err != nil {
		t.Errorf("db file missing: %v", err)
	} else if info.Size() == 0 {
		t.Error("db file is empty")
	}
}
