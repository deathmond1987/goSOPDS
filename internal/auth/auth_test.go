package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

func basicHeader(pair string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(pair))
}

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func setTestSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: store.NowRFC3339()})
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPasswordHashVerify(t *testing.T) {
	h, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(h, "secret1") {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword(h, "secret2") {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("garbage", "secret1") {
		t.Fatal("garbage hash accepted")
	}
	h2, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	if h == h2 {
		t.Fatal("salt reused across hashes")
	}
	if !VerifyPassword(h2, "secret1") {
		t.Fatal("second hash verify failed")
	}
}

func TestEnsureUserAuthenticate(t *testing.T) {
	st := testStore(t)
	created, err := EnsureUser(st, "reader", "secret1", false)
	if err != nil || !created {
		t.Fatalf("ensure = %v, %v", created, err)
	}
	created, err = EnsureUser(st, "reader", "other", false)
	if err != nil || created {
		t.Fatalf("re-ensure = %v, %v", created, err)
	}
	if _, err := EnsureUser(st, "bad name", "secret1", false); err == nil {
		t.Fatal("invalid username accepted")
	}
	if _, err := EnsureUser(st, "ok", "123", false); err == nil {
		t.Fatal("short password accepted")
	}
	u, ok := Authenticate(st, "reader", "secret1")
	if !ok || u.Username != "reader" || u.IsAdmin || !u.IsActive {
		t.Fatalf("authenticate = %+v, %v", u, ok)
	}
	if _, ok := Authenticate(st, "reader", "wrong"); ok {
		t.Fatal("wrong password authenticated")
	}
	if _, ok := Authenticate(st, "nobody", "secret1"); ok {
		t.Fatal("unknown user authenticated")
	}
	err = st.Update(func(tx *bolt.Tx) error {
		u, _ := GetStoredUser(tx, "reader")
		u.IsActive = false
		return PutStoredUser(tx, u)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate(st, "reader", "secret1"); ok {
		t.Fatal("inactive user authenticated")
	}
}

func TestSessions(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	token, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	name, ok := SessionUser(st, token)
	if !ok || name != "reader" {
		t.Fatalf("session lookup = %q, %v", name, ok)
	}
	if _, ok := SessionUser(st, "bogus"); ok {
		t.Fatal("bogus token accepted")
	}
	DeleteSession(st, token)
	if _, ok := SessionUser(st, token); ok {
		t.Fatal("deleted session accepted")
	}

	expired := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	err = st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(sessionRec{Username: "reader", Created: expired, Expires: expired})
		if err := tx.Bucket([]byte("sessions")).Put([]byte("tok-expired"), raw); err != nil {
			return err
		}
		raw, _ = json.Marshal(sessionRec{Username: "reader", Created: future, Expires: future})
		return tx.Bucket([]byte("sessions")).Put([]byte("tok-fresh"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := SessionUser(st, "tok-expired"); ok {
		t.Fatal("expired session accepted")
	}
	var present bool
	_ = st.View(func(tx *bolt.Tx) error {
		present = tx.Bucket([]byte("sessions")).Get([]byte("tok-expired")) != nil
		return nil
	})
	if !present {
		t.Fatal("expired session deleted without purge")
	}
	if _, ok := SessionUser(st, "tok-fresh"); !ok {
		t.Fatal("fresh session rejected")
	}
	n, err := PurgeSessions(st)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("purged = %d, want 1", n)
	}
	_ = st.View(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("sessions")).Get([]byte("tok-expired")) != nil {
			t.Fatal("expired session not purged")
		}
		return nil
	})
	if _, ok := SessionUser(st, "tok-fresh"); !ok {
		t.Fatal("fresh session rejected after purge")
	}
}

func TestPurgeSessions(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	expired := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	future := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("sessions"))
		raw, _ := json.Marshal(sessionRec{Username: "reader", Created: expired, Expires: expired})
		if err := b.Put([]byte("s-expired"), raw); err != nil {
			return err
		}
		if err := b.Put([]byte("s-broken"), []byte("not-json")); err != nil {
			return err
		}
		raw, _ = json.Marshal(sessionRec{Username: "reader", Created: future, Expires: future})
		return b.Put([]byte("s-fresh"), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	n, err := PurgeSessions(st)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("purged = %d, want 2", n)
	}
	err = st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("sessions"))
		if b.Get([]byte("s-expired")) != nil || b.Get([]byte("s-broken")) != nil {
			t.Fatal("expired/broken session survived purge")
		}
		if b.Get([]byte("s-fresh")) == nil {
			t.Fatal("fresh session purged")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := SessionUser(st, tok); !ok {
		t.Fatal("session rejected after purge")
	}
}

func TestPasswordHashIterations(t *testing.T) {
	h, err := HashPassword("secret1")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(h, "$")
	if len(parts) != 5 {
		t.Fatalf("hash format: %q", h)
	}
	iter, err := strconv.Atoi(parts[2])
	if err != nil || iter != pbkdf2Iter {
		t.Fatalf("iter = %q, want %d", parts[2], pbkdf2Iter)
	}
	if pbkdf2Iter < 600000 {
		t.Fatalf("pbkdf2Iter = %d, want >= 600000 (OWASP 2024+)", pbkdf2Iter)
	}
}

func TestVerifyPasswordRejectsHugeIter(t *testing.T) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	h := fmt.Sprintf("pbkdf2$sha256$%d$%s$%s", maxPBKDF2Iter+1,
		base64.StdEncoding.EncodeToString(salt),
		base64.StdEncoding.EncodeToString(make([]byte, 32)))
	start := time.Now()
	if VerifyPassword(h, "secret1") {
		t.Fatal("hash with huge iter accepted")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("verification with huge iter took %v — DoS vector", elapsed)
	}
}

func TestVerifyPasswordLegacyIter(t *testing.T) {
	pw := "secret1"
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, 64000, 32)
	if err != nil {
		t.Fatal(err)
	}
	legacy := fmt.Sprintf("pbkdf2$sha256$64000$%s$%s",
		base64.StdEncoding.EncodeToString(salt),
		base64.StdEncoding.EncodeToString(key))
	if !VerifyPassword(legacy, pw) {
		t.Fatal("legacy 64k-iter hash rejected")
	}
}

