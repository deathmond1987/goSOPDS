package bot

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/config"
	"gosopds/internal/covers"
	"gosopds/internal/search"
	"gosopds/internal/store"
)

type apiCall struct {
	Method   string
	Params   map[string]string
	File     string
	FileSize int
}

type fakeTelegram struct {
	mu         sync.Mutex
	calls      []apiCall
	updates    []tgUpdate
	nextID     int
	photoFails int
	server     *httptest.Server
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := strings.TrimPrefix(r.URL.Path, "/bottesttoken/")
		call := apiCall{Method: method, Params: map[string]string{}}
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			_ = r.ParseMultipartForm(1 << 20)
			if r.MultipartForm != nil {
				for k, v := range r.MultipartForm.Value {
					call.Params[k] = v[0]
				}
				for field, hdrs := range r.MultipartForm.File {
					if len(hdrs) > 0 {
						call.File = field + ":" + hdrs[0].Filename
						call.FileSize = int(hdrs[0].Size)
					}
				}
			}
		} else {
			_ = r.ParseForm()
			for k, v := range r.PostForm {
				call.Params[k] = v[0]
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, call)
		updates := f.updates
		f.nextID++
		msgID := f.nextID
		failPhoto := method == "sendPhoto" && f.photoFails > 0
		if failPhoto {
			f.photoFails--
		}
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if failPhoto {
			fmt.Fprint(w, `{"ok":false,"error_code":413,"description":"Request entity too large"}`)
			return
		}
		switch method {
		case "getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":42,"username":"testbot","first_name":"Test"}}`)
		case "getUpdates":
			offset, _ := strconv.Atoi(call.Params["offset"])
			pending := make([]tgUpdate, 0, len(updates))
			for _, u := range updates {
				if u.UpdateID >= offset {
					pending = append(pending, u)
				}
			}
			raw, _ := json.Marshal(pending)
			fmt.Fprintf(w, `{"ok":true,"result":%s}`, raw)
		default:
			chatID, _ := strconv.ParseInt(call.Params["chat_id"], 10, 64)
			text, _ := json.Marshal(call.Params["text"])
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"chat":{"id":%d},"text":%s}}`, msgID, chatID, text)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeTelegram) queue(u ...tgUpdate) {
	f.mu.Lock()
	f.updates = append(f.updates, u...)
	f.mu.Unlock()
}

func (f *fakeTelegram) snapshot() []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apiCall(nil), f.calls...)
}

func msgUpdate(id int, chatID, userID int64, text string) tgUpdate {
	return tgUpdate{UpdateID: id, Message: &tgMessage{MessageID: id, Chat: tgChat{ID: chatID}, From: tgUser{ID: userID, Username: "u"}, Text: text}}
}

func cbUpdate(id int, chatID int64, messageID int, userID int64, data string) tgUpdate {
	return tgUpdate{UpdateID: id, CallbackQuery: &tgCallbackQuery{ID: fmt.Sprintf("cb%d", id), From: tgUser{ID: userID}, Message: tgMessage{MessageID: messageID, Chat: tgChat{ID: chatID}}, Data: data}}
}

func setSetting(t *testing.T, st *store.Store, key, value string) {
	t.Helper()
	err := st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: value, UpdateTime: "2026-01-01T00:00:00Z"})
		return tx.Bucket([]byte("settings")).Put([]byte(key), raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}

type seedBook struct {
	uid        uint64
	title      string
	auth       string
	ext        string
	series     string
	serno      int
	genre      string
	lang       string
	annotation string
}

var genreNames = map[string]string{
	"classic": "Русская классика",
	"fantasy": "Фэнтези",
	"scifi":   "Научная фантастика",
}

var defaultBooks = []seedBook{
	{1, "Мастер и Маргарита", "Булгаков М", "fb2", "", 0, "classic", "ru", ""},
	{2, "Мастер и Маргарита", "Булгаков М", "fb2", "", 0, "classic", "ru", ""},
	{3, "Война и мир", "Толстой Л", "fb2", "", 0, "classic", "ru", ""},
	{4, "Harry Potter", "Rowling J", "epub", "Гарри Поттер", 1, "fantasy", "en", ""},
	{5, "Марс", "Брэдбери Р", "fb2", "", 0, "scifi", "ru", ""},
}

