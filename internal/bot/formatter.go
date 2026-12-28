package bot

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"

	"gosopds/internal/store"
)

const (
	maxMessageLength = 4000
	// annotationOverhead — запас кодовых точек на книгу при расчёте лимита
	// аннотации: префикс «\n📝 » (3) и многоточие «...» при усечении (3).
	annotationOverhead = 6
	// Ограничения текстовой секции найденных серий в выдаче: имена усечены
	// до 30 кодовых точек (как на кнопках клавиатуры), печатается не более
	// 10 серий, остаток сворачивается строкой «…и ещё N» — все серии всё
	// равно доступны кнопками inline-клавиатуры. Ограничение гарантирует,
	// что шапка сообщения вместе с секциями серий укладывается в бюджет и
	// итоговое сообщение не превысит лимит Telegram (4096 кодовых точек).
	seriesInfoMaxItems  = 10
	seriesInfoNameLimit = 30
	defaultSeriesPage   = 10
	hashCacheLimit      = 512
	hashTTL             = 30 * 24 * time.Hour
	hashSweepEvery      = 10 * time.Minute
	queryHashPrefix     = "q:"
	seriesHashPrefix    = "s:"
)

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

type bookInfo struct {
	UID             string
	Title           string
	Name            string
	Author          string
	Series          string
	Genre           string
	Year            string
	PublicationDate string
	Annotation      string
	Size            int64
	Ext             string
	Language        string
	Lang            string
	Serno           int
}

type searchResultItem struct {
	Type string
	Name string
	Data []bookInfo
}

type seriesItem struct {
	Series    string
	BookCount int
	Books     []bookInfo
}

type groupedResults struct {
	Title  []bookInfo
	Author []bookInfo
	Series []seriesItem
}

type formattedResult struct {
	Text         string
	HasMorePages bool
	TotalBooks   int
	CurrentPage  int
}

type formatter struct {
	booksPerPage    int
	maxAnnotation   int
	seriesHashCache map[string]string
	queryHashCache  map[string]string
	st              *store.Store
	now             func() time.Time
	ttl             time.Duration
	sweepEvery      time.Duration
	lastSweep       time.Time
}

func newFormatter(booksPerPage, maxAnnotation int, st *store.Store) *formatter {
	if booksPerPage <= 0 {
		booksPerPage = defaultSeriesPage
	}
	if maxAnnotation <= 0 {
		maxAnnotation = defaultMaxAnnotation
	}
	return &formatter{
		booksPerPage:    booksPerPage,
		maxAnnotation:   maxAnnotation,
		seriesHashCache: map[string]string{},
		queryHashCache:  map[string]string{},
		st:              st,
		now:             time.Now,
		ttl:             hashTTL,
		sweepEvery:      hashSweepEvery,
	}
}

func (f *formatter) clearCache() {
	f.seriesHashCache = map[string]string{}
	f.queryHashCache = map[string]string{}
}

func (f *formatter) putQueryHash(hash, query string) {
	if len(f.queryHashCache) >= hashCacheLimit {
		f.queryHashCache = map[string]string{}
	}
	f.queryHashCache[hash] = query
	f.putHash(queryHashPrefix, hash, query)
}

func (f *formatter) putSeriesHash(hash, name string) {
	if len(f.seriesHashCache) >= hashCacheLimit {
		f.seriesHashCache = map[string]string{}
	}
	f.seriesHashCache[hash] = name
	f.putHash(seriesHashPrefix, hash, name)
}

func (f *formatter) seriesNameByHash(hash string) string {
	if name := f.seriesHashCache[hash]; name != "" {
		return name
	}
	return f.getHash(seriesHashPrefix, hash)
}

type hashEntry struct {
	Ts  int64  `json:"ts"`
	Val string `json:"val"`
}

