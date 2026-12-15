package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"gosopds/internal/testcorpus"
)

func waitForHealth(t *testing.T, client *http.Client, addr string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			t.Fatalf("healthz = %d", resp.StatusCode)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("healthz never answered")
}

func bookCount(t *testing.T, client *http.Client, addr string) int {
	t.Helper()
	resp, err := client.Get("http://" + addr + "/api/books?searchtype=m")
	if err != nil {
		t.Fatalf("books request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("books code = %d", resp.StatusCode)
	}
	var body struct {
		Total int `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("books json: %v", err)
	}
	return body.Total
}

func loginAdminCookie(t *testing.T, client *http.Client, addr string) *http.Cookie {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"username": "root", "password": "secret123"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post("http://"+addr+"/api/login", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login code = %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		return c
	}
	t.Fatal("login returned no cookie")
	return nil
}

func TestServeRunWatchFollowsLiveScanWatchSetting(t *testing.T) {
	addr, _, lib := serveEnvDirs(t)
	t.Setenv("GOSOPDS_ADMIN_USER", "root")
	t.Setenv("GOSOPDS_ADMIN_PASS", "secret123")
	t.Setenv("GOSOPDS_SCAN_WATCH_INTERVAL", "5s")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, nil) }()

	client := &http.Client{Timeout: 3 * time.Second}
	waitForHealth(t, client, addr)

	_, err := testcorpus.Generate(lib, []testcorpus.Spec{{
		Name: "live_book", Title: "Живая Книга", Author: "Тест Тест",
		Genres: []string{"test"}, Format: testcorpus.INPX, Lang: "ru", Date: "2024-01-01",
	}})
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(6 * time.Second)
	if got := bookCount(t, client, addr); got != 0 {
		cancel()
		<-done
		t.Fatalf("books with watch disabled = %d, want 0", got)
	}

	cookie := loginAdminCookie(t, client, addr)
	raw, err := json.Marshal(map[string]string{"key": "GOSOPDS_SCAN_WATCH", "value": "true"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPut, "http://"+addr+"/api/admin/settings", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("put setting: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		<-done
		t.Fatalf("put setting code = %d: %s", resp.StatusCode, body)
	}

	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if bookCount(t, client, addr) > 0 {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Run: %v", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("Run did not return after cancel")
			}
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	cancel()
	<-done
	t.Fatal("watch never imported the pending inpx after GOSOPDS_SCAN_WATCH was enabled live")
}