func seedStore(t *testing.T, books []seedBook) (*store.Store, config.Config) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "bot.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	root := filepath.Join(dir, "lib")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DataDir:          dir,
		RootLib:          root,
		TempDir:          filepath.Join(dir, "temp"),
		CoverCacheMB:     8,
		CoverExtractConc: 1,
		TelebotEnable:    true,
	}
	if err := os.MkdirAll(cfg.TempDir, 0o755); err != nil {
		t.Fatal(err)
	}
	err = st.Update(func(tx *bolt.Tx) error {
		for _, sb := range books {
			ann := sb.annotation
			if ann == "" {
				ann = "аннотация " + sb.title
			}
			b := store.Book{
				UID:          sb.uid,
				Filename:     fmt.Sprintf("book%d.%s", sb.uid, sb.ext),
				Path:         "Books",
				Catalog:      "Books",
				Ext:          sb.ext,
				Title:        sb.title,
				Annotation:   ann,
				Docdate:      "2020-01-01",
				Lang:         sb.lang,
				LangCode:     1,
				Filesize:     1024 * int64(sb.uid),
				CatType:      store.CatNormal,
				Avail:        2,
				Registerdate: "2026-01-01T00:00:00Z",
				Authors:      []string{sb.auth},
			}
			if sb.genre != "" {
				b.Genres = []string{sb.genre}
			}
			if sb.series != "" {
				b.Series = []store.SeriesRef{{Ser: sb.series, No: sb.serno}}
			}
			if err := store.PutBook(tx, b); err != nil {
				return err
			}
			if err := search.UpdateBookIndex(tx, b); err != nil {
				return err
			}
			uidKey := string(store.UIDKey(sb.uid))
			for _, a := range b.Authors {
				name := strings.ReplaceAll(a, ",", " ")
				if tx.Bucket([]byte("authors")).Get([]byte(name)) == nil {
					raw, _ := json.Marshal(store.AuthorRec{Name: name, LangCode: 1})
					if err := tx.Bucket([]byte("authors")).Put([]byte(name), raw); err != nil {
						return err
					}
				}
				if err := tx.Bucket([]byte("author_books")).Put([]byte(name+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "A:"+name); err != nil {
					return err
				}
			}
			for _, g := range b.Genres {
				name := genreNames[g]
				if name == "" {
					name = g
				}
				if tx.Bucket([]byte("genres")).Get([]byte(g)) == nil {
					raw, _ := json.Marshal(store.GenreRec{Genre: g, Section: "sections", Subsection: name})
					if err := tx.Bucket([]byte("genres")).Put([]byte(g), raw); err != nil {
						return err
					}
				}
				if err := tx.Bucket([]byte("genre_books")).Put([]byte(g+"\x00"+uidKey), []byte{}); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "G:"+g); err != nil {
					return err
				}
			}
			for _, s := range b.Series {
				if tx.Bucket([]byte("series")).Get([]byte(s.Ser)) == nil {
					raw, _ := json.Marshal(store.SeriesRec{Ser: s.Ser, LangCode: 1})
					if err := tx.Bucket([]byte("series")).Put([]byte(s.Ser), raw); err != nil {
						return err
					}
				}
				if err := tx.Bucket([]byte("series_books")).Put([]byte(s.Ser+"\x00"+uidKey), []byte(strconv.Itoa(s.No))); err != nil {
					return err
				}
				if err := store.IncLookup(tx, "S:"+s.Ser); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, sb := range books {
		p := filepath.Join(root, "Books", fmt.Sprintf("book%d.%s", sb.uid, sb.ext))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(fmt.Sprintf("content-of-%d", sb.uid)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setSetting(t, st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	return st, cfg
}

func seedBotStore(t *testing.T) (*store.Store, config.Config) {
	t.Helper()
	return seedStore(t, defaultBooks)
}

func newTestBot(t *testing.T) (*Bot, *fakeTelegram, config.Config) {
	t.Helper()
	st, cfg := seedBotStore(t)
	cv := covers.NewCache(st, cfg)
	f := newFakeTelegram(t)
	b := New(st, cv, cfg)
	return b, f, cfg
}

func callsOf(calls []apiCall, method string) []apiCall {
	var out []apiCall
	for _, c := range calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func texts(calls []apiCall, method string) []string {
	var out []string
	for _, c := range calls {
		if c.Method == method {
			out = append(out, c.Params["text"])
		}
	}
	return out
}

func containsAny(calls []apiCall, sub string) bool {
	for _, c := range calls {
		if strings.Contains(c.Params["text"], sub) {
			return true
		}
	}
	return false
}

func contains(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func keyboardRows(t *testing.T, c apiCall) [][]inlineButton {
	t.Helper()
	raw := c.Params["reply_markup"]
	if raw == "" {
		return nil
	}
	var kb struct {
		InlineKeyboard [][]inlineButton `json:"inline_keyboard"`
	}
	if err := json.Unmarshal([]byte(raw), &kb); err != nil {
		t.Fatalf("bad reply_markup: %v (%s)", err, raw)
	}
	return kb.InlineKeyboard
}

func callbackWithData(rows [][]inlineButton, prefix string) string {
	for _, row := range rows {
		for _, btn := range row {
			if strings.HasPrefix(btn.CallbackData, prefix) {
				return btn.CallbackData
			}
		}
	}
	return ""
}

func TestBotAllowedUsers(t *testing.T) {
	st, _ := seedBotStore(t)
	if bs := loadBotSettings(st, config.Config{}).clampDefaults(); !bs.allowed(1) || !bs.allowed(999) {
		t.Fatal("empty allow list must permit everyone")
	}
	setSetting(t, st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "100, 200")
	bs := loadBotSettings(st, config.Config{}).clampDefaults()
	if !bs.allowed(100) || !bs.allowed(200) {
		t.Fatal("listed users must be allowed")
	}
	if bs.allowed(300) {
		t.Fatal("unlisted user must be denied")
	}
	if bs.token != "testtoken" {
		t.Fatalf("token from settings wrong: %q", bs.token)
	}
}

func TestBotSettingsDefaults(t *testing.T) {
	st, _ := seedBotStore(t)
	bs := loadBotSettings(st, config.Config{
		TelebotMaxSearchResults:   25,
		TelebotBooksPerPage:       7,
		TelebotMaxFileSize:        1024,
		TelebotMaxAnnotationChars: 50,
	}).clampDefaults()
	if bs.maxSearchResults != 25 || bs.booksPerPage != 7 || bs.maxFileSize != 1024 || bs.maxAnnotation != 50 {
		t.Fatalf("config values ignored: %+v", bs)
	}
	empty := loadBotSettings(st, config.Config{}).clampDefaults()
	if empty.maxSearchResults != defaultMaxSearchResults || empty.booksPerPage != defaultBooksPerPage {
		t.Fatalf("defaults wrong: %+v", empty)
	}
	if empty.maxFileSize != defaultMaxFileSize || empty.maxAnnotation != defaultMaxAnnotation {
		t.Fatalf("defaults wrong: %+v", empty)
	}
}

func TestGenerateSearchVariants(t *testing.T) {
	variants := generateSearchVariants("Ник Перумов")
	if len(variants) != 2 || variants[0] != "Ник Перумов" || variants[1] != "Перумов Ник" {
		t.Fatalf("variants wrong: %q", variants)
	}
	one := generateSearchVariants("война")
	if len(one) != 1 || one[0] != "война" {
		t.Fatalf("single word variants wrong: %q", one)
	}
	three := generateSearchVariants("а б в г")
	if len(three) != 14 {
		t.Fatalf("combinations count wrong: %q", three)
	}
	for i := 1; i < len(three); i++ {
		if len(three[i-1]) < len(three[i]) {
			t.Fatalf("variants must be sorted by length desc: %q", three)
		}
	}
}

func TestFormatBookLine(t *testing.T) {
	f := newFormatter(10, 300, nil)
	info := bookInfo{
		UID:             string(store.UIDKey(1)),
		Title:           "Мастер и Маргарита",
		Author:          "Булгаков М",
		Genre:           "classic",
		PublicationDate: "2020-01-01",
		Size:            2048,
		Ext:             "fb2",
		Language:        "ru",
		Annotation:      "<p>аннотация</p>",
	}
	line := f.formatBookLine(info, 3, "title", "мастер", map[string]string{"classic": "Русская классика"}, 200)
	for _, want := range []string{
		"3. 📖 <b>Мастер и Маргарита</b>",
		"\n👤 <b>Автор:</b> Булгаков М",
		"\n📋 2KB, FB2 | 📅 2020-01-01 | 📂 Русская классика",
		"\n📝 <i>аннотация</i>",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("book line missing %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "🌐") {
		t.Fatalf("language must be hidden for title search:\n%s", line)
	}
	authorLine := f.formatBookLine(info, 1, "author", "булгаков", nil, 200)
	if strings.Contains(authorLine, "👤") || strings.Contains(authorLine, "2KB") {
		t.Fatalf("author search must hide author and size:\n%s", authorLine)
	}
	if !strings.Contains(authorLine, "🌐 Русский") {
		t.Fatalf("author search must show language:\n%s", authorLine)
	}
	long := bookInfo{Title: "X", Annotation: strings.Repeat("я", 500)}
	got := f.formatBookLine(long, 1, "title", "", nil, 200)
	if !strings.Contains(got, strings.Repeat("я", 200)+"...") {
		t.Fatal("annotation must be truncated to the given limit")
	}
	// Лимит 0 — аннотация полностью опускается (используется для замера базы).
	noAnn := f.formatBookLine(long, 1, "title", "", nil, 0)
	if strings.Contains(noAnn, "📝") {
		t.Fatalf("annotation limit 0 must omit the annotation:\n%s", noAnn)
	}
	// Динамический лимит: аннотация режется до заданной длины, а не до 200.
	dyn := f.formatBookLine(long, 1, "title", "", nil, 50)
	if !strings.Contains(dyn, strings.Repeat("я", 50)+"...") || strings.Contains(dyn, strings.Repeat("я", 51)) {
		t.Fatal("annotation must be truncated to the dynamic limit")
	}
}

func TestFormatSearchResultsPagination(t *testing.T) {
	f := newFormatter(4, 300, nil)
	var results []searchResultItem
	var data []bookInfo
	for i := 1; i <= 6; i++ {
		data = append(data, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %02d", i)})
	}
	results = append(results, searchResultItem{Type: "title", Name: "Книга 01", Data: data})
	res := f.formatSearchResults(results, "title", "книга", 0, nil)
	if !strings.Contains(res.Text, "📚 <b>Найденные книги (1-4 из 6):</b>") {
		t.Fatalf("page header wrong:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "📄 <b>Страница 1 из 2</b>") {
		t.Fatalf("page footer missing:\n%s", res.Text)
	}
	if !res.HasMorePages || res.TotalBooks != 6 {
		t.Fatalf("pagination flags wrong: %+v", res)
	}
	last := f.formatSearchResults(results, "title", "книга", 1, nil)
	if !strings.Contains(last.Text, "(5-6 из 6)") {
		t.Fatalf("last page wrong:\n%s", last.Text)
	}
	if !strings.Contains(last.Text, "Страница 2 из 2") {
		t.Fatalf("footer must be repeated on last page too: %s", last.Text)
	}
	empty := f.formatSearchResults(nil, "mixed", "zzz", 0, nil)
	if !strings.Contains(empty.Text, "❌ <b>По запросу ничего не найдено</b>") {
		t.Fatalf("empty result text wrong: %s", empty.Text)
	}
}

func TestFormatSeriesBooksUsesConfiguredPageSize(t *testing.T) {
	f := newFormatter(4, 300, nil)
	var books []bookInfo
	for i := 1; i <= 12; i++ {
		books = append(books, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %02d", i), Serno: i})
	}
	res := f.formatSeriesBooks(books, "Творения", 0, nil)
	if !strings.Contains(res.Text, "📚 <b>Серия: Творения</b>") || !strings.Contains(res.Text, "📖 Книги серии (всего 12):") {
		t.Fatalf("series header wrong:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, "Страница 1 из 3") {
		t.Fatalf("series footer must follow booksPerPage:\n%s", res.Text)
	}
	if strings.Count(res.Text, "📖 <b>") != 4 {
		t.Fatalf("series page must hold booksPerPage=4 books:\n%s", res.Text)
	}
	if !res.HasMorePages {
		t.Fatalf("HasMorePages must be true on the first page: %+v", res)
	}
	last := f.formatSeriesBooks(books, "Творения", 2, nil)
	if strings.Count(last.Text, "📖 <b>") != 4 || last.HasMorePages {
		t.Fatalf("last series page wrong:\n%s", last.Text)
	}
	if fallback := newFormatter(0, 300, nil); fallback.booksPerPage != defaultSeriesPage {
		t.Fatalf("newFormatter fallback = %d, want %d", fallback.booksPerPage, defaultSeriesPage)
	}
}

func TestFileNames(t *testing.T) {
	if got := botFileName("Булгаков М", "Мастер и Маргарита", "book1.fb2", "fb2"); got != "Булгаков М._Мастер и Маргарита.fb2" {
		t.Fatalf("file name wrong: %q", got)
	}
	if got := botFileName("Лев Толстой, Александр Блок", "X", "", "fb2"); got != "Лев Т. и др._X.fb2" {
		t.Fatalf("multi author name wrong: %q", got)
	}
	if got := botFileName("", "", "book.fb2", "fb2"); got != "book.fb2" {
		t.Fatalf("fallback name wrong: %q", got)
	}
	long := botFileName("ОченьДлинныйФамилияИмя", strings.Repeat("Т", 80), "", "fb2")
	if r := []rune(long); len(r) != 55 || !strings.HasSuffix(long, ".fb2") {
		t.Fatalf("long name must be 50 runes + _ + ext: %q (%d)", long, len(r))
	}
	if _, err := makeValidFileName("..."); err == nil {
		t.Fatal("dots only name must be invalid")
	}
	if got := makeValidFileNameOrEmpty(`a/b:c*d?"<>|e`); got != "a_b_c_d?____e" {
		t.Fatalf("invalid chars replacement wrong: %q", got)
	}
}

func TestGunzipIfPacked(t *testing.T) {
	raw := []byte("payload")
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	zw.Close()
	if got := gunzipIfPacked(buf.Bytes()); !bytes.Equal(got, raw) {
		t.Fatalf("gunzip failed: %q", got)
	}
	if got := gunzipIfPacked(raw); !bytes.Equal(got, raw) {
		t.Fatalf("plain bytes must pass through: %q", got)
	}
	if got := gunzipIfPacked([]byte{0x1f, 0x8b, 0x01}); !bytes.Equal(got, []byte{0x1f, 0x8b, 0x01}) {
		t.Fatal("broken gzip must pass through")
	}
}

func TestBookFile(t *testing.T) {
	b, _, _ := newTestBot(t)
	data, name, mime, err := b.bookFile("1")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "content-of-1" {
		t.Fatalf("bytes wrong: %q", data)
	}
	if name != "Булгаков М._Мастер и Маргарита.fb2" || mime != "application/x-fictionbook+xml" {
		t.Fatalf("name/mime wrong: %s %s", name, mime)
	}
	_, _, mime, err = b.bookFile("4")
	if err != nil || mime != "application/epub+zip" {
		t.Fatalf("epub mime wrong: %s %v", mime, err)
	}
	if _, _, _, err := b.bookFile("999"); err != errFileNotFound {
		t.Fatalf("missing book must fail with errFileNotFound, got %v", err)
	}
	if _, _, _, err := b.bookFile("abc"); err != errFileNotFound {
		t.Fatalf("bad uid must fail with errFileNotFound, got %v", err)
	}
}

func TestCommands(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "/start"))
	if !contains(texts(f.snapshot(), "sendMessage"), "📚 Добро пожаловать в бот поиска книг!") {
		t.Fatal("welcome message missing")
	}
	b.handleUpdate(ctx, api, bs, msgUpdate(2, 100, 100, "/help"))
	if !contains(texts(f.snapshot(), "sendMessage"), "Результаты ограничены 10 книгами") {
		t.Fatal("help message missing")
	}
	b.handleUpdate(ctx, api, bs, msgUpdate(3, 100, 100, "/foobar"))
	if !contains(texts(f.snapshot(), "sendMessage"), "❌ Неизвестная команда") {
		t.Fatal("unknown command must be answered")
	}
	b.handleUpdate(ctx, api, bs, msgUpdate(4, 100, 100, "/helpme"))
	sent := texts(f.snapshot(), "sendMessage")
	if last := sent[len(sent)-1]; last != "❌ Неизвестная команда. Доступны /start и /help." {
		t.Fatalf("command must match exactly, got %q", last)
	}
	b.handleUpdate(ctx, api, bs, msgUpdate(5, 100, 100, "/start@gosopds_bot аргумент"))
	if !contains(texts(f.snapshot(), "sendMessage"), "📚 Добро пожаловать в бот поиска книг!") {
		t.Fatal("command with mention and args must still work")
	}
}

func TestAccessDenied(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_ALLOWED_USERS", "100")
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	ctx := context.Background()

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 555, "Война"))
	if !contains(texts(f.snapshot(), "sendMessage"), accessDeniedText) {
		t.Fatal("message denial missing")
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 10, 555, "book_"+string(store.UIDKey(1))))
	ans := texts(f.snapshot(), "answerCallbackQuery")
	if len(ans) == 0 || ans[0] != accessDeniedText {
		t.Fatalf("callback denial wrong: %q", ans)
	}
	if len(callsOf(f.snapshot(), "sendDocument")) != 0 {
		t.Fatal("denied user must not receive files")
	}
}

func TestSearchNoResults(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "zzzzz"))
	calls := f.snapshot()
	if !contains(texts(calls, "sendMessage"), "🔍 Выполняем поиск...") {
		t.Fatal("loading message missing")
	}
	edits := texts(calls, "editMessageText")
	want := "❌ По запросу \"zzzzz\" ничего не найдено.\n\nПопробуйте:\n• Изменить запрос\n• Проверить правописание\n• Использовать более общие слова"
	if !contains(edits, want) {
		t.Fatalf("no-results message wrong: %q", edits)
	}
}

func TestSearchSingleTitleDownloads(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "Война"))
	calls := f.snapshot()
	if !contains(texts(calls, "sendMessage"), "📥 Подготавливаем файл для отправки...") {
		t.Fatal("download loading message missing")
	}
	if n := len(callsOf(calls, "deleteMessage")); n != 2 {
		t.Fatalf("search and download loading messages must both be deleted, got %d", n)
	}
	docs := callsOf(calls, "sendDocument")
	if len(docs) != 1 || docs[0].FileSize != len("content-of-3") {
		t.Fatalf("document wrong: %+v", docs)
	}
	if !strings.Contains(docs[0].File, ".fb2") {
		t.Fatalf("document file name wrong: %s", docs[0].File)
	}
	if !contains(texts(calls, "sendMessage"), "🖼️ Обложка не найдена\n\n📚 <b>Информация о книге:</b>") {
		t.Fatal("cover fallback message missing")
	}
	for _, want := range []string{
		"📖 <b>Название:</b> Война и мир",
		"✍️ <b>Автор:</b> Толстой Л",
		"🌐 <b>Язык:</b> Русский",
		"📅 <b>Дата публикации:</b> 2020-01-01",
		"📂 <b>Жанр:</b> Русская классика",
		"📝 <b>Описание:</b>\n<i>аннотация Война и мир</i>",
	} {
		if !contains(texts(calls, "sendMessage"), want) {
			t.Fatalf("book card missing %q", want)
		}
	}
}

func TestSearchAuthorList(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "булгаков"))
	edits := texts(f.snapshot(), "editMessageText")
	if !contains(edits, "📚 <b>Найденные книги (1-2 из 2):</b>") {
		t.Fatalf("author list wrong: %q", edits)
	}
	if contains(edits, "👤 <b>Автор:</b>") {
		t.Fatal("author line must be hidden for author search")
	}
}

var priorityBooks = []seedBook{
	{1, "Война и мир", "Толстой Л", "fb2", "Война", 1, "classic", "ru", ""},
	{2, "Война и мир. Том 2", "Толстой Л", "fb2", "Война", 2, "classic", "ru", ""},
	{3, "Анна Каренина", "Толстой Л", "fb2", "", 0, "classic", "ru", ""},
}

func TestSearchAllSeriesPriority(t *testing.T) {
	st, cfg := seedStore(t, priorityBooks)
	b := New(st, covers.NewCache(st, cfg), cfg)
	bs := loadBotSettings(st, cfg).clampDefaults()

	results, searchType := b.searchAll("война", bs)
	if searchType != "series" {
		t.Fatalf("search type wrong: %q", searchType)
	}
	if len(results) != 1 || results[0].Type != "series" || results[0].Name != "Война" {
		t.Fatalf("series results wrong: %+v", results)
	}
	if len(results[0].Data) != 2 {
		t.Fatalf("series books wrong: %d", len(results[0].Data))
	}
}

func TestSearchAllSeriesPriorityMessage(t *testing.T) {
	st, cfg := seedStore(t, priorityBooks)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "война"))
	edits := texts(f.snapshot(), "editMessageText")
	if !contains(edits, "📚 <b>Серия: Война</b>") || !contains(edits, "📖 Книги серии (всего 2):") {
		t.Fatalf("series message wrong: %q", edits)
	}
	if contains(edits, "Найденные книги (") {
		t.Fatal("title results must not leak into a series-priority answer")
	}
}