func (f *formatter) putHash(prefix, hash, val string) {
	if f.st == nil {
		return
	}
	e, err := json.Marshal(hashEntry{Ts: f.now().Unix(), Val: val})
	if err != nil {
		return
	}
	_ = f.st.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tgstate"))
		if b == nil {
			return nil
		}
		if err := b.Put([]byte(prefix+hash), e); err != nil {
			return err
		}
		return f.sweepExpired(tx, b)
	})
}

func (f *formatter) getHash(prefix, hash string) string {
	if f.st == nil {
		return ""
	}
	var out string
	_ = f.st.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tgstate"))
		if b == nil {
			return nil
		}
		raw := b.Get([]byte(prefix + hash))
		if raw == nil {
			return nil
		}
		var e hashEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil
		}
		if f.now().Unix()-e.Ts > int64(f.ttl.Seconds()) {
			return nil
		}
		out = e.Val
		return nil
	})
	return out
}

func (f *formatter) sweepDue() bool {
	n := f.now()
	if f.lastSweep.IsZero() || n.Sub(f.lastSweep) >= f.sweepEvery {
		f.lastSweep = n
		return true
	}
	return false
}

func (f *formatter) sweepExpired(tx *bolt.Tx, b *bolt.Bucket) error {
	if !f.sweepDue() {
		return nil
	}
	cutoff := f.now().Add(-f.ttl).Unix()
	var dead [][]byte
	for _, prefix := range []string{queryHashPrefix, seriesHashPrefix} {
		_ = b.ForEach(func(k, v []byte) error {
			if !strings.HasPrefix(string(k), prefix) {
				return nil
			}
			var e hashEntry
			if err := json.Unmarshal(v, &e); err != nil {
				dead = append(dead, append([]byte(nil), k...))
				return nil
			}
			if e.Ts < cutoff {
				dead = append(dead, append([]byte(nil), k...))
			}
			return nil
		})
	}
	for _, k := range dead {
		if err := b.Delete(k); err != nil {
			return err
		}
	}
	return nil
}

func (f *formatter) seriesHash(name string) string {
	hash := shortHash(name)
	f.putSeriesHash(hash, name)
	return hash
}

func (f *formatter) queryByHash(hash string) string {
	if q := f.queryHashCache[hash]; q != "" {
		return q
	}
	return f.getHash(queryHashPrefix, hash)
}

func escapeHTML(text string) string {
	if text == "" {
		return ""
	}
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")
	return r.Replace(text)
}

func cleanHTMLTags(html string) string {
	if html == "" {
		return ""
	}
	out := htmlTagRe.ReplaceAllString(html, "")
	r := strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'")
	out = r.Replace(out)
	return strings.TrimSpace(out)
}

func formatFileSize(size int64) string {
	if size <= 0 {
		return "0B"
	}
	kb := float64(size) / 1024
	unit := "KB"
	if kb > 1024 {
		kb = kb / 1024
		unit = "MB"
	}
	return strconv.FormatFloat(math.Round(kb), 'f', 0, 64) + unit
}

func formatMimeType(ext string) string {
	mimes := map[string]string{
		"fb2":  "application/x-fictionbook+xml",
		"epub": "application/epub+zip",
		"pdf":  "application/pdf",
		"txt":  "text/plain",
		"rtf":  "application/rtf",
		"doc":  "application/msword",
		"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"html": "text/html",
		"htm":  "text/html",
		"zip":  "application/zip",
		"rar":  "application/x-rar-compressed",
		"7z":   "application/x-7z-compressed",
	}
	if m, ok := mimes[strings.ToLower(ext)]; ok {
		return m
	}
	return "application/octet-stream"
}

var languageNames = map[string]string{
	"ru": "Русский",
	"en": "Английский",
	"de": "Немецкий",
	"fr": "Французский",
	"es": "Испанский",
	"it": "Итальянский",
	"pl": "Польский",
	"uk": "Украинский",
	"be": "Белорусский",
	"bg": "Болгарский",
	"cs": "Чешский",
	"da": "Датский",
	"el": "Греческий",
	"et": "Эстонский",
	"fi": "Финский",
	"hr": "Хорватский",
	"hu": "Венгерский",
	"is": "Исландский",
	"ja": "Японский",
	"ko": "Корейский",
	"lt": "Литовский",
	"lv": "Латышский",
	"mk": "Македонский",
	"mt": "Мальтийский",
	"nl": "Голландский",
	"no": "Норвежский",
	"pt": "Португальский",
	"ro": "Румынский",
	"sk": "Словацкий",
	"sl": "Словенский",
	"sv": "Шведский",
	"tr": "Турецкий",
	"zh": "Китайский",
}