func TestAuthenticateDummyWork(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, ok := Authenticate(st, "ghost", "secret1"); ok {
		t.Fatal("unknown user authenticated")
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Fatalf("unknown-user auth took %v — timing oracle (no dummy pbkdf2)", elapsed)
	}
}

func TestShelfListDeterministicOrder(t *testing.T) {
	st := testStore(t)
	uids := []uint64{42, 7, 19, 3, 88, 11, 25, 6, 99, 14, 31, 2, 57, 8, 73, 20, 45, 1, 66, 12, 38, 5, 91, 27, 60}
	err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		same := "2026-12-13T10:00:00Z"
		for _, uid := range uids {
			if err := b.Put(shelfKey("reader", uid), []byte(same)); err != nil {
				return err
			}
		}
		return b.Put(shelfKey("reader", 100), []byte("2026-12-13T11:00:00Z"))
	})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]uint64{100}, 1, 2, 3, 5, 6, 7, 8, 11, 12, 14, 19, 20, 25, 27, 31, 38, 42, 45, 57, 60, 66, 73, 88, 91, 99)
	for attempt := 0; attempt < 5; attempt++ {
		list := ShelfList(st, "reader")
		if len(list) != len(want) {
			t.Fatalf("len = %d, want %d", len(list), len(want))
		}
		for i := range want {
			if list[i].UID != want[i] {
				t.Fatalf("attempt %d: pos %d = %d, want %d", attempt, i, list[i].UID, want[i])
			}
		}
	}
}

func TestSessionInactiveUser(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	token, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		u, _ := GetStoredUser(tx, "reader")
		u.IsActive = false
		return PutStoredUser(tx, u)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := SessionUser(st, token); ok {
		t.Fatal("session of inactive user accepted")
	}
}

func TestAuthEnabled(t *testing.T) {
	st := testStore(t)
	if !AuthEnabled(st) {
		t.Fatal("auth should default to enabled")
	}
	for _, v := range []string{"0", "false", "no", "off", "OFF", "False"} {
		setTestSetting(t, st, "GOSOPDS_AUTH", v)
		if AuthEnabled(st) {
			t.Fatalf("value %q should disable auth", v)
		}
	}
	for _, v := range []string{"1", "true", "yes", "on", ""} {
		setTestSetting(t, st, "GOSOPDS_AUTH", v)
		if !AuthEnabled(st) {
			t.Fatalf("value %q should keep auth enabled", v)
		}
	}
}