func TestSearchAllFallsBackToTitleThenAuthor(t *testing.T) {
	st, cfg := seedStore(t, priorityBooks)
	b := New(st, covers.NewCache(st, cfg), cfg)
	bs := loadBotSettings(st, cfg).clampDefaults()

	results, searchType := b.searchAll("анна", bs)
	if searchType != "title" || len(results) != 1 || results[0].Name != "Анна Каренина" {
		t.Fatalf("title fallback wrong: %q %+v", searchType, results)
	}

	results, searchType = b.searchAll("толстой", bs)
	if searchType != "author" || len(results) != 1 || results[0].Name != "Толстой Л" {
		t.Fatalf("author fallback wrong: %q %+v", searchType, results)
	}

	results, searchType = b.searchAll("zzzzz", bs)
	if searchType != "mixed" || len(results) != 0 {
		t.Fatalf("empty search wrong: %q %+v", searchType, results)
	}
}

func TestSearchPaginationAndCallback(t *testing.T) {
	var books []seedBook
	for i := 1; i <= 6; i++ {
		books = append(books, seedBook{uid: uint64(i), title: fmt.Sprintf("Книга %02d", i), auth: "Автор А", ext: "fb2", genre: "classic", lang: "ru"})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "4")
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "книга"))
	calls := f.snapshot()
	last := callsOf(calls, "editMessageText")[0]
	if !strings.Contains(last.Params["text"], "Найденные книги (1-4 из 6)") {
		t.Fatalf("first page wrong: %s", last.Params["text"])
	}
	rows := keyboardRows(t, last)
	next := callbackWithData(rows, "search_page_1_")
	if next == "" {
		t.Fatalf("forward button missing: %+v", rows)
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 77, 100, next))
	edits := texts(f.snapshot(), "editMessageText")
	if !contains(edits, "Найденные книги (5-6 из 6)") {
		t.Fatalf("second page wrong: %q", edits)
	}
	back := callbackWithData(keyboardRows(t, callsOf(f.snapshot(), "editMessageText")[1]), "search_page_0_")
	if back == "" {
		t.Fatal("back button missing")
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(3, 100, 77, 100, back))
	if !contains(texts(f.snapshot(), "editMessageText"), "Найденные книги (1-4 из 6)") {
		t.Fatal("back navigation failed")
	}
}