func (f *formatter) formatLanguage(language string) string {
	clean := strings.TrimSpace(language)
	if clean == "" {
		return ""
	}
	if name, ok := languageNames[strings.ToLower(clean)]; ok {
		return name
	}
	return escapeHTML(clean)
}

func (f *formatter) formatGenre(genre string, genreMap map[string]string) string {
	if genre == "" {
		return ""
	}
	var parts []string
	for _, g := range strings.Split(genre, ",") {
		g = strings.TrimSpace(g)
		if name, ok := genreMap[g]; ok && name != "" {
			parts = append(parts, name)
			continue
		}
		parts = append(parts, g)
	}
	return escapeHTML(strings.Join(parts, " / "))
}

func (f *formatter) formatAuthor(author, searchType, query string) string {
	if author == "" {
		return ""
	}
	if searchType == "author" && query != "" {
		return ""
	}
	if searchType == "mixed" && query != "" && strings.Contains(strings.ToLower(author), strings.ToLower(query)) {
		return ""
	}
	authors := strings.Split(author, ",")
	display := strings.Join(authors[:min(len(authors), 3)], ", ")
	if len(authors) > 3 {
		display += " и др."
	}
	return escapeHTML(display)
}

func (f *formatter) formatSeries(series string) string {
	if series == "" {
		return ""
	}
	clean := strings.TrimSpace(series)
	if strings.HasPrefix(clean, "Серия:") {
		clean = strings.TrimSpace(clean[6:])
	}
	return escapeHTML(clean)
}

func cutRunes(s string, maxLength int) string {
	runes := []rune(s)
	if len(runes) <= maxLength {
		return s
	}
	if maxLength <= 3 {
		return string(runes[:maxLength])
	}
	return string(runes[:maxLength-3]) + "..."
}

var htmlEntitiesReplacer = strings.NewReplacer(
	"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&#039;", "'",
)

// messageLength оценивает длину сообщения так, как её считает Telegram:
// после разбора сущностей (HTML-теги удалены, сущности декодированы) и в
// кодовых точках Unicode (runes). Эмпирически проверено на локальном Bot API
// сервере: 4096 кодовых точек проходят (включая 4096 эмодзи — вне-BMP,
// 8192 единиц UTF-16), 4097 — «message is too long». Бюджет
// maxMessageLength=4000 оставляет запас до реального лимита.
func messageLength(s string) int {
	clean := htmlEntitiesReplacer.Replace(htmlTagRe.ReplaceAllString(s, ""))
	return len([]rune(clean))
}

func (f *formatter) formatAnnotation(annotation string, maxLength int) string {
	if annotation == "" {
		return ""
	}
	clean := htmlTagRe.ReplaceAllString(annotation, "")
	clean = strings.Join(strings.Fields(clean), " ")
	return cutRunes(clean, maxLength)
}

// annotationLimitFor вычисляет максимальную длину аннотации на книгу так,
// чтобы все книги страницы поместились в maxMessageLength. fixedLen — суммарная
// длина декораций сообщения (заголовок и футер страницы, если есть), baseLens —
// длины строк книг без аннотаций. Остаток бюджета делится на книги поровну;
// на каждую книгу заранее заложено annotationOverhead (префикс и многоточие),
// поэтому гарантия «все книги влезают» выполняется независимо от реальных
// длин аннотаций. Если и строки без аннотаций не помещаются — лимит 0
// (аннотации опускаются), а хвост страницы отрежет отсечка в форматтерах.
func annotationLimitFor(fixedLen int, baseLens []int) int {
	if len(baseLens) == 0 {
		return 0
	}
	remaining := maxMessageLength - fixedLen
	for _, b := range baseLens {
		remaining -= b + annotationOverhead
	}
	if remaining <= 0 {
		return 0
	}
	return remaining / len(baseLens)
}

