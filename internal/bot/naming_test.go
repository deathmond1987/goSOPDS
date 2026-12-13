package bot

import (
	"strings"
	"testing"
)

func TestSendPhotoFileNameMatchesContentType(t *testing.T) {
	f := newFakeTelegram(t)
	api := newAPIClient(f.server.URL, "testtoken", "")
	for _, tc := range []struct {
		mime string
		want string
	}{
		{"image/png", "photo:cover.png"},
		{"image/webp", "photo:cover.webp"},
		{"image/gif", "photo:cover.gif"},
		{"image/jpeg", "photo:cover.jpg"},
		{"", "photo:cover.jpg"},
	} {
		if err := api.sendPhoto(100, "обложка", false, tc.mime, []byte("data")); err != nil {
			t.Fatalf("sendPhoto %q: %v", tc.mime, err)
		}
		photos := callsOf(f.snapshot(), "sendPhoto")
		if len(photos) == 0 {
			t.Fatalf("sendPhoto %q was not recorded", tc.mime)
		}
		if got := photos[len(photos)-1].File; got != tc.want {
			t.Fatalf("sendPhoto %q uploaded as %q, want %q", tc.mime, got, tc.want)
		}
	}
}

func TestBotFileNameSanitizesFallback(t *testing.T) {
	if got := botFileName("", "", `../evil\x00/name.fb2`, "fb2"); strings.ContainsAny(got, "/\\\x00") {
		t.Fatalf("fallback name must be sanitized, got %q", got)
	}
	if got := botFileName("", "", "...", "fb2"); got != "book.fb2" {
		t.Fatalf("unusable fallback must fall back to book, got %q", got)
	}
	if got := botFileName("", "", "book.fb2", "fb2"); got != "book.fb2" {
		t.Fatalf("plain fallback must be kept, got %q", got)
	}
}