func TestSeriesCallback(t *testing.T) {
	var books []seedBook
	for i := 1; i <= 12; i++ {
		books = append(books, seedBook{uid: uint64(i), title: fmt.Sprintf("Творение %02d", i), auth: "Творцов А", ext: "fb2", series: "Творения", serno: i, lang: "ru"})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.fm.seriesHash("Творения")
	b.handleUpdate(ctx, api, bs, cbUpdate(1, 100, 50, 100, "show_series_"+shortHash("Творения")))
	calls := f.snapshot()
	if !contains(texts(calls, "sendMessage"), "📚 Загружаем книги серии...") {
		t.Fatal("series loading message missing")
	}
	edits := callsOf(calls, "editMessageText")
	if len(edits) != 1 {
		t.Fatalf("expected single edit, got %d", len(edits))
	}
	if !strings.Contains(edits[0].Params["text"], "📚 <b>Серия: Творения</b>") || !strings.Contains(edits[0].Params["text"], "📖 Книги серии (всего 12):") {
		t.Fatalf("series message wrong:\n%s", edits[0].Params["text"])
	}
	rows := keyboardRows(t, edits[0])
	if len(rows) != 11 {
		t.Fatalf("expected 10 book buttons + nav row, got %d", len(rows))
	}
	next := callbackWithData(rows, "series_page_1_")
	if next == "" {
		t.Fatal("series forward button missing")
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 50, 100, next))
	pageTexts := texts(f.snapshot(), "editMessageText")
	if !contains(pageTexts, "Страница 2 из 2") {
		t.Fatalf("series page 2 wrong: %q", pageTexts)
	}

	b.fm.seriesHash("Ничего")
	b.handleUpdate(ctx, api, bs, cbUpdate(3, 100, 60, 100, "show_series_"+shortHash("Ничего")))
	if !contains(texts(f.snapshot(), "editMessageText"), "❌ Серия \"Ничего\" не найдена.") {
		t.Fatal("missing series message wrong")
	}
}