func (f *formatter) formatBookLine(book bookInfo, number int, searchType, query string, genreMap map[string]string, annotationLimit int) string {
	title := book.Title
	if title == "" {
		title = book.Name
	}
	if title == "" {
		title = "Без названия"
	}
	author := f.formatAuthor(book.Author, searchType, query)
	series := f.formatSeries(book.Series)
	size := formatFileSize(book.Size)
	ext := book.Ext
	year := book.Year
	publicationDate := book.PublicationDate
	genre := f.formatGenre(book.Genre, genreMap)
	annotation := book.Annotation

	var line strings.Builder
	if number >= 0 {
		line.WriteString(strconv.Itoa(number) + ". ")
	}
	line.WriteString("📖 <b>" + escapeHTML(title) + "</b>")
	if author != "" {
		line.WriteString("\n👤 <b>Автор:</b> " + author)
	}
	if series != "" {
		line.WriteString("\n📚 <b>Серия:</b> " + series)
	}

	var details []string
	if searchType != "author" && searchType != "series" && searchType != "mixed" {
		if size != "" && ext != "" {
			details = append(details, size+", "+strings.ToUpper(ext))
		}
	}
	if year != "" {
		details = append(details, "📅 "+year)
	} else if publicationDate != "" {
		details = append(details, "📅 "+publicationDate)
	}
	if genre != "" {
		details = append(details, "📂 "+genre)
	}
	languageToShow := book.Language
	if languageToShow == "" {
		languageToShow = book.Lang
	}
	if (searchType == "author" || searchType == "series" || searchType == "mixed") && languageToShow != "" {
		if language := f.formatLanguage(languageToShow); language != "" {
			details = append(details, "🌐 "+language)
		}
	}
	if len(details) > 0 {
		line.WriteString("\n📋 " + strings.Join(details, " | "))
	}
	if annotation != "" && annotationLimit > 0 {
		cleanAnnotation := cleanHTMLTags(annotation)
		if r := []rune(cleanAnnotation); len(r) > annotationLimit {
			cleanAnnotation = string(r[:annotationLimit]) + "..."
		}
		line.WriteString("\n📝 <i>" + escapeHTML(cleanAnnotation) + "</i>")
	}
	return line.String() + "\n\n"
}

func (f *formatter) groupResultsByType(results []searchResultItem) groupedResults {
	var grouped groupedResults
	for _, item := range results {
		switch {
		case item.Type == "author" && item.Data != nil:
			grouped.Author = append(grouped.Author, item.Data...)
		case item.Type == "series" && item.Data != nil:
			grouped.Series = append(grouped.Series, seriesItem{
				Series:    item.Name,
				BookCount: len(item.Data),
				Books:     item.Data,
			})
		case item.Type == "title" && item.Data != nil:
			grouped.Title = append(grouped.Title, item.Data...)
		}
	}
	return grouped
}

func (f *formatter) allBooks(grouped groupedResults) []bookInfo {
	all := append([]bookInfo{}, grouped.Title...)
	all = append(all, grouped.Author...)
	for _, s := range grouped.Series {
		all = append(all, s.Books...)
	}
	return all
}

func (f *formatter) formatSeriesInfo(series []seriesItem) string {
	if len(series) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("📚 <b>Найденные серии:</b>\n")
	for i, s := range series {
		if i == seriesInfoMaxItems {
			sb.WriteString(fmt.Sprintf("…и ещё %d\n", len(series)-i))
			break
		}
		name := escapeHTML(cutRunes(s.Series, seriesInfoNameLimit))
		sb.WriteString(fmt.Sprintf("• <b>%s</b> (%d книг)\n", name, s.BookCount))
	}
	return sb.String() + "\n"
}