func TestBasicAuthAndUserFromRequest(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/opds/v2/", nil)
	if _, ok := BasicAuthUser(st, req); ok {
		t.Fatal("empty auth header accepted")
	}
	req.Header.Set("Authorization", "Basic dXNlcjpzZWNyZXQx")
	if _, ok := BasicAuthUser(st, req); ok {
		t.Fatal("unknown user accepted")
	}
	req.Header.Set("Authorization", "Basic YWJjZGVm")
	if _, ok := BasicAuthUser(st, req); ok {
		t.Fatal("no colon accepted")
	}
	req.Header.Set("Authorization", "Bearer token")
	if _, ok := BasicAuthUser(st, req); ok {
		t.Fatal("bearer accepted")
	}
	req.Header.Set("Authorization", basicHeader("reader:secret1"))
	if name, ok := BasicAuthUser(st, req); !ok || name != "reader" {
		t.Fatalf("basic auth = %q, %v", name, ok)
	}

	token, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest("GET", "/opds/v2/", nil)
	req2.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	if name, ok := UserFromRequest(st, req2); !ok || name != "reader" {
		t.Fatalf("cookie user = %q, %v", name, ok)
	}
	req3 := httptest.NewRequest("GET", "/opds/v2/", nil)
	req3.Header.Set("Authorization", basicHeader("reader:secret1"))
	req3.AddCookie(&http.Cookie{Name: CookieName, Value: token})
	if name, ok := UserFromRequest(st, req3); !ok || name != "reader" {
		t.Fatalf("hybrid user = %q, %v", name, ok)
	}
}

func TestShelf(t *testing.T) {
	st := testStore(t)
	if err := AddToShelf(st, "reader", 7); err != nil {
		t.Fatal(err)
	}
	e1, ok := ShelfGet(st, "reader", 7)
	if !ok || e1.Readtime == "" {
		t.Fatalf("shelf get = %+v, %v", e1, ok)
	}
	if err := AddToShelf(st, "reader", 7); err != nil {
		t.Fatal(err)
	}
	e2, _ := ShelfGet(st, "reader", 7)
	if e2.Readtime != e1.Readtime {
		t.Fatal("re-add overwrote readtime")
	}
	if err := AddToShelf(st, "other", 7); err != nil {
		t.Fatal(err)
	}
	list := ShelfList(st, "reader")
	if len(list) != 1 || list[0].UID != 7 {
		t.Fatalf("reader shelf = %+v", list)
	}
	list = ShelfList(st, "other")
	if len(list) != 1 || list[0].UID != 7 {
		t.Fatalf("other shelf = %+v", list)
	}
	for i := uint64(1); i <= 3; i++ {
		if err := AddToShelf(st, "reader", i); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddToShelf(st, "reader", 9); err != nil {
		t.Fatal(err)
	}
	list = ShelfList(st, "reader")
	if len(list) != 5 {
		t.Fatalf("shelf size = %d", len(list))
	}
	if err := st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("shelves"))
		entries := map[uint64]string{
			1: "2026-01-01T00:00:00Z",
			2: "2026-03-01T00:00:00Z",
			3: "2026-02-01T00:00:00Z",
		}
		for uid, ts := range entries {
			if err := b.Put(shelfKey("order", uid), []byte(ts)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	list = ShelfList(st, "order")
	if len(list) != 3 || list[0].UID != 2 || list[1].UID != 3 || list[2].UID != 1 {
		t.Fatalf("newest first violated: %+v", list)
	}
	removed, err := ClearShelf(st, "reader")
	if err != nil || removed != 5 {
		t.Fatalf("clear = %d, %v", removed, err)
	}
	if n := len(ShelfList(st, "reader")); n != 0 {
		t.Fatalf("shelf not cleared: %d", n)
	}
	if n := len(ShelfList(st, "other")); n != 1 {
		t.Fatalf("other shelf affected: %d", n)
	}
	if err := RemoveFromShelf(st, "other", 7); err != nil {
		t.Fatal(err)
	}
	if _, ok := ShelfGet(st, "other", 7); ok {
		t.Fatal("remove failed")
	}
}

func TestDeleteUserSessions(t *testing.T) {
	st := testStore(t)
	if _, err := EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureUser(st, "admin", "secret2", true); err != nil {
		t.Fatal(err)
	}
	tokA, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	tokA2, err := CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	tokB, err := CreateSession(st, "admin")
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		return DeleteUserSessions(tx, "reader")
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := SessionUser(st, tokA); ok {
		t.Fatal("session of user with deleted sessions accepted")
	}
	if _, ok := SessionUser(st, tokA2); ok {
		t.Fatal("second session accepted")
	}
	if _, ok := SessionUser(st, tokB); !ok {
		t.Fatal("other user's session rejected")
	}
}