func TestSeriesButtonCallbackDataFitsTelegramLimit(t *testing.T) {
	longName := "Собранние сочинений в одном томе и очень длинное название серии"
	var books []seedBook
	for i := 1; i <= 3; i++ {
		books = append(books, seedBook{
			uid: uint64(i), title: fmt.Sprintf("Том %d", i), auth: "Творцов А",
			ext: "fb2", series: longName, serno: i, lang: "ru",
		})
	}
	st, cfg := seedStore(t, books)
	f := newFakeTelegram(t)
	b := New(st, covers.NewCache(st, cfg), cfg)
	ctx := context.Background()
	bs := loadBotSettings(st, cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.showAuthorSeries(ctx, api, bs, 100, "Творцов А")
	edits := callsOf(f.snapshot(), "editMessageText")
	if len(edits) == 0 {
		t.Fatal("author series message missing")
	}
	rows := keyboardRows(t, edits[len(edits)-1])
	data := callbackWithData(rows, "show_series_")
	if data == "" {
		t.Fatal("series button missing")
	}
	if len(data) > 64 {
		t.Fatalf("callback data %q is %d bytes, telegram limit is 64", data, len(data))
	}

	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 50, 100, data))
	seriesEdits := texts(f.snapshot(), "editMessageText")
	if !contains(seriesEdits, "📚 <b>Серия: "+longName+"</b>") {
		t.Fatalf("long series did not resolve from the button: %q", seriesEdits)
	}
}