func (f *formatter) authorSeriesOf(books []bookInfo) []seriesItem {
	counts := map[string]int{}
	var names []string
	for _, book := range books {
		name := strings.TrimSpace(book.Series)
		if name == "" || name == book.Title {
			continue
		}
		if _, ok := counts[name]; !ok {
			names = append(names, name)
		}
		counts[name]++
	}
	sort.Strings(names)
	out := make([]seriesItem, 0, len(names))
	for _, name := range names {
		out = append(out, seriesItem{Series: name, BookCount: counts[name]})
	}
	return out
}

func (f *formatter) formatAuthorSeriesInfo(items []seriesItem) string {
	if len(items) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("📚 <b>Серии автора:</b>\n")
	for i, s := range items {
		if i == seriesInfoMaxItems {
			sb.WriteString(fmt.Sprintf("…и ещё %d\n", len(items)-i))
			break
		}
		name := escapeHTML(cutRunes(s.Series, seriesInfoNameLimit))
		sb.WriteString(fmt.Sprintf("• <b>%s</b> (%d книг)\n", name, s.BookCount))
	}
	return sb.String() + "\n"
}

func pageWindow(total, page, perPage int) (int, int) {
	if perPage <= 0 {
		perPage = 1
	}
	pages := (total + perPage - 1) / perPage
	if pages <= 0 {
		return 0, 0
	}
	if page < 0 {
		page = 0
	}
	if page >= pages {
		page = pages - 1
	}
	start := page * perPage
	end := start + perPage
	if end > total {
		end = total
	}
	return start, end
}

func (f *formatter) formatSearchResults(results []searchResultItem, searchType, query string, page int, genreMap map[string]string) formattedResult {
	var message strings.Builder
	booksPerPage := f.booksPerPage
	grouped := f.groupResultsByType(results)

	if len(grouped.Series) > 0 {
		message.WriteString(f.formatSeriesInfo(grouped.Series))
	}
	if searchType == "author" && page == 0 && len(grouped.Author) > 0 {
		if authorSeries := f.authorSeriesOf(grouped.Author); len(authorSeries) > 0 {
			message.WriteString(f.formatAuthorSeriesInfo(authorSeries))
		}
	}

	allBooks := f.allBooks(grouped)
	if len(allBooks) > 0 {
		startIndex, endIndex := pageWindow(len(allBooks), page, booksPerPage)
		booksToShow := allBooks[startIndex:endIndex]

		message.WriteString(fmt.Sprintf("\n📚 <b>Найденные книги (%d-%d из %d):</b>\n\n", startIndex+1, endIndex, len(allBooks)))
		headerLen := messageLength(message.String())
		footerLen := 0
		if len(allBooks) > booksPerPage {
			footerLen = messageLength(fmt.Sprintf("\n📄 <b>Страница %d из %d</b>", page+1, (len(allBooks)+booksPerPage-1)/booksPerPage))
		}
		// Аннотации подгоняются под бюджет: сначала длины строк без
		// аннотаций, потом лимит на книгу из остатка бюджета.
		baseLens := make([]int, len(booksToShow))
		for i := range booksToShow {
			baseLens[i] = messageLength(f.formatBookLine(booksToShow[i], startIndex+i+1, searchType, query, genreMap, 0))
		}
		annLimit := annotationLimitFor(headerLen+footerLen, baseLens)

		used := headerLen + footerLen
		for i := range booksToShow {
			book := booksToShow[i]
			bookNumber := startIndex + i + 1
			bookLine := f.formatBookLine(book, bookNumber, searchType, query, genreMap, annLimit)
			lineLen := messageLength(bookLine)
			if used+lineLen > maxMessageLength {
				message.WriteString("\n...")
				break
			}
			message.WriteString(bookLine)
			used += lineLen
		}
		if footerLen > 0 {
			message.WriteString(fmt.Sprintf("\n📄 <b>Страница %d из %d</b>", page+1, (len(allBooks)+booksPerPage-1)/booksPerPage))
		}
	} else {
		message.WriteString("\n❌ <b>По запросу ничего не найдено</b>")
	}

	return formattedResult{
		Text:         message.String(),
		HasMorePages: len(allBooks) > (page+1)*booksPerPage,
		TotalBooks:   len(allBooks),
		CurrentPage:  page,
	}
}

