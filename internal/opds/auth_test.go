package opds

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gosopds/internal/auth"
)

func basicHeader(pair string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(pair))
}

func doReqAuth(t *testing.T, srv *Server, method, path string, hdr map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	newMux(srv).ServeHTTP(w, req)
	return w
}

func TestOPDSAuthGate(t *testing.T) {
	st, srv := seedStore(t)
	setSetting(t, st, "GOSOPDS_AUTH", "true")
	if _, err := auth.EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	w := doReqAuth(t, srv, "GET", "/opds/v2/", nil, nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous code = %d", w.Code)
	}
	if w.Header().Get("WWW-Authenticate") != authRealm {
		t.Fatalf("realm = %q", w.Header().Get("WWW-Authenticate"))
	}
	if !strings.Contains(w.Body.String(), "Authorization Required") {
		t.Fatalf("body = %s", w.Body.String())
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/books/", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous books code = %d", w.Code)
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/", map[string]string{"Authorization": basicHeader("reader:wrong")}, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad creds code = %d", w.Code)
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/", map[string]string{"Authorization": basicHeader("reader:secret1")}, nil); w.Code != http.StatusOK {
		t.Fatalf("basic auth code = %d", w.Code)
	}
	token, err := auth.CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: auth.CookieName, Value: token}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/", nil, cookie); w.Code != http.StatusOK {
		t.Fatalf("cookie code = %d", w.Code)
	}
	if w := doReqAuth(t, srv, "GET", "/.well-known/opds", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("well-known code = %d", w.Code)
	}
	if w := doReqAuth(t, srv, "GET", "/thumb/1", nil, nil); w.Code == http.StatusUnauthorized {
		t.Fatal("thumb gated")
	}
	if w := doReqAuth(t, srv, "GET", "/opds", nil, nil); w.Code != http.StatusMovedPermanently {
		t.Fatalf("legacy redirect code = %d", w.Code)
	}
	setSetting(t, st, "GOSOPDS_AUTH", "false")
	if w := doReqAuth(t, srv, "GET", "/opds/v2/", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("auth-off code = %d", w.Code)
	}
}

func TestOPDSDownloadShelf(t *testing.T) {
	st, srv := seedDelivery(t)
	setSetting(t, st, "GOSOPDS_AUTH", "true")
	if _, err := auth.EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/download/1/0/", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous download code = %d", w.Code)
	}
	hdr := map[string]string{"Authorization": basicHeader("reader:secret1")}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/download/1/0/", hdr, nil); w.Code != http.StatusOK {
		t.Fatalf("download code = %d", w.Code)
	}
	if e, ok := auth.ShelfGet(st, "reader", 1); !ok || e.Readtime == "" {
		t.Fatalf("shelf after download = %+v, %v", e, ok)
	}
	token, err := auth.CreateSession(st, "reader")
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: auth.CookieName, Value: token}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/download/2/0/", nil, cookie); w.Code != http.StatusOK {
		t.Fatalf("cookie download code = %d", w.Code)
	}
	if _, ok := auth.ShelfGet(st, "reader", 2); !ok {
		t.Fatal("shelf missing after cookie download")
	}
	if _, ok := auth.ShelfGet(st, "other", 2); ok {
		t.Fatal("foreign shelf polluted")
	}
}

func TestOPDSConvertShelf(t *testing.T) {
	st, srv := seedDelivery(t)
	setSetting(t, st, "GOSOPDS_AUTH", "true")
	setSetting(t, st, "GOSOPDS_FB2TOEPUB", "/bin/false")
	if _, err := auth.EnsureUser(st, "reader", "secret1", false); err != nil {
		t.Fatal(err)
	}
	hdr := map[string]string{"Authorization": basicHeader("reader:secret1")}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/convert/1/epub/", hdr, nil); w.Code != http.StatusNotFound {
		t.Fatalf("failed convert code = %d", w.Code)
	}
	if _, ok := auth.ShelfGet(st, "reader", 1); !ok {
		t.Fatal("convert did not note shelf before failure")
	}
	if w := doReqAuth(t, srv, "GET", "/opds/v2/convert/1/epub/", nil, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous convert code = %d", w.Code)
	}
}