func TestSeriesPaginationTextMatchesKeyboard(t *testing.T) {
	var books []bookInfo
	for i := 1; i <= 12; i++ {
		books = append(books, bookInfo{UID: fmt.Sprintf("%020d", i), Title: fmt.Sprintf("Книга %02d", i), Serno: i})
	}
	st, cfg := seedStore(t, defaultBooks)
	setSetting(t, st, "GOSOPDS_TELEBOT_BOOKSPERPAGE", "4")
	bs := loadBotSettings(st, cfg).clampDefaults()
	fm := newFormatter(bs.booksPerPage, bs.maxAnnotation, nil)

	for page := 0; page < 3; page++ {
		res := fm.formatSeriesBooks(books, "S", page, nil)
		rows := fm.createSeriesBooksKeyboard(books, "S", page)
		var uids []string
		for _, row := range rows {
			if len(row) > 0 && strings.HasPrefix(row[0].CallbackData, "book_") {
				uids = append(uids, strings.TrimPrefix(row[0].CallbackData, "book_"))
			}
		}
		want := books[page*4 : page*4+4]
		if len(uids) != len(want) {
			t.Fatalf("page %d: keyboard has %d book buttons, text holds %d",
				page, len(uids), strings.Count(res.Text, "📖 <b>"))
		}
		for i, book := range want {
			if uids[i] != book.UID {
				t.Fatalf("page %d: button %d is %s, want %s", page, i, uids[i], book.UID)
			}
		}
		for i, book := range books {
			onPage := i >= page*4 && i < page*4+4
			if strings.Contains(res.Text, book.Title) != onPage {
				t.Fatalf("page %d: text presence of %s wrong", page, book.Title)
			}
		}
	}
}

func TestUnknownCallback(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, cbUpdate(1, 100, 50, 100, "weird_data"))
	ans := texts(f.snapshot(), "answerCallbackQuery")
	if len(ans) != 2 || ans[0] != "⏳ Обрабатываем запрос..." || ans[1] != "❌ Неизвестный тип запроса." {
		t.Fatalf("callback answers wrong: %q", ans)
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 50, 100, "search_page_1_deadbeef"))
	ans = texts(f.snapshot(), "answerCallbackQuery")
	if ans[len(ans)-1] != "❌ Запрос не найден." {
		t.Fatalf("missing hash answer wrong: %q", ans)
	}
	b.handleUpdate(ctx, api, bs, cbUpdate(3, 100, 50, 100, "series_page_1_deadbeef"))
	ans = texts(f.snapshot(), "answerCallbackQuery")
	if ans[len(ans)-1] != "❌ Серия не найдена." {
		t.Fatalf("missing series answer wrong: %q", ans)
	}
}

func TestDownloadBookErrors(t *testing.T) {
	b, f, _ := newTestBot(t)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")

	b.handleUpdate(ctx, api, bs, cbUpdate(1, 100, 50, 100, "book_00000000000000000999"))
	edits := texts(f.snapshot(), "editMessageText")
	if !contains(edits, "❌ Ошибка при получении информации о книге: 404 Файл не найден") {
		t.Fatalf("404 message wrong: %q", edits)
	}

	b.st.Update(func(tx *bolt.Tx) error {
		raw, _ := json.Marshal(store.Setting{Value: "8"})
		return tx.Bucket([]byte("settings")).Put([]byte("GOSOPDS_TELEBOT_MAXFILESIZE"), raw)
	})
	bs = loadBotSettings(b.st, b.cfg).clampDefaults()
	b.handleUpdate(ctx, api, bs, cbUpdate(2, 100, 50, 100, "book_"+string(store.UIDKey(1))))
	edits = texts(f.snapshot(), "editMessageText")
	if !contains(edits, "❌ Файл слишком большой") || contains(edits, "Ошибка при отправке файла") {
		t.Fatalf("oversize message wrong: %q", edits)
	}
	if n := len(callsOf(f.snapshot(), "sendDocument")); n != 0 {
		t.Fatalf("oversized file must not be uploaded, got %d sendDocument calls", n)
	}
}

func TestPollNoTokenIdles(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_TOKEN", "")
	f.queue(msgUpdate(21, 100, 100, "/start"))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := b.Poll(ctx); err != nil {
		t.Fatalf("poll without token must idle, got %v", err)
	}
	for _, c := range f.snapshot() {
		t.Fatalf("bot without token must not call API: %s", c.Method)
	}
}