func sortSeriesBooks(books []bookInfo) {
	sort.SliceStable(books, func(i, j int) bool {
		a, b := books[i].Serno, books[j].Serno
		if a == 0 {
			a = math.MaxInt32
		}
		if b == 0 {
			b = math.MaxInt32
		}
		if a != b {
			return a < b
		}
		if books[i].Title != books[j].Title {
			return books[i].Title < books[j].Title
		}
		return books[i].Ext < books[j].Ext
	})
}

func (f *formatter) formatSeriesBooks(seriesBooks []bookInfo, seriesName string, page int, genreMap map[string]string) formattedResult {
	sorted := append([]bookInfo{}, seriesBooks...)
	sortSeriesBooks(sorted)

	booksPerPage := f.booksPerPage
	startIndex, endIndex := pageWindow(len(sorted), page, booksPerPage)
	booksToShow := sorted[startIndex:endIndex]

	var message strings.Builder
	message.WriteString(fmt.Sprintf("📚 <b>Серия: %s</b>\n", escapeHTML(seriesName)))
	message.WriteString(fmt.Sprintf("📖 Книги серии (всего %d):\n\n", len(sorted)))
	headerLen := messageLength(message.String())
	footerLen := 0
	if len(sorted) > booksPerPage {
		footerLen = messageLength(fmt.Sprintf("\n📄 <b>Страница %d из %d</b>", page+1, (len(sorted)+booksPerPage-1)/booksPerPage))
	}
	// Аннотации подгоняются под бюджет: сначала длины строк без аннотаций,
	// потом лимит на книгу из остатка бюджета.
	baseLens := make([]int, len(booksToShow))
	for i := range booksToShow {
		baseLens[i] = messageLength(f.formatBookLine(booksToShow[i], startIndex+i+1, "series", "", genreMap, 0))
	}
	annLimit := annotationLimitFor(headerLen+footerLen, baseLens)

	used := headerLen + footerLen
	for i := range booksToShow {
		bookNumber := startIndex + i + 1
		bookLine := f.formatBookLine(booksToShow[i], bookNumber, "series", "", genreMap, annLimit)
		lineLen := messageLength(bookLine)
		if used+lineLen > maxMessageLength {
			message.WriteString("\n...")
			break
		}
		message.WriteString(bookLine)
		used += lineLen
	}
	if footerLen > 0 {
		message.WriteString(fmt.Sprintf("\n📄 <b>Страница %d из %d</b>", page+1, (len(sorted)+booksPerPage-1)/booksPerPage))
	}
	return formattedResult{
		Text:         message.String(),
		HasMorePages: endIndex < len(sorted),
		TotalBooks:   len(sorted),
		CurrentPage:  page,
	}
}

