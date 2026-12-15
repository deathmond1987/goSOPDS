package serve

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func serveEnvDirs(t *testing.T) (string, string, string) {
	t.Helper()
	data := t.TempDir()
	lib := t.TempDir()
	addr := freeAddr(t)
	t.Setenv("GOSOPDS_DATA_DIR", data)
	t.Setenv("GOSOPDS_ROOT_LIB", lib)
	t.Setenv("GOSOPDS_LISTEN_ADDR", addr)
	t.Setenv("GOSOPDS_SCAN_START_DIRECTLY", "false")
	t.Setenv("GOSOPDS_SCAN_WATCH", "false")
	t.Setenv("GOSOPDS_TORRENT_MAGNET", "")
	return addr, data, lib
}

func serveEnv(t *testing.T) (string, string) {
	t.Helper()
	addr, data, _ := serveEnvDirs(t)
	return addr, data
}

func TestServeRunLifecycle(t *testing.T) {
	addr, _ := serveEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, nil) }()

	client := &http.Client{Timeout: 2 * time.Second}
	var code int
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			code = resp.StatusCode
			resp.Body.Close()
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if code == 0 {
		cancel()
		t.Fatal("healthz never answered")
	}
	if code != http.StatusOK {
		t.Errorf("healthz = %d", code)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestServeRunCreatesAdmin(t *testing.T) {
	addr, data := serveEnv(t)
	t.Setenv("GOSOPDS_ADMIN_USER", "root")
	t.Setenv("GOSOPDS_ADMIN_PASS", "secret123")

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
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "sopds.bolt")); err != nil {
		t.Errorf("db missing: %v", err)
	}
}

func TestServeRunAdminWithoutPassword(t *testing.T) {
	serveEnv(t)
	t.Setenv("GOSOPDS_ADMIN_USER", "root")
	err := Run(context.Background(), nil)
	if err == nil {
		t.Fatal("admin user without password must fail")
	}
}