func TestPollDisabledIdles(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_ENABLE", "false")
	f.queue(msgUpdate(22, 100, 100, "/start"))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := b.Poll(ctx); err != nil {
		t.Fatalf("disabled poll must idle, got %v", err)
	}
	for _, c := range f.snapshot() {
		t.Fatalf("disabled bot must not call API: %s", c.Method)
	}
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestPollPicksUpTokenLater(t *testing.T) {
	old := botIdleInterval
	botIdleInterval = 50 * time.Millisecond
	defer func() { botIdleInterval = old }()
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_TOKEN", "")
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)

	// BUG-86(д): вместо фиксированного time.Sleep ждём, пока Poll действительно
	// войдёт в idle без токена — иначе на медленном CI тест молча проверял бы
	// старт с токеном вместо подхвата токена, добавленного в рантайме.
	var logs syncLogBuffer
	b.log = slog.New(slog.NewTextHandler(&logs, nil))

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Poll(ctx) }()
	idleDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(idleDeadline) && !strings.Contains(logs.String(), "idle") {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "idle") || !strings.Contains(logs.String(), "no token") {
		t.Fatal("poll did not enter no-token idle")
	}
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_TOKEN", "testtoken")
	f.queue(msgUpdate(23, 100, 100, "/start"))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range f.snapshot() {
			if c.Method == "sendMessage" && strings.Contains(c.Params["text"], "Добро пожаловать") {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("poll error: %v", err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("poll did not stop after cancel")
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("bot did not pick up token added at runtime")
}

func TestPollProcessesUpdates(t *testing.T) {
	b, f, _ := newTestBot(t)
	setSetting(t, b.st, "GOSOPDS_TELEBOT_API_BASE", f.server.URL)
	f.queue(msgUpdate(11, 100, 100, "/start"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Poll(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range f.snapshot() {
			if c.Method == "sendMessage" && strings.Contains(c.Params["text"], "Добро пожаловать") {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Fatalf("poll error: %v", err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("poll did not stop after cancel")
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("poll did not process queued update")
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 30), G: uint8(y * 30), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fb2WithCover(t *testing.T) []byte {
	t.Helper()
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	sb.WriteString(`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.1" xmlns:xlink="http://www.w3.org/1999/xlink">`)
	sb.WriteString(`<description><title-info><book-title>Test</book-title><coverpage><image xlink:href="#cover"/></coverpage></title-info></description><body><section><p>Hello</p></section></body><binaries>`)
	sb.WriteString(`<binary id="cover" content-type="image/jpeg">`)
	sb.WriteString(base64.StdEncoding.EncodeToString(testJPEG(t)))
	sb.WriteString(`</binary></binaries></FictionBook>`)
	return []byte(sb.String())
}

func seedCoverBook(t *testing.T, uid uint64, title string) (*Bot, *fakeTelegram, config.Config) {
	t.Helper()
	st, cfg := seedStore(t, []seedBook{{uid: uid, title: title, auth: "Автор А", ext: "fb2", lang: "ru"}})
	p := filepath.Join(cfg.RootLib, "Books", fmt.Sprintf("book%d.fb2", uid))
	if err := os.WriteFile(p, fb2WithCover(t), 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFakeTelegram(t)
	return New(st, covers.NewCache(st, cfg), cfg), f, cfg
}

func TestDownloadSendsCover(t *testing.T) {
	b, f, _ := seedCoverBook(t, 7, "Тестовая книга")
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "Тестовая"))
	calls := f.snapshot()
	photos := callsOf(calls, "sendPhoto")
	if len(photos) != 1 {
		t.Fatalf("expected 1 sendPhoto, got %d: %+v", len(photos), calls)
	}
	if photos[0].FileSize == 0 {
		t.Fatal("cover payload empty")
	}
	if !strings.HasPrefix(photos[0].File, "photo:") {
		t.Fatalf("sendPhoto file field wrong: %s", photos[0].File)
	}
	if contains(texts(calls, "sendMessage"), "🖼️ Обложка не найдена") {
		t.Fatal("cover fallback message despite available cover")
	}
	if len(callsOf(calls, "sendDocument")) != 1 {
		t.Fatal("book document must still be sent")
	}
}

func TestDownloadCoverRetriesThumb(t *testing.T) {
	b, f, _ := seedCoverBook(t, 8, "Тестовая книга")
	f.photoFails = 1
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "Тестовая"))
	calls := f.snapshot()
	photos := callsOf(calls, "sendPhoto")
	if len(photos) != 2 {
		t.Fatalf("expected orig+thumb retry, got %d sendPhoto", len(photos))
	}
	if contains(texts(calls, "sendMessage"), "🖼️ Обложка не найдена") {
		t.Fatal("cover fallback message despite thumb retry")
	}
}

func TestDownloadCoverLongCaptionTruncated(t *testing.T) {
	title := strings.Repeat("д", 1500)
	b, f, _ := seedCoverBook(t, 9, title)
	ctx := context.Background()
	bs := loadBotSettings(b.st, b.cfg).clampDefaults()
	api := newAPIClient(f.server.URL, bs.token, "")
	b.handleUpdate(ctx, api, bs, msgUpdate(1, 100, 100, "д"))
	calls := f.snapshot()
	photos := callsOf(calls, "sendPhoto")
	if len(photos) != 1 {
		t.Fatalf("expected 1 sendPhoto, got %d", len(photos))
	}
	caption := photos[0].Params["caption"]
	if n := len([]rune(caption)); n > 1024 {
		t.Fatalf("caption too long: %d runes", n)
	}
	if !strings.HasSuffix(caption, "…") {
		t.Fatal("truncated caption must end with ellipsis")
	}
	if contains(texts(calls, "sendMessage"), "🖼️ Обложка не найдена") {
		t.Fatal("cover fallback message despite available cover")
	}
}

func TestTruncateCaption(t *testing.T) {
	short := "📚 <b>Название:</b> короткая книга"
	if got := truncateCaption(short); got != short {
		t.Fatalf("short caption changed: %q", got)
	}
	for _, in := range []string{
		"<b>" + strings.Repeat("x", 2000),
		strings.Repeat("a", 1015) + "<bbbb>" + strings.Repeat("c", 300),
		strings.Repeat("<b>section</b>", 400) + strings.Repeat("y", 500),
	} {
		got := truncateCaption(in)
		if n := len([]rune(got)); n > 1024 {
			t.Fatalf("too long after truncate: %d runes", n)
		}
		if !strings.HasSuffix(got, "…") {
			t.Fatal("ellipsis missing")
		}
		if strings.Count(got, "<b>") != strings.Count(got, "</b>") {
			t.Fatalf("unbalanced <b> after truncate: %q", got[len(got)-40:])
		}
		if strings.Count(got, "<i>") != strings.Count(got, "</i>") {
			t.Fatalf("unbalanced <i> after truncate")
		}
		if idx := strings.LastIndex(got[:len(got)-1], "<"); idx >= 0 && !strings.Contains(got[idx:], ">") {
			t.Fatalf("dangling tag open after truncate: %q", got[len(got)-40:])
		}
	}
}

func TestParseProxyURL(t *testing.T) {
	if u, err := parseProxyURL(""); err != nil || u != nil {
		t.Fatalf("empty proxy: %v %v", u, err)
	}
	cases := []struct {
		in   string
		sch  string
		host string
		port string
		user string
	}{
		{"http://proxy:3128", "http", "proxy", "3128", ""},
		{"http://proxy", "http", "proxy", "80", ""},
		{"https://proxy", "https", "proxy", "443", ""},
		{"socks5://127.0.0.1:1080", "socks5", "127.0.0.1", "1080", ""},
		{"socks5://proxy", "socks5", "proxy", "1080", ""},
		{"socks5h://user:pass@proxy:1080", "socks5h", "proxy", "1080", "user"},
	}
	for _, c := range cases {
		u, err := parseProxyURL(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if u.Scheme != c.sch || u.Hostname() != c.host || u.Port() != c.port {
			t.Fatalf("%s: got %s://%s:%s", c.in, u.Scheme, u.Hostname(), u.Port())
		}
		if c.user != "" && u.User.Username() != c.user {
			t.Fatalf("%s: user missing", c.in)
		}
	}
	for _, bad := range []string{"ftp://proxy", "http://", "http://[::1"} {
		if _, err := parseProxyURL(bad); err == nil {
			t.Fatalf("%s: expected error", bad)
		}
	}
}

func TestAPIClientHTTPProxy(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("direct request must not reach target when proxy is set")
	}))
	t.Cleanup(target.Close)
	var seen string
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.String()
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"username":"via","first_name":"Via"}}`)
	}))
	t.Cleanup(proxySrv.Close)
	c := newAPIClient(target.URL, "testtoken", proxySrv.URL)
	me, err := c.getMe()
	if err != nil {
		t.Fatal(err)
	}
	if me.Username != "via" {
		t.Fatalf("username = %s", me.Username)
	}
	if !strings.HasPrefix(seen, "http://"+strings.TrimPrefix(target.URL, "http://")+"/bottesttoken/getMe") {
		t.Fatalf("proxy did not receive absolute URI: %s", seen)
	}
}

func socks5TestServer(t *testing.T, target string, atyp *byte, host *string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				head := make([]byte, 2)
				if _, err := io.ReadFull(c, head); err != nil {
					return
				}
				methods := make([]byte, head[1])
				io.ReadFull(c, methods)
				if _, err := c.Write([]byte{5, 0}); err != nil {
					return
				}
				hdr := make([]byte, 4)
				if _, err := io.ReadFull(c, hdr); err != nil {
					return
				}
				var h string
				switch hdr[3] {
				case 1:
					b := make([]byte, 4)
					io.ReadFull(c, b)
					h = net.IP(b).String()
				case 3:
					lb := make([]byte, 1)
					io.ReadFull(c, lb)
					b := make([]byte, lb[0])
					io.ReadFull(c, b)
					h = string(b)
				case 4:
					b := make([]byte, 16)
					io.ReadFull(c, b)
					h = net.IP(b).String()
				default:
					return
				}
				pb := make([]byte, 2)
				io.ReadFull(c, pb)
				*atyp = hdr[3]
				*host = h
				if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				up, err := net.Dial("tcp", target)
				if err != nil {
					return
				}
				go func() {
					io.Copy(up, c)
					if tc, ok := up.(*net.TCPConn); ok {
						tc.CloseWrite()
					}
				}()
				io.Copy(c, up)
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestAPIClientSocks5Variants(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"username":"socks","first_name":"Socks"}}`)
	}))
	t.Cleanup(target.Close)
	targetAddr := strings.TrimPrefix(target.URL, "http://")
	domainTarget := "http://localhost:" + targetAddr[strings.LastIndex(targetAddr, ":")+1:]
	for _, tc := range []struct {
		scheme string
		domain bool
	}{
		{"socks5", false},
		{"socks5h", true},
	} {
		var atyp byte
		var host string
		addr := socks5TestServer(t, targetAddr, &atyp, &host)
		c := newAPIClient(domainTarget, "testtoken", tc.scheme+"://"+addr)
		me, err := c.getMe()
		if err != nil {
			t.Fatalf("%s: %v", tc.scheme, err)
		}
		if me.Username != "socks" {
			t.Fatalf("%s: username = %s", tc.scheme, me.Username)
		}
		if tc.domain {
			if atyp != 3 {
				t.Fatalf("%s: CONNECT atyp = %d, want 3 (host %s)", tc.scheme, atyp, host)
			}
			if host != "localhost" {
				t.Fatalf("socks5h: CONNECT host = %s, want localhost", host)
			}
			continue
		}
		if atyp != 1 && atyp != 4 {
			t.Fatalf("%s: CONNECT atyp = %d, want 1 (IPv4) or 4 (IPv6), host %s", tc.scheme, atyp, host)
		}
		if host != "127.0.0.1" && host != "::1" {
			t.Fatalf("socks5: CONNECT host = %s, want 127.0.0.1 or ::1", host)
		}
	}
}

func TestAPIClientInvalidProxyFallsBackDirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"result":{"id":1,"username":"direct","first_name":"Direct"}}`)
	}))
	t.Cleanup(target.Close)
	c := newAPIClient(target.URL, "testtoken", "ftp://proxy:1080")
	me, err := c.getMe()
	if err != nil {
		t.Fatal(err)
	}
	if me.Username != "direct" {
		t.Fatalf("username = %s", me.Username)
	}
}