func shortHash(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

func (f *formatter) createBookButton(book bookInfo, number int) inlineButton {
	title := book.Title
	if title == "" {
		title = book.Name
	}
	if title == "" {
		title = "Без названия"
	}
	buttonText := fmt.Sprintf("%d. ⬇️ %s", number, title)
	if len([]rune(buttonText)) > 64 {
		runes := []rune(buttonText)
		buttonText = string(runes[:61]) + "..."
	}
	return inlineButton{Text: buttonText, CallbackData: "book_" + book.UID}
}

func (f *formatter) createInlineKeyboard(results []searchResultItem, page int, query string) [][]inlineButton {
	var keyboard [][]inlineButton
	grouped := f.groupResultsByType(results)
	// Найденные серии — кликабельные: по клике бот показывает книги серии.
	// Хэш имени регистрируется здесь же, чтобы callback show_series_ разрешил его.
	for _, s := range grouped.Series {
		keyboard = append(keyboard, []inlineButton{{
			Text:         "📚 " + truncateText(s.Series, 30),
			CallbackData: "show_series_" + f.seriesHash(s.Series),
		}})
	}
	allBooks := f.allBooks(grouped)
	booksPerPage := f.booksPerPage
	startIndex, endIndex := pageWindow(len(allBooks), page, booksPerPage)
	booksToShow := allBooks[startIndex:endIndex]
	for i := range booksToShow {
		keyboard = append(keyboard, []inlineButton{f.createBookButton(booksToShow[i], startIndex+i+1)})
	}
	if len(allBooks) > booksPerPage {
		var row []inlineButton
		hash := shortHash(query)
		f.putQueryHash(hash, query)
		if page > 0 {
			row = append(row, inlineButton{Text: "⬅️ Назад", CallbackData: fmt.Sprintf("search_page_%d_%s", page-1, hash)})
		}
		if endIndex < len(allBooks) {
			row = append(row, inlineButton{Text: "Вперед ➡️", CallbackData: fmt.Sprintf("search_page_%d_%s", page+1, hash)})
		}
		if len(row) > 0 {
			keyboard = append(keyboard, row)
		}
	}
	return keyboard
}

func (f *formatter) createSeriesBooksKeyboard(seriesBooks []bookInfo, seriesName string, page int) [][]inlineButton {
	sorted := append([]bookInfo{}, seriesBooks...)
	sortSeriesBooks(sorted)

	var keyboard [][]inlineButton
	booksPerPage := f.booksPerPage
	startIndex, endIndex := pageWindow(len(sorted), page, booksPerPage)
	booksToShow := sorted[startIndex:endIndex]
	for i := range booksToShow {
		keyboard = append(keyboard, []inlineButton{f.createBookButton(booksToShow[i], startIndex+i+1)})
	}
	if len(sorted) > booksPerPage {
		var row []inlineButton
		hash := shortHash(seriesName)
		f.putSeriesHash(hash, seriesName)
		if page > 0 {
			row = append(row, inlineButton{Text: "⬅️ Назад", CallbackData: fmt.Sprintf("series_page_%d_%s", page-1, hash)})
		}
		if endIndex < len(sorted) {
			row = append(row, inlineButton{Text: "Вперед ➡️", CallbackData: fmt.Sprintf("series_page_%d_%s", page+1, hash)})
		}
		if len(row) > 0 {
			keyboard = append(keyboard, row)
		}
	}
	return keyboard
}

func (f *formatter) formatBookDetails(book bookInfo) string {
	var details strings.Builder
	if lang := strings.TrimSpace(book.Language); lang != "" {
		details.WriteString(fmt.Sprintf("🌐 <b>Язык:</b> %s\n", escapeHTML(book.Language)))
	}
	if year := strings.TrimSpace(book.Year); year != "" {
		details.WriteString(fmt.Sprintf("📅 <b>Год:</b> %s\n", escapeHTML(book.Year)))
	}
	if ann := strings.TrimSpace(book.Annotation); ann != "" {
		if text := f.formatAnnotation(ann, f.maxAnnotation); text != "" {
			details.WriteString(fmt.Sprintf("📝 <b>Описание:</b> <i>%s</i>\n", escapeHTML(text)))
		}
	}
	return details.String()
}

func generateSearchVariants(query string) []string {
	seen := map[string]bool{}
	add := func(v string) {
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
	}
	trimmed := strings.TrimSpace(query)
	add(trimmed)
	words := strings.Fields(trimmed)
	if len(words) > 1 {
		add(strings.Join(reverseWords(words), " "))
	}
	if len(words) > 2 {
		for i := 0; i < len(words); i++ {
			for j := i + 1; j < len(words); j++ {
				add(words[i] + " " + words[j])
				add(words[j] + " " + words[i])
			}
		}
	}
	out := make([]string, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func reverseWords(words []string) []string {
	out := make([]string, 0, len(words))
	for i := len(words) - 1; i >= 0; i-- {
		out = append(out, words[i])
	}
	return out
}
